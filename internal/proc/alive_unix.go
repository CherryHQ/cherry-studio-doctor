//go:build !windows

package proc

import "syscall"

func Alive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}
