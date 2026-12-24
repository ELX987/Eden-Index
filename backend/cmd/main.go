// Command eden-index runs the Eden Index API server and ESI ingestion worker.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"eden-index/internal/api"
	"eden-index/internal/config"
	"eden-index/internal/ingestion"
	"eden-index/internal/logbuf"
	"eden-index/internal/service"
)

func main() {
	printSchema := flag.String("print-schema", "", "print the SQL schema for a dialect (sqlite|postgres) and exit")
	runOnce := flag.String("run", "", "run a single ingestion job (static|snapshots|history|prices|rollup|contracts|sweep|mer|crossmarket|prediction|vulnerability|zkill|sde|industry|combat|combat-archive) and exit")
	flag.Parse()

	if *printSchema != "" {
		fmt.Print(service.SchemaSQL(*printSchema))
		return
	}

	// Keep recent log lines in memory for the admin panel.
	logs := logbuf.New(2000)
	log.SetOutput(io.MultiWriter(os.Stderr, logs))

	cfg := config.Load()
	if err := cfg.Validate(); err != nil {
		log.Fatalf("configuration: %v", err)
	}
	stores, err := service.OpenStores(cfg.DBDriver, service.StoreDSNs{
		Market:    cfg.DBDSN,
		Contracts: cfg.ContractsDSN,
		Industry:  cfg.IndustryDSN,
		Combat:    cfg.CombatDSN,
	})
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer func() {
		if err := stores.Close(); err != nil {
			log.Printf("database close: %v", err)
		}
	}()
	log.Printf("database ready (%s)", cfg.DBDriver)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	esi := ingestion.NewESIClient(cfg.ESIBaseURL, cfg.UserAgent, cfg.ESIRate, cfg.ESIConcurrency)
	ing := ingestion.NewIngestorWithStores(esi, stores)
	var mer *ingestion.MERImporter
	if !cfg.DisableMER {
		mer = ingestion.NewMERImporter(stores.Market, cfg.MERDir, cfg.MERBaseURL, cfg.UserAgent, cfg.MERBackfill)
	}
	var zkill *ingestion.ZkillClient
	if !cfg.DisableZkill {
		zkill = ingestion.NewZkillClient(cfg.ZkillBaseURL, cfg.UserAgent, cfg.ZkillRate)
	}
	var sde *ingestion.SDEImporter
	if !cfg.DisableSDE {
		source := cfg.SDEURL
		if cfg.SDEDir != "" {
			source = cfg.SDEDir
		}
		sde = ingestion.NewSDEImporter(stores.Industry, source, cfg.SDECache, cfg.UserAgent)
	}
	combatImp := ingestion.NewCombatImporterWithStores(stores, esi, zkill, ingestion.CombatOptions{
		MaxKillmails: cfg.CombatImportLimit,
		RefreshDays:  cfg.CombatRefreshDays,
		RefreshLimit: cfg.CombatRefreshLimit,
	})
	combatSvc := combatImp.Combat
	archiveImp := ingestion.NewZkillArchiveImporter(stores.Combat, combatSvc, esi, ingestion.ZkillArchiveOptions{
		BaseURL:         cfg.ZkillArchiveBaseURL,
		Dir:             cfg.ZkillArchiveDir,
		StartDay:        cfg.ZkillArchiveStartDay,
		MaxDaysPerRun:   cfg.ZkillArchiveMaxDays,
		MaxArchiveBytes: cfg.ZkillArchiveMaxBytes,
		UserAgent:       cfg.UserAgent,
	})
	opts := ingestion.Options{
		StaticInterval:   cfg.StaticInterval,
		SnapshotInterval: cfg.SnapshotInterval,
		HistoryInterval:  cfg.HistoryInterval,
		SnapshotRetain:   cfg.SnapshotRetain,
		HistoryWorkers:   max(cfg.ESIConcurrency/2, 2),
		AlertWebhook:     cfg.AlertWebhook,
		ContractInterval: contractInterval(cfg),
		Contracts: ingestion.ContractOptions{
			Regions:     cfg.ContractRegions,
			ItemBudget:  cfg.ContractItemBudget,
			RouteBudget: 300,
			AlertProfit: cfg.ContractAlertProfit,
		},
		HistorySweep:          cfg.HistorySweep,
		MER:                   mer,
		Zkill:                 zkill,
		ZkillLimit:            cfg.ZkillLimit,
		SDE:                   sde,
		CombatInterval:        cfg.CombatInterval,
		CombatArchiveInterval: cfg.CombatArchiveInterval,
	}
	if !cfg.DisableCombat {
		opts.Combat = combatImp
	}
	if !cfg.DisableCombat && !cfg.DisableZkill && !cfg.DisableCombatArchive && cfg.CombatArchiveInterval > 0 {
		opts.CombatArchive = archiveImp
	}
	worker := ingestion.NewWorkerWithStores(ing, stores, opts)

	if *runOnce != "" {
		if err := worker.RunOnce(ctx, *runOnce); err != nil {
			log.Fatalf("%s: %v", *runOnce, err)
		}
		return
	}

	if err := ing.ReclassifyRegions(ctx); err != nil {
		log.Printf("reclassify regions: %v", err)
	}
	if err := ing.EnsurePlexMarket(ctx); err != nil {
		log.Printf("ensure PLEX market: %v", err)
	}

	var w *ingestion.Worker
	if !cfg.DisableIngestion {
		w = worker
		w.Start(ctx)
	} else {
		log.Printf("ingestion disabled (EDEN_NO_INGEST); serving API only")
	}

	apiServer := api.NewServerWithStores(cfg, stores, ing, w)
	apiServer.Logs = logs
	apiServer.SetCombatProcess(func(ctx context.Context, jobID string) {
		if err := combatImp.ProcessJob(ctx, jobID); err != nil {
			log.Printf("combat import %s: %v", jobID, err)
		}
	})
	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           apiServer.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      90 * time.Second,
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    64 << 10,
	}
	go func() {
		log.Printf("Eden Index listening on %s", cfg.ListenAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("http: %v", err)
		}
	}()

	<-ctx.Done()
	log.Printf("shutting down…")
	httpCtx, cancelHTTP := context.WithTimeout(context.Background(), 10*time.Second)
	if err := srv.Shutdown(httpCtx); err != nil {
		log.Printf("http shutdown: %v", err)
	}
	cancelHTTP()
	if w != nil {
		workerCtx, cancelWorker := context.WithTimeout(context.Background(), 10*time.Second)
		if err := w.Shutdown(workerCtx); err != nil {
			log.Printf("worker shutdown: %v", err)
		}
		cancelWorker()
	}
}

// contractInterval is 0 (scanner off) when EDEN_NO_CONTRACTS is set.
func contractInterval(cfg *config.Config) time.Duration {
	if cfg.DisableContracts {
		return 0
	}
	return cfg.ContractInterval
}
