package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/OrchestrAIio/orchestrai/cli/internal/creds"
)

func TestRunnerOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX client fixtures")
	}
	dir := t.TempDir()
	app := newTestApp(t, newFakeBackend(t), setupRepo(t))
	t.Setenv("PATH", dir)
	t.Setenv("PRIVATE_SENTINEL", "hidden")
	t.Setenv(creds.EnvAPIKey, testKey)
	for name, script := range map[string]string{
		"codex": `if test "$1" = debug;then echo '{"models":[{"slug":"astra","visibility":"list","supported_reasoning_levels":[{"effort":"medium"}]}]}';exit;fi
 case "$*" in *"read-only"*"shell_tool"*) ;; *) exit 2;; esac
 echo "quota exceeded" >&2;exit 1`,
		"agy": `if test "$1" = models;then printf 'neon-high\tHigh\n';exit;fi
 test ! -f checkout
 IFS= read -r input
 case "$input" in *"plan it"*) ;; *) exit 3;; esac
 echo '{"event":"result","result":{"status":"SUCCESS","response":"ready"}}'`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nset -e\ntest -z \"$PRIVATE_SENTINEL\"\n"+script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(app.Dir, "checkout"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	results := make(chan map[string]string, 2)
	secrets := make(chan string, 4)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+testKey || len(r.Header.Get("X-OrchestrAI-Runner")) != 64 {
			http.Error(w, "auth", 401)
			return
		}
		secrets <- r.Header.Get("X-OrchestrAI-Runner")
		switch r.URL.Path {
		case "/api/v1/projects/p1/workflows/runner/poll":
			var body struct{ Models map[string][]localChoice }
			if json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Models) != 2 {
				http.Error(w, "catalog", 400)
				return
			}
			fmt.Fprint(w, `{"job":{"id":"one","lease":"token","prompt":"plan it","config":{"mode":"codex","fallback":"switch","choices":[{"provider":"codex","model":"astra","effort":"medium"},{"provider":"agy","model":"neon-high","effort":"high"}]}}}`)
		case "/api/v1/projects/p1/workflows/runner/finish":
			var result map[string]string
			if err := json.NewDecoder(r.Body).Decode(&result); err != nil {
				t.Error(err)
			}
			results <- result
			fmt.Fprint(w, "{}")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	t.Setenv(creds.EnvAPIURL, srv.URL)
	var first string
	for range 2 {
		if app.run(t, "runner", "start", "--once", "--project", "p1") != 0 {
			t.Fatal(app.errOut)
		}
		select {
		case r := <-results:
			if r["answer"] != "ready" || r["provider"] != "agy" || r["lease"] != "token" || r["status"] != "completed" {
				t.Fatal(r)
			}
		default:
			t.Fatal("missing result")
		}
		for range 2 {
			secret := <-secrets
			if first != "" && first != secret || strings.Contains(app.errOut.String(), secret) {
				t.Fatal("unstable or leaked pairing")
			}
			first = secret
		}
	}
}

func TestOrganizationRunnerUsesClaude(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	app := newTestApp(t, newFakeBackend(t), setupRepo(t))
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("ANTHROPIC_API_KEY", "never-send")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "never-send")
	t.Setenv(creds.EnvAPIKey, testKey)
	script := `#!/bin/sh
set -e
test -z "$ANTHROPIC_API_KEY$ANTHROPIC_AUTH_TOKEN$ORCHESTRAI_API_KEY"
if test "$1" = auth; then
 echo '{"loggedIn":true,"authMethod":"claude.ai","apiProvider":"firstParty","subscriptionType":"max"}'
 exit
fi
case "$*" in *"--safe-mode --tools  --strict-mcp-config --no-session-persistence"*"--model sonnet --effort high"*) ;; *) exit 3;; esac
input=$(/bin/cat)
test "$input" = "review it"
echo '{"is_error":false,"result":"reviewed"}'
`
	if err := os.WriteFile(filepath.Join(dir, "claude"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	if app.run(t, "ask", "--local", "claude", "--effort", "high", "review it") != 0 || strings.TrimSpace(app.out.String()) != "reviewed" {
		t.Fatal(app.errOut)
	}
	if app.run(t, "ask", "--local", "claude", "--effort", "invalid", "review it") != ExitUsage {
		t.Fatal("invalid effort accepted")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	app.Sleep = func(ctx context.Context, d time.Duration) error { <-ctx.Done(); return ctx.Err() }
	finished := make(chan bool, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/projects":
			if r.Header.Get("X-Organization-Id") != "org1" {
				t.Error("missing scope")
			}
			fmt.Fprint(w, `{"projects":[{"id":"p1","organization_id":"org1"},{"id":"other","organization_id":"org2"}]}`)
		case "/api/v1/projects/p1/workflows/runner/poll":
			var req struct {
				Organization string `json:"organization_id"`
				Models       map[string][]localChoice
			}
			if json.NewDecoder(r.Body).Decode(&req) != nil || req.Organization != "org1" || len(req.Models["claude"]) != 3 {
				t.Error("missing inventory or org")
			}
			fmt.Fprint(w, `{"job":{"id":"id","lease":"lease","prompt":"review it","config":{"mode":"claude","choices":[{"provider":"claude","model":"sonnet","effort":"high"}]}}}`)
		case "/api/v1/projects/p1/workflows/runner/finish":
			var result map[string]string
			_ = json.NewDecoder(r.Body).Decode(&result)
			finished <- result["provider"] == "claude" && result["answer"] == "reviewed"
			fmt.Fprint(w, "{}")
			cancel()
		default:
			t.Error("outside org", r.URL.Path)
		}
	}))
	defer srv.Close()
	t.Setenv(creds.EnvAPIURL, srv.URL)
	_ = app.cmdRunner(ctx, []string{"start", "--organization", "org1"})
	select {
	case ok := <-finished:
		if !ok {
			t.Fatal("Claude task failed")
		}
	default:
		t.Fatal("no result")
	}
}
