package backup

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/CherryHQ/cherry-studio-doctor/internal/archive"
	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/sqlitex"
	"github.com/CherryHQ/cherry-studio-doctor/internal/testdb"
)

type fixture struct {
	userData string
	dbPath   string
	logsDir  string
	boot     string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	userData := t.TempDir()
	dbPath := filepath.Join(userData, "Data", "cherrystudio.sqlite")
	if err := testdb.Ensure(dbPath, testdb.Options{Migrations: 2}); err != nil {
		t.Fatal(err)
	}
	logsDir := filepath.Join(t.TempDir(), "logs")
	if err := os.MkdirAll(logsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for index := 0; index < 5; index++ {
		path := filepath.Join(logsDir, "main-"+string(rune('a'+index))+".log")
		if err := os.WriteFile(path, []byte("line"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	boot := filepath.Join(t.TempDir(), "boot-config.json")
	if err := os.WriteFile(boot, []byte(`{"app.user_data_path":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	return fixture{userData: userData, dbPath: dbPath, logsDir: logsDir, boot: boot}
}

func runBackup(t *testing.T, f fixture, mode model.BackupMode) (*model.BackupResult, *archive.Digests) {
	t.Helper()
	dir := t.TempDir()
	result, err := Create(Options{
		UserData:       f.userData,
		DBPath:         f.dbPath,
		LogsDir:        f.logsDir,
		BootConfigPath: f.boot,
		Mode:           mode,
		BackupDir:      dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	extracted := filepath.Join(t.TempDir(), "extract")
	digests, _, err := archive.Extract(result.Path, extracted, nil)
	if err != nil {
		t.Fatal(err)
	}
	return result, digests
}

func TestBackupModesContainExpectedEntries(t *testing.T) {
	f := newFixture(t)
	runtimeDir := filepath.Join(f.userData, "Runtime")
	if err := os.MkdirAll(runtimeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtimeDir, "state.bin"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	_, minimal := runBackup(t, f, model.BackupMinimal)
	if _, ok := minimal.Entries["db/cherrystudio.sqlite"]; !ok {
		t.Fatalf("minimal entries = %+v", minimal.Entries)
	}
	for name := range minimal.Entries {
		if name != "db/cherrystudio.sqlite" {
			t.Fatalf("minimal archive includes %s", name)
		}
	}

	result, standard := runBackup(t, f, model.BackupDB)
	if result.SHA256 == "" || result.Mode != model.BackupDB {
		t.Fatalf("result = %+v", result)
	}
	if _, ok := standard.Entries["boot-config/boot-config.json"]; !ok {
		t.Fatalf("standard entries = %+v", standard.Entries)
	}
	logCount := 0
	for name := range standard.Entries {
		if stringsHasPrefixName(name, "logs/") {
			logCount++
		}
	}
	if logCount != 3 {
		t.Fatalf("standard log entries = %d", logCount)
	}
	for name := range standard.Entries {
		if stringsHasPrefixName(name, "user-data/") {
			t.Fatalf("standard backup must not include user-data directories: %s", name)
		}
	}

	_, full := runBackup(t, f, model.BackupFull)
	if _, ok := full.Entries["user-data/Runtime/state.bin"]; !ok {
		t.Fatalf("full entries = %+v", full.Entries)
	}
}

func TestBackupVerifiesDatabaseSnapshot(t *testing.T) {
	f := newFixture(t)
	dir := t.TempDir()
	result, err := Create(Options{
		UserData:       f.userData,
		DBPath:         f.dbPath,
		LogsDir:        f.logsDir,
		BootConfigPath: f.boot,
		Mode:           model.BackupDB,
		BackupDir:      dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	extracted := filepath.Join(t.TempDir(), "verify")
	if _, _, err := archive.Extract(result.Path, extracted, func(name string) bool { return name == "db/cherrystudio.sqlite" }); err != nil {
		t.Fatal(err)
	}
	handle, err := sqlitex.OpenReadOnly(filepath.Join(extracted, "db", "cherrystudio.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	if check := sqlitex.QuickCheck(handle.SQL); check != "ok" {
		t.Fatalf("snapshot quick_check = %s", check)
	}
}

func TestBackupRequiresDatabase(t *testing.T) {
	dir := t.TempDir()
	_, err := Create(Options{
		UserData:       dir,
		DBPath:         filepath.Join(dir, "missing.sqlite"),
		BootConfigPath: filepath.Join(dir, "boot.json"),
		Mode:           model.BackupDB,
		BackupDir:      filepath.Join(dir, "backup"),
	})
	if err == nil {
		t.Fatal("expected an error for a missing database")
	}
}

func TestRawBackupArchivesNestedDirectories(t *testing.T) {
	f := newFixture(t)
	for _, path := range []string{
		filepath.Join(f.userData, "logs", "ignored.log"),
		filepath.Join(f.userData, "Data", "logs", "kept.log"),
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	result, err := CreateRaw(RawOptions{UserData: f.userData, DBPath: f.dbPath, BackupDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	extracted := filepath.Join(t.TempDir(), "extract")
	if _, _, err := archive.Extract(result.Path, extracted, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(extracted, "user-data", "Data", "logs", "kept.log")); err != nil {
		t.Fatalf("nested logs directory must be archived: %v", err)
	}
	if _, err := os.Stat(filepath.Join(extracted, "user-data", "logs")); !os.IsNotExist(err) {
		t.Fatalf("top-level logs must stay skipped, err = %v", err)
	}
}

func stringsHasPrefixName(name, prefix string) bool {
	return len(name) >= len(prefix) && name[:len(prefix)] == prefix
}
