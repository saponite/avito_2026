// OrderStore — оформление и жизненный цикл заказов пользователя.
package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"avito-kitchen/internal/domain"
)

// OrderStore работает поверх общего пула соединений.
type OrderStore struct {
	pool *pgxpool.Pool
}

// NewOrderStore собирает хранилище заказов.
func NewOrderStore(pool *pgxpool.Pool) *OrderStore {
	return &OrderStore{pool: pool}
}

// Checkout оформляет заказ из активной корзины — весь путь в одной
// транзакции (атомарность согласована с описанием checkout в openapi.yaml):
//
//  1. блокирует корзину (FOR UPDATE) — параллельный checkout того же
//     пользователя не увидит её дважды;
//  2. проверяет заведение (открыто) и позиции (доступны, цена не менялась
//     с добавления) — нарушение возвращает соответствующий 409;
//  3. создаёт заказ NEW со снимками позиций (order_items);
//  4. пишет запись вебхука ORDER_CREATED в транзакционный outbox —
//     диспетчер доставит событие заведению позже (at-least-once);
//  5. переводит корзину в SUBMITTED (частичный unique-индекс разрешает
//     следующую активную корзину).
func (s *OrderStore) Checkout(ctx context.Context, userID uuid.UUID) (domain.Order, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.Order{}, fmt.Errorf("begin: %w", err)
	}
	defer rollbackTx(ctx, tx)

	items, cartID, merchant, err := lockCartForCheckout(ctx, tx, userID)
	if err != nil {
		return domain.Order{}, err
	}

	order, err := createOrderTx(ctx, tx, userID, merchant, items)
	if err != nil {
		return domain.Order{}, err
	}

	if _, err := tx.Exec(ctx, `
		UPDATE carts SET status = 'SUBMITTED' WHERE id = $1`, cartID); err != nil {
		return domain.Order{}, fmt.Errorf("submit cart: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.Order{}, fmt.Errorf("commit: %w", err)
	}
	return order, nil
}

// lockCartForCheckout блокирует ACTIVE-корзину пользователя и валидирует
// заведение и позиции. Пустая корзина (или её отсутствие) — ErrCartEmpty.
func lockCartForCheckout(ctx context.Context, tx pgx.Tx, userID uuid.UUID) ([]domain.OrderItem, uuid.UUID, domain.Merchant, error) {
	var (
		cartID     uuid.UUID
		merchantID uuid.UUID
	)
	err := tx.QueryRow(ctx, `
		SELECT id, merchant_id
		FROM carts
		WHERE user_id = $1 AND status = 'ACTIVE'
		FOR UPDATE`, userID).Scan(&cartID, &merchantID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, uuid.Nil, domain.Merchant{}, domain.ErrCartEmpty
	}
	if err != nil {
		return nil, uuid.Nil, domain.Merchant{}, fmt.Errorf("lock cart: %w", err)
	}

	var merchant domain.Merchant
	err = tx.QueryRow(ctx, `
		SELECT id, name, is_open FROM merchants WHERE id = $1`, merchantID).
		Scan(&merchant.ID, &merchant.Name, &merchant.IsOpen)
	if err != nil {
		return nil, uuid.Nil, domain.Merchant{}, fmt.Errorf("load merchant: %w", err)
	}
	if !merchant.IsOpen {
		return nil, uuid.Nil, domain.Merchant{}, domain.ErrMerchantClosed
	}

	rows, err := tx.Query(ctx, `
		SELECT ci.menu_item_id, mi.name, mi.price_minor, ci.price_minor_at_add, ci.quantity, mi.is_available
		FROM cart_items ci
		JOIN menu_items mi ON mi.id = ci.menu_item_id
		WHERE ci.cart_id = $1
		ORDER BY mi.name`, cartID)
	if err != nil {
		return nil, uuid.Nil, domain.Merchant{}, fmt.Errorf("load cart items: %w", err)
	}
	defer rows.Close()

	items := []domain.OrderItem{}
	for rows.Next() {
		var (
			it         domain.OrderItem
			priceAtAdd int64
			available  bool
		)
		if err := rows.Scan(&it.MenuItemID, &it.Name, &it.PriceMinor, &priceAtAdd, &it.Quantity, &available); err != nil {
			return nil, uuid.Nil, domain.Merchant{}, fmt.Errorf("scan cart item: %w", err)
		}
		if !available {
			return nil, uuid.Nil, domain.Merchant{}, domain.ErrItemUnavailable
		}
		if it.PriceMinor != priceAtAdd {
			return nil, uuid.Nil, domain.Merchant{}, domain.ErrPriceChanged
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, uuid.Nil, domain.Merchant{}, fmt.Errorf("iterate cart items: %w", err)
	}
	if len(items) == 0 {
		return nil, uuid.Nil, domain.Merchant{}, domain.ErrCartEmpty
	}

	return items, cartID, merchant, nil
}

// createOrderTx вставляет заказ NEW, снимки позиций и outbox-запись вебхука.
func createOrderTx(ctx context.Context, tx pgx.Tx, userID uuid.UUID, merchant domain.Merchant, items []domain.OrderItem) (domain.Order, error) {
	var total int64
	for _, it := range items {
		total += it.PriceMinor * int64(it.Quantity)
	}

	order := domain.Order{
		Status:     domain.StatusNew,
		Merchant:   merchant,
		Items:      items,
		TotalMinor: total,
	}
	err := tx.QueryRow(ctx, `
		INSERT INTO orders (user_id, merchant_id, total_minor)
		VALUES ($1, $2, $3)
		RETURNING id, created_at, updated_at`,
		userID, merchant.ID, total).Scan(&order.ID, &order.CreatedAt, &order.UpdatedAt)
	if err != nil {
		return domain.Order{}, fmt.Errorf("insert order: %w", err)
	}

	// Копируем позиции партией: один round-trip на все снимки.
	batch := &pgx.Batch{}
	for _, it := range items {
		batch.Queue(`
			INSERT INTO order_items (order_id, menu_item_id, name_snapshot, price_minor_snapshot, quantity)
			VALUES ($1, $2, $3, $4, $5)`,
			order.ID, it.MenuItemID, it.Name, it.PriceMinor, it.Quantity)
	}
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		return domain.Order{}, fmt.Errorf("insert order items: %w", err)
	}

	// Транзакционный outbox: событие ORDER_CREATED для вебхук-диспетчера.
	if _, err := tx.Exec(ctx, `
		INSERT INTO webhook_deliveries (order_id, event)
		VALUES ($1, 'ORDER_CREATED')`, order.ID); err != nil {
		return domain.Order{}, fmt.Errorf("insert webhook delivery: %w", err)
	}

	return order, nil
}

// ListOrders возвращает заказы пользователя (новые сверху) с позициями.
func (s *OrderStore) ListOrders(ctx context.Context, userID uuid.UUID) ([]domain.Order, error) {
	orders := []domain.Order{}
	rows, err := s.pool.Query(ctx, `
		SELECT o.id, o.status, o.total_minor, o.cancel_reason,
		       o.created_at, o.updated_at,
		       m.id, m.name, m.is_open
		FROM orders o
		JOIN merchants m ON m.id = o.merchant_id
		WHERE o.user_id = $1
		ORDER BY o.created_at DESC`, userID)
	if err != nil {
		return nil, fmt.Errorf("list orders: %w", err)
	}
	defer rows.Close()

	ids := make([]uuid.UUID, 0, len(orders))
	for rows.Next() {
		var o domain.Order
		if err := scanOrderRow(rows, &o); err != nil {
			return nil, err
		}
		orders = append(orders, o)
		ids = append(ids, o.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate orders: %w", err)
	}

	if err := attachOrderItems(ctx, s.pool, orders, ids); err != nil {
		return nil, err
	}
	return orders, nil
}

// GetOrder возвращает заказ пользователя. Чужой заказ эквивалентен
// отсутствующему — без утечки факта существования.
func (s *OrderStore) GetOrder(ctx context.Context, userID, orderID uuid.UUID) (domain.Order, error) {
	return s.getOrder(ctx, "o.id = $1 AND o.user_id = $2", orderID, userID)
}

// CancelOrder отменяет заказ пользователем (до READY) с блокировкой строки:
// параллельная смена статуса заведением не потеряется. В той же транзакции
// пишет ORDER_STATUS_CHANGED в outbox — заведение узнаёт об отмене вебхуком.
func (s *OrderStore) CancelOrder(ctx context.Context, userID, orderID uuid.UUID) (domain.Order, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.Order{}, fmt.Errorf("begin: %w", err)
	}
	defer rollbackTx(ctx, tx)

	var status domain.OrderStatus
	err = tx.QueryRow(ctx, `
		SELECT status FROM orders
		WHERE id = $1 AND user_id = $2
		FOR UPDATE`, orderID, userID).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Order{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Order{}, fmt.Errorf("lock order: %w", err)
	}
	if !domain.CanUserCancel(status) {
		return domain.Order{}, domain.ErrInvalidTransition
	}

	if _, err := tx.Exec(ctx, `
		UPDATE orders SET status = 'CANCELLED' WHERE id = $1`, orderID); err != nil {
		return domain.Order{}, fmt.Errorf("cancel order: %w", err)
	}

	// Outbox: заведение узнаёт об отмене вебхуком ORDER_STATUS_CHANGED.
	if _, err := tx.Exec(ctx, `
		INSERT INTO webhook_deliveries (order_id, event)
		VALUES ($1, 'ORDER_STATUS_CHANGED')`, orderID); err != nil {
		return domain.Order{}, fmt.Errorf("insert webhook delivery: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.Order{}, fmt.Errorf("commit: %w", err)
	}
	return s.GetOrder(ctx, userID, orderID)
}

// ListMerchantOrders возвращает заказы заведения (новые сверху).
// status=nil — все статусы; фолбэк-канал Merchant API: опрос ?status=NEW
// подхватывает заказы, чей вебхук не дошёл. Индекс (merchant_id, status).
func (s *OrderStore) ListMerchantOrders(
	ctx context.Context,
	merchantID uuid.UUID,
	status *domain.OrderStatus,
	limit int,
) ([]domain.Order, error) {
	query := `
		SELECT o.id, o.status, o.total_minor, o.cancel_reason,
		       o.created_at, o.updated_at,
		       m.id, m.name, m.is_open
		FROM orders o
		JOIN merchants m ON m.id = o.merchant_id
		WHERE o.merchant_id = $1`
	args := []any{merchantID}
	if status != nil {
		args = append(args, *status)
		query += fmt.Sprintf(" AND o.status = $%d::order_status", len(args))
	}
	args = append(args, limit)
	query += fmt.Sprintf(" ORDER BY o.created_at DESC LIMIT $%d", len(args))

	rows, err := s.pool.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("list merchant orders: %w", err)
	}
	defer rows.Close()

	orders := []domain.Order{}
	ids := make([]uuid.UUID, 0, limit)
	for rows.Next() {
		var o domain.Order
		if err := scanOrderRow(rows, &o); err != nil {
			return nil, err
		}
		orders = append(orders, o)
		ids = append(ids, o.ID)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate merchant orders: %w", err)
	}

	if err := attachOrderItems(ctx, s.pool, orders, ids); err != nil {
		return nil, err
	}
	return orders, nil
}

// GetMerchantOrder возвращает заказ заведения. Чужой заказ эквивалентен
// отсутствующему — заведение не должно знать о чужих заказах.
func (s *OrderStore) GetMerchantOrder(ctx context.Context, merchantID, orderID uuid.UUID) (domain.Order, error) {
	return s.getOrder(ctx, "o.id = $1 AND o.merchant_id = $2", orderID, merchantID)
}

// getOrder читает заказ с данными заведения, ограничив выборку условием
// scopeSQL (владелец — пользователь или заведение). SQL условия —
// константы из кода, пользовательский ввод проходит только через args.
func (s *OrderStore) getOrder(ctx context.Context, scopeSQL string, args ...any) (domain.Order, error) {
	var o domain.Order
	err := s.pool.QueryRow(ctx, `
		SELECT o.id, o.status, o.total_minor, o.cancel_reason,
		       o.created_at, o.updated_at,
		       m.id, m.name, m.is_open
		FROM orders o
		JOIN merchants m ON m.id = o.merchant_id
		WHERE `+scopeSQL, args...).Scan(
		&o.ID, &o.Status, &o.TotalMinor, &o.CancelReason,
		&o.CreatedAt, &o.UpdatedAt,
		&o.Merchant.ID, &o.Merchant.Name, &o.Merchant.IsOpen)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Order{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Order{}, fmt.Errorf("get order: %w", err)
	}

	items, err := orderItemsByIDs(ctx, s.pool, []uuid.UUID{o.ID})
	if err != nil {
		return domain.Order{}, err
	}
	o.Items = items[o.ID]
	if o.Items == nil {
		o.Items = []domain.OrderItem{}
	}
	return o, nil
}

// ChangeOrderStatus применяет смену статуса заведением: блокирует строку
// заказа (гонка с отменой пользователем разрешается сериально), проверяет
// переход по доменной модели и пишет событие в outbox той же транзакцией.
// Каждый переход статуса (включая инициированный самим заведением) оставляет
// запись в истории событий — диспетчер доставит её на callback_url,
// получатель фильтрует повторы по eventId (at-least-once).
// cancelReason обязателен при переходе в CANCELLED (валидация — HTTP-слой).
func (s *OrderStore) ChangeOrderStatus(
	ctx context.Context,
	merchantID, orderID uuid.UUID,
	status domain.OrderStatus,
	cancelReason *string,
) (domain.Order, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.Order{}, fmt.Errorf("begin: %w", err)
	}
	defer rollbackTx(ctx, tx)

	var current domain.OrderStatus
	err = tx.QueryRow(ctx, `
		SELECT status FROM orders
		WHERE id = $1 AND merchant_id = $2
		FOR UPDATE`, orderID, merchantID).Scan(&current)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Order{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Order{}, fmt.Errorf("lock order: %w", err)
	}
	if !domain.CanMerchantTransition(current, status) {
		return domain.Order{}, domain.ErrInvalidTransition
	}

	// Строка уже заблокирована scoped-запросом выше — WHERE только по id.
	if _, err := tx.Exec(ctx, `
		UPDATE orders
		SET status = $2::order_status, cancel_reason = $3
		WHERE id = $1`, orderID, status, cancelReason); err != nil {
		return domain.Order{}, fmt.Errorf("change order status: %w", err)
	}

	if _, err := tx.Exec(ctx, `
		INSERT INTO webhook_deliveries (order_id, event)
		VALUES ($1, 'ORDER_STATUS_CHANGED')`, orderID); err != nil {
		return domain.Order{}, fmt.Errorf("insert webhook delivery: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.Order{}, fmt.Errorf("commit: %w", err)
	}
	return s.GetMerchantOrder(ctx, merchantID, orderID)
}

func scanOrderRow(row pgx.Row, o *domain.Order) error {
	return row.Scan(&o.ID, &o.Status, &o.TotalMinor, &o.CancelReason,
		&o.CreatedAt, &o.UpdatedAt,
		&o.Merchant.ID, &o.Merchant.Name, &o.Merchant.IsOpen)
}

// attachOrderItems дозаполняет позиции для списка заказов.
func attachOrderItems(ctx context.Context, q queryer, orders []domain.Order, ids []uuid.UUID) error {
	if len(ids) == 0 {
		return nil
	}
	byOrder, err := orderItemsByIDs(ctx, q, ids)
	if err != nil {
		return err
	}
	for i := range orders {
		orders[i].Items = byOrder[orders[i].ID]
		if orders[i].Items == nil {
			orders[i].Items = []domain.OrderItem{}
		}
	}
	return nil
}

// orderItemsByIDs возвращает позиции заказов одним запросом (WHERE = ANY).
func orderItemsByIDs(ctx context.Context, q queryer, ids []uuid.UUID) (map[uuid.UUID][]domain.OrderItem, error) {
	rows, err := q.Query(ctx, `
		SELECT order_id, menu_item_id, name_snapshot, price_minor_snapshot, quantity
		FROM order_items
		WHERE order_id = ANY($1)`, ids)
	if err != nil {
		return nil, fmt.Errorf("load order items: %w", err)
	}
	defer rows.Close()

	byOrder := make(map[uuid.UUID][]domain.OrderItem, len(ids))
	for rows.Next() {
		var (
			orderID uuid.UUID
			it      domain.OrderItem
		)
		if err := rows.Scan(&orderID, &it.MenuItemID, &it.Name, &it.PriceMinor, &it.Quantity); err != nil {
			return nil, fmt.Errorf("scan order item: %w", err)
		}
		byOrder[orderID] = append(byOrder[orderID], it)
	}
	return byOrder, rows.Err()
}

// queryer — минимум интерфейса пула/соединения, нужный чтению позиций.
type queryer interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}
