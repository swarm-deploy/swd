package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func viewApp(t *testing.T, handler http.HandlerFunc) App {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if proxy(t, w, r) {
			return
		}
		if strings.HasSuffix(r.URL.Path, "/assistant/chats") {
			fmt.Fprint(w, `{"chats":[]}`)
			return
		}
		assert.Equal(t, "GET", r.Method)
		assert.Equal(t, "application/json", r.Header.Get("Accept"))
		assert.Equal(t, "Pomerium PRIVATE-lab", r.Header.Get("Authorization"))
		assert.True(t, strings.HasPrefix(r.URL.Path, "/lab/swarm/api/v1/"))
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	a := testApp(t, server.Client().Transport, "PRIVATE-lab")
	login(t, a, 0, "lab", server.URL+"/lab/swarm/")
	return a
}

const deploymentID = "69d31176-c667-4999-9ad2-b282be58e38e"
const deploymentFields = `"id":"` + deploymentID + `","stack":"backend","status":"failed","phase":"verification",
	"commit":"abcdef1234567890","started_at":"2026-01-02T03:04:05Z","duration_ms":62500,"attempt_count":1`

func TestDeploymentViews(t *testing.T) {
	a := viewApp(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case "/lab/swarm/api/v1/deployments?limit=30&service_name=api&stack=backend",
			"/lab/swarm/api/v1/deployments?limit=1&service_name=api&stack=backend":
			fmt.Fprint(w, `{"deployments":[{`+deploymentFields+`}]}`)
		case "/lab/swarm/api/v1/deployments/" + deploymentID:
			fmt.Fprint(w, `{`+deploymentFields+`,"configuration_yaml":"PRIVATE", "diff_available":true,
				"apply_status":"succeeded","verification_status":"failed","cleanup_status":"skipped",
				"diagnostic":"pull failed","skipped_services":["worker"],
				"changes":[{"resourceType":"service","resourceName":"api","field":"image","operation":"changed","before":"api:1","after":"api:2"},
					{"resourceType":"secret","resourceName":"db","field":"value","operation":"changed","redacted":true,"before":"PRIVATE","after":"PRIVATE"}],
				"attempts":[{"number":1,"status":"failed","phase":"verification","started_at":"2026-01-02T03:04:05Z","duration_ms":62500,
				"init_jobs":[{"service_name":"api","job_name":"migrate","status":"succeeded"}],"skipped_services":["worker"]}]}`)
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	})
	out, _ := invoke(t, a, 0, "deployment", "ls", "--stack", "backend", "--service", "api", "--limit", "30")
	assert.Contains(t, out, deploymentID)
	assert.Contains(t, out, "1m2.5s")
	assert.Contains(t, out, "abcdef12")
	assert.NotContains(t, out, "abcdef1234567890")

	out, _ = invoke(t, a, 0, "deployment", "show", "--latest", "--stack", "backend", "--service", "api")
	for _, part := range []string{"Verification", "failed", "pull failed", "api:1 → api:2", "[redacted]", "#1", "api/migrate", "worker"} {
		assert.Contains(t, out, part)
	}
	out, _ = invoke(t, a, 0, "deployment", "show", deploymentID, "-o", "json")
	var detail struct {
		ID      string
		Commit  string
		Changes []struct {
			Redacted      bool
			Before, After string
		}
	}
	require.NoError(t, json.Unmarshal([]byte(out), &detail))
	assert.Equal(t, deploymentID, detail.ID)
	assert.Equal(t, "abcdef1234567890", detail.Commit)
	require.Len(t, detail.Changes, 2)
	assert.True(t, detail.Changes[1].Redacted)
	assert.Empty(t, detail.Changes[1].Before)
	assert.Empty(t, detail.Changes[1].After)
}

const liveServices = `{"services":[
	{"id":"svc1","stack":"backend","name":"api","full_name":"backend_api","mode":"replicated","replicas":{"running":2,"desired":3},"configured_replicas":3,"image":"api:2","updated_at":"2026-01-02T03:04:05Z"},
	{"id":"svc2","stack":"backend","name":"worker","full_name":"backend_worker","mode":"replicated","replicas":{"running":0,"desired":0}},
	{"id":"svc3","stack":"backend","name":"job","full_name":"backend_job","mode":"replicated-job","replicas":{"running":0,"desired":1}},
	{"id":"svc4","stack":"backend","name":"agent","full_name":"backend_agent","mode":"global","replicas":{"running":1,"desired":2}},
	{"id":"svc5","stack":"","name":"standalone","full_name":"standalone","mode":"replicated","replicas":{"running":0,"desired":1}}
]}`

func TestServiceViews(t *testing.T) {
	a := viewApp(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case "/lab/swarm/api/v1/swarm/services", "/lab/swarm/api/v1/swarm/services?node_id=node1":
			fmt.Fprint(w, liveServices)
		case "/lab/swarm/api/v1/swarm/services/svc1/tasks", "/lab/swarm/api/v1/swarm/services/backend_api/tasks":
			fmt.Fprint(w, `{"tasks":[{"id":"abcdefghijklmnop","slot":3,"node":"n1","node_name":"worker-1","desired_state":"shutdown","current_state":"rejected","error":"\u001b[31mpull failed\nextra","environment":"PRIVATE"}]}`)
		case "/lab/swarm/api/v1/services?stack=backend":
			fmt.Fprint(w, `{"services":[{"docker_id":"old","full_name":"backend_api","sync_status":"OutOfSync"},{"docker_id":"svc1","managed":true,"sync_status":"Synced"}]}`)
		case "/lab/swarm/api/v1/stacks/backend/services/api/deployments?limit=1":
			fmt.Fprint(w, `{"deployments":[{"id":"dep","status":"succeeded","commit":"abc123","created_at":"2026-01-02T03:04:05Z"}]}`)
		case "/lab/swarm/api/v1/swarm/services/svc5/tasks":
			fmt.Fprint(w, `{"tasks":[]}`)
		default:
			t.Errorf("unexpected request %s", r.URL)
		}
	})
	out, _ := invoke(t, a, 0, "service", "list", "--stack", "backend", "--node", "node1", "--under-replicated")
	assert.Contains(t, out, "backend_api")
	assert.Contains(t, out, "backend_agent")
	assert.NotContains(t, out, "backend_worker")
	assert.NotContains(t, out, "backend_job")
	assert.NotContains(t, out, "standalone")
	out, _ = invoke(t, a, 0, "service", "ls", "--output", "json")
	var data struct{ Services []struct{ ID string } }
	require.NoError(t, json.Unmarshal([]byte(out), &data))
	assert.Len(t, data.Services, 5)
	out, _ = invoke(t, a, 0, "service", "ps", "backend_api", "--no-trunc")
	assert.Contains(t, out, "abcdefghijklmnop")
	assert.Contains(t, out, "worker-1")
	assert.Contains(t, out, "pull failed extra")
	out, _ = invoke(t, a, 0, "service", "show", "backend_api", "--context", "lab")
	for _, part := range []string{"2/3", "api:2", "Synced", "succeeded", "abc123", "rejected"} {
		assert.Contains(t, out, part)
	}
	assert.NotContains(t, out, "OutOfSync")
	assert.NotContains(t, out, "abcdefghijklmnop")
	out, _ = invoke(t, a, 0, "service", "show", "svc5", "-o", "json")
	assert.Contains(t, out, `"gitops":null`)
	assert.Contains(t, out, `"last_deployment":null`)
	assert.Contains(t, out, `"tasks":[]`)
}

func TestViewArguments(t *testing.T) {
	a := viewApp(t, func(w http.ResponseWriter, r *http.Request) { t.Errorf("unexpected request %s", r.URL) })
	for _, args := range []string{"deployment show", "deployment show --latest id", "deployment show id --stack prod", "deployment ls --limit 0", "deployment list --limit 101", "service show", "service ps ..", "service ps a/b", "service ls --output csv", "service ls extra", "service show a b"} {
		t.Run(args, func(t *testing.T) {
			out, _ := invoke(t, a, 1, strings.Fields(args)...)
			assert.Empty(t, out)
		})
	}
}

func TestViewErrors(t *testing.T) {
	for _, tt := range []struct {
		status     int
		body, hint string
	}{
		{401, "PRIVATE", "swd login --context lab"},
		{403, "PRIVATE", "denied"},
		{503, "PRIVATE", "HTTP 503"},
		{200, `{"deployments":[]}`, "no matching deployments"},
		{200, `{"deployments":null}`, "invalid deployments"},
		{200, `{"deployments":[{"id":".."}]}`, "invalid deployment"},
		{200, `{"deployments":[]}PRIVATE`, "invalid deployments"},
	} {
		t.Run(tt.hint, func(t *testing.T) {
			a := viewApp(t, func(w http.ResponseWriter, r *http.Request) {
				assert.Equal(t, "/lab/swarm/api/v1/deployments?limit=1", r.URL.RequestURI())
				w.WriteHeader(tt.status)
				fmt.Fprint(w, tt.body)
			})
			out, diag := invoke(t, a, 1, "deployment", "show", "--latest", "-o", "json", "--watch")
			assert.Empty(t, out)
			assert.Contains(t, diag, tt.hint)
		})
	}
}

func TestWatchCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	a := viewApp(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		cancel()
		<-r.Context().Done()
	})
	var out, diag bytes.Buffer
	a.out, a.diagnostics = &out, &diag
	require.Equal(t, 130, a.Run(ctx, []string{"service", "ls", "-w"}))
	assert.Empty(t, out.String())
	assert.Contains(t, diag.String(), "canceled")
}

func TestWatchRefreshesLatest(t *testing.T) {
	var reads atomic.Int32
	a := viewApp(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.RequestURI() {
		case "/lab/swarm/api/v1/deployments?limit=1&stack=backend":
			id := fmt.Sprintf("dep-%d", reads.Add(1))
			fmt.Fprint(w, `{"deployments":[{`+strings.ReplaceAll(deploymentFields, deploymentID, id)+`}]}`)
		case "/lab/swarm/api/v1/deployments/dep-1":
			fmt.Fprint(w, `{`+strings.ReplaceAll(deploymentFields, deploymentID, "dep-1")+`,"changes":[],"attempts":[]}`)
		case "/lab/swarm/api/v1/deployments/dep-2":
			http.Error(w, "PRIVATE", http.StatusServiceUnavailable)
		default:
			t.Errorf("unexpected request %s", r.URL)
			w.WriteHeader(http.StatusNotFound)
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	var out, diag bytes.Buffer
	a.out, a.diagnostics, a.tty = &out, &diag, true
	require.Equal(t, 1, a.Run(ctx, []string{"deployment", "show", "--latest", "--stack", "backend", "-o", "json", "-w"}))
	assert.Equal(t, int32(2), reads.Load())
	assert.True(t, json.Valid(out.Bytes()))
	assert.Contains(t, out.String(), `"id":"dep-1"`)
	assert.Equal(t, 1, strings.Count(out.String(), "\n"))
	assert.Contains(t, diag.String(), "HTTP 503")
	assert.NotContains(t, diag.String(), "PRIVATE")
}

func TestServiceShowCatalogIdentity(t *testing.T) {
	const fallback = `{"docker_id":"","full_name":"","stack":"backend","name":"api","managed":true,"sync_status":"OutOfSync","sync_error":"spec mismatch"}`
	for _, tt := range []struct {
		name, entries, want string
	}{
		{"unavailable inspection", fallback, "OutOfSync"},
		{"prefer exact ID", fallback + `,{"docker_id":"svc1","sync_status":"Synced"}`, "Synced"},
		{"prefer full name", `{"docker_id":"","full_name":"backend_api","sync_status":"Synced"},` + fallback, "Synced"},
		{"different service", `{"docker_id":"","full_name":"","stack":"backend","name":"worker","sync_status":"Synced"}`, ""},
		{"different stack", `{"docker_id":"","full_name":"","stack":"other","name":"api","sync_status":"Synced"}`, ""},
		{"different ID", `{"docker_id":"old","full_name":"backend_api","stack":"backend","name":"api","sync_status":"Synced"}`, ""},
		{"different full name", `{"docker_id":"","full_name":"backend_old","stack":"backend","name":"api","sync_status":"Synced"}`, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			a := viewApp(t, func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.RequestURI() {
				case "/lab/swarm/api/v1/swarm/services":
					fmt.Fprint(w, liveServices)
				case "/lab/swarm/api/v1/swarm/services/svc1/tasks":
					fmt.Fprint(w, `{"tasks":[]}`)
				case "/lab/swarm/api/v1/services?stack=backend":
					fmt.Fprint(w, `{"services":[`+tt.entries+`]}`)
				case "/lab/swarm/api/v1/stacks/backend/services/api/deployments?limit=1":
					fmt.Fprint(w, `{"deployments":[]}`)
				default:
					t.Errorf("unexpected request %s", r.URL)
				}
			})
			out, _ := invoke(t, a, 0, "service", "show", "backend_api", "-o", "json")
			var detail struct {
				GitOps *struct {
					Sync    string `json:"sync_status"`
					Managed bool
					Error   string `json:"sync_error"`
				}
			}
			require.NoError(t, json.Unmarshal([]byte(out), &detail))
			if tt.want == "" {
				assert.Nil(t, detail.GitOps)
				return
			}
			require.NotNil(t, detail.GitOps)
			assert.Equal(t, tt.want, detail.GitOps.Sync)
			if tt.entries == fallback {
				assert.True(t, detail.GitOps.Managed)
				assert.Equal(t, "spec mismatch", detail.GitOps.Error)
				out, _ = invoke(t, a, 0, "service", "show", "backend_api")
				assert.Contains(t, out, "OutOfSync")
				assert.Contains(t, out, "spec mismatch")
			}
		})
	}
}

func TestServiceRejectsInvalidReplicaCountsBeforeFiltering(t *testing.T) {
	for _, counts := range []string{
		`null`, `{}`, `{"running":2}`, `{"desired":3}`,
		`{"running":null,"desired":3}`, `{"running":2,"desired":null}`,
		`{"running":-1,"desired":3}`, `{"running":2,"desired":-1}`,
	} {
		t.Run(counts, func(t *testing.T) {
			a := viewApp(t, func(w http.ResponseWriter, r *http.Request) {
				fmt.Fprint(w, strings.Replace(liveServices, `{"running":2,"desired":3}`, counts, 1))
			})
			out, diag := invoke(t, a, 1, "service", "ls", "--under-replicated", "-o", "json")
			assert.Empty(t, out)
			assert.Contains(t, diag, "invalid Swarm service")
		})
	}
}

func TestDeploymentChangeEmptyValues(t *testing.T) {
	a := viewApp(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{`+deploymentFields+`,"diff_available":true,"attempts":[],"changes":[
			{"operation":"changed","before":"debug","after":""},
			{"operation":"added","after":""},
			{"operation":"removed","before":""},
			{"operation":"changed","redacted":true,"before":"PRIVATE","after":""}
		]}`)
	})
	out, _ := invoke(t, a, 0, "deployment", "show", deploymentID, "-o", "json")
	var detail struct{ Changes []map[string]any }
	require.NoError(t, json.Unmarshal([]byte(out), &detail))
	require.Len(t, detail.Changes, 4)
	assert.Equal(t, "", detail.Changes[0]["after"])
	assert.NotContains(t, detail.Changes[1], "before")
	assert.Equal(t, "", detail.Changes[1]["after"])
	assert.Equal(t, "", detail.Changes[2]["before"])
	assert.NotContains(t, detail.Changes[2], "after")
	assert.NotContains(t, detail.Changes[3], "before")
	assert.NotContains(t, detail.Changes[3], "after")
	out, _ = invoke(t, a, 0, "deployment", "show", deploymentID)
	assert.Contains(t, out, `debug → ""`)
	assert.Contains(t, out, `- → ""`)
	assert.Contains(t, out, `"" → -`)
	assert.Contains(t, out, `[redacted]`)
}
