// CartStore — операции с активной корзиной пользователя.
//
// Инварианты (см. migrations/000001_init.up.sql):
//   - не больше одной ACTIVE корзины на пользователя (частичный unique-индекс);
//   - корзина привязана к одному заведению (проверка на уровне приложения);
//   - корзина создаётся лениво при первом добавлении позиции.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"avito-kitchen/internal/domain"
)

// Код PostgreSQL «нарушение уникальности» (unique_violation).
const pgUniqueViolation = "23505"

// CartStore работает поверх общего пула соединений.
type CartStore struct {
	pool *pgxpool.Pool
}

// NewCartStore собирает хранилище корзин.
func NewCartStore(pool *pgxpool.Pool) *CartStore {
	return &CartStore{pool: pool}
}

// rollbackTx откатывает незавершённую транзакцию. Вызов после Commit
// возвращает pgx.ErrTxClosed — это норма, прочие ошибки фиксируем в логе.
func rollbackTx(ctx context.Context, tx pgx.Tx) {
	if err := tx.Rollback(ctx); err != nil && !errors.Is(err, pgx.ErrTxClosed) {
		slog.Warn("откат транзакции", "error", err)
	}
}

// AddItem добавляет позицию (или увеличивает количество) в активную корзину.
//
// В одной транзакции: лениво создаёт пользователя (X-User-Id из MVP —
// он же первичный ключ, external_id останется для авторизации Авито)
// и корзину при необходимости, проверяет позицию меню (существует,
// не архивирована, доступна) и принадлежность заведению.
// Конкурентное создание корзины тем же пользователем защищено частичным
// unique-индексом: при конфликте повторяем чтение и сверяем заведение.
func (s *CartStore) AddItem(ctx context.Context, userID, menuItemID uuid.UUID, quantity int) (domain.Cart, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return domain.Cart{}, fmt.Errorf("begin: %w", err)
	}
	defer rollbackTx(ctx, tx)

	// Ленивое создание пользователя: идемпотентно, без отдельного чтения.
	if _, err := tx.Exec(ctx,
		`INSERT INTO users (id) VALUES ($1) ON CONFLICT (id) DO NOTHING`, userID,
	); err != nil {
		return domain.Cart{}, fmt.Errorf("ensure user: %w", err)
	}

	var (
		itemMerchantID uuid.UUID
		itemPrice      int64
		available      bool
	)
	err = tx.QueryRow(ctx, `
		SELECT merchant_id, price_minor, is_available
		FROM menu_items
		WHERE id = $1 AND archived_at IS NULL`, menuItemID).
		Scan(&itemMerchantID, &itemPrice, &available)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Cart{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.Cart{}, fmt.Errorf("load menu item: %w", err)
	}
	if !available {
		return domain.Cart{}, domain.ErrItemUnavailable
	}

	cartID, err := getOrCreateActiveCart(ctx, tx, userID, itemMerchantID)
	if err != nil {
		return domain.Cart{}, err
	}

	// Повторное добавление той же позиции увеличивает количество
	// и обновляет снимок цены: пользователь увидел актуальную цену
	// в каталоге/корзине — повторное добавление подтверждает её.
	// Checkout сравнит снимок с текущей ценой (см. 000002_cart_price_snapshot).
	_, err = tx.Exec(ctx, `
		INSERT INTO cart_items (cart_id, menu_item_id, quantity, price_minor_at_add)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (cart_id, menu_item_id)
		DO UPDATE SET quantity = cart_items.quantity + EXCLUDED.quantity,
		              price_minor_at_add = EXCLUDED.price_minor_at_add`,
		cartID, menuItemID, quantity, itemPrice)
	if err != nil {
		return domain.Cart{}, fmt.Errorf("upsert cart item: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return domain.Cart{}, fmt.Errorf("commit: %w", err)
	}
	return s.GetCart(ctx, userID)
}

// GetCart возвращает активную корзину пользователя. Корзины нет —
// возвращается пустая (Merchant = nil, items = [], totalMinor = 0).
func (s *CartStore) GetCart(ctx context.Context, userID uuid.UUID) (domain.Cart, error) {
	cart := domain.Cart{Items: []domain.CartItem{}}

	var (
		cartID uuid.UUID
		m      domain.Merchant
	)
	err := s.pool.QueryRow(ctx, `
		SELECT c.id, m.id, m.name, m.is_open
		FROM carts c
		JOIN merchants m ON m.id = c.merchant_id
		WHERE c.user_id = $1 AND c.status = 'ACTIVE'`, userID).
		Scan(&cartID, &m.ID, &m.Name, &m.IsOpen)
	if errors.Is(err, pgx.ErrNoRows) {
		return cart, nil
	}
	if err != nil {
		return domain.Cart{}, fmt.Errorf("load cart: %w", err)
	}
	cart.Merchant = &m

	rows, err := s.pool.Query(ctx, `
		SELECT ci.id, ci.menu_item_id, mi.name, mi.price_minor, ci.quantity, mi.is_available
		FROM cart_items ci
		JOIN menu_items mi ON mi.id = ci.menu_item_id
		WHERE ci.cart_id = $1
		ORDER BY mi.name`, cartID)
	if err != nil {
		return domain.Cart{}, fmt.Errorf("load cart items: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var it domain.CartItem
		if err := rows.Scan(&it.ID, &it.MenuItemID, &it.Name, &it.PriceMinor, &it.Quantity, &it.IsAvailable); err != nil {
			return domain.Cart{}, fmt.Errorf("scan cart item: %w", err)
		}
		cart.Items = append(cart.Items, it)
	}
	if err := rows.Err(); err != nil {
		return domain.Cart{}, fmt.Errorf("iterate cart items: %w", err)
	}

	cart.TotalMinor = CartTotal(cart.Items)
	return cart, nil
}

// UpdateItem меняет количество позиции в активной корзине пользователя.
// Чужая позиция или позиция неактивной корзины эквивалентна отсутствию.
func (s *CartStore) UpdateItem(ctx context.Context, userID, cartItemID uuid.UUID, quantity int) (domain.Cart, error) {
	ct, err := s.pool.Exec(ctx, `
		UPDATE cart_items ci
		SET quantity = $3
		FROM carts c
		WHERE ci.id = $1
		  AND ci.cart_id = c.id
		  AND c.user_id = $2
		  AND c.status = 'ACTIVE'`, cartItemID, userID, quantity)
	if err != nil {
		return domain.Cart{}, fmt.Errorf("update cart item: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return domain.Cart{}, domain.ErrNotFound
	}
	return s.GetCart(ctx, userID)
}

// RemoveItem удаляет позицию; если корзина опустела — удаляет и её,
// чтобы GET /cart показывал пустую корзину (merchant = null).
func (s *CartStore) RemoveItem(ctx context.Context, userID, cartItemID uuid.UUID) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer rollbackTx(ctx, tx)

	var cartID uuid.UUID
	err = tx.QueryRow(ctx, `
		DELETE FROM cart_items ci
		USING carts c
		WHERE ci.id = $1
		  AND ci.cart_id = c.id
		  AND c.user_id = $2
		  AND c.status = 'ACTIVE'
		RETURNING ci.cart_id`, cartItemID, userID).Scan(&cartID)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.ErrNotFound
	}
	if err != nil {
		return fmt.Errorf("delete cart item: %w", err)
	}

	// Опустевшая корзина не нужна: позиции удалены каскадом не будут,
	// поэтому чистим явно (cart_items уже пуст).
	if _, err := tx.Exec(ctx, `
		DELETE FROM carts
		WHERE id = $1 AND NOT EXISTS (
			SELECT 1 FROM cart_items WHERE cart_id = $1
		)`, cartID); err != nil {
		return fmt.Errorf("delete empty cart: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit: %w", err)
	}
	return nil
}

// ClearCart удаляет активную корзину вместе с позициями (каскад).
// Идемпотентна: отсутствие корзины — тоже успех.
func (s *CartStore) ClearCart(ctx context.Context, userID uuid.UUID) error {
	if _, err := s.pool.Exec(ctx, `
		DELETE FROM carts WHERE user_id = $1 AND status = 'ACTIVE'`, userID); err != nil {
		return fmt.Errorf("clear cart: %w", err)
	}
	return nil
}

// getOrCreateActiveCart возвращает id ACTIVE-корзины пользователя,
// создавая её при первом добавлении. Гонка двух запросов одного
// пользователя разрешается уникальным индексом: проигравший перечитывает.
func getOrCreateActiveCart(ctx context.Context, tx pgx.Tx, userID, merchantID uuid.UUID) (uuid.UUID, error) {
	const attempts = 2
	for range attempts {
		var (
			cartID       uuid.UUID
			cartMerchant uuid.UUID
		)
		err := tx.QueryRow(ctx, `
			SELECT id, merchant_id
			FROM carts
			WHERE user_id = $1 AND status = 'ACTIVE'`, userID).
			Scan(&cartID, &cartMerchant)
		switch {
		case err == nil:
			if cartMerchant != merchantID {
				return uuid.Nil, domain.ErrMerchantMismatch
			}
			return cartID, nil
		case errors.Is(err, pgx.ErrNoRows):
			err = tx.QueryRow(ctx, `
				INSERT INTO carts (user_id, merchant_id)
				VALUES ($1, $2) RETURNING id`, userID, merchantID).Scan(&cartID)
			if err == nil {
				return cartID, nil
			}
			var pgErr *pgconn.PgError
			if errors.As(err, &pgErr) && pgErr.Code == pgUniqueViolation {
				continue // корзину создал конкурентный запрос — перечитываем
			}
			return uuid.Nil, fmt.Errorf("create cart: %w", err)
		default:
			return uuid.Nil, fmt.Errorf("load cart: %w", err)
		}
	}
	// Недостижимо при attempts > 1: вторая итерация либо находит корзину,
	// либо возвращает ошибку создания.
	return uuid.Nil, fmt.Errorf("create cart: %w", domain.ErrMerchantMismatch)
}

// CartTotal считает сумму корзины в минорных единицах.
// Вынесена в пакет для переиспользования тестами и checkout.
func CartTotal(items []domain.CartItem) int64 {
	var total int64
	for _, it := range items {
		total += it.PriceMinor * int64(it.Quantity)
	}
	return total
}
