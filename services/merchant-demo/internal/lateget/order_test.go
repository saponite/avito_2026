package lateget

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func Test3Versions(t *testing.T) {
	current := Snapshot{"COOKING", 5}
	for _, test := range []struct{ incoming, want Snapshot }{
		{Snapshot{"ACCEPTED", 4}, current},
		{Snapshot{"OLD_COPY", 5}, current},
		{Snapshot{"READY", 8}, Snapshot{"READY", 8}},
	} {
		if got := apply(current, test.incoming); got != test.want {
			t.Errorf("было %v, пришло %v, получили %v, хотели %v", current, test.incoming, got, test.want)
		}
	}
}

// Локальный HTTP-сервер выдаёт старый снимок. Вебхук моделируем
// вызовом apply, как если бы обработчик уже прочитал его тело.
func Test3LateGET(t *testing.T) {
	g := NewGate()
	server := httptest.NewServer(g.Wrap(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(Snapshot{"NEW", 1})
	})))
	defer server.Close()
	defer g.Release()
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", server.URL+"/order", nil)
	if err != nil {
		t.Fatal(err)
	}
	result := make(chan Snapshot, 1)
	failure := make(chan error, 1)
	go func() {
		res, err := server.Client().Do(req)
		if err != nil {
			failure <- err
			return
		}
		defer res.Body.Close()
		var s Snapshot
		if err := json.NewDecoder(res.Body).Decode(&s); err != nil {
			failure <- err
			return
		}
		result <- s
	}()
	select {
	case <-g.Ready():
		t.Log("1. Ответ GET с версией 1 подготовлен")
	case <-result:
		t.Fatal("GET ушёл без паузы. Сначала пройди Test2")
	case err := <-failure:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal("не получили Ready")
	}
	cancelled := Snapshot{"CANCELLED", 2}
	local := apply(Snapshot{}, cancelled)
	t.Log("2. После уведомления об отмене", local)
	if local != cancelled {
		t.Fatal("первое уведомление нужно принять")
	}
	g.Release()
	select {
	case old := <-result:
		if old != (Snapshot{"NEW", 1}) {
			t.Fatalf("неожиданный ответ: %v", old)
		}
		local = apply(local, old)
		t.Log("3. После получения старого GET", local)
		if local != cancelled {
			t.Fatal("устаревший GET воскресил заказ. Проверь apply в order.go")
		}
	case err := <-failure:
		t.Fatal(err)
	case <-ctx.Done():
		t.Fatal("ответ не дошёл после Release")
	}
}
