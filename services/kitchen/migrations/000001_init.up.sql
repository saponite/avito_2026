-- Начальная схема БД платформы «Авито.Кухня».
-- Формат: golang-migrate (up/down). Целевая СУБД: PostgreSQL 16+.

BEGIN;

-- Деньги везде в минорных единицах (копейках), BIGINT — без float.

CREATE TYPE order_status AS ENUM ('NEW', 'ACCEPTED', 'COOKING', 'READY', 'DELIVERED', 'CANCELLED');
CREATE TYPE cart_status AS ENUM ('ACTIVE', 'SUBMITTED', 'ABANDONED');
CREATE TYPE webhook_event AS ENUM ('ORDER_CREATED', 'ORDER_STATUS_CHANGED');

-- updated_at поддерживается триггером.
CREATE FUNCTION set_updated_at() RETURNS trigger AS $$
BEGIN
    NEW.updated_at = now();
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

-- Пользователи. external_id — задел под авторизацию Авито:
-- в MVP пользователь создаётся лениво по X-User-Id (он же id).
CREATE TABLE users (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    external_id TEXT UNIQUE,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Заведения. registration_token — идемпотентный ключ onboarding'а:
-- повторная регистрация возвращает существующий api_key.
CREATE TABLE merchants (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    name               TEXT NOT NULL,
    registration_token TEXT NOT NULL UNIQUE,
    api_key            TEXT NOT NULL UNIQUE,
    callback_url       TEXT,
    is_open            BOOLEAN NOT NULL DEFAULT FALSE,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TRIGGER trg_merchants_updated_at
    BEFORE UPDATE ON merchants
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- Позиции меню. Удаление только мягкое (archived_at): история заказов
-- ссылается на позицию, а order_items хранит снимки на момент заказа.
CREATE TABLE menu_items (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    merchant_id  UUID NOT NULL REFERENCES merchants (id),
    name         TEXT NOT NULL,
    description  TEXT NOT NULL DEFAULT '',
    category     TEXT NOT NULL DEFAULT 'Прочее',
    price_minor  BIGINT NOT NULL CHECK (price_minor >= 0),
    is_available BOOLEAN NOT NULL DEFAULT TRUE,
    archived_at  TIMESTAMPTZ,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_menu_items_merchant ON menu_items (merchant_id) WHERE archived_at IS NULL;
CREATE INDEX idx_menu_items_search ON menu_items USING gin (to_tsvector('simple', name));

CREATE TRIGGER trg_menu_items_updated_at
    BEFORE UPDATE ON menu_items
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- Корзина: одна активная на пользователя, привязана к одному заведению.
CREATE TABLE carts (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     UUID NOT NULL REFERENCES users (id),
    merchant_id UUID NOT NULL REFERENCES merchants (id),
    status      cart_status NOT NULL DEFAULT 'ACTIVE',
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Частичный уникальный индекс: не больше одной ACTIVE корзины на пользователя.
CREATE UNIQUE INDEX uniq_carts_active_per_user
    ON carts (user_id) WHERE status = 'ACTIVE';

CREATE TRIGGER trg_carts_updated_at
    BEFORE UPDATE ON carts
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

CREATE TABLE cart_items (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    cart_id      UUID NOT NULL REFERENCES carts (id) ON DELETE CASCADE,
    menu_item_id UUID NOT NULL REFERENCES menu_items (id),
    quantity     INTEGER NOT NULL CHECK (quantity > 0),
    UNIQUE (cart_id, menu_item_id)
);

-- Заказы. Переходы статусов валидируются приложением:
-- NEW → ACCEPTED|CANCELLED, ACCEPTED → COOKING|CANCELLED,
-- COOKING → READY, READY → DELIVERED.
CREATE TABLE orders (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id       UUID NOT NULL REFERENCES users (id),
    merchant_id   UUID NOT NULL REFERENCES merchants (id),
    status        order_status NOT NULL DEFAULT 'NEW',
    total_minor   BIGINT NOT NULL CHECK (total_minor >= 0),
    cancel_reason TEXT,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_orders_user ON orders (user_id, created_at DESC);
CREATE INDEX idx_orders_merchant_status ON orders (merchant_id, status);

CREATE TRIGGER trg_orders_updated_at
    BEFORE UPDATE ON orders
    FOR EACH ROW EXECUTE FUNCTION set_updated_at();

-- Снимки позиций на момент оформления: смена меню не влияет на заказ.
CREATE TABLE order_items (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    order_id             UUID NOT NULL REFERENCES orders (id) ON DELETE CASCADE,
    menu_item_id         UUID NOT NULL REFERENCES menu_items (id),
    name_snapshot        TEXT NOT NULL,
    price_minor_snapshot BIGINT NOT NULL,
    quantity             INTEGER NOT NULL CHECK (quantity > 0)
);

CREATE INDEX idx_order_items_order ON order_items (order_id);

-- Транзакционный outbox вебхуков: запись создаётся в той же транзакции,
-- что и заказ; диспетчер забирает due-доставки и ретраит с backoff.
CREATE TABLE webhook_deliveries (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    order_id        UUID NOT NULL REFERENCES orders (id) ON DELETE CASCADE,
    event           webhook_event NOT NULL,
    attempt_count   INTEGER NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    delivered_at    TIMESTAMPTZ,
    last_error      TEXT
);

CREATE INDEX idx_webhook_deliveries_due
    ON webhook_deliveries (next_attempt_at) WHERE delivered_at IS NULL;

COMMIT;
