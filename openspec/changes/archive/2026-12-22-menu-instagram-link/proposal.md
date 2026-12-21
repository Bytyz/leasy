# Ссылка на Instagram в попапе поддержки

## Why

В попапе поддержки строка Instagram показывала заглушку `link_soon`, хотя профиль игры создан. Нужна рабочая ссылка на профиль.

- In scope: строка Instagram в попапе поддержки становится ссылкой на `https://www.instagram.com/leasyfun/`.
- Out of scope: остальные элементы поддержки.

## What Changes

**Попап поддержки**

- From: строка `Instagram: link_soon` без ссылки.
- To: ссылка `Instagram: @leasyfun`, открывающая `https://www.instagram.com/leasyfun/` в новой вкладке.
- Reason: игроки могут сразу перейти в Instagram-профиль игры.
- Impact: меняется только клиентский интерфейс и спецификация `client-interface`.
