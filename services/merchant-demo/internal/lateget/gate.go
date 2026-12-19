package lateget

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
)

type Gate struct {
	ready, release chan struct{}
	used           atomic.Bool
	once           sync.Once
}

func NewGate() *Gate {
	return &Gate{ready: make(chan struct{}), release: make(chan struct{})}
}

// Ready закрывается, когда первый GET уже сформировал ответ.
func (g *Gate) Ready() <-chan struct{} { return g.ready }

// Release разрешает доставку. Повторный вызов безопасен.
func (g *Gate) Release() { g.once.Do(func() { close(g.release) }) }

func (g *Gate) wait(ctx context.Context) error {
	close(g.ready)

	select {
	case <-g.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Wrap выбирает первый GET. Остальные запросы идут напрямую.
func (g *Gate) Wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || !g.used.CompareAndSwap(false, true) {
			next.ServeHTTP(w, r)
			return
		}
		g.hold(w, r, next)
	})
}

func (g *Gate) hold(w http.ResponseWriter, r *http.Request, next http.Handler) {
	recorder := httptest.NewRecorder()
	next.ServeHTTP(recorder, r)
	if err := g.wait(r.Context()); err != nil {
		return
	}

	res := recorder.Result()
	defer res.Body.Close()
	for key, values := range res.Header {
		for _, value := range values {
			w.Header().Add(key, value)
		}
	}
	w.WriteHeader(res.StatusCode)
	_, _ = io.Copy(w, res.Body)
}
