package main

// Sauvegardes automatiques de la configuration, dans <data>/backups. Avant d'écrire une nouvelle configuration,
// l'ancienne est copiée : toujours si des applis ou des catégories disparaissent, sinon au plus une fois
// toutes les 10 minutes. On garde les N dernières (réglage, de 4 à 12).
//
//	GET  /api/backups                  -> [{name, apps, categories}]
//	POST /api/backups                  -> sauvegarde immédiate
//	POST /api/backups/{name}/restore

import (
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"time"
)

const (
	backupMin   = 4
	backupMax   = 12
	backupEvery = 10 * time.Minute
)

var backupName = regexp.MustCompile(`^config-\d{8}-\d{6}\.\d{3}\.json$`)

func (s *Store) backupDir() string { return filepath.Join(filepath.Dir(s.path), "backups") }

func (s *Store) backupList() []string {
	entries, _ := os.ReadDir(s.backupDir())
	list := []string{}
	for _, e := range entries {
		if backupName.MatchString(e.Name()) {
			list = append(list, e.Name())
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(list))) // la plus récente d'abord
	return list
}

// removes : vrai si la nouvelle configuration perd une appli ou une catégorie.
func removes(old, next Config) bool {
	ids := map[string]bool{}
	for _, a := range next.Apps {
		ids[a.ID] = true
	}
	for _, a := range old.Apps {
		if !ids[a.ID] {
			return true
		}
	}
	for _, c := range old.Categories {
		if !slices.Contains(next.Categories, c) {
			return true
		}
	}
	return false
}

// backup copie la configuration actuelle. Appelé avec s.mu verrouillé.
func (s *Store) backup(next Config, force bool) {
	list := s.backupList()
	if !force && !removes(s.cfg, next) && len(list) > 0 {
		if fi, err := os.Stat(filepath.Join(s.backupDir(), list[0])); err == nil && time.Since(fi.ModTime()) < backupEvery {
			return
		}
	}
	b, err := json.MarshalIndent(s.cfg, "", "  ")
	if err == nil {
		err = os.MkdirAll(s.backupDir(), 0o755)
	}
	if err == nil {
		err = os.WriteFile(filepath.Join(s.backupDir(), "config-"+time.Now().Format("20060102-150405.000")+".json"), b, 0o644)
	}
	if err != nil {
		log.Printf("sauvegarde impossible : %v", err)
		return
	}
	s.prune()
}

// prune supprime les sauvegardes au-delà du maximum choisi. Appelé avec s.mu verrouillé.
func (s *Store) prune() {
	keep := s.cfg.Settings.BackupKeep
	if keep < backupMin {
		keep = backupMax
	}
	for i, name := range s.backupList() {
		if i >= keep {
			_ = os.Remove(filepath.Join(s.backupDir(), name))
		}
	}
}

func (s *Server) handleBackupNow(w http.ResponseWriter, r *http.Request) {
	s.store.mu.Lock()
	before := s.store.backupList()
	s.store.backup(s.store.cfg, true)
	after := s.store.backupList()
	s.store.mu.Unlock()
	if len(after) == 0 || (len(before) > 0 && after[0] == before[0]) {
		http.Error(w, "écriture de la sauvegarde impossible", 500)
		return
	}
	writeJSON(w, 200, map[string]string{"name": after[0]})
}

func (s *Store) readBackup(name string) (Config, error) {
	var c Config
	b, err := os.ReadFile(filepath.Join(s.backupDir(), name))
	if err == nil {
		err = json.Unmarshal(b, &c)
	}
	return c, err
}

func (s *Server) handleBackups(w http.ResponseWriter, r *http.Request) {
	out := []map[string]any{}
	for _, name := range s.store.backupList() {
		if c, err := s.store.readBackup(name); err == nil {
			out = append(out, map[string]any{"name": name, "apps": len(c.Apps), "categories": len(c.Categories)})
		}
	}
	writeJSON(w, 200, out)
}

func (s *Server) handleRestore(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if !backupName.MatchString(name) {
		http.Error(w, "sauvegarde inconnue", 404)
		return
	}
	c, err := s.store.readBackup(name)
	if err != nil {
		http.Error(w, "sauvegarde illisible", 404)
		return
	}
	s.store.mu.Lock()
	s.store.backup(c, true) // l'état actuel reste récupérable
	s.store.mu.Unlock()
	if err := s.store.Set(c); err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	writeJSON(w, 200, map[string]string{"name": name})
}
