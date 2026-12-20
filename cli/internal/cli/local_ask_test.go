package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestHostedSelection(t *testing.T) {
	fb := newFakeBackend(t)
	app := newTestApp(t, fb, setupRepo(t))
	app.login(t)
	app.run(t, "init", "--project", "p1")
	if app.run(t, "ask", "--list-models") != 0 || !strings.Contains(app.out.String(), "medium,high") || strings.Contains(app.out.String(), "blocked") {
		t.Fatalf("list %s %s", app.out, app.errOut)
	}
	for _, args := range [][]string{{"--effort", "high"}, {"--model", "blocked"}, {"--model", "gpt-6.3-astra", "--effort", "none"}} {
		if app.run(t, append([]string{"ask", "hello"}, args...)...) != ExitUsage {
			t.Fatal(args)
		}
	}
	if len(fb.messages) > 0 {
		t.Fatal("invalid choice persisted a message")
	}
	if app.run(t, "ask", "hello", "--model", "gpt-6.3-astra", "--effort", "high") != 0 {
		t.Fatal(app.errOut)
	}
	fb.mu.Lock()
	defer fb.mu.Unlock()
	if fb.chatRequest["model_id"] != "gpt-6.3-astra" || fb.chatRequest["effort"] != "high" {
		t.Fatal(fb.chatRequest)
	}
}

func TestLocalAskWithoutHostedSession(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses POSIX CLI fixtures")
	}
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	t.Setenv("OPENAI_API_KEY", "ignored")
	t.Setenv("GEMINI_API_KEY", "ignored")
	app := newTestApp(t, newFakeBackend(t), setupRepo(t))
	write := func(name, script string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\nset -eu\n"+script), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write("codex", `
 if test "$1" = debug; then echo '{"models":[{"slug":"gpt-6.3-astra","visibility":"list","supported_reasoning_levels":[{"effort":"medium"}]}]}';exit;fi
 test -z "${OPENAI_API_KEY:-}${ORCHESTRAI_API_KEY:-}"
 case "$*" in *"read-only"*"gpt-6.3-astra"*'model_reasoning_effort="medium"'*) ;; *) exit 2;; esac
 case "$*" in *secret*) exit 3;; esac
 input=$(while IFS= read -r line || test -n "$line"; do printf '%s' "$line"; done)
 test "$input" = 'secret $(bad)'
 echo answer`)
	write("agy", `
 test -z "${GEMINI_API_KEY:-}"
 if test "$1" = models; then echo 'gemini-4-neon-high	Gemini Neon (High)'; exit; fi
 test "$2" = gemini-4-neon-high
 IFS= read -r input
 case "$input" in *'"event":"user"'*'"content":"secret $(bad)"'*) ;; *) exit 3;; esac
 echo '{"event":"init"}'
 echo '{"event":"result","result":{"status":"SUCCESS","response":"answer"}}'`)
	for _, provider := range []string{"codex", "agy"} {
		args := []string{"ask", "--local", provider, "--json", "secret $(bad)"}
		if provider == "agy" {
			args = append(args, "--effort", "high")
		}
		if code := app.run(t, args...); code != 0 {
			t.Fatalf("%s: %s", provider, app.errOut)
		}
		var out map[string]string
		if err := json.Unmarshal(app.out.Bytes(), &out); err != nil || out["reply"] != "answer" || out["local"] != provider {
			t.Fatal(app.out)
		}
	}
	for _, args := range [][]string{{"agy", "--effort", "max"}, {"codex", "--conversation", "c"}, {"bad"}, {"codex", "--model", "--bad"}} {
		if app.run(t, append([]string{"ask", "hello", "--local"}, args...)...) != ExitUsage {
			t.Fatal(args)
		}
	}
	write("codex", "exit 1")
	if code := app.run(t, "ask", "--local", "codex", "hello"); code == 0 || !strings.Contains(app.errOut.String(), "list codex models") {
		t.Fatal(app.errOut)
	}
}
