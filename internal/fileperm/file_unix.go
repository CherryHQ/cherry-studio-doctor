//go:build !windows

package fileperm

import (
	"fmt"
	"os"
	"strconv"
	"syscall"
)

type state struct {
	mode  os.FileMode
	uid   uint32
	flags platformState
}

func inspectState(path string) (state, error) {
	info, err := os.Stat(path)
	if err != nil {
		return state{}, err
	}
	current := state{mode: info.Mode().Perm(), flags: platformRead(path)}
	if raw, ok := info.Sys().(*syscall.Stat_t); ok {
		current.uid = raw.Uid
	}
	return current, nil
}

func (current state) owned() bool {
	return int(current.uid) == os.Getuid()
}

func describe(path string) File {
	file := File{Path: path, Owned: true}
	current, err := inspectState(path)
	if err != nil {
		return file
	}
	file.Mode = fmt.Sprintf("%04o", current.mode)
	file.Owner = strconv.Itoa(int(current.uid))
	file.Owned = current.owned()
	file.ReadOnly = current.mode&0o200 == 0
	file.Immutable = current.flags.immutable()
	return file
}

func repairFile(path string) (func() error, error) {
	current, err := inspectState(path)
	if err != nil {
		return nil, err
	}
	if !current.owned() {
		return nil, fmt.Errorf("the file belongs to uid %d, not the current user", current.uid)
	}
	immutable := current.flags.immutable()
	readOnly := current.mode&0o200 == 0
	if !immutable && !readOnly {
		return nil, nil
	}
	if immutable {
		if err := platformClearImmutable(path, current.flags); err != nil {
			return nil, fmt.Errorf("cannot clear the immutable flag: %w", err)
		}
	}
	if readOnly {
		if err := os.Chmod(path, current.mode|0o200); err != nil {
			_ = platformRestore(path, current.flags)
			return nil, err
		}
	}
	if !writable(path) {
		_ = os.Chmod(path, current.mode)
		_ = platformRestore(path, current.flags)
		return nil, fmt.Errorf("the file is still not writable; an ACL or system protection blocks it")
	}
	return func() error {
		if err := os.Chmod(path, current.mode); err != nil {
			return err
		}
		return platformRestore(path, current.flags)
	}, nil
}
