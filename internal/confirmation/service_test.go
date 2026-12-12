package confirmation

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/suite"
)

type serviceSuite struct{ suite.Suite }

func TestServiceSuite(t *testing.T) { suite.Run(t, new(serviceSuite)) }

func request() Request {
	return Request{
		Title: "Delete shortcut?", Message: "This removes the saved shortcut.",
		ConfirmLabel: "Delete", CancelLabel: "Keep shortcut", Source: "shortcut:42:revision:3",
	}
}

func (s *serviceSuite) ready() (*Service, *Presenter) {
	service := New()
	s.T().Cleanup(service.Close)
	presenter, err := service.Attach()
	s.Require().NoError(err)
	presenter.SetVisible(true)
	return service, presenter
}

func (s *serviceSuite) submit(service *Service, ctx context.Context) Ticket {
	ticket, err := service.Submit(ctx, request())
	s.Require().NoError(err)
	return ticket
}

func (s *serviceSuite) result(ticket Ticket, expected Outcome) {
	select {
	case actual, open := <-ticket.Result:
		s.Require().True(open)
		s.Equal(expected, actual)
	case <-time.After(time.Second):
		s.FailNow("confirmation result was not delivered")
	}
	select {
	case _, open := <-ticket.Result:
		s.False(open, "only one terminal result may be delivered")
	case <-time.After(time.Second):
		s.Fail("result channel must close after its terminal value")
	}
}

func (s *serviceSuite) TestDiscardRequiresExplicitChoice() {
	service, presenter := s.ready()
	ticket := s.submit(service, context.Background())
	s.False(presenter.Resolve(ticket.ID, Discarded))
	s.True(presenter.Resolve(ticket.ID, Cancelled))
	s.result(ticket, Cancelled)
	r := request()
	r.DiscardLabel = "Discard"
	ticket, err := service.Submit(context.Background(), r)
	s.Require().NoError(err)
	s.True(presenter.Resolve(ticket.ID, Discarded))
	s.result(ticket, Discarded)
}

func (s *serviceSuite) TestTerminalDecisionsAndSafeInitialAction() {
	for _, kind := range []Kind{Default, Warning, Destructive} {
		for _, initial := range []Action{CancelAction, ConfirmAction} {
			for _, outcome := range []Outcome{Confirmed, Cancelled, Dismissed} {
				service, presenter := s.ready()
				r := request()
				r.Kind, r.InitialAction = kind, initial
				r.Information = "<b>Keep this as plain text.</b>"
				r.Icon = DeleteIcon
				ticket, err := service.Submit(context.Background(), r)
				s.Require().NoError(err)
				model, shown := presenter.Current()
				s.Require().True(shown)
				s.Equal(ticket.ID, model.ID)
				if kind != Default {
					r.InitialAction = CancelAction
				}
				s.Equal(r, model.Request)
				s.False(presenter.Resolve(ticket.ID, Outcome(99)))
				s.True(presenter.Resolve(ticket.ID, outcome))
				s.False(presenter.Resolve(ticket.ID, Confirmed))
				s.result(ticket, outcome)
				_, shown = presenter.Current()
				s.False(shown)
			}
		}
	}
}

func (s *serviceSuite) TestAdmissionAndNoReplacement() {
	service := New()
	s.T().Cleanup(service.Close)
	rejected, err := service.Submit(context.Background(), request())
	s.ErrorIs(err, ErrUnavailable)
	s.Nil(rejected.Result)
	presenter, err := service.Attach()
	s.Require().NoError(err)
	_, err = service.Submit(context.Background(), request())
	s.ErrorIs(err, ErrUnavailable)
	presenter.SetVisible(true)
	active := s.submit(service, context.Background())
	_, err = service.Attach()
	s.ErrorIs(err, ErrBusy)
	rejected, err = service.Submit(context.Background(), request())
	s.ErrorIs(err, ErrBusy)
	s.Nil(rejected.Result)
	model, shown := presenter.Current()
	s.Require().True(shown)
	s.Equal(active.ID, model.ID)
	s.True(presenter.Resolve(active.ID, Cancelled))
	s.result(active, Cancelled)
	service.Close()
	_, err = service.Submit(context.Background(), request())
	s.ErrorIs(err, ErrStopped)
	_, err = service.Attach()
	s.ErrorIs(err, ErrStopped)
}

func (s *serviceSuite) TestInvalidAndPreCancelledRequestsNeverDisplay() {
	service, presenter := s.ready()
	invalid := []Request{request(), request(), request(), request(), request(), request(), request(), request()}
	invalid[0].Title = " "
	invalid[1].Message = "\t"
	invalid[2].ConfirmLabel = ""
	invalid[3].CancelLabel = ""
	invalid[4].Source = " "
	invalid[5].Kind = Kind(99)
	invalid[6].InitialAction = Action(99)
	invalid[7].Icon = "https://example.com/untrusted.svg"
	for _, r := range invalid {
		ticket, err := service.Submit(context.Background(), r)
		s.ErrorIs(err, ErrInvalid)
		s.Nil(ticket.Result)
	}
	var nilContext context.Context
	_, err := service.Submit(nilContext, request())
	s.ErrorIs(err, ErrInvalid)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ticket, err := service.Submit(ctx, request())
	s.ErrorIs(err, context.Canceled)
	s.Nil(ticket.Result)
	_, shown := presenter.Current()
	s.False(shown)
	select {
	case <-presenter.Changes():
		s.Fail("rejected requests must not wake the presenter")
	default:
	}
}

func (s *serviceSuite) TestContextCancellationReleasesWaiterWithoutPresenter() {
	service, presenter := s.ready()
	ctx, cancel := context.WithCancel(context.Background())
	s.T().Cleanup(cancel)
	ticket := s.submit(service, ctx)
	cancel()
	s.result(ticket, Dismissed)
	_, shown := presenter.Current()
	s.False(shown)
	s.False(presenter.Resolve(ticket.ID, Confirmed))
}

func (s *serviceSuite) TestDeterministicConfirmVersusCancellationOrdering() {
	s.Run("cancel before confirm", func() {
		service, presenter := s.ready()
		ctx, cancel := context.WithCancel(context.Background())
		s.T().Cleanup(cancel)
		ticket := s.submit(service, ctx)
		cancel()
		// Do not wait for AfterFunc: cancellation must be observed by Resolve itself.
		s.False(presenter.Resolve(ticket.ID, Confirmed))
		s.result(ticket, Dismissed)
	})
	s.Run("confirm before cancel", func() {
		service, presenter := s.ready()
		ctx, cancel := context.WithCancel(context.Background())
		s.T().Cleanup(cancel)
		ticket := s.submit(service, ctx)
		s.True(presenter.Resolve(ticket.ID, Confirmed))
		cancel()
		service.CancelSource(request().Source)
		presenter.SetVisible(false)
		service.Close()
		s.result(ticket, Confirmed)
	})
}

func (s *serviceSuite) TestSourceAndStaleIDsCannotAffectNewRequest() {
	service, presenter := s.ready()
	ctx, cancel := context.WithCancel(context.Background())
	s.T().Cleanup(cancel)
	old := s.submit(service, ctx)
	s.False(service.CancelSource("other-screen"))
	s.True(service.CancelSource(request().Source))
	s.result(old, Dismissed)
	current := s.submit(service, context.Background())
	s.NotEqual(old.ID, current.ID)
	cancel()
	s.False(presenter.Resolve(old.ID, Confirmed))
	s.False(presenter.Resolve(0, Cancelled))
	model, shown := presenter.Current()
	s.Require().True(shown)
	s.Equal(current.ID, model.ID)
	s.True(presenter.Resolve(current.ID, Confirmed))
	s.result(current, Confirmed)
	s.False(service.CancelSource(request().Source))
}

func (s *serviceSuite) TestHideDetachAndShutdownDismissWithoutResurrection() {
	for _, event := range []string{"hide", "detach", "shutdown"} {
		s.Run(event, func() {
			service, presenter := s.ready()
			ticket := s.submit(service, context.Background())
			switch event {
			case "hide":
				presenter.SetVisible(false)
				_, err := service.Submit(context.Background(), request())
				s.ErrorIs(err, ErrUnavailable)
				presenter.SetVisible(true)
			case "detach":
				presenter.Close()
				presenter.Close()
			case "shutdown":
				service.Close()
				service.Close()
			}
			s.result(ticket, Dismissed)
			_, shown := presenter.Current()
			s.False(shown)
			s.False(presenter.Resolve(ticket.ID, Confirmed))
			if event != "hide" {
				// A coalesced wake-up may precede channel closure.
				for range presenter.Changes() {
				}
			}
		})
	}
}

func (s *serviceSuite) TestOldPresenterCannotControlReplacement() {
	service, old := s.ready()
	old.Close()
	presenter, err := service.Attach()
	s.Require().NoError(err)
	presenter.SetVisible(true)
	ticket := s.submit(service, context.Background())
	old.SetVisible(false)
	old.Close()
	s.False(old.Resolve(ticket.ID, Confirmed))
	_, shown := old.Current()
	s.False(shown)
	model, shown := presenter.Current()
	s.Require().True(shown)
	s.Equal(ticket.ID, model.ID)
	s.True(presenter.Resolve(ticket.ID, Cancelled))
	s.result(ticket, Cancelled)
}

func (s *serviceSuite) TestConcurrentAdmissionAndRepeatedDecisions() {
	service, presenter := s.ready()
	const workers = 32
	tickets := make(chan Ticket, workers)
	errors := make(chan error, workers)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			ticket, err := service.Submit(context.Background(), request())
			if err != nil {
				errors <- err
				return
			}
			tickets <- ticket
		})
	}
	wg.Wait()
	close(tickets)
	close(errors)
	s.Require().Len(tickets, 1)
	s.Len(errors, workers-1)
	for err := range errors {
		s.ErrorIs(err, ErrBusy)
	}
	ticket := <-tickets
	winners := make(chan Outcome, workers)
	for i := range workers {
		wg.Go(func() {
			outcome := Cancelled
			if i%2 == 0 {
				outcome = Confirmed
			}
			if presenter.Resolve(ticket.ID, outcome) {
				winners <- outcome
			}
		})
	}
	wg.Wait()
	close(winners)
	s.Require().Len(winners, 1)
	s.result(ticket, <-winners)
}

func (s *serviceSuite) TestSlowPresenterAndUnreadResultsDoNotBlockLifecycle() {
	service, presenter := s.ready()
	// Never read Changes or the first result until all lifecycle operations have finished.
	first := s.submit(service, context.Background())
	s.True(presenter.Resolve(first.ID, Cancelled))
	second := s.submit(service, context.Background())
	presenter.SetVisible(false)
	presenter.SetVisible(true)
	third := s.submit(service, context.Background())
	service.Close()
	s.result(first, Cancelled)
	s.result(second, Dismissed)
	s.result(third, Dismissed)
}
