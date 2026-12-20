package project

import (
	"bufio"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// RepoIdentity names the repository at root for sync reports (the Free plan
// counts distinct synced repos per team space): the normalized URL of the
// "origin" remote (else the first remote), or the repo root's directory name
// when there is no remote. Credentials in remote URLs are never included.
func RepoIdentity(root string) string {
	if url := originURL(root); url != "" {
		if n := NormalizeRemoteURL(url); n != "" {
			return n
		}
	}
	return filepath.Base(filepath.Clean(root))
}

var scpLike = regexp.MustCompile(`^(?:[^@/]+@)?([^:/]+):(.+)$`)

// NormalizeRemoteURL turns https://user:tok@GitHub.com/a/b.git,
// git@github.com:a/b.git and ssh://git@github.com:22/a/b into
// "github.com/a/b". Local paths and file:// URLs return "".
func NormalizeRemoteURL(raw string) string {
	u := strings.TrimSpace(raw)
	if u == "" || strings.HasPrefix(u, "file://") || strings.HasPrefix(u, "/") || strings.HasPrefix(u, ".") {
		return ""
	}
	var host, path string
	if i := strings.Index(u, "://"); i >= 0 {
		rest := u[i+3:]
		if at := strings.LastIndex(strings.SplitN(rest, "/", 2)[0], "@"); at >= 0 {
			rest = rest[at+1:]
		}
		host, path, _ = strings.Cut(rest, "/")
		if h, _, ok := strings.Cut(host, ":"); ok {
			host = h // drop the port
		}
	} else if m := scpLike.FindStringSubmatch(u); m != nil {
		host, path = m[1], m[2]
	} else {
		return ""
	}
	host = strings.ToLower(host)
	path = strings.Trim(strings.TrimSuffix(strings.Trim(path, "/"), ".git"), "/")
	if host == "" || path == "" {
		return ""
	}
	return host + "/" + path
}

const (
	maxGitPointerBytes = 4096
	maxGitConfigBytes  = 256 * 1024
)

func readRegularBounded(p string, limit int64) ([]byte, bool) {
	fi, err := os.Lstat(p)
	if err != nil || fi.Mode()&fs.ModeSymlink != 0 || !fi.Mode().IsRegular() {
		return nil, false
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, false
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, false
	}
	return data, true
}

func isWithinDir(parent, target string) bool {
	rel, err := filepath.Rel(parent, target)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func isExpectedGitDir(rootAbs, gitdir string) bool {
	if isWithinDir(rootAbs, gitdir) {
		return true
	}
	// Legitimate external gitdir pointers live under a parent repo's
	// .git/worktrees/<name> or .git/modules/<name> (or a bare *.git dir).
	parts := strings.Split(filepath.ToSlash(filepath.Clean(gitdir)), "/")
	for i := 0; i < len(parts)-2; i++ {
		if (parts[i] == ".git" || strings.HasSuffix(parts[i], ".git")) &&
			(parts[i+1] == "worktrees" || parts[i+1] == "modules") {
			return true
		}
	}
	return false
}

// gitConfigPath finds the repo's config, following safe worktree .git files
// while rejecting symlinks and unexpected external gitdir/commondir escapes.
func gitConfigPath(root string) string {
	rootAbs, err := filepath.Abs(root)
	if err != nil {
		return ""
	}
	dotgit := filepath.Join(rootAbs, ".git")
	info, err := os.Lstat(dotgit)
	if err != nil || info.Mode()&fs.ModeSymlink != 0 {
		return ""
	}
	if info.IsDir() {
		cfg := filepath.Join(dotgit, "config")
		if cfi, cerr := os.Lstat(cfg); cerr == nil && cfi.Mode()&fs.ModeSymlink == 0 && cfi.Mode().IsRegular() {
			return cfg
		}
		return ""
	}
	if !info.Mode().IsRegular() {
		return ""
	}
	data, ok := readRegularBounded(dotgit, maxGitPointerBytes)
	if !ok {
		return ""
	}
	firstLine, _, _ := strings.Cut(strings.TrimSpace(string(data)), "\n")
	gitdir, ok := strings.CutPrefix(strings.TrimSpace(firstLine), "gitdir:")
	if !ok {
		return ""
	}
	gitdir = strings.TrimSpace(gitdir)
	if gitdir == "" || strings.ContainsRune(gitdir, 0) {
		return ""
	}
	if !filepath.IsAbs(gitdir) {
		gitdir = filepath.Join(rootAbs, gitdir)
	}
	gitdir = filepath.Clean(gitdir)
	if !isExpectedGitDir(rootAbs, gitdir) {
		return ""
	}
	if gfi, gerr := os.Lstat(gitdir); gerr != nil || gfi.Mode()&fs.ModeSymlink != 0 || !gfi.IsDir() {
		return ""
	}
	targetDir := gitdir
	if common, cok := readRegularBounded(filepath.Join(gitdir, "commondir"), maxGitPointerBytes); cok {
		c := strings.TrimSpace(string(common))
		if c == "" || filepath.IsAbs(c) || strings.ContainsRune(c, 0) {
			return ""
		}
		resolved := filepath.Clean(filepath.Join(gitdir, c))
		// commondir must point upward to an enclosing .git directory (never escape sideways).
		if !isWithinDir(resolved, gitdir) {
			return ""
		}
		base := filepath.Base(resolved)
		if base != ".git" && !strings.HasSuffix(base, ".git") && !isWithinDir(rootAbs, resolved) {
			return ""
		}
		if cfi, cerr := os.Lstat(resolved); cerr != nil || cfi.Mode()&fs.ModeSymlink != 0 || !cfi.IsDir() {
			return ""
		}
		targetDir = resolved
	}
	cfg := filepath.Join(targetDir, "config")
	if cfi, cerr := os.Lstat(cfg); cerr != nil || cfi.Mode()&fs.ModeSymlink != 0 || !cfi.Mode().IsRegular() {
		return ""
	}
	return cfg
}

// originURL reads [remote "origin"] url (or the first remote's url).
func originURL(root string) string {
	path := gitConfigPath(root)
	if path == "" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	var section, first, origin string
	sc := bufio.NewScanner(io.LimitReader(f, maxGitConfigBytes))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") {
			section = line
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.TrimSpace(k) != "url" || !strings.HasPrefix(section, `[remote "`) {
			continue
		}
		v = strings.TrimSpace(v)
		if first == "" {
			first = v
		}
		if section == `[remote "origin"]` {
			origin = v
		}
	}
	if origin != "" {
		return origin
	}
	return first
}
