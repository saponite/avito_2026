# Авито.Кухня — MVP платформы доставки еды

Тестовое задание [Авито для стажёров Backend (осень 2026)](./backend-trainee-assignment-autumn-2026.md):
проект и реализация API-сервиса, расширяющего основную площадку, — маркетплейс
доставки еды с закрытым API для заведений и публичным API для веб-клиента.

> **Статус репозитория:** этап «Архитектура» завершён (CJM, C4, ER-диаграммы,
> OpenAPI 3.1, SQL-миграции). **Реализация завершена**: сервис `kitchen`
> обслуживает **каталог** (заведения, меню, поиск), **корзину**
> (добавление/изменение/удаление позиций, конфликт заведений 409, ленивое
> создание пользователя по X-User-Id), **заказы** (checkout с проверками
> в одной транзакции, снимки цен, отмена до READY), **Merchant API**
> (профиль, CRUD меню с мягким удалением, заказы с валидацией переходов
> статусов), **Internal API** (регистрация заведений, идемпотентная по
> registration token) и **вебхук-диспетчер** (transactional outbox,
> at-least-once, экспоненциальный backoff). Демо-заведение `merchant-demo`
> интегрируется с платформой как реальный ресторан: регистрируется, публикует
> меню, принимает вебхуки (дедупликация по eventId), симулирует кухню и
> дублирует приём фолбэк-опросом. Запуск — одной командой через
> [Docker Compose](#запуск).

**Интерактивная диаграмма архитектуры (CloudArch):**
https://web.cloud-arch.ru/v/avito-kitchen-mvp — топология с тремя проигрываемыми
сценариями: заказ пользователя, онбординг заведения, отказ вебхука с фолбэком.

---

## Бизнес-контекст

* Заведения (рестораны/кафе/магазины) получают закрытый доступ к площадке и
  принимают заказы пользователей на доставку еды.
* Веб-клиент (только web, MVP) работает с публичным API. Авторизация
  пользователей **вне рамок MVP**: клиент передаёт `X-User-Id` (UUID), в
  продакшене заголовок заменяется токеном Авито без изменения схемы.
* В том же репозитории — демо-сервис заведения, запускаемый вместе с платформой
  через Docker Compose и интегрирующийся с ней как реальный ресторан.

## Архитектура (C4, Level 2)

![C4 Container](docs/diagrams/c4-l2.png)

Два сервиса + PostgreSQL:

| Компонент | Технология | Ответственность |
|---|---|---|
| **Public API** | Go | Каталог заведений и меню, поиск блюд, корзина, заказы, отслеживание и отмена (`/api/v1`, `X-User-Id`) |
| **Merchant API** | Go | Закрытый API заведений (`X-Api-Key`): CRUD меню, приём заказов, смена статусов; внутренний эндпоинт регистрации (`/internal/v1`, `X-Internal-Token`) |
| **Webhook Dispatcher** | Go | Фоновый воркер: транзакционный outbox, доставка order-событий в заведения, ретраи с экспоненциальным backoff, семантика at-least-once |
| **Kitchen DB** | PostgreSQL 16 | Единое хранилище платформы (8 таблиц, см. [Схема БД](#схема-бд)) |
| **Demo Merchant** | Go | Пример интеграции заведения: саморегистрация при старте, публикация seed-меню, идемпотентный приём вебхуков, симуляция кухни таймерами, мини-API наблюдаемости |

Почему монолит платформы: MVP проверяет продуктовую гипотезу, а не нагрузку;
домены (каталог / корзина / заказы / меню) живут в одном коде с чёткими
пакетными границами, что дёшево refactor'ится в сервисы при масштабировании.
Единственный асинхронный процесс — вебхук-диспетчер — уже выделен.

### Интеграция платформа ↔ заведение

![Порядок заказа](docs/diagrams/order-flow.png)

* **Основной канал — push:** платформа доставляет события заказа вебхуком на
  `callback_url` заведения. Доставка at-least-once с ретраями; заведение
  обрабатывает идемпотентно по `eventId`.
* **Фолбэк — pull:** заведение в любой момент подхватывает заказы опросом
  `GET /api/v1/merchant/orders?status=NEW` — заказ не теряется, даже если
  вебхуки не доходят.
* **Onboarding:** регистрация через `POST /internal/v1/merchants/register`
  идемпотентна по `registration_token` — рестарт демо-сервиса безопасен.

**Статусная модель заказа:**

```
NEW → ACCEPTED → COOKING → READY → DELIVERED
 │        │
 └────────┴──► CANCELLED (пользователь — до READY; заведение — до COOKING, с причиной)
```

Переходы валидируются на платформе; заведение не может, например, «доставить»
непринятый заказ.

## CJM

### Пользователь

![CJM пользователя](docs/diagrams/cjm-user.png)

Сценарий отвечает на вопрос «как человек находит товар и с какими трудностями
сталкивается»: поиск блюда по названию или выбор заведения из списка, меню по
категориям, недоступные позиции, конфликт корзины другого заведения (409),
смена цены/пропажа позиции в момент checkout (409 + повтор), отслеживание
статуса, отмена до READY, отмена заведением с причиной.

### Заведение

![CJM заведения](docs/diagrams/cjm-merchant.png)

Онбординг (регистрация → api_key → публикация меню → открытие), управление
меню (в т.ч. «блюдо закончилось» — позиция мгновенно уходит из выдачи), приём
заказа по вебхуку или фолбэк-опросом, исполнение (ACCEPTED → COOKING → READY →
DELIVERED) либо отмена с причиной до начала готовки.

## Схема БД

![ER-диаграмма](docs/diagrams/er.png)

Миграции: [`services/kitchen/migrations/`](services/kitchen/migrations/)
(формат golang-migrate, проверены прогоном up/down в PostgreSQL 16).

| Таблица | Назначение | Ключевые решения |
|---|---|---|
| `users` | Пользователи | `external_id` — задел под авторизацию Авито; в MVP создание лениво по `X-User-Id` |
| `merchants` | Заведения | `registration_token` UNIQUE — идемпотентный onboarding; `api_key` UNIQUE; `is_open` |
| `menu_items` | Позиции меню | Цена в минорных единицах (`price_minor BIGINT`); мягкое удаление (`archived_at`) — история заказов ссылается на позицию; GIN-индекс для поиска по названию |
| `carts` | Корзины | Одна ACTIVE корзина на пользователя (частичный уникальный индекс); привязана к одному заведению |
| `cart_items` | Состав корзины | `UNIQUE (cart_id, menu_item_id)` |
| `orders` | Заказы | `status` enum; `total_minor`; `cancel_reason`; индексы `(user_id, created_at)`, `(merchant_id, status)` |
| `order_items` | Состав заказа | Снимки `name_snapshot` / `price_minor_snapshot` — изменение меню не влияет на оформленные заказы |
| `webhook_deliveries` | Outbox вебхуков | Запись создаётся в транзакции заказа; диспетчер забирает due-доставки (`next_attempt_at`), ретраит с backoff |

Денежные величины везде — целые копейки (`BIGINT`), без float.

## API

Полная спецификация: [`docs/api/openapi.yaml`](docs/api/openapi.yaml)
(OpenAPI 3.1, lint Redocly — 0 ошибок; рендер: `npx @redocly/cli preview-docs docs/api/openapi.yaml`).

| Фасад | Auth | Методы |
|---|---|---|
| Public | `X-User-Id` | `GET /merchants`, `GET /merchants/{id}`, `GET /merchants/{id}/menu`, `GET /menu-items?q=`, `POST/GET/DELETE /cart`, `PATCH/DELETE /cart/items/{id}`, `POST /cart/checkout`, `GET /orders`, `GET /orders/{id}`, `POST /orders/{id}/cancel` |
| Merchant | `X-Api-Key` | `GET/PATCH /merchant/me`, `GET/POST /merchant/menu-items`, `PATCH/DELETE /merchant/menu-items/{id}`, `GET /merchant/orders?status=`, `GET /merchant/orders/{id}`, `POST /merchant/orders/{id}/status` |
| Internal | `X-Internal-Token` | `POST /internal/v1/merchants/register` |
| Webhook (платформа → заведение) | — (подпись — следующий шаг) | `POST {callback_url}/webhooks/orders` |

Ошибки — RFC 7807 (`application/problem+json`) с типизированными кодами:
`cart-merchant-mismatch`, `price-changed`, `item-unavailable`,
`merchant-closed`, `invalid-transition`.

## Принятые решения и упрощения

**Решения:**

1. **Webhook + polling вместо одного канала.** Push даёт низкую задержку,
   pull переживает недоступность заведения — вместе они дают дешёвую гарантию
   доставки без брокера сообщений (не нужен для MVP).
2. **Транзакционный outbox.** Запись о доставке создаётся в той же транзакции,
   что и заказ, — исключён сценарий «заказ есть, уведомления нет».
3. **Снимки позиций в заказе.** Заказ неизменяем после оформления.
4. **Минорные единицы.** Целочисленная арифметика вместо float.
5. **Идемпотентный onboarding по `registration_token`.** Демо-сервис
   рестартует без ручных действий.

**Осознанные упрощения (MVP):**

* Авторизация пользователей вне рамок задания — `X-User-Id` (задокументирована
  точка замены на авторизацию Авито).
* Вебхуки без подписи (HMAC) — в контракт заложен `eventId` для идемпотентности;
  подпись — первый кандидат на следующий шаг.
* Демо-сервис хранит состояние в памяти: границы сервисов видны, рестарт
  переживается re-sync'ом заказов с платформы.
* Нет пагинации курсором (только `limit`), нет геолокации и слотов доставки —
  вне MVP.

## Структура репозитория

```
├── backend-trainee-assignment-autumn-2026.md   # задание
├── README.md
├── Taskfile.yml                                # task lint / task format
├── docker-compose.yml                          # демо-стенд: PG + kitchen + merchant-demo
├── .golangci.yml                               # линтер: модуль kitchen (корневой)
├── redocly.yaml                                # конфиг линтера OpenAPI
├── docs/
│   ├── PLAN.md                                 # план проекта (промпт для ИИ-агента)
│   ├── api/openapi.yaml                        # OpenAPI 3.1
│   └── diagrams/                               # PlantUML + отрендеренные PNG
│       ├── cjm-user.puml / cjm-merchant.puml   # CJM пользователя и заведения
│       ├── c4-l2.puml                          # C4 Level 2 (контейнеры)
│       ├── order-flow.puml                     # sequence жизненного цикла заказа
│       └── er.puml                             # ER-диаграмма БД
└── services/
    ├── kitchen/                                # платформа: каталог, корзина, заказы,
    │   ├── Dockerfile                          # Merchant/Internal API, вебхук-диспетчер
    │   └── migrations/                         # SQL-миграции (golang-migrate, embed)
    └── merchant-demo/                          # демо-заведение (отдельный модуль,
        ├── Dockerfile                          # stdlib; свой .golangci.yml — см. ниже)
        └── .golangci.yml
```

Линтер: у каждого go-модуля свой конфиг — `services/merchant-demo/.golangci.yml`
повторяет корневой, но с `module-path: merchant-demo` (gofumpt требует module-path
строго своего модуля, иначе конфликтует с gci). `task lint` прогоняет оба модуля.

## Верификация артефактов (как проверялось)

* **PlantUML:** все 5 диаграмм синтаксически проверены и отрендерены
  (`plantuml -checkonly` + PNG-рендер; PNG приложены в `docs/diagrams/`).
* **OpenAPI:** `npx @redocly/cli lint docs/api/openapi.yaml` — 0 ошибок,
  0 предупреждений.
* **Миграции:** прогон `up → down → up` в PostgreSQL 16 (docker) + smoke-тест
  ограничений: FK, частичный уникальный индекс активной корзины, триггер
  `updated_at`.
* **Go-код:** `task lint` (golangci-lint v2.13.2, конфиги `.golangci.yml` для
  kitchen и `services/merchant-demo/.golangci.yml`, ~20 линтеров + форматтеры
  gofumpt/gci) — 0 проблем в обоих модулях; `go test ./...` — ok.
* **Интеграционный E2E** (оба сервиса, PostgreSQL 15): онбординг демо-заведения
  через Internal API с идемпотентной регистрацией; заказ пользователя →
  вебхук ORDER_CREATED → симуляция кухни до DELIVERED с вебхуками
  ORDER_STATUS_CHANGED на каждом шаге; отмена заказа пользователем — заведение
  останавливает кухню; недоступность заведения — ретраи вебхуков с backoff
  2s→4s→8s, после подъёма заказ доведён до DELIVERED re-sync'ом. Итог:
  12/12 доставок в outbox доставлены, 0 записей ERROR в логах обеих сервисов.
* **Docker Compose:** файл проверен структурно (парсер YAML, условия
  `depends_on: service_healthy`, общие переменные окружения); в среде
  разработки docker отсутствовал — прогон `docker compose up --build`
  выполняется на машине автора.

## Запуск

### Вариант 1: Docker Compose (всё сразу)

Поднимает PostgreSQL + платформу `kitchen` + демо-заведение `merchant-demo`,
связанное с платформой как реальный ресторан:

```bash
docker compose up --build

# Ждём, пока merchant-demo зарегистрируется и опубликует меню (~10 секунд),
# затем — привычный пользовательский сценарий:
curl -s localhost:8080/api/v1/merchants?open=true
curl -s "localhost:8080/api/v1/menu-items?q=пеппер"

# Заказ в демо-заведении (позиции из его seed-меню)
ITEM=$(curl -s "localhost:8080/api/v1/menu-items?q=пеппер" | jq -r '.[0].items[0].id')
curl -s -X POST localhost:8080/api/v1/cart/items -H 'X-User-Id: <uuid>' \
  -H 'Content-Type: application/json' -d "{\"menuItemId\": \"$ITEM\", \"quantity\": 1}"
ORDER=$(curl -s -X POST localhost:8080/api/v1/cart/checkout -H 'X-User-Id: <uuid>' | jq -r '.id')

# Дальше демо-заведение само ведёт заказ по вебхукам NEW → ACCEPTED →
# COOKING → READY → DELIVERED (симуляция кухни, шаг 3s). Наблюдаем:
curl -s localhost:8080/api/v1/orders/$ORDER -H 'X-User-Id: <uuid>'       # статус на платформе
curl -s localhost:8081/orders                                            # глазами заведения

# Устойчивость: остановите merchant-demo (docker compose stop merchant-demo),
# оформите заказ и поднимите обратно (start) — вебхуки ретраятся с backoff,
# а заведение догоняет пропущенное re-sync'ом заказов с платформы.
```

Логи: `docker compose logs -f kitchen merchant-demo`. Токен Internal API:
`KITCHEN_INTERNAL_TOKEN` (по умолчанию `dev-secret` — задайте свой через
переменную окружения).

### Вариант 2: локальный запуск

Сервис `kitchen` (каталог, корзина, заказы и Merchant API):

```bash
# PostgreSQL (локально; compose тоже поднимает такой же)
docker run -d --name kitchen-pg -e POSTGRES_USER=kitchen \
  -e POSTGRES_PASSWORD=kitchen -e POSTGRES_DB=kitchen -p 5432:5432 postgres:16-alpine

# Сервис: применит миграции автоматически и начнёт слушать :8080
cd services/kitchen
KITCHEN_POSTGRES_DSN="postgres://kitchen:kitchen@localhost:5432/kitchen?sslmode=disable" \
  go run ./cmd/kitchen
```

Демо-заведение `merchant-demo` (вторым терминалом; токен должен совпадать
с `KITCHEN_INTERNAL_TOKEN` платформы):

```bash
cd services/merchant-demo
DEMO_INTERNAL_TOKEN=dev-secret go run ./cmd/merchant-demo
# зарегистрируется на http://localhost:8080, опубликует seed-меню,
# откроется и начнёт принимать вебхуки на :8081
```

Примеры запросов (для обоих вариантов):

```bash
# Проверка
curl -s localhost:8080/healthz
curl -s localhost:8080/api/v1/merchants?open=true
curl -s "localhost:8080/api/v1/menu-items?q=пеппер"

# Корзина (идентификация пользователя — заголовок X-User-Id)
curl -s -X POST localhost:8080/api/v1/cart/items \
  -H 'X-User-Id: <uuid>' -H 'Content-Type: application/json' \
  -d '{"menuItemId": "<uuid>", "quantity": 2}'        # 201 + корзина
curl -s localhost:8080/api/v1/cart -H 'X-User-Id: <uuid>'
curl -s -X DELETE localhost:8080/api/v1/cart -H 'X-User-Id: <uuid>'   # 204

# Заказы: checkout создаёт заказ NEW (409 при изменении цены/закрытом
# заведении/недоступной позиции), дальше — список и отмена до READY
curl -s -X POST localhost:8080/api/v1/cart/checkout -H 'X-User-Id: <uuid>'   # 201
curl -s localhost:8080/api/v1/orders -H 'X-User-Id: <uuid>'
curl -s -X POST localhost:8080/api/v1/orders/<orderId>/cancel -H 'X-User-Id: <uuid>'

# Merchant API (закрытый, идентификация — заголовок X-Api-Key)
curl -s localhost:8080/api/v1/merchant/me -H 'X-Api-Key: <api_key>'
curl -s -X PATCH localhost:8080/api/v1/merchant/me -H 'X-Api-Key: <api_key>' \
  -H 'Content-Type: application/json' -d '{"isOpen": false}'          # закрыть заведение
curl -s -X POST localhost:8080/api/v1/merchant/menu-items -H 'X-Api-Key: <api_key>' \
  -H 'Content-Type: application/json' \
  -d '{"name": "Пепперони", "priceMinor": 45900}'                     # 201
curl -s -X PATCH localhost:8080/api/v1/merchant/menu-items/<menuItemId> \
  -H 'X-Api-Key: <api_key>' -H 'Content-Type: application/json' \
  -d '{"isAvailable": false}'                                          # «блюдо закончилось»
curl -s -X DELETE localhost:8080/api/v1/merchant/menu-items/<menuItemId> \
  -H 'X-Api-Key: <api_key>'                                            # 204, soft delete
curl -s "localhost:8080/api/v1/merchant/orders?status=NEW" -H 'X-Api-Key: <api_key>'
curl -s -X POST localhost:8080/api/v1/merchant/orders/<orderId>/status \
  -H 'X-Api-Key: <api_key>' -H 'Content-Type: application/json' \
  -d '{"status": "ACCEPTED"}'                                          # NEW→ACCEPTED

# Internal API (провижининг заведений; 401 без/с неверным X-Internal-Token)
curl -s -X POST localhost:8080/internal/v1/merchants/register \
  -H 'X-Internal-Token: dev-secret' -H 'Content-Type: application/json' \
  -d '{"name": "Моя Пиццерия", "registrationToken": "my-pizzeria-token",
       "callbackUrl": "http://localhost:9099"}'                        # 201 + apiKey
```

Конфигурация — переменные окружения (`internal/config`): `KITCHEN_HTTP_ADDR`
(по умолчанию `:8080`), `KITCHEN_POSTGRES_DSN`, `KITCHEN_DB_MAX_CONNS` (16),
`KITCHEN_SHUTDOWN_TIMEOUT` (30s), `KITCHEN_DB_CONNECT_TIMEOUT` (30s).
Internal API: `KITCHEN_INTERNAL_TOKEN` (пусто — внутренний API закрыт, любой
запрос получает 401). Вебхук-диспетчер: `KITCHEN_WEBHOOK_POLL_INTERVAL` (2s),
`KITCHEN_WEBHOOK_BATCH_SIZE` (20), `KITCHEN_WEBHOOK_WORKERS` (4),
`KITCHEN_WEBHOOK_BACKOFF_BASE` (5s), `KITCHEN_WEBHOOK_BACKOFF_MAX` (10m),
`KITCHEN_WEBHOOK_HTTP_TIMEOUT` (5s). Демо-заведение: `DEMO_PLATFORM_URL`,
`DEMO_INTERNAL_TOKEN`, `DEMO_REGISTRATION_TOKEN`, `DEMO_MERCHANT_NAME`,
`DEMO_HTTP_ADDR` (`:8081`), `DEMO_PUBLIC_CALLBACK_URL`, `DEMO_POLL_INTERVAL`
(3s), `DEMO_KITCHEN_STEP` (2s).

Устройство сервиса:

* **Graceful shutdown**: SIGINT/SIGTERM → перестаём принимать соединения →
  ждём завершения обрабатываемых запросов (дедлайн 30s) → закрываем пул БД.
* **Конкурентность**: `net/http` обслуживает каждое соединение в своей
  горутине; параллельные запросы делят пул pgx (16 соединений хватает на
  ~1000 RPS каталожных чтений; согласовано с `max_connections` PostgreSQL).
* Миграции встроены в бинарник (`embed`) и применяются при старте.
* Ошибки — RFC 7807, логи — `slog` (JSON).
