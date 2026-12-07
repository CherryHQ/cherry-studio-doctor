package restore

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	StagingRoot  string `json:"stagingRoot,omitempty"`
	Resources    int    `json:"resources,omitempty"`
}

type ApplyResult struct {
	LivePath          string   `json:"livePath"`
	JournalQuarantine string   `json:"journalQuarantine,omitempty"`
	StagingPath       string   `json:"stagingPath,omitempty"`
	StagingQuarantine string   `json:"stagingQuarantine,omitempty"`
	Resources         int      `json:"resources,omitempty"`
	AppliedPaths      []string `json:"appliedPaths,omitempty"`
}

type journalDoc struct {
	Version   int    `json:"version"`
	RestoreID string `json:"restoreId"`
	State     string `json:"state"`
	DB        struct {
		Promote string `json:"promote"`
		Aside   string `json:"aside"`
	} `json:"db"`
	FileResources []journalResource `json:"fileResources"`
}

type journalResource struct {
	Kind        string `json:"kind"`
	StagingPath string `json:"stagingPath"`
	LivePath    string `json:"livePath"`
	AsidePath   string `json:"asidePath,omitempty"`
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
	if !resourcesResolve(userData, doc.FileResources) {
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
	stagingRoot := ""
	if doc.RestoreID != "" && isPlainName(doc.RestoreID) {
		candidate := filepath.Join(userData, "restore-staging", doc.RestoreID)
		if _, err := os.Stat(candidate); err == nil {
			stagingRoot = candidate
		}
	}
	return &StrandedPlan{
		UserData:     userData,
		LivePath:     livePath,
		AsidePath:    aside,
		WorkPath:     work,
		JournalPath:  journalPath,
		JournalState: doc.State,
		RestoreID:    doc.RestoreID,
		StagingRoot:  stagingRoot,
		Resources:    len(doc.FileResources),
	}
}

func resourcesResolve(userData string, resources []journalResource) bool {
	for _, resource := range resources {
		if _, ok := resolveUnder(userData, resource.StagingPath); !ok {
			return false
		}
		if _, ok := resolveUnder(userData, resource.LivePath); !ok {
			return false
		}
		if resource.AsidePath != "" {
			if _, ok := resolveUnder(userData, resource.AsidePath); !ok {
				return false
			}
		}
	}
	return true
}

// ApplyStranded reverses the file-resource moves the interrupted promotion
// already made, copies the parked database back into the live slot, and sets
// the unfinished journal and its staging tree aside. Copying instead of moving
// the database avoids the directory lock (sync client, antivirus) that may
// have interrupted the app's own promotion.
func ApplyStranded(plan StrandedPlan) (*ApplyResult, error) {
	if err := verifyDatabase(plan.AsidePath); err != nil {
		return nil, err
	}
	reversed, err := reverseResources(plan)
	if err != nil {
		undoResourceReversals(reversed)
		return nil, err
	}
	undo := func() {
		removeDatabaseFiles(plan.LivePath)
		undoResourceReversals(reversed)
	}
	if err := os.MkdirAll(filepath.Dir(plan.LivePath), 0o700); err != nil {
		undo()
		return nil, err
	}
	if err := copyWithSidecars(plan.AsidePath, plan.LivePath); err != nil {
		undo()
		return nil, err
	}
	quarantine := filepath.Join(
		filepath.Dir(plan.JournalPath),
		"restore-journal.failed-"+model.Stamp()+".json",
	)
	if err := moveFile(plan.JournalPath, quarantine); err != nil {
		undo()
		return nil, fmt.Errorf("could not set the unfinished restore journal aside: %w", err)
	}
	result := &ApplyResult{
		LivePath:          plan.LivePath,
		JournalQuarantine: quarantine,
		StagingPath:       plan.StagingRoot,
		Resources:         len(reversed),
	}
	for _, entry := range reversed {
		if entry.applied {
			result.AppliedPaths = append(result.AppliedPaths, entry.live)
		}
	}
	if plan.StagingRoot != "" {
		base := filepath.Join(plan.UserData, ".doctor-restore", "stranded-"+model.Stamp())
		if err := os.MkdirAll(base, 0o700); err != nil {
			_ = moveFile(quarantine, plan.JournalPath)
			undo()
			return nil, err
		}
		target := filepath.Join(base, filepath.Base(plan.StagingRoot))
		if err := moveEntry(plan.StagingRoot, target); err != nil {
			_ = moveFile(quarantine, plan.JournalPath)
			undo()
			return nil, fmt.Errorf("could not set the interrupted restore staging aside: %w", err)
		}
		result.StagingQuarantine = target
	}
	return result, nil
}

// UndoStranded returns to the exact pre-repair state: the live slot is empty
// again, the app's journal sits where its gate expects it, and the staged file
// resources are back in the state the interrupted promotion left them.
func UndoStranded(plan StrandedPlan, result *ApplyResult) error {
	if result == nil {
		return nil
	}
	if result.StagingQuarantine != "" && result.StagingPath != "" {
		if _, err := os.Stat(result.StagingPath); errors.Is(err, os.ErrNotExist) {
			if err := os.MkdirAll(filepath.Dir(result.StagingPath), 0o700); err != nil {
				return err
			}
			if err := moveEntry(result.StagingQuarantine, result.StagingPath); err != nil {
				return err
			}
		}
	}
	if result.JournalQuarantine != "" {
		if err := moveFile(result.JournalQuarantine, plan.JournalPath); err != nil {
			return err
		}
	}
	if err := applyResources(plan, result.AppliedPaths); err != nil {
		return err
	}
	return removeDatabaseFiles(result.LivePath)
}

// DiscardStranded removes the quarantined staging tree after verification
// succeeds. The journal quarantine is kept for diagnostics.
func DiscardStranded(result *ApplyResult) error {
	if result == nil || result.StagingQuarantine == "" {
		return nil
	}
	if err := os.RemoveAll(result.StagingQuarantine); err != nil {
		return err
	}
	_ = os.Remove(filepath.Dir(result.StagingQuarantine))
	return nil
}

type reversedResource struct {
	staging string
	live    string
	aside   string
	add     bool
	moved   bool
	applied bool
}

func reverseResources(plan StrandedPlan) ([]reversedResource, error) {
	journalPath := JournalPath(plan.UserData)
	data, err := os.ReadFile(journalPath)
	if err != nil {
		return nil, err
	}
	var doc journalDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	var applied []reversedResource
	for _, resource := range doc.FileResources {
		staging, ok := resolveUnder(plan.UserData, resource.StagingPath)
		if !ok {
			undoResourceReversals(applied)
			return nil, fmt.Errorf("restore journal contains a path outside user data")
		}
		live, ok := resolveUnder(plan.UserData, resource.LivePath)
		if !ok {
			undoResourceReversals(applied)
			return nil, fmt.Errorf("restore journal contains a path outside user data")
		}
		aside := ""
		if resource.AsidePath != "" {
			aside, ok = resolveUnder(plan.UserData, resource.AsidePath)
			if !ok {
				undoResourceReversals(applied)
				return nil, fmt.Errorf("restore journal contains a path outside user data")
			}
		}
		add := resource.Kind == "blob-add" || resource.Kind == "dir-add" || resource.Kind == "note-add"
		entry := reversedResource{staging: staging, live: live, aside: aside, add: add}
		if add {
			if !exists(live) {
				applied = append(applied, entry)
				continue
			}
			entry.applied = true
			if exists(staging) {
				if err := os.RemoveAll(live); err != nil {
					undoResourceReversals(applied)
					return nil, err
				}
				applied = append(applied, entry)
				continue
			}
			if err := os.MkdirAll(filepath.Dir(staging), 0o700); err != nil {
				undoResourceReversals(applied)
				return nil, err
			}
			if err := moveEntry(live, staging); err != nil {
				undoResourceReversals(applied)
				return nil, err
			}
			entry.moved = true
			applied = append(applied, entry)
			continue
		}
		if aside == "" || !exists(aside) {
			applied = append(applied, entry)
			continue
		}
		entry.applied = true
		if exists(staging) {
			if err := os.RemoveAll(live); err != nil {
				undoResourceReversals(applied)
				return nil, err
			}
		} else if exists(live) {
			if err := os.MkdirAll(filepath.Dir(staging), 0o700); err != nil {
				undoResourceReversals(applied)
				return nil, err
			}
			if err := moveEntry(live, staging); err != nil {
				undoResourceReversals(applied)
				return nil, err
			}
			entry.moved = true
		}
		if err := copyEntry(aside, live); err != nil {
			undoResourceReversals(applied)
			return nil, err
		}
		applied = append(applied, entry)
	}
	return applied, nil
}

func undoResourceReversals(applied []reversedResource) {
	for index := len(applied) - 1; index >= 0; index-- {
		entry := applied[index]
		if entry.add {
			if entry.moved && exists(entry.staging) && !exists(entry.live) {
				_ = os.MkdirAll(filepath.Dir(entry.live), 0o700)
				_ = moveEntry(entry.staging, entry.live)
			}
			continue
		}
		if !entry.applied {
			continue
		}
		if !exists(entry.staging) {
			_ = os.RemoveAll(entry.live)
			continue
		}
		_ = os.RemoveAll(entry.live)
		_ = os.MkdirAll(filepath.Dir(entry.live), 0o700)
		_ = moveEntry(entry.staging, entry.live)
	}
}

func applyResources(plan StrandedPlan, appliedPaths []string) error {
	selected := map[string]bool{}
	for _, path := range appliedPaths {
		selected[path] = true
	}
	data, err := os.ReadFile(JournalPath(plan.UserData))
	if err != nil {
		return err
	}
	var doc journalDoc
	if err := json.Unmarshal(data, &doc); err != nil {
		return err
	}
	for _, resource := range doc.FileResources {
		staging, ok := resolveUnder(plan.UserData, resource.StagingPath)
		if !ok || !exists(staging) {
			continue
		}
		live, ok := resolveUnder(plan.UserData, resource.LivePath)
		if !ok {
			return fmt.Errorf("restore journal contains a path outside user data")
		}
		if !selected[live] {
			continue
		}
		if err := os.RemoveAll(live); err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(live), 0o700); err != nil {
			return err
		}
		if err := moveEntry(staging, live); err != nil {
			return err
		}
	}
	return nil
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

func moveEntry(src, dst string) error {
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	if err := copyEntry(src, dst); err != nil {
		return err
	}
	return os.RemoveAll(src)
}

func copyEntry(src, dst string) error {
	info, err := os.Lstat(src)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to copy a symbolic link: %s", src)
	}
	if info.IsDir() {
		if err := os.MkdirAll(dst, info.Mode().Perm()|0o700); err != nil {
			return err
		}
		entries, err := os.ReadDir(src)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := copyEntry(filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name())); err != nil {
				return err
			}
		}
		return nil
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("restore resource is not a regular file or directory: %s", src)
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, info.Mode().Perm())
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func isPlainName(value string) bool {
	return value != "" && value != "." && value != ".." && !strings.ContainsAny(value, `/\`)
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
