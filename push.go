package main

// Réception de petits JSON envoyés par d'autres machines (compteurs pour les widgets).
//
//	GET  /api/push/{name}  -> le dernier JSON reçu
//	POST /api/push/{name}  -> avec « Authorization: Bearer <jeton> », le jeton étant celui de <data>/push.token
//
// Sans fichier push.token, l'envoi est désactivé.

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var pushName = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)

func (s *Server) handlePush(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/api/push/")
	if !pushName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	file := filepath.Join(s.dataDir, "push", name+".json")
	switch r.Method {
	case http.MethodGet:
		w.Header().Set("Cache-Control", "no-store")
		http.ServeFile(w, r, file)
	case http.MethodPost:
		b, _ := os.ReadFile(filepath.Join(s.dataDir, "push.token"))
		token := strings.TrimSpace(string(b))
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if len(token) < 32 || subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			http.Error(w, "jeton refusé", http.StatusUnauthorized)
			return
		}
		body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
		if err != nil || !json.Valid(body) {
			http.Error(w, "JSON invalide ou trop gros", 400)
			return
		}
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		if err := os.WriteFile(file, body, 0o644); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		writeJSON(w, 200, map[string]string{"name": name})
	default:
		http.Error(w, "méthode non autorisée", 405)
	}
}
