package agent

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/redact"
	"github.com/CherryHQ/cherry-studio-doctor/internal/testdb"
	"github.com/CherryHQ/cherry-studio-doctor/internal/workspace"
)

type scriptedCall struct {
	name      string
	arguments string
}

type scriptedStep struct {
	content string
	calls   []scriptedCall
}

func fakeModel(t *testing.T, steps []scriptedStep) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	index := 0
	return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		mu.Lock()
		if index >= len(steps) {
			mu.Unlock()
			t.Errorf("fake model received more requests than scripted")
			writer.WriteHeader(http.StatusInternalServerError)
			return
		}
		step := steps[index]
		index++
		mu.Unlock()

		var body struct {
			Tools []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
			Stream     bool     `json:"stream"`
			ToolChoice any      `json:"tool_choice"`
			MaxTokens  *float64 `json:"max_tokens"`
		}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Errorf("decode model request: %v", err)
		}
		if len(body.Tools) != 8 {
			t.Errorf("model request carried %d tools", len(body.Tools))
		}
		if !body.Stream {
			t.Error("model request was not streamed")
		}
		if body.ToolChoice != "auto" {
			t.Errorf("model request tool_choice = %v", body.ToolChoice)
		}
		if body.MaxTokens == nil {
			t.Error("model request omitted max_tokens")
		}
		writeStreamChoice(t, writer, step.content, step.calls)
	}))
}

func writeStreamChoice(t *testing.T, writer http.ResponseWriter, content string, calls []scriptedCall) {
	t.Helper()
	writer.Header().Set("Content-Type", "text/event-stream")
	writer.WriteHeader(http.StatusOK)
	flusher, _ := writer.(http.Flusher)
	send := func(value any) {
		data, err := json.Marshal(value)
		if err != nil {
			t.Errorf("encode stream chunk: %v", err)
			return
		}
		line := append([]byte("data: "), data...)
		line = append(line, '\n', '\n')
		if _, err := writer.Write(line); err != nil {
			t.Errorf("write stream chunk: %v", err)
			return
		}
		if flusher != nil {
			flusher.Flush()
		}
	}
	chunk := func(delta map[string]any, finish any) map[string]any {
		return map[string]any{
			"id":      "chatcmpl-test",
			"object":  "chat.completion.chunk",
			"created": 1,
			"model":   "test-model",
			"choices": []map[string]any{{
				"index":         0,
				"delta":         delta,
				"finish_reason": finish,
			}},
		}
	}
	if content != "" || len(calls) == 0 {
		send(chunk(map[string]any{"role": "assistant", "content": content}, nil))
	}
	for callIndex, call := range calls {
		send(chunk(map[string]any{
			"tool_calls": []map[string]any{{
				"index": callIndex,
				"id":    "call-" + string(rune('a'+callIndex)),
				"type":  "function",
				"function": map[string]any{
					"name":      call.name,
					"arguments": call.arguments,
				},
			}},
		}, nil))
	}
	finish := "stop"
	if len(calls) > 0 {
		finish = "tool_calls"
	}
	send(chunk(map[string]any{}, finish))
}

type fixture struct {
	userData  string
	database  string
	sandbox   string
	workDir   string
	candidate model.Candidate
	events    []Event
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	userData := t.TempDir()
	database := testdb.Create(t, testdb.Options{})
	sandbox := filepath.Join(t.TempDir(), "sandbox")
	workDir := t.TempDir()
	return &fixture{
		userData:  userData,
		database:  database,
		sandbox:   sandbox,
		workDir:   workDir,
		candidate: model.Candidate{ProviderID: "test", ModelID: "test-model", BaseURL: "http://placeholder", APIKey: "sk-fixture-key"},
	}
}

func (f *fixture) run(t *testing.T, server *httptest.Server) (*Result, *Runner) {
	t.Helper()
	f.candidate.BaseURL = server.URL
	commits := 0
	runner := New(Options{
		Candidate:  f.candidate,
		UserData:   f.userData,
		Database:   f.database,
		LogsDir:    filepath.Join(f.userData, "logs"),
		SandboxDir: f.sandbox,
		WorkDir:    f.workDir,
		Findings:   []model.Finding{{Category: "database-corrupt", Severity: model.SeverityError, Summary: "test"}},
		Secrets:    secretsFor(t),
		Emit:       func(event Event) { f.events = append(f.events, event) },
		OnCommit:   func() error { commits++; return nil },
	})
	defer runner.Close()
	result, err := runner.Run(t.Context())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if commits > 1 {
		t.Fatalf("OnCommit fired %d times", commits)
	}
	return result, runner
}

func secretsFor(t *testing.T) *redact.Secrets {
	t.Helper()
	secrets := redact.New()
	secrets.Add("sk-fixture-key")
	return secrets
}

func migrationCount(t *testing.T, path string) int {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM __drizzle_migrations").Scan(&count); err != nil {
		t.Fatalf("count migrations: %v", err)
	}
	return count
}

func TestAgentCommitsSandboxFixAndFinishes(t *testing.T) {
	f := newFixture(t)
	if count := migrationCount(t, f.database); count != 0 {
		t.Fatalf("fixture should start without migrations, got %d", count)
	}
	server := fakeModel(t, []scriptedStep{
		{calls: []scriptedCall{{name: "sqlite_exec", arguments: `{"sql":"INSERT INTO __drizzle_migrations (hash, created_at) VALUES ('seed', 0)"}`}}},
		{calls: []scriptedCall{{name: "commit_fix", arguments: `{"summary":"restored migration history"}`}}},
		{calls: []scriptedCall{{name: "finish", arguments: `{"summary":"Repaired migration history."}`}}},
	})
	defer server.Close()

	result, runner := f.run(t, server)
	if !result.Fixed || !result.DBChanged {
		t.Fatalf("result = %+v", result)
	}
	if result.Summary != "Repaired migration history." || result.ToolCalls != 3 {
		t.Fatalf("result = %+v", result)
	}
	if count := migrationCount(t, f.database); count != 1 {
		t.Fatalf("live database migrations = %d", count)
	}
	if runner.committed != true {
		t.Fatal("runner did not record the commit")
	}
	seenTool := false
	for _, event := range f.events {
		if event.Kind == "tool" && event.Name == "commit_fix" {
			seenTool = event.OK
		}
	}
	if !seenTool {
		t.Fatalf("commit_fix event missing: %+v", f.events)
	}
	trace, err := os.ReadFile(filepath.Join(f.workDir, "agent-trace.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(trace), "sk-fixture-key") {
		t.Fatal("trace leaked the api key")
	}
}

func TestAgentWithoutCommitLeavesLiveDatabaseAlone(t *testing.T) {
	f := newFixture(t)
	server := fakeModel(t, []scriptedStep{
		{calls: []scriptedCall{{name: "sqlite_exec", arguments: `{"sql":"INSERT INTO __drizzle_migrations (hash, created_at) VALUES ('sandbox-only', 0)"}`}}},
		{calls: []scriptedCall{{name: "finish", arguments: `{"summary":"Could not verify a safe fix."}`}}},
	})
	defer server.Close()

	result, _ := f.run(t, server)
	if result.Fixed || result.DBChanged {
		t.Fatalf("result = %+v", result)
	}
	if count := migrationCount(t, f.database); count != 0 {
		t.Fatalf("live database changed without commit: %d", count)
	}
}

func TestAgentPlainTextReplyEndsRun(t *testing.T) {
	f := newFixture(t)
	server := fakeModel(t, []scriptedStep{{content: "Nothing to fix."}})
	defer server.Close()
	result, _ := f.run(t, server)
	if result.Summary != "Nothing to fix." || result.Fixed {
		t.Fatalf("result = %+v", result)
	}
}

func TestAgentRedactsSecretsInEvents(t *testing.T) {
	f := newFixture(t)
	server := fakeModel(t, []scriptedStep{
		{content: "Found key sk-fixture-key in a provider row."},
		{calls: []scriptedCall{{name: "finish", arguments: `{"summary":"done"}`}}},
	})
	defer server.Close()
	if _, _ = f.run(t, server); len(f.events) == 0 {
		t.Fatal("no events emitted")
	}
	for _, event := range f.events {
		if strings.Contains(event.Text+event.Summary, "sk-fixture-key") {
			t.Fatalf("event leaked the key: %+v", event)
		}
	}
}

func TestAgentEnforcesToolCallLimit(t *testing.T) {
	f := newFixture(t)
	steps := make([]scriptedStep, 0, maxIterations)
	for index := 0; index < maxIterations; index++ {
		steps = append(steps, scriptedStep{calls: []scriptedCall{
			{name: "list_files", arguments: `{"path":"."}`},
			{name: "list_files", arguments: `{"path":"."}`},
		}})
	}
	server := fakeModel(t, steps)
	defer server.Close()
	f.candidate.BaseURL = server.URL
	runner := New(Options{
		Candidate:  f.candidate,
		UserData:   f.userData,
		Database:   f.database,
		SandboxDir: f.sandbox,
		WorkDir:    f.workDir,
		Secrets:    secretsFor(t),
	})
	defer runner.Close()
	_, err := runner.Run(t.Context())
	if err == nil || !strings.Contains(err.Error(), "tool call limit") {
		t.Fatalf("err = %v", err)
	}
}

func TestAgentKeylessEndpointOmitsAuthorization(t *testing.T) {
	f := newFixture(t)
	f.candidate.APIKey = ""
	var mu sync.Mutex
	var auth string
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		mu.Lock()
		auth = request.Header.Get("Authorization")
		mu.Unlock()
		writeStreamChoice(t, writer, "Nothing to fix.", nil)
	}))
	defer server.Close()

	result, _ := f.run(t, server)
	if result.Summary != "Nothing to fix." {
		t.Fatalf("result = %+v", result)
	}
	mu.Lock()
	defer mu.Unlock()
	if auth != "" {
		t.Fatalf("keyless request sent Authorization: %q", auth)
	}
}

func TestAgentCancellationStopsRun(t *testing.T) {
	f := newFixture(t)
	entered := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Type", "text/event-stream")
		writer.WriteHeader(http.StatusOK)
		if flusher, ok := writer.(http.Flusher); ok {
			flusher.Flush()
		}
		close(entered)
		<-request.Context().Done()
	}))
	defer server.Close()
	f.candidate.BaseURL = server.URL
	runner := New(Options{
		Candidate:  f.candidate,
		UserData:   f.userData,
		Database:   f.database,
		SandboxDir: f.sandbox,
		WorkDir:    f.workDir,
		Secrets:    secretsFor(t),
	})
	defer runner.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	errorsCh := make(chan error, 1)
	go func() {
		_, err := runner.Run(ctx)
		errorsCh <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("request never reached the model server")
	}
	cancel()
	select {
	case err := <-errorsCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not stop after cancellation")
	}
}

func TestAgentEnforcesIterationLimit(t *testing.T) {
	f := newFixture(t)
	steps := make([]scriptedStep, 0, maxIterations)
	for index := 0; index < maxIterations; index++ {
		steps = append(steps, scriptedStep{calls: []scriptedCall{{
			name: "list_files", arguments: `{}`,
		}}})
	}
	server := fakeModel(t, steps)
	defer server.Close()
	f.candidate.BaseURL = server.URL
	runner := New(Options{
		Candidate:  f.candidate,
		UserData:   f.userData,
		Database:   f.database,
		SandboxDir: f.sandbox,
		WorkDir:    f.workDir,
		Secrets:    secretsFor(t),
	})
	defer runner.Close()
	_, err := runner.Run(t.Context())
	if err == nil || !strings.Contains(err.Error(), "iterations") {
		t.Fatalf("err = %v", err)
	}
}

func TestToolsStayInsideAllowedAreas(t *testing.T) {
	userData := t.TempDir()
	sandbox := t.TempDir()
	runner := New(Options{UserData: userData, SandboxDir: sandbox, WorkDir: t.TempDir()})
	defer runner.Close()

	forbidden := []struct {
		name string
		args map[string]any
	}{
		{"read_file", map[string]any{"path": "../outside"}},
		{"list_files", map[string]any{"path": "a/../../outside"}},
		{"write_sandbox_file", map[string]any{"path": "../escape.txt", "content": "x"}},
		{"sqlite_exec", map[string]any{"sql": "ATTACH DATABASE '/tmp/x' AS x"}},
		{"sqlite_exec", map[string]any{"sql": "VACUUM INTO '/tmp/x'"}},
		{"sqlite_read", map[string]any{"sql": "DELETE FROM preference"}},
		{"unknown_tool", map[string]any{}},
	}
	for _, testCase := range forbidden {
		result := runner.execute(t.Context(), testCase.name, mustJSON(t, testCase.args))
		if result["ok"] == true {
			t.Fatalf("%s %v was allowed: %v", testCase.name, testCase.args, result)
		}
	}

	allowed := runner.execute(t.Context(), "write_sandbox_file", `{"path":"notes/fix.md","content":"hello"}`)
	if allowed["ok"] != true {
		t.Fatalf("sandbox write failed: %v", allowed)
	}
	if _, err := os.Stat(filepath.Join(sandbox, "notes", "fix.md")); err != nil {
		t.Fatal(err)
	}
}

func TestCommitFixRequiresSandboxDatabase(t *testing.T) {
	runner := New(Options{
		Database:   filepath.Join(t.TempDir(), "live.sqlite"),
		SandboxDir: t.TempDir(),
		WorkDir:    t.TempDir(),
	})
	defer runner.Close()
	result := runner.commitFix(nil)
	if result["ok"] == true {
		t.Fatalf("commit without a sandbox database succeeded: %v", result)
	}
}

func TestQueryGuards(t *testing.T) {
	reads := map[string]bool{
		"SELECT 1":                             true,
		"select * from preference;":            true,
		"PRAGMA integrity_check":               true,
		"WITH x AS (SELECT 1) SELECT * FROM x": true,
		"DELETE FROM preference":               false,
		"SELECT 1; DELETE FROM preference":     false,
		"":                                     false,
	}
	for query, ok := range reads {
		if (checkReadQuery(query) == nil) != ok {
			t.Fatalf("checkReadQuery(%q) = %v", query, checkReadQuery(query))
		}
	}
	writes := map[string]bool{
		"INSERT INTO t VALUES (1)":  true,
		"UPDATE t SET a = 1":        true,
		"PRAGMA journal_mode = WAL": true,
		"SELECT 1":                  false,
		"ATTACH DATABASE 'x' AS y":  false,
		"VACUUM INTO 'copy.sqlite'": false,
		"":                          false,
	}
	for query, ok := range writes {
		if (checkWriteQuery(query) == nil) != ok {
			t.Fatalf("checkWriteQuery(%q) = %v", query, checkWriteQuery(query))
		}
	}
}

func fakeGeneralModel(t *testing.T, steps []scriptedStep) *httptest.Server {
	t.Helper()
	var mu sync.Mutex
	index := 0
	return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		mu.Lock()
		if index >= len(steps) {
			mu.Unlock()
			t.Errorf("fake general model received more requests than scripted")
			writer.WriteHeader(http.StatusInternalServerError)
			return
		}
		step := steps[index]
		index++
		mu.Unlock()

		var body struct {
			Tools []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
			Stream     bool     `json:"stream"`
			ToolChoice any      `json:"tool_choice"`
			MaxTokens  *float64 `json:"max_tokens"`
		}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Errorf("decode model request: %v", err)
		}
		if len(body.Tools) != 10 {
			t.Errorf("general model request carried %d tools", len(body.Tools))
		}
		names := map[string]bool{}
		for _, tool := range body.Tools {
			names[tool.Function.Name] = true
		}
		for _, want := range []string{"run_shell", "write_workspace_file", "delete_workspace_file", "commit_fix"} {
			if !names[want] {
				t.Errorf("general tool definitions missing %q", want)
			}
		}
		if names["write_sandbox_file"] {
			t.Error("general tool definitions still include write_sandbox_file")
		}
		if !body.Stream || body.ToolChoice != "auto" || body.MaxTokens == nil {
			t.Errorf("general model request options = stream:%v tool_choice:%v max_tokens:%v", body.Stream, body.ToolChoice, body.MaxTokens)
		}
		writeStreamChoice(t, writer, step.content, step.calls)
	}))
}

type generalFixture struct {
	userData string
	dbPath   string
	workDir  string
	ws       *workspace.Workspace
	events   []Event
}

func newGeneralFixture(t *testing.T) *generalFixture {
	t.Helper()
	userData := t.TempDir()
	dbPath := filepath.Join(userData, "Data", "cherrystudio.sqlite")
	if err := testdb.Ensure(dbPath, testdb.Options{}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(userData, "config.json"), []byte(`{"theme":"light"}`), 0o640); err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	ws, err := workspace.New(workspace.Options{
		UserData: userData,
		DBPath:   dbPath,
		Root:     filepath.Join(base, "workspace"),
		Home:     filepath.Join(base, "home"),
		Tmp:      filepath.Join(base, "tmp"),
		UndoDir:  filepath.Join(base, "undo"),
	})
	if err != nil {
		t.Fatal(err)
	}
	return &generalFixture{userData: userData, dbPath: dbPath, workDir: t.TempDir(), ws: ws}
}

func (f *generalFixture) runner(server *httptest.Server, commits *int) *Runner {
	secrets := redact.New()
	secrets.Add("sk-fixture-key")
	options := Options{
		Candidate:     model.Candidate{ProviderID: "test", ModelID: "test-model", BaseURL: server.URL, APIKey: "sk-fixture-key"},
		UserData:      f.ws.Root(),
		Database:      f.ws.DBPath(),
		LogsDir:       filepath.Join(f.userData, "logs"),
		SandboxDir:    filepath.Join(f.workDir, "sandbox"),
		WorkDir:       f.workDir,
		Findings:      []model.Finding{{Category: "database-corrupt", Severity: model.SeverityError, Summary: "test"}},
		Secrets:       secrets,
		Emit:          func(event Event) { f.events = append(f.events, event) },
		General:       true,
		WorkspaceDir:  f.ws.Root(),
		WorkspaceDB:   f.ws.DBPath(),
		WorkspaceHome: f.ws.Home(),
		WorkspaceTmp:  f.ws.Tmp(),
	}
	if commits != nil {
		options.OnCommit = func() error {
			*commits = *commits + 1
			_, err := f.ws.Apply()
			return err
		}
	}
	return New(options)
}

func TestGeneralAgentShellWorkspaceAndCommit(t *testing.T) {
	f := newGeneralFixture(t)
	command := `printf '%s' "$HOME" > where-home.txt && printf '%s' "$TMPDIR" > where-tmp.txt`
	if runtime.GOOS == "windows" {
		command = `Set-Content -NoNewline where-home.txt $env:HOME; Set-Content -NoNewline where-tmp.txt $env:TMPDIR`
	}
	server := fakeGeneralModel(t, []scriptedStep{
		{calls: []scriptedCall{{name: "run_shell", arguments: mustJSON(t, map[string]any{"command": command})}}},
		{calls: []scriptedCall{{name: "write_workspace_file", arguments: `{"path":"config.json","content":"{\"theme\":\"dark\"}"}`}}},
		{calls: []scriptedCall{{name: "sqlite_exec", arguments: `{"sql":"INSERT INTO __drizzle_migrations (hash, created_at) VALUES ('general', 0)"}`}}},
		{calls: []scriptedCall{{name: "commit_fix", arguments: `{"summary":"general workspace fix"}`}}},
		{calls: []scriptedCall{{name: "finish", arguments: `{"summary":"Fixed config and migrations."}`}}},
	})
	defer server.Close()
	commits := 0
	runner := f.runner(server, &commits)
	defer runner.Close()
	result, err := runner.Run(t.Context())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if !result.Fixed || commits != 1 {
		t.Fatalf("result = %+v commits = %d", result, commits)
	}
	config, err := os.ReadFile(filepath.Join(f.userData, "config.json"))
	if err != nil || string(config) != `{"theme":"dark"}` {
		t.Fatalf("live config = %q err=%v", config, err)
	}
	if count := migrationCount(t, f.dbPath); count != 1 {
		t.Fatalf("live migrations = %d", count)
	}
	home, err := os.ReadFile(filepath.Join(f.userData, "where-home.txt"))
	if err != nil || string(home) != f.ws.Home() {
		t.Fatalf("shell HOME = %q err=%v", home, err)
	}
	tmp, err := os.ReadFile(filepath.Join(f.userData, "where-tmp.txt"))
	if err != nil || string(tmp) != f.ws.Tmp() {
		t.Fatalf("shell TMPDIR = %q err=%v", tmp, err)
	}
	if err := workspace.RestoreUndo(f.ws.UndoDir()); err != nil {
		t.Fatalf("restore undo: %v", err)
	}
	config, err = os.ReadFile(filepath.Join(f.userData, "config.json"))
	if err != nil || string(config) != `{"theme":"light"}` {
		t.Fatalf("restored config = %q err=%v", config, err)
	}
	if _, err := os.Stat(filepath.Join(f.userData, "where-home.txt")); !os.IsNotExist(err) {
		t.Fatalf("added shell file survived undo: %v", err)
	}
	if count := migrationCount(t, f.dbPath); count != 0 {
		t.Fatalf("restored migrations = %d", count)
	}
}

func TestGeneralAgentWorkspaceIsolationWithoutCommit(t *testing.T) {
	f := newGeneralFixture(t)
	server := fakeGeneralModel(t, []scriptedStep{
		{calls: []scriptedCall{{name: "write_workspace_file", arguments: `{"path":"config.json","content":"{\"theme\":\"dark\"}"}`}}},
		{calls: []scriptedCall{{name: "finish", arguments: `{"summary":"Could not commit."}`}}},
	})
	defer server.Close()
	commits := 0
	runner := f.runner(server, &commits)
	defer runner.Close()
	result, err := runner.Run(t.Context())
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if result.Fixed || commits != 0 {
		t.Fatalf("result = %+v commits = %d", result, commits)
	}
	liveConfig, err := os.ReadFile(filepath.Join(f.userData, "config.json"))
	if err != nil || string(liveConfig) != `{"theme":"light"}` {
		t.Fatalf("live config changed without commit: %q err=%v", liveConfig, err)
	}
	workspaceConfig, err := os.ReadFile(filepath.Join(f.ws.Root(), "config.json"))
	if err != nil || string(workspaceConfig) != `{"theme":"dark"}` {
		t.Fatalf("workspace config = %q err=%v", workspaceConfig, err)
	}
}

func TestGeneralAgentGuardsWorkspaceTargets(t *testing.T) {
	f := newGeneralFixture(t)
	outside := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(f.ws.Root(), "escape-link")); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		t.Errorf("model should not be called: %s", request.URL.Path)
		writer.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	runner := f.runner(server, nil)
	defer runner.Close()
	forbidden := []struct {
		name string
		args map[string]any
	}{
		{"write_workspace_file", map[string]any{"path": "Data/cherrystudio.sqlite", "content": "x"}},
		{"delete_workspace_file", map[string]any{"path": "Data/cherrystudio.sqlite"}},
		{"write_workspace_file", map[string]any{"path": "escape-link", "content": "changed"}},
		{"read_file", map[string]any{"path": "escape-link"}},
		{"delete_workspace_file", map[string]any{"path": "escape-link"}},
		{"write_workspace_file", map[string]any{"path": "../escape.txt", "content": "x"}},
	}
	for _, testCase := range forbidden {
		result := runner.execute(t.Context(), testCase.name, mustJSON(t, testCase.args))
		if result["ok"] == true {
			t.Fatalf("%s %v was allowed: %v", testCase.name, testCase.args, result)
		}
	}
	content, err := os.ReadFile(outside)
	if err != nil || string(content) != "outside" {
		t.Fatalf("outside file changed: %q err=%v", content, err)
	}
	nonGeneral := New(Options{UserData: t.TempDir(), SandboxDir: t.TempDir(), WorkDir: t.TempDir()})
	defer nonGeneral.Close()
	if result := nonGeneral.execute(t.Context(), "run_shell", `{"command":"echo hi"}`); result["ok"] == true {
		t.Fatalf("non-general run_shell was allowed: %v", result)
	}
}

func TestGeneralAgentShellTimeoutKillsProcessTree(t *testing.T) {
	f := newGeneralFixture(t)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		t.Errorf("model should not be called")
		writer.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	runner := f.runner(server, nil)
	defer runner.Close()
	command := `sleep 30; echo after`
	if runtime.GOOS == "windows" {
		command = `Start-Sleep -Seconds 30; Write-Output after`
	}
	start := time.Now()
	result := runner.execute(t.Context(), "run_shell", mustJSON(t, map[string]any{"command": command, "timeout_seconds": 1}))
	elapsed := time.Since(start)
	if result["timedOut"] != true {
		t.Fatalf("result = %v", result)
	}
	if elapsed > 5*time.Second {
		t.Fatalf("timed out command took %s", elapsed)
	}
}

func TestGeneralAgentCommitErrorIsReported(t *testing.T) {
	f := newGeneralFixture(t)
	runner := New(Options{
		UserData:     f.ws.Root(),
		Database:     f.ws.DBPath(),
		SandboxDir:   filepath.Join(f.workDir, "sandbox"),
		WorkDir:      f.workDir,
		General:      true,
		WorkspaceDir: f.ws.Root(),
		WorkspaceDB:  f.ws.DBPath(),
		OnCommit:     func() error { return errors.New("apply rejected") },
	})
	defer runner.Close()
	result := runner.execute(t.Context(), "commit_fix", `{"summary":"apply"}`)
	if result["ok"] == true || !strings.Contains(result["error"].(string), "apply rejected") {
		t.Fatalf("result = %v", result)
	}
	if runner.committed {
		t.Fatal("runner marked a rejected commit as committed")
	}
}

func TestLimitedBufferTruncates(t *testing.T) {
	buffer := &limitedBuffer{limit: 8}
	if _, err := buffer.Write([]byte("0123456789")); err != nil {
		t.Fatal(err)
	}
	if got := buffer.String(); got != "01234567\n...truncated" {
		t.Fatalf("buffer = %q", got)
	}
}

func mustJSON(t *testing.T, value map[string]any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
