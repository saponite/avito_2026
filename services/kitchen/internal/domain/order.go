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

// CanMerchantTransition — разрешён ли переход статуса заведением.
// Заведение ведёт заказ по happy path и может отказаться от него
// (с причиной), пока не начало готовить; из терминальных статусов
// (DELIVERED, CANCELLED) переходов нет, COOKING уже не отменить.
func CanMerchantTransition(from, to OrderStatus) bool {
	switch from {
	case StatusNew:
		return to == StatusAccepted || to == StatusCancelled
	case StatusAccepted:
		return to == StatusCooking || to == StatusCancelled
	case StatusCooking:
		return to == StatusReady
	case StatusReady:
		return to == StatusDelivered
	case StatusDelivered, StatusCancelled:
		return false
	default:
		return false
	}
}

// Valid — статус входит в enum order_status (разбор query/body параметров).
func (s OrderStatus) Valid() bool {
	switch s {
	case StatusNew, StatusAccepted, StatusCooking,
		StatusReady, StatusDelivered, StatusCancelled:
		return true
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

// WebhookEventName — тип события заказа (enum webhook_event в БД).
type WebhookEventName string

const (
	// WebhookOrderCreated — заказ оформлен (создаётся на checkout).
	WebhookOrderCreated WebhookEventName = "ORDER_CREATED"
	// WebhookOrderStatusChanged — статус заказа изменился (включая отмену
	// пользователем и переходы самим заведением).
	WebhookOrderStatusChanged WebhookEventName = "ORDER_STATUS_CHANGED"
)

// WebhookEvent — событие заказа, доставляемое платформой в заведение
// (схема WebhookOrderEvent в openapi.yaml). EventID — идемпотентный ключ
// для получателя: доставка at-least-once, повторы обязаны игнорироваться.
type WebhookEvent struct {
	EventID    uuid.UUID        `json:"eventId"`
	Event      WebhookEventName `json:"event"`
	OccurredAt time.Time        `json:"occurredAt"`
	Order      Order            `json:"order"`
}
