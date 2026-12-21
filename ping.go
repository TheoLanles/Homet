package main

// Ping d'une machine du réseau local, pour les widgets (le navigateur ne sait pas le faire).
//
//	GET /api/ping?ip=192.168.1.20  -> {up, ms}
//
// Utilise la commande ping du système : aucun droit particulier pour Homet. Sans session, seules les
// adresses enregistrées dans le plugin Wake-on-LAN sont acceptées, pour ne pas servir à explorer le réseau.

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

var pingTime = regexp.MustCompile(`[=<]\s*([0-9]+(?:[.,][0-9]+)?)\s*ms`)

// parsePing lit la sortie de ping. Sous Windows, un « hôte inaccessible » sort aussi avec le code 0 :
// seule une réponse portant un TTL compte.
func parsePing(out string, windows bool) (up bool, ms int) {
	if windows && !strings.Contains(strings.ToUpper(out), "TTL=") {
		return false, 0
	}
	if m := pingTime.FindStringSubmatch(out); m != nil {
		f, _ := strconv.ParseFloat(strings.Replace(m[1], ",", ".", 1), 64)
		return true, int(f + 0.5)
	}
	return false, 0
}

func (s *Server) knownIP(ip string) bool {
	var saved struct {
		Machines []struct {
			IP string `json:"ip"`
		} `json:"machines"`
	}
	_ = json.Unmarshal(s.store.Get().Settings.PluginData["wol"], &saved)
	for _, m := range saved.Machines {
		if m.IP == ip {
			return true
		}
	}
	return false
}

func (s *Server) handlePing(w http.ResponseWriter, r *http.Request) {
	raw := r.URL.Query().Get("ip")
	ip := net.ParseIP(raw)
	if ip == nil || !(ip.IsPrivate() || ip.IsLoopback()) {
		http.Error(w, "adresse IP du réseau local attendue", 400)
		return
	}
	if !s.authed(r) && !s.knownIP(raw) {
		http.Error(w, "mot de passe requis", http.StatusUnauthorized)
		return
	}
	windows := runtime.GOOS == "windows"
	args := []string{"-c", "1", "-W", "2", ip.String()}
	if windows {
		args = []string{"-n", "1", "-w", "2000", ip.String()}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 4*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ping", args...).CombinedOutput()
	up, ms := parsePing(string(out), windows)
	// ping sort en erreur quand la machine ne répond pas ; une erreur sans sortie vient du serveur
	if err != nil && len(out) == 0 {
		http.Error(w, "ping impossible sur le serveur", 500)
		return
	}
	writeJSON(w, 200, map[string]any{"up": up && err == nil, "ms": ms})
}
