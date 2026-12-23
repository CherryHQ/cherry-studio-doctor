package session

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/CherryHQ/cherry-studio-doctor/internal/backup"
	"github.com/CherryHQ/cherry-studio-doctor/internal/fileperm"
	"github.com/CherryHQ/cherry-studio-doctor/internal/jobs"
	"github.com/CherryHQ/cherry-studio-doctor/internal/ledger"
	"github.com/CherryHQ/cherry-studio-doctor/internal/migrationchain"
	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/occupancy"
	"github.com/CherryHQ/cherry-studio-doctor/internal/preflight"
	"github.com/CherryHQ/cherry-studio-doctor/internal/sqliterepair"
	"github.com/CherryHQ/cherry-studio-doctor/internal/sqlitex"
)

func (s *Session) enterBusy(userData, dbPath string, view occupancy.View) {
	evidence := occupancy.Label(view.Holders)
	if evidence == "" {
		evidence = occupancy.Label(view.Residual)
	}
	summary := s.text(
		fmt.Sprintf("%d process(es) are holding the database open, so Cherry Studio cannot start.", len(view.Holders)),
		fmt.Sprintf("有 %d 个进程正在占用数据库，Cherry Studio 无法启动。", len(view.Holders)),
	)
	if view.Partial {
		summary = s.text(
			"Leftover Cherry Studio processes may still hold the database open.",
			"残留的 Cherry Studio 进程可能仍占用数据库。",
		)
	}
	s.mu.Lock()
	s.busy = &view
	s.findings = append(s.findings, model.Finding{Category: "database-busy", Severity: model.SeverityError, Summary: summary, Evidence: evidence})
	s.mu.Unlock()
	s.addActivity(Activity{Kind: "finding", Name: "database-busy", Summary: summary, OK: false})

	fingerprint, _ := preflight.Fingerprint(dbPath)
	s.mu.Lock()
	s.ledger = ledger.Create(s.cfg.SessionDir, userData, dbPath, s.cfg.BackupMode, fingerprint)
	_ = ledger.Save(s.ledger)
	s.mu.Unlock()

	s.addActivity(Activity{
		Kind:    "step",
		Summary: s.text("Ending the occupying processes needs no model and does not change the database.", "结束占用进程不需要模型，也不会修改数据库。"),
		OK:      true,
	})
	s.phaseSet(PhaseReady)
}

// inspectInterruptedData reports the two interrupted-state classes Doctor can
// repair without a model: a forked migration ledger and jobs a dead session
// left marked running.
func (s *Session) inspectInterruptedData(dbPath string) {
	folder, err := migrationchain.Locate(s.cfg.Platform, s.cfg.Executable, s.cfg.Migrations)
	if err == nil {
		if handle, openErr := sqlitex.OpenSnapshot(dbPath); openErr == nil {
			view, inspectErr := migrationchain.Inspect(handle.SQL, folder)
			handle.Close()
			if inspectErr == nil {
				s.reportMigration(dbPath, folder, view)
			}
		}
	}
	if handle, openErr := sqlitex.OpenSnapshot(dbPath); openErr == nil {
		view, inspectErr := jobs.Inspect(handle.SQL)
		handle.Close()
		if inspectErr == nil && len(view.Running) > 0 {
			s.reportInterrupted(view)
		}
	}
}

func (s *Session) reportMigration(dbPath, folder string, view migrationchain.View) {
	if view.Status != migrationchain.StatusFork && view.Status != migrationchain.StatusAhead {
		return
	}
	severity := model.SeverityError
	var summary, evidence string
	if view.Status == migrationchain.StatusAhead {
		severity = model.SeverityWarning
		summary = s.text(
			"The database was migrated by a newer Cherry Studio than the installed one. Update the app instead of repairing this database.",
			"数据库由比当前安装版本更新的 Cherry Studio 迁移。请升级应用，而不是修复这个数据库。",
		)
		evidence = s.text(
			fmt.Sprintf("%d recorded migration(s), %d bundled", len(view.Ledger), len(view.Entries)),
			fmt.Sprintf("已记录 %d 条迁移，内置 %d 条", len(view.Ledger), len(view.Entries)),
		)
	} else {
		ok, missing, err := migrationchain.ContainsSnapshot(dbPath, view.Entries)
		view.Repairable = err == nil && ok
		view.Missing = missing
		switch {
		case view.Repairable:
			summary = s.text(
				"The migration ledger does not match the app's bundled chain, but the database already contains every expected object, so Doctor can rewrite the ledger.",
				"迁移记录与应用内置迁移链不一致，但数据库已包含全部目标对象，Doctor 可以重写迁移记录。",
			)
			evidence = s.text(
				fmt.Sprintf("%d bundled migration(s)", len(view.Entries)),
				fmt.Sprintf("内置 %d 条迁移", len(view.Entries)),
			)
		case err != nil:
			summary = s.text(
				"The migration ledger does not match the app's bundled chain and Doctor could not verify the schema.",
				"迁移记录与应用内置迁移链不一致，Doctor 无法验证数据库结构。",
			)
			evidence = err.Error()
		default:
			summary = fmt.Sprintf(s.text(
				"The migration ledger does not match the app's bundled chain, and %d object(s) the chain creates are missing, so Doctor will not rewrite the ledger.",
				"迁移记录与应用内置迁移链不一致，且缺少 %d 个迁移链创建的对象，Doctor 不会重写迁移记录。",
			), len(missing))
			evidence = limitList(missing, 5)
		}
	}
	s.mu.Lock()
	s.findings = append(s.findings, model.Finding{Category: "migration-ledger", Severity: severity, Summary: summary, Evidence: evidence})
	if view.Status == migrationchain.StatusFork {
		s.migration = &migrationPlan{Folder: folder, View: view}
	}
	if view.Status == migrationchain.StatusAhead {
		s.migrationAhead = true
	}
	s.mu.Unlock()
	s.addActivity(Activity{Kind: "finding", Name: "migration-ledger", Summary: summary, OK: severity != model.SeverityError})
}

func (s *Session) reportInterrupted(view jobs.View) {
	summary := fmt.Sprintf(s.text(
		"%d interrupted job(s) are still marked running after the previous session ended, which can keep startup recovery busy.",
		"有 %d 个任务在上次会话结束后仍标记为运行中，可能让启动恢复持续占用 CPU。",
	), len(view.Running))
	s.mu.Lock()
	s.interrupted = &view
	s.findings = append(s.findings, model.Finding{
		Category: "job-interrupted",
		Severity: model.SeverityError,
		Summary:  summary,
		Evidence: interruptedTypes(view),
	})
	s.mu.Unlock()
	s.addActivity(Activity{Kind: "finding", Name: "job-interrupted", Summary: summary, OK: false})
}

func interruptedTypes(view jobs.View) string {
	counts := make(map[string]int, len(view.Running))
	for _, job := range view.Running {
		counts[job.Type]++
	}
	names := make([]string, 0, len(counts))
	for name := range counts {
		names = append(names, name)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, fmt.Sprintf("%s (%d)", name, counts[name]))
	}
	return strings.Join(parts, ", ")
}

func limitList(values []string, limit int) string {
	if len(values) <= limit {
		return strings.Join(values, ", ")
	}
	return strings.Join(values[:limit], ", ") + fmt.Sprintf(", +%d more", len(values)-limit)
}

func (s *Session) enterMigration(userData, dbPath string, plan migrationPlan) {
	s.mu.Lock()
	s.migration = &plan
	s.mu.Unlock()
	s.addActivity(Activity{
		Kind:    "step",
		Summary: s.text("Rewriting the migration ledger needs no model; a consistent backup is created first.", "重写迁移记录不需要模型；开始前会先创建一致备份。"),
		OK:      true,
	})
	s.createFixedLedger(userData, dbPath)
	s.phaseSet(PhaseReady)
}

func (s *Session) enterInterrupted(userData, dbPath string, view jobs.View) {
	s.mu.Lock()
	s.interrupted = &view
	s.mu.Unlock()
	s.addActivity(Activity{
		Kind:    "step",
		Summary: s.text("Cancelling interrupted jobs needs no model; a consistent backup is created first.", "取消中断的任务不需要模型；开始前会先创建一致备份。"),
		OK:      true,
	})
	s.createFixedLedger(userData, dbPath)
	s.phaseSet(PhaseReady)
}

func (s *Session) createFixedLedger(userData, dbPath string) {
	fingerprint, _ := preflight.Fingerprint(dbPath)
	s.mu.Lock()
	s.ledger = ledger.Create(s.cfg.SessionDir, userData, dbPath, s.cfg.BackupMode, fingerprint)
	_ = ledger.Save(s.ledger)
	s.mu.Unlock()
}

// permissionsEligible mirrors busyEligible: a manually opened Doctor must not
// offer to rewrite permissions while the app starts normally.
func (s *Session) permissionsEligible(view fileperm.View, force bool) bool {
	if !s.cfg.SkipBootCheck && s.cfg.ParentPID <= 0 && !force {
		return false
	}
	return len(view.Files) > 0
}

func (s *Session) enterPermissions(userData, dbPath string, view fileperm.View) {
	names := make([]string, 0, len(view.Files))
	for _, file := range view.Files {
		names = append(names, file.Path)
	}
	summary := s.text(
		fmt.Sprintf("%d database file(s) are read-only, so Cherry Studio cannot write to the database.", len(view.Files)),
		fmt.Sprintf("有 %d 个数据库文件是只读的，Cherry Studio 无法写入数据库。", len(view.Files)),
	)
	if view.Blocked {
		summary = s.text(
			"Some database files are read-only and belong to another user, so Doctor cannot change them.",
			"部分数据库文件是只读的，且属于其他用户，Doctor 无法修改。",
		)
	}
	s.mu.Lock()
	s.permissions = &view
	s.findings = append(s.findings, model.Finding{Category: "database-readonly", Severity: model.SeverityError, Summary: summary, Evidence: strings.Join(names, ", ")})
	s.mu.Unlock()
	s.addActivity(Activity{Kind: "finding", Name: "database-readonly", Summary: summary, OK: false})

	fingerprint, _ := preflight.Fingerprint(dbPath)
	s.mu.Lock()
	s.ledger = ledger.Create(s.cfg.SessionDir, userData, dbPath, s.cfg.BackupMode, fingerprint)
	_ = ledger.Save(s.ledger)
	s.mu.Unlock()

	s.addActivity(Activity{
		Kind:    "step",
		Summary: s.text("Clearing the read-only state needs no model and does not change the database contents.", "解除只读状态不需要模型，也不会修改数据库内容。"),
		OK:      true,
	})
	s.phaseSet(PhaseReady)
}

func (s *Session) enterJournal(userData, dbPath string, view sqliterepair.View) {
	names := make([]string, 0, len(view.Files))
	for _, file := range view.Files {
		names = append(names, file.Path)
	}
	summary := s.text(
		"The database has an unfinished journal or WAL, so Cherry Studio may refuse to open it.",
		"数据库存在未完成的日志或 WAL，Cherry Studio 可能因此无法打开。",
	)
	s.mu.Lock()
	s.journal = &view
	s.findings = append(s.findings, model.Finding{Category: "database-journal", Severity: model.SeverityError, Summary: summary, Evidence: strings.Join(names, ", ")})
	s.mu.Unlock()
	s.addActivity(Activity{Kind: "finding", Name: "database-journal", Summary: summary, OK: false})

	fingerprint, _ := preflight.Fingerprint(dbPath)
	s.mu.Lock()
	s.ledger = ledger.Create(s.cfg.SessionDir, userData, dbPath, s.cfg.BackupMode, fingerprint)
	_ = ledger.Save(s.ledger)
	s.mu.Unlock()

	s.addActivity(Activity{
		Kind:    "step",
		Summary: s.text("Replaying or discarding the journal needs no model; the database files are snapshotted byte-for-byte first.", "回收数据库日志不需要模型；开始前会先按字节快照数据库文件。"),
		OK:      true,
	})
	s.phaseSet(PhaseReady)
}

// startBusy ends the processes that hold or may hold the database, then
// relaunches the app. It never edits the database, so there is nothing to
// back up or roll back.
func (s *Session) startBusy(ctx context.Context) error {
	s.mu.Lock()
	dbPath := s.dbPath
	s.startedAt = model.Now()
	s.mu.Unlock()

	cancelText := s.text("The cleanup was cancelled.", "清理已取消。")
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

	view := s.inspectOccupancy(dbPath)
	s.mu.Lock()
	s.busy = &view
	s.mu.Unlock()
	if view.Blocked {
		return s.failBusy(s.text(
			"A program outside Cherry Studio is using the database. Close it, then diagnose again.",
			"Cherry Studio 之外的进程正在使用数据库。请关闭它，然后重新诊断。",
		))
	}
	// Holders are attributable on macOS and Linux and are the only processes
	// that can block startup, so cleanups there stay limited to them. Windows
	// cannot attribute an open file to a process, so it falls back to ending
	// every Cherry Studio process it found.
	targets := occupancy.TerminateTargets(view, view.Partial)

	s.phaseSet(PhaseRepair)
	s.mu.Lock()
	if s.ledger != nil && (s.ledger.State == ledger.Preflight || s.ledger.State == ledger.Backup) {
		_ = s.ledger.Transition(ledger.Running, nil)
		_ = ledger.Save(s.ledger)
	}
	s.mu.Unlock()

	if len(targets) == 0 {
		s.addActivity(Activity{Kind: "step", Summary: s.text("No Cherry Studio process is holding the database anymore.", "已经没有任何 Cherry Studio 进程占用数据库。"), OK: true})
	}

	ended := 0
	for _, entry := range targets {
		if ctx.Err() != nil {
			return cancelled()
		}
		name := entry.Name
		if name == "" {
			name = "Cherry Studio"
		}
		s.addActivity(Activity{Kind: "step", Summary: fmt.Sprintf(s.text("Ending %s (PID %d)…", "正在结束 %s（PID %d）…"), name, entry.PID)})
		forced, err := occupancy.Stop(entry, 6*time.Second)
		if err != nil {
			s.addActivity(Activity{Kind: "error", Summary: err.Error(), OK: false})
			continue
		}
		ended++
		if forced {
			s.addActivity(Activity{Kind: "log", Summary: fmt.Sprintf(s.text("%s (PID %d) ignored the exit request and was forced to stop.", "%s（PID %d）未响应退出请求，已强制结束。"), name, entry.PID), OK: true})
		}
		s.addActivity(Activity{Kind: "step", Summary: fmt.Sprintf(s.text("%s (PID %d) has stopped.", "%s（PID %d）已结束。"), name, entry.PID), OK: true})
	}
	if ctx.Err() != nil {
		return cancelled()
	}

	locked, probeErr := sqlitex.ProbeWrite(dbPath)
	if probeErr == nil && locked {
		current := s.inspectOccupancy(dbPath)
		blockers := occupancy.ForeignHolders(current)
		if len(blockers) == 0 {
			blockers = current.Holders
		}
		detail := s.text("The database is still locked by another process.", "数据库仍被其他进程锁定。")
		if len(blockers) > 0 {
			detail = fmt.Sprintf(s.text("The database is still in use by %s. Close it, then diagnose again.", "数据库仍被 %s 占用。请关闭后重新诊断。"), occupancy.Label(blockers))
		}
		return s.failBusy(detail)
	}

	s.mu.Lock()
	s.summary = fmt.Sprintf(s.text("Ended %d Cherry Studio process(es). The database was not modified.", "已结束 %d 个占用或残留的 Cherry Studio 进程。数据库没有被修改。"), ended)
	s.mu.Unlock()

	ok, detail := s.verifyRepair(ctx)
	if ctx.Err() != nil {
		return cancelled()
	}
	if !ok {
		s.setFailure("not-applied", detail)
		s.markFailed(detail)
		s.phaseSet(PhaseFailed)
		s.addActivity(Activity{Kind: "error", Summary: detail, OK: false})
		s.writeReport("failed")
		return errors.New(detail)
	}

	s.succeedRepair("", s.text("The database is free and Cherry Studio started.", "数据库占用已解除，Cherry Studio 已启动。"))
	return nil
}

func (s *Session) failBusy(detail string) error {
	s.setFailure("busy", detail)
	s.markFailed(detail)
	s.phaseSet(PhaseFailed)
	s.addActivity(Activity{Kind: "error", Summary: detail, OK: false})
	s.writeReport("failed")
	return errors.New(detail)
}

// startJournal lets SQLite replay, roll back, or reset residual journal/WAL
// files. The database files are archived byte-for-byte first, and any failure
// or verification problem restores that snapshot.
func (s *Session) startJournal(ctx context.Context) error {
	s.mu.Lock()
	dbPath := s.dbPath
	s.startedAt = model.Now()
	s.journalTried = true
	s.mu.Unlock()

	cancelText := s.text("The journal repair was cancelled.", "日志修复已取消。")
	if ctx.Err() != nil {
		return s.failJournal("cancelled", cancelText)
	}

	view := sqliterepair.Inspect(dbPath)
	s.mu.Lock()
	s.journal = &view
	s.mu.Unlock()
	if len(view.Files) == 0 {
		s.mu.Lock()
		s.outcome = "succeeded"
		s.summary = s.text("The journal or WAL residue is already gone, so no change was needed.", "数据库日志或 WAL 残留已经不存在，无需修改。")
		s.finishedAt = model.Now()
		s.mu.Unlock()
		s.phaseSet(PhaseSucceeded)
		s.addActivity(Activity{Kind: "step", Summary: s.text("The journal or WAL residue is already gone.", "数据库日志或 WAL 残留已经不存在。"), OK: true})
		s.writeReport("succeeded")
		return nil
	}

	s.phaseSet(PhaseBackup)
	s.addActivity(Activity{Kind: "step", Summary: s.text("Snapshotting the database files byte-for-byte", "正在按字节快照数据库文件"), OK: true})
	snapshot, err := sqliterepair.TakeSnapshot(dbPath, filepath.Join(s.cfg.SessionDir, "journal-snapshot"))
	if err != nil {
		return s.failJournal("not-applied", s.text("Doctor could not snapshot the database files: ", "Doctor 无法快照数据库文件：")+err.Error())
	}
	result, err := backup.CreateJournal(backup.JournalOptions{
		DBPath:      dbPath,
		SnapshotDir: snapshot.Dir,
		BackupDir:   filepath.Join(s.cfg.SessionDir, "backup"),
	})
	if err != nil {
		return s.failJournal("not-applied", s.text("Backup failed: ", "备份失败：")+err.Error())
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
		return s.failJournal("cancelled", cancelText)
	}

	s.phaseSet(PhaseRepair)
	s.mu.Lock()
	if s.ledger != nil && (s.ledger.State == ledger.Preflight || s.ledger.State == ledger.Backup) {
		_ = s.ledger.Transition(ledger.Running, nil)
		_ = ledger.Save(s.ledger)
	}
	s.mu.Unlock()

	s.addActivity(Activity{Kind: "step", Summary: s.text("Letting SQLite resolve the journal or WAL", "正在让 SQLite 回收日志或 WAL"), OK: true})
	report, undo, err := sqliterepair.Repair(dbPath, snapshot)
	if err != nil {
		return s.failJournal("not-applied", s.text("Doctor could not recover the database files: ", "Doctor 无法回收数据库文件：")+err.Error())
	}
	s.mu.Lock()
	s.appliedAt = model.Now()
	if s.ledger != nil {
		s.ledger.Update(func(l *ledger.Ledger) { l.AppliedAt = s.appliedAt })
		_ = ledger.Save(s.ledger)
	}
	s.mu.Unlock()

	if report.JournalCleared {
		s.addActivity(Activity{Kind: "step", Summary: s.text("Rolled back the leftover journal and removed it", "已回滚并移除残留日志"), OK: true})
	}
	if report.WALDiscarded {
		s.addActivity(Activity{Kind: "step", Summary: s.text("The WAL could not be replayed, so it was discarded", "WAL 无法重放，已将其丢弃"), OK: true})
	} else if report.WAL {
		s.addActivity(Activity{Kind: "step", Summary: s.text("Replayed the WAL and checkpointed it into the database", "已重放 WAL 并写回数据库"), OK: true})
	}
	s.addActivity(Activity{Kind: "step", Summary: s.text("quick_check passed", "quick_check 已通过"), OK: true})
	s.mu.Lock()
	s.summary = s.journalSummary(report)
	s.mu.Unlock()

	ok, detail := s.verifyRepair(ctx)
	if ctx.Err() != nil {
		return s.revertJournal(undo, "cancelled", s.text("The repair was cancelled before verification finished.", "修复在验证完成前被取消。"))
	}
	if !ok {
		return s.revertJournal(undo, "not-applied", detail)
	}
	s.succeedRepair("", s.text("The database files were recovered and Cherry Studio started.", "数据库文件已回收，Cherry Studio 已启动。"))
	return nil
}

func (s *Session) journalSummary(report sqliterepair.Report) string {
	if report.WALDiscarded {
		return s.text(
			"Discarded a WAL that SQLite could not replay and kept the database at its last checkpoint. Transactions that existed only in that WAL may be lost.",
			"已丢弃 SQLite 无法重放的 WAL，数据库保留在最后一次检查点。仅存在于该 WAL 中的事务可能丢失。",
		)
	}
	if report.WAL {
		return s.text(
			"Replayed the unfinished WAL into the database and checkpointed it. No rows were dropped.",
			"已把未完成的 WAL 重放到数据库并写入检查点，没有丢弃数据行。",
		)
	}
	return s.text(
		"Rolled back the unfinished journal. Uncommitted transactions were discarded, and committed data was kept.",
		"已回滚未完成的日志。未提交的事务被丢弃，已提交的数据保留。",
	)
}

func (s *Session) failJournal(kind, detail string) error {
	s.setFailure(kind, detail)
	s.markFailed(detail)
	s.phaseSet(PhaseFailed)
	s.addActivity(Activity{Kind: "error", Summary: detail, OK: false})
	s.writeReport("failed")
	return errors.New(detail)
}

func (s *Session) revertJournal(undo func() error, kind, detail string) error {
	if undo != nil {
		if err := undo(); err != nil {
			kind = "rollback-failed"
			detail = s.text("Restoring the original database files failed: ", "恢复原始数据库文件失败：") + err.Error()
		} else {
			s.mu.Lock()
			s.appliedAt = ""
			if s.ledger != nil {
				s.ledger.Update(func(l *ledger.Ledger) { l.AppliedAt = "" })
				_ = ledger.Save(s.ledger)
			}
			s.mu.Unlock()
			if kind == "cancelled" {
				detail = s.text("Cancelled; the original database files were restored.", "已取消，并已恢复原始数据库文件。")
			} else {
				detail += s.text(" The original database files were restored.", " 原始数据库文件已恢复。")
			}
		}
	}
	s.setFailure(kind, detail)
	s.markFailed(detail)
	s.phaseSet(PhaseFailed)
	s.addActivity(Activity{Kind: "error", Summary: detail, OK: false})
	s.writeReport("failed")
	return errors.New(detail)
}

// startMigration rewrites a forked migration ledger to the chain bundled with
// the installed app. The schema already contains every expected object; only
// __drizzle_migrations changes, and a failed verification restores the rows.
func (s *Session) startMigration(ctx context.Context, plan migrationPlan) error {
	s.mu.Lock()
	dbPath := s.dbPath
	s.startedAt = model.Now()
	s.mu.Unlock()

	cancelText := s.text("The migration ledger repair was cancelled.", "迁移记录修复已取消。")
	if ctx.Err() != nil {
		return s.failFixed("cancelled", cancelText)
	}
	if err := s.backupForFixedRepair(); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return s.failFixed("cancelled", cancelText)
	}

	s.beginFixedRepair()
	s.addActivity(Activity{Kind: "step", Summary: fmt.Sprintf(s.text(
		"Rewriting the ledger to the %d bundled migrations", "正在把迁移记录重写为内置的 %d 条迁移",
	), len(plan.View.Entries)), OK: true})
	change, err := migrationchain.RewriteLedger(dbPath, plan.View.Entries)
	if err != nil {
		return s.failFixed("not-applied", s.text("Doctor could not rewrite the migration ledger: ", "Doctor 无法重写迁移记录：")+err.Error())
	}
	s.markFixedApplied()

	ok, detail := s.verifyRepair(ctx)
	undo := func() error { return migrationchain.UndoLedger(dbPath, change) }
	if ctx.Err() != nil {
		return s.revertFixed(undo, "cancelled",
			s.text("The repair was cancelled before verification finished.", "修复在验证完成前被取消。"),
			s.text("The original migration ledger was restored.", "原始迁移记录已恢复。"))
	}
	if !ok {
		return s.revertFixed(undo, "not-applied", detail,
			s.text("The original migration ledger was restored.", "原始迁移记录已恢复。"))
	}
	s.succeedRepair(s.text(
		"The migration ledger now matches the installed app, and Cherry Studio started.",
		"迁移记录已与当前安装的应用一致，Cherry Studio 已启动。",
	), s.text("Migration ledger verified", "迁移记录已通过验证"))
	return nil
}

// startInterrupted cancels jobs the previous session left running. Doctor holds
// the database exclusively, so no live process owns those rows.
func (s *Session) startInterrupted(ctx context.Context, view jobs.View) error {
	s.mu.Lock()
	dbPath := s.dbPath
	s.startedAt = model.Now()
	s.mu.Unlock()

	cancelText := s.text("Cancelling the interrupted jobs was cancelled.", "取消中断任务的操作已取消。")
	if ctx.Err() != nil {
		return s.failFixed("cancelled", cancelText)
	}
	if err := s.backupForFixedRepair(); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return s.failFixed("cancelled", cancelText)
	}

	s.beginFixedRepair()
	s.addActivity(Activity{Kind: "step", Summary: fmt.Sprintf(s.text(
		"Cancelling %d interrupted job(s)", "正在取消 %d 个中断的任务",
	), len(view.Running)), OK: true})
	previous, err := jobs.Cancel(dbPath)
	if err != nil {
		return s.failFixed("not-applied", s.text("Doctor could not cancel the interrupted jobs: ", "Doctor 无法取消中断的任务：")+err.Error())
	}
	if len(previous) == 0 {
		s.mu.Lock()
		s.outcome = "succeeded"
		s.summary = s.text("No interrupted job remained, so no change was needed.", "已经没有中断的任务，无需修改。")
		s.finishedAt = model.Now()
		s.mu.Unlock()
		s.phaseSet(PhaseSucceeded)
		s.writeReport("succeeded")
		return nil
	}
	s.markFixedApplied()

	ok, detail := s.verifyRepair(ctx)
	undo := func() error { return jobs.Restore(dbPath, previous) }
	if ctx.Err() != nil {
		return s.revertFixed(undo, "cancelled",
			s.text("The repair was cancelled before verification finished.", "修复在验证完成前被取消。"),
			s.text("The interrupted jobs were restored.", "中断任务已恢复原状。"))
	}
	if !ok {
		return s.revertFixed(undo, "not-applied", detail,
			s.text("The interrupted jobs were restored.", "中断任务已恢复原状。"))
	}
	s.succeedRepair(fmt.Sprintf(s.text(
		"%d interrupted job(s) were cancelled, and Cherry Studio started.",
		"已取消 %d 个中断的任务，Cherry Studio 已启动。",
	), len(previous)), s.text("Interrupted jobs cleared", "中断任务已清理"))
	return nil
}

func (s *Session) backupForFixedRepair() error {
	s.phaseSet(PhaseBackup)
	s.addActivity(Activity{Kind: "step", Summary: s.text("Creating a consistent backup", "正在创建数据备份"), OK: true})
	s.mu.Lock()
	mode := s.cfg.BackupMode
	backupDir := filepath.Join(s.cfg.SessionDir, "backup")
	userData, dbPath := s.userData, s.dbPath
	logsDir, bootConfig := s.logsDir, s.bootConfig
	s.mu.Unlock()
	result, err := backup.Create(backup.Options{
		UserData:       userData,
		DBPath:         dbPath,
		LogsDir:        logsDir,
		BootConfigPath: bootConfig,
		Mode:           mode,
		BackupDir:      backupDir,
	})
	if err != nil {
		return s.failFixed("not-applied", s.text("Backup failed: ", "备份失败：")+err.Error())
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
	return nil
}

func (s *Session) beginFixedRepair() {
	s.phaseSet(PhaseRepair)
	s.mu.Lock()
	if s.ledger != nil && (s.ledger.State == ledger.Preflight || s.ledger.State == ledger.Backup) {
		_ = s.ledger.Transition(ledger.Running, nil)
		_ = ledger.Save(s.ledger)
	}
	s.mu.Unlock()
}

func (s *Session) markFixedApplied() {
	s.mu.Lock()
	s.appliedAt = model.Now()
	if s.ledger != nil {
		s.ledger.Update(func(l *ledger.Ledger) { l.AppliedAt = s.appliedAt })
		_ = ledger.Save(s.ledger)
	}
	s.mu.Unlock()
}

func (s *Session) failFixed(kind, detail string) error {
	s.setFailure(kind, detail)
	s.markFailed(detail)
	s.phaseSet(PhaseFailed)
	s.addActivity(Activity{Kind: "error", Summary: detail, OK: false})
	s.writeReport("failed")
	return errors.New(detail)
}

func (s *Session) revertFixed(undo func() error, kind, detail, restored string) error {
	if err := undo(); err != nil {
		kind = "rollback-failed"
		detail = s.text("Restoring the previous state failed: ", "恢复原状态失败：") + err.Error()
	} else {
		s.mu.Lock()
		s.appliedAt = ""
		if s.ledger != nil {
			s.ledger.Update(func(l *ledger.Ledger) { l.AppliedAt = "" })
			_ = ledger.Save(s.ledger)
		}
		s.mu.Unlock()
		if kind == "cancelled" {
			detail = detail + restored
		} else {
			detail += s.text(" ", " ") + restored
		}
	}
	s.setFailure(kind, detail)
	s.markFailed(detail)
	s.phaseSet(PhaseFailed)
	s.addActivity(Activity{Kind: "error", Summary: detail, OK: false})
	s.writeReport("failed")
	return errors.New(detail)
}

// verifyRepair runs the shared startup-verification step. Every repair path
// reaches it with the same phase and activity text, then decides how to fail.
func (s *Session) verifyRepair(ctx context.Context) (bool, string) {
	s.phaseSet(PhaseVerify)
	s.addActivity(Activity{Kind: "step", Summary: s.text("Verifying that Cherry Studio starts", "正在验证 Cherry Studio 能否正常启动"), OK: true})
	result := s.verify(ctx)
	return result.OK, result.Detail
}

// succeedRepair records a verified repair. An empty summary keeps the one the
// caller already set, which agent runs build incrementally.
func (s *Session) succeedRepair(summary, done string) {
	s.mu.Lock()
	s.outcome = "succeeded"
	if summary != "" {
		s.summary = summary
	}
	s.finishedAt = model.Now()
	if s.ledger != nil {
		_ = s.ledger.Transition(ledger.Succeeded, nil)
		_ = ledger.Save(s.ledger)
	}
	s.mu.Unlock()
	s.phaseSet(PhaseSucceeded)
	s.addActivity(Activity{Kind: "step", Summary: done, OK: true})
	s.writeReport("succeeded")
}

// startPermissions clears the read-only state on the database files. It records
// the original permissions and flags so every failure path restores them
// exactly; the database contents are never touched.
func (s *Session) startPermissions(ctx context.Context) error {
	s.mu.Lock()
	dbPath := s.dbPath
	s.startedAt = model.Now()
	s.mu.Unlock()

	cancelText := s.text("The permission repair was cancelled.", "权限修复已取消。")
	if ctx.Err() != nil {
		s.setFailure("cancelled", cancelText)
		s.markFailed(cancelText)
		s.phaseSet(PhaseFailed)
		s.writeReport("failed")
		return ctx.Err()
	}

	view := fileperm.Inspect(dbPath)
	s.mu.Lock()
	s.permissions = &view
	s.mu.Unlock()
	if view.Blocked {
		return s.failPermissions(s.text(
			"The read-only files belong to another user. Change their ownership or permissions yourself, then diagnose again.",
			"只读文件属于其他用户。请自行调整文件所有者或权限，然后重新诊断。",
		))
	}

	s.phaseSet(PhaseRepair)
	s.mu.Lock()
	if s.ledger != nil && (s.ledger.State == ledger.Preflight || s.ledger.State == ledger.Backup) {
		_ = s.ledger.Transition(ledger.Running, nil)
		_ = ledger.Save(s.ledger)
	}
	s.mu.Unlock()

	var undo func() error
	if len(view.Files) == 0 {
		s.addActivity(Activity{Kind: "step", Summary: s.text("The database files are already writable.", "数据库文件已经可写。"), OK: true})
	} else {
		s.addActivity(Activity{Kind: "step", Summary: fmt.Sprintf(s.text("Clearing the read-only state on %d file(s)…", "正在解除 %d 个文件的只读状态…"), len(view.Files)), OK: true})
		restore, err := fileperm.Repair(view)
		if err != nil {
			return s.failPermissions(s.text("Doctor could not make the database writable: ", "Doctor 无法让数据库变为可写：") + err.Error())
		}
		undo = restore
	}
	s.mu.Lock()
	s.appliedAt = model.Now()
	if s.ledger != nil {
		s.ledger.Update(func(l *ledger.Ledger) { l.AppliedAt = s.appliedAt })
		_ = ledger.Save(s.ledger)
	}
	s.mu.Unlock()
	for _, file := range view.Files {
		s.addActivity(Activity{Kind: "log", Summary: s.text("Writable: ", "已可写：") + file.Path, OK: true})
	}
	s.addActivity(Activity{Kind: "step", Summary: s.text("The read-only state is cleared. The database was not modified.", "只读状态已解除。数据库没有被修改。"), OK: true})

	revert := func(kind, detail string) error {
		if undo != nil {
			if err := undo(); err != nil {
				kind = "rollback-failed"
				detail = s.text("Restoring the original permissions failed: ", "恢复原始权限失败：") + err.Error()
			} else if kind == "cancelled" {
				detail = s.text("Cancelled; the original permissions were restored.", "已取消，并已恢复原始权限。")
			} else {
				detail += s.text(" The original permissions were restored.", " 原始权限已恢复。")
			}
		}
		s.setFailure(kind, detail)
		s.markFailed(detail)
		s.phaseSet(PhaseFailed)
		s.addActivity(Activity{Kind: "error", Summary: detail, OK: false})
		s.writeReport("failed")
		return errors.New(detail)
	}

	if ctx.Err() != nil {
		return revert("cancelled", cancelText)
	}
	locked, probeErr := sqlitex.ProbeWrite(dbPath)
	if probeErr != nil {
		return revert("not-applied", s.text("The database could not be write-tested: ", "无法测试数据库的写入：")+probeErr.Error())
	}
	if locked {
		return revert("not-applied", s.text("The database is locked by another process. Close it, then diagnose again.", "数据库被其他进程锁定。请关闭后重新诊断。"))
	}

	s.mu.Lock()
	s.summary = fmt.Sprintf(s.text("Cleared the read-only state on %d database file(s). The file contents were not changed.", "已解除 %d 个数据库文件的只读状态。文件内容没有被修改。"), len(view.Files))
	s.mu.Unlock()

	ok, detail := s.verifyRepair(ctx)
	if ctx.Err() != nil {
		return revert("cancelled", s.text("The repair was cancelled before verification finished.", "修复在验证完成前被取消。"))
	}
	if !ok {
		return revert("not-applied", detail)
	}
	s.succeedRepair("", s.text("The database is writable and Cherry Studio started.", "数据库已可写，Cherry Studio 已启动。"))
	return nil
}

func (s *Session) failPermissions(detail string) error {
	s.setFailure("permissions", detail)
	s.markFailed(detail)
	s.phaseSet(PhaseFailed)
	s.addActivity(Activity{Kind: "error", Summary: detail, OK: false})
	s.writeReport("failed")
	return errors.New(detail)
}
