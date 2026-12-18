package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/auth"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/catalog"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/config"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/customers"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/httpx"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/orders"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/reports"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/shifts"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/storage"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/web"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	cmd := "serve"
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}

	cfg := config.Load()
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	switch cmd {
	case "migrate":
		if err := db.RunMigrations(ctx, cfg.DatabaseURL); err != nil {
			logger.Error("migration failed", "err", err)
			os.Exit(1)
		}
		logger.Info("database migrations applied")

	case "seed-demo":
		if err := runSeedDemo(ctx, cfg, logger); err != nil {
			logger.Error("seed-demo failed", "err", err)
			os.Exit(1)
		}

	case "serve":
		if err := runServe(ctx, cfg, logger); err != nil {
			logger.Error("server exited with error", "err", err)
			os.Exit(1)
		}

	default:
		fmt.Fprintf(os.Stderr, "unknown command %q (expected: serve | migrate | seed-demo)\n", cmd)
		os.Exit(2)
	}
}

func runServe(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	pool, err := db.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	localStore, err := storage.NewLocalStore(cfg.LocalStorageDir)
	if err != nil {
		return err
	}
	var mediaStore storage.Store = localStore
	if cfg.S3Endpoint != "" && cfg.S3Bucket != "" {
		s3Store, err := storage.NewS3Store(storage.S3Config{
			Endpoint:        cfg.S3Endpoint,
			Bucket:          cfg.S3Bucket,
			Region:          cfg.S3Region,
			AccessKeyID:     cfg.S3AccessKeyID,
			SecretAccessKey: cfg.S3SecretAccessKey,
		})
		if err != nil {
			return err
		}
		mediaStore = s3Store
	}

	authSvc := auth.NewService(pool, cfg.TrialDays)
	catalogSvc := catalog.NewService(pool, mediaStore)
	customerSvc := customers.NewService(pool)
	orderSvc := orders.NewService(pool, cfg.FeatureGates)
	shiftSvc := shifts.NewService(pool)
	reportSvc := reports.NewService(pool)

	router := httpx.NewRouterWithDeps(cfg, httpx.RouterDeps{
		Pinger:      pool,
		Auth:        authSvc,
		Catalog:     catalogSvc,
		Customers:   customerSvc,
		Orders:      orderSvc,
		Shifts:      shiftSvc,
		Reports:     reportSvc,
		MediaStore:  mediaStore,
		MediaServer: localStore.FileServer(),
		StaticFS:    web.StaticFS,
	})

	srv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("serambi-pos listening", "addr", srv.Addr, "saas_mode", cfg.SaasMode)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return srv.Shutdown(shutdownCtx)
	}
}

func runSeedDemo(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	pool, err := db.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	authSvc := auth.NewService(pool, cfg.TrialDays)
	res, err := authSvc.RegisterTenantOwner(ctx, auth.RegisterInput{
		StoreName: "TOKO SERAMBI BERKAH DEMO",
		FullName:  "Owner Demo",
		Email:     "owner@demo.local",
		Phone:     "081200001111",
		Password:  "serambi1234",
	})
	if errors.Is(err, auth.ErrEmailTaken) {
		logger.Info("demo owner already seeded", "email", "owner@demo.local")
		return nil
	}
	if err != nil {
		return err
	}
	logger.Info("demo tenant seeded", "tenant_slug", res.Principal.TenantSlug, "email", res.Principal.Email)
	return nil
}
