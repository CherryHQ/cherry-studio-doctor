package session

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CherryHQ/cherry-studio-doctor/internal/fileperm"
	"github.com/CherryHQ/cherry-studio-doctor/internal/ledger"
	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/occupancy"
	"github.com/CherryHQ/cherry-studio-doctor/internal/paths"
	"github.com/CherryHQ/cherry-studio-doctor/internal/proc"
	"github.com/CherryHQ/cherry-studio-doctor/internal/providers"
	"github.com/CherryHQ/cherry-studio-doctor/internal/sqliterepair"
	"github.com/CherryHQ/cherry-studio-doctor/internal/testdb"
)

type agentCall struct {
	name      string
	arguments string
}

type agentStep struct {
	content string
	calls   []agentCall
	status  int
}

type fakeModel struct {
	mu          sync.Mutex
	steps       []agentStep
	index       int
	probes      int
	models      []string
	failModels  map[string]bool
	authHeaders []string
}

func (f *fakeModel) handler(t *testing.T) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			if f.models == nil {
				writer.WriteHeader(http.StatusNotFound)
				return
			}
			data := make([]map[string]any, 0, len(f.models))
			for _, id := range f.models {
				data = append(data, map[string]any{"id": id})
			}
			writer.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(writer).Encode(map[string]any{"data": data})
			return
		}
		var body map[string]any
		if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
			t.Errorf("decode model request: %v", err)
		}
		f.mu.Lock()
		f.authHeaders = append(f.authHeaders, request.Header.Get("Authorization"))
		f.mu.Unlock()
		if toolChoice, ok := body["tool_choice"].(map[string]any); ok {
			f.mu.Lock()
			f.probes++
			f.mu.Unlock()
			if name, ok := body["model"].(string); ok && f.failModels[name] {
				writeChoice(t, writer, http.StatusOK, map[string]any{})
				return
			}
			message := map[string]any{
				"content": "",
				"tool_calls": []map[string]any{{
					"id":       "probe-1",
					"type":     "function",
					"function": map[string]any{"name": toolChoice["function"].(map[string]any)["name"], "arguments": `{"ready":true}`},
				}},
			}
			writeChoice(t, writer, http.StatusOK, message)
			return
		}
		f.mu.Lock()
		if f.index >= len(f.steps) {
			f.mu.Unlock()
			t.Errorf("model received an unscripted request")
			writer.WriteHeader(http.StatusInternalServerError)
			return
		}
		step := f.steps[f.index]
		f.index++
		f.mu.Unlock()
		if step.status != 0 {
			writer.WriteHeader(step.status)
			return
		}
		writeStreamChoice(t, writer, step.content, step.calls)
	}
}

func writeStreamChoice(t *testing.T, writer http.ResponseWriter, content string, calls []agentCall) {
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

func writeChoice(t *testing.T, writer http.ResponseWriter, status int, message map[string]any) {
	t.Helper()
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(map[string]any{"choices": []map[string]any{{"message": message}}})
}

type env struct {
	userData string
	baseURL  string
	fake     *fakeModel
	session  *Session
}

func newEnv(t *testing.T, steps []agentStep, options testdb.Options, configure ...func(*fakeModel)) *env {
	t.Helper()
	fake := &fakeModel{steps: steps}
	for _, apply := range configure {
		apply(fake)
	}
	server := httptest.NewServer(fake.handler(t))
	t.Cleanup(server.Close)
	options.BaseURL = server.URL
	if options.Provider == "" {
		options.Provider = "test-provider"
	}
	if options.ModelID == "" {
		options.ModelID = "test-model"
	}
	if options.APIKey == "" {
		options.APIKey = "sk-test-key-1234567890"
	}
	home := t.TempDir()
	userData := t.TempDir()
	if err := testdb.Ensure(filepath.Join(userData, "Data", "cherrystudio.sqlite"), options); err != nil {
		t.Fatal(err)
	}
	session, err := New(Config{
		Platform:     paths.Linux,
		Home:         home,
		Env:          map[string]string{},
		UserData:     userData,
		SessionDir:   filepath.Join(t.TempDir(), "doctor-session"),
		SkipRelaunch: true,
		Headless:     true,
		Locale:       "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	return &env{userData: userData, baseURL: server.URL, fake: fake, session: session}
}

func (e *env) databasePath() string {
	return filepath.Join(e.userData, "Data", "cherrystudio.sqlite")
}

func (e *env) migrationCount(t *testing.T) int {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+e.databasePath())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM __drizzle_migrations").Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func insertMigrationSQL() string {
	return `{"sql":"INSERT INTO __drizzle_migrations (hash, created_at) VALUES ('seed', 0)"}`
}

func TestPrepareRefusesWhileARestoreIsRunning(t *testing.T) {
	e := newEnv(t, nil, testdb.Options{})
	e.session.restoreMu.Lock()
	err := e.session.Prepare(t.Context(), true)
	e.session.restoreMu.Unlock()
	if err == nil {
		t.Fatal("prepare must not run while a restore holds the lock")
	}
}

func TestPrepareValidatesTheConfiguredModel(t *testing.T) {
	e := newEnv(t, nil, testdb.Options{})
	if err := e.session.Prepare(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	snapshot := e.session.Snapshot()
	if snapshot.Phase != PhaseReady {
		t.Fatalf("phase = %s, error = %s", snapshot.Phase, snapshot.Error)
	}
	if snapshot.Recommended != "test-provider::test-model" {
		t.Fatalf("recommended = %q", snapshot.Recommended)
	}
	if len(snapshot.Findings) == 0 {
		t.Fatal("expected findings")
	}
	if len(snapshot.Candidates) != 1 || snapshot.Candidates[0].Status != "ok" {
		t.Fatalf("candidates = %+v", snapshot.Candidates)
	}
	if len(snapshot.Attempts) != 1 || !snapshot.Attempts[0].OK {
		t.Fatalf("attempts = %+v", snapshot.Attempts)
	}
}

func TestPrepareDiscoversExtraProviderModels(t *testing.T) {
	e := newEnv(t, nil, testdb.Options{}, func(fake *fakeModel) {
		fake.models = []string{"test-model", "gpt-4.1-mini", "text-embedding-3-small"}
		fake.failModels = map[string]bool{"test-model": true}
	})
	if err := e.session.Prepare(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	snapshot := e.session.Snapshot()
	if snapshot.Phase != PhaseReady {
		t.Fatalf("phase = %s, error = %s", snapshot.Phase, snapshot.Error)
	}
	if snapshot.Recommended != "test-provider::gpt-4.1-mini" {
		t.Fatalf("recommended = %q", snapshot.Recommended)
	}
	discovered := false
	for _, candidate := range snapshot.Candidates {
		if candidate.ModelID == "text-embedding-3-small" {
			t.Fatalf("non-chat model was not filtered: %+v", candidate)
		}
		if candidate.ModelID == "gpt-4.1-mini" {
			if !candidate.Discovered || candidate.Status != "ok" {
				t.Fatalf("candidate = %+v", candidate)
			}
			discovered = true
		}
	}
	if !discovered {
		t.Fatalf("discovered candidate missing: %+v", snapshot.Candidates)
	}
}

func TestPrepareDiscoversModelsWhenNoneAreConfigured(t *testing.T) {
	e := newEnv(t, nil, testdb.Options{}, func(fake *fakeModel) {
		fake.models = []string{"gpt-4.1-mini"}
	})
	db, err := sql.Open("sqlite", "file:"+e.databasePath())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DELETE FROM user_model"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err := e.session.Prepare(t.Context(), false); err != nil {
		t.Fatalf("prepare: %v", err)
	}
	snapshot := e.session.Snapshot()
	if snapshot.Phase != PhaseReady || snapshot.Recommended != "test-provider::gpt-4.1-mini" {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if len(snapshot.Candidates) != 1 || !snapshot.Candidates[0].Discovered || snapshot.Candidates[0].Status != "ok" {
		t.Fatalf("candidates = %+v", snapshot.Candidates)
	}
}

func TestPrepareAllowsManualModelWithoutUsableProvider(t *testing.T) {
	e := newEnv(t, []agentStep{
		{calls: []agentCall{{name: "sqlite_exec", arguments: insertMigrationSQL()}}},
		{calls: []agentCall{{name: "commit_fix", arguments: `{"summary":"restored migration history"}`}}},
		{calls: []agentCall{{name: "finish", arguments: `{"summary":"Repaired."}`}}},
	}, testdb.Options{}, func(fake *fakeModel) {
		fake.failModels = map[string]bool{"manual-bad": true}
	})
	db, err := sql.Open("sqlite", "file:"+e.databasePath())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("UPDATE user_provider SET is_enabled = 0"); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err := e.session.Prepare(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	snapshot := e.session.Snapshot()
	if snapshot.Phase != PhaseReady || len(snapshot.Candidates) != 0 {
		t.Fatalf("snapshot = %+v", snapshot)
	}

	label, err := e.session.AddManualModel(t.Context(), ManualModelRequest{
		Provider: "local",
		Model:    "manual-model",
		BaseURL:  e.baseURL + "/chat/completions/",
	})
	if err != nil {
		t.Fatalf("add manual model: %v", err)
	}
	if label != "local::manual-model" {
		t.Fatalf("label = %q", label)
	}
	snapshot = e.session.Snapshot()
	if snapshot.Selected != label || len(snapshot.Candidates) != 1 {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	candidate := snapshot.Candidates[0]
	if !candidate.IsUserAdded || candidate.Status != "ok" || candidate.ProviderName != "local" {
		t.Fatalf("candidate = %+v", candidate)
	}
	if len(snapshot.Attempts) != 1 || !snapshot.Attempts[0].OK {
		t.Fatalf("attempts = %+v", snapshot.Attempts)
	}
	e.fake.mu.Lock()
	authHeaders := append([]string(nil), e.fake.authHeaders...)
	e.fake.mu.Unlock()
	if len(authHeaders) != 1 || authHeaders[0] != "" {
		t.Fatalf("manual request sent unexpected auth headers: %+v", authHeaders)
	}

	if _, err := e.session.AddManualModel(t.Context(), ManualModelRequest{
		Provider: "local",
		Model:    "manual-bad",
		BaseURL:  e.baseURL,
		APIKey:   "sk-manual-secret-1234567890",
	}); err == nil {
		t.Fatal("expected manual validation failure")
	}
	snapshot = e.session.Snapshot()
	if len(snapshot.Candidates) != 2 || snapshot.Candidates[1].Status != "failed" || snapshot.Candidates[1].Reason == "" {
		t.Fatalf("candidates = %+v", snapshot.Candidates)
	}
	if strings.Contains(snapshot.Candidates[1].Reason, "sk-manual-secret-1234567890") {
		t.Fatalf("API key leaked into candidate reason: %+v", snapshot.Candidates[1])
	}
	encoded, err := json.Marshal(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "sk-manual-secret-1234567890") {
		t.Fatal("API key leaked into snapshot JSON")
	}

	if err := e.session.Start(t.Context(), StartRequest{Model: label}); err != nil {
		t.Fatalf("start with manual model: %v", err)
	}
	snapshot = e.session.Snapshot()
	if snapshot.Phase != PhaseSucceeded || snapshot.ModelRef != label {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if e.migrationCount(t) != 1 {
		t.Fatal("manual model repair did not reach the database")
	}
	e.fake.mu.Lock()
	authHeaders = append([]string(nil), e.fake.authHeaders...)
	e.fake.mu.Unlock()
	if len(authHeaders) < 5 || authHeaders[0] != "" || authHeaders[1] == "" {
		t.Fatalf("auth headers = %+v", authHeaders)
	}
	for _, header := range authHeaders[2:] {
		if header != "" {
			t.Fatalf("manual model request sent unexpected auth header: %q", header)
		}
	}
}

func TestManualModelCandidate(t *testing.T) {
	s := &Session{registry: providers.LoadRegistry(""), cfg: Config{Locale: "en"}}

	known, err := s.manualCandidate(ManualModelRequest{Provider: "cherryin", Model: "gpt-4.1"})
	if err != nil {
		t.Fatal(err)
	}
	if known.ProviderID != "cherryin" || known.PresetProviderID == nil || *known.PresetProviderID != "cherryin" {
		t.Fatalf("known candidate = %+v", known)
	}
	if known.ProviderName != "CherryIN" || known.BaseURL == "" {
		t.Fatalf("known candidate = %+v", known)
	}
	if !known.IsUserAdded {
		t.Fatalf("known candidate = %+v", known)
	}

	named, err := s.manualCandidate(ManualModelRequest{Provider: "CherryIN", Model: "gpt-4.1", BaseURL: "http://127.0.0.1:8000/v1/chat/completions/"})
	if err != nil {
		t.Fatal(err)
	}
	if named.ProviderID != "cherryin" || named.BaseURL != "http://127.0.0.1:8000/v1" {
		t.Fatalf("named candidate = %+v", named)
	}

	noHash, err := s.manualCandidate(ManualModelRequest{Provider: "custom", Model: "qwen", BaseURL: "http://127.0.0.1:8000/v1/#"})
	if err != nil {
		t.Fatal(err)
	}
	if noHash.BaseURL != "http://127.0.0.1:8000/v1#" {
		t.Fatalf("hash candidate = %+v", noHash)
	}

	for _, request := range []ManualModelRequest{
		{Provider: "", Model: "qwen"},
		{Provider: "custom", Model: ""},
		{Provider: "a::b", Model: "qwen", BaseURL: "http://127.0.0.1:8000"},
		{Provider: "custom", Model: "qwen"},
		{Provider: "custom", Model: "qwen", BaseURL: "ftp://127.0.0.1:8000"},
		{Provider: "custom", Model: "qwen", BaseURL: "http://user:pass@127.0.0.1:8000"},
		{Provider: "custom", Model: "qwen", BaseURL: "http://127.0.0.1:8000?x=1"},
	} {
		if _, err := s.manualCandidate(request); err == nil {
			t.Fatalf("expected error for %+v", request)
		}
	}
}

func TestAddManualModelRequiresReadyPhase(t *testing.T) {
	e := newEnv(t, nil, testdb.Options{})
	if _, err := e.session.AddManualModel(t.Context(), ManualModelRequest{
		Provider: "local",
		Model:    "manual-model",
		BaseURL:  e.baseURL,
	}); err == nil {
		t.Fatal("expected error before prepare")
	}
	if len(e.session.Snapshot().Candidates) != 0 {
		t.Fatal("manual model must not be added before prepare")
	}
}

func TestPrepareReportsMissingDatabase(t *testing.T) {
	home := t.TempDir()
	userData := t.TempDir()
	session, err := New(Config{
		Platform:   paths.Linux,
		Home:       home,
		Env:        map[string]string{},
		UserData:   userData,
		SessionDir: filepath.Join(t.TempDir(), "doctor-session"),
		Headless:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Prepare(t.Context(), false); err == nil {
		t.Fatal("expected a missing-database error")
	}
	snapshot := session.Snapshot()
	if snapshot.Phase != PhaseFailed || len(snapshot.Findings) == 0 || snapshot.Findings[0].Category != "database-missing" {
		t.Fatalf("snapshot = %+v", snapshot)
	}
}

func TestStartupCheckSkipsProbeFromFailureDialog(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "launched")
	script := filepath.Join(t.TempDir(), "launch.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\ntouch "+marker+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	session, err := New(Config{
		Platform:         paths.Linux,
		Home:             t.TempDir(),
		Env:              map[string]string{},
		UserData:         t.TempDir(),
		SessionDir:       filepath.Join(t.TempDir(), "doctor-session"),
		Executable:       script,
		Locale:           "en",
		BootCheckSeconds: 5,
		SkipBootCheck:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if healthy, _ := session.startupCheck(); healthy {
		t.Fatal("a launch from the startup failure dialog must not report healthy")
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("the startup probe launched the app")
	}
}

func TestStartRepairsCommitsAndSucceeds(t *testing.T) {
	e := newEnv(t, []agentStep{
		{calls: []agentCall{{name: "sqlite_exec", arguments: insertMigrationSQL()}}},
		{calls: []agentCall{{name: "commit_fix", arguments: `{"summary":"restored migration history"}`}}},
		{calls: []agentCall{{name: "finish", arguments: `{"summary":"Repaired."}`}}},
	}, testdb.Options{})
	if err := e.session.Prepare(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if err := e.session.Start(t.Context(), StartRequest{}); err != nil {
		t.Fatalf("start: %v", err)
	}
	snapshot := e.session.Snapshot()
	if snapshot.Phase != PhaseSucceeded {
		t.Fatalf("phase = %s, error = %s", snapshot.Phase, snapshot.Error)
	}
	if snapshot.Outcome != "succeeded" || snapshot.ReportPath == "" || snapshot.Backup == nil {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if e.migrationCount(t) != 1 {
		t.Fatal("live database was not repaired")
	}
	if _, err := os.Stat(snapshot.ReportPath); err != nil {
		t.Fatal(err)
	}
	state := ledger.Load(snapshot.SessionDir)
	if state == nil || state.State != ledger.Succeeded {
		t.Fatalf("ledger state = %+v", state)
	}
}

func TestRollbackAfterSuccessRestoresTheDatabase(t *testing.T) {
	e := newEnv(t, []agentStep{
		{calls: []agentCall{{name: "sqlite_exec", arguments: insertMigrationSQL()}}},
		{calls: []agentCall{{name: "commit_fix", arguments: `{"summary":"restored migration history"}`}}},
		{calls: []agentCall{{name: "finish", arguments: `{"summary":"Repaired."}`}}},
	}, testdb.Options{})
	if err := e.session.Prepare(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if err := e.session.Start(t.Context(), StartRequest{}); err != nil {
		t.Fatalf("start: %v", err)
	}
	if !e.session.Snapshot().CanRollback {
		t.Fatal("a succeeded repair should offer a manual rollback")
	}
	if err := e.session.Rollback(); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	snapshot := e.session.Snapshot()
	if snapshot.Phase != PhaseRolledBack || snapshot.Rollback == "" {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if snapshot.Outcome != "rolled back" {
		t.Fatalf("outcome = %q, want the user-requested rollback marker", snapshot.Outcome)
	}
	if e.migrationCount(t) != 0 {
		t.Fatal("manual rollback did not restore the database")
	}
	state := ledger.Load(snapshot.SessionDir)
	if state == nil || state.State != ledger.RolledBack {
		t.Fatalf("ledger state = %+v", state)
	}
}

func TestStartRequiresConfirmation(t *testing.T) {
	e := newEnv(t, []agentStep{
		{calls: []agentCall{{name: "sqlite_exec", arguments: insertMigrationSQL()}}},
		{calls: []agentCall{{name: "commit_fix", arguments: `{"summary":"restored migration history"}`}}},
		{calls: []agentCall{{name: "finish", arguments: `{"summary":"Repaired."}`}}},
	}, testdb.Options{})
	e.session.cfg.Headless = false
	if err := e.session.Prepare(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	for _, request := range []StartRequest{{}, {Risk: "yes"}} {
		err := e.session.Start(t.Context(), request)
		if err == nil || !strings.Contains(err.Error(), "risk confirmation") {
			t.Fatalf("request %+v: err = %v", request, err)
		}
		if e.session.Snapshot().Phase != PhaseReady {
			t.Fatalf("phase = %s", e.session.Snapshot().Phase)
		}
	}
	if err := e.session.Start(t.Context(), StartRequest{Confirmed: true}); err != nil {
		t.Fatalf("confirmed start: %v", err)
	}
	if got := e.migrationCount(t); got != 1 {
		t.Fatalf("migration count = %d", got)
	}
}

func TestStartRollsBackWhenTheRepairFailsAfterCommit(t *testing.T) {
	e := newEnv(t, []agentStep{
		{calls: []agentCall{{name: "sqlite_exec", arguments: insertMigrationSQL()}}},
		{calls: []agentCall{{name: "commit_fix", arguments: `{"summary":"attempted fix"}`}}},
		{status: http.StatusInternalServerError},
	}, testdb.Options{})
	if err := e.session.Prepare(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if err := e.session.Start(t.Context(), StartRequest{}); err == nil {
		t.Fatal("expected the repair to fail")
	}
	snapshot := e.session.Snapshot()
	if snapshot.Phase != PhaseRolledBack {
		t.Fatalf("phase = %s, error = %s", snapshot.Phase, snapshot.Error)
	}
	if snapshot.Outcome != "failed and rolled back" {
		t.Fatalf("outcome = %q, want the verification-failure marker", snapshot.Outcome)
	}
	if snapshot.Rollback == "" {
		t.Fatal("rollback location missing")
	}
	if e.migrationCount(t) != 0 {
		t.Fatal("rollback did not restore the database")
	}
	state := ledger.Load(snapshot.SessionDir)
	if state == nil || state.State != ledger.RolledBack {
		t.Fatalf("ledger state = %+v", state)
	}
}

func TestStartFailsWithoutACommitAndKeepsTheDatabase(t *testing.T) {
	e := newEnv(t, []agentStep{
		{calls: []agentCall{{name: "sqlite_exec", arguments: insertMigrationSQL()}}},
		{calls: []agentCall{{name: "finish", arguments: `{"summary":"Gave up."}`}}},
	}, testdb.Options{})
	if err := e.session.Prepare(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if err := e.session.Start(t.Context(), StartRequest{}); err == nil {
		t.Fatal("expected a failure without a committed fix")
	}
	snapshot := e.session.Snapshot()
	if snapshot.Phase != PhaseFailed {
		t.Fatalf("phase = %s", snapshot.Phase)
	}
	if snapshot.ReportPath == "" {
		t.Fatal("failure report missing")
	}
	if e.migrationCount(t) != 0 {
		t.Fatal("live database changed without a commit")
	}
}

func TestGeneralFallbackRunsAfterStandardRepairFailsAndRollsBack(t *testing.T) {
	e := newEnv(t, []agentStep{
		{calls: []agentCall{{name: "finish", arguments: `{"summary":"Standard repair could not fix this."}`}}},
		{calls: []agentCall{{name: "write_workspace_file", arguments: `{"path":"config.json","content":"{\"theme\":\"dark\"}"}`}}},
		{calls: []agentCall{{name: "sqlite_exec", arguments: insertMigrationSQL()}}},
		{calls: []agentCall{{name: "commit_fix", arguments: `{"summary":"general workspace fix"}`}}},
		{calls: []agentCall{{name: "finish", arguments: `{"summary":"Fixed configuration and database."}`}}},
	}, testdb.Options{})
	configPath := filepath.Join(e.userData, "config.json")
	if err := os.WriteFile(configPath, []byte(`{"theme":"light"}`), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := e.session.Prepare(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if err := e.session.Start(t.Context(), StartRequest{GeneralFallback: true}); err != nil {
		t.Fatalf("start: %v", err)
	}
	snapshot := e.session.Snapshot()
	if snapshot.Phase != PhaseSucceeded || !snapshot.GeneralFallback {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	config, err := os.ReadFile(configPath)
	if err != nil || string(config) != `{"theme":"dark"}` {
		t.Fatalf("live config = %q err=%v", config, err)
	}
	if count := e.migrationCount(t); count != 1 {
		t.Fatalf("live migrations = %d", count)
	}
	if !snapshot.CanRollback {
		t.Fatal("general fallback success should offer rollback")
	}
	if err := e.session.Rollback(); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	config, err = os.ReadFile(configPath)
	if err != nil || string(config) != `{"theme":"light"}` {
		t.Fatalf("restored config = %q err=%v", config, err)
	}
	if count := e.migrationCount(t); count != 0 {
		t.Fatalf("restored migrations = %d", count)
	}
}

func TestGeneralFallbackIsOptIn(t *testing.T) {
	e := newEnv(t, []agentStep{
		{calls: []agentCall{{name: "finish", arguments: `{"summary":"Standard repair could not fix this."}`}}},
	}, testdb.Options{})
	configPath := filepath.Join(e.userData, "config.json")
	if err := os.WriteFile(configPath, []byte(`{"theme":"light"}`), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := e.session.Prepare(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if err := e.session.Start(t.Context(), StartRequest{}); err == nil {
		t.Fatal("expected standard repair to fail")
	}
	if snapshot := e.session.Snapshot(); snapshot.Phase != PhaseFailed || snapshot.GeneralFallback {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	e.fake.mu.Lock()
	requests := e.fake.index
	e.fake.mu.Unlock()
	if requests != 1 {
		t.Fatalf("model requests = %d, general fallback should not run without opt-in", requests)
	}
	config, err := os.ReadFile(configPath)
	if err != nil || string(config) != `{"theme":"light"}` {
		t.Fatalf("live config = %q err=%v", config, err)
	}
}

func TestGeneralFallbackFailureAfterCommitRestoresWorkspaceSnapshot(t *testing.T) {
	e := newEnv(t, []agentStep{
		{calls: []agentCall{{name: "finish", arguments: `{"summary":"Standard repair could not fix this."}`}}},
		{calls: []agentCall{{name: "write_workspace_file", arguments: `{"path":"config.json","content":"{\"theme\":\"dark\"}"}`}}},
		{calls: []agentCall{{name: "write_workspace_file", arguments: `{"path":"new-file.txt","content":"added"}`}}},
		{calls: []agentCall{{name: "sqlite_exec", arguments: insertMigrationSQL()}}},
		{calls: []agentCall{{name: "commit_fix", arguments: `{"summary":"general workspace fix"}`}}},
		{status: http.StatusInternalServerError},
	}, testdb.Options{})
	configPath := filepath.Join(e.userData, "config.json")
	if err := os.WriteFile(configPath, []byte(`{"theme":"light"}`), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := e.session.Prepare(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if err := e.session.Start(t.Context(), StartRequest{GeneralFallback: true}); err == nil {
		t.Fatal("expected the general fallback run to fail")
	}
	snapshot := e.session.Snapshot()
	if snapshot.Phase != PhaseRolledBack || snapshot.Outcome != "failed and rolled back" {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	config, err := os.ReadFile(configPath)
	if err != nil || string(config) != `{"theme":"light"}` {
		t.Fatalf("restored config = %q err=%v", config, err)
	}
	if _, err := os.Stat(filepath.Join(e.userData, "new-file.txt")); !os.IsNotExist(err) {
		t.Fatalf("added workspace file survived rollback: %v", err)
	}
	if count := e.migrationCount(t); count != 0 {
		t.Fatalf("restored migrations = %d", count)
	}
}

func TestGeneralFallbackWithoutCommitLeavesLiveDataAlone(t *testing.T) {
	e := newEnv(t, []agentStep{
		{calls: []agentCall{{name: "finish", arguments: `{"summary":"Standard repair could not fix this."}`}}},
		{calls: []agentCall{{name: "write_workspace_file", arguments: `{"path":"config.json","content":"{\"theme\":\"dark\"}"}`}}},
		{calls: []agentCall{{name: "finish", arguments: `{"summary":"No safe fix."}`}}},
	}, testdb.Options{})
	configPath := filepath.Join(e.userData, "config.json")
	if err := os.WriteFile(configPath, []byte(`{"theme":"light"}`), 0o640); err != nil {
		t.Fatal(err)
	}
	if err := e.session.Prepare(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if err := e.session.Start(t.Context(), StartRequest{GeneralFallback: true}); err == nil {
		t.Fatal("expected general fallback to fail without a commit")
	}
	snapshot := e.session.Snapshot()
	if snapshot.Phase != PhaseFailed {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	config, err := os.ReadFile(configPath)
	if err != nil || string(config) != `{"theme":"light"}` {
		t.Fatalf("live config changed without commit: %q err=%v", config, err)
	}
	if _, err := os.Stat(filepath.Join(snapshot.SessionDir, "general-workspace")); !os.IsNotExist(err) {
		t.Fatalf("general workspace was not cleaned up: %v", err)
	}
}

const strandedRestoreID = "restore-test"

func (e *env) strandedAsidePath() string {
	return filepath.Join(e.userData, "restore-staging", strandedRestoreID, "aside", "cherrystudio.sqlite")
}

func (e *env) strandedJournalPath() string {
	return filepath.Join(e.userData, "Data", "restore-journal.json")
}

func (e *env) strandedQuarantinedAside(t *testing.T) string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(e.userData, ".doctor-restore", "stranded-*", strandedRestoreID, "aside", "cherrystudio.sqlite"))
	if err != nil || len(matches) != 1 {
		t.Fatalf("quarantined aside = %v, err = %v", matches, err)
	}
	return matches[0]
}

// strandedSessionEnv parks the seeded live database aside and writes the journal
// the app leaves behind when a restore promotion is interrupted: exactly the
// shape Cherry Studio refuses to boot on.
func strandedSessionEnv(t *testing.T) *env {
	t.Helper()
	e := newEnv(t, nil, testdb.Options{})
	aside := e.strandedAsidePath()
	if err := os.MkdirAll(filepath.Dir(aside), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(e.databasePath(), aside); err != nil {
		t.Fatal(err)
	}
	doc := map[string]any{
		"version":   1,
		"restoreId": strandedRestoreID,
		"createdAt": "2026-01-01T00:00:00.000Z",
		"state":     "promoting",
		"step":      "live-aside",
		"db": map[string]any{
			"promote":     filepath.Join("restore-staging", strandedRestoreID, "work.sqlite"),
			"aside":       filepath.Join("restore-staging", strandedRestoreID, "aside", "cherrystudio.sqlite"),
			"fingerprint": "fingerprint",
			"chain":       []map[string]any{{"folderMillis": 1, "hash": "abc"}},
		},
		"fileResources": []any{},
	}
	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.strandedJournalPath(), data, 0o600); err != nil {
		t.Fatal(err)
	}
	return e
}

func providerCount(t *testing.T, path string) int {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM user_provider").Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func (e *env) setJournalState(t *testing.T, state string) {
	t.Helper()
	data, err := os.ReadFile(e.strandedJournalPath())
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	doc["state"] = state
	encoded, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.strandedJournalPath(), encoded, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestPrepareDetectsStrandedRestore(t *testing.T) {
	e := strandedSessionEnv(t)
	if err := e.session.Prepare(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	snapshot := e.session.Snapshot()
	if snapshot.Phase != PhaseReady {
		t.Fatalf("phase = %s, error = %s", snapshot.Phase, snapshot.Error)
	}
	if snapshot.Recovery == nil || snapshot.Recovery.Kind != "stranded-restore" {
		t.Fatalf("recovery = %+v", snapshot.Recovery)
	}
	if snapshot.Recovery.JournalState != "promoting" || snapshot.Recovery.Aside != e.strandedAsidePath() {
		t.Fatalf("recovery = %+v", snapshot.Recovery)
	}
	if len(snapshot.Candidates) != 0 {
		t.Fatalf("a stranded recovery must not need a model: %+v", snapshot.Candidates)
	}
	categories := map[string]bool{}
	for _, finding := range snapshot.Findings {
		categories[finding.Category] = true
	}
	if !categories["restore-stranded"] || !categories["restore-journal"] {
		t.Fatalf("findings = %+v", snapshot.Findings)
	}
}

func TestPrepareRecoversTerminalJournalState(t *testing.T) {
	e := strandedSessionEnv(t)
	e.setJournalState(t, "failed")
	if err := e.session.Prepare(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	snapshot := e.session.Snapshot()
	if snapshot.Phase != PhaseReady || snapshot.Recovery == nil {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if snapshot.Recovery.JournalState != "failed" {
		t.Fatalf("recovery = %+v", snapshot.Recovery)
	}
}

func TestStartRecoversStrandedDatabaseWithoutModel(t *testing.T) {
	e := strandedSessionEnv(t)
	if err := e.session.Prepare(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if err := e.session.Start(t.Context(), StartRequest{}); err != nil {
		t.Fatalf("start: %v", err)
	}
	snapshot := e.session.Snapshot()
	if snapshot.Phase != PhaseSucceeded || snapshot.Outcome != "succeeded" {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if snapshot.Backup == nil || snapshot.Backup.Mode != model.BackupRestore {
		t.Fatalf("backup = %+v", snapshot.Backup)
	}
	if snapshot.Summary == "" || snapshot.ReportPath == "" {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if providerCount(t, e.databasePath()) != 1 {
		t.Fatal("the previous database was not restored into the live slot")
	}
	if _, err := os.Stat(e.strandedQuarantinedAside(t)); err != nil {
		t.Fatalf("the aside database must be preserved: %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.userData, "restore-staging", strandedRestoreID)); !os.IsNotExist(err) {
		t.Fatalf("the staging tree must be moved out of app staging, err = %v", err)
	}
	if _, err := os.Stat(e.strandedJournalPath()); !os.IsNotExist(err) {
		t.Fatalf("the active journal must be moved aside, err = %v", err)
	}
	quarantined, err := filepath.Glob(filepath.Join(e.userData, "Data", "restore-journal.failed-*.json"))
	if err != nil || len(quarantined) != 1 {
		t.Fatalf("quarantined journal = %v err = %v", quarantined, err)
	}
	if _, err := os.Stat(snapshot.Backup.Path); err != nil {
		t.Fatalf("backup archive missing: %v", err)
	}
	state := ledger.Load(snapshot.SessionDir)
	if state == nil || state.State != ledger.Succeeded {
		t.Fatalf("ledger state = %+v", state)
	}
}

func TestRollbackAfterStrandedRecoveryRestoresTheStrandedState(t *testing.T) {
	e := strandedSessionEnv(t)
	if err := e.session.Prepare(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if err := e.session.Start(t.Context(), StartRequest{}); err != nil {
		t.Fatalf("start: %v", err)
	}
	backupPath := e.session.Snapshot().Backup.Path
	if err := e.session.Rollback(); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	snapshot := e.session.Snapshot()
	if snapshot.Phase != PhaseRolledBack || snapshot.Rollback == "" {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if _, err := os.Stat(e.databasePath()); !os.IsNotExist(err) {
		t.Fatalf("rollback must clear the live slot again, err = %v", err)
	}
	if _, err := os.Stat(e.strandedJournalPath()); err != nil {
		t.Fatalf("rollback must restore the original journal: %v", err)
	}
	if providerCount(t, e.strandedAsidePath()) != 1 {
		t.Fatal("rollback changed the aside database")
	}
	if _, err := os.Stat(backupPath); err != nil {
		t.Fatalf("rollback must keep the backup archive: %v", err)
	}
	state := ledger.Load(snapshot.SessionDir)
	if state == nil || state.State != ledger.RolledBack {
		t.Fatalf("ledger state = %+v", state)
	}
}

func TestBackupModeMustChangeBeforeStart(t *testing.T) {
	e := newEnv(t, nil, testdb.Options{})
	if err := e.session.SetBackupMode("bogus"); err == nil {
		t.Fatal("invalid mode accepted")
	}
	if err := e.session.SetBackupMode(model.BackupFull); err != nil {
		t.Fatalf("mode change: %v", err)
	}
	if e.session.Snapshot().BackupMode != model.BackupFull {
		t.Fatalf("mode = %s", e.session.Snapshot().BackupMode)
	}
}

func TestHelperProcess(t *testing.T) {
	path := os.Getenv("DOCTOR_HOLD_DB")
	if path == "" {
		return
	}
	file, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		os.Exit(2)
	}
	defer file.Close()
	time.Sleep(60 * time.Second)
	os.Exit(0)
}

func TestBusyCleanupEndsTheHolderWithoutTouchingData(t *testing.T) {
	e := newEnv(t, nil, testdb.Options{})
	dbPath := e.databasePath()
	before := fileDigest(t, dbPath)
	holder := startDatabaseHolder(t, dbPath)

	session, err := New(Config{
		Platform:      paths.Linux,
		Home:          t.TempDir(),
		Env:           map[string]string{},
		UserData:      e.userData,
		SessionDir:    filepath.Join(t.TempDir(), "doctor-session"),
		SkipRelaunch:  true,
		SkipBootCheck: true,
		Headless:      true,
		Locale:        "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Prepare(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	snapshot := session.Snapshot()
	if snapshot.Phase != PhaseReady {
		t.Fatalf("phase = %s, error = %s", snapshot.Phase, snapshot.Error)
	}
	if snapshot.Busy == nil || len(snapshot.Busy.Holders) == 0 {
		t.Fatalf("busy view = %+v, findings = %+v", snapshot.Busy, snapshot.Findings)
	}
	found := false
	for _, entry := range snapshot.Busy.Holders {
		if entry.PID == holder.Process.Pid && entry.Cherry && entry.Write {
			found = true
		}
	}
	if !found {
		t.Fatalf("holder not reported: %+v", snapshot.Busy.Holders)
	}

	if err := session.Start(t.Context(), StartRequest{Mode: model.BackupDB, Risk: "repair"}); err != nil {
		t.Fatal(err)
	}
	snapshot = session.Snapshot()
	if snapshot.Phase != PhaseSucceeded {
		t.Fatalf("phase = %s, failure = %s (%s)", snapshot.Phase, snapshot.FailureKind, snapshot.FailureDetail)
	}
	if snapshot.Backup != nil || snapshot.CanRollback {
		t.Fatalf("a process-only cleanup must not create a backup: %+v", snapshot)
	}
	if digest := fileDigest(t, dbPath); digest != before {
		t.Fatal("the busy cleanup modified the database file")
	}
	_ = holder.Wait()
	if processAlive(holder.Process.Pid) {
		t.Fatal("the database holder is still running")
	}
}

func TestReadOnlyDatabaseIsMadeWritableWithoutTouchingData(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root bypasses permission bits")
	}
	e := newEnv(t, nil, testdb.Options{})
	dbPath := e.databasePath()
	before := fileDigest(t, dbPath)
	if err := os.Chmod(dbPath, 0o444); err != nil {
		t.Fatal(err)
	}

	session, err := New(Config{
		Platform:      paths.Linux,
		Home:          t.TempDir(),
		Env:           map[string]string{},
		UserData:      e.userData,
		SessionDir:    filepath.Join(t.TempDir(), "doctor-session"),
		SkipRelaunch:  true,
		SkipBootCheck: true,
		Headless:      true,
		Locale:        "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Prepare(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	snapshot := session.Snapshot()
	if snapshot.Phase != PhaseReady {
		t.Fatalf("phase = %s, error = %s", snapshot.Phase, snapshot.Error)
	}
	if snapshot.Busy != nil {
		t.Fatalf("a read-only database must not enter the busy flow: %+v", snapshot.Busy)
	}
	if snapshot.Permissions == nil || len(snapshot.Permissions.Files) != 1 {
		t.Fatalf("permissions view = %+v, findings = %+v", snapshot.Permissions, snapshot.Findings)
	}
	if snapshot.Permissions.Files[0].Path != dbPath || !snapshot.Permissions.Files[0].ReadOnly {
		t.Fatalf("file description = %+v", snapshot.Permissions.Files[0])
	}

	if err := session.Start(t.Context(), StartRequest{Mode: model.BackupDB, Risk: "repair"}); err != nil {
		t.Fatal(err)
	}
	snapshot = session.Snapshot()
	if snapshot.Phase != PhaseSucceeded {
		t.Fatalf("phase = %s, failure = %s (%s)", snapshot.Phase, snapshot.FailureKind, snapshot.FailureDetail)
	}
	if snapshot.Backup != nil || snapshot.CanRollback {
		t.Fatalf("a permission-only repair must not create a backup: %+v", snapshot)
	}
	info, err := os.Stat(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm()&0o200 == 0 {
		t.Fatalf("the database is still read-only: %s", info.Mode())
	}
	if digest := fileDigest(t, dbPath); digest != before {
		t.Fatal("the permission repair modified the database file")
	}
}

func TestPermissionsRequireLauncherContext(t *testing.T) {
	session, err := New(Config{
		Platform:   paths.Linux,
		Home:       t.TempDir(),
		Env:        map[string]string{},
		UserData:   t.TempDir(),
		SessionDir: filepath.Join(t.TempDir(), "doctor-session"),
		Locale:     "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	view := fileperm.View{Files: []fileperm.File{{Path: "index.db", ReadOnly: true}}}
	if session.permissionsEligible(view, false) {
		t.Fatal("a manually opened Doctor must not offer to rewrite permissions")
	}
	if !session.permissionsEligible(view, true) {
		t.Fatal("a forced check may repair permissions")
	}
	if session.permissionsEligible(fileperm.View{}, true) {
		t.Fatal("a writable database needs no permission repair")
	}
}

func startDatabaseHolder(t *testing.T, dbPath string) *exec.Cmd {
	t.Helper()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(executable)
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "Cherry Studio")
	if err := os.WriteFile(target, data, 0o755); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(target, "-test.run=TestHelperProcess")
	command.Env = append(os.Environ(), "DOCTOR_HOLD_DB="+dbPath)
	command.Stdout = io.Discard
	command.Stderr = io.Discard
	if err := command.Start(); err != nil {
		t.Skipf("cannot start the holder helper: %v", err)
	}
	t.Cleanup(func() {
		_ = command.Process.Kill()
		_, _ = command.Process.Wait()
	})
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		view := occupancy.Inspect(occupancy.Options{DBPath: dbPath})
		for _, entry := range view.Holders {
			if entry.PID == command.Process.Pid && entry.Write {
				return command
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	view := occupancy.Inspect(occupancy.Options{DBPath: dbPath})
	t.Fatalf("the holder was not detected: %+v", view)
	return nil
}

func fileDigest(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func processAlive(pid int) bool {
	return proc.Alive(pid)
}

func TestJournalRepairReplaysWALWithoutDataLoss(t *testing.T) {
	e := newEnv(t, nil, testdb.Options{})
	dbPath := e.databasePath()
	installWALResidue(t, dbPath)

	session, err := New(Config{
		Platform:      paths.Linux,
		Home:          t.TempDir(),
		Env:           map[string]string{},
		UserData:      e.userData,
		SessionDir:    filepath.Join(t.TempDir(), "doctor-session"),
		SkipRelaunch:  true,
		SkipBootCheck: true,
		Headless:      true,
		Locale:        "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Prepare(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	snapshot := session.Snapshot()
	if snapshot.Phase != PhaseReady {
		t.Fatalf("phase = %s, error = %s", snapshot.Phase, snapshot.Error)
	}
	if snapshot.Journal == nil || len(snapshot.Journal.Files) == 0 {
		t.Fatalf("journal view = %+v, findings = %+v", snapshot.Journal, snapshot.Findings)
	}

	before := map[string]string{}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		before[suffix] = fileDigest(t, dbPath+suffix)
	}

	if err := session.Start(t.Context(), StartRequest{Mode: model.BackupDB, Risk: "repair"}); err != nil {
		t.Fatal(err)
	}
	snapshot = session.Snapshot()
	if snapshot.Phase != PhaseSucceeded {
		t.Fatalf("phase = %s, failure = %s (%s)", snapshot.Phase, snapshot.FailureKind, snapshot.FailureDetail)
	}
	if snapshot.Backup == nil || snapshot.Backup.Mode != model.BackupJournal {
		t.Fatalf("backup = %+v", snapshot.Backup)
	}
	if !snapshot.CanRollback {
		t.Fatal("a byte-exact backup should be rollbackable")
	}
	if info, err := os.Stat(dbPath + "-wal"); err == nil && info.Size() > 0 {
		t.Fatalf("WAL was not resolved: %d bytes", info.Size())
	}
	db, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatal(err)
	}
	var count int
	if err := db.QueryRow("SELECT COUNT(*) FROM journal_probe").Scan(&count); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if count != 1 {
		t.Fatalf("row count after replay = %d", count)
	}

	if err := session.Rollback(); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if got := fileDigest(t, dbPath+suffix); got != before[suffix] {
			t.Fatalf("%s was not restored byte-for-byte", suffix)
		}
	}
}

func installWALResidue(t *testing.T, dbPath string) {
	t.Helper()
	source, err := sql.Open("sqlite", "file:"+dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	source.SetMaxOpenConns(1)
	for _, statement := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA wal_autocheckpoint=0",
		"CREATE TABLE journal_probe(x TEXT)",
		"INSERT INTO journal_probe VALUES ('kept')",
	} {
		if _, err := source.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	residue := t.TempDir()
	for _, suffix := range []string{"", "-wal", "-shm"} {
		data, err := os.ReadFile(dbPath + suffix)
		if err != nil {
			t.Fatalf("%s: %v", suffix, err)
		}
		if err := os.WriteFile(filepath.Join(residue, "cherrystudio.sqlite"+suffix), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		data, err := os.ReadFile(filepath.Join(residue, "cherrystudio.sqlite"+suffix))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dbPath+suffix, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestJournalOfferIsSkippedAfterAFailedAttempt(t *testing.T) {
	e := newEnv(t, nil, testdb.Options{})
	installWALResidue(t, e.databasePath())
	session, err := New(Config{
		Platform:      paths.Linux,
		Home:          t.TempDir(),
		Env:           map[string]string{},
		UserData:      e.userData,
		SessionDir:    filepath.Join(t.TempDir(), "doctor-session"),
		SkipRelaunch:  true,
		SkipBootCheck: true,
		Headless:      true,
		Locale:        "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	session.journalTried = true
	if err := session.Prepare(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	snapshot := session.Snapshot()
	if snapshot.Journal != nil {
		t.Fatalf("the journal repair was offered again: %+v", snapshot.Journal)
	}
	if snapshot.Phase != PhaseReady {
		t.Fatalf("phase = %s, error = %s", snapshot.Phase, snapshot.Error)
	}
}

func TestJournalRevertRestoresOriginalFiles(t *testing.T) {
	e := newEnv(t, nil, testdb.Options{})
	dbPath := e.databasePath()
	installWALResidue(t, dbPath)
	snapshot, err := sqliterepair.TakeSnapshot(dbPath, filepath.Join(t.TempDir(), "snapshot"))
	if err != nil {
		t.Fatal(err)
	}
	before := map[string]string{}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		before[suffix] = fileDigest(t, dbPath+suffix)
	}
	if err := os.WriteFile(dbPath, []byte("partially changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	session, err := New(Config{
		Platform:     paths.Linux,
		Home:         t.TempDir(),
		Env:          map[string]string{},
		UserData:     e.userData,
		SessionDir:   filepath.Join(t.TempDir(), "doctor-session"),
		SkipRelaunch: true,
		Headless:     true,
		Locale:       "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	session.dbPath = dbPath
	if err := session.revertJournal(func() error { return sqliterepair.Restore(dbPath, snapshot) }, "not-applied", "verification failed"); err == nil {
		t.Fatal("a failed verification must return an error")
	}
	if snapshot := session.Snapshot(); snapshot.Phase != PhaseFailed || snapshot.FailureKind != "not-applied" || snapshot.AppliedAt != "" {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if got := fileDigest(t, dbPath+suffix); got != before[suffix] {
			t.Fatalf("%s was not restored byte-for-byte", suffix)
		}
	}
}

func installHotJournal(t *testing.T, dbPath string) {
	t.Helper()
	source, err := sql.Open("sqlite", "file:"+dbPath+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	source.SetMaxOpenConns(1)
	for _, statement := range []string{
		"PRAGMA journal_mode=DELETE",
		"PRAGMA cache_size=1",
		"CREATE TABLE journal_probe(x TEXT)",
		"INSERT INTO journal_probe VALUES ('committed')",
	} {
		if _, err := source.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	tx, err := source.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec("INSERT INTO journal_probe VALUES (?)", strings.Repeat("x", 200000)); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dbPath + "-journal")
	if err != nil || info.Size() == 0 {
		_ = tx.Rollback()
		t.Fatalf("the hot journal was not created: %v", err)
	}
	residue := t.TempDir()
	for _, suffix := range []string{"", "-journal"} {
		data, err := os.ReadFile(dbPath + suffix)
		if err != nil {
			_ = tx.Rollback()
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(residue, "cherrystudio.sqlite"+suffix), data, 0o600); err != nil {
			_ = tx.Rollback()
			t.Fatal(err)
		}
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if err := source.Close(); err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{"", "-journal"} {
		data, err := os.ReadFile(filepath.Join(residue, "cherrystudio.sqlite"+suffix))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dbPath+suffix, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestJournalRollsBackHotJournalWithoutCommittedLoss(t *testing.T) {
	e := newEnv(t, nil, testdb.Options{})
	dbPath := e.databasePath()
	installHotJournal(t, dbPath)
	session, err := New(Config{
		Platform:      paths.Linux,
		Home:          t.TempDir(),
		Env:           map[string]string{},
		UserData:      e.userData,
		SessionDir:    filepath.Join(t.TempDir(), "doctor-session"),
		SkipRelaunch:  true,
		SkipBootCheck: true,
		Headless:      true,
		Locale:        "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := session.Prepare(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	snapshot := session.Snapshot()
	if snapshot.Phase != PhaseReady || snapshot.Journal == nil || len(snapshot.Journal.Files) != 1 || snapshot.Journal.Files[0].Kind != "journal" {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if err := session.Start(t.Context(), StartRequest{}); err != nil {
		t.Fatal(err)
	}
	if snapshot := session.Snapshot(); snapshot.Phase != PhaseSucceeded || snapshot.Backup == nil || snapshot.Backup.Mode != model.BackupJournal {
		t.Fatalf("snapshot = %+v", snapshot)
	}
	if _, err := os.Stat(dbPath + "-journal"); !os.IsNotExist(err) {
		t.Fatalf("journal was left behind: %v", err)
	}
	handle, err := sql.Open("sqlite", "file:"+dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	var count int
	var value string
	if err := handle.QueryRow("SELECT COUNT(*), MAX(x) FROM journal_probe").Scan(&count, &value); err != nil {
		t.Fatal(err)
	}
	if count != 1 || value != "committed" {
		t.Fatalf("rows after rollback = %d, %q", count, value)
	}
}

func TestNoticeAcknowledgementIsVersioned(t *testing.T) {
	home := t.TempDir()
	config := Config{
		Platform:   paths.Linux,
		Home:       home,
		Env:        map[string]string{},
		SessionDir: filepath.Join(t.TempDir(), "session"),
	}
	first, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := first.Snapshot()
	if snapshot.NoticeVersion != NoticeVersion || snapshot.NoticeAck {
		t.Fatalf("initial notice = %q, %v", snapshot.NoticeVersion, snapshot.NoticeAck)
	}

	first.AcknowledgeNotice()
	if !first.Snapshot().NoticeAck {
		t.Fatal("acknowledgement was not applied")
	}
	path := filepath.Join(home, ".cherrystudio", "doctor", "notice.json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Fatalf("notice mode = %v", info.Mode().Perm())
	}

	second, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	if !second.Snapshot().NoticeAck {
		t.Fatal("acknowledgement did not persist")
	}

	if err := os.WriteFile(path, []byte(`{"version":"notice-v0","acknowledgedAt":"2026-01-01T00:00:00Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	third, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	if third.Snapshot().NoticeAck {
		t.Fatal("an outdated notice version should be shown again")
	}
}
