//go:build windows

package preflight

import (
	"os"
	"path/filepath"

	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
)

func dataDirectoryPlatform(userData, dataDir string) []model.Finding {
	probe := filepath.Join(dataDir, ".doctor-write-test")
	file, err := os.OpenFile(probe, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return unwritable(dataDir)
	}
	file.Close()
	os.Remove(probe)
	return nil
}

func unwritable(dataDir string) []model.Finding {
	return []model.Finding{{
		Category:  "data-unwritable",
		Severity:  model.SeverityError,
		Summary:   "The data directory is missing or not writable by this user.",
		SummaryZH: "数据目录不存在或当前用户无法写入。",
		Evidence:  dataDir,
	}}
}
