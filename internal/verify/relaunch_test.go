package verify

import (
	"os"
	"os/exec"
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

func TestIsAliveForTheCurrentProcess(t *testing.T) {
	if !IsAlive("", os.Getpid()) {
		t.Fatal("the test process is reported dead")
	}
}

func TestIsAliveReportsAZombieChildAsDead(t *testing.T) {
	command := exec.Command("sh", "-c", "exit 0")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	defer command.Wait()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if !IsAlive("", command.Process.Pid) {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("an exited but unreaped child is still reported alive")
}

func TestIsAliveReportsAReapedChildAsDead(t *testing.T) {
	command := exec.Command("sh", "-c", "exit 0")
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	if err := command.Wait(); err != nil {
		t.Fatal(err)
	}
	if IsAlive("", command.Process.Pid) {
		t.Fatal("a reaped child is still reported alive")
	}
}

func withoutRunningApp(t *testing.T) {
	t.Helper()
	dir := t.TempDir()
	fake := "#!/bin/sh\nexit 1\n"
	if err := os.WriteFile(filepath.Join(dir, "pgrep"), []byte(fake), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func TestBootSkipsWhenDisabled(t *testing.T) {
	result := Boot("", 0, nil)
	if !result.OK || !strings.Contains(result.Detail, "skipped") {
		t.Fatalf("result = %+v", result)
	}
}

func TestBootReportsAMissingExecutable(t *testing.T) {
	withoutRunningApp(t)
	missing := filepath.Join(t.TempDir(), "missing")
	result := Boot(missing, 1, nil)
	if result.OK || !strings.Contains(result.Detail, "not found") {
		t.Fatalf("result = %+v", result)
	}
}

func TestBootFailsWhenTheAppExitsDuringStartup(t *testing.T) {
	withoutRunningApp(t)
	result := Boot(script(t, "exit 0"), 2, nil)
	if result.OK || !strings.Contains(result.Detail, "exited during startup") {
		t.Fatalf("result = %+v", result)
	}
}

func TestBootPassesWhenTheAppStaysAlive(t *testing.T) {
	withoutRunningApp(t)
	result := Boot(script(t, "sleep 3"), 1, nil)
	if !result.OK {
		t.Fatalf("result = %+v", result)
	}
}

func TestBootFailsWhenFatalLogsAppear(t *testing.T) {
	withoutRunningApp(t)
	result := Boot(script(t, "sleep 4"), 1, func() bool { return true })
	if result.OK || !strings.Contains(result.Detail, "fatal log") {
		t.Fatalf("result = %+v", result)
	}
}
