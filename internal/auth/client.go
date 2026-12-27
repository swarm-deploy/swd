// Package auth owns login and credential attachment.
package auth

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/swarm-deploy/swd/internal/config"
)

// ReadSecret prompts on a terminal or reads a credential from redirected stdin.
type ReadSecret func(ctx context.Context, prompt string) (string, error)

// Login obtains the selected method's credential, or an empty string for direct access.
func Login(ctx context.Context, t http.RoundTripper, b Browser, p config.Profile, readSecret ReadSecret) (string, error) {
	root, err := p.InstallationURL()
	if err != nil {
		return "", err
	}
	switch p.Auth {
	case "cookie":
		return readSecret(ctx, "Session cookies (name=value; name2=value2): ")
	case "reverseProxy":
		return pomeriumLogin(ctx, t, b, root.String())
	default:
		return "", nil
	}
}

// Client creates a non-redirecting client for one profile.
func Client(transport http.RoundTripper, p config.Profile, token string) (*http.Client, error) {
	base, err := p.InstallationURL()
	if err != nil {
		return nil, err
	}
	api := &apiTransport{transport: transport, base: base}
	switch p.Auth {
	case "cookie":
		if err := validateCookies(token); err != nil {
			return nil, err
		}
		api.header, api.value = "Cookie", token
	case "reverseProxy":
		api.header, api.value = "Authorization", "Pomerium "+token
	}
	return client(api), nil
}

func client(t http.RoundTripper) *http.Client {
	return &http.Client{Transport: t, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

type apiTransport struct {
	transport     http.RoundTripper
	base          *url.URL
	header, value string
}

func (p *apiTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != p.base.Scheme || r.URL.Host != p.base.Host || r.Host != p.base.Host ||
		!strings.HasPrefix(r.URL.EscapedPath(), p.base.EscapedPath()+"/api/") {
		return nil, errors.New("request outside installation")
	}
	req := r.Clone(r.Context())
	req.Header.Del("Cookie")
	req.Header.Del("Authorization")
	if p.header != "" {
		req.Header.Set(p.header, p.value)
	}
	return p.transport.RoundTrip(req)
}

// Validate the whole header, including credentials reopened from the keyring.
// Keep the original order, quoting and padding of split session cookies.
func validateCookies(value string) error {
	invalid := errors.New("expected session cookies in the form name=value; name2=value2")
	if strings.ContainsAny(value, "\r\n") {
		return invalid
	}
	cookies, err := http.ParseCookie(value)
	if err != nil {
		return invalid
	}
	for _, cookie := range cookies {
		if cookie.Value == "" {
			return invalid
		}
	}
	return nil
}
