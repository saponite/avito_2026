// Package httpapi — HTTP-фасады платформы.
// Роутинг — stdlib ServeMux (Go 1.22+ с методами и path-параметрами),
// каждаяgoroutine-запрос обслуживается независимо: сервер многопользовательский
// по построению.
package httpapi

import (
	"log/slog"
	"net/http"

	"avito-kitchen/internal/storage/postgres"
)

// Server — HTTP-сервер платформы.
type Server struct {
	catalog *postgres.CatalogStore
	cart    *postgres.CartStore
	orders  *postgres.OrderStore
	log     *slog.Logger
	mux     *http.ServeMux
}

// New собирает сервер и регистрирует маршруты.
func New(catalog *postgres.CatalogStore, cart *postgres.CartStore, orders *postgres.OrderStore, log *slog.Logger) *Server {
	s := &Server{
		catalog: catalog,
		cart:    cart,
		orders:  orders,
		log:     log,
		mux:     http.NewServeMux(),
	}

	// Каталог (Public API, без аутентификации — см. openapi.yaml).
	s.mux.HandleFunc("GET /api/v1/merchants", s.handleListMerchants)
	s.mux.HandleFunc("GET /api/v1/merchants/{merchantId}", s.handleGetMerchant)
	s.mux.HandleFunc("GET /api/v1/merchants/{merchantId}/menu", s.handleGetMerchantMenu)
	s.mux.HandleFunc("GET /api/v1/menu-items", s.handleSearchMenuItems)

	// Корзина (Public API, идентификация X-User-Id через withUser).
	s.mux.HandleFunc("POST /api/v1/cart/items", s.withUser(s.handleAddCartItem))
	s.mux.HandleFunc("GET /api/v1/cart", s.withUser(s.handleGetCart))
	s.mux.HandleFunc("DELETE /api/v1/cart", s.withUser(s.handleClearCart))
	s.mux.HandleFunc("PATCH /api/v1/cart/items/{cartItemId}", s.withUser(s.handleUpdateCartItem))
	s.mux.HandleFunc("DELETE /api/v1/cart/items/{cartItemId}", s.withUser(s.handleDeleteCartItem))
	s.mux.HandleFunc("POST /api/v1/cart/checkout", s.withUser(s.handleCheckout))

	// Заказы (Public API, X-User-Id).
	s.mux.HandleFunc("GET /api/v1/orders", s.withUser(s.handleListOrders))
	s.mux.HandleFunc("GET /api/v1/orders/{orderId}", s.withUser(s.handleGetOrder))
	s.mux.HandleFunc("POST /api/v1/orders/{orderId}/cancel", s.withUser(s.handleCancelOrder))

	// Инфраструктурный healthcheck (вне публичной спецификации).
	s.mux.HandleFunc("GET /healthz", s.handleHealth)

	return s
}

// Handler возвращает корневой handler с middleware.
func (s *Server) Handler() http.Handler {
	return s.withRecover(s.withLogging(s.mux))
}
