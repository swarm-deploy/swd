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

// Login obtains the selected provider's token, or an empty string for direct access.
func Login(ctx context.Context, t http.RoundTripper, b Browser, p config.Profile) (string, error) {
	root, err := p.InstallationURL()
	if err != nil {
		return "", err
	}
	if p.Auth == "none" {
		return "", nil
	}
	return pomeriumLogin(ctx, t, b, root.String())
}

// Client creates a cookie-free, non-redirecting client for one profile.
func Client(transport http.RoundTripper, p config.Profile, token string) (*http.Client, error) {
	base, err := p.InstallationURL()
	if err != nil {
		return nil, err
	}
	var authorization string
	if p.Auth == "reverseProxy" {
		authorization = "Pomerium " + token
	}
	return client(&apiTransport{transport, base, authorization}), nil
}

func client(t http.RoundTripper) *http.Client {
	return &http.Client{Transport: t, Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

type apiTransport struct {
	transport     http.RoundTripper
	base          *url.URL
	authorization string
}

func (p *apiTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != p.base.Scheme || r.URL.Host != p.base.Host || r.Host != p.base.Host ||
		!strings.HasPrefix(r.URL.EscapedPath(), p.base.EscapedPath()+"/api/") {
		return nil, errors.New("request outside installation")
	}
	req := r.Clone(r.Context())
	req.Header.Del("Cookie")
	req.Header.Del("Authorization")
	if p.authorization != "" {
		req.Header.Set("Authorization", p.authorization)
	}
	return p.transport.RoundTrip(req)
}
