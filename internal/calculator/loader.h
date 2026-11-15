#ifndef RUNIX_CALCULATOR_LOADER_H
#define RUNIX_CALCULATOR_LOADER_H

typedef struct runix_calculator_module runix_calculator_module;
/* Loader-owned messages must be released with runix_loader_release. */
int runix_loader_open(const char *path, runix_calculator_module **module, char **error);
const char *runix_loader_version(runix_calculator_module *module);
void runix_loader_close(runix_calculator_module *module);
void runix_loader_release(char *message);

#endif
