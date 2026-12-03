package restore

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/CherryHQ/cherry-studio-doctor/internal/archive"
	"github.com/CherryHQ/cherry-studio-doctor/internal/backup"
	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/testdb"
)

type env struct {
	userData string
	dbPath   string
	boot     string
	workDir  string
	archive  string
}

func setup(t *testing.T) env {
	t.Helper()
	userData := t.TempDir()
	dbPath := filepath.Join(userData, "Data", "cherrystudio.sqlite")
	if err := testdb.Ensure(dbPath, testdb.Options{Migrations: 1}); err != nil {
		t.Fatal(err)
	}
	boot := filepath.Join(t.TempDir(), "boot-config.json")
	if err := os.WriteFile(boot, []byte(`{"app.user_data_path":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	workDir := t.TempDir()
	archiveDir := filepath.Join(workDir, "backup")
	result, err := backup.Create(backup.Options{
		UserData:       userData,
		DBPath:         dbPath,
		LogsDir:        filepath.Join(workDir, "logs"),
		BootConfigPath: boot,
		Mode:           model.BackupDB,
		BackupDir:      archiveDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	return env{userData: userData, dbPath: dbPath, boot: boot, workDir: workDir, archive: result.Path}
}

func insertTopic(t *testing.T, dbPath, id string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO topic (id, name) VALUES (?, 'changed')", id); err != nil {
		t.Fatal(err)
	}
	db.Close()
}

func topicCount(t *testing.T, dbPath string) int {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM topic").Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestRestoreReplacesDatabaseAndQuarantinesIt(t *testing.T) {
	e := setup(t)
	insertTopic(t, e.dbPath, "new")
	if err := os.WriteFile(e.boot+".live", []byte("live"), 0o600); err != nil {
		t.Fatal(err)
	}
	result, err := Restore(Options{
		ArchivePath:    e.archive,
		UserData:       e.userData,
		DBPath:         e.dbPath,
		BootConfigPath: e.boot,
		WorkDir:        e.workDir,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Mode != "restored" {
		t.Fatalf("result = %+v", result)
	}
	if count := topicCount(t, e.dbPath); count != 0 {
		t.Fatalf("restored database still has %d rows", count)
	}
	quarantine, err := filepath.Glob(filepath.Join(e.workDir, "quarantine-*", "cherrystudio.sqlite"))
	if err != nil || len(quarantine) != 1 {
		t.Fatalf("quarantine = %v err = %v", quarantine, err)
	}
	backupConfig, err := os.ReadFile(e.boot + ".doctor-pre-restore")
	if err != nil {
		t.Fatal(err)
	}
	if string(backupConfig) != `{"app.user_data_path":{}}` {
		t.Fatalf("pre-restore boot config = %s", backupConfig)
	}
}

func TestQuarantinedModeLeavesLiveDatabaseUntouched(t *testing.T) {
	e := setup(t)
	insertTopic(t, e.dbPath, "keep")
	result, err := Restore(Options{
		ArchivePath:    e.archive,
		UserData:       e.userData,
		DBPath:         e.dbPath,
		BootConfigPath: e.boot,
		WorkDir:        e.workDir,
		Quarantined:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Mode != "quarantined" {
		t.Fatalf("result = %+v", result)
	}
	if count := topicCount(t, e.dbPath); count != 1 {
		t.Fatalf("live database changed, rows = %d", count)
	}
	if _, err := os.Stat(filepath.Join(result.Location, "cherrystudio.sqlite")); err != nil {
		t.Fatal(err)
	}
}

func TestRestoreRejectsArchiveWithoutDatabase(t *testing.T) {
	e := setup(t)
	empty := filepath.Join(t.TempDir(), "other.tar.gz")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Restore(Options{
		ArchivePath:    empty,
		UserData:       e.userData,
		DBPath:         e.dbPath,
		BootConfigPath: e.boot,
		WorkDir:        e.workDir,
	}); err == nil {
		t.Fatal("expected an error for an empty archive")
	}
}

func TestRestoreCopiesJournalSidecars(t *testing.T) {
	sourceDir := t.TempDir()
	source := filepath.Join(sourceDir, "cherrystudio.sqlite")
	for suffix, content := range map[string]string{
		"":         "database",
		"-wal":     "wal",
		"-shm":     "shm",
		"-journal": "journal",
	} {
		if err := os.WriteFile(source+suffix, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	archivePath := filepath.Join(t.TempDir(), "journal.tar.gz")
	sources := []archive.Source{{Name: "db/cherrystudio.sqlite", FilePath: source}}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		sources = append(sources, archive.Source{Name: "db/cherrystudio.sqlite" + suffix, FilePath: source + suffix})
	}
	if _, err := archive.Write(sources, archivePath); err != nil {
		t.Fatal(err)
	}

	userData := t.TempDir()
	live := filepath.Join(userData, "Data", "cherrystudio.sqlite")
	if err := os.MkdirAll(filepath.Dir(live), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(live, []byte("live"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(live+"-wal", []byte("livewal"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(live+"-journal", []byte("livejournal"), 0o600); err != nil {
		t.Fatal(err)
	}
	workDir := t.TempDir()
	if _, err := Restore(Options{
		ArchivePath:    archivePath,
		UserData:       userData,
		DBPath:         live,
		BootConfigPath: filepath.Join(t.TempDir(), "boot-config.json"),
		WorkDir:        workDir,
	}); err != nil {
		t.Fatal(err)
	}
	for suffix, want := range map[string]string{
		"":         "database",
		"-wal":     "wal",
		"-shm":     "shm",
		"-journal": "journal",
	} {
		got, err := os.ReadFile(live + suffix)
		if err != nil {
			t.Fatalf("%s: %v", suffix, err)
		}
		if string(got) != want {
			t.Fatalf("%s = %q, want %q", suffix, got, want)
		}
	}
	quarantine, err := filepath.Glob(filepath.Join(workDir, "quarantine-*"))
	if err != nil || len(quarantine) != 1 {
		t.Fatalf("quarantine directories = %v, err = %v", quarantine, err)
	}
	for _, suffix := range []string{"", "-wal", "-journal"} {
		if _, err := os.Stat(filepath.Join(quarantine[0], "cherrystudio.sqlite"+suffix)); err != nil {
			t.Fatalf("old %s was not quarantined: %v", suffix, err)
		}
	}
}
