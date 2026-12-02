package backup

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/CherryHQ/cherry-studio-doctor/internal/archive"
	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/sqlitex"
)

type RestoreOptions struct {
	AsidePath   string
	JournalPath string
	BackupDir   string
}

// CreateRestore archives the previous database and the unfinished restore
// journal, so a deterministic recovery still starts with a verified backup.
// The database is copied as-is (never vacuumed) because it is not the live file.
func CreateRestore(options RestoreOptions) (*model.BackupResult, error) {
	if _, err := os.Stat(options.AsidePath); err != nil {
		return nil, fmt.Errorf("previous database not found: %s", options.AsidePath)
	}
	if err := os.MkdirAll(options.BackupDir, 0o700); err != nil {
		return nil, err
	}
	stamp := model.Stamp()
	archivePath := filepath.Join(options.BackupDir, "cherry-studio-restore-"+stamp+".tar.gz")

	sources := []archive.Source{{Name: "db/cherrystudio.sqlite", FilePath: options.AsidePath}}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(options.AsidePath + suffix); err == nil {
			sources = append(sources, archive.Source{Name: "db/cherrystudio.sqlite" + suffix, FilePath: options.AsidePath + suffix})
		}
	}
	if _, err := os.Stat(options.JournalPath); err == nil {
		sources = append(sources, archive.Source{Name: "restore/journal.json", FilePath: options.JournalPath})
	}

	digests, err := archive.Write(sources, archivePath)
	if err != nil {
		return nil, err
	}
	dbDigest, ok := digests.Entries["db/cherrystudio.sqlite"]
	if !ok {
		return nil, fmt.Errorf("backup archive is missing the database entry")
	}
	if err := verifyRestore(archivePath, options.BackupDir, stamp, dbDigest); err != nil {
		return nil, err
	}
	var size int64
	if info, err := os.Stat(archivePath); err == nil {
		size = info.Size()
	}
	return &model.BackupResult{
		Path:      archivePath,
		SHA256:    digests.SHA256,
		Size:      size,
		Mode:      model.BackupRestore,
		CreatedAt: model.Now(),
	}, nil
}

func verifyRestore(archivePath, backupDir, stamp string, expected archive.EntryDigest) error {
	verifyDir := filepath.Join(backupDir, "verify-"+stamp)
	defer os.RemoveAll(verifyDir)
	digests, _, err := archive.Extract(archivePath, verifyDir, func(name string) bool {
		return name == "db/cherrystudio.sqlite" || name == "db/cherrystudio.sqlite-wal" || name == "db/cherrystudio.sqlite-shm"
	})
	if err != nil {
		return err
	}
	actual, ok := digests.Entries["db/cherrystudio.sqlite"]
	if !ok || actual.SHA256 != expected.SHA256 {
		return fmt.Errorf("backup verification failed: database digest mismatch")
	}
	handle, err := sqlitex.OpenSnapshot(filepath.Join(verifyDir, "db", "cherrystudio.sqlite"))
	if err != nil {
		return err
	}
	defer handle.Close()
	if result := sqlitex.QuickCheck(handle.SQL); result != "ok" {
		return fmt.Errorf("backup verification failed: quick_check returned %s", result)
	}
	return nil
}
