package main

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	dir := t.TempDir()
	store, err := NewStore(filepath.Join(dir, "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	plugins := filepath.Join(dir, "bundled")
	if err := os.MkdirAll(plugins, 0o755); err != nil {
		t.Fatal(err)
	}
	return &Server{store: store, dataDir: dir, pluginsDir: plugins}
}

// do appelle un gestionnaire derrière la garde du mot de passe.
func do(s *Server, h http.HandlerFunc, method, path, body string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	for _, c := range cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	s.guard(h).ServeHTTP(w, r)
	return w
}

func TestPasswordProtectsWrites(t *testing.T) {
	s := newTestServer(t)
	ok := func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) }

	if code := do(s, ok, "PUT", "/api/config", "").Code; code != 200 {
		t.Fatalf("sans mot de passe l'écriture doit passer, obtenu %d", code)
	}
	if code := do(s, s.handlePassword, "POST", "/api/auth/password", `{"password":"court"}`).Code; code != 400 {
		t.Fatalf("mot de passe trop court accepté (%d)", code)
	}
	set := do(s, s.handlePassword, "POST", "/api/auth/password", `{"password":"motdepasse"}`)
	if set.Code != 200 {
		t.Fatalf("définition refusée : %d %s", set.Code, set.Body)
	}
	session := set.Result().Cookies()[0]

	for _, c := range []struct {
		method, path string
		want         int
	}{
		{"PUT", "/api/config", 401},
		{"POST", "/api/upload", 401},
		{"DELETE", "/api/plugins/installed/x.js", 401},
		{"POST", "/api/auth/password", 401},
		{"GET", "/api/backups", 401},
		{"GET", "/api/grafana/datasources", 401},
		{"GET", "/api/config", 200},
		{"GET", "/", 200},
		{"POST", "/api/auth/login", 200},
	} {
		if got := do(s, ok, c.method, c.path, "").Code; got != c.want {
			t.Errorf("sans session %s %s : %d, attendu %d", c.method, c.path, got, c.want)
		}
	}
	if code := do(s, ok, "PUT", "/api/config", "", session).Code; code != 200 {
		t.Errorf("avec session : %d", code)
	}
	forged := &http.Cookie{Name: sessionCookie, Value: "9999999999.abc"}
	if code := do(s, ok, "PUT", "/api/config", "", forged).Code; code != 401 {
		t.Errorf("cookie forgé accepté : %d", code)
	}
	if code := do(s, s.handleLogin, "POST", "/api/auth/login", `{"password":"faux-faux"}`).Code; code != 401 {
		t.Errorf("mauvais mot de passe accepté : %d", code)
	}
	b, _ := os.ReadFile(s.authPath())
	if bytes.Contains(b, []byte("motdepasse")) {
		t.Error("le mot de passe est enregistré en clair")
	}
}

func TestKnownQuery(t *testing.T) {
	s := newTestServer(t)
	code := "const Q = `from(bucket: \"a\")\r\n  |> range(start: -1h)`;"
	if err := os.WriteFile(filepath.Join(s.pluginsDir, "p.js"), []byte(code), 0o644); err != nil {
		t.Fatal(err)
	}
	if !s.knownQuery("from(bucket: \"a\")\n  |> range(start: -1h)") {
		t.Error("requête d'un plugin refusée")
	}
	if s.knownQuery(`from(bucket: "a")`) {
		t.Error("un morceau de requête ne doit pas passer")
	}
	cfg := s.store.Get()
	cfg.Settings.PluginData = map[string]json.RawMessage{"grafana": json.RawMessage(`{"widgets":[{"query":"up"}]}`)}
	if err := s.store.Set(cfg); err != nil {
		t.Fatal(err)
	}
	if !s.knownQuery("up") {
		t.Error("requête d'un widget enregistré refusée")
	}
}

func TestBackupOnDeletionAndRestore(t *testing.T) {
	s := newTestServer(t)
	two := s.store.Get()
	two.Apps = []App{{ID: "1", Name: "A"}, {ID: "2", Name: "B"}}
	if err := s.store.Set(two); err != nil {
		t.Fatal(err)
	}
	one := s.store.Get()
	one.Apps = []App{{ID: "1", Name: "A"}}
	if err := s.store.Set(one); err != nil {
		t.Fatal(err)
	}
	var name string
	for _, n := range s.store.backupList() {
		if c, err := s.store.readBackup(n); err == nil && len(c.Apps) == 2 {
			name = n
		}
	}
	if name == "" {
		t.Fatal("la suppression d'une appli n'a pas été sauvegardée")
	}
	r := httptest.NewRequest("POST", "/api/backups/"+name+"/restore", nil)
	r.SetPathValue("name", name)
	w := httptest.NewRecorder()
	s.handleRestore(w, r)
	if w.Code != 200 || len(s.store.Get().Apps) != 2 {
		t.Fatalf("restauration : %d, %d applis", w.Code, len(s.store.Get().Apps))
	}
}

func TestPluginInstall(t *testing.T) {
	s := newTestServer(t)
	if err := os.WriteFile(filepath.Join(s.pluginsDir, "clock.js"), []byte("Homet.plugin({})"), 0o644); err != nil {
		t.Fatal(err)
	}
	send := func(name, code string) int {
		var body bytes.Buffer
		mw := multipart.NewWriter(&body)
		part, _ := mw.CreateFormFile("file", name)
		_, _ = part.Write([]byte(code))
		_ = mw.Close()
		r := httptest.NewRequest("POST", "/api/plugins/installed", &body)
		r.Header.Set("Content-Type", mw.FormDataContentType())
		w := httptest.NewRecorder()
		s.handlePluginInstall(w, r)
		return w.Code
	}
	for _, c := range []struct {
		name, code string
		want       int
	}{
		{"ok.js", "Homet.plugin({})", 200},
		{"clock.js", "Homet.plugin({})", 409},
		{"autre.js", "alert(1)", 400},
		{"page.html", "Homet.plugin({})", 400},
	} {
		if got := send(c.name, c.code); got != c.want {
			t.Errorf("%s : %d, attendu %d", c.name, got, c.want)
		}
	}
	if _, ok := s.pluginPath("../config.json"); ok {
		t.Error("traversée de dossier possible")
	}
	cfg := s.store.Get()
	cfg.Settings.RemovedPlugins = []string{"clock.js"}
	if err := s.store.Set(cfg); err != nil {
		t.Fatal(err)
	}
	if got := s.listPlugins(); len(got) != 1 || got[0] != "ok.js" {
		t.Errorf("plugin retiré toujours listé : %v", got)
	}
}

func TestGrafanaTokenNotSentToNewAddress(t *testing.T) {
	s := newTestServer(t)
	if code := do(s, s.handleGrafanaConn, "PUT", "/api/grafana", `{"url":"http://a.lan","token":"secret"}`).Code; code != 200 {
		t.Fatalf("enregistrement : %d", code)
	}
	if code := do(s, s.handleGrafanaConn, "PUT", "/api/grafana", `{"url":"http://evil.lan","token":""}`).Code; code != 400 {
		t.Fatalf("changement d'adresse sans jeton accepté : %d", code)
	}
	if got := do(s, s.handleGrafanaConn, "GET", "/api/grafana", "").Body.String(); strings.Contains(got, "secret") {
		t.Error("le jeton est renvoyé au navigateur")
	}
}

func TestSimplifyFrames(t *testing.T) {
	raw := `{"results":{"A":{"frames":[{"schema":{"fields":[{"name":"Time","type":"time"},{"name":"Download","type":"number"}]},"data":{"values":[[1000,2000],[5,null]]}}]}}}`
	out, err := simplifyFrames([]byte(raw), true)
	if err != nil || !strings.Contains(string(out), `"points":[[1,5]]`) {
		t.Fatalf("%s %v", out, err)
	}
	if _, err := simplifyFrames([]byte(`{"results":{"A":{"error":"boom"}}}`), false); err == nil {
		t.Error("erreur Grafana ignorée")
	}
}

func TestNormalizeCategories(t *testing.T) {
	s := newTestServer(t)
	c := s.store.Get()
	c.Categories = []string{"Maison", "maison", " "}
	c.Apps = []App{{ID: "1", Category: "Vps"}}
	s.store.normalize(&c)
	if strings.Join(c.Categories, ",") != "Maison,Vps" {
		t.Errorf("catégories : %v", c.Categories)
	}
}

func TestBackupNowKeepsMaximum(t *testing.T) {
	s := newTestServer(t)
	cfg := s.store.Get()
	cfg.Settings.BackupKeep = 1 // sous le minimum : ramené à 4
	if err := s.store.Set(cfg); err != nil {
		t.Fatal(err)
	}
	for range 7 {
		time.Sleep(2 * time.Millisecond) // noms à la milliseconde
		if code := do(s, s.handleBackupNow, "POST", "/api/backups", "").Code; code != 200 {
			t.Fatalf("sauvegarde : %d", code)
		}
	}
	if n := len(s.store.backupList()); n != backupMin {
		t.Fatalf("%d sauvegardes gardées, attendu %d", n, backupMin)
	}
}

func TestPushNeedsToken(t *testing.T) {
	s := newTestServer(t)
	send := func(auth string) int {
		r := httptest.NewRequest("POST", "/api/push/vps1", strings.NewReader(`{"days":{}}`))
		r.Header.Set("Authorization", auth)
		w := httptest.NewRecorder()
		s.guard(http.HandlerFunc(s.handlePush)).ServeHTTP(w, r)
		return w.Code
	}
	if code := send("Bearer "); code != 401 {
		t.Fatalf("sans fichier jeton : %d", code)
	}
	token := strings.Repeat("a", 40)
	if err := os.WriteFile(filepath.Join(s.dataDir, "push.token"), []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := send("Bearer faux"); code != 401 {
		t.Fatalf("mauvais jeton : %d", code)
	}
	if code := send("Bearer " + token); code != 200 {
		t.Fatalf("bon jeton : %d", code)
	}
	if code := do(s, s.handlePush, "GET", "/api/push/vps1", "").Code; code != 200 {
		t.Fatalf("lecture : %d", code)
	}
}
