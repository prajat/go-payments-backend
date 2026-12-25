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

	"github.com/prajat/go-payments-backend/internal/gateway"
	"github.com/prajat/go-payments-backend/internal/platform/authn"
	"github.com/prajat/go-payments-backend/internal/platform/config"
	"github.com/prajat/go-payments-backend/internal/platform/debug"
	"github.com/prajat/go-payments-backend/internal/platform/health"
	"github.com/prajat/go-payments-backend/internal/platform/logging"
	"github.com/prajat/go-payments-backend/internal/platform/mtls"
	"github.com/prajat/go-payments-backend/internal/platform/redis"
	"github.com/prajat/go-payments-backend/internal/platform/telemetry"
	"github.com/prajat/go-payments-backend/internal/wallet/walletclient"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"google.golang.org/grpc/credentials"
)

// Version is stamped at build time: go build -ldflags "-X main.version=v1.2.3".
var version = "dev"

func main() {
	healthcheck := flag.Bool("healthcheck", false, "exit 0 if the service is ready: for Docker")
	flag.Parse()

	cfg, err := loadConfig(config.New(os.LookupEnv))
	if err != nil {
		// there's no logger yet: its settings are part of config.
		fmt.Fprintln(os.Stderr, "gateway:", err)
		os.Exit(2)
	}

	// Docker's health check: the binary checks itself, then exists.
	if *healthcheck {
		if err := health.Probe(cfg.MetricsAddr); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	logger := logging.New(os.Stdout, logging.Options{
		Service: "gateway",
		Version: version,
		Level:   cfg.LogLevel,
		Format:  cfg.LogFormat,
	})
	slog.SetDefault(logger)
	logger.Info("starting", "env", cfg.Env, "log_level", cfg.LogLevel.String())

	stopTracing, err := telemetry.Setup(context.Background(), telemetry.Options{Service: "gateway", Version: version, Env: cfg.Env})
	if err != nil {
		logger.Error("telemetry", "err", err)
		os.Exit(1)
	}

	pub, err := authn.ReadPublicKey(cfg.PublicKeyFile)
	if err != nil {
		logger.Error("read auth public key", "err", err)
		os.Exit(1)
	}

	// Redis only holds rate limits. Down, it costs us the limits, not the API.
	rdb, err := redis.NewClient(cfg.RedisURL)
	if err != nil {
		logger.Error("connect to redis", "err", err)
		os.Exit(1)
	}

	// One client for the whole process: every request shares it connection,
	// over mTLS, The wallet knows us by our certificate.
	certs, err := mtls.Load(cfg.TLSDir)
	if err != nil {
		logger.Error("load certificates", "err", err)
		os.Exit(1)
	}
	wallet, err := walletclient.New(cfg.WalletAddr, credentials.NewTLS(certs.Client("wallet")), 5*time.Second)
	if err != nil {
		logger.Error("wallet client", "err", err)
		os.Exit(1)
	}

	srv := &http.Server{
		Addr: cfg.HTTPAddr,
		Handler: gateway.New(gateway.Config{
			AuthURL:   cfg.AuthURL,
			Transfers: cfg.TransferURL,
			Webhooks:  cfg.WebhookURL,
			WalletAPI: cfg.WalletURL,
			Wallet:    wallet,
			Verifier:  authn.NewVerifier(pub),
			Redis:     rdb,
			IPLimit:   cfg.IPLimit,
			UserLimit: cfg.UserLimit,
			Origins:   cfg.Origins,
			Logger:    logger,
		}),
		// We face the internet: every phase of a request has a limit.
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	// Metrics and probes, on port of their own: the gateway's port faaces the
	// internet. It checks nothing else: if it checked the services behind it,
	// one of them down would take every gateway out with it.
	probes := health.New(logger, nil)
	ops := http.NewServeMux()
	ops.Handle("GET /metrics", promhttp.Handler())
	ops.Handle("/internal/debug/", mtls.Allow("ops")(debug.Handler()))
	probes.Register(ops)
	metrics := &http.Server{
		Addr:              cfg.MetricsAddr,
		Handler:           ops,
		ReadHeaderTimeout: 5 * time.Second,
	}
	go func() {
		if err := metrics.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("metrics server failed", "err", err)
			os.Exit(1)
		}
	}()
	// The same mux over mTLS, on the internal port: the only way to the
	// profiler, which mtls.Allow keeps for our ops tools.
	go func() {
		lis, err := tls.Listen("tcp", cfg.InternalAddr, certs.Server())
		if err == nil {
			err = metrics.Serve(lis)
		}
		if !errors.Is(err, http.ErrServerClosed) {
			logger.Error("internal server failed", "err", err)
			os.Exit(1)
		}
	}()

	go func() {
		logger.Info("gateway listening", "addr", srv.Addr, "auth", cfg.AuthURL.String(), "wallet", cfg.WalletAddr, "transfer", cfg.TransferURL.String())
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server failed", "err", err)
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
	metrics.Shutdown(shutdownCtx)
	logger.Info("erver stopped")

	wallet.Close()
	rdb.Close()
	logger.Info("wallet and redis clients closed")
	if err := stopTracing(shutdownCtx); err != nil {
		logger.Error("flush traces", "err", err)
	}
}
