#include "bridge.h"

#include <libqalculate/Calculator.h>
#include <libqalculate/includes.h>

// libqalculate wraps its numeric version macros in parentheses.
#define RUNIX_STRINGIFY_VALUE(value) #value
#define RUNIX_STRINGIFY(value) RUNIX_STRINGIFY_VALUE(value)
#define RUNIX_UNPAREN(...) __VA_ARGS__
#define RUNIX_VERSION_PART(value) RUNIX_STRINGIFY(RUNIX_UNPAREN value)

#include <cstdlib>
#include <cstring>
#include <memory>
#include <new>

namespace {
std::unique_ptr<Calculator> instance_owner;

void set_error(char **error, const char *message) noexcept {
    if (error == nullptr) return;
    *error = nullptr;
    try {
        const auto length = std::strlen(message);
        auto *copy = static_cast<char *>(std::malloc(length + 1));
        if (copy != nullptr) {
            std::memcpy(copy, message, length + 1);
            *error = copy;
        }
    } catch (...) {
    }
}
}

extern "C" uint32_t runix_calculator_abi(void) {
    try { return 1; } catch (...) { return 0; }
}

extern "C" const char *runix_calculator_version(void) {
    return RUNIX_VERSION_PART(QALCULATE_MAJOR_VERSION) "."
        RUNIX_VERSION_PART(QALCULATE_MINOR_VERSION) "."
        RUNIX_VERSION_PART(QALCULATE_MICRO_VERSION);
}

extern "C" int runix_calculator_open(char **error) {
    if (QALCULATE_MAJOR_VERSION != 5) {
        set_error(error, "unsupported libqalculate major version");
        return 2;
    }
    try {
        if (instance_owner) return 0;
        auto instance = std::make_unique<Calculator>();
        if (!instance->loadGlobalDefinitions()) {
            set_error(error, "libqalculate could not load system global definitions");
            return 3;
        }
        instance_owner = std::move(instance);
        return 0;
    } catch (const std::exception &exception) {
        set_error(error, exception.what());
        return 1;
    } catch (...) {
        set_error(error, "libqalculate initialization failed with an unknown error");
        return 1;
    }
}

extern "C" void runix_calculator_release(char *message) {
    try { std::free(message); } catch (...) {}
}

extern "C" void runix_calculator_close(void) {
    try { instance_owner.reset(); } catch (...) {}
}
