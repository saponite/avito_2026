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
	catalog       *postgres.CatalogStore
	cart          *postgres.CartStore
	orders        *postgres.OrderStore
	merchant      *postgres.MerchantStore
	internalToken string
	log           *slog.Logger
	mux           *http.ServeMux
}

// New собирает сервер и регистрирует маршруты. internalToken — токен
// X-Internal-Token для /internal/v1 (пустой — внутренний API закрыт).
func New(
	catalog *postgres.CatalogStore,
	cart *postgres.CartStore,
	orders *postgres.OrderStore,
	merchant *postgres.MerchantStore,
	internalToken string,
	log *slog.Logger,
) *Server {
	s := &Server{
		catalog:       catalog,
		cart:          cart,
		orders:        orders,
		merchant:      merchant,
		internalToken: internalToken,
		log:           log,
		mux:           http.NewServeMux(),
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

	// Merchant API (закрытый, аутентификация X-Api-Key через withApiKey).
	s.mux.HandleFunc("GET /api/v1/merchant/me", s.withApiKey(s.handleGetMerchantMe))
	s.mux.HandleFunc("PATCH /api/v1/merchant/me", s.withApiKey(s.handlePatchMerchantMe))
	s.mux.HandleFunc("GET /api/v1/merchant/menu-items", s.withApiKey(s.handleListMerchantMenuItems))
	s.mux.HandleFunc("POST /api/v1/merchant/menu-items", s.withApiKey(s.handleCreateMerchantMenuItem))
	s.mux.HandleFunc("PATCH /api/v1/merchant/menu-items/{menuItemId}", s.withApiKey(s.handleUpdateMerchantMenuItem))
	s.mux.HandleFunc("DELETE /api/v1/merchant/menu-items/{menuItemId}", s.withApiKey(s.handleArchiveMerchantMenuItem))
	s.mux.HandleFunc("GET /api/v1/merchant/orders", s.withApiKey(s.handleListMerchantOrders))
	s.mux.HandleFunc("GET /api/v1/merchant/orders/{orderId}", s.withApiKey(s.handleGetMerchantOrder))
	s.mux.HandleFunc("POST /api/v1/merchant/orders/{orderId}/status", s.withApiKey(s.handleChangeOrderStatus))

	// Internal API — провижининг заведений (X-Internal-Token).
	s.mux.HandleFunc("POST /internal/v1/merchants/register", s.withInternalToken(s.handleRegisterMerchant))

	// Инфраструктурный healthcheck (вне публичной спецификации).
	s.mux.HandleFunc("GET /healthz", s.handleHealth)

	return s
}

// Handler возвращает корневой handler с middleware.
func (s *Server) Handler() http.Handler {
	return s.withRecover(s.withLogging(s.mux))
}
