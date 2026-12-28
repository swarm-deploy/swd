package session

import (
	"context"
	"errors"
	"net/url"
	"strconv"
	"time"
)

// DeploymentSummary describes one desired-state deployment across its attempts.
type DeploymentSummary struct {
	ID           string     `json:"id"`                    // Full deployment ID.
	Stack        string     `json:"stack"`                 // Stack name.
	Commit       string     `json:"commit"`                // GitOps revision.
	Status       string     `json:"status"`                // Overall outcome or running.
	Phase        string     `json:"phase"`                 // Current or terminal phase.
	AttemptCount int        `json:"attempt_count"`         // Number of attempts.
	StartedAt    time.Time  `json:"started_at"`            // First attempt start.
	FinishedAt   *time.Time `json:"finished_at,omitempty"` // Completion time, if known.
	DurationMS   *int64     `json:"duration_ms,omitempty"` // Elapsed milliseconds reported by the server.
}

// DeploymentList is one newest-first page.
type DeploymentList struct {
	Deployments []DeploymentSummary `json:"deployments"`           // Matching deployments.
	NextCursor  string              `json:"next_cursor,omitempty"` // Opaque continuation token.
}

// Deployments reads the newest deployments targeted at the optional stack and service.
func (s *Session) Deployments(ctx context.Context, stack, service string, limit int) (DeploymentList, error) {
	q := url.Values{"limit": {strconv.Itoa(limit)}}
	if stack != "" {
		q.Set("stack", stack)
	}
	if service != "" {
		q.Set("service_name", service)
	}
	var page DeploymentList
	if err := s.readJSON(ctx, "deployments", "deployments", q, &page); err != nil {
		return page, err
	}
	if page.Deployments == nil {
		return page, errors.New("invalid deployments response")
	}
	for _, d := range page.Deployments {
		if !validSegment(d.ID) || d.Stack == "" || d.Status == "" || d.StartedAt.IsZero() {
			return page, errors.New("invalid deployment summary")
		}
	}
	return page, nil
}

// Deployment is a display projection. Raw configuration YAML is deliberately excluded.
type Deployment struct {
	DeploymentSummary
	Apply         string    `json:"apply_status"`         // Apply stage result.
	Verification  string    `json:"verification_status"`  // Verification result.
	Cleanup       string    `json:"cleanup_status"`       // Cleanup result.
	Reason        string    `json:"reason,omitempty"`     // Outcome explanation.
	Diagnostic    string    `json:"diagnostic,omitempty"` // Server diagnostic.
	DiffAvailable bool      `json:"diff_available"`       // Whether the server could compare states.
	Changes       []Change  `json:"changes"`              // Structured resource changes.
	Attempts      []Attempt `json:"attempts"`             // Execution history.
	Skipped       []string  `json:"skipped_services"`     // Services preserved during deployment.
}

// Change describes one field in the server's structured diff.
type Change struct {
	Type      string  `json:"resourceType"`     // Resource kind.
	Name      string  `json:"resourceName"`     // Resource name.
	Field     string  `json:"field"`            // Changed field.
	Operation string  `json:"operation"`        // Added, changed or removed.
	Redacted  bool    `json:"redacted"`         // Whether values must be suppressed.
	Before    *string `json:"before,omitempty"` // Previous public value.
	After     *string `json:"after,omitempty"`  // New public value.
}

// Attempt is one execution of a deployment.
type Attempt struct {
	ID         string    `json:"id"`                    // Server attempt identifier.
	Number     int       `json:"number"`                // One-based sequence number.
	Status     string    `json:"status"`                // Attempt outcome.
	Phase      string    `json:"phase"`                 // Last execution phase.
	StartedAt  time.Time `json:"started_at"`            // Attempt start.
	DurationMS *int64    `json:"duration_ms,omitempty"` // Duration in milliseconds.
	Reason     string    `json:"reason,omitempty"`      // Outcome explanation.
	Diagnostic string    `json:"diagnostic,omitempty"`  // Failure details.
	Skipped    []string  `json:"skipped_services"`      // Services omitted from this attempt.
	InitJobs   []struct {
		Service string `json:"service_name"` // Owning service.
		Name    string `json:"job_name"`     // Init job name.
		Status  string `json:"status"`       // Job outcome.
	} `json:"init_jobs"` // Init jobs in execution order.
}

// Deployment reads one full ID, optionally resolving the newest matching deployment first.
func (s *Session) Deployment(ctx context.Context, id, stack, service string) (Deployment, error) {
	var d Deployment
	if id == "" {
		page, err := s.Deployments(ctx, stack, service, 1)
		if err != nil {
			return d, err
		}
		if len(page.Deployments) == 0 {
			return d, errors.New("no matching deployments")
		}
		id = page.Deployments[0].ID
	}
	if !validSegment(id) {
		return d, errors.New("invalid deployment ID")
	}
	if err := s.readJSON(ctx, "deployment", "deployments/"+url.PathEscape(id), nil, &d); err != nil {
		return d, err
	}
	if d.ID != id || d.Stack == "" || d.Status == "" || d.StartedAt.IsZero() || d.Attempts == nil || d.Changes == nil {
		return d, errors.New("invalid deployment response")
	}
	for i, change := range d.Changes {
		if change.Redacted {
			d.Changes[i].Before, d.Changes[i].After = nil, nil
		}
	}
	return d, nil
}
