#ifndef RUNIX_CALCULATOR_BRIDGE_H
#define RUNIX_CALCULATOR_BRIDGE_H

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

#if defined(__GNUC__)
#define RUNIX_CALCULATOR_API __attribute__((visibility("default")))
#else
#define RUNIX_CALCULATOR_API
#endif

enum runix_calculator_outcome {
    RUNIX_OK, RUNIX_INVALID, RUNIX_UNSAFE, RUNIX_TIMEOUT, RUNIX_CANCELLED,
    RUNIX_INPUT_LIMIT, RUNIX_OUTPUT_LIMIT, RUNIX_UNAVAILABLE, RUNIX_INTERNAL
};

enum runix_calculator_syntax {
    RUNIX_SYNTAX_OPERATION = 1, RUNIX_SYNTAX_FUNCTION = 2,
    RUNIX_SYNTAX_CONVERSION = 4, RUNIX_SYNTAX_VECTOR = 8,
    RUNIX_SYNTAX_UNKNOWN_WORD = 16, RUNIX_SYNTAX_INCOMPLETE = 32,
    RUNIX_SYNTAX_REPAIRED = 64, RUNIX_SYNTAX_CURRENCY = 128,
    RUNIX_SYNTAX_MISSING_RATES = 256
};

typedef struct {
    char *message;
    int category;
    int stage;
    int severity; /* libqalculate: information=0, warning=1, error=2. */
} runix_calculator_diagnostic;

typedef struct {
    int index;
    int64_t timestamp;
} runix_calculator_currency_source;
typedef struct {
    int index;
    int64_t timestamp;
    char *url;
    char *path;
} runix_calculator_currency_source_info;


RUNIX_CALCULATOR_API int runix_calculator_currency_sources(
    runix_calculator_currency_source_info *sources, uint32_t capacity, uint32_t *count);
RUNIX_CALCULATOR_API int runix_calculator_reload_currency_rates(void);
RUNIX_CALCULATOR_API void runix_calculator_currency_sources_release(
    runix_calculator_currency_source_info *sources, uint32_t count);


typedef struct {
    int outcome;
    int approximate;
    int currency_used;
    uint32_t syntax;
    char *expression;
    char *answer;
    runix_calculator_diagnostic *diagnostics;
    uint32_t diagnostic_count;
    runix_calculator_currency_source *sources;
    uint32_t source_count;
} runix_calculator_result;

typedef struct {
    const char *decimal_point;
    const char *argument_separator;
    const char *zero_digit;
    const char *time_locale;
    const char *monetary_decimal_point;
    const char *monetary_zero_digit;
} runix_calculator_print_options;

/* Ordinary calls are serialized by the host. begin starts the shared 150 ms
 * control window. cancel alone may run concurrently, scoped to that token.
 * evaluate always finishes control before returning; the host joins cancel
 * before releasing the module. No native worker outlives evaluate. */
RUNIX_CALCULATOR_API void runix_calculator_begin(uint64_t token);
RUNIX_CALCULATOR_API void runix_calculator_evaluate(uint64_t token, const char *input,
                                                  runix_calculator_result *result);
RUNIX_CALCULATOR_API void runix_calculator_cancel(uint64_t token);
RUNIX_CALCULATOR_API void runix_calculator_result_release(runix_calculator_result *result);

RUNIX_CALCULATOR_API uint32_t runix_calculator_abi(void);
/* Header version used at build time; libqalculate has no runtime version API. */
RUNIX_CALCULATOR_API const char *runix_calculator_version(void);
/* 0: ready, 1: initialization, 2: header version unsupported, 3: missing definitions. */
RUNIX_CALCULATOR_API int runix_calculator_open(
    const runix_calculator_print_options *options, char **error);
RUNIX_CALCULATOR_API void runix_calculator_release(char *message);
RUNIX_CALCULATOR_API void runix_calculator_close(void);

#ifdef __cplusplus
}
#endif

#endif
