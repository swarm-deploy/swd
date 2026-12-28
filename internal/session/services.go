package session

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"
)

// Service describes the current Swarm specification and task counts.
type Service struct {
	ID         string    `json:"id"`                            // Docker service ID.
	Name       string    `json:"name"`                          // Local service name.
	FullName   string    `json:"full_name"`                     // Docker name including any stack prefix.
	Stack      string    `json:"stack"`                         // Empty for standalone services.
	Image      string    `json:"image"`                         // Spec image, which can differ from running tasks during rollout.
	Mode       string    `json:"mode"`                          // Swarm scheduling mode.
	Cron       bool      `json:"cron"`                          // Whether the service has a cron schedule.
	UpdatedAt  time.Time `json:"updated_at"`                    // Last spec update.
	Configured *int64    `json:"configured_replicas,omitempty"` // Configured count for replicated services.
	Replicas   struct {
		Running *int64 `json:"running"` // Currently running tasks.
		Desired *int64 `json:"desired"` // Desired task count reported by Swarm.
	} `json:"replicas"` // Live counts.
}

// ServiceList contains live services, including those outside GitOps.
type ServiceList struct {
	Services []Service `json:"services"` // Matching services ordered by Docker name.
}

// Services applies the server's node filter and then narrows the live result locally.
func (s *Session) Services(ctx context.Context, stack, node string, underReplicated bool) (ServiceList, error) {
	q := url.Values{}
	if node != "" {
		q.Set("node_id", node)
	}
	var list ServiceList
	if err := s.readJSON(ctx, "Swarm services", "swarm/services", q, &list); err != nil {
		return list, err
	}
	if list.Services == nil {
		return list, errors.New("invalid Swarm services response")
	}
	for _, v := range list.Services {
		if !validSegment(v.ID) || v.FullName == "" || v.Mode == "" {
			return list, errors.New("invalid Swarm service")
		}
		r := v.Replicas
		if r.Running == nil || r.Desired == nil || *r.Running < 0 || *r.Desired < 0 {
			return list, errors.New("invalid Swarm service replica counts")
		}
	}
	list.Services = slices.DeleteFunc(list.Services, func(v Service) bool {
		if stack != "" && stack != v.Stack {
			return true
		}
		regular := v.Mode == "replicated" || v.Mode == "global"
		return underReplicated && (!regular || *v.Replicas.Running >= *v.Replicas.Desired)
	})
	slices.SortFunc(list.Services, func(a, b Service) int { return strings.Compare(a.FullName, b.FullName) })
	return list, nil
}

// Task describes a current or recent Swarm task without its environment.
type Task struct {
	ID          string     `json:"id"`                   // Task identifier.
	Slot        int64      `json:"slot"`                 // Swarm slot, zero if unassigned.
	Node        string     `json:"node"`                 // Node identifier.
	NodeName    string     `json:"node_name,omitempty"`  // Hostname when available.
	Desired     string     `json:"desired_state"`        // Desired task state.
	Current     string     `json:"current_state"`        // Observed task state.
	CreatedAt   *time.Time `json:"created_at,omitempty"` // Task creation time.
	UpdatedAt   *time.Time `json:"updated_at,omitempty"` // Last task update.
	ContainerID string     `json:"container_id"`         // Docker container identifier.
	ExitCode    *int64     `json:"exit_code,omitempty"`  // Exit code when reported.
	Error       string     `json:"error,omitempty"`      // Swarm task error.
}

// TaskList is the Realtime snapshot for one service.
type TaskList struct {
	Tasks []Task `json:"tasks"` // Tasks in server order.
}

// Tasks accepts a service ID or full Docker name.
func (s *Session) Tasks(ctx context.Context, name string) (TaskList, error) {
	var list TaskList
	if !validSegment(name) {
		return list, errors.New("invalid service name or ID")
	}
	if err := s.readJSON(ctx, "service tasks", "swarm/services/"+url.PathEscape(name)+"/tasks", nil, &list); err != nil {
		return list, err
	}
	if list.Tasks == nil {
		return list, errors.New("invalid service tasks response")
	}
	for _, t := range list.Tasks {
		if t.ID == "" || t.Current == "" || t.Desired == "" {
			return list, errors.New("invalid service task")
		}
	}
	return list, nil
}

// CatalogState reports GitOps ownership and synchronization independently of runtime.
type CatalogState struct {
	DockerID string `json:"docker_id"`            // May be empty for legacy catalog entries.
	FullName string `json:"full_name"`            // Name including the stack prefix.
	Managed  bool   `json:"managed"`              // GitOps owns this service.
	Sync     string `json:"sync_status"`          // Server's synchronization status.
	Error    string `json:"sync_error,omitempty"` // Synchronization error.
}

// ServiceDeployment describes the last deployment that targeted a specific service.
type ServiceDeployment struct {
	ID        string    `json:"id"`               // Deployment ID.
	Status    string    `json:"status"`           // Deployment outcome.
	Commit    string    `json:"commit,omitempty"` // Service revision.
	CreatedAt time.Time `json:"created_at"`       // Start time, not completion time.
}

// ServiceDetails combines runtime, catalog and deployment history without inferring health.
type ServiceDetails struct {
	Service Service `json:"service"` // Live Swarm service.
	TaskList
	GitOps *CatalogState      `json:"gitops"`          // Null when absent from the catalog.
	Last   *ServiceDeployment `json:"last_deployment"` // Null if there is no history.
}

// Service reads the current ID or exact Docker name, then binds the task read to that ID.
func (s *Session) Service(ctx context.Context, name string) (ServiceDetails, error) {
	var detail ServiceDetails
	list, err := s.Services(ctx, "", "", false)
	if err != nil {
		return detail, err
	}
	for _, v := range list.Services {
		if v.FullName == name || v.ID == name {
			if detail.Service.ID != "" {
				return detail, errors.New("ambiguous service name or ID")
			}
			detail.Service = v
		}
	}
	v := detail.Service
	if v.ID == "" {
		return detail, errors.New("service not found. Use a full name from swd service ls or a Docker service ID")
	}
	detail.TaskList, err = s.Tasks(ctx, v.ID)
	if err != nil || v.Stack == "" {
		return detail, err
	}
	if !validSegment(v.Stack) || !validSegment(v.Name) {
		return detail, errors.New("invalid Swarm service name or stack")
	}

	var catalog struct {
		Services []struct {
			CatalogState
			Stack string `json:"stack"`
			Name  string `json:"name"`
		} `json:"services"`
	}
	if err := s.readJSON(ctx, "service catalog", "services", url.Values{"stack": {v.Stack}}, &catalog); err != nil {
		return detail, err
	}
	if catalog.Services == nil {
		return detail, errors.New("invalid service catalog response")
	}
	for _, item := range catalog.Services {
		if item.DockerID == v.ID {
			detail.GitOps = &item.CatalogState
			break
		}
		if item.DockerID != "" {
			continue
		}
		// A failed Docker inspection leaves only the catalog's stack and service name.
		byStackAndName := item.FullName == "" && item.Stack == v.Stack && item.Name == v.Name
		if item.FullName == v.FullName || (detail.GitOps == nil && byStackAndName) {
			detail.GitOps = &item.CatalogState
		}
	}
	var history struct {
		Deployments []ServiceDeployment `json:"deployments"`
	}
	path := "stacks/" + url.PathEscape(v.Stack) + "/services/" + url.PathEscape(v.Name) + "/deployments"
	if err := s.readJSON(ctx, "service deployments", path, url.Values{"limit": {"1"}}, &history); err != nil {
		return detail, err
	}
	if history.Deployments == nil {
		return detail, errors.New("invalid service deployments response")
	}
	if len(history.Deployments) > 0 {
		if history.Deployments[0].ID == "" || history.Deployments[0].Status == "" || history.Deployments[0].CreatedAt.IsZero() {
			return detail, errors.New("invalid service deployment")
		}
		detail.Last = &history.Deployments[0]
	}
	return detail, nil
}
