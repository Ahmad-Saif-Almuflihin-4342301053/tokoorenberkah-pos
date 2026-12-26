package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"sync/atomic"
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

	case "extract-backfill":
		if err := runExtractBackfill(ctx, cfg, logger, os.Args[2:]); err != nil {
			logger.Error("extract-backfill failed", "err", err)
			os.Exit(1)
		}

	case "extract-recheck":
		if err := runExtractRecheck(ctx, cfg, logger, os.Args[2:]); err != nil {
			logger.Error("extract-recheck failed", "err", err)
			os.Exit(1)
		}

	default:
		fmt.Fprintf(os.Stderr, "unknown command %q (expected: serve | migrate | seed-demo | extract-backfill | extract-recheck)\n", cmd)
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

func runExtractBackfill(ctx context.Context, cfg config.Config, logger *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("extract-backfill", flag.ContinueOnError)
	limit := fs.Int("limit", 0, "maximum number of purchase sessions to process (0 = all)")
	concurrency := fs.Int("concurrency", 1, "number of concurrent extraction workers")
	delayMs := fs.Int("delay-ms", 4000, "delay in milliseconds between jobs per worker")
	dryRun := fs.Bool("dry-run", false, "list candidate sessions without calling AI API")
	onlyUnextracted := fs.Bool("only-unextracted", true, "only include purchases without active/completed extraction")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *concurrency < 1 {
		*concurrency = 1
	}
	if *delayMs < 0 {
		*delayMs = 0
	}

	pool, err := db.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	var mediaStore storage.Store
	if !*dryRun {
		mediaStore, _, _, _, err = initMediaStorage(cfg)
		if err != nil {
			return err
		}
	}

	purchasesSvc := purchases.NewService(pool, mediaStore)
	candidates, err := purchasesSvc.ListBackfillCandidates(ctx, *limit, *onlyUnextracted)
	if err != nil {
		return err
	}

	totalPhotos := 0
	for _, c := range candidates {
		totalPhotos += c.PhotoCount
	}
	logger.Info("extract-backfill candidates loaded",
		"sessions", len(candidates),
		"total_photos", totalPhotos,
		"dry_run", *dryRun,
		"only_unextracted", *onlyUnextracted,
		"limit", *limit,
		"concurrency", *concurrency,
		"delay_ms", *delayMs,
	)

	if *dryRun {
		for i, c := range candidates {
			fmt.Printf("%d. purchase_id=%s tenant_id=%s date=%s photos=%d category=%s latest_status=%s\n",
				i+1, c.PurchaseID.String(), c.TenantID.String(), c.PurchaseDate, c.PhotoCount, c.ExpenseCategory, c.LatestStatus)
		}
		return nil
	}

	if cfg.DahonoAPIKey == "" {
		return errors.New("DAHONO_API_KEY wajib diisi untuk menjalankan extract-backfill (atau gunakan --dry-run)")
	}
	extractClient, err := purchases.NewDahonoClient(purchases.DahonoClientConfig{
		APIURL:        cfg.DahonoAPIURL,
		APIKey:        cfg.DahonoAPIKey,
		PrimaryModel:  cfg.NotaAIPrimaryModel,
		FallbackModel: cfg.NotaAIFallbackModel,
		Timeout:       time.Duration(cfg.NotaAITimeoutSec) * time.Second,
	})
	if err != nil {
		return fmt.Errorf("init dahono client: %w", err)
	}
	purchasesSvc.SetExtractor(purchases.NewExtractorRuntime(ctx, extractClient, true))

	if len(candidates) == 0 {
		return nil
	}

	workCh := make(chan purchases.BackfillCandidate)
	var succeeded, failed atomic.Int64
	var wg sync.WaitGroup
	delay := time.Duration(*delayMs) * time.Millisecond

	for w := 0; w < *concurrency; w++ {
		wg.Add(1)
		go func(workerID int) {
			defer wg.Done()
			first := true
			for cand := range workCh {
				if ctx.Err() != nil {
					return
				}
				if !first && delay > 0 {
					timer := time.NewTimer(delay)
					select {
					case <-ctx.Done():
						timer.Stop()
						return
					case <-timer.C:
					}
				}
				first = false

				res, runErr := purchasesSvc.RunExtractionSync(ctx, cand.TenantID, cand.PurchaseID)
				if runErr != nil {
					failed.Add(1)
					logger.Error("backfill extraction error",
						"worker", workerID,
						"purchase_id", cand.PurchaseID.String(),
						"err", runErr,
					)
					continue
				}
				if res.Status == "FAILED" {
					failed.Add(1)
				} else {
					succeeded.Add(1)
				}
				logger.Info("backfill extraction finished",
					"worker", workerID,
					"purchase_id", cand.PurchaseID.String(),
					"status", res.Status,
					"hard_flags", len(res.HardFlags),
					"error", res.ErrorMessage,
				)
			}
		}(w + 1)
	}

feedLoop:
	for _, cand := range candidates {
		select {
		case <-ctx.Done():
			break feedLoop
		case workCh <- cand:
		}
	}
	close(workCh)
	wg.Wait()

	logger.Info("extract-backfill completed",
		"total", len(candidates),
		"succeeded", succeeded.Load(),
		"failed", failed.Load(),
	)
	return ctx.Err()
}

func runExtractRecheck(ctx context.Context, cfg config.Config, logger *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("extract-recheck", flag.ContinueOnError)
	dryRun := fs.Bool("dry-run", true, "print diffs without modifying database")
	apply := fs.Bool("apply", false, "write recalculated tax_mode and totals to purchase_extractions")
	if err := fs.Parse(args); err != nil {
		return err
	}

	pool, err := db.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	doApply := *apply
	purchasesSvc := purchases.NewService(pool, nil)
	diffs, scanned, err := purchasesSvc.RecheckReadyReviewExtractions(ctx, doApply)
	if err != nil {
		return err
	}
	for _, d := range diffs {
		fmt.Println(purchases.FormatRecheckDiff(d))
	}
	logger.Info("extract-recheck completed",
		"scanned", scanned,
		"changed", len(diffs),
		"dry_run", *dryRun && !doApply,
		"applied", doApply,
	)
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
