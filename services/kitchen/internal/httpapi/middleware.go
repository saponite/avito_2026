package httpapi

import (
	"context"
	"crypto/subtle"
	"errors"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/google/uuid"

	"avito-kitchen/internal/domain"
)

// userIDKey — типизированный ключ контекста запроса (структура — чтобы
// исключить коллизии с ключами других пакетов).
type userIDKey struct{}

// withUser идентифицирует пользователя по заголовку X-User-Id (UUID).
// В MVP пользователь создаётся лениво по этому id (см. CartStore.AddItem),
// в продакшене заголовок заменит токен авторизации Авито.
func (s *Server) withUser(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, err := uuid.Parse(r.Header.Get("X-User-Id"))
		if err != nil {
			writeProblem(w, http.StatusUnauthorized, problemTypeUnauth,
				"Не авторизован", "Заголовок X-User-Id обязателен и должен быть UUID")
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), userIDKey{}, id)))
	}
}

// userID достаёт идентификатор пользователя, проставленный withUser.
func userID(ctx context.Context) uuid.UUID {
	id, _ := ctx.Value(userIDKey{}).(uuid.UUID)
	return id
}

// merchantIDKey — типизированный ключ контекста (id заведения).
type merchantIDKey struct{}

// withApiKey аутентифицирует заведение по заголовку X-Api-Key: разрешает
// запрос дальше только при известном ключе. В контекст кладём лишь id —
// хендлеры читают свежие данные из хранилища, а не копию из middleware.
func (s *Server) withApiKey(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("X-Api-Key")
		if key == "" {
			writeProblem(w, http.StatusUnauthorized, problemTypeUnauth,
				"Не авторизован", "Заголовок X-Api-Key обязателен")
			return
		}
		m, err := s.merchant.GetByAPIKey(r.Context(), key)
		if err != nil {
			if errors.Is(err, domain.ErrNotFound) {
				// Неизвестный ключ — 401, а не 404: не раскрываем,
				// существует ли заведение.
				writeProblem(w, http.StatusUnauthorized, problemTypeUnauth,
					"Не авторизован", "Неизвестный X-Api-Key")
				return
			}
			writeError(w, err)
			return
		}
		next(w, r.WithContext(context.WithValue(r.Context(), merchantIDKey{}, m.ID)))
	}
}

// merchantID достаёт идентификатор заведения, проставленный withApiKey.
func merchantID(ctx context.Context) uuid.UUID {
	id, _ := ctx.Value(merchantIDKey{}).(uuid.UUID)
	return id
}

// withInternalToken пропускает запросы с корректным X-Internal-Token
// (провижининг заведений, /internal/v1). Сравнение constant-time —
// токен не сверяется по-байтово с ранним выходом. Пустой сконфигурированный
// токен закрывает API: любой запрос получает 401.
func (s *Server) withInternalToken(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		got := r.Header.Get("X-Internal-Token")
		if s.internalToken == "" ||
			subtle.ConstantTimeCompare([]byte(got), []byte(s.internalToken)) != 1 {
			writeProblem(w, http.StatusUnauthorized, problemTypeUnauth,
				"Не авторизован", "Заголовок X-Internal-Token обязателен и должен совпадать")
			return
		}
		next(w, r)
	}
}

// statusWriter запоминает статус ответа для лога запроса.
type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

// withLogging логирует каждый запрос: метод, путь, статус, длительность.
func (s *Server) withLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}

		next.ServeHTTP(sw, r)

		s.log.Info("http request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", sw.status,
			"duration", time.Since(start).String(),
			"remote", r.RemoteAddr,
		)
	})
}

// withRecover не даёт панике в хендлере уронить процесс:
// клиент получает 500, стек уходит в лог.
func (s *Server) withRecover(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.log.Error("panic в обработчике",
					"error", rec,
					"stack", string(debug.Stack()),
					"path", r.URL.Path,
				)
				writeProblem(w, http.StatusInternalServerError,
					problemTypeInternal, "Внутренняя ошибка", "")
			}
		}()
		next.ServeHTTP(w, r)
	})
}
