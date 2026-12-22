package repoconfig

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
)

type vectors struct {
	Valid []struct {
		Name           string            `json:"name"`
		Text           string            `json:"text"`
		Commands       map[string]string `json:"commands"`
		DeployTarget   string            `json:"deploy_target"`
		PreviewEnabled *bool             `json:"preview_enabled"`
		PreviewPort    int               `json:"preview_port"`
		ProtectedPaths []string          `json:"protected_paths"`
		Notes          []string          `json:"notes"`
		Warnings       []string          `json:"warnings"`
	} `json:"valid"`
	Invalid []struct{ Name, Text, Error string } `json:"invalid"`
	Match   []struct {
		Pattern, Path string
		Match         bool
	} `json:"match"`
}

func load(t *testing.T) vectors {
	t.Helper()
	raw, err := os.ReadFile("../../../../backend-go/testdata/repo_config_vectors.json")
	if err != nil {
		t.Skipf("shared vectors not in this checkout: %v", err)
	}
	var v vectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Valid) < 10 || len(v.Invalid) < 50 || len(v.Match) < 20 {
		t.Fatalf("vectors are incomplete: %d %d %d", len(v.Valid), len(v.Invalid), len(v.Match))
	}
	return v
}

func same(a, b []string) bool { return len(a) == 0 && len(b) == 0 || reflect.DeepEqual(a, b) }

func TestSharedVectors(t *testing.T) {
	v := load(t)
	for _, c := range v.Valid {
		got, err := Parse([]byte(c.Text))
		if err != nil {
			t.Errorf("%s: refused: %v", c.Name, err)
			continue
		}
		if len(got.Commands)+len(c.Commands) > 0 && !reflect.DeepEqual(got.Commands, c.Commands) ||
			got.DeployTarget != c.DeployTarget || !reflect.DeepEqual(got.PreviewEnabled, c.PreviewEnabled) ||
			got.PreviewPort != c.PreviewPort || !same(got.ProtectedPaths, c.ProtectedPaths) ||
			!same(got.Notes, c.Notes) || !same(got.Warnings, c.Warnings) {
			t.Errorf("%s: got %+v", c.Name, got)
		}
	}
	for _, c := range v.Invalid {
		_, err := Parse([]byte(c.Text))
		if err == nil {
			t.Errorf("%s: accepted", c.Name)
			continue
		}
		want, prefix := strings.CutSuffix(c.Error, "*")
		if err.Error() != want && !(prefix && strings.HasPrefix(err.Error(), want)) {
			t.Errorf("%s: %q, want %q", c.Name, err, c.Error)
		}
	}
	for _, c := range v.Match {
		if got := PathMatches(c.Pattern, c.Path); got != c.Match {
			t.Errorf("%s on %s = %v", c.Pattern, c.Path, got)
		}
	}
}

func TestNotUTF8AndDeepNesting(t *testing.T) {
	if _, err := Parse([]byte("{\"version\":1,\"notes\":[\"\xff\"]}")); err == nil {
		t.Error("invalid UTF-8 was accepted")
	}
	if _, err := Parse([]byte(strings.Repeat("[", 60000))); err == nil {
		t.Error("unclosed nesting was accepted")
	}
}
