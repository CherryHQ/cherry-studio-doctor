//go:build linux

package fileperm

import (
	"os"
	"path/filepath"
	"testing"
)

func TestImmutableFlagIsClearedAndRestored(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "index.db")
	if err := os.WriteFile(dbPath, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := setFlags(dbPath, fsImmutableFlag); err != nil {
		t.Skipf("cannot set the immutable flag (needs CAP_LINUX_IMMUTABLE): %v", err)
	}
	defer setFlags(dbPath, 0)

	view := Inspect(dbPath)
	if len(view.Files) != 1 || !view.Files[0].Immutable {
		t.Fatalf("expected an immutable file, got %+v", view)
	}
	undo, err := Repair(view)
	if err != nil {
		t.Fatalf("repair failed: %v", err)
	}
	if !writable(dbPath) {
		t.Fatal("the file is still not writable after repair")
	}
	if flags := platformRead(dbPath).flags; flags&fsImmutableFlag != 0 {
		t.Fatal("the immutable flag was not cleared")
	}

	if err := undo(); err != nil {
		t.Fatalf("undo failed: %v", err)
	}
	if flags := platformRead(dbPath).flags; flags&fsImmutableFlag == 0 {
		t.Fatal("undo did not restore the immutable flag")
	}
}
