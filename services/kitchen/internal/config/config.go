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
	// InternalToken — токен заголовка X-Internal-Token для /internal/v1.
	// Пустое значение надёжно закрывает внутренний API (любой запрос — 401).
	InternalToken string
	// Webhook-диспетчер (см. internal/webhook).
	WebhookPollInterval time.Duration // опрос outbox
	WebhookBatchSize    int           // доставок за один опрос
	WebhookWorkers      int           // параллельных HTTP-доставок
	WebhookBackoffBase  time.Duration // шаг экспоненциального backoff
	WebhookBackoffMax   time.Duration // потолок backoff
	WebhookHTTPTimeout  time.Duration // таймаут одного вызова callback_url
}

// FromEnv собирает конфигурацию, подставляя безопасные значения по умолчанию.
func FromEnv() (Config, error) {
	cfg := Config{
		HTTPAddr:         envOr("KITCHEN_HTTP_ADDR", ":8080"),
		PostgresDSN:      envOr("KITCHEN_POSTGRES_DSN", "postgres://kitchen:kitchen@localhost:5432/kitchen?sslmode=disable"),
		DBMaxConns:       16,
		DBConnectTimeout: 30 * time.Second,
		ShutdownTimeout:  30 * time.Second,
		InternalToken:    os.Getenv("KITCHEN_INTERNAL_TOKEN"),
		// Диспетчер: локальная сеть, доставки лёгкие; тайминги подобраны
		// для демо-сценария (видимый глазу backoff), не для продакшена.
		WebhookPollInterval: 2 * time.Second,
		WebhookBatchSize:    20,
		WebhookWorkers:      4,
		WebhookBackoffBase:  5 * time.Second,
		WebhookBackoffMax:   10 * time.Minute,
		WebhookHTTPTimeout:  5 * time.Second,
	}

	if v := os.Getenv("KITCHEN_DB_MAX_CONNS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000 {
			return Config{}, fmt.Errorf("KITCHEN_DB_MAX_CONNS: некорректное значение %q", v)
		}
		cfg.DBMaxConns = int32(n) //nolint:gosec // переполнение исключено: n проверен диапазоном 1..1000
	}

	var err error
	if cfg.ShutdownTimeout, err = envDuration("KITCHEN_SHUTDOWN_TIMEOUT", cfg.ShutdownTimeout); err != nil {
		return Config{}, err
	}
	if cfg.WebhookPollInterval, err = envDuration("KITCHEN_WEBHOOK_POLL_INTERVAL", cfg.WebhookPollInterval); err != nil {
		return Config{}, err
	}
	if cfg.WebhookBackoffBase, err = envDuration("KITCHEN_WEBHOOK_BACKOFF_BASE", cfg.WebhookBackoffBase); err != nil {
		return Config{}, err
	}
	if cfg.WebhookBackoffMax, err = envDuration("KITCHEN_WEBHOOK_BACKOFF_MAX", cfg.WebhookBackoffMax); err != nil {
		return Config{}, err
	}
	if cfg.WebhookHTTPTimeout, err = envDuration("KITCHEN_WEBHOOK_HTTP_TIMEOUT", cfg.WebhookHTTPTimeout); err != nil {
		return Config{}, err
	}
	if cfg.WebhookBatchSize, err = envInt("KITCHEN_WEBHOOK_BATCH_SIZE", cfg.WebhookBatchSize, 1, 1000); err != nil {
		return Config{}, err
	}
	if cfg.WebhookWorkers, err = envInt("KITCHEN_WEBHOOK_WORKERS", cfg.WebhookWorkers, 1, 64); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// envDuration читает длительность; пустое значение — значение по умолчанию.
func envDuration(key string, def time.Duration) (time.Duration, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		return 0, fmt.Errorf("%s: некорректное значение %q (пример: 30s)", key, v)
	}
	return d, nil
}

// envInt читает целое в границах [min, max]; пустое значение — по умолчанию.
func envInt(key string, def, min, max int) (int, error) {
	v := os.Getenv(key)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < min || n > max {
		return 0, fmt.Errorf("%s: некорректное значение %q (ожидалось целое от %d до %d)", key, v, min, max)
	}
	return n, nil
}
