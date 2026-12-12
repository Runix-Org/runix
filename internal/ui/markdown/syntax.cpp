#include "syntax.h"

#include <KSyntaxHighlighting/abstracthighlighter.h>
#include <KSyntaxHighlighting/definition.h>
#include <KSyntaxHighlighting/format.h>
#include <KSyntaxHighlighting/repository.h>
#include <KSyntaxHighlighting/state.h>
#include <KSyntaxHighlighting/theme.h>

#include <QByteArray>

#include <algorithm>
#include <cstdlib>
#include <cstring>
#include <vector>

namespace {
struct StyledRange {
    int start;
    int length;
    QColor color;
    bool bold;
    bool italic;
};

class HTMLHighlighter final : public KSyntaxHighlighting::AbstractHighlighter {
public:
    HTMLHighlighter(const QColor &foreground, const QColor &accent, const QColor &secondary,
                    const KSyntaxHighlighting::Theme &theme)
        : m_foreground(foreground), m_accent(accent), m_secondary(secondary), m_theme(theme) {}

    void clear() { m_ranges.clear(); }
    const std::vector<StyledRange> &ranges() const { return m_ranges; }
    KSyntaxHighlighting::State highlight(const QString &line, const KSyntaxHighlighting::State &state) {
        auto next = highlightLine(QStringView(line), state);
        std::sort(m_ranges.begin(), m_ranges.end(), [](const StyledRange &left, const StyledRange &right) {
            return left.start < right.start;
        });
        return next;
    }

protected:
    void applyFormat(int offset, int length, const KSyntaxHighlighting::Format &format) override {
        if (offset < 0 || length <= 0 || !format.isValid()) return;
        QColor color = m_foreground;
        switch (format.textStyle()) {
        case KSyntaxHighlighting::Theme::Keyword:
        case KSyntaxHighlighting::Theme::ControlFlow:
        case KSyntaxHighlighting::Theme::DataType:
        case KSyntaxHighlighting::Theme::Preprocessor:
        case KSyntaxHighlighting::Theme::Function:
            color = m_accent;
            break;
        case KSyntaxHighlighting::Theme::String:
        case KSyntaxHighlighting::Theme::Char:
        case KSyntaxHighlighting::Theme::SpecialChar:
        case KSyntaxHighlighting::Theme::VerbatimString:
        case KSyntaxHighlighting::Theme::SpecialString:
        case KSyntaxHighlighting::Theme::Comment:
        case KSyntaxHighlighting::Theme::Documentation:
            color = m_secondary;
            break;
        default:
            if (format.hasTextColor(m_theme)) color = format.textColor(m_theme);
            break;
        }
        if (!color.isValid()) color = m_foreground;
        m_ranges.push_back({offset, length, color, format.isBold(m_theme), format.isItalic(m_theme)});
    }

private:
    QColor m_foreground;
    QColor m_accent;
    QColor m_secondary;
    KSyntaxHighlighting::Theme m_theme;
    std::vector<StyledRange> m_ranges;
};

KSyntaxHighlighting::Repository &repository() {
    static KSyntaxHighlighting::Repository instance;
    return instance;
}

KSyntaxHighlighting::Definition grammar(const QString &language) {
    const auto name = language.trimmed().section(QLatin1Char(' '), 0, 0).toLower();
    if (name.isEmpty() || name.size() > 64) return {};
    auto definition = repository().definitionForName(name);
    if (!definition.isValid()) {
        for (const auto &candidate : repository().definitions()) {
            if (candidate.name().compare(name, Qt::CaseInsensitive) == 0) return candidate;
        }
        if (name == "js" || name == "ts" || name == "py" || name == "sh" || name == "cpp")
            return repository().definitionForFileName(QStringLiteral("file.") + name);
    }
    return definition;
}

struct FenceData final : QTextBlockUserData {
    KSyntaxHighlighting::Definition definition;
    KSyntaxHighlighting::State state;
};

QString styled(const QString &text, const StyledRange &range) {
    QString output = QStringLiteral("<span style=\"color:") + range.color.name(QColor::HexRgb) + QLatin1Char(';');
    if (range.bold) output += QStringLiteral("font-weight:700;");
    if (range.italic) output += QStringLiteral("font-style:italic;");
    output += QStringLiteral("\">") + text.toHtmlEscaped() + QStringLiteral("</span>");
    return output;
}

}

bool runixHighlightBlock(QTextBlock block, const QString &language, const QString &line,
                         const QTextCharFormat &base, const QColor &accent, const QColor &secondary,
                         const std::function<void(int, int, const QTextCharFormat &)> &apply) {
    const auto *previous = dynamic_cast<FenceData *>(block.previous().userData());
    auto *data = new FenceData;
    if (!language.isNull()) data->definition = grammar(language);
    else if (previous && previous->definition.isValid()) {
        data->definition = previous->definition;
        const auto foreground = base.foreground().color();
        const auto theme = repository().defaultTheme(foreground.lightnessF() > 0.5
            ? KSyntaxHighlighting::Repository::DarkTheme : KSyntaxHighlighting::Repository::LightTheme);
        HTMLHighlighter highlighter(foreground, accent, secondary, theme);
        highlighter.setDefinition(data->definition);
        highlighter.setTheme(theme);
        data->state = highlighter.highlight(line, previous->state);
        for (const auto &range : highlighter.ranges()) {
            auto format = base;
            format.setForeground(range.color);
            if (range.bold) format.setFontWeight(QFont::Bold);
            if (range.italic) format.setFontItalic(true);
            apply(range.start, range.length, format);
        }
    }
    const auto *old = dynamic_cast<FenceData *>(block.userData());
    const bool changed = !old || old->definition.name() != data->definition.name() || old->state != data->state;
    block.setUserData(data);
    return changed;
}

QString runixHighlightCode(const QString &language, const QString &code, const QColor &foreground,
                           const QColor &accent, const QColor &secondary) {
    if (code.isEmpty()) return {};
    const auto definition = grammar(language);
    const QColor base = foreground.isValid() ? foreground : QColor(Qt::black);
    const QColor highlight = accent.isValid() ? accent : base;
    const QColor muted = secondary.isValid() ? secondary : base;
    const auto theme = repository().defaultTheme(base.lightnessF() > 0.5
        ? KSyntaxHighlighting::Repository::DarkTheme : KSyntaxHighlighting::Repository::LightTheme);
    if (!definition.isValid()) return code.toHtmlEscaped();

    HTMLHighlighter highlighter(base, highlight, muted, theme);
    highlighter.setDefinition(definition);
    highlighter.setTheme(theme);
    KSyntaxHighlighting::State state;
    QString output;
    const QStringList lines = code.split(QLatin1Char('\n'), Qt::KeepEmptyParts);
    for (qsizetype index = 0; index < lines.size(); ++index) {
        const QString &line = lines.at(index);
        highlighter.clear();
        state = highlighter.highlight(line, state);
        const auto &ranges = highlighter.ranges();
        int cursor = 0;
        for (const auto &range : ranges) {
            const int start = std::clamp(range.start, cursor, static_cast<int>(line.size()));
            const int end = std::clamp(range.start + range.length, start, static_cast<int>(line.size()));
            if (start > cursor) output += line.mid(cursor, start - cursor).toHtmlEscaped();
            if (end > start) output += styled(line.mid(start, end - start), range);
            cursor = end;
        }
        if (cursor < line.size()) output += line.mid(cursor).toHtmlEscaped();
        if (index + 1 < lines.size()) output += QLatin1Char('\n');
    }
    return output;
}

extern "C" char *runix_markdown_highlight_code(const char *language, const char *code,
                                                const char *foreground, const char *accent,
                                                const char *secondary) {
    const QString result = runixHighlightCode(
        QString::fromUtf8(language ? language : ""), QString::fromUtf8(code ? code : ""),
        QColor(QString::fromUtf8(foreground ? foreground : "")),
        QColor(QString::fromUtf8(accent ? accent : "")),
        QColor(QString::fromUtf8(secondary ? secondary : "")));
    const QByteArray utf8 = result.toUtf8();
    auto *output = static_cast<char *>(std::malloc(static_cast<size_t>(utf8.size()) + 1));
    if (!output) return nullptr;
    std::memcpy(output, utf8.constData(), static_cast<size_t>(utf8.size()));
    output[utf8.size()] = '\0';
    return output;
}

extern "C" void runix_markdown_free(char *value) {
    std::free(value);
}
