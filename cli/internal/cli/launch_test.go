package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/OrchestrAIio/orchestrai/cli/internal/creds"
)

func TestCmdLaunchCreateListAndExport(t *testing.T) {
	var createdType string
	var createdTitle string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/projects/proj_123/launch-studio/campaigns":
			var body map[string]string
			_ = json.NewDecoder(r.Body).Decode(&body)
			createdType = body["startup_type"]
			createdTitle = body["title"]
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"campaign": map[string]any{
					"id":           "lcmp_hw1",
					"project_id":   "proj_123",
					"title":        createdTitle,
					"startup_type": createdType,
					"status":       "draft",
					"asset_count":  0,
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/proj_123/launch-studio/campaigns":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"campaigns": []map[string]any{
					{
						"id":           "lcmp_hw1",
						"project_id":   "proj_123",
						"title":        "VoltSense Rev 2",
						"startup_type": "hardware",
						"status":       "capturing",
						"asset_count":  2,
					},
				},
			})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/projects/proj_123/launch-studio/campaigns/lcmp_hw1/remotion-cut":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"cut": map[string]any{"id": "voltsense-rev-2"},
				"remotion_array": []map[string]any{
					{"id": "voltsense-rev-2", "startupType": "hardware", "formats": []string{"vertical", "square", "landscape"}},
				},
				"render_hint": "npm run render",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	t.Setenv(creds.EnvAPIKey, "ork_test_key_1234567890")
	t.Setenv(creds.EnvAPIURL, srv.URL)
	t.Setenv(EnvProjectID, "proj_123")
	t.Setenv(EnvAppURL, "https://app.orchestrai.io")

	var stdout, stderr bytes.Buffer
	app := &App{
		Prog:   "orchestrai",
		Stdin:  strings.NewReader(""),
		Stdout: &stdout,
		Stderr: &stderr,
		Dir:    t.TempDir(),
		Store:  &creds.Store{Dir: t.TempDir()},
		HTTP:   srv.Client(),
	}

	// 1. Create hardware campaign
	code := app.Run(context.Background(), []string{"launch", "create", "--type", "hardware", "--title", "VoltSense Rev 2"})
	if code != ExitOK {
		t.Fatalf("launch create exit %d, stderr=%s", code, stderr.String())
	}
	if createdType != "hardware" || createdTitle != "VoltSense Rev 2" {
		t.Fatalf("unexpected create payload: type=%q title=%q", createdType, createdTitle)
	}
	if !strings.Contains(stdout.String(), "lcmp_hw1") {
		t.Fatalf("expected campaign id in stdout, got %q", stdout.String())
	}

	// 2. List campaigns
	stdout.Reset()
	code = app.Run(context.Background(), []string{"launch", "list"})
	if code != ExitOK {
		t.Fatalf("launch list exit %d, stderr=%s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "VoltSense Rev 2") || !strings.Contains(stdout.String(), "2 assets") {
		t.Fatalf("unexpected launch list output: %q", stdout.String())
	}

	// 3. Export Remotion cuts.json to a file
	stdout.Reset()
	outFile := filepath.Join(t.TempDir(), "cuts.json")
	code = app.Run(context.Background(), []string{"launch", "export", "--out", outFile, "lcmp_hw1"})
	if code != ExitOK {
		t.Fatalf("launch export exit %d, stderr=%s", code, stderr.String())
	}
	raw, err := os.ReadFile(outFile)
	if err != nil {
		t.Fatalf("read exported cuts.json: %v", err)
	}
	if !strings.Contains(string(raw), `"voltsense-rev-2"`) || !strings.Contains(string(raw), `"landscape"`) {
		t.Fatalf("unexpected exported cuts.json: %s", string(raw))
	}
}
