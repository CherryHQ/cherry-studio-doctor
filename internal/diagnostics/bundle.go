package diagnostics

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/redact"
)

const (
	maxBundleBytes  = 20 << 20
	sourceLimitByte = 100 << 20
)

// Activity is the redacted step log the UI already shows. Session owns the
// richer type; this copy keeps the diagnostics package independent of it.
type Activity struct {
	TS      string `json:"ts,omitempty"`
	Kind    string `json:"kind,omitempty"`
	Name    string `json:"name,omitempty"`
	Summary string `json:"summary,omitempty"`
	OK      bool   `json:"ok"`
}

type Input struct {
	Version       string
	Locale        string
	Platform      string
	Arch          string
	Timezone      string
	Home          string
	UserData      string
	Database      string
	SessionDir    string
	LaunchReason  string
	Outcome       string
	FailureKind   string
	FailureDetail string
	Summary       string
	StartedAt     string
	FinishedAt    string
	Findings      []model.Finding
	Activity      []Activity
	Backup        *model.BackupResult
	Report        string
	Secrets       *redact.Secrets
	Now           time.Time
}

type Bundle struct {
	Data      []byte
	SHA256    string
	Size      int64
	FileName  string
	BundleID  string
	CreatedAt time.Time
}

type manifestRange struct {
	From string `json:"from"`
	To   string `json:"to"`
}

type manifestPrivacy struct {
	ContainsUnredactedData bool `json:"containsUnredactedData"`
	PubliclyShareable      bool `json:"publiclyShareable"`
	UploadedAutomatically  bool `json:"uploadedAutomatically"`
}

type manifestSelection struct {
	IncludeChatRecords       bool `json:"includeChatRecords"`
	IncludeLogs              bool `json:"includeLogs"`
	IncludeSystemInformation bool `json:"includeSystemInformation"`
	IncludeTraces            bool `json:"includeTraces"`
	PersistedTracesOnly      bool `json:"persistedTracesOnly"`
}

type manifestSources struct {
	ChatRecords sourceStats `json:"chatRecords"`
	Logs        sourceStats `json:"logs"`
	Traces      sourceStats `json:"traces"`
}

type sourceStats struct {
	Included statsBlock `json:"included"`
	Omitted  statsBlock `json:"omitted"`
}

type statsBlock struct {
	Bytes              int64 `json:"bytes"`
	FileCount          int   `json:"fileCount"`
	MalformedLineCount int   `json:"malformedLineCount"`
}

type manifestSystem struct {
	Application     map[string]any `json:"application"`
	OperatingSystem map[string]any `json:"operatingSystem"`
	Runtime         map[string]any `json:"runtime"`
}

type manifestCrashDumps struct {
	Files      []any  `json:"files"`
	Mode       string `json:"mode"`
	TotalBytes int64  `json:"totalBytes"`
}

type manifestScan struct {
	Status string `json:"status"`
}

type manifest struct {
	SchemaVersion    int                `json:"schemaVersion"`
	BundleID         string             `json:"bundleId"`
	CreatedAt        string             `json:"createdAt"`
	Range            manifestRange      `json:"range"`
	Privacy          manifestPrivacy    `json:"privacy"`
	Selection        manifestSelection  `json:"selection"`
	SourceLimitBytes int64              `json:"sourceLimitBytes"`
	System           manifestSystem     `json:"system"`
	CrashDumps       manifestCrashDumps `json:"crashDumps"`
	Scan             manifestScan       `json:"scan"`
	Sources          manifestSources    `json:"sources"`
	Warnings         []string           `json:"warnings"`
}

type environment struct {
	DoctorVersion string `json:"doctorVersion"`
	Locale        string `json:"locale"`
	Platform      string `json:"platform"`
	Arch          string `json:"arch"`
	GoVersion     string `json:"goVersion"`
	Timezone      string `json:"timezone"`
	UserData      string `json:"userData,omitempty"`
	Database      string `json:"database,omitempty"`
	SessionDir    string `json:"sessionDir,omitempty"`
}

type backupView struct {
	Mode      string `json:"mode,omitempty"`
	SHA256    string `json:"sha256,omitempty"`
	Size      int64  `json:"size,omitempty"`
	CreatedAt string `json:"createdAt,omitempty"`
	Path      string `json:"path,omitempty"`
}

type sessionView struct {
	Outcome       string      `json:"outcome,omitempty"`
	FailureKind   string      `json:"failureKind,omitempty"`
	FailureDetail string      `json:"failureDetail,omitempty"`
	Summary       string      `json:"summary,omitempty"`
	LaunchReason  string      `json:"launchReason,omitempty"`
	StartedAt     string      `json:"startedAt,omitempty"`
	FinishedAt    string      `json:"finishedAt,omitempty"`
	Activity      []Activity  `json:"activity,omitempty"`
	Backup        *backupView `json:"backup,omitempty"`
	ReportFile    string      `json:"reportFile,omitempty"`
}

// Build creates the Doctor-specific archive. The root diagnostics.json mirrors
// the app's upload manifest so the existing signed endpoint can accept it;
// Doctor-only evidence lives under doctor/ and never includes the database.
func Build(input Input) (Bundle, error) {
	now := input.Now
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()
	bundleID, err := newUUID()
	if err != nil {
		return Bundle{}, err
	}
	secrets := input.Secrets
	if secrets == nil {
		secrets = redact.New()
	}
	safe := func(value string) string {
		return secrets.Redact(redactHome(value, input.Home))
	}

	from := parseStamp(input.StartedAt, now.Add(-time.Hour))
	to := parseStamp(input.FinishedAt, now)

	findings := make([]model.Finding, 0, len(input.Findings))
	for _, finding := range input.Findings {
		findings = append(findings, model.Finding{
			Category:  finding.Category,
			Severity:  finding.Severity,
			Summary:   safe(finding.Summary),
			SummaryZH: safe(finding.SummaryZH),
			Evidence:  safe(finding.Evidence),
		})
	}
	activity := make([]Activity, 0, len(input.Activity))
	for _, entry := range input.Activity {
		activity = append(activity, Activity{
			TS:      entry.TS,
			Kind:    entry.Kind,
			Name:    entry.Name,
			Summary: safe(entry.Summary),
			OK:      entry.OK,
		})
	}
	var backup *backupView
	if input.Backup != nil {
		backup = &backupView{
			Mode:      string(input.Backup.Mode),
			SHA256:    input.Backup.SHA256,
			Size:      input.Backup.Size,
			CreatedAt: input.Backup.CreatedAt,
			Path:      safe(input.Backup.Path),
		}
	}
	report := strings.TrimSpace(safe(input.Report))
	if report == "" {
		report = fallbackReport(input, safe)
	}

	manifestData := manifest{
		SchemaVersion: 2,
		BundleID:      bundleID,
		CreatedAt:     now.Format(time.RFC3339),
		Range: manifestRange{
			From: from.Format(time.RFC3339),
			To:   to.Format(time.RFC3339),
		},
		Privacy: manifestPrivacy{
			ContainsUnredactedData: true,
			PubliclyShareable:      false,
			UploadedAutomatically:  true,
		},
		Selection: manifestSelection{
			IncludeSystemInformation: true,
			PersistedTracesOnly:      true,
		},
		SourceLimitBytes: sourceLimitByte,
		System: manifestSystem{
			Application: map[string]any{
				"isPackaged": true,
				"name":       "Cherry Studio Doctor",
				"version":    input.Version,
			},
			OperatingSystem: map[string]any{
				"arch":     input.Arch,
				"locale":   input.Locale,
				"platform": input.Platform,
				"release":  "unknown",
				"timezone": input.Timezone,
			},
			Runtime: map[string]any{"go": runtime.Version()},
		},
		CrashDumps: manifestCrashDumps{Files: []any{}, Mode: "inventory_only"},
		Scan:       manifestScan{Status: "skipped"},
		Warnings:   []string{},
	}

	environmentData := environment{
		DoctorVersion: input.Version,
		Locale:        input.Locale,
		Platform:      input.Platform,
		Arch:          input.Arch,
		GoVersion:     runtime.Version(),
		Timezone:      input.Timezone,
		UserData:      safe(input.UserData),
		Database:      safe(input.Database),
		SessionDir:    safe(input.SessionDir),
	}
	sessionData := sessionView{
		Outcome:       input.Outcome,
		FailureKind:   input.FailureKind,
		FailureDetail: safe(input.FailureDetail),
		Summary:       safe(input.Summary),
		LaunchReason:  safe(input.LaunchReason),
		StartedAt:     input.StartedAt,
		FinishedAt:    input.FinishedAt,
		Activity:      activity,
		Backup:        backup,
		ReportFile:    "doctor/report.md",
	}

	entries := []struct {
		name string
		data any
	}{
		{"diagnostics.json", manifestData},
		{"doctor/environment.json", environmentData},
		{"doctor/findings.json", map[string]any{"findings": findings}},
		{"doctor/session.json", sessionData},
	}
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, entry := range entries {
		encoded, err := json.MarshalIndent(entry.data, "", "  ")
		if err != nil {
			_ = writer.Close()
			return Bundle{}, err
		}
		if err := writeZipFile(writer, entry.name, append(encoded, '\n'), now); err != nil {
			_ = writer.Close()
			return Bundle{}, err
		}
	}
	if err := writeZipFile(writer, "doctor/report.md", []byte(report+"\n"), now); err != nil {
		_ = writer.Close()
		return Bundle{}, err
	}
	if err := writer.Close(); err != nil {
		return Bundle{}, err
	}
	if buffer.Len() > maxBundleBytes {
		return Bundle{}, fmt.Errorf("diagnostics bundle is larger than %d bytes", maxBundleBytes)
	}

	digest := sha256.Sum256(buffer.Bytes())
	stamp := now.Format("20060102-150405")
	return Bundle{
		Data:      buffer.Bytes(),
		SHA256:    hex.EncodeToString(digest[:]),
		Size:      int64(buffer.Len()),
		FileName:  fmt.Sprintf("cherry-studio-doctor-diagnostics-%s-%s.zip", stamp, bundleID),
		BundleID:  bundleID,
		CreatedAt: now,
	}, nil
}

func writeZipFile(writer *zip.Writer, name string, data []byte, modified time.Time) error {
	header := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: modified}
	header.SetMode(0o600)
	file, err := writer.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	return err
}

func fallbackReport(input Input, safe func(string) string) string {
	lines := []string{
		"# Cherry Studio Doctor report",
		"",
		"- Date: " + time.Now().UTC().Format(time.RFC3339),
		"- Doctor: " + input.Version,
		"- Outcome: " + input.Outcome,
	}
	if input.FailureKind != "" {
		lines = append(lines, "- Failure: "+input.FailureKind)
	}
	if input.FailureDetail != "" {
		lines = append(lines, "- Detail: "+safe(input.FailureDetail))
	}
	return strings.Join(lines, "\n")
}

func parseStamp(value string, fallback time.Time) time.Time {
	if value == "" {
		return fallback
	}
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return fallback
	}
	return parsed
}

func redactHome(text, home string) string {
	home = strings.TrimRight(home, string(filepath.Separator))
	if home == "" {
		return text
	}
	variants := []string{home}
	if strings.Contains(home, `\`) {
		variants = append(variants, strings.ReplaceAll(home, `\`, `\\`))
	}
	if filepath.Separator != '/' {
		variants = append(variants, filepath.ToSlash(home))
	}
	for _, variant := range variants {
		text = strings.ReplaceAll(text, variant, "~")
	}
	return text
}

// ReadReport loads the local report so Build can embed it without following a
// path the caller did not already resolve.
func ReadReport(path string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(data)
}
