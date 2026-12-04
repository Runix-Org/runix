#pragma once
#include <stdint.h>
#ifdef __cplusplus
extern "C" {
#endif
void *runix_hotkey_new(uintptr_t handle);
void runix_hotkey_delete(void *value);
int runix_hotkey_status(void *value);
void runix_hotkey_retire(void *value);
int runix_hotkey_bind(void *value, uint64_t id, uint32_t keysym, uint32_t modifiers, const char *description);
int runix_hotkey_reconfigure(void *value, uint64_t id, uint32_t keysym, uint32_t modifiers, const char *description);
void runix_hotkey_close(void *value, uint64_t id);
void runix_hotkey_select(void *value, uint64_t id);
uint32_t runix_hotkey_symbol(void *value, uint32_t scan);
int runix_hotkey_activation_prepare(void *value, uint64_t id, uint32_t serial, const char *app_id);
int runix_hotkey_activation_external(void *value, uint64_t id, const char *token);
int runix_hotkey_activation_target(void *value, uint64_t id, const char *object_name);
void runix_hotkey_activation_cancel(void *value, uint64_t id);
int runixHotkeyActivationCurrent(uintptr_t handle, uint64_t id);
#ifdef __cplusplus
}
#endif
