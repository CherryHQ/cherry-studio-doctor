package archive

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteExtractRoundTrip(t *testing.T) {
	dir := t.TempDir()
	sourceFile := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(sourceFile, []byte("hello doctor"), 0o600); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "backup.tar.gz")
	digests, err := Write([]Source{
		{Name: "db/cherrystudio.sqlite", Data: []byte("database-bytes")},
		{Name: "logs/readme.txt", FilePath: sourceFile},
	}, out)
	if err != nil {
		t.Fatal(err)
	}
	if digests.Entries["db/cherrystudio.sqlite"].Size != int64(len("database-bytes")) {
		t.Fatalf("digest = %+v", digests.Entries)
	}
	if digests.SHA256 == "" {
		t.Fatal("missing archive digest")
	}

	extracted := filepath.Join(dir, "extracted")
	result, skipped, err := Extract(out, extracted, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(skipped) != 0 {
		t.Fatalf("skipped = %v", skipped)
	}
	if result.Entries["db/cherrystudio.sqlite"].SHA256 != digests.Entries["db/cherrystudio.sqlite"].SHA256 {
		t.Fatal("entry digest mismatch")
	}
	data, err := os.ReadFile(filepath.Join(extracted, "logs", "readme.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "hello doctor" {
		t.Fatalf("extracted content = %q", data)
	}
}

func TestExtractFilterKeepsSkippedEntries(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "backup.tar.gz")
	if _, err := Write([]Source{
		{Name: "db/cherrystudio.sqlite", Data: []byte("db")},
		{Name: "user-data/Data/blob.bin", Data: []byte("blob")},
	}, out); err != nil {
		t.Fatal(err)
	}
	extracted := filepath.Join(dir, "extracted")
	result, skipped, err := Extract(out, extracted, func(name string) bool { return name == "db/cherrystudio.sqlite" })
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Entries) != 1 || len(skipped) != 1 || skipped[0] != "user-data/Data/blob.bin" {
		t.Fatalf("result = %+v skipped = %v", result.Entries, skipped)
	}
	if _, err := os.Stat(filepath.Join(extracted, "user-data", "Data", "blob.bin")); err == nil {
		t.Fatal("filtered entry should not be extracted")
	}
}

func TestSafeJoinRejectsTraversal(t *testing.T) {
	if _, err := SafeJoin("/tmp/root", "../escape"); err == nil {
		t.Fatal("expected traversal rejection")
	}
	if _, err := SafeJoin("/tmp/root", "/absolute"); err == nil {
		t.Fatal("expected absolute path rejection")
	}
	if _, err := SafeJoin("/tmp/root", "nested/file"); err != nil {
		t.Fatal(err)
	}
}

func TestFileSHA256(t *testing.T) {
	path := filepath.Join(t.TempDir(), "file.txt")
	if err := os.WriteFile(path, []byte("abc"), 0o600); err != nil {
		t.Fatal(err)
	}
	digest, err := FileSHA256(path)
	if err != nil {
		t.Fatal(err)
	}
	if digest != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("digest = %s", digest)
	}
}
