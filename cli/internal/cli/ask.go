package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/coder/websocket"
)

const (
	maxAskAttachFiles     = 5
	maxAskAttachFileBytes = 128 * 1024
	maxAskReplyBytes      = 10 << 20 // 10 MiB cap on streamed assistant reply
)

const envAllowCrossOriginWS = "ORCHESTRAI_ALLOW_CROSS_ORIGIN_WS"

type stringSliceFlag []string

func (s *stringSliceFlag) String() string { return strings.Join(*s, ",") }
func (s *stringSliceFlag) Set(v string) error {
	v = strings.TrimSpace(v)
	if v != "" {
		*s = append(*s, v)
	}
	return nil
}

func (a *App) buildAskPromptWithFiles(question string, files []string) (string, error) {
	if len(files) == 0 {
		return question, nil
	}
	if len(files) > maxAskAttachFiles {
		return "", usagef("at most %d --file attachments are supported per ask", maxAskAttachFiles)
	}
	var b strings.Builder
	b.WriteString(question)
	for _, raw := range files {
		p := raw
		if !filepath.IsAbs(p) && a.Dir != "" {
			p = filepath.Join(a.Dir, p)
		}
		info, err := os.Lstat(p)
		if err != nil {
			return "", fmt.Errorf("read --file %q: %w", raw, err)
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return "", usagef("--file %q is a symlink; pass a regular file", raw)
		}
		if info.IsDir() {
			return "", usagef("--file %q is a directory; pass a file path", raw)
		}
		if !info.Mode().IsRegular() {
			return "", usagef("--file %q is not a regular file", raw)
		}
		if info.Size() > maxAskAttachFileBytes {
			return "", usagef("--file %q is %d bytes (limit %d bytes)", raw, info.Size(), maxAskAttachFileBytes)
		}
		f, err := os.Open(p)
		if err != nil {
			return "", fmt.Errorf("read --file %q: %w", raw, err)
		}
		data, rerr := io.ReadAll(io.LimitReader(f, maxAskAttachFileBytes+1))
		f.Close()
		if rerr != nil {
			return "", fmt.Errorf("read --file %q: %w", raw, rerr)
		}
		if len(data) > maxAskAttachFileBytes {
			return "", usagef("--file %q exceeds limit of %d bytes", raw, maxAskAttachFileBytes)
		}
		b.WriteString("\n\n<attached_file path=\"")
		b.WriteString(filepath.ToSlash(raw))
		b.WriteString("\">\n")
		b.Write(data)
		if len(data) > 0 && data[len(data)-1] != '\n' {
			b.WriteByte('\n')
		}
		b.WriteString("</attached_file>")
	}
	return b.String(), nil
}

// wsMessage is backend-go's WebSocketMessage envelope.
type wsMessage struct {
	Type  string          `json:"type"`
	RunID string          `json:"run_id"`
	Data  json.RawMessage `json:"data"`
}

type tokenData struct {
	RunID  string `json:"run_id"`
	Delta  string `json:"delta"`
	Tokens struct {
		Delta        string `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"tokens"`
	FinishReason string `json:"finish_reason"`
}

type statusData struct {
	RunID          string         `json:"run_id"`
	Status         string         `json:"status"`
	Decision       string         `json:"decision"`
	Message        string         `json:"message"`
	Error          string         `json:"error"`
	ConversationID string         `json:"conversation_id"`
	Interaction    map[string]any `json:"interaction"`
	Metadata       map[string]any `json:"metadata"`
}

// wsURLFor derives ws(s)://host/ws from the API URL.
func wsURLFor(apiURL string) (string, error) {
	apiParsed, err := url.Parse(apiURL)
	if err != nil {
		return "", err
	}
	if v := strings.TrimSpace(os.Getenv(EnvWSURL)); v != "" {
		u, err := url.Parse(v)
		if err != nil || u.Host == "" {
			return "", fmt.Errorf("invalid %s: %q", EnvWSURL, v)
		}
		host := strings.ToLower(u.Hostname())
		isLoopback := host == "localhost" || host == "127.0.0.1" || host == "::1"
		if u.Scheme != "wss" && !(u.Scheme == "ws" && isLoopback) {
			return "", fmt.Errorf("%s must use wss:// (ws:// allowed only for localhost)", EnvWSURL)
		}
		allowCross := os.Getenv(envAllowCrossOriginWS)
		allowCrossOrigin := allowCross == "1" || strings.EqualFold(allowCross, "true")
		if !allowCrossOrigin && !strings.EqualFold(u.Hostname(), apiParsed.Hostname()) {
			return "", fmt.Errorf("%s host %q does not match API host %q (set %s=1 to opt in)", EnvWSURL, u.Hostname(), apiParsed.Hostname(), envAllowCrossOriginWS)
		}
		u.Path = strings.TrimRight(u.Path, "/")
		return u.String(), nil
	}
	u := *apiParsed
	switch u.Scheme {
	case "https":
		u.Scheme = "wss"
	case "http":
		u.Scheme = "ws"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/ws"
	return u.String(), nil
}

func (a *App) cmdAsk(ctx context.Context, args []string) error {
	fs := a.flags("ask", `"<question>" [--conversation <id>] [--file <path>...] [--json] [flags]`)
	local := fs.String("local", "", "use the signed-in codex, agy or claude CLI for a local question")
	model := fs.String("model", "", "one-turn hosted catalog ID or local CLI model ID")
	effort := fs.String("effort", "", "one-turn reasoning effort supported by the selected model")
	list := fs.Bool("list-models", false, "show available model IDs and supported reasoning efforts")
	conv := fs.String("conversation", "", "continue this conversation (default: start a new one)")
	timeout := fs.Duration("timeout", 10*time.Minute, "give up waiting for the reply after this long")
	projectFlag := fs.String("project", "", "team space id")
	apiFlag := fs.String("api-url", "", "API base URL")
	jsonOut := fs.Bool("json", false, "emit a single JSON object instead of streaming tokens")
	var files stringSliceFlag
	fs.Var(&files, "file", "attach a local file as context (repeatable, max 5 files, 128 KB each)")
	fs.Var(&files, "f", "shorthand for --file")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, *timeout)
	defer cancel()
	if *local != "" && (*conv != "" || *projectFlag != "" || *apiFlag != "") {
		return usagef("--local cannot be combined with hosted conversation, project or API flags")
	}
	if *local == "" && *effort != "" && *model == "" {
		return usagef("hosted --effort requires --model")
	}
	if *list && (len(fs.Args()) != 0 || len(files) != 0 || *model != "" || *effort != "") {
		return usagef("--list-models takes no question, files or model")
	}
	question := strings.TrimSpace(strings.Join(fs.Args(), " "))
	if question == "-" {
		data, err := io.ReadAll(io.LimitReader(a.Stdin, 1<<20))
		if err != nil {
			return err
		}
		question = strings.TrimSpace(string(data))
	}
	if question == "" && !*list {
		return usagef(`ask needs a question, e.g. %s ask "why is the deploy failing?"`, a.Prog)
	}
	prompt, err := a.buildAskPromptWithFiles(question, files)
	if err != nil {
		return err
	}
	if *local != "" {
		return a.askLocal(ctx, *local, *model, *effort, prompt, *jsonOut, *list)
	}
	s, err := a.projectSession(*apiFlag, *projectFlag)
	if err != nil {
		return err
	}
	if *list || *model != "" {
		catalog, err := s.client.ChatModels(ctx, s.projectID)
		if err != nil {
			return err
		}
		found := false
		for _, m := range catalog.Models {
			if !m.Allowed {
				continue
			}
			if *list && !*jsonOut {
				fmt.Fprintf(a.Stdout, "%s\t%s\t%s\n", m.ID, m.Multiplier, strings.Join(m.Efforts, ","))
			}
			if m.ID == *model {
				if *effort != "" && !slices.Contains(m.Efforts, *effort) {
					return usagef("unsupported effort for %s, see ask --list-models", m.ID)
				}
				found = true
			}
		}
		if *list {
			if *jsonOut {
				return a.printJSON(catalog)
			}
			return nil
		}
		if !catalog.PerMessage {
			return errors.New("server does not support per-message models yet")
		}
		if !found {
			return usagef("unknown or unavailable model, see ask --list-models")
		}
	}

	// Connect the stream before sending so no token is missed.
	ticket, err := s.client.WSTicket(ctx)
	if err != nil {
		return err
	}
	base, err := wsURLFor(s.apiURL)
	if err != nil {
		return err
	}
	wsParsed, err := url.Parse(base)
	if err != nil {
		return err
	}
	q := wsParsed.Query()
	q.Set("project_id", s.projectID)
	q.Set("ticket", ticket)
	wsParsed.RawQuery = q.Encode()
	dialOpts := &websocket.DialOptions{}
	if a.HTTP != nil {
		// The stream is long-lived: keep the transport, drop the timeout.
		hc := *a.HTTP
		hc.Timeout = 0
		dialOpts.HTTPClient = &hc
	}
	conn, _, err := websocket.Dial(ctx, wsParsed.String(), dialOpts)
	if err != nil {
		// Redact both raw and URL-encoded forms of the single-use ticket from any dial error output.
		msg := err.Error()
		if ticket != "" {
			if escaped := url.QueryEscape(ticket); escaped != ticket {
				msg = strings.ReplaceAll(msg, escaped, "[REDACTED]")
			}
			msg = strings.ReplaceAll(msg, ticket, "[REDACTED]")
		}
		return fmt.Errorf("connect to the live stream: %s", msg)
	}
	defer conn.CloseNow()
	conn.SetReadLimit(4 << 20)

	conversationID := *conv
	var history []map[string]string
	if conversationID == "" {
		title := question
		if r := []rune(title); len(r) > 60 {
			title = string(r[:59]) + "…"
		}
		c, err := s.client.CreateConversation(ctx, s.projectID, title)
		if err != nil {
			return err
		}
		conversationID = c.ID
	} else {
		msgs, err := s.client.ListMessages(ctx, s.projectID, conversationID)
		if err != nil {
			return err
		}
		for _, m := range msgs {
			if (m.Role == "user" || m.Role == "assistant") && m.Content != "" {
				history = append(history, map[string]string{"role": m.Role, "content": m.Content})
			}
		}
		if len(history) > 20 {
			history = history[len(history)-20:]
		}
	}
	if _, err := s.client.AddMessage(ctx, s.projectID, conversationID, "user", prompt); err != nil && !*jsonOut {
		fmt.Fprintf(a.Stderr, "Warning: could not save your message to the conversation (%v)\n", err)
	}
	if err := s.client.SendChat(ctx, s.projectID, conversationID, prompt, *model, *effort, history); err != nil {
		return err
	}

	reply, outcome, err := a.streamReply(ctx, conn, conversationID, *jsonOut)
	if reply != "" && !errors.Is(err, context.Canceled) {
		if !*jsonOut && !strings.HasSuffix(reply, "\n") {
			fmt.Fprintln(a.Stdout)
		}
		// Persist the assistant turn like the web chat does (best effort).
		saveCtx, saveCancel := context.WithTimeout(context.Background(), 15*time.Second)
		if _, serr := s.client.AddMessage(saveCtx, s.projectID, conversationID, "assistant", reply); serr != nil && !*jsonOut {
			fmt.Fprintf(a.Stderr, "Warning: could not save the reply to the conversation (%v)\n", serr)
		}
		saveCancel()
	}
	if *jsonOut {
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				return &exitError{code: ExitAPI, err: fmt.Errorf("no complete reply within %s; the agent may still be working — see %s", *timeout, s.appURL)}
			}
			return err
		}
		if perr := a.printJSON(map[string]any{
			"conversation_id": conversationID,
			"reply":           degradeVisuals(reply, false),
			"outcome":         outcome,
		}); perr != nil {
			return perr
		}
		if outcome == "failed" {
			return silentExit(ExitRemoteRun)
		}
		return nil
	}
	fmt.Fprintf(a.Stderr, "\nConversation %s — continue with `%s ask --conversation %s \"…\"`\n", conversationID, a.Prog, conversationID)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return &exitError{code: ExitAPI, err: fmt.Errorf("no complete reply within %s; the agent may still be working — see %s", *timeout, s.appURL)}
		}
		return err
	}
	switch outcome {
	case "failed":
		return silentExit(ExitRemoteRun)
	case "approval":
		fmt.Fprintf(a.Stderr, "The agent is waiting for approval. Review it at %s.\n", s.appURL)
	}
	return nil
}

// streamReply prints tokens for the conversation (and runs it spawns)
// until the reply finishes. outcome is "done", "clarification",
// "approval" or "failed". When quiet is true (--json), stdout/stderr
// streaming output is suppressed and only the accumulated reply is returned.
func (a *App) streamReply(ctx context.Context, conn *websocket.Conn, conversationID string, quiet bool) (string, string, error) {
	known := map[string]bool{conversationID: true}
	// reply keeps the text as sent (it is saved to the conversation, where the
	// web app draws its charts); the terminal gets each chart as a text table.
	var reply strings.Builder
	shown := &visualTextFilter{emit: func(s string) {
		if !quiet {
			fmt.Fprint(a.Stdout, s)
		}
	}}
	defer shown.Flush()
	for {
		_, data, err := conn.Read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return reply.String(), "", ctx.Err()
			}
			return reply.String(), "", fmt.Errorf("live stream closed: %w", err)
		}
		var msg wsMessage
		if json.Unmarshal(data, &msg) != nil {
			continue
		}
		switch msg.Type {
		case "tokens":
			var td tokenData
			if json.Unmarshal(msg.Data, &td) != nil {
				continue
			}
			runID := td.RunID
			if runID == "" {
				runID = msg.RunID
			}
			if !known[runID] {
				continue
			}
			delta := td.Tokens.Delta
			if delta == "" {
				delta = td.Delta
			}
			if delta != "" {
				if reply.Len()+len(delta) > maxAskReplyBytes {
					remaining := maxAskReplyBytes - reply.Len()
					if remaining > 0 {
						chunk := delta[:remaining]
						reply.WriteString(chunk)
						shown.Write(chunk)
					}
					return reply.String(), "", fmt.Errorf("live stream reply exceeded %d-byte safety limit", maxAskReplyBytes)
				}
				reply.WriteString(delta)
				shown.Write(delta)
			}
			fin := td.Tokens.FinishReason
			if fin == "" {
				fin = td.FinishReason
			}
			if fin != "" && fin != "tool_calls" && runID == conversationID {
				return reply.String(), "done", nil
			}
		case "agent_status", "agent_decision":
			var sd statusData
			if json.Unmarshal(msg.Data, &sd) != nil {
				continue
			}
			runID := sd.RunID
			if runID == "" {
				runID = msg.RunID
			}
			convOf := sd.ConversationID
			if convOf == "" && sd.Metadata != nil {
				convOf, _ = sd.Metadata["conversation_id"].(string)
			}
			if !known[runID] {
				if convOf != conversationID {
					continue
				}
				known[runID] = true
				if !quiet {
					fmt.Fprintf(a.Stderr, "[agent started run %s]\n", runID)
				}
			}
			status := strings.ToLower(sd.Status)
			switch status {
			case "clarification":
				if !quiet {
					a.printClarification(sd)
				}
				return reply.String(), "clarification", nil
			case "pending_confirmation", "awaiting_approval", "approval_required", "waiting_approval":
				return reply.String(), "approval", nil
			case "failed", "error", "cancelled", "canceled":
				msgText := sd.Error
				if msgText == "" {
					msgText = sd.Message
				}
				if msgText != "" && !quiet {
					fmt.Fprintf(a.Stderr, "\nThe agent run %s: %s\n", status, msgText)
				}
				return reply.String(), "failed", nil
			case "completed", "succeeded":
				if runID != conversationID || reply.Len() > 0 {
					return reply.String(), "done", nil
				}
			}
		case "approval_required":
			var sd statusData
			if json.Unmarshal(msg.Data, &sd) == nil && known[sd.RunID] {
				return reply.String(), "approval", nil
			}
		case "error":
			var e struct {
				Message string `json:"message"`
			}
			if json.Unmarshal(msg.Data, &e) == nil && e.Message != "" {
				return reply.String(), "", fmt.Errorf("live stream error: %s", e.Message)
			}
		}
	}
}

func (a *App) printClarification(sd statusData) {
	inter := sd.Interaction
	if inter == nil && sd.Metadata != nil {
		inter, _ = sd.Metadata["interaction"].(map[string]any)
	}
	question := sd.Message
	for _, k := range []string{"question", "prompt", "message", "title"} {
		if v, ok := inter[k].(string); ok && v != "" {
			question = v
			break
		}
	}
	if question != "" {
		fmt.Fprintf(a.Stdout, "\nThe agent needs more information: %s\n", question)
	}
	for _, k := range []string{"options", "choices"} {
		opts, ok := inter[k].([]any)
		if !ok {
			continue
		}
		for i, o := range opts {
			label := fmt.Sprint(o)
			if m, ok := o.(map[string]any); ok {
				for _, lk := range []string{"label", "title", "value"} {
					if v, ok := m[lk].(string); ok && v != "" {
						label = v
						break
					}
				}
			}
			fmt.Fprintf(a.Stdout, "  %d) %s\n", i+1, label)
		}
	}
}
