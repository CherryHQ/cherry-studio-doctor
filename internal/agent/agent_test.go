package agent

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/redact"
	"github.com/CherryHQ/cherry-studio-doctor/internal/testdb"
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
		}
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Errorf("decode model request: %v", err)
		}
		if len(body.Tools) != 8 {
			t.Errorf("model request carried %d tools", len(body.Tools))
		}
		message := map[string]any{"content": step.content}
		if len(step.calls) > 0 {
			var calls []map[string]any
			for callIndex, call := range step.calls {
				calls = append(calls, map[string]any{
					"id":   "call-" + string(rune('a'+callIndex)),
					"type": "function",
					"function": map[string]any{
						"name":      call.name,
						"arguments": call.arguments,
					},
				})
			}
			message["tool_calls"] = calls
		}
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{
			"choices": []map[string]any{{"message": message}},
		})
	}))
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
		OnCommit:   func() { commits++ },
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

func mustJSON(t *testing.T, value map[string]any) string {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
