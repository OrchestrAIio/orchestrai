package cli

// Plain text for the charts and diagrams in agent replies.
//
// A visual reply is a fenced orchestrai-visual block holding JSON (schema:
// docs/VISUAL_REPLIES.md). Surfaces that cannot draw it show a compact text
// table instead, never the JSON. This file exists twice, in backend-go and in
// cli/orchestrai/internal/cli (separate modules); the copies differ only in
// the package line, and both are held to
// backend-go/testdata/visual_reply_vectors.json.

import (
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	visualLang        = "orchestrai-visual"
	visualInvalidText = "(A visual in this reply could not be displayed.)"
	visualMaxJSON     = 20000
	visualMaxLabel    = 80
	visualMaxUnit     = 12
)

var (
	visualOpenRe     = regexp.MustCompile("^ {0,3}`{3,}" + visualLang + `[ \t\r]*$`)
	visualCloseRe    = regexp.MustCompile("^ {0,3}`{3,}[ \t\r]*$")
	visualMaybeRe    = regexp.MustCompile("^ {0,3}(`*|`{3,}[a-z-]*[ \t\r]*)$")
	visualBadChars   = regexp.MustCompile(`[\x00-\x1f\x7f-\x{9f}\x{200b}-\x{200f}\x{2028}-\x{202e}\x{2060}-\x{2069}\x{feff}]`)
	visualIDRe       = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)
	visualCurrencyRe = regexp.MustCompile(`^[A-Z]{3}$`)
	visualSymbols    = map[string]string{"USD": "$", "EUR": "€", "GBP": "£"}

	errVisual = errors.New("not a valid visual")
)

// degradeVisuals replaces every visual block in text by its compact text form,
// inside a plain code fence when fenced (Markdown surfaces).
func degradeVisuals(text string, fenced bool) string {
	if !strings.Contains(text, visualLang) {
		return text
	}
	var out strings.Builder
	f := &visualTextFilter{emit: func(s string) { out.WriteString(s) }, fenced: fenced}
	f.Write(text)
	f.Flush()
	return out.String()
}

// visualTextFilter does the same for text that arrives in pieces. It holds
// back only a line that may still become a visual fence, and the block itself.
type visualTextFilter struct {
	emit    func(string)
	fenced  bool
	pending string
	midLine bool // the start of the current line was already emitted
	inBlock bool
	body    []string
}

func (f *visualTextFilter) Write(text string) {
	f.pending += text
	for {
		i := strings.IndexByte(f.pending, '\n')
		if i < 0 {
			break
		}
		line := f.pending[:i]
		f.pending = f.pending[i+1:]
		f.line(line, "\n")
	}
	if f.pending != "" && !f.inBlock && (f.midLine || !visualMaybeRe.MatchString(f.pending)) {
		f.emit(f.pending)
		f.pending, f.midLine = "", true
	}
}

// Flush ends the text: a block that never closed cannot be shown.
func (f *visualTextFilter) Flush() {
	if f.pending != "" {
		line := f.pending
		f.pending = ""
		f.line(line, "")
	}
	if f.inBlock {
		f.emit(visualInvalidText)
		f.inBlock, f.body = false, nil
	}
}

func (f *visualTextFilter) line(line, end string) {
	switch {
	case f.inBlock && visualCloseRe.MatchString(line):
		f.emit(visualBlockText(strings.Join(f.body, "\n"), f.fenced) + end)
		f.inBlock, f.body = false, nil
	case f.inBlock:
		f.body = append(f.body, line)
	case !f.midLine && visualOpenRe.MatchString(line):
		f.inBlock = true
	default:
		f.emit(line + end)
	}
	f.midLine = false
}

func visualBlockText(body string, fenced bool) string {
	spec, err := parseVisual(body)
	if err != nil {
		return visualInvalidText
	}
	plain := visualText(spec)
	if fenced {
		return "```\n" + plain + "\n```"
	}
	return plain
}

// --- validation --------------------------------------------------------------

func parseVisual(body string) (map[string]any, error) {
	if utf8.RuneCountInString(body) > visualMaxJSON {
		return nil, errVisual
	}
	var data any
	if err := json.Unmarshal([]byte(body), &data); err != nil {
		return nil, errVisual
	}
	spec, ok := data.(map[string]any)
	if !ok || !validVisual(spec) {
		return nil, errVisual
	}
	return spec, nil
}

func validVisual(spec map[string]any) bool {
	if v, ok := spec["version"].(float64); !ok || v != 1 {
		return false
	}
	kind, _ := spec["kind"].(string)
	var required, optional []string
	switch kind {
	case "bar", "line", "stacked_bar":
		required, optional = []string{"categories", "series"}, []string{"unit"}
	case "table":
		required = []string{"columns", "rows"}
	case "diagram":
		required, optional = []string{"nodes"}, []string{"edges", "groups"}
	default:
		return false
	}
	if visualObject(spec, append(required, "version", "kind", "title"), append(optional, "description", "notes")) == nil ||
		!visualString(spec["title"], 120) || !visualOptional(spec, "description", 400) ||
		!visualOptional(spec, "unit", visualMaxUnit) {
		return false
	}
	notes, ok := visualOptionalList(spec, "notes", 4)
	if !ok {
		return false
	}
	for _, note := range notes {
		if !visualString(note, 200) {
			return false
		}
	}
	switch kind {
	case "table":
		return validVisualTable(spec)
	case "diagram":
		return validVisualDiagram(spec)
	}
	return validVisualChart(spec, kind)
}

func validVisualChart(spec map[string]any, kind string) bool {
	categories, ok := visualList(spec["categories"], 1, 60)
	if !ok {
		return false
	}
	for _, c := range categories {
		if !visualString(c, visualMaxLabel) {
			return false
		}
	}
	all, ok := visualList(spec["series"], 1, 6)
	if !ok {
		return false
	}
	names := map[string]bool{}
	for _, raw := range all {
		series := visualObject(raw, []string{"name", "values"}, nil)
		if series == nil || !visualString(series["name"], visualMaxLabel) || names[series["name"].(string)] {
			return false
		}
		names[series["name"].(string)] = true
		values, ok := visualList(series["values"], len(categories), len(categories))
		if !ok {
			return false
		}
		for _, v := range values {
			if !visualNumber(v) {
				return false
			}
			if n, _ := v.(float64); kind == "stacked_bar" && n < 0 {
				return false
			}
		}
	}
	return true
}

func validVisualTable(spec map[string]any) bool {
	columns, ok := visualList(spec["columns"], 1, 8)
	if !ok {
		return false
	}
	for _, raw := range columns {
		column := visualObject(raw, []string{"label"}, []string{"unit"})
		if column == nil || !visualString(column["label"], visualMaxLabel) || !visualOptional(column, "unit", visualMaxUnit) {
			return false
		}
	}
	rows, ok := visualList(spec["rows"], 1, 50)
	if !ok {
		return false
	}
	for _, raw := range rows {
		row, ok := visualList(raw, len(columns), len(columns))
		if !ok {
			return false
		}
		for _, cell := range row {
			if _, isText := cell.(string); isText {
				if !visualString(cell, 160) {
					return false
				}
			} else if !visualNumber(cell) {
				return false
			}
		}
	}
	return true
}

func validVisualDiagram(spec map[string]any) bool {
	groups, ok := visualOptionalList(spec, "groups", 8)
	if !ok {
		return false
	}
	groupIDs, nodeIDs := map[string]bool{}, map[string]bool{}
	newID := func(seen map[string]bool, raw any) bool {
		id, _ := raw.(string)
		if !visualIDRe.MatchString(id) || seen[id] {
			return false
		}
		seen[id] = true
		return true
	}
	for _, raw := range groups {
		g := visualObject(raw, []string{"id", "label"}, nil)
		if g == nil || !newID(groupIDs, g["id"]) || !visualString(g["label"], visualMaxLabel) {
			return false
		}
	}
	nodes, ok := visualList(spec["nodes"], 1, 30)
	if !ok {
		return false
	}
	for _, raw := range nodes {
		n := visualObject(raw, []string{"id", "label"}, []string{"detail", "group", "status"})
		if n == nil || !newID(nodeIDs, n["id"]) || !visualString(n["label"], visualMaxLabel) ||
			!visualOptional(n, "detail", visualMaxLabel) {
			return false
		}
		if raw, set := n["group"]; set {
			if id, _ := raw.(string); !groupIDs[id] {
				return false
			}
		}
		if raw, set := n["status"]; set {
			switch raw {
			case "existing", "new", "changed", "removed":
			default:
				return false
			}
		}
	}
	edges, ok := visualOptionalList(spec, "edges", 60)
	if !ok {
		return false
	}
	for _, raw := range edges {
		e := visualObject(raw, []string{"from", "to"}, []string{"label"})
		if e == nil || !visualOptional(e, "label", visualMaxLabel) {
			return false
		}
		from, _ := e["from"].(string)
		to, _ := e["to"].(string)
		if !nodeIDs[from] || !nodeIDs[to] {
			return false
		}
	}
	return true
}

// visualObject returns raw as an object with every required key and no
// unknown one, else nil.
func visualObject(raw any, required, optional []string) map[string]any {
	object, ok := raw.(map[string]any)
	if !ok {
		return nil
	}
	known := map[string]bool{}
	for _, key := range required {
		if _, set := object[key]; !set {
			return nil
		}
		known[key] = true
	}
	for _, key := range optional {
		known[key] = true
	}
	for key := range object {
		if !known[key] {
			return nil
		}
	}
	return object
}

func visualString(raw any, limit int) bool {
	s, ok := raw.(string)
	return ok && strings.TrimSpace(s) != "" && utf8.RuneCountInString(s) <= limit && !visualBadChars.MatchString(s)
}

func visualOptional(object map[string]any, key string, limit int) bool {
	raw, set := object[key]
	return !set || visualString(raw, limit)
}

func visualList(raw any, low, high int) ([]any, bool) {
	list, ok := raw.([]any)
	return list, ok && len(list) >= low && len(list) <= high
}

func visualOptionalList(object map[string]any, key string, high int) ([]any, bool) {
	raw, set := object[key]
	if !set {
		return nil, true
	}
	return visualList(raw, 0, high)
}

func visualNumber(raw any) bool {
	if raw == nil {
		return true
	}
	n, ok := raw.(float64)
	abs := math.Abs(n)
	return ok && abs <= 1e15 && (n == 0 || abs >= 1e-6)
}

// --- text --------------------------------------------------------------------

// visualValue prints a cell. Unknown is words, never zero.
func visualValue(raw any, unit string) string {
	if s, ok := raw.(string); ok {
		return s
	}
	currency := visualCurrencyRe.MatchString(unit)
	n, ok := raw.(float64)
	if !ok {
		if currency {
			return "not estimated"
		}
		return "no data"
	}
	whole, fraction, _ := strings.Cut(strconv.FormatFloat(math.Abs(n), 'f', -1, 64), ".")
	if currency && len(fraction) == 1 {
		fraction += "0"
	}
	var digits strings.Builder
	for i, d := range whole {
		if i > 0 && (len(whole)-i)%3 == 0 {
			digits.WriteByte(',')
		}
		digits.WriteRune(d)
	}
	if fraction != "" {
		digits.WriteString("." + fraction)
	}
	sign := ""
	if n < 0 {
		sign = "-"
	}
	switch {
	case visualSymbols[unit] != "":
		return sign + visualSymbols[unit] + digits.String()
	case unit == "%":
		return sign + digits.String() + "%"
	case unit != "":
		return sign + digits.String() + " " + unit
	}
	return sign + digits.String()
}

// visualText is the compact text of a spec parseVisual accepted.
func visualText(spec map[string]any) string {
	str := func(object map[string]any, key string) string { s, _ := object[key].(string); return s }
	list := func(object map[string]any, key string) []any { l, _ := object[key].([]any); return l }
	lines := []string{str(spec, "title")}
	if d := str(spec, "description"); d != "" {
		lines = append(lines, d)
	}
	var table [][]string
	switch str(spec, "kind") {
	case "diagram":
		groups, labels := map[string]string{}, map[string]string{}
		for _, raw := range list(spec, "groups") {
			g := raw.(map[string]any)
			groups[str(g, "id")] = str(g, "label")
		}
		for _, raw := range list(spec, "nodes") {
			n := raw.(map[string]any)
			labels[str(n, "id")] = str(n, "label")
			line := "- " + str(n, "label")
			if d := str(n, "detail"); d != "" {
				line += ": " + d
			}
			if g := str(n, "group"); g != "" {
				line += " [" + groups[g] + "]"
			}
			if s := str(n, "status"); s != "" {
				line += " (" + s + ")"
			}
			lines = append(lines, line)
		}
		for _, raw := range list(spec, "edges") {
			e := raw.(map[string]any)
			line := "- " + labels[str(e, "from")] + " -> " + labels[str(e, "to")]
			if l := str(e, "label"); l != "" {
				line += ": " + l
			}
			lines = append(lines, line)
		}
	case "table":
		var header, units []string
		for _, raw := range list(spec, "columns") {
			c := raw.(map[string]any)
			header, units = append(header, str(c, "label")), append(units, str(c, "unit"))
		}
		table = append(table, header)
		for _, raw := range list(spec, "rows") {
			var row []string
			for i, cell := range raw.([]any) {
				row = append(row, visualValue(cell, units[i]))
			}
			table = append(table, row)
		}
	default:
		header := []string{"Item"}
		for _, raw := range list(spec, "series") {
			header = append(header, str(raw.(map[string]any), "name"))
		}
		table = append(table, header)
		for i, category := range list(spec, "categories") {
			row := []string{category.(string)}
			for _, raw := range list(spec, "series") {
				row = append(row, visualValue(raw.(map[string]any)["values"].([]any)[i], str(spec, "unit")))
			}
			table = append(table, row)
		}
	}
	lines = append(lines, visualTableLines(table)...)
	for _, note := range list(spec, "notes") {
		lines = append(lines, "Note: "+note.(string))
	}
	// Backticks would close the code fence the text is shown in.
	return strings.ReplaceAll(strings.Join(lines, "\n"), "`", "'")
}

func visualTableLines(table [][]string) []string {
	if len(table) == 0 {
		return nil
	}
	widths := make([]int, len(table[0]))
	for _, row := range table {
		for i, cell := range row {
			widths[i] = max(widths[i], utf8.RuneCountInString(cell))
		}
	}
	var lines []string
	for n, row := range table {
		cells, rule := make([]string, len(row)), make([]string, len(row))
		for i, cell := range row {
			cells[i] = cell + strings.Repeat(" ", widths[i]-utf8.RuneCountInString(cell))
			rule[i] = strings.Repeat("-", widths[i])
		}
		lines = append(lines, strings.TrimRightFunc(strings.Join(cells, " | "), unicode.IsSpace))
		if n == 0 {
			lines = append(lines, strings.Join(rule, "-+-"))
		}
	}
	return lines
}
