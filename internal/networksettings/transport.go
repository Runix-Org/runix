package networksettings

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type dynamicTransport struct {
	current atomic.Pointer[policyTransport]
	loadMu  sync.Mutex
	load    func(context.Context) error
}
type policyTransport struct{ rt http.RoundTripper }

func (d *dynamicTransport) set(rt http.RoundTripper) {
	old := d.current.Swap(&policyTransport{rt: rt})
	if old != nil {
		old.close()
	}
}

func (d *dynamicTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if d.load != nil {
		d.loadMu.Lock()
		err := d.load(r.Context())
		d.loadMu.Unlock()
		if err != nil {
			return nil, errors.New("proxy credentials unavailable")
		}
	}
	p := d.current.Load()
	if p == nil {
		return nil, errors.New("proxy policy unavailable")
	}
	return p.rt.RoundTrip(r)
}

func (p *policyTransport) close() {
	if c, ok := p.rt.(interface{ CloseIdleConnections() }); ok {
		c.CloseIdleConnections()
	}
}

func (d *dynamicTransport) close() {
	if p := d.current.Swap(nil); p != nil {
		p.close()
	}
}

type redactingTransport struct{ base http.RoundTripper }

func (r *redactingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := r.base.RoundTrip(req)
	if err != nil {
		return resp, errors.New("proxy request failed")
	}
	return resp, nil
}

// NewDirectClient returns an HTTP client that connects without using a proxy.
// The caller owns the client and should close its idle connections when done.
func NewDirectClient() *http.Client {
	if t := newBaseTransport(); t != nil {
		return &http.Client{Transport: t}
	}
	return &http.Client{Transport: unavailableTransport{}}
}

func newBaseTransport() *http.Transport {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		return nil
	}
	t := base.Clone()
	t.Proxy = nil
	return t
}

func (m *Manager) makeTransport(c Config, password string) http.RoundTripper {
	if c.Mode == "custom" && c.Username != "" && password == "" {
		return unavailableTransport{}
	}
	t := newBaseTransport()
	if t == nil {
		return unavailableTransport{}
	}
	if c.Mode == "system" {
		t.Proxy = func(r *http.Request) (*url.URL, error) {
			if bypass(r.URL.Hostname()) {
				return nil, nil
			}
			return http.ProxyFromEnvironment(r)
		}
	}
	if c.Mode == "custom" {
		u, _ := url.Parse(c.URL)
		u.Scheme = strings.ToLower(u.Scheme)
		if strings.HasPrefix(u.Scheme, "socks5") {
			if u.Port() == "" {
				u.Host = net.JoinHostPort(u.Hostname(), "1080")
			}
			t.DialContext = func(ctx context.Context, n, a string) (net.Conn, error) {
				h, _, e := net.SplitHostPort(a)
				if e == nil && bypass(h) {
					return (&net.Dialer{}).DialContext(ctx, n, a)
				}
				return dialSOCKS(ctx, u.Host, a, c.Username, password, u.Scheme == "socks5h", false)
			}
		} else {
			if c.Username != "" {
				u.User = url.UserPassword(c.Username, password)
			}
			t.Proxy = func(r *http.Request) (*url.URL, error) {
				if bypass(r.URL.Hostname()) {
					return nil, nil
				}
				return u, nil
			}
		}
	}
	return t
}

type unavailableTransport struct{}

func (unavailableTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("proxy credentials unavailable")
}

func bypass(host string) bool {
	h := strings.TrimSuffix(strings.Trim(host, "[]"), ".")
	if percent := strings.LastIndexByte(h, '%'); percent >= 0 {
		h = h[:percent]
	}
	if strings.EqualFold(h, "localhost") || strings.HasSuffix(strings.ToLower(h), ".localhost") {
		return true
	}
	if ip := net.ParseIP(h); ip != nil {
		return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() ||
			isLocalInterface(ip)
	}
	name, _ := os.Hostname()
	return strings.EqualFold(h, name)
}

func isLocalInterface(ip net.IP) bool {
	as, _ := net.InterfaceAddrs()
	for _, a := range as {
		n, _, e := net.ParseCIDR(a.String())
		if e == nil && n.Equal(ip) {
			return true
		}
	}
	return false
}

func dialSOCKS(ctx context.Context, proxyAddr, target, user, pass string, remoteDNS, strict bool) (net.Conn, error) {
	host, portText, err := net.SplitHostPort(target)
	if err != nil {
		return nil, err
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port < 1 || port > 65535 {
		return nil, errors.New("invalid SOCKS destination")
	}
	ip := net.ParseIP(host)
	if ip != nil && bypass(ip.String()) {
		if strict {
			return nil, errors.New("proxy destination is excluded by the local bypass policy")
		}
		return (&net.Dialer{}).DialContext(ctx, "tcp", target)
	}
	if ip == nil && !remoteDNS {
		ips, e := net.DefaultResolver.LookupIPAddr(ctx, host)
		if e != nil || len(ips) == 0 {
			return nil, errors.New("proxy destination lookup failed")
		}
		ip = ips[0].IP
		if bypass(ip.String()) {
			if strict {
				return nil, errors.New("proxy destination is excluded by the local bypass policy")
			}
			return (&net.Dialer{}).DialContext(ctx, "tcp", net.JoinHostPort(ip.String(), portText))
		}
	}
	c, err := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "tcp", proxyAddr)
	if err != nil {
		return nil, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = c.Close()
		}
	}()
	stopCancellation := context.AfterFunc(ctx, func() { _ = c.Close() })
	defer stopCancellation()
	deadline := time.Now().Add(3 * time.Second)
	if limit, hasLimit := ctx.Deadline(); hasLimit && limit.Before(deadline) {
		deadline = limit
	}
	_ = c.SetDeadline(deadline)
	methods := []byte{5, 1, 0}
	if user != "" {
		methods = []byte{5, 1, 2}
	}
	if _, err = c.Write(methods); err != nil {
		return nil, err
	}
	reply := make([]byte, 2)
	if _, err = io.ReadFull(c, reply); err != nil {
		return nil, err
	}
	if reply[0] != 5 || (user == "" && reply[1] != 0) || (user != "" && reply[1] != 2) {
		return nil, errors.New("SOCKS authentication unavailable")
	}
	if reply[1] == 2 {
		if len(user) > 255 || len(pass) > 255 {
			return nil, errors.New("SOCKS credentials too long")
		}
		b := []byte{1, byte(len(user) & 0xff)}
		b = append(b, user...)
		b = append(b, byte(len(pass)&0xff))
		b = append(b, pass...)
		if _, err = c.Write(b); err != nil {
			return nil, err
		}
		if _, err = io.ReadFull(c, reply); err != nil {
			return nil, err
		}
		if reply[0] != 1 || reply[1] != 0 {
			return nil, errors.New("SOCKS authentication failed")
		}
	}
	var req []byte
	if ip != nil {
		if v := ip.To4(); v != nil {
			req = append([]byte{5, 1, 0, 1}, v...)
		} else {
			req = append([]byte{5, 1, 0, 4}, ip.To16()...)
		}
	} else if remoteDNS {
		if len(host) > 255 {
			return nil, errors.New("SOCKS destination too long")
		}
		req = append([]byte{5, 1, 0, 3, byte(len(host) & 0xff)}, host...)
	}
	req = append(req, byte(port>>8), byte(port&0xff))
	if _, err = c.Write(req); err != nil {
		return nil, err
	}
	h := make([]byte, 4)
	if _, err = io.ReadFull(c, h); err != nil {
		return nil, err
	}
	if h[0] != 5 || h[1] != 0 || h[2] != 0 {
		return nil, errors.New("SOCKS connection rejected")
	}
	n := 0
	switch h[3] {
	case 1:
		n = 4
	case 4:
		n = 16
	case 3:
		b := make([]byte, 1)
		if _, err = io.ReadFull(c, b); err != nil {
			return nil, err
		}
		n = int(b[0])
	default:
		return nil, errors.New("invalid SOCKS response")
	}
	if _, err = io.CopyN(io.Discard, c, int64(n+2)); err != nil {
		return nil, err
	}
	_ = c.SetDeadline(time.Time{})
	ok = true
	return c, nil
}
