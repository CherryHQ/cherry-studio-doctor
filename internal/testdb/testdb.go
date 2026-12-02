package testdb

import (
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

type Options struct {
	BaseURL    string
	APIKey     string
	ModelID    string
	Default    string
	Migrations int
	Provider   string
}

func Create(t *testing.T, options Options) string {
	t.Helper()
	if options.Provider == "" {
		options.Provider = "test-provider"
	}
	if options.ModelID == "" {
		options.ModelID = "test-model"
	}
	if options.APIKey == "" {
		options.APIKey = "sk-test-key-1234567890"
	}
	path := filepath.Join(t.TempDir(), "Data", "cherrystudio.sqlite")
	if err := Ensure(path, options); err != nil {
		t.Fatalf("seed database: %v", err)
	}
	return path
}

func Ensure(path string, options Options) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		return err
	}
	defer db.Close()
	if err := migrate(db); err != nil {
		return err
	}
	endpoints, _ := json.Marshal(map[string]any{
		"openai-chat-completions": map[string]any{"baseUrl": options.BaseURL},
	})
	keys, _ := json.Marshal([]map[string]any{{"id": "key-1", "key": options.APIKey, "isEnabled": true}})
	if _, err := db.Exec(
		`INSERT INTO user_provider (provider_id, preset_provider_id, name, endpoint_configs, api_keys, is_enabled, order_key)
		 VALUES (?, NULL, ?, ?, ?, 1, '1')`,
		options.Provider, "Test Provider", string(endpoints), string(keys),
	); err != nil {
		return err
	}
	capabilities, _ := json.Marshal([]string{"function-call", "reasoning"})
	pricing, _ := json.Marshal(map[string]any{
		"input":  map[string]any{"price": 1.0},
		"output": map[string]any{"price": 2.0},
	})
	if _, err := db.Exec(
		`INSERT INTO user_model (id, provider_id, model_id, name, capabilities, context_window, pricing, preset_model_id, is_enabled, order_key)
		 VALUES ('row-1', ?, ?, 'Test Model', ?, 128000, ?, 'preset-1', 1, '1')`,
		options.Provider, options.ModelID, string(capabilities), string(pricing),
	); err != nil {
		return err
	}
	defaultModel := options.Default
	if defaultModel == "" {
		defaultModel = options.Provider + "::" + options.ModelID
	}
	encoded, _ := json.Marshal(defaultModel)
	if _, err := db.Exec(`INSERT INTO preference (key, value) VALUES ('chat.default_model_id', ?)`, string(encoded)); err != nil {
		return err
	}
	for index := 1; index <= options.Migrations; index++ {
		if _, err := db.Exec(`INSERT INTO __drizzle_migrations (id, hash, created_at) VALUES (?, ?, 0)`, index, "hash"); err != nil {
			return err
		}
	}
	return nil
}

func migrate(db *sql.DB) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS preference (key TEXT PRIMARY KEY, value TEXT)`,
		`CREATE TABLE IF NOT EXISTS user_provider (
			provider_id TEXT PRIMARY KEY,
			preset_provider_id TEXT,
			name TEXT,
			endpoint_configs TEXT,
			api_keys TEXT,
			is_enabled INTEGER,
			order_key TEXT
		)`,
		`CREATE TABLE IF NOT EXISTS user_model (
			id TEXT PRIMARY KEY,
			provider_id TEXT,
			model_id TEXT,
			name TEXT,
			capabilities TEXT,
			context_window INTEGER,
			pricing TEXT,
			preset_model_id TEXT,
			is_enabled INTEGER,
			order_key TEXT
		)`,
		`CREATE TABLE IF NOT EXISTS __drizzle_migrations (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			hash TEXT NOT NULL,
			created_at NUMERIC
		)`,
		`CREATE TABLE IF NOT EXISTS topic (id TEXT PRIMARY KEY, name TEXT)`,
	}
	for _, statement := range statements {
		if _, err := db.Exec(statement); err != nil {
			return err
		}
	}
	return nil
}
