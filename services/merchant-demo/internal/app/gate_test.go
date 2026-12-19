package app

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"merchant-demo/internal/lateget"
	"merchant-demo/internal/platform"
)

// TestWithGate повторяет late из TestStart. Теперь обработчик платформы
// ничего не знает о вебхуке. Порядок задаёт тест с помощью твоего Gate.
func TestWithGate(t *testing.T) {
	g := lateget.NewGate()
	platformHandler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `[{"id":"42","status":"NEW","updatedAt":"2026-01-01T10:00:00Z"}]`)
	})
	server := httptest.NewServer(g.Wrap(platformHandler))
	defer server.Close()
	defer g.Release()

	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	cafe := New(platform.NewClient(server.URL), slog.New(slog.NewTextHandler(io.Discard, nil)), time.Hour)
	done := make(chan struct{})
	go func() {
		defer close(done)
		cafe.PollNew(ctx)
	}()

	// Шаг 1. Ждём, пока ответ будет готов, но ещё не попадёт клиенту.
	select {
	case <-g.Ready():
		t.Log("1. Ответ NEW подготовлен и задержан")
	case <-done:
		t.Fatal("опрос уже закончился. Проверь hold в internal/lateget/gate.go")
	case <-ctx.Done():
		t.Fatal("нет сигнала Ready. Проверь wait и hold")
	}
	if got := len(cafe.Orders()); got != 0 {
		t.Fatal("до разрешения теста ресторан уже получил ответ")
	}

	// Шаг 2. Пока GET не вернулся, ресторан получает отмену.
	cafe.HandleWebhook(ctx, WebhookEvent{
		EventID: "cancel-42", Event: "ORDER_STATUS_CHANGED",
		Order: platform.Order{ID: "42", Status: "CANCELLED", UpdatedAt: "2026-01-01T10:00:01Z"},
	})
	if got := statusOf42(cafe); got != "CANCELLED" {
		t.Fatalf("после вебхука получили %s", got)
	}
	t.Log("2. В памяти ресторана CANCELLED")

	// Шаг 3. Разрешаем доставить сохранённый ответ. Ждём конца PollNew.
	g.Release()
	select {
	case <-done:
	case <-ctx.Done():
		t.Fatal("после Release опрос не закончился")
	}
	got := statusOf42(cafe)
	t.Logf("3. После ответа GET в памяти ресторана %s", got)
	if got != "CANCELLED" {
		t.Fatal("паузу воспроизвели. Теперь проверь, что PollNew делает с известным заказом")
	}
}
