package main

// Connexion OpenID Connect (Authentik…), en plus du mot de passe d'édition qui reste le secours.
//
//	GET  /api/oidc            -> réglages (sans le secret)        session requise
//	PUT  /api/oidc            -> {url, issuer, clientId, clientSecret, groups, auto}   issuer vide = désactiver
//	GET  /api/oidc/login      -> redirige vers le fournisseur (?silent=1 : sans écran de connexion)
//	GET  /api/oidc/callback   -> retour du fournisseur, ouvre la session
//
// Code d'autorisation + PKCE. L'ID token vient directement du point de jeton en TLS : sa signature n'a pas à
// être revérifiée (OpenID Connect Core 3.1.3.7) ; émetteur, destinataire, expiration et nonce le sont.

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	oidcFlowCookie  = "homet_oidc" // état d'une connexion en cours
	oidcTriedCookie = "homet_sso"  // évite de retenter en boucle la connexion silencieuse
)

type oidcConfig struct {
	URL          string `json:"url"`    // adresse publique de Homet, celle enregistrée chez le fournisseur
	Issuer       string `json:"issuer"` // ex. https://auth.example/application/o/homet/
	ClientID     string `json:"clientId"`
	ClientSecret string `json:"clientSecret"`
	Groups       string `json:"groups"`          // groupes autorisés (virgules), vide = tous ceux du fournisseur
	Users        string `json:"users,omitempty"` // ancien réglage : reste appliqué tant qu'aucun groupe n'est saisi
	Auto         bool   `json:"auto"`            // connexion silencieuse à l'ouverture de la page
}

type oidcEndpoints struct {
	Issuer string `json:"issuer"`
	Auth   string `json:"authorization_endpoint"`
	Token  string `json:"token_endpoint"`
}

var oidcHTTP = &http.Client{Timeout: 8 * time.Second}

func (s *Server) oidcPath() string { return filepath.Join(s.dataDir, "oidc.json") }

// oidcLoad : ok seulement si OpenID est configuré et qu'un mot de passe existe (il signe les sessions).
func (s *Server) oidcLoad() (oidcConfig, bool) {
	var c oidcConfig
	b, err := os.ReadFile(s.oidcPath())
	if err != nil || json.Unmarshal(b, &c) != nil {
		return c, false
	}
	_, on := s.authLoad()
	return c, on && c.Issuer != "" && c.ClientID != ""
}

// secureURL : https, ou http vers la machine elle-même.
func secureURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return false
	}
	ip := net.ParseIP(u.Hostname())
	return u.Scheme == "https" || (u.Scheme == "http" && (u.Hostname() == "localhost" || (ip != nil && ip.IsLoopback())))
}

func discover(ctx context.Context, issuer string) (oidcEndpoints, error) {
	var e oidcEndpoints
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimRight(issuer, "/")+"/.well-known/openid-configuration", nil)
	if err != nil {
		return e, err
	}
	resp, err := oidcHTTP.Do(req)
	if err != nil {
		return e, errors.New("fournisseur OpenID : " + errText(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 1<<18)).Decode(&e) != nil || !secureURL(e.Auth) || !secureURL(e.Token) {
		return e, errors.New("adresse de l'émetteur incorrecte (découverte OpenID impossible)")
	}
	return e, nil
}

func (s *Server) handleOIDCConfig(w http.ResponseWriter, r *http.Request) {
	var old oidcConfig
	if b, err := os.ReadFile(s.oidcPath()); err == nil {
		_ = json.Unmarshal(b, &old)
	}
	switch r.Method {
	case http.MethodGet:
		if !s.authed(r) {
			http.Error(w, "mot de passe requis", http.StatusUnauthorized)
			return
		}
		out := old
		out.ClientSecret = ""
		writeJSON(w, 200, map[string]any{"config": out, "hasSecret": old.ClientSecret != ""})
	case http.MethodPut:
		var c oidcConfig
		if readJSON(r, &c) != nil {
			http.Error(w, "requête invalide", 400)
			return
		}
		c.URL = strings.TrimRight(strings.TrimSpace(c.URL), "/")
		c.Issuer, c.ClientID = strings.TrimSpace(c.Issuer), strings.TrimSpace(c.ClientID)
		if c.Issuer == "" {
			if err := os.Remove(s.oidcPath()); err != nil && !os.IsNotExist(err) {
				http.Error(w, err.Error(), 500)
				return
			}
			writeJSON(w, 200, map[string]bool{"enabled": false})
			return
		}
		if _, on := s.authLoad(); !on {
			http.Error(w, "définis d'abord un mot de passe : il reste le secours", 400)
			return
		}
		if !secureURL(c.Issuer) || c.ClientID == "" {
			http.Error(w, "émetteur en https et identifiant client obligatoires", 400)
			return
		}
		if u, err := url.Parse(c.URL); err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			http.Error(w, "adresse de Homet invalide", 400)
			return
		}
		if c.ClientSecret == "" {
			if old.ClientSecret != "" && c.Issuer != old.Issuer {
				http.Error(w, "l'émetteur change : ressaisis le secret", 400)
				return
			}
			c.ClientSecret = old.ClientSecret
		}
		if _, err := discover(r.Context(), c.Issuer); err != nil {
			http.Error(w, err.Error(), 400)
			return
		}
		b, _ := json.Marshal(c)
		if err := os.WriteFile(s.oidcPath(), b, 0o600); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		writeJSON(w, 200, map[string]bool{"enabled": true})
	default:
		http.Error(w, "méthode non autorisée", 405)
	}
}

func challenge(verifier string) string {
	h := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(h[:])
}

func flowCookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{Name: oidcFlowCookie, Value: value, Path: "/api/oidc", MaxAge: maxAge, HttpOnly: true, SameSite: http.SameSiteLaxMode}
}

// triedCookie empêche la connexion automatique pendant quelque temps (échec, ou verrouillage volontaire).
func triedCookie(d time.Duration) *http.Cookie {
	return &http.Cookie{Name: oidcTriedCookie, Value: "1", Path: "/", MaxAge: int(d.Seconds()), HttpOnly: true, SameSite: http.SameSiteLaxMode}
}

// autoLogin : faut-il tenter la connexion silencieuse pour cette page ?
func (s *Server) autoLogin(r *http.Request) bool {
	c, ok := s.oidcLoad()
	if !ok || !c.Auto || s.authed(r) || r.URL.Query().Has("kiosk") || r.URL.Query().Has("sso") {
		return false
	}
	if _, err := r.Cookie(oidcTriedCookie); err == nil {
		return false
	}
	return r.URL.Path != "/login" && sameHost(c.URL, r) // seulement sur l'adresse enregistrée chez le fournisseur
}

func sameHost(raw string, r *http.Request) bool {
	u, err := url.Parse(raw)
	return err == nil && u.Host == r.Host
}

func (s *Server) handleOIDCLogin(w http.ResponseWriter, r *http.Request) {
	c, ok := s.oidcLoad()
	a, _ := s.authLoad()
	if !ok {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	silent := r.URL.Query().Get("silent") == "1"
	e, err := discover(r.Context(), c.Issuer)
	if err != nil {
		s.oidcFail(w, r, silent, err.Error())
		return
	}
	state, nonce, verifier := randomHex(16), randomHex(16), randomHex(32)
	mode := "0"
	if silent {
		mode = "1"
		http.SetCookie(w, triedCookie(5*time.Minute))
	}
	payload := state + "|" + nonce + "|" + verifier + "|" + mode
	http.SetCookie(w, flowCookie(base64.RawURLEncoding.EncodeToString([]byte(payload))+"."+a.sign(payload), 600))
	q := url.Values{
		"response_type": {"code"}, "client_id": {c.ClientID}, "redirect_uri": {c.URL + "/api/oidc/callback"},
		"scope": {"openid profile email"}, "state": {state}, "nonce": {nonce},
		"code_challenge": {challenge(verifier)}, "code_challenge_method": {"S256"},
	}
	if silent {
		q.Set("prompt", "none")
	}
	sep := "?"
	if strings.Contains(e.Auth, "?") {
		sep = "&"
	}
	http.Redirect(w, r, e.Auth+sep+q.Encode(), http.StatusFound)
}

// oidcFail revient au tableau ; l'erreur n'est montrée que si la connexion avait été demandée.
func (s *Server) oidcFail(w http.ResponseWriter, r *http.Request, silent bool, msg string) {
	http.SetCookie(w, triedCookie(5*time.Minute))
	target := "/"
	if !silent {
		target = "/?sso=" + url.QueryEscape(msg)
	}
	http.Redirect(w, r, target, http.StatusFound)
}

func (s *Server) handleOIDCCallback(w http.ResponseWriter, r *http.Request) {
	c, ok := s.oidcLoad()
	a, _ := s.authLoad()
	cookie, err := r.Cookie(oidcFlowCookie)
	if !ok || err != nil {
		s.oidcFail(w, r, false, "connexion expirée, recommence")
		return
	}
	http.SetCookie(w, flowCookie("", -1))
	enc, mac, _ := strings.Cut(cookie.Value, ".")
	raw, err := base64.RawURLEncoding.DecodeString(enc)
	parts := strings.Split(string(raw), "|")
	if err != nil || len(parts) != 4 || !hmac.Equal([]byte(mac), []byte(a.sign(string(raw)))) {
		s.oidcFail(w, r, false, "connexion invalide")
		return
	}
	state, nonce, verifier, silent := parts[0], parts[1], parts[2], parts[3] == "1"
	q := r.URL.Query()
	if q.Get("state") != state {
		s.oidcFail(w, r, silent, "connexion invalide")
		return
	}
	if e := q.Get("error"); e != "" {
		s.oidcFail(w, r, silent, "refusé par le fournisseur : "+e)
		return
	}
	who, err := exchange(r.Context(), c, q.Get("code"), verifier, nonce)
	if err != nil {
		s.oidcFail(w, r, silent, err.Error())
		return
	}
	if !allowed(c, who) {
		s.oidcFail(w, r, silent, "ce compte n'est pas autorisé à modifier Homet")
		return
	}
	setSession(w, a)
	// nom affiché une fois par la page (« Bienvenue … »), qui efface aussitôt le cookie
	name := who.Name
	if name == "" {
		name = who.Username
	}
	http.SetCookie(w, &http.Cookie{Name: "homet_welcome", Value: url.PathEscape(name), Path: "/", MaxAge: 60, SameSite: http.SameSiteLaxMode})
	http.Redirect(w, r, "/", http.StatusFound)
}

type oidcClaims struct {
	Issuer   string   `json:"iss"`
	Audience any      `json:"aud"`
	Expiry   int64    `json:"exp"`
	Nonce    string   `json:"nonce"`
	Subject  string   `json:"sub"`
	Name     string   `json:"name"`
	Username string   `json:"preferred_username"`
	Email    string   `json:"email"`
	Groups   []string `json:"groups"`
}

func exchange(ctx context.Context, c oidcConfig, code, verifier, nonce string) (oidcClaims, error) {
	var claims oidcClaims
	e, err := discover(ctx, c.Issuer)
	if err != nil {
		return claims, err
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {c.URL + "/api/oidc/callback"},
		"client_id": {c.ClientID}, "client_secret": {c.ClientSecret}, "code_verifier": {verifier}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, e.Token, strings.NewReader(form.Encode()))
	if err != nil {
		return claims, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := oidcHTTP.Do(req)
	if err != nil {
		return claims, errors.New("fournisseur OpenID : " + errText(err))
	}
	defer resp.Body.Close()
	var out struct {
		IDToken string `json:"id_token"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 1<<18)).Decode(&out) != nil {
		return claims, errors.New("le fournisseur a refusé l'échange (identifiant ou secret ?)")
	}
	parts := strings.Split(out.IDToken, ".")
	if len(parts) != 3 {
		return claims, errors.New("jeton d'identité absent")
	}
	body, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || json.Unmarshal(body, &claims) != nil {
		return claims, errors.New("jeton d'identité illisible")
	}
	audOK := claims.Audience == c.ClientID
	if list, ok := claims.Audience.([]any); ok {
		for _, v := range list {
			audOK = audOK || v == c.ClientID
		}
	}
	if claims.Issuer != e.Issuer || !audOK || claims.Nonce != nonce || time.Now().Unix() >= claims.Expiry {
		return claims, errors.New("jeton d'identité refusé")
	}
	return claims, nil
}

// allowed : membre d'un des groupes saisis. Les noms de groupes peuvent contenir des espaces.
func allowed(c oidcConfig, who oidcClaims) bool {
	split := func(list string) []string {
		out := []string{}
		for _, v := range strings.FieldsFunc(list, func(r rune) bool { return r == ',' || r == ';' || r == '\n' }) {
			if v = strings.TrimSpace(v); v != "" {
				out = append(out, v)
			}
		}
		return out
	}
	want, have := split(c.Groups), who.Groups
	if len(want) == 0 {
		want, have = split(c.Users), []string{who.Username, who.Email, who.Subject}
	}
	if len(want) == 0 {
		return true
	}
	for _, w := range want {
		for _, h := range have {
			if h != "" && strings.EqualFold(w, h) {
				return true
			}
		}
	}
	return false
}
