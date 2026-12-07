//go:build windows

package userbackup

import (
	"io/fs"
	"os"
	"path/filepath"

	"golang.org/x/sys/windows"
)

// probeLiveSwaps opens every live swap target without sharing, so an open
// handle anywhere in the swapped data is reported before anything moves.
func probeLiveSwaps(swaps []swap) error {
	for _, entry := range swaps {
		if err := probePath(entry.live); err != nil {
			return err
		}
	}
	return nil
}

func probePath(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return nil
	}
	if !info.IsDir() {
		return exclusiveOpen(path)
	}
	// A directory handle also blocks the swap, and it cannot be found by
	// walking the files below it.
	if err := exclusiveOpen(path); err != nil {
		return err
	}
	return filepath.WalkDir(path, func(child string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil || entry.IsDir() || !entry.Type().IsRegular() {
			return nil
		}
		return exclusiveOpen(child)
	})
}

func exclusiveOpen(path string) error {
	pointer, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return err
	}
	// Attribute-only access bypasses sharing conflicts, so ask for data access
	// to make an open handle fail with a sharing violation.
	handle, err := windows.CreateFile(pointer,
		windows.GENERIC_READ,
		0,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_BACKUP_SEMANTICS,
		0,
	)
	if err != nil {
		if err == windows.ERROR_FILE_NOT_FOUND || err == windows.ERROR_PATH_NOT_FOUND {
			return nil
		}
		return &LockedError{Path: path, Err: err}
	}
	return windows.CloseHandle(handle)
}
