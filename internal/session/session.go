package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/CherryHQ/cherry-studio-doctor/internal/agent"
	"github.com/CherryHQ/cherry-studio-doctor/internal/appinstall"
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
	"github.com/CherryHQ/cherry-studio-doctor/internal/workspace"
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
	Migrations    string
	ReleaseFeed   string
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
const NoticeVersion = "notice-v4"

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
	Install        *InstallView        `json:"install,omitempty"`
	Upload         *DiagnosticsView    `json:"upload,omitempty"`
	// ModelFree is set when a fixed repair branch was selected, so the UI and
	// headless mode do not require a model or API key.
	ModelFree       bool   `json:"modelFree,omitempty"`
	GeneralFallback bool   `json:"generalFallback,omitempty"`
	StartedAt       string `json:"startedAt,omitempty"`
	Error           string `json:"error,omitempty"`
	FailureKind     string `json:"failureKind,omitempty"`
	FailureDetail   string `json:"failureDetail,omitempty"`
	Version         int    `json:"version"`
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

type InstallView struct {
	Feed           string `json:"feed,omitempty"`
	Target         string `json:"target,omitempty"`
	Executable     string `json:"executable,omitempty"`
	CurrentVersion string `json:"currentVersion,omitempty"`
	Version        string `json:"version,omitempty"`
	Reason         string `json:"reason,omitempty"`
	Error          string `json:"error,omitempty"`
	Installed      bool   `json:"installed,omitempty"`
	BackupPath     string `json:"backupPath,omitempty"`
}

type installPlan struct {
	Plan         appinstall.Plan
	RequireNewer bool
	Detail       string
}

type migrationPlan struct {
	Folder string
	View   migrationchain.View
}

type Session struct {
	cfg     Config
	secrets *redact.Secrets
	mu      sync.Mutex

	phase            Phase
	findings         []model.Finding
	candidates       []model.Candidate
	views            []CandidateView
	attempts         []providers.Attempt
	recommended      string
	selected         string
	backup           *model.BackupResult
	ledger           *ledger.Ledger
	activity         []Activity
	outcome          string
	summary          string
	reportPath       string
	rollbackAt       string
	appliedAt        string
	workspaceUndo    string
	generalFallback  bool
	generalRequested bool
	lastError        string
	failureKind      string
	failureDetail    string
	cancel           context.CancelFunc
	registry         *providers.Registry
	defaults         string
	logsDir          string
	bootConfig       string
	dbPath           string
	userData         string
	dataSource       string
	startup          string
	startedAt        string
	finishedAt       string
	recovery         *restore.StrandedPlan
	recoveryApply    *restore.ApplyResult
	busy             *occupancy.View
	permissions      *fileperm.View
	journal          *sqliterepair.View
	journalTried     bool
	migration        *migrationPlan
	migrationAhead   bool
	interrupted      *jobs.View
	noticeAck        bool
	install          *installPlan
	installResult    *appinstall.Installed
	probeAttempted   bool
	probeExecFail    bool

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
		Migrations: s.cfg.Migrations,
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
		Migrations:    s.cfg.Migrations,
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
	s.migrationAhead = false
	s.interrupted = nil
	s.install = nil
	s.installResult = nil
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
	s.workspaceUndo = ""
	s.generalFallback = false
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
	s.migrationAhead = false
	s.interrupted = nil
	s.install = nil
	s.probeAttempted = false
	s.probeExecFail = false
	s.workspaceUndo = ""
	s.generalFallback = false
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
	if s.detectInstall() {
		s.enterInstall(ctx, userData, dbPath)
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
		s.mu.Lock()
		s.candidates = nil
		s.views = nil
		s.attempts = nil
		s.recommended = ""
		s.selected = ""
		s.defaults = defaultModel
		s.mu.Unlock()
		s.phaseSet(PhaseReady)
		s.addActivity(Activity{
			Kind:    "log",
			Summary: s.text("No enabled provider with an API key was found. Enter a provider and model manually, or configure one in Cherry Studio and diagnose again.", "没有找到可用的模型供应商与 API Key。可以手动填写服务商和模型，或先在 Cherry Studio 中配置后重新诊断。"),
			OK:      false,
		})
		return nil
	}
	s.mu.Lock()
	s.candidates = candidates
	s.defaults = defaultModel
	s.attempts = nil
	s.recommended = ""
	s.selected = ""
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
	s.mu.Lock()
	s.probeAttempted = true
	s.mu.Unlock()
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
		s.mu.Lock()
		s.probeExecFail = true
		s.mu.Unlock()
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

type StartRequest struct {
	Model           string           `json:"model"`
	Mode            model.BackupMode `json:"mode"`
	Risk            string           `json:"risk"`
	Confirmed       bool             `json:"confirmed"`
	GeneralFallback bool             `json:"generalFallback"`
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
		if !request.Confirmed && !s.validRisk(request.Risk) {
			return errors.New("the risk confirmation is required")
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
	if s.install != nil {
		return s.startInstall(runCtx, *s.install)
	}
	if recovery != nil {
		return s.startRecovery(runCtx)
	}

	s.mu.Lock()
	s.generalFallback = false
	s.workspaceUndo = ""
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
	chain := append([]model.Candidate{*candidate}, fallbacks...)
	s.phaseSet(PhaseRepair)
	success := false
	var lastErr error
	for index, active := range chain {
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
			OnCommit: func() error {
				s.mu.Lock()
				s.appliedAt = model.Now()
				if s.ledger != nil {
					s.ledger.Update(func(l *ledger.Ledger) { l.AppliedAt = s.appliedAt })
					_ = ledger.Save(s.ledger)
				}
				s.mu.Unlock()
				return nil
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

	s.mu.Lock()
	appliedBeforeFallback := s.appliedAt != ""
	s.mu.Unlock()
	if !success && !appliedBeforeFallback && request.GeneralFallback && runCtx.Err() == nil {
		s.mu.Lock()
		s.generalFallback = true
		s.mu.Unlock()
		s.addActivity(Activity{
			Kind:    "step",
			Summary: s.text("Standard repair did not apply a fix. Running the opt-in general fallback in an isolated workspace copy.", "标准修复未应用改动，正在隔离工作副本中运行已确认启用的通用兜底智能体。"),
			OK:      true,
		})
		for index, active := range chain {
			if runCtx.Err() != nil {
				lastErr = errors.New(cancelText)
				break
			}
			if index > 0 {
				s.addActivity(Activity{Kind: "log", Summary: s.text("Switching fallback model to ", "正在切换兜底模型为 ") + active.ProviderID + "::" + active.ModelID, OK: true})
			}
			ws, err := workspace.New(workspace.Options{
				UserData: s.userData,
				DBPath:   s.dbPath,
				Root:     filepath.Join(s.cfg.SessionDir, "general-workspace"),
				Home:     filepath.Join(s.cfg.SessionDir, "general-home"),
				Tmp:      filepath.Join(s.cfg.SessionDir, "general-tmp"),
				UndoDir:  filepath.Join(s.cfg.SessionDir, "general-undo"),
			})
			if err != nil {
				lastErr = fmt.Errorf("could not prepare the general workspace: %w", err)
				s.addActivity(Activity{Kind: "error", Summary: lastErr.Error(), OK: false})
				break
			}
			s.mu.Lock()
			s.selected = active.ProviderID + "::" + active.ModelID
			s.appliedAt = ""
			if s.ledger != nil {
				s.ledger.Update(func(l *ledger.Ledger) {
					l.Model = &ledger.ModelRef{ProviderID: active.ProviderID, ModelID: active.ModelID}
					l.AppliedAt = ""
				})
				_ = ledger.Save(s.ledger)
			}
			s.mu.Unlock()

			sandbox := filepath.Join(s.cfg.SessionDir, "sandbox")
			_ = os.RemoveAll(sandbox)
			activeWorkspace := ws
			runner := agent.New(agent.Options{
				Candidate:     active,
				UserData:      ws.Root(),
				Database:      ws.DBPath(),
				LogsDir:       s.logsDir,
				SandboxDir:    sandbox,
				WorkDir:       s.cfg.SessionDir,
				BootConfig:    s.bootConfig,
				Findings:      s.findings,
				Secrets:       s.secrets,
				General:       true,
				WorkspaceDir:  ws.Root(),
				WorkspaceDB:   ws.DBPath(),
				WorkspaceHome: ws.Home(),
				WorkspaceTmp:  ws.Tmp(),
				Emit: func(event agent.Event) {
					s.addActivity(Activity{Kind: event.Kind, Name: event.Name, Summary: event.Summary, OK: event.OK, Text: event.Text})
				},
				OnCommit: func() error {
					changes, err := activeWorkspace.Apply()
					if err != nil {
						return err
					}
					s.mu.Lock()
					s.appliedAt = model.Now()
					s.workspaceUndo = activeWorkspace.UndoDir()
					if s.ledger != nil {
						s.ledger.Update(func(l *ledger.Ledger) { l.AppliedAt = s.appliedAt })
						_ = ledger.Save(s.ledger)
					}
					s.mu.Unlock()
					s.addActivity(Activity{
						Kind:    "step",
						Name:    "workspace",
						Summary: s.text("Applied workspace changes: ", "已应用工作区改动：") + strings.Join(changes, ", "),
						OK:      true,
					})
					return nil
				},
			})
			runResult, runErr := runner.Run(runCtx)
			runner.Close()
			_ = os.RemoveAll(sandbox)
			_ = ws.RemoveWork()
			if runErr != nil {
				lastErr = runErr
				s.addActivity(Activity{Kind: "error", Summary: runErr.Error(), OK: false})
				s.mu.Lock()
				applied := s.appliedAt != ""
				s.mu.Unlock()
				if applied || runCtx.Err() != nil {
					break
				}
				_ = os.RemoveAll(ws.UndoDir())
				continue
			}
			s.mu.Lock()
			applied := s.appliedAt != ""
			s.summary = runResult.Summary
			s.mu.Unlock()
			s.addActivity(Activity{Kind: "result", Summary: runResult.Summary, OK: runResult.Fixed})
			if !applied {
				lastErr = errors.New("the general fallback agent did not apply a fix")
				_ = os.RemoveAll(ws.UndoDir())
				continue
			}
			success = true
			break
		}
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
	installed := s.installResult
	workspaceUndo := s.workspaceUndo
	s.mu.Unlock()
	if backupResult == nil {
		return "", errors.New("no backup is available")
	}
	if workspaceUndo != "" {
		if err := workspace.RestoreUndo(workspaceUndo); err != nil {
			return "", fmt.Errorf("restoring the general workspace snapshot failed: %w", err)
		}
		s.mu.Lock()
		s.workspaceUndo = ""
		s.mu.Unlock()
	}
	if installed != nil {
		if err := installed.Undo(); err != nil {
			return "", fmt.Errorf("restoring the previous app failed: %w", err)
		}
		s.mu.Lock()
		s.installResult = nil
		s.mu.Unlock()
	}
	location := ""
	if workspaceUndo != "" {
		location = backupResult.Path
	} else if applied != nil && plan != nil {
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
	installed := s.installResult
	s.mu.Unlock()
	if applied != nil {
		if err := restore.DiscardStranded(applied); err != nil {
			s.log("could not remove the quarantined restore staging: " + err.Error())
		}
	}
	if installed != nil && !keepBackup {
		if err := installed.DiscardBackup(); err != nil {
			s.log("could not remove the previous app backup: " + err.Error())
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
