package userbackup

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CherryHQ/cherry-studio-doctor/internal/migrationchain"
	"github.com/CherryHQ/cherry-studio-doctor/internal/paths"
	"github.com/CherryHQ/cherry-studio-doctor/internal/sqlitex"
)

func TestConfirmationPhrase(t *testing.T) {
	if err := CheckConfirmation("RESTORE", "en"); err != nil {
		t.Fatal(err)
	}
	if err := CheckConfirmation("restore", "en"); err != nil {
		t.Fatal(err)
	}
	if err := CheckConfirmation("恢复", "zh"); err != nil {
		t.Fatal(err)
	}
	err := CheckConfirmation("yes", "zh")
	if err == nil {
		t.Fatal("a wrong phrase must be rejected")
	}
	if !strings.Contains(err.Error(), "恢复") {
		t.Fatalf("the zh rejection must name the expected phrase: %v", err)
	}
}

func TestRestoreSwapsDatabaseAndResources(t *testing.T) {
	fixture := newFixture(t)
	backupDB := makeDatabase(t, fixture.chain)
	archivePath := filepath.Join(t.TempDir(), "full.zip")
	writeBackup(t, archivePath, metadata(7, "linux", true), backupDB, true)

	liveDB := makeDatabase(t, fixture.chain)
	handle, err := sqlitex.OpenReadWrite(liveDB)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := handle.SQL.Exec("INSERT INTO topic (id, name) VALUES ('old', 'old')"); err != nil {
		t.Fatal(err)
	}
	handle.Close()

	write := func(path, value string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(value), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	liveData := filepath.Join(fixture.userData, "Data", "cherrystudio.sqlite")
	if err := os.MkdirAll(filepath.Dir(liveData), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := copyEntry(liveDB, liveData); err != nil {
		t.Fatal(err)
	}
	write(filepath.Join(fixture.userData, "Data", "keep.txt"), "keep")
	write(filepath.Join(fixture.userData, "cache.json"), `{"live":true}`)
	write(filepath.Join(fixture.userData, "IndexedDB", "idb", "old.log"), "old")

	backupDir := filepath.Join(t.TempDir(), "backup")
	result, err := Restore(RestoreOptions{
		ArchivePath: archivePath,
		UserData:    fixture.userData,
		DBPath:      liveData,
		BackupDir:   backupDir,
		Platform:    paths.Linux,
		SkipVerify:  true,
	})
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if result.Backup == nil {
		t.Fatal("the recovery archive must be reported")
	}
	if _, err := os.Stat(result.Backup.Path); err != nil {
		t.Fatalf("the recovery archive is missing: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(fixture.userData, "cache.json")); err != nil || string(got) != "{}" {
		t.Fatalf("cache.json = %q, %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(fixture.userData, "IndexedDB", "idb", "leveldb", "000001.log")); err != nil || string(got) != "idb" {
		t.Fatalf("IndexedDB = %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(fixture.userData, "IndexedDB", "idb", "old.log")); !os.IsNotExist(err) {
		t.Fatalf("old IndexedDB content was not replaced, err = %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(fixture.userData, "Local Storage", "leveldb", "000001.log")); err != nil || string(got) != "ls" {
		t.Fatalf("Local Storage = %q, %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(fixture.userData, "Data", "keep.txt")); err != nil || string(got) != "keep" {
		t.Fatalf("data outside the backup must be kept: %q, %v", got, err)
	}
	restored, err := sqlitex.OpenReadOnly(liveData)
	if err != nil {
		t.Fatal(err)
	}
	count, err := sqlitex.RowCount(restored.SQL, "SELECT COUNT(*) FROM topic WHERE id = 'old'")
	restored.Close()
	if err != nil || count != 0 {
		t.Fatalf("the backup database was not restored, old rows = %d, %v", count, err)
	}
	if _, err := os.Stat(filepath.Join(fixture.userData, ".doctor-restore")); !os.IsNotExist(err) {
		t.Fatalf("restore staging was not cleaned up, err = %v", err)
	}
}

func TestRestoreRepairsForkedLedger(t *testing.T) {
	fixture := newFixture(t)
	backupDB := makeDatabase(t, fixture.chain)
	handle, err := sqlitex.OpenReadWrite(backupDB)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := handle.SQL.Exec("UPDATE __drizzle_migrations SET hash = 'stale'"); err != nil {
		t.Fatal(err)
	}
	handle.Close()
	archivePath := filepath.Join(t.TempDir(), "fork.zip")
	writeBackup(t, archivePath, metadata(7, "linux", true), backupDB, true)

	liveDB := filepath.Join(fixture.userData, "Data", "cherrystudio.sqlite")
	if err := os.MkdirAll(filepath.Dir(liveDB), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := copyEntry(makeDatabase(t, fixture.chain), liveDB); err != nil {
		t.Fatal(err)
	}

	result, err := Restore(RestoreOptions{
		ArchivePath: archivePath,
		UserData:    fixture.userData,
		DBPath:      liveDB,
		BackupDir:   filepath.Join(t.TempDir(), "backup"),
		Platform:    paths.Linux,
		Executable:  fixture.exe,
		SkipVerify:  true,
	})
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if !result.LedgerRepaired || result.LedgerMigrations != 1 {
		t.Fatalf("ledger = repaired %v, migrations %d", result.LedgerRepaired, result.LedgerMigrations)
	}
	entries, err := migrationchain.Load(fixture.chain)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := sqlitex.OpenReadOnly(liveDB)
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	var hash string
	if err := restored.SQL.QueryRow("SELECT hash FROM __drizzle_migrations").Scan(&hash); err != nil {
		t.Fatal(err)
	}
	if hash != entries[0].Hash {
		t.Fatalf("ledger hash = %q, want %q", hash, entries[0].Hash)
	}
}

func TestRestoreRefusesActiveJournal(t *testing.T) {
	fixture := newFixture(t)
	backupDB := makeDatabase(t, fixture.chain)
	archivePath := filepath.Join(t.TempDir(), "full.zip")
	writeBackup(t, archivePath, metadata(7, "linux", true), backupDB, true)
	liveDB := filepath.Join(fixture.userData, "Data", "cherrystudio.sqlite")
	if err := os.MkdirAll(filepath.Dir(liveDB), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := copyEntry(backupDB, liveDB); err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(fixture.userData, "Data", "restore-journal.json")
	if err := os.WriteFile(journal, []byte(`{"version":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(RestoreOptions{
		ArchivePath: archivePath,
		UserData:    fixture.userData,
		DBPath:      liveDB,
		BackupDir:   filepath.Join(t.TempDir(), "backup"),
		Platform:    paths.Linux,
		SkipVerify:  true,
	}); err == nil {
		t.Fatal("a restore with an active journal must be refused")
	}
	if _, err := os.Stat(journal); err != nil {
		t.Fatalf("the refused restore changed the journal: %v", err)
	}
}

func TestRestoreRefusesWhenTheLiveDatabaseIsLocked(t *testing.T) {
	fixture := newFixture(t)
	backupDB := makeDatabase(t, fixture.chain)
	archivePath := filepath.Join(t.TempDir(), "full.zip")
	writeBackup(t, archivePath, metadata(7, "linux", true), backupDB, true)
	liveDB := filepath.Join(fixture.userData, "Data", "cherrystudio.sqlite")
	if err := os.MkdirAll(filepath.Dir(liveDB), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := copyEntry(backupDB, liveDB); err != nil {
		t.Fatal(err)
	}
	holder, err := sqlitex.OpenReadWrite(liveDB)
	if err != nil {
		t.Fatal(err)
	}
	defer holder.Close()
	if _, err := holder.SQL.Exec("BEGIN IMMEDIATE"); err != nil {
		t.Fatal(err)
	}

	backupDir := filepath.Join(t.TempDir(), "backup")
	_, err = Restore(RestoreOptions{
		ArchivePath: archivePath,
		UserData:    fixture.userData,
		DBPath:      liveDB,
		BackupDir:   backupDir,
		Platform:    paths.Linux,
		SkipVerify:  true,
	})
	var locked *LockedError
	if !errors.As(err, &locked) {
		t.Fatalf("restore error = %v, want a LockedError", err)
	}
	if locked.Path != liveDB {
		t.Fatalf("locked path = %q, want %q", locked.Path, liveDB)
	}
	if _, err := os.Stat(backupDir); !os.IsNotExist(err) {
		t.Fatalf("a refused restore must not create a recovery archive, err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(fixture.userData, ".doctor-restore")); !os.IsNotExist(err) {
		t.Fatalf("a refused restore left staging behind, err = %v", err)
	}
}

func TestUndoSwapsRestoresEveryReplacedPath(t *testing.T) {
	root := t.TempDir()
	live := filepath.Join(root, "live")
	aside := filepath.Join(root, "aside")
	staged := filepath.Join(root, "staged")
	for path, content := range map[string]string{
		filepath.Join(live, "db"):         "old-db",
		filepath.Join(live, "dir", "a"):   "old-dir",
		filepath.Join(staged, "db"):       "new-db",
		filepath.Join(staged, "dir", "b"): "new-dir",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	swaps := []swap{
		{name: "db", live: filepath.Join(live, "db"), aside: filepath.Join(aside, "db"), staged: filepath.Join(staged, "db")},
		{name: "dir", live: filepath.Join(live, "dir"), aside: filepath.Join(aside, "dir"), staged: filepath.Join(staged, "dir")},
	}
	applied, err := applySwaps(swaps)
	if err != nil {
		t.Fatal(err)
	}
	if err := undoSwaps(applied); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		filepath.Join(live, "db"):         "old-db",
		filepath.Join(live, "dir", "a"):   "old-dir",
		filepath.Join(staged, "db"):       "new-db",
		filepath.Join(staged, "dir", "b"): "new-dir",
	} {
		got, err := os.ReadFile(path)
		if err != nil || string(got) != want {
			t.Fatalf("%s = %q, %v; want %q", path, got, err, want)
		}
	}
}
