// Обработчики корзины (Public API, тег «Public / Корзина» в openapi.yaml).
// Аутентификация — withUser (X-User-Id), пользователь и корзина создаются лениво.
package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/google/uuid"

	"avito-kitchen/internal/domain"
)

// Лимиты согласованы со схемой AddCartItemRequest / UpdateCartItemRequest.
const (
	quantityMin = 1
	quantityMax = 50
)

// addCartItemRequest — тело POST /api/v1/cart/items.
type addCartItemRequest struct {
	MenuItemID string `json:"menuItemId"`
	Quantity   int    `json:"quantity"`
}

// updateCartItemRequest — тело PATCH /api/v1/cart/items/{cartItemId}.
type updateCartItemRequest struct {
	Quantity int `json:"quantity"`
}

// handleAddCartItem — POST /api/v1/cart/items (201 + корзина).
func (s *Server) handleAddCartItem(w http.ResponseWriter, r *http.Request) {
	var req addCartItemRequest
	if !decodeCartJSON(w, r, &req) {
		return
	}

	menuItemID, err := uuid.Parse(req.MenuItemID)
	if err != nil {
		writeProblem(w, http.StatusBadRequest, problemTypeValid,
			"Некорректный запрос", "menuItemId должен быть UUID")
		return
	}
	if req.Quantity < quantityMin || req.Quantity > quantityMax {
		writeProblem(w, http.StatusBadRequest, problemTypeValid,
			"Некорректный запрос", "quantity должен быть от 1 до 50")
		return
	}

	cart, err := s.cart.AddItem(r.Context(), userID(r.Context()), menuItemID, req.Quantity)
	if err != nil {
		s.writeCartError(w, "add cart item", err)
		return
	}
	writeJSON(w, http.StatusCreated, cart)
}

// handleGetCart — GET /api/v1/cart (200, пустая корзина — тоже 200).
func (s *Server) handleGetCart(w http.ResponseWriter, r *http.Request) {
	cart, err := s.cart.GetCart(r.Context(), userID(r.Context()))
	if err != nil {
		s.log.Error("get cart", "error", err, "user_id", userID(r.Context()))
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cart)
}

// handleUpdateCartItem — PATCH /api/v1/cart/items/{cartItemId}.
func (s *Server) handleUpdateCartItem(w http.ResponseWriter, r *http.Request) {
	itemID, ok := s.pathUUID(w, r, "cartItemId")
	if !ok {
		return
	}

	var req updateCartItemRequest
	if !decodeCartJSON(w, r, &req) {
		return
	}
	if req.Quantity < quantityMin || req.Quantity > quantityMax {
		writeProblem(w, http.StatusBadRequest, problemTypeValid,
			"Некорректный запрос", "quantity должен быть от 1 до 50")
		return
	}

	cart, err := s.cart.UpdateItem(r.Context(), userID(r.Context()), itemID, req.Quantity)
	if err != nil {
		s.writeCartError(w, "update cart item", err)
		return
	}
	writeJSON(w, http.StatusOK, cart)
}

// handleDeleteCartItem — DELETE /api/v1/cart/items/{cartItemId} (204).
func (s *Server) handleDeleteCartItem(w http.ResponseWriter, r *http.Request) {
	itemID, ok := s.pathUUID(w, r, "cartItemId")
	if !ok {
		return
	}

	if err := s.cart.RemoveItem(r.Context(), userID(r.Context()), itemID); err != nil {
		s.writeCartError(w, "delete cart item", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleClearCart — DELETE /api/v1/cart (204, идемпотентно).
func (s *Server) handleClearCart(w http.ResponseWriter, r *http.Request) {
	if err := s.cart.ClearCart(r.Context(), userID(r.Context())); err != nil {
		s.log.Error("clear cart", "error", err, "user_id", userID(r.Context()))
		writeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// decodeCartJSON читает JSON-тело и отвечает 400 при ошибке декодирования.
// Неизвестные поля запрещены: опечатка в имени поля не должна молча
// превращаться в нулевое значение.
func decodeCartJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		writeProblem(w, http.StatusBadRequest, problemTypeValid,
			"Некорректный запрос", "Тело запроса должно быть корректным JSON-объектом")
		return false
	}
	return true
}

// writeCartError — общий выход из хендлеров корзины: ожидаемые
// (ErrNotFound/409) не логируются как ошибки сервера.
func (s *Server) writeCartError(w http.ResponseWriter, op string, err error) {
	if !errors.Is(err, domain.ErrNotFound) &&
		!errors.Is(err, domain.ErrMerchantMismatch) &&
		!errors.Is(err, domain.ErrItemUnavailable) {
		s.log.Error(op, "error", err)
	}
	writeError(w, err)
}
