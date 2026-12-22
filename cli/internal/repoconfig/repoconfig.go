// Package repoconfig validates orchestrai.json, the optional repository config
// (docs/REPO_CONFIG.md). The worker applies the same rules
// (agents-python/orchestration/coding/repo_config.py); both run
// backend-go/testdata/repo_config_vectors.json, so change them together.
package repoconfig

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

// FileName is the only name the config is read under.
const FileName = "orchestrai.json"

// MaxFileBytes is the largest file the worker reads.
const MaxFileBytes = 64 * 1024

const (
	maxCommandChars    = 300
	maxPaths           = 100
	maxPathChars       = 200
	maxNotes           = 40
	maxNoteChars       = 500
	maxNotesTotalChars = 6000
	maxWarnings        = 20
	shellChars         = ";|&<>$`\\"
)

// CommandNames are the keys of "commands", in the order they are shown.
var CommandNames = []string{"setup", "test", "lint", "build", "dev"}

// DeployTargets are the hosting targets a deployment can be created for.
var DeployTargets = []string{"vercel", "cloud_run", "fly", "render", "ecs", "railway", "orchestrai_cloud"}

var (
	controlRe    = regexp.MustCompile("[\\x{00}-\\x{1f}\\x{7f}-\\x{9f}\\x{2028}\\x{2029}\\x{200b}-\\x{200f}\\x{202a}-\\x{202e}\\x{2060}-\\x{2069}\\x{fffd}]")
	programRe    = regexp.MustCompile(`^(?:[A-Za-z0-9_][A-Za-z0-9_.+-]*|\./[A-Za-z0-9_.@+/-]+)$`)
	credentialRe = regexp.MustCompile(`AKIA[0-9A-Z]{16}|ASIA[0-9A-Z]{16}|gh[pousr]_[A-Za-z0-9]{20,}|github_pat_[A-Za-z0-9_]{20,}` +
		`|glpat-[A-Za-z0-9_-]{16,}|sk_live_[A-Za-z0-9]{16,}|\bsk-[A-Za-z0-9_-]{20,}` +
		`|xox[abprs]-[A-Za-z0-9-]{10,}|-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----` +
		`|secret://|://[^/@\s:]+:[^/@\s]+@`)
	wrappers = set("env", "sudo", "doas", "su", "eval", "exec", "xargs", "nohup", "command", "builtin", "source", "busybox")
	shells   = set("sh", "bash", "zsh", "dash", "ksh", "ash", "fish")
)

// Config is a valid orchestrai.json.
type Config struct {
	Commands       map[string]string `json:"commands,omitempty"`
	DeployTarget   string            `json:"deploy_target,omitempty"`
	PreviewEnabled *bool             `json:"preview_enabled,omitempty"`
	PreviewPort    int               `json:"preview_port,omitempty"`
	ProtectedPaths []string          `json:"protected_paths,omitempty"`
	Notes          []string          `json:"notes,omitempty"`
	Warnings       []string          `json:"-"`
}

func set(names ...string) map[string]bool {
	out := make(map[string]bool, len(names))
	for _, n := range names {
		out[n] = true
	}
	return out
}

// shown makes a key from the file safe to print in a message.
func shown(value string) string {
	text := strings.ReplaceAll(controlRe.ReplaceAllString(value, " "), "`", "'")
	if credentialRe.MatchString(text) {
		return "(hidden)"
	}
	if r := []rune(text); len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return text
}

// decode reads one JSON value and refuses a key that appears twice: which of
// the two counts differs between parsers.
func decode(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return tok, nil
	}
	if delim == '[' {
		list := []any{}
		for dec.More() {
			v, err := decode(dec)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		_, err := dec.Token()
		return list, err
	}
	obj := map[string]any{}
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, _ := keyTok.(string)
		v, err := decode(dec)
		if err != nil {
			return nil, err
		}
		if _, dup := obj[key]; dup {
			return nil, duplicateKey(key)
		}
		obj[key] = v
	}
	_, err = dec.Token()
	return obj, err
}

type duplicateKey string

func (k duplicateKey) Error() string {
	return fmt.Sprintf(`the key "%s" appears twice`, shown(string(k)))
}

func notJSON(raw []byte, offset int64) error {
	if offset < 0 || offset > int64(len(raw)) {
		offset = int64(len(raw))
	}
	return fmt.Errorf("the file is not valid JSON (line %d)", 1+bytes.Count(raw[:offset], []byte("\n")))
}

// Parse validates the file's bytes. The error is one sentence for a person.
func Parse(raw []byte) (*Config, error) {
	if len(raw) > MaxFileBytes {
		return nil, fmt.Errorf("the file is larger than %d KB", MaxFileBytes/1024)
	}
	if !utf8.Valid(raw) {
		return nil, errors.New("the file is not UTF-8 text")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	value, err := decode(dec)
	if err == nil {
		if _, tail := dec.Token(); tail != io.EOF {
			err = errors.New("more than one value")
		}
	}
	if err != nil {
		var dup duplicateKey
		if errors.As(err, &dup) {
			return nil, dup
		}
		return nil, notJSON(raw, dec.InputOffset())
	}

	p := &parser{}
	data := p.object(value, "the file")
	p.known(data, "", "$schema", "version", "commands", "deploy", "preview", "protected_paths", "notes")
	if v, ok := data["version"]; p.err == nil && (!ok || v == nil) {
		p.fail(`"version" is missing; it must be 1`)
	} else if n, isNum := v.(json.Number); !isNum || n.String() != "1" {
		p.fail(`"version" is not supported; it must be 1`)
	}

	cfg := &Config{}
	if v, ok := data["commands"]; ok {
		obj := p.object(v, "commands")
		p.known(obj, "commands.", CommandNames...)
		for _, name := range CommandNames {
			if v, ok := obj[name]; ok {
				if cfg.Commands == nil {
					cfg.Commands = map[string]string{}
				}
				cfg.Commands[name] = p.command(v, "commands."+name)
			}
		}
	}
	if v, ok := data["deploy"]; ok {
		obj := p.object(v, "deploy")
		p.known(obj, "deploy.", "target")
		if v, ok := obj["target"]; ok {
			cfg.DeployTarget, _ = v.(string)
			if !set(DeployTargets...)[cfg.DeployTarget] {
				p.fail("deploy.target must be one of " + strings.Join(DeployTargets, ", "))
			}
		}
	}
	if v, ok := data["preview"]; ok {
		obj := p.object(v, "preview")
		p.known(obj, "preview.", "enabled", "port")
		if v, ok := obj["enabled"]; ok {
			enabled, isBool := v.(bool)
			if !isBool {
				p.fail("preview.enabled must be true or false")
			}
			cfg.PreviewEnabled = &enabled
		}
		if v, ok := obj["port"]; ok {
			n, _ := v.(json.Number)
			port, err := strconv.Atoi(n.String())
			if err != nil || port < 1024 || port > 65535 {
				p.fail("preview.port must be a whole number from 1024 to 65535")
			}
			cfg.PreviewPort = port
		}
	}
	if v, ok := data["protected_paths"]; ok {
		seen := map[string]bool{}
		for i, item := range p.list(v, "protected_paths", maxPaths) {
			pattern := p.pattern(item, fmt.Sprintf("protected_paths[%d]", i))
			if !seen[pattern] {
				seen[pattern] = true
				cfg.ProtectedPaths = append(cfg.ProtectedPaths, pattern)
			}
		}
	}
	if v, ok := data["notes"]; ok {
		total := 0
		for i, item := range p.list(v, "notes", maxNotes) {
			note := p.text(item, fmt.Sprintf("notes[%d]", i), maxNoteChars)
			total += utf8.RuneCountInString(note)
			cfg.Notes = append(cfg.Notes, note)
		}
		if total > maxNotesTotalChars {
			p.fail(fmt.Sprintf("notes are longer than %d characters", maxNotesTotalChars))
		}
	}
	if p.err != nil {
		return nil, p.err
	}
	cfg.Warnings = p.warnings
	if extra := len(p.warnings) - maxWarnings; extra > 0 {
		cfg.Warnings = append(p.warnings[:maxWarnings:maxWarnings], fmt.Sprintf("%d more unknown keys were ignored", extra))
	}
	return cfg, nil
}

// parser keeps the first problem; later checks run on zero values.
type parser struct {
	err      error
	warnings []string
}

func (p *parser) fail(msg string) {
	if p.err == nil {
		p.err = errors.New(msg)
	}
}

func (p *parser) known(obj map[string]any, prefix string, names ...string) {
	allowed := set(names...)
	var unknown []string
	for key := range obj {
		if !allowed[key] {
			unknown = append(unknown, key)
		}
	}
	sort.Strings(unknown)
	for _, key := range unknown {
		p.warnings = append(p.warnings, fmt.Sprintf(`unknown key "%s%s" was ignored`, prefix, shown(key)))
	}
}

func (p *parser) object(v any, where string) map[string]any {
	obj, ok := v.(map[string]any)
	if !ok {
		p.fail(where + " must be an object")
	}
	return obj
}

func (p *parser) list(v any, where string, limit int) []any {
	list, ok := v.([]any)
	if !ok {
		p.fail(where + " must be a list")
	} else if len(list) > limit {
		p.fail(fmt.Sprintf("%s has more than %d entries", where, limit))
		return nil
	}
	return list
}

func (p *parser) text(v any, where string, limit int) string {
	raw, ok := v.(string)
	text := strings.Trim(raw, " ")
	switch {
	case !ok:
		p.fail(where + " must be a string")
	case text == "":
		p.fail(where + " is empty")
	case utf8.RuneCountInString(text) > limit:
		p.fail(fmt.Sprintf("%s is longer than %d characters", where, limit))
	case controlRe.MatchString(text):
		p.fail(where + " contains a line break or control character")
	case credentialRe.MatchString(text):
		p.fail(where + " contains a credential; remove it and rotate it")
	}
	return text
}

func (p *parser) command(v any, where string) string {
	text := p.text(v, where, maxCommandChars)
	if strings.ContainsAny(text, shellChars) {
		p.fail(where + " uses shell syntax (" + strings.Join(strings.Split(shellChars, ""), " ") +
			"); it must be one plain command. Put several steps in a script and name the script")
		return text
	}
	argv, ok := splitWords(text)
	if !ok {
		p.fail(where + " has an unclosed quote")
		return text
	}
	program := ""
	if len(argv) > 0 {
		program = argv[0]
	}
	switch {
	case !programRe.MatchString(program) || set(strings.Split(program, "/")...)[".."]:
		p.fail(where + " must start with a program name or a ./path inside the repository")
	case wrappers[program]:
		p.fail(where + " must name the program itself, not " + program)
	case shells[program] && (len(argv) < 2 || strings.HasPrefix(argv[1], "-") || strings.HasPrefix(argv[1], "+")):
		p.fail(where + " may use " + program + " only to run a script file")
	}
	return text
}

func (p *parser) pattern(v any, where string) string {
	text := p.text(v, where, maxPathChars)
	if strings.HasPrefix(text, "!") {
		p.fail(where + " cannot start with !: a path cannot be un-protected")
	}
	if strings.ContainsAny(text, `[]{}\`) {
		p.fail(where + " may only use * ? and ** as wildcards")
	}
	body := strings.TrimSuffix(strings.TrimPrefix(text, "/"), "/")
	segments := set(strings.Split(body, "/")...)
	if segments[""] || segments["."] || segments[".."] {
		p.fail(where + " is not a path inside the repository")
	}
	return text
}

// splitWords splits like a POSIX shell for text without backslashes; false
// when a quote is not closed.
func splitWords(text string) ([]string, bool) {
	var words []string
	var word strings.Builder
	inWord := false
	quote := rune(0)
	for _, r := range text {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '\'' || r == '"':
			quote, inWord = r, true
		case r == ' ':
			if inWord {
				words = append(words, word.String())
				word.Reset()
				inWord = false
			}
		default:
			word.WriteRune(r)
			inWord = true
		}
	}
	if inWord {
		words = append(words, word.String())
	}
	return words, quote == 0
}

// PathMatches reports whether a protected path covers path. Matching is
// gitignore-like: a match on a directory covers everything below it, and a
// pattern without an inner "/" matches at any depth.
func PathMatches(pattern, path string) bool {
	segments := strings.Split(strings.Trim(pattern, "/"), "/")
	if !strings.HasPrefix(pattern, "/") && len(segments) == 1 {
		segments = append([]string{"**"}, segments...)
	}
	names := strings.Split(path, "/")
	reached := make([]bool, len(names)+1)
	reached[0] = true
	for _, segment := range segments {
		next := make([]bool, len(names)+1)
		if segment == "**" {
			seen := false
			for j := range next {
				seen = seen || reached[j]
				next[j] = seen
			}
		} else {
			for j, name := range names {
				next[j+1] = reached[j] && segmentMatches([]rune(segment), []rune(name))
			}
		}
		reached = next
	}
	for _, hit := range reached[1:] {
		if hit {
			return true
		}
	}
	return false
}

func segmentMatches(pattern, text []rune) bool {
	p, t, star, mark := 0, 0, -1, 0
	for t < len(text) {
		switch {
		case p < len(pattern) && pattern[p] == '*':
			star, mark = p, t
			p++
		case p < len(pattern) && (pattern[p] == '?' || pattern[p] == text[t]):
			p++
			t++
		case star >= 0:
			mark++
			p, t = star+1, mark
		default:
			return false
		}
	}
	return strings.Trim(string(pattern[p:]), "*") == ""
}
