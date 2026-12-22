package main

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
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

func TestOIDCLogin(t *testing.T) {
	s := newTestServer(t)
	var nonce string
	audience := "homet"
	var idp *httptest.Server
	idp = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "openid-configuration") {
			writeJSON(w, 200, map[string]string{"issuer": idp.URL, "authorization_endpoint": idp.URL + "/auth", "token_endpoint": idp.URL + "/token"})
			return
		}
		claims, _ := json.Marshal(map[string]any{"iss": idp.URL, "aud": audience, "exp": time.Now().Add(time.Minute).Unix(), "nonce": nonce, "preferred_username": "theo", "groups": []string{"Homet Admins"}})
		writeJSON(w, 200, map[string]string{"id_token": "x." + base64.RawURLEncoding.EncodeToString(claims) + ".y"})
	}))
	defer idp.Close()

	put := `{"url":"http://homet.lan","issuer":"` + idp.URL + `","clientId":"homet","clientSecret":"s","auto":true}`
	if code := do(s, s.handleOIDCConfig, "PUT", "/api/oidc", put).Code; code != 400 {
		t.Fatalf("OpenID accepté sans mot de passe de secours : %d", code)
	}
	set := do(s, s.handlePassword, "POST", "/api/auth/password", `{"password":"motdepasse"}`)
	admin := set.Result().Cookies()[0]
	if code := do(s, s.handleOIDCConfig, "PUT", "/api/oidc", put).Code; code != 401 {
		t.Fatalf("réglage OpenID sans session : %d", code)
	}
	if res := do(s, s.handleOIDCConfig, "PUT", "/api/oidc", put, admin); res.Code != 200 {
		t.Fatalf("réglage OpenID : %d %s", res.Code, res.Body)
	}
	if !s.autoLogin(httptest.NewRequest("GET", "http://homet.lan/", nil)) {
		t.Error("connexion automatique attendue sur l'adresse enregistrée")
	}
	if s.autoLogin(httptest.NewRequest("GET", "http://10.0.0.1/", nil)) {
		t.Error("pas de connexion automatique depuis une autre adresse")
	}

	if s.autoLogin(httptest.NewRequest("GET", "http://homet.lan/login", nil)) {
		t.Error("/login doit rester la page du mot de passe de secours")
	}
	// login renvoie vers le fournisseur ; callback ouvre la session
	flow := func(groups string, tamper bool) bool {
		c, _ := s.oidcLoad()
		c.Groups = groups
		b, _ := json.Marshal(c)
		if err := os.WriteFile(s.oidcPath(), b, 0o600); err != nil {
			t.Fatal(err)
		}
		login := do(s, s.handleOIDCLogin, "GET", "/api/oidc/login", "")
		to, err := url.Parse(login.Header().Get("Location"))
		if err != nil || to.Query().Get("code_challenge") == "" {
			t.Fatalf("redirection : %v %s", err, login.Header().Get("Location"))
		}
		nonce = to.Query().Get("nonce")
		state := to.Query().Get("state")
		if tamper {
			state = "autre"
		}
		back := do(s, s.handleOIDCCallback, "GET", "/api/oidc/callback?code=c&state="+state, "", login.Result().Cookies()...)
		for _, ck := range back.Result().Cookies() {
			if ck.Name == "homet_welcome" && ck.Value != "theo" {
				t.Errorf("nom de bienvenue : %q", ck.Value)
			}
			if ck.Name == sessionCookie && ck.Value != "" {
				return true
			}
		}
		return false
	}
	if !flow("", false) || !flow("autres, homet admins", false) {
		t.Error("connexion refusée à tort")
	}
	if flow("quelquun", false) {
		t.Error("compte hors des groupes connecté")
	}
	if flow("", true) {
		t.Error("état falsifié accepté")
	}
	audience = "autre-appli"
	if flow("", false) {
		t.Error("jeton destiné à une autre application accepté")
	}
}

func TestPrivateAppsHiddenWithoutSession(t *testing.T) {
	s := newTestServer(t)
	c := s.store.Get()
	c.Categories = []string{"Maison", "Secret", "Vide"}
	c.Apps = []App{{ID: "1", Name: "Ouverte", Category: "Maison"}, {ID: "2", Name: "Cachee", Category: "Secret", Private: true}}
	if err := s.store.Set(c); err != nil {
		t.Fatal(err)
	}
	if got := do(s, s.handleConfig, "GET", "/api/config", "").Body.String(); !strings.Contains(got, "Cachee") {
		t.Error("sans mot de passe tout doit rester visible")
	}
	set := do(s, s.handlePassword, "POST", "/api/auth/password", `{"password":"motdepasse"}`)
	for _, h := range []http.HandlerFunc{s.handleConfig, s.handleStatus} {
		got := do(s, h, "GET", "/api/config", "").Body.String()
		for _, secret := range []string{"Cachee", "Secret", `"2"`} {
			if strings.Contains(got, secret) {
				t.Errorf("%s visible sans session : %s", secret, got)
			}
		}
	}
	page := do(s, s.handleIndex([]byte("<!--HOMET_CONFIG-->")), "GET", "/", "").Body.String()
	if strings.Contains(page, "Cachee") || !strings.Contains(page, "Vide") {
		t.Errorf("page sans session : %s", page)
	}
	if got := do(s, s.handleConfig, "GET", "/api/config", "", set.Result().Cookies()[0]).Body.String(); !strings.Contains(got, "Cachee") {
		t.Error("appli privée absente une fois connecté")
	}
	if len(s.store.Get().Apps) != 2 {
		t.Error("la configuration enregistrée a été modifiée")
	}
}

func TestLoginRateLimit(t *testing.T) {
	loginFails = &attempts{fails: map[string][]time.Time{}}
	s := newTestServer(t)
	do(s, s.handlePassword, "POST", "/api/auth/password", `{"password":"motdepasse"}`)
	try := func(peer, xff, password string) int {
		r := httptest.NewRequest("POST", "/api/auth/login", strings.NewReader(`{"password":"`+password+`"}`))
		r.RemoteAddr = peer
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		w := httptest.NewRecorder()
		s.handleLogin(w, r)
		return w.Code
	}
	for range maxPerClient {
		if code := try("10.0.0.1:5000", "203.0.113.7", "faux-faux"); code != 401 {
			t.Fatalf("essai : %d", code)
		}
	}
	if code := try("10.0.0.1:5000", "203.0.113.7", "motdepasse"); code != 429 {
		t.Errorf("adresse bloquée attendue, obtenu %d", code)
	}
	if code := try("10.0.0.1:5000", "203.0.113.8", "motdepasse"); code != 200 {
		t.Errorf("un autre client derrière le même proxy doit passer : %d", code)
	}
	// en-tête inventé à chaque essai : le plafond de l'adresse de connexion finit par bloquer
	last := 0
	for i := range maxPerPeer + 1 {
		last = try("10.0.0.2:5000", "198.51.100."+strconv.Itoa(i), "faux-faux")
		if last == 429 {
			break
		}
	}
	if last != 429 {
		t.Errorf("contournement par X-Forwarded-For : %d", last)
	}
}

func TestMagicPacket(t *testing.T) {
	p, err := magicPacket("aa:bb:cc:dd:ee:ff")
	if err != nil || len(p) != 102 || p[0] != 0xff || p[6] != 0xaa || p[101] != 0xff {
		t.Fatalf("paquet : %v %d", err, len(p))
	}
	if _, err := magicPacket("pas-une-mac"); err == nil {
		t.Error("MAC invalide acceptée")
	}
	if _, err := wolTarget("8.8.8.8"); err == nil {
		t.Error("envoi vers Internet accepté")
	}
	if ip, err := wolTarget("192.168.1.255"); err != nil || ip.String() != "192.168.1.255" {
		t.Errorf("diffusion locale refusée : %v", err)
	}
}

func TestPing(t *testing.T) {
	if up, ms := parsePing("64 bytes from 192.168.1.20: icmp_seq=1 ttl=64 time=0.431 ms", false); !up || ms != 0 {
		t.Errorf("linux : %v %d", up, ms)
	}
	if up, ms := parsePing("Réponse de 192.168.1.20 : octets=32 temps=3 ms TTL=64", true); !up || ms != 3 {
		t.Errorf("windows : %v %d", up, ms)
	}
	if up, _ := parsePing("Réponse de 192.168.1.1 : Impossible de joindre l'hôte de destination.", true); up {
		t.Error("hôte inaccessible vu comme en ligne")
	}
	s := newTestServer(t)
	do(s, s.handlePassword, "POST", "/api/auth/password", `{"password":"motdepasse"}`)
	if code := do(s, s.handlePing, "GET", "/api/ping?ip=8.8.8.8", "").Code; code != 400 {
		t.Errorf("adresse publique : %d", code)
	}
	if code := do(s, s.handlePing, "GET", "/api/ping?ip=192.168.1.20", "").Code; code != 401 {
		t.Errorf("adresse inconnue sans session : %d", code)
	}
}

func TestTCPAlive(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(l.Addr().String())
	if up, _ := tcpAlive(context.Background(), "127.0.0.1", []string{port}); !up {
		t.Error("port ouvert non détecté")
	}
	l.Close() // port fermé : le refus prouve quand même que la machine répond
	if up, _ := tcpAlive(context.Background(), "127.0.0.1", []string{port}); !up && runtime.GOOS == "linux" {
		t.Error("refus de connexion non compté comme réponse")
	}
}

func TestStaleConfigRefused(t *testing.T) {
	s := newTestServer(t)
	put := func(rev int64, name string) int {
		c := s.store.Get()
		c.Rev, c.Settings.Name = rev, name
		b, _ := json.Marshal(c)
		return do(s, s.handleConfig, "PUT", "/api/config", string(b)).Code
	}
	rev := s.store.Get().Rev
	if code := put(rev, "Un"); code != 200 {
		t.Fatalf("première écriture : %d", code)
	}
	if code := put(rev, "Deux"); code != 409 || s.store.Get().Settings.Name != "Un" {
		t.Errorf("page périmée : %d, nom %q", code, s.store.Get().Settings.Name)
	}
	if code := put(rev+1, "Trois"); code != 200 {
		t.Errorf("écriture à jour refusée : %d", code)
	}
}

func TestAssetsCompressedAndCached(t *testing.T) {
	old := buildDate
	buildDate = "2026-01-01T00:00"
	defer func() { buildDate = old }()
	body := strings.Repeat("const a = 1;\n", 200)
	h := compress(serveAssets(fstest.MapFS{"app.js": {Data: []byte(body)}}))
	get := func(path string, head map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		for k, v := range head {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	z := get("/app.js?v="+url.QueryEscape(assetStamp()), map[string]string{"Accept-Encoding": "gzip"})
	if z.Header().Get("Content-Encoding") != "gzip" || z.Header().Get("Content-Length") != "" || !strings.Contains(z.Header().Get("Cache-Control"), "immutable") {
		t.Errorf("en-têtes : %v", z.Header())
	}
	zr, err := gzip.NewReader(z.Body)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := io.ReadAll(zr); string(b) != body {
		t.Error("contenu altéré par la compression")
	}
	plain := get("/app.js?v=ancienne", nil)
	if plain.Body.String() != body || plain.Header().Get("Cache-Control") != "no-cache" {
		t.Errorf("sans gzip : %v", plain.Header())
	}
	again := get("/app.js", map[string]string{"Accept-Encoding": "gzip", "If-None-Match": plain.Header().Get("ETag")})
	if again.Code != 304 || again.Body.Len() != 0 {
		t.Errorf("revalidation : %d, %d octets", again.Code, again.Body.Len())
	}
	if get("/absent.js", nil).Code != 404 {
		t.Error("fichier absent servi")
	}
}

func TestStatusShared(t *testing.T) {
	s := newTestServer(t)
	var hits atomic.Int32
	app := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1) }))
	defer app.Close()
	set := func(name string) {
		c := s.store.Get()
		c.Apps = []App{{ID: "1", Name: name, URL: app.URL}}
		if err := s.store.Set(c); err != nil {
			t.Fatal(err)
		}
	}
	set("A")
	var wg sync.WaitGroup
	for range 5 {
		wg.Go(func() {
			if got := do(s, s.handleStatus, "GET", "/api/status", "").Body.String(); !strings.Contains(got, `"up":true`) {
				t.Errorf("état : %s", got)
			}
		})
	}
	wg.Wait()
	if n := hits.Load(); n != 1 {
		t.Errorf("%d tests pour 5 demandes simultanées", n)
	}
	set("B")
	do(s, s.handleStatus, "GET", "/api/status", "")
	if n := hits.Load(); n != 2 {
		t.Errorf("configuration changée : %d tests, attendu 2", n)
	}
}

func TestGrafanaCache(t *testing.T) {
	s := newTestServer(t)
	var lists, queries atomic.Int32
	g := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/datasources" {
			lists.Add(1)
			writeJSON(w, 200, []map[string]string{{"uid": "p", "type": "prometheus"}})
			return
		}
		queries.Add(1)
		_, _ = w.Write([]byte(`{"status":"success","data":{"result":[]}}`))
	}))
	defer g.Close()
	do(s, s.handleGrafanaConn, "PUT", "/api/grafana", `{"url":"`+g.URL+`","token":"t"}`)
	for _, q := range []string{"query=up", "query=up&x=1", "query=up&x=2", "query=down"} {
		if res := do(s, s.handleGrafanaQuery, "GET", "/api/grafana/query?"+q, ""); res.Code != 200 {
			t.Fatalf("%s : %d %s", q, res.Code, res.Body)
		}
	}
	if lists.Load() != 1 || queries.Load() != 2 {
		t.Errorf("%d listes et %d requêtes, attendu 1 et 2", lists.Load(), queries.Load())
	}
	for k, c := range grafana.cache {
		c.at = c.at.Add(-time.Minute)
		grafana.cache[k] = c
	}
	grafana.remember(grafanaKey{query: "neuf"}, nil)
	if n := len(grafana.cache); n != 1 {
		t.Errorf("%d entrées après la purge", n)
	}
}

func TestUploadsCleanedAndSandboxed(t *testing.T) {
	s := newTestServer(t)
	dir := filepath.Join(s.dataDir, "uploads")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	const used, saved, orphan, fresh, script = "1797874092486815601.png", "1797874092486815602.png", "1797874092486815603.svg", "1797874092486815604.png", "crowdsec.json"
	for _, n := range []string{used, saved, orphan, fresh, script} {
		p := filepath.Join(dir, n)
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if n != fresh {
			old := time.Now().Add(-48 * time.Hour)
			_ = os.Chtimes(p, old, old)
		}
	}
	c := s.store.Get()
	c.Settings.Background.Image = "/uploads/" + saved
	_ = s.store.Set(c)
	do(s, s.handleBackupNow, "POST", "/api/backups", "") // seule la sauvegarde cite encore « saved »
	c.Settings.Background.Image = "/uploads/" + used
	_ = s.store.Set(c)

	h := serveUploads(dir)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/uploads/"+orphan, nil))
	if w.Code != 200 || w.Header().Get("Content-Security-Policy") != "sandbox" {
		t.Errorf("svg : %d %v", w.Code, w.Header())
	}
	w = httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/uploads/", nil))
	if w.Code != 404 {
		t.Errorf("dossier listé : %d", w.Code)
	}

	s.cleanUploads()
	for n, want := range map[string]bool{used: true, saved: true, orphan: false, fresh: true, script: true} {
		if _, err := os.Stat(filepath.Join(dir, n)); (err == nil) != want {
			t.Errorf("%s présent=%v, attendu %v", n, err == nil, want)
		}
	}
}
