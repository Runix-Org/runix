#pragma once
#include <stdint.h>
#ifdef __cplusplus
extern "C" {
#endif
uintptr_t runix_hotkey_dialog_begin(uintptr_t handle);
void runix_hotkey_dialog_cancel(uintptr_t token);
void runix_hotkey_dialog_release(uintptr_t token);
#ifdef __cplusplus
}
#endif
