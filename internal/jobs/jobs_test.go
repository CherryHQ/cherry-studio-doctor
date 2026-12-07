package jobs

import (
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CherryHQ/cherry-studio-doctor/internal/sqlitex"
)

func openTestDB(t *testing.T, path string) *sqlitex.DB {
	t.Helper()
	handle, err := sqlitex.OpenReadWrite(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(handle.Close)
	return handle
}

func createJobTable(t *testing.T, handle *sqlitex.DB) {
	t.Helper()
	if _, err := handle.SQL.Exec(`CREATE TABLE job (
		id TEXT PRIMARY KEY,
		type TEXT NOT NULL,
		status TEXT NOT NULL,
		started_at INTEGER,
		finished_at INTEGER,
		updated_at INTEGER,
		error TEXT,
		attempt INTEGER NOT NULL DEFAULT 0
	)`); err != nil {
		t.Fatal(err)
	}
}

type jobRow struct {
	id        string
	kind      string
	status    string
	startedAt sql.NullInt64
}

func insertJobs(t *testing.T, handle *sqlitex.DB, rows []jobRow) {
	t.Helper()
	for _, row := range rows {
		if _, err := handle.SQL.Exec(
			"INSERT INTO job (id, type, status, started_at, attempt) VALUES (?, ?, ?, ?, 1)",
			row.id, row.kind, row.status, row.startedAt,
		); err != nil {
			t.Fatal(err)
		}
	}
}

func TestInspectIgnoresMissingTable(t *testing.T) {
	handle := openTestDB(t, filepath.Join(t.TempDir(), "cherrystudio.sqlite"))
	view, err := Inspect(handle.SQL)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Running) != 0 {
		t.Fatalf("running = %+v", view.Running)
	}
}

func TestInspectListsRunningJobsAndQueues(t *testing.T) {
	handle := openTestDB(t, filepath.Join(t.TempDir(), "cherrystudio.sqlite"))
	createJobTable(t, handle)
	insertJobs(t, handle, []jobRow{
		{id: "job-a", kind: "chat-summary", status: "running", startedAt: sql.NullInt64{Int64: 100, Valid: true}},
		{id: "job-b", kind: "chat-summary", status: "running"},
		{id: "job-c", kind: "embedding", status: "pending"},
		{id: "job-d", kind: "embedding", status: "delayed"},
		{id: "job-e", kind: "embedding", status: "completed"},
	})
	view, err := Inspect(handle.SQL)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Running) != 2 {
		t.Fatalf("running = %+v", view.Running)
	}
	seen := map[string]Running{}
	for _, job := range view.Running {
		seen[job.ID] = job
	}
	if job, ok := seen["job-a"]; !ok || job.StartedAt.Int64 != 100 || !job.StartedAt.Valid || job.Attempt != 1 || job.Type != "chat-summary" {
		t.Fatalf("job-a = %+v", job)
	}
	if job, ok := seen["job-b"]; !ok || job.StartedAt.Valid {
		t.Fatalf("job-b = %+v", job)
	}
	if view.Pending != 1 || view.Delayed != 1 {
		t.Fatalf("pending = %d, delayed = %d", view.Pending, view.Delayed)
	}
}

func TestCancelAndRestore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cherrystudio.sqlite")
	handle := openTestDB(t, path)
	createJobTable(t, handle)
	insertJobs(t, handle, []jobRow{
		{id: "job-a", kind: "chat-summary", status: "running", startedAt: sql.NullInt64{Int64: 100, Valid: true}},
		{id: "job-b", kind: "embedding", status: "running", startedAt: sql.NullInt64{Int64: 200, Valid: true}},
		{id: "job-c", kind: "embedding", status: "pending"},
	})
	handle.Close()

	previous, err := Cancel(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(previous) != 2 {
		t.Fatalf("previous = %+v", previous)
	}

	handle = openTestDB(t, path)
	defer handle.Close()
	rows, err := handle.SQL.Query("SELECT id, status, finished_at, updated_at, error FROM job ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var id, status string
		var finished, updated sql.NullInt64
		var failure sql.NullString
		if err := rows.Scan(&id, &status, &finished, &updated, &failure); err != nil {
			t.Fatal(err)
		}
		switch id {
		case "job-a", "job-b":
			if status != "cancelled" || !finished.Valid || !updated.Valid {
				t.Fatalf("%s = %s finished %v updated %v", id, status, finished, updated)
			}
			var reason struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal([]byte(failure.String), &reason); err != nil || reason.Code != "JOB_CANCELLED" {
				t.Fatalf("%s error = %q (%v)", id, failure.String, err)
			}
			if !strings.Contains(failure.String, "Doctor") {
				t.Fatalf("%s error = %q", id, failure.String)
			}
		case "job-c":
			if status != "pending" || finished.Valid {
				t.Fatalf("job-c = %s finished %v", status, finished)
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}

	if err := Restore(path, previous); err != nil {
		t.Fatal(err)
	}
	var status string
	var started, finished sql.NullInt64
	var failure sql.NullString
	if err := handle.SQL.QueryRow("SELECT status, started_at, finished_at, error FROM job WHERE id = 'job-a'").Scan(&status, &started, &finished, &failure); err != nil {
		t.Fatal(err)
	}
	if status != "running" || !started.Valid || started.Int64 != 100 || finished.Valid || failure.Valid {
		t.Fatalf("job-a = %s started %v finished %v error %v", status, started, finished, failure)
	}
}

func TestCancelWithoutRunningJobs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cherrystudio.sqlite")
	handle := openTestDB(t, path)
	createJobTable(t, handle)
	insertJobs(t, handle, []jobRow{{id: "job-c", kind: "embedding", status: "pending"}})
	handle.Close()

	previous, err := Cancel(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(previous) != 0 {
		t.Fatalf("previous = %+v", previous)
	}
	if err := Restore(path, previous); err != nil {
		t.Fatal(err)
	}
}
