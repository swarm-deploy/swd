package commands

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zalando/go-keyring"
)

func TestCookieLogin(t *testing.T) {
	split := "__Host-session_0=PRIVATE" + strings.Repeat("a", 3000) + "; session_1=" + strings.Repeat("b", 2500) + "=="
	const single = "session=PRIVATE-renewed"
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.Header.Values("Authorization"))
		cookie := r.Header.Get("Cookie")
		switch r.Method + " " + r.URL.Path {
		case "GET /swarm/api/v1/assistant/chats":
			switch cookie {
			case "session=PRIVATE-expired":
				w.WriteHeader(http.StatusUnauthorized)
				return
			case "session=PRIVATE-denied":
				w.WriteHeader(http.StatusForbidden)
				return
			case "session=PRIVATE-redirect":
				http.Redirect(w, r, "/PRIVATE", http.StatusFound)
				return
			case split, single:
			default:
				t.Error("unexpected session")
			}
			http.SetCookie(w, &http.Cookie{Name: "other", Value: "ignored"})
			fmt.Fprint(w, `{"chats":[{"id":"one","title":"Home"}]}`)
		case "POST /swarm/api/v1/sync":
			assert.Equal(t, []string{split}, r.Header.Values("Cookie"))
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprint(w, `{"queued":true}`)
		case "POST /swarm/api/v1/assistant/chat":
			assert.Equal(t, single, cookie)
			fmt.Fprint(w, `{"status":"completed","conversation_id":"one","request_id":"r","answer":"Ready"}`)
		default:
			t.Error("unexpected request or followed redirect")
		}
	}))
	defer server.Close()
	a := testApp(t, server.Client().Transport)
	a.in = strings.NewReader(split + "\n")
	out, _ := invoke(t, a, 0, "login", "--context", "home", "--auth", "cookie", server.URL+"/swarm/")
	assert.Equal(t, "Signed in to home\n", out)
	out, _ = invoke(t, a, 0, "context", "list")
	assert.Equal(t, "* home\t"+server.URL+"/swarm\tcookie\n", out)
	data, err := os.ReadFile(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "swd", "config.yaml"))
	require.NoError(t, err)
	assert.NotContains(t, string(data), "PRIVATE")

	for _, tt := range []struct{ value, hint string }{
		{"expired", "swd login --context home"},
		{"denied", "403"},
		{"redirect", "302"},
	} {
		a.in = strings.NewReader("session=PRIVATE-" + tt.value)
		out, diag := invoke(t, a, 1, "login", "--context", "home")
		assert.Empty(t, out)
		assert.Contains(t, diag, tt.hint)
	}
	// A rejected replacement must leave the complete original session usable.
	invoke(t, a, 0, "sync")
	peer := startACP(t, a, "--context", "home")
	peer.init(false)
	peer.send("list", "session/list", obj{})
	assert.Len(t, peer.result("list")["sessions"], 1)
	peer.close(0)

	a.in = strings.NewReader(single)
	invoke(t, a, 0, "login", "--context", "home")
	out, _ = invoke(t, a, 0, "assistant", "ask", "Status?")
	assert.Equal(t, "Ready\n", out)
	invoke(t, a, 0, "logout")
	keys, err := keyring.ListUsers("swd")
	require.NoError(t, err)
	assert.Empty(t, keys)
	_, diag := invoke(t, a, 1, "sync")
	assert.Contains(t, diag, "swd login --context home")
}

func TestInvalidCookieInput(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("invalid cookies reached the server")
	}))
	defer server.Close()
	a := testApp(t, server.Client().Transport)
	for _, input := range []string{"", "PRIVATE", "session=", "session=PRIVATE; broken", "bad name=PRIVATE",
		"session=PRIVATE\r\nX-Test: value", "session=PRIVATE\nsecond=PRIVATE", "session=PRIVATE\x00", "session=" + strings.Repeat("a", maxSecretSize)} {
		a.in = strings.NewReader(input)
		out, _ := invoke(t, a, 1, "login", "--context", "home", "--auth", "cookie", server.URL)
		assert.Empty(t, out)
	}
	keys, err := keyring.ListUsers("swd")
	require.NoError(t, err)
	assert.Empty(t, keys)
}

func TestCookieLoginCancelPipe(t *testing.T) {
	a := testApp(t, http.DefaultTransport)
	r, w, err := os.Pipe()
	require.NoError(t, err)
	defer func() { _ = r.Close(); _ = w.Close() }()
	var stdout, stderr bytes.Buffer
	a.in, a.out, a.diagnostics = r, &stdout, &stderr
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan int, 1)
	go func() {
		done <- a.Run(ctx, []string{"login", "--context", "home", "--auth", "cookie", "https://home.invalid"})
	}()
	_, err = w.WriteString("session=PRIVATE")
	require.NoError(t, err)
	cancel()
	select {
	case code := <-done:
		assert.Equal(t, 130, code)
		assert.Empty(t, stdout.String())
		assert.NotContains(t, stderr.String(), "PRIVATE")
	case <-time.After(3 * time.Second):
		t.Fatal("login did not stop while waiting for stdin")
	}
}
