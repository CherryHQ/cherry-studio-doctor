package session

import (
	"archive/zip"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CherryHQ/cherry-studio-doctor/internal/migrationchain"
	"github.com/CherryHQ/cherry-studio-doctor/internal/paths"
	"github.com/CherryHQ/cherry-studio-doctor/internal/sqlitex"
)

type sessionTestMigration struct {
	tag  string
	when int64
	sql  string
}

func writeBundledChain(t *testing.T, folder string, migrations []sessionTestMigration) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(folder, "meta"), 0o700); err != nil {
		t.Fatal(err)
	}
	entries := make([]map[string]any, 0, len(migrations))
	for index, migration := range migrations {
		entries = append(entries, map[string]any{"idx": index, "tag": migration.tag, "when": migration.when, "breakpoints": true})
		if err := os.WriteFile(filepath.Join(folder, migration.tag+".sql"), []byte(migration.sql), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	data, err := json.Marshal(map[string]any{"version": "7", "dialect": "sqlite", "entries": entries})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(folder, "meta", "_journal.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func openSessionTestDB(t *testing.T, path string) *sqlitex.DB {
	t.Helper()
	handle, err := sqlitex.OpenReadWrite(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(handle.Close)
	return handle
}

func createSessionLedger(t *testing.T, handle *sqlitex.DB, hashes ...string) {
	t.Helper()
	if _, err := handle.SQL.Exec("CREATE TABLE \"__drizzle_migrations\" (id SERIAL PRIMARY KEY, hash text NOT NULL, created_at numeric)"); err != nil {
		t.Fatal(err)
	}
	for _, hash := range hashes {
		if _, err := handle.SQL.Exec("INSERT INTO __drizzle_migrations (hash, created_at) VALUES (?, 1)", hash); err != nil {
			t.Fatal(err)
		}
	}
}

func writeSessionBackup(t *testing.T, archivePath, dbPath string) {
	t.Helper()
	metadata, _ := json.Marshal(map[string]any{
		"version":   7,
		"appName":   "Cherry Studio",
		"platform":  "linux",
		"resources": map[string]bool{"data": true, "cache": true},
	})
	file, err := os.Create(archivePath)
	if err != nil {
		t.Fatal(err)
	}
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
	write("metadata.json", metadata)
	write("cache.json", []byte("{}"))
	database, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	write("Data/cherrystudio.sqlite", database)
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
}

func newInterruptedSession(t *testing.T, userData, executable string) *Session {
	t.Helper()
	s, err := New(Config{
		Platform:      paths.Linux,
		Home:          t.TempDir(),
		Env:           map[string]string{},
		UserData:      userData,
		Executable:    executable,
		SessionDir:    filepath.Join(t.TempDir(), "doctor-session"),
		SkipRelaunch:  true,
		SkipBootCheck: true,
		Headless:      true,
		Locale:        "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestMigrationForkRepairRewritesTheLedger(t *testing.T) {
	root := t.TempDir()
	executable := filepath.Join(root, "cherry-studio")
	folder := filepath.Join(root, "resources", "migrations", "sqlite-drizzle")
	writeBundledChain(t, folder, []sessionTestMigration{
		{tag: "0000_probe", when: 1700000000000, sql: "CREATE TABLE probe (id INTEGER PRIMARY KEY);\n--> statement-breakpoint\nCREATE INDEX probe_label ON probe (id);"},
		{tag: "0001_note", when: 1700000001000, sql: "CREATE TABLE note (id INTEGER PRIMARY KEY, body TEXT NOT NULL);"},
	})
	entries, err := migrationchain.Load(folder)
	if err != nil {
		t.Fatal(err)
	}

	userData := t.TempDir()
	dbPath := filepath.Join(userData, "Data", "cherrystudio.sqlite")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		t.Fatal(err)
	}
	handle := openSessionTestDB(t, dbPath)
	if _, err := handle.SQL.Exec("CREATE TABLE probe (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	if _, err := handle.SQL.Exec("CREATE INDEX probe_label ON probe (id)"); err != nil {
		t.Fatal(err)
	}
	if _, err := handle.SQL.Exec("CREATE TABLE note (id INTEGER PRIMARY KEY, body TEXT NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	createSessionLedger(t, handle, "stale")
	handle.Close()

	s := newInterruptedSession(t, userData, executable)
	if err := s.Prepare(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	snapshot := s.Snapshot()
	if snapshot.Phase != PhaseReady || !snapshot.ModelFree || s.migration == nil || !s.migration.View.Repairable {
		t.Fatalf("phase = %s, modelFree = %v, migration = %+v", snapshot.Phase, snapshot.ModelFree, s.migration)
	}
	hasFinding := false
	for _, finding := range snapshot.Findings {
		if finding.Category == "migration-ledger" {
			hasFinding = true
		}
	}
	if !hasFinding {
		t.Fatalf("findings = %+v", snapshot.Findings)
	}

	if err := s.Start(t.Context(), StartRequest{}); err != nil {
		t.Fatal(err)
	}
	snapshot = s.Snapshot()
	if snapshot.Phase != PhaseSucceeded || snapshot.Outcome != "succeeded" {
		t.Fatalf("phase = %s, outcome = %s, error = %s", snapshot.Phase, snapshot.Outcome, snapshot.Error)
	}
	if snapshot.Backup == nil || !snapshot.CanRollback {
		t.Fatalf("backup = %+v, canRollback = %v", snapshot.Backup, snapshot.CanRollback)
	}

	read := openSessionTestDB(t, dbPath)
	defer read.Close()
	rows, err := read.SQL.Query("SELECT hash, created_at FROM __drizzle_migrations ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var repaired []struct {
		hash string
		when int64
	}
	for rows.Next() {
		var row struct {
			hash string
			when int64
		}
		if err := rows.Scan(&row.hash, &row.when); err != nil {
			t.Fatal(err)
		}
		repaired = append(repaired, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(repaired) != len(entries) {
		t.Fatalf("rows = %d, want %d", len(repaired), len(entries))
	}
	for index, entry := range entries {
		if repaired[index].hash != entry.Hash || repaired[index].when != entry.When {
			t.Fatalf("row %d = %+v, want %s/%d", index, repaired[index], entry.Hash, entry.When)
		}
	}
}

func TestUnverifiableForkIsNotRewritten(t *testing.T) {
	root := t.TempDir()
	executable := filepath.Join(root, "cherry-studio")
	folder := filepath.Join(root, "resources", "migrations", "sqlite-drizzle")
	writeBundledChain(t, folder, []sessionTestMigration{
		{tag: "0000_probe", when: 1700000000000, sql: "CREATE TABLE probe (id INTEGER PRIMARY KEY);"},
		{tag: "0001_note", when: 1700000001000, sql: "CREATE TABLE note (id INTEGER PRIMARY KEY);"},
	})

	userData := t.TempDir()
	dbPath := filepath.Join(userData, "Data", "cherrystudio.sqlite")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		t.Fatal(err)
	}
	handle := openSessionTestDB(t, dbPath)
	if _, err := handle.SQL.Exec("CREATE TABLE probe (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	createSessionLedger(t, handle, "stale")
	handle.Close()

	s := newInterruptedSession(t, userData, executable)
	if err := s.Prepare(t.Context(), false); err == nil {
		t.Fatal("expected Prepare to stop without a provider")
	}
	snapshot := s.Snapshot()
	if snapshot.Phase != PhaseFailed {
		t.Fatalf("phase = %s", snapshot.Phase)
	}
	if s.migration == nil || s.migration.View.Repairable || snapshot.ModelFree {
		t.Fatalf("migration = %+v, modelFree = %v", s.migration, snapshot.ModelFree)
	}
	blocked := false
	for _, finding := range snapshot.Findings {
		if finding.Category == "migration-ledger" && strings.Contains(finding.Summary, "will not rewrite") {
			blocked = true
		}
	}
	if !blocked {
		t.Fatalf("findings = %+v", snapshot.Findings)
	}

	read := openSessionTestDB(t, dbPath)
	defer read.Close()
	var count int
	if err := read.SQL.QueryRow("SELECT COUNT(*) FROM __drizzle_migrations").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("ledger rows = %d, want the untouched row", count)
	}
}

func TestRestoreBackupDiscardsThePreparedPlan(t *testing.T) {
	root := t.TempDir()
	executable := filepath.Join(root, "cherry-studio")
	folder := filepath.Join(root, "resources", "migrations", "sqlite-drizzle")
	writeBundledChain(t, folder, []sessionTestMigration{
		{tag: "0000_probe", when: 1700000000000, sql: "CREATE TABLE probe (id INTEGER PRIMARY KEY);\n--> statement-breakpoint\nCREATE INDEX probe_label ON probe (id);"},
		{tag: "0001_note", when: 1700000001000, sql: "CREATE TABLE note (id INTEGER PRIMARY KEY, body TEXT NOT NULL);"},
	})
	entries, err := migrationchain.Load(folder)
	if err != nil {
		t.Fatal(err)
	}

	userData := t.TempDir()
	dbPath := filepath.Join(userData, "Data", "cherrystudio.sqlite")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		t.Fatal(err)
	}
	handle := openSessionTestDB(t, dbPath)
	if _, err := handle.SQL.Exec("CREATE TABLE probe (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	if _, err := handle.SQL.Exec("CREATE INDEX probe_label ON probe (id)"); err != nil {
		t.Fatal(err)
	}
	if _, err := handle.SQL.Exec("CREATE TABLE note (id INTEGER PRIMARY KEY, body TEXT NOT NULL)"); err != nil {
		t.Fatal(err)
	}
	createSessionLedger(t, handle, "stale")
	handle.Close()

	archivePath := filepath.Join(t.TempDir(), "fork.zip")
	writeSessionBackup(t, archivePath, dbPath)

	s := newInterruptedSession(t, userData, executable)
	if err := s.Prepare(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if s.migration == nil || !s.migration.View.Repairable {
		t.Fatalf("migration plan = %+v", s.migration)
	}

	result, err := s.RestoreBackup(archivePath, "RESTORE")
	if err != nil {
		t.Fatalf("restore: %v", err)
	}
	if !result.LedgerRepaired {
		t.Fatalf("the forked ledger was not repaired: %+v", result)
	}
	snapshot := s.Snapshot()
	if snapshot.Phase != PhaseInit || s.migration != nil || snapshot.CanRollback {
		t.Fatalf("phase = %s, migration = %+v, canRollback = %v", snapshot.Phase, s.migration, snapshot.CanRollback)
	}
	if len(snapshot.Findings) != 1 || snapshot.Findings[0].Category != "restore-complete" {
		t.Fatalf("findings = %+v", snapshot.Findings)
	}
	if snapshot.Findings[0].Evidence != result.Backup.Path {
		t.Fatalf("finding evidence = %q, want recovery archive %q", snapshot.Findings[0].Evidence, result.Backup.Path)
	}
	if err := s.Start(t.Context(), StartRequest{}); err == nil {
		t.Fatal("Start must not reuse the replaced database's plan")
	}

	read := openSessionTestDB(t, dbPath)
	defer read.Close()
	rows, err := read.SQL.Query("SELECT hash FROM __drizzle_migrations ORDER BY rowid")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var hashes []string
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			t.Fatal(err)
		}
		hashes = append(hashes, hash)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if len(hashes) != len(entries) {
		t.Fatalf("ledger rows = %d, want %d", len(hashes), len(entries))
	}
	for index, entry := range entries {
		if hashes[index] != entry.Hash {
			t.Fatalf("ledger row %d = %s, want %s", index, hashes[index], entry.Hash)
		}
	}
}

func TestInterruptedJobsAreCancelled(t *testing.T) {
	userData := t.TempDir()
	dbPath := filepath.Join(userData, "Data", "cherrystudio.sqlite")
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		t.Fatal(err)
	}
	handle := openSessionTestDB(t, dbPath)
	if _, err := handle.SQL.Exec(`CREATE TABLE job (
		id TEXT PRIMARY KEY,
		type TEXT NOT NULL,
		status TEXT NOT NULL,
		started_at INTEGER,
		finished_at INTEGER,
		updated_at INTEGER,
		error TEXT,
		attempt INTEGER NOT NULL DEFAULT 0
	)`); err != nil {
		t.Fatal(err)
	}
	if _, err := handle.SQL.Exec("INSERT INTO job (id, type, status, started_at, attempt) VALUES ('job-1', 'chat-summary', 'running', 111, 1)"); err != nil {
		t.Fatal(err)
	}
	if _, err := handle.SQL.Exec("INSERT INTO job (id, type, status, attempt) VALUES ('job-2', 'embedding', 'pending', 0)"); err != nil {
		t.Fatal(err)
	}
	handle.Close()

	s := newInterruptedSession(t, userData, filepath.Join(t.TempDir(), "cherry-studio"))
	if err := s.Prepare(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	snapshot := s.Snapshot()
	if snapshot.Phase != PhaseReady || !snapshot.ModelFree || s.interrupted == nil || len(s.interrupted.Running) != 1 {
		t.Fatalf("phase = %s, modelFree = %v, interrupted = %+v", snapshot.Phase, snapshot.ModelFree, s.interrupted)
	}
	found := false
	for _, finding := range snapshot.Findings {
		if finding.Category == "job-interrupted" {
			found = true
		}
	}
	if !found {
		t.Fatalf("findings = %+v", snapshot.Findings)
	}

	if err := s.Start(t.Context(), StartRequest{}); err != nil {
		t.Fatal(err)
	}
	snapshot = s.Snapshot()
	if snapshot.Phase != PhaseSucceeded || snapshot.Outcome != "succeeded" {
		t.Fatalf("phase = %s, outcome = %s, error = %s", snapshot.Phase, snapshot.Outcome, snapshot.Error)
	}

	read := openSessionTestDB(t, dbPath)
	defer read.Close()
	var status string
	var started, finished sql.NullInt64
	var failure sql.NullString
	if err := read.SQL.QueryRow("SELECT status, started_at, finished_at, error FROM job WHERE id = 'job-1'").Scan(&status, &started, &finished, &failure); err != nil {
		t.Fatal(err)
	}
	if status != "cancelled" || !finished.Valid || !failure.Valid || !strings.Contains(failure.String, "JOB_CANCELLED") {
		t.Fatalf("job-1 = %s finished %v error %q", status, finished, failure.String)
	}
	if started.Int64 != 111 {
		t.Fatalf("started_at = %v", started)
	}
	var pending string
	if err := read.SQL.QueryRow("SELECT status FROM job WHERE id = 'job-2'").Scan(&pending); err != nil {
		t.Fatal(err)
	}
	if pending != "pending" {
		t.Fatalf("job-2 = %s", pending)
	}
}
