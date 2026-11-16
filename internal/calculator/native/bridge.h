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
    int outcome;
    int approximate;
    int currency_used;
    char *expression;
    char *answer;
    runix_calculator_diagnostic *diagnostics;
    uint32_t diagnostic_count;
    runix_calculator_currency_source *sources;
    uint32_t source_count;
} runix_calculator_result;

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
RUNIX_CALCULATOR_API int runix_calculator_open(char **error);
RUNIX_CALCULATOR_API void runix_calculator_release(char *message);
RUNIX_CALCULATOR_API void runix_calculator_close(void);

#ifdef __cplusplus
}
#endif

#endif
