-- Снимок цены позиции на момент добавления в корзину.
-- Checkout сравнивает его с текущей ценой: расхождение — 409 price-changed
-- (пользователь подтверждает новую цену повторным добавлением).
-- DEFAULT 0 только для существующих строк: такие корзины MVP-дев-баз
-- честно получат price-changed при checkout, новых строк со значением 0 нет.

BEGIN;
ALTER TABLE cart_items ADD COLUMN price_minor_at_add BIGINT NOT NULL DEFAULT 0;
COMMIT;
