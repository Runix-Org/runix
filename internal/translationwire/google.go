package translationwire

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"unicode/utf8"
)

// GoogleTransport admits only the selected single-item endpoint and complete segment responses.
func GoogleTransport(next http.RoundTripper) http.RoundTripper { return googleTransport{next: next} }

type googleTransport struct{ next http.RoundTripper }

func (t googleTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Method != http.MethodGet || req.URL.Scheme != "https" ||
		!strings.EqualFold(req.URL.Host, "translate.googleapis.com") || req.URL.Path != "/translate_a/single" {
		return nil, errors.New("blocked provider recipient")
	}
	resp, err := t.next.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	if resp == nil || resp.Body == nil {
		return nil, InvalidResponseError{}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, &StatusError{StatusCode: resp.StatusCode, RetryAfter: resp.Header.Get("Retry-After")}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, responseLimit+1))
	if err != nil || len(body) > responseLimit || !utf8.Valid(body) {
		return nil, InvalidResponseError{}
	}
	var rows []json.RawMessage
	if json.Unmarshal(body, &rows) != nil || len(rows) < 3 {
		return nil, InvalidResponseError{}
	}
	var segments [][]json.RawMessage
	if json.Unmarshal(rows[0], &segments) != nil || len(segments) == 0 {
		return nil, InvalidResponseError{}
	}
	for _, segment := range segments {
		if len(segment) < 2 {
			return nil, InvalidResponseError{}
		}
		// dt=rm adds target and/or source pronunciation, without translation text.
		if string(segment[0]) == "null" && string(segment[1]) == "null" {
			if len(segment) < 3 || len(segment) > 4 {
				return nil, InvalidResponseError{}
			}
			hasPronunciation := false
			for _, field := range segment[2:] {
				if string(field) == "null" {
					continue
				}
				var pronunciation string
				if json.Unmarshal(field, &pronunciation) != nil {
					return nil, InvalidResponseError{}
				}
				hasPronunciation = true
			}
			if !hasPronunciation {
				return nil, InvalidResponseError{}
			}
			continue
		}
		var text, original string
		if string(segment[0]) == "null" || string(segment[1]) == "null" ||
			json.Unmarshal(segment[0], &text) != nil || json.Unmarshal(segment[1], &original) != nil {
			return nil, InvalidResponseError{}
		}
	}
	if string(rows[2]) != "null" {
		var detected string
		if json.Unmarshal(rows[2], &detected) != nil {
			return nil, InvalidResponseError{}
		}
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	return resp, nil
}
