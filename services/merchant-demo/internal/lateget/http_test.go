package lateget

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
)

func Test2HTTP(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := NewGate()
		defer g.Release()
		status := "NEW"
		calls := 0
		handler := g.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			w.Header().Add("X-Tag", "one")
			w.Header().Add("X-Tag", "two")
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(status))
		}))
		first := httptest.NewRecorder()
		done := make(chan struct{})
		go func() { defer close(done); handler.ServeHTTP(first, httptest.NewRequest("GET", "/order", nil)) }()
		synctest.Wait()
		select {
		case <-g.Ready():
		default:
			t.Fatal("нет сигнала Ready. Прочитай TODO 2")
		}
		if calls != 1 {
			t.Fatal("сначала нужно получить снимок у next")
		}
		select {
		case <-done:
			t.Fatal("GET завершился до Release")
		default:
		}
		if first.Body.Len() != 0 || len(first.Header()) > 0 || first.Code != 200 {
			t.Fatal("часть ответа попала в w до Release")
		}
		status = "CANCELLED"
		second := httptest.NewRecorder()
		handler.ServeHTTP(second, httptest.NewRequest("GET", "/order", nil))
		if second.Body.String() != status {
			t.Fatal("второй GET должен сразу видеть отмену")
		}
		g.Release()
		<-done
		if calls != 2 || first.Code != 202 || first.Body.String() != "NEW" {
			t.Fatalf("нужен исходный ответ 202 NEW. Получили %d %q, вызовов next %d", first.Code, first.Body.String(), calls)
		}
		tags := first.Result().Header.Values("X-Tag")
		if len(tags) != 2 || tags[0] != "one" || tags[1] != "two" {
			t.Fatal("сохрани все значения X-Tag")
		}
	})
}

func Test2Cancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := NewGate()
		defer g.Release()
		h := g.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("NEW")) }))
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		w := httptest.NewRecorder()
		done := make(chan struct{})
		go func() { defer close(done); h.ServeHTTP(w, httptest.NewRequestWithContext(ctx, "GET", "/", nil)) }()
		synctest.Wait()
		cancel()
		synctest.Wait()
		select {
		case <-done:
			if w.Body.Len() != 0 {
				t.Fatal("после отмены нельзя копировать тело ответа")
			}
		default:
			t.Fatal("запрос отменён, но обработчик завис")
		}
	})
}
