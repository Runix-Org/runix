package translation

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"

	"runix/internal/translationlanguage"
)

type operationSuite struct{ suite.Suite }

func TestOperationSuite(t *testing.T) { suite.Run(t, new(operationSuite)) }

type (
	adapterCall  struct{ source, target, text string }
	adapterReply struct {
		result   exchange
		err      error
		started  chan struct{}
		release  <-chan struct{}
		deadline chan time.Time
	}
)

type recordingAdapter struct {
	mu      sync.Mutex
	calls   []adapterCall
	replies []adapterReply
}

func (a *recordingAdapter) translate(ctx context.Context, source, target, text string) (exchange, error) {
	a.mu.Lock()
	a.calls = append(a.calls, adapterCall{source, target, text})
	index := len(a.calls) - 1
	var reply adapterReply
	if index < len(a.replies) {
		reply = a.replies[index]
	}
	a.mu.Unlock()
	if reply.started != nil {
		close(reply.started)
	}
	if reply.deadline != nil {
		deadline, _ := ctx.Deadline()
		reply.deadline <- deadline
	}
	if reply.release != nil {
		select {
		case <-reply.release:
		case <-ctx.Done():
			return exchange{}, ctx.Err()
		}
	}
	return reply.result, reply.err
}

func (a *recordingAdapter) snapshot() []adapterCall {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]adapterCall(nil), a.calls...)
}

type testOperationClock struct {
	mu    sync.Mutex
	now   time.Time
	waits []time.Duration
	wait  func(context.Context, time.Duration) error
}

func newTestOperationClock() *testOperationClock {
	return &testOperationClock{now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
}
func (c *testOperationClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *testOperationClock) Wait(ctx context.Context, delay time.Duration) error {
	c.mu.Lock()
	c.waits = append(c.waits, delay)
	wait := c.wait
	if wait == nil && delay > 0 {
		c.now = c.now.Add(delay)
	}
	c.mu.Unlock()
	if wait != nil {
		return wait(ctx, delay)
	}
	return ctx.Err()
}

func (c *testOperationClock) snapshot() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Duration(nil), c.waits...)
}

func operationError(err error) *Error {
	var operationErr *Error
	if errors.As(err, &operationErr) {
		return operationErr
	}
	return nil
}

func testEngine(provider *recordingAdapter, clock *testOperationClock) *Engine {
	return newEngine(map[string]adapter{"yandex": provider}, clock)
}

func request(source, target, text string) Request {
	return Request{Provider: "yandex", Source: source, Target: target, Text: text}
}

func (s *operationSuite) TestValidationPreservesExactTextAndEnforcesByteAndRuneBounds() {
	s.Run("exact whitespace and unicode are sent unchanged", func() {
		adapter := &recordingAdapter{replies: []adapterReply{{result: exchange{Text: "привет", Source: "en"}}}}
		engine := testEngine(adapter, newTestOperationClock())
		defer engine.Close()
		input := "  A🙂  "
		result, err := engine.Translate(context.Background(), request("en", "ru", input))
		s.Require().NoError(err)
		s.Equal("привет", result.Text)
		s.Equal(input, adapter.snapshot()[0].text)
	})
	s.Run("rune limit", func() {
		adapter := &recordingAdapter{}
		engine := testEngine(adapter, newTestOperationClock())
		defer engine.Close()
		_, err := engine.Translate(context.Background(), request("en", "ru", repeatRune('a', 5001)))
		s.Equal(TooLong, operationError(err).Category)
		s.Empty(adapter.snapshot())
	})
	s.Run("byte limit", func() {
		adapter := &recordingAdapter{}
		engine := testEngine(adapter, newTestOperationClock())
		defer engine.Close()
		_, err := engine.Translate(context.Background(), request("en", "ru", repeatRune('🙂', 2501)))
		s.Equal(TooLong, operationError(err).Category)
		s.Empty(adapter.snapshot())
	})
}

func repeatRune(value rune, count int) string {
	text := make([]rune, count)
	for i := range text {
		text[i] = value
	}
	return string(text)
}

func (s *operationSuite) TestExplicitEqualityDoesNotSend() {
	adapter := &recordingAdapter{}
	engine := testEngine(adapter, newTestOperationClock())
	defer engine.Close()
	result, err := engine.Translate(context.Background(), request(" EN ", "en", "same"))
	s.Require().NoError(err)
	s.True(result.SameLanguage)
	s.Empty(result.Text)
	s.Empty(adapter.snapshot())
}

func (s *operationSuite) TestAutomaticTargetCorrection() {
	s.Run("corrects to preferred target based on detection", func() {
		adapter := &recordingAdapter{replies: []adapterReply{
			{result: exchange{Text: "привет", Source: "ru"}},
			{result: exchange{Text: "hello", Source: "ru"}},
		}}
		clock := newTestOperationClock()
		engine := testEngine(adapter, clock)
		defer engine.Close()
		req := request("auto", "ru", "привет")
		req.PreferredLanguages = []string{"ru", "en", "nl", "de"}
		result, err := engine.Translate(context.Background(), req)
		s.Require().NoError(err)
		s.Equal("ru", result.Source)
		s.Equal("en", result.Target)
		s.Equal("hello", result.Text)
		calls := adapter.snapshot()
		s.Len(calls, 2)
		s.Equal(adapterCall{"auto", "ru", "привет"}, calls[0])
		s.Equal(adapterCall{"ru", "en", "привет"}, calls[1])
		s.Equal([]time.Duration{0}, clock.snapshot())
	})
	s.Run("explicit source resolves before sending", func() {
		adapter := &recordingAdapter{replies: []adapterReply{{result: exchange{Text: "hello", Source: "ru"}}}}
		engine := testEngine(adapter, newTestOperationClock())
		defer engine.Close()
		req := request("ru", "ru", "привет")
		req.PreferredLanguages = []string{"ru", "en", "nl", "de"}
		result, err := engine.Translate(context.Background(), req)
		s.Require().NoError(err)
		s.Equal("en", result.Target)
		s.Equal([]adapterCall{{"ru", "en", "привет"}}, adapter.snapshot())
	})
	s.Run("no suitable automatic target does not send", func() {
		adapter := &recordingAdapter{}
		engine := testEngine(adapter, newTestOperationClock())
		defer engine.Close()
		req := request("ru", "ru", "привет")
		req.PreferredLanguages = []string{"ru"}
		result, err := engine.Translate(context.Background(), req)
		s.Require().NoError(err)
		s.True(result.NoSuitableTarget)
		s.Empty(adapter.snapshot())
	})
}

func (s *operationSuite) TestPreferredLanguageDirectionMatrix() {
	for _, tc := range []struct {
		name, source, provisional, actual, target string
		prefs                                     []string
	}{
		{
			name: "Chinese auto to Russian", source: "auto", provisional: "ru", actual: "zh-hans",
			target: "ru", prefs: []string{"ru", "en", "nl", "de"},
		},
		{
			name: "English source to Russian", source: "en", provisional: "ru", actual: "en",
			target: "ru", prefs: []string{"ru", "en", "nl", "de"},
		},
		{
			name: "English auto to Russian", source: "auto", provisional: "ru", actual: "en",
			target: "ru", prefs: []string{"ru", "en", "nl", "de"},
		},
		{
			name: "skip unsupported Russian target for Russian source", source: "ru", provisional: "ru",
			actual: "ru", target: "nl", prefs: []string{"zh-hant", "nl", "de"},
		},
	} {
		s.Run(tc.name, func() {
			adapter := &recordingAdapter{replies: []adapterReply{
				{result: exchange{Text: "translated", Source: tc.actual}},
			}}
			engine := testEngine(adapter, newTestOperationClock())
			defer engine.Close()
			req := request(tc.source, tc.provisional, "original")
			req.PreferredLanguages = tc.prefs
			result, err := engine.Translate(context.Background(), req)
			s.Require().NoError(err)
			s.Equal(tc.target, result.Target)
			s.Equal(tc.actual, result.Source)
			s.Len(adapter.snapshot(), 1)
		})
	}
	s.Run("explicit de to fr does not resolve preferences", func() {
		adapter := &recordingAdapter{replies: []adapterReply{{result: exchange{Text: "bonjour", Source: "de"}}}}
		engine := testEngine(adapter, newTestOperationClock())
		defer engine.Close()
		result, err := engine.Translate(context.Background(), request("de", "fr", "hello"))
		s.Require().NoError(err)
		s.Equal("fr", result.Target)
		s.Equal([]adapterCall{{"de", "fr", "hello"}}, adapter.snapshot())
	})
}

func (s *operationSuite) TestUnsupportedPreferredTargetsAreSkipped() {
	capabilities, err := translationlanguage.NewCapabilities(translationlanguage.Definition{
		SourceCodes:     map[string]string{"ru": "ru"},
		TargetCodes:     map[string]string{"ru": "ru", "nl": "nl"},
		NormalizeSource: map[string]string{}, NormalizeTarget: map[string]string{},
		SourceMatches: map[string]string{}, AutoTargets: []string{"ru", "nl"},
	})
	s.Require().NoError(err)
	adapter := &recordingAdapter{replies: []adapterReply{{result: exchange{Text: "result", Source: "ru"}}}}
	engine := testEngine(adapter, newTestOperationClock())
	defer engine.Close()
	engine.providers["yandex"].metadata.Capabilities = capabilities
	req := request("ru", "ru", "original")
	req.PreferredLanguages = []string{"ru", "en", "nl", "de"}
	result, err := engine.Translate(context.Background(), req)
	s.Require().NoError(err)
	s.Equal("nl", result.Target)
	s.Equal([]adapterCall{{"ru", "nl", "original"}}, adapter.snapshot())
}

func (s *operationSuite) TestDetectedLanguageAndUnknownSourceResults() {
	s.Run("third language detection retains canonical direction", func() {
		adapter := &recordingAdapter{replies: []adapterReply{{result: exchange{Text: "こんにちは", Source: "fr"}}}}
		engine := testEngine(adapter, newTestOperationClock())
		defer engine.Close()
		result, err := engine.Translate(context.Background(), request("auto", "ja", "bonjour"))
		s.Require().NoError(err)
		s.Equal("fr", result.Source)
		s.Equal("ja", result.Target)
		s.Equal("こんにちは", result.Text)
		s.Len(adapter.snapshot(), 1)
	})
	s.Run("unknown source succeeds and warns only when unchanged", func() {
		adapter := &recordingAdapter{replies: []adapterReply{{result: exchange{Text: "hello", Source: ""}}}}
		engine := testEngine(adapter, newTestOperationClock())
		defer engine.Close()
		result, err := engine.Translate(context.Background(), request("auto", "ru", "hello"))
		s.Require().NoError(err)
		s.True(result.UnknownSource)
		s.True(result.UnchangedWarning)
		s.Empty(result.Source)
	})
}

func (s *operationSuite) TestAsymmetricSourceDetectionCorrectsEvenWhenInitialTargetDiffers() {
	adapter := &recordingAdapter{replies: []adapterReply{
		{result: exchange{Text: "first", Source: "en"}},
		{result: exchange{Text: "corrected", Source: "en"}},
	}}
	engine := testEngine(adapter, newTestOperationClock())
	defer engine.Close()
	caps, err := translationlanguage.NewCapabilities(translationlanguage.Definition{
		SourceCodes: map[string]string{"en": "en"}, TargetCodes: map[string]string{"ru": "ru", "de": "de"},
		AutoTargets: []string{"de"},
	})
	s.Require().NoError(err)
	engine.providers["yandex"].metadata.Capabilities = caps
	req := request("auto", "de", "original")
	req.PreferredLanguages = []string{"ru", "en", "nl", "de"}
	result, err := engine.Translate(context.Background(), req)
	s.Require().NoError(err)
	s.Equal("ru", result.Target)
	s.Equal("corrected", result.Text)
	s.Equal([]adapterCall{{"auto", "de", "original"}, {"en", "ru", "original"}}, adapter.snapshot())
}

func (s *operationSuite) TestTimedOutCorrectionDiscardsFirstAnswer() {
	adapter := &recordingAdapter{replies: []adapterReply{
		{result: exchange{Text: "first", Source: "ru"}}, {err: context.DeadlineExceeded},
	}}
	engine := testEngine(adapter, newTestOperationClock())
	defer engine.Close()
	req := request("auto", "ru", "original")
	req.PreferredLanguages = []string{"ru", "en"}
	result, err := engine.Translate(context.Background(), req)
	s.Require().Error(err)
	s.Equal(Timeout, operationError(err).Category)
	s.Empty(result.Text)
	s.Equal([]adapterCall{{"auto", "ru", "original"}, {"ru", "en", "original"}}, adapter.snapshot())
}

func (s *operationSuite) TestCorrectedSourceMismatchNeverPublishesIntermediateEcho() {
	adapter := &recordingAdapter{replies: []adapterReply{
		{result: exchange{Text: "same", Source: "ru"}},
		{result: exchange{Text: "wrong", Source: "en"}},
	}}
	engine := testEngine(adapter, newTestOperationClock())
	defer engine.Close()
	req := request("auto", "ru", "same")
	req.PreferredLanguages = []string{"ru", "en"}
	result, err := engine.Translate(context.Background(), req)
	s.Equal(InvalidResponse, operationError(err).Category)
	s.Empty(result.Text)
	s.Len(adapter.snapshot(), 2)
}

func (s *operationSuite) TestAdmissionSpacingBusyCancellationAndCooldown() {
	s.Run("one second spacing is per logical operation", func() {
		adapter := &recordingAdapter{replies: []adapterReply{
			{result: exchange{Text: "one", Source: "en"}},
			{result: exchange{Text: "two", Source: "en"}},
		}}
		clock := newTestOperationClock()
		engine := testEngine(adapter, clock)
		defer engine.Close()
		_, err := engine.Translate(context.Background(), request("en", "ru", "one"))
		s.Require().NoError(err)
		_, err = engine.Translate(context.Background(), request("en", "ru", "two"))
		s.Require().NoError(err)
		s.Equal([]time.Duration{0, time.Second}, clock.snapshot())
	})
	s.Run("active request is Busy and does not queue", func() {
		started, release := make(chan struct{}), make(chan struct{})
		adapter := &recordingAdapter{replies: []adapterReply{{
			result: exchange{Text: "ok", Source: "en"}, started: started, release: release,
		}}}
		engine := testEngine(adapter, newTestOperationClock())
		defer engine.Close()
		done := make(chan error, 1)
		go func() { _, err := engine.Translate(context.Background(), request("en", "ru", "first")); done <- err }()
		<-started
		_, err := engine.Translate(context.Background(), request("en", "ru", "obsolete"))
		s.Equal(Busy, operationError(err).Category)
		s.Len(adapter.snapshot(), 1)
		close(release)
		s.NoError(<-done)
	})
	s.Run("spacing wait honors cancellation", func() {
		adapter := &recordingAdapter{replies: []adapterReply{{result: exchange{Text: "first", Source: "en"}}}}
		clock := newTestOperationClock()
		engine := testEngine(adapter, clock)
		defer engine.Close()
		_, err := engine.Translate(context.Background(), request("en", "ru", "first"))
		s.Require().NoError(err)
		waiting := make(chan struct{})
		clock.wait = func(ctx context.Context, delay time.Duration) error {
			if delay <= 0 {
				return ctx.Err()
			}
			close(waiting)
			<-ctx.Done()
			return ctx.Err()
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { _, translateErr := engine.Translate(ctx, request("en", "ru", "second")); done <- translateErr }()
		<-waiting
		cancel()
		s.Equal(Cancelled, operationError(<-done).Category)
		s.Len(adapter.snapshot(), 1)
	})
}

func (s *operationSuite) TestCloseCancelsAndJoinsActiveOperation() {
	started := make(chan struct{})
	adapter := &recordingAdapter{replies: []adapterReply{{
		started: started,
		release: make(chan struct{}),
	}}}
	engine := testEngine(adapter, newTestOperationClock())
	done := make(chan error, 1)
	go func() {
		_, err := engine.Translate(context.Background(), request("en", "ru", "text"))
		done <- err
	}()
	<-started
	engine.Close()
	s.Equal(Cancelled, operationError(<-done).Category)
}

func (s *operationSuite) TestAdapterUsesOneTwelveSecondOperationDeadline() {
	deadlines := make(chan time.Time, 2)
	adapter := &recordingAdapter{replies: []adapterReply{
		{result: exchange{Text: "привет", Source: "ru"}, deadline: deadlines},
		{result: exchange{Text: "hello", Source: "ru"}, deadline: deadlines},
	}}
	engine := testEngine(adapter, newTestOperationClock())
	defer engine.Close()
	req := request("auto", "ru", "привет")
	req.PreferredLanguages = []string{"ru", "en"}
	_, err := engine.Translate(context.Background(), req)
	s.Require().NoError(err)
	first, second := <-deadlines, <-deadlines
	s.Equal(first, second)
	s.InDelta(12*time.Second, time.Until(first), float64(300*time.Millisecond))
}

func (s *operationSuite) TestRateLimitSharesRetryAfterAndDefaultCooldown() {
	for _, tc := range []struct {
		name  string
		retry time.Duration
	}{{"explicit", 7 * time.Second}, {"default", 0}} {
		s.Run(tc.name, func() {
			adapter := &recordingAdapter{replies: []adapterReply{{
				err: &Error{Category: RateLimited, RetryAfter: tc.retry},
			}}}
			clock := newTestOperationClock()
			engine := testEngine(adapter, clock)
			defer engine.Close()
			_, err := engine.Translate(context.Background(), request("en", "ru", "first"))
			s.Equal(RateLimited, operationError(err).Category)
			_, err = engine.Translate(context.Background(), request("en", "ru", "second"))
			rateErr := operationError(err)
			s.Require().NotNil(rateErr)
			s.Equal(RateLimited, rateErr.Category)
			want := tc.retry
			if want <= 0 {
				want = defaultCooldown
			}
			s.Equal(want, rateErr.RetryAfter)
			s.Len(adapter.snapshot(), 1)
		})
	}
}

func (s *operationSuite) TestUniversalResponseValidation() {
	for _, test := range []struct {
		name    string
		source  string
		item    exchange
		invalid bool
		actual  string
	}{
		{name: "Japanese detection", source: "auto", item: exchange{Text: "bonjour", Source: "ja"}, actual: "ja"},
		{name: "missing explicit detection", source: "ja", item: exchange{Text: "bonjour"}},
		{name: "uninterpretable detection", source: "auto", item: exchange{Text: "bonjour", Source: "not-a-language"}},
		{name: "contradictory source", source: "ja", item: exchange{Text: "bonjour", Source: "ru"}, invalid: true},
		{name: "contradictory target", source: "auto", item: exchange{Text: "bonjour", Target: "ru"}, invalid: true},
		{name: "invalid target", source: "auto", item: exchange{Text: "bonjour", Target: "unknown"}, invalid: true},
		{name: "invalid text", source: "auto", item: exchange{Text: "\xff"}, invalid: true},
	} {
		s.Run(test.name, func() {
			adapter := &recordingAdapter{replies: []adapterReply{{result: test.item}}}
			engine := testEngine(adapter, newTestOperationClock())
			defer engine.Close()
			result, err := engine.Translate(context.Background(), request(test.source, "fr", "こんにちは"))
			if test.invalid {
				s.Require().Error(err)
				s.Equal(InvalidResponse, operationError(err).Category)
				s.Empty(result.Text)
				return
			}
			s.Require().NoError(err)
			s.Equal(test.actual, result.Source)
			s.Equal("fr", result.Target)
			s.Equal(test.actual == "", result.UnknownSource)
		})
	}
}
