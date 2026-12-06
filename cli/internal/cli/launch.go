package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/OrchestrAIio/orchestrai/cli/internal/api"
)

func (a *App) cmdLaunch(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return a.cmdLaunchList(ctx, nil)
	}
	switch args[0] {
	case "list", "ls":
		return a.cmdLaunchList(ctx, args[1:])
	case "create", "new":
		return a.cmdLaunchCreate(ctx, args[1:])
	case "export":
		return a.cmdLaunchExport(ctx, args[1:])
	default:
		return usagef("launch subcommand must be list, create, or export (got %q)", args[0])
	}
}

func (a *App) cmdLaunchList(ctx context.Context, args []string) error {
	fs := a.flags("launch list", "[--project <id>] [--json]")
	asJSON := fs.Bool("json", false, "print JSON")
	projectFlag := fs.String("project", "", "project id")
	apiFlag := fs.String("api-url", "", "API base URL")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	s, err := a.projectSession(*apiFlag, *projectFlag)
	if err != nil {
		return err
	}
	list, err := s.client.ListLaunchCampaigns(ctx, s.projectID)
	if err != nil {
		return err
	}
	if *asJSON {
		return a.printJSON(list)
	}
	if len(list) == 0 {
		fmt.Fprintf(a.Stdout, "No launch campaigns yet. Create one with: %s launch create --type software --title \"v1.0 Launch\"\n", a.Prog)
		return nil
	}
	for _, c := range list {
		fmt.Fprintf(a.Stdout, "%-18s  %-10s  %-18s  %d assets  %s\n", c.ID, c.StartupType, c.Status, c.AssetCount, c.Title)
	}
	return nil
}

func (a *App) cmdLaunchCreate(ctx context.Context, args []string) error {
	fs := a.flags("launch create", "--title <title> [--type software|hardware|hybrid_iot|mobile|service] [--summary <text>] [--milestone <ref>] [--project <id>] [--json]")
	title := fs.String("title", "", "launch campaign title")
	startupType := fs.String("type", "software", "startup type (software|hardware|hybrid_iot|mobile|service)")
	summary := fs.String("summary", "", "concise release summary")
	milestone := fs.String("milestone", "", "PR, tag, or hardware rev")
	hook := fs.String("hook", "", "opening hook card text")
	asJSON := fs.Bool("json", false, "print JSON")
	projectFlag := fs.String("project", "", "project id")
	apiFlag := fs.String("api-url", "", "API base URL")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if strings.TrimSpace(*title) == "" {
		return usagef("launch create requires --title")
	}
	s, err := a.projectSession(*apiFlag, *projectFlag)
	if err != nil {
		return err
	}
	created, err := s.client.CreateLaunchCampaign(ctx, s.projectID, api.CreateLaunchCampaignInput{
		Title:        strings.TrimSpace(*title),
		StartupType:  strings.TrimSpace(*startupType),
		Summary:      strings.TrimSpace(*summary),
		MilestoneRef: strings.TrimSpace(*milestone),
		HookText:     strings.TrimSpace(*hook),
	})
	if err != nil {
		return err
	}
	if *asJSON {
		return a.printJSON(created)
	}
	fmt.Fprintf(a.Stdout, "Created launch campaign %s (%s) — %s\n", created.ID, created.StartupType, created.Title)
	fmt.Fprintf(a.Stdout, "Export Remotion cuts.json with: %s launch export %s\n", a.Prog, created.ID)
	return nil
}

func (a *App) cmdLaunchExport(ctx context.Context, args []string) error {
	fs := a.flags("launch export", "<campaign-id> [--out <path>] [--project <id>]")
	outPath := fs.String("out", "", "write Remotion cuts.json array to file instead of stdout")
	projectFlag := fs.String("project", "", "project id")
	apiFlag := fs.String("api-url", "", "API base URL")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return usagef("launch export requires <campaign-id>")
	}
	campaignID := strings.TrimSpace(fs.Arg(0))
	s, err := a.projectSession(*apiFlag, *projectFlag)
	if err != nil {
		return err
	}
	exported, err := s.client.ExportRemotionCut(ctx, s.projectID, campaignID)
	if err != nil {
		return err
	}
	var pretty []byte
	var parsed any
	if err := json.Unmarshal(exported.RemotionArray, &parsed); err == nil {
		pretty, _ = json.MarshalIndent(parsed, "", "  ")
	} else {
		pretty = exported.RemotionArray
	}
	pretty = append(pretty, '\n')
	if strings.TrimSpace(*outPath) != "" {
		if err := os.WriteFile(strings.TrimSpace(*outPath), pretty, 0o644); err != nil {
			return fmt.Errorf("write %s: %w", *outPath, err)
		}
		fmt.Fprintf(a.Stdout, "Wrote Remotion cuts.json to %s\n", strings.TrimSpace(*outPath))
		return nil
	}
	_, err = a.Stdout.Write(pretty)
	return err
}
