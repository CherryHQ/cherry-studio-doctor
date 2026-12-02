//go:build !windows

package main

import "syscall"

func parentAlive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}
