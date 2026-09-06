// Package postgres — хранилище платформы поверх PostgreSQL (pgx v5).
package postgres

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"time"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres" // драйвер БД для миграций
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/jackc/pgx/v5/pgxpool"

	"avito-kitchen/migrations"
)

// NewPool создаёт пул соединений и ждёт доступности БД не дольше connectTimeout
// (при запуске docker compose PostgreSQL может подниматься дольше старта сервиса).
func NewPool(ctx context.Context, dsn string, maxConns int32, connectTimeout time.Duration, log *slog.Logger) (*pgxpool.Pool, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse dsn: %w", err)
	}
	cfg.MaxConns = maxConns
	cfg.MinConns = 2
	cfg.MaxConnLifetime = 30 * time.Minute
	cfg.MaxConnIdleTime = 5 * time.Minute

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create pool: %w", err)
	}

	deadline := time.Now().Add(connectTimeout)
	for {
		pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		err = pool.Ping(pingCtx)
		cancel()
		if err == nil {
			break
		}
		if ctx.Err() != nil {
			pool.Close()
			return nil, ctx.Err()
		}
		if time.Now().After(deadline) {
			pool.Close()
			return nil, fmt.Errorf("база недоступна за %s: %w", connectTimeout, err)
		}
		log.Warn("БД пока недоступна, повтор через секунду", "error", err.Error())
		time.Sleep(time.Second) //nolint:forbidigo // пауза между попытками подключения при старте
	}

	return pool, nil
}

// Migrate накатывает встроенные миграции до актуальной версии.
// Отдельное короткое соединение: DDL выполняется один раз при старте,
// пул приложения в миграциях не участвует.
func Migrate(dsn string) error {
	src, err := iofs.New(migrations.FS, ".")
	if err != nil {
		return fmt.Errorf("open embedded migrations: %w", err)
	}

	dbURL, err := pgxToPqURL(dsn)
	if err != nil {
		return err
	}

	m, err := migrate.NewWithSourceInstance("iofs", src, dbURL)
	if err != nil {
		return fmt.Errorf("init migrate: %w", err)
	}
	// Ошибки закрытия не влияют на результат (миграции либо применились,
	// либо вернули ошибку выше), но фиксируем их в логе.
	defer func() {
		if srcErr, dbErr := m.Close(); srcErr != nil || dbErr != nil {
			slog.Warn("закрытие источника миграций", "src_error", srcErr, "db_error", dbErr)
		}
	}()

	if err := m.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return fmt.Errorf("apply migrations: %w", err)
	}
	return nil
}

// pgxToPqURL приводит DSN к виду postgres://…, который ожидает
// драйвер миграций (lib/pq). pgx-специфичные параметры отбрасывает.
func pgxToPqURL(dsn string) (string, error) {
	u, err := url.Parse(dsn)
	if err != nil {
		return "", fmt.Errorf("parse dsn: %w", err)
	}
	q := u.Query()
	for _, extra := range []string{"runtime_params", "search_path"} {
		q.Del(extra)
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}
