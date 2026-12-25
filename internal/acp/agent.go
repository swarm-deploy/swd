package acp

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"runtime/debug"
	"sync"

	"github.com/swarm-deploy/swd/internal/assistant"
	"github.com/swarm-deploy/swd/internal/session"
)

// Only the stdio loop owns the maps. Workers receive a snapshot of one
// chat and return its next state before the client can send another prompt.
type agent struct {
	session              *session.Session
	openErr              error
	cwd                  string
	restricted, orca     bool
	initialized, notices bool
	sessions             map[string]chat
	active               map[string]func()
	events               chan event
}

type chat struct {
	cwd      string
	saved    bool
	readOnly *bool
	options  []assistant.Option
}

type event struct {
	request request
	id      string
	chat    chat
	update  object
	result  object
	err     *failure
}

func (a *agent) send(ctx context.Context, e event) {
	select {
	case a.events <- e:
	case <-ctx.Done():
	}
}

func (a *agent) finish(e event) object {
	if e.update != nil {
		return object{"jsonrpc": "2.0", "method": "session/update", "params": object{"sessionId": e.id, "update": e.update}}
	}
	if e.id != "" {
		delete(a.active, e.id)
		if e.request.Method == "session/load" && e.err != nil {
			delete(a.sessions, e.id)
		} else {
			a.sessions[e.id] = e.chat
		}
	}
	return response(e.request.ID, e.result, e.err)
}

func (a *agent) initialize(r request) object {
	var p struct {
		ProtocolVersion    *uint16
		ClientCapabilities struct {
			Session struct{ Notices *struct{} }
		}
	}
	if json.Unmarshal(r.Params, &p) != nil || p.ProtocolVersion == nil {
		return response(r.ID, nil, invalid("Expected protocolVersion and optional client capabilities"))
	}
	a.initialized = true
	a.notices = p.ClientCapabilities.Session.Notices != nil
	version := "dev"
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		version = info.Main.Version
	}
	return response(r.ID, object{
		"protocolVersion":   1,
		"agentInfo":         object{"name": "swd", "title": "swarm-deploy Assistant", "version": version},
		"agentCapabilities": object{"loadSession": true, "sessionCapabilities": object{"list": object{}}},
		"authMethods":       []string{},
	}, nil)
}

func (a *agent) diagnostic(id string, err error) *failure {
	if errors.Is(err, assistant.ErrNotFound) && id != "" {
		return missing(id)
	}
	if errors.Is(err, assistant.ErrUnauthorized) {
		if a.session == nil {
			return &failure{-32000, "Not signed in. " + err.Error(), nil}
		}
		return &failure{-32000, "HTTP 401. " + session.Diagnostic(a.session.Name, err).Error(), nil}
	}
	return &failure{-32603, err.Error(), nil}
}

func (a *agent) dispatch(ctx context.Context, r request, workers *sync.WaitGroup) object {
	if r.ID == nil {
		var p struct{ SessionID string }
		if a.initialized && r.Method == "session/cancel" && json.Unmarshal(r.Params, &p) == nil {
			if stop := a.active[p.SessionID]; stop != nil {
				stop()
			}
		}
		return nil
	}
	if r.Method == "initialize" && !a.initialized {
		return a.initialize(r)
	}
	if !a.initialized || r.Method == "initialize" {
		return response(r.ID, nil, &failure{-32600, "Initialize exactly once before using sessions", nil})
	}
	switch r.Method {
	case "session/new", "session/load", "session/list", "session/prompt":
	default:
		return response(r.ID, nil, &failure{-32601, "Method not found", nil})
	}
	if a.openErr != nil {
		return response(r.ID, nil, a.diagnostic("", a.openErr))
	}
	if r.Method == "session/list" {
		return a.startList(ctx, r, workers)
	}
	return a.startSession(ctx, r, workers)
}

func (a *agent) startList(ctx context.Context, r request, workers *sync.WaitGroup) object {
	var p struct{ Cwd, Cursor *string }
	if r.Params[0] != '{' || json.Unmarshal(r.Params, &p) != nil || p.Cursor != nil || p.Cwd != nil && !filepath.IsAbs(*p.Cwd) {
		return response(r.ID, nil, invalid("Expected an optional absolute cwd and no cursor"))
	}
	dirs := make(map[string]string, len(a.sessions))
	for id, c := range a.sessions {
		dirs[id] = c.cwd
	}
	workers.Go(func() {
		result, err := a.list(ctx, p.Cwd, dirs)
		a.send(ctx, event{request: r, result: result, err: err})
	})
	return nil
}

func (a *agent) startSession(ctx context.Context, r request, workers *sync.WaitGroup) object {
	var p struct {
		SessionID             string
		Cwd                   string
		McpServers            []json.RawMessage
		SystemPrompt          *json.RawMessage
		AdditionalDirectories []string
		Prompt                []block
	}
	if json.Unmarshal(r.Params, &p) != nil {
		return response(r.ID, nil, invalid("Invalid session parameters"))
	}
	if r.Method != "session/prompt" {
		if !filepath.IsAbs(p.Cwd) || p.McpServers == nil {
			return response(r.ID, nil, invalid("Provide an absolute cwd and an empty mcpServers array"))
		}
		if len(p.McpServers) > 0 || p.SystemPrompt != nil || len(p.AdditionalDirectories) > 0 {
			return response(r.ID, nil, invalid("MCP servers, system prompts and additional directories are unsupported"))
		}
		if r.Method == "session/new" {
			id := uuid()
			a.sessions[id] = chat{cwd: p.Cwd}
			return response(r.ID, object{"sessionId": id}, nil)
		}
	}
	id := p.SessionID
	if !assistant.ValidID(id) {
		return response(r.ID, nil, invalid("Invalid sessionId"))
	}
	if a.active[id] != nil {
		return response(r.ID, nil, invalid("This session is busy"))
	}
	c, ok := a.sessions[id]
	var question string
	if r.Method == "session/prompt" {
		if !ok {
			return response(r.ID, nil, missing(id))
		}
		// Orca would interpret a normal end_turn as successful compaction.
		if a.orca && isOrcaCompact(p.Prompt) {
			return response(r.ID, nil, invalid("Manual compaction is not supported. swarm-deploy manages context automatically."))
		}
		var err *failure
		question, err = message(p.Prompt, c.options)
		if err != nil {
			return response(r.ID, nil, err)
		}
	} else {
		c = chat{cwd: p.Cwd}
	}
	// Reserve synchronously so even a cancel on the very next line is observed.
	stop := make(chan struct{})
	a.active[id] = sync.OnceFunc(func() { close(stop) })
	workers.Go(func() {
		e := event{request: r, id: id, chat: c}
		if r.Method == "session/load" {
			e.result, e.err = a.load(ctx, id, &e.chat, stop)
		} else {
			e.result, e.err = a.prompt(ctx, id, &e.chat, question, stop)
		}
		a.send(ctx, e)
	})
	return nil
}

func uuid() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
