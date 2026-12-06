package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/OrchestrAIio/orchestrai/cli/internal/creds"
)

func TestCmdPulseAndSteer(t *testing.T) {
	var receivedSteer struct {
		TaskID  string
		Message string
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/proj-1/founder-pulse":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"project_id":             "proj-1",
				"project_name":           "Acme SaaS",
				"generated_at":           "2026-12-06T18:00:00Z",
				"pending_approvals":      2,
				"open_findings":          3,
				"high_critical_findings": 1,
				"open_savings_usd":       140,
				"saved_this_month_usd":   50,
				"active_goals":           2,
				"open_tasks":             4,
				"runs_24h":               6,
				"failed_runs_24h":        1,
				"slo_health":             "ok",
				"actions": []map[string]any{
					{
						"id":       "pending_approvals",
						"priority": "high",
						"label":    "Review 2 pending approvals",
						"detail":   "2 changes are waiting for your sign-off.",
						"cta":      "Review approvals",
						"href":     "/projects/proj-1/approvals",
					},
					{
						"id":       "cloud_savings",
						"priority": "medium",
						"label":    "Capture $140/mo in cloud savings",
						"detail":   "Cost findings have verified right-sizing recommendations.",
						"cta":      "Plan savings",
						"prompt":   "Summarize top cloud cost savings and prepare a safe plan.",
					},
				},
			})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/projects/proj-1/coding/tasks/task-99/steer":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			receivedSteer.TaskID = "task-99"
			receivedSteer.Message = body["message"]
			_ = json.NewEncoder(w).Encode(map[string]any{
				"queued":  true,
				"task_id": "task-99",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Setenv(creds.EnvAPIKey, "ork_test_key_1234567890")
	t.Setenv(creds.EnvAPIURL, srv.URL)
	t.Setenv(EnvProjectID, "proj-1")
	t.Setenv(EnvAppURL, "https://app.orchestrai.io")

	var out, errBuf bytes.Buffer
	app := &App{
		Prog:   "orchestrai",
		Stdin:  strings.NewReader(""),
		Stdout: &out,
		Stderr: &errBuf,
		Dir:    t.TempDir(),
		Store:  &creds.Store{Dir: t.TempDir()},
		HTTP:   srv.Client(),
	}

	if code := app.Run(context.Background(), []string{"pulse"}); code != ExitOK {
		t.Fatalf("pulse exited %d: %s", code, errBuf.String())
	}
	text := out.String()
	for _, want := range []string{
		"Founder Daily Pulse — Acme SaaS [SLO: OK]",
		"Pending approvals: 2",
		"Review 2 pending approvals",
		"https://app.orchestrai.io/projects/proj-1/approvals",
		"orchestrai ask",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("expected %q in pulse output:\n%s", want, text)
		}
	}

	out.Reset()
	if code := app.Run(context.Background(), []string{"steer", "task-99", "Use", "Tailwind", "v4", "tokens"}); code != ExitOK {
		t.Fatalf("steer exited %d: %s", code, errBuf.String())
	}
	if receivedSteer.TaskID != "task-99" || receivedSteer.Message != "Use Tailwind v4 tokens" {
		t.Fatalf("unexpected steer payload: %+v", receivedSteer)
	}
	if !strings.Contains(out.String(), "Queued steering guidance for coding task task-99") {
		t.Fatalf("unexpected steer stdout: %s", out.String())
	}
}
