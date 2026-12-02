package verify

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func script(t *testing.T, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fake-app.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLaunchAppReportsMissingExecutable(t *testing.T) {
	launch := LaunchApp(filepath.Join(t.TempDir(), "missing"))
	if launch.Started || launch.Detail == "" {
		t.Fatalf("launch = %+v", launch)
	}
	if !strings.Contains(Describe(launch), "not started") {
		t.Fatalf("describe = %s", Describe(launch))
	}
}

func TestLaunchAppStartsDetachedProcess(t *testing.T) {
	executable := script(t, "sleep 30")
	launch := LaunchApp(executable)
	if !launch.Started || launch.PID <= 0 {
		t.Fatalf("launch = %+v", launch)
	}
	defer syscall.Kill(launch.PID, syscall.SIGKILL)
	if !IsAlive(executable, launch.PID) {
		t.Fatal("process should be alive after launch")
	}
	if !strings.Contains(Describe(launch), "started") {
		t.Fatalf("describe = %s", Describe(launch))
	}
}

func TestIsAliveDetectsExit(t *testing.T) {
	executable := script(t, "exit 0")
	launch := LaunchApp(executable)
	if !launch.Started {
		t.Fatalf("launch = %+v", launch)
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !IsAlive(executable, launch.PID) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("process exiting immediately is still reported alive")
}
