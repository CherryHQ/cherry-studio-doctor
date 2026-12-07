package userbackup

import (
	"archive/zip"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/CherryHQ/cherry-studio-doctor/internal/migrationchain"
	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/paths"
	"github.com/CherryHQ/cherry-studio-doctor/internal/sqlitex"
)

type fixture struct {
	userData string
	exe      string
	chain    string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	root := t.TempDir()
	userData := filepath.Join(root, "CherryStudio")
	exe := filepath.Join(root, "cherry-studio")
	chain := filepath.Join(root, "resources", "migrations", "sqlite-drizzle")
	writeChain(t, chain)
	return fixture{userData: userData, exe: exe, chain: chain}
}

func writeChain(t *testing.T, folder string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(folder, "meta"), 0o700); err != nil {
		t.Fatal(err)
	}
	const sql = "CREATE TABLE probe (id INTEGER PRIMARY KEY);"
	if err := os.WriteFile(filepath.Join(folder, "0000_probe.sql"), []byte(sql), 0o600); err != nil {
		t.Fatal(err)
	}
	journal, _ := json.Marshal(map[string]any{
		"version": "7",
		"dialect": "sqlite",
		"entries": []map[string]any{{"idx": 0, "tag": "0000_probe", "when": 1700000000000, "breakpoints": true}},
	})
	if err := os.WriteFile(filepath.Join(folder, "meta", "_journal.json"), journal, 0o600); err != nil {
		t.Fatal(err)
	}
}

func makeDatabase(t *testing.T, chain string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cherrystudio.sqlite")
	handle, err := sqlitex.OpenReadWrite(path)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	entries, err := migrationchain.Load(chain)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := handle.SQL.Exec("CREATE TABLE __drizzle_migrations (id INTEGER PRIMARY KEY AUTOINCREMENT, hash text NOT NULL, created_at numeric NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if _, err := handle.SQL.Exec("CREATE TABLE probe (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	if _, err := handle.SQL.Exec("CREATE TABLE topic (id TEXT PRIMARY KEY, name TEXT)"); err != nil {
		t.Fatal(err)
	}
	if _, err := handle.SQL.Exec("CREATE TABLE message (id TEXT PRIMARY KEY, topic_id TEXT)"); err != nil {
		t.Fatal(err)
	}
	if _, err := handle.SQL.Exec("INSERT INTO topic (id, name) VALUES ('t1', 'one')"); err != nil {
		t.Fatal(err)
	}
	if _, err := handle.SQL.Exec("INSERT INTO message (id, topic_id) VALUES ('m1', 't1')"); err != nil {
		t.Fatal(err)
	}
	if _, err := handle.SQL.Exec("INSERT INTO __drizzle_migrations (hash, created_at) VALUES (?, ?)", entries[0].Hash, entries[0].When); err != nil {
		t.Fatal(err)
	}
	return path
}

func metadata(version int, platform string, full bool) []byte {
	resources := map[string]any{
		"database":     false,
		"cache":        true,
		"indexedDB":    full,
		"localStorage": full,
		"appClaude":    false,
		"data":         true,
	}
	data, _ := json.Marshal(map[string]any{
		"version":    version,
		"timestamp":  time.Now().UnixMilli(),
		"appName":    "Cherry Studio",
		"appVersion": "2.0.0",
		"platform":   platform,
		"arch":       "arm64",
		"resources":  resources,
	})
	return data
}

func writeBackup(t *testing.T, path string, meta []byte, dbPath string, full bool) {
	t.Helper()
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	writer := zip.NewWriter(file)
	write := func(name string, data []byte) {
		entry, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := entry.Write(data); err != nil {
			t.Fatal(err)
		}
	}
	write("metadata.json", meta)
	write("cache.json", []byte("{}"))
	if dbPath != "" {
		data, err := os.ReadFile(dbPath)
		if err != nil {
			t.Fatal(err)
		}
		write("Data/cherrystudio.sqlite", data)
	}
	if full {
		write("IndexedDB/idb/leveldb/000001.log", []byte("idb"))
		write("Local Storage/leveldb/000001.log", []byte("ls"))
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
}

func inspectFixture(t *testing.T, fixture fixture, archivePath string) *Report {
	t.Helper()
	report, err := Inspect(archivePath, Options{UserData: fixture.userData, Platform: paths.Linux, Executable: fixture.exe})
	if err != nil {
		t.Fatal(err)
	}
	return report
}

func TestInspectValidFullBackup(t *testing.T) {
	fixture := newFixture(t)
	dbPath := makeDatabase(t, fixture.chain)
	archivePath := filepath.Join(t.TempDir(), "cherry-studio.backup.zip")
	writeBackup(t, archivePath, metadata(7, "linux", true), dbPath, true)

	report := inspectFixture(t, fixture, archivePath)
	if !report.Restorable {
		t.Fatalf("blockers = %+v", report.Blockers)
	}
	if report.Format != "full" {
		t.Fatalf("format = %q", report.Format)
	}
	if report.Database == nil || report.Database.QuickCheck != "ok" {
		t.Fatalf("database = %+v", report.Database)
	}
	if !report.Database.Chain.Checked || report.Database.Chain.Status != "prefix" {
		t.Fatalf("chain = %+v", report.Database.Chain)
	}
	if report.Database.Topics == nil || *report.Database.Topics != 1 {
		t.Fatalf("topics = %v", report.Database.Topics)
	}
	if report.Database.Messages == nil || *report.Database.Messages != 1 {
		t.Fatalf("messages = %v", report.Database.Messages)
	}
}

func TestInspectRejectsNewerFormat(t *testing.T) {
	fixture := newFixture(t)
	dbPath := makeDatabase(t, fixture.chain)
	archivePath := filepath.Join(t.TempDir(), "newer.zip")
	writeBackup(t, archivePath, metadata(8, "linux", true), dbPath, true)

	report := inspectFixture(t, fixture, archivePath)
	if report.Restorable {
		t.Fatal("newer backup must not be restorable")
	}
	if !hasCategory(report.Blockers, "backup-version") {
		t.Fatalf("blockers = %+v", report.Blockers)
	}
}

func TestInspectRejectsMissingDatabase(t *testing.T) {
	fixture := newFixture(t)
	archivePath := filepath.Join(t.TempDir(), "missing-db.zip")
	writeBackup(t, archivePath, metadata(7, "linux", true), "", true)

	report := inspectFixture(t, fixture, archivePath)
	if report.Restorable {
		t.Fatal("backup without a database must not be restorable")
	}
	if !hasCategory(report.Blockers, "backup-database") {
		t.Fatalf("blockers = %+v", report.Blockers)
	}
}

func TestInspectRejectsCorruptDatabase(t *testing.T) {
	fixture := newFixture(t)
	bad := filepath.Join(t.TempDir(), "bad.sqlite")
	if err := os.WriteFile(bad, []byte("this is not a sqlite database"), 0o600); err != nil {
		t.Fatal(err)
	}
	archivePath := filepath.Join(t.TempDir(), "corrupt.zip")
	writeBackup(t, archivePath, metadata(7, "linux", true), bad, true)

	report := inspectFixture(t, fixture, archivePath)
	if report.Restorable {
		t.Fatal("corrupt backup must not be restorable")
	}
	if !hasCategory(report.Blockers, "backup-database") && !hasCategory(report.Blockers, "backup-integrity") {
		t.Fatalf("blockers = %+v", report.Blockers)
	}
}

func TestInspectWarnsAboutAnotherPlatform(t *testing.T) {
	fixture := newFixture(t)
	dbPath := makeDatabase(t, fixture.chain)
	archivePath := filepath.Join(t.TempDir(), "windows.zip")
	writeBackup(t, archivePath, metadata(7, "win32", true), dbPath, true)

	report := inspectFixture(t, fixture, archivePath)
	if !hasCategory(report.Warnings, "backup-platform") {
		t.Fatalf("warnings = %+v", report.Warnings)
	}
}

func TestInspectAllowsRepairableFork(t *testing.T) {
	fixture := newFixture(t)
	dbPath := makeDatabase(t, fixture.chain)
	handle, err := sqlitex.OpenReadWrite(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := handle.SQL.Exec("UPDATE __drizzle_migrations SET hash = 'stale'"); err != nil {
		t.Fatal(err)
	}
	handle.Close()
	archivePath := filepath.Join(t.TempDir(), "fork.zip")
	writeBackup(t, archivePath, metadata(7, "linux", true), dbPath, true)

	report := inspectFixture(t, fixture, archivePath)
	if !report.Restorable {
		t.Fatalf("blockers = %+v", report.Blockers)
	}
	if !report.Database.Chain.Checked || report.Database.Chain.Status != "fork" || !report.Database.Chain.Repairable {
		t.Fatalf("chain = %+v", report.Database.Chain)
	}
	if !hasCategory(report.Warnings, "backup-chain") {
		t.Fatalf("warnings = %+v", report.Warnings)
	}
}

func TestInspectRejectsUnrepairableFork(t *testing.T) {
	fixture := newFixture(t)
	dbPath := filepath.Join(t.TempDir(), "fork.sqlite")
	handle, err := sqlitex.OpenReadWrite(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := handle.SQL.Exec("CREATE TABLE __drizzle_migrations (id INTEGER PRIMARY KEY AUTOINCREMENT, hash text NOT NULL, created_at numeric NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	if _, err := handle.SQL.Exec("INSERT INTO __drizzle_migrations (hash, created_at) VALUES ('stale', 1)"); err != nil {
		t.Fatal(err)
	}
	handle.Close()
	archivePath := filepath.Join(t.TempDir(), "fork-missing.zip")
	writeBackup(t, archivePath, metadata(7, "linux", true), dbPath, true)

	report := inspectFixture(t, fixture, archivePath)
	if report.Restorable {
		t.Fatal("a fork missing expected objects must not be restorable")
	}
	if !hasCategory(report.Blockers, "backup-chain") {
		t.Fatalf("blockers = %+v", report.Blockers)
	}
}

func TestInspectDoesNotWarnAboutFutureMigrations(t *testing.T) {
	fixture := newFixture(t)
	writeSecondMigration(t, fixture.chain)
	dbPath := makeDatabase(t, fixture.chain)
	archivePath := filepath.Join(t.TempDir(), "older.zip")
	writeBackup(t, archivePath, metadata(7, "linux", true), dbPath, true)

	report := inspectFixture(t, fixture, archivePath)
	if !report.Restorable {
		t.Fatalf("blockers = %+v", report.Blockers)
	}
	if report.Database.Chain.Status != "prefix" || report.Database.Chain.Applied != 1 || report.Database.Chain.Bundled != 2 {
		t.Fatalf("chain = %+v", report.Database.Chain)
	}
	if hasCategory(report.Warnings, "backup-schema") {
		t.Fatalf("an older backup must not warn about migrations it has not reached: %+v", report.Warnings)
	}
}

func writeSecondMigration(t *testing.T, folder string) {
	t.Helper()
	const sql = "CREATE TABLE note (id INTEGER PRIMARY KEY);"
	if err := os.WriteFile(filepath.Join(folder, "0001_note.sql"), []byte(sql), 0o600); err != nil {
		t.Fatal(err)
	}
	journal, _ := json.Marshal(map[string]any{
		"version": "7",
		"dialect": "sqlite",
		"entries": []map[string]any{
			{"idx": 0, "tag": "0000_probe", "when": 1700000000000, "breakpoints": true},
			{"idx": 1, "tag": "0001_note", "when": 1700000001000, "breakpoints": true},
		},
	})
	if err := os.WriteFile(filepath.Join(folder, "meta", "_journal.json"), journal, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestDiscoverReadsPreference(t *testing.T) {
	userData := filepath.Join(t.TempDir(), "CherryStudio")
	dbPath := paths.Database(userData)
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		t.Fatal(err)
	}
	handle, err := sqlitex.OpenReadWrite(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	backupDir := filepath.Join(t.TempDir(), "backups")
	if _, err := handle.SQL.Exec("CREATE TABLE preference (key TEXT PRIMARY KEY, value TEXT)"); err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(backupDir)
	if _, err := handle.SQL.Exec("INSERT INTO preference (key, value) VALUES (?, ?)", "data.backup.local.dir", string(encoded)); err != nil {
		t.Fatal(err)
	}
	handle.Close()
	if err := os.MkdirAll(backupDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"cherry-studio.20260101000000.host.mac.zip", "other.zip"} {
		if err := os.WriteFile(filepath.Join(backupDir, name), []byte("zip"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	discovery := Discover(userData)
	if discovery.Directory != backupDir {
		t.Fatalf("directory = %q", discovery.Directory)
	}
	if len(discovery.Files) != 2 {
		t.Fatalf("files = %+v", discovery.Files)
	}
}

func hasCategory(findings []model.Finding, category string) bool {
	for _, finding := range findings {
		if finding.Category == category {
			return true
		}
	}
	return false
}
