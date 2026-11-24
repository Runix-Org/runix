package notificationview

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
	"runix/internal/formattinglocale"
	"runix/internal/notifications"
	"runix/internal/ui/localeformat"
)

type detailFormattingSuite struct{ suite.Suite }

func TestDetailFormattingSuite(t *testing.T) { suite.Run(t, new(detailFormattingSuite)) }

func (s *detailFormattingSuite) TestLocalizedMetadataAndCopyKeepTypedValues() {
	format := localeformat.New(formattinglocale.Policy{Time: "ar-EG", Numeric: "ar-EG", Monetary: "ar-EG"})
	defer format.Close()
	progress := 0.375
	entry := notifications.Entry{
		Title: "Fixture", Source: "fixture", Severity: notifications.Progress,
		CreatedAt: time.Date(2026, 12, 1, 21, 4, 5, 0, time.UTC), Count: 1234, Progress: &progress,
	}
	before, err := json.Marshal(entry)
	s.Require().NoError(err)
	detail := newDetailSnapshot(entry, false, format)
	s.Contains(detail.Metadata, format.Percent(progress, 0))
	s.Contains(detail.Metadata, format.Unsigned(entry.Count))
	s.Contains(detail.Metadata, format.DateTime(entry.CreatedAt.Local(), true))
	s.Contains(DetailText(entry, format), detail.Metadata)
	after, err := json.Marshal(entry)
	s.Require().NoError(err)
	s.Equal(before, after, "display and copy must not change serialized notification values")
}

func (s *detailFormattingSuite) TestMaximumUnsignedCountKeepsExactLocalizedValue() {
	format := localeformat.New(formattinglocale.Policy{Time: "ar-EG", Numeric: "ar-EG", Monetary: "ar-EG"})
	defer format.Close()
	const maximum = ^uint64(0)
	entry := notifications.Entry{Title: "Fixture", Severity: notifications.Info, Count: maximum}
	const occurrences = "Occurrences: ١٨٬٤٤٦٬٧٤٤٬٠٧٣٬٧٠٩٬٥٥١٬٦١٥"
	detail := newDetailSnapshot(entry, false, format)
	s.Contains(detail.Metadata, occurrences)
	s.Contains(DetailText(entry, format), occurrences)
	s.Equal(maximum, detail.Count)
	s.Equal(maximum, entry.Count)
}
