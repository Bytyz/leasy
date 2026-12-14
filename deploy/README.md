# Деплой LEasy Snake

## Быстрый docker-compose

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

## HTTPS и домен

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

## Переменные

| Переменная | По умолчанию | Смысл |
|---|---|---|
| `JOIN_SECRET` | `dev-secret-change-me` | HMAC-секрет токенов, **обязательно сменить** |
| `BOTS` | `20` | AI-змеи |
| `ARENA_RADIUS` | `16000` | радиус арены |
| `WEB_PORT` | `8091` | внешний порт Caddy |

`JOIN_SECRET` должен быть одинаковым на всех API-нодах, если их несколько.
Не меняйте его без необходимости: старые токены станут недействительными.

## Профили и бэкапы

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
  drops, goroutines, memory);
- pprof включается флагом `-pprof-addr 127.0.0.1:6060` (не публикуйте наружу).

Пример scrape-конфига:

```yaml
scrape_configs:
  - job_name: leasy
    static_configs:
      - targets: ["game:8080"]
    metrics_path: /metrics
```

## Обновление

```bash
docker compose build
docker compose up -d
```

Арена при рестарте теряется; игроки переподключаются через меню. Профили и
рекорды сохраняются.
