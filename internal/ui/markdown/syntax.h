#pragma once

#include <QColor>
#include <QString>
#include <QTextBlock>
#include <QTextCharFormat>
#include <functional>

// Return whether the outgoing grammar state changed, so Qt can invalidate the next line.
bool runixHighlightBlock(QTextBlock block, const QString &language, const QString &line,
                         const QTextCharFormat &base, const QColor &accent, const QColor &secondary,
                         const std::function<void(int, int, const QTextCharFormat &)> &apply);

QString runixHighlightCode(const QString &language, const QString &code, const QColor &foreground,
                           const QColor &accent, const QColor &secondary);

extern "C" char *runix_markdown_highlight_code(const char *language, const char *code,
                                                const char *foreground, const char *accent,
                                                const char *secondary);
extern "C" void runix_markdown_free(char *value);
