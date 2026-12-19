// Package app — поведение демо-заведения: состояние заказов в памяти,
// идемпотентный приём вебхуков (eventId), симуляция кухни таймерами
// (NEW → ACCEPTED → COOKING → READY → DELIVERED) и фолбэк-опрос новых
// заказов, если вебхук не дошёл.
package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"merchant-demo/internal/platform"
)

// WebhookEvent — тело POST /webhooks/orders (схема WebhookOrderEvent).
type WebhookEvent struct {
	EventID string         `json:"eventId"`
	Event   string         `json:"event"`
	Order   platform.Order `json:"order"`
}

// OrderView — заказ в API наблюдаемости GET /orders.
type OrderView struct {
	ID           string               `json:"id"`
	Status       string               `json:"status"`
	Items        []platform.OrderItem `json:"items"`
	TotalMinor   int64                `json:"totalMinor"`
	CancelReason *string              `json:"cancelReason"`
	ReceivedAt   time.Time            `json:"receivedAt"`
	UpdatedAt    time.Time            `json:"updatedAt"`
}

// App хранит состояние заведения. Все exported-методы потокобезопасны:
// вебхуки приходят конкурентно с опросом и симуляцией.
type App struct {
	client *platform.Client
	log    *slog.Logger
	step   time.Duration

	mu         sync.Mutex
	orders     map[string]*OrderView // известные заказы
	events     map[string]struct{}   // обработанные eventId (идемпотентность)
	simulating map[string]struct{}   // заказы с живой симуляцией кухни
}

// New собирает приложение; step — пауза между переходами статусов.
func New(client *platform.Client, log *slog.Logger, step time.Duration) *App {
	return &App{
		client:     client,
		log:        log,
		step:       step,
		orders:     make(map[string]*OrderView),
		events:     make(map[string]struct{}),
		simulating: make(map[string]struct{}),
	}
}

// HandleWebhook применяет событие платформы. Возвращает false, если событие
// уже обработано (дубликат доставки — норма at-least-once).
func (a *App) HandleWebhook(ctx context.Context, ev WebhookEvent) bool {
	a.mu.Lock()
	if _, done := a.events[ev.EventID]; done {
		a.mu.Unlock()
		return false
	}
	a.events[ev.EventID] = struct{}{}
	status := ev.Order.Status
	id := ev.Order.ID
	a.applyOrderLocked(&ev.Order)
	startSim := a.shouldSimulateLocked(id, status)
	a.mu.Unlock()

	a.log.Info("вебхук", "event", ev.Event, "order_id", id, "status", status)
	if startSim {
		a.simulate(ctx, id, status)
	}
	return true
}

// PollNew — фолбэк-канал: подхватывает NEW-заказы, чей вебхук не доставлен.
func (a *App) PollNew(ctx context.Context) {
	orders, err := a.client.ListOrders("NEW")
	if err != nil {
		a.log.Warn("фолбэк-опрос новых заказов", "error", err)
		return
	}

	for i := range orders {
		o := orders[i]
		a.mu.Lock()
		_, known := a.orders[o.ID] // known — известен. known сохраняет информацию о том, был ли заказ известен до обновления состояния
		if known {
			a.mu.Unlock()
			continue
		}

		a.applyOrderLocked(&o)
		startSim := a.shouldSimulateLocked(o.ID, o.Status)
		a.mu.Unlock()

		if startSim {
			a.log.Info("заказ подхвачен фолбэк-опросом", "order_id", o.ID)
			a.simulate(ctx, o.ID, o.Status)
		}
	}
}

// Resync перестраивает состояние после рестарта: подтягивает все заказы
// платформы и возобновляет симуляцию недостроенных.
func (a *App) Resync(ctx context.Context) {
	orders, err := a.client.ListOrders("")
	if err != nil {
		a.log.Error("re-sync заказов", "error", err)
		return
	}
	for i := range orders {
		o := orders[i]
		a.mu.Lock()
		a.applyOrderLocked(&o)
		startSim := a.shouldSimulateLocked(o.ID, o.Status)
		a.mu.Unlock()
		if startSim {
			a.log.Info("re-sync: возобновляю симуляцию", "order_id", o.ID, "status", o.Status)
			a.simulate(ctx, o.ID, o.Status)
		}
	}
}

// Orders — снапшот состояния для наблюдаемости (новые сверху).
func (a *App) Orders() []OrderView {
	a.mu.Lock()
	defer a.mu.Unlock()
	views := make([]OrderView, 0, len(a.orders))
	for _, o := range a.orders {
		views = append(views, *o)
	}
	// Без сортировки по времени (время строкой из API) — порядок неважен.
	return views
}

// applyOrderLocked обновляет/создаёт состояние заказа. Вызывается под a.mu.
func (a *App) applyOrderLocked(o *platform.Order) {
	now := time.Now()
	view, ok := a.orders[o.ID]
	if !ok {
		view = &OrderView{ID: o.ID, ReceivedAt: now}
		a.orders[o.ID] = view
	}
	view.Status = o.Status
	view.Items = o.Items
	if view.Items == nil {
		view.Items = []platform.OrderItem{}
	}
	view.TotalMinor = o.TotalMinor
	view.CancelReason = o.CancelReason
	view.UpdatedAt = now
}

// shouldSimulateLocked решает, запускать ли кухню по событию: статус ещё
// не терминальный и симуляция этого заказа не выполняется.
func (a *App) shouldSimulateLocked(orderID, status string) bool {
	if _, running := a.simulating[orderID]; running {
		return false
	}
	return shouldSimulate(status)
}

// shouldSimulate — статус в незавершённой части жизненного цикла.
func shouldSimulate(status string) bool {
	switch status {
	case "NEW", "ACCEPTED", "COOKING", "READY":
		return true
	default:
		return false
	}
}

// nextStatus — следующий шаг кухни по happy path.
func nextStatus(status string) (string, bool) {
	switch status {
	case "NEW":
		return "ACCEPTED", true
	case "ACCEPTED":
		return "COOKING", true
	case "COOKING":
		return "READY", true
	case "READY":
		return "DELIVERED", true
	default:
		return "", false
	}
}

// simulate ведёт заказ до DELIVERED: шаг → переход → шаг. Останавливается
// при отмене заказа (пользователем) или ошибке платформы; повторный вызов
// для того же заказа игнорируется, пока симуляция жива.
func (a *App) simulate(ctx context.Context, orderID, from string) {
	a.mu.Lock()
	if _, running := a.simulating[orderID]; running {
		a.mu.Unlock()
		return
	}
	a.simulating[orderID] = struct{}{}
	a.mu.Unlock()

	go func() {
		defer func() {
			a.mu.Lock()
			delete(a.simulating, orderID)
			a.mu.Unlock()
		}()

		status := from
		for {
			if _, ok := nextStatus(status); !ok {
				return // терминальный статус — кухня закончила
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(a.step):
			}

			a.mu.Lock()
			current := a.orders[orderID]
			if current != nil {
				status = current.Status // актуальный статус (мог отменить)
			}
			a.mu.Unlock()
			if status == "CANCELLED" {
				a.log.Info("заказ отменён — кухня останавливается", "order_id", orderID)
				return
			}
			next, ok := nextStatus(status)
			if !ok {
				return
			}

			order, err := a.client.ChangeOrderStatus(orderID, next, "")
			if err != nil {
				var apiErr *platform.APIError
				if errors.As(err, &apiErr) && apiErr.Status == http.StatusConflict {
					// Заказ ушёл вперёд или отменён без нашего ведома —
					// следующий опрос/вебхук выровняет состояние.
					a.log.Warn("переход отклонён платформой", "order_id", orderID,
						"status", next, "error", err)
					return
				}
				a.log.Error("смена статуса", "order_id", orderID, "error", err)
				return
			}

			a.mu.Lock()
			a.applyOrderLocked(&order)
			a.mu.Unlock()
			status = order.Status
			a.log.Info("кухня: статус изменён", "order_id", orderID, "status", status)
		}
	}()
}
