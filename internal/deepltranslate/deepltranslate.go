package deepltranslate

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/imroc/req/v3"
	"runix/internal/translationlanguage"
)

const (
	translateURL = "https://oneshot-free.www.deepl.com/v1/translate"
	lookupURL    = "https://itunes.apple.com/lookup?id=1552407475&country=us"
	maxResponse  = 1 << 20
)

var adapterCapabilities = translationlanguage.ForProvider("deepl")

type Error struct {
	Status     int
	RetryAfter time.Duration
	Kind       string
}

func (e *Error) Error() string { return "DeepL translation " + e.Kind }

type Result struct{ Text, Source string }

type Client struct {
	mu         sync.Mutex
	transport  *req.Transport
	http       *http.Client
	version    string
	instanceID string
	sessionID  string
	closed     bool
}

var identity = struct {
	sync.Once
	instance, session string
}{}

// New captures the supplied route and creates an independently owned transport.
func New(base *http.Transport) (*Client, error) {
	if base == nil {
		return nil, &Error{Kind: "network"}
	}
	identity.Do(func() { identity.instance = randomID(); identity.session = randomID() })
	reqClient := req.NewClient().SetTLSFingerprintSafari()
	transport := reqClient.Transport
	transport.Proxy = base.Proxy
	transport.DialContext = base.DialContext
	tlsConfig := cloneTLS(base.TLSClientConfig)
	transport.TLSClientConfig = tlsConfig
	transport.TLSHandshakeTimeout = base.TLSHandshakeTimeout
	transport.ResponseHeaderTimeout = base.ResponseHeaderTimeout
	transport.ExpectContinueTimeout = base.ExpectContinueTimeout
	transport.DisableKeepAlives = base.DisableKeepAlives
	transport.MaxIdleConns = base.MaxIdleConns
	transport.MaxIdleConnsPerHost = base.MaxIdleConnsPerHost
	transport.MaxConnsPerHost = base.MaxConnsPerHost
	transport.IdleConnTimeout = base.IdleConnTimeout
	transport.DisableHTTP3()
	if tlsConfig.ServerName != "" || tlsConfig.VerifyPeerCertificate != nil || tlsConfig.VerifyConnection != nil {
		handshake := transport.TLSHandshakeContext
		transport.TLSHandshakeContext = func(
			ctx context.Context, addr string, plain net.Conn,
		) (net.Conn, *tls.ConnectionState, error) {
			if tlsConfig.ServerName != "" {
				_, port, err := net.SplitHostPort(addr)
				if err != nil {
					port = "443"
				}
				addr = net.JoinHostPort(tlsConfig.ServerName, port)
			}
			conn, state, err := handshake(ctx, addr, plain)
			if err != nil {
				return nil, nil, err
			}
			if state == nil {
				_ = conn.Close()
				return nil, nil, errors.New("TLS handshake returned no state")
			}
			if tlsConfig.VerifyPeerCertificate != nil {
				rawCerts := make([][]byte, len(state.PeerCertificates))
				for i, cert := range state.PeerCertificates {
					rawCerts[i] = cert.Raw
				}
				if verifyErr := tlsConfig.VerifyPeerCertificate(rawCerts, state.VerifiedChains); verifyErr != nil {
					_ = conn.Close()
					return nil, nil, verifyErr
				}
			}
			if tlsConfig.VerifyConnection != nil {
				if verifyErr := tlsConfig.VerifyConnection(*state); verifyErr != nil {
					_ = conn.Close()
					return nil, nil, verifyErr
				}
			}
			return conn, state, nil
		}
	}
	c := &Client{
		transport: transport,
		http: &http.Client{
			Transport:     transport,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		instanceID: identity.instance, sessionID: identity.session,
	}
	return c, nil
}

func cloneTLS(in *tls.Config) *tls.Config {
	if in == nil {
		return &tls.Config{}
	}
	return in.Clone()
}

func (c *Client) Translate(ctx context.Context, source, target, text string) (Result, error) {
	if ctx == nil {
		return Result{}, &Error{Kind: "invalid_input"}
	}
	if ctx.Err() != nil {
		return Result{}, classify(ctx, ctx.Err())
	}
	capabilities := adapterCapabilities
	wireTarget := capabilities.TargetCode(target)
	if source != "" && source != "auto" && capabilities.SourceCode(source) == "" ||
		wireTarget == "" || text == "" || !utf8.ValidString(text) {
		return Result{}, &Error{Kind: "invalid_input"}
	}
	units := 0
	for _, r := range text {
		units++
		if r > 0xffff {
			units++
		}
		if units > 1500 {
			return Result{}, &Error{Kind: "too_long"}
		}
	}
	c.mu.Lock()
	if c.closed {
		c.mu.Unlock()
		return Result{}, &Error{Kind: "network"}
	}
	c.mu.Unlock()
	version, err := c.appVersion(ctx)
	if err != nil {
		return Result{}, err
	}
	target = wireTarget
	body := translateRequest{
		Text: []string{text}, UsageType: "translate", TargetLang: target,
		AppInformation: appInformation{
			OS: "iOS", OSVersion: "26.0", AppBuild: "5443737", AppVersion: version,
			InstanceID: c.instanceID, SessionID: c.sessionID,
		},
	}
	if source != "" && source != "auto" {
		body.SourceLang = capabilities.SourceCode(source)
	}
	encoded, _ := json.Marshal(body)
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, translateURL, bytes.NewReader(encoded))
	setHeaders(req, version)
	resp, err := c.http.Do(req)
	if err != nil {
		return Result{}, classify(ctx, err)
	}
	defer resp.Body.Close()
	data, err := readBounded(resp.Body)
	if err != nil {
		return Result{}, &Error{Kind: "invalid_response"}
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return Result{}, statusError(resp)
	}
	if !utf8.Valid(data) {
		return Result{}, &Error{Kind: "invalid_response"}
	}
	var payload struct {
		Translations []struct {
			Text     string `json:"text"`
			Detected string `json:"detected_source_language"`
		} `json:"translations"`
		Message string `json:"message"`
	}
	if json.Unmarshal(data, &payload) != nil || len(payload.Translations) != 1 ||
		strings.TrimSpace(payload.Translations[0].Text) == "" || strings.TrimSpace(payload.Message) != "" {
		return Result{}, &Error{Kind: "invalid_response"}
	}
	actual := capabilities.NormalizeSource(payload.Translations[0].Detected)
	if source != "" && source != "auto" && actual != "" && !capabilities.MatchesSource(source, actual) {
		return Result{}, &Error{Kind: "invalid_response"}
	}
	return Result{Text: payload.Translations[0].Text, Source: actual}, nil
}

type translateRequest struct {
	Text           []string       `json:"text"`
	UsageType      string         `json:"usage_type"`
	SourceLang     string         `json:"source_lang,omitempty"`
	TargetLang     string         `json:"target_lang"`
	AppInformation appInformation `json:"app_information"`
}
type appInformation struct {
	OS         string `json:"os"`
	OSVersion  string `json:"os_version"`
	AppBuild   string `json:"app_build"`
	AppVersion string `json:"app_version"`
	InstanceID string `json:"instance_id"`
	SessionID  string `json:"session_id"`
}

func setHeaders(r *http.Request, version string) {
	r.Header.Set("Authorization", "None")
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json")
	r.Header.Set("User-Agent", "DeepL/"+version+" CFNetwork/3826.600.41 Darwin/25.0.0")
	r.Header.Set("x-app-os", "iOS")
	r.Header.Set("x-app-os-version", "26.0")
	r.Header.Set("x-app-build", "5443737")
	r.Header.Set("x-app-version", version)
	r.Header.Set("x-app-instance-id", identity.instance)
	r.Header.Set("x-app-session-id", identity.session)
}

func (c *Client) appVersion(ctx context.Context) (string, error) {
	c.mu.Lock()
	version := c.version
	c.mu.Unlock()
	if version != "" {
		return version, nil
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(lookupCtx, http.MethodGet, lookupURL, nil)
	resp, err := c.http.Do(req)
	if err != nil {
		return "", classify(lookupCtx, err)
	}
	defer resp.Body.Close()
	data, err := readBounded(resp.Body)
	if err != nil {
		return "", &Error{Kind: "invalid_response"}
	}
	if resp.StatusCode != http.StatusOK {
		return "", statusError(resp)
	}
	var payload struct {
		Results []struct {
			TrackID  int    `json:"trackId"`
			BundleID string `json:"bundleId"`
			Seller   string `json:"sellerName"`
			Version  string `json:"version"`
		} `json:"results"`
	}
	if json.Unmarshal(data, &payload) != nil || len(payload.Results) != 1 {
		return "", &Error{Kind: "invalid_response"}
	}
	app := payload.Results[0]
	if app.TrackID != 1552407475 || app.BundleID != "com.linguee.DeepLMobileTranslator" ||
		app.Seller != "DeepL SE" || strings.TrimSpace(app.Version) == "" {
		return "", &Error{Kind: "invalid_response"}
	}
	c.mu.Lock()
	if c.version == "" {
		c.version = app.Version
	}
	version = c.version
	c.mu.Unlock()
	return version, nil
}

func readBounded(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, maxResponse+1))
	if err != nil || len(data) > maxResponse {
		return nil, errors.New("response too large")
	}
	return data, nil
}

func statusError(resp *http.Response) error {
	e := &Error{Status: resp.StatusCode, Kind: "network"}
	switch resp.StatusCode {
	case 401, 403, 451:
		e.Kind = "access_denied"
	case 429:
		e.Kind = "rate_limited"
	}
	if raw := resp.Header.Get("Retry-After"); raw != "" {
		if seconds, err := strconv.Atoi(raw); err == nil && seconds >= 0 {
			e.RetryAfter = time.Duration(seconds) * time.Second
		} else if date, err := http.ParseTime(raw); err == nil {
			e.RetryAfter = time.Until(date)
			if e.RetryAfter < 0 {
				e.RetryAfter = 0
			}
		}
	}
	return e
}

func classify(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return &Error{Kind: "timeout"}
		}
		return &Error{Kind: "cancelled"}
	}
	return &Error{Kind: "network"}
}

func randomID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("unable to initialize DeepL identity")
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func (c *Client) Close() {
	c.mu.Lock()
	if !c.closed {
		c.closed = true
		if c.transport != nil {
			c.transport.CloseIdleConnections()
		}
	}
	c.mu.Unlock()
}
