// Обработчики заказов заведения (тег «Merchant» в openapi.yaml): список
// (фолбэк-канал при недоставленных вебхуках), детали, смена статуса.
// Аутентификация — withApiKey (X-Api-Key).
package httpapi

import (
	"net/http"
	"strconv"

	"avito-kitchen/internal/domain"
)

// Лимиты согласованы со схемами OrderStatusChangeRequest и параметрами
// GET /merchant/orders в openapi.yaml.
const (
	merchantOrdersLimitDefault = 50
	merchantOrdersLimitMax     = 100
	cancelReasonMax            = 1000
)

// orderStatusChangeRequest — тело POST /merchant/orders/{orderId}/status.
// CancelReason — указатель: обязателен при status=CANCELLED.
type orderStatusChangeRequest struct {
	Status       string  `json:"status"`
	CancelReason *string `json:"cancelReason"`
}

// handleListMerchantOrders — GET /api/v1/merchant/orders?status=&limit=
// (200). Без status — все заказы заведения; ?status=NEW — фолбэк-канал,
// подхватывающий заказы, чей вебхук не доставлен.
func (s *Server) handleListMerchantOrders(w http.ResponseWriter, r *http.Request) {
	var status *domain.OrderStatus
	if raw := r.URL.Query().Get("status"); raw != "" {
		st := domain.OrderStatus(raw)
		if !st.Valid() {
			writeProblem(w, http.StatusBadRequest, problemTypeValid,
				"Некорректный запрос",
				"status должен быть одним из: NEW, ACCEPTED, COOKING, READY, DELIVERED, CANCELLED")
			return
		}
		status = &st
	}

	limit := merchantOrdersLimitDefault
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > merchantOrdersLimitMax {
			writeProblem(w, http.StatusBadRequest, problemTypeValid,
				"Некорректный запрос", "limit должен быть целым от 1 до 100")
			return
		}
		limit = n
	}

	orders, err := s.orders.ListMerchantOrders(r.Context(), merchantID(r.Context()), status, limit)
	if err != nil {
		s.log.Error("list merchant orders", "error", err, "merchant_id", merchantID(r.Context()))
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, orders)
}

// handleGetMerchantOrder — GET /api/v1/merchant/orders/{orderId} (200).
func (s *Server) handleGetMerchantOrder(w http.ResponseWriter, r *http.Request) {
	orderID, ok := s.pathUUID(w, r, "orderId")
	if !ok {
		return
	}

	order, err := s.orders.GetMerchantOrder(r.Context(), merchantID(r.Context()), orderID)
	if err != nil {
		s.writeMerchantError(w, "get merchant order", err, merchantID(r.Context()))
		return
	}
	writeJSON(w, http.StatusOK, order)
}

// handleChangeOrderStatus — POST /api/v1/merchant/orders/{orderId}/status
// (200 + заказ). Переходы валидирует доменная модель (CanMerchantTransition),
// нарушение — 409 invalid-transition.
func (s *Server) handleChangeOrderStatus(w http.ResponseWriter, r *http.Request) {
	orderID, ok := s.pathUUID(w, r, "orderId")
	if !ok {
		return
	}

	var req orderStatusChangeRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	status := domain.OrderStatus(req.Status)
	if !status.Valid() {
		writeProblem(w, http.StatusBadRequest, problemTypeValid,
			"Некорректный запрос",
			"status должен быть одним из: NEW, ACCEPTED, COOKING, READY, DELIVERED, CANCELLED")
		return
	}
	var cancelReason *string
	if status == domain.StatusCancelled {
		if req.CancelReason == nil || *req.CancelReason == "" {
			writeProblem(w, http.StatusBadRequest, problemTypeValid,
				"Некорректный запрос", "cancelReason обязателен при переходе в CANCELLED")
			return
		}
		if len(*req.CancelReason) > cancelReasonMax {
			writeProblem(w, http.StatusBadRequest, problemTypeValid,
				"Некорректный запрос", "cancelReason — до 1000 символов")
			return
		}
		cancelReason = req.CancelReason
	}

	order, err := s.orders.ChangeOrderStatus(r.Context(), merchantID(r.Context()), orderID, status, cancelReason)
	if err != nil {
		// 404/409 — штатные исходы (чужой заказ, нарушенный переход).
		if !isExpectedOrderError(err) {
			s.log.Error("change order status", "error", err,
				"order_id", orderID, "merchant_id", merchantID(r.Context()))
		}
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, order)
}
