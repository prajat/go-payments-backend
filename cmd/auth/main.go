package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/prajat/go-payments-backend/db"
	"github.com/prajat/go-payments-backend/internal/auth"
	"github.com/prajat/go-payments-backend/internal/platform/authn"
	"github.com/prajat/go-payments-backend/internal/platform/config"
	"github.com/prajat/go-payments-backend/internal/platform/health"
	"github.com/prajat/go-payments-backend/internal/platform/httpx"
	"github.com/prajat/go-payments-backend/internal/platform/logging"
	"github.com/prajat/go-payments-backend/internal/platform/mtls"
	"github.com/prajat/go-payments-backend/internal/platform/postgres"
	"github.com/prajat/go-payments-backend/internal/platform/telemetry"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// version is stamped at build time: go build -ldflags "-X main.version=v1.2.3".
var version = "dev"

func main() {
	healthcheck := flag.Bool("healthcheck", false, "exit 0 if the service is ready: for Docker")
	migrate := flag.Bool("migrate", false, "apply the database migrations, and exit")
	flag.Parse()
	cfg, err := loadConfig(config.New(os.LookupEnv))
	if err != nil {
		// There's no logger yet: its settings are part of config.
		fmt.Fprintln(os.Stderr, "auth:", err)
		os.Exit(2)
	}

	// Docker's health check: the binary checks itself, then exists.
	if *healthcheck {
		if err := health.Probe(cfg.HTTPAddr); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	logger := logging.New(os.Stdout, logging.Options{
		Service: "auth",
		Version: version,
		Level:   cfg.LogLevel,
		Format:  cfg.LogFormat,
	})
	// Code that logs through the slog package functions gets our logger too.
	slog.SetDefault(logger)
	logger.Info("starting", "env", cfg.Env, "log_level", cfg.LogLevel.String())

	// Apply the migrations, then exit: the one-shot step before a new version
	// starts, in Compose, and in Kubernetes.
	if *migrate {
		version, err := postgres.Migrate(cfg.DatabaseURL, db.Migrations("auth"))
		if err != nil {
			logger.Error("migrate", "err", err)
			os.Exit(1)
		}
		logger.Info("database migrated", "schema_version", version)
		return
	}

	stopTracing, err := telemetry.Setup(context.Background(),
		telemetry.Options{Service: "auth", Version: version, Env: cfg.Env})
	if err != nil {
		logger.Error("telemetry", "err", err)
		os.Exit(1)
	}
	pool, err := postgres.NewPool(context.Background(), cfg.DatabaseURL, int32(cfg.DBMaxConns))
	if err != nil {
		logger.Error("connect to postgres", "err", err)
		os.Exit(1)
	}
	logger.Info("connected to postgres", "max_conns", pool.Config().MaxConns)

	// The Private key signs access tokens. without it, we can't do our job.
	key, err := auth.ReadPrivateKey(cfg.PrivateKeyFile)
	if err != nil {
		logger.Error("read signing key", "err", err)
		os.Exit(1)
	}
	signer := auth.NewSigner(key, cfg.AccessTTL)
	logger.Info("signing key loaded", "kid", authn.KeyID(signer.PublicKey()))

	certs, err := mtls.Load(cfg.TLSDir)
	if err != nil {
		logger.Error("load certificates", "err", err)
		os.Exit(1)
	}

	mux := http.NewServeMux()
	probes := health.New(logger, map[string]health.Check{"postgres": pool.Ping})
	probes.Register(mux)
	mux.Handle("GET /metrics", promhttp.Handler())

	// The auth API, and a JSON 404 for everything else
	svc := auth.NewService(pool, signer, cfg.RefreshTTL)
	handler := auth.NewHandler(svc, authn.NewVerifier(signer.PublicKey()))
	handler.Register(mux)
	// Users' email addresses, over mTLS: only the notification service may ask.
	internal := http.NewServeMux()
	handler.RegisterInternal(internal)
	internal.HandleFunc("/", httpx.NotFound)
	mux.Handle("/internal/", mtls.Allow("notification")(httpx.Routes(internal)))
	mux.HandleFunc("/", httpx.NotFound)

	srv := &http.Server{
		Addr: cfg.HTTPAddr,
		Handler: httpx.Chain(
			httpx.Routes(mux),
			httpx.Observe(),
			httpx.RequestID,
			httpx.AccessLog(logger),
			httpx.Recover(logger),
		),
		ReadHeaderTimeout: 5 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		logger.Info("auth service listening", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server failed", "err", err)
			os.Exit(1)
		}
	}()

	// The internal port: the same routes, over mTLS.
	go func() {
		lis, err := tls.Listen("tcp", cfg.InternalAddr, certs.Server())
		if err == nil {
			err = srv.Serve(lis)
		}
		if !errors.Is(err, http.ErrServerClosed) {
			logger.Error("internal server failed", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down gracefully")
	probes.Drain(cfg.DrainDelay)

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()

	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("shutdown failed", "err", err)
	}
	logger.Info("server stopped")

	// Close the pool last: requests that were still finishing needed it.
	pool.Close()
	logger.Info("database pool closed")

	if err := stopTracing(shutdownCtx); err != nil {
		logger.Error("flush traces", "err", err)
	}
}
