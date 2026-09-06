-- Откат начальной схемы. Порядок обратный созданию.

BEGIN;

DROP TABLE IF EXISTS webhook_deliveries;
DROP TABLE IF EXISTS order_items;
DROP TABLE IF EXISTS orders;
DROP TABLE IF EXISTS cart_items;
DROP TABLE IF EXISTS carts;
DROP TABLE IF EXISTS menu_items;
DROP TABLE IF EXISTS merchants;
DROP TABLE IF EXISTS users;

DROP FUNCTION IF EXISTS set_updated_at();

DROP TYPE IF EXISTS webhook_event;
DROP TYPE IF EXISTS cart_status;
DROP TYPE IF EXISTS order_status;

COMMIT;
