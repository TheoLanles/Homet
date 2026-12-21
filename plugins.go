package main

// Plugins JS. Deux dossiers :
//   - celui de Homet (-plugins), livré avec le déploiement, en lecture seule pour le service ;
//   - <data>/plugins, pour ceux installés depuis l'interface (conservés lors des déploiements).
//
//	GET    /api/plugins                    -> noms de tous les plugins chargés
//	GET    /api/plugins/installed          -> {enabled, files} : ceux installés depuis l'interface
//	POST   /api/plugins/installed          -> envoie un .js (champ « file »)
//	DELETE /api/plugins/installed/{name}   -> supprime un plugin installé
//
// Un plugin s'exécute dans le navigateur de tous les visiteurs : sans authentification, toute personne
// qui atteint Homet peut en installer. L'option -no-plugin-upload désactive l'envoi.

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

const maxPluginSize = 512 << 10

var pluginName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,60}\.js$`)

func (s *Server) installedDir() string { return filepath.Join(s.dataDir, "plugins") }

func jsFiles(dir string) []string {
	list := []string{}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(strings.ToLower(e.Name()), ".js") && !strings.HasPrefix(e.Name(), "_") {
			list = append(list, e.Name())
		}
	}
	sort.Strings(list)
	return list
}

// pluginPath renvoie le fichier à servir ; à nom égal, le plugin livré avec Homet l'emporte.
func (s *Server) pluginPath(name string) (string, bool) {
	if name != filepath.Base(name) || !strings.HasSuffix(strings.ToLower(name), ".js") {
		return "", false
	}
	for _, dir := range []string{s.pluginsDir, s.installedDir()} {
		p := filepath.Join(dir, name)
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p, true
		}
	}
	return "", false
}

func (s *Server) listPlugins() []string {
	seen := map[string]bool{}
	for _, name := range s.store.Get().Settings.RemovedPlugins {
		seen[name] = true // retiré depuis les réglages : ni listé ni chargé
	}
	list := []string{}
	for _, name := range append(jsFiles(s.pluginsDir), jsFiles(s.installedDir())...) {
		if !seen[name] {
			seen[name] = true
			list = append(list, name)
		}
	}
	sort.Strings(list)
	return list
}

func (s *Server) handlePlugins(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.listPlugins())
}

func (s *Server) handlePluginFile(w http.ResponseWriter, r *http.Request) {
	p, ok := s.pluginPath(strings.TrimPrefix(r.URL.Path, "/plugins/"))
	if !ok {
		http.NotFound(w, r)
		return
	}
	http.ServeFile(w, r, p)
}

func (s *Server) handleInstalledList(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"enabled": !s.noPluginUpload, "files": jsFiles(s.installedDir())})
}

func (s *Server) handlePluginInstall(w http.ResponseWriter, r *http.Request) {
	if s.noPluginUpload {
		http.Error(w, "l'installation de plugins est désactivée sur ce serveur", 403)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxPluginSize+4096)
	f, head, err := r.FormFile("file")
	if err != nil {
		http.Error(w, "fichier manquant ou trop gros (512 Ko au plus)", 400)
		return
	}
	defer f.Close()
	name := strings.ToLower(filepath.Base(head.Filename))
	if !pluginName.MatchString(name) {
		http.Error(w, "nom invalide : lettres, chiffres, - et _, terminé par .js", 400)
		return
	}
	if _, err := os.Stat(filepath.Join(s.pluginsDir, name)); err == nil {
		http.Error(w, "« "+name+" » est un plugin livré avec Homet : renomme le fichier", 409)
		return
	}
	code, err := io.ReadAll(io.LimitReader(f, maxPluginSize+1))
	if err != nil || len(code) > maxPluginSize {
		http.Error(w, "fichier illisible ou trop gros (512 Ko au plus)", 400)
		return
	}
	if !bytes.Contains(code, []byte("Homet.plugin(")) {
		http.Error(w, "ce fichier n'est pas un plugin Homet (pas d'appel à Homet.plugin)", 400)
		return
	}
	if err := os.MkdirAll(s.installedDir(), 0o755); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	if err := os.WriteFile(filepath.Join(s.installedDir(), name), code, 0o644); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	writeJSON(w, 200, map[string]string{"name": name})
}

func (s *Server) handlePluginRemove(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if s.noPluginUpload || !pluginName.MatchString(name) {
		http.Error(w, "suppression refusée", 403)
		return
	}
	if err := os.Remove(filepath.Join(s.installedDir(), name)); err != nil {
		http.Error(w, "plugin introuvable", 404)
		return
	}
	writeJSON(w, 200, map[string]string{"name": name})
}
