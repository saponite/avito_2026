// MerchantStore — профиль заведения и управление меню (Merchant API).
//
// Все операции ограничены заведением, идентифицированным по X-Api-Key
// (см. httpapi.withApiKey): чужая позиция меню эквивалентна отсутствующей.
package postgres

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"avito-kitchen/internal/domain"
)

// MerchantStore работает поверх общего пула соединений.
type MerchantStore struct {
	pool *pgxpool.Pool
}

// NewMerchantStore собирает хранилище заведения.
func NewMerchantStore(pool *pgxpool.Pool) *MerchantStore {
	return &MerchantStore{pool: pool}
}

// MenuItemParams — поля для создания позиции меню. Значения по умолчанию
// (description=”, category='Прочее', isAvailable=true) накладывает HTTP-слой.
type MenuItemParams struct {
	Name        string
	Description string
	Category    string
	PriceMinor  int64
	IsAvailable bool
}

// MenuItemPatch — частичное обновление позиции: nil — поле не трогаем.
type MenuItemPatch struct {
	Name        *string
	Description *string
	Category    *string
	PriceMinor  *int64
	IsAvailable *bool
}

// GetByAPIKey находит заведение по ключу Merchant API. Неизвестный ключ —
// ErrNotFound (HTTP-слой отвечает 401, а не 404: ключ — это credential,
// факт существования заведения наружу не раскрываем).
func (s *MerchantStore) GetByAPIKey(ctx context.Context, apiKey string) (domain.MerchantSelf, error) {
	var m domain.MerchantSelf
	err := s.pool.QueryRow(ctx, `
		SELECT id, name, is_open, callback_url, created_at
		FROM merchants
		WHERE api_key = $1`, apiKey).
		Scan(&m.ID, &m.Name, &m.IsOpen, &m.CallbackURL, &m.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.MerchantSelf{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.MerchantSelf{}, fmt.Errorf("get merchant by api key: %w", err)
	}
	return m, nil
}

// GetProfile возвращает профиль заведения по идентификатору.
func (s *MerchantStore) GetProfile(ctx context.Context, merchantID uuid.UUID) (domain.MerchantSelf, error) {
	var m domain.MerchantSelf
	err := s.pool.QueryRow(ctx, `
		SELECT id, name, is_open, callback_url, created_at
		FROM merchants
		WHERE id = $1`, merchantID).
		Scan(&m.ID, &m.Name, &m.IsOpen, &m.CallbackURL, &m.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.MerchantSelf{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.MerchantSelf{}, fmt.Errorf("get merchant profile: %w", err)
	}
	return m, nil
}

// UpdateProfile частично обновляет профиль. is_open=nil — не менять;
// callback.Set=false — не менять адрес, Set=true c Value=nil — отключить
// вебхуки. Триггер set_updated_at обновляет updated_at сам.
func (s *MerchantStore) UpdateProfile(
	ctx context.Context,
	merchantID uuid.UUID,
	isOpen *bool,
	callback domain.CallbackPatch,
) (domain.MerchantSelf, error) {
	var m domain.MerchantSelf
	err := s.pool.QueryRow(ctx, `
		UPDATE merchants SET
			is_open = COALESCE($2, is_open),
			callback_url = CASE WHEN $3 THEN $4 ELSE callback_url END
		WHERE id = $1
		RETURNING id, name, is_open, callback_url, created_at`,
		merchantID, isOpen, callback.Set, callback.Value).
		Scan(&m.ID, &m.Name, &m.IsOpen, &m.CallbackURL, &m.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.MerchantSelf{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.MerchantSelf{}, fmt.Errorf("update merchant profile: %w", err)
	}
	return m, nil
}

// ListMenuItems возвращает позиции меню заведения, включая архивированные
// (контракт Merchant API): активные первыми, внутри — по категории и названию.
func (s *MerchantStore) ListMenuItems(ctx context.Context, merchantID uuid.UUID) ([]domain.MerchantMenuItem, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, merchant_id, name, description, category,
		       price_minor, is_available, archived_at, created_at, updated_at
		FROM menu_items
		WHERE merchant_id = $1
		ORDER BY (archived_at IS NOT NULL), category, name`, merchantID)
	if err != nil {
		return nil, fmt.Errorf("list merchant menu items: %w", err)
	}
	defer rows.Close()

	items := []domain.MerchantMenuItem{}
	for rows.Next() {
		var it domain.MerchantMenuItem
		if err := scanMerchantMenuItem(rows, &it); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate merchant menu items: %w", err)
	}
	return items, nil
}

// CreateMenuItem вставляет позицию меню и возвращает её целиком.
func (s *MerchantStore) CreateMenuItem(
	ctx context.Context,
	merchantID uuid.UUID,
	p MenuItemParams,
) (domain.MerchantMenuItem, error) {
	var it domain.MerchantMenuItem
	err := s.pool.QueryRow(ctx, `
		INSERT INTO menu_items (merchant_id, name, description, category, price_minor, is_available)
		VALUES ($1, $2, $3, $4, $5, $6)
		RETURNING id, merchant_id, name, description, category,
		          price_minor, is_available, archived_at, created_at, updated_at`,
		merchantID, p.Name, p.Description, p.Category, p.PriceMinor, p.IsAvailable).
		Scan(&it.ID, &it.MerchantID, &it.Name, &it.Description, &it.Category,
			&it.PriceMinor, &it.IsAvailable, &it.ArchivedAt, &it.CreatedAt, &it.UpdatedAt)
	if err != nil {
		return domain.MerchantMenuItem{}, fmt.Errorf("create menu item: %w", err)
	}
	return it, nil
}

// UpdateMenuItem частично обновляет позицию (COALESCE: NULL — не менять).
// Архивированная позиция не редактируется — сначала верните её в строй.
func (s *MerchantStore) UpdateMenuItem(
	ctx context.Context,
	merchantID, menuItemID uuid.UUID,
	patch MenuItemPatch,
) (domain.MerchantMenuItem, error) {
	var it domain.MerchantMenuItem
	err := s.pool.QueryRow(ctx, `
		UPDATE menu_items SET
			name = COALESCE($3, name),
			description = COALESCE($4, description),
			category = COALESCE($5, category),
			price_minor = COALESCE($6, price_minor),
			is_available = COALESCE($7, is_available)
		WHERE id = $1 AND merchant_id = $2 AND archived_at IS NULL
		RETURNING id, merchant_id, name, description, category,
		          price_minor, is_available, archived_at, created_at, updated_at`,
		menuItemID, merchantID,
		patch.Name, patch.Description, patch.Category, patch.PriceMinor, patch.IsAvailable).
		Scan(&it.ID, &it.MerchantID, &it.Name, &it.Description, &it.Category,
			&it.PriceMinor, &it.IsAvailable, &it.ArchivedAt, &it.CreatedAt, &it.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return domain.MerchantMenuItem{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.MerchantMenuItem{}, fmt.Errorf("update menu item: %w", err)
	}
	return it, nil
}

// ArchiveMenuItem архивирует позицию (soft delete: archived_at = now()).
// Физического удаления нет — история заказов ссылается на позиции.
// Повторная архивация и чужая позиция — ErrNotFound.
func (s *MerchantStore) ArchiveMenuItem(ctx context.Context, merchantID, menuItemID uuid.UUID) error {
	ct, err := s.pool.Exec(ctx, `
		UPDATE menu_items SET archived_at = now()
		WHERE id = $1 AND merchant_id = $2 AND archived_at IS NULL`,
		menuItemID, merchantID)
	if err != nil {
		return fmt.Errorf("archive menu item: %w", err)
	}
	if ct.RowsAffected() == 0 {
		return domain.ErrNotFound
	}
	return nil
}

// scanMerchantMenuItem разбирает строку позиции меню заведения.
func scanMerchantMenuItem(row pgx.Row, it *domain.MerchantMenuItem) error {
	return row.Scan(
		&it.ID, &it.MerchantID, &it.Name, &it.Description, &it.Category,
		&it.PriceMinor, &it.IsAvailable, &it.ArchivedAt, &it.CreatedAt, &it.UpdatedAt)
}

// Register создаёт заведение по internal-запросу (см. httpapi.handleRegisterMerchant).
// Идемпотентна по registration_token: конкурентный или повторный вызов
// возвращает существующее заведение с его же api_key (Existed=true) —
// демо-сервис рестартует без побочных эффектов. Заведение создаётся
// закрытым (is_open=FALSE): открывает его само после публикации меню.
func (s *MerchantStore) Register(
	ctx context.Context,
	name, registrationToken string,
	callbackURL *string,
) (domain.MerchantRegistration, error) {
	apiKey, err := newAPIKey()
	if err != nil {
		return domain.MerchantRegistration{}, fmt.Errorf("generate api key: %w", err)
	}

	var reg domain.MerchantRegistration
	err = s.pool.QueryRow(ctx, `
		INSERT INTO merchants (name, registration_token, api_key, callback_url)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (registration_token) DO NOTHING
		RETURNING id, name, api_key`,
		name, registrationToken, apiKey, callbackURL).
		Scan(&reg.MerchantID, &reg.Name, &reg.APIKey)
	if errors.Is(err, pgx.ErrNoRows) {
		// Конфликт по токену — заведение уже зарегистрировано, отдаём его ключ.
		err = s.pool.QueryRow(ctx, `
			SELECT id, name, api_key
			FROM merchants
			WHERE registration_token = $1`, registrationToken).
			Scan(&reg.MerchantID, &reg.Name, &reg.APIKey)
		if err != nil {
			return domain.MerchantRegistration{}, fmt.Errorf("load registered merchant: %w", err)
		}
		reg.Existed = true
		return reg, nil
	}
	if err != nil {
		return domain.MerchantRegistration{}, fmt.Errorf("register merchant: %w", err)
	}
	return reg, nil
}

// newAPIKey генерирует ключ Merchant API — 32 hex-символа из crypto/rand.
func newAPIKey() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
