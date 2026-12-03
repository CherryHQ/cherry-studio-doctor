//go:build windows

package fileperm

import (
	"fmt"
	"os"
	"syscall"
)

const fileAttributeReadOnly = 0x00000001

func describe(path string) File {
	file := File{Path: path, Owned: true}
	info, err := os.Stat(path)
	if err != nil {
		return file
	}
	file.Mode = fmt.Sprintf("%04o", info.Mode().Perm())
	attrs, err := syscall.GetFileAttributes(syscall.StringToUTF16Ptr(path))
	if err != nil {
		return file
	}
	file.ReadOnly = attrs&fileAttributeReadOnly != 0
	return file
}

func repairFile(path string) (func() error, error) {
	pointer, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	attrs, err := syscall.GetFileAttributes(pointer)
	if err != nil {
		return nil, err
	}
	if attrs&fileAttributeReadOnly == 0 {
		return nil, nil
	}
	if err := syscall.SetFileAttributes(pointer, attrs&^fileAttributeReadOnly); err != nil {
		return nil, err
	}
	if !writable(path) {
		_ = syscall.SetFileAttributes(pointer, attrs)
		return nil, fmt.Errorf("the file is still not writable; an ACL or another program blocks it")
	}
	return func() error {
		return syscall.SetFileAttributes(pointer, attrs)
	}, nil
}
