package occupancy

import (
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

func TestIsCherryRecognizesAppAndHelpers(t *testing.T) {
	cases := []struct {
		name       string
		executable string
		path       string
		command    string
		want       bool
	}{
		{"main binary", "", "/Applications/Cherry Studio.app/Contents/MacOS/Cherry Studio", "Cherry Studio", true},
		{"renderer helper", "", "/Applications/Cherry Studio.app/Contents/Frameworks/Cherry Studio Helper (Renderer).app/Contents/MacOS/Cherry Studio Helper (Renderer)", "Cherry Studio Helper (Renderer)", true},
		{"bare name", "", "", "cherry-studio", true},
		{"configured executable", "/opt/cherrystudio/bin/cherrystudio", "/opt/cherrystudio/bin/cherrystudio", "", true},
		{"doctor", "", "/Applications/Cherry Studio Doctor.app/Contents/MacOS/cherry-studio-doctor", "cherry-studio-doctor", false},
		{"unrelated", "", "/usr/bin/backupd", "backupd", false},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if got := IsCherry(test.executable, test.path, test.command); got != test.want {
				t.Fatalf("IsCherry() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestTerminateTargetsSkipsForeignAndDuplicates(t *testing.T) {
	view := View{
		Holders: []Process{
			{PID: 10, Name: "Cherry Studio", Cherry: true, Write: true},
			{PID: 11, Name: "backupd", Write: true},
			{PID: 10, Name: "Cherry Studio", Cherry: true, Write: true},
		},
		Residual: []Process{
			{PID: 12, Name: "Cherry Studio Helper", Cherry: true},
			{PID: 10, Name: "Cherry Studio", Cherry: true},
		},
	}
	targets := TerminateTargets(view, true)
	if len(targets) != 2 || targets[0].PID != 10 || targets[1].PID != 12 {
		t.Fatalf("TerminateTargets() = %+v", targets)
	}
	foreign := ForeignHolders(view)
	if len(foreign) != 1 || foreign[0].PID != 11 {
		t.Fatalf("ForeignHolders() = %+v", foreign)
	}
}

func TestTerminateTargetsHonorsResidualSwitch(t *testing.T) {
	view := View{Residual: []Process{{PID: 20, Cherry: true}}}
	if len(TerminateTargets(view, false)) != 0 {
		t.Fatal("residual processes must be opt-in")
	}
	if len(TerminateTargets(view, true)) != 1 {
		t.Fatal("residual processes were requested")
	}
}

func TestOwnedRejectsAnotherUser(t *testing.T) {
	if !Owned(Process{}) {
		t.Fatal("unknown owner must not block")
	}
	current, err := user.Current()
	if err != nil {
		t.Skip("no current user")
	}
	if !Owned(Process{Owner: current.Username}) {
		t.Fatal("current user must be allowed")
	}
	if Owned(Process{Owner: "definitely-not-the-current-user"}) {
		t.Fatal("another user must be rejected")
	}
}

func TestStopEndsOnlyTheExpectedProcess(t *testing.T) {
	command := exec.Command("sleep", "30")
	if err := command.Start(); err != nil {
		t.Skipf("cannot start sleep: %v", err)
	}
	pid := command.Process.Pid
	defer func() {
		_ = command.Process.Kill()
		_, _ = command.Process.Wait()
	}()
	entry := Process{PID: pid, Name: "sleep"}
	forced, err := Stop(entry, 3*time.Second)
	if err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	if forced {
		t.Fatal("sleep should exit on SIGTERM")
	}
	_ = command.Wait()
	if processRunning(pid) {
		t.Fatal("sleep is still running after Stop()")
	}
}

func TestStopRefusesARecycledPID(t *testing.T) {
	command := exec.Command("sleep", "30")
	if err := command.Start(); err != nil {
		t.Skipf("cannot start sleep: %v", err)
	}
	pid := command.Process.Pid
	defer func() {
		_ = command.Process.Kill()
		_, _ = command.Process.Wait()
	}()
	entry := Process{PID: pid, Name: "definitely-not-sleep", Path: "/nonexistent/binary"}
	if _, err := Stop(entry, time.Second); err == nil {
		t.Fatal("Stop() must refuse a process whose identity changed")
	}
	if !processRunning(pid) {
		t.Fatal("mismatched process must not be signalled")
	}
}

func TestInspectReportsResidualCherryProcesses(t *testing.T) {
	if os.Getenv("DOCTOR_RESIDUAL_HELPER") == "1" {
		time.Sleep(60 * time.Second)
		return
	}
	db := filepath.Join(t.TempDir(), "cherrystudio.sqlite")
	if err := os.WriteFile(db, []byte{}, 0o600); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(os.Args[0], "-test.run=TestInspectReportsResidualCherryProcesses")
	command.Env = append(os.Environ(), "DOCTOR_RESIDUAL_HELPER=1")
	if err := command.Start(); err != nil {
		t.Fatalf("cannot start helper: %v", err)
	}
	pid := command.Process.Pid
	defer func() {
		_ = command.Process.Kill()
		_, _ = command.Process.Wait()
	}()

	var view View
	deadline := time.Now().Add(5 * time.Second)
	for {
		view = Inspect(Options{DBPath: db, Executable: os.Args[0]})
		found := false
		for _, entry := range view.Residual {
			if entry.PID == pid && entry.Cherry {
				found = true
			}
		}
		if found {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("helper %d never showed up as a residual Cherry process: %+v", pid, view.Residual)
		}
		time.Sleep(100 * time.Millisecond)
	}

	var helper Process
	targeted := false
	for _, entry := range view.Residual {
		if entry.PID == pid {
			helper = entry
		}
	}
	for _, entry := range TerminateTargets(view, true) {
		if entry.PID == pid {
			targeted = true
		}
	}
	if !targeted {
		t.Fatal("a residual Cherry process is missing from the cleanup targets")
	}
	if _, err := Stop(helper, 3*time.Second); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	_ = command.Wait()
	if processRunning(pid) {
		t.Fatal("residual helper is still running after Stop()")
	}
}

func processRunning(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}
