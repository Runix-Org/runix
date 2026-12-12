// Package markdown provides bounded semantic parsing for untrusted Markdown.
package markdown

import (
	"bytes"
	"fmt"
	"html"
	"net/url"
	"sort"
	"strings"
	"unicode"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

// MaxInputBytes bounds parsing and rendering work. Analyze rejects larger input without truncation.
const MaxInputBytes = 1 << 20

type Document struct {
	PlainText string
	HTML      string
	Images    []Image
	Error     error
}

type Image struct {
	Destination string
	Start       int
	End         int
}

var parser = goldmark.New(goldmark.WithExtensions(extension.GFM))

// Analyze parses CommonMark and GFM into readable text, a safe HTML view, and source image spans.
func Analyze(source string) Document {
	return analyze(source, nil, nil)
}

// CodeRenderer returns trusted, escaped rich-text HTML for a code block.
// The source is always plain text; callers must not treat it as HTML.
type CodeRenderer func(language, source string) string

// AnalyzeWithCodeRenderer renders code blocks with a shared syntax highlighter.
func AnalyzeWithCodeRenderer(source string, renderCode CodeRenderer) Document {
	return analyze(source, nil, renderCode)
}

func analyze(source string, imageHTML func(destination, alt string) string, renderCode CodeRenderer) Document {
	if len(source) > MaxInputBytes {
		const message = "Markdown is too large to preview."
		return Document{
			PlainText: message, HTML: "<p>" + message + "</p>",
			Error: fmt.Errorf("input for Markdown exceeds %d bytes", MaxInputBytes),
		}
	}
	data := []byte(source)
	root := parser.Parser().Parse(text.NewReader(data))
	references := make(map[string][2]int)
	var parseError error
	_ = ast.Walk(root, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering {
			if def, ok := n.(*ast.LinkReferenceDefinition); ok {
				key := util.ToLinkReference(def.Label)
				if _, exists := references[key]; !exists {
					if span, found := referenceSpan(source, def); found {
						references[key] = span
					}
				}
			}
		}
		return ast.WalkContinue, nil
	})
	var plain, rendered bytes.Buffer
	var images []Image
	var walk func(ast.Node)
	children := func(n ast.Node) {
		for c := n.FirstChild(); c != nil; c = c.NextSibling() {
			walk(c)
		}
	}
	walk = func(n ast.Node) {
		switch node := n.(type) {
		case *ast.Text:
			value := visibleText(string(node.Segment.Value(data)), !node.IsRaw())
			plain.WriteString(value)
			rendered.WriteString(html.EscapeString(value))
			if node.HardLineBreak() {
				rendered.WriteString("<br>")
				plain.WriteByte('\n')
			} else if node.SoftLineBreak() {
				rendered.WriteByte('\n')
				plain.WriteByte('\n')
			}
		case *ast.String:
			value := string(node.Value)
			plain.WriteString(value)
			rendered.WriteString(html.EscapeString(value))
		case *ast.Image:
			alt := inlineText(node, data)
			plain.WriteString(alt)
			if imageHTML != nil {
				rendered.WriteString(imageHTML(string(node.Destination), alt))
			} else {
				rendered.WriteString(html.EscapeString(alt))
			}
			var span [2]int
			var ok bool
			if node.Reference != nil {
				span, ok = references[util.ToLinkReference(node.Reference.Value)]
			} else {
				span, ok = inlineImageSpan(source, node.Pos())
			}
			if ok {
				images = append(images, Image{string(node.Destination), span[0], span[1]})
			} else if parseError == nil {
				parseError = fmt.Errorf("could not locate source span for Markdown image")
			}
		case *ast.Document:
			children(n)
		case *ast.Heading:
			tag := fmt.Sprintf("h%d", node.Level)
			rendered.WriteString("<" + tag + ">")
			children(n)
			rendered.WriteString("</" + tag + ">")
			plain.WriteByte('\n')
		case *ast.Paragraph:
			rendered.WriteString("<p>")
			children(n)
			rendered.WriteString("</p>")
			plain.WriteByte('\n')
		case *ast.Emphasis:
			tag := "em"
			if node.Level == 2 {
				tag = "strong"
			}
			rendered.WriteString("<" + tag + ">")
			children(n)
			rendered.WriteString("</" + tag + ">")
		case *extast.Strikethrough:
			rendered.WriteString("<s>")
			children(n)
			rendered.WriteString("</s>")
		case *ast.CodeSpan:
			rendered.WriteString("<code>")
			children(n)
			rendered.WriteString("</code>")
		case *ast.FencedCodeBlock, *ast.CodeBlock:
			var code strings.Builder
			for i := range n.Lines().Len() {
				seg := n.Lines().At(i)
				v := seg.Value(data)
				code.Write(v)
				plain.Write(v)
			}
			language := ""
			if fenced, ok := n.(*ast.FencedCodeBlock); ok {
				language = string(fenced.Language(data))
			}
			if language != "" {
				rendered.WriteString(`<p class="code-language">` + html.EscapeString(language) + "</p>")
			}
			rendered.WriteString(`<pre style="white-space:pre-wrap"><code>`)
			if renderCode != nil && language != "" {
				rendered.WriteString(renderCode(language, code.String()))
			} else {
				rendered.WriteString(html.EscapeString(code.String()))
			}
			rendered.WriteString("</code></pre>")
			plain.WriteByte('\n')
		case *ast.AutoLink:
			label := string(node.Label(data))
			dest := string(node.URL(data))
			plain.WriteString(label)
			if ValidateLink(dest) == nil {
				rendered.WriteString(`<a href="` + html.EscapeString(dest) + `">` + html.EscapeString(label) + "</a>")
			} else {
				rendered.WriteString(html.EscapeString(label))
			}
		case *ast.Link:
			dest := string(node.Destination)
			if ValidateLink(dest) == nil {
				rendered.WriteString(`<a href="` + html.EscapeString(dest) + `">`)
				children(n)
				rendered.WriteString("</a>")
			} else {
				children(n)
			}
		case *ast.List:
			tag := "ul"
			taskList := !node.IsOrdered() && isTaskList(node)
			if node.IsOrdered() {
				tag = "ol"
				if node.Start > 1 {
					rendered.WriteString(`<ol start="` + fmt.Sprint(node.Start) + `">`)
				} else {
					rendered.WriteString("<ol>")
				}
			} else if taskList {
				rendered.WriteString(`<ul style="list-style-type:none">`)
			} else {
				rendered.WriteString("<ul>")
			}
			children(n)
			rendered.WriteString("</" + tag + ">")
			plain.WriteByte('\n')
		case *ast.ListItem:
			rendered.WriteString("<li>")
			children(n)
			rendered.WriteString("</li>")
			plain.WriteByte('\n')
		case *ast.Blockquote:
			rendered.WriteString("<blockquote>")
			children(n)
			rendered.WriteString("</blockquote>")
			plain.WriteByte('\n')
		case *extast.TaskCheckBox:
			if node.IsChecked {
				rendered.WriteString(`<span class="task-checked">☑ </span>`)
				plain.WriteString("[x] ")
			} else {
				rendered.WriteString(`<span class="task-open">☐ </span>`)
				plain.WriteString("[ ] ")
			}
		case *ast.RawHTML:
			for i := range node.Segments.Len() {
				seg := node.Segments.At(i)
				v := string(seg.Value(data))
				rendered.WriteString(html.EscapeString(v))
				plain.WriteString(v)
			}
		case *ast.HTMLBlock:
			for i := range node.Lines().Len() {
				seg := node.Lines().At(i)
				v := string(seg.Value(data))
				rendered.WriteString(html.EscapeString(v))
				plain.WriteString(v)
			}
			if node.HasClosure() {
				v := string(node.ClosureLine.Value(data))
				rendered.WriteString(html.EscapeString(v))
				plain.WriteString(v)
			}
		case *extast.Table:
			rendered.WriteString(`<table width="100%" border="1" cellspacing="0" cellpadding="4">`)
			children(n)
			rendered.WriteString("</table>")
		case *extast.TableHeader:
			rendered.WriteString("<thead><tr>")
			children(n)
			rendered.WriteString("</tr></thead>")
			plain.WriteByte('\n')
		case *extast.TableRow:
			rendered.WriteString("<tr>")
			children(n)
			rendered.WriteString("</tr>")
			plain.WriteByte('\n')
		case *extast.TableCell:
			tag := "td"
			if _, ok := n.Parent().(*extast.TableHeader); ok {
				tag = "th"
			}
			alignment := "left"
			switch node.Alignment {
			case extast.AlignCenter:
				alignment = "center"
			case extast.AlignRight:
				alignment = "right"
			}
			rendered.WriteString(`<` + tag + ` align="` + alignment + `">`)
			children(n)
			rendered.WriteString("</" + tag + ">")
			plain.WriteByte('\t')
		case *ast.ThematicBreak:
			rendered.WriteString("<hr>")
			plain.WriteByte('\n')
		default:
			children(n)
		}
	}
	walk(root)
	sort.Slice(images, func(i, j int) bool { return images[i].Start < images[j].Start })
	unique := images[:0]
	for _, image := range images {
		if len(unique) == 0 || unique[len(unique)-1].Start != image.Start {
			unique = append(unique, image)
		}
	}
	body := strings.TrimSpace(plain.String())
	return Document{
		PlainText: body, HTML: rendered.String(),
		Images: unique, Error: parseError,
	}
}

func isTaskList(node *ast.List) bool {
	items := 0
	for child := node.FirstChild(); child != nil; child = child.NextSibling() {
		item, ok := child.(*ast.ListItem)
		if !ok {
			continue
		}
		items++
		found := false
		_ = ast.Walk(item, func(current ast.Node, entering bool) (ast.WalkStatus, error) {
			if !entering {
				return ast.WalkContinue, nil
			}
			if current != item {
				if _, nested := current.(*ast.List); nested {
					return ast.WalkSkipChildren, nil
				}
			}
			if _, ok := current.(*extast.TaskCheckBox); ok {
				found = true
				return ast.WalkStop, nil
			}
			return ast.WalkContinue, nil
		})
		if !found {
			return false
		}
	}
	return items > 0
}

func visibleText(s string, decode bool) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+1 < len(s) && isASCIIPunctuation(s[i+1]) {
			i++
		}
		b.WriteByte(s[i])
	}
	value := b.String()
	if decode {
		return html.UnescapeString(value)
	}
	return value
}

func isASCIIPunctuation(c byte) bool {
	return c >= '!' && c <= '/' || c >= ':' && c <= '@' || c >= '[' && c <= '`' || c >= '{' && c <= '~'
}

func inlineText(n ast.Node, data []byte) string {
	var b strings.Builder
	var visit func(ast.Node)
	visit = func(node ast.Node) {
		if t, ok := node.(*ast.Text); ok {
			b.WriteString(visibleText(string(t.Segment.Value(data)), !t.IsRaw()))
			if t.SoftLineBreak() || t.HardLineBreak() {
				b.WriteByte('\n')
			}
			return
		}
		if s, ok := node.(*ast.String); ok {
			b.Write(s.Value)
			return
		}
		for c := node.FirstChild(); c != nil; c = c.NextSibling() {
			visit(c)
		}
	}
	for c := n.FirstChild(); c != nil; c = c.NextSibling() {
		visit(c)
	}
	return b.String()
}

// ValidateLink accepts only absolute HTTP(S) URLs without credentials or control characters.
func ValidateLink(raw string) error {
	for _, r := range raw {
		if unicode.IsControl(r) {
			return fmt.Errorf("link contains a control character")
		}
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid link: %w", err)
	}
	if !u.IsAbs() || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return fmt.Errorf("link must be an absolute HTTP(S) URL with a host and no user information")
	}
	return nil
}

// RewriteImages replaces image URI spans and preserves all other source bytes.
// A reference shared by a link and image has one URI; rewriting it necessarily changes both.
func RewriteImages(source string, replacements map[string]string) (string, error) {
	if len(source) > MaxInputBytes {
		return "", fmt.Errorf("input for Markdown exceeds %d bytes", MaxInputBytes)
	}
	doc := Analyze(source)
	if doc.Error != nil {
		return "", doc.Error
	}
	var out strings.Builder
	end := 0
	for _, image := range doc.Images {
		replacement, ok := replacements[image.Destination]
		if !ok || image.Start < end {
			continue
		}
		out.WriteString(source[end:image.Start])
		out.WriteString(replacement)
		end = image.End
	}
	out.WriteString(source[end:])
	return out.String(), nil
}

func inlineImageSpan(source string, pos int) ([2]int, bool) {
	if pos < 0 || pos+1 >= len(source) || source[pos] != '!' || source[pos+1] != '[' {
		return [2]int{}, false
	}
	depth := 0
	close := -1
	for i := pos + 1; i < len(source); i++ {
		if source[i] == '\\' && i+1 < len(source) {
			i++
			continue
		}
		if source[i] == '`' {
			run := i
			for run < len(source) && source[run] == '`' {
				run++
			}
			marker := source[i:run]
			if at := strings.Index(source[run:], marker); at >= 0 {
				i = run + at + len(marker) - 1
				continue
			}
		}
		if source[i] == '[' {
			depth++
		} else if source[i] == ']' {
			depth--
			if depth == 0 {
				close = i
				break
			}
		}
	}
	if close < 0 || close+1 >= len(source) || source[close+1] != '(' {
		return [2]int{}, false
	}
	return destinationSpan(source, close+2)
}

func destinationSpan(source string, pos int) ([2]int, bool) {
	for pos < len(source) && isMarkdownSpace(source[pos]) {
		pos++
	}
	angle := pos < len(source) && source[pos] == '<'
	if angle {
		pos++
	}
	start := pos
	depth := 0
	for pos < len(source) {
		c := source[pos]
		if c == '\\' && pos+1 < len(source) {
			pos += 2
			continue
		}
		if angle {
			if c == '>' {
				return [2]int{start, pos}, true
			}
		} else {
			if c == '(' {
				depth++
			}
			if c == ')' {
				if depth == 0 {
					return [2]int{start, pos}, true
				}
				depth--
			}
			if isMarkdownSpace(c) {
				return [2]int{start, pos}, true
			}
		}
		pos++
	}
	if angle {
		return [2]int{}, false
	}
	return [2]int{start, pos}, true
}

func referenceSpan(source string, def *ast.LinkReferenceDefinition) ([2]int, bool) {
	if def.Lines().Len() == 0 {
		return [2]int{}, false
	}
	start := def.Lines().At(0).Start
	for start < len(source) && (source[start] == ' ' || source[start] == '\t') {
		start++
	}
	if start >= len(source) || source[start] != '[' {
		return [2]int{}, false
	}
	depth := 1
	endLabel := start + 1
	for endLabel < len(source) && depth > 0 {
		if source[endLabel] == '\\' && endLabel+1 < len(source) {
			endLabel += 2
			continue
		}
		switch source[endLabel] {
		case '[':
			depth++
		case ']':
			depth--
		}
		if depth > 0 {
			endLabel++
		}
	}
	if depth != 0 {
		return [2]int{}, false
	}
	pos := endLabel + 1
	if pos >= len(source) || source[pos] != ':' {
		return [2]int{}, false
	}
	return destinationSpan(source, pos+1)
}

func isMarkdownSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }
