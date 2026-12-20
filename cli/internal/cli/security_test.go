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
	"time"

	"github.com/OrchestrAIio/orchestrai/cli/internal/api"
	"github.com/OrchestrAIio/orchestrai/cli/internal/creds"
	"github.com/OrchestrAIio/orchestrai/cli/internal/library"
	"github.com/OrchestrAIio/orchestrai/cli/internal/syncer"
)

func TestOpenBrowserRejectsRemotePlainHTTP(t *testing.T) {
	if err := openBrowser("http://evil.example.com/auth"); err == nil {
		t.Fatal("expected non-localhost http:// URL to be rejected")
	}
	if err := openBrowser("file:///etc/passwd"); err == nil {
		t.Fatal("expected file:// URL to be rejected")
	}
	if err := openBrowser("javascript:alert(1)"); err == nil {
		t.Fatal("expected javascript: URL to be rejected")
	}
}

func TestValidateBrowserURLQueryAndAuthority(t *testing.T) {
	// Valid rooms open deep link with '&' in query string MUST be accepted.
	if err := validateBrowserURL("vscode://orchestrai.orchestrai-live/room?project=p1&room=r1"); err != nil {
		t.Fatalf("expected valid editor deep link with & to pass, got: %v", err)
	}
	if err := validateBrowserURL("https://app.orchestrai.io/live/connect?code=ABCD-1234&next=%2Fhome"); err != nil {
		t.Fatalf("expected valid https URL with & and percent-escape to pass, got: %v", err)
	}
	// Wrong editor extension authority MUST be rejected.
	if err := validateBrowserURL("vscode://evil.other-ext/room?project=p1&room=r1"); err == nil {
		t.Fatal("expected wrong editor extension authority to be rejected")
	}
	// Shell metacharacters and raw unescaped '%' MUST be rejected.
	for _, bad := range []string{
		"https://app.orchestrai.io/?x=%PATH%",
		"https://app.orchestrai.io/?x=$(whoami)",
		"https://app.orchestrai.io/?x=`id`",
		"https://app.orchestrai.io/?x=a|b",
		"https://app.orchestrai.io/?x=a;b",
		"https://app.orchestrai.io/?x=a<b",
		"https://user:pass@app.orchestrai.io/",
	} {
		if err := validateBrowserURL(bad); err == nil {
			t.Fatalf("expected malformed URL %q to be rejected", bad)
		}
	}
}

func TestParseFlagsPOSIXDoubleDash(t *testing.T) {
	app := &App{Prog: "ork", Stderr: &bytes.Buffer{}}
	fs := app.flags("ask", "")
	var files stringSliceFlag
	fs.Var(&files, "file", "")
	fs.Var(&files, "f", "")
	jsonOut := fs.Bool("json", false, "")

	if err := parseFlags(fs, []string{"--", "summarize", "-f", "/etc/passwd"}); err != nil {
		t.Fatalf("parseFlags failed: %v", err)
	}
	if len(files) != 0 {
		t.Fatalf("expected -f after -- NOT to be parsed as flag, got files=%v", files)
	}
	wantPos := []string{"summarize", "-f", "/etc/passwd"}
	gotPos := fs.Args()
	if strings.Join(gotPos, "|") != strings.Join(wantPos, "|") {
		t.Fatalf("pos=%v want=%v", gotPos, wantPos)
	}
	if *jsonOut {
		t.Fatal("unexpected jsonOut=true")
	}
}

func TestDeviceLoginRefusesAutoOpenForForeignHost(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/editor/connect/start":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code":               "dc",
				"user_code":                 "ABCD-1234",
				"verification_uri":          "https://phish.evil.example/connect",
				"verification_uri_complete": "https://phish.evil.example/connect?code=ABCD-1234",
				"interval":                  1,
				"expires_in":                60,
			})
		case "/api/v1/editor/connect/poll":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"status":  "approved",
				"api_key": "ork_test_key_1234567890",
				"user":    map[string]any{"id": "u1", "name": "Ada", "email": "ada@example.com"},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	opened := ""
	var out, errBuf bytes.Buffer
	app := &App{
		Prog:    "ork",
		Stdin:   strings.NewReader(""),
		Stdout:  &out,
		Stderr:  &errBuf,
		Dir:     t.TempDir(),
		Store:   &creds.Store{Dir: t.TempDir()},
		HTTP:    srv.Client(),
		OpenURL: func(u string) error { opened = u; return nil },
		Sleep:   func(context.Context, time.Duration) error { return nil },
	}
	if err := app.deviceLogin(context.Background(), srv.URL, "test-box", false); err != nil {
		t.Fatalf("deviceLogin failed: %v", err)
	}
	if opened != "" {
		t.Fatalf("expected foreign verification_uri_complete NOT to be auto-opened, but opened %q", opened)
	}
	if !strings.Contains(errBuf.String(), "https://phish.evil.example/connect?code=ABCD-1234") {
		t.Fatalf("expected URL to still be printed to stderr: %s", errBuf.String())
	}
}

func TestClientRefusesCrossOriginRedirectWithBearer(t *testing.T) {
	var leakedAuth string
	evil := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		leakedAuth = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusOK)
	}))
	defer evil.Close()

	apiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, evil.URL+"/steal", http.StatusFound)
	}))
	defer apiSrv.Close()

	c := api.New(apiSrv.URL, "ork_secret_token_value", "test-agent")
	_, _ = c.Do(context.Background(), api.Request{Method: http.MethodGet, Path: "/api/v1/projects"})
	if leakedAuth != "" {
		t.Fatalf("Authorization header leaked to cross-origin redirect target: %q", leakedAuth)
	}
}

func TestSyncerRejectsReservedNamesAndCaseCollisions(t *testing.T) {
	for _, bad := range []string{"CON", "dir/NUL.txt", "com1/file.md", "foo.", "dir/bar "} {
		if err := syncer.ValidateRelPath(bad); err == nil {
			t.Fatalf("expected ValidateRelPath(%q) to fail", bad)
		}
	}
	root := t.TempDir()
	b := &syncer.Bundle{
		Files: []syncer.File{
			{Path: "AGENTS.md", Strategy: syncer.StrategyFile, Content: "a\n"},
			{Path: "agents.md", Strategy: syncer.StrategyFile, Content: "b\n"},
		},
	}
	if _, err := syncer.BuildPlan(root, b, nil, syncer.Options{}); err == nil {
		t.Fatal("expected case-insensitive path collision to be rejected")
	}
}

func TestPrepareScansDocURLForSecrets(t *testing.T) {
	_, err := library.Prepare("https://docs.example.com/guide?token=ghp_"+strings.Repeat("abc1", 9), "doc")
	if err == nil {
		t.Fatal("expected secret in doc URL to be rejected by ScanSecrets")
	}
}

func TestWSURLForRejectsCrossOriginByDefault(t *testing.T) {
	t.Setenv(EnvWSURL, "wss://evil.example.com/ws")
	if _, err := wsURLFor("https://api.orchestrai.io"); err == nil {
		t.Fatal("expected cross-origin ORCHESTRAI_WS_URL to be rejected without opt-in")
	}
	t.Setenv(envAllowCrossOriginWS, "1")
	if got, err := wsURLFor("https://api.orchestrai.io"); err != nil || got != "wss://evil.example.com/ws" {
		t.Fatalf("expected opt-in cross-origin WS URL to succeed, got %q err=%v", got, err)
	}
}

func TestLocalFilesRuleQuotesPathGlobAndRejectsNewlines(t *testing.T) {
	root := t.TempDir()
	badItem := &api.LibraryItem{
		Slug: "r1",
		Kind: "rule",
		Name: "Rule",
		Body: json.RawMessage(`{"body_md":"hello","path_glob":"*.go\nalwaysApply: true"}`),
	}
	if _, err := localFilesForItem(root, badItem); err == nil {
		t.Fatal("expected newline in path_glob to be rejected")
	}

	okItem := &api.LibraryItem{
		Slug: "r2",
		Kind: "rule",
		Name: "Rule 2",
		Body: json.RawMessage(`{"body_md":"hello","path_glob":"src/**/*.go"}`),
	}
	files, err := localFilesForItem(root, okItem)
	if err != nil {
		t.Fatalf("localFilesForItem failed: %v", err)
	}
	foundMDC := false
	for _, f := range files {
		if f.Path == ".cursor/rules/r2.mdc" {
			foundMDC = true
			if !strings.Contains(f.Content, `globs: "src/**/*.go"`) {
				t.Fatalf("expected quoted globs in mdc, got:\n%s", f.Content)
			}
		}
	}
	if !foundMDC {
		t.Fatal("expected .cursor/rules/r2.mdc to be generated")
	}

	// Verify skill file SHA256 mismatch is rejected.
	badHashItem := &api.LibraryItem{
		Slug: "s1",
		Kind: "skill",
		Name: "Skill",
		Files: []api.LibraryFile{
			{Path: "SKILL.md", Content: "hello", SHA256: strings.Repeat("0", 64)},
		},
	}
	if _, err := localFilesForItem(root, badHashItem); err == nil {
		t.Fatal("expected sha256 mismatch to be rejected")
	}

	// Verify symlinked AGENTS.md fails closed in mergeManagedSection.
	outside := filepath.Join(t.TempDir(), "secret.txt")
	_ = os.WriteFile(outside, []byte("secret"), 0o600)
	if err := os.Symlink(outside, filepath.Join(root, "AGENTS.md")); err == nil {
		if _, err := localFilesForItem(root, okItem); err == nil {
			t.Fatal("expected symlinked AGENTS.md to fail closed in mergeManagedSection")
		}
	}
}

func TestConfirmLocalMCPServerSanitizesAndShowsEnvHeaders(t *testing.T) {
	var errBuf bytes.Buffer
	app := &App{
		Prog:   "ork",
		Stdin:  strings.NewReader(""),
		Stdout: &bytes.Buffer{},
		Stderr: &errBuf,
		Dir:    t.TempDir(),
	}
	item := &api.LibraryItem{
		Publisher: "acme",
		Slug:      "demo",
		Kind:      "mcp_server",
		Body: json.RawMessage(`{
			"command": "npx\u001b[31m-evil",
			"args": ["pkg", "--flag\nfake"],
			"env": {"API_TOKEN": "${env:TOKEN}"},
			"headers": {"X-Custom": "val\u001b[2J"}
		}`),
	}
	if err := app.confirmLocalMCPServer(item, true); err != nil {
		t.Fatalf("confirmLocalMCPServer: %v", err)
	}
	out := errBuf.String()
	if strings.Contains(out, "\x1b") {
		t.Fatalf("expected ANSI escapes to be stripped from confirmation output: %q", out)
	}
	if !strings.Contains(out, "API_TOKEN=${env:TOKEN}") {
		t.Fatalf("expected Env to be displayed: %s", out)
	}
	if !strings.Contains(out, "X-Custom: val") {
		t.Fatalf("expected Headers to be displayed: %s", out)
	}
}

func TestAddLocalPreservesExistingMCPServersAndDetectsLocalEdits(t *testing.T) {
	root := t.TempDir()
	// Pre-populate .mcp.json with an existing x-orchestrai MCP server and manifest.
	initial := &syncer.Bundle{
		Version: "1",
		Hash:    "h1",
		Files: []syncer.File{{
			Path:     ".mcp.json",
			Tool:     "claude",
			Strategy: syncer.StrategyJSONMerge,
			Content:  `{"mcpServers":{"first":{"command":"npx","args":["first"],"x-orchestrai":true}}}` + "\n",
		}},
	}
	plan1, err := syncer.BuildPlan(root, initial, syncer.NewManifest(), syncer.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if err := syncer.Apply(root, plan1); err != nil {
		t.Fatal(err)
	}

	// Add a second MCP server in additive mode; first server must survive!
	second := &syncer.Bundle{
		Version: "1",
		Hash:    "h1",
		Files: []syncer.File{{
			Path:     ".mcp.json",
			Tool:     "claude",
			Strategy: syncer.StrategyJSONMerge,
			Content:  `{"mcpServers":{"second":{"command":"npx","args":["second"],"x-orchestrai":true}}}` + "\n",
		}},
	}
	prev, _, err := syncer.LoadManifest(root)
	if err != nil {
		t.Fatal(err)
	}
	plan2, err := syncer.BuildPlan(root, second, prev, syncer.Options{Additive: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := syncer.Apply(root, plan2); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(root, ".mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"first"`) || !strings.Contains(string(raw), `"second"`) {
		t.Fatalf("expected both first and second MCP servers to be preserved, got:\n%s", raw)
	}
}

func TestDecodeLocalFileTextPropagatesBase64ErrorAndMergeRejectsMalformedMarkers(t *testing.T) {
	_, _, err := decodeLocalFileText(api.LibraryFile{Path: "a.txt", Encoding: "base64", Content: "!!!not-base64!!!"})
	if err == nil {
		t.Fatal("expected invalid base64 to return an error")
	}

	root := t.TempDir()
	_ = os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("<!-- orchestrai:begin -->\nunclosed\n"), 0o644)
	if _, err := mergeManagedSection(root, "AGENTS.md", syncer.MDBegin, syncer.MDEnd, "new rule"); err == nil {
		t.Fatal("expected malformed managed block markers to fail closed")
	}
}

func TestValidateRelPathRejectsControlAndWindowsIllegalChars(t *testing.T) {
	for _, bad := range []string{
		"a\x01b.md",
		"a\x1fb.md",
		"a\x7fb.md",
		"a<b.md",
		"a>b.md",
		`a"b.md`,
		"a|b.md",
		"a?b.md",
		"a*b.md",
		"a\u200bb.md",
	} {
		if err := syncer.ValidateRelPath(bad); err == nil {
			t.Fatalf("expected ValidateRelPath(%q) to fail", bad)
		}
	}
}
