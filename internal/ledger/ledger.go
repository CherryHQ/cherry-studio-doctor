package ledger

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
)

type State string

const (
	Preflight  State = "preflight"
	Backup     State = "backup"
	Running    State = "running"
	Succeeded  State = "succeeded"
	Failed     State = "failed"
	RolledBack State = "rolled_back"
)

var transitions = map[State][]State{
	Preflight:  {Backup, Failed},
	Backup:     {Running, Failed},
	Running:    {Succeeded, Failed},
	Succeeded:  {RolledBack},
	Failed:     {RolledBack},
	RolledBack: {},
}

type Ledger struct {
	Version     int                `json:"version"`
	State       State              `json:"state"`
	SessionDir  string             `json:"sessionDir"`
	UserData    string             `json:"userDataPath"`
	DBPath      string             `json:"dbPath"`
	BackupMode  model.BackupMode   `json:"backupMode"`
	BackupPath  string             `json:"backupPath,omitempty"`
	BackupSHA   string             `json:"backupSha256,omitempty"`
	Fingerprint *model.Fingerprint `json:"fingerprint,omitempty"`
	Model       *ModelRef          `json:"model,omitempty"`
	AppliedAt   string             `json:"appliedAt,omitempty"`
	UpdatedAt   string             `json:"updatedAt"`
	Error       string             `json:"error,omitempty"`
}

type ModelRef struct {
	ProviderID string `json:"providerId"`
	ModelID    string `json:"modelId"`
}

var ErrInvalidTransition = errors.New("invalid ledger transition")

func Path(sessionDir string) string {
	return filepath.Join(sessionDir, "ledger.json")
}

func Create(sessionDir, userData, dbPath string, mode model.BackupMode, fingerprint *model.Fingerprint) *Ledger {
	return &Ledger{
		Version:     1,
		State:       Preflight,
		SessionDir:  sessionDir,
		UserData:    userData,
		DBPath:      dbPath,
		BackupMode:  mode,
		Fingerprint: fingerprint,
		UpdatedAt:   model.Now(),
	}
}

func (l *Ledger) Transition(next State, patch func(*Ledger)) error {
	allowed := false
	for _, candidate := range transitions[l.State] {
		if candidate == next {
			allowed = true
			break
		}
	}
	if !allowed {
		return fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, l.State, next)
	}
	if patch != nil {
		patch(l)
	}
	l.State = next
	l.UpdatedAt = model.Now()
	return nil
}

func (l *Ledger) Update(patch func(*Ledger)) {
	if patch != nil {
		patch(l)
	}
	l.UpdatedAt = model.Now()
}

func Save(l *Ledger) error {
	file := Path(l.SessionDir)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(l, "", "  ")
	if err != nil {
		return err
	}
	temp := file + ".tmp"
	if err := os.WriteFile(temp, data, 0o600); err != nil {
		return err
	}
	if err := os.Rename(temp, file); err != nil {
		return err
	}
	return os.Chmod(file, 0o600)
}

func Load(sessionDir string) *Ledger {
	data, err := os.ReadFile(Path(sessionDir))
	if err != nil {
		return nil
	}
	var l Ledger
	if json.Unmarshal(data, &l) != nil {
		return nil
	}
	return &l
}

func CanRollback(l *Ledger) bool {
	if l == nil || l.AppliedAt == "" {
		return false
	}
	return l.State == Running || l.State == Failed
}
