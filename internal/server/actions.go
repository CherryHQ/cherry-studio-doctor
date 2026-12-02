package server

import (
	"errors"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/CherryHQ/cherry-studio-doctor/internal/verify"
)

// handleReveal opens a server-resolved path in the system file manager. The
// client only names a target, so it cannot ask the service to open arbitrary
// paths.
func (s *Server) handleReveal(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Target string `json:"target"`
	}
	if err := decode(request, &body); err != nil {
		writeError(writer, err, http.StatusBadRequest)
		return
	}
	snapshot := s.session.Snapshot()
	var path string
	switch body.Target {
	case "backup":
		if snapshot.Backup != nil {
			path = snapshot.Backup.Path
		}
	case "report":
		path = snapshot.ReportPath
	case "data":
		path = snapshot.UserData
	default:
		writeError(writer, errors.New("unknown target"), http.StatusBadRequest)
		return
	}
	if path == "" {
		writeError(writer, errors.New("nothing to open"), http.StatusNotFound)
		return
	}
	if err := revealPath(path); err != nil {
		writeError(writer, err, http.StatusInternalServerError)
		return
	}
	writeJSON(writer, map[string]any{"ok": true})
}

func (s *Server) handleLaunch(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	launch := verify.LaunchApp(s.session.Config().Executable)
	if !launch.Started {
		detail := launch.Detail
		if detail == "" {
			detail = "could not start Cherry Studio"
		}
		writeError(writer, errors.New(detail), http.StatusConflict)
		return
	}
	writeJSON(writer, map[string]any{"ok": true})
}

func revealPath(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	var command *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		if info.IsDir() {
			command = exec.Command("open", path)
		} else {
			command = exec.Command("open", "-R", path)
		}
	case "windows":
		if info.IsDir() {
			command = exec.Command("explorer", path)
		} else {
			command = exec.Command("explorer", "/select,", path)
		}
	default:
		dir := path
		if !info.IsDir() {
			dir = filepath.Dir(path)
		}
		command = exec.Command("xdg-open", dir)
	}
	return command.Start()
}
