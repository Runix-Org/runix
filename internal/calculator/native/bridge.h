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
