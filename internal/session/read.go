package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/swarm-deploy/swd/internal/auth"
)

// readJSON keeps credentials and error bodies out of diagnostics, even on proxy errors.
func (s *Session) readJSON(ctx context.Context, operation, path string, query url.Values, target any) error {
	address := s.Profile.URL + "/api/v1/" + path
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return fmt.Errorf("invalid %s request", operation)
	}
	req.Header.Set("Accept", "application/json")
	res, err := s.http.Do(req)
	if err != nil {
		return readError(ctx, operation, err)
	}
	defer func() { _ = res.Body.Close() }()
	switch res.StatusCode {
	case http.StatusUnauthorized:
		return auth.ErrUnauthorized
	case http.StatusForbidden:
		return auth.ErrForbidden
	case http.StatusOK:
	default:
		return fmt.Errorf("%s returned HTTP %d", operation, res.StatusCode)
	}

	const limit = 16 << 20
	data, err := io.ReadAll(io.LimitReader(res.Body, limit+1))
	if err != nil {
		return readError(ctx, operation, err)
	}
	if len(data) > limit {
		return fmt.Errorf("%s response exceeds 16 MiB", operation)
	}
	if json.Unmarshal(data, target) != nil {
		return fmt.Errorf("invalid %s response", operation)
	}
	return nil
}

func readError(ctx context.Context, operation string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("%s request timed out", operation)
	}
	return fmt.Errorf("%s request failed; check connectivity and TLS", operation)
}

func validSegment(s string) bool {
	return strings.TrimSpace(s) != "" && s != "." && s != ".." && !strings.ContainsAny(s, "/\\")
}
