// Package config читает конфигурацию сервиса из переменных окружения.
package config

import (
	"fmt"
	"os"
	"strconv"
	"time"
)

// Config — конфигурация kitchen-сервиса.
type Config struct {
	// HTTPAddr — адрес, на котором сервис принимает запросы.
	HTTPAddr string
	// PostgresDSN — строка подключения к PostgreSQL.
	PostgresDSN string
	// DBMaxConns — верхняя граница пула соединений к БД.
	// Каталожные чтения короткие: 16 соединений хватает на ~1000 RPS,
	// ограничение согласовано с max_connections PostgreSQL (default 100).
	DBMaxConns int32
	// DBConnectTimeout — сколько ждать доступности БД при старте
	// (полезно при запуске docker compose, пока PG поднимается).
	DBConnectTimeout time.Duration
	// ShutdownTimeout — дедлайн graceful shutdown: сколько максимум
	// ждём завершения обрабатываемых запросов после SIGINT/SIGTERM.
	ShutdownTimeout time.Duration
}

// FromEnv собирает конфигурацию, подставляя безопасные значения по умолчанию.
func FromEnv() (Config, error) {
	cfg := Config{
		HTTPAddr:         envOr("KITCHEN_HTTP_ADDR", ":8080"),
		PostgresDSN:      envOr("KITCHEN_POSTGRES_DSN", "postgres://kitchen:kitchen@localhost:5432/kitchen?sslmode=disable"),
		DBMaxConns:       16,
		DBConnectTimeout: 30 * time.Second,
		ShutdownTimeout:  30 * time.Second,
	}

	if v := os.Getenv("KITCHEN_DB_MAX_CONNS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000 {
			return Config{}, fmt.Errorf("KITCHEN_DB_MAX_CONNS: некорректное значение %q", v)
		}
		cfg.DBMaxConns = int32(n) //nolint:gosec // переполнение исключено: n проверен диапазоном 1..1000
	}

	if v := os.Getenv("KITCHEN_SHUTDOWN_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil || d <= 0 {
			return Config{}, fmt.Errorf("KITCHEN_SHUTDOWN_TIMEOUT: некорректное значение %q (пример: 30s)", v)
		}
		cfg.ShutdownTimeout = d
	}

	return cfg, nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
