package cli

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/OrchestrAIio/orchestrai/cli/internal/api"
)

type runnerPick struct{ Provider, Model, Effort string }
type localJob struct {
	ID, Lease, Prompt string
	Config            struct {
		Mode, Fallback string
		Choices        []runnerPick
	}
}
type runnerConnection struct {
	client       *api.Client
	path, secret string
}

func (r runnerConnection) post(ctx context.Context, action string, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	return r.client.JSON(ctx, api.Request{Method: http.MethodPost, Path: r.path + "/" + action, Body: body, Headers: map[string]string{"X-OrchestrAI-Runner": r.secret}}, out)
}

// Bind the pairing to this API identity and project. Only the fingerprint
// appears in the dashboard. Rotating the API key requires a new pairing.
func runnerSecret(dir string, s *session) (string, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return "", err
	}
	hash := sha256.Sum256([]byte(s.apiURL + "\x00" + s.projectID + "\x00" + s.client.APIKey))
	path := filepath.Join(dir, fmt.Sprintf("runner-%x", hash[:16]))
	var buf [32]byte
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0600)
	if errors.Is(err, os.ErrExist) {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() != 64 {
			return "", errors.New("invalid runner identity file")
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return "", err
		}
		if _, err = hex.Decode(buf[:], data); err != nil {
			return "", err
		}
		return string(data), nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	if _, err = rand.Read(buf[:]); err != nil {
		return "", err
	}
	secret := hex.EncodeToString(buf[:])
	_, err = f.WriteString(secret)
	return secret, err
}

func (a *App) runnerProviders(ctx context.Context) map[string][]localChoice {
	models := map[string][]localChoice{}
	for _, name := range []string{"codex", "agy", "claude"} {
		check, cancel := context.WithTimeout(ctx, 15*time.Second)
		choices, err := a.localModels(check, name)
		cancel()
		if err == nil {
			models[name] = choices
		} else {
			fmt.Fprintln(a.Stderr, err)
		}
	}
	return models
}

func (a *App) cmdRunner(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return usagef("runner start|status|providers")
	}
	fs := a.flags("runner", "start|status|providers [--project ID | --organization ID] [--once]")
	apiURL := fs.String("api-url", "", "OrchestrAI API URL")
	project := fs.String("project", "", "Project ID")
	org := fs.String("organization", "", "Discover current and future projects in this organization")
	once := fs.Bool("once", false, "Poll once, process at most one task and exit")
	if err := parseFlags(fs, args[1:]); err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return usagef("unexpected runner arguments")
	}
	if *org != "" {
		if args[0] != "start" || *project != "" || *once || !localModelID.MatchString(*org) {
			return usagef("use runner start --organization ID without --project or --once")
		}
		*project = "organization:" + *org
	}
	worker := *a
	worker.runnerTask = true
	if args[0] == "providers" {
		return a.printJSON(worker.runnerProviders(ctx))
	}
	if args[0] != "start" && args[0] != "status" {
		return usagef("runner start|status|providers")
	}
	s, err := a.projectSession(*apiURL, *project)
	if err != nil {
		return err
	}
	r := runnerConnection{client: s.client, path: "/api/v1/projects/" + api.PathEscape(s.projectID) + "/workflows/runner"}
	if args[0] == "status" {
		var status map[string]any
		if err := s.client.JSON(ctx, api.Request{Method: "GET", Path: r.path}, &status); err != nil {
			return err
		}
		return a.printJSON(status)
	}
	models := worker.runnerProviders(ctx)
	if len(models) == 0 {
		return errors.New("sign in to Codex, Antigravity or Claude Code before starting a runner")
	}
	r.secret, err = runnerSecret(a.Store.Dir, s)
	if err != nil {
		return err
	}
	h := sha256.Sum256([]byte(r.secret))
	if *org != "" {
		fmt.Fprintf(a.Stderr, "Runner %x for organization %s. Match this device in AI providers. Keep this process running.\n", h[:16], *org)
		return worker.runOrganization(ctx, r, *org, models)
	}
	fmt.Fprintf(a.Stderr, "Runner %x for project %s. Match this device in Automations. Keep this process running.\n", h[:16], s.projectID)
	return worker.pollProject(ctx, r, models, "", *once)
}

func (a *App) pollProject(ctx context.Context, r runnerConnection, models map[string][]localChoice, org string, once bool) error {
	for ctx.Err() == nil {
		var reply struct{ Job *localJob }
		err := r.post(ctx, "poll", map[string]any{"models": models, "organization_id": org}, &reply)
		delay := 10 * time.Second
		if err == nil && reply.Job != nil {
			err = a.processJob(ctx, r, *reply.Job)
			delay = time.Second
		}
		if once {
			return err
		}
		if err != nil {
			var e *api.APIError
			if errors.As(err, &e) && e.Status >= 400 && e.Status < 500 && e.Status != 429 && e.Status != 409 && e.Status != 408 {
				return err
			}
			fmt.Fprintln(a.Stderr, "Runner retrying:", err)
			delay = 20 * time.Second
		}
		if a.Sleep(ctx, delay) != nil {
			break
		}
	}
	return ctx.Err()
}

func quotaError(msg string) bool {
	msg = strings.ToLower(msg)
	for _, marker := range []string{"quota exceeded", "quota_exceeded", "rate limit", "rate_limit", "usage limit", "resource_exhausted", "resource exhausted", "out of credits", "http 429"} {
		if strings.Contains(msg, marker) {
			return true
		}
	}
	return false
}

type runnerDiagnostics struct{ buffer bytes.Buffer }

func (b *runnerDiagnostics) Write(data []byte) (int, error) {
	n := len(data)
	if n > 16384 {
		data = data[n-16384:]
	}
	if b.buffer.Len()+len(data) > 32768 {
		b.buffer.Reset()
	}
	_, _ = b.buffer.Write(data)
	return n, nil
}

func (a *App) processJob(ctx context.Context, r runnerConnection, job localJob) error {
	if len(job.Config.Choices) < 1 || len(job.Config.Choices) > 3 || job.ID == "" || job.Lease == "" {
		return errors.New("invalid runner job")
	}
	dir, err := os.MkdirTemp("", "orchestrai-task-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	worker := *a
	worker.Dir = dir
	task, cancel := context.WithCancel(ctx)
	defer cancel()
	lease := map[string]string{"id": job.ID, "lease": job.Lease}
	stopped := make(chan error, 1)
	go func() {
		tick := time.NewTicker(20 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-task.Done():
				stopped <- nil
				return
			case <-tick.C:
				if err := r.post(task, "renew", lease, nil); err != nil {
					if task.Err() != nil {
						stopped <- nil
						return
					}
					cancel()
					stopped <- err
					return
				}
			}
		}
	}()
	result := map[string]string{"id": job.ID, "lease": job.Lease, "status": "failed", "answer": "Local agent failed. Check the runner login and model settings."}
	for i, p := range job.Config.Choices {
		if i > 0 && job.Config.Fallback != "switch" && job.Config.Mode != "auto" {
			break
		}
		result["provider"] = p.Provider
		result["status"] = "failed"
		var out bytes.Buffer
		var diagnostics runnerDiagnostics
		worker.Stdout = &out
		worker.Stderr = &diagnostics
		err = worker.askLocal(task, p.Provider, p.Model, p.Effort, job.Prompt, false, false)
		if task.Err() != nil {
			break
		}
		if err == nil {
			answer := strings.TrimSpace(out.String())
			if len(answer) > 128<<10 {
				result["answer"] = "Local answer exceeded 128 KiB."
				break
			}
			result["answer"] = answer
			result["status"] = "completed"
			break
		}
		if !quotaError(err.Error() + " " + diagnostics.buffer.String()) {
			break
		}
		result["status"] = "quota"
	}
	cancel()
	if err := <-stopped; err != nil {
		return err
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	fmt.Fprintf(a.Stderr, "Task %s via %s: %s\n", job.ID, result["provider"], result["status"])
	return r.post(ctx, "finish", result, nil)
}

// Use a different secret for each organization and CLI login. The server
// still validates each project request, including after a project transfer.
func (a *App) runOrganization(ctx context.Context, base runnerConnection, org string, models map[string][]localChoice) error {
	type result struct {
		id  string
		err error
	}
	finished := make(chan result)
	active := map[string]context.CancelFunc{}
	defer func() {
		for _, cancel := range active {
			cancel()
		}
	}()
	refresh := time.NewTimer(0)
	defer refresh.Stop()
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case done := <-finished:
			active[done.id]()
			delete(active, done.id)
			if done.err != nil && !errors.Is(done.err, context.Canceled) {
				fmt.Fprintf(a.Stderr, "Project %s runner paused: %v\n", done.id, done.err)
			}
		case <-refresh.C:
			projects, err := base.client.ListOrganizationProjects(ctx, org)
			refresh.Reset(time.Minute)
			if err != nil {
				var apiErr *api.APIError
				if errors.As(err, &apiErr) && (apiErr.Status == 401 || apiErr.Status == 403) {
					return err
				}
				fmt.Fprintln(a.Stderr, "Project discovery retrying:", err)
				continue
			}
			found := map[string]bool{}
			for _, p := range projects {
				if p.OrganizationID != org || !localModelID.MatchString(p.ID) || p.Status == "archived" || p.Status == "deleted" {
					continue
				}
				found[p.ID] = true
				if active[p.ID] != nil {
					continue
				}
				sub, cancel := context.WithCancel(ctx)
				active[p.ID] = cancel
				r := base
				r.path = "/api/v1/projects/" + api.PathEscape(p.ID) + "/workflows/runner"
				go func(id string) {
					err := a.pollProject(sub, r, models, org, false)
					select {
					case finished <- result{id, err}:
					case <-ctx.Done():
					}
				}(p.ID)
			}
			for id, cancel := range active {
				if !found[id] {
					cancel()
				}
			}
		}
	}
}
