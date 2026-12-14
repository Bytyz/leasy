#!/usr/bin/env bash
# One-time provisioning for a fresh Ubuntu 24.04/26.04 server.
# Usage: DEPLOY_PUBKEY="ssh-ed25519 AAAA..." bash deploy/vps/setup.sh
# Run from the repository root (needs deploy/vps/{Caddyfile,leasy-game.service}).
set -euo pipefail

if [ "$(id -u)" -ne 0 ]; then
	echo "run as root" >&2
	exit 1
fi

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DEPLOY_PUBKEY="${DEPLOY_PUBKEY:-}"
if [ -z "$DEPLOY_PUBKEY" ]; then
	echo "DEPLOY_PUBKEY is required" >&2
	exit 1
fi

export DEBIAN_FRONTEND=noninteractive

# Packages + Caddy from the official repository.
apt-get update
apt-get install -y ca-certificates curl gnupg debian-keyring debian-archive-keyring apt-transport-https rsync ufw

if ! command -v caddy >/dev/null 2>&1; then
	curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/gpg.key' |
		gpg --dearmor --yes -o /usr/share/keyrings/caddy-stable-archive-keyring.gpg
	curl -1sLf 'https://dl.cloudsmith.io/public/caddy/stable/debian.deb.txt' >/etc/apt/sources.list.d/caddy-stable.list
	chmod o+r /usr/share/keyrings/caddy-stable-archive-keyring.gpg /etc/apt/sources.list.d/caddy-stable.list
	apt-get update
	apt-get install -y caddy
fi

# Service account for the game server.
id -u leasy >/dev/null 2>&1 || useradd --system --home-dir /var/lib/leasy --shell /usr/sbin/nologin leasy
install -d -o leasy -g leasy -m 0750 /var/lib/leasy

# Unprivileged deploy account (SSH key only; sudo is limited to restarting the game).
if ! id -u deploy >/dev/null 2>&1; then
	useradd --create-home --shell /bin/bash deploy
fi
install -d -o deploy -g deploy -m 0700 /home/deploy/.ssh
printf 'restrict %s\n' "$DEPLOY_PUBKEY" >/home/deploy/.ssh/authorized_keys
chown deploy:deploy /home/deploy/.ssh/authorized_keys
chmod 0600 /home/deploy/.ssh/authorized_keys

cat >/etc/sudoers.d/leasy-deploy <<'EOF'
deploy ALL=(root) NOPASSWD: /usr/bin/systemctl restart leasy-game
EOF
chmod 0440 /etc/sudoers.d/leasy-deploy
visudo -cf /etc/sudoers.d/leasy-deploy >/dev/null

# Release layout owned by deploy: /opt/leasy/releases/<sha> + current symlink.
install -d -o deploy -g deploy -m 0755 /opt/leasy /opt/leasy/releases

# Secrets.
install -d -o root -g root -m 0755 /etc/leasy
if [ ! -f /etc/leasy/game.env ]; then
	umask 077
	printf 'JOIN_SECRET=%s\n' "$(openssl rand -hex 32)" >/etc/leasy/game.env
fi
chown root:root /etc/leasy/game.env
chmod 0600 /etc/leasy/game.env
umask 022

# systemd unit + Caddyfile.
install -o root -g root -m 0644 "$SCRIPT_DIR/leasy-game.service" /etc/systemd/system/leasy-game.service
systemctl daemon-reload
systemctl enable leasy-game

install -o root -g root -m 0644 "$SCRIPT_DIR/Caddyfile" /etc/caddy/Caddyfile
caddy validate --config /etc/caddy/Caddyfile
systemctl enable caddy
systemctl reload caddy 2>/dev/null || systemctl restart caddy

# Host firewall: SSH + HTTP/HTTPS only.
ufw allow OpenSSH
ufw allow 80/tcp
ufw allow 443/tcp
ufw --force enable

echo "provisioned: deploy user, /opt/leasy, /etc/leasy/game.env, caddy, systemd unit, ufw"
