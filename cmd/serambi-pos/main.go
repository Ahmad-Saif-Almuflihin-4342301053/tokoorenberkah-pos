package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/auth"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/catalog"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/config"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/customers"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/db"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/httpx"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/opname"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/orders"
	"github.com/Ahmad-Saif-Almuflihin-4342301053/serambi-pos/internal/purchases"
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

	mediaStore, mediaServer, mediaPresigner, mediaTTL, err := initMediaStorage(cfg)
	if err != nil {
		return err
	}

	authSvc := auth.NewService(pool, cfg.TrialDays)
	catalogSvc := catalog.NewService(pool, mediaStore)
	customerSvc := customers.NewService(pool)
	orderSvc := orders.NewService(pool, cfg.FeatureGates)
	purchasesSvc := purchases.NewService(pool, mediaStore)
	if cfg.NotaAIEnabled && cfg.DahonoAPIKey != "" {
		extractClient, err := purchases.NewDahonoClient(purchases.DahonoClientConfig{
			APIURL:        cfg.DahonoAPIURL,
			APIKey:        cfg.DahonoAPIKey,
			PrimaryModel:  cfg.NotaAIPrimaryModel,
			FallbackModel: cfg.NotaAIFallbackModel,
			Timeout:       time.Duration(cfg.NotaAITimeoutSec) * time.Second,
		})
		if err != nil {
			logger.Warn("nota ai extractor disabled due to invalid config", "err", err)
		} else {
			purchasesSvc.SetExtractor(purchases.NewExtractorRuntime(ctx, extractClient, true))
		}
	}
	if err := purchasesSvc.RecoverStaleExtractions(ctx); err != nil {
		logger.Warn("recover stale purchase extractions failed", "err", err)
	}
	purchasesSvc.StartExtractionWorker()
	opnameSvc := opname.NewService(pool)
	shiftSvc := shifts.NewService(pool)
	reportSvc := reports.NewService(pool)

	router := httpx.NewRouterWithDeps(cfg, httpx.RouterDeps{
		Pinger:          pool,
		Auth:            authSvc,
		Catalog:         catalogSvc,
		Customers:       customerSvc,
		Orders:          orderSvc,
		Opname:          opnameSvc,
		Purchases:       purchasesSvc,
		Shifts:          shiftSvc,
		Reports:         reportSvc,
		MediaStore:      mediaStore,
		MediaServer:     mediaServer,
		MediaPresigner:  mediaPresigner,
		MediaPresignTTL: mediaTTL,
		StaticFS:        web.StaticFS,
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
		err := srv.Shutdown(shutdownCtx)
		purchasesSvc.WaitExtractions(shutdownCtx)
		return err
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

func initMediaStorage(cfg config.Config) (storage.Store, http.Handler, storage.Presigner, time.Duration, error) {
	switch strings.ToLower(strings.TrimSpace(cfg.StorageDriver)) {
	case "", "local":
		localStore, err := storage.NewLocalStore(cfg.LocalStorageDir)
		if err != nil {
			return nil, nil, nil, 0, err
		}
		return localStore, localStore.FileServer(), nil, 0, nil
	case "s3", "r2":
		ttl := time.Duration(cfg.S3PresignTTLSeconds) * time.Second
		s3Store, err := storage.NewS3Store(storage.S3Config{
			Endpoint:         cfg.S3Endpoint,
			Bucket:           cfg.S3Bucket,
			Region:           cfg.S3Region,
			AccessKeyID:      cfg.S3AccessKeyID,
			SecretAccessKey:  cfg.S3SecretAccessKey,
			DisablePathStyle: !cfg.S3UsePathStyle,
			PresignTTL:       ttl,
		})
		if err != nil {
			return nil, nil, nil, 0, err
		}
		return s3Store, nil, s3Store, ttl, nil
	default:
		return nil, nil, nil, 0, fmt.Errorf("unknown storage driver %q", cfg.StorageDriver)
	}
}
