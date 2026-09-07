// Обработчики заказов (Public API, тег «Public / Заказы» в openapi.yaml):
// checkout, список, просмотр, отмена. Аутентификация — withUser.
package httpapi

import (
	"errors"
	"net/http"

	"avito-kitchen/internal/domain"
)

// handleCheckout — POST /api/v1/cart/checkout (201 + заказ NEW).
func (s *Server) handleCheckout(w http.ResponseWriter, r *http.Request) {
	order, err := s.orders.Checkout(r.Context(), userID(r.Context()))
	if err != nil {
		if !isExpectedOrderError(err) {
			s.log.Error("checkout", "error", err, "user_id", userID(r.Context()))
		}
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, order)
}

// handleListOrders — GET /api/v1/orders (новые сверху).
func (s *Server) handleListOrders(w http.ResponseWriter, r *http.Request) {
	orders, err := s.orders.ListOrders(r.Context(), userID(r.Context()))
	if err != nil {
		s.log.Error("list orders", "error", err, "user_id", userID(r.Context()))
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, orders)
}

// handleGetOrder — GET /api/v1/orders/{orderId}.
func (s *Server) handleGetOrder(w http.ResponseWriter, r *http.Request) {
	orderID, ok := s.pathUUID(w, r, "orderId")
	if !ok {
		return
	}

	order, err := s.orders.GetOrder(r.Context(), userID(r.Context()), orderID)
	if err != nil {
		if !errors.Is(err, domain.ErrNotFound) {
			s.log.Error("get order", "error", err, "order_id", orderID)
		}
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, order)
}

// handleCancelOrder — POST /api/v1/orders/{orderId}/cancel (200 CANCELLED).
func (s *Server) handleCancelOrder(w http.ResponseWriter, r *http.Request) {
	orderID, ok := s.pathUUID(w, r, "orderId")
	if !ok {
		return
	}

	order, err := s.orders.CancelOrder(r.Context(), userID(r.Context()), orderID)
	if err != nil {
		if !isExpectedOrderError(err) {
			s.log.Error("cancel order", "error", err, "order_id", orderID)
		}
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, order)
}

// isExpectedOrderError — доменные конфликты/404 не логируем как ошибки
// сервера: это штатные исходы бизнес-сценариев.
func isExpectedOrderError(err error) bool {
	return errors.Is(err, domain.ErrNotFound) ||
		errors.Is(err, domain.ErrCartEmpty) ||
		errors.Is(err, domain.ErrPriceChanged) ||
		errors.Is(err, domain.ErrMerchantClosed) ||
		errors.Is(err, domain.ErrItemUnavailable) ||
		errors.Is(err, domain.ErrInvalidTransition)
}
