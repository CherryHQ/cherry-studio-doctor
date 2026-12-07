package server

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/CherryHQ/cherry-studio-doctor/internal/paths"
	"github.com/CherryHQ/cherry-studio-doctor/internal/session"
)

func startServer(t *testing.T) *Server {
	t.Helper()
	current, err := session.New(session.Config{
		Platform:   paths.Linux,
		Home:       t.TempDir(),
		Env:        map[string]string{},
		SessionDir: filepath.Join(t.TempDir(), "doctor-session"),
		Headless:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	server, err := New(current, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)
	return server
}

func (s *Server) request(t *testing.T, method, path string, body io.Reader, authorize bool) *http.Request {
	t.Helper()
	request, err := http.NewRequest(method, "http://127.0.0.1:"+strconv.Itoa(s.Port())+path, body)
	if err != nil {
		t.Fatal(err)
	}
	if authorize {
		request.Header.Set("Authorization", "Bearer "+s.Token())
	}
	return request
}

func TestNewTokenIsRandomHex(t *testing.T) {
	first, err := New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	second, err := New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Token()) != 64 || len(second.Token()) != 64 {
		t.Fatalf("token lengths = %d, %d", len(first.Token()), len(second.Token()))
	}
	if first.Token() == second.Token() {
		t.Fatal("tokens are not unique")
	}
}

func TestStaticUIHasSecurityHeaders(t *testing.T) {
	server := startServer(t)
	response, err := http.DefaultClient.Do(server.request(t, http.MethodGet, "/", nil, false))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", response.StatusCode)
	}
	if !strings.Contains(response.Header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatalf("csp = %q", response.Header.Get("Content-Security-Policy"))
	}
	if response.Header.Get("X-Frame-Options") != "DENY" || response.Header.Get("Referrer-Policy") != "no-referrer" {
		t.Fatalf("headers = %+v", response.Header)
	}
	body, _ := io.ReadAll(response.Body)
	if !strings.Contains(string(body), "Cherry Studio Doctor") {
		t.Fatal("index page missing")
	}

	css, err := http.DefaultClient.Do(server.request(t, http.MethodGet, "/app.css", nil, false))
	if err != nil {
		t.Fatal(err)
	}
	css.Body.Close()
	if css.StatusCode != http.StatusOK || !strings.HasPrefix(css.Header.Get("Content-Type"), "text/css") {
		t.Fatalf("css = %d %q", css.StatusCode, css.Header.Get("Content-Type"))
	}

	logo, err := http.DefaultClient.Do(server.request(t, http.MethodGet, "/logo.png", nil, false))
	if err != nil {
		t.Fatal(err)
	}
	logo.Body.Close()
	if logo.StatusCode != http.StatusOK || logo.Header.Get("Content-Type") != "image/png" {
		t.Fatalf("logo = %d %q", logo.StatusCode, logo.Header.Get("Content-Type"))
	}
}

func TestApiRequiresTheSessionToken(t *testing.T) {
	server := startServer(t)
	response, err := http.DefaultClient.Do(server.request(t, http.MethodGet, "/api/state", nil, false))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status without token = %d", response.StatusCode)
	}

	request := server.request(t, http.MethodGet, "/api/state", nil, true)
	request.Header.Set("Authorization", "Bearer "+strings.Repeat("0", 64))
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status with wrong token = %d", response.StatusCode)
	}

	response, err = http.DefaultClient.Do(server.request(t, http.MethodGet, "/api/state", nil, true))
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d", response.StatusCode)
	}
	var state struct {
		Phase string `json:"phase"`
	}
	if err := json.NewDecoder(response.Body).Decode(&state); err != nil {
		t.Fatal(err)
	}
	if state.Phase != "init" {
		t.Fatalf("phase = %q", state.Phase)
	}
}

func TestRejectsForeignHostAndOrigin(t *testing.T) {
	server := startServer(t)
	request := server.request(t, http.MethodGet, "/api/state", nil, true)
	request.Host = "evil.example.com:" + strconv.Itoa(server.Port())
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign host status = %d", response.StatusCode)
	}

	request = server.request(t, http.MethodGet, "/api/state", nil, true)
	request.Header.Set("Origin", "https://evil.example.com")
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("foreign origin status = %d", response.StatusCode)
	}

	request = server.request(t, http.MethodGet, "/api/state", nil, true)
	request.Header.Set("Origin", "http://localhost:"+strconv.Itoa(server.Port()))
	response, err = http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("same origin status = %d", response.StatusCode)
	}
}

func TestUnknownPathAndMethod(t *testing.T) {
	server := startServer(t)
	response, err := http.DefaultClient.Do(server.request(t, http.MethodGet, "/nope", nil, false))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d", response.StatusCode)
	}

	response, err = http.DefaultClient.Do(server.request(t, http.MethodGet, "/api/start", nil, true))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusMethodNotAllowed {
		t.Fatalf("status = %d", response.StatusCode)
	}
}

func TestDecodeRejectsUnknownFields(t *testing.T) {
	server := startServer(t)
	request := server.request(t, http.MethodPost, "/api/mode", strings.NewReader(`{"mode":"db","extra":true}`), true)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d", response.StatusCode)
	}
}

func TestEventsStreamSendsInitialSnapshot(t *testing.T) {
	server := startServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	request := server.request(t, http.MethodGet, "/api/events", nil, true).WithContext(ctx)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("content type = %q", response.Header.Get("Content-Type"))
	}
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 64*1024), 1<<20)
	var lines []string
	deadline := time.After(5 * time.Second)
	done := make(chan struct{})
	go func() {
		for scanner.Scan() {
			lines = append(lines, scanner.Text())
			if strings.HasPrefix(scanner.Text(), "data: ") {
				close(done)
				return
			}
		}
	}()
	select {
	case <-done:
	case <-deadline:
		t.Fatal("no snapshot event received")
	}
	if len(lines) < 2 || lines[0] != "event: state" {
		t.Fatalf("lines = %v", lines)
	}
	if !strings.Contains(strings.Join(lines, "\n"), `"phase":"init"`) {
		t.Fatalf("snapshot = %v", lines)
	}
}

func TestReportIsUnavailableBeforeAPrepare(t *testing.T) {
	server := startServer(t)
	response, err := http.DefaultClient.Do(server.request(t, http.MethodGet, "/api/report", nil, true))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("status = %d", response.StatusCode)
	}
}

func TestServerShutsDownAfterLastPageDisconnects(t *testing.T) {
	previous := idleShutdownDelay
	idleShutdownDelay = 100 * time.Millisecond
	t.Cleanup(func() { idleShutdownDelay = previous })

	quits := make(chan struct{}, 1)
	current, err := session.New(session.Config{
		Platform:   paths.Linux,
		Home:       t.TempDir(),
		Env:        map[string]string{},
		SessionDir: filepath.Join(t.TempDir(), "doctor-session"),
		Headless:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	server, err := New(current, func() {
		select {
		case quits <- struct{}{}:
		default:
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(server.Stop)

	select {
	case <-quits:
		t.Fatal("shut down before any page connected")
	case <-time.After(250 * time.Millisecond):
	}

	closeFirst := openEvents(t, server)
	closeFirst()
	time.Sleep(30 * time.Millisecond)
	closeSecond := openEvents(t, server)
	select {
	case <-quits:
		t.Fatal("shut down while a page was connected again")
	case <-time.After(200 * time.Millisecond):
	}
	closeSecond()

	select {
	case <-quits:
	case <-time.After(2 * time.Second):
		t.Fatal("service did not shut down after the last page closed")
	}
}

func openEvents(t *testing.T, server *Server) func() {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	request := server.request(t, http.MethodGet, "/api/events", nil, true).WithContext(ctx)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		cancel()
		t.Fatalf("events status = %d", response.StatusCode)
	}
	go io.Copy(io.Discard, response.Body)
	return func() {
		cancel()
		response.Body.Close()
	}
}

func TestDiagnosticsUploadRequiresConsent(t *testing.T) {
	server := startServer(t)

	response, err := http.DefaultClient.Do(server.request(t, http.MethodPost, "/api/diagnostics/upload", strings.NewReader(`{}`), true))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status without consent = %d", response.StatusCode)
	}

	response, err = http.DefaultClient.Do(server.request(t, http.MethodPost, "/api/diagnostics/upload", strings.NewReader(`{"consent":true}`), true))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusConflict {
		t.Fatalf("status without a failed run = %d", response.StatusCode)
	}

	response, err = http.DefaultClient.Do(server.request(t, http.MethodPost, "/api/diagnostics/upload", strings.NewReader(`{"consent":true}`), false))
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status without token = %d", response.StatusCode)
	}
}
