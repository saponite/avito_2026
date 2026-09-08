// Обработчики Internal API (тег «Internal» в openapi.yaml) —
// провижининг заведений. Доступ — withInternalToken (X-Internal-Token).
package httpapi

import (
	"net/http"
)

// Лимиты согласованы со схемой RegisterMerchantRequest в openapi.yaml.
const (
	merchantNameMax      = 200
	registrationTokenMin = 8
)

// registerMerchantRequest — тело POST /internal/v1/merchants/register.
type registerMerchantRequest struct {
	Name              string  `json:"name"`
	RegistrationToken string  `json:"registrationToken"`
	CallbackURL       *string `json:"callbackUrl"`
}

// handleRegisterMerchant — POST /internal/v1/merchants/register (201):
// идемпотентная регистрация по registrationToken. Повторный вызов
// возвращает ключ существующего заведения (existed=true) — демо-сервис
// рестартует без ручных действий.
func (s *Server) handleRegisterMerchant(w http.ResponseWriter, r *http.Request) {
	var req registerMerchantRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Name == "" || len(req.Name) > merchantNameMax {
		writeProblem(w, http.StatusBadRequest, problemTypeValid,
			"Некорректный запрос", "name обязателен, до 200 символов")
		return
	}
	if len(req.RegistrationToken) < registrationTokenMin {
		writeProblem(w, http.StatusBadRequest, problemTypeValid,
			"Некорректный запрос", "registrationToken обязателен, минимум 8 символов")
		return
	}
	if req.CallbackURL != nil {
		if err := validateCallbackURL(*req.CallbackURL); err != nil {
			writeProblem(w, http.StatusBadRequest, problemTypeValid, "Некорректный запрос", err.Error())
			return
		}
	}

	reg, err := s.merchant.Register(r.Context(), req.Name, req.RegistrationToken, req.CallbackURL)
	if err != nil {
		s.log.Error("register merchant", "error", err)
		writeError(w, err)
		return
	}
	if reg.Existed {
		s.log.Info("заведение уже зарегистрировано", "merchant_id", reg.MerchantID)
	}
	writeJSON(w, http.StatusCreated, reg)
}
