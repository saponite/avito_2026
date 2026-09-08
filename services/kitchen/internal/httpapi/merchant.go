// Обработчики Merchant API (тег «Merchant» в openapi.yaml): профиль
// и управление меню. Аутентификация — withApiKey (X-Api-Key).
package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"avito-kitchen/internal/domain"
	"avito-kitchen/internal/storage/postgres"
)

// Лимиты согласованы со схемами MerchantSelfUpdate / MenuItemCreate /
// MenuItemUpdate в openapi.yaml.
const (
	menuItemNameMax     = 200
	menuItemDescMax     = 2000
	menuItemCategoryMax = 100
	menuCategoryDefault = "Прочее"
)

// merchantSelfUpdateRequest — тело PATCH /merchant/me. callbackUrl трёхзначен:
// поле отсутствует (не менять) / null (отключить вебхуки) / адрес — поэтому
// декодируем его в json.RawMessage, а не в *string.
type merchantSelfUpdateRequest struct {
	IsOpen      *bool           `json:"isOpen"`
	CallbackURL json.RawMessage `json:"callbackUrl"`
}

// menuItemCreateRequest — тело POST /merchant/menu-items. Optionals —
// указатели: отличить «не прислали» от нулевого значения.
type menuItemCreateRequest struct {
	Name        string  `json:"name"`
	Description *string `json:"description"`
	Category    *string `json:"category"`
	PriceMinor  *int64  `json:"priceMinor"`
	IsAvailable *bool   `json:"isAvailable"`
}

// menuItemUpdateRequest — тело PATCH /merchant/menu-items/{menuItemId}:
// все поля опциональны, но хотя бы одно обязательно (minProperties: 1).
type menuItemUpdateRequest struct {
	Name        *string `json:"name"`
	Description *string `json:"description"`
	Category    *string `json:"category"`
	PriceMinor  *int64  `json:"priceMinor"`
	IsAvailable *bool   `json:"isAvailable"`
}

// handleGetMerchantMe — GET /api/v1/merchant/me (200 + профиль).
func (s *Server) handleGetMerchantMe(w http.ResponseWriter, r *http.Request) {
	m, err := s.merchant.GetProfile(r.Context(), merchantID(r.Context()))
	if err != nil {
		s.writeMerchantError(w, "get merchant profile", err, merchantID(r.Context()))
		return
	}
	writeJSON(w, http.StatusOK, m)
}

// handlePatchMerchantMe — PATCH /api/v1/merchant/me (200 + профиль):
// открытие/закрытие заведения и адрес вебхуков.
func (s *Server) handlePatchMerchantMe(w http.ResponseWriter, r *http.Request) {
	var req merchantSelfUpdateRequest
	if !decodeJSON(w, r, &req) {
		return
	}

	callback, err := parseCallbackPatch(req.CallbackURL)
	if err != nil {
		writeProblem(w, http.StatusBadRequest, problemTypeValid,
			"Некорректный запрос", err.Error())
		return
	}
	if req.IsOpen == nil && !callback.Set {
		writeProblem(w, http.StatusBadRequest, problemTypeValid,
			"Некорректный запрос", "Укажите хотя бы одно поле: isOpen, callbackUrl")
		return
	}

	m, err := s.merchant.UpdateProfile(r.Context(), merchantID(r.Context()), req.IsOpen, callback)
	if err != nil {
		s.writeMerchantError(w, "update merchant profile", err, merchantID(r.Context()))
		return
	}
	writeJSON(w, http.StatusOK, m)
}

// parseCallbackPatch разбирает трёхзначный callbackUrl из PATCH /merchant/me:
// сырой nil — поле отсутствует (не менять), "null" — отключить вебхуки,
// строка — новый адрес (проверяется схема и хост).
func parseCallbackPatch(raw json.RawMessage) (domain.CallbackPatch, error) {
	if len(raw) == 0 {
		return domain.CallbackPatch{}, nil
	}
	if string(raw) == "null" {
		return domain.CallbackPatch{Set: true}, nil
	}

	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return domain.CallbackPatch{}, errors.New("callbackUrl должен быть строкой (URI) или null")
	}
	if err := validateCallbackURL(value); err != nil {
		return domain.CallbackPatch{}, err
	}
	return domain.CallbackPatch{Set: true, Value: &value}, nil
}

// validateCallbackURL проверяет адрес вебхуков: http(s) URI с хостом.
func validateCallbackURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("callbackUrl должен быть http(s) URI, получено %q", raw)
	}
	return nil
}

// handleListMerchantMenuItems — GET /api/v1/merchant/menu-items (200),
// включая архивированные (archivedAt ≠ null).
func (s *Server) handleListMerchantMenuItems(w http.ResponseWriter, r *http.Request) {
	items, err := s.merchant.ListMenuItems(r.Context(), merchantID(r.Context()))
	if err != nil {
		s.writeMerchantError(w, "list merchant menu items", err, merchantID(r.Context()))
		return
	}
	writeJSON(w, http.StatusOK, items)
}

// handleCreateMerchantMenuItem — POST /api/v1/merchant/menu-items (201).
func (s *Server) handleCreateMerchantMenuItem(w http.ResponseWriter, r *http.Request) {
	var req menuItemCreateRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if req.Name == "" || len(req.Name) > menuItemNameMax {
		writeProblem(w, http.StatusBadRequest, problemTypeValid,
			"Некорректный запрос", "name обязателен, до 200 символов")
		return
	}
	if req.PriceMinor == nil || *req.PriceMinor < 0 {
		writeProblem(w, http.StatusBadRequest, problemTypeValid,
			"Некорректный запрос", "priceMinor обязателен и не может быть отрицательным")
		return
	}
	if !s.writeMenuItemFieldProblems(w, req.Description, req.Category) {
		return
	}

	p := postgres.MenuItemParams{
		Name:        req.Name,
		PriceMinor:  *req.PriceMinor,
		IsAvailable: true,
		Category:    menuCategoryDefault,
	}
	if req.Description != nil {
		p.Description = *req.Description
	}
	if req.Category != nil {
		p.Category = *req.Category
	}
	if req.IsAvailable != nil {
		p.IsAvailable = *req.IsAvailable
	}

	item, err := s.merchant.CreateMenuItem(r.Context(), merchantID(r.Context()), p)
	if err != nil {
		s.writeMerchantError(w, "create menu item", err, merchantID(r.Context()))
		return
	}
	writeJSON(w, http.StatusCreated, item)
}

// handleUpdateMerchantMenuItem — PATCH /api/v1/merchant/menu-items/{menuItemId}
// (200); сценарий «блюдо закончилось» — {"isAvailable": false}.
func (s *Server) handleUpdateMerchantMenuItem(w http.ResponseWriter, r *http.Request) {
	itemID, ok := s.pathUUID(w, r, "menuItemId")
	if !ok {
		return
	}

	var req menuItemUpdateRequest
	if !decodeJSON(w, r, &req) {
		return
	}
	if !s.writeMenuItemFieldProblems(w, req.Description, req.Category) {
		return
	}
	if req.Name != nil && (*req.Name == "" || len(*req.Name) > menuItemNameMax) {
		writeProblem(w, http.StatusBadRequest, problemTypeValid,
			"Некорректный запрос", "name должен быть от 1 до 200 символов")
		return
	}
	if req.PriceMinor != nil && *req.PriceMinor < 0 {
		writeProblem(w, http.StatusBadRequest, problemTypeValid,
			"Некорректный запрос", "priceMinor не может быть отрицательным")
		return
	}
	if req.Name == nil && req.Description == nil && req.Category == nil &&
		req.PriceMinor == nil && req.IsAvailable == nil {
		writeProblem(w, http.StatusBadRequest, problemTypeValid,
			"Некорректный запрос", "Укажите хотя бы одно поле для обновления")
		return
	}

	item, err := s.merchant.UpdateMenuItem(r.Context(), merchantID(r.Context()), itemID,
		postgres.MenuItemPatch{
			Name:        req.Name,
			Description: req.Description,
			Category:    req.Category,
			PriceMinor:  req.PriceMinor,
			IsAvailable: req.IsAvailable,
		})
	if err != nil {
		s.writeMerchantError(w, "update menu item", err, merchantID(r.Context()))
		return
	}
	writeJSON(w, http.StatusOK, item)
}

// handleArchiveMerchantMenuItem — DELETE /api/v1/merchant/menu-items/{menuItemId}
// (204): soft delete, физического удаления в API нет.
func (s *Server) handleArchiveMerchantMenuItem(w http.ResponseWriter, r *http.Request) {
	itemID, ok := s.pathUUID(w, r, "menuItemId")
	if !ok {
		return
	}

	if err := s.merchant.ArchiveMenuItem(r.Context(), merchantID(r.Context()), itemID); err != nil {
		s.writeMerchantError(w, "archive menu item", err, merchantID(r.Context()))
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// writeMenuItemFieldProblems проверяет ограничения общих опциональных полей
// (description, category) для create и update. false — ответ уже записан.
func (s *Server) writeMenuItemFieldProblems(w http.ResponseWriter, description, category *string) bool {
	if description != nil && len(*description) > menuItemDescMax {
		writeProblem(w, http.StatusBadRequest, problemTypeValid,
			"Некорректный запрос", "description — до 2000 символов")
		return false
	}
	if category != nil && len(*category) > menuItemCategoryMax {
		writeProblem(w, http.StatusBadRequest, problemTypeValid,
			"Некорректный запрос", "category — до 100 символов")
		return false
	}
	return true
}

// writeMerchantError — общий выход из хендлеров Merchant API: 404 ожидаем
// (чужой или архивированный объект) и не логируем, остальное — ошибка сервера.
func (s *Server) writeMerchantError(w http.ResponseWriter, op string, err error, merchantID uuid.UUID) {
	if !errors.Is(err, domain.ErrNotFound) {
		s.log.Error(op, "error", err, "merchant_id", merchantID)
	}
	writeError(w, err)
}
