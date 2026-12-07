package sqlitex

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	_ "modernc.org/sqlite"

	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
)

type DB struct {
	SQL  *sql.DB
	path string
	temp string
}

func (d *DB) Close() {
	if d.SQL != nil {
		d.SQL.Close()
	}
	if d.temp != "" {
		os.RemoveAll(d.temp)
	}
}

func OpenReadOnly(path string) (*DB, error) {
	dsn := "file:" + (&url.URL{Path: path}).EscapedPath() + "?mode=ro&_pragma=busy_timeout(5000)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return &DB{SQL: db, path: path}, nil
}

// OpenSnapshot first tries a readonly connection. A crashed app can leave a WAL
// that readonly SQLite refuses to replay, so fall back to a private copy.
func OpenSnapshot(path string) (*DB, error) {
	db, err := OpenReadOnly(path)
	if err == nil {
		if err = probe(db.SQL); err == nil {
			return db, nil
		}
		db.Close()
	}
	return openCopy(path)
}

func probe(db *sql.DB) error {
	var count int
	return db.QueryRow("SELECT COUNT(*) AS count FROM sqlite_master").Scan(&count)
}

func openCopy(path string) (*DB, error) {
	dir, err := os.MkdirTemp("", "cherry-doctor-snapshot-")
	if err != nil {
		return nil, err
	}
	target := filepath.Join(dir, filepath.Base(path))
	if err := copyFile(path, target); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if _, err := os.Stat(path + suffix); err == nil {
			if err := copyFile(path+suffix, target+suffix); err != nil {
				os.RemoveAll(dir)
				return nil, err
			}
		}
	}
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: target}).EscapedPath()+"?_pragma=busy_timeout(5000)")
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return &DB{SQL: db, path: target, temp: dir}, nil
}

func OpenReadWrite(path string) (*DB, error) {
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath()+"?_pragma=busy_timeout(5000)")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	return &DB{SQL: db, path: path}, nil
}

// ProbeWrite reports whether another connection currently holds a write lock.
// The transaction is rolled back immediately; no statement is committed.
func ProbeWrite(path string) (bool, error) {
	db, err := sql.Open("sqlite", "file:"+(&url.URL{Path: path}).EscapedPath()+"?_pragma=busy_timeout(0)")
	if err != nil {
		return false, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if _, err := db.Exec("BEGIN IMMEDIATE"); err != nil {
		if isBusy(err) {
			return true, nil
		}
		return false, err
	}
	_, _ = db.Exec("ROLLBACK")
	return false, nil
}

// IsBusy reports whether err is SQLite's busy/locked error.
func IsBusy(err error) bool {
	return err != nil && isBusy(err)
}

func isBusy(err error) bool {
	text := strings.ToLower(err.Error())
	return strings.Contains(text, "database is locked") || strings.Contains(text, "database is busy")
}

func CopyFile(src, dst string) error {
	return copyFile(src, dst)
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func QuickCheck(db *sql.DB) string {
	rows, err := db.Query("PRAGMA quick_check")
	if err != nil {
		return "error: " + err.Error()
	}
	defer rows.Close()
	return joinFirstColumn(rows)
}

func IntegrityCheck(db *sql.DB) string {
	rows, err := db.Query("PRAGMA integrity_check")
	if err != nil {
		return "error: " + err.Error()
	}
	defer rows.Close()
	return joinFirstColumn(rows)
}

func joinFirstColumn(rows *sql.Rows) string {
	var parts []string
	for rows.Next() {
		var value sql.NullString
		if rows.Scan(&value) == nil && value.Valid {
			parts = append(parts, value.String)
		}
	}
	return strings.Join(parts, "; ")
}

func ListTables(db *sql.DB) []string {
	rows, err := db.Query("SELECT name FROM sqlite_master WHERE type = 'table' AND name NOT LIKE 'sqlite_%'")
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var name string
		if rows.Scan(&name) == nil {
			out = append(out, name)
		}
	}
	return out
}

func TableColumns(db *sql.DB, table string) []string {
	rows, err := db.Query("PRAGMA table_xinfo(" + QuoteIdentifier(table) + ")")
	if err != nil {
		return nil
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return nil
	}
	hiddenIndex := -1
	nameIndex := -1
	for index, column := range columns {
		switch column {
		case "hidden":
			hiddenIndex = index
		case "name":
			nameIndex = index
		}
	}
	var out []string
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for index := range values {
			pointers[index] = &values[index]
		}
		if rows.Scan(pointers...) != nil {
			continue
		}
		if hiddenIndex >= 0 && asInt(values[hiddenIndex]) != 0 {
			continue
		}
		if nameIndex >= 0 {
			out = append(out, asString(values[nameIndex]))
		}
	}
	return out
}

func QuoteIdentifier(value string) string {
	return `"` + strings.ReplaceAll(value, `"`, `""`) + `"`
}

func ReadProviders(db *sql.DB) []model.Provider {
	rows, err := db.Query(`SELECT provider_id, preset_provider_id, name, endpoint_configs, api_keys, is_enabled, order_key
		FROM user_provider WHERE is_enabled = 1 ORDER BY order_key`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []model.Provider
	for rows.Next() {
		var providerID, name, endpointRaw, keysRaw string
		var preset sql.NullString
		var enabled int
		var order sql.NullString
		if rows.Scan(&providerID, &preset, &name, &endpointRaw, &keysRaw, &enabled, &order) != nil {
			continue
		}
		provider := model.Provider{ProviderID: providerID, Name: name, IsEnabled: enabled == 1}
		if name == "" {
			provider.Name = providerID
		}
		if preset.Valid {
			value := preset.String
			provider.PresetProviderID = &value
		}
		if order.Valid {
			value := order.String
			provider.OrderKey = &value
		}
		provider.EndpointConfigs = parseEndpoints(endpointRaw)
		provider.APIKeys = parseKeys(keysRaw)
		out = append(out, provider)
	}
	return out
}

func ReadModels(db *sql.DB) []model.Model {
	rows, err := db.Query(`SELECT id, provider_id, model_id, name, capabilities, context_window, pricing, preset_model_id, order_key
		FROM user_model WHERE is_enabled = 1 ORDER BY order_key`)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []model.Model
	for rows.Next() {
		var id, providerID, modelID, capabilitiesRaw string
		var name, pricingRaw, presetModel, order sql.NullString
		var contextWindow sql.NullInt64
		if rows.Scan(&id, &providerID, &modelID, &name, &capabilitiesRaw, &contextWindow, &pricingRaw, &presetModel, &order) != nil {
			continue
		}
		entry := model.Model{ID: id, ProviderID: providerID, ModelID: modelID, IsUserAdded: !presetModel.Valid}
		if name.Valid {
			value := name.String
			entry.Name = &value
		}
		if contextWindow.Valid {
			value := contextWindow.Int64
			entry.ContextWindow = &value
		}
		if order.Valid {
			value := order.String
			entry.OrderKey = &value
		}
		if capabilitiesRaw != "" {
			_ = json.Unmarshal([]byte(capabilitiesRaw), &entry.Capabilities)
		}
		if pricingRaw.Valid && pricingRaw.String != "" {
			var pricing model.Pricing
			if json.Unmarshal([]byte(pricingRaw.String), &pricing) == nil {
				entry.Pricing = &pricing
			}
		}
		out = append(out, entry)
	}
	return out
}

func ReadDefaultModelID(db *sql.DB) string {
	var raw string
	err := db.QueryRow("SELECT value FROM preference WHERE key = 'chat.default_model_id'").Scan(&raw)
	if err != nil {
		return ""
	}
	var value string
	if json.Unmarshal([]byte(raw), &value) == nil {
		return value
	}
	return ""
}

func parseEndpoints(raw string) map[string]model.EndpointConfig {
	out := map[string]model.EndpointConfig{}
	if raw == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

func parseKeys(raw string) []model.APIKey {
	var out []model.APIKey
	if raw == "" {
		return out
	}
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

func SQLString(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func asString(value any) string {
	switch typed := value.(type) {
	case string:
		return typed
	case []byte:
		return string(typed)
	case nil:
		return ""
	default:
		return fmt.Sprintf("%v", typed)
	}
}

func asInt(value any) int {
	switch typed := value.(type) {
	case int64:
		return int(typed)
	case int:
		return typed
	case float64:
		return int(typed)
	case []byte:
		return len(typed)
	case string:
		var out int
		fmt.Sscanf(typed, "%d", &out)
		return out
	default:
		return 0
	}
}

var ErrNoRows = sql.ErrNoRows
var ErrClosed = sql.ErrConnDone

func RowCount(db *sql.DB, query string) (int64, error) {
	var count int64
	if err := db.QueryRow(query).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

func VacuumInto(db *sql.DB, target string) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	_ = os.Remove(target)
	_, err := db.Exec("VACUUM INTO " + SQLString(target))
	if err != nil {
		return fmt.Errorf("vacuum into: %w", err)
	}
	return nil
}

func IsNoSuchTable(err error) bool {
	return err != nil && strings.Contains(strings.ToLower(err.Error()), "no such table")
}

var ErrUnsupported = errors.New("unsupported")
