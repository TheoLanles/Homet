// Homet — tableau de bord de liens pour homelab.
// Aucune dépendance externe : bibliothèque standard uniquement.
package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image"
	"image/draw"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

//go:embed web
var webFS embed.FS

// Numéro de version : fichier VERSION ; la date de build est injectée au déploiement
// (go build -ldflags "-X main.buildDate=...").
//
//go:embed VERSION
var versionFile string

var buildDate = ""

func versionInfo() string {
	b, _ := json.Marshal(map[string]string{"v": strings.TrimSpace(versionFile), "build": buildDate})
	return string(b)
}

// ---------- modèle ----------

type App struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	URL         string `json:"url"`
	Description string `json:"description"`
	Category    string `json:"category"`
	Icon        string `json:"icon"`              // URL d'image ; vide = favicon auto, puis lettre
	Check       string `json:"check"`             // "" ou "http" (défaut), "tcp", "off"
	CheckURL    string `json:"checkUrl"`          // adresse de test (URL en http, host:port en tcp) ; vide = adresse de l'appli
	Private     bool   `json:"private,omitempty"` // visible seulement une fois connecté
}

type Background struct {
	Type   string `json:"type"` // none | color | gradient | image
	Color1 string `json:"color1"`
	Color2 string `json:"color2"`
	// Variantes pour le mode clair (le fond change avec le thème).
	Color1L string `json:"color1l"`
	Color2L string `json:"color2l"`
	Angle   int    `json:"angle"`
	Image   string `json:"image"`
	Blur    int    `json:"blur"` // px
	Dim     int    `json:"dim"`  // 0-90 %
}

type Settings struct {
	Name             string                     `json:"name"`
	Theme            string                     `json:"theme"` // dark | light | auto
	Accent           string                     `json:"accent"`
	Background       Background                 `json:"background"`
	OpenInNewTab     bool                       `json:"openInNewTab"`
	ShowStatus       bool                       `json:"showStatus"`
	ShowDescription  bool                       `json:"showDescription"`
	NoPalette        bool                       `json:"noPalette"`   // désactiver la palette Ctrl+K
	WidgetSlots      map[string]int             `json:"widgetSlots"` // widget de plugin -> case (0 à 3) de l'en-tête
	ActionsDock      bool                       `json:"actionsDock"` // boutons en colonne, en bas à droite
	NoDashboardIcons bool                       `json:"noDashboardIcons"`
	ShowLatency      bool                       `json:"showLatency"`     // afficher les ms (indépendant de la pastille)
	NoStatusDetails  bool                       `json:"noStatusDetails"` // masquer l'infobulle (code HTTP, erreur)
	StrictTLS        bool                       `json:"strictTls"`       // vérifier les certificats (off par défaut : homelab = auto-signés)
	StatusInterval   int                        `json:"statusInterval"`  // secondes ; 0 = 30
	DisabledPlugins  []string                   `json:"disabledPlugins"`
	BackupKeep       int                        `json:"backupKeep"`     // sauvegardes gardées (4 à 12)
	RemovedPlugins   []string                   `json:"removedPlugins"` // fichiers de plugins retirés (restaurables)
	PluginData       map[string]json.RawMessage `json:"pluginData"`
}

type Config struct {
	Rev        int64    `json:"rev"` // augmente à chaque enregistrement ; détecte une page restée sur une ancienne version
	Settings   Settings `json:"settings"`
	Categories []string `json:"categories"` // ordre d'affichage des groupes
	Apps       []App    `json:"apps"`
}

func defaultConfig() Config {
	return Config{
		Settings: Settings{
			Name:   "Homet",
			Theme:  "dark",
			Accent: "#e8a33d",
			Background: Background{
				Type: "none", Color1: "#141415", Color2: "#232325", Color1L: "#fafafa", Color2L: "#ececee", Angle: 160, Blur: 0, Dim: 0,
			},
			OpenInNewTab:    true,
			ShowStatus:      true,
			ShowLatency:     true,
			ShowDescription: true,
			DisabledPlugins: []string{},
			RemovedPlugins:  []string{},
			PluginData:      map[string]json.RawMessage{},
		},
		Categories: []string{"Exemple"},
		Apps: []App{
			{ID: "demo-1", Name: "Homet", URL: "https://github.com", Description: "Exemple", Category: "Exemple"},
		},
	}
}

// ---------- stockage ----------

type Store struct {
	mu   sync.RWMutex
	path string
	cfg  Config
}

func NewStore(path string) (*Store, error) {
	s := &Store{path: path, cfg: defaultConfig()}
	b, err := os.ReadFile(path)
	switch {
	case os.IsNotExist(err):
		return s, s.save()
	case err != nil:
		return nil, err
	}
	if err := json.Unmarshal(b, &s.cfg); err != nil {
		return nil, fmt.Errorf("config illisible (%s): %w", path, err)
	}
	s.normalize(&s.cfg)
	return s, nil
}

func (s *Store) normalize(c *Config) {
	if strings.TrimSpace(c.Settings.Name) == "" {
		c.Settings.Name = "Homet"
	}
	switch c.Settings.Theme {
	case "dark", "light", "auto":
	default:
		c.Settings.Theme = "dark"
	}
	if c.Settings.BackupKeep == 0 {
		c.Settings.BackupKeep = backupMax
	}
	c.Settings.BackupKeep = min(max(c.Settings.BackupKeep, backupMin), backupMax)
	if c.Settings.RemovedPlugins == nil {
		c.Settings.RemovedPlugins = []string{}
	}
	if c.Settings.DisabledPlugins == nil {
		c.Settings.DisabledPlugins = []string{}
	}
	if c.Settings.PluginData == nil {
		c.Settings.PluginData = map[string]json.RawMessage{}
	}
	if c.Apps == nil {
		c.Apps = []App{}
	}
	// Catégories : sans doublon, sans nom vide ; celles déjà utilisées par des applis
	// (anciennes configs) sont ajoutées à la fin.
	seen := map[string]bool{}
	cats := []string{}
	add := func(n string) string {
		n = strings.TrimSpace(n)
		if n != "" && !seen[strings.ToLower(n)] {
			seen[strings.ToLower(n)] = true
			cats = append(cats, n)
		}
		return n
	}
	for _, n := range c.Categories {
		add(n)
	}
	for i := range c.Apps {
		c.Apps[i].Category = add(c.Apps[i].Category)
	}
	c.Categories = cats
}

func (s *Store) Get() Config {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cfg
}

// errStale : la configuration a changé depuis que l'appelant l'a lue.
var errStale = errors.New("Homet a été modifié depuis un autre onglet ou appareil")

// Update enregistre c seulement si elle part de la version actuelle.
func (s *Store) Update(c Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c.Rev != s.cfg.Rev {
		return errStale
	}
	return s.set(c)
}

// Set enregistre c sans condition (restauration d'une sauvegarde).
func (s *Store) Set(c Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.set(c)
}

// set est appelé avec s.mu verrouillé.
func (s *Store) set(c Config) error {
	s.normalize(&c)
	c.Rev = s.cfg.Rev + 1
	s.backup(c, false)
	old := s.cfg
	s.cfg = c
	if err := s.save(); err != nil {
		s.cfg = old
		return err
	}
	s.prune() // le maximum a pu baisser
	return nil
}

// save écrit de façon atomique (fichier temporaire puis renommage).
func (s *Store) save() error {
	b, err := json.MarshalIndent(s.cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

// ---------- serveur ----------

type Server struct {
	store          *Store
	dataDir        string
	pluginsDir     string
	noPluginUpload bool
	idxMu          sync.Mutex
	lqipMu         sync.Mutex
	lqipCache      map[string]string
	status         statusCache
}

// lqip renvoie une miniature floue (data URI JPEG d'environ 1 Ko) de l'image de fond téléversée.
// Elle est injectée dans la page : le tout premier rendu montre déjà le fond, flou, avant que
// la grande image soit décodée. Vide si le format n'est pas décodable (webp, avif, svg, URL externe).
func (s *Server) lqip(imageURL string) string {
	if !strings.HasPrefix(imageURL, "/uploads/") {
		return ""
	}
	name := filepath.Base(imageURL)
	path := filepath.Join(s.dataDir, "uploads", name)
	fi, err := os.Stat(path)
	if err != nil {
		return ""
	}
	key := fmt.Sprintf("%s|%d", name, fi.ModTime().UnixNano())
	s.lqipMu.Lock()
	if v, ok := s.lqipCache[key]; ok {
		s.lqipMu.Unlock()
		return v
	}
	s.lqipMu.Unlock()

	out := ""
	if f, err := os.Open(path); err == nil {
		defer f.Close()
		if src, _, err := image.Decode(f); err == nil {
			b := src.Bounds()
			w, h := b.Dx(), b.Dy()
			if w > 0 && h > 0 {
				tw, th := 32, h*32/w
				if th < 1 {
					th = 1
				}
				dst := image.NewRGBA(image.Rect(0, 0, tw, th))
				draw.Draw(dst, dst.Bounds(), image.Black, image.Point{}, draw.Src)
				// moyenne par blocs (réduction "box")
				for y := 0; y < th; y++ {
					for x := 0; x < tw; x++ {
						x0, x1 := b.Min.X+x*w/tw, b.Min.X+(x+1)*w/tw
						y0, y1 := b.Min.Y+y*h/th, b.Min.Y+(y+1)*h/th
						if x1 <= x0 {
							x1 = x0 + 1
						}
						if y1 <= y0 {
							y1 = y0 + 1
						}
						var r, g, bl, n uint64
						for yy := y0; yy < y1; yy++ {
							for xx := x0; xx < x1; xx++ {
								cr, cg, cb, _ := src.At(xx, yy).RGBA()
								r, g, bl, n = r+uint64(cr>>8), g+uint64(cg>>8), bl+uint64(cb>>8), n+1
							}
						}
						i := dst.PixOffset(x, y)
						dst.Pix[i], dst.Pix[i+1], dst.Pix[i+2], dst.Pix[i+3] = uint8(r/n), uint8(g/n), uint8(bl/n), 255
					}
				}
				var buf bytes.Buffer
				if jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 60}) == nil {
					out = "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
				}
			}
		}
	}
	s.lqipMu.Lock()
	if s.lqipCache == nil {
		s.lqipCache = map[string]string{}
	}
	s.lqipCache[key] = out
	s.lqipMu.Unlock()
	return out
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// visibleConfig : sans session, les applis privées (et les catégories qui n'en contiennent que) n'existent pas.
// Sans mot de passe, tout le monde est « connecté » et voit tout.
func (s *Server) visibleConfig(r *http.Request) Config {
	c := s.store.Get()
	if s.authed(r) {
		return c
	}
	apps := []App{}
	public, private := map[string]bool{}, map[string]bool{}
	for _, a := range c.Apps {
		if a.Private {
			private[a.Category] = true
			continue
		}
		public[a.Category] = true
		apps = append(apps, a)
	}
	cats := []string{}
	for _, n := range c.Categories {
		if public[n] || !private[n] {
			cats = append(cats, n)
		}
	}
	c.Apps, c.Categories = apps, cats // copies : la configuration enregistrée n'est pas touchée
	return c
}

func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, 200, s.visibleConfig(r))
	case http.MethodPut:
		r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
		var c Config
		if err := json.NewDecoder(r.Body).Decode(&c); err != nil {
			writeJSON(w, 400, map[string]string{"error": "JSON invalide"})
			return
		}
		if err := s.store.Update(c); errors.Is(err, errStale) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
			return
		} else if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, 200, s.store.Get())
	default:
		http.Error(w, "méthode non autorisée", 405)
	}
}

var imageExt = map[string]bool{".png": true, ".jpg": true, ".jpeg": true, ".webp": true, ".gif": true, ".avif": true, ".svg": true}

func (s *Server) handleUpload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "méthode non autorisée", 405)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 25<<20)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		writeJSON(w, 400, map[string]string{"error": "fichier trop gros (25 Mo max) ou invalide"})
		return
	}
	f, hdr, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": "champ 'file' manquant"})
		return
	}
	defer f.Close()
	ext := strings.ToLower(filepath.Ext(hdr.Filename))
	if !imageExt[ext] {
		writeJSON(w, 400, map[string]string{"error": "format non supporté (png, jpg, webp, gif, avif, svg)"})
		return
	}
	dir := filepath.Join(s.dataDir, "uploads")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	name := fmt.Sprintf("%d%s", time.Now().UnixNano(), ext)
	out, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	defer out.Close()
	if _, err := io.Copy(out, f); err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]string{"url": "/uploads/" + name})
}

// handleIndex sert la page avec la config et les plugins déjà injectés :
// le premier rendu utilise directement les préférences, sans attendre d'appel réseau
// (c'est ce qui évite le clignotement au rechargement).
func (s *Server) handleIndex(index []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.autoLogin(r) {
			http.Redirect(w, r, "/api/oidc/login?silent=1", http.StatusFound)
			return
		}
		conf := s.visibleConfig(r)
		cfg, err := json.Marshal(conf) // échappe <, > et & : sûr dans un <script>
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		var tags strings.Builder
		for _, name := range s.listPlugins() {
			v := int64(0)
			if p, ok := s.pluginPath(name); ok {
				if fi, err := os.Stat(p); err == nil {
					v = fi.ModTime().Unix()
				}
			}
			fmt.Fprintf(&tags, "<script src=\"/plugins/%s?v=%d\"></script>\n  ", url.PathEscape(name), v)
		}
		page := strings.Replace(string(index), "<!--HOMET_CONFIG-->", "<script>window.__HOMET__="+string(cfg)+";window.__HOMET_LQIP__=\""+s.lqip(conf.Settings.Background.Image)+"\";window.__HOMET_VERSION__="+versionInfo()+";window.__HOMET_AUTH__="+s.authInfo(r)+"</script>", 1)
		page = strings.Replace(page, "<!--HOMET_PLUGINS-->", tags.String(), 1)
		// adresse différente à chaque build : un cache (ex. « Cache Assets » de Nginx Proxy Manager) ne peut
		// pas resservir l'ancienne interface
		page = versioned(page)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		io.WriteString(w, page)
	}
}

// CheckResult est le résultat du test d'une appli.
type CheckResult struct {
	Up    bool   `json:"up"`
	MS    int    `json:"ms"`
	Code  int    `json:"code,omitempty"`  // code HTTP (mode http)
	Error string `json:"error,omitempty"` // raison en clair quand l'appli ne répond pas
}

func errText(err error) string {
	var ne net.Error
	var dns *net.DNSError
	msg := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &ne) && ne.Timeout()):
		return "délai dépassé"
	case errors.As(err, &dns):
		return "hôte introuvable"
	case strings.Contains(msg, "certificate") || strings.Contains(msg, "tls:"):
		return "certificat invalide"
	case errors.Is(err, syscall.ECONNREFUSED) || strings.Contains(msg, "refused") || strings.Contains(msg, "refusée"):
		return "connexion refusée"
	}
	return "injoignable"
}

// tcpTarget donne l'adresse host:port à tester en mode TCP.
func tcpTarget(a App) string {
	t := strings.TrimSpace(a.CheckURL)
	if t != "" && !strings.Contains(t, "://") {
		return t
	}
	raw := t
	if raw == "" {
		raw = a.URL
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" {
			port = "443"
		}
	}
	return net.JoinHostPort(u.Hostname(), port)
}

func checkTCP(ctx context.Context, target string) CheckResult {
	start := time.Now()
	conn, err := (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "tcp", target)
	ms := int(time.Since(start).Milliseconds())
	if err != nil {
		return CheckResult{MS: ms, Error: errText(err)}
	}
	conn.Close()
	return CheckResult{Up: true, MS: ms}
}

func checkHTTP(ctx context.Context, client *http.Client, target string) CheckResult {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return CheckResult{Error: "adresse invalide"}
	}
	req.Header.Set("User-Agent", "Homet-status/1.0")
	start := time.Now()
	resp, err := client.Do(req)
	ms := int(time.Since(start).Milliseconds())
	if err != nil {
		return CheckResult{MS: ms, Error: errText(err)}
	}
	resp.Body.Close()
	// < 500 = le service répond (un 401 ou 403 sur "/" est normal pour beaucoup d'applis)
	res := CheckResult{Up: resp.StatusCode < 500, MS: ms, Code: resp.StatusCode}
	if !res.Up {
		res.Error = "erreur serveur"
	}
	return res
}

// statusCache partage un même test entre tous les onglets et appareils ouverts.
type statusCache struct {
	mu  sync.Mutex // gardé pendant le test : les demandes simultanées attendent le même résultat
	at  time.Time
	rev int64
	res map[string]CheckResult
}

// handleStatus renvoie l'état des applis visibles. Le test est fait côté serveur (pas de souci CORS), et seules
// les adresses enregistrées dans la config sont contactées : pas de proxy ouvert.
func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	visible := s.visibleConfig(r)
	all := s.statuses()
	res := make(map[string]CheckResult, len(visible.Apps))
	for _, a := range visible.Apps {
		if v, ok := all[a.ID]; ok {
			res[a.ID] = v
		}
	}
	writeJSON(w, 200, res)
}

// statuses : résultat gardé la moitié de la fréquence choisie, 15 s au plus ; refait si la configuration change.
func (s *Server) statuses() map[string]CheckResult {
	c := &s.status
	c.mu.Lock()
	defer c.mu.Unlock()
	cfg := s.store.Get()
	every := cfg.Settings.StatusInterval
	if every <= 0 {
		every = 30
	}
	ttl := min(time.Duration(every)*time.Second/2, 15*time.Second)
	if c.res == nil || c.rev != cfg.Rev || time.Since(c.at) >= ttl {
		c.res = checkApps(cfg)
		c.at, c.rev = time.Now(), cfg.Rev
	}
	return c.res
}

func checkApps(cfg Config) map[string]CheckResult {
	res := make(map[string]CheckResult, len(cfg.Apps))
	var mu sync.Mutex
	var wg sync.WaitGroup
	client := &http.Client{
		Timeout:       3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{InsecureSkipVerify: !cfg.Settings.StrictTLS},
			Proxy:           http.ProxyFromEnvironment,
		},
	}
	defer client.CloseIdleConnections()
	sem := make(chan struct{}, 16)
	for _, a := range cfg.Apps {
		if a.Check == "off" {
			continue
		}
		wg.Add(1)
		go func(a App) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			var out CheckResult
			if a.Check == "tcp" {
				if t := tcpTarget(a); t != "" {
					out = checkTCP(ctx, t)
				} else {
					out = CheckResult{Error: "adresse invalide"}
				}
			} else {
				target := strings.TrimSpace(a.CheckURL)
				if target == "" {
					target = a.URL
				}
				if !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
					return
				}
				out = checkHTTP(ctx, client, target)
			}
			mu.Lock()
			res[a.ID] = out
			mu.Unlock()
		}(a)
	}
	wg.Wait()
	return res
}

// ---------- Dashboard Icons (https://dashboardicons.com) ----------
// Le serveur télécharge l'icône une fois depuis jsDelivr puis la garde dans data/icons :
// le navigateur ne contacte jamais de tiers, et ça marche hors ligne ensuite.

const iconBase = "https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons/"

var iconName = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,80}$")

func fetchRemote(url string, max int64) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, 0, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, max))
	return body, resp.StatusCode, err
}

func serveIcon(w http.ResponseWriter, ext string, data []byte) {
	if ext == "svg" {
		w.Header().Set("Content-Type", "image/svg+xml")
	} else {
		w.Header().Set("Content-Type", "image/png")
	}
	// Un SVG ouvert directement ne doit pas pouvoir exécuter de script.
	w.Header().Set("Content-Security-Policy", "sandbox")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.Write(data)
}

func (s *Server) handleIcon(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !iconName.MatchString(name) {
		http.NotFound(w, r)
		return
	}
	dir := filepath.Join(s.dataDir, "icons")
	exts := []string{"svg", "png"}
	for _, ext := range exts {
		if b, err := os.ReadFile(filepath.Join(dir, name+"."+ext)); err == nil {
			serveIcon(w, ext, b)
			return
		}
	}
	miss := filepath.Join(dir, name+".miss")
	if fi, err := os.Stat(miss); err == nil && time.Since(fi.ModTime()) < 24*time.Hour {
		http.NotFound(w, r)
		return
	}
	notFound := true
	for _, ext := range exts {
		b, status, err := fetchRemote(iconBase+ext+"/"+name+"."+ext, 1<<20)
		if err != nil || (status != 200 && status != 404) {
			notFound = false // réseau ou CDN indisponible : on réessaiera plus tard
			continue
		}
		if status == 200 && len(b) > 0 {
			os.MkdirAll(dir, 0o755)
			os.WriteFile(filepath.Join(dir, name+"."+ext), b, 0o644)
			serveIcon(w, ext, b)
			return
		}
	}
	if notFound {
		os.MkdirAll(dir, 0o755)
		os.WriteFile(miss, nil, 0o644)
	}
	http.NotFound(w, r)
}

// handleIcons renvoie la liste des noms d'icônes disponibles (pour le sélecteur).
func (s *Server) handleIcons(w http.ResponseWriter, r *http.Request) {
	s.idxMu.Lock()
	defer s.idxMu.Unlock()
	dir := filepath.Join(s.dataDir, "icons")
	p := filepath.Join(dir, "_index.json")
	var names []string
	if fi, err := os.Stat(p); err == nil && time.Since(fi.ModTime()) < 7*24*time.Hour {
		if b, err := os.ReadFile(p); err == nil && json.Unmarshal(b, &names) == nil {
			writeJSON(w, 200, names)
			return
		}
	}
	if b, status, err := fetchRemote(iconBase+"tree.json", 8<<20); err == nil && status == 200 {
		var tree struct {
			SVG []string `json:"svg"`
			PNG []string `json:"png"`
		}
		if json.Unmarshal(b, &tree) == nil {
			src, ext := tree.SVG, ".svg"
			if len(src) == 0 {
				src, ext = tree.PNG, ".png"
			}
			names = []string{}
			for _, f := range src {
				if n := strings.TrimSuffix(f, ext); iconName.MatchString(n) {
					names = append(names, n)
				}
			}
			if out, err := json.Marshal(names); err == nil && len(names) > 0 {
				os.MkdirAll(dir, 0o755)
				os.WriteFile(p, out, 0o644)
			}
			writeJSON(w, 200, names)
			return
		}
	}
	// hors ligne : on sert l'ancien index s'il existe
	if b, err := os.ReadFile(p); err == nil && json.Unmarshal(b, &names) == nil {
		writeJSON(w, 200, names)
		return
	}
	writeJSON(w, 200, []string{})
}

var hexColor = regexp.MustCompile("^#[0-9a-fA-F]{6}$")

// handleFavicon dessine le favicon avec l'accent choisi dans les réglages.
func (s *Server) handleFavicon(w http.ResponseWriter, r *http.Request) {
	c := s.store.Get().Settings.Accent
	if !hexColor.MatchString(c) {
		c = "#e8a33d"
	}
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "no-cache")
	fmt.Fprintf(w, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32" fill="%s"><rect x="4" y="4" width="12" height="12" rx="3"/><rect x="20" y="4" width="8" height="12" rx="3"/><rect x="4" y="20" width="12" height="8" rx="3"/><circle cx="24" cy="24" r="4"/></svg>`, c)
}

func noCache(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-cache")
		h.ServeHTTP(w, r)
	})
}

func main() {
	port := flag.String("port", envOr("HOMET_PORT", "8787"), "port HTTP")
	host := flag.String("host", envOr("HOMET_HOST", "0.0.0.0"), "adresse d'écoute")
	dataDir := flag.String("data", envOr("HOMET_DATA", "data"), "dossier de données (config + uploads)")
	pluginsDir := flag.String("plugins", envOr("HOMET_PLUGINS", "plugins"), "dossier des plugins JS")
	noUpload := flag.Bool("no-plugin-upload", os.Getenv("HOMET_NO_PLUGIN_UPLOAD") != "", "interdit d'installer des plugins depuis l'interface")
	flag.Parse()

	for _, d := range []string{*dataDir, filepath.Join(*dataDir, "uploads"), *pluginsDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			log.Fatal(err)
		}
	}
	store, err := NewStore(filepath.Join(*dataDir, "config.json"))
	if err != nil {
		log.Fatal(err)
	}
	srv := &Server{store: store, dataDir: *dataDir, pluginsDir: *pluginsDir, noPluginUpload: *noUpload}

	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		log.Fatal(err)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/config", srv.handleConfig)
	mux.HandleFunc("/api/upload", srv.handleUpload)
	mux.HandleFunc("/api/push/", srv.handlePush)
	mux.HandleFunc("GET /api/auth", srv.handleAuth)
	mux.HandleFunc("POST /api/wol", srv.handleWOL)
	mux.HandleFunc("GET /api/ping", srv.handlePing)
	mux.HandleFunc("/api/oidc", srv.handleOIDCConfig)
	mux.HandleFunc("GET /api/oidc/login", srv.handleOIDCLogin)
	mux.HandleFunc("GET /api/oidc/callback", srv.handleOIDCCallback)
	mux.HandleFunc("POST /api/auth/login", srv.handleLogin)
	mux.HandleFunc("POST /api/auth/logout", srv.handleLogout)
	mux.HandleFunc("POST /api/auth/password", srv.handlePassword)
	mux.HandleFunc("GET /api/backups", srv.handleBackups)
	mux.HandleFunc("POST /api/backups", srv.handleBackupNow)
	mux.HandleFunc("POST /api/backups/{name}/restore", srv.handleRestore)
	mux.HandleFunc("/api/plugins", srv.handlePlugins)
	mux.HandleFunc("/api/status", srv.handleStatus)
	mux.HandleFunc("/api/grafana", srv.handleGrafanaConn)
	mux.HandleFunc("GET /api/grafana/datasources", srv.handleGrafanaDatasources)
	mux.HandleFunc("GET /api/grafana/query", srv.handleGrafanaQuery)
	mux.HandleFunc("/favicon.svg", srv.handleFavicon)
	mux.HandleFunc("GET /api/icon/{name}", srv.handleIcon)
	mux.HandleFunc("GET /api/icons", srv.handleIcons)
	mux.Handle("/plugins/", noCache(http.HandlerFunc(srv.handlePluginFile)))
	mux.HandleFunc("GET /api/plugins/installed", srv.handleInstalledList)
	mux.HandleFunc("POST /api/plugins/installed", srv.handlePluginInstall)
	mux.HandleFunc("DELETE /api/plugins/installed/{name}", srv.handlePluginRemove)
	mux.Handle("/uploads/", serveUploads(filepath.Join(*dataDir, "uploads")))
	index, err := fs.ReadFile(sub, "index.html")
	if err != nil {
		log.Fatal(err)
	}
	static := serveAssets(sub)
	serveIndex := srv.handleIndex(index)
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" || r.URL.Path == "/index.html" || r.URL.Path == "/login" {
			serveIndex(w, r)
			return
		}
		static.ServeHTTP(w, r)
	})

	addr := *host + ":" + *port
	log.Printf("Homet écoute sur http://localhost:%s  (données: %s, plugins: %s)", *port, *dataDir, *pluginsDir)
	// Refuse les écritures lancées par un autre site (Sec-Fetch-Site, sinon Origin comparé à Host).
	// Les outils sans navigateur (curl, scripts) n'envoient aucun des deux et passent.
	handler := http.NewCrossOriginProtection().Handler(srv.guard(compress(mux)))
	go func() {
		for {
			srv.cleanUploads()
			time.Sleep(24 * time.Hour)
		}
	}()
	// délais : une connexion laissée ouverte ou volontairement lente finit par être coupée
	server := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout: 2 * time.Minute, WriteTimeout: 5 * time.Minute, IdleTimeout: 2 * time.Minute}
	log.Fatal(server.ListenAndServe())
}

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// authInfo : état du mot de passe d'édition, injecté dans la page.
func (s *Server) authInfo(r *http.Request) string {
	_, on := s.authLoad()
	c, sso := s.oidcLoad()
	sso = sso && sameHost(c.URL, r) // ailleurs, le retour d'Authentik n'aboutirait pas
	b, _ := json.Marshal(map[string]bool{"enabled": on, "authed": s.authed(r), "oidc": sso})
	return string(b)
}
