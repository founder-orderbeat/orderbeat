package main

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/orderbeat/backend-api/backend/internal/config"
	"github.com/orderbeat/backend-api/backend/internal/db"
	"github.com/orderbeat/backend-api/backend/internal/httpapi"
)

func main() {
	cfg := config.Load()
	if err := cfg.Validate(); err != nil {
		log.Fatalf("[BACKEND_API] invalid configuration: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	store, err := db.New(ctx, cfg.DatabaseURL)
	if err != nil {
		log.Fatalf("[BACKEND_API] failed to connect postgres: %v", err)
	}
	defer store.Close()

	// Company data is kept apart by row-level security. Refuse to serve if the
	// database login is exempt from it (e.g. the RDS master or the tables' owner).
	if login, open, err := store.TablesWithoutRowSecurity(ctx); err != nil {
		log.Fatalf("[BACKEND_API] could not check row-level security: %v", err)
	} else if len(open) > 0 {
		msg := fmt.Sprintf("[BACKEND_API] database login %q is not held to row-level security on %d table(s) (%s ...); "+
			"companies' data would not be kept apart. Use the limited app login (orderbeat_api) in DATABASE_URL; see DEPLOYMENT_RUNBOOK.md",
			login, len(open), strings.Join(open[:min(3, len(open))], ", "))
		if cfg.IsDev() {
			log.Print(msg + " [dev: continuing]")
		} else {
			log.Fatal(msg)
		}
	}

	srv := httpapi.NewServer(cfg, store)
	srv.StartPlanScheduler(ctx) // builds reps' plans overnight for the morning sync
	srv.StartDemoScheduler(ctx) // rebuilds the demo workspace nightly, once it exists
	httpSrv := &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       60 * time.Second, // allows a 40 MiB TDL build upload on a slow link
		WriteTimeout:      90 * time.Second, // AI calls can take ~20s; CSV exports stream
		IdleTimeout:       120 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	go func() {
		log.Printf("[BACKEND_API] OrderBeat listening on :%s (env=%s)", cfg.Port, cfg.AppEnv)
		if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("[BACKEND_API] listen error: %v", err)
		}
	}()

	<-ctx.Done()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(shutdownCtx)
}
