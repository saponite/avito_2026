// Команда kitchen — сервис платформы «Авито.Кухня».
//
// Запуск: KITCHEN_POSTGRES_DSN=... kitchen
// Конфигурация — переменные окружения (см. internal/config).
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"avito-kitchen/internal/config"
	"avito-kitchen/internal/httpapi"
	"avito-kitchen/internal/storage/postgres"
)

func main() {
	if err := run(); err != nil {
		slog.Error("сервис завершился с ошибкой", "error", err)
		os.Exit(1)
	}
	slog.Info("сервис остановлен")
}

func run() error {
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}

	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(log)

	// Контекст процесса: отменяется по SIGINT/SIGTERM — с этого момента
	// начинается graceful shutdown.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	slog.Info("запуск kitchen", "addr", cfg.HTTPAddr, "max_conns", cfg.DBMaxConns)

	// Пул БД: до запросов не стартуем.
	pool, err := postgres.NewPool(ctx, cfg.PostgresDSN, cfg.DBMaxConns, cfg.DBConnectTimeout, log)
	if err != nil {
		return err
	}
	defer pool.Close()

	if err := postgres.Migrate(cfg.PostgresDSN); err != nil {
		return err
	}
	slog.Info("миграции применены")

	srv := &http.Server{
		Addr: cfg.HTTPAddr,
		Handler: httpapi.New(
			postgres.NewCatalogStore(pool),
			postgres.NewCartStore(pool),
			postgres.NewOrderStore(pool),
			postgres.NewMerchantStore(pool),
			log,
		).Handler(),
		// Таймауты защищают процесс от медленных/зависших клиентов
		// и не мешают конкурентности: параллельных запросов столько,
		// сколько открытых соединений (тысячи — не проблема для net/http).
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	// serveErr сигнализирует об ошибке до прихода сигнала остановки
	// (например, занятый порт).
	serveErr := make(chan error, 1)
	go func() {
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serveErr <- err
		}
	}()

	select {
	case err := <-serveErr:
		return err
	case <-ctx.Done():
	}

	// Graceful shutdown: прекращаем принимать новые соединения и ждём
	// завершения обрабатываемых запросов, но не дольше ShutdownTimeout.
	slog.Info("получен сигнал остановки, завершаю запросы", "timeout", cfg.ShutdownTimeout.String())
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		pool.Close()
		return err
	}

	// HTTP drained — можно освобождать соединения с БД.
	pool.Close()
	return nil
}
