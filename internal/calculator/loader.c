#include "loader.h"
#include <dlfcn.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

struct runix_calculator_module {
    void *handle;
    const char *(*version)(void);
    void (*close)(void);
    void (*begin)(uint64_t);
    void (*evaluate)(uint64_t, const char *, runix_calculator_result *);
    void (*cancel)(uint64_t);
    void (*result_release)(runix_calculator_result *);
    void (*currency_sources_release)(runix_calculator_currency_source_info *, uint32_t);
    int (*currency_sources)(runix_calculator_currency_source_info *, uint32_t, uint32_t *);
    int (*reload_currency_rates)(void);
};

static int fail(char **error, int status, const char *message) {
    *error = strdup(message ? message : "Native calculator failed without details.");
    return status;
}

int runix_loader_open(const char *path, const runix_calculator_print_options *options,
                      runix_calculator_module **module, char **error) {
    *module = NULL;
    *error = NULL;
    void *handle = dlopen(path, RTLD_NOW | RTLD_LOCAL);
    if (!handle) return fail(error, 1, dlerror());

    uint32_t (*abi)(void) = (uint32_t (*)(void))dlsym(handle, "runix_calculator_abi");
    const char *(*version)(void) = (const char *(*)(void))dlsym(handle, "runix_calculator_version");
    int (*open)(const runix_calculator_print_options *, char **) =
        (int (*)(const runix_calculator_print_options *, char **))dlsym(handle, "runix_calculator_open");
    void (*close)(void) = (void (*)(void))dlsym(handle, "runix_calculator_close");
    void (*release)(char *) = (void (*)(char *))dlsym(handle, "runix_calculator_release");
    if (!abi || !version || !open || !close || !release) {
        dlclose(handle);
        return fail(error, 2, "The calculator bridge is missing required ABI symbols. Rebuild runix.");
    }
    if (abi() != 5) {
        dlclose(handle);
        return fail(error, 2, "The calculator bridge ABI is not supported. Rebuild runix.");
    }
    runix_calculator_module *loaded = calloc(1, sizeof(*loaded));
    if (!loaded) {
        dlclose(handle);
        return fail(error, 3, "Not enough memory to load the calculator bridge.");
    }
    char *native_error = NULL;
    int status = open(options, &native_error);
    if (status != 0) {
        int result = fail(error, status == 2 ? 4 : status == 3 ? 5 : 3, native_error);
        release(native_error);
        free(loaded);
        dlclose(handle);
        return result;
    }
    release(native_error);
    loaded->begin = (void (*)(uint64_t))dlsym(handle, "runix_calculator_begin");
    loaded->evaluate = (void (*)(uint64_t, const char *, runix_calculator_result *))
        dlsym(handle, "runix_calculator_evaluate");
    loaded->cancel = (void (*)(uint64_t))dlsym(handle, "runix_calculator_cancel");
    loaded->result_release = (void (*)(runix_calculator_result *))
        dlsym(handle, "runix_calculator_result_release");
    loaded->currency_sources = (int (*)(runix_calculator_currency_source_info *, uint32_t, uint32_t *))
        dlsym(handle, "runix_calculator_currency_sources");
    loaded->currency_sources_release = (void (*)(runix_calculator_currency_source_info *, uint32_t))
        dlsym(handle, "runix_calculator_currency_sources_release");
    loaded->reload_currency_rates = (int (*)(void))dlsym(handle, "runix_calculator_reload_currency_rates");
    if (!loaded->currency_sources || !loaded->currency_sources_release || !loaded->reload_currency_rates) {
        close();
        free(loaded);
        dlclose(handle);
        return fail(error, 2, "The calculator bridge is missing currency symbols. Rebuild runix.");
    }
    if (!loaded->begin || !loaded->evaluate || !loaded->cancel || !loaded->result_release) {
        close();
        free(loaded);
        dlclose(handle);
        return fail(error, 2, "The calculator bridge is missing evaluation symbols. Rebuild runix.");
    }
    loaded->handle = handle;
    loaded->version = version;
    loaded->close = close;
    *module = loaded;
    return 0;
}

const char *runix_loader_version(runix_calculator_module *module) {
    return module->version();
}

void runix_loader_begin(runix_calculator_module *module, uint64_t token) {
    module->begin(token);
}

void runix_loader_evaluate(runix_calculator_module *module, uint64_t token,
                           const char *input, runix_calculator_result *result) {
    module->evaluate(token, input, result);
}

void runix_loader_cancel(runix_calculator_module *module, uint64_t token) {
    module->cancel(token);
}

void runix_loader_result_release(runix_calculator_module *module, runix_calculator_result *result) {
    module->result_release(result);
}
int runix_loader_currency_sources(runix_calculator_module *module,
    runix_calculator_currency_source_info *sources, uint32_t capacity, uint32_t *count) {
    return module->currency_sources(sources, capacity, count);
}

int runix_loader_reload_currency_rates(runix_calculator_module *module) {
    return module->reload_currency_rates();
}

void runix_loader_currency_sources_release(runix_calculator_module *module,
    runix_calculator_currency_source_info *sources, uint32_t count) {
    module->currency_sources_release(sources, count);
}

void runix_loader_close(runix_calculator_module *module) {
    if (!module) return;
    module->close();
    dlclose(module->handle);
    free(module);
}

void runix_loader_release(char *message) {
    free(message);
}
