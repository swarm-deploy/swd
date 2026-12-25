// Package auth owns reverse proxy login and credential attachment.
package auth

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/swarm-deploy/swd/internal/config"
)

// Browser opens the provider's sign-in page.
type Browser interface {
	// Open launches the system browser without exposing the URL in diagnostics.
	Open(ctx context.Context, address string) error
}

// SystemBrowser uses the platform's URL launcher.
type SystemBrowser struct{}

// Open passes a validated URL as a single argument.
func (SystemBrowser) Open(ctx context.Context, address string) error {
	opener := "xdg-open"
	if runtime.GOOS == "darwin" {
		opener = "open"
	}
	return exec.CommandContext(ctx, opener, address).Run()
}

// Validate rejects unsupported combinations before any network access.
func Validate(p config.Profile) error {
	if p.Auth != "reverseProxy" || p.Provider != "pomerium" {
		return errors.New("specify --auth reverseProxy --provider pomerium")
	}
	return nil
}

// Client creates a cookie-free, non-redirecting client for one profile.
func Client(transport http.RoundTripper, p config.Profile, token string) (*http.Client, error) {
	if err := Validate(p); err != nil {
		return nil, err
	}
	base, err := url.Parse(p.URL)
	if err != nil || base.Scheme != "https" || base.Host == "" {
		return nil, errors.New("invalid installation URL")
	}
	return client(&pomeriumTransport{transport, base, token}), nil
}

func client(t http.RoundTripper) *http.Client {
	return &http.Client{Transport: t, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

type pomeriumTransport struct {
	transport http.RoundTripper
	base      *url.URL
	token     string
}

func (p *pomeriumTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != p.base.Scheme || r.URL.Host != p.base.Host || r.Host != p.base.Host ||
		!strings.HasPrefix(r.URL.EscapedPath(), p.base.EscapedPath()+"/api/") {
		return nil, errors.New("request outside installation")
	}
	req := r.Clone(r.Context())
	req.Header.Del("Cookie")
	req.Header.Set("Authorization", "Pomerium "+p.token)
	return p.transport.RoundTrip(req)
}

// Login runs Pomerium Programmatic Access with a single-use loopback callback.
func Login(ctx context.Context, t http.RoundTripper, b Browser, p config.Profile) (string, error) {
	if err := Validate(p); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	defer cancel()
	ln, err := new(net.ListenConfig).Listen(ctx, "tcp4", "127.0.0.1:0")
	if err != nil {
		return "", errors.New("cannot listen for browser sign-in")
	}
	defer func() { _ = ln.Close() }()
	callback := url.URL{Scheme: "http", Host: ln.Addr().String(), Path: "/" + rand.Text()}
	tokens := make(chan string, 1)
	srv := &http.Server{
		Handler:           handler(callback, tokens),
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      5 * time.Second,
		// A malformed callback may contain the secret in its request target.
		ErrorLog: log.New(io.Discard, "", 0),
	}
	stopped := make(chan struct{})
	go func() { defer close(stopped); _ = srv.Serve(ln) }()
	defer func() { _ = srv.Close(); <-stopped }()
	address, err := signInURL(ctx, client(t), p.URL, callback.String())
	if err != nil {
		return "", err
	}
	if err = b.Open(ctx, address); err != nil {
		return "", errors.New("could not launch browser for sign-in")
	}
	select {
	case token := <-tokens:
		return token, nil
	case <-stopped:
		return "", errors.New("sign-in listener closed")
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

func signInURL(ctx context.Context, c *http.Client, base, callback string) (string, error) {
	origin, err := url.Parse(base)
	if err != nil {
		return "", errors.New("invalid installation URL")
	}
	endpoint := origin.ResolveReference(&url.URL{Path: "/.pomerium/api/v1/login", RawQuery: url.Values{"pomerium_redirect_uri": {callback}}.Encode()})
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint.String(), nil)
	if err != nil {
		return "", errors.New("invalid proxy login request")
	}
	resp, err := c.Do(req)
	if err != nil {
		return "", errors.New("proxy login request failed")
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusForbidden {
		return "", errors.New("access denied by the proxy (403)")
	}
	if resp.StatusCode != http.StatusOK {
		return "", errors.New("proxy denied login; check Pomerium Programmatic Access and loopback policy")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 65537))
	invalid := errors.New("invalid Pomerium sign-in response")
	if err != nil || len(data) > 65536 {
		return "", invalid
	}
	raw := strings.TrimSpace(string(data))
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil ||
		u.EscapedPath() != "/.pomerium/sign_in" || strings.ContainsAny(raw, "#\\ \t\r\n") {
		return "", invalid
	}
	values, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(values["pomerium_programmatic"]) != 1 || values.Get("pomerium_programmatic") != "true" ||
		len(values["pomerium_redirect_uri"]) != 1 || values.Get("pomerium_redirect_uri") != callback {
		return "", invalid
	}
	return raw, nil
}

func handler(callback url.URL, tokens chan<- string) http.Handler {
	var used atomic.Bool
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		q, err := url.ParseQuery(r.URL.RawQuery)
		token := q.Get("pomerium_jwt")
		if r.Method != "GET" || r.Host != callback.Host || r.URL.EscapedPath() != callback.Path ||
			err != nil || len(q["pomerium_jwt"]) != 1 || strings.TrimSpace(token) == "" ||
			strings.ContainsAny(token, "\r\n") || !used.CompareAndSwap(false, true) {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Connection", "close")
		_, _ = io.WriteString(w, `<!doctype html><script>history.replaceState(null,"","/")</script>Return to swd to check sign-in.`)
		_ = http.NewResponseController(w).Flush()
		tokens <- token
	})
}
