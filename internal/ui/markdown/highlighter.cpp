#include "syntax.h"
#include <QFont>
#include <QGuiApplication>
#include <QPalette>
#include <QQuickTextDocument>
#include <QSyntaxHighlighter>
#include <QTextBlock>
#include <QTextCharFormat>
#include <QTextCursor>
#include <QTextDocument>
#include <QTextLayout>
#include <QRegularExpression>
#include <QStringList>
#include <QObject>
#include <QVariant>
#include <QVariantList>

class RunixMarkdownHighlighter final : public QSyntaxHighlighter {
public:
    explicit RunixMarkdownHighlighter(QTextDocument *document, QObject *source)
        : QSyntaxHighlighter(document) {
        setObjectName(QStringLiteral("runix-markdown-highlighter"));
        setColors(source);
    }

    void setColors(QObject *source) {
        if (!source) return;
        QColor foreground = source->property("markdownForeground").value<QColor>();
        QColor accent = source->property("markdownAccent").value<QColor>();
        QColor secondary = source->property("markdownSecondary").value<QColor>();
        QColor surface = source->property("markdownSurface").value<QColor>();
        const QPalette palette = QGuiApplication::palette();
        if (!foreground.isValid()) foreground = palette.color(QPalette::Text);
        if (!accent.isValid()) accent = palette.color(QPalette::Link);
        if (!secondary.isValid()) secondary = palette.color(QPalette::Mid);
        if (!surface.isValid()) surface = palette.color(QPalette::AlternateBase);
        quoteFormat.setForeground(secondary);
        codeFormat.setForeground(foreground);
        codeFormat.setBackground(surface);
        languageFormat.setForeground(secondary);
        markerFormat.setForeground(secondary);
        listFormat.setForeground(secondary);
        tableMarkerFormat.setForeground(secondary);
        ruleFormat.setForeground(secondary);
        taskPendingFormat.setForeground(secondary);
        linkFormat.setForeground(accent);
        linkTargetFormat.setForeground(secondary);
        imageAltFormat.setForeground(foreground);
        htmlFormat.setForeground(secondary);
        htmlAttributeFormat.setForeground(accent);
        htmlValueFormat.setForeground(secondary);
        taskDoneFormat.setForeground(secondary);
        rehighlight();
    }

protected:
    void fenceState(int marker, const QString &language, const QString &line) {
        constexpr int changedBit = 1 << 29;
        const bool changed = runixHighlightBlock(currentBlock(), language, line, codeFormat,
            linkFormat.foreground().color(), markerFormat.foreground().color(),
            [this](int start, int length, const QTextCharFormat &format) { setFormat(start, length, format); });
        const int oldBit = currentBlockState() < 0 ? 0 : currentBlockState() & changedBit;
        setCurrentBlockState(marker | (changed ? oldBit ^ changedBit : oldBit));
    }

    void highlightBlock(const QString &text) override {
        const int previousState = previousBlockState() > 0 ? previousBlockState() & ~(1 << 29) : previousBlockState();
        if (currentBlock().blockNumber() >= 10000) {
            setCurrentBlockState(previousState);
            return;
        }
        if (previousState > 0) {
            const int encoded = previousState - 1;
            const QChar marker = (encoded % 2) ? QLatin1Char('~') : QLatin1Char('`');
            const int minimumLength = encoded / 2;
            const auto closing = fenceClose.match(text);
            const QString candidate = closing.captured(1);
            const bool closesFence = closing.hasMatch() && !candidate.isEmpty() &&
                candidate.at(0) == marker && candidate.size() >= minimumLength;
            if (text.size() <= 4096) {
                setFormat(0, text.size(), codeFormat);
                if (closesFence) setFormat(closing.capturedStart(1), closing.capturedLength(1), markerFormat);
            }
            if (closesFence) {
                setCurrentBlockUserData(nullptr);
                setCurrentBlockState(0);
            } else fenceState(previousState, {}, text.size() <= 4096 ? text : QString());
            return;
        }
        const auto opening = fenceOpen.match(text);
        if (opening.hasMatch()) {
            const QString marker = opening.captured(1);
            const int state = 1 + marker.size() * 2 + (marker.startsWith(QLatin1Char('~')) ? 1 : 0);
            fenceState(state, text.mid(opening.capturedEnd(1), 65).trimmed(), {});
            if (text.size() <= 4096) {
                setFormat(0, text.size(), codeFormat);
                const int markerStart = opening.capturedStart(1);
                setFormat(markerStart, marker.size(), markerFormat);
                int infoStart = markerStart + marker.size();
                while (infoStart < text.size() && text.at(infoStart).isSpace()) ++infoStart;
                if (infoStart < text.size()) setFormat(infoStart, text.size() - infoStart, languageFormat);
            }
            return;
        }
        if (text.size() > 4096) {
            setCurrentBlockState(0);
            return;
        }
        const auto separator = tableSeparator.match(text);
        if (separator.hasMatch()) {
            setCurrentBlockState(0);
            setFormat(0, text.size(), tableMarkerFormat);
            return;
        }
        setCurrentBlockState(0);
        const QTextBlock nextBlock = currentBlock().next();
        if (nextBlock.isValid() && tableSeparator.match(nextBlock.text()).hasMatch())
            setFormat(0, text.size(), tableHeaderFormat);
        if (horizontalRule.match(text).hasMatch()) {
            setFormat(0, text.size(), ruleFormat);
            return;
        }
        const auto quoteMatch = quotePrefix.match(text);
        if (quoteMatch.hasMatch()) {
            setFormat(0, text.size(), quoteFormat);
            applyCapture(quotePrefix, text, 1, markerFormat);
        }
        const auto headingMatch = heading.match(text);
        if (headingMatch.hasMatch()) {
            const int level = headingMatch.captured(1).size();
            QTextCharFormat format = headingFormat;
            const qreal scale[] = {1.55, 1.35, 1.2, 1.1, 1.0, 0.95};
            const qreal baseSize = QGuiApplication::font().pointSizeF();
            if (baseSize > 0) format.setFontPointSize(baseSize * scale[level - 1]);
            setFormat(0, text.size(), format);
            setFormat(headingMatch.capturedStart(1), headingMatch.capturedLength(1), markerFormat);
        }
        apply(link, text, linkFormat);
        applyCapture(linkText, text, 1, linkTextFormat);
        applyCapture(linkTarget, text, 1, linkTargetFormat);
        applyCapture(imageAlt, text, 1, imageAltFormat);
        applyCapture(imageTarget, text, 1, imageTargetFormat);
        apply(htmlTag, text, htmlFormat);
        applyCapture(htmlAttribute, text, 1, htmlAttributeFormat);
        applyCapture(htmlValue, text, 1, htmlValueFormat);
        apply(tablePipe, text, tableMarkerFormat);
        apply(strong, text, strongFormat);
        apply(emphasis, text, emphasisFormat);
        applyCombined(strong, emphasis, text, boldItalicFormat);
        applyCombined(emphasis, strong, text, boldItalicFormat);
        apply(tripleEmphasis, text, boldItalicFormat);
        apply(strike, text, strikeFormat);
        apply(markerSyntax, text, markerFormat);
        apply(task, text, markerFormat);
        apply(list, text, listFormat);
        const auto taskMatch = task.match(text);
        if (taskMatch.hasMatch()) {
            setFormat(taskMatch.capturedStart(0), taskMatch.capturedLength(0), markerFormat);
            setFormat(taskMatch.capturedStart(1), taskMatch.capturedLength(1),
                      taskMatch.captured(1).trimmed().isEmpty() ? taskPendingFormat : taskDoneFormat);
        }
        apply(inlineCode, text, codeFormat);
    }

private:
    void apply(const QRegularExpression &expression, const QString &text,
               const QTextCharFormat &format) {
        auto matches = expression.globalMatch(text);
        while (matches.hasNext()) {
            const auto match = matches.next();
            setFormat(match.capturedStart(), match.capturedLength(), format);
        }
    }
    void applyCombined(const QRegularExpression &outer, const QRegularExpression &inner,
                       const QString &text, const QTextCharFormat &format) {
        auto outerMatches = outer.globalMatch(text);
        while (outerMatches.hasNext()) {
            const auto outerMatch = outerMatches.next();
            auto innerMatches = inner.globalMatch(text);
            while (innerMatches.hasNext()) {
                const auto innerMatch = innerMatches.next();
                const int start = innerMatch.capturedStart();
                const int end = start + innerMatch.capturedLength();
                const int outerStart = outerMatch.capturedStart();
                const int outerEnd = outerStart + outerMatch.capturedLength();
                if (start >= outerStart && end <= outerEnd)
                    setFormat(start, innerMatch.capturedLength(), format);
            }
        }
    }

    void applyCapture(const QRegularExpression &expression, const QString &text, int capture,
                      const QTextCharFormat &format) {
        auto matches = expression.globalMatch(text);
        while (matches.hasNext()) {
            const auto match = matches.next();
            if (match.capturedLength(capture) > 0)
                setFormat(match.capturedStart(capture), match.capturedLength(capture), format);
        }
    }
    QTextCharFormat headingFormat = [] { QTextCharFormat f; f.setFontWeight(QFont::Bold); return f; }();
    QTextCharFormat strongFormat = [] { QTextCharFormat f; f.setFontWeight(QFont::Bold); return f; }();
    QTextCharFormat emphasisFormat = [] { QTextCharFormat f; f.setFontItalic(true); return f; }();
    QTextCharFormat boldItalicFormat = [] {
        QTextCharFormat f;
        f.setFontWeight(QFont::Bold);
        f.setFontItalic(true);
        return f;
    }();
    QTextCharFormat strikeFormat = [] { QTextCharFormat f; f.setFontStrikeOut(true); return f; }();
    QTextCharFormat quoteFormat = [] {
        QTextCharFormat f;
        f.setFontItalic(true);
        f.setForeground(QGuiApplication::palette().color(QPalette::Mid));
        return f;
    }();
    QTextCharFormat codeFormat = [] {
        QTextCharFormat f;
        f.setFontFamilies(QStringList{QStringLiteral("monospace")});
        const QPalette palette = QGuiApplication::palette();
        f.setForeground(palette.color(QPalette::Text));
        f.setBackground(palette.color(QPalette::AlternateBase));
        return f;
    }();
    QTextCharFormat languageFormat = [] {
        QTextCharFormat f;
        f.setFontWeight(QFont::DemiBold);
        f.setForeground(QGuiApplication::palette().color(QPalette::Mid));
        return f;
    }();
    QTextCharFormat markerFormat = [] {
        QTextCharFormat f;
        f.setFontWeight(QFont::DemiBold);
        f.setForeground(QGuiApplication::palette().color(QPalette::Mid));
        return f;
    }();
    QTextCharFormat listFormat = markerFormat;
    QTextCharFormat linkFormat = [] {
        QTextCharFormat f;
        f.setFontUnderline(true);
        f.setForeground(QGuiApplication::palette().color(QPalette::Link));
        return f;
    }();
    QTextCharFormat linkTextFormat = linkFormat;
    QTextCharFormat linkTargetFormat = [] {
        QTextCharFormat f;
        f.setForeground(QGuiApplication::palette().color(QPalette::Mid));
        return f;
    }();
    QTextCharFormat imageAltFormat = [] {
        QTextCharFormat f;
        f.setFontItalic(true);
        f.setForeground(QGuiApplication::palette().color(QPalette::Text));
        return f;
    }();
    QTextCharFormat imageTargetFormat = linkTargetFormat;
    QTextCharFormat htmlFormat = markerFormat;
    QTextCharFormat htmlAttributeFormat = linkFormat;
    QTextCharFormat htmlValueFormat = imageAltFormat;
    QTextCharFormat tableMarkerFormat = markerFormat;
    QTextCharFormat tableHeaderFormat = [] {
        QTextCharFormat f;
        f.setFontWeight(QFont::DemiBold);
        return f;
    }();
    QTextCharFormat ruleFormat = markerFormat;
    QTextCharFormat taskPendingFormat = markerFormat;
    QTextCharFormat taskDoneFormat = [] {
        QTextCharFormat f;
        f.setForeground(QGuiApplication::palette().color(QPalette::Mid));
        f.setFontStrikeOut(true);
        return f;
    }();
    const QRegularExpression heading{QStringLiteral("^\\s{0,3}(#{1,6})(?:\\s|$).*")};
    const QRegularExpression fenceOpen{QStringLiteral("^ {0,3}(`{3,}|~{3,})(?:[^`~].*)?$")};
    const QRegularExpression fenceClose{QStringLiteral("^ {0,3}(`{3,}|~{3,})\\s*$")};
    const QRegularExpression inlineCode{QStringLiteral("(?<!\\\\)(?:\\\\\\\\)*`+[^`\\n]+`+")};
    const QRegularExpression link{
        QStringLiteral("(?<!\\\\)(?:\\\\\\\\)*!?\\[[^\\]]*\\](?:\\([^\\s)]*(?:\\s+[^)]*)?\\)|\\[[^\\]]*\\])")};
    const QRegularExpression strong{
        QStringLiteral("(?<!\\\\)(?:\\\\\\\\)*(?:\\*\\*|__)(?=\\S).+?(?<=\\S)(?:\\*\\*|__)")};
    const QRegularExpression emphasis{
        QStringLiteral("(?<!\\\\)(?:\\\\\\\\)*(?<!\\*)(?:\\*(?!\\*)(?=\\S).+?(?<=\\S)(?<!\\*)\\*|_(?!_)(?=\\S).+?(?<=\\S)(?<!_)_)")};
    const QRegularExpression tripleEmphasis{
        QStringLiteral("(?<!\\\\)(?:\\\\\\\\)*(?:\\*{3}|_{3})(?=\\S).+?(?<=\\S)(?:\\*{3}|_{3})")};
    const QRegularExpression strike{QStringLiteral("(?<!\\\\)(?:\\\\\\\\)*~~(?=\\S).+?(?<=\\S)~~")};
    const QRegularExpression markerSyntax{QStringLiteral("(?<!\\\\)(?:\\\\\\\\)*(?:^|\\s)(?:#{1,6}|\\*{1,3}|_{1,3}|~~|`+)(?:\\s|$)")};
    const QRegularExpression task{QStringLiteral("^\\s*[-+*]\\s+\\[([ xX])\\]")};
    const QRegularExpression list{QStringLiteral("^\\s*(?:[-+*]|\\d+[.)])\\s+")};
    const QRegularExpression quotePrefix{QStringLiteral("^\\s*((?:>\\s*)+)")};
    const QRegularExpression horizontalRule{
        QStringLiteral("^\\s*(?:(?:\\*\\s*){3,}|(?:-\\s*){3,}|(?:_\\s*){3,})$")};
    const QRegularExpression tableSeparator{
        QStringLiteral("^\\s*\\|?\\s*:?-{3,}:?\\s*(?:\\|\\s*:?-{3,}:?\\s*)+\\|?\\s*$")};
    const QRegularExpression tablePipe{QStringLiteral("\\|")};
    const QRegularExpression linkText{
        QStringLiteral("(?<!\\\\)(?:\\\\\\\\)*\\[([^\\]]*)\\](?:\\([^)]*\\)|\\[[^]]*\\])")};
    const QRegularExpression linkTarget{
        QStringLiteral("(?<!\\\\)(?:\\\\\\\\)*\\[[^\\]]*\\]\\(([^)]*)\\)")};
    const QRegularExpression imageAlt{
        QStringLiteral("(?<!\\\\)(?:\\\\\\\\)*!\\[([^\\]]*)\\]")};
    const QRegularExpression imageTarget{
        QStringLiteral("(?<!\\\\)(?:\\\\\\\\)*!\\[[^\\]]*\\]\\(([^)]*)\\)")};
    const QRegularExpression htmlTag{QStringLiteral("</?[A-Za-z][^>]*>")};
    const QRegularExpression htmlAttribute{
        QStringLiteral("\\b([A-Za-z_:][\\w:.-]*)(?=\\s*=)")};
    const QRegularExpression htmlValue{QStringLiteral("=\\s*([\\\"'][^\\\"']*[\\\"'])")};
};

extern "C" int runix_markdown_attach(void *source) {
    auto *object = static_cast<QObject *>(source);
    if (!object) return 0;
    const QVariant property = object->property("textDocument");
    auto *quickDocument = qvariant_cast<QQuickTextDocument *>(property);
    if (!quickDocument || !quickDocument->textDocument()) return 0;
    auto *document = quickDocument->textDocument();
    for (QObject *child : document->children()) {
        if (child->objectName() == QStringLiteral("runix-markdown-highlighter")) {
            static_cast<RunixMarkdownHighlighter *>(child)->setColors(object);
            return 1;
        }
    }
    new RunixMarkdownHighlighter(document, object);
    return 1;
}

extern "C" int runix_markdown_attach_variant(void *value) {
    if (!value) return 0;
    const auto *variant = static_cast<const QVariant *>(value);
    QObject *source = variant->value<QObject *>();
    return runix_markdown_attach(source);
}

extern "C" int runix_markdown_edit_variant(void *value, int *innerStart,
                                               int *innerEnd, int *backward) {
    if (!value || !innerStart || !innerEnd || !backward) return 0;
    const auto *variant = static_cast<const QVariant *>(value);
    const QVariantList arguments = variant->toList();
    if (arguments.size() != 6 && arguments.size() != 7) return 0;
    QObject *source = arguments.at(0).value<QObject *>();
    if (!source) return 0;
    auto *quickDocument = qvariant_cast<QQuickTextDocument *>(source->property("textDocument"));
    if (!quickDocument || !quickDocument->textDocument()) return 0;
    QTextDocument *document = quickDocument->textDocument();
    const QString text = document->toPlainText();
    const int start = arguments.at(1).toInt();
    const int end = arguments.at(2).toInt();
    const QString before = arguments.at(3).toString();
    const QString after = arguments.at(4).toString();
    const int cursorPosition = arguments.at(5).toInt();
    const bool replaceSelection = arguments.size() == 7 && arguments.at(6).toBool();
    if (start < 0 || end < start || end > text.size() ||
        cursorPosition < start || cursorPosition > end) return 0;
    const QString selected = text.mid(start, end - start);
    QTextCursor cursor(document);
    cursor.setPosition(start);
    cursor.setPosition(end, QTextCursor::KeepAnchor);
    cursor.beginEditBlock();
    if (replaceSelection) {
        cursor.insertText(before + after);
        *innerStart = start + before.size() + after.size();
        *innerEnd = *innerStart;
        *backward = 0;
    } else {
        if (before.isEmpty() && after.isEmpty()) cursor.removeSelectedText();
        else cursor.insertText(before + selected + after);
        *innerStart = start + before.size();
        *innerEnd = *innerStart + selected.size();
        *backward = cursorPosition == start && start != end;
    }
    cursor.endEditBlock();
    return 1;
}

extern "C" int runix_markdown_format_flags(void *source, int position) {
	auto *object = static_cast<QObject *>(source);
	if (!object) return 0;
	auto *quickDocument = qvariant_cast<QQuickTextDocument *>(object->property("textDocument"));
	if (!quickDocument || !quickDocument->textDocument()) return 0;
	const QTextBlock block = quickDocument->textDocument()->findBlock(position);
	if (!block.isValid() || !block.layout()) return 0;
	int flags = 0;
	for (const auto &range : block.layout()->formats()) {
		if (position < block.position() + range.start ||
			position >= block.position() + range.start + range.length) continue;
		if (range.format.fontWeight() >= QFont::DemiBold) flags |= 1;
		if (range.format.fontItalic()) flags |= 2;
		if (range.format.fontUnderline()) flags |= 4;
		if (range.format.fontFamilies().toStringList().contains(QStringLiteral("monospace"))) flags |= 8;
	}
	return flags;

}

extern "C" int runix_markdown_format_flags_variant(void *value, int position) {
	if (!value) return 0;
	QObject *object = qvariant_cast<QObject *>(*static_cast<QVariant *>(value));
	return runix_markdown_format_flags(object, position);
}
