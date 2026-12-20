#!/usr/bin/env bash
# One-time provisioning for a fresh Ubuntu 24.04/26.04 server.
# Usage: DEPLOY_PUBKEY="ssh-ed25519 AAAA..." bash deploy/vps/setup.sh
# Run from the repository root (needs the files in deploy/vps/).
# Safe to re-run: every step is idempotent.
#
# Optional environment:
#   CF_ONLY_FIREWALL=1   allow 80/443 only from Cloudflare ranges + weekly sync
#                        timer (default). Set 0 to open 80/443 to everyone.
#   SSH_ALLOW_FROM=CIDR  allow SSH (22/tcp) only from this CIDR. Default: from
#                        anywhere. GitHub-hosted runners deploy over SSH from
#                        changing IPs, so only set this with a self-hosted
#                        runner / VPN path for deploys.
#   SSH_HARDEN=1         install the sshd drop-in (key-only auth) (default).
#   SSH_HARDEN_FORCE=1   install it even if no admin authorized_keys is found.
set -euo pipefail

if [ "$(id -u)" -ne 0 ]; then
	echo "run as root" >&2
	exit 1
fi

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
DEPLOY_PUBKEY="${DEPLOY_PUBKEY:-}"
CF_ONLY_FIREWALL="${CF_ONLY_FIREWALL:-1}"
SSH_ALLOW_FROM="${SSH_ALLOW_FROM:-}"
SSH_HARDEN="${SSH_HARDEN:-1}"
SSH_HARDEN_FORCE="${SSH_HARDEN_FORCE:-0}"
if [ -z "$DEPLOY_PUBKEY" ]; then
	echo "DEPLOY_PUBKEY is required" >&2
	exit 1
fi
if [ -n "$SSH_ALLOW_FROM" ] &&
	! printf '%s' "$SSH_ALLOW_FROM" | grep -Eq '^(([0-9]{1,3}\.){3}[0-9]{1,3}(/[0-9]{1,2})?|[0-9A-Fa-f:]*:[0-9A-Fa-f:]*(/[0-9]{1,3})?)$'; then
	echo "SSH_ALLOW_FROM must be an IP or CIDR, got: $SSH_ALLOW_FROM" >&2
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
install -d -o leasy -g leasy -m 0750 /var/lib/leasy-super

# Unprivileged deploy account (SSH key only; sudo is limited to restarting the game).
if ! id -u deploy >/dev/null 2>&1; then
	useradd --create-home --shell /bin/bash deploy
fi
install -d -o deploy -g deploy -m 0700 /home/deploy/.ssh
printf 'restrict %s\n' "$DEPLOY_PUBKEY" >/home/deploy/.ssh/authorized_keys
chown deploy:deploy /home/deploy/.ssh/authorized_keys
chmod 0600 /home/deploy/.ssh/authorized_keys

cat >/etc/sudoers.d/leasy-deploy <<'EOF'
deploy ALL=(root) NOPASSWD: /usr/bin/systemctl restart leasy-game, /usr/bin/systemctl restart leasy-game-super
deploy ALL=(root) NOPASSWD: /usr/local/sbin/leasy-install-caddyfile *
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
if [ ! -f /etc/leasy/game-super.env ]; then
	umask 077
	printf 'JOIN_SECRET=%s\nCORS_ORIGINS=https://leasy.fun,https://www.leasy.fun\n' "$(openssl rand -hex 32)" >/etc/leasy/game-super.env
fi
chown root:root /etc/leasy/game-super.env
chmod 0600 /etc/leasy/game-super.env
umask 022

# systemd units + Caddyfile.
install -o root -g root -m 0644 "$SCRIPT_DIR/leasy-game.service" /etc/systemd/system/leasy-game.service
install -o root -g root -m 0644 "$SCRIPT_DIR/leasy-game-super.service" /etc/systemd/system/leasy-game-super.service
systemctl daemon-reload
systemctl enable leasy-game leasy-game-super

# Zone-level Authenticated Origin Pulls: CA certificate used by Caddy to verify
# the client certificate Cloudflare presents for the leasy.fun zone.
install -d -o root -g root -m 0755 /etc/caddy
install -o root -g root -m 0644 "$SCRIPT_DIR/cloudflare-origin-pull-ca.pem" /etc/caddy/cloudflare-origin-pull-ca.pem
install -o root -g root -m 0644 "$SCRIPT_DIR/Caddyfile" /etc/caddy/Caddyfile
install -o root -g root -m 0755 "$SCRIPT_DIR/leasy-install-caddyfile" /usr/local/sbin/leasy-install-caddyfile
caddy validate --config /etc/caddy/Caddyfile
systemctl enable caddy
systemctl reload caddy 2>/dev/null || systemctl restart caddy

# Kernel / network tuning: BBR + fq, larger accept queue, faster TIME_WAIT reuse.
cat >/etc/sysctl.d/90-leasy.conf <<'EOF'
# Managed by deploy/vps/setup.sh
net.core.default_qdisc = fq
net.ipv4.tcp_congestion_control = bbr
net.core.somaxconn = 4096
net.ipv4.tcp_fin_timeout = 15
net.ipv4.tcp_tw_reuse = 1
EOF
chmod 0644 /etc/sysctl.d/90-leasy.conf
printf 'tcp_bbr\n' >/etc/modules-load.d/leasy-bbr.conf
modprobe tcp_bbr 2>/dev/null || echo "warning: could not load tcp_bbr; congestion control may stay at the default" >&2
sysctl --system >/dev/null

# SSH hardening: key-only authentication, root only with a key.
# Named 10-* so it is read before 50-cloud-init.conf: sshd uses the first
# value it sees for each keyword.
SSHD_DROPIN=/etc/ssh/sshd_config.d/10-leasy.conf
admin_has_key() {
	local f
	for f in /root/.ssh/authorized_keys /home/*/.ssh/authorized_keys; do
		[ "$f" = /home/deploy/.ssh/authorized_keys ] && continue
		[ -s "$f" ] && return 0
	done
	return 1
}
if [ "$SSH_HARDEN" = "1" ]; then
	if ! admin_has_key && [ "$SSH_HARDEN_FORCE" != "1" ]; then
		echo "warning: no admin authorized_keys found (root or a non-deploy user); skipping SSH hardening" >&2
		echo "warning: add your key, then re-run (or set SSH_HARDEN_FORCE=1)" >&2
	else
		install -d -m 0755 /etc/ssh/sshd_config.d /run/sshd
		if ! grep -Eqi '^[[:space:]]*Include[[:space:]]+/etc/ssh/sshd_config\.d/\*\.conf' /etc/ssh/sshd_config; then
			echo "warning: /etc/ssh/sshd_config does not include sshd_config.d/*.conf; $SSHD_DROPIN has no effect" >&2
		fi
		backup=""
		if [ -f "$SSHD_DROPIN" ]; then
			backup="$(mktemp)"
			cp -p "$SSHD_DROPIN" "$backup"
		fi
		cat >"$SSHD_DROPIN" <<'EOF'
# Managed by deploy/vps/setup.sh
PasswordAuthentication no
KbdInteractiveAuthentication no
PermitRootLogin prohibit-password
EOF
		chmod 0644 "$SSHD_DROPIN"
		if sshd -t; then
			[ -n "$backup" ] && rm -f "$backup"
			systemctl try-reload-or-restart ssh.service
			if ! sshd -T 2>/dev/null | grep -x 'passwordauthentication no' >/dev/null; then
				echo "warning: another sshd config still enables PasswordAuthentication; check sshd -T" >&2
			fi
		else
			echo "sshd -t failed; restoring previous SSH config" >&2
			if [ -n "$backup" ]; then
				mv -f "$backup" "$SSHD_DROPIN"
			else
				rm -f "$SSHD_DROPIN"
			fi
			exit 1
		fi
	fi
fi

# Host firewall: SSH + HTTP/HTTPS. With CF_ONLY_FIREWALL=1, 80/443 are open
# only to Cloudflare (Let's Encrypt HTTP-01 still works: Cloudflare forwards
# /.well-known/acme-challenge/ on port 80 to the origin).
install -o root -g root -m 0755 "$SCRIPT_DIR/leasy-cf-firewall-sync" /usr/local/sbin/leasy-cf-firewall-sync
install -o root -g root -m 0644 "$SCRIPT_DIR/leasy-cf-firewall-sync.service" /etc/systemd/system/leasy-cf-firewall-sync.service
install -o root -g root -m 0644 "$SCRIPT_DIR/leasy-cf-firewall-sync.timer" /etc/systemd/system/leasy-cf-firewall-sync.timer
systemctl daemon-reload

ufw default deny incoming
ufw default allow outgoing

# Source CIDRs of ufw rules carrying the given comment.
ufw_rules_with_comment() {
	ufw show added |
		awk -v tag="comment '$1'" 'index($0, tag) { for (i = 1; i < NF; i++) if ($i == "from") print $(i + 1) }'
}

if [ -n "$SSH_ALLOW_FROM" ]; then
	ufw allow proto tcp from "$SSH_ALLOW_FROM" to any port 22 comment 'leasy-ssh'
	for src in $(ufw_rules_with_comment leasy-ssh); do
		if [ "$src" != "$SSH_ALLOW_FROM" ]; then
			ufw delete allow proto tcp from "$src" to any port 22
		fi
	done
	if ufw show added | grep -xF 'ufw allow OpenSSH' >/dev/null; then
		ufw delete allow OpenSSH
	fi
else
	ufw allow OpenSSH
fi

if [ "$CF_ONLY_FIREWALL" = "1" ]; then
	/usr/local/sbin/leasy-cf-firewall-sync
	systemctl enable --now leasy-cf-firewall-sync.timer
else
	echo "warning: CF_ONLY_FIREWALL=0: 80/443 are open to everyone, Cloudflare can be bypassed" >&2
	systemctl disable --now leasy-cf-firewall-sync.timer 2>/dev/null || true
	ufw allow 80/tcp
	ufw allow 443/tcp
fi
ufw --force enable

echo "provisioned: deploy user, /opt/leasy, /etc/leasy/game.env, caddy, systemd unit, sysctl, sshd, ufw (cf-only=$CF_ONLY_FIREWALL)"
