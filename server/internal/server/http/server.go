package http

import (
	"encoding/json"
	"net/http"

	"github.com/rvabraham/spot/server/internal/netapi/control"
)

func writeJSON(w http.ResponseWriter, status int, raw json.RawMessage) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(raw)
}

func statusForError(err error) int {
	return control.StatusForError(err)
}
