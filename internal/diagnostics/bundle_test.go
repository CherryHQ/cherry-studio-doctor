package diagnostics

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/redact"
)

func TestBuildRedactsLocalData(t *testing.T) {
	home := "/Users/alice"
	secret := "sk-livekey0123456789abcd"
	secrets := redact.New()
	secrets.Add(secret)

	input := Input{
		Version:       "0.1.9",
		Locale:        "en",
		Platform:      "darwin",
		Arch:          "arm64",
		Timezone:      "Asia/Shanghai",
		Home:          home,
		UserData:      home + "/Library/Application Support/CherryStudio",
		Database:      home + "/Library/Application Support/CherryStudio/Data/cherrystudio.sqlite",
		SessionDir:    "/tmp/doctor-session",
		LaunchReason:  "Restore failed: failed",
		Outcome:       "failed",
		FailureKind:   "not-applied",
		FailureDetail: "could not read " + home + "/data with " + secret,
		Summary:       "The repair stopped",
		StartedAt:     "2026-12-07T10:00:00Z",
		FinishedAt:    "2026-12-07T10:01:00Z",
		Findings: []model.Finding{{
			Category: "database-corrupt",
			Severity: model.SeverityError,
			Summary:  "Database at " + home + "/data is damaged",
			Evidence: "token " + secret,
		}},
		Activity: []Activity{{
			TS:      "2026-12-07T10:00:01Z",
			Kind:    "error",
			Summary: "failed under " + home,
			OK:      false,
		}},
		Backup: &model.BackupResult{
			Path:   home + "/backup.zip",
			SHA256: strings.Repeat("a", 64),
			Mode:   model.BackupDB,
		},
		Report:  "# Report\n\nUser data: " + home + "/data\nKey: " + secret + "\n",
		Secrets: secrets,
		Now:     time.Date(2026, 12, 7, 10, 2, 0, 0, time.UTC),
	}

	bundle, err := Build(input)
	if err != nil {
		t.Fatal(err)
	}
	if bundle.SHA256 == "" || bundle.Size != int64(len(bundle.Data)) {
		t.Fatalf("bundle metadata = %+v", bundle)
	}

	reader, err := zip.NewReader(bytes.NewReader(bundle.Data), int64(len(bundle.Data)))
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string]string{}
	for _, file := range reader.File {
		handle, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(handle)
		handle.Close()
		if err != nil {
			t.Fatal(err)
		}
		entries[file.Name] = string(data)
	}
	for _, name := range []string{"diagnostics.json", "doctor/report.md", "doctor/findings.json", "doctor/session.json", "doctor/environment.json"} {
		if _, ok := entries[name]; !ok {
			t.Fatalf("missing entry %q in %v", name, mapKeys(entries))
		}
	}
	for name, data := range entries {
		if strings.Contains(data, home) {
			t.Fatalf("%s still contains the home directory", name)
		}
		if strings.Contains(data, secret) {
			t.Fatalf("%s still contains the API key", name)
		}
	}

	var manifest manifest
	if err := json.Unmarshal([]byte(entries["diagnostics.json"]), &manifest); err != nil {
		t.Fatal(err)
	}
	if manifest.SchemaVersion != 2 || manifest.BundleID == "" {
		t.Fatalf("manifest = %+v", manifest)
	}
	if !manifest.Privacy.UploadedAutomatically || manifest.Privacy.PubliclyShareable {
		t.Fatalf("privacy = %+v", manifest.Privacy)
	}
	if !manifest.Selection.IncludeSystemInformation || manifest.Selection.IncludeLogs || manifest.Selection.IncludeChatRecords {
		t.Fatalf("selection = %+v", manifest.Selection)
	}
	if manifest.Scan.Status != "skipped" || len(manifest.Warnings) != 0 {
		t.Fatalf("manifest scan/warnings = %+v", manifest)
	}
	if !strings.Contains(entries["doctor/report.md"], "~") {
		t.Fatal("report should carry the redacted home marker")
	}
	if !strings.Contains(entries["doctor/session.json"], "Restore failed: failed") {
		t.Fatal("session metadata missing the launch reason")
	}
}

func TestBuildFallsBackWhenReportIsMissing(t *testing.T) {
	bundle, err := Build(Input{
		Version:     "0.1.9",
		Outcome:     "failed",
		FailureKind: "rollback-failed",
		Now:         time.Date(2026, 12, 7, 10, 2, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	reader, err := zip.NewReader(bytes.NewReader(bundle.Data), int64(len(bundle.Data)))
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range reader.File {
		if file.Name != "doctor/report.md" {
			continue
		}
		handle, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(handle)
		handle.Close()
		if !strings.Contains(string(data), "rollback-failed") {
			t.Fatalf("fallback report = %q", data)
		}
		return
	}
	t.Fatal("fallback report missing")
}

func mapKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	return keys
}
