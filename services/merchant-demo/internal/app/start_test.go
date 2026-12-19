package app

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"merchant-demo/internal/platform"
)

// TestStart меняет только момент доставки одного и того же вебхука.
// Читай с вызова cafe.PollNew внизу. Сервер выполнит обработчик внутри этого вызова.
func TestStart(t *testing.T) {
	t.Run("normal", func(t *testing.T) { runOrder(t, false) })
	t.Run("late", func(t *testing.T) { runOrder(t, true) })
}

func runOrder(t *testing.T, late bool) {
	// Большой шаг исключает автоматический переход к готовке за время теста.
	// t.Context() отменяется в конце подтеста и останавливает симуляцию.
	cafe := New(nil, slog.New(slog.NewTextHandler(io.Discard, nil)), time.Hour)
	ctx := t.Context()

	// В реальном приложении main уже разобрал бы JSON из POST /webhooks/orders.
	deliverCancellation := func() {
		cafe.HandleWebhook(ctx, WebhookEvent{
			EventID: "cancel-42", Event: "ORDER_STATUS_CHANGED",
			Order: platform.Order{ID: "42", Status: "CANCELLED", UpdatedAt: "2026-01-01T10:00:01Z"},
		})
		t.Logf("Ресторан обработал вебхук. В памяти %s", statusOf42(cafe))
	}

	// Только платформа подменена локальным HTTP-сервером.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" || r.URL.Path != "/api/v1/merchant/orders" || r.URL.Query().Get("status") != "NEW" {
			t.Errorf("неожиданный запрос %s %s", r.Method, r.URL)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		snapshot := `[{"id":"42","status":"NEW","updatedAt":"2026-01-01T10:00:00Z"}]`
		t.Log("Платформа подготовила NEW для заказа 42. Ресторан ещё ждёт ответ.")
		if late {
			// В этом варианте вебхук успевает раньше уже подготовленного ответа.
			deliverCancellation()
		}
		w.Header().Set("Content-Type", "application/json")
		if _, err := io.WriteString(w, snapshot); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	cafe.client = platform.NewClient(server.URL)

	// Начни отсюда. PollNew вернётся, когда ответ будет получен и обработан.
	cafe.PollNew(ctx)
	t.Logf("Ресторан обработал ответ GET. В памяти %s", statusOf42(cafe))
	if !late {
		if got := statusOf42(cafe); got != "NEW" {
			t.Fatalf("первый опрос должен подхватить незнакомый заказ, получили %s", got)
		}
		deliverCancellation()
	}
	if got := statusOf42(cafe); got != "CANCELLED" {
		t.Fatalf("заказ 42 отменён. В памяти ресторана %s, ожидали CANCELLED", got)
	}
}

// Тест наблюдает то же представление заказа, что и GET /orders в merchant-demo.
func statusOf42(cafe *App) string {
	for _, order := range cafe.Orders() {
		if order.ID == "42" {
			return order.Status
		}
	}
	return "нет заказа"
}
