// WebhookStore — транзакционный outbox (таблица webhook_deliveries):
// чтение доставок, готовых к попытке, и фиксация результата.
//
// Записи создаются в транзакциях заказов (OrderStore.Checkout,
// CancelOrder, ChangeOrderStatus); диспетчер (internal/webhook) только
// читает и обновляет их. Семантика — at-least-once: delivered_at
// проставляется после 2xx от заведения, до этого доставка ретраится
// с экспоненциальным backoff.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"avito-kitchen/internal/domain"
)

// WebhookStore работает поверх общего пула соединений.
type WebhookStore struct {
	pool *pgxpool.Pool
}

// NewWebhookStore собирает хранилище доставок.
func NewWebhookStore(pool *pgxpool.Pool) *WebhookStore {
	return &WebhookStore{pool: pool}
}

// DueDelivery — доставка, готовая к очередной попытке: событие с полным
// заказом и адресом вебхуков заведения.
type DueDelivery struct {
	Event       domain.WebhookEvent
	CallbackURL string
	Attempt     int // число неудачных попыток до текущей
}

// ListDue возвращает доставки с наступившим next_attempt_at. Доставки
// заведений без callback_url (вебхуки отключены) не выбираются: они
// остаются в outbox и не теряются — заведение получает заказы фолбэк-опросом,
// а при включении вебхуков события доедут (at-least-once это позволяет).
func (s *WebhookStore) ListDue(ctx context.Context, limit int) ([]DueDelivery, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT wd.id, wd.event, wd.attempt_count, wd.created_at,
		       o.id, o.status, o.total_minor, o.cancel_reason,
		       o.created_at, o.updated_at,
		       m.id, m.name, m.is_open, m.callback_url
		FROM webhook_deliveries wd
		JOIN orders o    ON o.id = wd.order_id
		JOIN merchants m ON m.id = o.merchant_id
		WHERE wd.delivered_at IS NULL
		  AND wd.next_attempt_at <= now()
		  AND m.callback_url IS NOT NULL
		ORDER BY wd.next_attempt_at, wd.id
		LIMIT $1`, limit)
	if err != nil {
		return nil, fmt.Errorf("list due webhook deliveries: %w", err)
	}
	defer rows.Close()

	due := []DueDelivery{}
	ids := make([]uuid.UUID, 0, limit)
	for rows.Next() {
		var d DueDelivery
		if err := rows.Scan(
			&d.Event.EventID, &d.Event.Event, &d.Attempt, &d.Event.OccurredAt,
			&d.Event.Order.ID, &d.Event.Order.Status, &d.Event.Order.TotalMinor,
			&d.Event.Order.CancelReason,
			&d.Event.Order.CreatedAt, &d.Event.Order.UpdatedAt,
			&d.Event.Order.Merchant.ID, &d.Event.Order.Merchant.Name,
			&d.Event.Order.Merchant.IsOpen, &d.CallbackURL,
		); err != nil {
			return nil, fmt.Errorf("scan due webhook delivery: %w", err)
		}
		due = append(due, d)
		ids = append(ids, d.Event.Order.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate due webhook deliveries: %w", err)
	}

	// Позиции заказов — одним запросом на весь батч.
	byOrder, err := orderItemsByIDs(ctx, s.pool, ids)
	if err != nil {
		return nil, err
	}
	for i := range due {
		items := byOrder[due[i].Event.Order.ID]
		if items == nil {
			items = []domain.OrderItem{}
		}
		due[i].Event.Order.Items = items
	}
	return due, nil
}

// MarkDelivered фиксирует успешную доставку (2xx от заведения).
func (s *WebhookStore) MarkDelivered(ctx context.Context, deliveryID uuid.UUID) error {
	ct, err := s.pool.Exec(ctx, `
		UPDATE webhook_deliveries
		SET delivered_at = now(), last_error = NULL
		WHERE id = $1 AND delivered_at IS NULL`, deliveryID)
	if err != nil {
		return fmt.Errorf("mark webhook delivered: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return errors.New("webhook delivery already finalized")
	}
	return nil
}

// MarkFailed фиксирует неудачную попытку: увеличивает счётчик, назначает
// следующую по backoff и сохраняет причину (обрезанную — лог не безразмерный).
func (s *WebhookStore) MarkFailed(
	ctx context.Context,
	deliveryID uuid.UUID,
	nextAttemptAt time.Time,
	deliveryErr error,
) error {
	reason := deliveryErr.Error()
	if len(reason) > 500 {
		reason = reason[:500]
	}
	if _, err := s.pool.Exec(ctx, `
		UPDATE webhook_deliveries
		SET attempt_count = attempt_count + 1,
		    next_attempt_at = $2,
		    last_error = $3
		WHERE id = $1`, deliveryID, nextAttemptAt, reason); err != nil {
		return fmt.Errorf("mark webhook failed: %w", err)
	}
	return nil
}
