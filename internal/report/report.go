package report

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/providers"
	"github.com/CherryHQ/cherry-studio-doctor/internal/redact"
)

type Input struct {
	UserData         string
	DBPath           string
	Findings         []model.Finding
	Candidate        *model.Candidate
	Attempts         []providers.Attempt
	Backup           *model.BackupResult
	Actions          []string
	Outcome          string
	RollbackLocation string
	Locale           string
}

func Write(sessionDir string, input Input, secrets *redact.Secrets) (string, error) {
	if err := os.MkdirAll(sessionDir, 0o700); err != nil {
		return "", err
	}
	stamp := model.Stamp()
	file := filepath.Join(sessionDir, "report-"+stamp+".md")
	var lines []string
	lines = append(lines, "# Cherry Studio Doctor report", "")
	lines = append(lines, "- Date: "+time.Now().UTC().Format(time.RFC3339))
	lines = append(lines, "- User data: "+input.UserData)
	lines = append(lines, "- Database: "+input.DBPath)
	lines = append(lines, "- Outcome: "+input.Outcome)
	if input.RollbackLocation != "" {
		lines = append(lines, "- Rollback location: "+input.RollbackLocation)
	}
	lines = append(lines, "", "## Findings", "")
	for _, finding := range input.Findings {
		evidence := ""
		if finding.Evidence != "" {
			evidence = " (" + finding.Evidence + ")"
		}
		lines = append(lines, fmt.Sprintf("- [%s] %s: %s%s", finding.Severity, finding.Category, finding.Summary, evidence))
	}
	lines = append(lines, "", "## Model", "")
	if input.Candidate != nil {
		lines = append(lines, fmt.Sprintf("- Used: %s::%s (%s)", input.Candidate.ProviderID, input.Candidate.ModelID, input.Candidate.DisplayName))
	} else {
		lines = append(lines, "- No model used")
	}
	for _, attempt := range input.Attempts {
		state := "ok"
		if !attempt.OK {
			state = "failed (" + attempt.Reason + ")"
		}
		lines = append(lines, "- "+attempt.Label+": "+state)
	}
	lines = append(lines, "", "## Backup", "")
	if input.Backup != nil {
		lines = append(lines, "- Archive: "+input.Backup.Path)
		lines = append(lines, "- SHA-256: "+input.Backup.SHA256)
		lines = append(lines, "- Mode: "+string(input.Backup.Mode))
	} else {
		lines = append(lines, "- No backup")
	}
	lines = append(lines, "", "## Actions", "")
	for _, action := range input.Actions {
		lines = append(lines, "- "+action)
	}
	content := strings.Join(lines, "\n") + "\n"
	if secrets != nil {
		content = secrets.Redact(content)
	}
	if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
		return "", err
	}
	return file, nil
}
