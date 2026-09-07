BEGIN;
ALTER TABLE cart_items DROP COLUMN price_minor_at_add;
COMMIT;
