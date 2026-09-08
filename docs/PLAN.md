# План проекта (промпт, по которому работал ИИ-агент)

Задание рекомендует приложить промпт/план, по которому писался проект.
Ниже — план первого этапа («Архитектура»), согласованный с автором репозитория
перед созданием артефактов, и рамки следующего этапа (реализация).

---

## Контекст

Тестовое задание Avito (backend-trainee-assignment-autumn-2026.md):
спроектировать и реализовать MVP платформы «Авито.Кухня» — API для заведений
(закрытый доступ) и API для веб-клиента (без авторизации), демо-сервис
заведения в том же репозитории.

Этап 1 — **архитектура без кода**: интерактивная диаграмма в CloudArch +
артефакты в репозитории (CJM/C4/ER в PlantUML, OpenAPI 3.1, SQL-миграции,
README). Реализация сервисов на Go — этап 2.

## Архитектурные решения

**Сервисы (2):**

1. **Платформа «Авито.Кухня»** (`services/kitchen`, Go) — монолит с тремя
   фасадами API:
   * Public API (`/api/v1`, идентификация через `X-User-Id` — в будущем
     замена на авторизацию Авито);
   * Merchant API (`/api/v1/merchant`, закрытый, `X-Api-Key`);
   * Internal API (`/internal/v1`, `X-Internal-Token`) — провижининг заведений;
   * фоновый **webhook-диспетчер**: доставка событий о заказах с ретраями
     (at-least-once), транзакционный outbox.
2. **Демо-заведение** (`services/merchant-demo`, Go, отдельный процесс в
   Docker Compose):
   * регистрируется при старте через Internal API (идемпотентно по
     registration token), публикует seed-меню;
   * принимает вебхуки о заказах; фолбэк — polling `GET /merchant/orders?status=NEW`;
   * симулирует кухню таймерами (accept → cooking → ready → delivered);
   * мини-API наблюдаемости (`GET /orders`, `GET /healthz`).

**Интеграция платформа ↔ заведение:** push (webhook, ретраи, backoff) как
основной канал + pull (polling) как фолбэк; идемпотентность на стороне
заведения по `eventId`.

**БД:** PostgreSQL 16 у платформы; демо-сервис — in-memory состояние.

**Модель данных:** `users`, `merchants`, `menu_items` (soft delete, цены в
минорных единицах), `carts`/`cart_items` (одна активная корзина на
пользователя, одно заведение), `orders`/`order_items` (снимки цен),
`webhook_deliveries` (outbox).

**Статусная модель заказа:** `NEW → ACCEPTED → COOKING → READY → DELIVERED`;
`CANCELLED` (пользователем до READY, заведением до COOKING с причиной).

## Выполненные работы (этап 1)

1. **CloudArch-диаграмма** (MCP-инструмент по просьбе автора):
   https://web.cloud-arch.ru/v/avito-kitchen-mvp — узлы Web Client /
   Public API / Merchant API / Webhook Dispatcher / PostgreSQL / Demo
   Merchant; сценарии: user-order, merchant-onboarding, webhook-failure.
2. **PlantUML** (`docs/diagrams/`): CJM пользователя, CJM заведения,
   C4 Level 2, sequence жизненного цикла заказа, ER-диаграмма. Проверены
   рендером, PNG приложены.
3. **OpenAPI 3.1** (`docs/api/openapi.yaml`): public/merchant/internal
   фасады + контракт вебхука; RFC 7807; цены в minor units; Redocly lint —
   0 ошибок (`redocly.yaml` в репозитории).
4. **Миграции** (`services/kitchen/migrations/`): golang-migrate up/down,
   проверены прогоном в PostgreSQL 16 + smoke-тест ограничений.
5. **README** с описанием архитектуры, БД, API, решений и упрощений.

## Этап 2 (реализация) — рамки

* Go 1.22+, net/http (stdlib ServeMux), pgx v5, golang-migrate (библиотека).
* Spec-first кодогенерация серверных интерфейсов: oapi-codegen из
  `docs/api/openapi.yaml`.
* Структура: `services/kitchen` и `services/merchant-demo` — отдельные
  Go-модули + go.work; Dockerfile на мультистейдж-сборке.
* `docker-compose.yml`: postgres, kitchen (миграции при старте), merchant-demo.
* Линтер: golangci-lint с конфигом в репозитории; тесты критичных сценариев
  (checkout-конфликты, статусная машина, идемпотентность вебхуков).
* Makefile: `make up`, `make lint`, `make test`, `make api-gen`.

## Этап 2 (реализация) — итог

Реализовано полностью; отличия от рамок — осознанные:

* **Хендлеры вручную, без oapi-codegen**: контракт остался единственным
  источником (Redocly lint — 0 ошибок), а ручная реализация дала единообразный
  RFC 7807 и валидацию без прослойки кодогенерации.
* **Без go.work**: `merchant-demo` — независимый модуль на stdlib (ни одной
  зависимости); рабочее пространство не нужно. Taskfile вместо Makefile
  (`task lint` прогоняет оба модуля; у merchant-demo собственный
  `.golangci.yml` — gofumpt требует `module-path` строго своего модуля).
* **Тесты**: статусная модель заказа (переходы пользователя и заведения,
  13 кейсов), разбор запросов каталога (limit/query), конфликт корзины в
  PostgreSQL. Интеграционное поведение платформа↔демо проверено E2E-сценариями
  (заказ до DELIVERED по вебхукам, отмена, недоступность заведения с backoff
  и re-sync) — см. раздел «Верификация» в README.
* `docker compose up --build` поднимает стенд целиком: postgres → kitchen
  (миграции при старте, healthcheck) → merchant-demo (регистрация через
  Internal API, seed-меню, вебхуки).

## Верификация этапа 1

1. PlantUML: `-checkonly` + PNG-рендер всех диаграмм — без ошибок.
2. OpenAPI: `npx @redocly/cli lint` — 0 ошибок, 0 предупреждений.
3. Миграции: `up → down → up` в dockerized PostgreSQL 16; smoke-тест
   FK / частичного уникального индекса / триггера `updated_at`.
4. CloudArch: ссылка открывается, сценарии проигрываются.
