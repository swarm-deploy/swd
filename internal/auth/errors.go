package auth

import "errors"

var (
	// ErrUnauthorized indicates missing or expired credentials.
	ErrUnauthorized = errors.New("authentication required")
	// ErrForbidden indicates a policy denial.
	ErrForbidden = errors.New("access denied by the server (403)")
)
