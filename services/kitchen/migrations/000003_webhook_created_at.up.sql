-- Момент создания записи outbox = момент события occurredAt в вебхуке.
-- Без него приходилось бы брать orders.updated_at, который к моменту
-- доставки уже сместился бы следующими переходами статуса.
ALTER TABLE webhook_deliveries ADD COLUMN created_at TIMESTAMPTZ NOT NULL DEFAULT now();
