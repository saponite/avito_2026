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
)

// Merchant — заведение в публичном каталоге.
type Merchant struct {
	ID     uuid.UUID `json:"id"`
	Name   string    `json:"name"`
	IsOpen bool      `json:"isOpen"`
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

// User — пользователь. В MVP создаётся лениво по X-User-Id,
// external_id — задел под авторизацию Авито.
type User struct {
	ID         uuid.UUID `json:"id"`
	ExternalID *string   `json:"-"`
	CreatedAt  time.Time `json:"-"`
}
