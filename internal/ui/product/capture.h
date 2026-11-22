#pragma once

#include <stdint.h>

#ifdef __cplusplus
extern "C" {
#endif

void *runix_capture_new(uintptr_t handle);
// Borrowed current QWindow identity; valid only while the owning product window lives.
void *runix_capture_focus_window(void);
// Returns false unless a focused native Wayland surface and inhibitor are available.
int runix_capture_start(void *capture);
void runix_capture_stop(void *capture);
void runix_capture_delete(void *capture);

#ifdef __cplusplus
}
#endif
