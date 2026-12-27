package commands

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zalando/go-keyring"
)

func TestDirectHTTPConnection(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Empty(t, r.Header.Values("Authorization"))
		assert.Empty(t, r.Header.Values("Cookie"))
		switch r.Method + " " + r.URL.Path {
		case "GET /swarm/api/v1/assistant/chats":
			http.SetCookie(w, &http.Cookie{Name: "PRIVATE", Value: "PRIVATE", Path: "/"})
			fmt.Fprint(w, `{"chats":[{"id":"one","title":"Home"}]}`)
		case "POST /swarm/api/v1/assistant/chat":
			fmt.Fprint(w, `{"status":"completed","conversation_id":"one","request_id":"r","answer":"Ready"}`)
		case "POST /swarm/api/v1/sync":
			w.WriteHeader(http.StatusAccepted)
			fmt.Fprint(w, `{"queued":true}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
	}))
	defer server.Close()
	a := testApp(t, server.Client().Transport)
	keyring.MockInitWithError(errors.New("PRIVATE"))
	out, _ := invoke(t, a, 0, "login", "--context", "home", "--auth", "none", "--insecure", server.URL+"/swarm/")
	assert.Equal(t, "Connected to home\n", out)
	out, _ = invoke(t, a, 0, "context", "list")
	assert.Equal(t, "* home\t"+server.URL+"/swarm\tnone\n", out)
	_, diag := invoke(t, a, 1, "login", "--context", "home", server.URL+"/other")
	assert.Contains(t, diag, "--insecure")
	invoke(t, a, 0, "login", "--context", "home")
	out, _ = invoke(t, a, 0, "sync")
	assert.Equal(t, "GitOps sync queued for home\n", out)
	out, _ = invoke(t, a, 0, "assistant", "ask", "Status?")
	assert.Equal(t, "Ready\n", out)
	peer := startACP(t, a, "--context", "home")
	peer.init(false)
	peer.send("list", "session/list", obj{})
	sessions := peer.result("list")["sessions"].([]any)
	require.Len(t, sessions, 1)
	assert.Equal(t, "one", sessions[0].(obj)["sessionId"])
	peer.close(0)

	old, err := a.sessions.Open("home")
	require.NoError(t, err)
	assert.Empty(t, old.Profile.Credential)
	assert.Equal(t, "one", old.Profile.LastChat)
	invoke(t, a, 0, "logout")
	require.NoError(t, old.Remember(t.Context(), "late"))
	out, diag = invoke(t, a, 1, "assistant", "ask", "--continue", "More?")
	assert.Empty(t, out)
	assert.Contains(t, diag, "no last conversation")
}

func TestLoginTransportPolicy(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("invalid login reached the server")
	}))
	defer server.Close()
	a := testApp(t, server.Client().Transport)
	for _, tt := range []struct {
		flags []string
		hint  string
	}{
		{[]string{"--auth", "none"}, "--insecure"},
		{[]string{"--auth", "cookie"}, "HTTP requires"},
		{[]string{"--auth", "cookie", "--insecure"}, "--auth none"},
		{[]string{"--auth", "cookie", "--provider", "pomerium"}, "--provider"},
		{[]string{"--auth", "none", "--insecure", "--provider", "pomerium"}, "--provider"},
		{[]string{"--auth", "reverseProxy", "--provider", "pomerium", "--insecure"}, "--auth none"},
		{[]string{"--insecure"}, "--auth"},
	} {
		args := append([]string{"login", "--context", "lab"}, tt.flags...)
		out, diag := invoke(t, a, 1, append(args, server.URL)...)
		assert.Empty(t, out)
		assert.Contains(t, diag, tt.hint)
	}
	// The default transport does not trust the test server's certificate.
	tls := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("certificate verification was disabled")
	}))
	defer tls.Close()
	out, diag := invoke(t, a, 1, "login", "--context", "lab", "--auth", "none", "--insecure", tls.URL)
	assert.Empty(t, out)
	assert.Contains(t, diag, "TLS")
	c, err := a.store.Read()
	require.NoError(t, err)
	assert.Empty(t, c.Contexts)
}

func TestDirectLoginReplacement(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if proxy(t, w, r) {
			return
		}
		switch r.URL.Path {
		case "/api/v1/assistant/chats":
			assert.Equal(t, "Pomerium PRIVATE-token", r.Header.Get("Authorization"))
		case "/home/api/v1/assistant/chats":
			assert.Empty(t, r.Header.Get("Authorization"))
		case "/denied/api/v1/assistant/chats", "/home/api/v1/sync":
			assert.Empty(t, r.Header.Get("Authorization"))
			w.WriteHeader(http.StatusUnauthorized)
			return
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
		}
		fmt.Fprint(w, `{"chats":[]}`)
	}))
	defer server.Close()
	a := testApp(t, server.Client().Transport, "PRIVATE-token")
	login(t, a, 0, "lab", server.URL)
	out, diag := invoke(t, a, 1, "login", "--context", "lab", "--auth", "none", server.URL+"/denied")
	assert.Empty(t, out)
	assert.Contains(t, diag, "authentication required")
	assert.NotContains(t, diag, "swd login")
	previous, err := a.sessions.Open("lab")
	require.NoError(t, err)
	assert.Equal(t, "pomerium", previous.Profile.Provider)
	invoke(t, a, 0, "login", "--context", "lab", "--auth", "none", server.URL+"/home")
	keys, err := keyring.ListUsers("swd")
	require.NoError(t, err)
	assert.Empty(t, keys)
	out, diag = invoke(t, a, 1, "sync")
	assert.Empty(t, out)
	assert.Contains(t, diag, "--auth none")
	assert.NotContains(t, diag, "swd login")
}
