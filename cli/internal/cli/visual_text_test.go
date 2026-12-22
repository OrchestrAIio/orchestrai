package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type visualVectors struct {
	Valid []struct {
		Name string          `json:"name"`
		Spec json.RawMessage `json:"spec"`
		Text string          `json:"text"`
	} `json:"valid"`
	Invalid []struct {
		Name string `json:"name"`
		Body string `json:"body"`
	} `json:"invalid"`
	Degrade []struct {
		Name   string `json:"name"`
		In     string `json:"in"`
		Fenced string `json:"fenced"`
		Plain  string `json:"plain"`
	} `json:"degrade"`
	Format []struct {
		Value any    `json:"value"`
		Unit  string `json:"unit"`
		Text  string `json:"text"`
	} `json:"format"`
}

func loadVisualVectors(t *testing.T) visualVectors {
	t.Helper()
	raw, err := os.ReadFile(visualVectorsPath)
	if err != nil {
		t.Skipf("shared vectors not in this checkout: %v", err)
	}
	var v visualVectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	if len(v.Valid) == 0 || len(v.Invalid) == 0 || len(v.Degrade) == 0 || len(v.Format) == 0 {
		t.Fatal("empty vectors")
	}
	return v
}

func TestVisualTextSharedVectors(t *testing.T) {
	v := loadVisualVectors(t)
	for _, c := range v.Valid {
		spec, err := parseVisual(string(c.Spec))
		if err != nil {
			t.Errorf("%s: refused", c.Name)
		} else if got := visualText(spec); got != c.Text {
			t.Errorf("%s:\n got %q\nwant %q", c.Name, got, c.Text)
		}
	}
	for _, c := range v.Invalid {
		if _, err := parseVisual(c.Body); err == nil {
			t.Errorf("%s: accepted", c.Name)
		}
	}
	for _, c := range v.Format {
		if got := visualValue(c.Value, c.Unit); got != c.Text {
			t.Errorf("format %v %q = %q, want %q", c.Value, c.Unit, got, c.Text)
		}
	}
	for _, c := range v.Degrade {
		if got := degradeVisuals(c.In, true); got != c.Fenced {
			t.Errorf("%s:\n got %q\nwant %q", c.Name, got, c.Fenced)
		}
		if got := degradeVisuals(c.In, false); got != c.Plain {
			t.Errorf("%s (plain):\n got %q\nwant %q", c.Name, got, c.Plain)
		}
		for _, size := range []int{1, 3, 7} {
			var out strings.Builder
			f := &visualTextFilter{emit: func(s string) { out.WriteString(s) }}
			for i := 0; i < len(c.In); i += size {
				f.Write(c.In[i:min(i+size, len(c.In))])
			}
			f.Flush()
			if out.String() != c.Plain {
				t.Errorf("%s in pieces of %d:\n got %q\nwant %q", c.Name, size, out.String(), c.Plain)
			}
		}
	}
}

func TestVisualTextFilterDoesNotDelayOrdinaryText(t *testing.T) {
	var out strings.Builder
	f := &visualTextFilter{emit: func(s string) { out.WriteString(s) }}
	f.Write("Hello `code`")
	f.Write(" and")
	if out.String() != "Hello `code` and" {
		t.Fatalf("held back: %q", out.String())
	}
}

// The two copies are separate Go modules and cannot share a package.
func TestVisualTextCopiesAreIdentical(t *testing.T) {
	body := func(path string) string {
		raw, err := os.ReadFile(filepath.FromSlash(path))
		if err != nil {
			t.Skipf("other copy not in this checkout: %v", err)
		}
		_, rest, _ := strings.Cut(string(raw), "\n")
		return rest
	}
	if body("visual_text.go") != body(visualOtherCopy) {
		t.Fatalf("visual_text.go and %s differ; change both", visualOtherCopy)
	}
}

const (
	visualVectorsPath = "../../../../backend-go/testdata/visual_reply_vectors.json"
	visualOtherCopy   = "../../../../backend-go/visual_text.go"
)

func TestAskPrintsAChartAsATable(t *testing.T) {
	block := "Costs:\n```orchestrai-visual\n" + `{"version":1,"kind":"bar","title":"Spend","unit":"USD","categories":["EC2","S3"],"series":[{"name":"Cost","values":[12.5,null]}]}` + "\n```\nDone."
	fb := newFakeBackend(t)
	fb.askReply = []string{block[:12], block[12:60], block[60:]}
	app := newTestApp(t, fb, setupRepo(t))
	app.login(t)
	app.run(t, "init", "--project", "p1")
	want := "Costs:\nSpend\nItem | Cost\n-----+--------------\nEC2  | $12.50\nS3   | not estimated\nDone."
	if code := app.run(t, "ask", "costs"); code != 0 || strings.TrimSpace(app.out.String()) != want {
		t.Fatalf("ask: %d %q %s", code, app.out.String(), app.errOut)
	}
	// The conversation keeps the chart for the web app.
	if fb.messages[1]["content"] != block {
		t.Fatalf("saved reply = %q", fb.messages[1]["content"])
	}
	if code := app.run(t, "ask", "--json", "costs"); code != 0 || strings.Contains(app.out.String(), "version") || !strings.Contains(app.out.String(), "not estimated") {
		t.Fatalf("ask --json: %d %s", code, app.out)
	}
}
