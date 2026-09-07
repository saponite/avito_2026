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
	log     *slog.Logger
	mux     *http.ServeMux
}

// New собирает сервер и регистрирует маршруты.
func New(catalog *postgres.CatalogStore, cart *postgres.CartStore, log *slog.Logger) *Server {
	s := &Server{
		catalog: catalog,
		cart:    cart,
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

	// Инфраструктурный healthcheck (вне публичной спецификации).
	s.mux.HandleFunc("GET /healthz", s.handleHealth)

	return s
}

// Handler возвращает корневой handler с middleware.
func (s *Server) Handler() http.Handler {
	return s.withRecover(s.withLogging(s.mux))
}
