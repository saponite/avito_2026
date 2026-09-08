// Package webhook — фоновый диспетчер доставки order-событий в заведения
// (push-канал платформы; см. README «Интеграция платформа ↔ заведение»).
//
// Источник — транзакционный outbox (webhook_deliveries): диспетчер опрашивает
// due-доставки, шлёт POST {callback_url}/webhooks/orders и фиксирует результат.
// Семантика at-least-once: 2xx отмечает доставку, ошибка — ретрай с
// экспоненциальным backoff; заведение обязано дедуплицировать по eventId.
// Недоставленный заказ не теряется — заведение подхватит его фолбэк-опросом.
package webhook

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"avito-kitchen/internal/storage/postgres"
)

// Config — параметры диспетчера (см. internal/config, префикс KITCHEN_WEBHOOK_).
type Config struct {
	PollInterval time.Duration // опрос outbox
	BatchSize    int           // доставок за один опрос
	Workers      int           // параллельных HTTP-доставок
	BackoffBase  time.Duration // шаг экспоненциального backoff
	BackoffMax   time.Duration // потолок backoff
	HTTPTimeout  time.Duration // таймаут одного вызова callback_url
}

// Dispatcher доставляет события из outbox. Безопасно запускать в нескольких
// экземплярах: доставка идемпотентна на стороне получателя, двойная попытка
// не ломает контракт (at-least-once).
type Dispatcher struct {
	store  *postgres.WebhookStore
	log    *slog.Logger
	client *http.Client
	cfg    Config
}

// NewDispatcher собирает диспетчер. Собственный http.Client с таймаутом —
// зависший получатель не должен блокировать воркеров дольше HTTPTimeout.
func NewDispatcher(store *postgres.WebhookStore, log *slog.Logger, cfg Config) *Dispatcher {
	return &Dispatcher{
		store:  store,
		log:    log,
		client: &http.Client{Timeout: cfg.HTTPTimeout},
		cfg:    cfg,
	}
}

// Run — блокирующий цикл до отмены ctx: опрос outbox по таймеру, батч
// доставок исполняется воркерами параллельно. Ошибки не фатальны —
// цикл продолжает работать, подробности в логе.
func (d *Dispatcher) Run(ctx context.Context) {
	ticker := time.NewTicker(d.cfg.PollInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			d.deliverBatch(ctx)
		}
	}
}

// deliverBatch забирает due-доставки и раздаёт их пулу воркеров.
func (d *Dispatcher) deliverBatch(ctx context.Context) {
	due, err := d.store.ListDue(ctx, d.cfg.BatchSize)
	if err != nil {
		if ctx.Err() == nil {
			d.log.Error("webhook: чтение outbox", "error", err)
		}
		return
	}
	if len(due) == 0 {
		return
	}

	jobs := make(chan postgres.DueDelivery)
	var wg sync.WaitGroup
	workers := min(d.cfg.Workers, len(due))
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for dv := range jobs {
				d.deliverOne(ctx, dv)
			}
		}()
	}

feed:
	for _, dv := range due {
		select {
		case jobs <- dv:
		case <-ctx.Done(): // остановка: недоставленные останутся в outbox
			break feed
		}
	}
	close(jobs)
	wg.Wait()
}

// deliverOne выполняет одну попытку доставки и фиксирует результат.
// Любой 2xx считается успехом; таймаут, сетевая ошибка и прочие коды —
// попытка не засчитана, повтор по backoff.
func (d *Dispatcher) deliverOne(ctx context.Context, dv postgres.DueDelivery) {
	payload, err := json.Marshal(dv.Event)
	if err != nil {
		// Неожиданно для доменного типа — повтор не поможет, логируем и выходим.
		d.log.Error("webhook: сериализация события", "error", err, "event_id", dv.Event.EventID)
		return
	}

	target := strings.TrimRight(dv.CallbackURL, "/") + "/webhooks/orders"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target, bytes.NewReader(payload))
	if err != nil {
		d.log.Error("webhook: сборка запроса", "error", err, "target", target)
		return
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := d.client.Do(req)
	if err != nil {
		d.scheduleRetry(ctx, dv, err)
		return
	}
	defer func() {
		if err := resp.Body.Close(); err != nil {
			d.log.Warn("webhook: закрытие тела ответа", "error", err)
		}
	}()
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		// Тело не дочитано — соединение не вернётся в пул, переживём.
		d.log.Warn("webhook: чтение тела ответа", "error", err)
	}

	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		d.scheduleRetry(ctx, dv, fmt.Errorf("HTTP %d от %s", resp.StatusCode, target))
		return
	}

	if err := d.store.MarkDelivered(ctx, dv.Event.EventID); err != nil {
		d.log.Warn("webhook: фиксация доставки", "error", err, "event_id", dv.Event.EventID)
		return
	}
	d.log.Info("webhook доставлен",
		"event_id", dv.Event.EventID,
		"event", string(dv.Event.Event),
		"order_id", dv.Event.Order.ID,
		"attempts", dv.Attempt+1,
	)
}

// scheduleRetry назначает следующую попытку по экспоненциальному backoff.
func (d *Dispatcher) scheduleRetry(ctx context.Context, dv postgres.DueDelivery, cause error) {
	delay := d.backoff(dv.Attempt + 1)
	if err := d.store.MarkFailed(ctx, dv.Event.EventID, time.Now().Add(delay), cause); err != nil {
		d.log.Error("webhook: фиксация неудачной попытки",
			"error", err, "event_id", dv.Event.EventID)
		return
	}
	d.log.Warn("webhook: доставка не удалась, повторю",
		"event_id", dv.Event.EventID,
		"order_id", dv.Event.Order.ID,
		"attempt", dv.Attempt+1,
		"retry_in", delay.String(),
		"error", cause,
	)
}

// backoff — задержка перед попыткой n (1-based): base * 2^(n-1), с потолком.
func (d *Dispatcher) backoff(attempt int) time.Duration {
	delay := d.cfg.BackoffBase
	for range attempt - 1 {
		delay *= 2
		if delay >= d.cfg.BackoffMax {
			return d.cfg.BackoffMax
		}
	}
	return min(delay, d.cfg.BackoffMax)
}
