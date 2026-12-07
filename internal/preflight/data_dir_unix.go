//go:build !windows

package preflight

import (
	"strconv"
	"syscall"

	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
)

func dataDirectoryPlatform(userData, dataDir string) []model.Finding {
	if err := syscall.Access(dataDir, 2); err != nil {
		return unwritable(dataDir)
	}
	var findings []model.Finding
	var stats syscall.Statfs_t
	if err := syscall.Statfs(userData, &stats); err == nil {
		free := int64(stats.Bavail) * int64(stats.Bsize)
		if free < 1024*1024*1024 {
			findings = append(findings, model.Finding{
				Category:  "disk-space",
				Severity:  model.SeverityWarning,
				Summary:   "Less than 1 GB free next to the user data directory (" + strconv.FormatInt(free/1024/1024, 10) + " MB).",
				SummaryZH: "用户数据目录所在磁盘剩余空间不足 1 GB（" + strconv.FormatInt(free/1024/1024, 10) + " MB）。",
				Evidence:  userData,
			})
		}
	}
	return findings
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
