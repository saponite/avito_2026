// Package config читает конфигурацию демо-заведения из переменных окружения.
package config

import (
	"fmt"
	"net/url"
	"os"
	"time"
)

// Config — конфигурация merchant-demo.
type Config struct {
	// PlatformURL — базовый URL платформы «Авито.Кухня».
	PlatformURL string
	// InternalToken — токен X-Internal-Token для регистрации на платформе.
	InternalToken string
	// RegistrationToken — идемпотентный ключ: рестарт демо безопасен.
	RegistrationToken string
	// MerchantName — имя заведения в каталоге платформы.
	MerchantName string
	// HTTPAddr — адрес собственного HTTP-сервера (вебхуки + наблюдаемость).
	HTTPAddr string
	// PublicCallbackURL — адрес, который платформа зовёт вебхуками.
	// Отличается от HTTPAddr в docker-сети: слушаем :8081, а платформа
	// обращается к нам как http://merchant-demo:8081.
	PublicCallbackURL string
	// PollInterval — период фолбэк-опроса новых заказов.
	PollInterval time.Duration
	// KitchenStep — пауза между переходами статусов при симуляции кухни.
	KitchenStep time.Duration
}

// FromEnv собирает конфигурацию со значениями по умолчанию для локального
// запуска (платформа на :8080, демо на :8081).
func FromEnv() (Config, error) {
	cfg := Config{
		PlatformURL:       envOr("DEMO_PLATFORM_URL", "http://localhost:8080"),
		InternalToken:     os.Getenv("DEMO_INTERNAL_TOKEN"),
		RegistrationToken: envOr("DEMO_REGISTRATION_TOKEN", "saponite-pizza-demo-token"),
		MerchantName:      envOr("DEMO_MERCHANT_NAME", "Сапонит Пицца"),
		HTTPAddr:          envOr("DEMO_HTTP_ADDR", ":8081"),
		PublicCallbackURL: envOr("DEMO_PUBLIC_CALLBACK_URL", "http://localhost:8081"),
		PollInterval:      3 * time.Second,
		KitchenStep:       2 * time.Second,
	}

	if cfg.InternalToken == "" {
		return Config{}, fmt.Errorf("DEMO_INTERNAL_TOKEN обязателен (совпадает с KITCHEN_INTERNAL_TOKEN платформы)")
	}

	var err error
	if cfg.PollInterval, err = envDuration("DEMO_POLL_INTERVAL", cfg.PollInterval); err != nil {
		return Config{}, err
	}
	if cfg.KitchenStep, err = envDuration("DEMO_KITCHEN_STEP", cfg.KitchenStep); err != nil {
		return Config{}, err
	}

	for name, raw := range map[string]string{
		"DEMO_PLATFORM_URL":        cfg.PlatformURL,
		"DEMO_PUBLIC_CALLBACK_URL": cfg.PublicCallbackURL,
	} {
		u, perr := url.Parse(raw)
		if perr != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
			return Config{}, fmt.Errorf("%s: ожидался http(s) URL, получено %q", name, raw)
		}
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
		return 0, fmt.Errorf("%s: некорректное значение %q (пример: 2s)", key, v)
	}
	return d, nil
}
