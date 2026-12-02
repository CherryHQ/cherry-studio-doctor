package report

import (
	"os"
	"strings"
	"testing"

	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/providers"
	"github.com/CherryHQ/cherry-studio-doctor/internal/redact"
)

func TestWriteIncludesSectionsAndRedactsSecrets(t *testing.T) {
	dir := t.TempDir()
	secrets := redact.New()
	secrets.Add("sk-report-secret-1234567890")
	price := 1.5
	candidate := &model.Candidate{
		ProviderID:      "openai",
		ModelID:         "gpt-test",
		DisplayName:     "GPT Test",
		PricePerMillion: &price,
	}
	path, err := Write(dir, Input{
		UserData: "/tmp/user-data",
		DBPath:   "/tmp/user-data/Data/cherrystudio.sqlite",
		Findings: []model.Finding{{
			Category: "database-corrupt",
			Severity: model.SeverityError,
			Summary:  "integrity check failed",
			Evidence: "row 4: key sk-report-secret-1234567890",
		}},
		Candidate: candidate,
		Attempts: []providers.Attempt{
			{Label: "openai::gpt-test", OK: true},
			{Label: "openai::broken", Reason: "HTTP 500"},
		},
		Backup: &model.BackupResult{
			Path:   "/tmp/backup.tar.gz",
			SHA256: "abcdef",
			Mode:   model.BackupDB,
		},
		Actions: []string{"Started repair with sk-report-secret-1234567890"},
		Outcome: "succeeded",
	}, secrets)
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("report mode = %o", info.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, expected := range []string{
		"# Cherry Studio Doctor report",
		"## Findings",
		"[error] database-corrupt: integrity check failed",
		"- Used: openai::gpt-test (GPT Test)",
		"- openai::broken: failed (HTTP 500)",
		"- Archive: /tmp/backup.tar.gz",
		"- Mode: db",
		"- Outcome: succeeded",
	} {
		if !strings.Contains(text, expected) {
			t.Fatalf("report missing %q:\n%s", expected, text)
		}
	}
	if strings.Contains(text, "sk-report-secret-1234567890") {
		t.Fatal("report leaked a secret")
	}
}

func TestWriteWithoutModelOrBackup(t *testing.T) {
	path, err := Write(t.TempDir(), Input{
		UserData:         "/tmp/user-data",
		DBPath:           "/tmp/db",
		Outcome:          "rollback",
		RollbackLocation: "/tmp/quarantine",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(data)
	for _, expected := range []string{"- No model used", "- No backup", "- Rollback location: /tmp/quarantine"} {
		if !strings.Contains(text, expected) {
			t.Fatalf("report missing %q:\n%s", expected, text)
		}
	}
}
