#ifndef RUNIX_CALCULATOR_LOADER_H
#define RUNIX_CALCULATOR_LOADER_H

#include "native/bridge.h"

typedef struct runix_calculator_module runix_calculator_module;
/* Loader-owned messages must be released with runix_loader_release. */
int runix_loader_open(const char *path, const runix_calculator_print_options *options,
                      runix_calculator_module **module, char **error);
const char *runix_loader_version(runix_calculator_module *module);
void runix_loader_begin(runix_calculator_module *module, uint64_t token);
void runix_loader_evaluate(runix_calculator_module *module, uint64_t token,
                           const char *input, runix_calculator_result *result);
void runix_loader_cancel(runix_calculator_module *module, uint64_t token);
void runix_loader_result_release(runix_calculator_module *module, runix_calculator_result *result);
void runix_loader_close(runix_calculator_module *module);
int runix_loader_currency_sources(runix_calculator_module *module,
    runix_calculator_currency_source_info *sources, uint32_t capacity, uint32_t *count);
int runix_loader_reload_currency_rates(runix_calculator_module *module);
void runix_loader_currency_sources_release(runix_calculator_module *module,
    runix_calculator_currency_source_info *sources, uint32_t count);
void runix_loader_release(char *message);

#endif
