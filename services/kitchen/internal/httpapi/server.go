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
	log     *slog.Logger
	mux     *http.ServeMux
}

// New собирает сервер и регистрирует маршруты.
func New(catalog *postgres.CatalogStore, log *slog.Logger) *Server {
	s := &Server{
		catalog: catalog,
		log:     log,
		mux:     http.NewServeMux(),
	}

	// Каталог (Public API, без аутентификации — см. openapi.yaml).
	s.mux.HandleFunc("GET /api/v1/merchants", s.handleListMerchants)
	s.mux.HandleFunc("GET /api/v1/merchants/{merchantId}", s.handleGetMerchant)
	s.mux.HandleFunc("GET /api/v1/merchants/{merchantId}/menu", s.handleGetMerchantMenu)
	s.mux.HandleFunc("GET /api/v1/menu-items", s.handleSearchMenuItems)

	// Инфраструктурный healthcheck (вне публичной спецификации).
	s.mux.HandleFunc("GET /healthz", s.handleHealth)

	return s
}

// Handler возвращает корневой handler с middleware.
func (s *Server) Handler() http.Handler {
	return s.withRecover(s.withLogging(s.mux))
}
