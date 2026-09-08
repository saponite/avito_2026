// Package domain — доменные модели платформы «Авито.Кухня».
// Слой не зависит ни от транспорта (HTTP), ни от хранилища (PostgreSQL).
package domain

import (
	"errors"
	"time"

	"github.com/google/uuid"
)

// Сентинел-ошибки хранилища: HTTP-слой маппит их в коды ответов,
// не зная деталей SQL.
var (
	// ErrNotFound — запрошенная сущность не существует.
	ErrNotFound = errors.New("not found")
	// ErrMerchantMismatch — в активной корзине уже есть позиции другого
	// заведения (409 cart-merchant-mismatch).
	ErrMerchantMismatch = errors.New("cart merchant mismatch")
	// ErrItemUnavailable — позиция меню недоступна или заархивирована
	// (409 item-unavailable).
	ErrItemUnavailable = errors.New("item unavailable")
	// ErrCartEmpty — checkout пустой корзины (409 cart-empty).
	ErrCartEmpty = errors.New("cart empty")
	// ErrPriceChanged — цена позиции изменилась с момента добавления
	// в корзину (409 price-changed).
	ErrPriceChanged = errors.New("price changed")
	// ErrMerchantClosed — заведение закрыто (409 merchant-closed).
	ErrMerchantClosed = errors.New("merchant closed")
	// ErrInvalidTransition — недопустимый переход статуса заказа
	// (409 invalid-transition).
	ErrInvalidTransition = errors.New("invalid status transition")
)

// Merchant — заведение в публичном каталоге.
type Merchant struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	IsOpen bool      `json:"isOpen"`
}

// MerchantSelf — профиль заведения для самого заведения (Merchant API).
// CallbackURL = nil — вебхуки отключены (callback_url NULL в БД).
type MerchantSelf struct {
	ID          uuid.UUID `json:"id"`
	Name        string    `json:"name"`
	IsOpen      bool      `json:"isOpen"`
	CallbackURL *string   `json:"callbackUrl"`
	CreatedAt   time.Time `json:"createdAt"`
}

// CallbackPatch — трёхзначное обновление callback_url в PATCH /merchant/me:
// Set=false — поле не присутствовало в запросе (не трогаем), Set=true с
// Value=nil — явный null (отключить вебхуки), Value≠nil — новый адрес.
type CallbackPatch struct {
	Set   bool
	Value *string
}

// MerchantRegistration — результат регистрации заведения (internal API).
// Existed=true — регистрация идемпотентно повторена, ключ выдан повторно.
type MerchantRegistration struct {
	MerchantID uuid.UUID `json:"merchantId"`
	APIKey     string    `json:"apiKey"`
	Name       string    `json:"name"`
	Existed    bool      `json:"existed"`
}

// MenuItem — позиция меню (публичное представление).
// Цена — в минорных единицах (копейках).
type MenuItem struct {
	ID          uuid.UUID `json:"id"`
	MerchantID  uuid.UUID `json:"merchantId"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Category    string    `json:"category"`
	PriceMinor  int64     `json:"priceMinor"`
	IsAvailable bool      `json:"isAvailable"`
}

// MenuCategory — категория меню с позициями (ответ GET /merchants/{id}/menu).
type MenuCategory struct {
	Category string     `json:"category"`
	Items    []MenuItem `json:"items"`
}

// MerchantMenuItem — позиция меню в представлении заведения: публичные поля
// плюс служебные (Created/Updated/ArchivedAt). Список заведению включает
// архивированные — Active-фильтрацию делает каталог, а не Merchant API.
type MerchantMenuItem struct {
	MenuItem
	CreatedAt  time.Time  `json:"createdAt"`
	UpdatedAt  time.Time  `json:"updatedAt"`
	ArchivedAt *time.Time `json:"archivedAt"`
}

// CartItem — позиция в корзине со снимком данных позиции меню.
// isAvailable — актуальная доступность: клиент предупреждает пользователя
// до checkout, если заведение выключило позицию после добавления.
type CartItem struct {
	ID          uuid.UUID `json:"id"`
	MenuItemID  uuid.UUID `json:"menuItemId"`
	Name        string    `json:"name"`
	PriceMinor  int64     `json:"priceMinor"`
	Quantity    int       `json:"quantity"`
	IsAvailable bool      `json:"isAvailable"`
}

// Cart — активная корзина пользователя. Merchant = nil, когда корзины нет
// или она пуста: поля items всегда не-nil (пустой массив, не null).
type Cart struct {
	Merchant   *Merchant  `json:"merchant"`
	Items      []CartItem `json:"items"`
	TotalMinor int64      `json:"totalMinor"`
}

// User — пользователь. В MVP создаётся лениво по X-User-Id,
// external_id — задел под авторизацию Авито.
type User struct {
	ID         uuid.UUID `json:"id"`
	ExternalID *string   `json:"-"`
	CreatedAt  time.Time `json:"-"`
}
