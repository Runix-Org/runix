#include <QFont>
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
    explicit RunixMarkdownHighlighter(QTextDocument *document)
        : QSyntaxHighlighter(document) { setObjectName(QStringLiteral("runix-markdown-highlighter")); }

protected:
    void highlightBlock(const QString &text) override {
        const int previousState = previousBlockState();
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
            if (text.size() <= 4096) setFormat(0, text.size(), codeFormat);
            setCurrentBlockState(closesFence ? 0 : previousState);
            return;
        }
        const auto opening = fenceOpen.match(text);
        if (opening.hasMatch()) {
            const QString marker = opening.captured(1);
            setCurrentBlockState(1 + marker.size() * 2 + (marker.startsWith(QLatin1Char('~')) ? 1 : 0));
            if (text.size() <= 4096) setFormat(0, text.size(), codeFormat);
            return;
        }
        if (text.size() > 4096) {
            setCurrentBlockState(0);
            return;
        }
        setCurrentBlockState(0);
        if (text.size() && text.at(0) == QLatin1Char('>')) setFormat(0, text.size(), quoteFormat);
        if (heading.match(text).hasMatch()) setFormat(0, text.size(), headingFormat);
        apply(link, text, linkFormat);
        apply(strong, text, strongFormat);
        apply(emphasis, text, emphasisFormat);
        apply(strike, text, strikeFormat);
        apply(markerSyntax, text, markerFormat);
        apply(task, text, markerFormat);
        apply(list, text, listFormat);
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
    QTextCharFormat headingFormat = [] { QTextCharFormat f; f.setFontWeight(QFont::Bold); return f; }();
    QTextCharFormat strongFormat = [] { QTextCharFormat f; f.setFontWeight(QFont::Bold); return f; }();
    QTextCharFormat emphasisFormat = [] { QTextCharFormat f; f.setFontItalic(true); return f; }();
    QTextCharFormat strikeFormat = [] { QTextCharFormat f; f.setFontStrikeOut(true); return f; }();
    QTextCharFormat quoteFormat = [] { QTextCharFormat f; f.setFontItalic(true); return f; }();
    QTextCharFormat codeFormat = [] { QTextCharFormat f; f.setFontFamilies(QStringList{QStringLiteral("monospace")}); return f; }();
    QTextCharFormat markerFormat = [] { QTextCharFormat f; f.setFontWeight(QFont::DemiBold); return f; }();
    QTextCharFormat listFormat = [] { QTextCharFormat f; f.setFontWeight(QFont::DemiBold); return f; }();
    QTextCharFormat linkFormat = [] { QTextCharFormat f; f.setFontUnderline(true); return f; }();
    const QRegularExpression heading{QStringLiteral("^\\s{0,3}#{1,6}(?:\\s|$).*")};
    const QRegularExpression fenceOpen{QStringLiteral("^ {0,3}(`{3,}|~{3,})(?:[^`~].*)?$")};
    const QRegularExpression fenceClose{QStringLiteral("^ {0,3}(`{3,}|~{3,})\\s*$")};
    const QRegularExpression inlineCode{QStringLiteral("(?<!\\\\)(?:\\\\\\\\)*`+[^`\\n]+`+")};
    const QRegularExpression link{
        QStringLiteral("(?<!\\\\)(?:\\\\\\\\)*!?\\[[^\\]]*\\](?:\\([^\\s)]*(?:\\s+[^)]*)?\\)|\\[[^\\]]*\\])")};
    const QRegularExpression strong{
        QStringLiteral("(?<!\\\\)(?:\\\\\\\\)*(?:\\*\\*|__)(?=\\S).+?(?<=\\S)(?:\\*\\*|__)")};
    const QRegularExpression emphasis{
        QStringLiteral("(?<!\\\\)(?:\\\\\\\\)*(?<!\\*)(?:\\*(?!\\*)(?=\\S).+?(?<=\\S)(?<!\\*)\\*|_(?!_)(?=\\S).+?(?<=\\S)(?<!_)_)")};
    const QRegularExpression strike{QStringLiteral("(?<!\\\\)(?:\\\\\\\\)*~~(?=\\S).+?(?<=\\S)~~")};
    const QRegularExpression markerSyntax{QStringLiteral("(?<!\\\\)(?:\\\\\\\\)*(?:^|\\s)(?:#{1,6}|\\*{1,3}|_{1,3}|~~|`+)(?:\\s|$)")};
    const QRegularExpression task{QStringLiteral("^\\s*[-+*]\\s+\\[[ xX]\\]")};
    const QRegularExpression list{QStringLiteral("^\\s*(?:[-+*]|\\d+[.)])\\s+")};
};

extern "C" int runix_markdown_attach(void *source) {
    auto *object = static_cast<QObject *>(source);
    if (!object) return 0;
    const QVariant property = object->property("textDocument");
    auto *quickDocument = qvariant_cast<QQuickTextDocument *>(property);
    if (!quickDocument || !quickDocument->textDocument()) return 0;
    auto *document = quickDocument->textDocument();
    for (QObject *child : document->children()) {
        if (child->objectName() == QStringLiteral("runix-markdown-highlighter")) return 1;
    }
    new RunixMarkdownHighlighter(document);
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
