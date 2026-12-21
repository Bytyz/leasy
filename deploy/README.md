# Деплой LEasy Snake

## Production: VPS + GitHub Actions (`leasy.fun`)

Каждый push в `main` запускает workflow **Deploy**
(`.github/workflows/deploy.yml`). Отдельный CI на `main` не дублируется:
`ci.yml` для `main` вызывается только через `workflow_call`.

1. `tests` — те же задания, что в CI (`ci.yml` через `workflow_call`):
   `go vet`, `go test -race`, `npm test`, сборка клиента и сервера. При вызове
   из Deploy задания также загружают артефакты `client-dist` и `server-bin`
   (`CGO_ENABLED=0 GOOS=linux GOARCH=amd64`). Красные тесты не доходят до
   production.
2. `deploy` (environment `production`) — сначала проверяет настройки Cloudflare
   (наличие токена, zone ID, хосты purge), затем по SSH загружает
   релиз в `/opt/leasy/releases/<commit-sha>` (клиент, бинарник и `Caddyfile`),
   переключает симлинк `/opt/leasy/current`, перезапускает `leasy-game`
   (и `leasy-game-super`, если юнит установлен) и проверяет локальные
   `/api/health` на `8080` и `8082`. После успешной проверки устанавливает
   новый `Caddyfile` через helper `leasy-install-caddyfile` (с `caddy validate`
   и reload Caddy; при ошибке — откат релиза и прежнего Caddyfile). На старом
   VPS без helper деплой идёт с предупреждением и оставляет прежний Caddyfile.
   Затем очищает кеш Cloudflare (`/` и файлы вне `/assets`, после чего всегда
   `purge_everything`: точечный purge не гарантированно сбрасывал закешированный
   `/`, и старый `index.html` вёл на удалённый `/assets`-хеш) и проверяет публичный
   `https://<PUBLIC_HOST>/api/health` через Cloudflare.

Все задания выполняются только для `main`: ручной запуск («Run workflow») на
другой ветке ничего не выкатывает.

Production: VPS на Ubuntu 26.04 LTS за Cloudflare, домен `https://leasy.fun`
(DNS и edge-TLS в Cloudflare, origin — Caddy с Let's Encrypt, см. ниже).
**Входа по IP нет:** origin отвечает только на `leasy.fun` / `www.leasy.fun` /
`s2.leasy.fun`, а порты 80/443 в firewall открыты только для диапазонов
Cloudflare. Для второго сервера в DNS Cloudflare нужна проксируемая запись
`s2.leasy.fun` на тот же origin. IP origin в репозитории не публикуется. Он
хранится только в секретах GitHub и в DNS Cloudflare.

### Что лежит на сервере

| Путь | Назначение |
|---|---|
| `/opt/leasy/releases/<sha>/` | релизы: `game` (Go-бинарник), `client/` (статика) и `Caddyfile` |
| `/opt/leasy/current` | симлинк на активный релиз; его используют systemd и Caddy |
| `/etc/systemd/system/leasy-game.service` | unit игрового сервера (`127.0.0.1:8080`, 1000 игроков, 150 ботов: 3 super + 49 medium / 49 smart / 49 pro), sandbox и лимиты (`MemoryMax=8G`, `TasksMax=4096`, `GOMEMLIMIT=6GiB`, `CPUWeight=100`); `/var/lib/leasy-super` ему недоступен |
| `/etc/systemd/system/leasy-game-super.service` | unit второго сервера Super Arena (`127.0.0.1:8082`, 3 superбота, 0 обычных ботов, до 1000 игроков), отдельный `GOMEMLIMIT=1GiB` / `MemoryMax=2G`, `CPUWeight=50` (под нагрузкой CPU уступает основной арене); `/var/lib/leasy` ему недоступен |
| `/etc/leasy/game.env` | `JOIN_SECRET` (генерируется при провижининге, `chmod 600`), при ротации ещё `JOIN_SECRET_PREVIOUS` |
| `/etc/leasy/game-super.env` | отдельный `JOIN_SECRET` второго сервера и `CORS_ORIGINS=https://leasy.fun,https://www.leasy.fun` |
| `/var/lib/leasy/` | `profiles.json` и запасной `join.secret`; единственная записываемая директория сервиса |
| `/var/lib/leasy-super/` | отдельные `profiles.json` и `join.secret` второго сервера |
| `/etc/caddy/Caddyfile` | Caddy: статика + reverse proxy `/api/*`, `/ws*` → `127.0.0.1:8080` для `leasy.fun` / `www.leasy.fun`, и `/api/*`, `/ws*` → `127.0.0.1:8082` для `s2.leasy.fun` (остальное на `s2` редиректит на основную страницу), security-заголовки, `trusted_proxies` Cloudflare; обновляется при деплое из `Caddyfile` релиза |
| `/usr/local/sbin/leasy-install-caddyfile` | helper деплоя: проверяет путь, читает файл с правами `deploy` (симлинк на root-файл не откроется), валидирует его под пользователем `caddy`, атомарно ставит и перезагружает Caddy (при ошибке возвращает прежний конфиг) |
| `/usr/local/sbin/leasy-cf-firewall-sync` | синхронизирует правила ufw 80/443 со списком IP Cloudflare |
| `/etc/systemd/system/leasy-cf-firewall-sync.{service,timer}` | еженедельный запуск синхронизации |
| `/etc/leasy/cloudflare-ips.txt` | последний применённый список диапазонов Cloudflare |
| `/etc/ssh/sshd_config.d/10-leasy.conf` | SSH только по ключу, root — только по ключу |
| `/etc/sysctl.d/90-leasy.conf` | BBR + fq, `somaxconn=4096`, `tcp_fin_timeout=15`, `tcp_tw_reuse=1` |
| `/etc/sudoers.d/leasy-deploy` | пользователю `deploy` разрешены только `systemctl restart leasy-game`, `systemctl restart leasy-game-super` и `/usr/local/sbin/leasy-install-caddyfile <путь>` |

Пользователь `deploy` (SSH-ключ из GitHub Actions, `restrict` в
`authorized_keys`) владеет `/opt/leasy`; игровой процесс работает под
системным пользователем `leasy` с `ProtectSystem=strict`, пустым
`CapabilityBoundingSet`, `SystemCallFilter=@system-service` и
`MemoryDenyWriteExecute=yes`.

### GitHub Secrets и Variables

Workflow использует секреты репозитория (`Settings → Secrets and variables →
Actions`). Их можно перенести в секреты environment `production`, тогда они
доступны только джобе деплоя после одобрения.

| Секрет | Значение |
|---|---|
| `VPS_HOST` | IP (или служебное имя) origin для SSH; не публикуйте его |
| `VPS_USER` | `deploy` |
| `VPS_SSH_KEY` | приватный ed25519-ключ деплоя (без пароля) |
| `VPS_KNOWN_HOSTS` | строка `<VPS_HOST> ssh-ed25519 ...` (host-ключ VPS) |
| `CLOUDFLARE_PURGE_TOKEN` | API token Cloudflare с правом **Zone → Cache Purge → Purge** для зоны |

| Variable | Значение |
|---|---|
| `PUBLIC_HOST` | публичный домен для финальной проверки `https://<PUBLIC_HOST>/api/health` и хостов purge; по умолчанию `leasy.fun` |
| `CLOUDFLARE_ZONE_ID` | ID зоны Cloudflare; для `leasy.fun` есть значение по умолчанию, для своего домена задайте явно |
| `PURGE_HOSTS` | хосты для очистки кеша через пробел; по умолчанию `<PUBLIC_HOST> www.<PUBLIC_HOST>` |

Токен создаётся в Cloudflare (`My Profile → API Tokens → Create Token → Custom
token`): разрешение `Zone → Cache Purge → Purge`, зона `leasy.fun`; других
прав не нужно. Он хранится только в секретах GitHub и передаётся в workflow
через `env`. Если секрет отсутствует, деплой падает **до** переключения
релиза; сам токен проверяется вызовом purge после активации.

Отдельный ключ можно перевыпустить и заменить в `/home/deploy/.ssh/authorized_keys`
и в секрете `VPS_SSH_KEY`.

### Настройки GitHub (делаются вручную в UI)

Workflow сам по себе их не включает. Без них любой push в `main` сразу
уезжает в production.

- [ ] **Branch protection / ruleset для `main`** (`Settings → Rules → Rulesets`
      или `Settings → Branches`): запрет force-push и удаления ветки,
      merge только через PR, обязательные статусы `CI / client` и `CI / server`,
      минимум одно одобрение review.
- [ ] **Environment `production`** (`Settings → Environments → production`;
      создаётся автоматически при первом запуске, но правила пустые):
      включить *Required reviewers*, в *Deployment branches and tags* оставить
      только `main`. Секреты `VPS_*` перенести в секреты этого environment.
- [ ] **Actions → General**: *Workflow permissions* = *Read repository
      contents* (workflows и так объявляют `permissions: contents: read`);
      разрешить только actions от GitHub/verified creators.
- [ ] **Dependabot** (`.github/dependabot.yml`): включить *Dependabot alerts* и
      *security updates*. Он обновляет actions (запиненные по SHA с комментарием
      `# vX.Y.Z`), Go-модули и npm-пакеты раз в неделю.

### Первичный провижининг VPS

Для чистого Ubuntu 24.04/26.04 (запускать от root из корня репозитория).
Сначала положите **свой** SSH-ключ администратора в `/root/.ssh/authorized_keys`
(или в домашний каталог отдельного sudo-пользователя). Скрипт отключает вход по
паролю, а без такого ключа пропускает настройку SSH.

```bash
DEPLOY_PUBKEY="ssh-ed25519 AAAA... github-actions-deploy@leasy" \
  bash deploy/vps/setup.sh
```

Скрипт идемпотентен, его можно перезапускать после изменений в `deploy/vps/`.
Что он делает:

- ставит Caddy из официального репозитория, `rsync`, `ufw`;
- создаёт пользователей `leasy` и `deploy`, каталоги, `game.env` со случайным
  `JOIN_SECRET`, unit, helper `leasy-install-caddyfile` и Caddyfile (с
  `caddy validate`);
- sysctl: BBR + fq, `somaxconn`, `tcp_fin_timeout`, `tcp_tw_reuse`;
- SSH: drop-in `10-leasy.conf` (`PasswordAuthentication no`,
  `KbdInteractiveAuthentication no`, `PermitRootLogin prohibit-password`),
  проверка `sshd -t` перед reload, при ошибке откат;
- firewall: `deny incoming` по умолчанию, SSH, 80/443 **только из диапазонов
  Cloudflare** плюс еженедельный таймер синхронизации.

Переменные окружения скрипта:

| Переменная | По умолчанию | Смысл |
|---|---|---|
| `DEPLOY_PUBKEY` | — (обязательна) | публичный ключ деплоя из GitHub Actions |
| `CF_ONLY_FIREWALL` | `1` | `1`: 80/443 только из Cloudflare + таймер; `0`: 80/443 открыты всем (Cloudflare можно обойти) |
| `SSH_ALLOW_FROM` | пусто (22 открыт всем) | IP/CIDR, с которого разрешён SSH |
| `SSH_HARDEN` | `1` | ставить ли drop-in для sshd |
| `SSH_HARDEN_FORCE` | `0` | ставить drop-in, даже если ключей администратора не найдено |

`SSH_ALLOW_FROM` ломает деплой с GitHub-hosted runners: их IP меняются. Задавайте
его, только если деплой идёт через self-hosted runner или VPN
(Tailscale/WireGuard), а SSH на 22 открыт только из этой сети.

> **Обновление уже работающего VPS.** Один раз перезапустите
> `deploy/vps/setup.sh`: он идемпотентно установит helper
> `leasy-install-caddyfile` и обновит `/etc/sudoers.d/leasy-deploy`. Пока helper
> не установлен, workflow Deploy всё равно обновляет игру/клиент, но пишет
> предупреждение и оставляет прежний `/etc/caddy/Caddyfile` (новые CSP,
> no-cache и 404 для отсутствующих файлов не применятся). После запуска
> `setup.sh` (он же ставит актуальный Caddyfile) следующие деплои обновляют
> Caddyfile автоматически.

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
curl -fsS https://leasy.fun/api/health

# firewall
ufw status numbered
systemctl list-timers leasy-cf-firewall-sync.timer
systemctl start leasy-cf-firewall-sync.service && journalctl -u leasy-cf-firewall-sync -n 20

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

## Защита origin: только через Cloudflare

Если origin доступен напрямую, атакующий обходит WAF и DDoS-защиту Cloudflare
(аудит, находка S4). Поэтому:

1. **Нет входа по IP.** В `deploy/vps/Caddyfile` есть только сайт
   `leasy.fun, www.leasy.fun`. Запрос на `http://<ip>/` Caddy не обслуживает.
2. **Firewall пускает 80/443 только из Cloudflare.**
   `leasy-cf-firewall-sync` скачивает `https://www.cloudflare.com/ips-v4` и
   `ips-v6` и добавляет `ufw allow proto tcp from <cidr> to any port 80,443`
   (комментарий `leasy-cf`). Диапазоны, которых больше нет в списке, удаляются,
   широкие правила `allow 80/tcp` / `443/tcp` тоже. Таймер запускает
   синхронизацию раз в неделю. Если скачать список не удалось или в нём
   подозрительно мало диапазонов, текущие правила не трогаются. Если в
   `/etc/caddy/Caddyfile` (`trusted_proxies`) не хватает какого-то диапазона,
   скрипт пишет предупреждение в журнал. Тогда обновите список в
   `deploy/vps/Caddyfile` и задеплойте (`Caddyfile` применится автоматически)
   или перезапустите `setup.sh`.
3. **Let's Encrypt продолжает работать.** HTTP-01 challenge приходит на
   `http://leasy.fun/.well-known/acme-challenge/...` через Cloudflare: прокси
   Cloudflare пересылает порт 80 на origin, а Caddy отвечает на challenge до
   редиректа на HTTPS. Firewall на это не влияет: запросы Let's Encrypt
   приходят на origin с адресов Cloudflare. После включения firewall проверьте
   продление по `journalctl -u caddy` (ошибки `challenge failed`).
   Альтернатива без входящего HTTP — DNS-01: собрать Caddy с
   модулем `caddy-dns/cloudflare` (`xcaddy build --with
   github.com/caddy-dns/cloudflare`) и указать в сайте
   `tls { dns cloudflare {env.CF_API_TOKEN} }` с токеном `Zone.DNS:Edit`.
   Ещё вариант — Cloudflare Origin CA сертификат (15 лет) вместо Let's Encrypt.
4. **Authenticated Origin Pulls (zone-level, свой сертификат).** Даже с firewall
   любой аккаунт Cloudflare может направить свой домен на ваш IP и пройти через
   правила ufw. Global AOP использует общий сертификат Cloudflare и не отличает
   нашу зону от чужой, поэтому настроен **zone-level AOP с собственным CA**:
   - Корневой CA-сертификат лежит в репозитории
     (`deploy/vps/cloudflare-origin-pull-ca.pem`) и при провижининге
     устанавливается в `/etc/caddy/cloudflare-origin-pull-ca.pem`. Приватный
     ключ CA в репозитории и на VPS не хранится — держите его офлайн.
   - Выпущенный этим CA клиентский leaf-сертификат (`CN=leasy.fun`,
     `clientAuth`, срок до 2031-12-14) и его приватный ключ загружены только в
     Cloudflare: `POST /zones/<zone>/origin_tls_client_auth` (zone-level
     сертификат), затем зона включает
     `PUT /zones/<zone>/origin_tls_client_auth/settings {"enabled":true}`.
     Глобальный `tls_client_auth` выключен.
   - В сайте `leasy.fun, www.leasy.fun` Caddy требует клиентский сертификат:
     ```caddyfile
     tls {
         client_auth {
             mode require_and_verify
             trust_pool file /etc/caddy/cloudflare-origin-pull-ca.pem
         }
     }
     ```
   - Cloudflare при подключении к origin предъявляет этот сертификат; чужие
     зоны, direct-подключения и сканеры получают отказ TLS. HTTP-01 для
     Let's Encrypt продолжает работать через Cloudflare.
   - Продление: до 2031-12-14 выпустить новый leaf-сертификат тем же CA
     (`basicConstraints=CA:FALSE`, `extendedKeyUsage=clientAuth`), загрузить его
     в Cloudflare zone-level AOP и дождаться статуса `active`; CA-сертификат на
     origin при этом менять не нужно.
5. **Сменить IP сервера.** Старый IP origin уже есть в истории git (README,
   Caddyfile, DNS-таблицы до этого изменения), удаление из текущих файлов его
   не скрывает. План: заказать новый IP у хостера (или новый VPS),
   провижининг с `CF_ONLY_FIREWALL=1`, обновить `A`-запись в Cloudflare,
   `VPS_HOST` / `VPS_KNOWN_HOSTS` в GitHub, затем освободить старый IP. Новый IP
   нигде в репозитории не указывать. Ещё одна утечка — исходящие соединения
   с сервера и записи DNS без прокси (`MX` и т.п. не должны указывать на VPS).
6. **SSH.** Только по ключу (drop-in выше). По возможности закрыть 22 через
   `SSH_ALLOW_FROM` или перевести администрирование на Tailscale/WireGuard.

Проверка снаружи (с машины не из Cloudflare):

```bash
curl -m 5 -sS http://<origin-ip>/ ; echo "exit=$?"   # ожидается таймаут (exit=28)
curl -fsS https://leasy.fun/api/health                 # работает через Cloudflare
```

### Реальный IP клиента: Cloudflare → Caddy → игровой сервер

Сервер нуждается в реальном IP клиента для лимитов по IP, но доверять
заголовкам можно только от своих прокси. Цепочка:

1. **Cloudflare** добавляет `CF-Connecting-IP` с адресом посетителя.
2. **Caddy** (`servers { trusted_proxies static <диапазоны Cloudflare>;
   client_ip_headers CF-Connecting-IP }`) берёт `CF-Connecting-IP`, только
   если TCP-соединение пришло с адреса Cloudflare, иначе использует адрес
   TCP-пира. Результат — плейсхолдер `{client_ip}`.
3. **Caddy → игра**: `reverse_proxy` выставляет `header_up X-Real-IP
   {client_ip}`. Значение от клиента перезаписывается, поэтому подделать
   его нельзя.
4. **Игровой сервер** верит `X-Real-IP` только от адресов из
   `-trusted-proxy-cidrs`. На VPS это loopback `127.0.0.0/8,::1/128` (по
   умолчанию и явно в unit), в docker-compose — частные сети Docker
   `10.0.0.0/8,172.16.0.0/12,192.168.0.0/16`. От всех остальных сервер берёт
   адрес TCP-соединения.

Диапазоны Cloudflare записаны в `deploy/vps/Caddyfile` и в firewall. Firewall
обновляется таймером; `Caddyfile` обновляется при каждом деплое из
`deploy/vps/Caddyfile` (через `leasy-install-caddyfile`, с `caddy validate` и
reload Caddy). Если `leasy-cf-firewall-sync` предупреждает о новом диапазоне
Cloudflare, обновите `trusted_proxies` в `deploy/vps/Caddyfile` и задеплойте
или перезапустите `setup.sh`.

### Security-заголовки

Caddy отдаёт `Strict-Transport-Security` (1 год, `includeSubDomains`: все
поддомены `leasy.fun` должны работать по HTTPS), `Content-Security-Policy`
(`default-src 'self'`; `script-src 'self' https://static.cloudflareinsights.com`;
`connect-src 'self' wss://{hostport} https://cloudflareinsights.com`;
`img-src 'self' data: blob:`; `style-src 'self' 'unsafe-inline'`;
`worker-src 'self' blob:`; `object-src 'none'`; `base-uri 'none'`;
`frame-ancestors 'none'`; `form-action 'self'`; в Docker-варианте
`connect-src` также разрешает `ws://{hostport}`), `Permissions-Policy`,
`X-Content-Type-Options`, `X-Frame-Options`, `Referrer-Policy` и убирает
заголовок `Server`. CSP, `Permissions-Policy` и `X-Frame-Options` нужны только
документу, поэтому идут только с HTML; HSTS, `nosniff` и `Referrer-Policy`
отдаются на все ответы. `servers.json` кешируется на 5 минут (деплой чистит его
в Cloudflare), отсутствующий файл даёт 404, а не `index.html`. Если новая версия клиента грузит что-то со сторонних
доменов (шрифты, аналитика, CDN), добавьте их в CSP. Иначе браузер заблокирует
запросы, ошибки будут видны в консоли DevTools.

HTML и SPA-маршруты отдаются с `Cache-Control: no-cache`. Хешированные
`/assets/*` кешируются на год как `immutable`, файлы без хеша из
`client/public` (эмоции, иконки, `robots.txt`, `sitemap.xml`, `site.webmanifest`,
`.well-known/*`) — на сутки с очисткой через Cloudflare при деплое.
Отсутствующий файл в `/assets/*` или из списка публичных файлов получает
честный **404**, а не `index.html` с долгими cache-заголовками.

`/metrics` и `/debug/*` (pprof) через Caddy не проксируются и явно
отвечают 404.

### Ротация `JOIN_SECRET`

`JOIN_SECRET` подписывает join-токены (2 мин) и profile-токены (1 год). Если
сменить его разом, все сохранённые профили игроков станут недействительными.
Поэтому ротация идёт в два шага:

1. В `/etc/leasy/game.env`:
   ```bash
   JOIN_SECRET_PREVIOUS=<старое значение JOIN_SECRET>
   JOIN_SECRET=<openssl rand -hex 32>
   ```
   `systemctl restart leasy-game`. Сервер подписывает новые токены новым
   секретом, а проверяет любым из двух.
2. Через нужный срок (когда активные игроки получили новые profile-токены или
   при компрометации — сразу) удалить `JOIN_SECRET_PREVIOUS` и снова
   перезапустить сервис.

При подозрении на утечку секрета шаг 1 пропускается: новый `JOIN_SECRET` без
`JOIN_SECRET_PREVIOUS`, старые токены сразу перестают работать.

## Домен `leasy.fun`: Timeweb (регистратор) → Cloudflare → VPS

Домен зарегистрирован в Timeweb, NS делегированы Cloudflare:

```text
eve.ns.cloudflare.com
maciej.ns.cloudflare.com
```

Зона `leasy.fun` в Cloudflare активна (Free). DNS-записи:

| Тип | Имя | Значение | Proxy |
|---|---|---|---|
| `A` | `@` (`leasy.fun`) | `<IP origin>` | **Proxied** (обязательно) |
| `CNAME` | `www` | `leasy.fun` | **Proxied** |
| `MX` | `@` | `route1/2/3.mx.cloudflare.net` (Cloudflare Email Routing) | DNS only |
| `TXT` | `@` | `v=spf1 include:_spf.mx.cloudflare.net ~all` (Cloudflare Email Routing) | DNS only |
| `TXT` | `cf2024-1._domainkey` | DKIM-запись Cloudflare Email Routing | DNS only |
| `TXT` | `_acme-challenge` | значения DCV для Universal SSL | DNS only |

Записи, указывающие на origin, должны быть только **Proxied**. Запись
«DNS only» на VPS раскрывает его IP.

Настройки SSL/TLS в Cloudflare:

- режим **Full (strict)** — Cloudflare проверяет сертификат origin;
- **Always Use HTTPS** и **Automatic HTTPS Rewrites** включены;
- минимум **TLS 1.2**, TLS 1.3 включён;
- WebSockets включены (игровой `/ws` работает через прокси);
- **Universal SSL активен** для `leasy.fun` и `*.leasy.fun`;
- рекомендуется **Authenticated Origin Pulls** (см. выше).

Origin — Caddy на VPS: он получает и продлевает сертификаты Let's Encrypt для
`leasy.fun` и `www.leasy.fun`. Cloudflare работает с origin по Full (strict), а
HTTP-01 challenge Caddy обрабатывает до маршрутов сайта, поэтому продление
сертификатов через прокси не ломается.

На стороне Timeweb после смены NS ничего делать не нужно: DNS теперь полностью
управляется в Cloudflare, в Timeweb остаются только регистрация/продление
домена. Почта домена настроена через Cloudflare Email Routing: `info@leasy.fun`
пересылается на `anatoly.lachugin@gmail.com`, а MX, SPF и DKIM-записи создаёт и
блокирует Email Routing. Домен также не использует почту Timeweb.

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

1. На VPS: `CF_ONLY_FIREWALL=0 DEPLOY_PUBKEY=... bash deploy/vps/setup.sh`.
   Это откроет 80/443 всем и отключит таймер синхронизации. Блок
   `trusted_proxies` в Caddyfile можно оставить: без Cloudflare он просто не
   срабатывает. Если включали Authenticated Origin Pulls, уберите `client_auth`.
2. В «Редакторе DNS» Timeweb вернуть `A @` и `A www` → IP сервера, удалить
   `AAAA`-записи и при необходимости заново добавить MX/SPF/DKIM выбранного
   почтового провайдера. Caddy продолжит работать с Let's Encrypt напрямую.

## Альтернатива: docker-compose (локально / на своём хосте)

```bash
cd deploy
cp .env.example .env
# задайте JOIN_SECRET: openssl rand -hex 32
docker compose up -d --build
```

Без `JOIN_SECRET` compose не запустится (`${JOIN_SECRET:?...}`), значения по
умолчанию нет.

Игра: `http://localhost:8091` (или `WEB_PORT` из `.env`). Порт публикуется
только на loopback (`WEB_BIND=127.0.0.1`): правила iptables Docker обходят
ufw. Чтобы открыть его наружу, задайте `WEB_BIND=0.0.0.0` и закройте порт
своими правилами в цепочке `DOCKER-USER`, либо поставьте перед ним прокси.

> **Миграция существующих установок.** До аудита 2026-12-19 порт публиковался
> на всех интерфейсах. Если в вашем старом `.env` нет `WEB_BIND` и игра должна
> оставаться доступной по сети/LAN, явно добавьте `WEB_BIND=0.0.0.0` (и
> ограничьте доступ firewall или прокси). По умолчанию теперь только loopback.

Внутри compose:

- `web` — Caddy (`client/Caddyfile`): раздаёт статику, проксирует `/api/*`,
  `/ws*` на `game:8080` с `X-Real-IP {client_ip}`, те же security-заголовки;
- `game` — Go-сервер, профили в volume `profiles` (`/data/profiles.json`).
  Работает с read-only корнем (`tmpfs` на `/tmp`), `cap_drop: [ALL]`,
  `no-new-privileges`, `mem_limit: 4g`, `GOGC=300`, `GOMEMLIMIT=3GiB`.
  `X-Real-IP` принимает только из частных сетей Docker
  (`-trusted-proxy-cidrs`);
- `web` стартует после того, как `game` стал healthy (HEALTHCHECK из
  `server/Dockerfile`, `GET /api/health`).

### HTTPS и домен для compose

Есть два варианта:

**1. Прокси на хосте (рекомендуется).** Оставьте `web` на loopback
(`WEB_BIND=127.0.0.1`, `WEB_PORT=8091`) и поставьте перед ним Caddy/Nginx на
хосте, который слушает 80/443, получает сертификат и проксирует на
`127.0.0.1:8091` (`/ws` с поддержкой WebSocket). В этом случае менять
`client/Caddyfile` не нужно.

**2. HTTPS прямо из контейнера Caddy.**
1. В `client/Caddyfile` замените `:80 {` на свой домен (например,
   `snake.example.com { ... }`) и пересоберите образ (`--build`).
2. В `.env` задайте `WEB_BIND=0.0.0.0` (или публичный интерфейс), а для
   стандартных URL — `WEB_PORT=80` и `WEB_HTTPS_PORT=443`. Без
   `docker-compose.https.yml` порт 443 не публикуется и HTTPS снаружи не
   заработает.
3. Запустите:
   ```bash
   docker compose -f docker-compose.yml -f docker-compose.https.yml up -d --build
   ```
Caddy сам получит сертификат, WebSocket проксируется автоматически. Если
перед compose стоит Cloudflare, добавьте в начало `client/Caddyfile` глобальный
блок `servers { trusted_proxies ... client_ip_headers CF-Connecting-IP }`
(пример в комментарии файла и в `deploy/vps/Caddyfile`). Иначе `{client_ip}`
будет адресом Cloudflare, а не игрока. Для TLS на нестандартном внешнем порту
(`WEB_HTTPS_PORT` ≠ 443) проверьте, что прокси/балансировщик передаёт порт в
`Host`, иначе CSP `wss://{hostport}` не совпадёт с адресом WebSocket.

### Переменные compose

| Переменная | По умолчанию | Смысл |
|---|---|---|
| `JOIN_SECRET` | — (**обязательна**) | HMAC-секрет токенов, `openssl rand -hex 32` |
| `JOIN_SECRET_PREVIOUS` | пусто | предыдущий секрет на время ротации (см. выше) |
| `GOMEMLIMIT` | `3GiB` | мягкий лимит кучи Go, ниже `mem_limit` (4g) |
| `BOTS` | `150` | AI-змеи: 3 super + 49 medium / 49 smart / 49 pro |
| `ARENA_RADIUS` | `16000` | радиус арены |
| `WEB_PORT` | `8091` | внешний порт Caddy (80 внутри контейнера; для HTTPS из контейнера задайте `80`) |
| `WEB_HTTPS_PORT` | `443` | внешний порт HTTPS (используется только с `docker-compose.https.yml`) |
| `WEB_BIND` | `127.0.0.1` | адрес публикации портов (`0.0.0.0` — наружу; для старых `.env` без этой переменной добавьте явно) |

`JOIN_SECRET` должен быть одинаковым на всех API-нодах **одной арены**, если
их несколько. У разных арен (основная и `s2`) секреты должны быть
**разными**: в токене входа нет идентификатора арены, и с общим секретом один
токен открыл бы сессию на обеих (а лимит входов фактически удвоился бы).
`setup.sh` генерирует каждой арене свой секрет. Меняйте секрет через ротацию
с `JOIN_SECRET_PREVIOUS`, иначе старые токены станут недействительными.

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

- `GET /api/health` — `{"ok":true,...}`; статистика арены (`stats`) отдаётся
  только локальным/непроксированным запросам (без `X-Real-IP`/`X-Forwarded-For`
  с loopback), снаружи через Caddy/Cloudflare её нет;
- `GET /metrics` — Prometheus (players, snakes, food, tick p95/p99, bytes,
  drops, goroutines, memory); наружу через Caddy не публикуется (Caddy
  отвечает 404) — снимайте локально на VPS
  (`curl http://127.0.0.1:8080/metrics`);
- pprof включается флагом `-pprof-addr 127.0.0.1:6060` (не публикуйте наружу).

Пример scrape-конфига (если Prometheus стоит на том же VPS):

```yaml
scrape_configs:
  - job_name: leasy
    static_configs:
      - targets: ["127.0.0.1:8080"]
    metrics_path: /metrics
```
