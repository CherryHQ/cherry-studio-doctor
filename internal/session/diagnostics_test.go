package session

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/CherryHQ/cherry-studio-doctor/internal/diagnostics"
	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/paths"
)

func failedDiagnosticsSession(t *testing.T, endpoint string) (*Session, string) {
	t.Helper()
	root := t.TempDir()
	session, err := New(Config{
		Platform:   paths.Darwin,
		Home:       root,
		Env:        map[string]string{},
		SessionDir: filepath.Join(root, "doctor-session"),
		Locale:     "en",
		Version:    "0.1.9",
	})
	if err != nil {
		t.Fatal(err)
	}
	session.uploadClient = diagnostics.NewClient(endpoint, "base.secret")
	reportPath := filepath.Join(root, "doctor-session", "report.md")
	if err := os.WriteFile(reportPath, []byte("# Report\nUser data: "+root+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	session.mu.Lock()
	session.userData = filepath.Join(root, "user-data")
	session.dbPath = filepath.Join(session.userData, "Data", "cherrystudio.sqlite")
	session.phase = PhaseFailed
	session.failureKind = "not-applied"
	session.failureDetail = "the repair did not apply"
	session.outcome = "failed"
	session.reportPath = reportPath
	session.startedAt = model.Now()
	session.findings = []model.Finding{{
		Category: "database-corrupt",
		Severity: model.SeverityError,
		Summary:  "The database is damaged",
	}}
	session.backup = &model.BackupResult{
		Path:   filepath.Join(root, "backup.zip"),
		SHA256: strings.Repeat("a", 64),
		Mode:   model.BackupDB,
	}
	session.mu.Unlock()
	return session, reportPath
}

func TestUploadRequiresConsent(t *testing.T) {
	var hits int32
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		atomic.AddInt32(&hits, 1)
		writer.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	session, _ := failedDiagnosticsSession(t, server.URL)

	if _, err := session.UploadDiagnostics(false); !errors.Is(err, ErrConsentRequired) {
		t.Fatalf("error = %v", err)
	}
	if atomic.LoadInt32(&hits) != 0 {
		t.Fatal("upload ran without consent")
	}
}

func TestUploadRejectsAConcurrentRunAsBusy(t *testing.T) {
	session, _ := failedDiagnosticsSession(t, "http://127.0.0.1:1")
	session.uploadMu.Lock()
	defer session.uploadMu.Unlock()

	if _, err := session.UploadDiagnostics(true); !errors.Is(err, ErrUploadBusy) {
		t.Fatalf("error = %v", err)
	}
}

func TestUploadIsUnavailableWithoutASecret(t *testing.T) {
	session, _ := failedDiagnosticsSession(t, "http://127.0.0.1:1")
	session.uploadClient = diagnostics.DefaultClient()
	if session.Snapshot().Upload != nil {
		t.Fatal("upload card should be hidden when the build has no secret")
	}
	if _, err := session.UploadDiagnostics(true); !errors.Is(err, ErrUploadUnavailable) {
		t.Fatalf("error = %v", err)
	}
}

func TestUploadSendsRedactedDoctorBundle(t *testing.T) {
	root := ""
	secret := "sk-sessionkey0123456789abcd"
	var manifest map[string]any
	var entries []string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if err := request.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("parse form: %v", err)
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		file, _, err := request.FormFile("file")
		if err != nil {
			t.Errorf("form file: %v", err)
			writer.WriteHeader(http.StatusBadRequest)
			return
		}
		defer file.Close()
		data, _ := io.ReadAll(file)
		reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Errorf("zip: %v", err)
		} else {
			for _, entry := range reader.File {
				entries = append(entries, entry.Name)
				if entry.Name == "diagnostics.json" {
					handle, _ := entry.Open()
					payload, _ := io.ReadAll(handle)
					handle.Close()
					_ = json.Unmarshal(payload, &manifest)
				}
				if entry.Name == "doctor/report.md" || entry.Name == "doctor/session.json" || entry.Name == "doctor/environment.json" {
					handle, _ := entry.Open()
					payload, _ := io.ReadAll(handle)
					handle.Close()
					if strings.Contains(string(payload), root) || strings.Contains(string(payload), secret) {
						t.Errorf("%s was not redacted", entry.Name)
					}
				}
			}
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]string{
			"id":         "report-456",
			"status":     "pending",
			"created_at": "2026-12-07T10:00:00Z",
		})
	}))
	defer server.Close()

	session, reportPath := failedDiagnosticsSession(t, server.URL)
	root = session.cfg.Home
	session.secrets.Add(secret)
	if err := os.WriteFile(reportPath, []byte("# Report\nUser data: "+root+"\nKey: "+secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	result, err := session.UploadDiagnostics(true)
	if err != nil {
		t.Fatal(err)
	}
	if result.ReportID != "report-456" || result.ReportURL != server.URL+"/report-456" {
		t.Fatalf("result = %+v", result)
	}
	if manifest["schemaVersion"] != float64(2) {
		t.Fatalf("manifest = %+v", manifest)
	}
	joined := strings.Join(entries, ",")
	for _, name := range []string{"diagnostics.json", "doctor/report.md", "doctor/findings.json", "doctor/session.json", "doctor/environment.json"} {
		if !strings.Contains(joined, name) {
			t.Fatalf("bundle entries = %v", entries)
		}
	}
	upload := session.Snapshot().Upload
	if upload == nil || upload.Status != "uploaded" || upload.ReportID != "report-456" || upload.ReportURL == "" {
		t.Fatalf("upload view = %+v", upload)
	}
}

func TestUploadRecordsFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusInternalServerError)
		_, _ = writer.Write([]byte(`{"error":"boom"}`))
	}))
	defer server.Close()
	session, _ := failedDiagnosticsSession(t, server.URL)

	if _, err := session.UploadDiagnostics(true); err == nil {
		t.Fatal("expected an upload error")
	}
	upload := session.Snapshot().Upload
	if upload == nil || upload.Status != "failed" || upload.Error == "" {
		t.Fatalf("upload view = %+v", upload)
	}
}
