package translation

import (
	"net/http"
	"time"

	"runix/internal/translationwire"
)

func guardedBingClient(base *http.Client) *http.Client {
	client := *base
	paced := &pacedTransport{next: translationwire.BingTransport(base.Transport), token: make(chan struct{}, 1)}
	paced.token <- struct{}{}
	client.Transport = paced
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client
}

func guardedYandexClient(base *http.Client) *http.Client {
	client := *base
	paced := &pacedTransport{next: translationwire.YandexTransport(base.Transport), token: make(chan struct{}, 1)}
	paced.token <- struct{}{}
	client.Transport = paced
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client
}

type pacedTransport struct {
	next  http.RoundTripper
	token chan struct{}
	last  time.Time
}

func (t *pacedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	select {
	case <-req.Context().Done():
		return nil, req.Context().Err()
	case <-t.token:
	}
	defer func() { t.token <- struct{}{} }()
	if !t.last.IsZero() {
		wait := time.Until(t.last.Add(time.Second))
		if wait > 0 {
			timer := time.NewTimer(wait)
			defer timer.Stop()
			select {
			case <-req.Context().Done():
				return nil, req.Context().Err()
			case <-timer.C:
			}
		}
	}
	resp, err := t.next.RoundTrip(req)
	t.last = time.Now()
	return resp, err
}
