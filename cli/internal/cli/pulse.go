package cli

import (
	"context"
	"fmt"
	"strings"
)

func (a *App) cmdPulse(ctx context.Context, args []string) error {
	fs := a.flags("pulse", "[--project <id>] [--json] [flags]")
	asJSON := fs.Bool("json", false, "print JSON")
	projectFlag := fs.String("project", "", "project id")
	apiFlag := fs.String("api-url", "", "API base URL")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return usagef("pulse takes no positional arguments")
	}
	s, err := a.projectSession(*apiFlag, *projectFlag)
	if err != nil {
		return err
	}
	pulse, err := s.client.GetFounderPulse(ctx, s.projectID)
	if err != nil {
		return err
	}
	if *asJSON {
		return a.printJSON(pulse)
	}

	w := a.Stdout
	name := strings.TrimSpace(pulse.ProjectName)
	if name == "" {
		name = s.projectID
	}
	slo := strings.ToUpper(orDash(pulse.SLOHealth))
	fmt.Fprintf(w, "Founder Daily Pulse — %s [SLO: %s]\n", name, slo)
	fmt.Fprintf(w, "  Pending approvals: %d\n", pulse.PendingApprovals)
	fmt.Fprintf(w, "  Open findings:     %d (%d high/critical)\n", pulse.OpenFindings, pulse.HighCriticalFindings)
	fmt.Fprintf(w, "  Runs (24h):        %d (%d failed)\n", pulse.Runs24h, pulse.FailedRuns24h)
	fmt.Fprintf(w, "  Active goals:      %d (%d open tasks)\n", pulse.ActiveGoals, pulse.OpenTasks)
	if pulse.OpenSavingsUSD > 0 || pulse.SavedThisMonthUSD > 0 {
		fmt.Fprintf(w, "  Cloud savings:     $%.0f/mo open · $%.0f saved this month\n", pulse.OpenSavingsUSD, pulse.SavedThisMonthUSD)
	}

	if len(pulse.Actions) > 0 {
		appBase := strings.TrimRight(s.appURL, "/")
		fmt.Fprintln(w, "\nTop recommended actions:")
		for i, act := range pulse.Actions {
			prio := strings.ToUpper(orDash(act.Priority))
			fmt.Fprintf(w, "  %d. [%s] %s — %s\n", i+1, prio, act.Label, act.Detail)
			if act.Prompt != "" {
				fmt.Fprintf(w, "     Run:  %s ask %s\n", a.Prog, shellQuote(act.Prompt))
			} else if act.Href != "" {
				href := act.Href
				if strings.HasPrefix(href, "/") && appBase != "" {
					href = appBase + href
				}
				fmt.Fprintf(w, "     Open: %s\n", href)
			}
		}
	}
	return nil
}

func (a *App) cmdSteer(ctx context.Context, args []string) error {
	fs := a.flags("steer", "<task-id> <message...> [--project <id>] [--json]")
	asJSON := fs.Bool("json", false, "print JSON")
	projectFlag := fs.String("project", "", "project id")
	apiFlag := fs.String("api-url", "", "API base URL")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() < 2 {
		return usagef("steer requires <task-id> and a non-empty <message>")
	}
	taskID := strings.TrimSpace(fs.Arg(0))
	message := strings.TrimSpace(strings.Join(fs.Args()[1:], " "))
	if taskID == "" || message == "" {
		return usagef("steer requires both <task-id> and <message>")
	}
	s, err := a.projectSession(*apiFlag, *projectFlag)
	if err != nil {
		return err
	}
	res, err := s.client.SteerCodingTask(ctx, s.projectID, taskID, message)
	if err != nil {
		return err
	}
	if *asJSON {
		return a.printJSON(res)
	}
	fmt.Fprintf(a.Stdout, "Queued steering guidance for coding task %s.\n", taskID)
	return nil
}
