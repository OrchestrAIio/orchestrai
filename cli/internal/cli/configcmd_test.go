package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runConfig(t *testing.T, dir string, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	a := &App{Prog: "orchestrai", Dir: dir, Stdout: &out, Stderr: &errOut}
	code := a.Run(context.Background(), append([]string{"config"}, args...))
	return code, out.String(), errOut.String()
}

func configRepo(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if content != "" {
		if err := os.WriteFile(filepath.Join(dir, "orchestrai.json"), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestConfigCheck(t *testing.T) {
	const good = `{"version":1,"commands":{"test":"npm test"},"protected_paths":["infra/"],"autonomy":"full"}`
	repo := configRepo(t, good)
	sub := filepath.Join(repo, "src")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, dir string
		args      []string
		code      int
		want      string
	}{
		{"valid from a subdirectory", sub, []string{"check"}, ExitOK, "is valid"},
		{"warning is shown", repo, []string{"check"}, ExitOK, `unknown key "autonomy" was ignored`},
		{"strict", repo, []string{"check", "--strict"}, ExitOutOfSync, "Warning:"},
		{"protected path", repo, []string{"check", "--path", "./infra/x/../main.tf"}, ExitOK, "infra/main.tf is protected"},
		{"the file protects itself", repo, []string{"check", "--path", "orchestrai.json"}, ExitOK, "orchestrai.json is protected"},
		{"open path", repo, []string{"check", "--path", "src/a.ts"}, ExitOK, "src/a.ts may be changed"},
		{"no file", configRepo(t, ""), []string{"check"}, ExitOK, "No orchestrai.json"},
		{"invalid", configRepo(t, `{"version":1,"commands":{"test":"a && b"}}`), []string{"check"}, ExitRefused, "uses shell syntax"},
		{"too large", configRepo(t, `{"version":1,"x":"`+strings.Repeat("a", 70000)+`"}`), []string{"check"}, ExitRefused, "larger than 64 KB"},
	} {
		code, out, errOut := runConfig(t, c.dir, c.args...)
		if code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("%s: exit %d, out %q, err %q", c.name, code, out, errOut)
		}
	}
	if code, _, _ := runConfig(t, repo, "check", "missing.json"); code == ExitOK {
		t.Error("a named file that does not exist passed")
	}
	for _, args := range [][]string{{}, {"set"}, {"check", "a", "b"}} {
		if code, _, _ := runConfig(t, repo, args...); code != ExitUsage {
			t.Errorf("%v: exit %d", args, code)
		}
	}
}

func TestConfigCheckRefusesSymlink(t *testing.T) {
	repo := configRepo(t, "")
	target := filepath.Join(t.TempDir(), "other.json")
	if err := os.WriteFile(target, []byte(`{"version":1}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(repo, "orchestrai.json")); err != nil {
		t.Skip(err)
	}
	if code, out, _ := runConfig(t, repo, "check"); code != ExitRefused || !strings.Contains(out, "not a regular file") {
		t.Errorf("exit %d: %s", code, out)
	}
}

func TestConfigCheckJSON(t *testing.T) {
	repo := configRepo(t, `{"version":1,"preview":{"enabled":false}}`)
	code, out, _ := runConfig(t, repo, "check", "--json", "--path", "a")
	var res configCheckResult
	if err := json.Unmarshal([]byte(out), &res); err != nil || code != ExitOK {
		t.Fatalf("exit %d, %v: %s", code, err, out)
	}
	if !res.Valid || !res.Present || res.Config.PreviewEnabled == nil || *res.Config.PreviewEnabled || *res.Protected {
		t.Errorf("got %s", out)
	}
	code, out, _ = runConfig(t, configRepo(t, `{"version":3}`), "check", "--json")
	if code != ExitRefused || !strings.Contains(out, `"valid": false`) || !strings.Contains(out, "is not supported") {
		t.Errorf("exit %d: %s", code, out)
	}
}

// The published schema must know exactly the keys and targets the validator does.
func TestSchemaMatchesValidator(t *testing.T) {
	raw, err := os.ReadFile("../../../../web-qwik/public/schemas/orchestrai.json")
	if err != nil {
		t.Skipf("the web app is not in this checkout: %v", err)
	}
	var schema struct {
		Properties map[string]struct {
			Properties map[string]struct {
				Enum []string `json:"enum"`
			} `json:"properties"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	for section, props := range schema.Properties {
		value := map[string]any{"version": 1}
		switch section {
		case "version":
			continue
		case "$schema":
			value[section] = "x"
		case "protected_paths", "notes":
			value[section] = []string{"a"}
		default:
			inner := map[string]any{}
			for key, prop := range props.Properties {
				switch key {
				case "enabled":
					inner[key] = true
				case "port":
					inner[key] = 3000
				case "target":
					for _, target := range prop.Enum {
						doc, _ := json.Marshal(map[string]any{"version": 1, "deploy": map[string]any{"target": target}})
						if code, out, _ := runConfig(t, configRepo(t, string(doc)), "check", "--strict"); code != ExitOK {
							t.Errorf("schema target %s: %s", target, out)
						}
					}
					inner[key] = prop.Enum[0]
				default:
					inner[key] = "npm test"
				}
			}
			value[section] = inner
		}
		doc, _ := json.Marshal(value)
		if code, out, _ := runConfig(t, configRepo(t, string(doc)), "check", "--strict"); code != ExitOK {
			t.Errorf("schema section %s: %s", section, out)
		}
	}
}
