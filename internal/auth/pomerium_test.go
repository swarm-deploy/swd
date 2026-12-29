package auth

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/swarm-deploy/swd/internal/auth/authtest"
	"github.com/swarm-deploy/swd/internal/config"
)

func TestLoginValidation(t *testing.T) {
	for _, tt := range []struct{ name, template string }{
		{"http", "http://auth.example/.pomerium/sign_in?pomerium_programmatic=true&%s"},
		{"path", "https://auth.example/wrong?pomerium_programmatic=true&%s"},
		{"marker", "https://auth.example/.pomerium/sign_in?%s"},
		{"callback", "https://auth.example/.pomerium/sign_in?pomerium_programmatic=true&other=%s"},
		{"duplicate", "https://auth.example/.pomerium/sign_in?pomerium_programmatic=true&pomerium_programmatic=true&%s"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, tt.template+"&sig=PRIVATE", r.URL.RawQuery)
			}))
			defer s.Close()
			_, err := Login(t.Context(), s.Client().Transport, authtest.NewMockBrowser(gomock.NewController(t)), config.Profile{URL: s.URL, Auth: "reverseProxy", Provider: "pomerium"}, nil)
			require.Error(t, err)
			assert.NotContains(t, err.Error(), "PRIVATE")
		})
	}
}

func TestCallback(t *testing.T) {
	u, err := url.Parse("http://127.0.0.1:1234/random")
	require.NoError(t, err)
	tokens := make(chan string, 2)
	h := handler(*u, tokens)
	for _, address := range []string{"http://other/random?pomerium_jwt=PRIVATE", "http://127.0.0.1:1234/wrong?pomerium_jwt=PRIVATE", u.String() + "?pomerium_jwt=", u.String() + "?pomerium_jwt=PRIVATE&pomerium_jwt=second"} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", address, nil))
		assert.Equal(t, 400, w.Code)
		assert.NotContains(t, w.Body.String(), "PRIVATE")
	}
	require.Empty(t, tokens)
	for _, code := range []int{200, 400} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("GET", u.String()+"?pomerium_jwt=PRIVATE", nil))
		assert.Equal(t, code, w.Code)
		assert.NotContains(t, w.Body.String(), "PRIVATE")
		if code == 200 {
			assert.Contains(t, w.Body.String(), "replaceState")
			assert.Equal(t, "PRIVATE", <-tokens)
		}
	}
	assert.Empty(t, tokens)
}

func TestTimeoutAndBrowserFailure(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "https://auth.example/.pomerium/sign_in?pomerium_programmatic=true&"+r.URL.RawQuery)
	}))
	defer s.Close()
	for _, failure := range []error{nil, errors.New("PRIVATE")} {
		ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
		b := authtest.NewMockBrowser(gomock.NewController(t))
		var callback string
		b.EXPECT().Open(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, address string) error {
			u, err := url.Parse(address)
			require.NoError(t, err)
			callback = u.Query().Get("pomerium_redirect_uri")
			return failure
		})
		_, err := Login(ctx, s.Client().Transport, b, config.Profile{URL: s.URL, Auth: "reverseProxy", Provider: "pomerium"}, nil)
		cancel()
		require.Error(t, err)
		if failure == nil {
			assert.ErrorIs(t, err, context.DeadlineExceeded)
		}
		assert.NotContains(t, err.Error(), "PRIVATE")
		res, err := http.Get(callback)
		if res != nil {
			assert.NoError(t, res.Body.Close())
		}
		assert.Error(t, err)
	}
}

func TestTransportScope(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.Header.Get("Cookie"))
		assert.Equal(t, "Pomerium token", r.Header.Get("Authorization"))
		io.WriteString(w, "OK")
	}))
	defer s.Close()
	c, err := Client(s.Client().Transport, config.Profile{URL: s.URL + "/x", Auth: "reverseProxy", Provider: "pomerium"}, "token")
	require.NoError(t, err)
	for _, target := range []string{s.URL + "/y/api/test", "https://other.invalid/x/api/test"} {
		_, err = c.Get(target)
		assert.Error(t, err)
	}
	req, err := http.NewRequestWithContext(t.Context(), "GET", s.URL+"/x/api/test", nil)
	require.NoError(t, err)
	req.Header.Set("Cookie", "PRIVATE")
	resp, err := c.Do(req)
	require.NoError(t, err)
	assert.NoError(t, resp.Body.Close())
}

func TestLoginTransportErrorIsPrivate(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		panic(http.ErrAbortHandler)
	}))
	defer server.Close()
	_, err := signInURL(t.Context(), server.Client(), server.URL, "http://127.0.0.1:1234/PRIVATE")
	require.Error(t, err)
	assert.NotContains(t, err.Error(), "PRIVATE")
	assert.NotContains(t, err.Error(), "pomerium_redirect_uri")
}
