package backup

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/CherryHQ/cherry-studio-doctor/internal/archive"
	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/sqlitex"
)

type Options struct {
	UserData       string
	DBPath         string
	LogsDir        string
	BootConfigPath string
	Mode           model.BackupMode
	BackupDir      string
}

var fullDirectories = []string{"Data", "Runtime", "Local Storage"}
var skippedNames = map[string]bool{"restore-staging": true, "restore-session": true, "backup": true, "logs": true}

func Create(options Options) (*model.BackupResult, error) {
	if _, err := os.Stat(options.DBPath); err != nil {
		return nil, fmt.Errorf("database not found: %s", options.DBPath)
	}
	if err := os.MkdirAll(options.BackupDir, 0o700); err != nil {
		return nil, err
	}
	stamp := time.Now().UTC().Format("2006-01-02T15-04-05.000Z")
	archivePath := filepath.Join(options.BackupDir, "cherry-studio-backup-"+stamp+".tar.gz")
	snapshotPath := filepath.Join(options.BackupDir, "snapshot-"+stamp+".sqlite")

	if err := vacuumInto(options.DBPath, snapshotPath); err != nil {
		return nil, err
	}
	defer os.Remove(snapshotPath)

	sources := []archive.Source{{Name: "db/cherrystudio.sqlite", FilePath: snapshotPath}}
	if options.Mode != model.BackupMinimal {
		if _, err := os.Stat(options.BootConfigPath); err == nil {
			sources = append(sources, archive.Source{Name: "boot-config/boot-config.json", FilePath: options.BootConfigPath})
		}
		if entries, err := os.ReadDir(options.LogsDir); err == nil {
			var names []string
			for _, entry := range entries {
				if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".log") {
					names = append(names, entry.Name())
				}
			}
			sort.Strings(names)
			if len(names) > 3 {
				names = names[len(names)-3:]
			}
			for _, name := range names {
				sources = append(sources, archive.Source{Name: "logs/" + name, FilePath: filepath.Join(options.LogsDir, name)})
			}
		}
	}
	if options.Mode == model.BackupFull {
		for _, directory := range fullDirectories {
			root := filepath.Join(options.UserData, directory)
			if _, err := os.Stat(root); err != nil {
				continue
			}
			collect(root, "user-data/"+directory, &sources)
		}
	}

	digests, err := archive.Write(sources, archivePath)
	if err != nil {
		return nil, err
	}
	dbDigest, ok := digests.Entries["db/cherrystudio.sqlite"]
	if !ok {
		return nil, fmt.Errorf("backup archive is missing the database entry")
	}
	if err := verify(archivePath, options.BackupDir, stamp, dbDigest); err != nil {
		return nil, err
	}
	var size int64
	if info, err := os.Stat(archivePath); err == nil {
		size = info.Size()
	}
	return &model.BackupResult{Path: archivePath, SHA256: digests.SHA256, Size: size, Mode: options.Mode, CreatedAt: model.Now()}, nil
}

func vacuumInto(dbPath, target string) error {
	db, err := sqlitex.OpenReadWrite(dbPath)
	if err != nil {
		return err
	}
	defer db.Close()
	return sqlitex.VacuumInto(db.SQL, target)
}

func verify(archivePath, backupDir, stamp string, expected archive.EntryDigest) error {
	verifyDir := filepath.Join(backupDir, "verify-"+stamp)
	defer os.RemoveAll(verifyDir)
	digests, _, err := archive.Extract(archivePath, verifyDir, func(name string) bool {
		return name == "db/cherrystudio.sqlite"
	})
	if err != nil {
		return err
	}
	actual, ok := digests.Entries["db/cherrystudio.sqlite"]
	if !ok || actual.SHA256 != expected.SHA256 {
		return fmt.Errorf("backup verification failed: database digest mismatch")
	}
	handle, err := sqlitex.OpenReadOnly(filepath.Join(verifyDir, "db", "cherrystudio.sqlite"))
	if err != nil {
		return err
	}
	defer handle.Close()
	if result := sqlitex.QuickCheck(handle.SQL); result != "ok" {
		return fmt.Errorf("backup verification failed: quick_check returned %s", result)
	}
	return nil
}

func collect(root, prefix string, sources *[]archive.Source) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, entry := range entries {
		name := entry.Name()
		if skippedNames[name] {
			continue
		}
		path := filepath.Join(root, name)
		info, err := os.Lstat(path)
		if err != nil || info.Mode()&os.ModeSymlink != 0 {
			continue
		}
		if info.IsDir() {
			collect(path, prefix+"/"+name, sources)
		} else if info.Mode().IsRegular() {
			if strings.HasPrefix(name, "cherrystudio.sqlite") {
				continue
			}
			*sources = append(*sources, archive.Source{Name: prefix + "/" + name, FilePath: path})
		}
	}
}

func FileSHA256(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err := io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}
