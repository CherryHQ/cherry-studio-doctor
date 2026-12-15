// Package migrationchain reconciles the live __drizzle_migrations ledger with
// the migration chain bundled in the installed Cherry Studio app.
package migrationchain

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/CherryHQ/cherry-studio-doctor/internal/paths"
	"github.com/CherryHQ/cherry-studio-doctor/internal/sqlitex"
)

type Status string

const (
	// StatusPrefix means the ledger is an in-order prefix of the bundled chain,
	// so drizzle can apply the remainder on its own.
	StatusPrefix Status = "prefix"
	// StatusAhead means the database was migrated by a newer build.
	StatusAhead Status = "ahead"
	// StatusFork means the recorded chain diverges from the bundled one.
	StatusFork Status = "fork"
)

// ErrNoLedger reports a database without a __drizzle_migrations table.
var ErrNoLedger = errors.New("no migration ledger")

type Entry struct {
	Tag  string
	When int64
	Hash string
	SQL  []string
}

type Row struct {
	// ID is NULL for every row drizzle inserts: its SQLite ledger declares
	// "id SERIAL PRIMARY KEY", which is not a rowid alias.
	ID        sql.NullInt64
	Hash      string
	CreatedAt int64
}

type View struct {
	Folder string
	Status Status
	// Entries is the bundled chain, used to repair the ledger.
	Entries []Entry
	Ledger  []Row
	// Unknown lists ledger hashes that do not belong to the bundled chain.
	Unknown []string
	// Missing lists live objects the bundled chain expects but the database
	// does not have. A non-empty list forbids rewriting the ledger.
	Missing []string
	// Repairable is set when the schema contains every bundled object, so the
	// ledger may be rewritten.
	Repairable bool
}

// Locate finds the migration folder shipped with the installed app. When
// migrations is set it names the app's sqlite-drizzle folder directly.
func Locate(platform paths.Platform, executable, migrations string) (string, error) {
	if migrations != "" {
		if _, err := os.Stat(filepath.Join(migrations, "meta", "_journal.json")); err == nil {
			return migrations, nil
		}
		return "", errors.New("the migration chain was not found at " + migrations)
	}
	if executable == "" {
		return "", errors.New("the app executable is unknown")
	}
	dir := filepath.Dir(executable)
	var roots []string
	if platform == paths.Darwin {
		// <App>.app/Contents/MacOS/<binary> -> <App>.app/Contents/Resources
		roots = append(roots, filepath.Join(filepath.Dir(dir), "Resources"))
		roots = append(roots, filepath.Join(dir, "resources"))
	} else {
		roots = append(roots, filepath.Join(dir, "resources"))
		roots = append(roots, dir)
	}
	for _, root := range roots {
		folder := filepath.Join(root, "migrations", "sqlite-drizzle")
		if _, err := os.Stat(filepath.Join(folder, "meta", "_journal.json")); err == nil {
			return folder, nil
		}
	}
	return "", errors.New("the app's bundled migration chain was not found next to " + executable)
}

// Load reads the bundled chain and hashes each migration the way drizzle does.
func Load(folder string) ([]Entry, error) {
	data, err := os.ReadFile(filepath.Join(folder, "meta", "_journal.json"))
	if err != nil {
		return nil, err
	}
	var journal struct {
		Entries []struct {
			Tag  string `json:"tag"`
			When int64  `json:"when"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(data, &journal); err != nil {
		return nil, err
	}
	entries := make([]Entry, 0, len(journal.Entries))
	for _, item := range journal.Entries {
		content, err := os.ReadFile(filepath.Join(folder, item.Tag+".sql"))
		if err != nil {
			return nil, err
		}
		sum := sha256.Sum256(content)
		entries = append(entries, Entry{
			Tag:  item.Tag,
			When: item.When,
			Hash: hex.EncodeToString(sum[:]),
			SQL:  splitStatements(string(content)),
		})
	}
	return entries, nil
}

func splitStatements(content string) []string {
	parts := strings.Split(content, "--> statement-breakpoint")
	out := make([]string, 0, len(parts))
	for _, part := range parts {
		if strings.TrimSpace(part) != "" {
			out = append(out, part)
		}
	}
	return out
}

// Inspect classifies the live ledger against the bundled chain.
func Inspect(db *sql.DB, folder string) (View, error) {
	entries, err := Load(folder)
	if err != nil {
		return View{}, err
	}
	ledger, err := readLedger(db)
	if err != nil {
		return View{}, err
	}
	view := View{Folder: folder, Entries: entries, Ledger: ledger}
	view.Status, view.Unknown = classify(ledger, entries)
	return view, nil
}

func classify(ledger []Row, entries []Entry) (Status, []string) {
	known := make(map[string]bool, len(entries))
	for _, entry := range entries {
		known[entry.Hash] = true
	}
	var unknown []string
	for _, row := range ledger {
		if !known[row.Hash] {
			unknown = append(unknown, row.Hash)
		}
	}
	shared := len(ledger)
	if len(entries) < shared {
		shared = len(entries)
	}
	prefix := true
	for index := 0; index < shared; index++ {
		if ledger[index].Hash != entries[index].Hash {
			prefix = false
			break
		}
	}
	switch {
	case prefix && len(ledger) <= len(entries):
		return StatusPrefix, nil
	case prefix:
		return StatusAhead, nil
	default:
		return StatusFork, unknown
	}
}

func readLedger(db *sql.DB) ([]Row, error) {
	rows, err := db.Query("SELECT id, hash, created_at FROM __drizzle_migrations ORDER BY rowid")
	if err != nil {
		if sqlitex.IsNoSuchTable(err) {
			return nil, ErrNoLedger
		}
		return nil, err
	}
	defer rows.Close()
	var ledger []Row
	for rows.Next() {
		var row Row
		var created sql.NullFloat64
		if err := rows.Scan(&row.ID, &row.Hash, &created); err != nil {
			return nil, err
		}
		row.CreatedAt = int64(created.Float64)
		ledger = append(ledger, row)
	}
	return ledger, rows.Err()
}

// Contains reports whether the live database already has every object the
// bundled chain would create. The ledger may only be rewritten when it does.
func Contains(db *sql.DB, entries []Entry) (bool, []string, error) {
	expected, err := replay(entries)
	if err != nil {
		return false, nil, err
	}
	live, err := loadSchema(db)
	if err != nil {
		return false, nil, err
	}
	missing := compare(expected, live)
	return len(missing) == 0, missing, nil
}

type column struct {
	Type    string
	NotNull bool
	PK      bool
}

type schema struct {
	Tables      map[string]map[string]column
	Indexes     map[string]bool
	Views       map[string]bool
	Triggers    map[string]bool
	ForeignKeys map[string]bool
}

func replay(entries []Entry) (schema, error) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		return schema{}, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, entry := range entries {
		for _, statement := range entry.SQL {
			if _, err := db.Exec(statement); err != nil {
				return schema{}, fmt.Errorf("%s: %w", entry.Tag, err)
			}
		}
	}
	return loadSchema(db)
}

func loadSchema(db *sql.DB) (schema, error) {
	result := schema{
		Tables:      map[string]map[string]column{},
		Indexes:     map[string]bool{},
		Views:       map[string]bool{},
		Triggers:    map[string]bool{},
		ForeignKeys: map[string]bool{},
	}
	rows, err := db.Query("SELECT type, name FROM sqlite_master WHERE name NOT LIKE 'sqlite_%' AND name <> '__drizzle_migrations'")
	if err != nil {
		return result, err
	}
	var tables []string
	for rows.Next() {
		var kind, name string
		if err := rows.Scan(&kind, &name); err != nil {
			rows.Close()
			return result, err
		}
		switch kind {
		case "table":
			tables = append(tables, name)
		case "index":
			result.Indexes[name] = true
		case "view":
			result.Views[name] = true
		case "trigger":
			result.Triggers[name] = true
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return result, err
	}
	for _, table := range tables {
		columns, err := loadColumns(db, table)
		if err != nil {
			return result, err
		}
		result.Tables[table] = columns
		keys, err := loadForeignKeys(db, table)
		if err != nil {
			return result, err
		}
		for _, key := range keys {
			result.ForeignKeys[key] = true
		}
	}
	return result, nil
}

func loadColumns(db *sql.DB, table string) (map[string]column, error) {
	rows, err := db.Query("PRAGMA table_xinfo(" + sqlitex.QuoteIdentifier(table) + ")")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns := map[string]column{}
	for rows.Next() {
		var cid int
		var name, kind string
		var notNull, pk, hidden int
		var defaultValue any
		if err := rows.Scan(&cid, &name, &kind, &notNull, &defaultValue, &pk, &hidden); err != nil {
			return nil, err
		}
		if hidden != 0 {
			continue
		}
		columns[name] = column{Type: normalizeType(kind), NotNull: notNull != 0, PK: pk != 0}
	}
	return columns, rows.Err()
}

func loadForeignKeys(db *sql.DB, table string) ([]string, error) {
	rows, err := db.Query("PRAGMA foreign_key_list(" + sqlitex.QuoteIdentifier(table) + ")")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var keys []string
	for rows.Next() {
		var id, seq int
		var parent, from, to, onUpdate, onDelete, match string
		if err := rows.Scan(&id, &seq, &parent, &from, &to, &onUpdate, &onDelete, &match); err != nil {
			return nil, err
		}
		keys = append(keys, table+"|"+from+"|"+parent+"|"+to)
	}
	return keys, rows.Err()
}

func normalizeType(value string) string {
	return strings.ToUpper(strings.Join(strings.Fields(value), " "))
}

func compare(expected, live schema) []string {
	var missing []string
	for table, columns := range expected.Tables {
		actual, ok := live.Tables[table]
		if !ok {
			missing = append(missing, "table "+table)
			continue
		}
		for name, want := range columns {
			got, ok := actual[name]
			if !ok {
				missing = append(missing, "column "+table+"."+name)
				continue
			}
			if got.Type != want.Type || got.NotNull != want.NotNull || got.PK != want.PK {
				missing = append(missing, "column "+table+"."+name+" definition")
			}
		}
	}
	for name := range expected.Indexes {
		if !live.Indexes[name] {
			missing = append(missing, "index "+name)
		}
	}
	for name := range expected.Views {
		if !live.Views[name] {
			missing = append(missing, "view "+name)
		}
	}
	for name := range expected.Triggers {
		if !live.Triggers[name] {
			missing = append(missing, "trigger "+name)
		}
	}
	for key := range expected.ForeignKeys {
		if !live.ForeignKeys[key] {
			missing = append(missing, "foreign key "+key)
		}
	}
	sort.Strings(missing)
	return missing
}

// MissingObjects lists live objects the bundled chain expects but the
// database does not have. It is the read-only half of Contains.
func MissingObjects(db *sql.DB, entries []Entry) ([]string, error) {
	expected, err := replay(entries)
	if err != nil {
		return nil, err
	}
	live, err := loadSchema(db)
	if err != nil {
		return nil, err
	}
	return compare(expected, live), nil
}

// ContainsSnapshot compares the bundled chain with a read-only snapshot.
func ContainsSnapshot(dbPath string, entries []Entry) (bool, []string, error) {
	handle, err := sqlitex.OpenSnapshot(dbPath)
	if err != nil {
		return false, nil, err
	}
	defer handle.Close()
	return Contains(handle.SQL, entries)
}

// Change records the ledger rows a repair replaced so it can be undone.
type Change struct {
	Previous []Row
}

// RewriteLedger replaces the live ledger with the bundled chain.
func RewriteLedger(dbPath string, entries []Entry) (*Change, error) {
	db, err := sqlitex.OpenReadWrite(dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	tx, err := db.SQL.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	previous, err := readLedgerTx(tx)
	if err != nil {
		return nil, err
	}
	if err := replaceLedger(tx, entries); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &Change{Previous: previous}, nil
}

// UndoLedger puts the rows captured by RewriteLedger back in place.
func UndoLedger(dbPath string, change *Change) error {
	if change == nil {
		return nil
	}
	db, err := sqlitex.OpenReadWrite(dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.SQL.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec("DELETE FROM __drizzle_migrations"); err != nil {
		return err
	}
	for _, row := range change.Previous {
		if _, err := tx.Exec("INSERT INTO __drizzle_migrations (id, hash, created_at) VALUES (?, ?, ?)", row.ID, row.Hash, row.CreatedAt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func replaceLedger(tx *sql.Tx, entries []Entry) error {
	if _, err := tx.Exec("DELETE FROM __drizzle_migrations"); err != nil {
		return err
	}
	for _, entry := range entries {
		if _, err := tx.Exec("INSERT INTO __drizzle_migrations (hash, created_at) VALUES (?, ?)", entry.Hash, entry.When); err != nil {
			return err
		}
	}
	return nil
}

func readLedgerTx(tx *sql.Tx) ([]Row, error) {
	rows, err := tx.Query("SELECT id, hash, created_at FROM __drizzle_migrations ORDER BY rowid")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ledger []Row
	for rows.Next() {
		var row Row
		var created sql.NullFloat64
		if err := rows.Scan(&row.ID, &row.Hash, &created); err != nil {
			return nil, err
		}
		row.CreatedAt = int64(created.Float64)
		ledger = append(ledger, row)
	}
	return ledger, rows.Err()
}
