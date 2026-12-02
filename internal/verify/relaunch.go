package verify

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

type Launch struct {
	Started bool   `json:"started"`
	PID     int    `json:"pid"`
	Detail  string `json:"detail,omitempty"`
}

func QuitRunningApp() {
	var command *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		command = exec.Command("osascript", "-e", `tell application "Cherry Studio" to quit`)
	case "windows":
		command = exec.Command("taskkill", "/IM", "Cherry Studio.exe")
	default:
		command = exec.Command("pkill", "-f", "Cherry Studio")
	}
	_ = command.Run()
}

func LaunchApp(executable string) Launch {
	if executable != "" {
		if _, err := os.Stat(executable); err != nil {
			return Launch{Detail: "Cherry Studio executable not found: " + executable}
		}
		command := exec.Command(executable)
		detach(command)
		if err := command.Start(); err != nil {
			return Launch{Detail: err.Error()}
		}
		pid := command.Process.Pid
		_ = command.Process.Release()
		return Launch{Started: true, PID: pid}
	}
	if runtime.GOOS == "darwin" {
		if err := exec.Command("open", "-a", "Cherry Studio").Run(); err != nil {
			return Launch{Detail: err.Error()}
		}
		return Launch{Started: true}
	}
	path := findExecutable()
	if path == "" {
		return Launch{Detail: "Cherry Studio executable not found"}
	}
	command := exec.Command(path)
	detach(command)
	if err := command.Start(); err != nil {
		return Launch{Detail: err.Error()}
	}
	pid := command.Process.Pid
	_ = command.Process.Release()
	return Launch{Started: true, PID: pid}
}

// FindExecutable returns the installed app path for a closed-app probe; darwin
// launches through `open` instead and returns an empty path.
func FindExecutable() string {
	return findExecutable()
}

func findExecutable() string {
	var candidates []string
	if runtime.GOOS == "windows" {
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			candidates = append(candidates, filepath.Join(local, "Programs", "Cherry Studio", "Cherry Studio.exe"))
		}
		if programFiles := os.Getenv("ProgramFiles"); programFiles != "" {
			candidates = append(candidates, filepath.Join(programFiles, "Cherry Studio", "Cherry Studio.exe"))
		}
	} else {
		candidates = append(candidates, "/opt/Cherry Studio/cherry-studio", "/usr/bin/cherrystudio", "/usr/local/bin/cherrystudio")
		if path, err := exec.LookPath("cherrystudio"); err == nil {
			candidates = append(candidates, path)
		}
	}
	for _, candidate := range candidates {
		if _, err := os.Stat(candidate); err == nil {
			return candidate
		}
	}
	return ""
}

func IsAlive(executable string, pid int) bool {
	if pid > 0 {
		if runtime.GOOS == "windows" {
			output, err := exec.Command("tasklist", "/FI", fmt.Sprintf("PID eq %d", pid)).Output()
			return err == nil && strings.Contains(string(output), fmt.Sprintf(" %d ", pid))
		}
		process, err := os.FindProcess(pid)
		if err != nil {
			return false
		}
		if process.Signal(syscall.Signal(0)) != nil {
			return false
		}
		// A released child that already exited stays a zombie, and signal 0
		// still succeeds for it.
		return !isZombie(pid)
	}
	if executable != "" {
		return false
	}
	var command *exec.Cmd
	if runtime.GOOS == "darwin" {
		command = exec.Command("pgrep", "-f", "Cherry Studio.app/Contents/MacOS")
	} else if runtime.GOOS == "windows" {
		command = exec.Command("tasklist", "/FI", "IMAGENAME eq Cherry Studio.exe")
	} else {
		command = exec.Command("pgrep", "-f", "cherry-studio|Cherry Studio")
	}
	output, err := command.Output()
	if runtime.GOOS == "windows" {
		return err == nil && strings.Contains(string(output), "Cherry Studio.exe")
	}
	return err == nil && len(output) > 0
}

func isZombie(pid int) bool {
	output, err := exec.Command("ps", "-o", "stat=", "-p", fmt.Sprintf("%d", pid)).Output()
	if err != nil {
		return false
	}
	return strings.HasPrefix(strings.TrimSpace(string(output)), "Z")
}

type Result struct {
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

func Boot(executable string, seconds int, logCheck func() bool) Result {
	if seconds <= 0 {
		return Result{OK: true, Detail: "Boot verification skipped."}
	}
	QuitRunningApp()
	time.Sleep(1500 * time.Millisecond)
	launch := LaunchApp(executable)
	if !launch.Started {
		detail := launch.Detail
		if detail == "" {
			detail = "Launch failed"
		}
		return Result{Detail: detail}
	}
	deadline := time.Now().Add(time.Duration(seconds) * time.Second)
	for time.Now().Before(deadline) {
		time.Sleep(time.Second)
		if !IsAlive(executable, launch.PID) {
			return Result{Detail: "The process exited during startup"}
		}
	}
	if logCheck != nil && logCheck() {
		return Result{Detail: "New fatal log entries appeared during startup"}
	}
	return Result{OK: true, Detail: "The app stayed alive and logged no new fatal error"}
}

func Describe(launch Launch) string {
	if launch.Started {
		return fmt.Sprintf("started (pid %d)", launch.PID)
	}
	return "not started: " + launch.Detail
}
