package migrationchain

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/CherryHQ/cherry-studio-doctor/internal/paths"
	"github.com/CherryHQ/cherry-studio-doctor/internal/sqlitex"
)

type testMigration struct {
	tag  string
	when int64
	sql  string
}

func writeBundle(t *testing.T, folder string, migrations []testMigration) {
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

func openTestDB(t *testing.T, path string) *sqlitex.DB {
	t.Helper()
	handle, err := sqlitex.OpenReadWrite(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(handle.Close)
	return handle
}

func createLedger(t *testing.T, handle *sqlitex.DB) {
	t.Helper()
	if _, err := handle.SQL.Exec("CREATE TABLE __drizzle_migrations (id INTEGER PRIMARY KEY AUTOINCREMENT, hash text NOT NULL, created_at numeric NOT NULL)"); err != nil {
		t.Fatal(err)
	}
}

func insertLedger(t *testing.T, handle *sqlitex.DB, rows []Row) {
	t.Helper()
	for _, row := range rows {
		if _, err := handle.SQL.Exec("INSERT INTO __drizzle_migrations (hash, created_at) VALUES (?, ?)", row.Hash, row.CreatedAt); err != nil {
			t.Fatal(err)
		}
	}
}

func readLedgerRows(t *testing.T, handle *sqlitex.DB) []Row {
	t.Helper()
	rows, err := handle.SQL.Query("SELECT id, hash, created_at FROM __drizzle_migrations ORDER BY rowid")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var ledger []Row
	for rows.Next() {
		var row Row
		if err := rows.Scan(&row.ID, &row.Hash, &row.CreatedAt); err != nil {
			t.Fatal(err)
		}
		ledger = append(ledger, row)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return ledger
}

func ledgerFrom(entries []Entry) []Row {
	rows := make([]Row, 0, len(entries))
	for index, entry := range entries {
		rows = append(rows, Row{ID: sql.NullInt64{Int64: int64(index + 1), Valid: true}, Hash: entry.Hash, CreatedAt: entry.When})
	}
	return rows
}

func testChain() []testMigration {
	return []testMigration{
		{tag: "0000_probe", when: 1700000000000, sql: "CREATE TABLE probe (id INTEGER PRIMARY KEY);\n--> statement-breakpoint\nCREATE INDEX probe_label ON probe (id);"},
		{tag: "0001_note", when: 1700000001000, sql: "CREATE TABLE note (id INTEGER PRIMARY KEY, body TEXT NOT NULL);"},
		{tag: "0002_touch", when: 1700000002000, sql: "CREATE TABLE touch (probe_id INTEGER REFERENCES probe (id));"},
	}
}

func TestLocateFindsBundledChain(t *testing.T) {
	root := t.TempDir()
	exe := filepath.Join(root, "cherry-studio")
	writeBundle(t, filepath.Join(root, "resources", "migrations", "sqlite-drizzle"), nil)
	folder, err := Locate(paths.Linux, exe, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(root, "resources", "migrations", "sqlite-drizzle"); folder != want {
		t.Fatalf("folder = %q, want %q", folder, want)
	}

	darwinRoot := t.TempDir()
	darwinExe := filepath.Join(darwinRoot, "Cherry Studio.app", "Contents", "MacOS", "Cherry Studio")
	writeBundle(t, filepath.Join(darwinRoot, "Cherry Studio.app", "Contents", "Resources", "migrations", "sqlite-drizzle"), nil)
	folder, err = Locate(paths.Darwin, darwinExe, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(darwinRoot, "Cherry Studio.app", "Contents", "Resources", "migrations", "sqlite-drizzle"); folder != want {
		t.Fatalf("darwin folder = %q, want %q", folder, want)
	}
}

func TestLocateRejectsMissingChain(t *testing.T) {
	if _, err := Locate(paths.Linux, filepath.Join(t.TempDir(), "cherry-studio"), ""); err == nil {
		t.Fatal("expected an error when no bundled chain exists")
	}
	if _, err := Locate(paths.Linux, "", ""); err == nil {
		t.Fatal("expected an error without an executable")
	}
}

func TestLocateUsesSuppliedChain(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "staged", "sqlite-drizzle")
	writeBundle(t, folder, nil)
	found, err := Locate(paths.Linux, "", folder)
	if err != nil {
		t.Fatal(err)
	}
	if found != folder {
		t.Fatalf("folder = %q, want %q", found, folder)
	}
	if _, err := Locate(paths.Linux, "", filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("expected an error for a supplied chain without a journal")
	}
}

func TestLoadHashesTheWholeFile(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "chain")
	chain := []testMigration{{tag: "0000_probe", when: 42, sql: "SELECT 1;\n--> statement-breakpoint\nSELECT 2;"}}
	writeBundle(t, folder, chain)
	entries, err := Load(folder)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %d", len(entries))
	}
	sum := sha256.Sum256([]byte(chain[0].sql))
	if entries[0].Hash != hex.EncodeToString(sum[:]) {
		t.Fatalf("hash = %q", entries[0].Hash)
	}
	if entries[0].When != 42 || len(entries[0].SQL) != 2 {
		t.Fatalf("entry = %+v", entries[0])
	}
}

func TestInspectClassifiesLedger(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "chain")
	writeBundle(t, folder, testChain())
	entries, err := Load(folder)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name    string
		ledger  []Row
		status  Status
		unknown int
	}{
		{name: "prefix", ledger: ledgerFrom(entries[:2]), status: StatusPrefix},
		{name: "complete", ledger: ledgerFrom(entries), status: StatusPrefix},
		{name: "ahead", ledger: append(ledgerFrom(entries), Row{ID: sql.NullInt64{Int64: 4, Valid: true}, Hash: "future", CreatedAt: 99}), status: StatusAhead},
		{name: "fork", ledger: []Row{{ID: sql.NullInt64{Int64: 1, Valid: true}, Hash: entries[0].Hash, CreatedAt: entries[0].When}, {ID: sql.NullInt64{Int64: 2, Valid: true}, Hash: "other", CreatedAt: 7}}, status: StatusFork, unknown: 1},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "cherrystudio.sqlite")
			handle := openTestDB(t, path)
			createLedger(t, handle)
			insertLedger(t, handle, testCase.ledger)
			view, err := Inspect(handle.SQL, folder)
			if err != nil {
				t.Fatal(err)
			}
			if view.Status != testCase.status {
				t.Fatalf("status = %s, want %s (unknown %v)", view.Status, testCase.status, view.Unknown)
			}
			if len(view.Unknown) != testCase.unknown {
				t.Fatalf("unknown = %v", view.Unknown)
			}
		})
	}
}

func TestInspectReportsMissingLedger(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "chain")
	writeBundle(t, folder, testChain())
	handle := openTestDB(t, filepath.Join(t.TempDir(), "cherrystudio.sqlite"))
	if _, err := Inspect(handle.SQL, folder); err != ErrNoLedger {
		t.Fatalf("err = %v, want ErrNoLedger", err)
	}
}

func TestContainsComparesTheLiveSchema(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "chain")
	writeBundle(t, folder, testChain())
	entries, err := Load(folder)
	if err != nil {
		t.Fatal(err)
	}

	applied := openTestDB(t, filepath.Join(t.TempDir(), "cherrystudio.sqlite"))
	for _, entry := range entries {
		for _, statement := range entry.SQL {
			if _, err := applied.SQL.Exec(statement); err != nil {
				t.Fatal(err)
			}
		}
	}
	ok, missing, err := Contains(applied.SQL, entries)
	if err != nil {
		t.Fatal(err)
	}
	if !ok || len(missing) != 0 {
		t.Fatalf("ok = %v, missing = %v", ok, missing)
	}
	applied.Close()

	empty := openTestDB(t, filepath.Join(t.TempDir(), "cherrystudio.sqlite"))
	ok, missing, err = Contains(empty.SQL, entries)
	if err != nil {
		t.Fatal(err)
	}
	if ok || len(missing) == 0 {
		t.Fatalf("ok = %v, missing = %v", ok, missing)
	}
	empty.Close()

	partial := openTestDB(t, filepath.Join(t.TempDir(), "cherrystudio.sqlite"))
	if _, err := partial.SQL.Exec("CREATE TABLE probe (id INTEGER PRIMARY KEY)"); err != nil {
		t.Fatal(err)
	}
	ok, missing, err = Contains(partial.SQL, entries)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatalf("missing = %v", missing)
	}
	found := false
	for _, name := range missing {
		if name == "index probe_label" {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing = %v, want the absent index", missing)
	}
}

func TestRewriteLedgerAndUndo(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "chain")
	writeBundle(t, folder, testChain())
	entries, err := Load(folder)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "cherrystudio.sqlite")
	handle := openTestDB(t, path)
	createLedger(t, handle)
	previous := []Row{{ID: sql.NullInt64{Int64: 1, Valid: true}, Hash: "stale", CreatedAt: 5}, {ID: sql.NullInt64{Int64: 2, Valid: true}, Hash: "other", CreatedAt: 6}}
	insertLedger(t, handle, previous)
	handle.Close()

	change, err := RewriteLedger(path, entries)
	if err != nil {
		t.Fatal(err)
	}
	if len(change.Previous) != 2 || change.Previous[0].Hash != "stale" || change.Previous[1].CreatedAt != 6 {
		t.Fatalf("change = %+v", change)
	}
	handle = openTestDB(t, path)
	rewritten := readLedgerRows(t, handle)
	if len(rewritten) != len(entries) {
		t.Fatalf("rows = %d, want %d", len(rewritten), len(entries))
	}
	for index, entry := range entries {
		if rewritten[index].Hash != entry.Hash || rewritten[index].CreatedAt != entry.When {
			t.Fatalf("row %d = %+v, want hash %s when %d", index, rewritten[index], entry.Hash, entry.When)
		}
	}
	handle.Close()

	if err := UndoLedger(path, change); err != nil {
		t.Fatal(err)
	}
	handle = openTestDB(t, path)
	restored := readLedgerRows(t, handle)
	handle.Close()
	if len(restored) != len(previous) {
		t.Fatalf("rows = %d, want %d", len(restored), len(previous))
	}
	for index, row := range previous {
		if restored[index] != row {
			t.Fatalf("row %d = %+v, want %+v", index, restored[index], row)
		}
	}
}

func TestLedgerWithDrizzleSerialIDs(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "chain")
	writeBundle(t, folder, testChain())
	entries, err := Load(folder)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "cherrystudio.sqlite")
	handle := openTestDB(t, path)
	// This is the DDL drizzle runs on SQLite. "SERIAL" is not a rowid alias,
	// so every inserted row keeps a NULL id.
	if _, err := handle.SQL.Exec(`CREATE TABLE "__drizzle_migrations" (id SERIAL PRIMARY KEY, hash text NOT NULL, created_at numeric)`); err != nil {
		t.Fatal(err)
	}
	insertLedger(t, handle, []Row{{Hash: "stale", CreatedAt: 5}, {Hash: "other", CreatedAt: 6}})
	view, err := Inspect(handle.SQL, folder)
	if err != nil {
		t.Fatal(err)
	}
	if view.Status != StatusFork {
		t.Fatalf("status = %s", view.Status)
	}
	handle.Close()

	if _, err := RewriteLedger(path, entries); err != nil {
		t.Fatal(err)
	}
	handle = openTestDB(t, path)
	rewritten := readLedgerRows(t, handle)
	handle.Close()
	for _, row := range rewritten {
		if row.ID.Valid {
			t.Fatalf("rewritten id = %+v, want NULL like drizzle", row.ID)
		}
	}
}
