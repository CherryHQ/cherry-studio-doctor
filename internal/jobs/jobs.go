// Package jobs finds and cancels job rows a crashed Cherry Studio left in the
// running state.
package jobs

import (
	"database/sql"
	"time"

	"github.com/CherryHQ/cherry-studio-doctor/internal/sqlitex"
)

type Running struct {
	ID        string
	Type      string
	StartedAt sql.NullInt64
	Attempt   int64
}

type View struct {
	Running []Running
	Pending int64
	Delayed int64
}

const cancelReason = `{"code":"JOB_CANCELLED","message":"Cancelled by Cherry Studio Doctor: the previous session did not finish","retryable":false}`

// Inspect lists interrupted jobs. Any row still marked running while Doctor
// holds the database belongs to a process that is gone.
func Inspect(db *sql.DB) (View, error) {
	var view View
	rows, err := db.Query("SELECT id, type, started_at, attempt FROM job WHERE status = 'running' ORDER BY started_at, id")
	if err != nil {
		if sqlitex.IsNoSuchTable(err) {
			return view, nil
		}
		return view, err
	}
	for rows.Next() {
		var job Running
		if err := rows.Scan(&job.ID, &job.Type, &job.StartedAt, &job.Attempt); err != nil {
			rows.Close()
			return view, err
		}
		view.Running = append(view.Running, job)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return view, err
	}
	for _, status := range []string{"pending", "delayed"} {
		var count int64
		if err := db.QueryRow("SELECT COUNT(*) FROM job WHERE status = ?", status).Scan(&count); err != nil {
			return view, err
		}
		if status == "pending" {
			view.Pending = count
		} else {
			view.Delayed = count
		}
	}
	return view, nil
}

// Cancel marks the interrupted running rows as cancelled and returns them so a
// failed verification can restore them.
func Cancel(dbPath string) ([]Running, error) {
	db, err := sqlitex.OpenReadWrite(dbPath)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	tx, err := db.SQL.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.Query("SELECT id, type, started_at, attempt FROM job WHERE status = 'running' ORDER BY started_at, id")
	if err != nil {
		return nil, err
	}
	var previous []Running
	for rows.Next() {
		var job Running
		if err := rows.Scan(&job.ID, &job.Type, &job.StartedAt, &job.Attempt); err != nil {
			rows.Close()
			return nil, err
		}
		previous = append(previous, job)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	now := time.Now().UnixMilli()
	if _, err := tx.Exec(
		"UPDATE job SET status = 'cancelled', finished_at = ?, updated_at = ?, error = ? WHERE status = 'running'",
		now, now, cancelReason,
	); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return previous, nil
}

// Restore puts the rows captured by Cancel back into the running state.
func Restore(dbPath string, previous []Running) error {
	if len(previous) == 0 {
		return nil
	}
	db, err := sqlitex.OpenReadWrite(dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	tx, err := db.SQL.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	now := time.Now().UnixMilli()
	for _, job := range previous {
		if _, err := tx.Exec(
			"UPDATE job SET status = 'running', started_at = ?, finished_at = NULL, error = NULL, updated_at = ? WHERE id = ?",
			job.StartedAt, now, job.ID,
		); err != nil {
			return err
		}
	}
	return tx.Commit()
}
