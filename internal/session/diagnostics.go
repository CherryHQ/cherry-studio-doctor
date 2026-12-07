package session

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"time"

	"github.com/CherryHQ/cherry-studio-doctor/internal/diagnostics"
)

// ErrConsentRequired keeps the upload endpoint honest even if the UI is
// bypassed: no consent flag, no transfer.
var (
	ErrConsentRequired   = errors.New("diagnostics upload requires explicit consent")
	ErrUploadUnavailable = errors.New("diagnostics upload is not available for this repair")
	ErrUploadBusy        = errors.New("a diagnostics upload is already running")
)

func (s *Session) diagnosticsViewLocked() *DiagnosticsView {
	available := s.uploadAvailableLocked()
	if !available && s.uploadStatus == "" {
		return nil
	}
	return &DiagnosticsView{
		Available: available,
		Status:    s.uploadStatus,
		Error:     s.uploadError,
		ReportID:  s.uploadReportID,
		ReportURL: s.uploadReportURL,
	}
}

func (s *Session) uploadAvailableLocked() bool {
	if s.uploadClient == nil || !s.uploadClient.Configured() {
		return false
	}
	if s.reportPath == "" || s.failureKind == "cancelled" {
		return false
	}
	return s.phase == PhaseFailed || s.phase == PhaseRolledBack
}

// UploadDiagnostics sends the Doctor-specific archive after the user consents.
// It never falls back to uploading silently; a missing secret leaves the
// feature unavailable instead of failing a repair.
func (s *Session) UploadDiagnostics(consent bool) (diagnostics.Result, error) {
	if !consent {
		return diagnostics.Result{}, ErrConsentRequired
	}
	if !s.uploadMu.TryLock() {
		return diagnostics.Result{}, errors.New("a diagnostics upload is already running")
	}
	defer s.uploadMu.Unlock()

	s.mu.Lock()
	if !s.uploadAvailableLocked() {
		s.mu.Unlock()
		return diagnostics.Result{}, ErrUploadUnavailable
	}
	client := s.uploadClient
	reportPath := s.reportPath
	input := diagnostics.Input{
		Version:       s.cfg.Version,
		Locale:        s.cfg.Locale,
		Platform:      string(s.cfg.Platform),
		Arch:          runtime.GOARCH,
		Timezone:      time.Now().Location().String(),
		Home:          s.cfg.Home,
		UserData:      s.userData,
		Database:      s.dbPath,
		SessionDir:    s.cfg.SessionDir,
		LaunchReason:  s.cfg.LaunchReason,
		Outcome:       s.outcome,
		FailureKind:   s.failureKind,
		FailureDetail: s.failureDetail,
		Summary:       s.summary,
		StartedAt:     s.startedAt,
		FinishedAt:    s.finishedAt,
		Secrets:       s.secrets,
	}
	input.Findings = append(input.Findings, s.findings...)
	for _, entry := range s.activity {
		input.Activity = append(input.Activity, diagnostics.Activity{
			TS:      entry.TS,
			Kind:    entry.Kind,
			Name:    entry.Name,
			Summary: entry.Summary,
			OK:      entry.OK,
		})
	}
	if s.backup != nil {
		backup := *s.backup
		input.Backup = &backup
	}
	s.uploadStatus = "uploading"
	s.uploadError = ""
	s.mu.Unlock()
	s.emit()

	input.Report = diagnostics.ReadReport(reportPath)
	bundle, err := diagnostics.Build(input)
	if err != nil {
		return diagnostics.Result{}, s.recordUploadFailure(reportPath, err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	result, err := client.Upload(
		ctx,
		bundle.Data,
		bundle.FileName,
		uploadDescription(s.cfg.Version, input.FailureKind),
	)
	if err != nil {
		return diagnostics.Result{}, s.recordUploadFailure(reportPath, err)
	}

	s.mu.Lock()
	if s.reportPath != reportPath || s.uploadStatus != "uploading" {
		s.mu.Unlock()
		return result, errors.New("the repair run changed before the upload finished")
	}
	s.uploadStatus = "uploaded"
	s.uploadError = ""
	s.uploadReportID = result.ReportID
	s.uploadReportURL = result.ReportURL
	s.mu.Unlock()
	s.emit()
	return result, nil
}

func (s *Session) recordUploadFailure(reportPath string, err error) error {
	message := s.uploadErrorMessage(err)
	s.mu.Lock()
	if s.reportPath == reportPath && s.uploadStatus == "uploading" {
		s.uploadStatus = "failed"
		s.uploadError = message
	}
	s.mu.Unlock()
	s.emit()
	return errors.New(message)
}

func (s *Session) uploadErrorMessage(err error) string {
	var detail *diagnostics.Error
	if !errors.As(err, &detail) {
		return s.text("Upload failed: ", "上传失败：") + err.Error()
	}
	switch detail.Kind {
	case diagnostics.KindInvalidArchive:
		return s.text(
			"The diagnostic service could not read this bundle. You can still download the local report.",
			"诊断服务无法识别这个诊断包，你仍可下载本地报告。",
		)
	case diagnostics.KindAuthentication:
		return s.text(
			"This build's upload credentials were rejected. Download the local report instead.",
			"此版本的上传凭据被拒绝，请改为下载本地报告。",
		)
	case diagnostics.KindArchiveTooLarge:
		return s.text(
			"The diagnostics bundle is too large to upload. Download the local report instead.",
			"诊断包过大，无法上传，请改为下载本地报告。",
		)
	case diagnostics.KindRateLimited:
		return s.text("Uploads are temporarily limited. Try again later.", "上传暂时受限，请稍后再试。")
	case diagnostics.KindServiceUnavailable:
		return s.text("The diagnostic service is unavailable. Try again later.", "诊断服务暂不可用，请稍后再试。")
	case diagnostics.KindRejected:
		return s.text(
			"The diagnostic service rejected this upload. You can still download the local report.",
			"诊断服务拒绝了此次上传，你仍可下载本地报告。",
		)
	case diagnostics.KindUnknown:
		return s.text(
			"The upload may not have finished. Check your network and try again; a retry can create a duplicate report.",
			"上传可能未完成，请检查网络后重试；重试可能产生重复报告。",
		)
	}
	return s.text("Upload failed: ", "上传失败：") + detail.Detail
}

func uploadDescription(version, kind string) string {
	if version == "" {
		version = "unknown"
	}
	if kind == "" {
		kind = "repair failed"
	}
	description := fmt.Sprintf("Cherry Studio Doctor %s could not repair the local data (%s).", version, kind)
	if len(description) > 2000 {
		return description[:2000]
	}
	return description
}
