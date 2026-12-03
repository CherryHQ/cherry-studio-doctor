// Package sqliterepair resolves a database that only looks corrupt because of a
// leftover rollback journal or WAL. Files are copied byte-for-byte before any
// connection can trigger recovery, and the copy is restored on every failure.
package sqliterepair

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/CherryHQ/cherry-studio-doctor/internal/sqlitex"
)

var suffixes = []string{"", "-wal", "-shm", "-journal"}

type File struct {
	Kind  string `json:"kind"`
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
}

type View struct {
	Files []File `json:"files"`
}

// Inspect reports only residue that SQLite itself may need to resolve. A
// zero-length WAL or journal is harmless and does not trigger a repair.
func Inspect(dbPath string) View {
	view := View{}
	if info, err := os.Stat(dbPath); err != nil || info.Size() == 0 {
		return view
	}
	if info, err := os.Stat(dbPath + "-journal"); err == nil && info.Size() > 0 {
		view.Files = append(view.Files, File{Kind: "journal", Path: dbPath + "-journal", Bytes: info.Size()})
	}
	if info, err := os.Stat(dbPath + "-wal"); err == nil && info.Size() > 0 {
		view.Files = append(view.Files, File{Kind: "wal", Path: dbPath + "-wal", Bytes: info.Size()})
		if shm, err := os.Stat(dbPath + "-shm"); err == nil {
			view.Files = append(view.Files, File{Kind: "shm", Path: dbPath + "-shm", Bytes: shm.Size()})
		}
	}
	return view
}

type Snapshot struct {
	Dir     string
	Base    string
	Present map[string]bool
}

// TakeSnapshot copies every database file, including the sidecar files, before
// a connection is opened. The copy is both the pre-repair archive source and
// the automatic rollback source.
func TakeSnapshot(dbPath, dir string) (*Snapshot, error) {
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	snapshot := &Snapshot{Dir: dir, Base: filepath.Base(dbPath), Present: map[string]bool{}}
	for _, suffix := range suffixes {
		source := dbPath + suffix
		info, err := os.Stat(source)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		if info.IsDir() {
			return nil, fmt.Errorf("%s is a directory, not a database file", source)
		}
		target := snapshot.File(suffix)
		if err := sqlitex.CopyFile(source, target); err != nil {
			return nil, err
		}
		copied, err := os.Stat(target)
		if err != nil || copied.Size() != info.Size() {
			return nil, fmt.Errorf("%s changed while it was being copied", source)
		}
		snapshot.Present[suffix] = true
	}
	if !snapshot.Present[""] {
		return nil, errors.New("the database file is missing")
	}
	return snapshot, nil
}

func (s *Snapshot) File(suffix string) string {
	return filepath.Join(s.Dir, s.Base+suffix)
}

type Report struct {
	Journal        bool   `json:"journal"`
	JournalCleared bool   `json:"journalCleared"`
	WAL            bool   `json:"wal"`
	WALDiscarded   bool   `json:"walDiscarded"`
	QuickCheck     string `json:"quickCheck"`
}

// Repair lets SQLite replay, roll back, or reset the residual files, then
// requires quick_check to pass. A failed attempt restores the snapshot before
// returning, and the returned undo repeats that restore for a later failure.
func Repair(dbPath string, snapshot *Snapshot) (Report, func() error, error) {
	undo := func() error { return Restore(dbPath, snapshot) }
	report := Report{Journal: snapshot.Present["-journal"], WAL: snapshot.Present["-wal"]}

	err := attempt(dbPath, report.WAL, &report)
	if err == nil {
		report.JournalCleared = clearJournal(dbPath, report.Journal)
		return report, undo, nil
	}

	if !report.WAL {
		if restoreErr := undo(); restoreErr != nil {
			return report, nil, fmt.Errorf("%v; restoring the original files also failed: %w", err, restoreErr)
		}
		return report, nil, err
	}

	// A WAL that SQLite cannot replay (or that fails quick_check) is discarded:
	// the database opens at its last checkpoint, and transactions that only
	// existed in that WAL are lost. Start from the original bytes so a partial
	// checkpoint cannot survive the discard.
	if restoreErr := undo(); restoreErr != nil {
		return report, nil, fmt.Errorf("%v; restoring the original files also failed: %w", err, restoreErr)
	}
	if removeErr := removeWAL(dbPath); removeErr != nil {
		return report, nil, removeErr
	}
	fallback := Report{Journal: report.Journal, WAL: true, WALDiscarded: true}
	if discardErr := attempt(dbPath, false, &fallback); discardErr != nil {
		if restoreErr := undo(); restoreErr != nil {
			return fallback, nil, fmt.Errorf("%v; restoring the original files also failed: %w", discardErr, restoreErr)
		}
		return fallback, nil, discardErr
	}
	fallback.JournalCleared = clearJournal(dbPath, fallback.Journal)
	return fallback, undo, nil
}

func attempt(dbPath string, hasWAL bool, report *Report) error {
	db, err := sqlitex.OpenReadWrite(dbPath)
	if err != nil {
		return err
	}
	defer db.Close()

	var count int
	if err := db.SQL.QueryRow("SELECT COUNT(*) FROM sqlite_master").Scan(&count); err != nil {
		return fmt.Errorf("reading the database failed: %w", err)
	}
	if hasWAL {
		var busy, logFrames, checkpointed int
		if err := db.SQL.QueryRow("PRAGMA wal_checkpoint(TRUNCATE)").Scan(&busy, &logFrames, &checkpointed); err != nil {
			return fmt.Errorf("checkpointing the WAL failed: %w", err)
		}
		if busy != 0 {
			return errors.New("the database is locked by another connection")
		}
	}
	quick := sqlitex.QuickCheck(db.SQL)
	report.QuickCheck = quick
	if quick != "ok" {
		return fmt.Errorf("quick_check failed after recovery: %s", quick)
	}
	return nil
}

// clearJournal removes a journal that survived a successful quick_check. SQLite
// zeroes the magic of a hot journal it has rolled back but leaves the file; an
// untouched journal was not hot. Either way it is no longer needed.
func clearJournal(dbPath string, existed bool) bool {
	if !existed {
		return false
	}
	path := dbPath + "-journal"
	if err := os.Remove(path); err != nil {
		if os.IsNotExist(err) {
			// SQLite already removed it after playback.
			return true
		}
		if truncateErr := os.Truncate(path, 0); truncateErr != nil {
			return false
		}
	}
	return true
}

func removeWAL(dbPath string) error {
	for _, suffix := range []string{"-wal", "-shm"} {
		if err := os.Remove(dbPath + suffix); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// Restore puts the byte-exact snapshot back and removes files the snapshot did
// not contain.
func Restore(dbPath string, snapshot *Snapshot) error {
	for _, suffix := range suffixes {
		if err := os.Remove(dbPath + suffix); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	for _, suffix := range suffixes {
		if !snapshot.Present[suffix] {
			continue
		}
		if err := sqlitex.CopyFile(snapshot.File(suffix), dbPath+suffix); err != nil {
			return err
		}
	}
	return nil
}
