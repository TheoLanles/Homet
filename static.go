package main

// Service des fichiers : compression gzip à la volée, cache du navigateur et ménage des images inutilisées.

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

var gzPool = sync.Pool{New: func() any { return gzip.NewWriter(nil) }}

// gzWriter compresse la réponse si elle est textuelle ; les images et les réponses sans corps passent telles quelles.
type gzWriter struct {
	http.ResponseWriter
	gz      *gzip.Writer
	started bool
}

func (w *gzWriter) WriteHeader(code int) {
	if w.started {
		return
	}
	w.started = true
	h := w.Header()
	ct := h.Get("Content-Type")
	text := strings.HasPrefix(ct, "text/") || strings.HasPrefix(ct, "application/json") || strings.HasPrefix(ct, "image/svg")
	if text {
		h.Add("Vary", "Accept-Encoding")
	}
	if text && code >= 200 && code != http.StatusNoContent && code != http.StatusNotModified && h.Get("Content-Encoding") == "" {
		h.Del("Content-Length")
		h.Del("Accept-Ranges")
		h.Set("Content-Encoding", "gzip")
		w.gz = gzPool.Get().(*gzip.Writer)
		w.gz.Reset(w.ResponseWriter)
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *gzWriter) Write(b []byte) (int, error) {
	if !w.started {
		if w.Header().Get("Content-Type") == "" {
			w.Header().Set("Content-Type", http.DetectContentType(b))
		}
		w.WriteHeader(http.StatusOK)
	}
	if w.gz != nil {
		return w.gz.Write(b)
	}
	return w.ResponseWriter.Write(b)
}

func compress(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead || r.Header.Get("Range") != "" || !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			next.ServeHTTP(w, r)
			return
		}
		gw := &gzWriter{ResponseWriter: w}
		next.ServeHTTP(gw, r)
		if gw.gz != nil {
			_ = gw.gz.Close()
			gzPool.Put(gw.gz)
		}
	})
}

// assetStamp change à chaque build : il fait partie de l'adresse des fichiers de l'interface.
func assetStamp() string { return strings.TrimSpace(versionFile) + "-" + buildDate }

// serveAssets sert l'interface embarquée. L'adresse portant la version en cours est gardée un an ; toute
// autre (ou un build de développement, sans date) est revalidée grâce à l'ETag.
func serveAssets(files fs.FS) http.Handler {
	type asset struct {
		body []byte
		etag string
	}
	assets := map[string]asset{}
	_ = fs.WalkDir(files, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(files, name)
		sum := sha256.Sum256(b)
		assets["/"+name] = asset{b, `W/"` + hex.EncodeToString(sum[:8]) + `"`}
		return err
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a, ok := assets[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		cache := "no-cache"
		if buildDate != "" && r.URL.Query().Get("v") == assetStamp() {
			cache = "public, max-age=31536000, immutable"
		}
		w.Header().Set("Cache-Control", cache)
		w.Header().Set("ETag", a.etag)
		http.ServeContent(w, r, path.Base(r.URL.Path), time.Time{}, bytes.NewReader(a.body))
	})
}

func versioned(page string) string {
	stamp := url.QueryEscape(assetStamp())
	for _, f := range []string{"style.css", "ui.js", "app.js", "kiosk.js"} {
		page = strings.Replace(page, "\"/"+f+"\"", "\"/"+f+"?v="+stamp+"\"", 1)
	}
	return page
}

// serveUploads : noms uniques (horodatage), donc gardés un an par le navigateur. « sandbox » empêche un SVG
// ouvert directement d'exécuter du script. Le contenu du dossier n'est pas listé.
func serveUploads(dir string) http.Handler {
	files := http.StripPrefix("/uploads/", http.FileServer(http.Dir(dir)))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		w.Header().Set("Content-Security-Policy", "sandbox")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		files.ServeHTTP(w, r)
	})
}

// Seuls les noms créés par handleUpload sont concernés : un fichier déposé par un script (crowdsec.json) reste.
var uploadName = regexp.MustCompile(`^\d{16,20}\.(png|jpg|jpeg|webp|gif|avif|svg)$`)

// cleanUploads supprime les images que ni la configuration ni une sauvegarde ne citent. Celles de moins de
// 24 h restent : elles peuvent appartenir à une fenêtre encore ouverte.
func (s *Server) cleanUploads() {
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	cfg, err := json.Marshal(s.store.cfg)
	if err != nil {
		return
	}
	used := [][]byte{cfg}
	for _, name := range s.store.backupList() {
		b, err := os.ReadFile(filepath.Join(s.store.backupDir(), name))
		if err != nil {
			return // sauvegarde illisible : dans le doute, on ne supprime rien
		}
		used = append(used, b)
	}
	dir := filepath.Join(s.dataDir, "uploads")
	entries, _ := os.ReadDir(dir)
next:
	for _, e := range entries {
		fi, err := e.Info()
		if err != nil || !fi.Mode().IsRegular() || !uploadName.MatchString(e.Name()) || time.Since(fi.ModTime()) < 24*time.Hour {
			continue
		}
		for _, b := range used {
			if bytes.Contains(b, []byte(e.Name())) {
				continue next
			}
		}
		if os.Remove(filepath.Join(dir, e.Name())) == nil {
			log.Printf("image inutilisée supprimée : %s", e.Name())
		}
	}
}
