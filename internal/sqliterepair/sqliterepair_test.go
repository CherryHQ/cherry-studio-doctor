package sqliterepair

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func openTestDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func mustExec(t *testing.T, db *sql.DB, query string, args ...any) {
	t.Helper()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
}

func copyFile(t *testing.T, src, dst string) {
	t.Helper()
	data, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dst, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func digest(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func TestInspectIgnoresEmptySidecarFiles(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "cherrystudio.sqlite")
	db := openTestDB(t, dbPath)
	mustExec(t, db, "CREATE TABLE t(x TEXT)")
	if view := Inspect(dbPath); len(view.Files) != 0 {
		t.Fatalf("clean database reported residue: %+v", view)
	}
	if err := os.WriteFile(dbPath+"-wal", nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if view := Inspect(dbPath); len(view.Files) != 0 {
		t.Fatalf("zero-length WAL reported as residue: %+v", view)
	}
	if err := os.WriteFile(dbPath+"-journal", []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	view := Inspect(dbPath)
	if len(view.Files) != 1 || view.Files[0].Kind != "journal" {
		t.Fatalf("journal residue not reported: %+v", view)
	}
}

func TestRepairReplaysWALAndUndoRestoresFiles(t *testing.T) {
	source := filepath.Join(t.TempDir(), "cherrystudio.sqlite")
	db := openTestDB(t, source)
	mustExec(t, db, "PRAGMA journal_mode=WAL")
	mustExec(t, db, "PRAGMA wal_autocheckpoint=0")
	mustExec(t, db, "CREATE TABLE t(x TEXT)")
	mustExec(t, db, "INSERT INTO t VALUES ('kept')")

	crashedDir := t.TempDir()
	crashed := filepath.Join(crashedDir, "cherrystudio.sqlite")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		copyFile(t, source+suffix, crashed+suffix)
	}
	if info, err := os.Stat(crashed + "-wal"); err != nil || info.Size() == 0 {
		t.Fatalf("expected a non-empty WAL copy: %v", err)
	}

	original := map[string]string{}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		original[suffix] = digest(t, crashed+suffix)
	}

	snapshot, err := TakeSnapshot(crashed, filepath.Join(t.TempDir(), "snapshot"))
	if err != nil {
		t.Fatal(err)
	}
	report, undo, err := Repair(crashed, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if !report.WAL || report.WALDiscarded || report.QuickCheck != "ok" {
		t.Fatalf("unexpected report: %+v", report)
	}
	if info, err := os.Stat(crashed + "-wal"); err == nil && info.Size() > 0 {
		t.Fatalf("WAL was not checkpointed: %d bytes", info.Size())
	}
	handle := openTestDB(t, crashed)
	var value string
	if err := handle.QueryRow("SELECT x FROM t").Scan(&value); err != nil {
		t.Fatal(err)
	}
	if value != "kept" {
		t.Fatalf("row after replay = %q", value)
	}
	_ = handle.Close()

	if err := undo(); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if got := digest(t, crashed+suffix); got != original[suffix] {
			t.Fatalf("%s was not restored byte-for-byte", crashed+suffix)
		}
	}
}

func TestRepairRollsBackHotJournal(t *testing.T) {
	source := filepath.Join(t.TempDir(), "cherrystudio.sqlite")
	db := openTestDB(t, source)
	mustExec(t, db, "PRAGMA journal_mode=DELETE")
	mustExec(t, db, "PRAGMA cache_size=1")
	mustExec(t, db, "CREATE TABLE t(x TEXT)")
	mustExec(t, db, "INSERT INTO t VALUES ('committed')")

	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("INSERT INTO t VALUES (?)", strings.Repeat("x", 200000)); err != nil {
		t.Fatal(err)
	}
	crashedDir := t.TempDir()
	crashed := filepath.Join(crashedDir, "cherrystudio.sqlite")
	copyFile(t, source, crashed)
	if info, err := os.Stat(source + "-journal"); err != nil || info.Size() == 0 {
		_ = tx.Rollback()
		t.Fatalf("the hot journal was not created: %v", err)
	}
	copyFile(t, source+"-journal", crashed+"-journal")
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}

	view := Inspect(crashed)
	if len(view.Files) != 1 || view.Files[0].Kind != "journal" {
		t.Fatalf("hot journal not detected: %+v", view)
	}
	snapshot, err := TakeSnapshot(crashed, filepath.Join(t.TempDir(), "snapshot"))
	if err != nil {
		t.Fatal(err)
	}
	report, _, err := Repair(crashed, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Journal || !report.JournalCleared || report.QuickCheck != "ok" {
		t.Fatalf("unexpected report: %+v", report)
	}
	if _, err := os.Stat(crashed + "-journal"); !os.IsNotExist(err) {
		t.Fatalf("journal was left behind: %v", err)
	}
	handle := openTestDB(t, crashed)
	defer handle.Close()
	var count int
	if err := handle.QueryRow("SELECT COUNT(*) FROM t").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("uncommitted row survived the rollback: count = %d", count)
	}
}

// forgeWAL writes a WAL with one committed frame whose page content is
// deliberately invalid, so replay makes quick_check fail while the checkpointed
// database file stays intact.
func forgeWAL(t *testing.T, dbPath string, pageSize int, page []byte) {
	t.Helper()
	const magic = 0x377f0682 // checksums read in native word order
	salt1, salt2 := uint32(0x11223344), uint32(0x55667788)
	header := make([]byte, 32)
	putU32(header[0:], magic)
	putU32(header[4:], 3007000)
	putU32(header[8:], uint32(pageSize))
	putU32(header[12:], 1)
	putU32(header[16:], salt1)
	putU32(header[20:], salt2)
	ck1, ck2 := walChecksum(header[0:24], 0, 0)
	putU32(header[24:], ck1)
	putU32(header[28:], ck2)

	frame := make([]byte, 24+pageSize)
	putU32(frame[0:], 1)
	putU32(frame[4:], 2)
	putU32(frame[8:], salt1)
	putU32(frame[12:], salt2)
	ck1, ck2 = walChecksum(frame[0:8], ck1, ck2)
	ck1, ck2 = walChecksum(page, ck1, ck2)
	putU32(frame[16:], ck1)
	putU32(frame[20:], ck2)
	copy(frame[24:], page)

	if err := os.WriteFile(dbPath+"-wal", append(header, frame...), 0o600); err != nil {
		t.Fatal(err)
	}
}

func putU32(dst []byte, value uint32) {
	dst[0] = byte(value >> 24)
	dst[1] = byte(value >> 16)
	dst[2] = byte(value >> 8)
	dst[3] = byte(value)
}

func walChecksum(data []byte, s1, s2 uint32) (uint32, uint32) {
	for index := 0; index < len(data); index += 8 {
		x0 := uint32(data[index]) | uint32(data[index+1])<<8 | uint32(data[index+2])<<16 | uint32(data[index+3])<<24
		x1 := uint32(data[index+4]) | uint32(data[index+5])<<8 | uint32(data[index+6])<<16 | uint32(data[index+7])<<24
		s1 += x0 + s2
		s2 += x1 + s1
	}
	return s1, s2
}

func TestRepairDiscardsUnreplayableWAL(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cherrystudio.sqlite")
	db := openTestDB(t, dbPath)
	mustExec(t, db, "PRAGMA journal_mode=WAL")
	mustExec(t, db, "CREATE TABLE t(x TEXT)")
	mustExec(t, db, "INSERT INTO t VALUES ('kept')")
	mustExec(t, db, "PRAGMA wal_checkpoint(TRUNCATE)")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	forgeWAL(t, dbPath, 4096, make([]byte, 4096))

	snapshot, err := TakeSnapshot(dbPath, filepath.Join(t.TempDir(), "snapshot"))
	if err != nil {
		t.Fatal(err)
	}
	report, _, err := Repair(dbPath, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if !report.WAL || !report.WALDiscarded || report.QuickCheck != "ok" {
		t.Fatalf("unexpected report: %+v", report)
	}
	if _, err := os.Stat(dbPath + "-wal"); !os.IsNotExist(err) {
		t.Fatalf("the discarded WAL was left behind: %v", err)
	}
	handle := openTestDB(t, dbPath)
	defer handle.Close()
	var value string
	if err := handle.QueryRow("SELECT x FROM t").Scan(&value); err != nil {
		t.Fatal(err)
	}
	if value != "kept" {
		t.Fatalf("checkpointed row after discard = %q", value)
	}
}

func TestRepairRestoresCorruptDatabaseAfterFailure(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "cherrystudio.sqlite")
	db := openTestDB(t, dbPath)
	mustExec(t, db, "CREATE TABLE t(x TEXT)")
	mustExec(t, db, "INSERT INTO t VALUES ('kept')")
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	for index := 4096; index < len(data) && index < 8192; index++ {
		data[index] = 0xff
	}
	if err := os.WriteFile(dbPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	before := digest(t, dbPath)

	snapshot, err := TakeSnapshot(dbPath, filepath.Join(t.TempDir(), "snapshot"))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := Repair(dbPath, snapshot); err == nil {
		t.Fatal("a corrupt database was reported as repaired")
	}
	if after := digest(t, dbPath); after != before {
		t.Fatal("the failed repair did not restore the original database file")
	}
}
