// Package acp exposes the server Assistant to ACP v1 clients over stdio.
package acp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/swarm-deploy/swd/internal/session"
)

type object = map[string]any

type request struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params"`
}

type failure struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
	Data    object `json:"data,omitempty"`
}

func invalid(message string) *failure { return &failure{-32602, message, nil} }

func missing(id string) *failure {
	return &failure{-32002, "Session not found", object{"sessionId": id}}
}

func response(id json.RawMessage, result any, err *failure) object {
	msg := object{"jsonrpc": "2.0", "id": id}
	if err != nil {
		msg["error"] = err
	} else {
		msg["result"] = result
	}
	return msg
}

func validID(id json.RawMessage) bool {
	if len(id) == 0 || id[0] == '"' || string(id) == "null" {
		return true
	}
	_, err := strconv.ParseInt(string(id), 10, 64)
	return err == nil
}

func decode(line []byte) (request, *failure) {
	var r request
	if !utf8.Valid(line) || !json.Valid(line) {
		return r, &failure{-32700, "Parse error", nil}
	}
	if json.Unmarshal(line, &r) != nil || r.JSONRPC != "2.0" || r.Method == "" || !validID(r.ID) {
		return request{}, &failure{-32600, "Invalid request", nil}
	}
	if r.Params == nil {
		r.Params = json.RawMessage(`{}`)
	}
	return r, nil
}

// Options configures one ACP connection.
type Options struct {
	// Cwd is the fallback working directory for saved chats.
	Cwd string
	// ReadOnly limits the connection to read-only chats.
	ReadOnly bool
	// Client selects the client-specific behavior. Nil uses DefaultClient.
	Client ACPClient
}

// Serve binds the result of one Manager.Open to the connection. A failed
// login still permits initialization so the client can display the remedy.
func Serve(ctx context.Context, in io.Reader, out io.Writer, opts Options, s *session.Session, openErr error) error {
	if s == nil && openErr == nil {
		return errors.New("missing ACP connection")
	}
	if opts.Client == nil {
		opts.Client = DefaultClient{}
	}
	ctx, cancel := context.WithCancelCause(ctx)
	a := &agent{
		session: s, openErr: openErr, cwd: opts.Cwd, restricted: opts.ReadOnly, client: opts.Client,
		sessions: make(map[string]chat),
		active:   make(map[string]func()),
		events:   make(chan event),
	}
	var workers sync.WaitGroup
	defer workers.Wait()
	defer cancel(nil)

	lines := make(chan []byte)
	go readLines(ctx, in, lines, cancel)
	// A blocked pipe must not keep HTTP work alive on disconnect.
	interrupt := context.AfterFunc(ctx, func() {
		if c, ok := in.(io.Closer); ok {
			_ = c.Close()
		}
		if c, ok := out.(io.Closer); ok {
			_ = c.Close()
		}
	})
	defer interrupt()
	encoder := json.NewEncoder(out)
	for {
		var msg object
		select {
		case <-ctx.Done():
			if errors.Is(context.Cause(ctx), io.EOF) {
				return nil
			}
			return context.Cause(ctx)
		case line, ok := <-lines:
			if !ok {
				return nil
			}
			r, err := decode(line)
			if err != nil {
				msg = response(nil, nil, err)
			} else {
				msg = a.dispatch(ctx, r, &workers)
			}
		case e := <-a.events:
			msg = a.finish(e)
		}
		if msg != nil && encoder.Encode(msg) != nil {
			if errors.Is(context.Cause(ctx), io.EOF) {
				return nil
			}
			cancel(errors.New("cannot write ACP output"))
			return context.Cause(ctx)
		}
	}
}

func readLines(ctx context.Context, in io.Reader, lines chan<- []byte, cancel context.CancelCauseFunc) {
	scanner := bufio.NewScanner(in)
	scanner.Buffer(nil, 32<<20)
	for scanner.Scan() {
		select {
		case lines <- bytes.Clone(scanner.Bytes()):
		case <-ctx.Done():
			return
		}
	}
	if scanner.Err() != nil {
		cancel(errors.New("cannot read ACP input"))
		return
	}
	// Finish the last synchronous response before shutdown. If the peer
	// stopped reading too, bound the wait for a blocked output pipe.
	close(lines)
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		cancel(io.EOF)
	}
}
