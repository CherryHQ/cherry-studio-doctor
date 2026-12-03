//go:build darwin

package fileperm

import (
	"os"
	"syscall"
)

// UF_IMMUTABLE is the user-changeable "uchg" flag; SF_IMMUTABLE needs root.
const ufImmutable = 0x00000002

type platformState struct {
	flags uint32
}

func platformRead(path string) platformState {
	info, err := os.Stat(path)
	if err != nil {
		return platformState{}
	}
	if raw, ok := info.Sys().(*syscall.Stat_t); ok {
		return platformState{flags: raw.Flags}
	}
	return platformState{}
}

func (current platformState) immutable() bool {
	return current.flags&ufImmutable != 0
}

func platformClearImmutable(path string, original platformState) error {
	return syscall.Chflags(path, int(original.flags&^ufImmutable))
}

func platformRestore(path string, original platformState) error {
	if original.flags == 0 {
		return nil
	}
	return syscall.Chflags(path, int(original.flags))
}
