package server

import (
	"errors"
	"net/http"
)

func (s *Server) handleBackups(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodGet {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	writeJSON(writer, s.session.BackupDiscovery())
}

func (s *Server) handleBackupInspect(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Path string `json:"path"`
	}
	if err := decode(request, &body); err != nil {
		writeError(writer, err, http.StatusBadRequest)
		return
	}
	if body.Path == "" {
		writeError(writer, errors.New("backup path is required"), http.StatusBadRequest)
		return
	}
	report, err := s.session.InspectBackup(body.Path)
	if err != nil {
		writeError(writer, err, http.StatusBadRequest)
		return
	}
	writeJSON(writer, report)
}

func (s *Server) handleBackupRestore(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Path    string `json:"path"`
		Confirm string `json:"confirm"`
	}
	if err := decode(request, &body); err != nil {
		writeError(writer, err, http.StatusBadRequest)
		return
	}
	if body.Path == "" {
		writeError(writer, errors.New("backup path is required"), http.StatusBadRequest)
		return
	}
	result, err := s.session.RestoreBackup(body.Path, body.Confirm)
	if err != nil {
		writeError(writer, err, http.StatusBadRequest)
		return
	}
	writeJSON(writer, result)
}
