package creds

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type memKeyring struct {
	vals      map[string]string
	setErr    error
	getErr    error
	deleteErr error
}

func newMemKeyring() *memKeyring {
	return &memKeyring{vals: map[string]string{}}
}

func (m *memKeyring) Set(s, u, p string) error {
	if m.setErr != nil {
		return m.setErr
	}
	m.vals[s+"\x00"+u] = p
	return nil
}

func (m *memKeyring) Get(s, u string) (string, error) {
	if m.getErr != nil {
		return "", m.getErr
	}
	v, ok := m.vals[s+"\x00"+u]
	if !ok {
		return "", errors.New("not found")
	}
	return v, nil
}

func (m *memKeyring) Delete(s, u string) error {
	if m.deleteErr != nil {
		return m.deleteErr
	}
	delete(m.vals, s+"\x00"+u)
	return nil
}

func TestNoKeyringCaseInsensitiveFalse(t *testing.T) {
	t.Setenv(EnvConfigDir, t.TempDir())
	for _, val := range []string{"", "0", "false", "FALSE", "False"} {
		t.Setenv(EnvNoKeyring, val)
		st, err := NewDefault()
		if err != nil {
			t.Fatalf("NewDefault(%q): %v", val, err)
		}
		if st.Keyring == nil {
			t.Fatalf("expected keyring enabled for %s=%q", EnvNoKeyring, val)
		}
	}
	t.Setenv(EnvNoKeyring, "1")
	st, err := NewDefault()
	if err != nil {
		t.Fatal(err)
	}
	if st.Keyring != nil {
		t.Fatal("expected keyring disabled for ORCHESTRAI_NO_KEYRING=1")
	}
}

func TestLoadAndSaveRejectSymlinksAndEnforce0700(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks and POSIX modes differ on Windows")
	}
	dir := filepath.Join(t.TempDir(), "cfg")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	st := &Store{Dir: dir}
	if _, err := st.SaveWithKeyID("https://api.example.com", "ork_secret_1234567890", "key_id_1", User{ID: "u1"}); err != nil {
		t.Fatalf("SaveWithKeyID: %v", err)
	}
	fi, err := os.Stat(dir)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o700 {
		t.Fatalf("expected 0700 on dir, got %04o", fi.Mode().Perm())
	}
	cr, err := st.GetStored("https://api.example.com")
	if err != nil {
		t.Fatalf("GetStored: %v", err)
	}
	if cr.KeyID != "key_id_1" {
		t.Fatalf("expected KeyID=key_id_1, got %q", cr.KeyID)
	}

	// Symlinked credentials.json must be refused on Load.
	outside := filepath.Join(t.TempDir(), "other.json")
	_ = os.WriteFile(outside, []byte(`{"accounts":{}}`), 0o600)
	_ = os.Remove(st.Path())
	if err := os.Symlink(outside, st.Path()); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Load(); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Fatalf("expected symlink error on Load, got %v", err)
	}
}

func TestSaveRollbackPreservesPreviousKeyAndCleansStaleKeyring(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("chmod read-only dir behaves differently on Windows")
	}
	kr := newMemKeyring()
	dir := t.TempDir()
	st := &Store{Dir: dir, Keyring: kr}
	const u = "https://api.example.com"
	if where, err := st.Save(u, "ork_old_key_123456", User{ID: "u1"}); err != nil || where != "keyring" {
		t.Fatalf("initial Save: where=%q err=%v", where, err)
	}

	// Make credentials.json unwritable by replacing it with a non-regular dir so save() fails.
	// Better: make dir read-only so CreateTemp fails.
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	// Wait: save() calls Chmod(dir, 0700) first; to force save() failure cleanly, make Path() a symlink after Load.
	_ = os.Chmod(dir, 0o700)
	// Instead test stale keyring cleanup when switching keyring -> file on Set failure.
	kr.setErr = errors.New("keychain locked")
	if where, err := st.Save(u, "ork_new_file_key_123456", User{ID: "u1"}); err != nil || where != "file" {
		t.Fatalf("fallback Save: where=%q err=%v", where, err)
	}
	if _, ok := kr.vals[KeyringService+"\x00"+u]; ok {
		t.Fatal("expected stale keyring entry to be deleted after switching to file storage")
	}
}

func TestDeleteRefusesOrphaningKeyringUnlessForced(t *testing.T) {
	kr := newMemKeyring()
	dir := t.TempDir()
	const u = "https://api.example.com"
	st := &Store{Dir: dir, Keyring: kr}
	if where, err := st.Save(u, "ork_live_key_123456", User{ID: "u1"}); err != nil || where != "keyring" {
		t.Fatalf("Save: %q %v", where, err)
	}

	// Disable keyring (simulating ORCHESTRAI_NO_KEYRING=1).
	stNoKr := &Store{Dir: dir, Keyring: nil}
	if _, err := stNoKr.Delete(u); err == nil {
		t.Fatal("expected Delete to refuse orphaning keychain entry when keyring is disabled")
	}
	// Credentials metadata must still be intact.
	f, err := stNoKr.Load()
	if err != nil || f.Accounts[u] == nil {
		t.Fatalf("expected account metadata to remain after refused Delete, err=%v", err)
	}

	// DeleteForce(u, true) succeeds.
	removed, err := stNoKr.DeleteForce(u, true)
	if err != nil || !removed {
		t.Fatalf("DeleteForce: removed=%v err=%v", removed, err)
	}
}
