package main

import (
	"context"
	"encoding/json"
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
)

var version = "0.1.0"

type options struct {
	mode          string
	userData      string
	executable    string
	locale        string
	workDir       string
	backupMode    string
	model         string
	verifySeconds int
	bootSeconds   int
	parentPID     int
	reason        string
	skipBootCheck bool
	skipRelaunch  bool
	keepBackup    bool
	open          bool
	noOpen        bool
	headless      bool
	acceptRisk    string
	json          bool
	help          bool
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
	if opts.workDir == "" {
		opts.workDir = filepath.Join(home, ".cherrystudio", "doctor", model.Stamp())
	}
	if err := os.MkdirAll(opts.workDir, 0o700); err != nil {
		return err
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
	set.StringVar(&opts.locale, "locale", "", "zh or en")
	set.StringVar(&opts.workDir, "work-dir", "", "session directory (created under ~/.cherrystudio/doctor by default)")
	set.StringVar(&opts.backupMode, "backup", string(model.BackupDB), "full, db, or minimal")
	set.StringVar(&opts.model, "model", "auto", "model label provider::model, or auto")
	set.IntVar(&opts.verifySeconds, "verify-seconds", 20, "seconds to observe the relaunched app; 0 skips verification")
	set.IntVar(&opts.bootSeconds, "boot-check-seconds", 12, "startup probe window for a closed app; 0 disables the check")
	set.IntVar(&opts.parentPID, "parent-pid", 0, "wait for this process to exit before touching the database")
	set.StringVar(&opts.reason, "reason", "", "startup failure reported by Cherry Studio, shown on the first screen")
	set.BoolVar(&opts.skipBootCheck, "skip-boot-check", false, "skip the startup probe (launched from a startup failure)")
	set.BoolVar(&opts.skipRelaunch, "skip-relaunch", false, "do not relaunch Cherry Studio during verification")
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
	if len(snapshot.Candidates) == 0 && snapshot.Recovery == nil && snapshot.Busy == nil && snapshot.Permissions == nil && snapshot.Journal == nil {
		return fmt.Errorf("no model candidates")
	}
	modelLabel := opts.model
	if modelLabel == "" || modelLabel == "auto" {
		modelLabel = snapshot.Recommended
	}
	err := current.Start(ctx, session.StartRequest{
		Model: modelLabel,
		Mode:  mustMode(opts.backupMode),
		Risk:  opts.acceptRisk,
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
  cherry-studio-doctor [serve|run] [flags]

Modes:
  serve   Start the loopback repair UI (default)
  run     Run diagnosis and repair without the HTTP UI

Flags:
  --user-data <dir>       Override the user data directory
  --executable <path>     Executable used to verify startup
  --locale <zh|en>        UI and confirmation language
  --work-dir <dir>        Session directory
  --backup <mode>         full | db | minimal (default db)
  --model <label>         provider::model, or auto
  --verify-seconds <n>    Observe the relaunched app (default 20, 0 skips)
  --boot-check-seconds <n>  Startup probe window for a closed app (default 12, 0 disables)
  --parent-pid <pid>      Wait for this process to exit before opening the database
  --reason <text>         Startup failure to show on the first screen
  --skip-boot-check       Skip the startup probe (launched from a startup failure)
  --skip-relaunch         Do not relaunch the app during verification
  --keep-backup           Keep the backup after cleanup
  --open                  Open the UI in a browser (default)
  --no-open               Do not open a browser
  --headless              Run without the UI (requires --accept-risk)
  --accept-risk <phrase>  "修复" or "repair"
  --json                  Print the final state as JSON in run mode
`, version)
}
