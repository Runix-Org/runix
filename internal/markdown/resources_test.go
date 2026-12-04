package markdown

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
)

type ResourceSemanticsSuite struct{ suite.Suite }

func TestResourceSemanticsSuite(t *testing.T) { suite.Run(t, new(ResourceSemanticsSuite)) }

func (s *ResourceSemanticsSuite) TestOwnerScopedImagesFitWithoutImplicitResources() {
	const own = "attachment://11111111-1111-4111-8111-111111111111"
	const foreign = "attachment://22222222-2222-4222-8222-222222222222"
	var requested []string
	source := "![own](" + own + ") ![foreign](" + foreign + ") " +
		"![file](file:///private.png) ![data](data:image/png;base64,AAAA)"
	resolve := func(owner, uri string) (Resource, bool) {
		s.Equal("note-a", owner)
		requested = append(requested, uri)
		return Resource{Token: "owned-token", Width: 800, Height: 400}, uri == own
	}
	doc := AnalyzeWithResources(source, "note-a", 200, resolve)
	s.Require().NoError(doc.Error)
	s.Equal([]string{own, foreign}, requested)
	s.Contains(doc.HTML, `<img src="image://runix-markdown/owned-token" width="200" height="100" alt="own">`)
	s.Contains(doc.HTML, "foreign")
	s.NotContains(doc.HTML, "file://")
	s.NotContains(doc.HTML, "data:")
	s.Equal(1, strings.Count(doc.HTML, "<img "))
	s.Equal("own foreign file data", doc.PlainText)
	small := AnalyzeWithResources("![small]("+own+")", "note-a", 1000, func(string, string) (Resource, bool) {
		return Resource{Token: "small", Width: 4, Height: 3}, true
	})
	s.Contains(small.HTML, `width="4" height="3"`)
}

func (s *ResourceSemanticsSuite) TestInvalidTokensAndUnscopedImagesRemainAltText() {
	const source = "![safe & alt](attachment://11111111-1111-4111-8111-111111111111)"
	for _, test := range []struct {
		value         string
		width, height int
	}{
		{`bad" onerror="x`, 1, 1},
		{"file:///private", 1, 1},
		{"token", 1 << 62, 1 << 62},
		{"token", -1, 1},
	} {
		resource := Resource{Token: test.value, Width: test.width, Height: test.height}
		doc := AnalyzeWithResources(source, "owner", 100, func(string, string) (Resource, bool) {
			return resource, true
		})
		s.Equal("safe &amp; alt", doc.HTML[3:len(doc.HTML)-4])
		s.NotContains(doc.HTML, "<img")
	}
	doc := AnalyzeWithResources(source, "", 100, func(string, string) (Resource, bool) {
		s.Fail("an unscoped preview must not resolve an attachment")
		return Resource{}, false
	})
	s.NotContains(doc.HTML, "<img")
	for _, uri := range []string{
		"attachment://not-a-uuid", "attachment://11111111-1111-4111-8111-111111111111?",
		"attachment://11111111-1111-4111-8111-111111111111/", "file:///private.png",
	} {
		s.False(AttachmentURI(uri), uri)
	}
}
