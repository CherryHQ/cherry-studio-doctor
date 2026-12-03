package restore

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/CherryHQ/cherry-studio-doctor/internal/archive"
	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/sqlitex"
)

type Options struct {
	ArchivePath    string
	UserData       string
	DBPath         string
	BootConfigPath string
	WorkDir        string
	Quarantined    bool
}

type Result struct {
	Mode     string `json:"mode"`
	Location string `json:"location"`
}

func Restore(options Options) (*Result, error) {
	stamp := model.Stamp()
	staging := filepath.Join(options.WorkDir, "restore-"+stamp)
	defer os.RemoveAll(staging)
	if _, _, err := archive.Extract(options.ArchivePath, staging, nil); err != nil {
		return nil, err
	}
	backupDB := filepath.Join(staging, "db", "cherrystudio.sqlite")
	if _, err := os.Stat(backupDB); err != nil {
		return nil, fmt.Errorf("backup archive does not contain a database")
	}
	bootConfig := filepath.Join(staging, "boot-config", "boot-config.json")

	if options.Quarantined {
		quarantine := filepath.Join(options.WorkDir, "quarantine-"+stamp)
		if err := os.MkdirAll(quarantine, 0o700); err != nil {
			return nil, err
		}
		if err := sqlitex.CopyFile(backupDB, filepath.Join(quarantine, "cherrystudio.sqlite")); err != nil {
			return nil, err
		}
		if _, err := os.Stat(bootConfig); err == nil {
			if err := sqlitex.CopyFile(bootConfig, filepath.Join(quarantine, "boot-config.json")); err != nil {
				return nil, err
			}
		}
		return &Result{Mode: "quarantined", Location: quarantine}, nil
	}

	if err := quarantineLive(options.DBPath, options.WorkDir, stamp); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(options.DBPath), 0o700); err != nil {
		return nil, err
	}
	if err := sqlitex.CopyFile(backupDB, options.DBPath); err != nil {
		return nil, err
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		entry := filepath.Join(staging, "db", "cherrystudio.sqlite"+suffix)
		if _, err := os.Stat(entry); err == nil {
			if err := sqlitex.CopyFile(entry, options.DBPath+suffix); err != nil {
				return nil, err
			}
		}
	}
	if _, err := os.Stat(bootConfig); err == nil {
		if _, err := os.Stat(options.BootConfigPath); err == nil {
			if err := sqlitex.CopyFile(options.BootConfigPath, options.BootConfigPath+".doctor-pre-restore"); err != nil {
				return nil, err
			}
		}
		if err := os.MkdirAll(filepath.Dir(options.BootConfigPath), 0o700); err != nil {
			return nil, err
		}
		if err := sqlitex.CopyFile(bootConfig, options.BootConfigPath); err != nil {
			return nil, err
		}
	}
	return &Result{Mode: "restored", Location: options.DBPath}, nil
}

func quarantineLive(dbPath, workDir, stamp string) error {
	quarantine := filepath.Join(workDir, "quarantine-"+stamp)
	if err := os.MkdirAll(quarantine, 0o700); err != nil {
		return err
	}
	for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
		path := dbPath + suffix
		if _, err := os.Stat(path); err != nil {
			continue
		}
		if err := os.Rename(path, filepath.Join(quarantine, "cherrystudio.sqlite"+suffix)); err != nil {
			return err
		}
	}
	return nil
}
