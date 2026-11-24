#ifndef RUNIX_CALCULATOR_POLICY_H
#define RUNIX_CALCULATOR_POLICY_H

#include <libqalculate/BuiltinFunctions.h>
#include <libqalculate/Function.h>
#include <libqalculate/Variable.h>
#include <libqalculate/Unit.h>
#include <unordered_map>
#include <unordered_set>
#include <vector>

namespace {
constexpr size_t payload_limit = 8192;
constexpr size_t node_limit = 2048;
constexpr size_t depth_limit = 128;

// The parser executes the real LaTeX builtin during parse. Keep its public
// names as a rejected native entity with a non-special ID, so aliases and nested
// calls can reach ordinary structural validation without running LaTeX first.
class RejectedLatex final : public MathFunction {
public:
    explicit RejectedLatex(const MathFunction *original) : MathFunction(original) {}
    ExpressionItem *copy() const override { return new RejectedLatex(this); }
    int id() const override { return -1; }
    int calculate(MathStructure &, const MathStructure &, const EvaluationOptions &) override {
        CALCULATOR->error(true, "LaTeX evaluation is not allowed.", nullptr);
        return 0;
    }
};

void disable_parse_time_latex(Calculator &calculator) {
    auto *original = calculator.getFunctionById(FUNCTION_ID_LATEX);
    if (!original) return;
    auto replacement = std::make_unique<RejectedLatex>(original);
    original->setActive(false);
    replacement->setActive(true);
    calculator.addFunction(replacement.release());
}
// Calculator::parse also has an unconditional auto-LaTeX branch in nested
// arguments. No option disables it; ordinary '$' without backslash stays valid.
bool parser_safe(const std::string &text) {
    if (text.find('$') != std::string::npos && text.find('\\') != std::string::npos) return false;
    for (unsigned char c : text) {
        // Internal structure IDs/operators are not public input syntax.
        if (c < 32 && c != '\t' && c != '\n' && c != '\r') return false;
    }
    return true;
}

// Random builtins resize their result vectors before checking cancellation;
// Monte Carlo retains every sample for its uncertainty calculation. Enforce the
// existing tree budget through native argument validation, including computed
// counts, aliases and calls made from immutable system formulas.
void bound_random_samples(Calculator &calculator) {
    const Number maximum(static_cast<long int>(node_limit - 1), 1);
    for (const auto &[id, index] : {std::pair{FUNCTION_ID_RAND, 2},
         std::pair{FUNCTION_ID_RANDN, 3}, std::pair{FUNCTION_ID_RAND_POISSON, 2},
         std::pair{FUNCTION_ID_MONTE_CARLO, 4}}) {
        auto *function = calculator.getFunctionById(id);
        if (!function) throw std::runtime_error("A required random function is missing.");
        auto *argument = dynamic_cast<IntegerArgument *>(function->getArgumentDefinition(index));
        if (!argument) throw std::runtime_error("A random sample limit cannot be applied.");
        argument->setMax(&maximum);
    }
}

bool forbidden_function(MathFunction *function) {
    if (function->subtype() == SUBTYPE_DATA_SET) return true; // Lazy external data files.
    switch (function->id()) {
    case FUNCTION_ID_SAVE: case FUNCTION_ID_LOAD: case FUNCTION_ID_EXPORT:
    case FUNCTION_ID_COMMAND: case FUNCTION_ID_PLOT:
    case FUNCTION_ID_FUNCTION: case FUNCTION_ID_LATEX: case FUNCTION_ID_GEO_DISTANCE:
    case FUNCTION_ID_BIN: case FUNCTION_ID_OCT: case FUNCTION_ID_DEC:
    case FUNCTION_ID_HEX: case FUNCTION_ID_BASE:
    case FUNCTION_ID_ROMAN: case FUNCTION_ID_BIJECTIVE: case FUNCTION_ID_BINARY_DECIMAL:
    case FUNCTION_ID_IEEE754_FLOAT:
    case FUNCTION_ID_ERROR: case FUNCTION_ID_WARNING: case FUNCTION_ID_MESSAGE:
    case FUNCTION_ID_REGISTER: case FUNCTION_ID_STACK:
        return true;
    default:
        return function->subtype() != SUBTYPE_USER_FUNCTION &&
            (function->id() < FUNCTION_ID_VECTOR || function->id() > FUNCTION_ID_LATEX);
    }
}

struct PolicyNode {
    bool forbidden = false;
    std::vector<ExpressionItem *> dependencies;
};

// Built once after global definitions/rates. Definitions remain immutable during
// requests. Propagating forbidden dependencies to a fixed point handles cycles
// without incorrectly caching a partially inspected recursive function as safe.
class ReadOnlyPolicy {
    std::unordered_set<ExpressionItem *> allowed;

    bool collect(const MathStructure &value, PolicyNode &node, size_t &count, size_t depth = 0) {
        if (++count > node_limit || depth > depth_limit) return false;
        if (value.isFunction()) node.dependencies.push_back(value.function());
        if (value.isVariable()) node.dependencies.push_back(value.variable());
        if (value.isUnit()) node.dependencies.push_back(value.unit());
        for (size_t i = 0; i < value.size(); ++i) {
            if (!collect(value[i], node, count, depth + 1)) return false;
        }
        return true;
    }

    void formula(Calculator &calculator, PolicyNode &node, const std::string &text) {
        if (text.empty()) return;
        if (!parser_safe(text) || text.size() > 65536) { node.forbidden = true; return; }
        MathStructure parsed;
        calculator.parse(&parsed, text);
        size_t count = 0;
        if (!collect(parsed, node, count)) node.forbidden = true;
    }
public:
    void build(Calculator &calculator) {
        std::unordered_map<ExpressionItem *, PolicyNode> graph;
        allowed.clear();
        for (size_t index = 0; auto *function = calculator.getFunction(index); ++index) {
            auto &node = graph[function];
            node.forbidden = forbidden_function(function);
            if (node.forbidden) continue;
            if (function->subtype() == SUBTYPE_USER_FUNCTION) {
                auto *user = static_cast<UserFunction *>(function);
                formula(calculator, node, user->formula());
                for (size_t i = 1; i <= user->countSubfunctions(); ++i)
                    formula(calculator, node, user->getSubfunction(i));
            }
            formula(calculator, node, function->condition());
            for (size_t i = 1; i <= function->lastArgumentDefinitionIndex(); ++i) {
                auto *argument = function->getArgumentDefinition(i);
                if (argument) formula(calculator, node, argument->getCustomCondition());
            }
            for (int i = function->minargs() + 1; i <= function->maxargs(); ++i)
                formula(calculator, node, function->getDefaultValue(i));
        }
        for (size_t index = 0; auto *variable = calculator.getVariable(index); ++index) {
            auto &node = graph[variable];
            const int id = variable->id();
            if (id == VARIABLE_ID_UPTIME) { node.forbidden = true; continue; }
            if (variable->isKnown()) {
                auto *known = static_cast<KnownVariable *>(variable);
                if (known->isExpression()) formula(calculator, node, known->expression());
                // Dynamic mathematical constants have no definition expression;
                // do not force their calculation while building the policy.
                else if (id == 0) {
                    size_t count = 0;
                    if (!collect(known->get(), node, count)) node.forbidden = true;
                }
            }
        }
        for (size_t index = 0; auto *unit = calculator.getUnit(index); ++index) {
            auto &node = graph[unit];
            if (unit->subtype() == SUBTYPE_ALIAS_UNIT) {
                auto *alias = static_cast<AliasUnit *>(unit);
                node.dependencies.push_back(alias->firstBaseUnit());
                formula(calculator, node, alias->expression());
                formula(calculator, node, alias->inverseExpression());
            } else if (unit->subtype() == SUBTYPE_COMPOSITE_UNIT) {
                auto *composite = static_cast<CompositeUnit *>(unit);
                for (size_t i = 1; i <= composite->countUnits(); ++i)
                    node.dependencies.push_back(composite->get(i));
            }
        }
        bool changed;
        do {
            changed = false;
            for (auto &[entity, node] : graph) {
                if (node.forbidden) continue;
                for (auto *dependency : node.dependencies) {
                    const auto found = graph.find(dependency);
                    if (found == graph.end() || found->second.forbidden) {
                        node.forbidden = true;
                        changed = true;
                        break;
                    }
                }
            }
        } while (changed);
        for (const auto &[entity, node] : graph) if (!node.forbidden) allowed.insert(entity);
        calculator.clearMessages();
    }

    bool validate(const MathStructure &value, size_t &count, size_t depth = 0) const {
        if (++count > node_limit || depth > depth_limit) return false;
        if (value.isFunction() && !allowed.count(value.function())) return false;
        if (value.isVariable() && !allowed.count(value.variable())) return false;
        if (value.isUnit() && !allowed.count(value.unit())) return false;
        if (value.isDateTime() && !accurate_date_offset(*value.datetime())) return false;
        for (size_t i = 0; i < value.size(); ++i) {
            if (!validate(value[i], count, depth + 1)) return false;
        }
        return true;
    }
};

// Reject explosive exact integers/fractions before Number::print allocates their
// decimal strings. GMP size inspection does not copy the stored big integers.
bool printable_number(const Number &number) {
    if (number.isRational()) {
        const auto &rational = number.internalRational();
        if (mpz_sizeinbase(mpq_numref(rational), 10) > payload_limit ||
            mpz_sizeinbase(mpq_denref(rational), 10) > payload_limit) return false;
    }
    const auto *imaginary = number.internalImaginary();
    return imaginary == nullptr || printable_number(*imaginary);
}

bool printable(const MathStructure &value, size_t &count, size_t depth = 0) {
    if (++count > node_limit || depth > depth_limit) return false;
    if (value.isNumber() && !printable_number(value.number())) return false;
    if (value.isSymbolic() && value.symbol().size() > payload_limit) return false;
    for (size_t i = 0; i < value.size(); ++i) {
        if (!printable(value[i], count, depth + 1)) return false;
    }
    return true;
}
}
#endif
