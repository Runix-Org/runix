#include "bridge.h"

#include <libqalculate/Calculator.h>
#include <libqalculate/includes.h>

// libqalculate wraps its numeric version macros in parentheses.
#define RUNIX_STRINGIFY_VALUE(value) #value
#define RUNIX_STRINGIFY(value) RUNIX_STRINGIFY_VALUE(value)
#define RUNIX_UNPAREN(...) __VA_ARGS__
#define RUNIX_VERSION_PART(value) RUNIX_STRINGIFY(RUNIX_UNPAREN value)

#include <chrono>
#include <cctype>
#include <atomic>
#include <cstdlib>
#include <cstring>
#include <memory>
#include <mutex>
#include <new>
#include <stdexcept>
#include "dates.h"
#include "policy.h"
#include "intent.h"
#include "bases.h"
#include "presentation.h"

namespace {
std::string decimal_point = ".";
std::string argument_separator = ",";
Presentation presentation;
std::unique_ptr<Calculator> instance_owner;
ReadOnlyPolicy policy;
std::mutex control_mutex;
uint64_t active_token = 0;
bool cancelled = false;
std::atomic<bool> poisoned{false};
std::chrono::steady_clock::time_point deadline;

char *owned(const std::string &text) {
    auto *copy = static_cast<char *>(std::malloc(text.size() + 1));
    if (!copy) throw std::bad_alloc();
    std::memcpy(copy, text.c_str(), text.size() + 1);
    return copy;
}

void set_error(char **error, const char *message) noexcept {
    if (!error) return;
    *error = nullptr;
    try { *error = owned(message); } catch (...) {}
}

bool stopped() {
    return instance_owner->aborted() || std::chrono::steady_clock::now() >= deadline;
}

void diagnostic(runix_calculator_result &result, const char *message, int category, int stage, int severity) {
    auto *entry = result.diagnostics + result.diagnostic_count;
    entry->message = owned(message);
    entry->category = category;
    entry->stage = stage;
    entry->severity = severity;
    ++result.diagnostic_count;
}

bool input_bounded(const std::string &input) {
    size_t points = 0, depth = 0;
    for (size_t position = 0; position < input.size(); ++position) {
        const auto c = static_cast<unsigned char>(input[position]);
        if ((c & 0xc0) != 0x80 && ++points > 4096) return false;
        // Number::set constructs scientific-notation powers with an uninterruptible
        // GMP call. Bound the exponent token before that allocation/computation.
        // Quotes also denote native feet/inches/primes. Scan quoted text too;
        // exempting it would let prime syntax bypass this resource guard.
        if (c == 'e' || c == 'E' || c == 'p' || c == 'P') {
            size_t exponent = 0;
            for (size_t next = position + 1; next < input.size(); ++next) {
                const auto digit = static_cast<unsigned char>(input[next]);
                if (digit >= '0' && digit <= '9') {
                    exponent = exponent * 10 + digit - '0';
                    if (exponent > payload_limit) return false;
                } else if (digit != '+' && digit != '-' && digit != '_' &&
                           digit != ' ' && digit != '\t' && digit < 128) break;
            }
        }
        if (c == '(' || c == '[' || c == '{') { if (++depth > depth_limit) return false; }
        if ((c == ')' || c == ']' || c == '}') && depth) --depth;
    }
    return true;
}

void evaluate_expression(const std::string &input, runix_calculator_result &result) {
    auto &calculator = *instance_owner;
    if (!input_bounded(input)) { result.outcome = RUNIX_INPUT_LIMIT; return; }
    if (!parser_safe(input)) { result.outcome = RUNIX_UNSAFE; return; }
    if (input.find_first_not_of(" \t\r\n") == std::string::npos) {
        result.outcome = RUNIX_INVALID;
        return;
    }
    if (stopped()) return;
    EvaluationOptions evaluation;
    evaluation.parse_options.read_precision = DONT_READ_PRECISION;
    evaluation.parse_options.dot_as_separator = false;
    evaluation.parse_options.comma_as_separator = false;
    evaluation.parse_options.limit_implicit_multiplication = true;
    evaluation.parse_options.preserve_format = true;
    MathStructure unfinished;
    evaluation.parse_options.unended_function = &unfinished;
    evaluation.local_currency_conversion = false;
    evaluation.mixed_units_conversion = MIXED_UNITS_CONVERSION_NONE;
    std::string expression = input, target_text;
    calculator.separateToExpression(expression, target_text, evaluation, true);
    const int base = output_base(target_text);
    if (base < 0) { result.outcome = RUNIX_INVALID; return; }
    const bool unit_conversion = !target_text.empty() && !base;
    MathStructure parsed, target;
    calculator.parse(&parsed, expression, evaluation.parse_options);
    if (unit_conversion) calculator.parse(&target, target_text, evaluation.parse_options);
    if (!complete_delimiters(input) ||
        (unfinished.isFunction() && unfinished.function()->minargs() != 0))
        result.syntax |= RUNIX_SYNTAX_INCOMPLETE;
    if (stopped()) return;
    size_t count = 0;
    if (!printable(parsed, count)) { result.outcome = RUNIX_INPUT_LIMIT; return; }
    count = 0;
    if (!policy.validate(parsed, count)) { result.outcome = RUNIX_UNSAFE; return; }
    if (unit_conversion) {
        count = 0;
        if (!printable(target, count)) { result.outcome = RUNIX_INPUT_LIMIT; return; }
        count = 0;
        if (!policy.validate(target, count)) { result.outcome = RUNIX_UNSAFE; return; }
        evaluation.auto_post_conversion = POST_CONVERSION_NONE;
    }
    const bool explicit_operator = explicit_math_operator(expression);
    inspect_syntax(parsed, result.syntax, explicit_operator);
    if (!target_text.empty()) result.syntax |= RUNIX_SYNTAX_CONVERSION;
    if (unit_conversion) inspect_syntax(target, result.syntax, false);
    for (auto *message = calculator.message(); message; message = calculator.nextMessage()) {
        if (result.diagnostic_count >= 32) { result.outcome = RUNIX_OUTPUT_LIMIT; return; }
        diagnostic(result, message->c_message(), message->category(),
                   MESSAGE_STAGE_PARSING, message->type());
        if (message->type() == MESSAGE_ERROR) result.outcome = RUNIX_INVALID;
        if (message->type() >= MESSAGE_WARNING) result.syntax |= RUNIX_SYNTAX_REPAIRED;
    }
    if (result.outcome != RUNIX_OK) return;

    auto answer = calculator.calculate(parsed, evaluation);
    if (stopped()) return;
    if (unit_conversion) {
        // This native conversion helper preserves target prefixes/composite units.
        // Its repeated parse sees the same immutable, already validated target.
        answer = calculator.convert(answer, target_text, evaluation);
    }
    if (stopped()) return;
    if (answer.isUndefined() && (result.syntax & RUNIX_SYNTAX_CURRENCY))
        result.syntax |= RUNIX_SYNTAX_MISSING_RATES;
    if (answer.isUndefined() || answer.isAborted()) { result.outcome = RUNIX_INVALID; return; }
    count = 0;
    if (!printable(answer, count)) { result.outcome = RUNIX_OUTPUT_LIMIT; return; }
    if ((result.syntax & RUNIX_SYNTAX_CURRENCY) &&
        ((unit_conversion && target.isUnit() && target.unit()->isCurrency() &&
          contains_currency(answer, target.unit())) || answer.containsType(STRUCT_UNDEFINED)))
        result.syntax |= RUNIX_SYNTAX_MISSING_RATES;
    if (base && (!answer.isNumber() || !answer.number().isReal() ||
                 answer.number().includesInfinity())) {
        result.outcome = RUNIX_INVALID;
        return;
    }
    if (base && !base_output_bounded(answer.number(), base)) {
        result.outcome = RUNIX_OUTPUT_LIMIT;
        return;
    }

    bool approximate = answer.isApproximate();
    PrintOptions print;
    print.base = base ? base : 10;
    print.base_display = BASE_DISPLAY_NONE;
    print.twos_complement = false;
    print.hexadecimal_twos_complement = false;
    if (base) print.min_exp = EXP_NONE;
    print.decimalpoint_sign = base ? "." : decimal_point;
    print.comma_sign = base ? "," : argument_separator;
    print.interval_display = INTERVAL_DISPLAY_SIGNIFICANT_DIGITS;
    print.digit_grouping = DIGIT_GROUPING_NONE;
    print.use_reference_names = true;
    print.number_fraction_format = approximate ? FRACTION_DECIMAL : FRACTION_FRACTIONAL;
    print.is_approximate = &approximate;
    // Formatting is synchronous inside the original control scope; Calculator::print
    // would restart control and erase cancellation/the remaining deadline.
    if (!base) answer.format(print);
    if (stopped()) return;
    count = 0;
    if (!printable(answer, count)) { result.outcome = RUNIX_OUTPUT_LIMIT; return; }
    size_t rendered_bytes = 0;
    if (!base && !presentation.render(answer, print, rendered_bytes)) {
        result.outcome = RUNIX_OUTPUT_LIMIT;
        return;
    }
    print.preserve_format = rendered_bytes != 0;
    print.allow_non_usable = rendered_bytes != 0;
    auto text = base ? answer.number().print(print) : answer.print(print);
    if (base) text += " (base " + std::to_string(base) + ")";
    if (stopped()) return;
    if (text.size() > payload_limit) { result.outcome = RUNIX_OUTPUT_LIMIT; return; }
    print.is_approximate = nullptr;
    print.allow_non_usable = false;
    print.decimalpoint_sign = ".";
    print.comma_sign = ",";
    print.base = 10;
    print.min_exp = EXP_PRECISION;
    print.preserve_format = true;
    const auto display = parsed.print(print);
    std::string target_display;
    if (base) target_display = " to base " + std::to_string(base);
    else if (unit_conversion) target_display = " to " + target.print(print);
    if (text.size() + display.size() + target_display.size() > payload_limit) {
        result.outcome = RUNIX_OUTPUT_LIMIT;
        return;
    }
    result.answer = owned(text);
    result.expression = owned(display + target_display);
    result.approximate = approximate;
}

void collect_messages(runix_calculator_result &result) {
    size_t bytes = (result.answer ? std::strlen(result.answer) : 0) +
        (result.expression ? std::strlen(result.expression) : 0);
    for (uint32_t i = 0; i < result.diagnostic_count; ++i)
        bytes += std::strlen(result.diagnostics[i].message);
    for (auto *message = instance_owner->message(); message; message = instance_owner->nextMessage()) {
        bytes += std::strlen(message->c_message());
        if (bytes > payload_limit || result.diagnostic_count >= 32) {
            result.outcome = RUNIX_OUTPUT_LIMIT;
            break;
        }
        diagnostic(result, message->c_message(), message->category(), message->stage(), message->type());
        if (message->type() == MESSAGE_ERROR && result.outcome == RUNIX_OK) result.outcome = RUNIX_INVALID;
    }
    if (bytes > payload_limit) result.outcome = RUNIX_OUTPUT_LIMIT;
    instance_owner->clearMessages();
}
}

extern "C" uint32_t runix_calculator_abi(void) { return 5; }

extern "C" const char *runix_calculator_version(void) {
    return RUNIX_VERSION_PART(QALCULATE_MAJOR_VERSION) "."
        RUNIX_VERSION_PART(QALCULATE_MINOR_VERSION) "."
        RUNIX_VERSION_PART(QALCULATE_MICRO_VERSION);
}

extern "C" int runix_calculator_open(const runix_calculator_print_options *options, char **error) {
    if (QALCULATE_MAJOR_VERSION != 5) {
        set_error(error, "unsupported libqalculate major version");
        return 2;
    }
    try {
        if (instance_owner) return 0;
        auto instance = std::make_unique<Calculator>();
		decimal_point = options && options->decimal_point && *options->decimal_point
			? options->decimal_point : ".";
		argument_separator = options && options->argument_separator && *options->argument_separator
			? options->argument_separator : ",";
        presentation.configure(options);
        instance->setPrecision(16);
        instance->setExchangeRatesWarningEnabled(false);
        instance->loadExchangeRates(); // Local data only, before currency definitions.
        if (!instance->loadGlobalDefinitions()) {
            set_error(error, "libqalculate could not load system global definitions");
            return 3;
        }
        disable_parse_time_latex(*instance);
        bound_random_samples(*instance);
        guard_date_arguments(*instance);
        policy.build(*instance);
        instance_owner = std::move(instance);
        poisoned = false;
        return 0;
    } catch (const std::exception &exception) {
        set_error(error, exception.what());
        return 1;
    } catch (...) {
        set_error(error, "libqalculate initialization failed with an unknown error");
        return 1;
    }
}

extern "C" void runix_calculator_begin(uint64_t token) {
    try {
        std::lock_guard<std::mutex> lock(control_mutex);
        if (!instance_owner || poisoned) return;
        instance_owner->clearMessages();
        instance_owner->resetExchangeRatesUsed();
        instance_owner->setPrecision(16);
        cancelled = false;
        deadline = std::chrono::steady_clock::now() + std::chrono::milliseconds(150);
        instance_owner->startControl(150);
        active_token = token;
    } catch (...) {}
}

extern "C" void runix_calculator_cancel(uint64_t token) {
    try {
        std::lock_guard<std::mutex> lock(control_mutex);
        if (!active_token || active_token != token) return;
        cancelled = true;
        // Synchronous work never sets busy(), so abort cannot force-terminate a
        // library thread. Fail closed if that invariant changes in upstream code.
        if (!instance_owner->abort()) poisoned = true;
    } catch (...) { poisoned = true; }
}

extern "C" void runix_calculator_evaluate(uint64_t token, const char *input,
                                          runix_calculator_result *result) {
    *result = {};
    result->outcome = RUNIX_UNAVAILABLE;
    try {
        if (!instance_owner) return;
        if (poisoned) throw std::runtime_error("The calculator must be reopened after native abort failure.");
        result->diagnostics = static_cast<runix_calculator_diagnostic *>(
            std::calloc(32, sizeof(runix_calculator_diagnostic)));
        if (!result->diagnostics) throw std::bad_alloc();
        result->outcome = RUNIX_OK;
        evaluate_expression(input, *result);
        collect_messages(*result);
        const int used = instance_owner->exchangeRatesUsed();
        result->currency_used = used != 0;
        if (used) {
            result->sources = static_cast<runix_calculator_currency_source *>(
                std::calloc(4, sizeof(runix_calculator_currency_source)));
            if (!result->sources) throw std::bad_alloc();
            // Normal tracking selects one source (or 5 for 3+4). The internal
            // toggle exposes combined bits but folds BYN into bit 4; retain the
            // normal value to distinguish sources 3 and 4.
            instance_owner->setExchangeRatesUsed(-100);
            const int mask = instance_owner->exchangeRatesUsed();
            for (int index = 1; index <= 4; ++index) {
                const bool selected = index < 3 ? (mask & (1 << (index - 1))) != 0 :
                    index == 3 ? (mask & 4) && (used == 3 || used == 5) : used >= 4;
				if (selected) result->sources[result->source_count++] =
					runix_calculator_currency_source{index, instance_owner->getExchangeRatesTime(index)};
			}
        }
    } catch (...) { result->outcome = RUNIX_INTERNAL; }
    try {
        std::lock_guard<std::mutex> lock(control_mutex);
        if (active_token == token) {
            if (cancelled) result->outcome = RUNIX_CANCELLED;
            else if (stopped()) result->outcome = RUNIX_TIMEOUT;
            if (poisoned) result->outcome = RUNIX_UNAVAILABLE;
            instance_owner->stopControl();
            active_token = 0;
        }
    } catch (...) { result->outcome = RUNIX_INTERNAL; }
    if (result->outcome != RUNIX_OK) {
        std::free(result->answer); result->answer = nullptr;
        std::free(result->expression); result->expression = nullptr;
        if (result->outcome == RUNIX_OUTPUT_LIMIT) {
            for (uint32_t i = 0; i < result->diagnostic_count; ++i) std::free(result->diagnostics[i].message);
            result->diagnostic_count = 0;
        }
        if (result->diagnostic_count == 0 && result->diagnostics) {
            const char *message = "The calculation could not be completed.";
            switch (result->outcome) {
            case RUNIX_UNSAFE: message = "This operation is not allowed in read-only calculations."; break;
            case RUNIX_TIMEOUT: message = "The calculation took too long."; break;
            case RUNIX_CANCELLED: message = "The calculation was cancelled."; break;
            case RUNIX_INPUT_LIMIT: message = "The expression exceeds the interactive input limit."; break;
            case RUNIX_OUTPUT_LIMIT: message = "The complete result exceeds the output limit."; break;
            case RUNIX_UNAVAILABLE: message = "Close and reopen the calculator runtime before trying again."; break;
            default: break;
            }
            try { diagnostic(*result, message, -1, MESSAGE_STAGE_UNSET, MESSAGE_ERROR); } catch (...) {}
        }
    }
}

extern "C" void runix_calculator_result_release(runix_calculator_result *result) {
    std::free(result->expression);
    std::free(result->answer);
    for (uint32_t i = 0; i < result->diagnostic_count; ++i) std::free(result->diagnostics[i].message);
    std::free(result->diagnostics);
    std::free(result->sources);
    *result = {};
}

extern "C" void runix_calculator_release(char *message) { std::free(message); }
extern "C" int runix_calculator_currency_sources(
    runix_calculator_currency_source_info *sources, uint32_t capacity, uint32_t *count) {
    if (!sources || !count || !instance_owner || capacity < 4) return 1;
    *count = 0;
    try {
        for (int index = 1; index <= 4; ++index) {
            auto url = instance_owner->getExchangeRatesUrl(index);
            // The legacy spot endpoint can return USD despite its currency query.
            if (index == 2 && url == "https://api.coinbase.com/v2/prices/spot?currency=EUR") {
                url = "https://api.coinbase.com/v2/prices/BTC-EUR/spot";
            }
            const auto path = instance_owner->getExchangeRatesFileName(index);
            if (url.empty() || path.empty()) continue;
            auto &source = sources[(*count)++];
            source.index = index;
            source.timestamp = instance_owner->getExchangeRatesTime(index);
            source.url = owned(url);
            source.path = owned(path);
        }
        return 0;
    } catch (...) {
        runix_calculator_currency_sources_release(sources, *count);
        *count = 0;
        return 1;
    }
}

extern "C" void runix_calculator_currency_sources_release(
    runix_calculator_currency_source_info *sources, uint32_t count) {
    for (uint32_t i = 0; i < count; ++i) {
        std::free(sources[i].url);
        std::free(sources[i].path);
        sources[i] = {};
    }
}

extern "C" int runix_calculator_reload_currency_rates(void) {
    try {
        if (!instance_owner || active_token) return 1;
        if (!instance_owner->loadExchangeRates()) return 1;
        policy.build(*instance_owner);
        return 0;
    } catch (...) { return 1; }
}


extern "C" void runix_calculator_close(void) {
    try {
        std::lock_guard<std::mutex> lock(control_mutex);
        instance_owner.reset();
        active_token = 0;
    } catch (...) {}
}
