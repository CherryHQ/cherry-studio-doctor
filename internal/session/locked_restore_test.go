package session

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CherryHQ/cherry-studio-doctor/internal/paths"
	"github.com/CherryHQ/cherry-studio-doctor/internal/sqlitex"
)

func TestRestoreBackupReportsALockedDatabaseInTheSessionLanguage(t *testing.T) {
	userData := t.TempDir()
	dbPath := filepath.Join(userData, "Data", "cherrystudio.sqlite")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		t.Fatal(err)
	}
	seed := openSessionTestDB(t, dbPath)
	createSessionLedger(t, seed, "hash")
	seed.Close()

	archivePath := filepath.Join(t.TempDir(), "locked.zip")
	writeSessionBackup(t, archivePath, dbPath)

	s, err := New(Config{
		Platform:      paths.Linux,
		Home:          t.TempDir(),
		Env:           map[string]string{},
		UserData:      userData,
		Executable:    filepath.Join(t.TempDir(), "cherry-studio"),
		SessionDir:    filepath.Join(t.TempDir(), "doctor-session"),
		SkipRelaunch:  true,
		SkipBootCheck: true,
		Headless:      true,
		Locale:        "zh",
	})
	if err != nil {
		t.Fatal(err)
	}

	holder, err := sqlitex.OpenReadWrite(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	if _, err := holder.SQL.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}

	_, err = s.RestoreBackup(archivePath, "恢复")
	if err == nil {
		t.Fatal("a locked database must refuse the restore")
	}
	if !strings.Contains(err.Error(), "仍在使用") || !strings.Contains(err.Error(), dbPath) {
		t.Fatalf("restore error is not the localized lock message: %v", err)
	}
	activity := s.Snapshot().Activity
	last := activity[len(activity)-1]
	if last.Kind != "error" || !strings.Contains(last.Summary, "仍在使用") {
		t.Fatalf("last activity = %+v, want the localized lock error", last)
	}
}
