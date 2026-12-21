#!/usr/bin/env bash
# Prépare un VPS Debian pour Homet. À lancer UNE FOIS, en root :
#   sudo bash setup-vps.sh "ssh-ed25519 AAAA... homet-deploy"
#
# Crée :
#   - l'utilisateur "deploy" (connexion SSH par clé uniquement, pas de mot de passe) ;
#   - l'utilisateur système "homet" qui fait tourner le service (sans shell) ;
#   - /opt/homet (binaire + plugins, écrit par deploy) et /var/lib/homet (config + images, écrit par homet) ;
#   - le service systemd "homet" ;
#   - une règle sudo qui n'autorise à deploy que de redémarrer/lire l'état de ce service.
set -euo pipefail

PUBKEY="${1:-}"
PORT="${HOMET_PORT:-8787}"
HOST="${HOMET_HOST:-127.0.0.1}"

[ "$(id -u)" = 0 ] || { echo "À lancer en root (sudo)." >&2; exit 1; }
case "$PUBKEY" in ssh-ed25519\ *|ssh-rsa\ *|ecdsa-sha2-*) ;; *) echo "Usage : sudo bash $0 \"ssh-ed25519 AAAA... commentaire\"" >&2; exit 1 ;; esac

id deploy >/dev/null 2>&1 || adduser --disabled-password --gecos "" deploy
id homet  >/dev/null 2>&1 || adduser --system --group --no-create-home --home /var/lib/homet homet

# clé SSH de deploy (sans redirection de port, d'agent ni X11)
install -d -m 700 -o deploy -g deploy /home/deploy/.ssh
printf 'no-port-forwarding,no-agent-forwarding,no-X11-forwarding %s\n' "$PUBKEY" > /home/deploy/.ssh/authorized_keys
chown deploy:deploy /home/deploy/.ssh/authorized_keys
chmod 600 /home/deploy/.ssh/authorized_keys

# dossiers
install -d -m 755 -o deploy -g deploy /opt/homet /opt/homet/plugins
install -d -m 750 -o homet  -g homet  /var/lib/homet

# service
cat > /etc/systemd/system/homet.service <<EOF
[Unit]
Description=Homet (tableau de bord homelab)
After=network-online.target
Wants=network-online.target

[Service]
User=homet
Group=homet
ExecStart=/opt/homet/homet -host ${HOST} -port ${PORT} -data /var/lib/homet -plugins /opt/homet/plugins
Restart=on-failure
RestartSec=3
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
ReadWritePaths=/var/lib/homet

[Install]
WantedBy=multi-user.target
EOF

# deploy ne peut faire que ça avec sudo
cat > /etc/sudoers.d/homet-deploy <<'EOF'
deploy ALL=(root) NOPASSWD: /usr/bin/systemctl restart homet, /usr/bin/systemctl is-active homet, /usr/bin/systemctl status homet --no-pager, /usr/bin/journalctl -u homet -n 50 --no-pager
EOF
chmod 440 /etc/sudoers.d/homet-deploy
visudo -cf /etc/sudoers.d/homet-deploy

systemctl daemon-reload
systemctl enable homet   # démarrera au premier déploiement (le binaire n'existe pas encore)

echo
echo "OK. Utilisateur deploy prêt, service homet installé (écoute sur ${HOST}:${PORT})."
echo "Depuis ton PC : .\\deploy\\deploy.ps1 -Server <ip-ou-nom>"
