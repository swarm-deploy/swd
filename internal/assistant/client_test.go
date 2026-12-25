package assistant

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTurnWire(t *testing.T) {
	var posts []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "application/json", r.Header.Get("Accept"))
		if r.Method == "GET" {
			assert.Equal(t, "/a/b/api/v1/assistant/chats/c", r.URL.Path)
			fmt.Fprint(w, `{"id":"c","read_only":true,"messages":[{"role":"assistant","content":"Choose","selection":{"options":[{"label":"Yes","value":"exact"}]}}]}`)
			return
		}
		assert.Equal(t, "/a/b/api/v1/assistant/chat", r.URL.Path)
		assert.Equal(t, "application/json", r.Header.Get("Content-Type"))
		var body map[string]any
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		posts = append(posts, body)
		if len(posts) == 1 {
			fmt.Fprint(w, `{"status":"in_progress","conversation_id":"c","request_id":"server","poll_after_ms":1,"cancellable":true}`)
			return
		}
		fmt.Fprint(w, `{"status":"completed","conversation_id":"c","request_id":"server","answer":"OK","activity":[{"id":"instant","status":"completed"}]}`)
	}))
	defer server.Close()
	c := NewClient(server.URL+"/a/b", server.Client())
	ctx := t.Context()
	observe := func(r Reply) { assert.Equal(t, "in_progress", r.Status) }
	for i := range 3 {
		turn := Turn{Message: "Проверка", ReadOnly: true}
		if i == 1 {
			h, err := c.History(ctx, "c")
			require.NoError(t, err)
			turn.Chat = h
			turn.Message = h.Messages[0].Selection.Options[0].Value
		}
		reply, err := c.Run(ctx, turn, nil, observe)
		require.NoError(t, err)
		assert.Equal(t, "OK", reply.Answer)
		assert.Len(t, reply.Activity, 1)
	}
	server.Close()
	require.Len(t, posts, 4)
	assert.Equal(t, map[string]any{"message": "Проверка", "read_only": true, "wait_timeout_ms": float64(1), "request_id": posts[0]["request_id"]}, posts[0])
	assert.Equal(t, map[string]any{"conversation_id": "c", "request_id": "server", "wait_timeout_ms": float64(750)}, posts[1])
	assert.Equal(t, map[string]any{"conversation_id": "c", "request_id": posts[2]["request_id"], "message": "exact", "wait_timeout_ms": float64(1)}, posts[2])
	assert.NotContains(t, posts[3], "conversation_id")
	assert.Equal(t, true, posts[3]["read_only"])
	assert.NotEmpty(t, posts[0]["request_id"])
	assert.NotEqual(t, posts[0]["request_id"], posts[2]["request_id"])
	assert.NotEqual(t, posts[2]["request_id"], posts[3]["request_id"])
}

func TestCancellation(t *testing.T) {
	for _, tt := range []struct {
		name          string
		code          int
		final, notice string
		wantErr       error
	}{
		{"accepted", 204, "cancelled", "Stop requested", ErrCancelled},
		{"lost race", 409, "completed", "Stop requested", nil},
		{"missing", 404, "completed", "unconfirmed", nil},
		{"unavailable", 0, "completed", "unavailable", nil},
		{"network failure", -1, "completed", "unconfirmed", nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var cancels, posts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
				if r.URL.Path == "/api/v1/assistant/chats/c/cancel" {
					cancels.Add(1)
					assert.Equal(t, map[string]any{"request_id": "r"}, body)
					if tt.code == -1 {
						panic(http.ErrAbortHandler)
					}
					w.WriteHeader(tt.code)
					return
				}
				if posts.Add(1) < 3 {
					fmt.Fprintf(w, `{"status":"in_progress","request_id":"r","conversation_id":"c","cancellable":%t,"poll_after_ms":1}`, tt.code != 0)
					return
				}
				fmt.Fprintf(w, `{"status":%q,"request_id":"r","conversation_id":"c","answer":"done"}`, tt.final)
			}))
			defer server.Close()
			stop := make(chan struct{})
			close(stop)
			var notice string
			result, err := NewClient(server.URL, server.Client()).Run(t.Context(), Turn{Message: "ask"}, stop, func(r Reply) { notice = r.Notice })
			assert.ErrorIs(t, err, tt.wantErr)
			assert.Equal(t, tt.final, result.Status)
			assert.Contains(t, notice, tt.notice)
			assert.Equal(t, int32(3), posts.Load())
			if tt.code == 0 {
				assert.Zero(t, cancels.Load())
			} else {
				assert.Equal(t, int32(1), cancels.Load())
			}
		})
	}
}

func TestActiveRequest(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			fmt.Fprint(w, `{"id":"c","read_only":false,"messages":[],"active_request":{"request_id":"pending","cancellable":true,"progress":"working"}}`)
			return
		}
		var body map[string]any
		assert.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		assert.Equal(t, map[string]any{"conversation_id": "c", "request_id": "pending", "wait_timeout_ms": float64(750)}, body)
		fmt.Fprint(w, `{"conversation_id":"c","request_id":"pending","status":"completed","answer":"OK"}`)
	}))
	defer server.Close()
	c := NewClient(server.URL, server.Client())
	h, err := c.History(t.Context(), "c")
	require.NoError(t, err)
	_, err = c.Run(t.Context(), Turn{Chat: h, Message: "new"}, nil, func(Reply) {})
	assert.ErrorContains(t, err, "active")
	r, err := c.Run(t.Context(), Turn{Chat: h}, nil, func(r Reply) { assert.Equal(t, "working", r.Progress) })
	assert.NoError(t, err)
	assert.Equal(t, "OK", r.Answer)
	h.Active = nil
	_, err = c.Run(t.Context(), Turn{Chat: h, Message: "new", ReadOnly: true}, nil, func(Reply) {})
	assert.ErrorIs(t, err, ErrWritable)
}

func TestTerminalAndMalformed(t *testing.T) {
	for _, status := range []string{"failed", "rejected", "disabled", "cancelled", "unexpected", "in_progress", "completed"} {
		t.Run(status, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprintf(w, `{"status":%q,"error_message":"PRIVATE"}`, status)
			}))
			defer server.Close()
			_, err := NewClient(server.URL, server.Client()).Run(t.Context(), Turn{Message: "private"}, nil, func(Reply) {})
			require.Error(t, err)
			assert.NotContains(t, err.Error(), "PRIVATE")
		})
	}
}
