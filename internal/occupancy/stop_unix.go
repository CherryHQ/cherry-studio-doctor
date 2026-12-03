//go:build !windows

package occupancy

import "syscall"

func signal(pid int, force bool) error {
	value := syscall.SIGTERM
	if force {
		value = syscall.SIGKILL
	}
	return syscall.Kill(pid, value)
}
