package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"

	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/paths"
	"github.com/CherryHQ/cherry-studio-doctor/internal/server"
	"github.com/CherryHQ/cherry-studio-doctor/internal/session"
	"github.com/CherryHQ/cherry-studio-doctor/internal/userbackup"
)

var version = "0.1.0"

type options struct {
	mode            string
	userData        string
	executable      string
	migrations      string
	releaseFeed     string
	locale          string
	workDir         string
	backupMode      string
	model           string
	verifySeconds   int
	bootSeconds     int
	parentPID       int
	reason          string
	backupFile      string
	listBackups     bool
	skipBootCheck   bool
	skipRelaunch    bool
	generalFallback bool
	keepBackup      bool
	open            bool
	noOpen          bool
	headless        bool
	acceptRisk      string
	json            bool
	help            bool
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	opts, err := parse(args)
	if err != nil {
		if err == flag.ErrHelp || opts.help {
			usage()
			return nil
		}
		return err
	}
	if opts.help {
		usage()
		return nil
	}

	home, _ := os.UserHomeDir()
	platform, err := paths.HostPlatform()
	if err != nil {
		return err
	}
	locale := opts.locale
	if locale == "" {
		locale = defaultLocale()
	}
	mode, ok := model.ParseBackupMode(opts.backupMode)
	if !ok {
		mode = model.BackupDB
	}
	if opts.mode == "inspect" || opts.listBackups {
		return runInspect(opts, home, platform)
	}
	if opts.workDir == "" {
		opts.workDir = filepath.Join(home, ".cherrystudio", "doctor", model.Stamp())
	}
	if err := os.MkdirAll(opts.workDir, 0o700); err != nil {
		return err
	}
	if opts.mode == "restore" {
		return runRestore(opts, home, platform)
	}

	if opts.parentPID > 0 {
		fmt.Printf("Waiting for process %d before reading data.\n", opts.parentPID)
	}

	current, err := session.New(session.Config{
		Platform:      platform,
		Home:          home,
		Env:           envMap(),
		UserData:      opts.userData,
		Executable:    opts.executable,
		Migrations:    opts.migrations,
		ReleaseFeed:   opts.releaseFeed,
		Locale:        locale,
		SessionDir:    opts.workDir,
		BackupMode:    mode,
		ModelChoice:   opts.model,
		SkipRelaunch:  opts.skipRelaunch || opts.verifySeconds <= 0,
		KeepBackup:    opts.keepBackup,
		VerifySeconds: opts.verifySeconds,
		Headless:      opts.headless,
		ParentPID:     opts.parentPID,
		LaunchReason:  opts.reason,
		Version:       version,

		BootCheckSeconds: opts.bootSeconds,
		SkipBootCheck:    opts.skipBootCheck,
	})
	if err != nil {
		return err
	}

	if opts.mode == "run" || opts.headless {
		return runHeadless(current, opts)
	}
	return serve(current, opts)
}

func parse(args []string) (options, error) {
	defaults := options{
		mode:          "serve",
		backupMode:    string(model.BackupDB),
		verifySeconds: 20,
		bootSeconds:   12,
	}
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		defaults.mode = args[0]
		args = args[1:]
	}
	set := flag.NewFlagSet("doctor", flag.ContinueOnError)
	set.SetOutput(os.Stderr)
	var opts options
	set.StringVar(&opts.mode, "mode", defaults.mode, "serve or run")
	set.StringVar(&opts.userData, "user-data", "", "override the Cherry Studio user data directory")
	set.StringVar(&opts.executable, "executable", "", "Cherry Studio executable used for boot verification")
	set.StringVar(&opts.migrations, "migrations", "", "sqlite-drizzle folder copied out of the app's resources")
	set.StringVar(&opts.releaseFeed, "release-feed", "", "release feed used for automatic app installation (HTTPS; loopback HTTP for tests)")
	set.StringVar(&opts.locale, "locale", "", "zh or en")
	set.StringVar(&opts.workDir, "work-dir", "", "session directory (created under ~/.cherrystudio/doctor by default)")
	set.StringVar(&opts.backupMode, "backup", string(model.BackupDB), "full, db, or minimal")
	set.StringVar(&opts.model, "model", "auto", "model label provider::model, or auto")
	set.IntVar(&opts.verifySeconds, "verify-seconds", 20, "seconds to observe the relaunched app; 0 skips verification")
	set.IntVar(&opts.bootSeconds, "boot-check-seconds", 12, "startup probe window for a closed app; 0 disables the check")
	set.IntVar(&opts.parentPID, "parent-pid", 0, "wait for this process to exit before touching the database")
	set.StringVar(&opts.reason, "reason", "", "startup failure reported by Cherry Studio, shown on the first screen")
	set.StringVar(&opts.backupFile, "backup-file", "", "inspect this Cherry Studio backup ZIP without restoring it")
	set.BoolVar(&opts.listBackups, "list-backups", false, "list backups in the configured local backup directory")
	set.BoolVar(&opts.skipBootCheck, "skip-boot-check", false, "skip the startup probe (launched from a startup failure)")
	set.BoolVar(&opts.skipRelaunch, "skip-relaunch", false, "do not relaunch Cherry Studio during verification")
	set.BoolVar(&opts.generalFallback, "general-fallback", false, "opt in to the general fallback agent with shell access on an isolated workspace copy")
	set.BoolVar(&opts.keepBackup, "keep-backup", false, "keep the backup archive after cleanup")
	set.BoolVar(&opts.open, "open", true, "open the repair UI in a browser (default)")
	set.BoolVar(&opts.noOpen, "no-open", false, "do not open a browser")
	set.BoolVar(&opts.headless, "headless", false, "run without the HTTP UI (requires --accept-risk)")
	set.StringVar(&opts.acceptRisk, "accept-risk", "", `exact confirmation phrase: "修复" or "repair"`)
	set.BoolVar(&opts.json, "json", false, "print the final state as JSON")
	set.BoolVar(&opts.help, "help", false, "show help")
	if err := set.Parse(args); err != nil {
		return opts, err
	}
	return opts, nil
}

func runRestore(opts options, home string, platform paths.Platform) error {
	if opts.backupFile == "" {
		return errors.New("--backup-file is required in restore mode")
	}
	if err := userbackup.CheckConfirmation(opts.acceptRisk, opts.locale); err != nil {
		return err
	}
	resolved := paths.Locate(platform, home, envMap(), opts.executable, opts.userData)
	if resolved.Selected == nil {
		return errors.New("the Cherry Studio user data directory could not be resolved")
	}
	userData := resolved.Selected.Path
	result, err := userbackup.Restore(userbackup.RestoreOptions{
		ArchivePath:   opts.backupFile,
		UserData:      userData,
		DBPath:        filepath.Join(userData, "Data", "cherrystudio.sqlite"),
		BackupDir:     filepath.Join(opts.workDir, "backup"),
		Platform:      platform,
		Executable:    opts.executable,
		Migrations:    opts.migrations,
		LogsDir:       paths.Logs(platform, home, envMap()),
		VerifySeconds: opts.verifySeconds,
		SkipVerify:    opts.skipRelaunch || opts.verifySeconds <= 0,
	})
	if err != nil {
		return err
	}
	if opts.json {
		data, _ := json.MarshalIndent(result, "", "  ")
		fmt.Println(string(data))
		return nil
	}
	fmt.Printf("Restored %s\n", result.ArchivePath)
	for _, name := range result.Restored {
		fmt.Printf("  replaced %s\n", name)
	}
	fmt.Printf("Recovery archive: %s\n", result.Backup.Path)
	if result.LedgerRepaired {
		fmt.Printf("Migration ledger rewritten: %d bundled migration(s)\n", result.LedgerMigrations)
	}
	fmt.Println(result.Boot)
	return nil
}

func runInspect(opts options, home string, platform paths.Platform) error {
	resolved := paths.Locate(platform, home, envMap(), opts.executable, opts.userData)
	userData := ""
	if resolved.Selected != nil {
		userData = resolved.Selected.Path
	}
	if opts.listBackups || opts.backupFile == "" {
		printDiscovery(userbackup.Discover(userData), opts.json)
		if opts.backupFile == "" {
			return nil
		}
	}
	report, err := userbackup.Inspect(opts.backupFile, userbackup.Options{
		UserData:   userData,
		Platform:   platform,
		Executable: opts.executable,
		Migrations: opts.migrations,
	})
	if err != nil {
		return err
	}
	if opts.json {
		data, _ := json.MarshalIndent(report, "", "  ")
		fmt.Println(string(data))
		return nil
	}
	printBackupReport(report)
	return nil
}

func printDiscovery(discovery userbackup.Discovery, asJSON bool) {
	if asJSON {
		data, _ := json.MarshalIndent(discovery, "", "  ")
		fmt.Println(string(data))
		return
	}
	if discovery.Directory != "" {
		fmt.Printf("Local backup directory: %s\n", discovery.Directory)
	}
	for _, file := range discovery.Files {
		fmt.Printf("  %s  %s  %s\n", file.Modified, formatBytes(file.Size), file.Path)
	}
	if discovery.Error != "" {
		fmt.Printf("  %s\n", discovery.Error)
	}
	if len(discovery.Files) == 0 && discovery.Error == "" {
		fmt.Println("  No backup ZIP files found.")
	}
	fmt.Println("Use --backup-file <path> to validate and preview one backup.")
}

func printBackupReport(report *userbackup.Report) {
	fmt.Printf("Backup: %s\n", report.Path)
	fmt.Printf("Archive: %s, modified %s\n", formatBytes(report.FileSize), report.Modified)
	if report.Metadata != nil {
		metadata := report.Metadata
		fmt.Printf("Format: v%d %s, Cherry Studio %s (%s/%s)\n", metadata.Version, report.Format, metadata.AppVersion, metadata.Platform, metadata.Arch)
		if metadata.Timestamp > 0 {
			fmt.Printf("Created: %s\n", time.UnixMilli(metadata.Timestamp).UTC().Format(time.RFC3339))
		}
	}
	fmt.Printf("Entries: %d, uncompressed %s\n", report.Entries, formatBytes(report.Uncompressed))
	for _, resource := range report.Resources {
		if resource.Present {
			fmt.Printf("  %-14s %d entries, %s\n", resource.Name, resource.Entries, formatBytes(resource.Bytes))
		} else {
			fmt.Printf("  %-14s missing\n", resource.Name)
		}
	}
	if report.Database != nil {
		fmt.Printf("Database: %s, quick_check %s, migrations %d\n", formatBytes(report.Database.Size), report.Database.QuickCheck, report.Database.Migrations)
		if report.Database.Chain.Checked {
			repair := ""
			if report.Database.Chain.Repairable {
				repair = ", repairable during restore"
			}
			fmt.Printf("  chain: %s (%d/%d applied%s)\n", report.Database.Chain.Status, report.Database.Chain.Applied, report.Database.Chain.Bundled, repair)
		} else {
			fmt.Printf("  chain: not compared (%s)\n", report.Database.Chain.Detail)
		}
		if report.Database.Topics != nil {
			fmt.Printf("  topics: %d, messages: %d\n", *report.Database.Topics, valueOrZero(report.Database.Messages))
		}
	}
	if report.Current != nil && report.Current.Exists {
		fmt.Printf("Current database: %s, modified %s\n", formatBytes(report.Current.Size), report.Current.Modified)
	}
	for _, finding := range report.Blockers {
		fmt.Printf("  [blocked] %s: %s\n", finding.Category, finding.Summary)
	}
	for _, finding := range report.Warnings {
		fmt.Printf("  [%s] %s: %s\n", finding.Severity, finding.Category, finding.Summary)
	}
	if report.Restorable {
		fmt.Println("Preview: ready to restore.")
	} else {
		fmt.Println("Preview: this backup cannot be restored as-is.")
	}
}

func valueOrZero(value *int64) int64 {
	if value == nil {
		return 0
	}
	return *value
}

func formatBytes(value int64) string {
	const unit = 1024
	if value < unit {
		return fmt.Sprintf("%d B", value)
	}
	div, exp := int64(unit), 0
	for n := value / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(value)/float64(div), "KMGTPE"[exp])
}

func serve(current *session.Session, opts options) error {
	quit := make(chan struct{})
	var once bool
	handler, err := server.New(current, func() {
		if !once {
			once = true
			close(quit)
		}
	})
	if err != nil {
		return err
	}
	url, err := handler.Start()
	if err != nil {
		return err
	}
	defer handler.Stop()

	fmt.Printf("Cherry Studio Doctor %s\n", version)
	fmt.Printf("UI: %s\n", url)
	fmt.Printf("Session: %s\n", opts.workDir)
	if opts.open && !opts.noOpen {
		openBrowser(url)
	}

	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, syscall.SIGINT, syscall.SIGTERM)
	select {
	case <-quit:
	case <-interrupt:
	}
	fmt.Println("Doctor service stopped.")
	return nil
}

func runHeadless(current *session.Session, opts options) error {
	switch opts.acceptRisk {
	case "修复", "repair", "我已知晓", "I understand":
	default:
		return fmt.Errorf("headless mode requires --accept-risk with the exact phrase from the UI")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
	defer cancel()
	if err := current.Prepare(ctx, false); err != nil {
		return err
	}
	snapshot := current.Snapshot()
	printSnapshot(snapshot, opts.json)
	if snapshot.Phase == session.PhaseHealthy {
		return nil
	}
	if len(snapshot.Candidates) == 0 && !snapshot.ModelFree {
		return fmt.Errorf("no model candidates")
	}
	modelLabel := opts.model
	if modelLabel == "" || modelLabel == "auto" {
		modelLabel = snapshot.Recommended
	}
	err := current.Start(ctx, session.StartRequest{
		Model:           modelLabel,
		Mode:            mustMode(opts.backupMode),
		Risk:            opts.acceptRisk,
		GeneralFallback: opts.generalFallback,
	})
	snapshot = current.Snapshot()
	printSnapshot(snapshot, opts.json)
	if snapshot.Phase != session.PhaseSucceeded {
		return err
	}
	return nil
}

func mustMode(value string) model.BackupMode {
	mode, ok := model.ParseBackupMode(value)
	if !ok {
		return model.BackupDB
	}
	return mode
}

func printSnapshot(snapshot session.Snapshot, asJSON bool) {
	if asJSON {
		data, _ := json.MarshalIndent(snapshot, "", "  ")
		fmt.Println(string(data))
		return
	}
	fmt.Printf("Phase: %s\n", snapshot.Phase)
	if snapshot.UserData != "" {
		fmt.Printf("User data: %s\n", snapshot.UserData)
	}
	if snapshot.Database != "" {
		fmt.Printf("Database: %s\n", snapshot.Database)
	}
	for _, finding := range snapshot.Findings {
		fmt.Printf("  [%s] %s: %s\n", finding.Severity, finding.Category, finding.Summary)
	}
	for _, candidate := range snapshot.Candidates {
		marker := " "
		if candidate.Recommended {
			marker = "*"
		}
		fmt.Printf(" %s %s (%s)\n", marker, candidate.Label, candidate.Status)
	}
	if snapshot.Summary != "" {
		fmt.Printf("Summary: %s\n", snapshot.Summary)
	}
	if snapshot.ReportPath != "" {
		fmt.Printf("Report: %s\n", snapshot.ReportPath)
	}
	if snapshot.Error != "" {
		fmt.Printf("Error: %s\n", snapshot.Error)
	}
}

func openBrowser(url string) {
	if openAppWindow(url) {
		return
	}
	var command *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		command = exec.Command("open", url)
	case "windows":
		command = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		command = exec.Command("xdg-open", url)
	}
	_ = command.Start()
}

// openAppWindow opens a Chromium app window: a plain tab cannot close itself
// on request, while an app window can close when the service stops. The
// dedicated profile keeps the launch reliable while Chrome is already running.
func openAppWindow(url string) bool {
	home, err := os.UserHomeDir()
	if err != nil {
		return false
	}
	if runtime.GOOS == "darwin" {
		for _, app := range []string{"Google Chrome", "Microsoft Edge", "Chromium"} {
			profile, ok := browserProfile(home, app)
			if !ok {
				continue
			}
			args := append([]string{"-na", app, "--args"}, appArgs(url, profile)...)
			if exec.Command("open", args...).Run() == nil {
				return true
			}
		}
		return false
	}
	browsers := []string{"google-chrome", "chromium", "chromium-browser", "microsoft-edge"}
	if runtime.GOOS == "windows" {
		browsers = []string{"chrome.exe", "msedge.exe"}
	}
	for _, name := range browsers {
		path, err := exec.LookPath(name)
		if err != nil {
			continue
		}
		profile, ok := browserProfile(home, name)
		if !ok {
			continue
		}
		if exec.Command(path, appArgs(url, profile)...).Start() == nil {
			return true
		}
	}
	return false
}

func appArgs(url, profile string) []string {
	return []string{"--app=" + url, "--user-data-dir=" + profile, "--no-first-run", "--no-default-browser-check"}
}

func browserProfile(home, browser string) (string, bool) {
	name := strings.ReplaceAll(strings.ToLower(strings.TrimSuffix(browser, ".exe")), " ", "-")
	path := filepath.Join(home, ".cherrystudio", "doctor", "browser-"+name)
	return path, os.MkdirAll(path, 0o700) == nil
}

func envMap() map[string]string {
	out := map[string]string{}
	for _, entry := range os.Environ() {
		if index := strings.Index(entry, "="); index > 0 {
			out[entry[:index]] = entry[index+1:]
		}
	}
	return out
}

func defaultLocale() string {
	for _, key := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if value := os.Getenv(key); strings.HasPrefix(strings.ToLower(value), "zh") {
			return "zh"
		}
	}
	return "en"
}

func usage() {
	fmt.Printf(`Cherry Studio Doctor %s

Usage:
  cherry-studio-doctor [serve|run|inspect] [flags]

Modes:
  serve    Start the loopback repair UI (default)
  run      Run diagnosis and repair without the HTTP UI
  inspect  List local backups or validate and preview one backup ZIP
  restore  Replace the live data with a validated backup ZIP

Flags:
  --user-data <dir>       Override the user data directory
  --executable <path>     Executable used to verify startup
  --migrations <dir>      sqlite-drizzle chain staged by the app (portable/AppImage)
  --release-feed <url>    Release feed for automatic app installation (default https://releases.cherry-ai.com)
  --locale <zh|en>        UI and confirmation language
  --work-dir <dir>        Session directory
  --backup <mode>         full | db | minimal (default db)
  --model <label>         provider::model, or auto
  --verify-seconds <n>    Observe the relaunched app (default 20, 0 skips)
  --boot-check-seconds <n>  Startup probe window for a closed app (default 12, 0 disables)
  --parent-pid <pid>      Wait for this process to exit before opening the database
  --reason <text>         Startup failure to show on the first screen
  --backup-file <path>    Backup ZIP to preview, or to restore in restore mode
  --accept-risk <phrase>  In restore mode: "恢复" or "RESTORE"
  --list-backups          List ZIP files in the configured local backup directory
  --skip-boot-check       Skip the startup probe (launched from a startup failure)
  --skip-relaunch         Do not relaunch the app during verification
  --general-fallback      Opt in to the general fallback agent (shell on an isolated workspace copy)
  --keep-backup           Keep the backup after cleanup
  --open                  Open the UI in a browser (default)
  --no-open               Do not open a browser
  --headless              Run without the UI (requires --accept-risk)
  --accept-risk <phrase>  "修复" or "repair"
  --json                  Print the final state as JSON in run mode
`, version)
}
