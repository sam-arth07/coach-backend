package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/clerk/clerk-sdk-go/v2"

	"coach-backend/internal/auth"
	"coach-backend/internal/platform/config"
	"coach-backend/internal/platform/db"
	"coach-backend/internal/platform/featureflag"
	"coach-backend/internal/platform/httpserver"
	"coach-backend/internal/platform/logger"
	"coach-backend/internal/platform/storage"
)

func main() {
	if err := run(); err != nil {
		slog.Error("fatal startup error", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	log := logger.New(cfg.Env)

	if err := httpserver.InitSentry(cfg.SentryDSN, cfg.Env); err != nil {
		log.Warn("sentry init failed, continuing without it", "error", err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := db.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	flags := featureflag.New(cfg.ConfigCatSDKKey)
	defer flags.Close()

	_ = storage.New(storage.Config{
		Endpoint:        cfg.S3Endpoint,
		Region:          cfg.S3Region,
		Bucket:          cfg.S3Bucket,
		AccessKeyID:     cfg.S3AccessKeyID,
		SecretAccessKey: cfg.S3SecretAccessKey,
		ForcePathStyle:  cfg.S3ForcePathStyle,
		PublicBaseURL:   cfg.S3PublicBaseURL,
	})

	clerk.SetKey(cfg.ClerkSecretKey)
	authRepo := auth.NewRepository(pool)
	authHandler := auth.NewHandler(authRepo)

	// Domain packages register their routes here as they land, e.g.:
	//   coach.NewHandler(coachRepo, authRepo)
	router := httpserver.NewRouter(httpserver.Options{AllowedOrigins: cfg.CORSAllowedOrigins}, authHandler)

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		log.Info("listening", "port", cfg.Port, "env", cfg.Env)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Error("server error", "error", err)
		}
	}()

	<-ctx.Done()
	log.Info("shutting down")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}
