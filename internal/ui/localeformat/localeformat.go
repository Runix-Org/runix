// Package localeformat adapts explicit Qt locale objects to the formatter contract.
package localeformat

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"runix/internal/formattinglocale"

	qt "github.com/mappu/miqt/qt6"
)

// Formatter implements formattinglocale.Formatter with explicit, immutable locales.
type Formatter struct {
	policy                   formattinglocale.Policy
	time, numeric, monetary  *qt.QLocale
	shortTime, longTime      string
	compactDate, compactTime string
}

// New creates owned Qt locale values. Call Close when finished.
func New(policy formattinglocale.Policy) *Formatter {
	locale := newLocale(policy.Time)
	shortTime := clockPattern(locale.TimeFormatWithFormat(qt.QLocale__ShortFormat))
	return &Formatter{
		policy: policy, time: locale,
		numeric: newLocale(policy.Numeric), monetary: newLocale(policy.Monetary),
		shortTime: shortTime, compactTime: clockPatternWithoutSeconds(shortTime),
		compactDate: compactDatePattern(locale),
		longTime:    clockPattern(locale.TimeFormatWithFormat(qt.QLocale__LongFormat)),
	}
}

// QTime has no zone: Qt's t fields would print the system zone, not the value's offset.
// Preserve quoted literals and format the original offset explicitly in DateTime.
func clockPattern(pattern string) string {
	var result strings.Builder
	result.Grow(len(pattern))
	quoted := false
	for _, char := range pattern {
		if char == '\'' {
			quoted = !quoted
		}
		if char != 't' || quoted {
			result.WriteRune(char)
		}
	}
	return strings.TrimSpace(result.String())
}

func clockPatternWithoutSeconds(pattern string) string {
	quoted := false
	for index := range pattern {
		if pattern[index] == '\'' {
			quoted = !quoted
			continue
		}
		if quoted || pattern[index] != 's' {
			continue
		}
		start, end := index, index+1
		for start > 0 {
			previous, size := utf8.DecodeLastRuneInString(pattern[:start])
			if !strings.ContainsRune(":.,- \u00a0", previous) {
				break
			}
			start -= size
		}
		for end < len(pattern) && pattern[end] == 's' {
			end++
		}
		return pattern[:start] + pattern[end:]
	}
	return pattern
}

func dateFormatTokenPosition(pattern string, token byte) int {
	quoted := false
	for index := range pattern {
		if pattern[index] == '\'' {
			quoted = !quoted
			continue
		}
		if !quoted && pattern[index] == token {
			return index
		}
	}
	return len(pattern)
}

func compactDatePattern(locale *qt.QLocale) string {
	short := locale.DateFormatWithFormat(qt.QLocale__ShortFormat)
	if year := dateFormatTokenPosition(short, 'y'); year < len(short) {
		end := year + 1
		for end < len(short) && short[end] == 'y' {
			end++
		}
		return short[:year] + "yyyy" + short[end:]
	}
	long := locale.DateFormatWithFormat(qt.QLocale__LongFormat)
	year := dateFormatTokenPosition(long, 'y')
	month := dateFormatTokenPosition(long, 'M')
	if localMonth := dateFormatTokenPosition(long, 'L'); localMonth < month {
		month = localMonth
	}
	day := dateFormatTokenPosition(long, 'd')
	if year < month && year < day {
		return "yyyy " + short
	}
	return short + " yyyy"
}

func newLocale(code string) *qt.QLocale {
	if code == "" || code == "C" || code == "POSIX" {
		return qt.NewQLocale2("C")
	}
	return qt.NewQLocale2(strings.ReplaceAll(code, "-", "_"))
}

// Close releases the three explicitly owned locale objects.
func (f *Formatter) Close() {
	if f == nil {
		return
	}
	if f.time != nil {
		f.time.Delete()
		f.time = nil
	}
	if f.numeric != nil {
		f.numeric.Delete()
		f.numeric = nil
	}
	if f.monetary != nil {
		f.monetary.Delete()
		f.monetary = nil
	}
}

// Policy returns the immutable category policy used by this formatter.
func (f *Formatter) Policy() formattinglocale.Policy { return f.policy }

// NumericSymbols returns decimal point, argument separator, and zero digit.
func (f *Formatter) NumericSymbols() (decimal, separator, zero string) {
	decimal = f.numeric.DecimalPoint()
	separator = ","
	if decimal == "," {
		separator = ";"
	}
	zero = f.numeric.ZeroDigit()
	return decimal, separator, zero
}

// Date formats the civil date without changing its calendar day.
func (f *Formatter) Date(value time.Time) string {
	date := qt.NewQDate2(value.Year(), int(value.Month()), value.Day())
	defer date.Delete()
	return f.time.ToStringWithDate(*date)
}

// DateTime formats local civil fields and appends the original UTC offset.
func (f *Formatter) DateTime(value time.Time, seconds bool) string {
	date := qt.NewQDate2(value.Year(), int(value.Month()), value.Day())
	defer date.Delete()
	msec := value.Nanosecond() / int(time.Millisecond)
	clock := qt.NewQTime5(value.Hour(), value.Minute(), value.Second(), msec)
	defer clock.Delete()
	pattern := f.shortTime
	if seconds {
		pattern = f.longTime
	}
	result := f.time.ToString16(*date, qt.QLocale__LongFormat) + " " + f.time.ToString3(*clock, pattern)
	_, offset := value.Zone()
	sign := "+"
	if offset < 0 {
		sign = "-"
		offset = -offset
	}
	zone := fmt.Sprintf("UTC%s%02d:%02d", sign, offset/3600, (offset%3600)/60)
	return result + " " + zone
}

// CompactDateTime formats localized short civil date and time without a zone suffix.
func (f *Formatter) CompactDateTime(value time.Time) string {
	date := qt.NewQDate2(value.Year(), int(value.Month()), value.Day())
	defer date.Delete()
	clock := qt.NewQTime5(value.Hour(), value.Minute(), 0, 0)
	defer clock.Delete()
	dateText := f.time.ToString2(*date, f.compactDate)
	timeText := f.time.ToString3(*clock, f.compactTime)
	return dateText + " " + timeText
}

// Number formats a finite value at the requested decimal precision.
func (f *Formatter) Number(value float64, precision int) string {
	if precision < 0 {
		precision = 0
	}
	if precision > 100 {
		precision = 100
	}
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return strconv.FormatFloat(value, 'f', precision, 64)
	}
	return f.numeric.ToString13(value, 'f', precision)
}

// Integer formats an integer with locale grouping and digits.
func (f *Formatter) Integer(value int64) string { return f.numeric.ToString(value) }

// Unsigned formats an unsigned integer with locale grouping and digits.
func (f *Formatter) Unsigned(value uint64) string { return f.numeric.ToStringWithQulonglong(value) }

// Percent formats a ratio as a percentage with the requested fractional precision.
func (f *Formatter) Percent(value float64, precision int) string {
	if precision < 0 {
		precision = 0
	}
	if precision > 100 {
		precision = 100
	}
	return f.numeric.ToString13(value*100, 'f', precision) + f.numeric.Percent()
}

// ParseNumber parses the same localized decimal convention used by Number.
func (f *Formatter) ParseNumber(value string) (float64, error) {
	var ok bool
	parsed := f.numeric.ToDouble2(strings.TrimSpace(value), &ok)
	if !ok {
		return 0, fmt.Errorf("invalid localized number %q", value)
	}
	return parsed, nil
}
