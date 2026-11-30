#pragma once
#include <stdint.h>
#ifdef __cplusplus
extern "C" {
#endif
void *runix_hotkey_new(uintptr_t handle);
void runix_hotkey_delete(void *value);
int runix_hotkey_bind(void *value, uint64_t id, uint32_t keysym, uint32_t modifiers, const char *description);
void runix_hotkey_close(void *value, uint64_t id);
void runix_hotkey_select(void *value, uint64_t id);
uint32_t runix_hotkey_symbol(void *value, uint32_t scan);
void runix_hotkey_activate(void *value, uint32_t serial);
#ifdef __cplusplus
}
#endif
