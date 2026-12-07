package model

import "time"

type Severity string

const (
	SeverityInfo    Severity = "info"
	SeverityWarning Severity = "warning"
	SeverityError   Severity = "error"
)

type Finding struct {
	Category string   `json:"category"`
	Severity Severity `json:"severity"`
	Summary  string   `json:"summary"`
	// SummaryZH is the Chinese rendering shown by the zh UI. Reports and the
	// CLI keep Summary so their output stays stable.
	SummaryZH string `json:"summaryZh,omitempty"`
	Evidence  string `json:"evidence,omitempty"`
}

type Fingerprint struct {
	Size       int64  `json:"size"`
	MtimeMs    int64  `json:"mtimeMs"`
	HeadSHA256 string `json:"headSha256"`
}

type EndpointConfig struct {
	BaseURL string `json:"baseUrl,omitempty"`
}

type APIKey struct {
	Key       string `json:"key,omitempty"`
	IsEnabled *bool  `json:"isEnabled,omitempty"`
}

type Provider struct {
	ProviderID       string                    `json:"providerId"`
	PresetProviderID *string                   `json:"presetProviderId"`
	Name             string                    `json:"name"`
	EndpointConfigs  map[string]EndpointConfig `json:"endpointConfigs"`
	APIKeys          []APIKey                  `json:"apiKeys"`
	IsEnabled        bool                      `json:"isEnabled"`
	OrderKey         *string                   `json:"orderKey"`
}

type Pricing struct {
	Input struct {
		Price *float64 `json:"price"`
	} `json:"input"`
	Output struct {
		Price *float64 `json:"price"`
	} `json:"output"`
}

type Model struct {
	ID            string   `json:"id"`
	ProviderID    string   `json:"providerId"`
	ModelID       string   `json:"modelId"`
	Name          *string  `json:"name"`
	Capabilities  []string `json:"capabilities"`
	ContextWindow *int64   `json:"contextWindow"`
	Pricing       *Pricing `json:"pricing"`
	IsUserAdded   bool     `json:"isUserAdded"`
	OrderKey      *string  `json:"orderKey"`
}

type Candidate struct {
	ProviderID       string   `json:"providerId"`
	PresetProviderID *string  `json:"presetProviderId,omitempty"`
	ProviderName     string   `json:"providerName"`
	ModelID          string   `json:"modelId"`
	DisplayName      string   `json:"displayName"`
	BaseURL          string   `json:"baseUrl"`
	APIKey           string   `json:"-"`
	Capabilities     []string `json:"capabilities"`
	ContextWindow    *int64   `json:"contextWindow,omitempty"`
	PricePerMillion  *float64 `json:"pricePerMillion,omitempty"`
	IsUserAdded      bool     `json:"isUserAdded"`
	Discovered       bool     `json:"discovered,omitempty"`
}

func (c Candidate) Label() string {
	return c.ProviderID + "::" + c.ModelID
}

type BackupMode string

const (
	BackupFull    BackupMode = "full"
	BackupDB      BackupMode = "db"
	BackupMinimal BackupMode = "minimal"
	// BackupRestore snapshots the parked database and restore journal before a
	// deterministic stranded-restore recovery; it is not a user-selectable mode.
	BackupRestore BackupMode = "restore"
	// BackupJournal copies the database files byte-for-byte before a
	// deterministic journal/WAL recovery; it is not a user-selectable mode.
	BackupJournal BackupMode = "journal"
)

func ParseBackupMode(value string) (BackupMode, bool) {
	switch BackupMode(value) {
	case BackupFull, BackupDB, BackupMinimal:
		return BackupMode(value), true
	}
	return "", false
}

type BackupResult struct {
	Path      string     `json:"path"`
	SHA256    string     `json:"sha256"`
	Size      int64      `json:"size,omitempty"`
	Mode      BackupMode `json:"mode"`
	CreatedAt string     `json:"createdAt"`
}

func Now() string {
	return time.Now().UTC().Format(time.RFC3339Nano)
}

func Stamp() string {
	return time.Now().UTC().Format("2006-01-02T15-04-05.000Z")
}
