package cleanup

import (
	"os"
	"path/filepath"
)

type Options struct {
	SessionDir string
	KeepBackup bool
	BackupPath string
}

func Session(options Options) []string {
	var removed []string
	for _, name := range []string{"sandbox", "crush-config", "restore", "verify"} {
		path := filepath.Join(options.SessionDir, name)
		if _, err := os.Stat(path); err == nil {
			if os.RemoveAll(path) == nil {
				removed = append(removed, path)
			}
		}
	}
	if !options.KeepBackup && options.BackupPath != "" {
		if os.Remove(options.BackupPath) == nil {
			removed = append(removed, options.BackupPath)
		}
		backupDir := filepath.Dir(options.BackupPath)
		if entries, err := os.ReadDir(backupDir); err == nil && len(entries) == 0 {
			if os.Remove(backupDir) == nil {
				removed = append(removed, backupDir)
			}
		}
	}
	return removed
}
