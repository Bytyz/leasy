# Server API and operations

## MODIFIED Requirements

### Requirement: API рекордов и ping

`GET /api/records` MUST возвращать топ-10 дневных рекордов (`name`, `score`, `kills`) и кэшироваться на 10 секунд: `public` без Origin и `private` с Origin. `GET /api/ping` MUST возвращать `{"ok":true,"protocolVersion":22}` с `Cache-Control: no-store`.

#### Scenario: Запрос рекордов

- **WHEN** клиент запрашивает `GET /api/records`
- **THEN** он получает до 10 записей дневного топа с именем, счётом и числом убийств и заголовком кэширования на 10 секунд

#### Scenario: Запрос ping

- **WHEN** клиент запрашивает `GET /api/ping`
- **THEN** сервер возвращает `ok`, версию протокола и запрещает кэширование ответа
