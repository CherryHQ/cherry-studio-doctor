package agent

import (
	"bufio"
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/providers"
	"github.com/CherryHQ/cherry-studio-doctor/internal/redact"
	"github.com/CherryHQ/cherry-studio-doctor/internal/sqlitex"
	piagent "github.com/sky-valley/pi/agent"
	pi "github.com/sky-valley/pi/ai"
	piproviders "github.com/sky-valley/pi/ai/providers"
)

//go:embed prompt.md
var systemPrompt string

//go:embed prompt_general.md
var generalSystemPrompt string

const (
	maxIterations        = 16
	maxToolCalls         = 30
	maxGeneralIterations = 24
	maxGeneralToolCalls  = 50
	maxToolOutput        = 12 * 1024
	maxGeneralToolOutput = 24 * 1024
	budgetNudge          = "Tool call budget is nearly exhausted. If the blocking condition is confirmed, apply the smallest fix in the sandbox now, then call commit_fix and finish."
	generalBudgetNudge   = "Tool call budget is nearly exhausted. If the fix in the workspace is ready, call commit_fix now, then finish; otherwise finish with fixed=false."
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
	OnCommit     func() error
	Client       *http.Client
	VerifyToolOK bool

	General       bool
	WorkspaceDir  string
	WorkspaceDB   string
	WorkspaceHome string
	WorkspaceTmp  string
}

type Result struct {
	Summary    string `json:"summary"`
	Fixed      bool   `json:"fixed"`
	DBChanged  bool   `json:"dbChanged"`
	ToolCalls  int    `json:"toolCalls"`
	Iterations int    `json:"iterations"`
}

type Runner struct {
	options      Options
	agent        *piagent.Agent
	iterations   int
	toolCalls    int
	committed    bool
	budgetNudged bool
	finished     bool
	summary      string
	lastText     string
	runErr       error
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
	if options.General {
		if options.WorkspaceDB != "" {
			runner.dbPath = options.WorkspaceDB
		} else if options.WorkspaceDir != "" {
			runner.dbPath = filepath.Join(options.WorkspaceDir, "Data", "cherrystudio.sqlite")
		}
	}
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
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.agent = r.newAgent(r.model())
	r.agent.Subscribe(r.handleEvent)
	err = r.agent.PromptMessages(ctx, []piagent.AgentMessage{
		pi.NewUserText(contextMessage, time.Now().UnixMilli()),
	})
	if r.runErr != nil {
		return nil, r.runErr
	}
	if err != nil {
		return nil, fmt.Errorf("model request failed: %s", r.secrets.Redact(err.Error()))
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	summary := r.summary
	if summary == "" {
		summary = strings.TrimSpace(r.lastText)
	}
	return &Result{
		Summary:    summary,
		Fixed:      r.committed,
		DBChanged:  r.committed,
		ToolCalls:  r.toolCalls,
		Iterations: r.iterations,
	}, nil
}

var doctorModelCompat = json.RawMessage(`{
	"supportsStore": false,
	"supportsUsageInStreaming": false,
	"supportsDeveloperRole": false,
	"supportsReasoningEffort": false,
	"supportsLongCacheRetention": false,
	"sendSessionAffinityHeaders": false,
	"maxTokensField": "max_tokens",
	"supportsFinishReason": true
}`)

func (r *Runner) model() *pi.Model {
	providerID := r.options.Candidate.ProviderID
	if providerID == "" {
		providerID = "cherry-studio-doctor"
	}
	return &pi.Model{
		ID:        r.options.Candidate.ModelID,
		Name:      r.options.Candidate.ModelID,
		Api:       pi.APIOpenAICompletions,
		Provider:  providerID,
		BaseURL:   modelBaseURL(r.options.Candidate),
		Input:     []string{"text"},
		MaxTokens: 3072,
		Compat:    doctorModelCompat,
	}
}

func modelBaseURL(candidate model.Candidate) string {
	raw := strings.TrimRight(strings.TrimSpace(candidate.BaseURL), "/")
	trimmed := strings.TrimSuffix(raw, "#")
	if strings.HasSuffix(trimmed, "/chat/completions") {
		candidate.BaseURL = strings.TrimSuffix(trimmed, "/chat/completions")
	}
	return providers.EndpointBase(candidate)
}

func (r *Runner) maxIterations() int {
	if r.options.General {
		return maxGeneralIterations
	}
	return maxIterations
}

func (r *Runner) maxToolCalls() int {
	if r.options.General {
		return maxGeneralToolCalls
	}
	return maxToolCalls
}

func (r *Runner) maxOutput() int {
	if r.options.General {
		return maxGeneralToolOutput
	}
	return maxToolOutput
}

func (r *Runner) newAgent(agentModel *pi.Model) *piagent.Agent {
	prompt := systemPrompt
	if r.options.General {
		prompt = generalSystemPrompt
	}
	temperature := 0.1
	maxTokens := 3072
	apiKey := r.options.Candidate.APIKey
	if apiKey == "" {
		apiKey = "unused"
	}
	headers := pi.ProviderHeaders{}
	if r.options.Candidate.APIKey == "" {
		headers["authorization"] = nil
	}
	return piagent.NewAgent(piagent.AgentOptions{
		InitialState: &piagent.AgentState{
			SystemPrompt:  prompt,
			Model:         agentModel,
			ThinkingLevel: piagent.ThinkOff,
			Tools:         r.agentTools(),
		},
		StreamFn: func(ctx context.Context, model *pi.Model, req pi.TranscriptContext, opts *pi.SimpleStreamOptions) *pi.AssistantMessageEventStream {
			streamOpts := pi.SimpleStreamOptions{}
			if opts != nil {
				streamOpts = *opts
			}
			streamOpts.ToolChoice = pi.ToolChoiceAuto
			return piproviders.StreamSimpleOpenAICompletions(ctx, model, req, &streamOpts)
		},
		GetApiKey:     func(string) string { return apiKey },
		Headers:       headers,
		HTTPClient:    r.options.Client,
		MaxRetries:    0,
		TimeoutMs:     90000,
		Temperature:   &temperature,
		MaxTokens:     &maxTokens,
		Identity:      &pi.ClientIdentity{Attribution: pi.NoAttribution},
		ToolExecution: piagent.ToolSequential,
		TransformContext: func(_ context.Context, messages []piagent.AgentMessage) []piagent.AgentMessage {
			if len(messages) <= 40 {
				return messages
			}
			trimmed := make([]piagent.AgentMessage, 0, 32)
			trimmed = append(trimmed, messages[:2]...)
			trimmed = append(trimmed, messages[len(messages)-30:]...)
			return trimmed
		},
		FinishTurn: func(context.Context, piagent.AgentTurnContext) piagent.AgentTurnDecision {
			if r.finished {
				return piagent.TurnEnd
			}
			return ""
		},
	})
}

func (r *Runner) agentTools() []piagent.AgentTool {
	definitions := toolDefinitions(r.options.General)
	tools := make([]piagent.AgentTool, 0, len(definitions))
	for _, definition := range definitions {
		definition := definition
		tools = append(tools, piagent.AgentTool{
			Name:          definition.Name,
			Description:   definition.Description,
			Label:         definition.Label,
			Parameters:    definition.Parameters,
			ExecutionMode: piagent.ToolSequential,
			Execute: func(ctx context.Context, _ string, params map[string]any, _ piagent.ToolUpdateFunc) (piagent.AgentToolResult, error) {
				return r.runTool(ctx, definition.Name, params), nil
			},
		})
	}
	return tools
}

func (r *Runner) runTool(ctx context.Context, name string, params map[string]any) piagent.AgentToolResult {
	if r.finished {
		value := map[string]any{"ok": false, "error": "agent already finished"}
		encoded, _ := json.Marshal(value)
		return piagent.AgentToolResult{
			Content:   pi.ContentList{pi.TextContent{Text: string(encoded)}},
			Details:   value,
			IsError:   true,
			Terminate: true,
		}
	}
	value := r.executeArgs(ctx, name, params)
	if name == "finish" && value["ok"] == true {
		r.finished = true
		r.summary = stringOf(value["summary"])
	}
	encoded, _ := json.Marshal(value)
	content := string(encoded)
	if limit := r.maxOutput(); len(content) > limit {
		content = content[:limit] + `...truncated`
	}
	return piagent.AgentToolResult{
		Content:   pi.ContentList{pi.TextContent{Text: content}},
		Details:   value,
		IsError:   value["ok"] != true,
		Terminate: name == "finish" && value["ok"] == true,
	}
}

func (r *Runner) handleEvent(ctx context.Context, event piagent.AgentEvent) error {
	if r.runErr != nil {
		return nil
	}
	switch event.Type {
	case piagent.EvTurnStart:
		r.iterations++
		if err := ctx.Err(); err != nil {
			r.runErr = err
			return err
		}
		if r.iterations > r.maxIterations() {
			r.runErr = fmt.Errorf("agent stopped after %d iterations without finishing", r.maxIterations())
			return r.runErr
		}
	case piagent.EvMessageEnd:
		message, ok := assistantMessage(event.Message)
		if !ok {
			return nil
		}
		if message.StopReason == pi.StopError || message.StopReason == pi.StopAborted {
			if err := ctx.Err(); err != nil {
				r.runErr = err
			} else {
				detail := strings.TrimSpace(message.ErrorMessage)
				if detail == "" {
					detail = fmt.Sprintf("model stopped: %s", message.StopReason)
				}
				r.runErr = fmt.Errorf("model request failed: %s", r.secrets.Redact(detail))
			}
			return nil
		}
		text := assistantText(message)
		r.lastText = r.secrets.Redact(text)
		if text != "" {
			r.emit(Event{Kind: "note", Text: text})
		}
		iteration := r.iterations - 1
		if iteration < 0 {
			iteration = 0
		}
		r.traceJSON(map[string]any{"type": "assistant", "iteration": iteration, "content": r.secrets.Redact(text)})
	case piagent.EvToolExecutionStart:
		if r.finished {
			return nil
		}
		r.toolCalls++
		if r.toolCalls > r.maxToolCalls() {
			r.runErr = fmt.Errorf("tool call limit reached (%d)", r.maxToolCalls())
			return r.runErr
		}
	case piagent.EvTurnEnd:
		if len(event.ToolResults) == 0 || r.budgetNudged || r.committed || r.finished {
			return nil
		}
		if r.toolCalls >= r.maxToolCalls()-8 {
			r.budgetNudged = true
			nudge := budgetNudge
			if r.options.General {
				nudge = generalBudgetNudge
			}
			r.agent.Steer(pi.NewUserText(nudge, time.Now().UnixMilli()))
		}
	}
	return nil
}

func assistantMessage(message piagent.AgentMessage) (*pi.AssistantMessage, bool) {
	switch typed := message.(type) {
	case *pi.AssistantMessage:
		return typed, typed != nil
	case pi.AssistantMessage:
		return &typed, true
	default:
		return nil, false
	}
}

func assistantText(message *pi.AssistantMessage) string {
	var builder strings.Builder
	for _, content := range message.Content {
		switch typed := content.(type) {
		case pi.TextContent:
			builder.WriteString(typed.Text)
		case *pi.TextContent:
			if typed != nil {
				builder.WriteString(typed.Text)
			}
		}
	}
	return builder.String()
}

func (r *Runner) emit(event Event) {
	event.Summary = r.secrets.Redact(event.Summary)
	event.Text = r.secrets.Redact(event.Text)
	r.options.Emit(event)
}

func (r *Runner) prepareSandbox() error {
	if r.options.General {
		if r.options.WorkspaceDir == "" {
			return errors.New("general workspace is not configured")
		}
		if _, err := os.Stat(r.options.WorkspaceDir); err != nil {
			return fmt.Errorf("general workspace is missing: %w", err)
		}
		if _, err := os.Stat(r.dbPath); err != nil {
			return fmt.Errorf("workspace database is missing: %w", err)
		}
		return nil
	}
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
	if handle, err := sqlitex.OpenSnapshot(r.dbPath); err == nil {
		tables = sqlitex.ListTables(handle.SQL)
		handle.Close()
	}
	sort.Strings(tables)
	findings, _ := json.Marshal(r.options.Findings)
	payload := map[string]any{
		"database": r.dbPath,
		"logsDir":  r.options.LogsDir,
		"tables":   tables,
		"findings": json.RawMessage(findings),
		"model":    r.options.Candidate.ModelID,
	}
	if r.options.General {
		payload["general"] = true
		payload["workspace"] = r.options.WorkspaceDir
		payload["home"] = r.options.WorkspaceHome
		payload["tmp"] = r.options.WorkspaceTmp
		payload["database"] = r.dbPath
	} else {
		payload["userData"] = r.options.UserData
		payload["sandbox"] = r.options.SandboxDir
		payload["bootConfig"] = r.options.BootConfig
	}
	data, _ := json.MarshalIndent(payload, "", "  ")
	prefix := "Diagnose and repair this Cherry Studio installation.\n\n"
	if r.options.General {
		prefix = "Standard database repair did not resolve the startup failure. Use the general fallback tools inside the isolated workspace to diagnose and repair this Cherry Studio installation.\n\n"
	}
	return prefix + string(data), nil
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
	return r.executeArgs(ctx, name, args)
}

func (r *Runner) executeArgs(ctx context.Context, name string, args map[string]any) map[string]any {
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
	case "run_shell":
		return r.runShell(ctx, args)
	case "write_workspace_file":
		return r.writeWorkspaceFile(args)
	case "delete_workspace_file":
		return r.deleteWorkspaceFile(args)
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
	if r.options.General {
		return r.resolveWorkspace(path)
	}
	root := r.options.UserData
	if sandbox {
		root = r.options.SandboxDir
	}
	return resolveIn(path, root)
}

func (r *Runner) resolveWorkspace(path string) (string, error) {
	target, err := resolveIn(path, r.options.WorkspaceDir)
	if err != nil {
		return "", err
	}
	if err := ensureNoSymlink(r.options.WorkspaceDir, target); err != nil {
		return "", err
	}
	return target, nil
}

func ensureNoSymlink(root, target string) error {
	relative, err := filepath.Rel(root, target)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
		return fmt.Errorf("path is outside the allowed area: %s", target)
	}
	current := root
	for _, part := range strings.Split(relative, string(filepath.Separator)) {
		if part == "" || part == "." {
			continue
		}
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if err != nil {
			if os.IsNotExist(err) {
				return nil
			}
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("path crosses a symlink inside the workspace: %s", relative)
		}
	}
	return nil
}

func resolveIn(path, root string) (string, error) {
	clean := filepath.Clean(strings.TrimPrefix(path, "/"))
	if clean == "." || strings.HasPrefix(clean, "..") || !safePath.MatchString(clean) {
		return "", fmt.Errorf("path is outside the allowed area: %s", path)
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
		if r.options.General {
			return map[string]any{"ok": false, "error": err.Error()}
		}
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

func (r *Runner) writeWorkspaceFile(args map[string]any) map[string]any {
	if !r.options.General {
		return map[string]any{"ok": false, "error": "write_workspace_file is available only in the general fallback"}
	}
	path := stringOf(args["path"])
	content := stringOf(args["content"])
	target, err := r.resolveWorkspace(path)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	if r.isDatabaseTarget(target) {
		return map[string]any{"ok": false, "error": "use sqlite_exec to change the database"}
	}
	if info, err := os.Stat(target); err == nil && info.IsDir() {
		return map[string]any{"ok": false, "error": "path is a directory"}
	}
	mode := os.FileMode(0o600)
	if info, err := os.Stat(target); err == nil {
		mode = info.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	if err := os.WriteFile(target, []byte(content), mode); err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	return map[string]any{"ok": true, "path": path, "bytes": len(content)}
}

func (r *Runner) deleteWorkspaceFile(args map[string]any) map[string]any {
	if !r.options.General {
		return map[string]any{"ok": false, "error": "delete_workspace_file is available only in the general fallback"}
	}
	path := stringOf(args["path"])
	target, err := r.resolveWorkspace(path)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	if r.isDatabaseTarget(target) {
		return map[string]any{"ok": false, "error": "the database file cannot be deleted"}
	}
	info, err := os.Stat(target)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	if info.IsDir() {
		return map[string]any{"ok": false, "error": "path is a directory"}
	}
	if err := os.Remove(target); err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	return map[string]any{"ok": true, "path": path}
}

func (r *Runner) isDatabaseTarget(target string) bool {
	cleanTarget := filepath.Clean(target)
	db := filepath.Clean(r.dbPath)
	if cleanTarget == db {
		return true
	}
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if cleanTarget == db+suffix {
			return true
		}
	}
	return false
}

func (r *Runner) runShell(ctx context.Context, args map[string]any) map[string]any {
	if !r.options.General {
		return map[string]any{"ok": false, "error": "run_shell is available only in the general fallback"}
	}
	command := strings.TrimSpace(stringOf(args["command"]))
	if command == "" {
		return map[string]any{"ok": false, "error": "command is required"}
	}
	timeout := intOf(args["timeout_seconds"])
	if timeout <= 0 {
		timeout = 30
	}
	if timeout > 120 {
		timeout = 120
	}
	runCtx, cancel := context.WithTimeout(ctx, time.Duration(timeout)*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("powershell", "-NoProfile", "-NonInteractive", "-Command", command)
	} else {
		shell := "/bin/sh"
		if _, err := exec.LookPath("bash"); err == nil {
			shell = "bash"
		}
		cmd = exec.Command(shell, "-c", command)
	}
	configureShellCommand(cmd)
	cmd.Dir = r.options.WorkspaceDir
	cmd.Env = r.shellEnvironment()
	stdout := &limitedBuffer{limit: 6000}
	stderr := &limitedBuffer{limit: 4000}
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var err error
	timedOut := false
	select {
	case err = <-done:
	case <-runCtx.Done():
		killShellCommand(cmd)
		err = <-done
		if runCtx.Err() == context.DeadlineExceeded {
			timedOut = true
		}
	}
	result := map[string]any{
		"ok":       true,
		"stdout":   stdout.String(),
		"stderr":   stderr.String(),
		"exitCode": 0,
		"timedOut": timedOut,
	}
	if timedOut {
		result["exitCode"] = -1
		result["error"] = fmt.Sprintf("command timed out after %d seconds", timeout)
		return result
	}
	if ctx.Err() != nil {
		result["ok"] = false
		result["exitCode"] = -1
		result["error"] = "command cancelled"
		return result
	}
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			result["exitCode"] = exitErr.ExitCode()
			return result
		}
		return map[string]any{"ok": false, "error": err.Error()}
	}
	return result
}

func (r *Runner) shellEnvironment() []string {
	allowed := []string{"PATH", "SHELL", "LANG", "LC_ALL", "LC_CTYPE", "TERM", "USER", "LOGNAME", "SystemRoot", "COMSPEC", "PATHEXT", "WINDIR"}
	env := make([]string, 0, len(allowed)+6)
	for _, key := range allowed {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	env = append(env,
		"HOME="+r.options.WorkspaceHome,
		"USERPROFILE="+r.options.WorkspaceHome,
		"TMPDIR="+r.options.WorkspaceTmp,
		"TMP="+r.options.WorkspaceTmp,
		"TEMP="+r.options.WorkspaceTmp,
		"CHERRY_STUDIO_DOCTOR_WORKSPACE="+r.options.WorkspaceDir,
	)
	return env
}

type limitedBuffer struct {
	mu        sync.Mutex
	buffer    bytes.Buffer
	limit     int
	truncated bool
}

func (b *limitedBuffer) Write(data []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.limit > 0 {
		remaining := b.limit - b.buffer.Len()
		if remaining > 0 {
			if len(data) > remaining {
				_, _ = b.buffer.Write(data[:remaining])
				b.truncated = true
			} else {
				_, _ = b.buffer.Write(data)
			}
		} else if len(data) > 0 {
			b.truncated = true
		}
	}
	return len(data), nil
}

func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	text := b.buffer.String()
	if b.truncated {
		text += "\n...truncated"
	}
	return text
}

func (r *Runner) commitFix(args map[string]any) map[string]any {
	if r.committed {
		return map[string]any{"ok": false, "error": "fix was already committed"}
	}
	summary := stringOf(args["summary"])
	if summary == "" {
		summary = "Applied a verified database fix."
	}
	if r.options.General {
		if r.options.OnCommit == nil {
			return map[string]any{"ok": false, "error": "workspace apply is not configured"}
		}
		if err := r.options.OnCommit(); err != nil {
			return map[string]any{"ok": false, "error": err.Error()}
		}
		r.committed = true
		return map[string]any{"ok": true, "summary": summary}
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
	r.committed = true
	if r.options.OnCommit != nil {
		if err := r.options.OnCommit(); err != nil {
			return map[string]any{"ok": false, "error": err.Error()}
		}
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
	case "read_file", "list_files", "write_sandbox_file", "write_workspace_file", "delete_workspace_file":
		return stringOf(args["path"])
	case "run_shell":
		return collapse(stringOf(args["command"]))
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
