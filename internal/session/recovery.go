package session

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/CherryHQ/cherry-studio-doctor/internal/backup"
	"github.com/CherryHQ/cherry-studio-doctor/internal/ledger"
	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/restore"
)

// startRecovery handles the stranded-restore case with fixed steps. It runs
// before model resolution because a missing live database also removes the
// provider configuration, so no model could be selected anyway.
func (s *Session) startRecovery(ctx context.Context) error {
	s.mu.Lock()
	plan := *s.recovery
	s.startedAt = model.Now()
	s.mu.Unlock()

	cancelText := s.text("The recovery was cancelled.", "恢复已取消。")
	cancelled := func() error {
		s.setFailure("cancelled", cancelText)
		s.markFailed(cancelText)
		s.phaseSet(PhaseFailed)
		s.writeReport("failed")
		return ctx.Err()
	}
	if ctx.Err() != nil {
		return cancelled()
	}

	s.addActivity(Activity{
		Kind:    "step",
		Summary: s.text("Recovering the previous database with fixed steps (no model)", "正在按固定步骤恢复旧数据库（不需要模型）"),
		OK:      true,
	})

	s.phaseSet(PhaseBackup)
	s.addActivity(Activity{Kind: "step", Summary: s.text("Creating a consistent backup", "正在创建数据备份"), OK: true})
	s.mu.Lock()
	backupDir := filepath.Join(s.cfg.SessionDir, "backup")
	s.mu.Unlock()
	result, err := backup.CreateRestore(backup.RestoreOptions{
		AsidePath:   plan.AsidePath,
		JournalPath: plan.JournalPath,
		BackupDir:   backupDir,
	})
	if err != nil {
		detail := "backup failed: " + err.Error()
		s.setFailure("not-applied", detail)
		s.markFailed(detail)
		s.phaseSet(PhaseFailed)
		s.fail(fmt.Errorf("backup failed: %w", err))
		s.writeReport("failed")
		return err
	}
	s.mu.Lock()
	s.backup = result
	if s.ledger != nil {
		_ = s.ledger.Transition(ledger.Backup, func(l *ledger.Ledger) {
			l.BackupPath = result.Path
			l.BackupSHA = result.SHA256
			l.BackupMode = result.Mode
		})
		_ = ledger.Save(s.ledger)
	}
	s.mu.Unlock()
	s.addActivity(Activity{Kind: "backup", Name: result.Path, Summary: result.SHA256, OK: true})

	if ctx.Err() != nil {
		return cancelled()
	}

	s.phaseSet(PhaseRepair)
	s.addActivity(Activity{Kind: "step", Summary: s.text("Putting the previous database back in place", "正在把恢复前的数据库放回原位"), OK: true})
	applied, err := restore.ApplyStranded(plan)
	if err != nil {
		if ctx.Err() != nil {
			return cancelled()
		}
		s.setFailure("not-applied", err.Error())
		s.markFailed(err.Error())
		s.phaseSet(PhaseFailed)
		s.fail(err)
		s.writeReport("failed")
		return err
	}
	s.mu.Lock()
	s.recoveryApply = applied
	s.appliedAt = model.Now()
	if s.ledger != nil {
		if s.ledger.State == ledger.Preflight || s.ledger.State == ledger.Backup {
			_ = s.ledger.Transition(ledger.Running, func(l *ledger.Ledger) { l.AppliedAt = s.appliedAt })
		} else {
			s.ledger.Update(func(l *ledger.Ledger) { l.AppliedAt = s.appliedAt })
		}
		_ = ledger.Save(s.ledger)
	}
	s.mu.Unlock()
	s.addActivity(Activity{Kind: "step", Summary: s.text("The previous database is back in place", "恢复前的数据库已放回原位"), OK: true})
	if applied != nil && applied.Resources > 0 {
		s.addActivity(Activity{Kind: "step", Summary: s.text(
			fmt.Sprintf("Reversed %d file moves from the interrupted restore", applied.Resources),
			fmt.Sprintf("已撤销中断恢复中的 %d 个文件移动", applied.Resources),
		), OK: true})
	}
	s.addActivity(Activity{Kind: "step", Summary: s.text("The unfinished restore record is disabled", "未完成的恢复记录已停用"), OK: true})
	s.mu.Lock()
	s.summary = s.text(
		"The previous database is back in place, the files the interrupted restore had already moved are back in their previous state, and the restore record is disabled. The downloaded backup archive is untouched, so the restore can be tried again later.",
		"已放回恢复前的数据库，并把中断恢复已移动的文件恢复到之前的状态，同时停用了恢复记录。原来的备份包没有被改动，之后仍可以重新尝试恢复。",
	)
	s.mu.Unlock()

	ok, detail := s.verifyRepair(ctx)
	if ctx.Err() != nil {
		s.failWithRollback(s.text("The recovery was cancelled before verification finished.", "恢复在验证完成前被取消。"))
		return ctx.Err()
	}
	if !ok {
		s.failWithRollback(detail)
		return errors.New(detail)
	}
	s.succeedRepair("", s.text("Recovery verified", "恢复已通过验证"))
	return nil
}
