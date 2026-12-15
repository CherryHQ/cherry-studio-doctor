package agent

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/providers"
	"github.com/CherryHQ/cherry-studio-doctor/internal/redact"
	"github.com/CherryHQ/cherry-studio-doctor/internal/sqlitex"
)

//go:embed prompt.md
var systemPrompt string

const (
	maxIterations = 16
	maxToolCalls  = 30
	maxToolOutput = 12 * 1024
)

type Event struct {
	Kind    string `json:"kind"`
	Name    string `json:"name,omitempty"`
	Summary string `json:"summary,omitempty"`
	OK      bool   `json:"ok"`
	Text    string `json:"text,omitempty"`
}

type Options struct {
	Candidate    model.Candidate
	UserData     string
	Database     string
	LogsDir      string
	SandboxDir   string
	WorkDir      string
	BootConfig   string
	Findings     []model.Finding
	Secrets      *redact.Secrets
	Emit         func(Event)
	OnCommit     func()
	Client       *http.Client
	VerifyToolOK bool
}

type Result struct {
	Summary    string `json:"summary"`
	Fixed      bool   `json:"fixed"`
	DBChanged  bool   `json:"dbChanged"`
	ToolCalls  int    `json:"toolCalls"`
	Iterations int    `json:"iterations"`
}

type message struct {
	Role       string     `json:"role"`
	Content    string     `json:"content,omitempty"`
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type toolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type chatResponse struct {
	Choices []struct {
		Message struct {
			Content   json.RawMessage `json:"content"`
			ToolCalls []toolCall      `json:"tool_calls"`
			Function  *struct {
				Name      string `json:"name"`
				Arguments string `json:"arguments"`
			} `json:"function_call"`
		} `json:"message"`
	} `json:"choices"`
	Error *struct {
		Message string `json:"message"`
	} `json:"error"`
}

type Runner struct {
	options      Options
	messages     []message
	toolCalls    int
	committed    bool
	budgetNudged bool
	dbPath       string
	trace        *os.File
	secrets      *redact.Secrets
}

func New(options Options) *Runner {
	if options.Secrets == nil {
		options.Secrets = redact.New()
	}
	if options.Client == nil {
		options.Client = &http.Client{Timeout: 90 * time.Second}
	}
	if options.Emit == nil {
		options.Emit = func(Event) {}
	}
	runner := &Runner{options: options, secrets: options.Secrets}
	runner.dbPath = filepath.Join(options.SandboxDir, "cherrystudio.sqlite")
	trace, err := os.OpenFile(filepath.Join(options.WorkDir, "agent-trace.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err == nil {
		runner.trace = trace
	}
	return runner
}

func (r *Runner) Close() {
	if r.trace != nil {
		r.trace.Close()
	}
}

func (r *Runner) Run(ctx context.Context) (*Result, error) {
	if err := r.prepareSandbox(); err != nil {
		return nil, err
	}
	contextMessage, err := r.contextMessage()
	if err != nil {
		return nil, err
	}
	r.messages = []message{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: contextMessage},
	}
	result := &Result{}
	for iteration := 0; iteration < maxIterations; iteration++ {
		result.Iterations = iteration + 1
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		response, raw, err := r.call(ctx)
		if err != nil {
			return nil, err
		}
		r.traceJSON(map[string]any{"type": "assistant", "iteration": iteration, "content": r.secrets.Redact(extractContent(response))})
		if len(response.Choices) == 0 {
			return nil, fmt.Errorf("model returned no choices")
		}
		choice := response.Choices[0].Message
		text := extractContent(response)
		if text != "" {
			r.emit(Event{Kind: "note", Text: r.secrets.Redact(text)})
		}
		calls := choice.ToolCalls
		if len(calls) == 0 && choice.Function != nil {
			legacy := toolCall{ID: "legacy", Type: "function"}
			legacy.Function.Name = choice.Function.Name
			legacy.Function.Arguments = choice.Function.Arguments
			calls = []toolCall{legacy}
		}
		if len(calls) == 0 {
			result.Summary = strings.TrimSpace(text)
			result.Fixed = r.committed
			result.DBChanged = r.committed
			return result, nil
		}
		r.messages = append(r.messages, message{Role: "assistant", Content: text, ToolCalls: calls})
		if r.toolCalls+len(calls) > maxToolCalls {
			return nil, fmt.Errorf("tool call limit reached (%d)", maxToolCalls)
		}
		for _, call := range calls {
			r.toolCalls++
			result.ToolCalls = r.toolCalls
			value := r.execute(ctx, call.Function.Name, call.Function.Arguments)
			encoded, _ := json.Marshal(value)
			content := string(encoded)
			if len(content) > maxToolOutput {
				content = content[:maxToolOutput] + `...truncated`
			}
			r.messages = append(r.messages, message{Role: "tool", ToolCallID: call.ID, Content: content})
			if call.Function.Name == "commit_fix" && value["ok"] == true {
				r.committed = true
				result.DBChanged = true
			}
			if call.Function.Name == "finish" && value["ok"] == true {
				result.Summary = stringOf(value["summary"])
				result.Fixed = r.committed
				result.DBChanged = r.committed
				return result, nil
			}
		}
		if !r.budgetNudged && !r.committed && r.toolCalls >= maxToolCalls-8 {
			r.budgetNudged = true
			r.messages = append(r.messages, message{
				Role:    "user",
				Content: "Tool call budget is nearly exhausted. If the blocking condition is confirmed, apply the smallest fix in the sandbox now, then call commit_fix and finish.",
			})
		}
		if len(r.messages) > 40 {
			r.messages = append(r.messages[:2], r.messages[len(r.messages)-30:]...)
		}
		_ = raw
	}
	return nil, fmt.Errorf("agent stopped after %d iterations without finishing", maxIterations)
}

func (r *Runner) emit(event Event) {
	event.Summary = r.secrets.Redact(event.Summary)
	event.Text = r.secrets.Redact(event.Text)
	r.options.Emit(event)
}

func (r *Runner) prepareSandbox() error {
	if err := os.MkdirAll(r.options.SandboxDir, 0o700); err != nil {
		return err
	}
	if _, err := os.Stat(r.dbPath); err == nil {
		return nil
	}
	if _, err := os.Stat(r.options.Database); err != nil {
		return fmt.Errorf("database not found: %s", r.options.Database)
	}
	if err := sqlitex.CopyFile(r.options.Database, r.dbPath); err != nil {
		return err
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, err := os.Stat(r.options.Database + suffix); err == nil {
			if err := sqlitex.CopyFile(r.options.Database+suffix, r.dbPath+suffix); err != nil {
				return err
			}
		}
	}
	return nil
}

func (r *Runner) contextMessage() (string, error) {
	var tables []string
	if handle, err := sqlitex.OpenSnapshot(r.options.Database); err == nil {
		tables = sqlitex.ListTables(handle.SQL)
		handle.Close()
	}
	sort.Strings(tables)
	findings, _ := json.Marshal(r.options.Findings)
	payload := map[string]any{
		"userData":   r.options.UserData,
		"database":   r.options.Database,
		"logsDir":    r.options.LogsDir,
		"tables":     tables,
		"findings":   json.RawMessage(findings),
		"model":      r.options.Candidate.ModelID,
		"sandbox":    r.options.SandboxDir,
		"bootConfig": r.options.BootConfig,
	}
	data, _ := json.MarshalIndent(payload, "", "  ")
	return "Diagnose and repair this Cherry Studio installation.\n\n" + string(data), nil
}

func (r *Runner) call(ctx context.Context) (*chatResponse, []byte, error) {
	body := map[string]any{
		"model":       r.options.Candidate.ModelID,
		"messages":    r.messages,
		"tools":       toolDefinitions(),
		"tool_choice": "auto",
		"temperature": 0.1,
		"max_tokens":  3072,
		"stream":      false,
	}
	data, _ := json.Marshal(body)
	endpoint := providers.ChatEndpoint(providers.EndpointBase(r.options.Candidate))
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(data))
	if err != nil {
		return nil, nil, err
	}
	request.Header.Set("Content-Type", "application/json")
	if r.options.Candidate.APIKey != "" {
		request.Header.Set("Authorization", "Bearer "+r.options.Candidate.APIKey)
	}
	response, err := r.options.Client.Do(request)
	if err != nil {
		return nil, nil, fmt.Errorf("model request failed: %s", r.secrets.Redact(err.Error()))
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 2<<20))
	if err != nil {
		return nil, nil, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return nil, nil, fmt.Errorf("model HTTP %d: %s", response.StatusCode, r.secrets.Redact(truncateText(string(raw), 300)))
	}
	var parsed chatResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return nil, nil, fmt.Errorf("model returned invalid JSON: %s", r.secrets.Redact(err.Error()))
	}
	if parsed.Error != nil {
		return nil, nil, fmt.Errorf("model error: %s", r.secrets.Redact(parsed.Error.Message))
	}
	return &parsed, raw, nil
}

func extractContent(response *chatResponse) string {
	if len(response.Choices) == 0 {
		return ""
	}
	raw := response.Choices[0].Message.Content
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return text
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var builder strings.Builder
		for _, part := range parts {
			if part.Type == "text" {
				builder.WriteString(part.Text)
			}
		}
		return builder.String()
	}
	return ""
}

func (r *Runner) traceJSON(value map[string]any) {
	if r.trace == nil {
		return
	}
	value["ts"] = time.Now().UTC().Format(time.RFC3339Nano)
	data, _ := json.Marshal(value)
	r.trace.Write(append(data, '\n'))
}

func (r *Runner) execute(ctx context.Context, name, arguments string) map[string]any {
	var args map[string]any
	if strings.TrimSpace(arguments) != "" {
		if err := json.Unmarshal([]byte(arguments), &args); err != nil {
			return map[string]any{"ok": false, "error": "invalid tool arguments: " + err.Error()}
		}
	}
	if args == nil {
		args = map[string]any{}
	}
	r.traceJSON(map[string]any{"type": "tool_call", "name": name, "arguments": args})
	value := r.dispatch(ctx, name, args)
	for key, entry := range value {
		if text, ok := entry.(string); ok {
			value[key] = r.secrets.Redact(text)
		}
	}
	summary := summarize(name, args)
	ok, _ := value["ok"].(bool)
	r.emit(Event{Kind: "tool", Name: name, Summary: summary, OK: ok, Text: stringOf(value["error"])})
	r.traceJSON(map[string]any{"type": "tool_result", "name": name, "ok": ok, "summary": summary})
	return value
}

func (r *Runner) dispatch(ctx context.Context, name string, args map[string]any) map[string]any {
	switch name {
	case "list_files":
		return r.listFiles(args)
	case "read_file":
		return r.readFile(args)
	case "search_logs":
		return r.searchLogs(args)
	case "sqlite_read":
		return r.sqliteRead(args)
	case "sqlite_exec":
		return r.sqliteExec(args)
	case "write_sandbox_file":
		return r.writeSandboxFile(args)
	case "commit_fix":
		return r.commitFix(args)
	case "finish":
		summary := stringOf(args["summary"])
		if summary == "" {
			summary = "Agent finished without a summary."
		}
		return map[string]any{"ok": true, "summary": summary, "fixed": r.committed}
	default:
		return map[string]any{"ok": false, "error": "unknown tool: " + name}
	}
}

var safePath = regexp.MustCompile(`^[A-Za-z0-9._/-]+$`)

func (r *Runner) resolve(path string, sandbox bool) (string, error) {
	clean := filepath.Clean(strings.TrimPrefix(path, "/"))
	if clean == "." || strings.HasPrefix(clean, "..") || !safePath.MatchString(clean) {
		return "", fmt.Errorf("path is outside the allowed area: %s", path)
	}
	root := r.options.UserData
	if sandbox {
		root = r.options.SandboxDir
	}
	return filepath.Join(root, clean), nil
}

func (r *Runner) listFiles(args map[string]any) map[string]any {
	path := stringOf(args["path"])
	root, err := r.resolve(path, false)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	type entry struct {
		Name string `json:"name"`
		Dir  bool   `json:"dir"`
		Size int64  `json:"size,omitempty"`
	}
	var out []entry
	for index, item := range entries {
		if index >= 200 {
			break
		}
		info, err := item.Info()
		if err != nil {
			continue
		}
		out = append(out, entry{Name: item.Name(), Dir: item.IsDir(), Size: info.Size()})
	}
	return map[string]any{"ok": true, "entries": out}
}

func (r *Runner) readFile(args map[string]any) map[string]any {
	path := stringOf(args["path"])
	target, err := r.resolve(path, false)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	info, err := os.Stat(target)
	if err != nil {
		if target, err = r.resolve(path, true); err != nil {
			return map[string]any{"ok": false, "error": err.Error()}
		}
		if info, err = os.Stat(target); err != nil {
			return map[string]any{"ok": false, "error": err.Error()}
		}
	}
	if info.IsDir() {
		return map[string]any{"ok": false, "error": "path is a directory"}
	}
	if info.Size() > 512*1024 {
		return map[string]any{"ok": false, "error": "file is larger than 512 KB"}
	}
	data, err := os.ReadFile(target)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	return map[string]any{"ok": true, "content": r.secrets.Redact(string(data))}
}

func (r *Runner) searchLogs(args map[string]any) map[string]any {
	pattern := stringOf(args["pattern"])
	if pattern == "" {
		pattern = "error|fatal|failed"
	}
	expression, err := regexp.Compile("(?i)" + pattern)
	if err != nil {
		return map[string]any{"ok": false, "error": "invalid pattern: " + err.Error()}
	}
	limit := intOf(args["limit"])
	if limit == 0 || limit > 100 {
		limit = 30
	}
	entries, err := os.ReadDir(r.options.LogsDir)
	if err != nil {
		return map[string]any{"ok": true, "matches": []string{}}
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".log") {
			names = append(names, entry.Name())
		}
	}
	sort.Strings(names)
	if len(names) > 5 {
		names = names[len(names)-5:]
	}
	var matches []string
	for _, name := range names {
		data, err := readTail(filepath.Join(r.options.LogsDir, name), 512*1024)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(bytes.NewReader(data))
		scanner.Buffer(make([]byte, 64*1024), 256*1024)
		for scanner.Scan() {
			line := scanner.Text()
			if expression.MatchString(line) {
				matches = append(matches, name+": "+strings.TrimSpace(line))
				if len(matches) >= limit {
					break
				}
			}
		}
		if len(matches) >= limit {
			break
		}
	}
	return map[string]any{"ok": true, "matches": matches}
}

func (r *Runner) sqliteRead(args map[string]any) map[string]any {
	query := strings.TrimSpace(stringOf(args["sql"]))
	if err := checkReadQuery(query); err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	handle, err := sqlitex.OpenSnapshot(r.dbPath)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	defer handle.Close()
	return runQuery(handle, query)
}

func (r *Runner) sqliteExec(args map[string]any) map[string]any {
	query := strings.TrimSpace(stringOf(args["sql"]))
	if err := checkWriteQuery(query); err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	db, err := sqlitex.OpenReadWrite(r.dbPath)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	defer db.Close()
	if _, err := db.SQL.Exec(query); err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	var result string
	if err := db.SQL.QueryRow("PRAGMA quick_check").Scan(&result); err != nil {
		return map[string]any{"ok": true, "changed": true, "note": "statement applied; quick_check unavailable"}
	}
	return map[string]any{"ok": true, "changed": true, "quickCheck": result}
}

func (r *Runner) writeSandboxFile(args map[string]any) map[string]any {
	path := stringOf(args["path"])
	content := stringOf(args["content"])
	target, err := r.resolve(path, true)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	if err := os.WriteFile(target, []byte(content), 0o600); err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	return map[string]any{"ok": true, "path": path, "bytes": len(content)}
}

func (r *Runner) commitFix(args map[string]any) map[string]any {
	if r.committed {
		return map[string]any{"ok": false, "error": "fix was already committed"}
	}
	if _, err := os.Stat(r.dbPath); err != nil {
		return map[string]any{"ok": false, "error": "sandbox database is missing"}
	}
	handle, err := sqlitex.OpenReadOnly(r.dbPath)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	quick := sqlitex.QuickCheck(handle.SQL)
	handle.Close()
	if quick != "ok" {
		return map[string]any{"ok": false, "error": "sandbox quick_check failed: " + quick}
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		os.Remove(r.options.Database + suffix)
	}
	if err := os.MkdirAll(filepath.Dir(r.options.Database), 0o700); err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	if err := sqlitex.CopyFile(r.dbPath, r.options.Database); err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	summary := stringOf(args["summary"])
	if summary == "" {
		summary = "Applied a verified database fix."
	}
	r.committed = true
	if r.options.OnCommit != nil {
		r.options.OnCommit()
	}
	return map[string]any{"ok": true, "summary": summary, "quickCheck": quick}
}

func runQuery(handle *sqlitex.DB, query string) map[string]any {
	rows, err := handle.SQL.Query(query)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	defer rows.Close()
	columns, err := rows.Columns()
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	var out []map[string]any
	for rows.Next() {
		values := make([]any, len(columns))
		pointers := make([]any, len(columns))
		for index := range values {
			pointers[index] = &values[index]
		}
		if rows.Scan(pointers...) != nil {
			continue
		}
		entry := map[string]any{}
		for index, column := range columns {
			entry[column] = normalizeValue(values[index])
		}
		out = append(out, entry)
		if len(out) >= 200 {
			break
		}
	}
	return map[string]any{"ok": true, "columns": columns, "rows": out, "truncated": len(out) >= 200}
}

func normalizeValue(value any) any {
	switch typed := value.(type) {
	case []byte:
		if len(typed) > 2048 {
			return string(typed[:2048]) + "...truncated"
		}
		return string(typed)
	default:
		return typed
	}
}

var writeKeyword = regexp.MustCompile(`(?i)\b(insert|update|delete|replace|create|drop|alter|vacuum|reindex)\b`)
var readKeyword = regexp.MustCompile(`(?i)^\s*(select|with|pragma|explain)\b`)

func checkReadQuery(query string) error {
	if query == "" {
		return fmt.Errorf("sql is required")
	}
	if !readKeyword.MatchString(query) {
		return fmt.Errorf("sqlite_read accepts SELECT, WITH, PRAGMA, or EXPLAIN only")
	}
	if strings.Contains(query, ";") && strings.TrimSpace(strings.Split(query, ";")[0]) != strings.TrimSpace(strings.TrimSuffix(query, ";")) {
		return fmt.Errorf("sqlite_read accepts a single statement")
	}
	return nil
}

func checkWriteQuery(query string) error {
	if query == "" {
		return fmt.Errorf("sql is required")
	}
	lower := strings.ToLower(query)
	if strings.Contains(lower, "attach") || strings.Contains(lower, "detach") {
		return fmt.Errorf("ATTACH and DETACH are not allowed")
	}
	if strings.Contains(lower, "vacuum") && strings.Contains(lower, "into") {
		return fmt.Errorf("VACUUM INTO is not allowed")
	}
	if !writeKeyword.MatchString(query) && !strings.HasPrefix(strings.TrimSpace(lower), "pragma") {
		return fmt.Errorf("sqlite_exec accepts INSERT, UPDATE, DELETE, CREATE, ALTER, or PRAGMA")
	}
	return nil
}

func readTail(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	offset := info.Size() - limit
	if offset < 0 {
		offset = 0
	}
	if _, err := file.Seek(offset, 0); err != nil {
		return nil, err
	}
	return io.ReadAll(file)
}

func summarize(name string, args map[string]any) string {
	switch name {
	case "sqlite_read", "sqlite_exec":
		return collapse(stringOf(args["sql"]))
	case "search_logs":
		return stringOf(args["pattern"])
	case "read_file", "list_files", "write_sandbox_file":
		return stringOf(args["path"])
	case "commit_fix", "finish":
		return collapse(stringOf(args["summary"]))
	default:
		return ""
	}
}

func collapse(value string) string {
	value = strings.Join(strings.Fields(value), " ")
	if len(value) > 120 {
		return value[:120] + "..."
	}
	return value
}

func truncateText(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	return value[:limit]
}

func stringOf(value any) string {
	if text, ok := value.(string); ok {
		return text
	}
	return ""
}

func intOf(value any) int {
	switch typed := value.(type) {
	case float64:
		return int(typed)
	case int:
		return typed
	default:
		return 0
	}
}
