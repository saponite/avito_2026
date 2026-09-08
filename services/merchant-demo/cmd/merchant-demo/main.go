// Команда merchant-demo — демо-заведение для платформы «Авито.Кухня»:
// интегрируется с ней как реальный ресторан.
//
// При старте: регистрируется через Internal API (идемпотентно), публикует
// seed-меню, открывается и отдаёт адрес вебхуков. Дальше принимает order-события
// (POST /webhooks/orders, идемпотентно по eventId), симулирует кухню таймерами
// и дублирует приём фолбэк-опросом GET /merchant/orders?status=NEW.
//
// Наблюдаемость: GET /healthz, GET /orders.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"merchant-demo/internal/app"
	"merchant-demo/internal/config"
	"merchant-demo/internal/platform"
)

// seedMenu публикуется при первом старте (позиции с этими именами
// не пересоздаются — рестарт демо идемпотентен).
var seedMenu = []platform.MenuItemInput{
	{Name: "Пепперони", Description: "Пикантная пепперони, моцарелла, томатный соус", Category: "Пицца", PriceMinor: 45900},
	{Name: "Четыре сыра", Description: "Моцарелла, дорблю, пармезан, чеддер", Category: "Пицца", PriceMinor: 51900},
	{Name: "Маргарита", Description: "Томаты, моцарелла, базилик", Category: "Пицца", PriceMinor: 42900},
	{Name: "Греческий салат", Description: "Огурцы, томаты, фета, оливки", Category: "Салаты", PriceMinor: 34900},
}

func main() {
	if err := run(); err != nil {
		slog.Error("демо-заведение завершилось с ошибкой", "error", err)
		os.Exit(1)
	}
	slog.Info("демо-заведение остановлено")
}

func run() error {
	cfg, err := config.FromEnv()
	if err != nil {
		return err
	}

	log := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	client := platform.NewClient(cfg.PlatformURL)
	application := app.New(client, log, cfg.KitchenStep)

	slog.Info("запуск merchant-demo",
		"platform", cfg.PlatformURL,
		"addr", cfg.HTTPAddr,
		"callback", cfg.PublicCallbackURL,
	)

	if err := onboard(client, cfg, log); err != nil {
		return err
	}

	// Re-sync после рестарта: in-memory состояние пустое, платформа — истина.
	application.Resync(ctx)

	// Фолбэк-опрос: подхватывает заказы, чей вебхук не доставлен.
	pollerDone := make(chan struct{})
	go func() {
		defer close(pollerDone)
		ticker := time.NewTicker(cfg.PollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				application.PollNew(ctx)
			}
		}
	}()

	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("GET /orders", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, application.Orders())
	})
	mux.HandleFunc("POST /webhooks/orders", func(w http.ResponseWriter, r *http.Request) {
		var ev app.WebhookEvent
		if err := json.NewDecoder(r.Body).Decode(&ev); err != nil || ev.EventID == "" || ev.Order.ID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "некорректное событие"})
			return
		}
		// ctx приложения, а не r.Context(): симуляция кухни переживает
		// HTTP-запрос, в котором её запустили (r.Context() отменяется,
		// как только ответ на вебхук отправлен).
		if !application.HandleWebhook(ctx, ev) {
			// Дубликат доставки — норма at-least-once, отвечаем успехом:
			// платформа не должна ретраить уже обработанное событие.
			slog.Info("дубликат события, игнорирую", "event_id", ev.EventID)
		}
		w.WriteHeader(http.StatusOK)
	})

	srv := &http.Server{
		Addr:              cfg.HTTPAddr,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
	}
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

	slog.Info("получен сигнал остановки, завершаю")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return err
	}
	<-pollerDone
	return nil
}

// onboard регистрирует заведение, публикует seed-меню и открывает приём
// заказов. Идемпотентен: повторный запуск не создаёт дублей в меню.
func onboard(client *platform.Client, cfg config.Config, log *slog.Logger) error {
	reg, err := client.Register(cfg.MerchantName, cfg.RegistrationToken, cfg.InternalToken, cfg.PublicCallbackURL)
	if err != nil {
		return err
	}
	client.SetAPIKey(reg.APIKey)
	log.Info("регистрация на платформе",
		"merchant_id", reg.MerchantID, "existed", reg.Existed)

	existing, err := client.ListMenuItems()
	if err != nil {
		return err
	}
	published := make(map[string]struct{}, len(existing))
	for _, it := range existing {
		published[it.Name] = struct{}{}
	}
	for _, seed := range seedMenu {
		if _, ok := published[seed.Name]; ok {
			continue
		}
		item, err := client.CreateMenuItem(seed)
		if err != nil {
			return err
		}
		log.Info("позиция опубликована", "menu_item_id", item.ID, "name", item.Name)
	}

	if err := client.OpenWithCallback(cfg.PublicCallbackURL); err != nil {
		return err
	}
	log.Info("заведение открыто, вебхуки направлены на", "callback", cfg.PublicCallbackURL)
	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		// Заголовок уже отправлен — телу ответа помочь нельзя.
		_ = err
	}
}
