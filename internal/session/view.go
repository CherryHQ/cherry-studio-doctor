package session

import (
	"github.com/CherryHQ/cherry-studio-doctor/internal/fileperm"
	"github.com/CherryHQ/cherry-studio-doctor/internal/occupancy"
	"github.com/CherryHQ/cherry-studio-doctor/internal/paths"
	"github.com/CherryHQ/cherry-studio-doctor/internal/providers"
	"github.com/CherryHQ/cherry-studio-doctor/internal/sqliterepair"
)

func (s *Session) Snapshot() Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.snapshotLocked()
}

func (s *Session) snapshotLocked() Snapshot {
	candidates := make([]CandidateView, len(s.views))
	copy(candidates, s.views)
	attempts := make([]providers.Attempt, len(s.attempts))
	copy(attempts, s.attempts)
	activity := make([]Activity, len(s.activity))
	copy(activity, s.activity)
	selected := s.selected
	var recovery *RecoveryView
	if s.recovery != nil {
		recovery = &RecoveryView{
			Kind:         "stranded-restore",
			JournalState: s.recovery.JournalState,
			Aside:        s.recovery.AsidePath,
			Live:         s.recovery.LivePath,
		}
	}
	var busy *occupancy.View
	if s.busy != nil {
		copied := *s.busy
		copied.Holders = append([]occupancy.Process(nil), s.busy.Holders...)
		copied.Residual = append([]occupancy.Process(nil), s.busy.Residual...)
		busy = &copied
	}
	var permissions *fileperm.View
	if s.permissions != nil {
		copied := *s.permissions
		copied.Files = append([]fileperm.File(nil), s.permissions.Files...)
		permissions = &copied
	}
	var journal *sqliterepair.View
	if s.journal != nil {
		copied := *s.journal
		copied.Files = append([]sqliterepair.File(nil), s.journal.Files...)
		journal = &copied
	}
	modelFree := s.recovery != nil || s.busy != nil || s.permissions != nil || s.journal != nil || s.install != nil
	if s.migration != nil && s.migration.View.Repairable {
		modelFree = true
	}
	if s.migration == nil && s.interrupted != nil && len(s.interrupted.Running) > 0 {
		modelFree = true
	}
	var install *InstallView
	if s.install != nil {
		plan := s.install.Plan
		install = &InstallView{
			Feed:           plan.Feed,
			Target:         plan.Target,
			Executable:     plan.Executable,
			CurrentVersion: plan.CurrentVersion,
			Version:        plan.Version,
			Reason:         plan.Reason,
			Error:          plan.Error,
		}
	}
	if s.installResult != nil {
		if install == nil {
			install = &InstallView{}
		}
		install.Target = s.installResult.AppPath
		install.Executable = s.installResult.Executable
		install.CurrentVersion = s.installResult.PreviousVersion
		install.Version = s.installResult.Version
		install.Installed = true
		install.BackupPath = s.installResult.BackupPath
	}
	return Snapshot{
		Phase:           s.phase,
		Locale:          s.cfg.Locale,
		NoticeVersion:   NoticeVersion,
		NoticeAck:       s.noticeAck,
		UserData:        s.userData,
		UserDataSource:  s.dataSource,
		Database:        s.dbPath,
		DatabaseLabel:   paths.DatabaseSummary(s.dbPath),
		LogsDir:         s.logsDir,
		SessionDir:      s.cfg.SessionDir,
		Findings:        s.findings,
		Candidates:      candidates,
		Attempts:        attempts,
		Recommended:     s.recommended,
		Selected:        selected,
		BackupMode:      s.cfg.BackupMode,
		Backup:          s.backup,
		RiskRequired:    true,
		Activity:        activity,
		Outcome:         s.outcome,
		Summary:         s.summary,
		ReportPath:      s.reportPath,
		Rollback:        s.rollbackAt,
		CanRollback:     s.canRollbackLocked(),
		CanCleanup:      s.phase == PhaseSucceeded && s.backup != nil,
		AppliedAt:       s.appliedAt,
		Steps:           s.stepsLocked(),
		ModelRef:        s.selected,
		StartupDetail:   s.startup,
		LaunchReason:    s.cfg.LaunchReason,
		Recovery:        recovery,
		Busy:            busy,
		Permissions:     permissions,
		Journal:         journal,
		Install:         install,
		Upload:          s.diagnosticsViewLocked(),
		ModelFree:       modelFree,
		GeneralFallback: s.generalFallback,
		StartedAt:       s.startedAt,
		Error:           s.lastError,
		FailureKind:     s.failureKind,
		FailureDetail:   s.failureDetail,
		Version:         1,
	}
}

func (s *Session) canRollbackLocked() bool {
	if s.backup == nil || s.appliedAt == "" {
		return false
	}
	return s.phase == PhaseFailed || s.phase == PhaseRepair || s.phase == PhaseVerify || s.phase == PhaseSucceeded
}

func (s *Session) stepsLocked() []StepView {
	if s.phase == PhaseHealthy {
		return []StepView{
			{ID: "diagnose", Status: "done"},
			{ID: "model", Status: "pending"},
			{ID: "confirm", Status: "pending"},
			{ID: "repair", Status: "pending"},
			{ID: "verify", Status: "pending"},
		}
	}
	status := func(step int) string {
		current := map[Phase]int{
			PhaseInit: 0, PhaseWaiting: 0, PhaseDiagnose: 0, PhaseValidating: 1, PhaseReady: 2,
			PhaseBackup: 3, PhaseRepair: 3, PhaseVerify: 4, PhaseSucceeded: 5,
			PhaseFailed: 4, PhaseRolledBack: 5,
		}[s.phase]
		if current > step {
			return "done"
		}
		if current == step {
			return "active"
		}
		return "pending"
	}
	// Backing up belongs to the confirm step: the user confirms scope, then the
	// repair step creates the backup before any write.
	return []StepView{
		{ID: "diagnose", Status: status(0)},
		{ID: "model", Status: status(1)},
		{ID: "confirm", Status: status(2)},
		{ID: "repair", Status: status(3)},
		{ID: "verify", Status: status(4)},
	}
}
