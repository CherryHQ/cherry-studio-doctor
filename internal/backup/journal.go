package backup

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/CherryHQ/cherry-studio-doctor/internal/archive"
	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
)

type JournalOptions struct {
	DBPath      string
	SnapshotDir string
	BackupDir   string
}

// CreateJournal archives the byte-exact database files captured before a
// deterministic journal/WAL recovery. It must not vacuum the database: the
// archive is the pre-repair state, including the residual sidecar files.
func CreateJournal(options JournalOptions) (*model.BackupResult, error) {
	base := filepath.Base(options.DBPath)
	mainPath := filepath.Join(options.SnapshotDir, base)
	if _, err := os.Stat(mainPath); err != nil {
		return nil, fmt.Errorf("database snapshot not found: %s", mainPath)
	}
	if err := os.MkdirAll(options.BackupDir, 0o700); err != nil {
		return nil, err
	}
	stamp := model.Stamp()
	archivePath := filepath.Join(options.BackupDir, "cherry-studio-journal-"+stamp+".tar.gz")

	sources := []archive.Source{{Name: "db/cherrystudio.sqlite", FilePath: mainPath}}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		path := filepath.Join(options.SnapshotDir, base+suffix)
		if _, err := os.Stat(path); err == nil {
			sources = append(sources, archive.Source{Name: "db/cherrystudio.sqlite" + suffix, FilePath: path})
		}
	}

	digests, err := archive.Write(sources, archivePath)
	if err != nil {
		return nil, err
	}
	if err := verifyJournal(archivePath, options.BackupDir, stamp, digests); err != nil {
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
		Mode:      model.BackupJournal,
		CreatedAt: model.Now(),
	}, nil
}

func verifyJournal(archivePath, backupDir, stamp string, expected *archive.Digests) error {
	verifyDir := filepath.Join(backupDir, "verify-"+stamp)
	defer os.RemoveAll(verifyDir)
	digests, _, err := archive.Extract(archivePath, verifyDir, nil)
	if err != nil {
		return err
	}
	for name, want := range expected.Entries {
		got, ok := digests.Entries[name]
		if !ok || got.SHA256 != want.SHA256 || got.Size != want.Size {
			return fmt.Errorf("backup verification failed: %s does not match", name)
		}
	}
	if _, ok := digests.Entries["db/cherrystudio.sqlite"]; !ok {
		return fmt.Errorf("backup archive is missing the database entry")
	}
	return nil
}
