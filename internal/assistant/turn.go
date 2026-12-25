package assistant

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"
)

// Activity describes one invocation within one response.
type Activity struct {
	// ID is stable across snapshots.
	ID string `json:"id"`
	// Tool is the server's technical name.
	Tool string `json:"tool"`
	// Title is the localized display name.
	Title string `json:"title"`
	// Status is the latest execution state.
	Status string `json:"status"`
	// Duration is elapsed time in milliseconds when known.
	Duration *int64 `json:"duration_ms"`
}

// Reply is one immutable server snapshot.
type Reply struct {
	// ID is the assigned conversation ID.
	ID string `json:"conversation_id"`
	// RequestID identifies the turn.
	RequestID string `json:"request_id"`
	// Status distinguishes pending and terminal replies.
	Status string `json:"status"`
	// Cancellable allows a single stop request.
	Cancellable bool `json:"cancellable"`
	// PollAfter is the suggested delay in milliseconds.
	PollAfter int32 `json:"poll_after_ms"`
	// Progress is localized stage text.
	Progress string `json:"progress"`
	// Activity is ordered by invocation start.
	Activity []Activity `json:"activity"`
	// AnswerSequence identifies the persisted answer when available.
	AnswerSequence *int `json:"answer_sequence"`
	// Answer is the final Markdown response.
	Answer string `json:"answer"`
	// Selection offers follow-up replies.
	Selection Selection `json:"selection"`
	// ReadOnly is omitted when the chat mode is unknown.
	ReadOnly *bool `json:"read_only"`
	// Outcome can indicate a blocked operation.
	Outcome string `json:"outcome"`
	// Notice reports local cancellation state.
	Notice string `json:"-"`
}

var (
	// ErrCancelled means the server confirmed cancellation.
	ErrCancelled = errors.New("generation cancelled")
	// ErrBlocked means no requested operation was started.
	ErrBlocked = errors.New("operation blocked by the server")
	// ErrWritable prevents submitting a restricted question to a writable chat.
	ErrWritable = errors.New("this chat is writable; start a new read-only chat")
)

type request struct {
	Conversation string `json:"conversation_id,omitempty"`
	Request      string `json:"request_id"`
	Message      string `json:"message,omitempty"`
	ReadOnly     bool   `json:"read_only,omitempty"`
	Wait         int    `json:"wait_timeout_ms"`
}

// Turn describes either a new message or a resumed active request.
type Turn struct {
	// NewChatID optionally assigns an ID before creation. It excludes Chat.
	NewChatID string
	// RequestID, if set, must be echoed by the server for this message.
	RequestID string
	// Chat is empty for a new conversation.
	Chat History
	// Message must be empty when resuming an active reply.
	Message string
	// ReadOnly restricts new and existing chats for this invocation.
	ReadOnly bool
}

// Run posts at most one message. Closing stop requests server cancellation;
// cancelling ctx instead abandons local waiting immediately.
func (c *Client) Run(ctx context.Context, turn Turn, stop <-chan struct{}, observe func(Reply)) (Reply, error) {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	chat := turn.Chat
	if turn.NewChatID != "" && (!ValidID(turn.NewChatID) || chat.ID != "" || chat.Active != nil) {
		return Reply{}, errors.New("invalid new conversation ID")
	}
	conversation := chat.ID
	if conversation == "" {
		conversation = turn.NewChatID
	}
	var reply Reply
	if chat.Active != nil {
		if turn.Message != "" {
			return reply, errors.New("a reply is still active; wait or resume in the terminal")
		}
		reply = *chat.Active
	} else {
		if strings.TrimSpace(turn.Message) == "" {
			return reply, errors.New("provide a non-empty question")
		}
		if turn.ReadOnly && chat.ID != "" && (chat.ReadOnly == nil || !*chat.ReadOnly) {
			return reply, ErrWritable
		}
		requestID := turn.RequestID
		if requestID == "" {
			requestID = rand.Text()
		}
		payload := request{
			Conversation: conversation, Request: requestID, Message: turn.Message,
			ReadOnly: turn.ReadOnly && chat.ID == "", Wait: 1,
		}
		if err := c.request(ctx, "chat", payload, &reply); err != nil {
			return Reply{}, err
		}
	}
	if turn.RequestID != "" && (reply.RequestID != turn.RequestID || reply.Status == "cancelled" && reply.ID != conversation) {
		return Reply{}, errInvalid
	}
	if conversation != "" && reply.ID != "" && reply.ID != conversation {
		return Reply{}, errInvalid
	}
	var notice string
	for {
		if reply.Status != "in_progress" {
			err := terminal(reply)
			if errors.Is(err, errInvalid) {
				return Reply{}, err
			}
			return reply, err
		}
		if (conversation != "" && conversation != reply.ID) || !ValidID(reply.ID) || !ValidID(reply.RequestID) || reply.PollAfter < 0 {
			return Reply{}, errInvalid
		}
		reply.Notice = notice
		observe(reply)
		delay := time.Duration(reply.PollAfter) * time.Millisecond
		if delay == 0 {
			delay = 750 * time.Millisecond
		}
		timer := time.NewTimer(max(50*time.Millisecond, delay))
		select {
		case <-ctx.Done():
			timer.Stop()
			return Reply{}, ctx.Err()
		case <-stop:
			timer.Stop()
			stop = nil
			var end context.CancelFunc
			ctx, end = context.WithTimeout(ctx, 30*time.Second)
			defer end()
			notice = c.stop(ctx, reply)
			reply.Notice = notice
			observe(reply)
		case <-timer.C:
		}
		payload := request{Conversation: reply.ID, Request: reply.RequestID, Wait: 750}
		var next Reply
		if err := c.request(ctx, "chat", payload, &next); err != nil {
			return Reply{}, err
		}
		if next.ID != reply.ID || next.RequestID != reply.RequestID {
			return Reply{}, errInvalid
		}
		if next.ReadOnly == nil {
			next.ReadOnly = reply.ReadOnly
		}
		reply = next
	}
}

func (c *Client) stop(ctx context.Context, r Reply) string {
	if !r.Cancellable {
		return "Cancellation unavailable; waiting for the result"
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	err := c.request(ctx, "chats/"+url.PathEscape(r.ID)+"/cancel", map[string]string{"request_id": r.RequestID}, nil)
	if err != nil {
		return fmt.Sprintf("Cancellation unconfirmed (%v); checking status", err)
	}
	return "Stop requested; waiting for final status"
}

func terminal(r Reply) error {
	switch r.Status {
	case "completed":
		if !ValidID(r.ID) || !ValidID(r.RequestID) {
			return errInvalid
		}
		if r.Outcome == "operation_blocked" {
			return ErrBlocked
		}
		if strings.TrimSpace(r.Answer) == "" && len(r.Selection.Options) == 0 {
			return errInvalid
		}
		return nil
	case "cancelled":
		return ErrCancelled
	case "failed", "disabled", "rejected":
		return fmt.Errorf("Assistant %s", r.Status)
	default:
		return errInvalid
	}
}
