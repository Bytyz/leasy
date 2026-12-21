# Ссылка на YouTube в попапе поддержки

## Why

В попапе поддержки строка YouTube показывала заглушку `link_soon`, хотя канал уже создан. Нужна рабочая ссылка на канал.

- In scope: строка YouTube в попапе поддержки становится ссылкой на `https://www.youtube.com/@LeasyFun`.
- Out of scope: Instagram и остальные элементы поддержки.

## What Changes

**Попап поддержки**

- From: строка `YouTube: link_soon` без ссылки.
- To: ссылка `YouTube: @LeasyFun`, открывающая `https://www.youtube.com/@LeasyFun` в новой вкладке.
- Reason: игроки могут сразу перейти на YouTube-канал игры.
- Impact: меняется только клиентский интерфейс и спецификация `client-interface`.
