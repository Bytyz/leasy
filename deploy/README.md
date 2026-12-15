# Деплой LEasy Snake

## Production: VPS + GitHub Actions (`leasy.fun`)

Каждый push в `main` запускает workflow **Deploy**
(`.github/workflows/deploy.yml`):

1. `build` — собирает клиент (`npm ci && npm run build`) и Linux-бинарник сервера
   (`CGO_ENABLED=0 GOOS=linux GOARCH=amd64`), загружает артефакты.
2. `deploy` — по SSH загружает релиз в `/opt/leasy/releases/<commit-sha>`,
   переключает симлинк `/opt/leasy/current`, перезапускает `leasy-game`,
   проверяет `/api/health` (при ошибке откатывается на предыдущий релиз)
   и публичный `http://<VPS_HOST>/api/health`.

Сейчас production работает на VPS `5.175.201.87` (Ubuntu 26.04 LTS):
`http://5.175.201.87` — запасной вход по IP, `https://leasy.fun` — основной
домен (DNS и SSL в Cloudflare, origin — Caddy с Let's Encrypt — см. ниже).

### Что лежит на сервере

| Путь | Назначение |
|---|---|
| `/opt/leasy/releases/<sha>/` | релизы: `game` (Go-бинарник) и `client/` (статика) |
| `/opt/leasy/current` | симлинк на активный релиз; его используют systemd и Caddy |
| `/etc/systemd/system/leasy-game.service` | unit игрового сервера (`127.0.0.1:8080`, 1000 игроков, 150 ботов: 50/50/50) |
| `/etc/leasy/game.env` | `JOIN_SECRET` (генерируется при провижининге, `chmod 600`) |
| `/var/lib/leasy/` | `profiles.json` и запасной `join.secret`; единственная записываемая директория сервиса |
| `/etc/caddy/Caddyfile` | Caddy: статика + reverse proxy `/api/*`, `/ws*` → `127.0.0.1:8080`, HTTPS для `leasy.fun` / `www.leasy.fun` |
| `/etc/sudoers.d/leasy-deploy` | пользователю `deploy` разрешён только `systemctl restart leasy-game` |

Пользователь `deploy` (SSH-ключ из GitHub Actions, `restrict` в
`authorized_keys`) владеет `/opt/leasy`; игровой процесс работает под
системным пользователем `leasy` с `ProtectSystem=strict`.

### GitHub Secrets

Workflow использует секреты репозитория (`Settings → Secrets and variables →
Actions`):

| Секрет | Значение |
|---|---|
| `VPS_HOST` | `5.175.201.87` |
| `VPS_USER` | `deploy` |
| `VPS_SSH_KEY` | приватный ed25519-ключ деплоя (без пароля) |
| `VPS_KNOWN_HOSTS` | строка `5.175.201.87 ssh-ed25519 ...` (host-ключ VPS) |

Отдельный ключ можно перевыпустить и заменить в `/home/deploy/.ssh/authorized_keys`
и в секрете `VPS_SSH_KEY`.

### Первичный провижининг VPS

Для чистого Ubuntu 24.04/26.04 (запускать от root из корня репозитория):

```bash
DEPLOY_PUBKEY="ssh-ed25519 AAAA... github-actions-deploy@leasy" \
  bash deploy/vps/setup.sh
```

Скрипт ставит Caddy из официального репозитория, `rsync`, `ufw`; создаёт
пользователей `leasy` и `deploy`, каталоги, `game.env` со случайным
`JOIN_SECRET`, unit и Caddyfile, включает firewall (только 22/80/443).
Первый релиз после этого доставляется workflow **Deploy** (push в `main` или
ручной запуск `workflow_dispatch`).

### Эксплуатация

```bash
# логи и статус
systemctl status leasy-game caddy
journalctl -u leasy-game -f
journalctl -u caddy -f

# ручной рестарт / проверка
systemctl restart leasy-game
curl -fsS http://127.0.0.1:8080/api/health
curl -fsS http://5.175.201.87/api/health

# бэкап профилей
cp /var/lib/leasy/profiles.json /root/profiles-$(date +%F).json

# откат на предыдущий релиз (пример)
ls -1dt /opt/leasy/releases/*/
ln -sfn /opt/leasy/releases/<previous-sha> /opt/leasy/current.next
mv -Tf /opt/leasy/current.next /opt/leasy/current
systemctl restart leasy-game
```

Workflow хранит 5 последних релизов. Арена при рестарте теряется, игроки
переподключаются через меню; профили и рекорды сохраняются.

## Домен `leasy.fun`: Timeweb (регистратор) → Cloudflare → VPS

Домен зарегистрирован в Timeweb, NS делегированы Cloudflare:

```text
eve.ns.cloudflare.com
maciej.ns.cloudflare.com
```

Зона `leasy.fun` в Cloudflare активна (Free). DNS-записи:

| Тип | Имя | Значение | Proxy |
|---|---|---|---|
| `A` | `@` (`leasy.fun`) | `5.175.201.87` | **Proxied** |
| `CNAME` | `www` | `leasy.fun` | **Proxied** |
| `MX` | `@` | `mx1.timeweb.ru` (10), `mx2.timeweb.ru` (20) | DNS only |
| `TXT` | `@` | `v=spf1 include:_spf.timeweb.ru ~all` | DNS only |
| `TXT` | `_acme-challenge` | значения DCV для Universal SSL | DNS only |

Настройки SSL/TLS в Cloudflare:

- режим **Full (strict)** — Cloudflare проверяет сертификат origin;
- **Always Use HTTPS** и **Automatic HTTPS Rewrites** включены;
- минимум **TLS 1.2**, TLS 1.3 включён;
- WebSockets включены (игровой `/ws` работает через прокси);
- **Universal SSL активен** для `leasy.fun` и `*.leasy.fun`.

Origin — Caddy на VPS: он получает и продлевает сертификаты Let's Encrypt для
`leasy.fun` и `www.leasy.fun`. Cloudflare работает с origin по Full (strict), а
HTTP-01 challenge Caddy обрабатывает до маршрутов сайта, поэтому продление
сертификатов через прокси не ломается.

На стороне Timeweb после смены NS ничего делать не нужно: DNS теперь полностью
управляется в Cloudflare, в Timeweb остаются только регистрация/продление
домена. `MX` и SPF перенесены в Cloudflare, почта Timeweb продолжает работать.

### Обслуживание SSL

- Origin-сертификаты Caddy обновляет сам; проверить можно так:
  ```bash
  journalctl -u caddy -f        # "certificate obtained"
  curl -fsS https://leasy.fun/api/health
  ```
- Universal SSL в Cloudflare продлевается автоматически. Если сертификат
  застрял в `pending_validation`, возьмите TXT-значения из
  `GET /zones/<zone>/ssl/verification`, добавьте их в DNS как
  `TXT _acme-challenge` и запросите повторную проверку:
  `PATCH /zones/<zone>/ssl/verification/<pack>` с `{"validation_method":"txt"}`.

### Если нужно уйти с Cloudflare

В «Редакторе DNS» Timeweb вернуть `A @` и `A www` → `5.175.201.87`, удалить
`AAAA`-записи и добавить обратно `MX`/`TXT`. Caddy продолжит работать с
Let's Encrypt напрямую.

## Альтернатива: docker-compose (локально / на своём хосте)

```bash
cd deploy
cp .env.example .env
# отредактируйте JOIN_SECRET!
docker compose up -d --build
```

Игра: `http://<host>:8091` (или `WEB_PORT` из `.env`).

Внутри compose:

- `web` — Caddy, раздаёт статику и проксирует `/api/*`, `/ws*` на `game:8080`;
- `game` — Go-сервер, профили в volume `profiles` (`/data/profiles.json`);
- healthcheck игрового сервера — `/api/health`.

### HTTPS и домен для compose

В `client/Caddyfile` замените `:80` на свой домен:

```caddyfile
snake.example.com {
    encode zstd gzip
    root * /srv
    handle /api/* { reverse_proxy game:8080 }
    handle /ws* { reverse_proxy game:8080 }
    handle { try_files {path} /index.html; file_server }
}
```

Пробросьте 80/443, направьте DNS на сервер — Caddy сам получит сертификат.
WebSocket проксируется автоматически.

### Переменные compose

| Переменная | По умолчанию | Смысл |
|---|---|---|
| `JOIN_SECRET` | `dev-secret-change-me` | HMAC-секрет токенов, **обязательно сменить** |
| `BOTS` | `150` | AI-змеи: по 50 dumb / medium / smart |
| `ARENA_RADIUS` | `16000` | радиус арены |
| `WEB_PORT` | `8091` | внешний порт Caddy |

`JOIN_SECRET` должен быть одинаковым на всех API-нодах, если их несколько.
Не меняйте его без необходимости: старые токены станут недействительными.

### Профили и бэкапы (compose)

Профили лежат в named volume `profiles`. Бэкап:

```bash
docker compose cp game:/data/profiles.json ./profiles-backup.json
```

Восстановление:

```bash
docker compose cp ./profiles-backup.json game:/data/profiles.json
docker compose restart game
```

Для production лучше заменить файловый store на PostgreSQL — см. README
основного проекта, раздел масштабирования.

## Мониторинг

- `GET /api/health` — JSON со статами арены;
- `GET /metrics` — Prometheus (players, snakes, food, tick p95/p99, bytes,
  drops, goroutines, memory); наружу через Caddy не публикуется — снимайте
  локально на VPS (`curl http://127.0.0.1:8080/metrics`);
- pprof включается флагом `-pprof-addr 127.0.0.1:6060` (не публикуйте наружу).

Пример scrape-конфига (если Prometheus стоит на том же VPS):

```yaml
scrape_configs:
  - job_name: leasy
    static_configs:
      - targets: ["127.0.0.1:8080"]
    metrics_path: /metrics
```
