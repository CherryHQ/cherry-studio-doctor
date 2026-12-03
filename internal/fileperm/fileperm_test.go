package fileperm

import (
	"os"
	"path/filepath"
	"testing"
)

func TestInspectFindsNothingWhenWritable(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "index.db")
	if err := os.WriteFile(dbPath, []byte("data"), 0o644); err != nil {
		t.Fatal(err)
	}
	view := Inspect(dbPath)
	if len(view.Files) != 0 || view.Blocked {
		t.Fatalf("expected a clean view, got %+v", view)
	}
}

func TestRepairReadOnlyDatabaseAndUndo(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses permission bits")
	}
	dbPath := filepath.Join(t.TempDir(), "index.db")
	walPath := dbPath + "-wal"
	content := []byte("sqlite-bytes")
	if err := os.WriteFile(dbPath, content, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(walPath, []byte("wal"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{dbPath, walPath} {
		if err := os.Chmod(path, 0o444); err != nil {
			t.Fatal(err)
		}
	}

	view := Inspect(dbPath)
	if view.Blocked || len(view.Files) != 2 {
		t.Fatalf("expected two read-only files, got %+v", view)
	}
	for _, file := range view.Files {
		if !file.Owned || !file.ReadOnly || file.Mode != "0444" {
			t.Fatalf("unexpected file description: %+v", file)
		}
	}

	undo, err := Repair(view)
	if err != nil {
		t.Fatalf("repair failed: %v", err)
	}
	for _, path := range []string{dbPath, walPath} {
		if !writable(path) {
			t.Fatalf("%s is still not writable", path)
		}
	}
	if got, err := os.ReadFile(dbPath); err != nil || string(got) != string(content) {
		t.Fatalf("database content changed: %q, %v", got, err)
	}

	if err := undo(); err != nil {
		t.Fatalf("undo failed: %v", err)
	}
	again := Inspect(dbPath)
	if len(again.Files) != 2 {
		t.Fatalf("undo did not restore the read-only state: %+v", again)
	}
	for _, file := range again.Files {
		if file.Mode != "0444" {
			t.Fatalf("undo restored mode %s, want 0444", file.Mode)
		}
	}
}

func TestRepairNoopWhenViewIsEmpty(t *testing.T) {
	undo, err := Repair(View{})
	if err != nil {
		t.Fatal(err)
	}
	if err := undo(); err != nil {
		t.Fatal(err)
	}
}
