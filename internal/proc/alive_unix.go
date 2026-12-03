//go:build !windows

package proc

import (
	"os/exec"
	"strconv"
	"strings"
	"syscall"
)

func Alive(pid int) bool {
	if pid <= 0 || syscall.Kill(pid, 0) != nil {
		return false
	}
	// A child that exited but was not reaped still answers signal 0.
	output, err := exec.Command("ps", "-o", "stat=", "-p", strconv.Itoa(pid)).Output()
	if err != nil {
		return true
	}
	return !strings.HasPrefix(strings.TrimSpace(string(output)), "Z")
}
