package calculator

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/suite"
)

type formattingSuite struct{ suite.Suite }

func TestFormattingSuite(t *testing.T) { suite.Run(t, new(formattingSuite)) }

func (s *formattingSuite) SetupTest() {
	checks := runtimeSuite{}
	checks.SetT(s.T())
	checks.SetupTest()
}

func (s *formattingSuite) TestTypedLocalePrintingInPrivateProcess() {
	checks := runtimeSuite{}
	checks.SetT(s.T())
	fixture := os.Getenv("RUNIX_CALCULATOR_FORMATTING_FIXTURE")
	if fixture == "" {
		executable, err := os.Executable()
		s.Require().NoError(err)
		for _, code := range []string{"de", "ar", "mixed"} {
			s.Run(code, func() {
				command := checks.command(executable,
					"-test.run=^TestFormattingSuite$/^TestTypedLocalePrintingInPrivateProcess$")
				command.Env = append(os.Environ(), "RUNIX_CALCULATOR_FORMATTING_FIXTURE="+code)
				output, commandErr := command.CombinedOutput()
				s.Require().NoError(commandErr, "%s", output)
			})
		}
		return
	}
	options := PrintOptions{
		DecimalPoint: ",", ArgumentSeparator: ";", ZeroDigit: "0", TimeLocale: "ru-RU",
		MonetaryDecimalPoint: ",", MonetaryZeroDigit: "0",
	}
	switch fixture {
	case "ar":
		options.DecimalPoint, options.ZeroDigit, options.TimeLocale = "٫", "٠", "ar-EG"
		options.MonetaryDecimalPoint, options.MonetaryZeroDigit = "٫", "٠"
	case "mixed":
		options.MonetaryDecimalPoint = "."
	}
	s.Require().NoError(Shared().SetFormatting(options))
	evaluate := func(input string) QueryResult {
		result := Shared().EvaluateQuery(context.Background(), input)
		s.Require().Equal(IntentEligible, result.Reason, "%s: %+v", input, result)
		s.Equal(result.Answer, result.CopyAnswer, input)
		return result
	}
	approximate := evaluate("sqrt(2)")
	s.True(approximate.Approximate)
	fraction := evaluate("1/3")
	s.False(fraction.Approximate)
	maximum := evaluate("max(1.5,2.25)")
	unit := evaluate("sqrt(2) m")
	vector := evaluate("[1/3,2/3]")
	date := evaluate("date(2024,2,29)")
	clock := evaluate("datetime(2024,2,29,12,30,15)")
	money := evaluate("sqrt(2) EUR")
	if fixture == "ar" {
		s.Equal("١٫٤١٤٢١٣٥٦٢٣٧٣٠٩٥", approximate.Answer)
		s.Equal("١ / ٣", fraction.Answer)
		s.Equal("٩ / ٤", maximum.Answer)
		s.Contains(unit.Answer, "١٫٤١٤٢١٣٥٦٢٣٧٣٠٩٥")
		s.Contains(vector.Answer, "١ / ٣")
		s.Contains(date.Answer, "٢٠٢٤")
		s.Contains(clock.Answer, "١٢:٣٠:١٥")
		s.Contains(money.Answer, "١٫٤١٤٢")
	} else {
		s.Equal("1,414213562373095", approximate.Answer)
		s.Equal("1/3", fraction.Answer)
		s.Equal("9/4", maximum.Answer)
		s.Contains(unit.Answer, "1,414213562373095")
		s.Contains(vector.Answer, "1/3")
		s.Contains(date.Answer, "февраля")
		s.Contains(date.Answer, "2024")
		s.Contains(clock.Answer, "12:30:15")
		if fixture == "mixed" {
			s.Contains(money.Answer, "1.4142")
		} else {
			s.Contains(money.Answer, "1,4142")
		}
	}
	s.Contains(money.Answer, "EUR")
	s.Equal("FF (base 16)", evaluate("255 to hex").Answer)
	s.Equal("-101 (base 2)", evaluate("-5 to bin").Answer)
	// Canonical decimal input remains exact, independently of display punctuation.
	s.Equal(maximum.Input, "max(1.5,2.25)")
}
