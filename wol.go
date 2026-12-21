package main

// Wake-on-LAN : réveille une machine du réseau local. Pas d'interface dans Homet, à appeler depuis un plugin.
//
//	POST /api/wol   {"mac": "aa:bb:cc:dd:ee:ff", "broadcast": "192.168.1.255"}   (broadcast facultatif)
//
// Comme toute écriture, l'appel demande une session quand un mot de passe est défini.

import (
	"errors"
	"net"
	"net/http"
)

const wolPort = 9

// magicPacket : 6 octets FF puis 16 fois l'adresse MAC.
func magicPacket(mac string) ([]byte, error) {
	hw, err := net.ParseMAC(mac)
	if err != nil || len(hw) != 6 {
		return nil, errors.New("adresse MAC invalide")
	}
	p := []byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff}
	for range 16 {
		p = append(p, hw...)
	}
	return p, nil
}

// wolTarget n'accepte que le réseau local, pour ne pas servir à émettre vers Internet.
func wolTarget(broadcast string) (net.IP, error) {
	if broadcast == "" {
		return net.IPv4bcast, nil
	}
	ip := net.ParseIP(broadcast).To4()
	if ip == nil || !(ip.IsPrivate() || ip.Equal(net.IPv4bcast)) {
		return nil, errors.New("adresse de diffusion invalide (réseau local seulement)")
	}
	return ip, nil
}

func (s *Server) handleWOL(w http.ResponseWriter, r *http.Request) {
	var in struct{ MAC, Broadcast string }
	if readJSON(r, &in) != nil {
		http.Error(w, "requête invalide", 400)
		return
	}
	packet, err := magicPacket(in.MAC)
	if err == nil {
		var ip net.IP
		if ip, err = wolTarget(in.Broadcast); err == nil {
			var conn net.Conn
			if conn, err = net.Dial("udp4", (&net.UDPAddr{IP: ip, Port: wolPort}).String()); err == nil {
				defer conn.Close()
				_, err = conn.Write(packet)
			}
			if err != nil {
				http.Error(w, "envoi impossible : "+err.Error(), 500)
				return
			}
			writeJSON(w, 200, map[string]bool{"sent": true})
			return
		}
	}
	http.Error(w, err.Error(), 400)
}
