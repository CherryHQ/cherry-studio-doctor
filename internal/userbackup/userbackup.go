// Package userbackup inspects a Cherry Studio v7 backup ZIP without writing
// to it or to the live installation. It only validates what a restore would
// use and reports the outcome, so a user can preview a backup while the app
// cannot start.
package userbackup

import (
	"archive/zip"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/CherryHQ/cherry-studio-doctor/internal/migrationchain"
	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/paths"
	"github.com/CherryHQ/cherry-studio-doctor/internal/sqlitex"
)

const (
	BackupVersion = 7
	maxMetadata   = 1 << 20
	maxDatabase   = int64(64) << 30
)

// File is one backup archive found in the configured local backup directory.
type File struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
}

// Discovery is the local backup directory resolved from the app preference.
type Discovery struct {
	Directory string `json:"directory,omitempty"`
	Source    string `json:"source"`
	Files     []File `json:"files"`
	Error     string `json:"error,omitempty"`
}

// Metadata mirrors metadata.json in a v7 backup.
type Metadata struct {
	Version    int       `json:"version"`
	Timestamp  int64     `json:"timestamp"`
	AppName    string    `json:"appName"`
	AppVersion string    `json:"appVersion"`
	Platform   string    `json:"platform"`
	Arch       string    `json:"arch"`
	Resources  Resources `json:"resources"`
}

type Resources struct {
	Database   bool `json:"database"`
	Cache      bool `json:"cache"`
	IndexedDB  bool `json:"indexedDB"`
	LocalStore bool `json:"localStorage"`
	AppClaude  bool `json:"appClaude"`
	Data       bool `json:"data"`
}

// Resource summarizes one top-level archive area in the preview.
type Resource struct {
	Name    string `json:"name"`
	Present bool   `json:"present"`
	Entries int    `json:"entries"`
	Bytes   int64  `json:"bytes"`
}

// ChainView reports how the backup database's migration ledger compares with
// the chain bundled in the installed app.
type ChainView struct {
	Checked    bool   `json:"checked"`
	Status     string `json:"status"`
	Applied    int    `json:"applied"`
	Bundled    int    `json:"bundled"`
	Repairable bool   `json:"repairable,omitempty"`
	Detail     string `json:"detail,omitempty"`
}

// DatabaseView summarizes the SQLite file inside the backup.
type DatabaseView struct {
	Entry      string    `json:"entry"`
	Size       int64     `json:"size"`
	QuickCheck string    `json:"quickCheck"`
	Migrations int       `json:"migrations"`
	Topics     *int64    `json:"topics,omitempty"`
	Messages   *int64    `json:"messages,omitempty"`
	Chain      ChainView `json:"chain"`
}

// CurrentView describes the live installation the backup would replace.
type CurrentView struct {
	DBPath     string `json:"dbPath"`
	Exists     bool   `json:"exists"`
	Size       int64  `json:"size,omitempty"`
	Modified   string `json:"modified,omitempty"`
	Migrations int    `json:"migrations,omitempty"`
}

// Report is the read-only result shown by the CLI and the preview dialog.
type Report struct {
	Path         string          `json:"path"`
	Name         string          `json:"name"`
	FileSize     int64           `json:"fileSize"`
	Modified     string          `json:"modified"`
	Metadata     *Metadata       `json:"metadata,omitempty"`
	Format       string          `json:"format"`
	Entries      int             `json:"entries"`
	Uncompressed int64           `json:"uncompressed"`
	Resources    []Resource      `json:"resources"`
	Database     *DatabaseView   `json:"database,omitempty"`
	Current      *CurrentView    `json:"current,omitempty"`
	Blockers     []model.Finding `json:"blockers"`
	Warnings     []model.Finding `json:"warnings"`
	Restorable   bool            `json:"restorable"`
	CheckedAt    string          `json:"checkedAt"`
}

// Options controls the comparison with the installed app.
type Options struct {
	UserData   string
	Platform   paths.Platform
	Executable string
	Migrations string
}

// Discover reads data.backup.local.dir from the live preference table and
// lists the ZIP files directly inside it. The live database is opened
// read-only; a missing or unreadable database only disables discovery.
func Discover(userData string) Discovery {
	result := Discovery{Source: "preference", Files: []File{}}
	if userData == "" {
		result.Error = "the user data directory is unknown"
		return result
	}
	dbPath := paths.Database(userData)
	if _, err := os.Stat(dbPath); err != nil {
		dbPath = filepath.Join(userData, "cherrystudio.sqlite")
	}
	handle, err := sqlitex.OpenSnapshot(dbPath)
	if err != nil {
		result.Error = "could not read the local backup preference"
		return result
	}
	directory := readBackupDirectory(handle.SQL)
	handle.Close()
	if directory == "" {
		result.Error = "no local backup directory is configured"
		return result
	}
	directory = expandHome(directory)
	result.Directory = directory
	files, err := listZIPs(directory)
	if err != nil {
		result.Error = err.Error()
		return result
	}
	result.Files = files
	return result
}

func readBackupDirectory(db *sql.DB) string {
	rows, err := db.Query("SELECT value FROM preference WHERE key = ?", "data.backup.local.dir")
	if err != nil {
		return ""
	}
	defer rows.Close()
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) != nil {
			continue
		}
		var value string
		if json.Unmarshal([]byte(raw), &value) == nil && strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func expandHome(value string) string {
	if value == "~" || strings.HasPrefix(value, "~/") || strings.HasPrefix(value, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			return filepath.Join(home, value[1:])
		}
	}
	return value
}

func listZIPs(directory string) ([]File, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, fmt.Errorf("local backup directory is unavailable: %w", err)
	}
	var files []File
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".zip") {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		files = append(files, File{
			Path:     filepath.Join(directory, entry.Name()),
			Name:     entry.Name(),
			Size:     info.Size(),
			Modified: info.ModTime().UTC().Format(time.RFC3339),
		})
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Modified > files[j].Modified })
	return files, nil
}

// Inspect validates one backup archive. It extracts only the database to a
// private temporary directory and never opens a live file for writing.
func Inspect(archivePath string, options Options) (*Report, error) {
	info, err := os.Lstat(archivePath)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("backup is not a regular file")
	}
	reader, err := zip.OpenReader(archivePath)
	if err != nil {
		return nil, fmt.Errorf("backup is not a readable ZIP archive: %w", err)
	}
	defer reader.Close()

	index := buildIndex(reader.File)
	report := &Report{
		Path:      archivePath,
		Name:      filepath.Base(archivePath),
		FileSize:  info.Size(),
		Modified:  info.ModTime().UTC().Format(time.RFC3339),
		Format:    "unknown",
		Entries:   index.entries,
		Resources: index.resources(),
		CheckedAt: model.Now(),
	}
	report.Metadata = readMetadata(index)
	report.Uncompressed = index.uncompressed

	if report.Metadata != nil {
		validateMetadata(report.Metadata, report)
		validateResources(index, report)
		report.Format = formatOf(report.Metadata.Resources)
	} else {
		report.Blockers = append(report.Blockers, finding("backup-metadata", model.SeverityError,
			"This ZIP has no valid metadata.json, so Cherry Studio cannot restore it.",
			"这个 ZIP 没有有效的 metadata.json，Cherry Studio 无法从中恢复。"))
	}

	dbEntry := index.databaseEntry()
	if dbEntry == nil {
		report.Blockers = append(report.Blockers, finding("backup-database", model.SeverityError,
			"The backup does not contain Data/cherrystudio.sqlite.",
			"备份中不包含 Data/cherrystudio.sqlite。"))
	} else {
		report.Database = inspectDatabase(dbEntry, options, report)
	}

	report.Current = inspectCurrent(options, report)
	if report.Metadata != nil {
		comparePlatform(report.Metadata, options.Platform, report)
		compareAge(report.Metadata, report)
	}
	report.Restorable = len(report.Blockers) == 0
	return report, nil
}

type index struct {
	files        map[string]*zip.File
	entries      int
	uncompressed int64
	unsafe       int
	dirs         map[string]*areaInfo
}

type areaInfo struct {
	entries int
	bytes   int64
}

func buildIndex(files []*zip.File) *index {
	result := &index{files: map[string]*zip.File{}, dirs: map[string]*areaInfo{}}
	for _, file := range files {
		name := normalize(file.Name)
		if name == "" {
			continue
		}
		result.entries++
		result.uncompressed += int64(file.UncompressedSize64)
		if unsafeName(name) {
			result.unsafe++
			continue
		}
		result.files[name] = file
		if file.FileInfo().IsDir() {
			continue
		}
		for parent := path.Dir(name); parent != "." && parent != "/"; parent = path.Dir(parent) {
			area := result.dirs[parent]
			if area == nil {
				area = &areaInfo{}
				result.dirs[parent] = area
			}
			area.entries++
			area.bytes += int64(file.UncompressedSize64)
		}
	}
	return result
}

func normalize(name string) string {
	name = strings.ReplaceAll(name, `\`, "/")
	name = strings.TrimPrefix(name, "./")
	return path.Clean(name)
}

func unsafeName(name string) bool {
	return strings.HasPrefix(name, "/") || name == ".." || strings.HasPrefix(name, "../") || strings.Contains(name, "/../")
}

func (i *index) find(name string) *zip.File {
	if file := i.files[name]; file != nil {
		return file
	}
	for candidate, file := range i.files {
		if strings.EqualFold(candidate, name) {
			return file
		}
	}
	return nil
}

func (i *index) databaseEntry() *zip.File {
	return i.find("Data/cherrystudio.sqlite")
}

func (i *index) resources() []Resource {
	hasData := i.find("Data/cherrystudio.sqlite") != nil || i.dirs["Data"] != nil || i.find("Data") != nil
	hasCache := i.find("cache.json") != nil
	hasIndexedDB := i.dirs["IndexedDB"] != nil || i.find("IndexedDB") != nil
	hasLocal := i.dirs["Local Storage"] != nil || i.find("Local Storage") != nil
	build := func(name string, present bool, areaName string) Resource {
		resource := Resource{Name: name, Present: present}
		if area := i.dirs[areaName]; area != nil {
			resource.Entries = area.entries
			resource.Bytes = area.bytes
		} else if file := i.find(name); file != nil {
			resource.Entries = 1
			resource.Bytes = int64(file.UncompressedSize64)
		}
		return resource
	}
	return []Resource{
		build("Data", hasData, "Data"),
		build("cache.json", hasCache, ""),
		build("IndexedDB", hasIndexedDB, "IndexedDB"),
		build("Local Storage", hasLocal, "Local Storage"),
	}
}

func readMetadata(index *index) *Metadata {
	file := index.find("metadata.json")
	if file == nil {
		return nil
	}
	data, err := readEntry(file, maxMetadata)
	if err != nil {
		return nil
	}
	var metadata Metadata
	if json.Unmarshal(data, &metadata) != nil {
		return nil
	}
	return &metadata
}

func validateMetadata(metadata *Metadata, report *Report) {
	if metadata.AppName != "Cherry Studio" {
		report.Blockers = append(report.Blockers, finding("backup-metadata", model.SeverityError,
			"This backup was not created by Cherry Studio.",
			"这个备份不是由 Cherry Studio 创建的。"))
	}
	switch {
	case metadata.Version > BackupVersion:
		report.Blockers = append(report.Blockers, finding("backup-version", model.SeverityError,
			fmt.Sprintf("The backup was created by a newer version (format %d); this app supports format %d.", metadata.Version, BackupVersion),
			fmt.Sprintf("备份由更新的版本创建（格式 %d）；当前应用仅支持格式 %d。", metadata.Version, BackupVersion)))
	case metadata.Version != BackupVersion:
		report.Blockers = append(report.Blockers, finding("backup-version", model.SeverityError,
			fmt.Sprintf("Unsupported backup format %d; Cherry Studio v2 restores format %d only.", metadata.Version, BackupVersion),
			fmt.Sprintf("不支持的备份格式 %d；Cherry Studio v2 只能恢复格式 %d。", metadata.Version, BackupVersion)))
	}
	resources := metadata.Resources
	complete := resources.Data && !resources.Database && !resources.AppClaude &&
		resources.Cache && resources.IndexedDB == resources.LocalStore
	if !complete {
		report.Blockers = append(report.Blockers, finding("backup-metadata", model.SeverityError,
			"The backup metadata does not describe a complete v7 layout.",
			"备份元数据描述的不是完整的 v7 结构。"))
	}
}

func validateResources(index *index, report *Report) {
	if report.Metadata == nil {
		return
	}
	require := func(name string, present bool) {
		if !present {
			report.Blockers = append(report.Blockers, finding("backup-resource", model.SeverityError,
				"The backup metadata promises "+name+", but the archive does not contain it.",
				"备份元数据声明包含 "+name+"，但压缩包中不存在。"))
		}
	}
	require("Data", index.dirs["Data"] != nil || index.find("Data/cherrystudio.sqlite") != nil)
	require("cache.json", index.find("cache.json") != nil)
	if report.Metadata.Resources.IndexedDB {
		require("IndexedDB", index.dirs["IndexedDB"] != nil)
	}
	if report.Metadata.Resources.LocalStore {
		require("Local Storage", index.dirs["Local Storage"] != nil)
	}
	if index.find("Data/restore-journal.json") != nil {
		report.Warnings = append(report.Warnings, finding("backup-journal", model.SeverityWarning,
			"The backup contains a restore journal; Cherry Studio normally excludes it.",
			"备份中包含恢复记录，Cherry Studio 通常会排除它。"))
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if index.find("Data/cherrystudio.sqlite"+suffix) != nil {
			report.Warnings = append(report.Warnings, finding("backup-sidecar", model.SeverityWarning,
				"The backup contains SQLite sidecar data; the app expects a sealed database.",
				"备份中包含 SQLite 边车文件；应用期望的是已封存的数据库。"))
		}
	}
	if index.unsafe > 0 {
		report.Warnings = append(report.Warnings, finding("backup-paths", model.SeverityWarning,
			fmt.Sprintf("%d archive entry name(s) are unsafe and were ignored.", index.unsafe),
			fmt.Sprintf("压缩包中有 %d 个不安全的条目名称，已忽略。", index.unsafe)))
	}
	if report.Metadata.Resources.IndexedDB == false && (index.dirs["IndexedDB"] != nil || index.dirs["Local Storage"] != nil) {
		report.Warnings = append(report.Warnings, finding("backup-resource", model.SeverityWarning,
			"This slim backup unexpectedly contains browser storage.",
			"这个精简备份意外包含了浏览器存储数据。"))
	}
}

func formatOf(resources Resources) string {
	if resources.IndexedDB && resources.LocalStore {
		return "full"
	}
	return "slim"
}

func inspectDatabase(file *zip.File, options Options, report *Report) *DatabaseView {
	temp, err := os.MkdirTemp("", "cherry-doctor-backup-")
	if err != nil {
		report.Blockers = append(report.Blockers, finding("backup-database", model.SeverityError,
			"The backup database could not be staged for inspection.",
			"备份数据库无法暂存以便检查。"))
		return nil
	}
	defer os.RemoveAll(temp)
	target := filepath.Join(temp, "cherrystudio.sqlite")
	if err := extract(file, target); err != nil {
		report.Blockers = append(report.Blockers, finding("backup-database", model.SeverityError,
			"The backup database could not be read: "+err.Error(),
			"备份数据库无法读取："+err.Error()))
		return nil
	}
	view := &DatabaseView{Entry: normalize(file.Name), Size: int64(file.UncompressedSize64)}
	if view.Size == 0 {
		if info, statErr := os.Stat(target); statErr == nil {
			view.Size = info.Size()
		}
	}
	handle, err := sqlitex.OpenSnapshot(target)
	if err != nil {
		report.Blockers = append(report.Blockers, finding("backup-database", model.SeverityError,
			"The backup database cannot be opened by SQLite: "+err.Error(),
			"SQLite 无法打开备份数据库："+err.Error()))
		return view
	}
	defer handle.Close()

	view.QuickCheck = sqlitex.QuickCheck(handle.SQL)
	if view.QuickCheck != "ok" {
		detail := sqlitex.IntegrityCheck(handle.SQL)
		report.Blockers = append(report.Blockers, finding("backup-integrity", model.SeverityError,
			"The backup database failed quick_check.", "备份数据库未通过 quick_check。", truncate(detail, 2000)))
	} else {
		report.Warnings = append(report.Warnings, finding("backup-integrity", model.SeverityInfo,
			"The backup database passed quick_check; the full integrity check runs again before a restore.",
			"备份数据库已通过 quick_check；恢复前还会再执行一次完整的完整性检查。"))
	}
	if count, err := sqlitex.RowCount(handle.SQL, "SELECT COUNT(*) FROM __drizzle_migrations"); err == nil {
		view.Migrations = int(count)
	} else {
		report.Blockers = append(report.Blockers, finding("backup-migrations", model.SeverityError,
			"The backup database has no readable migration ledger.",
			"备份数据库中没有可读取的迁移记录。"))
	}
	view.Topics = countTable(handle.SQL, "topic")
	view.Messages = countTable(handle.SQL, "message")
	view.Chain = inspectChain(handle.SQL, options, report)
	return view
}

func countTable(db *sql.DB, table string) *int64 {
	count, err := sqlitex.RowCount(db, "SELECT COUNT(*) FROM "+sqlitex.QuoteIdentifier(table))
	if err != nil {
		return nil
	}
	return &count
}

func inspectChain(db *sql.DB, options Options, report *Report) ChainView {
	view := ChainView{Status: "unchecked"}
	if options.Executable == "" && options.Migrations == "" {
		report.Warnings = append(report.Warnings, finding("backup-chain", model.SeverityWarning,
			"The installed app's migration chain is unknown, so the chain comparison was skipped.",
			"无法确定已安装应用的迁移链，已跳过比对。"))
		return view
	}
	folder, err := migrationchain.Locate(options.Platform, options.Executable, options.Migrations)
	if err != nil {
		report.Warnings = append(report.Warnings, finding("backup-chain", model.SeverityWarning,
			"The installed app's migration chain was not found; the restore gate will still check it.",
			"未找到已安装应用的迁移链；恢复前的校验仍会检查。"))
		view.Detail = err.Error()
		return view
	}
	chain, err := migrationchain.Inspect(db, folder)
	if err != nil {
		report.Warnings = append(report.Warnings, finding("backup-chain", model.SeverityWarning,
			"The backup migration ledger could not be compared with the installed app.",
			"无法将备份的迁移记录与已安装应用比对。", err.Error()))
		view.Detail = err.Error()
		return view
	}
	view.Checked = true
	view.Status = string(chain.Status)
	view.Applied = len(chain.Ledger)
	view.Bundled = len(chain.Entries)
	switch chain.Status {
	case migrationchain.StatusPrefix:
		applied := len(chain.Ledger)
		if applied > 0 && applied <= len(chain.Entries) {
			missing, err := missingObjects(db, chain.Entries[:applied])
			if err != nil {
				report.Warnings = append(report.Warnings, finding("backup-schema", model.SeverityWarning,
					"The backup schema could not be fully compared with the bundled chain.",
					"无法将备份的表结构与内置迁移链完整比对。", err.Error()))
			} else if len(missing) > 0 {
				report.Warnings = append(report.Warnings, finding("backup-schema", model.SeverityWarning,
					fmt.Sprintf("The backup ledger records migrations whose objects are missing (%s); Cherry Studio may fail to start after the restore.", strings.Join(limit(missing, 5), ", ")),
					fmt.Sprintf("备份的迁移记录包含对象缺失的迁移（%s）；恢复后 Cherry Studio 可能无法启动。", strings.Join(limit(missing, 5), ", "))))
			}
		}
	case migrationchain.StatusAhead:
		report.Blockers = append(report.Blockers, finding("backup-chain", model.SeverityError,
			"The backup was migrated by a newer build and cannot be restored by this app.",
			"备份由更新的版本迁移过，当前应用无法恢复。"))
	case migrationchain.StatusFork:
		missing, err := missingObjects(db, chain.Entries)
		switch {
		case err != nil:
			report.Blockers = append(report.Blockers, finding("backup-chain", model.SeverityError,
				"The backup migration chain diverges from the installed app, and its schema could not be verified.",
				"备份的迁移链与已安装应用不一致，且无法校验其表结构。", err.Error()))
		case len(missing) > 0:
			report.Blockers = append(report.Blockers, finding("backup-chain", model.SeverityError,
				fmt.Sprintf("The backup migration chain diverges from the installed app and %d expected object(s) are missing (%s).", len(missing), strings.Join(limit(missing, 5), ", ")),
				fmt.Sprintf("备份的迁移链与已安装应用不一致，且缺少 %d 个预期对象（%s）。", len(missing), strings.Join(limit(missing, 5), ", "))))
		default:
			view.Repairable = true
			report.Warnings = append(report.Warnings, finding("backup-chain", model.SeverityWarning,
				"The backup migration ledger diverges from the installed app, but its schema matches. Doctor will rewrite the ledger during the restore, before startup verification.",
				"备份的迁移记录与已安装应用不一致，但表结构一致。Doctor 会在恢复时重写迁移记录，然后再做启动验证。"))
		}
	}
	return view
}

func missingObjects(db *sql.DB, entries []migrationchain.Entry) ([]string, error) {
	return migrationchain.MissingObjects(db, entries)
}

func inspectCurrent(options Options, report *Report) *CurrentView {
	if options.UserData == "" {
		return nil
	}
	dbPath := paths.Database(options.UserData)
	info, err := os.Stat(dbPath)
	if err != nil {
		dbPath = filepath.Join(options.UserData, "cherrystudio.sqlite")
		info, err = os.Stat(dbPath)
	}
	if err != nil {
		return &CurrentView{DBPath: dbPath}
	}
	view := &CurrentView{
		DBPath:   dbPath,
		Exists:   true,
		Size:     info.Size(),
		Modified: info.ModTime().UTC().Format(time.RFC3339),
	}
	handle, err := sqlitex.OpenSnapshot(dbPath)
	if err != nil {
		return view
	}
	defer handle.Close()
	if count, err := sqlitex.RowCount(handle.SQL, "SELECT COUNT(*) FROM __drizzle_migrations"); err == nil {
		view.Migrations = int(count)
	}
	return view
}

func comparePlatform(metadata *Metadata, host paths.Platform, report *Report) {
	if metadata.Platform == "" || host == "" || metadata.Platform == string(host) {
		return
	}
	report.Warnings = append(report.Warnings, finding("backup-platform", model.SeverityWarning,
		fmt.Sprintf("The backup was created on %s; restoring it on %s can leave workspace and MCP paths broken.", metadata.Platform, host),
		fmt.Sprintf("备份创建于 %s；在 %s 上恢复可能导致工作区和 MCP 路径失效。", metadata.Platform, host)))
}

func compareAge(metadata *Metadata, report *Report) {
	if metadata.Timestamp <= 0 {
		return
	}
	backupTime := time.UnixMilli(metadata.Timestamp)
	if report.Current != nil && report.Current.Exists {
		if modified, err := time.Parse(time.RFC3339, report.Current.Modified); err == nil && modified.After(backupTime) {
			report.Warnings = append(report.Warnings, finding("backup-age", model.SeverityWarning,
				"The backup predates the current database; changes made after it will be lost.",
				"备份早于当前数据库；备份之后的改动将会丢失。"))
			return
		}
	}
	report.Warnings = append(report.Warnings, finding("backup-age", model.SeverityInfo,
		"Backup created "+backupTime.UTC().Format("2006-01-02 15:04:05Z"),
		"备份创建于 "+backupTime.UTC().Format("2006-01-02 15:04:05Z")))
}

func extract(file *zip.File, target string) error {
	if file.UncompressedSize64 > uint64(maxDatabase) {
		return errors.New("database entry exceeds the inspection limit")
	}
	reader, err := file.Open()
	if err != nil {
		return err
	}
	defer reader.Close()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	written, copyErr := io.Copy(out, io.LimitReader(reader, maxDatabase+1))
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	if closeErr != nil {
		return closeErr
	}
	if written > maxDatabase {
		return errors.New("database entry exceeds the inspection limit")
	}
	return nil
}

func readEntry(file *zip.File, limit int64) ([]byte, error) {
	reader, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return io.ReadAll(io.LimitReader(reader, limit))
}

func finding(category string, severity model.Severity, summary, summaryZH string, evidence ...string) model.Finding {
	result := model.Finding{Category: category, Severity: severity, Summary: summary, SummaryZH: summaryZH}
	if len(evidence) > 0 {
		result.Evidence = evidence[0]
	}
	return result
}

func truncate(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit]
}

func limit(values []string, count int) []string {
	if len(values) <= count {
		return values
	}
	return values[:count]
}
