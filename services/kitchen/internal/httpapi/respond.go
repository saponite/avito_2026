package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"avito-kitchen/internal/domain"
)

// Типы проблем (RFC 7807) — согласованы с docs/api/openapi.yaml.
const (
	problemTypeBase     = "https://avito-kitchen.example/problems/"
	problemTypeInternal = problemTypeBase + "internal"
	problemTypeNotFound = problemTypeBase + "not-found"
	problemTypeValid    = problemTypeBase + "validation"
)

// problem — тело ошибки в формате RFC 7807.
type problem struct {
	Type   string `json:"type"`
	Title  string `json:"title"`
	Status int    `json:"status"`
	Detail string `json:"detail,omitempty"`
}

//nolint:unparam // статус станет переменным с POST-эндпоинтами (checkout — 201)
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		// Заголовок уже отправлен — телу ответа помочь нельзя,
		// но причину видно в логе запроса по обрыву соединения.
		_ = err
	}
}

func writeProblem(w http.ResponseWriter, status int, typ, title, detail string) {
	w.Header().Set("Content-Type", "application/problem+json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(problem{
		Type: typ, Title: title, Status: status, Detail: detail,
	}); err != nil {
		// Заголовок уже отправлен — телу ответа помочь нельзя.
		_ = err
	}
}

// writeError маппит ошибки хранилища/домена в HTTP-ответ.
func writeError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		writeProblem(w, http.StatusNotFound, problemTypeNotFound,
			"Не найдено", "Запрошенный объект не существует")
	default:
		writeProblem(w, http.StatusInternalServerError, problemTypeInternal,
			"Внутренняя ошибка", "")
	}
}
