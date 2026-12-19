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

// Дополнительная проверка после TestStart. В одном ответе пришли сразу
// два заказа. Один из них ресторан уже принял, про второй ещё не знает.
func TestPollBatch(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `[
			{"id":"42","status":"NEW","updatedAt":"2026-01-01T10:00:00Z"},
			{"id":"43","status":"NEW","updatedAt":"2026-01-01T10:00:00Z"}
		]`)
	}))
	defer server.Close()
	cafe := New(platform.NewClient(server.URL), slog.New(slog.NewTextHandler(io.Discard, nil)), time.Hour)
	ctx := t.Context()
	cafe.HandleWebhook(ctx, WebhookEvent{
		EventID: "accept-42", Event: "ORDER_STATUS_CHANGED",
		Order: platform.Order{ID: "42", Status: "ACCEPTED", UpdatedAt: "2026-01-01T10:00:01Z"},
	})
	cafe.PollNew(ctx)

	got := make(map[string]string)
	for _, order := range cafe.Orders() {
		got[order.ID] = order.Status
	}
	if got["42"] != "ACCEPTED" {
		t.Errorf("уже принятый заказ 42 стал %q", got["42"])
	}
	if got["43"] != "NEW" {
		t.Errorf("пропустили новый заказ 43, получили %q", got["43"])
	}
}
