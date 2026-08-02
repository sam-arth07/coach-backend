// Package httpserver builds the root chi router and shared middleware chain.
// Domain packages (internal/coach, internal/auth, ...) mount their own
// sub-routers onto it via RouteRegistrar.
package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/go-chi/cors"
	"github.com/jackc/pgx/v5/pgxpool"
)

// RouteRegistrar is implemented by each domain package to mount its routes.
type RouteRegistrar interface {
	RegisterRoutes(r chi.Router)
}

type Options struct {
	AllowedOrigins []string
	// DB is optional. If set, /readyz checks it's actually reachable
	// (bounded, so a down DB fails that check fast rather than hanging).
	// /healthz stays a pure liveness check with no DB dependency, so a
	// transient DB blip doesn't flap the whole service down on a host
	// (Render, etc.) that uses healthCheckPath for liveness.
	DB *pgxpool.Pool
}

func NewRouter(opts Options, registrars ...RouteRegistrar) *chi.Mux {
	r := chi.NewRouter()

	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(middleware.Recoverer)
	r.Use(SentryMiddleware())
	r.Use(RequestLogger)
	r.Use(middleware.Timeout(30 * time.Second))
	r.Use(cors.Handler(cors.Options{
		AllowedOrigins:   opts.AllowedOrigins,
		AllowedMethods:   []string{"GET", "POST", "PUT", "PATCH", "DELETE", "OPTIONS"},
		AllowedHeaders:   []string{"Authorization", "Content-Type"},
		AllowCredentials: true,
		MaxAge:           300,
	}))

	r.Get("/healthz", healthCheck)
	r.Get("/readyz", readyCheck(opts.DB))

	for _, reg := range registrars {
		reg.RegisterRoutes(r)
	}

	return r
}

func healthCheck(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

// readyCheck pings the DB with a short bound (separate from any per-request
// timeout) so "is Postgres actually reachable" is a fast, direct question to
// ask instead of inferring it from a slow, generic request timeout.
func readyCheck(pool *pgxpool.Pool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		if pool == nil {
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "db": "unchecked"})
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()

		if err := pool.Ping(ctx); err != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			_ = json.NewEncoder(w).Encode(map[string]string{"status": "unavailable", "db": "unreachable"})
			return
		}

		w.WriteHeader(http.StatusOK)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "ok", "db": "ok"})
	}
}
