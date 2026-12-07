//go:build windows

package userbackup

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestProbeReportsOpenFiles(t *testing.T) {
	root := t.TempDir()
	database := filepath.Join(root, "cherrystudio.sqlite")
	if err := os.WriteFile(database, []byte("db"), 0o600); err != nil {
		t.Fatal(err)
	}
	holder, err := os.Open(database)
	if err != nil {
		t.Fatal(err)
	}

	probeErr := probeLiveSwaps([]swap{{name: "Data/cherrystudio.sqlite", live: database}})
	var locked *LockedError
	if !errors.As(probeErr, &locked) {
		holder.Close()
		t.Fatalf("probe error = %v, want a LockedError", probeErr)
	}
	if locked.Path != database {
		holder.Close()
		t.Fatalf("locked path = %q, want %q", locked.Path, database)
	}
	holder.Close()

	if err := probeLiveSwaps([]swap{{name: "Data/cherrystudio.sqlite", live: database}}); err != nil {
		t.Fatalf("closed data must pass the probe: %v", err)
	}
}

func TestProbeReportsOpenDirectoriesAndTheirFiles(t *testing.T) {
	root := t.TempDir()
	indexed := filepath.Join(root, "IndexedDB")
	leveldb := filepath.Join(indexed, "leveldb")
	if err := os.MkdirAll(leveldb, 0o700); err != nil {
		t.Fatal(err)
	}
	logFile := filepath.Join(leveldb, "000001.log")
	if err := os.WriteFile(logFile, []byte("log"), 0o600); err != nil {
		t.Fatal(err)
	}

	fileHolder, err := os.Open(logFile)
	if err != nil {
		t.Fatal(err)
	}
	probeErr := probeLiveSwaps([]swap{{name: "IndexedDB", live: indexed}})
	var locked *LockedError
	if !errors.As(probeErr, &locked) || locked.Path != logFile {
		fileHolder.Close()
		t.Fatalf("probe error = %v, want a LockedError for %s", probeErr, logFile)
	}
	fileHolder.Close()

	dirHolder, err := os.Open(indexed)
	if err != nil {
		t.Fatal(err)
	}
	probeErr = probeLiveSwaps([]swap{{name: "IndexedDB", live: indexed}})
	if !errors.As(probeErr, &locked) || locked.Path != indexed {
		dirHolder.Close()
		t.Fatalf("probe error = %v, want a LockedError for %s", probeErr, indexed)
	}
	dirHolder.Close()

	if err := probeLiveSwaps([]swap{{name: "IndexedDB", live: indexed}}); err != nil {
		t.Fatalf("closed data must pass the probe: %v", err)
	}
	if err := probeLiveSwaps([]swap{{name: "IndexedDB", live: filepath.Join(root, "missing")}}); err != nil {
		t.Fatalf("a missing path must pass the probe: %v", err)
	}
}
