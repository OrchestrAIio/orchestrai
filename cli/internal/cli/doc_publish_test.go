package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDocumentUploadPreflight(t *testing.T) {
	repo := setupRepo(t)
	app := newTestApp(t, newFakeBackend(t), repo)
	file := filepath.Join(repo, "guide.md")
	write := func(text string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("Review the private project.")
	args := []string{"library", "publish", file, "--kind", "doc", "--name", "Guide", "--description", "Team review", "--json"}
	for _, extra := range [][]string{nil, {"--dry-run"}, {"--dry-run", "--doc-url", "https://me:pw@example.org/"}, {"--dry-run", "--doc-url", "file:///tmp/x"}} {
		if code := app.run(t, append(args, extra...)...); code != ExitUsage {
			t.Fatalf("missing or unsafe reference accepted %d %s", code, app.errOut)
		}
	}
	ref := "https://example.org/docs"
	for _, flags := range [][]string{{"--dry-run", "--doc-url", ref}, {"--dry-run"}} {
		if len(flags) == 1 {
			write("Read [the workflow](" + ref + ").")
		}
		if code := app.run(t, append(args, flags...)...); code != 0 || !strings.Contains(app.out.String(), ref) {
			t.Fatalf("reference missing %d %s %s", code, app.out, app.errOut)
		}
	}
}

func TestDocumentTeamPublish(t *testing.T) {
	fb := newFakeBackend(t)
	repo := setupRepo(t)
	app := newTestApp(t, fb, repo)
	app.login(t)
	app.run(t, "init", "--project", "p1")
	const ref = "https://example.org/reference"
	const body = "# Original guide\n"
	file := filepath.Join(repo, "guide.md")
	if err := os.WriteFile(file, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	if code := app.run(t, "library", "publish", file, "--kind", "doc", "--name", "Review", "--description", "Private guide", "--doc-url", ref); code != 0 {
		t.Fatal(app.errOut.String())
	}
	if len(fb.published) != 1 {
		t.Fatal("expected one publish")
	}
	got := fb.published[0]
	files := got["files"].([]any)
	if got["url"] != ref || got["scope"] != "team:p1" || len(files) != 1 || files[0].(map[string]any)["path"] != "guide.md" || files[0].(map[string]any)["content"] != body {
		t.Fatalf("unexpected document %#v", got)
	}
}
