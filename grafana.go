package main

// Passerelle Grafana : le serveur parle à Grafana, le navigateur ne voit jamais le jeton.
//
//	GET  /api/grafana              -> {url, hasToken}
//	PUT  /api/grafana              -> {url, token}   (token vide = on garde l'ancien)
//	GET  /api/grafana/datasources  -> sources de données (nom, uid, type)
//	GET  /api/grafana/query        -> requête PromQL via une source Prometheus de Grafana
//	      ?query=<PromQL>  &ds=<uid, facultatif>  &minutes=<n : renvoie une courbe, sinon la valeur actuelle>
//
// La connexion est stockée dans data/grafana.json (droits 0600).

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

type grafanaConn struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

type grafanaGate struct {
	mu    sync.Mutex
	cache map[string]grafanaCached
}

type grafanaCached struct {
	at   time.Time
	body []byte
}

var grafana = &grafanaGate{cache: map[string]grafanaCached{}}

func (s *Server) grafanaPath() string { return filepath.Join(s.dataDir, "grafana.json") }

func (s *Server) grafanaLoad() grafanaConn {
	var c grafanaConn
	if b, err := os.ReadFile(s.grafanaPath()); err == nil {
		_ = json.Unmarshal(b, &c)
	}
	return c
}

func (s *Server) grafanaSave(c grafanaConn) error {
	b, _ := json.Marshal(c)
	tmp := s.grafanaPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.grafanaPath())
}

// handleGrafanaConn lit ou enregistre l'adresse et le jeton. Le jeton n'est jamais renvoyé.
func (s *Server) handleGrafanaConn(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		c := s.grafanaLoad()
		writeJSON(w, 200, map[string]any{"url": c.URL, "hasToken": c.Token != ""})
	case http.MethodPut:
		var in grafanaConn
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&in); err != nil {
			http.Error(w, "JSON invalide", 400)
			return
		}
		in.URL = strings.TrimRight(strings.TrimSpace(in.URL), "/")
		if u, err := url.Parse(in.URL); in.URL != "" && (err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "") {
			http.Error(w, "adresse invalide (http:// ou https://)", 400)
			return
		}
		old := s.grafanaLoad()
		if strings.TrimSpace(in.Token) == "" {
			in.Token = old.Token
		}
		if err := s.grafanaSave(in); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		grafana.mu.Lock()
		grafana.cache = map[string]grafanaCached{}
		grafana.mu.Unlock()
		writeJSON(w, 200, map[string]any{"url": in.URL, "hasToken": in.Token != ""})
	default:
		http.Error(w, "méthode non autorisée", 405)
	}
}

func (s *Server) grafanaClient() *http.Client {
	strict := s.store.Get().Settings.StrictTLS
	return &http.Client{
		Timeout:   10 * time.Second,
		Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: !strict}},
	}
}

// grafanaGET appelle Grafana avec le jeton, sans jamais suivre de redirection hors de son adresse.
func (s *Server) grafanaGET(path string, q url.Values) ([]byte, error) {
	c := s.grafanaLoad()
	if c.URL == "" || c.Token == "" {
		return nil, errors.New("Grafana n'est pas configuré (adresse et jeton)")
	}
	u := c.URL + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequest(http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Accept", "application/json")
	cl := s.grafanaClient()
	cl.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := cl.Do(req)
	if err != nil {
		return nil, errors.New(errText(err))
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	switch {
	case resp.StatusCode == 401 || resp.StatusCode == 403:
		return nil, errors.New("jeton refusé par Grafana (droits insuffisants ?)")
	case resp.StatusCode >= 300:
		return nil, fmt.Errorf("Grafana répond HTTP %d", resp.StatusCode)
	}
	return body, nil
}

func (s *Server) handleGrafanaDatasources(w http.ResponseWriter, r *http.Request) {
	body, err := s.grafanaGET("/api/datasources", nil)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	var raw []struct{ Name, UID, Type string }
	_ = json.Unmarshal(body, &raw)
	out := []map[string]string{}
	for _, d := range raw {
		out = append(out, map[string]string{"name": d.Name, "uid": d.UID, "type": d.Type})
	}
	writeJSON(w, 200, out)
}

// prometheusUID choisit la source Prometheus à interroger : celle demandée, sinon la première.
func (s *Server) prometheusUID(ds string) (string, error) {
	if ds != "" {
		return ds, nil
	}
	body, err := s.grafanaGET("/api/datasources", nil)
	if err != nil {
		return "", errors.New("indique la source avec « ds » (uid) : " + err.Error())
	}
	var raw []struct{ UID, Type string }
	_ = json.Unmarshal(body, &raw)
	for _, d := range raw {
		if d.Type == "prometheus" {
			return d.UID, nil
		}
	}
	return "", errors.New("aucune source Prometheus trouvée dans Grafana")
}

func (s *Server) handleGrafanaQuery(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	expr := strings.TrimSpace(q.Get("query"))
	if expr == "" || len(expr) > 2000 {
		http.Error(w, "requête PromQL manquante ou trop longue", 400)
		return
	}
	minutes, _ := strconv.Atoi(q.Get("minutes"))
	if minutes < 0 || minutes > 7*24*60 {
		http.Error(w, "minutes hors limites", 400)
		return
	}
	key := q.Encode()
	grafana.mu.Lock()
	if c, ok := grafana.cache[key]; ok && time.Since(c.at) < 5*time.Second {
		grafana.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(c.body)
		return
	}
	grafana.mu.Unlock()

	uid, err := s.prometheusUID(q.Get("ds"))
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	base := "/api/datasources/proxy/uid/" + url.PathEscape(uid) + "/api/v1/"
	var raw []byte
	if minutes > 0 {
		now := time.Now()
		step := minutes * 60 / 120
		if step < 15 {
			step = 15
		}
		raw, err = s.grafanaGET(base+"query_range", url.Values{
			"query": {expr}, "step": {strconv.Itoa(step)},
			"start": {strconv.FormatInt(now.Add(-time.Duration(minutes)*time.Minute).Unix(), 10)},
			"end":   {strconv.FormatInt(now.Unix(), 10)},
		})
	} else {
		raw, err = s.grafanaGET(base+"query", url.Values{"query": {expr}})
	}
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	out, err := simplifyProm(raw, minutes > 0)
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	grafana.mu.Lock()
	grafana.cache[key] = grafanaCached{at: time.Now(), body: out}
	grafana.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(out)
}

// simplifyProm transforme la réponse Prometheus en {series:[{metric, value | points}]}.
func simplifyProm(raw []byte, isRange bool) ([]byte, error) {
	var p struct {
		Status    string `json:"status"`
		Error     string `json:"error"`
		ErrorType string `json:"errorType"`
		Data      struct {
			Result []struct {
				Metric map[string]string `json:"metric"`
				Value  []any             `json:"value"`
				Values [][]any           `json:"values"`
			} `json:"result"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, errors.New("réponse Grafana illisible")
	}
	if p.Status != "success" {
		return nil, errors.New("requête refusée : " + p.Error)
	}
	num := func(v any) (float64, bool) {
		str, _ := v.(string)
		f, err := strconv.ParseFloat(str, 64)
		return f, err == nil
	}
	series := []map[string]any{}
	for _, r := range p.Data.Result {
		item := map[string]any{"metric": r.Metric}
		if isRange {
			pts := [][2]float64{}
			for _, v := range r.Values {
				if len(v) == 2 {
					t, _ := v[0].(float64)
					if f, ok := num(v[1]); ok {
						pts = append(pts, [2]float64{t, f})
					}
				}
			}
			item["points"] = pts
		} else if len(r.Value) == 2 {
			if f, ok := num(r.Value[1]); ok {
				item["value"] = f
			} else {
				continue
			}
		}
		series = append(series, item)
	}
	return json.Marshal(map[string]any{"series": series})
}
