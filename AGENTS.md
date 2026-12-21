# AGENTS.md

## OpenSpec

Проект ведётся по [OpenSpec](https://github.com/Fission-AI/OpenSpec).

- Текущее поведение системы описано в `openspec/specs/<capability>/spec.md`.
- Планируемые изменения поведения оформляются в `openspec/changes/<name>/`
  (`proposal.md`, `design.md` при необходимости, дельта-спецификации в `specs/`,
  `tasks.md`), затем применяются и архивируются.
- Перед изменением поведения прочитайте затронутые спецификации и обновите их
  вместе с кодом. Не оставляйте спецификации устаревшими.
- Все артефакты OpenSpec пишутся на русском языке. Структурные заголовки
  (`## Purpose`, `## Requirements`, `### Requirement:`, `#### Scenario:`)
  и ключевые слова (`MUST`, `SHALL`, `WHEN`, `THEN`, `AND`) остаются на
  английском.
- Требования описывают наблюдаемое поведение и контракт, а не внутреннюю
  реализацию. Байтовый формат протокола остаётся в `protocol/PROTOCOL.md`.
- Подключённые workflow-навыки лежат в `.agents/skills/openspec-*`.
- Проверка перед коммитом:

```bash
npx --yes @fission-ai/openspec@2.4.1 validate --all --strict --no-interactive
```

## Правила проекта

- Игровой интерфейс, сообщения об ошибках и тексты протокола — на английском;
  документация и общение — на русском.
- После изменения поведения или протокола обновляйте `README.md`,
  `protocol/PROTOCOL.md`, фикстуры (`UPDATE_FIXTURES=1 go test ./internal/game -run 'Fixtures|SharedConstants'`)
  и соответствующие спецификации.
- Пуш и деплой в production выполняются только по явной просьбе. Деплой идёт
  через push в `main` (`.github/workflows/deploy.yml`).
- Лимит игроков по умолчанию и на `s2` — 1000.
- Перед завершением задачи запускайте проверки:

```bash
cd server && go vet ./... && go test -race ./... && go build ./...
cd client && npm run build && npm test
```
