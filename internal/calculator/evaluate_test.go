package calculator

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func (s *runtimeSuite) eval(input string) Result {
	s.T().Helper()
	result := Shared().Evaluate(context.Background(), input)
	s.Require().Equal(Success, result.Outcome, "%q: %+v", input, result.Diagnostics)
	return result
}

func (s *runtimeSuite) TestNativeArithmeticAndCompositions() {
	for _, item := range []struct{ input, answer string }{
		{"1+2*3", "7"},
		{"sqrt(625)", "25"},
		{"1/3", "1/3"},
		{"sqrt(-1)", "i"},
		{"x^2+2x+1", "x^2 + 2x + 1"},
		{"[1,2;3,4]", "[1  2; 3  4]"},
		{"10 m to cm", "1000 cm"},
		{"5 kg*m/s^2 to N", "5 N"},
		{"1000000+1", "1000001"},
	} {
		s.Run(item.input, func() {
			result := s.eval(item.input)
			s.Equal(item.answer, result.Answer)
			s.Equal(result.Answer, result.CopyAnswer)
			s.Equal(item.input, result.Input)
			s.Equal(item.input, result.PreparedInput)
			s.False(result.Approximate)
		})
	}
	for _, item := range []struct{ input, answer string }{
		{"pi", "3.141592653589793"},
		{"sin(1)", "0.8414709848078965"},
		{"normdist(1,0,1)", "0.2419707245191433"},
	} {
		result := s.eval(item.input)
		s.True(result.Approximate, item.input)
		s.Equal(item.answer, result.Answer, item.input)
		s.Equal(result.Answer, result.CopyAnswer)
	}
}

func (s *runtimeSuite) TestReadOnlyPolicyRejectsEffectsAndKeepsEngineUsable() {
	dir := s.T().TempDir()
	path := filepath.Join(dir, "protected.csv")
	const before = "private fixture\n"
	s.Require().NoError(os.WriteFile(path, []byte(before), 0o600))
	for _, input := range []string{
		"save(42,runix_written)", "sqrt(save(42,runix_written))", "runix_written:=42", "runix_written=:42",
		"load(\"" + path + "\")", "export([1,2],\"" + path + "\")",
		"command(\"touch " + filepath.Join(dir, "executed") + "\")", "plot(x,0,1)",
		"addDays(command(\"touch " + filepath.Join(dir, "executed") + "\"),1)",
		"timestamp(load(\"" + path + "\"))", "days(today,export([1],\"" + path + "\"))",
		"function(\"save(42,runix_written)\",0)", "latex(\"save(42,runix_written)\",0)",
		"bin(\"save(42,runix_written)\")", "dec(\"save(42,runix_written)\")",
		"hex(\"save(42,runix_written)\",0,1)", "geodistance(\"save(42,runix_written)\",0,1,1)",
		"roman(\"runix_written:=7\",1)", "bijective(\"runix_written:=7\",1)",
		"bcd(\"runix_written:=7\",1)", "float(\"runix_written:=7\")",
		"message(\"%s%s%s%s\")", "warning(\"%s%s%s%s\")", "error(\"%s%s%s%s\")",
		"uptime+1", "register(1)", "stack()",
		"sum(save(42,runix_written),1,2,x)", "$\\frac{1}{2}$",
	} {
		s.Run(input, func() {
			result := Shared().Evaluate(context.Background(), input)
			s.Equal(Unsafe, result.Outcome, "%+v", result.Diagnostics)
			s.Empty(result.Answer)
			s.Empty(result.CopyAnswer)
		})
	}
	data, err := os.ReadFile(path)
	s.Require().NoError(err)
	s.Equal(before, string(data))
	entries, err := os.ReadDir(dir)
	s.Require().NoError(err)
	s.Require().Len(entries, 1)
	s.Equal("protected.csv", entries[0].Name())
	s.Equal("7", s.eval("1+2*3").Answer)
}

func (s *runtimeSuite) TestEvaluationInputAndOutputLimits() {
	// 4,096 code points, not bytes: this valid boundary remains cheap and usable.
	boundary := "1" + strings.Repeat(" ", MaxInputCodePoints-1)
	s.Equal("1", s.eval(boundary).Answer)
	for _, input := range []string{
		strings.Repeat("界", MaxInputCodePoints+1), "1e1000000", "1e-1000000", "0x1p1000000",
		"1' + 1e1000000000", "1\" + 1e1000000000", "1e- -1000000",
		strings.Repeat("(", 140) + "1" + strings.Repeat(")", 140),
	} {
		result := Shared().Evaluate(context.Background(), input)
		s.Equal(InputLimit, result.Outcome)
		s.Empty(result.Answer)
	}
	for _, input := range []string{"10^9000", "1/10^9000", "genvector(x,1,3000)"} {
		result := Shared().Evaluate(context.Background(), input)
		s.Equal(OutputLimit, result.Outcome, "%q: %+v", input, result.Diagnostics)
		s.Empty(result.Answer)
		s.Empty(result.CopyAnswer)
	}
	s.Equal("25", s.eval("sqrt(625)").Answer)
}

func (s *runtimeSuite) TestDiagnosticMetadataAndInvalidText() {
	for _, input := range []string{string([]byte{0xff}), "1\x00+2", ""} {
		result := Shared().Evaluate(context.Background(), input)
		s.Equal(Invalid, result.Outcome)
		s.Empty(result.Answer)
	}
	result := Shared().Evaluate(context.Background(), "1/0")
	s.Require().NotEmpty(result.Diagnostics)
	s.Equal(-2, result.Diagnostics[0].Stage) // Native calculation stage.
	s.Equal(1, result.Diagnostics[0].Severity)
	s.Equal(0, result.Diagnostics[0].Category)
	s.Contains(result.Diagnostics[0].Message, "zero")
}

const expensiveExpression = "sum(sqrt(x),1,1000000000,x)"

func (s *runtimeSuite) TestTimeoutCancellationAndRecovery() {
	s.eval("1+1")
	started := time.Now()
	result := Shared().Evaluate(context.Background(), expensiveExpression)
	timed := time.Since(started)
	s.Equal(TimedOut, result.Outcome)
	s.Empty(result.Answer)
	s.Less(timed, time.Second)
	s.Equal("2", s.eval("1+1").Answer)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	timer := time.AfterFunc(10*time.Millisecond, cancel)
	defer timer.Stop()
	started = time.Now()
	result = Shared().Evaluate(ctx, expensiveExpression)
	cancelled := time.Since(started)
	s.Equal(Cancelled, result.Outcome)
	s.Empty(result.Answer)
	s.Less(cancelled, time.Second)
	s.Equal("25", s.eval("sqrt(625)").Answer)
	s.T().Logf("timeout=%s; in-flight cancellation=%s", timed, cancelled)
}

func (s *runtimeSuite) TestCloseJoinsNativeWork() {
	s.eval("1+1")
	done := make(chan Result, 1)
	go func() { done <- Shared().Evaluate(context.Background(), expensiveExpression) }()
	s.Require().Eventually(func() bool {
		if Shared().mu.TryLock() {
			Shared().mu.Unlock()
			return false
		}
		return true
	}, time.Second, time.Millisecond)
	started := time.Now()
	Shared().Close()
	s.Less(time.Since(started), time.Second)
	s.Equal(TimedOut, (<-done).Outcome)
	s.Equal(NotLoaded, Shared().State().Status)
	s.Equal("7", s.eval("1+2*3").Answer)
}

func (s *runtimeSuite) TestCurrencyMetadataIsPerEvaluation() {
	currency := s.eval("5 USD to EUR")
	s.True(currency.CurrencyUsed)
	s.Require().NotEmpty(currency.CurrencySources)
	s.Equal(1, currency.CurrencySources[0].Index)
	combined := s.eval("1 BTC to USD")
	s.True(combined.CurrencyUsed)
	s.Require().Len(combined.CurrencySources, 2)
	s.Equal(1, combined.CurrencySources[0].Index)
	s.Equal(2, combined.CurrencySources[1].Index)
	ordinary := s.eval("2+3")
	s.False(ordinary.CurrencyUsed)
	s.Empty(ordinary.CurrencySources)
}

func (s *runtimeSuite) TestNativeCurrencySourceSnapshot() {
	sources, err := Shared().CurrencySources()
	s.Require().NoError(err)
	s.NotEmpty(sources)
	for _, source := range sources {
		s.GreaterOrEqual(source.Index, 1)
		s.LessOrEqual(source.Index, 4)
		s.True(strings.HasPrefix(source.URL, "https://"))
		s.True(filepath.IsAbs(source.Path))
	}
}

func (s *runtimeSuite) TestMalformedCurrencyPayloadPreservesLastGoodRates() {
	sources, err := Shared().CurrencySources()
	s.Require().NoError(err)
	var ecb RateSource
	for _, source := range sources {
		if source.Index == 1 {
			ecb = source
			break
		}
	}
	s.Require().NotEmpty(ecb.Path)
	valid := []byte(`<gesmes:Envelope xmlns:gesmes="http://www.gesmes.org/xml/2002-08-01" ` +
		`xmlns="http://www.ecb.int/vocabulary/2002-08-01/eurofxref"><Cube><Cube time="2026-11-27">` +
		`<Cube currency="USD" rate="2"/></Cube></Cube></gesmes:Envelope>`)
	commits, err := Shared().CommitCurrency(context.Background(), []RateDownload{{Source: ecb, Data: valid}})
	s.Require().NoError(err)
	s.Require().Len(commits, 1)
	lastGood, err := os.ReadFile(ecb.Path)
	s.Require().NoError(err)
	badXML := []byte(`<Envelope><Cube><Cube/></Cube></Envelope>`)
	commits, err = Shared().CommitCurrency(context.Background(), []RateDownload{{Source: ecb, Data: badXML}})
	s.Error(err)
	s.Empty(commits)
	current, err := os.ReadFile(ecb.Path)
	s.Require().NoError(err)
	s.Equal(lastGood, current)
	s.Equal("EUR 2.50", s.eval("5 USD to EUR").Answer)
}

func (s *runtimeSuite) TestCurrencyPayloadRequiresUsableNativeRateData() {
	invalid := []struct {
		index int
		data  string
	}{
		{1, `<Envelope><Cube><Cube/></Cube></Envelope>`},
		{2, `{"data":{"amount":null,"currency":null}}`},
		{2, `{"data":{"amount":"60278.96","base":"BTC","currency":"USD"}}`},
		{3, `{"eur":null}`},
		{3, `{"date":"2026-11-27","eur":{"eur":1,"usd":2,"byn":null}}`},
		{3, `{"currency_code":"ZZZ","rate":2}`},
		{4, `[{"Cur_Abbreviation":"BYN","Cur_OfficialRate":null}]`},
	}
	for _, item := range invalid {
		s.Run(fmt.Sprintf("source-%d-%s", item.index, item.data), func() {
			s.Error(validateRatePayload(item.index, []byte(item.data)))
		})
	}
	validBelarus := []byte(`[{"Cur_Abbreviation":"EUR","Cur_OfficialRate":3.5,"Date":"2026-11-27T00:00:00"}]`)
	s.NoError(validateRatePayload(4, validBelarus))
	s.Equal(time.Date(2026, 11, 27, 0, 0, 0, 0, time.UTC), rateQuoteDate(4, validBelarus))
}

func (s *runtimeSuite) TestSupplementaryBYNRefreshTracksItsActualSource() {
	sources, err := Shared().CurrencySources()
	s.Require().NoError(err)
	var supplementary RateSource
	for _, source := range sources {
		if source.Index == 3 {
			supplementary = source
			break
		}
	}
	s.Require().NotEmpty(supplementary.Path)
	data := []byte(`{"date":"2026-11-27","eur":{"eur":1,"byn":3.5}}`)
	commits, err := Shared().CommitCurrency(context.Background(), []RateDownload{{Source: supplementary, Data: data}})
	s.Require().NoError(err)
	s.Require().Len(commits, 2)
	s.Equal(3, commits[0].Index)
	s.Equal(4, commits[1].Index)
	s.Equal(commits[0].QuoteTime, commits[1].QuoteTime)
	s.Equal("EUR 2.00", s.eval("7 BYN to EUR").Answer)
	sources, err = Shared().CurrencySources()
	s.Require().NoError(err)
	for _, source := range sources {
		s.NotEqual(4, source.Index, "Do not fetch the NBRB file while native BYN rates come from source 3")
	}
}

func (s *runtimeSuite) TestNativeDefinitionClosureAndTokenIsolation() {
	flags, err := s.command("pkg-config", "--cflags", "--libs", "libqalculate", "gmp", "mpfr", "Qt6Core").Output()
	s.Require().NoError(err)
	path := filepath.Join(s.T().TempDir(), "native-policy")
	args := []string{"-std=c++17", "-O2", "-pthread", "testdata/native_policy.cpp", "-o", path}
	args = append(args, strings.Fields(string(flags))...)
	output, err := s.command("g++", args...).CombinedOutput()
	s.Require().NoError(err, "%s", output)
	s.Require().NoError(os.Chmod(path, 0o700))
	output, err = s.command(path).CombinedOutput()
	s.Require().NoError(err, "%s", output)
	s.T().Log(string(output))
}
