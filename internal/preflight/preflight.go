package preflight

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/sqlitex"
)

const headBytes = 64 * 1024

func Fingerprint(dbPath string) (*model.Fingerprint, error) {
	stat, err := os.Stat(dbPath)
	if err != nil {
		return nil, err
	}
	size := stat.Size()
	limit := int64(headBytes)
	if size < limit {
		limit = size
	}
	buffer := make([]byte, limit)
	if limit > 0 {
		file, err := os.Open(dbPath)
		if err != nil {
			return nil, err
		}
		_, err = file.Read(buffer)
		file.Close()
		if err != nil {
			return nil, err
		}
	}
	sum := sha256.Sum256(buffer)
	return &model.Fingerprint{Size: size, MtimeMs: stat.ModTime().UnixMilli(), HeadSHA256: hex.EncodeToString(sum[:])}, nil
}

type Result struct {
	Findings []model.Finding
	Missing  bool
}

func Database(dbPath string) Result {
	result := Result{}
	add := func(finding model.Finding) { result.Findings = append(result.Findings, finding) }

	stat, err := os.Stat(dbPath)
	if err != nil {
		result.Missing = true
		add(model.Finding{
			Category:  "database-missing",
			Severity:  model.SeverityError,
			Summary:   "No database found at " + dbPath,
			SummaryZH: "未找到数据库：" + dbPath,
			Evidence:  dbPath,
		})
		return result
	}
	if stat.Size() == 0 {
		add(model.Finding{
			Category:  "database-empty",
			Severity:  model.SeverityError,
			Summary:   "The database file is zero bytes, so migrations cannot run.",
			SummaryZH: "数据库文件为 0 字节，无法执行迁移。",
			Evidence:  dbPath,
		})
	}
	wal := dbPath + "-wal"
	if _, err := os.Stat(wal); err == nil {
		if _, statErr := os.Stat(dbPath); statErr != nil {
			add(model.Finding{
				Category:  "wal-orphan",
				Severity:  model.SeverityWarning,
				Summary:   "A write-ahead log exists without its database file.",
				SummaryZH: "存在 WAL 日志，但对应的数据库文件不存在。",
				Evidence:  wal,
			})
		}
	}
	if stat.Size() == 0 {
		return result
	}

	handle, err := sqlitex.OpenSnapshot(dbPath)
	if err != nil {
		add(model.Finding{
			Category:  "database-unopenable",
			Severity:  model.SeverityError,
			Summary:   "The database file cannot be opened by SQLite.",
			SummaryZH: "SQLite 无法打开数据库文件。",
			Evidence:  err.Error(),
		})
		return result
	}
	defer handle.Close()

	quick := sqlitex.QuickCheck(handle.SQL)
	if quick != "ok" {
		detail := sqlitex.IntegrityCheck(handle.SQL)
		add(model.Finding{
			Category:  "database-corrupt",
			Severity:  model.SeverityError,
			Summary:   "SQLite quick_check failed: " + quick,
			SummaryZH: "SQLite quick_check 未通过：" + quick,
			Evidence:  truncate(detail, 2000),
		})
	} else {
		add(model.Finding{
			Category:  "database-integrity",
			Severity:  model.SeverityInfo,
			Summary:   "SQLite quick_check passed.",
			SummaryZH: "SQLite quick_check 已通过。",
			Evidence:  dbPath,
		})
	}

	if count, err := sqlitex.RowCount(handle.SQL, "SELECT COUNT(*) FROM __drizzle_migrations"); err != nil {
		add(model.Finding{
			Category:  "migration-drift",
			Severity:  model.SeverityWarning,
			Summary:   "The migration table is missing, so the schema may be from an unsupported state.",
			SummaryZH: "迁移表不存在，当前数据库结构可能来自不受支持的状态。",
			Evidence:  "__drizzle_migrations",
		})
	} else {
		add(model.Finding{
			Category:  "migrations",
			Severity:  model.SeverityInfo,
			Summary:   plural(count) + " migration record(s) present.",
			SummaryZH: "已记录 " + plural(count) + " 条迁移。",
			Evidence:  "__drizzle_migrations",
		})
	}
	return result
}

func Journal(userData string) []model.Finding {
	journal := filepath.Join(userData, "Data", "restore-journal.json")
	if _, err := os.Stat(journal); err != nil {
		return nil
	}
	data, err := os.ReadFile(journal)
	if err != nil {
		return nil
	}
	var parsed map[string]any
	if json.Unmarshal(data, &parsed) != nil {
		return []model.Finding{{
			Category:  "restore-journal",
			Severity:  model.SeverityWarning,
			Summary:   "A restore journal exists but cannot be parsed.",
			SummaryZH: "存在恢复记录，但内容无法解析。",
			Evidence:  journal,
		}}
	}
	status := firstString(parsed, "status", "state", "phase")
	if status == "" {
		status = "unknown"
	}
	switch strings.ToLower(status) {
	case "idle", "complete", "completed", "done":
		return nil
	}
	return []model.Finding{{
		Category:  "restore-journal",
		Severity:  model.SeverityWarning,
		Summary:   `A restore journal is present in state "` + status + `".`,
		SummaryZH: `恢复记录当前状态为“` + status + `”。`,
		Evidence:  journal,
	}}
}

var fatalPattern = regexp.MustCompile(`(?i)fatal|uncaught exception|database initialization failed`)

func Logs(logsDir string) []model.Finding {
	entries, err := os.ReadDir(logsDir)
	if err != nil {
		return nil
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".log") || !strings.Contains(name, "error") {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	if len(names) > 3 {
		names = names[len(names)-3:]
	}
	var findings []model.Finding
	for _, name := range names {
		file := filepath.Join(logsDir, name)
		info, err := os.Stat(file)
		if err != nil {
			continue
		}
		offset := info.Size() - 256*1024
		if offset < 0 {
			offset = 0
		}
		data, err := readFrom(file, offset)
		if err != nil {
			continue
		}
		lines := strings.Split(string(data), "\n")
		for index := len(lines) - 1; index >= 0; index-- {
			line := strings.TrimSpace(lines[index])
			if line != "" && fatalPattern.MatchString(line) {
				findings = append(findings, model.Finding{
					Category:  "logs-fatal",
					Severity:  model.SeverityWarning,
					Summary:   "Fatal entry in " + name + ".",
					SummaryZH: name + " 中存在致命错误记录。",
					Evidence:  truncate(line, 500),
				})
				break
			}
		}
	}
	return findings
}

func readFrom(path string, offset int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if _, err := file.Seek(offset, 0); err != nil {
		return nil, err
	}
	reader := bufio.NewReader(file)
	return io.ReadAll(reader)
}

func DataDirectory(userData string) []model.Finding {
	return dataDirectoryPlatform(userData, filepath.Join(userData, "Data"))
}

func firstString(parsed map[string]any, keys ...string) string {
	for _, key := range keys {
		if value, ok := parsed[key].(string); ok {
			return value
		}
	}
	return ""
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit]
}

func plural(value int64) string {
	return itoa(value)
}

func itoa(value int64) string {
	if value == 0 {
		return "0"
	}
	negative := value < 0
	if negative {
		value = -value
	}
	var digits []byte
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	if negative {
		return "-" + string(digits)
	}
	return string(digits)
}
