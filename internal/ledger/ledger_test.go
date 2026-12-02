package ledger

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
)

func TestTransitionsFollowTheStateMachine(t *testing.T) {
	dir := t.TempDir()
	l := Create(dir, "/data", "/data/Data/cherrystudio.sqlite", model.BackupDB, nil)
	if l.State != Preflight {
		t.Fatalf("initial state = %s", l.State)
	}
	if err := l.Transition(Backup, func(l *Ledger) { l.BackupPath = "/backup.tar.gz" }); err != nil {
		t.Fatal(err)
	}
	if err := l.Transition(Succeeded, nil); err == nil {
		t.Fatal("backup must not transition directly to succeeded")
	}
	if err := l.Transition(Running, nil); err != nil {
		t.Fatal(err)
	}
	if err := l.Transition(Succeeded, nil); err != nil {
		t.Fatal(err)
	}
	if err := l.Transition(Failed, nil); err == nil {
		t.Fatal("succeeded must not transition to failed")
	}
	if err := l.Transition(RolledBack, nil); err != nil {
		t.Fatalf("succeeded repair should allow a manual rollback: %v", err)
	}
	if err := l.Transition(Succeeded, nil); err == nil {
		t.Fatal("rolled_back is terminal")
	}
}

func TestSaveLoadAndPermissions(t *testing.T) {
	dir := t.TempDir()
	l := Create(dir, "/data", "/data/Data/cherrystudio.sqlite", model.BackupFull, nil)
	l.AppliedAt = model.Now()
	if err := l.Transition(Backup, nil); err != nil {
		t.Fatal(err)
	}
	if err := l.Transition(Running, nil); err != nil {
		t.Fatal(err)
	}
	if err := Save(l); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(dir, "ledger.json"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("ledger permissions = %o", info.Mode().Perm())
	}
	loaded := Load(dir)
	if loaded == nil || loaded.State != Running || loaded.BackupMode != model.BackupFull {
		t.Fatalf("unexpected loaded ledger: %+v", loaded)
	}
	if !CanRollback(loaded) {
		t.Fatal("running ledger with appliedAt should be rollback-able")
	}
	loaded.AppliedAt = ""
	if CanRollback(loaded) {
		t.Fatal("ledger without appliedAt must not be rollback-able")
	}
}

func TestLoadMissingLedger(t *testing.T) {
	if Load(t.TempDir()) != nil {
		t.Fatal("missing ledger should load as nil")
	}
}
