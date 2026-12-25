package main

import (
	"context"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/clerk/clerk-sdk-go/v2"

	schema "coach-backend/db"
	"coach-backend/internal/account"
	"coach-backend/internal/admin"
	"coach-backend/internal/auth"
	"coach-backend/internal/booking"
	"coach-backend/internal/coach"
	"coach-backend/internal/coachee"
	"coach-backend/internal/interest"
	"coach-backend/internal/jobs"
	"coach-backend/internal/media"
	"coach-backend/internal/messaging"
	"coach-backend/internal/platform/config"
	"coach-backend/internal/platform/db"
	"coach-backend/internal/platform/featureflag"
	"coach-backend/internal/platform/httpserver"
	"coach-backend/internal/platform/logger"
	"coach-backend/internal/platform/storage"
	"coach-backend/internal/review"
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

	migrations, err := fs.Sub(schema.Migrations, "migrations")
	if err != nil {
		return err
	}
	if err := db.Migrate(cfg.DatabaseURL, migrations, log); err != nil {
		return err
	}

	pool, err := db.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	flags := featureflag.New(cfg.ConfigCatSDKKey)
	defer flags.Close()

	photos, err := photoStore(cfg)
	if err != nil {
		return err
	}
	log.Info("photo storage", "type", fmt.Sprintf("%T", photos))
	photoRefs := storage.NewRefs("")
	if cfg.S3Bucket != "" {
		photoRefs = storage.NewRefs(cfg.S3PublicBaseURL)
	}

	clerk.SetKey(cfg.ClerkSecretKey)
	authRepo := auth.NewRepository(pool)
	messagingRepo := messaging.NewRepository(pool)
	coachRepo := coach.NewRepository(pool, photoRefs)

	coacheeRepo := coachee.NewRepository(pool)
	interestRepo := interest.NewRepository(pool, messagingRepo)
	reviewRepo := review.NewRepository(pool)
	bookingRepo := booking.NewRepository(pool, messagingRepo, coachRepo)
	// A package that stores anything about a person belongs in this list.
	accounts := account.NewService(pool, authRepo, photos, bookingRepo, interestRepo, reviewRepo, coachRepo, coacheeRepo)

	scheduler := jobs.NewScheduler(jobs.NewResponsivenessJob(pool), accounts)
	scheduler.Start()

	router := httpserver.NewRouter(httpserver.Options{AllowedOrigins: cfg.CORSAllowedOrigins, DB: pool},
		auth.NewHandler(authRepo),
		account.NewHandler(accounts),
		coach.NewHandler(coachRepo, authRepo, coach.WithFeatureFlags(flags)),
		coachee.NewHandler(coacheeRepo, authRepo, photoRefs),
		media.NewHandler(photos, photoRefs, authRepo),
		interest.NewHandler(interestRepo, authRepo),
		review.NewHandler(reviewRepo, authRepo),
		messaging.NewHandler(messagingRepo, authRepo),
		booking.NewHandler(bookingRepo, authRepo, photoRefs),
		admin.NewHandler(pool, cfg.AdminAPIKey),
	)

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
	err = srv.Shutdown(shutdownCtx)
	scheduler.Stop() // must run before the deferred pool.Close() above
	return err
}

func photoStore(cfg config.Config) (storage.Store, error) {
	switch {
	case cfg.S3Bucket != "":
		return storage.NewS3(storage.S3Config{
			Endpoint:        cfg.S3Endpoint,
			Region:          cfg.S3Region,
			Bucket:          cfg.S3Bucket,
			AccessKeyID:     cfg.S3AccessKeyID,
			SecretAccessKey: cfg.S3SecretAccessKey,
			ForcePathStyle:  cfg.S3ForcePathStyle,
		}), nil
	case cfg.IsLocal():
		return storage.NewDisk(cfg.MediaDir)
	default:
		return storage.Unavailable{}, nil
	}
}
