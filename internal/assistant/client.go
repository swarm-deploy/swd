// Package assistant speaks the public Assistant API. It never writes terminal output.
package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"unicode"
)

// Client is bound to an installation for its lifetime.
type Client struct {
	base string
	http *http.Client
}

// NewClient uses a configured, authenticated HTTP client.
func NewClient(base string, httpClient *http.Client) *Client {
	return &Client{base: base + "/api/v1/assistant/", http: httpClient}
}

// Summary identifies a server-side conversation.
type Summary struct {
	// ID is the conversation ID.
	ID string `json:"id"`
	// Title is the server's display name.
	Title string `json:"title"`
	// UpdatedAt is the last server activity in RFC 3339 format.
	UpdatedAt string `json:"updated_at"`
	// ReadOnly is nil if the server did not report the mode.
	ReadOnly *bool `json:"read_only"`
}

// Option is a possible follow-up, never an automatic confirmation.
type Option struct {
	// Label is the localized choice.
	Label string `json:"label"`
	// Description supplies additional context.
	Description string `json:"description"`
	// Value is sent verbatim when chosen.
	Value string `json:"value"`
}

// Selection contains the available replies.
type Selection struct {
	// Options are in presentation order.
	Options []Option `json:"options"`
}

// Message is a single history entry.
type Message struct {
	// Sequence identifies a stored message, including a completed reply.
	Sequence *int `json:"sequence"`
	// Role identifies the author.
	Role string `json:"role"`
	// Content holds the original Markdown.
	Content string `json:"content"`
	// Selection holds suggested replies.
	Selection Selection `json:"selection"`
	// Activity is the final tool snapshot.
	Activity []Activity `json:"activity"`
}

// History is the server's authoritative state for an opened chat.
type History struct {
	// ID is the conversation ID.
	ID string `json:"id"`
	// ReadOnly must be present in persisted history.
	ReadOnly *bool `json:"read_only"`
	// Messages are in conversation order.
	Messages []Message `json:"messages"`
	// Active identifies unfinished work to resume by polling.
	Active *Reply `json:"active_request"`
}

var (
	// ErrUnauthorized indicates missing or expired credentials.
	ErrUnauthorized = errors.New("authentication required")
	// ErrForbidden indicates a policy denial.
	ErrForbidden = errors.New("access denied by the server (403)")
	// ErrNotFound indicates a missing Assistant resource.
	ErrNotFound = errors.New("Assistant returned HTTP 404")
	errInvalid  = errors.New("invalid Assistant response")
)

// ValidID excludes path traversal and control characters from opaque IDs.
func ValidID(id string) bool {
	return id != "" && id != "." && id != ".." && !strings.ContainsAny(id, "/\\") &&
		strings.IndexFunc(id, func(r rune) bool { return unicode.IsControl(r) || unicode.IsSpace(r) }) < 0
}

// List also verifies login. A missing or null chats array is invalid.
func (c *Client) List(ctx context.Context) ([]Summary, error) {
	var result struct {
		Chats []Summary `json:"chats"`
	}
	if err := c.request(ctx, "chats", nil, &result); err != nil {
		return nil, err
	}
	if result.Chats == nil {
		return nil, errInvalid
	}
	return result.Chats, nil
}

// History fetches an exact chat, including any active request.
func (c *Client) History(ctx context.Context, id string) (History, error) {
	var h History
	if !ValidID(id) {
		return h, errors.New("invalid conversation ID")
	}
	if err := c.request(ctx, "chats/"+url.PathEscape(id), nil, &h); err != nil {
		return History{}, err
	}
	if h.ID != id || h.ReadOnly == nil || h.Messages == nil {
		return History{}, errInvalid
	}
	if h.Active != nil {
		if !ValidID(h.Active.RequestID) || h.Active.ID != "" && h.Active.ID != id {
			return History{}, errInvalid
		}
		h.Active.ID = id
		h.Active.Status = "in_progress"
		h.Active.ReadOnly = h.ReadOnly
	}
	return h, nil
}

func (c *Client) request(ctx context.Context, path string, payload, result any) error {
	method := http.MethodGet
	var body io.Reader
	if payload != nil {
		method = http.MethodPost
		data, err := json.Marshal(payload)
		if err != nil {
			return errors.New("cannot encode Assistant request")
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, body)
	if err != nil {
		return errors.New("invalid Assistant request")
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.http.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if errors.Is(err, context.DeadlineExceeded) {
			return errors.New("Assistant request timed out")
		}
		return errors.New("Assistant request failed; check connectivity and TLS")
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case 401:
		return ErrUnauthorized
	case 404:
		return ErrNotFound
	case 403:
		return ErrForbidden
	}
	if result == nil && (res.StatusCode == 204 || res.StatusCode == 409) {
		return nil
	}
	if res.StatusCode != 200 || result == nil {
		return fmt.Errorf("Assistant returned HTTP %d", res.StatusCode)
	}
	const limit = 16 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil || len(data) > limit || json.Unmarshal(data, result) != nil {
		return errInvalid
	}
	return nil
}
