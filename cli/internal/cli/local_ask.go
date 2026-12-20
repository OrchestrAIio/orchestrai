package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
)

var localModelID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]{0,127}$`)
var agyEffort = regexp.MustCompile(`-(low|medium|high|xhigh|max|none)$`)

type localChoice struct {
	ID      string   `json:"id"`
	Efforts []string `json:"efforts"`
}

func (a *App) localEnvironment() []string {
	if !a.runnerTask {
		return localEnv()
	}
	var env []string
	for _, k := range []string{"HOME", "USER", "PATH", "TMPDIR", "TMP", "TEMP", "LANG", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "SYSTEMROOT", "XDG_CONFIG_HOME", "XDG_DATA_HOME", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "DBUS_SESSION_BUS_ADDRESS", "XDG_RUNTIME_DIR"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

// Ask the installed client. Account availability and the hosted catalog differ.
func (a *App) localModels(ctx context.Context, provider string) ([]localChoice, error) {
	var cmd *exec.Cmd
	switch provider {
	case "codex":
		cmd = exec.CommandContext(ctx, "codex", "debug", "models")
	case "agy":
		cmd = exec.CommandContext(ctx, "agy", "models")
	case "claude":
		return a.claudeModels(ctx)
	default:
		return nil, usagef("--local requires codex, agy or claude")
	}
	cmd.Dir = a.Dir
	cmd.Env = a.localEnvironment()
	data, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("list %s models: %w", provider, err)
	}
	var out []localChoice
	if provider == "codex" {
		var catalog struct {
			Models []struct {
				Slug       string `json:"slug"`
				Visibility string `json:"visibility"`
				Levels     []struct {
					Effort string `json:"effort"`
				} `json:"supported_reasoning_levels"`
			} `json:"models"`
		}
		if err := json.Unmarshal(data, &catalog); err != nil {
			return nil, fmt.Errorf("read Codex model catalog: %w", err)
		}
		for _, m := range catalog.Models {
			if m.Visibility != "list" || !localModelID.MatchString(m.Slug) {
				continue
			}
			choice := localChoice{ID: m.Slug}
			for _, level := range m.Levels {
				choice.Efforts = append(choice.Efforts, level.Effort)
			}
			out = append(out, choice)
		}
	} else {
		for _, line := range strings.Split(string(data), "\n") {
			id, _, ok := strings.Cut(line, "\t")
			if !ok || !localModelID.MatchString(id) {
				continue
			}
			choice := localChoice{ID: id}
			if match := agyEffort.FindStringSubmatch(id); match != nil {
				choice.Efforts = []string{match[1]}
			}
			out = append(out, choice)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s returned no usable models", provider)
	}
	return out, nil
}

// askLocal invokes a native client for one task. It never falls back to SendChat.
func (a *App) askLocal(ctx context.Context, provider, model, effort, prompt string, asJSON, list bool) error {
	if model != "" && !localModelID.MatchString(model) {
		return usagef("invalid local model ID")
	}
	models, err := a.localModels(ctx, provider)
	if err != nil {
		return err
	}
	if list {
		if asJSON {
			return a.printJSON(models)
		}
		for _, m := range models {
			fmt.Fprintf(a.Stdout, "%s\t%s\n", m.ID, strings.Join(m.Efforts, ","))
		}
		return nil
	}
	if provider == "codex" {
		if model == "" {
			model = "gpt-6.3-astra"
		}
		if effort == "" {
			effort = "medium"
		}
	} else if provider == "claude" {
		if model == "" {
			model = "sonnet"
		}
		if effort == "" {
			effort = "medium"
		}
	} else {
		if model == "" {
			model = "gemini-4-neon-medium"
		}
		if effort != "" {
			model = agyEffort.ReplaceAllString(model, "") + "-" + effort
		}
	}
	index := slices.IndexFunc(models, func(m localChoice) bool { return m.ID == model })
	if index < 0 || (effort != "" && !slices.Contains(models[index].Efforts, effort)) {
		return usagef("unsupported model or effort, see ask --local %s --list-models", provider)
	}
	if effort == "" && len(models[index].Efforts) == 1 {
		effort = models[index].Efforts[0]
	}
	var cmd *exec.Cmd
	switch provider {
	case "codex":
		cmd = exec.CommandContext(ctx, "codex", "exec", "--ignore-user-config", "--ephemeral", "--sandbox", "read-only", "--skip-git-repo-check", "--model", model, "-c", `forced_login_method="chatgpt"`, "-c", fmt.Sprintf("model_reasoning_effort=%q", effort), "-")
		if a.runnerTask {
			cmd.Args = append(cmd.Args[:len(cmd.Args)-1], "--disable", "shell_tool", "--disable", "unified_exec", "--disable", "apps", "--disable", "multi_agent", "-")
		}
		cmd.Stdin = strings.NewReader(prompt)
	case "claude":
		cmd = exec.CommandContext(ctx, "claude", "-p", "--output-format", "json", "--safe-mode", "--tools", "", "--strict-mcp-config", "--no-session-persistence", "--disable-slash-commands", "--permission-mode", "dontAsk", "--model", model, "--effort", effort)
		cmd.Stdin = strings.NewReader(prompt)
	case "agy":
		permission := "request-review"
		if a.runnerTask {
			permission = "strict"
		}
		cmd = exec.CommandContext(ctx, "agy", "--model", model, "--mode", "plan", "--sandbox", "--disable-slash-commands", "--no-server",
			"--settings", `{"modelProvider":"","useG1Credits":false,"toolPermission":"`+permission+`"}`,
			"--input-format", "stream-json", "--output-format", "stream-json")
		data, err := json.Marshal(map[string]any{"event": "user", "message": map[string]string{"content": prompt}})
		if err != nil {
			return err
		}
		cmd.Stdin = strings.NewReader(string(data) + "\n")
	default:
		return usagef("--local requires codex, agy or claude")
	}
	cmd.Dir = a.Dir
	cmd.Stderr = a.Stderr
	cmd.WaitDelay = 3 * time.Second
	cmd.Env = a.localEnvironment()
	if provider == "claude" {
		cmd.Env = a.claudeEnvironment()
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err = cmd.Start(); err != nil {
		return fmt.Errorf("start %s: %w", provider, err)
	}
	reply, readErr := localReply(stdout, provider)
	if readErr != nil {
		_ = cmd.Process.Kill()
	}
	err = cmd.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil && readErr == nil {
		return fmt.Errorf("%s failed: %w", provider, err)
	}
	if readErr != nil {
		return readErr
	}
	reply = strings.TrimRight(reply, "\r\n")
	if strings.TrimSpace(reply) == "" {
		return fmt.Errorf("%s returned no answer", provider)
	}
	if asJSON {
		return a.printJSON(map[string]string{"local": provider, "model": model, "effort": effort, "reply": reply})
	}
	_, err = fmt.Fprintln(a.Stdout, reply)
	return err
}

func localReply(r io.Reader, provider string) (string, error) {
	if provider == "codex" || provider == "claude" {
		data, err := io.ReadAll(io.LimitReader(r, maxAskReplyBytes+1))
		if len(data) > maxAskReplyBytes {
			return "", errors.New(provider + " reply too large")
		}
		if provider == "claude" && err == nil {
			var result struct {
				Failed bool   `json:"is_error"`
				Result string `json:"result"`
			}
			if json.Unmarshal(data, &result) != nil {
				return "", errors.New("invalid Claude Code response")
			}
			if result.Failed {
				if quotaError(result.Result) {
					return "", errors.New("Claude Code quota exceeded")
				}
				return "", errors.New("Claude Code request failed")
			}
			return result.Result, nil
		}
		return string(data), err
	}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(nil, maxAskReplyBytes)
	var reply string
	for scanner.Scan() {
		var event struct {
			Event  string `json:"event"`
			Result struct {
				Status   string `json:"status"`
				Response string `json:"response"`
			} `json:"result"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &event); err != nil {
			return "", errors.New("invalid agy event")
		}
		if event.Event == "result" {
			if event.Result.Status != "SUCCESS" {
				if quotaError(string(scanner.Bytes())) {
					return "", errors.New("agy quota exceeded")
				}
				return "", errors.New("agy did not complete the request")
			}
			reply = event.Result.Response
		}
	}
	return reply, scanner.Err()
}

func localEnv() []string {
	// Let the native client use its login. Drop API key overrides and avoid
	// forwarding the hosted agent's credentials.
	env := []string{}
	for _, v := range os.Environ() {
		key, _, _ := strings.Cut(v, "=")
		switch strings.ToUpper(key) {
		case "ORCHESTRAI_API_KEY", "CODEX_API_KEY", "OPENAI_API_KEY", "OPENAI_BASE_URL", "OPENROUTER_API_KEY", "GEMINI_API_KEY", "GOOGLE_API_KEY", "ANTHROPIC_API_KEY":
			continue
		}
		env = append(env, v)
	}
	return env
}

// Keep billing and authentication inside the installed Claude Code client.
// Use the same environment for discovery and execution, even for local asks.
func (a *App) claudeEnvironment() []string {
	worker := *a
	worker.runnerTask = true
	return worker.localEnvironment()
}
func (a *App) claudeModels(ctx context.Context) ([]localChoice, error) {
	cmd := exec.CommandContext(ctx, "claude", "auth", "status", "--json")
	cmd.Dir = a.Dir
	cmd.Env = a.claudeEnvironment()
	data, err := cmd.Output()
	var auth struct {
		LoggedIn                                  bool
		AuthMethod, APIProvider, SubscriptionType string
	}
	if err != nil || json.Unmarshal(data, &auth) != nil || !auth.LoggedIn || auth.AuthMethod != "claude.ai" || auth.APIProvider != "firstParty" || auth.SubscriptionType == "" {
		return nil, errors.New("Claude Code subscription unavailable, check claude auth status")
	}
	// Claude Code exposes model aliases, not an account model-list command.
	levels := []string{"low", "medium", "high", "xhigh", "max"}
	return []localChoice{{"sonnet", levels}, {"opus", levels}, {"haiku", levels}}, nil
}
