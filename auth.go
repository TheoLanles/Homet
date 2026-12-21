package main

// Mot de passe d'édition, facultatif. Sans lui, tout reste ouvert. Avec lui, la consultation reste libre et
// toute modification demande une session.
//
//	GET  /api/auth            -> {enabled, authed}
//	POST /api/auth/login      -> {password}
//	POST /api/auth/logout
//	POST /api/auth/password   -> {current, password}   (password vide = supprimer la protection)
//
// Seule une empreinte PBKDF2 est gardée, dans <data>/auth.json. Mot de passe oublié : supprimer ce fichier.

import (
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookie = "homet_session"
	sessionTTL    = 30 * 24 * time.Hour
	pbkdf2Rounds  = 600_000
	minPassword   = 6
)

type authFile struct {
	Salt   string `json:"salt"`
	Hash   string `json:"hash"`
	Secret string `json:"secret"` // signe les sessions ; changé avec le mot de passe
}

var loginMu sync.Mutex // un essai à la fois : limite la devinette

func (s *Server) authPath() string { return filepath.Join(s.dataDir, "auth.json") }

// authLoad : ok=false quand aucun mot de passe n'est défini. Un fichier illisible verrouille (jamais l'inverse).
func (s *Server) authLoad() (authFile, bool) {
	var a authFile
	b, err := os.ReadFile(s.authPath())
	if os.IsNotExist(err) {
		return a, false
	}
	if err == nil {
		_ = json.Unmarshal(b, &a)
	}
	return a, true
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func derive(password, salt string) string {
	k, err := pbkdf2.Key(sha256.New, password, []byte(salt), pbkdf2Rounds, 32)
	if err != nil {
		return ""
	}
	return hex.EncodeToString(k)
}

func (a authFile) check(password string) bool {
	return a.Hash != "" && hmac.Equal([]byte(derive(password, a.Salt)), []byte(a.Hash))
}

func (a authFile) sign(expiry string) string {
	m := hmac.New(sha256.New, []byte(a.Secret))
	m.Write([]byte(expiry))
	return hex.EncodeToString(m.Sum(nil))
}

// authed : vrai si aucune protection, ou si la requête porte une session valide.
func (s *Server) authed(r *http.Request) bool {
	a, on := s.authLoad()
	if !on {
		return true
	}
	c, err := r.Cookie(sessionCookie)
	if err != nil || a.Secret == "" {
		return false
	}
	expiry, mac, found := strings.Cut(c.Value, ".")
	if !found || !hmac.Equal([]byte(mac), []byte(a.sign(expiry))) {
		return false
	}
	t, err := strconv.ParseInt(expiry, 10, 64)
	return err == nil && time.Now().Unix() < t
}

func setSession(w http.ResponseWriter, a authFile) {
	expiry := strconv.FormatInt(time.Now().Add(sessionTTL).Unix(), 10)
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: expiry + "." + a.sign(expiry), Path: "/",
		MaxAge: int(sessionTTL.Seconds()), HttpOnly: true, SameSite: http.SameSiteLaxMode})
}

// guard exige une session pour tout ce qui modifie, et pour lire les sauvegardes et les sources Grafana.
func (s *Server) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		write := r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions
		private := strings.HasPrefix(r.URL.Path, "/api/backups") || r.URL.Path == "/api/grafana/datasources"
		open := r.URL.Path == "/api/auth/login" || r.URL.Path == "/api/auth/logout" ||
			strings.HasPrefix(r.URL.Path, "/api/push/") // protégé par son propre jeton
		if (write || private) && !open && !s.authed(r) {
			http.Error(w, "mot de passe requis", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// knownQuery : sans session, seules les requêtes des widgets enregistrés ou écrites dans un plugin sont permises.
func (s *Server) knownQuery(expr string) bool {
	norm := func(q string) string { return strings.TrimSpace(strings.ReplaceAll(q, "\r\n", "\n")) }
	expr = norm(expr)
	var saved struct {
		Widgets []struct {
			Query string `json:"query"`
		} `json:"widgets"`
	}
	_ = json.Unmarshal(s.store.Get().Settings.PluginData["grafana"], &saved)
	for _, w := range saved.Widgets {
		if norm(w.Query) == expr {
			return true
		}
	}
	for _, name := range s.listPlugins() {
		p, ok := s.pluginPath(name)
		if !ok {
			continue
		}
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		code := strings.ReplaceAll(string(b), "\r\n", "\n")
		// la requête doit être une chaîne entière du fichier, pas un morceau
		for _, quote := range []string{"`", "'", `"`} {
			if strings.Contains(code, quote+expr+quote) {
				return true
			}
		}
	}
	return false
}

func (s *Server) handleAuth(w http.ResponseWriter, r *http.Request) {
	_, on := s.authLoad()
	writeJSON(w, 200, map[string]bool{"enabled": on, "authed": s.authed(r)})
}

func readJSON(r *http.Request, v any) error {
	return json.NewDecoder(io.LimitReader(r.Body, 1<<14)).Decode(v)
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var in struct{ Password string }
	if readJSON(r, &in) != nil {
		http.Error(w, "requête invalide", 400)
		return
	}
	loginMu.Lock()
	defer loginMu.Unlock()
	a, on := s.authLoad()
	if on && loginFails.blocked(r) {
		http.Error(w, tooMany, http.StatusTooManyRequests)
		return
	}
	if on && !a.check(in.Password) {
		loginFails.fail(r)
		time.Sleep(time.Second)
		http.Error(w, "mot de passe incorrect", http.StatusUnauthorized)
		return
	}
	if on {
		loginFails.succeed(r)
		setSession(w, a)
	}
	writeJSON(w, 200, map[string]bool{"authed": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	http.SetCookie(w, triedCookie(24*time.Hour)) // verrouillé volontairement : pas de reconnexion automatique
	writeJSON(w, 200, map[string]bool{"authed": false})
}

func (s *Server) handlePassword(w http.ResponseWriter, r *http.Request) {
	var in struct{ Current, Password string }
	if readJSON(r, &in) != nil {
		http.Error(w, "requête invalide", 400)
		return
	}
	loginMu.Lock()
	defer loginMu.Unlock()
	old, on := s.authLoad()
	if on && loginFails.blocked(r) {
		http.Error(w, tooMany, http.StatusTooManyRequests)
		return
	}
	if on && !old.check(in.Current) {
		loginFails.fail(r)
		time.Sleep(time.Second)
		http.Error(w, "mot de passe actuel incorrect", http.StatusForbidden)
		return
	}
	if in.Password == "" {
		// sans mot de passe il n'y a plus de protection : OpenID est retiré avec
		if err := os.Remove(s.oidcPath()); err != nil && !os.IsNotExist(err) {
			http.Error(w, err.Error(), 500)
			return
		}
		if err := os.Remove(s.authPath()); err != nil && !os.IsNotExist(err) {
			http.Error(w, err.Error(), 500)
			return
		}
		writeJSON(w, 200, map[string]bool{"enabled": false})
		return
	}
	if len(in.Password) < minPassword {
		http.Error(w, "6 caractères au minimum", 400)
		return
	}
	a := authFile{Salt: randomHex(16), Secret: randomHex(32)}
	a.Hash = derive(in.Password, a.Salt)
	b, _ := json.Marshal(a)
	if err := os.WriteFile(s.authPath(), b, 0o600); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	setSession(w, a)
	writeJSON(w, 200, map[string]bool{"enabled": true})
}
