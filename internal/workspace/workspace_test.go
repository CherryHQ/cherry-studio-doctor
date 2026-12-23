package workspace

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func makeWorkspaceFixture(t *testing.T) (string, string) {
	t.Helper()
	root := t.TempDir()
	userData := filepath.Join(root, "user-data")
	dbPath := filepath.Join(userData, "Data", "cherrystudio.sqlite")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE probe (id INTEGER PRIMARY KEY, value TEXT); INSERT INTO probe (value) VALUES ('live')"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err := os.WriteFile(filepath.Join(userData, "config.json"), []byte(`{"theme":"light"}`), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(userData, "Local Storage"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userData, "Local Storage", "state"), []byte("state"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(userData, "restore-staging"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userData, "restore-staging", "stale"), []byte("skip"), 0o600); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "outside.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(userData, "link")); err != nil {
		t.Fatal(err)
	}
	return userData, dbPath
}

func newTestWorkspace(t *testing.T, userData, dbPath string) *Workspace {
	t.Helper()
	base := t.TempDir()
	ws, err := New(Options{
		UserData: userData,
		DBPath:   dbPath,
		Root:     filepath.Join(base, "workspace"),
		Home:     filepath.Join(base, "home"),
		Tmp:      filepath.Join(base, "tmp"),
		UndoDir:  filepath.Join(base, "undo"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return ws
}

func TestWorkspaceApplyAndRestoreUndo(t *testing.T) {
	userData, dbPath := makeWorkspaceFixture(t)
	ws := newTestWorkspace(t, userData, dbPath)
	if _, err := os.Stat(filepath.Join(ws.Root(), "restore-staging", "stale")); !os.IsNotExist(err) {
		t.Fatalf("restore-staging should not be copied: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(ws.Root(), "link")); !os.IsNotExist(err) {
		t.Fatalf("symlink should not be copied: %v", err)
	}
	if err := os.WriteFile(filepath.Join(ws.Root(), "config.json"), []byte(`{"theme":"dark"}`), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws.Root(), "new.json"), []byte(`{"added":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(ws.Root(), "Local Storage", "state")); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+ws.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE probe SET value = 'workspace'"); err != nil {
		t.Fatal(err)
	}
	db.Close()

	changes, err := ws.Apply()
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	joined := strings.Join(changes, "\n")
	for _, want := range []string{"database", "modified: config.json", "added: new.json", "deleted: Local Storage/state"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("changes missing %q: %s", want, joined)
		}
	}
	config, err := os.ReadFile(filepath.Join(userData, "config.json"))
	if err != nil || string(config) != `{"theme":"dark"}` {
		t.Fatalf("live config = %q err=%v", config, err)
	}
	if _, err := os.Stat(filepath.Join(userData, "new.json")); err != nil {
		t.Fatalf("new file missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(userData, "Local Storage", "state")); !os.IsNotExist(err) {
		t.Fatalf("deleted file still exists: %v", err)
	}
	liveDB, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatal(err)
	}
	var value string
	if err := liveDB.QueryRow("SELECT value FROM probe").Scan(&value); err != nil || value != "workspace" {
		t.Fatalf("live db value = %q err=%v", value, err)
	}
	liveDB.Close()

	if err := RestoreUndo(ws.UndoDir()); err != nil {
		t.Fatalf("restore undo: %v", err)
	}
	config, err = os.ReadFile(filepath.Join(userData, "config.json"))
	if err != nil || string(config) != `{"theme":"light"}` {
		t.Fatalf("restored config = %q err=%v", config, err)
	}
	if info, err := os.Stat(filepath.Join(userData, "config.json")); err != nil || info.Mode().Perm() != 0o640 {
		t.Fatalf("restored mode = %v err=%v", info, err)
	}
	if _, err := os.Stat(filepath.Join(userData, "new.json")); !os.IsNotExist(err) {
		t.Fatalf("added file should be removed: %v", err)
	}
	state, err := os.ReadFile(filepath.Join(userData, "Local Storage", "state"))
	if err != nil || string(state) != "state" {
		t.Fatalf("restored deleted file = %q err=%v", state, err)
	}
	liveDB, err = sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer liveDB.Close()
	if err := liveDB.QueryRow("SELECT value FROM probe").Scan(&value); err != nil || value != "live" {
		t.Fatalf("restored db value = %q err=%v", value, err)
	}
}

func TestWorkspaceRejectsCorruptDatabaseWithoutApplyingFiles(t *testing.T) {
	userData, dbPath := makeWorkspaceFixture(t)
	ws := newTestWorkspace(t, userData, dbPath)
	if err := os.WriteFile(filepath.Join(ws.Root(), "config.json"), []byte(`{"theme":"dark"}`), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ws.DBPath(), []byte("not a sqlite database"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := ws.Apply(); err == nil {
		t.Fatal("expected corrupt workspace database rejection")
	}
	config, err := os.ReadFile(filepath.Join(userData, "config.json"))
	if err != nil || string(config) != `{"theme":"light"}` {
		t.Fatalf("live config changed: %q err=%v", config, err)
	}
	if info, err := os.Stat(filepath.Join(userData, "restore-staging", "stale")); err != nil || info.IsDir() {
		t.Fatalf("live staging changed: %v", err)
	}
}

func TestWorkspaceDetectsNoChanges(t *testing.T) {
	userData, dbPath := makeWorkspaceFixture(t)
	ws := newTestWorkspace(t, userData, dbPath)
	changes, err := ws.Changes()
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 0 {
		t.Fatalf("unexpected changes: %v", changes)
	}
	if _, err := ws.Apply(); err == nil {
		t.Fatal("expected empty workspace apply to fail")
	}
}
