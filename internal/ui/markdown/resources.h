#pragma once
#ifdef __cplusplus
extern "C" {
#endif

typedef struct {
    char token[64];
    int width;
    int height;
} RunixMarkdownResource;

int runix_markdown_resources_install(void *engine);
int runix_markdown_resource_put(void *engine, const char *owner, const char *attachment,
								const char *token, void *image, int naturalWidth, int naturalHeight);
RunixMarkdownResource runix_markdown_resource_find(void *engine, const char *owner, const char *attachment);
void runix_markdown_resources_clear(void *engine, const char *owner);
long long runix_markdown_resources_bytes(void *engine);

#ifdef __cplusplus
}
#endif
