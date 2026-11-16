package calculator

import (
	"context"
	"os"
	"path/filepath"
	"strings"
)

func (s *runtimeSuite) TestQueryIntentAndNativeMeaning() {
	for _, item := range []struct{ input, answer string }{
		{"1+2*3", "7"},
		{"sqrt(625)", "25"},
		{"20% * 150", "30"},
		{"20 percent * 150", "30"},
		{"10 mi to km", "(50292/3125) km"},
		{"23 °C to °F", "(367/5) oF"},
		{"23 celsius to fahrenheit", "(367/5) oF"},
		// C/F are electrical units, not a temperature-language shorthand.
		{"23 C to F", "23000 F*g*m^2/(A*s^3)"},
		{"5 kg * m/s^2 to N", "5 N"},
		{"0xff+1", "256"},
		{"0b101+1", "6"},
		{"x^2 + 2x + 1", "x^2 + 2x + 1"},
		{"x*x", "x^2"},
		{"x+0", "x"},
		{"q^2+1", "'q'^2 + 1"},
		{"[1,2;3,4]", "[1  2; 3  4]"},
		{"[1,2]+[3,4]", "[4  6]"},
		{"2(3+4)", "14"},
		{"2**3", "8"},
	} {
		s.Run(item.input, func() {
			result := Shared().EvaluateQuery(context.Background(), item.input)
			s.Require().Equal(IntentEligible, result.Reason, "%+v", result)
			s.Equal(Success, result.Outcome)
			s.Equal(item.answer, result.Answer)
			s.Equal(result.Answer, result.CopyAnswer)
			s.Equal(item.input, result.Input)
			s.Equal(item.input, result.PreparedInput)
		})
	}
	for _, input := range []string{"100 USD to EUR", "1 BTC to USD"} {
		result := Shared().EvaluateQuery(context.Background(), input)
		s.Require().Equal(IntentEligible, result.Reason, "%+v", result)
		s.True(result.Syntax.Conversion)
		s.True(result.Syntax.Currency)
		s.True(result.CurrencyUsed)
		s.Require().NotEmpty(result.CurrencySources)
		s.Equal(1, result.CurrencySources[0].Index)
		if strings.Contains(input, "BTC") {
			s.Require().Len(result.CurrencySources, 2)
			s.Equal(2, result.CurrencySources[1].Index)
		}
		s.NotEmpty(result.Answer)
		s.Equal(result.Answer, result.CopyAnswer)
	}
}

func (s *runtimeSuite) TestQueryHidesSearchRepairsAndFailures() {
	for _, item := range []struct {
		reason IntentReason
		inputs []string
	}{
		{IntentEmpty, []string{"", " \t\n"}},
		{IntentSearch, []string{
			"42", "-42", "+42", "1e-3", "-1e-3", "0x1p-3", "pi", "x", "m", "USD", "10 m", "2x",
		}},
		{"", []string{
			"firefox", "Settings", "Open shortcuts", "Visual Studio Code", "foo bar", "foo+1", "foo(2)",
			"version 2.0", "mp3 player", "org.mozilla.firefox.desktop", "org.gnome.Calculator.desktop",
			"report-2026.pdf", "20% of 150", "100 USD in EUR", "100 USD to",
		}},
		{IntentIncomplete, []string{"(2+3", "2+3)", "sqrt(625", "[1,2", "([2+3)]"}},
		{IntentRepaired, []string{"100 +", "100 *", "2^", "2+*3", "2..3+1", "C++", "10 miles in km"}},
		{IntentDiagnostic, []string{"1/0"}},
		{IntentReason(Invalid), []string{"sqrt()", "sqrt(", "1?2", "https://example.com/a?x=1"}},
		{IntentReason(Unsafe), []string{
			"save(42,query_written)", "sqrt(save(42,query_written))", "query_written:=42",
			"sum(save(42,query_written),1,2,x)", "255 to hex", "rand(10)",
		}},
		{IntentReason(InputLimit), []string{strings.Repeat("x", MaxInputCodePoints+1), "1e1000000"}},
		{IntentReason(OutputLimit), []string{"10^9000"}},
		{IntentReason(TimedOut), []string{expensiveExpression}},
	} {
		for _, input := range item.inputs {
			s.Run(input, func() {
				result := Shared().EvaluateQuery(context.Background(), input)
				s.NotEqual(IntentEligible, result.Reason, "%+v", result)
				if item.reason != "" {
					s.Equal(item.reason, result.Reason, "%+v", result)
				}
				s.Empty(result.Answer)
				s.Empty(result.CopyAnswer)
			})
		}
	}
	// A previous successful answer is never reused by a later hidden query.
	s.Equal("7", Shared().EvaluateQuery(context.Background(), "3+4").CopyAnswer)
	s.Empty(Shared().EvaluateQuery(context.Background(), "100 +").CopyAnswer)
	s.Equal("5", Shared().EvaluateQuery(context.Background(), "2+3").Answer)
}

func (s *runtimeSuite) TestQueryPreparationAndClassificationAreReadOnly() {
	path := filepath.Join(s.T().TempDir(), "protected.csv")
	const original = "unchanged private data\n"
	s.Require().NoError(os.WriteFile(path, []byte(original), 0o600))
	for _, input := range []string{
		" \tsqrt(625) \n", "load(\"" + path + "\")", "export([1,2],\"" + path + "\")",
		"command(\"touch " + filepath.Join(filepath.Dir(path), "executed") + "\")",
		"save(42,query_written)", "query_written:=42", "sqrt(save(42,query_written))",
	} {
		result := Shared().EvaluateQuery(context.Background(), input)
		s.Equal(input, result.Input)
		s.Equal(input, result.PreparedInput)
		if strings.Contains(input, "sqrt(625)") {
			s.Equal(IntentEligible, result.Reason)
			s.Equal("25", result.Answer)
		} else {
			s.Equal(IntentReason(Unsafe), result.Reason, "%+v", result)
			s.Empty(result.CopyAnswer)
		}
	}
	data, err := os.ReadFile(path)
	s.Require().NoError(err)
	s.Equal(original, string(data))
	entries, err := os.ReadDir(filepath.Dir(path))
	s.Require().NoError(err)
	s.Require().Len(entries, 1)
	s.Equal("protected.csv", entries[0].Name())
	unassigned := Shared().EvaluateQuery(context.Background(), "query_written+1")
	s.Equal(IntentSearch, unassigned.Reason)
	s.True(unassigned.Syntax.UnknownWord)
	s.Empty(unassigned.CopyAnswer)
}
