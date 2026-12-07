package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/CherryHQ/cherry-studio-doctor/internal/agent"
	"github.com/CherryHQ/cherry-studio-doctor/internal/backup"
	"github.com/CherryHQ/cherry-studio-doctor/internal/cleanup"
	"github.com/CherryHQ/cherry-studio-doctor/internal/diagnostics"
	"github.com/CherryHQ/cherry-studio-doctor/internal/fileperm"
	"github.com/CherryHQ/cherry-studio-doctor/internal/jobs"
	"github.com/CherryHQ/cherry-studio-doctor/internal/ledger"
	"github.com/CherryHQ/cherry-studio-doctor/internal/migrationchain"
	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/occupancy"
	"github.com/CherryHQ/cherry-studio-doctor/internal/paths"
	"github.com/CherryHQ/cherry-studio-doctor/internal/preflight"
	"github.com/CherryHQ/cherry-studio-doctor/internal/proc"
	"github.com/CherryHQ/cherry-studio-doctor/internal/providers"
	"github.com/CherryHQ/cherry-studio-doctor/internal/redact"
	"github.com/CherryHQ/cherry-studio-doctor/internal/report"
	"github.com/CherryHQ/cherry-studio-doctor/internal/restore"
	"github.com/CherryHQ/cherry-studio-doctor/internal/sqliterepair"
	"github.com/CherryHQ/cherry-studio-doctor/internal/sqlitex"
	"github.com/CherryHQ/cherry-studio-doctor/internal/userbackup"
	"github.com/CherryHQ/cherry-studio-doctor/internal/verify"
)

type Phase string

const (
	PhaseInit       Phase = "init"
	PhaseWaiting    Phase = "waiting"
	PhaseDiagnose   Phase = "diagnosing"
	PhaseValidating Phase = "validating"
	PhaseReady      Phase = "ready"
	PhaseHealthy    Phase = "healthy"
	PhaseBackup     Phase = "backing-up"
	PhaseRepair     Phase = "repairing"
	PhaseVerify     Phase = "verifying"
	PhaseSucceeded  Phase = "succeeded"
	PhaseFailed     Phase = "failed"
	PhaseRolledBack Phase = "rolled-back"
)

type Config struct {
	Platform      paths.Platform
	Home          string
	Env           map[string]string
	UserData      string
	Executable    string
	Locale        string
	SessionDir    string
	BackupMode    model.BackupMode
	ModelChoice   string
	SkipRelaunch  bool
	KeepBackup    bool
	VerifySeconds int
	Headless      bool
	AutoOpen      bool

	// ParentPID is the Cherry Studio process that launched Doctor. Prepare waits
	// for it to exit before opening the database.
	ParentPID int
	// LaunchReason is the startup failure reported by Cherry Studio, shown on
	// the first screen so the user knows why Doctor opened.
	LaunchReason string

	// BootCheckSeconds is the standalone startup probe window; zero disables it.
	BootCheckSeconds int
	// SkipBootCheck marks a launch from the app's startup-failure screen, where
	// relaunching the app would only replay the same failure.
	SkipBootCheck bool

	// Version is the Doctor build version reported with diagnostics uploads.
	Version string
}

type CandidateView struct {
	Label           string   `json:"label"`
	ProviderID      string   `json:"providerId"`
	ProviderName    string   `json:"providerName"`
	ModelID         string   `json:"modelId"`
	DisplayName     string   `json:"displayName"`
	Capabilities    []string `json:"capabilities"`
	ContextWindow   *int64   `json:"contextWindow,omitempty"`
	PricePerMillion *float64 `json:"pricePerMillion,omitempty"`
	IsUserAdded     bool     `json:"isUserAdded"`
	Discovered      bool     `json:"discovered,omitempty"`
	Status          string   `json:"status"`
	Reason          string   `json:"reason,omitempty"`
	Recommended     bool     `json:"recommended,omitempty"`
}

type StepView struct {
	ID     string `json:"id"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

// RecoveryView tells the UI that this repair is a deterministic recovery of an
// interrupted restore, so it needs no model and uses its own wording.
type RecoveryView struct {
	Kind         string `json:"kind"`
	JournalState string `json:"journalState,omitempty"`
	Aside        string `json:"aside,omitempty"`
	Live         string `json:"live,omitempty"`
}

type Activity struct {
	TS      string `json:"ts"`
	Kind    string `json:"kind"`
	Name    string `json:"name,omitempty"`
	Summary string `json:"summary,omitempty"`
	OK      bool   `json:"ok"`
	Text    string `json:"text,omitempty"`
}

// NoticeVersion identifies the informed-use notice shown on the start screen.
// Bump it whenever the notice text or the disclosed behavior changes.
const NoticeVersion = "notice-v2"

type noticeState struct {
	Version        string `json:"version"`
	AcknowledgedAt string `json:"acknowledgedAt"`
}

func noticePath(home string) string {
	return filepath.Join(home, ".cherrystudio", "doctor", "notice.json")
}

func noticeAcknowledgedAt(home string) bool {
	data, err := os.ReadFile(noticePath(home))
	if err != nil {
		return false
	}
	var parsed noticeState
	if json.Unmarshal(data, &parsed) != nil {
		return false
	}
	return parsed.Version == NoticeVersion
}

type Snapshot struct {
	Phase          Phase               `json:"phase"`
	Locale         string              `json:"locale"`
	NoticeVersion  string              `json:"noticeVersion"`
	NoticeAck      bool                `json:"noticeAcknowledged"`
	UserData       string              `json:"userData"`
	UserDataSource string              `json:"userDataSource"`
	Database       string              `json:"database"`
	DatabaseLabel  string              `json:"databaseLabel"`
	LogsDir        string              `json:"logsDir"`
	SessionDir     string              `json:"sessionDir"`
	Findings       []model.Finding     `json:"findings"`
	Candidates     []CandidateView     `json:"candidates"`
	Attempts       []providers.Attempt `json:"attempts"`
	Recommended    string              `json:"recommended,omitempty"`
	Selected       string              `json:"selected,omitempty"`
	BackupMode     model.BackupMode    `json:"backupMode"`
	Backup         *model.BackupResult `json:"backup,omitempty"`
	RiskRequired   bool                `json:"riskRequired"`
	Activity       []Activity          `json:"activity"`
	Outcome        string              `json:"outcome,omitempty"`
	Summary        string              `json:"summary,omitempty"`
	ReportPath     string              `json:"reportPath,omitempty"`
	Rollback       string              `json:"rollbackLocation,omitempty"`
	CanRollback    bool                `json:"canRollback"`
	CanCleanup     bool                `json:"canCleanup"`
	AppliedAt      string              `json:"appliedAt,omitempty"`
	Steps          []StepView          `json:"steps"`
	ModelRef       string              `json:"modelRef,omitempty"`
	StartupDetail  string              `json:"startupDetail,omitempty"`
	LaunchReason   string              `json:"launchReason,omitempty"`
	Recovery       *RecoveryView       `json:"recovery,omitempty"`
	Busy           *occupancy.View     `json:"busy,omitempty"`
	Permissions    *fileperm.View      `json:"permissions,omitempty"`
	Journal        *sqliterepair.View  `json:"journal,omitempty"`
	Upload         *DiagnosticsView    `json:"upload,omitempty"`
	// ModelFree is set when a fixed repair branch was selected, so the UI and
	// headless mode do not require a model or API key.
	ModelFree     bool   `json:"modelFree,omitempty"`
	StartedAt     string `json:"startedAt,omitempty"`
	Error         string `json:"error,omitempty"`
	FailureKind   string `json:"failureKind,omitempty"`
	FailureDetail string `json:"failureDetail,omitempty"`
	Version       int    `json:"version"`
}

// DiagnosticsView is the explicit, opt-in upload state shown after a repair
// fails. Available never means sent: the UI must collect consent first.
type DiagnosticsView struct {
	Available bool   `json:"available"`
	Status    string `json:"status,omitempty"`
	Error     string `json:"error,omitempty"`
	ReportID  string `json:"reportId,omitempty"`
	ReportURL string `json:"reportUrl,omitempty"`
}

type migrationPlan struct {
	Folder string
	View   migrationchain.View
}

type Session struct {
	cfg     Config
	secrets *redact.Secrets
	mu      sync.Mutex

	phase         Phase
	findings      []model.Finding
	candidates    []model.Candidate
	views         []CandidateView
	attempts      []providers.Attempt
	recommended   string
	selected      string
	backup        *model.BackupResult
	ledger        *ledger.Ledger
	activity      []Activity
	outcome       string
	summary       string
	reportPath    string
	rollbackAt    string
	appliedAt     string
	lastError     string
	failureKind   string
	failureDetail string
	cancel        context.CancelFunc
	registry      *providers.Registry
	defaults      string
	logsDir       string
	bootConfig    string
	dbPath        string
	userData      string
	dataSource    string
	startup       string
	startedAt     string
	finishedAt    string
	recovery      *restore.StrandedPlan
	recoveryApply *restore.ApplyResult
	busy          *occupancy.View
	permissions   *fileperm.View
	journal       *sqliterepair.View
	journalTried  bool
	migration     *migrationPlan
	interrupted   *jobs.View
	noticeAck     bool

	uploadClient    *diagnostics.Client
	uploadMu        sync.Mutex
	uploadStatus    string
	uploadError     string
	uploadReportID  string
	uploadReportURL string

	subscribers map[chan []byte]struct{}
	broadcast   chan struct{}

	runMu     sync.Mutex
	running   bool
	restoreMu sync.Mutex
	done      chan struct{}
}

func New(cfg Config) (*Session, error) {
	if cfg.Locale != "zh" {
		cfg.Locale = "en"
	}
	if cfg.BackupMode == "" {
		cfg.BackupMode = model.BackupDB
	}
	if cfg.VerifySeconds == 0 {
		cfg.VerifySeconds = 20
	}
	if cfg.SessionDir == "" {
		cfg.SessionDir = filepath.Join(cfg.Home, ".cherrystudio", "doctor", model.Stamp())
	}
	if cfg.Env == nil {
		cfg.Env = map[string]string{}
	}
	if err := os.MkdirAll(cfg.SessionDir, 0o700); err != nil {
		return nil, err
	}
	s := &Session{
		cfg:          cfg,
		secrets:      redact.New(),
		phase:        PhaseInit,
		uploadClient: diagnostics.DefaultClient(),
		noticeAck:    noticeAcknowledgedAt(cfg.Home),
		subscribers:  map[chan []byte]struct{}{},
		broadcast:    make(chan struct{}, 1),
	}
	s.registry = providers.LoadRegistry("")
	return s, nil
}

func (s *Session) Config() Config { return s.cfg }

// BackupDiscovery lists ZIP files in the local backup directory configured by
// the app. It is read-only and works before Prepare has resolved user data.
func (s *Session) BackupDiscovery() userbackup.Discovery {
	return userbackup.Discover(s.resolveUserData())
}

// InspectBackup validates one backup ZIP and returns a restore preview without
// writing to the archive or the live installation.
func (s *Session) InspectBackup(path string) (*userbackup.Report, error) {
	return userbackup.Inspect(path, userbackup.Options{
		UserData:   s.resolveUserData(),
		Platform:   s.cfg.Platform,
		Executable: s.cfg.Executable,
	})
}

// RestoreBackup replaces the live data with a validated Cherry Studio backup.
// It is refused while a repair is running or after one has been applied, so a
// later rollback cannot use the wrong archive.
func (s *Session) RestoreBackup(archivePath, confirm string) (*userbackup.RestoreResult, error) {
	if err := userbackup.CheckConfirmation(confirm, s.cfg.Locale); err != nil {
		return nil, err
	}
	if !s.restoreMu.TryLock() {
		return nil, errors.New("another restore or repair is already running")
	}
	defer s.restoreMu.Unlock()

	s.mu.Lock()
	phase := s.phase
	applied := s.appliedAt != ""
	s.mu.Unlock()
	if applied {
		return nil, errors.New("a repair has already changed the data; finish or roll back it before restoring a backup")
	}
	switch phase {
	case PhaseInit, PhaseWaiting, PhaseReady, PhaseHealthy, PhaseFailed:
	default:
		return nil, errors.New("finish the current Doctor operation before restoring a backup")
	}

	userData := s.resolveUserData()
	if userData == "" {
		return nil, errors.New("the Cherry Studio user data directory could not be resolved")
	}
	logsDir := s.logsDir
	if logsDir == "" {
		logsDir = paths.Logs(s.cfg.Platform, s.cfg.Home, s.cfg.Env)
	}
	s.addActivity(Activity{Kind: "step", Summary: s.text("Restoring the selected backup", "正在恢复所选备份")})
	result, err := userbackup.Restore(userbackup.RestoreOptions{
		ArchivePath:   archivePath,
		UserData:      userData,
		DBPath:        filepath.Join(userData, "Data", "cherrystudio.sqlite"),
		BackupDir:     filepath.Join(s.cfg.SessionDir, "backup"),
		Platform:      s.cfg.Platform,
		Executable:    s.cfg.Executable,
		LogsDir:       logsDir,
		VerifySeconds: s.cfg.VerifySeconds,
		SkipVerify:    s.cfg.SkipRelaunch,
	})
	if err != nil {
		var locked *userbackup.LockedError
		if errors.As(err, &locked) {
			message := s.text(
				fmt.Sprintf("Cherry Studio is still using %s. Quit it completely, then restore again.", locked.Path),
				fmt.Sprintf("Cherry Studio 仍在使用 %s，请完全退出后再恢复。", locked.Path),
			)
			s.addActivity(Activity{Kind: "error", Summary: message, OK: false})
			return nil, errors.New(message)
		}
		var probe *userbackup.ProbeError
		if errors.As(err, &probe) {
			message := s.text(
				fmt.Sprintf("Doctor could not check whether Cherry Studio is using the database: %v", probe.Err),
				fmt.Sprintf("无法检查数据库是否正在被占用：%v", probe.Err),
			)
			s.addActivity(Activity{Kind: "error", Summary: message, OK: false})
			return nil, errors.New(message)
		}
		s.addActivity(Activity{Kind: "error", Summary: err.Error(), OK: false})
		return nil, err
	}
	if result.LedgerRepaired {
		s.addActivity(Activity{Kind: "step", Summary: fmt.Sprintf(s.text(
			"The restored backup's migration ledger was rewritten to the %d bundled migrations",
			"已把恢复后备份的迁移记录重写为内置的 %d 条迁移",
		), result.LedgerMigrations), OK: true})
	}
	if result.Verified {
		s.addActivity(Activity{Kind: "step", Summary: s.text("The backup was restored and Cherry Studio was verified", "备份已恢复，Cherry Studio 已通过启动验证"), OK: true})
	} else {
		s.addActivity(Activity{Kind: "step", Summary: s.text("The backup was restored; startup verification was skipped", "备份已恢复；启动验证已跳过"), OK: true})
	}
	s.resetAfterRestore(userData, result)
	return result, nil
}

// resetAfterRestore discards every plan derived from the replaced database;
// keeping one would let the next Start rewrite the new database with stale state.
func (s *Session) resetAfterRestore(userData string, result *userbackup.RestoreResult) {
	s.mu.Lock()
	s.userData = userData
	s.dbPath = filepath.Join(userData, "Data", "cherrystudio.sqlite")
	s.recovery = nil
	s.recoveryApply = nil
	s.busy = nil
	s.permissions = nil
	s.journal = nil
	s.journalTried = false
	s.migration = nil
	s.interrupted = nil
	s.candidates = nil
	s.views = nil
	s.attempts = nil
	s.recommended = ""
	s.selected = ""
	s.backup = nil
	s.ledger = nil
	s.outcome = ""
	s.summary = ""
	s.reportPath = ""
	s.rollbackAt = ""
	s.appliedAt = ""
	s.lastError = ""
	s.failureKind = ""
	s.failureDetail = ""
	s.startedAt = ""
	s.finishedAt = ""
	s.uploadStatus = ""
	s.uploadError = ""
	s.uploadReportID = ""
	s.uploadReportURL = ""
	s.startup = result.Boot
	evidence := result.ArchivePath
	if result.Backup != nil && result.Backup.Path != "" {
		evidence = result.Backup.Path
	}
	s.findings = []model.Finding{{
		Category: "restore-complete",
		Severity: model.SeverityInfo,
		Summary:  s.text("The selected backup replaced the previous data.", "所选备份已替换原有数据。"),
		Evidence: evidence,
	}}
	if result.Verified {
		s.phase = PhaseHealthy
	} else {
		s.phase = PhaseInit
	}
	s.mu.Unlock()
	s.emit()
}

func (s *Session) resolveUserData() string {
	s.mu.Lock()
	userData := s.userData
	s.mu.Unlock()
	if userData != "" {
		return userData
	}
	resolved := paths.Locate(s.cfg.Platform, s.cfg.Home, s.cfg.Env, s.cfg.Executable, s.cfg.UserData)
	if resolved.Selected != nil {
		return resolved.Selected.Path
	}
	return ""
}

// AcknowledgeNotice records that the user started from the informed-use notice,
// so later launches show it collapsed until the notice version changes.
func (s *Session) AcknowledgeNotice() {
	path := noticePath(s.cfg.Home)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	data, err := json.Marshal(noticeState{Version: NoticeVersion, AcknowledgedAt: time.Now().UTC().Format(time.RFC3339)})
	if err != nil {
		return
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return
	}
	s.mu.Lock()
	changed := !s.noticeAck
	s.noticeAck = true
	s.mu.Unlock()
	if changed {
		s.emit()
	}
}

func (s *Session) Secrets() *redact.Secrets { return s.secrets }

func (s *Session) phaseSet(phase Phase) {
	s.mu.Lock()
	s.phase = phase
	s.mu.Unlock()
	s.emit()
}

func (s *Session) addActivity(activity Activity) {
	activity.TS = time.Now().UTC().Format(time.RFC3339)
	activity.Summary = s.secrets.Redact(activity.Summary)
	activity.Text = s.secrets.Redact(activity.Text)
	s.mu.Lock()
	s.activity = append(s.activity, activity)
	if len(s.activity) > 400 {
		s.activity = s.activity[len(s.activity)-400:]
	}
	s.mu.Unlock()
	s.emit()
}

func (s *Session) log(text string) {
	s.addActivity(Activity{Kind: "log", Summary: text, OK: true})
}

// text picks the message matching the session locale; activity is the only
// user-visible surface that is not rendered through the web UI dictionaries.
func (s *Session) text(en, zh string) string {
	if s.cfg.Locale == "zh" {
		return zh
	}
	return en
}

func (s *Session) findingSummary(finding model.Finding) string {
	if s.cfg.Locale == "zh" && finding.SummaryZH != "" {
		return finding.SummaryZH
	}
	return finding.Summary
}

func (s *Session) fail(err error) {
	s.mu.Lock()
	s.lastError = s.secrets.Redact(err.Error())
	s.mu.Unlock()
	s.addActivity(Activity{Kind: "error", Summary: err.Error(), OK: false})
}

// setFailure records how a repair ended so the UI can tell "nothing was
// written" apart from "rolled back" and "rollback failed".
func (s *Session) setFailure(kind, detail string) {
	s.mu.Lock()
	s.failureKind = kind
	s.failureDetail = s.secrets.Redact(detail)
	s.mu.Unlock()
	s.emit()
}

func (s *Session) clearFailure() {
	s.mu.Lock()
	s.failureKind = ""
	s.failureDetail = ""
	s.uploadStatus = ""
	s.uploadError = ""
	s.uploadReportID = ""
	s.uploadReportURL = ""
	s.mu.Unlock()
}

func (s *Session) emit() {
	s.mu.Lock()
	defer s.mu.Unlock()
	encoded, err := json.Marshal(s.snapshotLocked())
	if err != nil {
		return
	}
	// Sending under the lock keeps Unsubscribe from closing a channel mid-send.
	for channel := range s.subscribers {
		select {
		case channel <- encoded:
		default:
		}
	}
}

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
	modelFree := s.recovery != nil || s.busy != nil || s.permissions != nil || s.journal != nil
	if s.migration != nil && s.migration.View.Repairable {
		modelFree = true
	}
	if s.migration == nil && s.interrupted != nil && len(s.interrupted.Running) > 0 {
		modelFree = true
	}
	return Snapshot{
		Phase:          s.phase,
		Locale:         s.cfg.Locale,
		NoticeVersion:  NoticeVersion,
		NoticeAck:      s.noticeAck,
		UserData:       s.userData,
		UserDataSource: s.dataSource,
		Database:       s.dbPath,
		DatabaseLabel:  paths.DatabaseSummary(s.dbPath),
		LogsDir:        s.logsDir,
		SessionDir:     s.cfg.SessionDir,
		Findings:       s.findings,
		Candidates:     candidates,
		Attempts:       attempts,
		Recommended:    s.recommended,
		Selected:       selected,
		BackupMode:     s.cfg.BackupMode,
		Backup:         s.backup,
		RiskRequired:   true,
		Activity:       activity,
		Outcome:        s.outcome,
		Summary:        s.summary,
		ReportPath:     s.reportPath,
		Rollback:       s.rollbackAt,
		CanRollback:    s.canRollbackLocked(),
		CanCleanup:     s.phase == PhaseSucceeded && s.backup != nil,
		AppliedAt:      s.appliedAt,
		Steps:          s.stepsLocked(),
		ModelRef:       s.selected,
		StartupDetail:  s.startup,
		LaunchReason:   s.cfg.LaunchReason,
		Recovery:       recovery,
		Busy:           busy,
		Permissions:    permissions,
		Journal:        journal,
		Upload:         s.diagnosticsViewLocked(),
		ModelFree:      modelFree,
		StartedAt:      s.startedAt,
		Error:          s.lastError,
		FailureKind:    s.failureKind,
		FailureDetail:  s.failureDetail,
		Version:        1,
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

func (s *Session) Subscribe() chan []byte {
	channel := make(chan []byte, 32)
	s.mu.Lock()
	s.subscribers[channel] = struct{}{}
	s.mu.Unlock()
	return channel
}

func (s *Session) Unsubscribe(channel chan []byte) {
	s.mu.Lock()
	delete(s.subscribers, channel)
	s.mu.Unlock()
	close(channel)
}

// awaitParent waits for the Cherry Studio process that launched Doctor to exit
// so the database is not copied while the app still has it open. The repair page
// is already served at this point; the wait is visible instead of a blank window.
func (s *Session) awaitParent(ctx context.Context, view occupancy.View) error {
	if s.cfg.ParentPID <= 0 {
		return nil
	}
	s.phaseSet(PhaseWaiting)
	if parentHolds(view, s.cfg.ParentPID) {
		s.addActivity(Activity{
			Kind:    "step",
			Summary: s.text("Cherry Studio is still running and holds the database. Doctor can end it after you confirm.", "Cherry Studio 仍在运行并占用数据库，确认后 Doctor 可以结束它。"),
			OK:      true,
		})
		return nil
	}
	s.addActivity(Activity{
		Kind:    "step",
		Summary: s.text("Waiting for Cherry Studio to exit before reading data", "正在等待 Cherry Studio 退出，以便安全读取数据"),
		OK:      true,
	})
	deadline := time.Now().Add(10 * time.Minute)
	for time.Now().Before(deadline) {
		if !proc.Alive(s.cfg.ParentPID) {
			s.addActivity(Activity{Kind: "step", Summary: s.text("Cherry Studio has exited", "Cherry Studio 已退出"), OK: true})
			return nil
		}
		select {
		case <-ctx.Done():
			s.phaseSet(PhaseFailed)
			s.markFailed("timeout while waiting for Cherry Studio to exit")
			s.fail(ctx.Err())
			return ctx.Err()
		case <-time.After(400 * time.Millisecond):
		}
	}
	s.addActivity(Activity{
		Kind:    "log",
		Summary: s.text("Cherry Studio is still running; continuing with a read-only check", "Cherry Studio 仍在运行，继续只读检查"),
		OK:      true,
	})
	return nil
}

func parentHolds(view occupancy.View, pid int) bool {
	for _, entry := range view.Holders {
		if entry.PID == pid && entry.Write {
			return true
		}
	}
	return false
}

func (s *Session) inspectOccupancy(dbPath string) occupancy.View {
	return occupancy.Inspect(occupancy.Options{
		DBPath:     dbPath,
		Executable: s.cfg.Executable,
	})
}

// busyEligible only claims the busy flow when Doctor knows the app failed to
// start (launcher flags or a forced check); a manually opened Doctor must not
// offer to end a healthy running app.
func (s *Session) busyEligible(view occupancy.View, force bool) bool {
	if !s.cfg.SkipBootCheck && s.cfg.ParentPID <= 0 && !force {
		return false
	}
	for _, entry := range view.Holders {
		if entry.Write {
			return true
		}
	}
	return view.Partial && len(view.Residual) > 0
}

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
	folder, err := migrationchain.Locate(s.cfg.Platform, s.cfg.Executable)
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

func (s *Session) Prepare(ctx context.Context, force bool) error {
	if !s.restoreMu.TryLock() {
		return errors.New("a backup restore is already running")
	}
	defer s.restoreMu.Unlock()
	s.mu.Lock()
	phase := s.phase
	s.mu.Unlock()
	if phase != PhaseInit && phase != PhaseFailed && !((phase == PhaseHealthy || phase == PhaseReady) && force) {
		return fmt.Errorf("session is in phase %s", phase)
	}

	s.clearFailure()
	s.mu.Lock()
	s.busy = nil
	s.permissions = nil
	s.journal = nil
	s.recovery = nil
	s.migration = nil
	s.interrupted = nil
	s.mu.Unlock()

	resolved := paths.Locate(s.cfg.Platform, s.cfg.Home, s.cfg.Env, s.cfg.Executable, s.cfg.UserData)
	if resolved.Selected == nil {
		err := errors.New("no user data directory found")
		s.phaseSet(PhaseFailed)
		s.fail(err)
		return err
	}
	userData := resolved.Selected.Path
	sources := resolved.Candidates
	if len(sources) == 0 {
		sources = []paths.Candidate{{Path: userData, Source: paths.SourceDefault}}
	}
	s.mu.Lock()
	s.userData = userData
	s.dataSource = string(resolved.Selected.Source)
	s.logsDir = paths.Logs(s.cfg.Platform, s.cfg.Home, s.cfg.Env)
	s.bootConfig = resolved.BootConfigPath
	s.mu.Unlock()

	databaseFiles := paths.DatabaseCandidates(userData)
	if len(databaseFiles) == 0 {
		databaseFiles = []string{paths.Database(userData)}
	}
	dbPath := databaseFiles[0]
	s.mu.Lock()
	s.dbPath = dbPath
	s.mu.Unlock()

	if err := s.awaitParent(ctx, s.inspectOccupancy(dbPath)); err != nil {
		return err
	}

	s.phaseSet(PhaseDiagnose)
	s.mu.Lock()
	s.startup = ""
	s.mu.Unlock()
	s.addActivity(Activity{Kind: "step", Summary: s.text("Locating Cherry Studio data", "正在定位 Cherry Studio 数据"), OK: true})

	s.log(s.text("User data: ", "用户数据目录：") + userData + " (" + string(resolved.Selected.Source) + ")")
	s.log(s.text("Database: ", "数据库：") + dbPath)
	if len(sources) > 1 {
		for _, source := range sources {
			s.log(s.text("Also considered: ", "其他候选目录：") + source.Path + " (" + string(source.Source) + ")")
		}
	}

	if _, err := os.Stat(dbPath); err != nil {
		if plan := restore.InspectStranded(userData, dbPath); plan != nil {
			findings := []model.Finding{
				{
					Category: "restore-stranded",
					Severity: model.SeverityError,
					Summary: s.text(
						"An unfinished backup restore left the previous database beside the live one, so Cherry Studio refuses to start.",
						"未完成的备份恢复把旧数据库留在了旁边，Cherry Studio 因此拒绝启动。",
					),
					Evidence: plan.AsidePath,
				},
				{
					Category: "restore-journal",
					Severity: model.SeverityWarning,
					Summary:  s.text("Restore journal state: ", "恢复记录状态：") + plan.JournalState,
					Evidence: plan.JournalPath,
				},
			}
			findings = append(findings, preflight.Logs(s.logsDir)...)
			findings = append(findings, preflight.DataDirectory(userData)...)
			s.mu.Lock()
			s.recovery = plan
			s.findings = findings
			s.mu.Unlock()
			for _, finding := range findings {
				s.addActivity(Activity{Kind: "finding", Name: finding.Category, Summary: s.findingSummary(finding), OK: finding.Severity != model.SeverityError})
			}
			fingerprint, _ := preflight.Fingerprint(dbPath)
			s.mu.Lock()
			s.ledger = ledger.Create(s.cfg.SessionDir, userData, dbPath, s.cfg.BackupMode, fingerprint)
			_ = ledger.Save(s.ledger)
			s.mu.Unlock()
			s.addActivity(Activity{
				Kind:    "step",
				Summary: s.text("The previous database can be recovered with fixed steps, no model needed.", "可以用固定步骤找回旧数据库，不需要模型。"),
				OK:      true,
			})
			s.phaseSet(PhaseReady)
			return nil
		}
		s.mu.Lock()
		s.findings = []model.Finding{{
			Category:  "database-missing",
			Severity:  model.SeverityError,
			Summary:   "No database found at " + dbPath,
			SummaryZH: "未在以下位置找到数据库：" + dbPath,
			Evidence:  dbPath,
		}}
		s.mu.Unlock()
		s.phaseSet(PhaseFailed)
		s.fail(errors.New("The Cherry Studio database is missing, so there is nothing the agent can safely repair."))
		return errors.New("database missing")
	}

	findings := preflight.Database(dbPath).Findings
	findings = append(findings, preflight.Journal(userData)...)
	findings = append(findings, preflight.Logs(s.logsDir)...)
	findings = append(findings, preflight.DataDirectory(userData)...)
	if len(findings) == 0 {
		findings = append(findings, model.Finding{Category: "no-issues", Severity: model.SeverityInfo, Summary: "No preflight problems were detected.", SummaryZH: "未检测到预检问题。"})
	}
	s.mu.Lock()
	s.findings = findings
	s.mu.Unlock()
	for _, finding := range findings {
		s.addActivity(Activity{Kind: "finding", Name: finding.Category, Summary: s.findingSummary(finding), OK: finding.Severity != model.SeverityError})
	}

	busyView := s.inspectOccupancy(dbPath)
	if s.busyEligible(busyView, force) {
		s.enterBusy(userData, dbPath, busyView)
		return nil
	}

	permView := fileperm.Inspect(dbPath)
	if s.permissionsEligible(permView, force) {
		s.enterPermissions(userData, dbPath, permView)
		return nil
	}

	if !force {
		if healthy, detail := s.startupCheck(); healthy {
			s.mu.Lock()
			s.startup = detail
			s.findings = append(s.findings, model.Finding{
				Category: "startup-ok",
				Severity: model.SeverityInfo,
				Summary:  s.text("Cherry Studio starts normally.", "Cherry Studio 可以正常启动。"),
				Evidence: detail,
			})
			s.mu.Unlock()
			s.addActivity(Activity{Kind: "step", Summary: s.text("Startup check passed", "启动检查通过"), OK: true})
			s.phaseSet(PhaseHealthy)
			return nil
		}
	}

	journalView := sqliterepair.Inspect(dbPath)
	s.mu.Lock()
	journalTried := s.journalTried
	s.mu.Unlock()
	if !journalTried && len(journalView.Files) > 0 {
		s.enterJournal(userData, dbPath, journalView)
		return nil
	}

	s.inspectInterruptedData(dbPath)
	s.mu.Lock()
	migration := s.migration
	interrupted := s.interrupted
	s.mu.Unlock()
	if migration != nil && migration.View.Repairable {
		s.enterMigration(userData, dbPath, *migration)
		return nil
	}
	// A forked ledger Doctor cannot verify keeps the schema first: a job
	// cleanup would still fail verification and roll back.
	if migration == nil && interrupted != nil && len(interrupted.Running) > 0 {
		s.enterInterrupted(userData, dbPath, *interrupted)
		return nil
	}

	fingerprint, _ := preflight.Fingerprint(dbPath)
	s.mu.Lock()
	s.ledger = ledger.Create(s.cfg.SessionDir, userData, dbPath, s.cfg.BackupMode, fingerprint)
	_ = ledger.Save(s.ledger)
	s.mu.Unlock()

	handle, err := sqlitex.OpenSnapshot(dbPath)
	if err != nil {
		s.phaseSet(PhaseFailed)
		s.fail(fmt.Errorf("the database cannot be opened: %w", err))
		return err
	}
	providerRows := sqlitex.ReadProviders(handle.SQL)
	modelRows := sqlitex.ReadModels(handle.SQL)
	defaultModel := sqlitex.ReadDefaultModelID(handle.SQL)
	handle.Close()

	for _, provider := range providerRows {
		for _, entry := range provider.APIKeys {
			s.secrets.Add(entry.Key)
		}
	}
	candidates := providers.BuildCandidates(providerRows, modelRows, s.registry, "global")
	candidates = providers.RankCandidates(candidates, defaultModel)
	candidates = s.discoverModels(ctx, providerRows, candidates)
	candidates = providers.RankCandidates(candidates, defaultModel)
	for _, candidate := range candidates {
		s.secrets.Add(candidate.APIKey)
	}
	if len(candidates) == 0 {
		s.phaseSet(PhaseFailed)
		s.fail(errors.New("No enabled provider with an API key and a chat endpoint was found."))
		return errors.New("no candidates")
	}
	s.mu.Lock()
	s.candidates = candidates
	s.defaults = defaultModel
	s.views = make([]CandidateView, len(candidates))
	for index, candidate := range candidates {
		s.views[index] = CandidateView{
			Label:           candidate.ProviderID + "::" + candidate.ModelID,
			ProviderID:      candidate.ProviderID,
			ProviderName:    candidate.ProviderName,
			ModelID:         candidate.ModelID,
			DisplayName:     candidate.DisplayName,
			Capabilities:    candidate.Capabilities,
			ContextWindow:   candidate.ContextWindow,
			PricePerMillion: candidate.PricePerMillion,
			IsUserAdded:     candidate.IsUserAdded,
			Discovered:      candidate.Discovered,
			Status:          "unvalidated",
		}
	}
	s.mu.Unlock()
	s.log(fmt.Sprintf(s.text("%d model candidates to test.", "找到 %d 个待检测的候选模型。"), len(candidates)))

	s.phaseSet(PhaseValidating)
	chain := providers.ValidateChain(ctx, candidates, providers.CheckOptions{Attempts: 6, Timeout: 20 * time.Second})
	s.mu.Lock()
	s.attempts = chain.Attempts
	for index := range s.views {
		for _, attempt := range chain.Attempts {
			if attempt.Label == s.views[index].Label {
				if attempt.OK {
					s.views[index].Status = "ok"
				} else {
					s.views[index].Status = "failed"
					s.views[index].Reason = attempt.Reason
				}
			}
		}
	}
	s.mu.Unlock()
	for _, attempt := range chain.Attempts {
		state := "ok"
		if !attempt.OK {
			state = "failed"
		}
		s.addActivity(Activity{Kind: "model", Name: attempt.Label, Summary: attempt.Reason, OK: attempt.OK || state == "ok"})
	}
	if chain.Candidate == nil {
		if s.cfg.ModelChoice != "" && s.cfg.ModelChoice != "auto" {
			if candidate := s.findCandidate(s.cfg.ModelChoice); candidate != nil {
				attempt := providers.ValidateCandidate(ctx, *candidate, providers.CheckOptions{Timeout: 30 * time.Second})
				s.recordAttempt(attempt)
				if attempt.OK {
					chain.Candidate = candidate
				}
			}
		}
	}
	if chain.Candidate == nil {
		s.phaseSet(PhaseReady)
		s.addActivity(Activity{Kind: "log", Summary: s.text("No model passed validation. Choose one manually, or stop here.", "没有模型通过检测。你可以手动选择其他模型，或先停止。"), OK: false})
		return nil
	}
	s.mu.Lock()
	s.recommended = chain.Candidate.ProviderID + "::" + chain.Candidate.ModelID
	for index := range s.views {
		if s.views[index].Label == s.recommended {
			s.views[index].Recommended = true
			s.views[index].Status = "ok"
		}
	}
	s.mu.Unlock()
	s.phaseSet(PhaseReady)
	s.addActivity(Activity{Kind: "step", Summary: s.text("Diagnosis complete. Review the findings and model.", "诊断完成，请确认问题与模型。"), OK: true})
	return nil
}

// startupCheck decides whether the app already starts; it never quits a
// running app. A relocation-free launch is probed only when the app is closed.
func (s *Session) startupCheck() (bool, string) {
	if s.cfg.BootCheckSeconds <= 0 || s.cfg.SkipBootCheck {
		return false, ""
	}
	s.addActivity(Activity{Kind: "step", Summary: s.text("Checking whether Cherry Studio starts", "正在检查 Cherry Studio 能否正常启动")})
	if verify.IsAlive("", 0) {
		return true, s.text("Cherry Studio is already running.", "Cherry Studio 正在运行。")
	}
	executable := s.cfg.Executable
	if executable == "" {
		executable = verify.FindExecutable()
	}
	fatalBefore := len(preflight.Logs(s.logsDir))
	launch := verify.LaunchApp(executable)
	if !launch.Started {
		return false, launch.Detail
	}
	deadline := time.Now().Add(time.Duration(s.cfg.BootCheckSeconds) * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(time.Second)
		if !verify.IsAlive(executable, launch.PID) {
			return false, s.text("The app exited during startup.", "应用在启动过程中退出了。")
		}
	}
	if len(preflight.Logs(s.logsDir)) > fatalBefore {
		return false, s.text("New fatal log entries appeared during startup.", "启动过程中出现了新的严重日志。")
	}
	return true, s.text("Cherry Studio started and stayed alive.", "Cherry Studio 已启动并保持运行。")
}

func (s *Session) recordAttempt(attempt providers.Attempt) {
	s.mu.Lock()
	s.attempts = append(s.attempts, attempt)
	for index := range s.views {
		if s.views[index].Label == attempt.Label {
			if attempt.OK {
				s.views[index].Status = "ok"
				s.views[index].Reason = ""
			} else {
				s.views[index].Status = "failed"
				s.views[index].Reason = attempt.Reason
			}
		}
	}
	s.mu.Unlock()
	s.addActivity(Activity{Kind: "model", Name: attempt.Label, Summary: attempt.Reason, OK: attempt.OK})
}

// discoverModels asks every enabled provider for its own model list and appends
// chat-capable extras after the configured candidates, so validation can fall
// back onto a model that was never materialized in the local database.
func (s *Session) discoverModels(ctx context.Context, providerRows []model.Provider, candidates []model.Candidate) []model.Candidate {
	representative := map[string]model.Candidate{}
	var order []string
	existing := map[string]map[string]bool{}
	for _, provider := range providerRows {
		apiKey := providers.EnabledAPIKey(provider)
		baseURL := providers.ProviderBaseURL(provider, s.registry, "global")
		if apiKey == "" || baseURL == "" {
			continue
		}
		if _, ok := representative[provider.ProviderID]; !ok {
			representative[provider.ProviderID] = model.Candidate{
				ProviderID:       provider.ProviderID,
				PresetProviderID: provider.PresetProviderID,
				ProviderName:     provider.Name,
				BaseURL:          baseURL,
				APIKey:           apiKey,
			}
			order = append(order, provider.ProviderID)
		}
	}
	for _, candidate := range candidates {
		if _, ok := representative[candidate.ProviderID]; !ok {
			continue
		}
		if existing[candidate.ProviderID] == nil {
			existing[candidate.ProviderID] = map[string]bool{}
		}
		existing[candidate.ProviderID][candidate.ModelID] = true
	}
	if len(order) == 0 {
		return candidates
	}

	var mu sync.Mutex
	listed := map[string][]string{}
	var wait sync.WaitGroup
	for _, providerID := range order {
		entry := representative[providerID]
		wait.Add(1)
		go func() {
			defer wait.Done()
			ids, err := providers.FetchModelIDs(ctx, providers.EndpointBase(entry), entry.APIKey, nil)
			if err != nil || len(ids) == 0 {
				return
			}
			mu.Lock()
			listed[providerID] = ids
			mu.Unlock()
		}()
	}
	wait.Wait()

	const perProviderCap = 40
	var extra []model.Candidate
	for _, providerID := range order {
		entry := representative[providerID]
		if existing[providerID] == nil {
			existing[providerID] = map[string]bool{}
		}
		added := 0
		for _, modelID := range listed[providerID] {
			if existing[providerID][modelID] {
				continue
			}
			existing[providerID][modelID] = true
			extra = append(extra, model.Candidate{
				ProviderID:       entry.ProviderID,
				PresetProviderID: entry.PresetProviderID,
				ProviderName:     entry.ProviderName,
				ModelID:          modelID,
				DisplayName:      modelID,
				BaseURL:          entry.BaseURL,
				APIKey:           entry.APIKey,
				Discovered:       true,
			})
			added++
			if added >= perProviderCap {
				break
			}
		}
		if added > 0 {
			if s.cfg.Locale == "zh" {
				s.log(fmt.Sprintf("从 %s 加载了 %d 个可选模型。", entry.ProviderName, added))
			} else {
				s.log(fmt.Sprintf("Loaded %d extra models from %s.", added, entry.ProviderName))
			}
		}
	}
	if len(extra) == 0 {
		return candidates
	}
	return append(candidates, extra...)
}

func (s *Session) findCandidate(label string) *model.Candidate {
	for index := range s.candidates {
		candidate := &s.candidates[index]
		if label == "" || label == candidate.ProviderID+"::"+candidate.ModelID || label == candidate.ModelID {
			return candidate
		}
	}
	return nil
}

func (s *Session) candidateView(label string) *CandidateView {
	for index := range s.views {
		if s.views[index].Label == label {
			return &s.views[index]
		}
	}
	return nil
}

type StartRequest struct {
	Model string           `json:"model"`
	Mode  model.BackupMode `json:"mode"`
	Risk  string           `json:"risk"`
}

func (s *Session) validRisk(provided string) bool {
	// The old phrases stay accepted so existing scripts keep working.
	switch strings.TrimSpace(provided) {
	case "修复", "repair", "我已知晓", "I understand":
		return true
	}
	return false
}

func (s *Session) Start(ctx context.Context, request StartRequest) error {
	if !s.restoreMu.TryLock() {
		return errors.New("a backup restore is already running")
	}
	defer s.restoreMu.Unlock()
	s.runMu.Lock()
	if s.running {
		s.runMu.Unlock()
		return errors.New("a repair is already running")
	}
	s.running = true
	s.done = make(chan struct{})
	s.runMu.Unlock()
	finished := false
	finish := func() {
		s.runMu.Lock()
		if !finished {
			s.running = false
			close(s.done)
			finished = true
		}
		s.runMu.Unlock()
	}
	defer finish()

	s.mu.Lock()
	phase := s.phase
	s.mu.Unlock()
	if phase != PhaseReady && phase != PhaseFailed {
		return fmt.Errorf("session is not ready (phase %s)", phase)
	}
	s.clearFailure()
	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	s.mu.Lock()
	s.cancel = cancel
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.cancel = nil
		s.mu.Unlock()
	}()
	if !s.cfg.Headless {
		if !s.validRisk(request.Risk) {
			return errors.New("the risk confirmation text does not match")
		}
	}
	if request.Mode != "" && request.Mode != s.cfg.BackupMode {
		s.cfg.BackupMode = request.Mode
		s.mu.Lock()
		if s.ledger != nil {
			s.ledger.Update(func(l *ledger.Ledger) { l.BackupMode = request.Mode })
		}
		s.mu.Unlock()
	}

	s.mu.Lock()
	recovery := s.recovery
	busy := s.busy
	permissions := s.permissions
	journal := s.journal
	migration := s.migration
	interrupted := s.interrupted
	s.mu.Unlock()
	if busy != nil {
		if busy.Blocked {
			return errors.New(s.text("Close the other programs that use the database, then diagnose again.", "请先关闭其他占用数据库的程序，然后重新诊断。"))
		}
		return s.startBusy(runCtx)
	}
	if permissions != nil {
		if permissions.Blocked {
			return errors.New(s.text("The read-only files belong to another user. Change their ownership or permissions yourself, then diagnose again.", "只读文件属于其他用户。请自行调整文件所有者或权限，然后重新诊断。"))
		}
		return s.startPermissions(runCtx)
	}
	if journal != nil {
		return s.startJournal(runCtx)
	}
	if migration != nil && migration.View.Repairable {
		return s.startMigration(runCtx, *migration)
	}
	if migration == nil && interrupted != nil && len(interrupted.Running) > 0 {
		return s.startInterrupted(runCtx, *interrupted)
	}
	if recovery != nil {
		return s.startRecovery(runCtx)
	}

	s.mu.Lock()
	candidate := s.findCandidate(request.Model)
	if candidate == nil && s.recommended != "" {
		candidate = s.findCandidate(s.recommended)
	}
	if candidate == nil && len(s.candidates) > 0 {
		candidate = &s.candidates[0]
	}
	if candidate == nil {
		s.mu.Unlock()
		return errors.New("no model is available for the repair")
	}
	view := s.candidateView(candidate.ProviderID + "::" + candidate.ModelID)
	validated := view != nil && view.Status == "ok"
	s.mu.Unlock()

	if !validated {
		attempt := providers.ValidateCandidate(runCtx, *candidate, providers.CheckOptions{Timeout: 30 * time.Second})
		s.recordAttempt(attempt)
		if !attempt.OK {
			s.phaseSet(PhaseFailed)
			return fmt.Errorf("the selected model failed validation: %s", attempt.Reason)
		}
	}

	s.mu.Lock()
	s.selected = candidate.ProviderID + "::" + candidate.ModelID
	s.startedAt = model.Now()
	s.mu.Unlock()
	s.addActivity(Activity{Kind: "step", Summary: s.text("Using model ", "正在使用模型 ") + s.selected, OK: true})

	cancelText := s.text("The repair was cancelled.", "修复已取消。")
	if runCtx.Err() != nil {
		s.setFailure("cancelled", cancelText)
		s.markFailed(cancelText)
		s.phaseSet(PhaseFailed)
		s.writeReport("failed")
		return runCtx.Err()
	}

	s.phaseSet(PhaseBackup)
	s.addActivity(Activity{Kind: "step", Summary: s.text("Creating a consistent backup", "正在创建数据备份"), OK: true})
	s.mu.Lock()
	mode := s.cfg.BackupMode
	backupDir := filepath.Join(s.cfg.SessionDir, "backup")
	s.mu.Unlock()
	result, err := backup.Create(backup.Options{
		UserData:       s.userData,
		DBPath:         s.dbPath,
		LogsDir:        s.logsDir,
		BootConfigPath: s.bootConfig,
		Mode:           mode,
		BackupDir:      backupDir,
	})
	if err != nil {
		s.phaseSet(PhaseFailed)
		s.fail(fmt.Errorf("backup failed: %w", err))
		return err
	}
	s.mu.Lock()
	s.backup = result
	s.ledger.Transition(ledger.Backup, func(l *ledger.Ledger) {
		l.BackupPath = result.Path
		l.BackupSHA = result.SHA256
		l.BackupMode = result.Mode
	})
	_ = ledger.Save(s.ledger)
	s.mu.Unlock()
	s.addActivity(Activity{Kind: "backup", Name: result.Path, Summary: result.SHA256, OK: true})

	fallbacks := s.fallbackCandidates(*candidate)
	s.phaseSet(PhaseRepair)
	success := false
	var lastErr error
	for index, active := range append([]model.Candidate{*candidate}, fallbacks...) {
		if runCtx.Err() != nil {
			lastErr = errors.New(cancelText)
			break
		}
		if index > 0 {
			s.addActivity(Activity{Kind: "log", Summary: s.text("Switching to ", "正在切换到模型 ") + active.ProviderID + "::" + active.ModelID, OK: true})
		}
		s.mu.Lock()
		s.selected = active.ProviderID + "::" + active.ModelID
		s.appliedAt = ""
		if s.ledger != nil {
			if s.ledger.State == ledger.Preflight || s.ledger.State == ledger.Backup {
				_ = s.ledger.Transition(ledger.Running, func(l *ledger.Ledger) {
					l.Model = &ledger.ModelRef{ProviderID: active.ProviderID, ModelID: active.ModelID}
					l.AppliedAt = ""
				})
			} else {
				s.ledger.Update(func(l *ledger.Ledger) {
					l.Model = &ledger.ModelRef{ProviderID: active.ProviderID, ModelID: active.ModelID}
				})
			}
			_ = ledger.Save(s.ledger)
		}
		s.mu.Unlock()

		sandbox := filepath.Join(s.cfg.SessionDir, "sandbox")
		_ = os.RemoveAll(sandbox)
		runner := agent.New(agent.Options{
			Candidate:  active,
			UserData:   s.userData,
			Database:   s.dbPath,
			LogsDir:    s.logsDir,
			SandboxDir: sandbox,
			WorkDir:    s.cfg.SessionDir,
			BootConfig: s.bootConfig,
			Findings:   s.findings,
			Secrets:    s.secrets,
			Emit: func(event agent.Event) {
				s.addActivity(Activity{Kind: event.Kind, Name: event.Name, Summary: event.Summary, OK: event.OK, Text: event.Text})
			},
			OnCommit: func() {
				s.mu.Lock()
				s.appliedAt = model.Now()
				if s.ledger != nil {
					s.ledger.Update(func(l *ledger.Ledger) { l.AppliedAt = s.appliedAt })
					_ = ledger.Save(s.ledger)
				}
				s.mu.Unlock()
			},
		})
		runResult, runErr := runner.Run(runCtx)
		runner.Close()
		_ = os.RemoveAll(sandbox)
		if runErr != nil {
			lastErr = runErr
			s.addActivity(Activity{Kind: "error", Summary: runErr.Error(), OK: false})
			s.mu.Lock()
			applied := s.appliedAt != ""
			s.mu.Unlock()
			if applied || runCtx.Err() != nil {
				break
			}
			continue
		}
		s.mu.Lock()
		applied := s.appliedAt != ""
		s.summary = runResult.Summary
		s.mu.Unlock()
		s.addActivity(Activity{Kind: "result", Summary: runResult.Summary, OK: runResult.Fixed})
		if !applied {
			lastErr = errors.New("the agent did not apply a fix")
			continue
		}
		success = true
		break
	}

	if !success {
		s.mu.Lock()
		applied := s.appliedAt != ""
		s.mu.Unlock()
		if applied {
			detail := "The repair did not finish cleanly."
			if runCtx.Err() != nil {
				detail = cancelText
			}
			s.failWithRollback(detail)
			return errors.New("repair failed and was rolled back")
		}
		s.phaseSet(PhaseFailed)
		if runCtx.Err() != nil {
			s.setFailure("cancelled", cancelText)
			s.markFailed(cancelText)
			s.writeReport("failed")
			return runCtx.Err()
		}
		reason := lastErrOr(lastErr, "the repair agent did not produce a verified fix")
		s.setFailure("not-applied", reason.Error())
		s.markFailed(reason.Error())
		s.fail(reason)
		s.writeReport("failed")
		return reason
	}

	ok, verifyDetail := s.verifyRepair(runCtx)
	if runCtx.Err() != nil {
		detail := s.text("The repair was cancelled before verification finished.", "修复在验证完成前被取消。")
		s.failWithRollback(detail)
		return runCtx.Err()
	}
	s.mu.Lock()
	s.summary = strings.TrimSpace(s.summary)
	s.mu.Unlock()
	if !ok {
		s.failWithRollback(verifyDetail)
		return errors.New(verifyDetail)
	}
	s.succeedRepair("", s.text("Repair verified", "修复已通过验证"))
	return nil
}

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

// Cancel stops an in-flight repair. If a change was already applied, the
// failure path rolls the backup back before reporting the outcome.
func (s *Session) Cancel() error {
	s.runMu.Lock()
	running := s.running
	s.runMu.Unlock()
	if !running {
		return errors.New("no repair is running")
	}
	s.mu.Lock()
	cancel := s.cancel
	s.mu.Unlock()
	if cancel == nil {
		return errors.New("the repair cannot be cancelled yet")
	}
	s.addActivity(Activity{Kind: "log", Summary: s.text("Cancelling the repair…", "正在取消修复…"), OK: true})
	cancel()
	return nil
}

func (s *Session) failWithRollback(detail string) {
	s.mu.Lock()
	applied := s.appliedAt != ""
	s.mu.Unlock()
	s.addActivity(Activity{Kind: "error", Summary: detail, OK: false})
	if !applied {
		s.setFailure("not-applied", detail)
		s.markFailed(detail)
		s.phaseSet(PhaseFailed)
		s.writeReport("failed")
		return
	}
	s.addActivity(Activity{Kind: "step", Summary: s.text("Restoring the pre-repair backup", "正在恢复到修复前的状态"), OK: true})
	location, err := s.rollbackLocked()
	if err != nil {
		s.setFailure("rollback-failed", err.Error())
		s.markFailed(err.Error())
		s.phaseSet(PhaseFailed)
		s.fail(fmt.Errorf("rollback failed: %w", err))
		s.writeReport("failed")
		return
	}
	s.mu.Lock()
	s.rollbackAt = location
	s.outcome = "failed and rolled back"
	s.mu.Unlock()
	s.setFailure("rolled-back", detail)
	s.phaseSet(PhaseRolledBack)
	s.addActivity(Activity{Kind: "step", Summary: s.text("Rolled back to the pre-repair data", "已恢复到修复前的数据"), OK: true})
	s.writeReport("failed-rolled-back")
}

func (s *Session) markFailed(reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ledger == nil || s.ledger.State == ledger.Failed {
		return
	}
	if s.ledger.Transition(ledger.Failed, func(l *ledger.Ledger) { l.Error = reason }) == nil {
		_ = ledger.Save(s.ledger)
	}
}

func (s *Session) rollbackLocked() (string, error) {
	s.mu.Lock()
	backupResult := s.backup
	dbPath := s.dbPath
	userData := s.userData
	bootConfig := s.bootConfig
	plan := s.recovery
	applied := s.recoveryApply
	s.mu.Unlock()
	if backupResult == nil {
		return "", errors.New("no backup is available")
	}
	location := ""
	if applied != nil && plan != nil {
		if err := restore.UndoStranded(*plan, applied); err != nil {
			return "", err
		}
		s.mu.Lock()
		s.recoveryApply = nil
		s.mu.Unlock()
		location = backupResult.Path
	} else {
		result, err := restore.Restore(restore.Options{
			ArchivePath:    backupResult.Path,
			UserData:       userData,
			DBPath:         dbPath,
			BootConfigPath: bootConfig,
			WorkDir:        s.cfg.SessionDir,
		})
		if err != nil {
			return "", err
		}
		location = result.Location
	}
	s.mu.Lock()
	if s.ledger != nil {
		if s.ledger.State == ledger.Running {
			_ = s.ledger.Transition(ledger.Failed, func(l *ledger.Ledger) { l.Error = "the repair failed after applying a change" })
		}
		if s.ledger.State == ledger.Failed {
			_ = s.ledger.Transition(ledger.RolledBack, func(l *ledger.Ledger) { l.Error = "rolled back after a failed repair" })
		} else if s.ledger.State == ledger.Succeeded {
			_ = s.ledger.Transition(ledger.RolledBack, func(l *ledger.Ledger) { l.Error = "manually rolled back after a successful repair" })
		}
		_ = ledger.Save(s.ledger)
	}
	s.mu.Unlock()
	return location, nil
}

func (s *Session) Rollback() error {
	s.mu.Lock()
	if !s.canRollbackLocked() {
		s.mu.Unlock()
		return errors.New("there is no applied repair to roll back")
	}
	s.mu.Unlock()
	location, err := s.rollbackLocked()
	if err != nil {
		s.fail(err)
		return err
	}
	s.mu.Lock()
	s.rollbackAt = location
	s.outcome = "rolled back"
	s.mu.Unlock()
	s.setFailure("rolled-back", "")
	s.phaseSet(PhaseRolledBack)
	s.addActivity(Activity{Kind: "step", Summary: s.text("Rolled back to the pre-repair data", "已恢复到修复前的数据"), OK: true})
	s.writeReport("rolled-back")
	return nil
}

func (s *Session) Cleanup(keepBackup bool) error {
	s.mu.Lock()
	if s.phase != PhaseSucceeded || s.backup == nil {
		s.mu.Unlock()
		return errors.New("cleanup is available only after a succeeded repair")
	}
	backupPath := s.backup.Path
	applied := s.recoveryApply
	s.mu.Unlock()
	if applied != nil {
		if err := restore.DiscardStranded(applied); err != nil {
			s.log("could not remove the quarantined restore staging: " + err.Error())
		}
	}
	removed := cleanup.Session(cleanup.Options{SessionDir: s.cfg.SessionDir, KeepBackup: keepBackup, BackupPath: backupPath})
	if len(removed) == 0 {
		s.addActivity(Activity{Kind: "log", Summary: s.text("Nothing to remove", "没有需要清理的文件"), OK: true})
	} else {
		s.addActivity(Activity{Kind: "log", Summary: s.text("Removed: ", "已清理：") + strings.Join(removed, ", "), OK: true})
	}
	return nil
}

func (s *Session) verify(ctx context.Context) verify.Result {
	if s.cfg.SkipRelaunch || s.cfg.VerifySeconds <= 0 {
		return verify.Result{OK: true, Detail: "Boot verification skipped."}
	}
	baseline := map[string]bool{}
	for _, finding := range preflight.Logs(s.logsDir) {
		baseline[finding.Evidence] = true
	}
	return verify.Boot(s.cfg.Executable, s.cfg.VerifySeconds, func() bool {
		for _, finding := range preflight.Logs(s.logsDir) {
			if !baseline[finding.Evidence] {
				return true
			}
		}
		return false
	})
}

func (s *Session) fallbackCandidates(primary model.Candidate) []model.Candidate {
	s.mu.Lock()
	defer s.mu.Unlock()
	primaryLabel := primary.ProviderID + "::" + primary.ModelID
	var out []model.Candidate
	for _, candidate := range s.candidates {
		if candidate.ProviderID+"::"+candidate.ModelID == primaryLabel {
			continue
		}
		view := s.candidateView(candidate.ProviderID + "::" + candidate.ModelID)
		if view != nil && view.Status == "ok" {
			out = append(out, candidate)
		}
		if len(out) >= 2 {
			break
		}
	}
	return out
}

func (s *Session) writeReport(outcome string) {
	s.mu.Lock()
	candidate := s.findCandidate(s.selected)
	path, err := report.Write(s.cfg.SessionDir, report.Input{
		UserData:         s.userData,
		DBPath:           s.dbPath,
		Findings:         s.findings,
		Candidate:        candidate,
		Attempts:         s.attempts,
		Backup:           s.backup,
		Actions:          activityTexts(s.activity),
		Outcome:          outcome,
		RollbackLocation: s.rollbackAt,
		Locale:           s.cfg.Locale,
	}, s.secrets)
	if err == nil {
		s.reportPath = path
	}
	s.mu.Unlock()
	if err == nil {
		s.addActivity(Activity{Kind: "log", Summary: s.text("Repair report saved", "修复报告已生成"), OK: true})
	}
}

func activityTexts(activity []Activity) []string {
	out := make([]string, 0, len(activity))
	for _, entry := range activity {
		text := entry.Kind
		if entry.Name != "" {
			text += " " + entry.Name
		}
		if entry.Summary != "" {
			text += ": " + entry.Summary
		}
		out = append(out, text)
	}
	return out
}

func lastErrOr(err error, fallback string) error {
	if err != nil {
		return err
	}
	return errors.New(fallback)
}

func (s *Session) Done() <-chan struct{} {
	s.runMu.Lock()
	defer s.runMu.Unlock()
	if s.done == nil {
		closed := make(chan struct{})
		close(closed)
		return closed
	}
	return s.done
}

func (s *Session) SetBackupMode(mode model.BackupMode) error {
	if _, ok := model.ParseBackupMode(string(mode)); !ok {
		return errors.New("invalid backup mode")
	}
	s.mu.Lock()
	if s.phase != PhaseReady && s.phase != PhaseInit {
		s.mu.Unlock()
		return errors.New("backup mode can only change before the repair starts")
	}
	s.cfg.BackupMode = mode
	if s.ledger != nil {
		s.ledger.Update(func(l *ledger.Ledger) { l.BackupMode = mode })
		_ = ledger.Save(s.ledger)
	}
	s.mu.Unlock()
	s.emit()
	return nil
}

func (s *Session) ValidateModel(ctx context.Context, label string) error {
	candidate := s.findCandidate(label)
	if candidate == nil {
		return errors.New("unknown model")
	}
	attempt := providers.ValidateCandidate(ctx, *candidate, providers.CheckOptions{Timeout: 30 * time.Second})
	s.recordAttempt(attempt)
	if !attempt.OK {
		return errors.New(attempt.Reason)
	}
	return nil
}

func (s *Session) SetSelected(label string) error {
	if s.findCandidate(label) == nil {
		return errors.New("unknown model")
	}
	s.mu.Lock()
	s.selected = label
	s.mu.Unlock()
	s.emit()
	return nil
}
