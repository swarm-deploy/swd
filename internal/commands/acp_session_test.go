package commands

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/swarm-deploy/swd/internal/config"
)

func TestACPCancelAndTerminalIsolation(t *testing.T) {
	var cancels atomic.Int32
	first := make(chan obj, 1)
	release := make(chan struct{})
	a := connected(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			id := strings.TrimPrefix(r.URL.Path, base+"chats/")
			fmt.Fprintf(w, `{"id":%q,"read_only":false,"messages":[]}`, id)
			return
		}
		b := body(t, r)
		if strings.HasSuffix(r.URL.Path, "/cancel") {
			cancels.Add(1)
			q := <-first
			assert.Equal(t, base+"chats/"+q["conversation_id"].(string)+"/cancel", r.URL.Path)
			assert.Equal(t, obj{"request_id": q["request_id"]}, b)
			w.WriteHeader(204)
			return
		}
		switch b["message"] {
		case "terminal":
			assert.NotContains(t, b, "conversation_id")
			b["conversation_id"] = "A"
		case "resume":
			assert.Equal(t, "A", b["conversation_id"])
		case "slow":
			first <- b
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
			reply(w, b, "in_progress", obj{"cancellable": true, "poll_after_ms": 60000, "progress": "working"})
			return
		case nil:
			assert.NotContains(t, b, "message")
			assert.Equal(t, int32(1), cancels.Load())
			reply(w, b, "cancelled", obj{"activity": []obj{{"id": "a", "tool": "inspect", "status": "cancelled"}}})
			return
		case "err":
			w.WriteHeader(403)
			return
		case "parallel", "next":
			assert.NotEqual(t, "A", b["conversation_id"])
		default:
			t.Errorf("unexpected message")
		}
		reply(w, b, "completed", obj{"answer": "done"})
	})
	invoke(t, a, 0, "assistant", "ask", "terminal")
	p := startACP(t, a, "--context", "lab")
	p.init(false)
	id, other := p.newChat(), p.newChat()
	require.NotEqual(t, id, other)
	p.prompt("slow", id, "slow")
	p.stop(id)
	p.stop(id)
	p.prompt("busy", id, "overlap")
	p.failure("busy", -32602)
	p.prompt("other", other, "parallel")
	assert.Equal(t, "done", p.chunk(other))
	assert.Equal(t, "end_turn", p.result("other")["stopReason"])
	p.stop(other)
	close(release)
	assert.Equal(t, "failed", p.update(id, "tool_call")["status"])
	assert.Equal(t, "cancelled", p.result("slow")["stopReason"])
	p.stop(id)
	p.prompt("next", id, "next")
	p.chunk(id)
	assert.Equal(t, "end_turn", p.result("next")["stopReason"])
	p.load(id)
	p.result("load")
	p.prompt("err", id, "err")
	p.failure("err", -32603)
	invoke(t, a, 0, "assistant", "ask", "--continue", "resume")
	current, _ := invoke(t, a, 0, "context", "current")
	assert.Equal(t, "lab\n", current)
	assert.Equal(t, int32(1), cancels.Load())
}

func TestACPCancellationOutcomes(t *testing.T) {
	for _, tc := range []struct {
		name        string
		cancellable bool
		status      int
		final       string
	}{
		{"unavailable", false, 0, "completed"},
		{"lost race", true, 409, "completed"},
		{"unconfirmed", true, 404, "failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cancels atomic.Int32
			a := connected(t, func(w http.ResponseWriter, r *http.Request) {
				b := body(t, r)
				if strings.HasSuffix(r.URL.Path, "/cancel") {
					cancels.Add(1)
					w.WriteHeader(tc.status)
					return
				}
				if b["message"] != nil {
					reply(w, b, "in_progress", obj{"cancellable": tc.cancellable, "poll_after_ms": 60000, "progress": "working"})
					return
				}
				reply(w, b, tc.final, obj{"answer": "complete"})
			})
			p := startACP(t, a)
			p.init(true)
			id := p.newChat()
			p.prompt("q", id, "run")
			p.update(id, "notice")
			p.stop(id)
			p.stop(id)
			notice := p.update(id, "notice")
			if tc.final == "failed" {
				assert.Contains(t, notice["title"], "unconfirmed")
				assert.Contains(t, p.failure("q", -32603), "Cancellation unconfirmed")
			} else {
				assert.Equal(t, "complete", p.chunk(id))
				assert.Equal(t, "end_turn", p.result("q")["stopReason"])
			}
			assert.Equal(t, tc.cancellable, cancels.Load() == 1)
		})
	}
}

func TestACPActiveLoad(t *testing.T) {
	for _, mode := range []string{"resume", "overlap", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			var polls, cancels atomic.Int32
			a := connected(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "GET" {
					messages := `[{"role":"user","content":"ask"}]`
					if mode == "overlap" {
						messages = `[{"role":"user","content":"ask"},{"role":"assistant","sequence":2,"content":"once"}]`
					}
					fmt.Fprintf(w, `{"id":"chat","messages":%s,"read_only":true,"active_request":{"request_id":"r","cancellable":true,"progress":"running","poll_after_ms":1}}`, messages)
					return
				}
				b := body(t, r)
				if strings.HasSuffix(r.URL.Path, "/cancel") {
					cancels.Add(1)
					assert.Equal(t, obj{"request_id": "r"}, b)
					w.WriteHeader(204)
					return
				}
				assert.Equal(t, obj{"conversation_id": "chat", "request_id": "r", "wait_timeout_ms": float64(750)}, b)
				polls.Add(1)
				if mode == "cancel" {
					reply(w, b, "cancelled", obj{})
					return
				}
				reply(w, b, "completed", obj{"answer": "once", "answer_sequence": 2})
			})
			p := startACP(t, a, "--read-only")
			p.init(false)
			p.load("chat")
			if mode == "cancel" {
				p.stop("chat")
			}
			p.update("chat", "user_message_chunk")
			if mode != "cancel" {
				assert.Equal(t, "once", p.chunk("chat"))
			}
			assert.Empty(t, p.result("load"))
			assert.Equal(t, int32(1), polls.Load())
			assert.Equal(t, mode == "cancel", cancels.Load() == 1)
		})
	}
}

func TestACPFailures(t *testing.T) {
	var posts atomic.Int32
	a := connected(t, func(w http.ResponseWriter, r *http.Request) {
		b := body(t, r)
		assert.Equal(t, true, b["read_only"])
		posts.Add(1)
		switch b["message"] {
		case "401":
			w.WriteHeader(401)
		case "403":
			w.WriteHeader(403)
		case "broken":
			fmt.Fprint(w, `{"PRIVATE":`)
		case "disconnect":
			panic(http.ErrAbortHandler)
		case "rejected":
			reply(w, b, "rejected", obj{"error_message": "PRIVATE"})
		case "request":
			b["request_id"] = "wrong"
			reply(w, b, "completed", obj{"answer": "PRIVATE"})
		case "conversation":
			b["conversation_id"] = "wrong"
			reply(w, b, "completed", obj{"answer": "PRIVATE"})
		default:
			t.Error("unexpected request")
		}
	})
	p := startACP(t, a, "--read-only")
	p.init(false)
	id := p.newChat()
	for i, tc := range []struct {
		text, hint string
		code       int
	}{
		{"401", "401", -32000}, {"403", "403", -32603}, {"broken", "invalid", -32603}, {"disconnect", "connectivity", -32603},
		{"request", "invalid", -32603}, {"conversation", "invalid", -32603}, {"rejected", "rejected", -32603},
	} {
		p.prompt("q", id, tc.text)
		msg := p.failure("q", tc.code)
		assert.Contains(t, msg, tc.hint)
		if tc.text == "401" {
			assert.Contains(t, msg, "swd login --context lab")
		}
		assert.Equal(t, int32(i+1), posts.Load())
	}
}

func TestACPDisconnect(t *testing.T) {
	for _, mode := range []string{"eof", "write", "timeout"} {
		t.Run(mode, func(t *testing.T) {
			var submitted atomic.Int32
			started, stopped := make(chan struct{}), make(chan struct{})
			a := connected(t, func(w http.ResponseWriter, r *http.Request) {
				b := body(t, r)
				if b["message"] != nil {
					submitted.Add(1)
					if mode != "timeout" {
						reply(w, b, "in_progress", obj{"poll_after_ms": 1})
						return
					}
				}
				close(started)
				<-r.Context().Done()
				close(stopped)
			})
			p := startACP(t, a)
			p.init(false)
			id := p.newChat()
			p.prompt("q", id, "PRIVATE")
			select {
			case <-started:
			case <-time.After(2 * time.Second):
				t.Fatal("request did not start")
			}
			switch mode {
			case "eof":
				p.close(0)
			case "write":
				_ = p.stdout.Close()
				p.send("bad", "unknown", obj{})
				p.close(1)
			case "timeout":
				assert.Contains(t, p.failure("q", -32603), "timed out")
			}
			select {
			case <-stopped:
			case <-time.After(2 * time.Second):
				t.Fatal("HTTP not cancelled")
			}
			assert.Equal(t, int32(1), submitted.Load())
		})
	}
}

func TestACPContextSnapshot(t *testing.T) {
	var calls atomic.Int32
	a := connected(t, func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_ = json.NewEncoder(w).Encode(obj{"chats": []obj{}})
	})
	require.NoError(t, a.store.Update(t.Context(), func(c *config.Config) error {
		c.Contexts["other"] = config.Profile{URL: "https://other.invalid", Auth: "reverseProxy", Provider: "pomerium"}
		return nil
	}))
	p := startACP(t, a)
	p.init(false)
	invoke(t, a, 0, "context", "use", "other")
	p.send("list", "session/list", obj{})
	p.result("list")
	p.close(0)
	p = startACP(t, a, "--context", "lab")
	p.init(false)
	p.send("list", "session/list", obj{})
	p.result("list")
	out, _ := invoke(t, a, 0, "context", "current")
	assert.Equal(t, "other\n", out)
	assert.Equal(t, int32(2), calls.Load())
}

func TestACPRequiresConfirmedModeBeforeContinuing(t *testing.T) {
	for _, mode := range []string{"writable", "unknown", "restricted"} {
		t.Run(mode, func(t *testing.T) {
			var posts atomic.Int32
			a := connected(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "GET" {
					h := obj{"id": strings.TrimPrefix(r.URL.Path, base+"chats/"), "messages": []obj{}}
					if mode != "unknown" {
						h["read_only"] = mode == "restricted"
					}
					assert.NoError(t, json.NewEncoder(w).Encode(h))
					return
				}
				b := body(t, r)
				if posts.Add(1) == 1 {
					assert.Equal(t, true, b["read_only"])
				} else {
					assert.NotContains(t, b, "read_only")
				}
				reply(w, b, "completed", obj{"answer": "ok"})
			})
			p := startACP(t, a, "--read-only")
			p.init(false)
			id := p.newChat()
			p.prompt("q", id, "first")
			p.chunk(id)
			p.result("q")
			p.prompt("q", id, "second")
			if mode == "restricted" {
				p.chunk(id)
				p.result("q")
				assert.Equal(t, int32(2), posts.Load())
			} else {
				p.failure("q", -32603)
				assert.Equal(t, int32(1), posts.Load())
			}
		})
	}
}
