package main

// Limite les essais de mot de passe par adresse : 5 échecs en 15 minutes et l'adresse attend.
//
// Derrière un reverse proxy, le client est la dernière entrée de X-Forwarded-For. Cet en-tête pouvant être
// inventé par qui joint Homet directement, l'adresse de connexion elle-même a aussi un plafond (20).

import (
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

const (
	maxPerClient = 5
	maxPerPeer   = 20
	failWindow   = 15 * time.Minute
)

type attempts struct {
	mu    sync.Mutex
	fails map[string][]time.Time
}

var loginFails = &attempts{fails: map[string][]time.Time{}}

// recent purge les échecs trop anciens et renvoie ceux qui restent. Appelé avec a.mu verrouillé.
func (a *attempts) recent(key string) []time.Time {
	list := a.fails[key]
	for len(list) > 0 && time.Since(list[0]) > failWindow {
		list = list[1:]
	}
	if len(list) == 0 {
		delete(a.fails, key)
	} else {
		a.fails[key] = list
	}
	return list
}

func clientKeys(r *http.Request) (client, peer string) {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	client = host
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		if ip := net.ParseIP(strings.TrimSpace(parts[len(parts)-1])); ip != nil {
			client = ip.String()
		}
	}
	return "client " + client, "peer " + host
}

// blocked : faut-il refuser un nouvel essai ?
func (a *attempts) blocked(r *http.Request) bool {
	client, peer := clientKeys(r)
	a.mu.Lock()
	defer a.mu.Unlock()
	return len(a.recent(client)) >= maxPerClient || len(a.recent(peer)) >= maxPerPeer
}

func (a *attempts) fail(r *http.Request) {
	client, peer := clientKeys(r)
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, k := range []string{client, peer} {
		a.fails[k] = append(a.recent(k), time.Now())
	}
	log.Printf("échec de mot de passe (%s, %s)", client, peer)
}

func (a *attempts) succeed(r *http.Request) {
	client, _ := clientKeys(r)
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.fails, client)
}

const tooMany = "trop d'essais, réessaie dans 15 minutes"
