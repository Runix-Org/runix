package markdown

import (
	"html"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
)

type MarkdownSuite struct{ suite.Suite }

func TestMarkdownSuite(t *testing.T) { suite.Run(t, new(MarkdownSuite)) }

func (s *MarkdownSuite) TestReadableGFM() {
	for _, source := range []string{"# English title\n\nbody", "## Русский заголовок\n\nbody", "# 😀 title"} {
		s.Run(source, func() { s.NotEmpty(Analyze(source).PlainText) })
	}
	doc := Analyze("| A | B |\n|---|---|\n| x | y |\n\n- [x] done\n- [ ] next")
	s.Contains(doc.PlainText, "done")
	s.Contains(doc.HTML, "☑")
	s.Contains(doc.HTML, "☐")
}

func (s *MarkdownSuite) TestReadableTextKeepsMeaningfulCharacters() {
	doc := Analyze("A &amp; B and \\*literal\\*\n\n~~removed~~ https://example.test\n\n" +
		"| A | B |\n|---|---|\n| x | y |\n\n<b>literal</b>")
	s.Contains(doc.PlainText, "A & B and *literal*")
	s.Contains(doc.HTML, "<s>removed</s>")
	s.Contains(doc.PlainText, "https://example.test")
	s.Contains(doc.HTML, "<table ")
	s.Contains(doc.PlainText, "A\tB")
	s.Contains(doc.PlainText, "<b>literal</b>")
}

func (s *MarkdownSuite) TestRepeatedImagesAndReferenceOrder() {
	source := "![one](same.png) ![two](same.png) ![first][first] ![second][second]\n\n" +
		"```\n[first]: fake.png\n```\n\n[second]: second.png\n[first]: first.png"
	doc := Analyze(source)
	s.Len(doc.Images, 4)
	rewritten, err := RewriteImages(source, map[string]string{
		"same.png": "new.png", "first.png": "new-first.png", "second.png": "new-second.png",
	})
	s.Require().NoError(err)
	s.Contains(rewritten, "![one](new.png) ![two](new.png)")
	s.Contains(rewritten, "[second]: new-second.png\n[first]: new-first.png")
	s.Contains(rewritten, "[first]: fake.png")
}

func (s *MarkdownSuite) TestImageSpansRespectNestedSyntaxAndExactBytes() {
	source := "![alt [nested] label](dir/a_(b).png)\n![angle](<path with space.png>)\n![](empty.png)\n\n" +
		"`![code](dir/a_(b).png)`\n```md\n![fenced](dir/a_(b).png)\n```"
	got, err := RewriteImages(source, map[string]string{
		"dir/a_(b).png": "new.png", "path with space.png": "angle.png", "empty.png": "empty-new.png",
	})
	s.Require().NoError(err)
	want := "![alt [nested] label](new.png)\n![angle](<angle.png>)\n![](empty-new.png)\n\n" +
		"`![code](dir/a_(b).png)`\n```md\n![fenced](dir/a_(b).png)\n```"
	s.Equal(want, got)
}

func (s *MarkdownSuite) TestReferenceURIWithColonAndNewline() {
	source := "![pic][id:part]\n\n[id:part]:\n  <a b.png>"
	got, err := RewriteImages(source, map[string]string{"a b.png": "new.png"})
	s.Require().NoError(err)
	s.Equal("![pic][id:part]\n\n[id:part]:\n  <new.png>", got)
}

func (s *MarkdownSuite) TestEscapesAndCodeLiterals() {
	s.Equal(`C:\Users\file`, Analyze(`C:\Users\file`).PlainText)
	s.Equal(`\x &amp;`, Analyze("`\\x &amp;`").PlainText)
	s.Equal("& *star*", Analyze(`&amp; \*star\*`).PlainText)
}

func (s *MarkdownSuite) TestRichMarkdownBlockRendering() {
	source := "> quoted\n\n- [x] done\n- [ ] next\n\n" +
		"| Name | Center | Right |\n| :--- | :---: | ---: |\n| value | middle | 42 |\n\n" +
		"```go\nfmt.Println(\"<unsafe>\")\n```"
	var language, code string
	doc := AnalyzeWithCodeRenderer(source, func(gotLanguage, gotCode string) string {
		language, code = gotLanguage, gotCode
		return "<b>" + html.EscapeString(gotCode) + "</b>"
	})
	s.Equal("go", language)
	s.Equal("fmt.Println(\"<unsafe>\")\n", code)
	s.Contains(doc.HTML, "<blockquote>")
	s.Contains(doc.HTML, `list-style-type:none`)
	s.Contains(doc.HTML, "☑ ")
	s.Contains(doc.HTML, "☐ ")
	s.Contains(doc.HTML, `<th align="center">`)
	s.Contains(doc.HTML, `<td align="right">`)
	s.Contains(doc.HTML, "<b>"+html.EscapeString(code)+"</b>")
	s.NotContains(doc.HTML, "<unsafe>")
	mixed := Analyze("- [x] task\n- ordinary item")
	s.NotContains(mixed.HTML, "list-style-type:none")
}

func (s *MarkdownSuite) TestUntrustedMarkupAndResources() {
	doc := Analyze("<script>alert(1)</script>\n\n![photo](file:///etc/passwd)\n\n[bad](javascript:alert(1))")
	s.NotContains(doc.HTML, "<script>")
	s.Contains(doc.HTML, "&lt;script&gt;")
	s.NotContains(doc.HTML, "file:///etc/passwd")
	s.NotContains(doc.HTML, "javascript:")
	s.Contains(doc.PlainText, "photo")
}

func (s *MarkdownSuite) TestImageSpansAndRewritePreserveSource() {
	source := "![inline](old.png)\n\n![ref][pic]\n\n[pic]: old-ref.png\n\n" +
		"```md\n![fenced](old.png)\n```\n\\![escaped](old.png)"
	doc := Analyze(source)
	s.Len(doc.Images, 2)
	rewritten, err := RewriteImages(source, map[string]string{"old.png": "new.png", "old-ref.png": "new-ref.png"})
	s.Require().NoError(err)
	s.Contains(rewritten, "![inline](new.png)")
	s.Contains(rewritten, "[pic]: new-ref.png")
	s.Contains(rewritten, "![fenced](old.png)")
	s.Contains(rewritten, `\![escaped](old.png)`)
}

func (s *MarkdownSuite) TestOversize() {
	doc := Analyze(strings.Repeat("x", MaxInputBytes+1))
	s.Error(doc.Error)
	s.Contains(doc.HTML, "too large")
	s.NotContains(doc.HTML, strings.Repeat("x", 20))
}

func (s *MarkdownSuite) TestValidateLink() {
	for _, raw := range []string{"https://example.test/a", "http://example.test"} {
		s.NoError(ValidateLink(raw))
	}
	for _, raw := range []string{
		"javascript:alert(1)", "//example.test", "https://user@host.test", "https://host.test\n.evil",
	} {
		s.Error(ValidateLink(raw))
	}
}
