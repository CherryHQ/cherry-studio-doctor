package preflight

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CherryHQ/cherry-studio-doctor/internal/testdb"
)

func TestDiagnoseHealthyDatabase(t *testing.T) {
	dbPath := testdb.Create(t, testdb.Options{Migrations: 3})
	result := Database(dbPath)
	if result.Missing {
		t.Fatal("database should not be missing")
	}
	categories := map[string]string{}
	for _, finding := range result.Findings {
		categories[finding.Category] = string(finding.Severity)
	}
	if categories["database-integrity"] != "info" {
		t.Fatalf("integrity finding = %+v", categories)
	}
	if categories["migrations"] != "info" {
		t.Fatalf("migrations finding = %+v", categories)
	}
}

func TestDiagnoseEmptyAndMissingDatabase(t *testing.T) {
	empty := filepath.Join(t.TempDir(), "Data", "cherrystudio.sqlite")
	if err := os.MkdirAll(filepath.Dir(empty), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	result := Database(empty)
	if !hasCategory(result, "database-empty") {
		t.Fatalf("findings = %+v", result.Findings)
	}

	missing := Database(filepath.Join(t.TempDir(), "nope.sqlite"))
	if !missing.Missing || !hasCategory(missing, "database-missing") {
		t.Fatalf("findings = %+v", missing.Findings)
	}
}

func TestDatabaseWithoutMigrationTableIsDrift(t *testing.T) {
	path := filepath.Join(t.TempDir(), "Data", "cherrystudio.sqlite")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("CREATE TABLE topic (id TEXT PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	db.Close()

	result := Database(path)
	if !hasCategory(result, "migration-drift") {
		t.Fatalf("findings = %+v", result.Findings)
	}
	if hasCategory(result, "database-corrupt") {
		t.Fatalf("healthy database flagged as corrupt: %+v", result.Findings)
	}
}

func TestJournalStates(t *testing.T) {
	for _, status := range []string{"idle", "complete", "completed", "done"} {
		userData := t.TempDir()
		writeJournal(t, userData, `{"status":"`+status+`"}`)
		if findings := Journal(userData); len(findings) != 0 {
			t.Fatalf("status %s produced %+v", status, findings)
		}
	}
	userData := t.TempDir()
	writeJournal(t, userData, `{"status":"staging"}`)
	findings := Journal(userData)
	if len(findings) != 1 || findings[0].Category != "restore-journal" || !strings.Contains(findings[0].Summary, "staging") {
		t.Fatalf("findings = %+v", findings)
	}

	broken := t.TempDir()
	writeJournal(t, broken, `{not json`)
	findings = Journal(broken)
	if len(findings) != 1 || !strings.Contains(findings[0].Summary, "cannot be parsed") {
		t.Fatalf("findings = %+v", findings)
	}
}

func TestLogsFindsTheLatestFatalEntry(t *testing.T) {
	dir := t.TempDir()
	for index := 0; index < 5; index++ {
		name := filepath.Join(dir, "main-error-"+string(rune('a'+index))+".log")
		if err := os.WriteFile(name, []byte("warning: nothing\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	fatal := filepath.Join(dir, "main-error-e.log")
	if err := os.WriteFile(fatal, []byte("ok\nFatal: database initialization failed\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	findings := Logs(dir)
	if len(findings) != 1 || findings[0].Category != "logs-fatal" {
		t.Fatalf("findings = %+v", findings)
	}
	if !strings.Contains(findings[0].Evidence, "database initialization failed") {
		t.Fatalf("evidence = %s", findings[0].Evidence)
	}
}

func TestDataDirectoryWritability(t *testing.T) {
	userData := t.TempDir()
	if findings := DataDirectory(userData); len(findings) != 1 || findings[0].Category != "data-unwritable" {
		t.Fatalf("findings = %+v", findings)
	}
	if err := os.MkdirAll(filepath.Join(userData, "Data"), 0o700); err != nil {
		t.Fatal(err)
	}
	if findings := DataDirectory(userData); len(findings) != 0 {
		t.Fatalf("findings = %+v", findings)
	}
}

func TestFingerprintReadsHeadOnly(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file.bin")
	data := make([]byte, 100*1024)
	for index := range data {
		data[index] = byte(index)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	first, err := Fingerprint(path)
	if err != nil {
		t.Fatal(err)
	}
	data[headBytes] = 255
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	second, err := Fingerprint(path)
	if err != nil {
		t.Fatal(err)
	}
	if first.HeadSHA256 != second.HeadSHA256 {
		t.Fatal("fingerprint should only hash the first 64 KiB")
	}
	if second.Size != int64(len(data)) {
		t.Fatalf("size = %d", second.Size)
	}
}

func writeJournal(t *testing.T, userData, content string) {
	t.Helper()
	dir := filepath.Join(userData, "Data")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "restore-journal.json"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func hasCategory(result Result, category string) bool {
	for _, finding := range result.Findings {
		if finding.Category == category {
			return true
		}
	}
	return false
}
