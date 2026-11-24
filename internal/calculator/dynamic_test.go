package calculator

import (
	"context"
	"math"
	"math/big"
	"os"
	"strconv"
	"strings"
	"time"
)

func (s *runtimeSuite) dynamicQuery(input string) QueryResult {
	s.T().Helper()
	result := Shared().EvaluateQuery(context.Background(), input)
	s.Require().Equal(IntentEligible, result.Reason, "%q: %+v", input, result)
	s.Equal(result.Answer, result.CopyAnswer)
	s.False(result.CurrencyUsed)
	return result
}

func (s *runtimeSuite) TestRandomNativeDefaultsAndParameters() {
	for _, input := range []string{"rand()", "rand", "rand(0)", "randnorm()", "randnorm", "randnorm(5,2)"} {
		result := s.dynamicQuery(input)
		value, err := strconv.ParseFloat(result.Answer, 64)
		s.Require().NoError(err, input)
		s.False(math.IsNaN(value) || math.IsInf(value, 0), input)
		if strings.HasPrefix(input, "rand(") || input == "rand" {
			s.GreaterOrEqual(value, float64(0), input)
			s.LessOrEqual(value, float64(1), input)
		}
	}
	for _, input := range []string{"rand(6)", "randpoisson(3)"} {
		result := s.dynamicQuery(input)
		value, err := strconv.Atoi(result.Answer)
		s.Require().NoError(err, input)
		if input == "rand(6)" {
			s.GreaterOrEqual(value, 1)
			s.LessOrEqual(value, 6)
		} else {
			s.GreaterOrEqual(value, 0)
		}
	}
	for _, item := range []struct{ input, answer string }{
		{"rand(1)", "1"},
		{"randnorm(7,0)", "7"},
		{"dimension(rand(10,4))", "4"},
		{"dimension(rand(1,2047))", "2047"},
		{"dimension(randnorm(0,1,4))", "4"},
		{"dimension(randpoisson(3,4))", "4"},
		{"montecarlo(2,0,1,16,x)", "2"},
		{"montecarlo(x-x+2,0,1,16)", "2"},
	} {
		s.Run(item.input, func() { s.Equal(item.answer, s.dynamicQuery(item.input).Answer) })
	}
}

func (s *runtimeSuite) TestCalendarConstructionArithmeticAndFields() {
	for _, item := range []struct{ input, answer string }{
		{"date(2024,2,29)", "\"2024-02-29\""},
		{"date(2024)", "\"2024-01-01\""},
		{"datetime(2024,2,29,12,30,15)", "\"2024-02-29T12:30:15\""},
		{"date(2023,2,29)", "\"2023-03-01\""},
		{"addDays(\"2024-02-28\",1)", "\"2024-02-29\""},
		{"addDays(2024-02-28,2)", "\"2024-03-01\""},
		{"addMonths(\"2024-01-31\",1)", "\"2024-03-02\""},
		{"addMonths(date(2023,1,31),1)", "\"2023-03-03\""},
		{"addYears(\"2024-02-29\",1)", "\"2025-03-01\""},
		{"days(\"2024-02-28\",\"2024-03-01\")", "2"},
		{"days(\"2024-03-01\",\"2024-02-28\")", "2"},
		{"ymd(\"2023-01-01\",\"2024-03-04\")", "[1  2  3]"},
		{"year(\"2024-02-29\")", "2024"},
		{"month(\"2024-02-29\")", "2"},
		{"day(\"2024-02-29\")", "29"},
		{"weekday(\"2024-02-29\")", "4"},
		{"week(\"2024-02-29\")", "9"},
		{"yearday(\"2024-02-29\")", "60"},
		{"timevalue(datetime(2024,2,29,12,30))", "25/2"},
		{"timestamp(\"1970-01-01T00:00:00Z\")", "0"},
		{"timestamp(\"2024-02-29T12:00:00+02:00\")", "1709200800"},
		{"timestamp(\"2024-02-29T10:00:00UTC\")", "1709200800"},
		{"timestamp(stamptodate(1709200800))", "1709200800"},
		{"timestamp(unix2date(-1))", "-1"},
	} {
		s.Run(item.input, func() { s.Equal(item.answer, s.dynamicQuery(item.input).Answer) })
	}
	// Local construction uses the same session zone as libc, without setting TZ.
	local := time.Date(2024, 2, 29, 12, 30, 0, 0, time.Local)
	s.Equal(strconv.FormatInt(local.Unix(), 10), s.dynamicQuery("timestamp(datetime(2024,2,29,12,30))").Answer)
}

func (s *runtimeSuite) TestClockAndRelativeDatesHaveStructuralIntent() {
	for _, input := range []string{"today", "tomorrow", "yesterday", "now"} {
		s.Regexp(`^"[0-9]{4}-[0-9]{2}-[0-9]{2}`, s.dynamicQuery(input).Answer)
	}
	for _, input := range []string{"time()", "time", "timevalue()"} {
		value, ok := new(big.Rat).SetString(s.dynamicQuery(input).Answer)
		s.Require().True(ok, input)
		s.GreaterOrEqual(value.Sign(), 0, input)
		s.Negative(value.Cmp(big.NewRat(24, 1)), input)
	}
	for _, input := range []string{"timestamp()", "weekday()", "year()", "month()", "day()"} {
		_, ok := new(big.Rat).SetString(s.dynamicQuery(input).Answer)
		s.True(ok, input)
	}
	s.Equal("1", s.dynamicQuery("days(today,tomorrow)").Answer)
	s.Equal("1", s.dynamicQuery("days(yesterday,today)").Answer)
	s.Equal("1", s.dynamicQuery("days(\"today\",addDays(\"today\",1))").Answer)
}

func (s *runtimeSuite) TestDynamicArgumentsKeepPolicyAndAllocationLimits() {
	for _, input := range []string{
		"rand(1,2048)", "randnorm(0,1,2048)", "randpoisson(3,2048)",
		"rand(1,2^30)", "randnorm(0,1,2^30)", "randpoisson(3,2^30)",
		"montecarlo(2,0,1,2048,x)", "randpoisson(0)",
		"timestamp(\"2024-02-29T12:00:00Europe/Berlin\")",
		"addDays(\"not a date\",1)",
		"addDays(\"save(7,dynamic_written)\",1)",
		"addDays(save(7,dynamic_written),1)",
		"timestamp(\"dynamic_written:=7\")", "days(today,uptime)",
		"montecarlo(save(7,dynamic_written),0,1,16,x)",
		"rand(function(\"save(7,dynamic_written)\",0))",
	} {
		s.Run(input, func() {
			result := Shared().EvaluateQuery(context.Background(), input)
			s.NotEqual(IntentEligible, result.Reason, "%+v", result)
			s.Empty(result.Answer)
			s.Empty(result.CopyAnswer)
		})
	}
	s.Equal("7", s.dynamicQuery("3+4").Answer)
	result := Shared().EvaluateQuery(context.Background(), "dynamic_written+1")
	s.NotEqual(IntentEligible, result.Reason, "date text must not create definitions")
}

func (s *runtimeSuite) TestCalendarDSTInPrivateProcess() {
	if os.Getenv("RUNIX_CALCULATOR_DST_FIXTURE") == "1" {
		for _, item := range []struct{ input, answer string }{
			{"timestamp(datetime(2024,3,10,12))-timestamp(datetime(2024,3,9,12))", "82800"},
			{"timestamp(datetime(2024,11,3,12))-timestamp(datetime(2024,11,2,12))", "90000"},
			{"days(datetime(2024,3,9,12),addDays(datetime(2024,3,9,12),1))", "1"},
		} {
			s.Equal(item.answer, s.dynamicQuery(item.input).Answer, item.input)
		}
		for _, input := range []string{
			"timestamp(\"2024-11-03T01:30:00-04:00\")",
			"timestamp(\"2024-11-03T01:30:00-05:00\")",
			"timestamp(\"2024-11-03T01:30:00-04:00 \")",
		} {
			result := Shared().EvaluateQuery(context.Background(), input)
			s.NotEqual(IntentEligible, result.Reason, input)
			s.Empty(result.CopyAnswer)
		}
		return
	}
	executable, err := os.Executable()
	s.Require().NoError(err)
	command := s.command(executable, "-test.run=^TestRuntimeSuite$/^TestCalendarDSTInPrivateProcess$")
	command.Env = append(os.Environ(), "RUNIX_CALCULATOR_DST_FIXTURE=1", "TZ=America/New_York")
	output, err := command.CombinedOutput()
	s.Require().NoError(err, "%s", output)
}
