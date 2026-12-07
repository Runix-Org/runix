package desktop

import (
	"testing"

	"github.com/stretchr/testify/suite"
)

type PreviewSuite struct{ suite.Suite }

func TestPreviewSuite(t *testing.T) { suite.Run(t, new(PreviewSuite)) }

func (s *PreviewSuite) TestPreviewValidatesGenerationVisibilityAndReturnsClone() {
	record := Record{
		Source: Source{ID: "app.desktop", Path: "/apps/app.desktop"},
		Valid:  true, Visible: true,
		Entry: Entry{Keywords: TextList{Selected: []string{"one"}}},
	}
	provider := &Provider{current: &Snapshot{
		generation: 7,
		records:    map[string]Record{"app.desktop": record},
	}}
	captured, err := provider.Preview("app.desktop", 7)
	s.Require().NoError(err)
	captured.Entry.Keywords.Selected[0] = "changed"
	stored, exists := provider.current.Lookup("app.desktop")
	s.Require().True(exists)
	s.Equal("one", stored.Entry.Keywords.Selected[0])

	_, err = provider.Preview("app.desktop", 6)
	s.Error(err)
	provider.current.records["app.desktop"] = Record{Valid: true}
	_, err = provider.Preview("app.desktop", 7)
	s.Error(err)
	provider.current.records["app.desktop"] = Record{Visible: true}
	_, err = provider.Preview("app.desktop", 7)
	s.Error(err)
	provider.closed = true
	_, err = provider.Preview("app.desktop", 7)
	s.Error(err)
}
