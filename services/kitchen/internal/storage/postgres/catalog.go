package postgres

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"avito-kitchen/internal/domain"
)

// CatalogStore — запросы каталога (заведения и меню).
type CatalogStore struct {
	pool *pgxpool.Pool
}

func NewCatalogStore(pool *pgxpool.Pool) *CatalogStore {
	return &CatalogStore{pool: pool}
}

// Ping проверяет живость соединения с БД (healthcheck).
func (s *CatalogStore) Ping(ctx context.Context) error {
	return s.pool.Ping(ctx)
}

const merchantCols = `id, name, is_open`

func scanMerchant(row pgx.Row) (domain.Merchant, error) {
	var m domain.Merchant
	err := row.Scan(&m.ID, &m.Name, &m.IsOpen)
	return m, err
}

// ListMerchants возвращает заведения; onlyOpen=true — только открытые.
func (s *CatalogStore) ListMerchants(ctx context.Context, onlyOpen bool) ([]domain.Merchant, error) {
	q := fmt.Sprintf(`SELECT %s FROM merchants`, merchantCols)
	args := []any{}
	if onlyOpen {
		q += ` WHERE is_open = TRUE`
	}
	q += ` ORDER BY name`

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("list merchants: %w", err)
	}
	defer rows.Close()

	out := []domain.Merchant{}
	for rows.Next() {
		var m domain.Merchant
		if err := rows.Scan(&m.ID, &m.Name, &m.IsOpen); err != nil {
			return nil, fmt.Errorf("scan merchant: %w", err)
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// GetMerchant возвращает заведение по id.
func (s *CatalogStore) GetMerchant(ctx context.Context, id uuid.UUID) (domain.Merchant, error) {
	q := fmt.Sprintf(`SELECT %s FROM merchants WHERE id = $1`, merchantCols)
	m, err := scanMerchant(s.pool.QueryRow(ctx, q, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.Merchant{}, domain.ErrNotFound
	}
	return m, err
}

const menuItemCols = `id, merchant_id, name, description, category, price_minor, is_available`

func scanMenuItems(rows pgx.Rows) ([]domain.MenuItem, error) {
	out := []domain.MenuItem{}
	for rows.Next() {
		var mi domain.MenuItem
		if err := rows.Scan(&mi.ID, &mi.MerchantID, &mi.Name, &mi.Description, &mi.Category, &mi.PriceMinor, &mi.IsAvailable); err != nil {
			return nil, fmt.Errorf("scan menu item: %w", err)
		}
		out = append(out, mi)
	}
	return out, rows.Err()
}

// ListMenuItems возвращает неархивированные позиции меню заведения.
// Недоступные позиции включаются с is_available=false — клиент показывает
// их серыми (см. CJM пользователя).
func (s *CatalogStore) ListMenuItems(ctx context.Context, merchantID uuid.UUID) ([]domain.MenuItem, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT `+menuItemCols+`
		FROM menu_items
		WHERE merchant_id = $1 AND archived_at IS NULL
		ORDER BY category, name`, merchantID)
	if err != nil {
		return nil, fmt.Errorf("list menu items: %w", err)
	}
	defer rows.Close()
	return scanMenuItems(rows)
}

// SearchMenuItems ищет позиции по подстроке названия (ILIKE) по всем
// заведениям или одному. Подстановочные символы экранируются.
// Полнотекстовый GIN-индекс из миграции пригодится при морфологии —
// для MVP подстрочного поиска достаточно seq scan.
func (s *CatalogStore) SearchMenuItems(ctx context.Context, query string, merchantID *uuid.UUID, limit int) ([]domain.MenuItem, error) {
	pattern := "%" + escapeLike(query) + "%"

	q := `
		SELECT ` + menuItemCols + `
		FROM menu_items
		WHERE archived_at IS NULL AND name ILIKE $1`
	args := []any{pattern}

	if merchantID != nil {
		args = append(args, *merchantID)
		q += fmt.Sprintf(` AND merchant_id = $%d`, len(args))
	}
	args = append(args, limit)
	q += fmt.Sprintf(` ORDER BY name LIMIT $%d`, len(args))

	rows, err := s.pool.Query(ctx, q, args...)
	if err != nil {
		return nil, fmt.Errorf("search menu items: %w", err)
	}
	defer rows.Close()
	return scanMenuItems(rows)
}

// escapeLike экранирует LIKE-метасимволы, чтобы пользовательский
// запрос «50%» искал литеральные символы.
func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}
