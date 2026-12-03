// Package fileperm detects database files that cannot be written because of
// their permissions or flags, and clears a minimal, reversible read-only state.
package fileperm

import (
	"fmt"
	"os"
)

// File is one database file whose permissions block writes.
type File struct {
	Path      string `json:"path"`
	Mode      string `json:"mode,omitempty"`
	ReadOnly  bool   `json:"readOnly,omitempty"`
	Immutable bool   `json:"immutable,omitempty"`
	Owner     string `json:"owner,omitempty"`
	Owned     bool   `json:"owned"`
}

// View reports the files Doctor can repair and whether any of them is outside
// this user's control.
type View struct {
	Files   []File `json:"files,omitempty"`
	Blocked bool   `json:"blocked,omitempty"`
}

// Inspect lists existing database files that the current user cannot write.
func Inspect(dbPath string) View {
	view := View{}
	for _, path := range candidates(dbPath) {
		if _, err := os.Stat(path); err != nil {
			continue
		}
		if writable(path) {
			continue
		}
		file := describe(path)
		if !file.Owned {
			view.Blocked = true
		}
		view.Files = append(view.Files, file)
	}
	return view
}

func candidates(dbPath string) []string {
	return []string{dbPath, dbPath + "-wal", dbPath + "-shm", dbPath + "-journal"}
}

func writable(path string) bool {
	file, err := os.OpenFile(path, os.O_WRONLY, 0)
	if err != nil {
		return false
	}
	_ = file.Close()
	return true
}

// Repair makes every listed file writable. undo restores the original
// permissions and flags; the file contents are never touched.
func Repair(view View) (undo func() error, err error) {
	var restores []func() error
	undo = func() error {
		var first error
		for index := len(restores) - 1; index >= 0; index-- {
			if current := restores[index](); current != nil && first == nil {
				first = current
			}
		}
		return first
	}
	for _, file := range view.Files {
		restore, repairErr := repairFile(file.Path)
		if repairErr != nil {
			_ = undo()
			return nil, fmt.Errorf("%s: %w", file.Path, repairErr)
		}
		if restore != nil {
			restores = append(restores, restore)
		}
	}
	for _, file := range view.Files {
		if !writable(file.Path) {
			_ = undo()
			return nil, fmt.Errorf("%s is still not writable", file.Path)
		}
	}
	return undo, nil
}
