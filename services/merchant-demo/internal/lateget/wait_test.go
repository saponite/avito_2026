package lateget

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
)

// synctest.Wait даёт горутине дойти до блокировки или завершиться.
// Это позволяет проверить паузу без time.Sleep и гонки с планировщиком.
func Test1Wait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := NewGate()
		defer g.Release()
		done := make(chan error, 1)
		go func() { done <- g.wait(t.Context()) }()
		synctest.Wait()
		select {
		case err := <-done:
			t.Fatalf("wait вернулся до Release: %v", err)
		default:
		}
		select {
		case _, ok := <-g.Ready():
			if ok {
				t.Fatal("канал ready нужно закрыть")
			}
		default:
			t.Fatal("тест не получил сигнал готовности")
		}
		g.Release()
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	})
}

func Test1Cancel(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		g := NewGate()
		defer g.Release()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() { done <- g.wait(ctx) }()
		synctest.Wait()
		cancel()
		synctest.Wait()
		select {
		case err := <-done:
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("при отмене ожидали context.Canceled, получили %v", err)
			}
		default:
			t.Fatal("отмена не освободила горутину")
		}
	})
}
