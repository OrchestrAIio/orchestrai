// Package project handles the committable repo binding .orchestrai/config.json.
package project

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

// Dir is the per-repo directory holding config.json and manifest.json.
const Dir = ".orchestrai"

// Config is .orchestrai/config.json. It never contains secrets.
type Config struct {
	ProjectID string   `json:"project_id"`
	APIURL    string   `json:"api_url,omitempty"`
	AppURL    string   `json:"app_url,omitempty"`
	OrgID     string   `json:"org_id,omitempty"`
	Tools     []string `json:"tools,omitempty"`
}

// ErrNotInitialized means no .orchestrai/config.json was found.
var ErrNotInitialized = errors.New("this repository is not bound to an OrchestrAI team space; run `orchestrai init`")

// ConfigPath returns root/.orchestrai/config.json.
func ConfigPath(root string) string { return filepath.Join(root, Dir, "config.json") }

// FindRoot walks up from start looking for .orchestrai/config.json and .git
// at each level, stopping at the first .git boundary if no .orchestrai/config.json
// was found at or below it. Without either it returns start.
func FindRoot(start string) (root string, bound bool, err error) {
	abs, err := filepath.Abs(start)
	if err != nil {
		return "", false, err
	}
	for d := abs; ; {
		dirPath := filepath.Join(d, Dir)
		if dfi, derr := os.Lstat(dirPath); derr == nil {
			if dfi.Mode()&fs.ModeSymlink != 0 {
				return "", false, fmt.Errorf("refusing to use %s: is a symlink", dirPath)
			}
			if dfi.IsDir() {
				cfgPath := ConfigPath(d)
				if cfi, cerr := os.Lstat(cfgPath); cerr == nil {
					if cfi.Mode()&fs.ModeSymlink != 0 {
						return "", false, fmt.Errorf("refusing to use %s: is a symlink", cfgPath)
					}
					if cfi.Mode().IsRegular() {
						return d, true, nil
					}
				}
			}
		}
		if _, gerr := os.Lstat(filepath.Join(d, ".git")); gerr == nil {
			return d, false, nil
		}
		parent := filepath.Dir(d)
		if parent == d {
			break
		}
		d = parent
	}
	return abs, false, nil
}

func checkDirNoSymlink(dirPath string) (exists bool, err error) {
	fi, err := os.Lstat(dirPath)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		return true, fmt.Errorf("refusing to use %s: is a symlink", dirPath)
	}
	if !fi.IsDir() {
		return true, fmt.Errorf("refusing to use %s: is not a directory", dirPath)
	}
	return true, nil
}

func checkFileNoSymlink(filePath string) (exists bool, err error) {
	fi, err := os.Lstat(filePath)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		return true, fmt.Errorf("refusing to use %s: is a symlink", filePath)
	}
	if !fi.Mode().IsRegular() {
		return true, fmt.Errorf("refusing to use %s: is not a regular file", filePath)
	}
	return true, nil
}

// Load reads root/.orchestrai/config.json, refusing symlinks.
func Load(root string) (*Config, error) {
	dirPath := filepath.Join(root, Dir)
	dirExists, err := checkDirNoSymlink(dirPath)
	if err != nil {
		return nil, err
	}
	if !dirExists {
		return nil, ErrNotInitialized
	}
	cfgPath := ConfigPath(root)
	fileExists, err := checkFileNoSymlink(cfgPath)
	if err != nil {
		return nil, err
	}
	if !fileExists {
		return nil, ErrNotInitialized
	}
	data, err := os.ReadFile(cfgPath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrNotInitialized
	}
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", cfgPath, err)
	}
	if c.ProjectID == "" {
		return nil, fmt.Errorf("%s has no project_id; run `orchestrai init`", cfgPath)
	}
	return &c, nil
}

// Save writes root/.orchestrai/config.json atomically, refusing symlinks.
func Save(root string, c *Config) error {
	dirPath := filepath.Join(root, Dir)
	if _, err := checkDirNoSymlink(dirPath); err != nil {
		return err
	}
	if err := os.MkdirAll(dirPath, 0o755); err != nil {
		return err
	}
	if _, err := checkDirNoSymlink(dirPath); err != nil {
		return err
	}
	cfgPath := ConfigPath(root)
	if _, err := checkFileNoSymlink(cfgPath); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	tmp, err := os.CreateTemp(dirPath, ".config-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		return err
	}
	if _, err := checkFileNoSymlink(cfgPath); err != nil {
		return err
	}
	return os.Rename(tmpName, cfgPath)
}
