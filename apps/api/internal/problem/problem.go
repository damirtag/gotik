// Package problem writes the shared public error envelope.
package problem

import (
	"encoding/json"
	"net/http"
)

// Error is the API error shared by metadata and media delivery.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// Write sends an error envelope before the response is committed.
func Write(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(struct {
		Success bool  `json:"success"`
		Error   Error `json:"error"`
	}{false, Error{code, message}})
}
