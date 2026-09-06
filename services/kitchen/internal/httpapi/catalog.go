package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"avito-kitchen/internal/domain"
)

// handleListMerchants — GET /api/v1/merchants[?open=true]
func (s *Server) handleListMerchants(w http.ResponseWriter, r *http.Request) {
	onlyOpen := false
	if v := r.URL.Query().Get("open"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			writeProblem(w, http.StatusBadRequest, problemTypeValid,
				"Некорректный запрос", "Параметр open должен быть true или false")
			return
		}
		onlyOpen = b
	}

	merchants, err := s.catalog.ListMerchants(r.Context(), onlyOpen)
	if err != nil {
		s.log.Error("list merchants", "error", err)
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, merchants)
}

// handleGetMerchant — GET /api/v1/merchants/{merchantId}
func (s *Server) handleGetMerchant(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathUUID(w, r, "merchantId")
	if !ok {
		return
	}

	m, err := s.catalog.GetMerchant(r.Context(), id)
	if err != nil {
		if !errors.Is(err, domain.ErrNotFound) {
			s.log.Error("get merchant", "error", err, "id", id)
		}
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

// handleGetMerchantMenu — GET /api/v1/merchants/{merchantId}/menu
// Возвращает меню, сгруппированное по категориям.
func (s *Server) handleGetMerchantMenu(w http.ResponseWriter, r *http.Request) {
	id, ok := s.pathUUID(w, r, "merchantId")
	if !ok {
		return
	}

	// Существование заведения проверяем отдельно: пустое меню и
	// несуществующее заведение — разные ответы (200 и 404).
	if _, err := s.catalog.GetMerchant(r.Context(), id); err != nil {
		if !errors.Is(err, domain.ErrNotFound) {
			s.log.Error("get merchant for menu", "error", err, "id", id)
		}
		writeError(w, err)
		return
	}

	items, err := s.catalog.ListMenuItems(r.Context(), id)
	if err != nil {
		s.log.Error("list menu items", "error", err, "id", id)
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, groupMenu(items))
}

// handleSearchMenuItems — GET /api/v1/menu-items?q=пицца[&merchantId=&limit=]
func (s *Server) handleSearchMenuItems(w http.ResponseWriter, r *http.Request) {
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	if q == "" {
		writeProblem(w, http.StatusBadRequest, problemTypeValid,
			"Некорректный запрос", "Обязательный параметр q отсутствует")
		return
	}

	limit := 20
	if v := r.URL.Query().Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			writeProblem(w, http.StatusBadRequest, problemTypeValid,
				"Некорректный запрос", "Параметр limit — целое число от 1 до 100")
			return
		}
		limit = n
	}

	var merchantID *uuid.UUID
	if v := r.URL.Query().Get("merchantId"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			writeProblem(w, http.StatusBadRequest, problemTypeValid,
				"Некорректный запрос", "Параметр merchantId должен быть UUID")
			return
		}
		merchantID = &id
	}

	items, err := s.catalog.SearchMenuItems(r.Context(), q, merchantID, limit)
	if err != nil {
		s.log.Error("search menu items", "error", err, "q", q)
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, items)
}

// handleHealth — GET /healthz: liveness + готовность пула БД.
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	if err := s.catalog.Ping(r.Context()); err != nil {
		writeProblem(w, http.StatusServiceUnavailable, problemTypeBase+"unavailable",
			"Сервис недоступен", "Нет соединения с базой данных")
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// pathUUID достаёт и валидирует path-параметр как UUID.
func (s *Server) pathUUID(w http.ResponseWriter, r *http.Request, name string) (uuid.UUID, bool) {
	v := r.PathValue(name)
	id, err := uuid.Parse(v)
	if err != nil {
		writeProblem(w, http.StatusBadRequest, problemTypeValid,
			"Некорректный запрос", "Параметр "+name+" должен быть UUID")
		return uuid.UUID{}, false
	}
	return id, true
}

// groupMenu группирует позиции меню по категориям, сохраняя
// алфавитный порядок категорий (запрос отсортирован по category, name).
func groupMenu(items []domain.MenuItem) []domain.MenuCategory {
	out := []domain.MenuCategory{}
	for _, it := range items {
		if n := len(out); n > 0 && out[n-1].Category == it.Category {
			out[n-1].Items = append(out[n-1].Items, it)
			continue
		}
		out = append(out, domain.MenuCategory{Category: it.Category, Items: []domain.MenuItem{it}})
	}
	return out
}
