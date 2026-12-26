package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/zalando/go-keyring"
	"go.uber.org/mock/gomock"

	"github.com/swarm-deploy/swd/internal/auth/authtest"
	"github.com/swarm-deploy/swd/internal/config"
	"github.com/swarm-deploy/swd/internal/session"
)

func testApp(t *testing.T, transport http.RoundTripper, tokens ...string) App {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	keyring.MockInit()
	t.Cleanup(keyring.MockRestore)
	b := authtest.NewMockBrowser(gomock.NewController(t))
	for _, token := range tokens {
		b.EXPECT().Open(gomock.Any(), gomock.Any()).DoAndReturn(func(ctx context.Context, address string) error {
			u, err := url.Parse(address)
			require.NoError(t, err)
			require.Equal(t, "auth.example.org", u.Host)
			callback := u.Query().Get("pomerium_redirect_uri")
			require.True(t, strings.HasPrefix(callback, "http://127.0.0.1:"))
			resp, err := http.Get(callback + "?pomerium_jwt=" + url.QueryEscape(token))
			require.NoError(t, err)
			defer func() { _ = resp.Body.Close() }()
			assert.Equal(t, 200, resp.StatusCode)
			data, err := io.ReadAll(resp.Body)
			require.NoError(t, err)
			assert.NotContains(t, string(data), token)
			return nil
		})
	}
	store, err := config.NewStore()
	require.NoError(t, err)
	return New(store, session.NewManager(store, transport, b), strings.NewReader(""), nil, nil, false)
}

func invoke(t *testing.T, a App, code int, args ...string) (string, string) {
	t.Helper()
	var out, diag bytes.Buffer
	a.out = &out
	a.diagnostics = &diag
	got := a.Run(t.Context(), args)
	require.Equal(t, code, got, "%v: %s", args, diag.String())
	if code == 0 {
		assert.Empty(t, diag.String())
	} else {
		assert.NotEmpty(t, diag.String())
	}
	for _, secret := range []string{"PRIVATE", "pomerium_jwt", "pomerium_redirect_uri", "Authorization:", "Pomerium ", "\x1b"} {
		assert.NotContains(t, out.String()+diag.String(), secret)
	}
	return out.String(), diag.String()
}

func login(t *testing.T, a App, code int, name, base string) string {
	t.Helper()
	_, diag := invoke(t, a, code, "login", "--context", name, "--auth", "reverseProxy", "--provider", "pomerium", base)
	return diag
}

func proxy(t *testing.T, w http.ResponseWriter, r *http.Request) bool {
	if r.URL.Path != "/.pomerium/api/v1/login" {
		return false
	}
	assert.Equal(t, "GET", r.Method)
	assert.Empty(t, r.Header.Get("Authorization"))
	assert.Empty(t, r.Header.Get("Cookie"))
	http.SetCookie(w, &http.Cookie{Name: "PRIVATE", Value: "PRIVATE", Path: "/"})
	fmt.Fprint(w, "https://auth.example.org/.pomerium/sign_in?pomerium_programmatic=true&sig=PRIVATE&"+r.URL.RawQuery)
	return true
}

func TestIndependentSessions(t *testing.T) {
	server := func(allowed ...string) *httptest.Server {
		return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if proxy(t, w, r) {
				return
			}
			assert.Empty(t, r.Header.Get("Cookie"))
			assert.Equal(t, "application/json", r.Header.Get("Accept"))
			user := strings.TrimPrefix(r.Header.Get("Authorization"), "Pomerium PRIVATE-")
			assert.Contains(t, allowed, user)
			id := "id-" + user
			switch r.URL.Path {
			case "/a/b/api/v1/assistant/chats":
				if user == "bad" {
					w.WriteHeader(401)
					return
				}
				fmt.Fprint(w, `{"chats":[{"id":"unrelated"}]}`)
			case "/a/b/api/v1/assistant/chats/" + id:
				fmt.Fprintf(w, `{"id":%q,"read_only":true,"messages":[]}`, id)
			case "/a/b/api/v1/assistant/chat":
				var body map[string]any
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				assert.Equal(t, "question-"+user, body["message"])
				if value, ok := body["conversation_id"]; ok {
					assert.Equal(t, id, value)
					assert.NotContains(t, body, "read_only")
				} else {
					assert.Equal(t, true, body["read_only"])
				}
				fmt.Fprintf(w, `{"status":"completed","conversation_id":%q,"request_id":"r","answer":"\u001b[31m**Привет**\u001b[0m %s","selection":{"options":[{"label":"ok","value":"next"}]}}`, id, user)
			default:
				t.Errorf("unexpected path %s", r.URL.Path)
			}
		}))
	}
	one, two := server("a", "c", "bad", "new"), server("b")
	defer one.Close()
	defer two.Close()
	a := testApp(t, one.Client().Transport, "PRIVATE-a", "PRIVATE-b", "PRIVATE-c")
	login(t, a, 0, "prod", one.URL+"/a/b/")
	login(t, a, 0, "stage", two.URL+"/a/b")
	login(t, a, 0, "other", one.URL+"/a/b")
	out, _ := invoke(t, a, 0, "context", "list")
	assert.Contains(t, out, "* prod")
	assert.Contains(t, out, "reverseProxy/pomerium")
	invoke(t, a, 1, "context", "use", "unknown")
	out, _ = invoke(t, a, 0, "context", "current")
	assert.Equal(t, "prod\n", out)
	// Reopen the store and manager as a subsequent invocation would.
	store, err := config.NewStore()
	require.NoError(t, err)
	a.store = store
	a.sessions = session.NewManager(store, one.Client().Transport, authtest.NewMockBrowser(gomock.NewController(t)))
	for _, resume := range []bool{false, true} {
		for _, pair := range [][2]string{{"prod", "a"}, {"stage", "b"}, {"other", "c"}} {
			args := []string{"assistant", "ask", "--read-only", "--context", pair[0]}
			if resume {
				args = append(args, "--continue")
			}
			out, _ = invoke(t, a, 0, append(args, "question-"+pair[1])...)
			assert.Equal(t, "**Привет** "+pair[1]+"\n", out)
		}
	}
	out, _ = invoke(t, a, 0, "context", "current")
	assert.Equal(t, "prod\n", out)
	invoke(t, a, 0, "context", "use", "stage")
	invoke(t, a, 0, "assistant", "ask", "--continue", "question-b")
	data, err := os.ReadFile(filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "swd", "config.yaml"))
	require.NoError(t, err)
	assert.NotContains(t, string(data), "PRIVATE")
	assert.NotContains(t, string(data), "question-")
}

func TestLoginRotationAndLogout(t *testing.T) {
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if proxy(t, w, r) {
			return
		}
		if r.Header.Get("Authorization") == "Pomerium PRIVATE-bad" {
			w.WriteHeader(401)
			return
		}
		fmt.Fprint(w, `{"chats":[]}`)
	}))
	defer s.Close()
	a := testApp(t, s.Client().Transport, "PRIVATE-first", "PRIVATE-second", "PRIVATE-bad", "PRIVATE-replacement")
	login(t, a, 0, "a", s.URL)
	login(t, a, 0, "b", s.URL)
	old, err := a.sessions.Open("a")
	require.NoError(t, err)
	second, err := a.sessions.Open("b")
	require.NoError(t, err)
	invoke(t, a, 0, "context", "use", "b")
	require.NoError(t, old.Remember(t.Context(), "one"))
	require.NoError(t, second.Remember(t.Context(), "two"))
	_, diag := invoke(t, a, 1, "login", "--context", "a")
	assert.Contains(t, diag, "swd login --context a")
	previous, err := a.sessions.Open("a")
	require.NoError(t, err)
	assert.Equal(t, old.Profile.Credential, previous.Profile.Credential)
	assert.Equal(t, "one", previous.Profile.LastChat)
	invoke(t, a, 0, "login", "--context", "a")
	require.NoError(t, old.Remember(t.Context(), "stale"))
	c, err := a.store.Read()
	require.NoError(t, err)
	assert.Equal(t, "b", c.Current)
	assert.Empty(t, c.Contexts["a"].LastChat)
	assert.NotEqual(t, old.Profile.Credential, c.Contexts["a"].Credential)
	keys, err := keyring.ListUsers("swd")
	require.NoError(t, err)
	assert.Len(t, keys, 2)
	invoke(t, a, 1, "assistant", "ask", "--context", "a", "--continue", "ask")
	for range 2 {
		invoke(t, a, 0, "logout", "--context", "a")
	}
	keys, err = keyring.ListUsers("swd")
	require.NoError(t, err)
	assert.Len(t, keys, 1)
	_, diag = invoke(t, a, 1, "assistant", "ask", "--context", "a", "ask")
	assert.Contains(t, diag, "swd login --context a")
	c, err = a.store.Read()
	require.NoError(t, err)
	assert.Equal(t, s.URL, c.Contexts["a"].URL)
	assert.Equal(t, "two", c.Contexts["b"].LastChat)
	invoke(t, a, 0, "logout")
	c, err = a.store.Read()
	require.NoError(t, err)
	assert.Empty(t, c.Contexts["b"].LastChat)
}

func TestFailureDiagnostics(t *testing.T) {
	var redirects atomic.Int32
	target := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirects.Add(1) }))
	defer target.Close()
	for _, tt := range []struct {
		status     int
		body, hint string
	}{
		{401, "PRIVATE", "swd login --context lab"}, {403, "PRIVATE", "denied"}, {302, "PRIVATE", "302"},
		{200, "<html>PRIVATE</html>", "invalid"}, {200, `{"chats":null}`, "invalid"}, {200, "{}", "invalid"},
	} {
		s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if proxy(t, w, r) {
				return
			}
			w.Header().Set("Location", target.URL+"/?PRIVATE")
			w.WriteHeader(tt.status)
			io.WriteString(w, tt.body)
		}))
		a := testApp(t, s.Client().Transport, "PRIVATE-token")
		diag := login(t, a, 1, "lab", s.URL)
		assert.Contains(t, diag, tt.hint)
		c, err := a.store.Read()
		require.NoError(t, err)
		assert.Empty(t, c.Contexts)
		s.Close()
	}
	assert.Zero(t, redirects.Load())
}

func TestCommandOutcomes(t *testing.T) {
	var posts atomic.Int32
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if proxy(t, w, r) {
			return
		}
		if r.Method == "GET" {
			if strings.HasSuffix(r.URL.Path, "/active") {
				fmt.Fprint(w, `{"id":"active","read_only":false,"messages":[],"active_request":{"request_id":"r"}}`)
				return
			}
			if strings.HasSuffix(r.URL.Path, "/write") {
				fmt.Fprint(w, `{"id":"write","read_only":false,"messages":[]}`)
				return
			}
			fmt.Fprint(w, `{"chats":[]}`)
			return
		}
		posts.Add(1)
		var body map[string]any
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		switch body["message"] {
		case "blocked":
			fmt.Fprint(w, `{"status":"completed","outcome":"operation_blocked","answer":"Denied","conversation_id":"c","request_id":"r"}`)
		case "unauthorized":
			w.WriteHeader(401)
		case "denied":
			w.WriteHeader(403)
		default:
			fmt.Fprintf(w, `{"status":%q,"error_message":"PRIVATE"}`, body["message"])
		}
	}))
	defer s.Close()
	a := testApp(t, s.Client().Transport, "PRIVATE-token")
	for _, args := range [][]string{{"assistant"}, {"assistant", "ask", "--continue", "--chat", "x", "q"}, {"login", "--context", "x", s.URL}, {"login", "--context", "x", "--auth", "reverseProxy", "--provider", "unknown", s.URL}, {"context", "current"}, {"logout"}, {"assistant", "ask", "q"}} {
		invoke(t, a, 1, args...)
	}
	login(t, a, 0, "lab", s.URL)
	invoke(t, a, 1, "assistant", "ask", "--chat", "active", "q")
	invoke(t, a, 1, "assistant", "ask", "--read-only", "--chat", "write", "q")
	assert.Zero(t, posts.Load())
	for _, tt := range []struct {
		message   string
		code      int
		out, hint string
	}{
		{"cancelled", 130, "", "cancelled"}, {"blocked", 1, "Denied\n", "blocked"}, {"failed", 1, "", "failed"}, {"unauthorized", 1, "", "swd login --context lab"}, {"denied", 1, "", "403"},
	} {
		out, diag := invoke(t, a, tt.code, "assistant", "ask", tt.message)
		assert.Equal(t, tt.out, out)
		assert.Contains(t, diag, tt.hint)
	}
	assert.Equal(t, int32(5), posts.Load())
	keyring.MockInitWithError(errors.New("PRIVATE"))
	_, diag := invoke(t, a, 1, "assistant", "ask", "q")
	assert.Contains(t, diag, "credential store")
}

func TestKeyringUnavailableDuringLogin(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !proxy(t, w, r) {
			fmt.Fprint(w, `{"chats":[]}`)
		}
	}))
	defer server.Close()
	a := testApp(t, server.Client().Transport, "PRIVATE-token")
	keyring.MockInitWithError(errors.New("PRIVATE"))
	diag := login(t, a, 1, "lab", server.URL)
	assert.Contains(t, diag, "credential store")
	assert.NoFileExists(t, filepath.Join(os.Getenv("XDG_CONFIG_HOME"), "swd", "config.yaml"))
}

func TestCommandFlagScope(t *testing.T) {
	// Neither help nor invalid flags should need a store or an active session.
	a := App{}
	for _, tt := range []struct {
		command string
		invalid string
	}{
		{"login", "--read-only"},
		{"logout", "--provider=pomerium"},
		{"sync", "--read-only"},
		{"context", "--context=lab"},
		{"context list", "--context=lab"},
		{"context current", "--read-only"},
		{"context use", "--context=lab"},
		{"assistant chat", "--auth=reverseProxy"},
		{"assistant ask", "--auth=reverseProxy"},
		{"assistant acp", "--chat=id"},
		{"assistant acp orca", "--continue"},
	} {
		t.Run(tt.command, func(t *testing.T) {
			args := strings.Fields(tt.command)
			help, _ := invoke(t, a, 0, append(args, "--help")...)
			require.Contains(t, help, "swd "+tt.command+" ")
			out, diag := invoke(t, a, 1, append(args, tt.invalid)...)
			assert.Empty(t, out)
			assert.Contains(t, diag, "swd "+tt.command+" --help")
		})
	}
}

func TestCommandGroups(t *testing.T) {
	for _, tt := range []struct {
		args     []string
		children []string
	}{
		{nil, []string{"login", "logout", "context", "sync", "assistant"}},
		{[]string{"context"}, []string{"list", "current", "use"}},
		{[]string{"assistant", "--help"}, []string{"chat", "ask", "acp"}},
	} {
		out, _ := invoke(t, App{}, 0, tt.args...)
		for _, name := range tt.children {
			assert.Contains(t, out, name)
		}
	}
}

func TestInvalidArguments(t *testing.T) {
	for _, args := range [][]string{
		{"PRIVATE"}, {"context", "PRIVATE"}, {"context", "use"}, {"context", "use", "a", "b"},
		{"context", "list", "extra"}, {"context", "current", "extra"}, {"logout", "extra"},
		{"sync", "PRIVATE"}, {"sync", "--context", "lab", "--context", "other"},
		{"login", "https://PRIVATE"}, {"login", "--context", "lab", "one", "two"},
		{"assistant", "chat", "PRIVATE"}, {"assistant", "ask"}, {"assistant", "ask", "  "},
		{"assistant", "ask", "PRIVATE", "extra"}, {"assistant", "ask", "--chat=", "PRIVATE"},
		{"assistant", "ask", "--chat", "id", "--continue", "PRIVATE"},
		{"assistant", "--context", "lab", "ask", "--context", "other", "PRIVATE"},
		{"assistant", "ask", "--read-only=PRIVATE", "question"},
	} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			out, diag := invoke(t, App{}, 1, args...)
			assert.Empty(t, out)
			assert.Contains(t, diag, "--help")
		})
	}
}

func TestDefaultChatRequiresTerminal(t *testing.T) {
	for _, args := range [][]string{{"assistant"}, {"assistant", "chat"}, {"assistant", "--continue"}, {"assistant", "--chat", "id"}} {
		out, diag := invoke(t, App{}, 1, args...)
		assert.Empty(t, out)
		assert.Contains(t, diag, "swd assistant ask")
	}
}
