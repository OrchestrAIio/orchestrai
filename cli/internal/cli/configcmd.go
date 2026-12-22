package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/OrchestrAIio/orchestrai/cli/internal/project"
	"github.com/OrchestrAIio/orchestrai/cli/internal/repoconfig"
)

// configCheckResult is the --json shape of `config check`.
type configCheckResult struct {
	File      string             `json:"file"`
	Present   bool               `json:"present"`
	Valid     bool               `json:"valid"`
	Error     string             `json:"error,omitempty"`
	Warnings  []string           `json:"warnings"`
	Config    *repoconfig.Config `json:"config,omitempty"`
	Path      string             `json:"path,omitempty"`
	Protected *bool              `json:"path_protected,omitempty"`
}

func (a *App) cmdConfig(_ context.Context, args []string) error {
	fs := a.flags("config", "check [file] [--path <file>] [--strict] [--json]")
	asJSON := fs.Bool("json", false, "print JSON")
	strict := fs.Bool("strict", false, "exit 1 when the file has warnings (unknown keys)")
	path := fs.String("path", "", "also say whether the coding agent may change this repository path")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() == 0 || fs.Arg(0) != "check" {
		return usagef("config needs a subcommand: check")
	}
	if fs.NArg() > 2 {
		return usagef("config check accepts at most one file")
	}
	file := fs.Arg(1)
	named := file != ""
	if !named {
		root, _, err := project.FindRoot(a.Dir)
		if err != nil {
			return err
		}
		file = filepath.Join(root, repoconfig.FileName)
	} else if !filepath.IsAbs(file) {
		file = filepath.Join(a.Dir, file)
	}

	res := configCheckResult{File: file, Warnings: []string{}}
	raw, err := readRepoConfig(file)
	if errors.Is(err, os.ErrNotExist) && !named {
		// The file is optional: a repository without one is fine.
		res.Valid = true
		if *asJSON {
			return a.printJSON(res)
		}
		fmt.Fprintf(a.Stdout, "No %s in this repository; detected settings apply.\n", repoconfig.FileName)
		return nil
	}
	if errors.Is(err, os.ErrNotExist) {
		return err
	}
	res.Present = true
	if err == nil {
		res.Config, err = repoconfig.Parse(raw)
	}
	if err != nil {
		res.Error = err.Error()
	} else {
		res.Valid = true
		res.Warnings = append(res.Warnings, res.Config.Warnings...)
		if *path != "" {
			res.Path = repoPath(*path)
			covered := pathProtected(res.Config, res.Path)
			res.Protected = &covered
		}
	}
	if *asJSON {
		if err := a.printJSON(res); err != nil {
			return err
		}
	} else {
		printConfigCheck(a.Stdout, &res)
	}
	if !res.Valid {
		return silentExit(ExitRefused)
	}
	if *strict && len(res.Warnings) > 0 {
		return silentExit(ExitOutOfSync)
	}
	return nil
}

// readRepoConfig reads the file under the limits the worker applies to the
// committed one: a regular file (not a symlink) of bounded size.
func readRepoConfig(file string) ([]byte, error) {
	info, err := os.Lstat(file)
	if err != nil {
		return nil, err
	}
	if info.Mode()&fs.ModeType != 0 {
		return nil, errors.New("it is not a regular file")
	}
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, repoconfig.MaxFileBytes+1))
}

func repoPath(p string) string {
	return strings.TrimPrefix(filepath.ToSlash(filepath.Clean("/"+p)), "/")
}

// pathProtected mirrors RepoConfig.protects in the worker: a file that
// protects anything also protects itself.
func pathProtected(c *repoconfig.Config, path string) bool {
	if len(c.ProtectedPaths) > 0 && path == repoconfig.FileName {
		return true
	}
	for _, pattern := range c.ProtectedPaths {
		if repoconfig.PathMatches(pattern, path) {
			return true
		}
	}
	return false
}

func printConfigCheck(w io.Writer, res *configCheckResult) {
	if !res.Valid {
		fmt.Fprintf(w, "%s is not valid: %s.\nUntil it is fixed the whole file is ignored and detected settings apply.\n", res.File, res.Error)
		return
	}
	fmt.Fprintf(w, "%s is valid.\n", res.File)
	c := res.Config
	for _, name := range repoconfig.CommandNames {
		if cmd := c.Commands[name]; cmd != "" {
			fmt.Fprintf(w, "  %-9s %s\n", name, cmd)
		}
	}
	if c.DeployTarget != "" {
		fmt.Fprintf(w, "  %-9s %s\n", "deploy", c.DeployTarget)
	}
	switch {
	case c.PreviewEnabled != nil && !*c.PreviewEnabled:
		fmt.Fprintf(w, "  %-9s off\n", "preview")
	case c.PreviewPort != 0:
		fmt.Fprintf(w, "  %-9s port %d\n", "preview", c.PreviewPort)
	}
	if len(c.ProtectedPaths) > 0 {
		fmt.Fprintf(w, "  %-9s %s\n", "protected", strings.Join(c.ProtectedPaths, ", "))
	}
	if len(c.Notes) > 0 {
		fmt.Fprintf(w, "  %-9s %d\n", "notes", len(c.Notes))
	}
	if res.Protected != nil {
		verdict := "may be changed by the coding agent"
		if *res.Protected {
			verdict = "is protected"
		}
		fmt.Fprintf(w, "%s %s.\n", res.Path, verdict)
	}
	for _, warning := range res.Warnings {
		fmt.Fprintf(w, "Warning: %s.\n", warning)
	}
}
