package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/swarm-deploy/swd/internal/auth"
)

// TriggerSync requests one GitOps sync and checks the queue acknowledgement.
func (s *Session) TriggerSync(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.Profile.URL+"/api/v1/sync", nil)
	if err != nil {
		return errors.New("invalid sync request")
	}
	req.Header.Set("Accept", "application/json")
	res, err := s.http.Do(req)
	if err != nil {
		return syncRequestError(ctx, err)
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusUnauthorized:
		return auth.ErrUnauthorized
	case http.StatusForbidden:
		return auth.ErrForbidden
	case http.StatusAccepted:
	default:
		return fmt.Errorf("sync returned HTTP %d", res.StatusCode)
	}

	var result struct {
		Queued *bool `json:"queued"`
	}
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return syncRequestError(ctx, err)
	}
	if len(data) > limit || json.Unmarshal(data, &result) != nil || result.Queued == nil {
		return errors.New("invalid sync response")
	}
	if !*result.Queued {
		return errors.New("server did not queue the GitOps sync")
	}
	return nil
}

func syncRequestError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errors.New("sync request timed out")
	}
	return errors.New("sync request failed; check connectivity and TLS")
}
