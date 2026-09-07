// Модели заказа и его статусная модель.
//
// Переходы (см. docs/diagrams/order-flow.puml и комментарий в миграции):
//
//	NEW → ACCEPTED | CANCELLED
//	ACCEPTED → COOKING | CANCELLED
//	COOKING → READY | CANCELLED (только пользователем, до READY)
//	READY → DELIVERED
package domain

import (
	"time"

	"github.com/google/uuid"
)

// OrderStatus — статус заказа. Совпадает с enum order_status в БД.
type OrderStatus string

const (
	StatusNew       OrderStatus = "NEW"
	StatusAccepted  OrderStatus = "ACCEPTED"
	StatusCooking   OrderStatus = "COOKING"
	StatusReady     OrderStatus = "READY"
	StatusDelivered OrderStatus = "DELIVERED"
	StatusCancelled OrderStatus = "CANCELLED"
)

// CanUserCancel — может ли пользователь отменить заказ в этом статусе.
// Отмена доступна, пока заказ не готов и не отменён: заведение уже
// потратило ресурсы после READY, повторная отмена бессмысленна.
func CanUserCancel(s OrderStatus) bool {
	switch s {
	case StatusNew, StatusAccepted, StatusCooking:
		return true
	case StatusReady, StatusDelivered, StatusCancelled:
		return false
	default:
		return false
	}
}

// OrderItem — позиция заказа со снимком на момент оформления:
// смена меню/цен позже не влияет на уже созданный заказ.
type OrderItem struct {
	MenuItemID uuid.UUID `json:"menuItemId"`
	Name       string    `json:"name"`
	PriceMinor int64     `json:"priceMinor"`
	Quantity   int       `json:"quantity"`
}

// Order — заказ пользователя.
type Order struct {
	ID           uuid.UUID   `json:"id"`
	Status       OrderStatus `json:"status"`
	Merchant     Merchant    `json:"merchant"`
	Items        []OrderItem `json:"items"`
	TotalMinor   int64       `json:"totalMinor"`
	CancelReason *string     `json:"cancelReason"`
	CreatedAt    time.Time   `json:"createdAt"`
	UpdatedAt    time.Time   `json:"updatedAt"`
}
