//go:build linux

package fileperm

import (
	"os"
	"syscall"
	"unsafe"
)

const (
	fsIOCGetFlags   = 0x80086601
	fsIOCSetFlags   = 0x40086602
	fsImmutableFlag = 0x00000010
)

// platformState keeps the full inode flag word so the undo path can restore
// every flag it found, not just the immutable bit it cleared.
type platformState struct {
	flags uint32
}

func platformRead(path string) platformState {
	file, err := os.Open(path)
	if err != nil {
		return platformState{}
	}
	defer file.Close()
	var flags uint32
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, file.Fd(), fsIOCGetFlags, uintptr(unsafe.Pointer(&flags)))
	if errno != 0 {
		return platformState{}
	}
	return platformState{flags: flags}
}

func (current platformState) immutable() bool {
	return current.flags&fsImmutableFlag != 0
}

func platformClearImmutable(path string, original platformState) error {
	return setFlags(path, original.flags&^fsImmutableFlag)
}

func platformRestore(path string, original platformState) error {
	if original.flags == 0 {
		return nil
	}
	return setFlags(path, original.flags)
}

func setFlags(path string, flags uint32) error {
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer file.Close()
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, file.Fd(), fsIOCSetFlags, uintptr(unsafe.Pointer(&flags)))
	if errno != 0 {
		return errno
	}
	return nil
}
