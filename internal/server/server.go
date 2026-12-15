package server

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/CherryHQ/cherry-studio-doctor/internal/model"
	"github.com/CherryHQ/cherry-studio-doctor/internal/session"
)

//go:embed ui/*
var uiFS embed.FS

// idleShutdownDelay lets a reload or a second tab reconnect before the last
// disconnected page shuts the service down.
var idleShutdownDelay = 5 * time.Second

type Server struct {
	session    *session.Session
	token      string
	listener   net.Listener
	http       *http.Server
	port       int
	quit       func()
	watch      chan []byte
	clientsMu  sync.Mutex
	clients    int
	seenClient bool
	idleTimer  *time.Timer
}

func New(current *session.Session, quit func()) (*Server, error) {
	buffer := make([]byte, 32)
	if _, err := rand.Read(buffer); err != nil {
		return nil, err
	}
	return &Server{session: current, token: hex.EncodeToString(buffer), quit: quit}, nil
}

func (s *Server) Start() (string, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	s.listener = listener
	s.port = listener.Addr().(*net.TCPAddr).Port
	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/app.css", s.handleAsset("ui/app.css", "text/css; charset=utf-8"))
	mux.HandleFunc("/app.js", s.handleAsset("ui/app.js", "text/javascript; charset=utf-8"))
	mux.HandleFunc("/logo.png", s.handleAsset("ui/logo.png", "image/png"))
	mux.HandleFunc("/api/state", s.protect(s.handleState))
	mux.HandleFunc("/api/events", s.protect(s.handleEvents))
	mux.HandleFunc("/api/prepare", s.protect(s.handlePrepare))
	mux.HandleFunc("/api/model", s.protect(s.handleModel))
	mux.HandleFunc("/api/mode", s.protect(s.handleMode))
	mux.HandleFunc("/api/start", s.protect(s.handleStart))
	mux.HandleFunc("/api/cancel", s.protect(s.handleCancel))
	mux.HandleFunc("/api/rollback", s.protect(s.handleRollback))
	mux.HandleFunc("/api/cleanup", s.protect(s.handleCleanup))
	mux.HandleFunc("/api/report", s.protect(s.handleReport))
	mux.HandleFunc("/api/diagnostics/upload", s.protect(s.handleDiagnosticsUpload))
	mux.HandleFunc("/api/backups", s.protect(s.handleBackups))
	mux.HandleFunc("/api/backups/inspect", s.protect(s.handleBackupInspect))
	mux.HandleFunc("/api/backups/restore", s.protect(s.handleBackupRestore))
	mux.HandleFunc("/api/reveal", s.protect(s.handleReveal))
	mux.HandleFunc("/api/launch", s.protect(s.handleLaunch))
	mux.HandleFunc("/api/quit", s.protect(s.handleQuit))

	s.http = &http.Server{
		Handler:           s.security(mux),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	go func() {
		_ = s.http.Serve(listener)
	}()
	// Phase changes re-arm the idle shutdown so a repair that outlives its
	// page stops the service only after the write phases finish.
	s.watch = s.session.Subscribe()
	go s.watchIdle(s.watch)
	return s.URL(), nil
}

func (s *Server) URL() string {
	return fmt.Sprintf("http://127.0.0.1:%d/#token=%s", s.port, s.token)
}

func (s *Server) Port() int { return s.port }

func (s *Server) Token() string { return s.token }

func (s *Server) Stop() {
	s.clientsMu.Lock()
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
	s.clientsMu.Unlock()
	if s.watch != nil {
		s.session.Unsubscribe(s.watch)
		s.watch = nil
	}
	if s.http != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = s.http.Shutdown(ctx)
	}
}

func (s *Server) watchIdle(channel chan []byte) {
	for range channel {
		s.armIdleShutdown()
	}
}

func (s *Server) clientOpened() {
	s.clientsMu.Lock()
	s.clients++
	s.seenClient = true
	if s.idleTimer != nil {
		s.idleTimer.Stop()
		s.idleTimer = nil
	}
	s.clientsMu.Unlock()
}

func (s *Server) clientClosed() {
	s.clientsMu.Lock()
	s.clients--
	empty := s.clients <= 0
	s.clientsMu.Unlock()
	if empty {
		s.armIdleShutdown()
	}
}

func (s *Server) armIdleShutdown() {
	s.clientsMu.Lock()
	defer s.clientsMu.Unlock()
	if s.idleTimer != nil || !s.seenClient || s.clients > 0 {
		return
	}
	s.idleTimer = time.AfterFunc(idleShutdownDelay, s.shutdownWhenIdle)
}

func (s *Server) shutdownWhenIdle() {
	s.clientsMu.Lock()
	s.idleTimer = nil
	quit := s.seenClient && s.clients == 0
	s.clientsMu.Unlock()
	if !quit || writePhase(s.session.Snapshot().Phase) {
		return
	}
	if s.quit != nil {
		s.quit()
	}
}

// writePhase reports phases that must not be interrupted by a closed page.
func writePhase(phase session.Phase) bool {
	switch phase {
	case session.PhaseDiagnose, session.PhaseValidating,
		session.PhaseBackup, session.PhaseRepair, session.PhaseVerify:
		return true
	}
	return false
}

func (s *Server) security(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("X-Content-Type-Options", "nosniff")
		writer.Header().Set("Referrer-Policy", "no-referrer")
		writer.Header().Set("X-Frame-Options", "DENY")
		writer.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
		if !s.validHost(request.Host) {
			http.Error(writer, "forbidden host", http.StatusForbidden)
			return
		}
		if origin := request.Header.Get("Origin"); origin != "" {
			expected := fmt.Sprintf("http://127.0.0.1:%d", s.port)
			alternative := fmt.Sprintf("http://localhost:%d", s.port)
			if origin != expected && origin != alternative {
				http.Error(writer, "forbidden origin", http.StatusForbidden)
				return
			}
		}
		next.ServeHTTP(writer, request)
	})
}

func (s *Server) validHost(host string) bool {
	return host == fmt.Sprintf("127.0.0.1:%d", s.port) || host == fmt.Sprintf("localhost:%d", s.port)
}

func (s *Server) protect(next http.HandlerFunc) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		header := request.Header.Get("Authorization")
		if !strings.HasPrefix(header, "Bearer ") {
			http.Error(writer, "unauthorized", http.StatusUnauthorized)
			return
		}
		provided := strings.TrimPrefix(header, "Bearer ")
		if subtle.ConstantTimeCompare([]byte(provided), []byte(s.token)) != 1 {
			http.Error(writer, "unauthorized", http.StatusUnauthorized)
			return
		}
		next(writer, request)
	}
}

func (s *Server) handleIndex(writer http.ResponseWriter, request *http.Request) {
	if request.URL.Path != "/" {
		http.NotFound(writer, request)
		return
	}
	serveAsset(writer, "ui/index.html", "text/html; charset=utf-8")
}

func (s *Server) handleAsset(name, contentType string) http.HandlerFunc {
	return func(writer http.ResponseWriter, request *http.Request) {
		serveAsset(writer, name, contentType)
	}
}

func serveAsset(writer http.ResponseWriter, name, contentType string) {
	data, err := fs.ReadFile(uiFS, name)
	if err != nil {
		http.Error(writer, "not found", http.StatusNotFound)
		return
	}
	writer.Header().Set("Content-Type", contentType)
	writer.Header().Set("Cache-Control", "no-store")
	_, _ = writer.Write(data)
}

func (s *Server) handleState(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(writer, s.session.Snapshot())
}

func (s *Server) handleEvents(writer http.ResponseWriter, request *http.Request) {
	flusher, ok := writer.(http.Flusher)
	if !ok {
		http.Error(writer, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	s.clientOpened()
	defer s.clientClosed()
	writer.Header().Set("Content-Type", "text/event-stream")
	writer.Header().Set("Cache-Control", "no-store")
	writer.Header().Set("Connection", "keep-alive")
	writer.Header().Set("X-Accel-Buffering", "no")

	channel := s.session.Subscribe()
	defer s.session.Unsubscribe(channel)

	send := func(payload []byte) bool {
		_, err := fmt.Fprintf(writer, "event: state\ndata: %s\n\n", payload)
		if err != nil {
			return false
		}
		flusher.Flush()
		return true
	}
	initial, _ := json.Marshal(s.session.Snapshot())
	if !send(initial) {
		return
	}
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		select {
		case <-request.Context().Done():
			return
		case payload := <-channel:
			if !send(payload) {
				return
			}
		case <-heartbeat.C:
			if _, err := fmt.Fprintf(writer, ": keep-alive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

type modelRequest struct {
	Label    string `json:"label"`
	Action   string `json:"action"`
	Provider string `json:"provider"`
	Model    string `json:"model"`
	BaseURL  string `json:"baseUrl"`
	APIKey   string `json:"apiKey"`
}

func (s *Server) handleModel(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body modelRequest
	if err := decode(request, &body); err != nil {
		writeError(writer, err, http.StatusBadRequest)
		return
	}
	switch body.Action {
	case "select":
		if err := s.session.SetSelected(body.Label); err != nil {
			writeError(writer, err, http.StatusBadRequest)
			return
		}
	case "validate":
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			_ = s.session.ValidateModel(ctx, body.Label)
		}()
	case "manual":
		ctx, cancel := context.WithTimeout(request.Context(), 45*time.Second)
		defer cancel()
		label, err := s.session.AddManualModel(ctx, session.ManualModelRequest{
			Provider: body.Provider,
			Model:    body.Model,
			BaseURL:  body.BaseURL,
			APIKey:   body.APIKey,
		})
		if err != nil {
			writeError(writer, err, http.StatusBadRequest)
			return
		}
		writeJSON(writer, map[string]any{"ok": true, "label": label})
		return
	default:
		writeError(writer, fmt.Errorf("unknown action %q", body.Action), http.StatusBadRequest)
		return
	}
	writeJSON(writer, map[string]any{"ok": true})
}

func (s *Server) handleMode(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Mode model.BackupMode `json:"mode"`
	}
	if err := decode(request, &body); err != nil {
		writeError(writer, err, http.StatusBadRequest)
		return
	}
	if err := s.session.SetBackupMode(body.Mode); err != nil {
		writeError(writer, err, http.StatusBadRequest)
		return
	}
	writeJSON(writer, map[string]any{"ok": true})
}

func (s *Server) handlePrepare(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Force bool `json:"force"`
	}
	if err := decode(request, &body); err != nil && !errors.Is(err, io.EOF) {
		writeError(writer, err, http.StatusBadRequest)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		_ = s.session.Prepare(ctx, body.Force)
	}()
	s.session.AcknowledgeNotice()
	writeJSON(writer, map[string]any{"ok": true})
}

func (s *Server) handleStart(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body session.StartRequest
	if err := decode(request, &body); err != nil {
		writeError(writer, err, http.StatusBadRequest)
		return
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 45*time.Minute)
		defer cancel()
		_ = s.session.Start(ctx, body)
	}()
	writeJSON(writer, map[string]any{"ok": true})
}

func (s *Server) handleCancel(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := s.session.Cancel(); err != nil {
		writeError(writer, err, http.StatusConflict)
		return
	}
	writeJSON(writer, map[string]any{"ok": true})
}

func (s *Server) handleRollback(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if err := s.session.Rollback(); err != nil {
		writeError(writer, err, http.StatusConflict)
		return
	}
	writeJSON(writer, map[string]any{"ok": true})
}

func (s *Server) handleCleanup(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		KeepBackup bool `json:"keepBackup"`
	}
	if err := decode(request, &body); err != nil {
		writeError(writer, err, http.StatusBadRequest)
		return
	}
	if err := s.session.Cleanup(body.KeepBackup); err != nil {
		writeError(writer, err, http.StatusConflict)
		return
	}
	writeJSON(writer, map[string]any{"ok": true})
}

func (s *Server) handleReport(writer http.ResponseWriter, request *http.Request) {
	path := s.session.Snapshot().ReportPath
	if path == "" {
		http.Error(writer, "no report yet", http.StatusNotFound)
		return
	}
	data, err := os.ReadFile(path)
	if err != nil {
		http.Error(writer, "report unavailable", http.StatusNotFound)
		return
	}
	writer.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	writer.Header().Set("Content-Disposition", "attachment; filename="+filepath.Base(path))
	_, _ = writer.Write(data)
}

func (s *Server) handleQuit(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(writer, map[string]any{"ok": true})
	go func() {
		time.Sleep(300 * time.Millisecond)
		if s.quit != nil {
			s.quit()
		}
	}()
}

func decode(request *http.Request, target any) error {
	decoder := json.NewDecoder(io.LimitReader(request.Body, 256*1024))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}

func writeJSON(writer http.ResponseWriter, value any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(writer).Encode(value)
}

func writeError(writer http.ResponseWriter, err error, status int) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(map[string]string{"error": err.Error()})
}
