#ifndef RUNIX_CALCULATOR_INTENT_H
#define RUNIX_CALCULATOR_INTENT_H

namespace {
// This is delimiter completeness, not a second expression parser. The native
// parser silently repairs unmatched delimiters, even without a diagnostic.
// Quotes also denote native primes/feet/inches, so their contents are checked too.
bool complete_delimiters(const std::string &text) {
    char stack[depth_limit];
    size_t depth = 0;
    for (size_t i = 0; i < text.size(); ++i) {
        const char c = text[i];
        if (c == '(' || c == '[' || c == '{') {
            if (depth == depth_limit) return false;
            stack[depth++] = c;
        } else if (c == ')' || c == ']' || c == '}') {
            const char expected = c == ')' ? '(' : c == ']' ? '[' : '{';
            if (!depth || stack[--depth] != expected) return false;
        }
    }
    return depth == 0;
}

bool explicit_math_operator(const std::string &text) {
    for (size_t i = 0; i < text.size(); ++i) {
        const char c = text[i];
        if (c == '+' || c == '-') {
            const auto previous = i ? text.find_last_not_of(" \t\r\n", i - 1) : std::string::npos;
            if (previous == std::string::npos) continue; // A signed bare number is not an operation.
            if (i >= 2 && (text[i - 1] == 'e' || text[i - 1] == 'E' ||
                           text[i - 1] == 'p' || text[i - 1] == 'P') &&
                std::isxdigit(static_cast<unsigned char>(text[i - 2])) &&
                i + 1 < text.size() && std::isdigit(static_cast<unsigned char>(text[i + 1]))) continue;
            return true;
        }
        if (std::strchr("*/^%=<>!&|~", c)) return true;
    }
    return text.find("×") != std::string::npos || text.find("÷") != std::string::npos ||
        text.find("−", text.find_first_not_of(" \t\r\n") + 1) != std::string::npos;
}

bool single_symbol(const std::string &text) {
    size_t points = 0;
    for (unsigned char c : text) if ((c & 0xc0) != 0x80) ++points;
    return points == 1;
}

void inspect_syntax(const MathStructure &value, uint32_t &flags, bool explicit_operator) {
    if (value.isSymbolic() && !single_symbol(value.symbol())) flags |= RUNIX_SYNTAX_UNKNOWN_WORD;
    if (value.isVariable() && !value.variable()->isKnown() &&
        !single_symbol(value.variable()->referenceName())) flags |= RUNIX_SYNTAX_UNKNOWN_WORD;
    // Resolved zero-argument functions are still structural intent, unlike an
    // arbitrary identifier. Policy validation has already rejected unsafe ones.
    if (value.isFunction()) flags |= RUNIX_SYNTAX_FUNCTION;
    if (value.isVariable()) {
        switch (value.variable()->id()) {
        case VARIABLE_ID_TODAY: case VARIABLE_ID_TOMORROW:
        case VARIABLE_ID_YESTERDAY: case VARIABLE_ID_NOW:
            flags |= RUNIX_SYNTAX_FUNCTION;
        }
    }
    if (value.isVector()) flags |= RUNIX_SYNTAX_VECTOR;
    if (value.isUnit() && value.unit()->isCurrency()) flags |= RUNIX_SYNTAX_CURRENCY;
    if (explicit_operator && value.size() >= 2 && !value.isFunction() && !value.isVector())
        flags |= RUNIX_SYNTAX_OPERATION;
    for (size_t i = 0; i < value.size(); ++i) {
        // Literal builtin text (for example date's calendar name) is data, not
        // an unknown search word. It remains covered by policy/tree validation.
        auto *argument = value.isFunction() ? value.function()->getArgumentDefinition(i + 1) : nullptr;
        if (argument && argument->type() == ARGUMENT_TYPE_TEXT) continue;
        inspect_syntax(value[i], flags, explicit_operator);
    }
}

bool contains_currency(const MathStructure &value, const Unit *except = nullptr) {
    if (value.isUnit() && value.unit()->isCurrency() && value.unit() != except) return true;
    for (size_t i = 0; i < value.size(); ++i) if (contains_currency(value[i], except)) return true;
    return false;
}
}
#endif
