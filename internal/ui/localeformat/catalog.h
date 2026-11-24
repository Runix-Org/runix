#ifndef RUNIX_LOCALE_CATALOG_H
#define RUNIX_LOCALE_CATALOG_H

#include <stddef.h>
#include <stdlib.h>

#ifdef __cplusplus
extern "C" {
#endif
// The caller owns the returned UTF-8 JSON buffer and releases it with free().
char *runix_locale_catalog(size_t *size);
#ifdef __cplusplus
}
#endif
#endif
