package userbackup

import (
	"archive/zip"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/CherryHQ/cherry-studio-doctor/internal/backup"
	"github.com/CherryHQ/cherry-studio-doctor/internal/migrationchain"
	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/paths"
	"github.com/CherryHQ/cherry-studio-doctor/internal/preflight"
	"github.com/CherryHQ/cherry-studio-doctor/internal/sqlitex"
	"github.com/CherryHQ/cherry-studio-doctor/internal/verify"
)

// RestoreOptions controls a direct restore from a validated v7 backup. The
// live app must be closed; the restore creates its own recovery archive,
// swaps the archived data in, checks SQLite integrity, and verifies startup.
type RestoreOptions struct {
	ArchivePath   string
	UserData      string
	DBPath        string
	BackupDir     string
	Platform      paths.Platform
	Executable    string
	Migrations    string
	LogsDir       string
	VerifySeconds int
	SkipVerify    bool
}

// RestoreResult reports what a successful restore replaced.
type RestoreResult struct {
	ArchivePath string              `json:"archivePath"`
	Backup      *model.BackupResult `json:"backup"`
	Restored    []string            `json:"restored"`
	Database    *DatabaseView       `json:"database,omitempty"`
	Verified    bool                `json:"verified"`
	Boot        string              `json:"boot,omitempty"`
	// LedgerRepaired reports the model-free repair of a forked migration
	// ledger that the restored schema already satisfies.
	LedgerRepaired   bool   `json:"ledgerRepaired,omitempty"`
	LedgerMigrations int    `json:"ledgerMigrations,omitempty"`
	FinishedAt       string `json:"finishedAt"`
}

// ConfirmationPhrase is the exact text a user types before a restore. English
// is matched case-insensitively.
func ConfirmationPhrase(locale string) string {
	if locale == "zh" {
		return "恢复"
	}
	return "RESTORE"
}

// CheckConfirmation validates the typed risk acknowledgement.
func CheckConfirmation(value, locale string) error {
	expected := ConfirmationPhrase(locale)
	if locale == "zh" {
		if strings.TrimSpace(value) != expected {
			return fmt.Errorf("请输入“%s”以确认恢复", expected)
		}
		return nil
	}
	if !strings.EqualFold(strings.TrimSpace(value), expected) {
		return fmt.Errorf("type %q to confirm the restore", expected)
	}
	return nil
}

// Restore replaces the live data with the validated backup. Any failure after
// the first swap puts every replaced path back before returning.
func Restore(options RestoreOptions) (*RestoreResult, error) {
	report, err := Inspect(options.ArchivePath, Options{
		UserData:   options.UserData,
		Platform:   options.Platform,
		Executable: options.Executable,
	})
	if err != nil {
		return nil, err
	}
	if !report.Restorable || report.Metadata == nil {
		message := "the backup did not pass validation"
		if len(report.Blockers) > 0 {
			message += ": " + report.Blockers[0].Summary
		}
		return nil, errors.New(message)
	}
	if options.UserData == "" || options.DBPath == "" {
		return nil, errors.New("the user data directory could not be resolved")
	}
	journalPath := filepath.Join(options.UserData, "Data", "restore-journal.json")
	if _, err := os.Stat(journalPath); err == nil {
		return nil, errors.New("an unfinished Cherry Studio restore exists; run diagnosis and finish that recovery first")
	}
	if entries, err := os.ReadDir(filepath.Join(options.UserData, ".doctor-restore")); err == nil && len(entries) > 0 {
		return nil, errors.New("a previous Doctor restore left recovery data in .doctor-restore; inspect it before restoring again")
	}
	if _, err := os.Stat(options.DBPath); err != nil {
		return nil, fmt.Errorf("the live database is missing; run diagnosis to recover it first")
	}
	if err := assertUnlocked(options.DBPath); err != nil {
		if sqlitex.IsBusy(err) {
			return nil, &LockedError{Path: options.DBPath, Err: err}
		}
		return nil, &ProbeError{Path: options.DBPath, Err: err}
	}

	workRoot := filepath.Join(options.UserData, ".doctor-restore", model.Stamp())
	stageRoot := filepath.Join(workRoot, "stage")
	asideRoot := filepath.Join(workRoot, "aside")
	if err := os.MkdirAll(stageRoot, 0o700); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(asideRoot, 0o700); err != nil {
		return nil, err
	}
	cleanup := func() {
		_ = os.RemoveAll(workRoot)
		_ = os.Remove(filepath.Dir(workRoot))
	}
	if err := extractBackup(options.ArchivePath, stageRoot, report.Metadata.Resources); err != nil {
		cleanup()
		return nil, err
	}
	stagedDB := filepath.Join(stageRoot, "Data", "cherrystudio.sqlite")
	if _, err := os.Stat(stagedDB); err != nil {
		cleanup()
		return nil, errors.New("the backup database was not extracted")
	}

	swaps, err := buildSwaps(options.UserData, options.DBPath, stageRoot, asideRoot)
	if err != nil {
		cleanup()
		return nil, err
	}
	if err := probeLiveSwaps(swaps); err != nil {
		cleanup()
		return nil, err
	}

	raw, err := backup.CreateRaw(backup.RawOptions{
		UserData:  options.UserData,
		DBPath:    options.DBPath,
		BackupDir: options.BackupDir,
	})
	if err != nil {
		cleanup()
		return nil, fmt.Errorf("could not create the recovery archive: %w", err)
	}

	applied, err := applySwaps(swaps)
	if err != nil {
		undoSwaps(applied)
		cleanup()
		return nil, err
	}
	rollback := func(reason string) error {
		if err := undoSwaps(applied); err != nil {
			return fmt.Errorf("%s; rolling back also failed, the recovery archive is at %s: %w", reason, raw.Path, err)
		}
		cleanup()
		if strings.Contains(reason, "recovery archive") {
			return errors.New(reason)
		}
		return fmt.Errorf("%s; the previous data was put back. The recovery archive is at %s", reason, raw.Path)
	}

	handle, err := sqlitex.OpenSnapshot(options.DBPath)
	if err != nil {
		return nil, rollback("the restored database cannot be opened: " + err.Error())
	}
	quick := sqlitex.QuickCheck(handle.SQL)
	handle.Close()
	if quick != "ok" {
		return nil, rollback("the restored database failed its integrity check: " + quick)
	}
	ledgerRepaired, ledgerMigrations, err := reconcileRestoredChain(options)
	if err != nil {
		return nil, rollback(err.Error())
	}

	result := &RestoreResult{
		ArchivePath:      options.ArchivePath,
		Backup:           raw,
		Restored:         swapNames(swaps),
		LedgerRepaired:   ledgerRepaired,
		LedgerMigrations: ledgerMigrations,
		FinishedAt:       model.Now(),
	}
	if report.Database != nil {
		view := *report.Database
		view.QuickCheck = quick
		result.Database = &view
	}
	if options.SkipVerify || options.VerifySeconds <= 0 {
		result.Boot = "Startup verification skipped."
		cleanup()
		return result, nil
	}
	baseline := map[string]bool{}
	if options.LogsDir != "" {
		for _, finding := range preflight.Logs(options.LogsDir) {
			baseline[finding.Evidence] = true
		}
	}
	boot := verify.Boot(options.Executable, options.VerifySeconds, func() bool {
		if options.LogsDir == "" {
			return false
		}
		for _, finding := range preflight.Logs(options.LogsDir) {
			if !baseline[finding.Evidence] {
				return true
			}
		}
		return false
	})
	result.Boot = boot.Detail
	if !boot.OK {
		return nil, rollback("Cherry Studio did not start after the restore: " + boot.Detail)
	}
	result.Verified = true
	cleanup()
	return result, nil
}

// reconcileRestoredChain applies the model-free ledger repair when a restored
// backup's schema already satisfies the chain bundled with the installed app.
func reconcileRestoredChain(options RestoreOptions) (bool, int, error) {
	if options.Executable == "" && options.Migrations == "" {
		return false, 0, nil
	}
	folder, err := migrationchain.Locate(options.Platform, options.Executable, options.Migrations)
	if err != nil {
		return false, 0, nil
	}
	handle, err := sqlitex.OpenSnapshot(options.DBPath)
	if err != nil {
		return false, 0, fmt.Errorf("the restored database cannot be opened: %w", err)
	}
	view, err := migrationchain.Inspect(handle.SQL, folder)
	handle.Close()
	if err != nil {
		return false, 0, nil
	}
	switch view.Status {
	case migrationchain.StatusAhead:
		return false, 0, errors.New("the restored database was migrated by a newer Cherry Studio; update the app and restore again")
	case migrationchain.StatusFork:
		ok, missing, err := migrationchain.ContainsSnapshot(options.DBPath, view.Entries)
		if err != nil {
			return false, 0, fmt.Errorf("the restored database schema could not be verified: %w", err)
		}
		if !ok {
			return false, 0, fmt.Errorf("the restored database migration chain diverges and %d expected object(s) are missing (%s)", len(missing), strings.Join(limit(missing, 5), ", "))
		}
		if _, err := migrationchain.RewriteLedger(options.DBPath, view.Entries); err != nil {
			return false, 0, fmt.Errorf("the restored database migration ledger could not be rewritten: %w", err)
		}
		return true, len(view.Entries), nil
	}
	return false, 0, nil
}

func assertUnlocked(dbPath string) error {
	handle, err := sqlitex.OpenReadWrite(dbPath)
	if err != nil {
		return err
	}
	defer handle.Close()
	if _, err := handle.SQL.Exec("PRAGMA wal_checkpoint(TRUNCATE)"); err != nil {
		return err
	}
	if _, err := handle.SQL.Exec("BEGIN IMMEDIATE"); err != nil {
		return err
	}
	_, _ = handle.SQL.Exec("ROLLBACK")
	return nil
}

func extractBackup(archivePath, stageRoot string, resources Resources) error {
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return err
	}
	defer reader.Close()
	for _, file := range reader.File {
		name := normalize(file.Name)
		if name == "" || unsafeName(name) || !wantedEntry(name, resources) {
			continue
		}
		target, ok := restorePath(stageRoot, name)
		if !ok {
			return fmt.Errorf("backup entry escapes the staging directory: %s", file.Name)
		}
		if file.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o700); err != nil {
				return err
			}
			continue
		}
		if file.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("backup contains a symbolic link: %s", file.Name)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
			return err
		}
		if err := extractFile(file, target); err != nil {
			return err
		}
	}
	return nil
}

func wantedEntry(name string, resources Resources) bool {
	if name == "cache.json" {
		return resources.Cache
	}
	if name == "Data/cherrystudio.sqlite" {
		return true
	}
	switch {
	case strings.HasPrefix(name, "Data/"):
		if !resources.Data {
			return false
		}
		rest := strings.TrimPrefix(name, "Data/")
		for _, reserved := range []string{"restore-journal.json", "restore-staging", "restore-session"} {
			if rest == reserved || strings.HasPrefix(rest, reserved+"/") {
				return false
			}
		}
		if strings.HasPrefix(rest, "cherrystudio.sqlite-") {
			return false
		}
		return true
	case strings.HasPrefix(name, "IndexedDB/"):
		return resources.IndexedDB
	case strings.HasPrefix(name, "Local Storage/"):
		return resources.LocalStore
	case strings.HasPrefix(name, ".claude/"):
		return resources.AppClaude
	default:
		return false
	}
}

func extractFile(file *zip.File, target string) error {
	source, err := file.Open()
	if err != nil {
		return err
	}
	defer source.Close()
	mode := os.FileMode(0o600)
	if file.Mode().IsRegular() {
		mode = file.Mode().Perm() | 0o600
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	written, err := io.Copy(out, io.LimitReader(source, maxDatabase+1))
	if err != nil {
		out.Close()
		return err
	}
	if written > maxDatabase {
		out.Close()
		return fmt.Errorf("backup entry exceeds the restore limit: %s", file.Name)
	}
	return out.Close()
}

type swap struct {
	name     string
	live     string
	aside    string
	staged   string
	movedNew bool
}

func buildSwaps(userData, dbPath, stageRoot, asideRoot string) ([]swap, error) {
	var swaps []swap
	dataDir := filepath.Join(userData, "Data")
	for _, suffix := range []string{"-wal", "-shm"} {
		live := dbPath + suffix
		if exists(live) {
			swaps = append(swaps, swap{name: "Data/cherrystudio.sqlite" + suffix, live: live, aside: filepath.Join(asideRoot, "Data", "cherrystudio.sqlite"+suffix)})
		}
	}
	swaps = append(swaps, swap{
		name:   "Data/cherrystudio.sqlite",
		live:   dbPath,
		aside:  filepath.Join(asideRoot, "Data", "cherrystudio.sqlite"),
		staged: filepath.Join(stageRoot, "Data", "cherrystudio.sqlite"),
	})
	for _, item := range []struct {
		name, staged, live string
	}{
		{"cache.json", filepath.Join(stageRoot, "cache.json"), filepath.Join(userData, "cache.json")},
		{"IndexedDB", filepath.Join(stageRoot, "IndexedDB"), filepath.Join(userData, "IndexedDB")},
		{"Local Storage", filepath.Join(stageRoot, "Local Storage"), filepath.Join(userData, "Local Storage")},
		{".claude", filepath.Join(stageRoot, ".claude"), filepath.Join(userData, ".claude")},
	} {
		if exists(item.staged) {
			swaps = append(swaps, swap{name: item.name, live: item.live, aside: filepath.Join(asideRoot, item.name), staged: item.staged})
		}
	}
	entries, err := os.ReadDir(filepath.Join(stageRoot, "Data"))
	if err != nil {
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if reservedDataName(name) {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		swaps = append(swaps, swap{
			name:   "Data/" + name,
			live:   filepath.Join(dataDir, name),
			aside:  filepath.Join(asideRoot, "Data", name),
			staged: filepath.Join(stageRoot, "Data", name),
		})
	}
	return swaps, nil
}

func reservedDataName(name string) bool {
	if name == "cherrystudio.sqlite" || name == "cherrystudio.sqlite-wal" || name == "cherrystudio.sqlite-shm" ||
		name == "restore-journal.json" || name == "restore-staging" || name == "restore-session" || name == ".tmp" {
		return true
	}
	return strings.HasPrefix(name, ".corrupt-")
}

func applySwaps(swaps []swap) ([]swap, error) {
	applied := make([]swap, 0, len(swaps))
	for index := range swaps {
		entry := swaps[index]
		applied = append(applied, entry)
		current := &applied[len(applied)-1]
		if exists(current.live) {
			if err := os.MkdirAll(filepath.Dir(current.aside), 0o700); err != nil {
				return applied, err
			}
			if err := moveEntry(current.live, current.aside); err != nil {
				return applied, err
			}
		}
		if current.staged != "" {
			if !exists(current.staged) {
				return applied, fmt.Errorf("staged restore entry is missing: %s", current.name)
			}
			if err := os.MkdirAll(filepath.Dir(current.live), 0o700); err != nil {
				return applied, err
			}
			if err := moveEntry(current.staged, current.live); err != nil {
				return applied, err
			}
			current.movedNew = true
		}
	}
	return applied, nil
}

func undoSwaps(applied []swap) error {
	var first error
	for index := len(applied) - 1; index >= 0; index-- {
		entry := applied[index]
		if entry.movedNew {
			if exists(entry.live) {
				if entry.staged == "" {
					if err := os.RemoveAll(entry.live); err != nil && first == nil {
						first = err
					}
				} else {
					if err := os.MkdirAll(filepath.Dir(entry.staged), 0o700); err != nil && first == nil {
						first = err
					}
					if err := moveEntry(entry.live, entry.staged); err != nil && first == nil {
						first = err
					}
				}
			}
		}
		if exists(entry.aside) {
			if err := os.MkdirAll(filepath.Dir(entry.live), 0o700); err != nil && first == nil {
				first = err
			}
			if err := moveEntry(entry.aside, entry.live); err != nil && first == nil {
				first = err
			}
		}
	}
	return first
}

func swapNames(swaps []swap) []string {
	names := make([]string, 0, len(swaps))
	for _, entry := range swaps {
		names = append(names, entry.name)
	}
	return names
}

func restorePath(root, relative string) (string, bool) {
	path := filepath.Join(root, filepath.FromSlash(relative))
	path = filepath.Clean(path)
	root = filepath.Clean(root)
	if path != root && !strings.HasPrefix(path, root+string(os.PathSeparator)) {
		return "", false
	}
	return path, true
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
		return fmt.Errorf("refusing to move a symbolic link: %s", src)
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
		return fmt.Errorf("restore entry is not a regular file or directory: %s", src)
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
