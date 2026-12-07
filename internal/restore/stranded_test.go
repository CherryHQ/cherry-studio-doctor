package restore

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CherryHQ/cherry-studio-doctor/internal/testdb"
)

type strandedEnv struct {
	userData    string
	livePath    string
	journalPath string
	asidePath   string
	workPath    string
	restoreID   string
}

func newStrandedEnv(t *testing.T) strandedEnv {
	t.Helper()
	userData := t.TempDir()
	restoreID := "restore-20260101-000000"
	return strandedEnv{
		userData:    userData,
		livePath:    filepath.Join(userData, "Data", "cherrystudio.sqlite"),
		journalPath: JournalPath(userData),
		asidePath:   filepath.Join(userData, "restore-staging", restoreID, "aside", "cherrystudio.sqlite"),
		workPath:    filepath.Join(userData, "restore-staging", restoreID, "work.sqlite"),
		restoreID:   restoreID,
	}
}

// seedAside builds the parked previous database as a real migrated database so
// ApplyStranded's quick_check runs against realistic content.
func (e strandedEnv) seedAside(t *testing.T) {
	t.Helper()
	if err := testdb.Ensure(e.asidePath, testdb.Options{Migrations: 1}); err != nil {
		t.Fatal(err)
	}
}

func (e strandedEnv) writeJournal(t *testing.T, mutate func(map[string]any)) []byte {
	t.Helper()
	doc := map[string]any{
		"version":   1,
		"restoreId": e.restoreID,
		"createdAt": "2026-01-01T00:00:00.000Z",
		"state":     "promoting",
		"step":      "live-aside",
		"db": map[string]any{
			"promote":     relativeTo(t, e.userData, e.workPath),
			"aside":       relativeTo(t, e.userData, e.asidePath),
			"fingerprint": "fingerprint",
			"chain":       []map[string]any{{"folderMillis": 1, "hash": "abc"}},
		},
		"fileResources": []any{},
	}
	if mutate != nil {
		mutate(doc)
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(e.journalPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.journalPath, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return data
}

func relativeTo(t *testing.T, root, target string) string {
	t.Helper()
	rel, err := filepath.Rel(root, target)
	if err != nil {
		t.Fatal(err)
	}
	return rel
}

func TestInspectStrandedPromotingPlan(t *testing.T) {
	e := newStrandedEnv(t)
	e.seedAside(t)
	e.writeJournal(t, nil)

	plan := InspectStranded(e.userData, e.livePath)
	if plan == nil {
		t.Fatal("expected a stranded plan")
	}
	if plan.JournalState != "promoting" || plan.RestoreID != e.restoreID {
		t.Fatalf("plan = %+v", plan)
	}
	if plan.AsidePath != e.asidePath || plan.WorkPath != e.workPath || plan.JournalPath != e.journalPath {
		t.Fatalf("plan paths = %+v", plan)
	}
}

func TestInspectStrandedStagedPlan(t *testing.T) {
	e := newStrandedEnv(t)
	e.seedAside(t)
	e.writeJournal(t, func(doc map[string]any) {
		doc["state"] = "staged"
		delete(doc, "step")
	})

	plan := InspectStranded(e.userData, e.livePath)
	if plan == nil || plan.JournalState != "staged" {
		t.Fatalf("plan = %+v", plan)
	}
}

func TestInspectStrandedTerminalStates(t *testing.T) {
	for _, state := range []string{"completed", "failed", "expired"} {
		t.Run(state, func(t *testing.T) {
			e := newStrandedEnv(t)
			e.seedAside(t)
			e.writeJournal(t, func(doc map[string]any) {
				doc["state"] = state
				doc["step"] = "live-aside"
			})
			plan := InspectStranded(e.userData, e.livePath)
			if plan == nil || plan.JournalState != state {
				t.Fatalf("plan = %+v", plan)
			}
		})
	}
}

func TestInspectStrandedIgnoresNonFatalShapes(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(t *testing.T, e strandedEnv)
	}{
		{
			name: "live database present",
			mutate: func(t *testing.T, e strandedEnv) {
				if err := os.WriteFile(e.livePath, []byte("live"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "aside missing",
			mutate: func(t *testing.T, e strandedEnv) {
				if err := os.Remove(e.asidePath); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "aside is a directory",
			mutate: func(t *testing.T, e strandedEnv) {
				if err := os.Remove(e.asidePath); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(e.asidePath, 0o700); err != nil {
					t.Fatal(err)
				}
			},
		},
		{
			name: "unknown journal version",
			mutate: func(t *testing.T, e strandedEnv) {
				e.writeJournal(t, func(doc map[string]any) { doc["version"] = 2 })
			},
		},
		{
			name: "unknown journal state",
			mutate: func(t *testing.T, e strandedEnv) {
				e.writeJournal(t, func(doc map[string]any) { doc["state"] = "weird" })
			},
		},
		{
			name: "aside outside user data",
			mutate: func(t *testing.T, e strandedEnv) {
				e.writeJournal(t, func(doc map[string]any) {
					doc["db"].(map[string]any)["aside"] = filepath.Join(t.TempDir(), "elsewhere.sqlite")
				})
			},
		},
		{
			name: "corrupt journal",
			mutate: func(t *testing.T, e strandedEnv) {
				if err := os.WriteFile(e.journalPath, []byte("not json"), 0o600); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newStrandedEnv(t)
			e.seedAside(t)
			e.writeJournal(t, nil)
			tc.mutate(t, e)
			if plan := InspectStranded(e.userData, e.livePath); plan != nil {
				t.Fatalf("expected no plan, got %+v", plan)
			}
		})
	}
}

func TestApplyStrandedRestoresAsideAndQuarantinesJournal(t *testing.T) {
	e := newStrandedEnv(t)
	e.seedAside(t)
	insertTopic(t, e.asidePath, "keep")
	journal := e.writeJournal(t, nil)

	plan := InspectStranded(e.userData, e.livePath)
	if plan == nil {
		t.Fatal("expected a stranded plan")
	}
	result, err := ApplyStranded(*plan)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if result.LivePath != e.livePath {
		t.Fatalf("result = %+v", result)
	}
	if count := topicCount(t, e.livePath); count != 1 {
		t.Fatalf("live database has %d rows, want the aside content", count)
	}
	if result.StagingQuarantine == "" {
		t.Fatal("the staging tree must be quarantined")
	}
	if _, err := os.Stat(filepath.Join(result.StagingQuarantine, "aside", "cherrystudio.sqlite")); err != nil {
		t.Fatalf("the aside database must be preserved: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(filepath.Dir(e.asidePath))); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the staging tree must be moved out of app staging, err = %v", err)
	}
	if _, err := os.Stat(e.journalPath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the active journal must be moved aside, err = %v", err)
	}
	if !strings.HasPrefix(filepath.Base(result.JournalQuarantine), "restore-journal.failed-") {
		t.Fatalf("quarantine = %s", result.JournalQuarantine)
	}
	quarantined, err := os.ReadFile(result.JournalQuarantine)
	if err != nil {
		t.Fatal(err)
	}
	if string(quarantined) != string(journal) {
		t.Fatal("the quarantined journal does not match the original")
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(e.livePath + suffix); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected %s sidecar on the restored database", suffix)
		}
	}
}

func TestApplyStrandedRefusesCorruptAside(t *testing.T) {
	e := newStrandedEnv(t)
	if err := os.MkdirAll(filepath.Dir(e.asidePath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.asidePath, []byte("not a database"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.writeJournal(t, nil)

	plan := InspectStranded(e.userData, e.livePath)
	if plan == nil {
		t.Fatal("expected a stranded plan")
	}
	if _, err := ApplyStranded(*plan); err == nil {
		t.Fatal("expected a corrupt aside database to be rejected")
	}
	if _, err := os.Stat(e.livePath); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused apply must leave the live slot empty, err = %v", err)
	}
	if _, err := os.Stat(e.journalPath); err != nil {
		t.Fatalf("a refused apply must leave the journal untouched: %v", err)
	}
}

func TestUndoStrandedRestoresPreRepairState(t *testing.T) {
	e := newStrandedEnv(t)
	e.seedAside(t)
	insertTopic(t, e.asidePath, "keep")
	journal := e.writeJournal(t, nil)

	plan := InspectStranded(e.userData, e.livePath)
	if plan == nil {
		t.Fatal("expected a stranded plan")
	}
	result, err := ApplyStranded(*plan)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if err := os.WriteFile(e.livePath+"-wal", []byte("wal"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := UndoStranded(*plan, result); err != nil {
		t.Fatalf("undo: %v", err)
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if _, err := os.Stat(e.livePath + suffix); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("undo left %s in the live slot", suffix)
		}
	}
	restored, err := os.ReadFile(e.journalPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(restored) != string(journal) {
		t.Fatal("undo did not restore the original journal")
	}
	if _, err := os.Stat(result.JournalQuarantine); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("undo left the quarantined journal behind, err = %v", err)
	}
	if count := topicCount(t, e.asidePath); count != 1 {
		t.Fatalf("undo changed the aside database, rows = %d", count)
	}
}

func TestCopyWithSidecarsCopiesWalAndShm(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "source.sqlite")
	dst := filepath.Join(dir, "target.sqlite")
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if err := os.WriteFile(src+suffix, []byte("data"+suffix), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := copyWithSidecars(src, dst); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		got, err := os.ReadFile(dst + suffix)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != "data"+suffix {
			t.Fatalf("copied %s = %q", suffix, got)
		}
	}
}

func TestApplyStrandedReversesAppliedFileResources(t *testing.T) {
	e := newStrandedEnv(t)
	e.seedAside(t)
	staging := filepath.Join(e.userData, "restore-staging", e.restoreID)
	addLive := filepath.Join(e.userData, "Data", "add.txt")
	addStaging := filepath.Join(staging, "resources", "Data", "add.txt")
	dirLive := filepath.Join(e.userData, "IndexedDB")
	dirAside := filepath.Join(staging, "aside", "IndexedDB")
	dirStaging := filepath.Join(staging, "resources", "IndexedDB")
	for _, path := range []string{addLive, filepath.Join(dirLive, "new.txt"), filepath.Join(dirAside, "old.txt")} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(filepath.Base(path)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	journal := e.writeJournal(t, func(doc map[string]any) {
		doc["fileResources"] = []any{
			map[string]any{"kind": "blob-add", "stagingPath": relativeTo(t, e.userData, addStaging), "livePath": relativeTo(t, e.userData, addLive)},
			map[string]any{"kind": "overwrite", "stagingPath": relativeTo(t, e.userData, dirStaging), "livePath": relativeTo(t, e.userData, dirLive), "asidePath": relativeTo(t, e.userData, dirAside)},
		}
	})
	plan := InspectStranded(e.userData, e.livePath)
	if plan == nil || plan.Resources != 2 {
		t.Fatalf("plan = %+v", plan)
	}
	result, err := ApplyStranded(*plan)
	if err != nil {
		t.Fatalf("apply: %v", err)
	}
	if _, err := os.Stat(addLive); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the added file must be rolled back, err = %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(dirLive, "old.txt")); err != nil || string(got) != "old.txt" {
		t.Fatalf("the overwritten directory was not restored: %q, %v", got, err)
	}
	if _, err := os.Stat(filepath.Join(dirLive, "new.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the new directory content must be moved aside, err = %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(result.StagingQuarantine, "resources", "Data", "add.txt")); err != nil || string(got) != "add.txt" {
		t.Fatalf("the added file was not preserved in staging: %q, %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(result.StagingQuarantine, "resources", "IndexedDB", "new.txt")); err != nil || string(got) != "new.txt" {
		t.Fatalf("the new directory was not preserved in staging: %q, %v", got, err)
	}
	if err := UndoStranded(*plan, result); err != nil {
		t.Fatalf("undo: %v", err)
	}
	if got, err := os.ReadFile(addLive); err != nil || string(got) != "add.txt" {
		t.Fatalf("undo did not reapply the added file: %q, %v", got, err)
	}
	if got, err := os.ReadFile(filepath.Join(dirLive, "new.txt")); err != nil || string(got) != "new.txt" {
		t.Fatalf("undo did not reapply the overwritten directory: %q, %v", got, err)
	}
	if _, err := os.Stat(dirStaging); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("undo left a copied staging directory, err = %v", err)
	}
	restored, err := os.ReadFile(e.journalPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(restored) != string(journal) {
		t.Fatal("undo did not restore the original journal")
	}
}

func TestReverseResourcesKeepsUntouchedLiveDataOnFailure(t *testing.T) {
	e := newStrandedEnv(t)
	live := filepath.Join(e.userData, "IndexedDB")
	if err := os.MkdirAll(live, 0o700); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(live, "keep.txt")
	if err := os.WriteFile(keep, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	staging := filepath.Join(e.userData, "restore-staging", e.restoreID, "resources", "IndexedDB")
	missingAside := filepath.Join(e.userData, "restore-staging", e.restoreID, "aside", "IndexedDB")
	e.writeJournal(t, func(doc map[string]any) {
		doc["fileResources"] = []any{
			map[string]any{"kind": "overwrite", "stagingPath": relativeTo(t, e.userData, staging), "livePath": relativeTo(t, e.userData, live), "asidePath": relativeTo(t, e.userData, missingAside)},
			map[string]any{"kind": "overwrite", "stagingPath": "../escape", "livePath": "IndexedDB"},
		}
	})
	if _, err := reverseResources(StrandedPlan{UserData: e.userData}); err == nil {
		t.Fatal("expected the path escape to fail the reversal")
	}
	if got, err := os.ReadFile(keep); err != nil || string(got) != "keep" {
		t.Fatalf("untouched live data was modified: %q, %v", got, err)
	}
}
