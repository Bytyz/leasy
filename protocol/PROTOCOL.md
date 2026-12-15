# Бинарный протокол LEasy Snake

Один WebSocket-фрейм = одно сообщение. Все числа little-endian.
Квантованные координаты — `uint16` в диапазоне `[-arenaRadius, +arenaRadius]`,
угол — `uint16` в диапазоне `[0, 2π)`.

Код-эталон: `server/internal/protocol/protocol.go` и `client/src/net/protocol.ts`.
При изменении формата обновляйте оба файла и этот документ.

## Клиент → сервер

### `0x01 Input` — 10 байт
| Поле | Тип | Смещение |
|---|---|---|
| type | u8 | 0 |
| seq | u32 | 1 |
| angle | f32 (радианы) | 5 |
| boost | u8 (0/1) | 9 |

Отправляется ~30 раз в секунду. Сервер применяет последний `seq` и возвращает
его в снапшоте как `ackSeq`.

### `0x02 Ping` — 9 байт
| Поле | Тип |
|---|---|
| type | u8 |
| clientTime | f64 (`performance.now()`) |

### `0x03 Respawn` — 2 байта
| Поле | Тип |
|---|---|
| type | u8 |
| skin | u8 |

### `0x04 Eat` — 5 байт
| Поле | Тип |
|---|---|
| type | u8 |
| foodId | u32 |

Отправляется клиентом в момент касания предсказанной головой видимой
еды. Сервер проверяет, что еда жива и находится не дальше
`радиус головы + радиус еды + 120` от авторитетной головы (допуск на
задержку ввода и предикцию), после чего начисляет массу.

## Сервер → клиент

### `0x81 Welcome`
```
u8  type
u32 playerId
u32 tick
u8  tickRate
u8  snapshotRate
u8  skin
str name                // u8 length + UTF-8
f32 arenaRadius
f32 startMass
f32 minBoostMass
f32 baseSpeed
f32 boostSpeed
f32 turnRate
f32 boostDrain
f32 radiusBase
f32 radiusScale
f32 spacingFactor
f32 segmentsPerMass
u16 baseSegments
u16 maxSegments
```

### `0x82 Snapshot`
```
u8  type
u32 tick
u32 ackSeq
u16 snakeCount
repeat snakeCount:
  u32 id
  u8  flags             // bit0 boost, bit1 self
  u8  skin
  f32 mass
  u16 headX
  u16 headY
  u16 angle
  str name
  u16 pointCount
  repeat pointCount:    // тело от шеи к хвосту; у своей змеи 0 точек
    u16 x
    u16 y
u16 foodAddCount
repeat foodAddCount:
  u32 id
  u16 x
  u16 y
  u8  color
  u8  kind             // 0 ambient, 1 boost crumb, 2 corpse chunk
  u16 value10          // масса × 10; задаёт визуальный размер
u16 foodRemoveCount
repeat foodRemoveCount:
  u32 id
```

Снапшот собирается индивидуально под игрока: только змеи и еда в радиусе
интереса. Еда передаётся дельтой: новые `foodAdds`, съеденные/вышедшие из
радиуса `foodRemoves`. Своя змея всегда присутствует с `pointCount = 0`,
клиент рисует её локальной предикцией.

### `0x83 Leaderboard`
```
u8  type
u8  count
repeat count:
  u32 id
  u32 score
  u16 x
  u16 y
  str name
```
Отправляется ~2 раза в секунду.

### `0x84 Death`
```
u8  type
u32 victimId
u32 killerId          // 0 = граница арены
u32 score
u32 bestScore         // личный рекорд после этой игры
u8  newRecord         // 1 = рекорд побит
str killerName        // пусто = граница арены
u8  rank              // лучшее место в топ-10 за забег, 0 = не попадал
```

### `0x85 Pong`
```
u8  type
f64 clientTime        // эхо из Ping
```

### `0x86 Error`
```
u8  type
u8  code              // 1 arena full, 2 bad token, 3 bad message
str message
```

## Важные договорённости

- Симуляция сервера — 30 Гц, снапшоты — 10 Гц (настраивается).
- Тело удалённой змеи передаётся не каждым сегментом, а 18–40 опорными
  точками в зависимости от дистанции; клиент интерполирует и достраивает
  толстую линию.
- Еда статична; позиция отправляется только при появлении в радиусе.
  `value10` позволяет клиенту рисовать мелкие крошки от буста и крупные
  куски после смерти.
- Столкновения на сервере считаются как расстояние от головы до капсулы
  каждого сегмента тела — это та же граница, которую клиент рисует толстым
  штрихом.
- Своя змея: клиент предсказывает движение, сервер присылает
  авторитетную голову и `ackSeq` для мягкой коррекции.
- Один WS-фрейм не должен содержать два сообщения. При переходе на
  WebTransport добавим `u16 length` перед сообщением.
