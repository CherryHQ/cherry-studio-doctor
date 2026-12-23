package session

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/CherryHQ/cherry-studio-doctor/internal/appinstall"
	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/paths"
)

func installReasonText(locale, reason string) (string, string) {
	english := map[string]string{
		"bundle-missing":           "the Cherry Studio.app bundle is missing",
		"executable-missing":       "the app executable is missing",
		"executable-not-runnable":  "the app executable is not runnable",
		"version-metadata-corrupt": "the bundle version metadata is missing or corrupt",
		"migration-ahead":          "the database was migrated by a newer Cherry Studio",
		"startup-failed":           "the installed app could not be launched",
	}[reason]
	chinese := map[string]string{
		"bundle-missing":           "找不到 Cherry Studio.app",
		"executable-missing":       "应用的可执行文件缺失",
		"executable-not-runnable":  "应用的可执行文件无法运行",
		"version-metadata-corrupt": "应用包的版本元数据缺失或损坏",
		"migration-ahead":          "数据库由更新版本的 Cherry Studio 迁移",
		"startup-failed":           "已安装的应用无法启动",
	}[reason]
	if english == "" {
		english = "the installed app is not usable"
	}
	if chinese == "" {
		chinese = "已安装的应用不可用"
	}
	if locale == "zh" {
		return chinese, chinese
	}
	return english, english
}

// detectInstall decides whether the deterministic app-reinstall branch applies.
// It only runs on macOS: bundle layout and code-signature checks are specific to
// the .app format.
func (s *Session) detectInstall() bool {
	if s.cfg.Platform != paths.Darwin {
		return false
	}
	s.mu.Lock()
	ahead := s.migrationAhead
	probeAttempted := s.probeAttempted
	probeExecFail := s.probeExecFail
	s.mu.Unlock()
	local := appinstall.Inspect(s.cfg.Executable)
	if local.Problem == "" && !ahead && !(probeAttempted && probeExecFail) {
		return false
	}
	reason := local.Problem
	detail := local.Detail
	if reason == "" && ahead {
		reason = "migration-ahead"
	}
	if reason == "" && probeAttempted && probeExecFail {
		reason = "startup-failed"
	}
	s.mu.Lock()
	s.install = &installPlan{
		Plan: appinstall.Plan{
			Feed:           s.cfg.ReleaseFeed,
			Target:         local.AppPath,
			Executable:     local.Executable,
			CurrentVersion: local.Version,
			Reason:         reason,
		},
		RequireNewer: ahead,
		Detail:       detail,
	}
	s.mu.Unlock()
	return true
}

func (s *Session) enterInstall(ctx context.Context, userData, dbPath string) {
	s.mu.Lock()
	plan := *s.install
	feed := s.cfg.ReleaseFeed
	if feed == "" {
		feed = appinstall.DefaultFeed
	}
	s.mu.Unlock()
	resolved := appinstall.Resolve(ctx, appinstall.ResolveOptions{
		Feed:         feed,
		Executable:   s.cfg.Executable,
		Platform:     string(s.cfg.Platform),
		RequireNewer: plan.RequireNewer,
	})
	if resolved.Reason == "" {
		resolved.Reason = plan.Plan.Reason
	}
	if resolved.Feed == "" {
		resolved.Feed = feed
	}
	plan.Plan = resolved
	s.mu.Lock()
	s.install = &plan
	s.mu.Unlock()

	reasonEn, reasonZh := installReasonText(s.cfg.Locale, resolved.Reason)
	var summary, evidence string
	if resolved.Error != "" {
		summary = s.text(
			"Automatic installation cannot run ("+reasonEn+"): "+resolved.Error,
			"无法自动安装（"+reasonZh+"）："+resolved.Error,
		)
		evidence = resolved.Target
	} else {
		summary = fmt.Sprintf(s.text(
			"Automatic installation is ready: %s. Doctor will download Cherry Studio %s from the official release feed, verify SHA-512 and the macOS signature, back up the installed app, and replace it.",
			"可以自动安装：%s。Doctor 将从官方发布源下载 Cherry Studio %s，校验 SHA-512 与 macOS 签名，先备份已安装的应用，再替换安装。",
		), reasonEn, resolved.Version)
		if s.cfg.Locale == "zh" {
			summary = fmt.Sprintf(
				"可以自动安装：%s。Doctor 将从官方发布源下载 Cherry Studio %s，校验 SHA-512 与 macOS 签名，先备份已安装的应用，再替换安装。",
				reasonZh, resolved.Version)
		}
		evidence = resolved.URL
		if evidence == "" {
			evidence = resolved.Target
		}
	}
	s.mu.Lock()
	s.findings = append(s.findings, model.Finding{Category: "app-install", Severity: model.SeverityError, Summary: summary, Evidence: evidence})
	s.mu.Unlock()
	s.addActivity(Activity{Kind: "finding", Name: "app-install", Summary: summary, OK: false})
	s.createFixedLedger(userData, dbPath)
	s.addActivity(Activity{
		Kind:    "step",
		Summary: s.text("Installing the published release needs no model; a consistent data backup is created first.", "安装官方发布版本不需要模型；开始前会先创建一致的数据备份。"),
		OK:      true,
	})
	s.phaseSet(PhaseReady)
}

func (s *Session) startInstall(ctx context.Context, plan installPlan) error {
	s.mu.Lock()
	s.startedAt = model.Now()
	s.mu.Unlock()

	cancelText := s.text("The installation was cancelled.", "安装已取消。")
	if ctx.Err() != nil {
		return s.failFixed("cancelled", cancelText)
	}
	if plan.Plan.Error != "" {
		return s.failFixed("not-applied", s.text("Automatic installation cannot run: ", "无法自动安装：")+plan.Plan.Error)
	}
	if plan.Plan.Target == "" || plan.Plan.Version == "" {
		return s.failFixed("not-applied", s.text("The release plan is incomplete.", "发布版本信息不完整。"))
	}
	if err := s.backupForFixedRepair(); err != nil {
		return err
	}
	if ctx.Err() != nil {
		return s.failFixed("cancelled", cancelText)
	}

	s.beginFixedRepair()
	downloadDir := filepath.Join(s.cfg.SessionDir, "app-download")
	defer os.RemoveAll(downloadDir)
	s.addActivity(Activity{
		Kind: "step",
		Summary: s.text(
			"Downloading Cherry Studio "+plan.Plan.Version+" and verifying its checksum",
			"正在下载 Cherry Studio "+plan.Plan.Version+" 并校验摘要",
		),
		OK: true,
	})
	downloaded, err := appinstall.Download(ctx, plan.Plan.Feed, appinstall.File{
		URL:    plan.Plan.URL,
		SHA512: plan.Plan.SHA512,
		Size:   plan.Plan.Size,
	}, downloadDir)
	if err != nil {
		return s.failFixed("not-applied", s.text("Downloading or verifying the release failed: ", "下载或校验发布包失败：")+err.Error())
	}
	if ctx.Err() != nil {
		return s.failFixed("cancelled", cancelText)
	}
	s.addActivity(Activity{
		Kind:    "backup",
		Name:    filepath.Base(downloaded.Path),
		Summary: "SHA-512 " + downloaded.SHA512,
		OK:      true,
	})
	s.addActivity(Activity{
		Kind: "step",
		Summary: s.text(
			"Verifying the downloaded bundle and replacing the installed app",
			"正在校验应用包并替换已安装的应用",
		),
		OK: true,
	})
	installed, err := appinstall.Install(ctx, downloaded.Path, plan.Plan.Version, plan.Plan.Target, plan.Plan.Executable)
	if err != nil {
		return s.failFixed("not-applied", s.text("Installing the verified release failed: ", "安装已校验的发布版本失败：")+err.Error())
	}
	s.mu.Lock()
	s.installResult = installed
	s.cfg.Executable = installed.Executable
	s.mu.Unlock()
	s.markFixedApplied()

	undo := func() error {
		if err := installed.Undo(); err != nil {
			return err
		}
		s.mu.Lock()
		s.installResult = nil
		s.mu.Unlock()
		return nil
	}
	ok, detail := s.verifyRepair(ctx)
	if ctx.Err() != nil {
		return s.revertFixed(undo, "cancelled",
			s.text("The installation was cancelled before verification finished.", "安装完成前被取消。"),
			s.text("The previous app was restored.", "已恢复原来的应用。"))
	}
	if !ok {
		return s.revertFixed(undo, "not-applied", detail,
			s.text("The previous app was restored.", "已恢复原来的应用。"))
	}
	previous := installed.PreviousVersion
	summary := fmt.Sprintf(s.text(
		"Installed Cherry Studio %s over %s and verified startup.",
		"已安装 Cherry Studio %s（原版本 %s）并通过启动验证。",
	), installed.Version, previous)
	if s.cfg.Locale == "zh" {
		if previous == "" {
			previous = "缺失"
		}
		summary = fmt.Sprintf("已安装 Cherry Studio %s（原版本 %s）并通过启动验证。", installed.Version, previous)
	} else if previous == "" {
		summary = fmt.Sprintf("Installed Cherry Studio %s and verified startup.", installed.Version)
	}
	s.succeedRepair(summary, s.text("Published release installed and verified", "官方发布版本已安装并通过验证"))
	return nil
}
