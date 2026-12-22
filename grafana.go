package main

// Passerelle Grafana : le serveur parle à Grafana, le navigateur ne voit jamais le jeton.
//
//	GET  /api/grafana              -> {url, hasToken}
//	PUT  /api/grafana              -> {url, token}   (token vide = on garde l'ancien)
//	GET  /api/grafana/datasources  -> sources de données (nom, uid, type)
//	GET  /api/grafana/query        -> requête sur une source Prometheus ou InfluxDB (Telegraf) de Grafana
//	      ?query=<PromQL | InfluxQL | Flux>  &ds=<uid, facultatif>  &type=<prometheus|influxdb, facultatif>
//	      &minutes=<n : renvoie une courbe, sinon la valeur actuelle>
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
	cache map[grafanaKey]grafanaCached
	// liste des sources, valable pour la connexion qui l'a donnée
	sources   []grafanaListed
	sourcesOf grafanaConn
	sourcesAt time.Time
}

// grafanaKey ne contient que ce qui change le résultat : un paramètre inventé ne crée pas d'entrée.
type grafanaKey struct {
	query, ds, typ string
	minutes        int
}

type grafanaCached struct {
	at   time.Time
	body []byte
}

type grafanaListed struct {
	UID, Type string
	JSONData  struct{ Version string } `json:"jsonData"`
}

const (
	grafanaFresh   = 5 * time.Second
	grafanaSources = 5 * time.Minute
)

var grafana = &grafanaGate{cache: map[grafanaKey]grafanaCached{}}

// remember garde une réponse et retire celles qui ont expiré.
func (g *grafanaGate) remember(k grafanaKey, body []byte) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for old, c := range g.cache {
		if time.Since(c.at) >= grafanaFresh {
			delete(g.cache, old)
		}
	}
	g.cache[k] = grafanaCached{at: time.Now(), body: body}
}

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
			// sinon n'importe qui pourrait changer l'adresse et recevoir le jeton enregistré
			if old.Token != "" && in.URL != old.URL {
				http.Error(w, "l'adresse change : ressaisis le jeton", 400)
				return
			}
			in.Token = old.Token
		}
		if err := s.grafanaSave(in); err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		grafana.mu.Lock()
		grafana.cache = map[grafanaKey]grafanaCached{}
		grafana.mu.Unlock()
		writeJSON(w, 200, map[string]any{"url": in.URL, "hasToken": in.Token != ""})
	default:
		http.Error(w, "méthode non autorisée", 405)
	}
}

// Un client par réglage TLS, gardé : les connexions à Grafana sont réutilisées. Aucune redirection n'est
// suivie, pour que le jeton ne parte pas ailleurs.
var grafanaClients = map[bool]*http.Client{true: newGrafanaClient(true), false: newGrafanaClient(false)}

func newGrafanaClient(strict bool) *http.Client {
	return &http.Client{
		Timeout:       10 * time.Second,
		Transport:     &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: !strict}, IdleConnTimeout: 90 * time.Second},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func (s *Server) grafanaClient() *http.Client {
	return grafanaClients[s.store.Get().Settings.StrictTLS]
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
	resp, err := s.grafanaClient().Do(req)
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

// grafanaSource décrit la source de données à interroger.
type grafanaSource struct {
	UID  string
	Type string // "prometheus" | "influxdb"
	Flux bool
}

// listSources lit les sources de Grafana et les garde 5 minutes.
func (s *Server) listSources() (list []grafanaListed, cached bool, err error) {
	conn := s.grafanaLoad()
	grafana.mu.Lock()
	if grafana.sourcesOf == conn && time.Since(grafana.sourcesAt) < grafanaSources {
		defer grafana.mu.Unlock()
		return grafana.sources, true, nil
	}
	grafana.mu.Unlock()
	body, err := s.grafanaGET("/api/datasources", nil)
	if err != nil {
		return nil, false, err
	}
	if json.Unmarshal(body, &list) == nil && len(list) > 0 {
		grafana.mu.Lock()
		grafana.sources, grafana.sourcesOf, grafana.sourcesAt = list, conn, time.Now()
		grafana.mu.Unlock()
	}
	return list, false, nil
}

// resolveSource choisit la source : celle demandée (uid), sinon la première Prometheus ou InfluxDB de Grafana.
// `typ` force le type quand le jeton ne peut pas lister les sources.
func (s *Server) resolveSource(uid, typ string) (grafanaSource, error) {
	list, cached, err := s.listSources()
	find := func() (grafanaSource, bool) {
		for _, d := range list {
			if (uid == "" && (d.Type == "prometheus" || d.Type == "influxdb")) || (uid != "" && d.UID == uid) {
				return grafanaSource{d.UID, d.Type, d.JSONData.Version == "Flux"}, true
			}
		}
		return grafanaSource{}, false
	}
	src, ok := find()
	if !ok && cached { // source peut-être ajoutée depuis
		grafana.mu.Lock()
		grafana.sourcesAt = time.Time{}
		grafana.mu.Unlock()
		list, _, err = s.listSources()
		src, ok = find()
	}
	if ok {
		return src, nil
	}
	if uid != "" && (typ == "prometheus" || typ == "influxdb") {
		return grafanaSource{UID: uid, Type: typ}, nil // liste interdite au jeton : on fait confiance à `type`
	}
	if err != nil {
		return grafanaSource{}, errors.New("indique la source avec « ds » (uid) et « type » : " + err.Error())
	}
	return grafanaSource{}, errors.New("aucune source Prometheus ou InfluxDB trouvée dans Grafana")
}

func (s *Server) handleGrafanaQuery(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	expr := strings.TrimSpace(q.Get("query"))
	if expr == "" || len(expr) > 4000 {
		http.Error(w, "requête manquante ou trop longue", 400)
		return
	}
	minutes, _ := strconv.Atoi(q.Get("minutes"))
	if minutes < 0 || minutes > 7*24*60 {
		http.Error(w, "minutes hors limites", 400)
		return
	}
	if !s.authed(r) && !s.knownQuery(expr) {
		http.Error(w, "mot de passe requis pour une requête qui n'appartient à aucun widget", http.StatusUnauthorized)
		return
	}
	key := grafanaKey{expr, q.Get("ds"), q.Get("type"), minutes}
	grafana.mu.Lock()
	if c, ok := grafana.cache[key]; ok && time.Since(c.at) < grafanaFresh {
		grafana.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(c.body)
		return
	}
	grafana.mu.Unlock()

	src, err := s.resolveSource(q.Get("ds"), q.Get("type"))
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	var out []byte
	if src.Type == "influxdb" {
		out, err = s.queryInflux(src, expr, minutes)
	} else {
		out, err = s.queryProm(src, expr, minutes)
	}
	if err != nil {
		http.Error(w, err.Error(), 502)
		return
	}
	grafana.remember(key, out)
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(out)
}

func (s *Server) queryProm(src grafanaSource, expr string, minutes int) ([]byte, error) {
	base := "/api/datasources/proxy/uid/" + url.PathEscape(src.UID) + "/api/v1/"
	var raw []byte
	var err error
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
		return nil, err
	}
	return simplifyProm(raw, minutes > 0)
}

// queryInflux passe par /api/ds/query de Grafana : InfluxQL ($timeFilter, $__interval) ou Flux.
func (s *Server) queryInflux(src grafanaSource, expr string, minutes int) ([]byte, error) {
	window := minutes
	if window == 0 {
		window = 10 // valeur actuelle : dernier point des 10 dernières minutes
	}
	model := map[string]any{
		"refId": "A", "datasource": map[string]string{"uid": src.UID, "type": "influxdb"},
		"query": expr, "rawQuery": true, "resultFormat": "time_series",
		"maxDataPoints": 120, "intervalMs": max(window*60*1000/120, 10000),
	}
	body, _ := json.Marshal(map[string]any{"from": fmt.Sprintf("now-%dm", window), "to": "now", "queries": []any{model}})
	c := s.grafanaLoad()
	if c.URL == "" || c.Token == "" {
		return nil, errors.New("Grafana n'est pas configuré (adresse et jeton)")
	}
	req, err := http.NewRequest(http.MethodPost, c.URL+"/api/ds/query", strings.NewReader(string(body)))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.grafanaClient().Do(req)
	if err != nil {
		return nil, errors.New(errText(err))
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return nil, errors.New("jeton refusé par Grafana (droits insuffisants ?)")
	}
	return simplifyFrames(raw, minutes > 0)
}

// simplifyFrames lit les « data frames » de Grafana : champ 0 = temps (ms), champs suivants = valeurs.
func simplifyFrames(raw []byte, isRange bool) ([]byte, error) {
	var p struct {
		Message string `json:"message"`
		Results map[string]struct {
			Error  string `json:"error"`
			Frames []struct {
				Schema struct {
					Fields []struct {
						Name   string            `json:"name"`
						Type   string            `json:"type"`
						Labels map[string]string `json:"labels"`
					} `json:"fields"`
				} `json:"schema"`
				Data struct {
					Values [][]any `json:"values"`
				} `json:"data"`
			} `json:"frames"`
		} `json:"results"`
	}
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, errors.New("réponse Grafana illisible")
	}
	res, ok := p.Results["A"]
	if !ok {
		return nil, errors.New("requête refusée : " + p.Message)
	}
	if res.Error != "" {
		return nil, errors.New("requête refusée : " + res.Error)
	}
	series := []map[string]any{}
	for _, f := range res.Frames {
		vals := f.Data.Values
		for i := 1; i < len(f.Schema.Fields) && i < len(vals) && len(vals) > 0; i++ {
			fld := f.Schema.Fields[i]
			if fld.Type != "number" {
				continue
			}
			metric := map[string]string{"field": fld.Name}
			for k, v := range fld.Labels {
				metric[k] = v
			}
			pts := [][2]float64{}
			for j := range vals[i] {
				v, ok1 := vals[i][j].(float64)
				t, ok2 := vals[0][j].(float64)
				if ok1 && ok2 {
					pts = append(pts, [2]float64{t / 1000, v})
				}
			}
			item := map[string]any{"metric": metric}
			if isRange {
				item["points"] = pts
			} else if len(pts) > 0 {
				item["value"] = pts[len(pts)-1][1]
			} else {
				continue
			}
			series = append(series, item)
		}
	}
	return json.Marshal(map[string]any{"series": series})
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
