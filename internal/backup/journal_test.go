package backup

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/CherryHQ/cherry-studio-doctor/internal/archive"
	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
)

func TestCreateJournalArchivesSidecarsByteForByte(t *testing.T) {
	snapshotDir := t.TempDir()
	base := "cherrystudio.sqlite"
	contents := map[string]string{
		"":         "not-a-valid-database",
		"-wal":     "wal-bytes",
		"-shm":     "shm-bytes",
		"-journal": "journal-bytes",
	}
	for suffix, content := range contents {
		if err := os.WriteFile(filepath.Join(snapshotDir, base+suffix), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	result, err := CreateJournal(JournalOptions{
		DBPath:      filepath.Join(t.TempDir(), base),
		SnapshotDir: snapshotDir,
		BackupDir:   t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	if result.Mode != model.BackupJournal {
		t.Fatalf("mode = %s", result.Mode)
	}
	extracted := filepath.Join(t.TempDir(), "extract")
	digests, _, err := archive.Extract(result.Path, extracted, nil)
	if err != nil {
		t.Fatal(err)
	}
	for suffix, want := range contents {
		name := "db/cherrystudio.sqlite" + suffix
		if _, ok := digests.Entries[name]; !ok {
			t.Fatalf("archive is missing %s", name)
		}
		got, err := os.ReadFile(filepath.Join(extracted, "db", "cherrystudio.sqlite"+suffix))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Fatalf("%s = %q, want %q", suffix, got, want)
		}
	}
}
