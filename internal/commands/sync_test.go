package commands

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func syncServer(t *testing.T, sync http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if proxy(t, w, r) {
			return
		}
		if strings.HasSuffix(r.URL.Path, "/api/v1/assistant/chats") {
			fmt.Fprint(w, `{"chats":[]}`)
			return
		}
		assert.Equal(t, http.MethodPost, r.Method)
		assert.True(t, strings.HasSuffix(r.URL.Path, "/api/v1/sync"))
		sync(w, r)
	}))
	t.Cleanup(server.Close)
	return server
}

func TestSyncContext(t *testing.T) {
	var posts atomic.Int32
	server := syncServer(t, func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "application/json", r.Header.Get("Accept"))
		body, err := io.ReadAll(r.Body)
		assert.NoError(t, err)
		assert.Empty(t, body)
		switch posts.Add(1) {
		case 1:
			assert.Equal(t, "/stage/api/v1/sync", r.URL.RequestURI())
			assert.Equal(t, "Pomerium PRIVATE-stage", r.Header.Get("Authorization"))
		case 2:
			assert.Equal(t, "/prod/swarm/api/v1/sync", r.URL.RequestURI())
			assert.Equal(t, "Pomerium PRIVATE-prod", r.Header.Get("Authorization"))
		default:
			t.Error("unexpected sync request")
		}
		w.WriteHeader(http.StatusAccepted)
		fmt.Fprint(w, `{"queued":true}`)
	})
	a := testApp(t, server.Client().Transport, "PRIVATE-prod", "PRIVATE-stage")
	login(t, a, 0, "prod", server.URL+"/prod/swarm/")
	login(t, a, 0, "stage", server.URL+"/stage")

	out, _ := invoke(t, a, 0, "sync", "--context", "stage")
	assert.Equal(t, "GitOps sync queued for stage\n", out)
	out, _ = invoke(t, a, 0, "sync")
	assert.Equal(t, "GitOps sync queued for prod\n", out)
	assert.Equal(t, int32(2), posts.Load())
}

func TestSyncFailures(t *testing.T) {
	for _, tt := range []struct {
		name       string
		status     int
		body, hint string
	}{
		{"not queued", 202, `{"queued":false}`, "did not queue"},
		{"missing flag", 202, `{}`, "invalid sync response"},
		{"invalid JSON", 202, `{"queued":true}PRIVATE`, "invalid sync response"},
		{"wrong status", 200, `{"queued":true}`, "HTTP 200"},
		{"expired", 401, "PRIVATE", "swd login --context lab"},
		{"denied", 403, "PRIVATE", "denied"},
		{"unavailable", 503, "PRIVATE", "HTTP 503"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var posts atomic.Int32
			server := syncServer(t, func(w http.ResponseWriter, r *http.Request) {
				posts.Add(1)
				w.WriteHeader(tt.status)
				fmt.Fprint(w, tt.body)
			})
			a := testApp(t, server.Client().Transport, "PRIVATE-token")
			login(t, a, 0, "lab", server.URL)
			out, diag := invoke(t, a, 1, "sync")
			assert.Empty(t, out)
			assert.Contains(t, diag, tt.hint)
			assert.Equal(t, int32(1), posts.Load())
		})
	}
}

func TestSyncCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server := syncServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		w.(http.Flusher).Flush()
		cancel()
		<-r.Context().Done()
	})
	a := testApp(t, server.Client().Transport, "PRIVATE-token")
	login(t, a, 0, "lab", server.URL)
	var out, diag bytes.Buffer
	a.out, a.diagnostics = &out, &diag
	require.Equal(t, 130, a.Run(ctx, []string{"sync"}))
	assert.Empty(t, out.String())
	assert.Contains(t, diag.String(), "canceled")
}
