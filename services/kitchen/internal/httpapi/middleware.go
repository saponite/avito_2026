package httpapi

import (
	"net/http"
	"runtime/debug"
	"time"
)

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
