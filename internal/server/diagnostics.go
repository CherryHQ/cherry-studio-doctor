package server

import (
	"errors"
	"net/http"

	"github.com/CherryHQ/cherry-studio-doctor/internal/session"
)

func (s *Server) handleDiagnosticsUpload(writer http.ResponseWriter, request *http.Request) {
	if request.Method != http.MethodPost {
		http.Error(writer, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		Consent bool `json:"consent"`
	}
	if err := decode(request, &body); err != nil {
		writeError(writer, err, http.StatusBadRequest)
		return
	}
	result, err := s.session.UploadDiagnostics(body.Consent)
	if err != nil {
		switch {
		case errors.Is(err, session.ErrConsentRequired):
			writeError(writer, err, http.StatusBadRequest)
		case errors.Is(err, session.ErrUploadUnavailable), errors.Is(err, session.ErrUploadBusy):
			writeError(writer, err, http.StatusConflict)
		default:
			writeError(writer, err, http.StatusBadGateway)
		}
		return
	}
	writeJSON(writer, result)
}
