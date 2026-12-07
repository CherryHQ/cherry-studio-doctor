package backup

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/CherryHQ/cherry-studio-doctor/internal/archive"
	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
)

// RawOptions describes a byte-for-byte snapshot before a user-backup restore.
// The live database may be the reason the app cannot start, so it is archived
// as-is instead of being vacuumed.
type RawOptions struct {
	UserData  string
	DBPath    string
	BackupDir string
}

var rawDirectories = []string{"Data", "IndexedDB", "Local Storage", ".claude"}
var rawSkipped = map[string]bool{"restore-staging": true, "restore-session": true, "backup": true, "logs": true, ".doctor-restore": true}

// CreateRaw archives the database files and the live file resources a restore
// may replace. It is the recovery boundary for a direct restore made outside
// the app's own staging pipeline.
func CreateRaw(options RawOptions) (*model.BackupResult, error) {
	if _, err := os.Stat(options.DBPath); err != nil {
		return nil, fmt.Errorf("database not found: %s", options.DBPath)
	}
	if err := os.MkdirAll(options.BackupDir, 0o700); err != nil {
		return nil, err
	}
	stamp := model.Stamp()
	archivePath := filepath.Join(options.BackupDir, "cherry-studio-before-restore-"+stamp+".tar.gz")

	sources := []archive.Source{{Name: "db/cherrystudio.sqlite", FilePath: options.DBPath}}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(options.DBPath + suffix); err == nil {
			sources = append(sources, archive.Source{Name: "db/cherrystudio.sqlite" + suffix, FilePath: options.DBPath + suffix})
		}
	}
	for _, directory := range rawDirectories {
		root := filepath.Join(options.UserData, directory)
		if _, err := os.Stat(root); err != nil {
			continue
		}
		collectRaw(root, "user-data/"+directory, &sources)
	}
	cache := filepath.Join(options.UserData, "cache.json")
	if info, err := os.Stat(cache); err == nil && info.Mode().IsRegular() {
		sources = append(sources, archive.Source{Name: "user-data/cache.json", FilePath: cache})
	}

	digests, err := archive.Write(sources, archivePath)
	if err != nil {
		return nil, err
	}
	if _, ok := digests.Entries["db/cherrystudio.sqlite"]; !ok {
		return nil, fmt.Errorf("backup archive is missing the database entry")
	}
	if err := verifyRaw(archivePath, options.BackupDir, stamp, digests.Entries["db/cherrystudio.sqlite"]); err != nil {
		return nil, err
	}
	var size int64
	if info, err := os.Stat(archivePath); err == nil {
		size = info.Size()
	}
	return &model.BackupResult{Path: archivePath, SHA256: digests.SHA256, Size: size, Mode: model.BackupFull, CreatedAt: model.Now()}, nil
}

func collectRaw(root, prefix string, sources *[]archive.Source) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if rawSkipped[name] {
			continue
		}
		path := filepath.Join(root, name)
		info, err := os.Lstat(path)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if info.IsDir() {
			collectRaw(path, prefix+"/"+name, sources)
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		if strings.HasPrefix(prefix, "user-data/Data") {
			if strings.HasPrefix(name, "cherrystudio.sqlite") || name == "restore-journal.json" || strings.HasPrefix(name, ".corrupt-") {
				continue
			}
		}
		*sources = append(*sources, archive.Source{Name: prefix + "/" + name, FilePath: path})
	}
}

func verifyRaw(archivePath, backupDir, stamp string, expected archive.EntryDigest) error {
	verifyDir := filepath.Join(backupDir, "verify-"+stamp)
	defer os.RemoveAll(verifyDir)
	digests, _, err := archive.Extract(archivePath, verifyDir, func(name string) bool {
		return name == "db/cherrystudio.sqlite"
	})
	if err != nil {
		return err
	}
	actual, ok := digests.Entries["db/cherrystudio.sqlite"]
	if !ok || actual.SHA256 != expected.SHA256 {
		return fmt.Errorf("backup verification failed: database digest mismatch")
	}
	return nil
}
