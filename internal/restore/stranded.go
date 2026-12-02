package restore

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/sqlitex"
)

// StrandedPlan describes an interrupted backup restore: the app renamed the
// previous database aside, failed to promote the restored one, and now refuses
// to boot because the live database is missing.
type StrandedPlan struct {
	UserData     string `json:"userData"`
	LivePath     string `json:"livePath"`
	AsidePath    string `json:"asidePath"`
	WorkPath     string `json:"workPath,omitempty"`
	JournalPath  string `json:"journalPath"`
	JournalState string `json:"journalState"`
	RestoreID    string `json:"restoreId,omitempty"`
}

type ApplyResult struct {
	LivePath          string `json:"livePath"`
	JournalQuarantine string `json:"journalQuarantine,omitempty"`
}

type journalDoc struct {
	Version   int    `json:"version"`
	RestoreID string `json:"restoreId"`
	State     string `json:"state"`
	DB        struct {
		Promote string `json:"promote"`
		Aside   string `json:"aside"`
	} `json:"db"`
}

func JournalPath(userData string) string {
	return filepath.Join(userData, "Data", "restore-journal.json")
}

func knownJournalState(state string) bool {
	switch state {
	case "staged", "promoting", "completed", "failed", "expired":
		return true
	default:
		return false
	}
}

// InspectStranded returns a plan only for the fatal shape the app's own gate
// refuses to boot on: a valid journal, a missing live database, and the
// previous database still parked aside. The app's isLiveDbStranded does not
// filter journal states, so neither does this: a terminal journal whose cleanup
// failed (e.g. EPERM from a sync client) strands the same data.
func InspectStranded(userData, livePath string) *StrandedPlan {
	journalPath := JournalPath(userData)
	data, err := os.ReadFile(journalPath)
	if err != nil {
		return nil
	}
	var doc journalDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil
	}
	if doc.Version != 1 || !knownJournalState(doc.State) {
		return nil
	}
	aside, ok := resolveUnder(userData, doc.DB.Aside)
	if !ok {
		return nil
	}
	info, err := os.Stat(aside)
	if err != nil || !info.Mode().IsRegular() {
		return nil
	}
	if _, err := os.Stat(livePath); !errors.Is(err, os.ErrNotExist) {
		return nil
	}
	work, _ := resolveUnder(userData, doc.DB.Promote)
	return &StrandedPlan{
		UserData:     userData,
		LivePath:     livePath,
		AsidePath:    aside,
		WorkPath:     work,
		JournalPath:  journalPath,
		JournalState: doc.State,
		RestoreID:    doc.RestoreID,
	}
}

// ApplyStranded copies the parked database back into the live slot and sets
// the unfinished journal aside. Copying instead of renaming avoids the directory
// lock (sync client, antivirus) that interrupted the app's own promotion.
func ApplyStranded(plan StrandedPlan) (*ApplyResult, error) {
	if err := verifyDatabase(plan.AsidePath); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(plan.LivePath), 0o700); err != nil {
		return nil, err
	}
	if err := copyWithSidecars(plan.AsidePath, plan.LivePath); err != nil {
		removeDatabaseFiles(plan.LivePath)
		return nil, err
	}
	quarantine := filepath.Join(
		filepath.Dir(plan.JournalPath),
		"restore-journal.failed-"+model.Stamp()+".json",
	)
	if err := moveFile(plan.JournalPath, quarantine); err != nil {
		removeDatabaseFiles(plan.LivePath)
		return nil, fmt.Errorf("could not set the unfinished restore journal aside: %w", err)
	}
	return &ApplyResult{LivePath: plan.LivePath, JournalQuarantine: quarantine}, nil
}

// UndoStranded returns to the exact pre-repair state: the live slot is empty
// again and the app's journal sits where its gate expects it.
func UndoStranded(plan StrandedPlan, result *ApplyResult) error {
	if result == nil {
		return nil
	}
	if err := removeDatabaseFiles(result.LivePath); err != nil {
		return err
	}
	if result.JournalQuarantine == "" {
		return nil
	}
	return moveFile(result.JournalQuarantine, plan.JournalPath)
}

func verifyDatabase(path string) error {
	handle, err := sqlitex.OpenSnapshot(path)
	if err != nil {
		return fmt.Errorf("the previous database cannot be opened: %w", err)
	}
	defer handle.Close()
	if quick := sqlitex.QuickCheck(handle.SQL); quick != "ok" {
		return fmt.Errorf("the previous database failed its integrity check: %s", quick)
	}
	return nil
}

func copyWithSidecars(src, dst string) error {
	if err := sqlitex.CopyFile(src, dst); err != nil {
		return err
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(src + suffix); err == nil {
			if err := sqlitex.CopyFile(src+suffix, dst+suffix); err != nil {
				return err
			}
		}
	}
	return nil
}

func removeDatabaseFiles(path string) error {
	var first error
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.Remove(path + suffix); err != nil && !errors.Is(err, os.ErrNotExist) && first == nil {
			first = err
		}
	}
	return first
}

// moveFile prefers a rename but falls back to copy+remove, so a directory
// lock that blocks renames does not block setting the journal aside.
func moveFile(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := sqlitex.CopyFile(src, dst); err != nil {
		return err
	}
	return os.Remove(src)
}

func resolveUnder(userData, relative string) (string, bool) {
	if strings.TrimSpace(relative) == "" {
		return "", false
	}
	path := relative
	if !filepath.IsAbs(path) {
		path = filepath.Join(userData, path)
	}
	path = filepath.Clean(path)
	root := filepath.Clean(userData)
	if path != root && !strings.HasPrefix(path, root+string(os.PathSeparator)) {
		return "", false
	}
	return path, true
}
