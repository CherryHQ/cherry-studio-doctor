package workspace

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/CherryHQ/cherry-studio-doctor/internal/sqlitex"
)

type Options struct {
	UserData string
	DBPath   string
	Root     string
	Home     string
	Tmp      string
	UndoDir  string
}

type fileState struct {
	hash [32]byte
	mode fs.FileMode
}

type Workspace struct {
	options  Options
	dbRel    string
	baseline map[string]fileState
}

type undoManifest struct {
	Entries []undoEntry `json:"entries"`
}

type fileOperation struct {
	rel   string
	write bool
}

type undoEntry struct {
	Root    string `json:"root"`
	Path    string `json:"path"`
	Existed bool   `json:"existed"`
	Backup  string `json:"backup,omitempty"`
	Mode    uint32 `json:"mode,omitempty"`
}

var skipTopLevel = map[string]bool{
	"backup":          true,
	"restore-staging": true,
	"restore-session": true,
}

func New(options Options) (*Workspace, error) {
	if options.UserData == "" || options.DBPath == "" || options.Root == "" {
		return nil, errors.New("workspace requires user data, database, and root paths")
	}
	if options.UndoDir == "" {
		options.UndoDir = options.Root + "-undo"
	}
	if options.Home == "" {
		options.Home = options.Root + "-home"
	}
	if options.Tmp == "" {
		options.Tmp = options.Root + "-tmp"
	}
	w := &Workspace{options: options, baseline: map[string]fileState{}}
	userDataAbs, err := filepath.Abs(options.UserData)
	if err != nil {
		return nil, err
	}
	dbAbs, err := filepath.Abs(options.DBPath)
	if err != nil {
		return nil, err
	}
	w.options.UserData = userDataAbs
	w.options.DBPath = dbAbs
	if rel, err := filepath.Rel(userDataAbs, dbAbs); err == nil && rel != "." && !strings.HasPrefix(rel, "..") && !filepath.IsAbs(rel) {
		w.dbRel = rel
	} else {
		w.dbRel = filepath.Join("Data", filepath.Base(dbAbs))
	}
	if err := w.Prepare(); err != nil {
		return nil, err
	}
	return w, nil
}

func (w *Workspace) Root() string        { return w.options.Root }
func (w *Workspace) Home() string        { return w.options.Home }
func (w *Workspace) Tmp() string         { return w.options.Tmp }
func (w *Workspace) UndoDir() string     { return w.options.UndoDir }
func (w *Workspace) DBPath() string      { return filepath.Join(w.options.Root, w.dbRel) }
func (w *Workspace) UserData() string    { return w.options.UserData }
func (w *Workspace) databaseRel() string { return filepath.ToSlash(w.dbRel) }

func (w *Workspace) Prepare() error {
	for _, dir := range []string{w.options.Root, w.options.Home, w.options.Tmp} {
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	w.baseline = map[string]fileState{}
	err := filepath.WalkDir(w.options.UserData, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(w.options.UserData, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		if entry.Type()&os.ModeSymlink != 0 {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			if !strings.Contains(rel, string(filepath.Separator)) && skipTopLevel[rel] {
				return filepath.SkipDir
			}
			return nil
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || isShm(rel) {
			return nil
		}
		target := filepath.Join(w.options.Root, rel)
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		hash, err := copyAndHash(path, target, info.Mode().Perm())
		if err != nil {
			return err
		}
		w.baseline[rel] = fileState{hash: hash, mode: info.Mode().Perm()}
		return nil
	})
	if err != nil {
		return err
	}
	if _, ok := w.baseline[w.dbRel]; !ok {
		if _, err := os.Stat(w.options.DBPath); err != nil {
			return fmt.Errorf("database not found: %w", err)
		}
		target := w.DBPath()
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		hash, err := copyAndHash(w.options.DBPath, target, 0o600)
		if err != nil {
			return err
		}
		w.baseline[w.dbRel] = fileState{hash: hash, mode: 0o600}
	} else if !filepath.IsAbs(w.options.DBPath) || !strings.HasPrefix(w.options.DBPath, w.options.UserData+string(filepath.Separator)) {
		// The external database copy replaced whatever file shared its relative path.
		hash, err := copyAndHash(w.options.DBPath, w.DBPath(), 0o600)
		if err != nil {
			return err
		}
		w.baseline[w.dbRel] = fileState{hash: hash, mode: 0o600}
	}
	for _, suffix := range []string{"-wal", "-journal"} {
		live := w.options.DBPath + suffix
		target := w.DBPath() + suffix
		if info, err := os.Stat(live); err == nil && info.Mode().IsRegular() {
			if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
				return err
			}
			hash, err := copyAndHash(live, target, info.Mode().Perm())
			if err != nil {
				return err
			}
			w.baseline[w.dbRel+suffix] = fileState{hash: hash, mode: info.Mode().Perm()}
		} else {
			delete(w.baseline, w.dbRel+suffix)
		}
	}
	_ = os.Remove(w.DBPath() + "-shm")
	delete(w.baseline, w.dbRel+"-shm")
	if err := os.MkdirAll(w.options.Home, 0o700); err != nil {
		return err
	}
	if err := os.MkdirAll(w.options.Tmp, 0o700); err != nil {
		return err
	}
	return nil
}

func (w *Workspace) RemoveWork() error {
	for _, dir := range []string{w.options.Root, w.options.Home, w.options.Tmp} {
		if err := os.RemoveAll(dir); err != nil {
			return err
		}
	}
	return nil
}

func (w *Workspace) Changes() ([]string, error) {
	var changes []string
	dbChanged, err := w.dbChanged()
	if err != nil {
		return nil, err
	}
	if dbChanged {
		changes = append(changes, "database")
	}
	seen := map[string]bool{}
	for rel := range w.baseline {
		if w.isDatabaseFile(rel) {
			continue
		}
		seen[rel] = true
		path := filepath.Join(w.options.Root, rel)
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			changes = append(changes, "deleted: "+filepath.ToSlash(rel))
			continue
		}
		hash, err := hashFile(path)
		if err != nil {
			return nil, err
		}
		if hash != w.baseline[rel].hash {
			changes = append(changes, "modified: "+filepath.ToSlash(rel))
		}
	}
	err = filepath.WalkDir(w.options.Root, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.Type()&os.ModeSymlink != 0 {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(w.options.Root, path)
		if err != nil {
			return err
		}
		if w.isDatabaseFile(rel) || isShm(rel) || seen[rel] {
			return nil
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		changes = append(changes, "added: "+filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(changes)
	return changes, nil
}

func (w *Workspace) Apply() ([]string, error) {
	changes, err := w.Changes()
	if err != nil {
		return nil, err
	}
	if len(changes) == 0 {
		return nil, errors.New("the workspace has no changes to apply")
	}
	dbChanged, err := w.dbChanged()
	if err != nil {
		return nil, err
	}
	if dbChanged {
		if _, err := os.Stat(w.DBPath()); err != nil {
			return nil, fmt.Errorf("the workspace database is missing: %w", err)
		}
		if err := checkpoint(w.DBPath()); err != nil {
			return nil, fmt.Errorf("could not checkpoint the workspace database: %w", err)
		}
		handle, err := sqlitex.OpenSnapshot(w.DBPath())
		if err != nil {
			return nil, err
		}
		quick := sqlitex.QuickCheck(handle.SQL)
		handle.Close()
		if quick != "ok" {
			return nil, fmt.Errorf("workspace quick_check failed: %s", quick)
		}
	}
	if err := os.RemoveAll(w.options.UndoDir); err != nil {
		return nil, err
	}
	filesDir := filepath.Join(w.options.UndoDir, "files")
	if err := os.MkdirAll(filesDir, 0o700); err != nil {
		return nil, err
	}
	manifest := undoManifest{}
	backupIndex := 0
	addBackup := func(root, rel string) (undoEntry, error) {
		target := filepath.Join(root, rel)
		entry := undoEntry{Root: root, Path: filepath.ToSlash(rel)}
		info, err := os.Lstat(target)
		if os.IsNotExist(err) {
			return entry, nil
		}
		if err != nil {
			return entry, err
		}
		if !info.Mode().IsRegular() {
			return entry, fmt.Errorf("refusing to replace a non-regular file: %s", rel)
		}
		name := fmt.Sprintf("%06d", backupIndex)
		backupIndex++
		backup := filepath.Join(filesDir, name)
		if _, err := copyAndHash(target, backup, info.Mode().Perm()); err != nil {
			return entry, err
		}
		entry.Existed = true
		entry.Backup = name
		entry.Mode = uint32(info.Mode().Perm())
		return entry, nil
	}
	if dbChanged {
		root := filepath.Dir(w.options.DBPath)
		base := filepath.Base(w.options.DBPath)
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			entry, err := addBackup(root, base+suffix)
			if err != nil {
				return nil, err
			}
			manifest.Entries = append(manifest.Entries, entry)
		}
	}
	var operations []fileOperation
	for _, change := range changes {
		if change == "database" {
			continue
		}
		kind, rel, ok := strings.Cut(change, ": ")
		if !ok {
			continue
		}
		rel = filepath.FromSlash(rel)
		if w.isDatabaseFile(rel) {
			continue
		}
		entry, err := addBackup(w.options.UserData, rel)
		if err != nil {
			return nil, err
		}
		manifest.Entries = append(manifest.Entries, entry)
		operations = append(operations, fileOperation{rel: rel, write: kind != "deleted"})
	}
	manifestData, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(w.options.UndoDir, "manifest.json"), manifestData, 0o600); err != nil {
		return nil, err
	}
	applyErr := w.applyOperations(dbChanged, operations)
	if applyErr != nil {
		if restoreErr := RestoreUndo(w.options.UndoDir); restoreErr != nil {
			return nil, fmt.Errorf("%v; restoring the previous files also failed: %w", applyErr, restoreErr)
		}
		return nil, applyErr
	}
	return changes, nil
}

func (w *Workspace) applyOperations(dbChanged bool, operations []fileOperation) error {
	if dbChanged {
		live := w.options.DBPath
		for _, suffix := range []string{"-wal", "-shm", "-journal"} {
			_ = os.Remove(live + suffix)
		}
		if err := os.MkdirAll(filepath.Dir(live), 0o700); err != nil {
			return err
		}
		temp := fmt.Sprintf("%s.doctor-tmp-%d", live, time.Now().UnixNano())
		if _, err := copyAndHash(w.DBPath(), temp, 0o600); err != nil {
			return err
		}
		handle, err := sqlitex.OpenSnapshot(temp)
		if err != nil {
			_ = os.Remove(temp)
			return err
		}
		quick := sqlitex.QuickCheck(handle.SQL)
		handle.Close()
		if quick != "ok" {
			_ = os.Remove(temp)
			return fmt.Errorf("staged database quick_check failed: %s", quick)
		}
		if err := os.Rename(temp, live); err != nil {
			_ = os.Remove(temp)
			return err
		}
	}
	for _, operation := range operations {
		target := filepath.Join(w.options.UserData, operation.rel)
		if !operation.write {
			if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
				return err
			}
			continue
		}
		source := filepath.Join(w.options.Root, operation.rel)
		info, err := os.Stat(source)
		if err != nil {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		temp := fmt.Sprintf("%s.doctor-tmp-%d", target, time.Now().UnixNano())
		if _, err := copyAndHash(source, temp, info.Mode().Perm()); err != nil {
			return err
		}
		if err := os.Rename(temp, target); err != nil {
			_ = os.Remove(temp)
			return err
		}
	}
	return nil
}

func RestoreUndo(undoDir string) error {
	data, err := os.ReadFile(filepath.Join(undoDir, "manifest.json"))
	if err != nil {
		return fmt.Errorf("general rollback snapshot is unavailable: %w", err)
	}
	var manifest undoManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return err
	}
	for index := len(manifest.Entries) - 1; index >= 0; index-- {
		entry := manifest.Entries[index]
		clean := filepath.Clean(entry.Path)
		if clean == "." || filepath.IsAbs(clean) || strings.HasPrefix(clean, "..") {
			return fmt.Errorf("invalid rollback path: %s", entry.Path)
		}
		target := filepath.Join(entry.Root, clean)
		if !entry.Existed {
			if err := os.Remove(target); err != nil && !os.IsNotExist(err) {
				return err
			}
			continue
		}
		backup := filepath.Join(undoDir, "files", filepath.Base(entry.Backup))
		if entry.Backup == "" || filepath.Base(entry.Backup) != entry.Backup {
			return fmt.Errorf("invalid rollback backup entry: %s", entry.Backup)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		temp := fmt.Sprintf("%s.doctor-restore-%d", target, time.Now().UnixNano())
		if _, err := copyAndHash(backup, temp, fs.FileMode(entry.Mode)); err != nil {
			return err
		}
		if err := os.Rename(temp, target); err != nil {
			_ = os.Remove(temp)
			return err
		}
	}
	return nil
}

func (w *Workspace) dbChanged() (bool, error) {
	for _, suffix := range []string{"", "-wal", "-journal"} {
		rel := w.dbRel + suffix
		path := filepath.Join(w.options.Root, rel)
		state, ok := w.baseline[rel]
		info, err := os.Stat(path)
		if os.IsNotExist(err) {
			if ok {
				return true, nil
			}
			continue
		}
		if err != nil {
			return false, err
		}
		if !info.Mode().IsRegular() || !ok {
			return true, nil
		}
		hash, err := hashFile(path)
		if err != nil {
			return false, err
		}
		if hash != state.hash {
			return true, nil
		}
	}
	return false, nil
}

func (w *Workspace) isDatabaseFile(rel string) bool {
	rel = filepath.Clean(rel)
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		if rel == filepath.Clean(w.dbRel+suffix) {
			return true
		}
	}
	return false
}

func isShm(rel string) bool {
	return strings.HasSuffix(strings.ToLower(rel), "-shm")
}

func checkpoint(path string) error {
	db, err := sqlitex.OpenReadWrite(path)
	if err != nil {
		return err
	}
	defer db.Close()
	_, err = db.SQL.Exec("PRAGMA wal_checkpoint(TRUNCATE)")
	return err
}

func hashFile(path string) ([32]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return [32]byte{}, err
	}
	defer file.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return [32]byte{}, err
	}
	var out [32]byte
	copy(out[:], hasher.Sum(nil))
	return out, nil
}

func copyAndHash(src, dst string, mode fs.FileMode) ([32]byte, error) {
	in, err := os.Open(src)
	if err != nil {
		return [32]byte{}, err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode)
	if err != nil {
		return [32]byte{}, err
	}
	hasher := sha256.New()
	if _, err := io.Copy(io.MultiWriter(out, hasher), in); err != nil {
		out.Close()
		return [32]byte{}, err
	}
	if err := out.Close(); err != nil {
		return [32]byte{}, err
	}
	_ = os.Chmod(dst, mode)
	var sum [32]byte
	copy(sum[:], hasher.Sum(nil))
	return sum, nil
}

func HashString(path string) (string, error) {
	hash, err := hashFile(path)
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(hash[:]), nil
}
