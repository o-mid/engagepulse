package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"time"

	"google.golang.org/grpc"

	engagepulsev1 "github.com/o-mid/engagepulse/internal/api/gen/engagepulse/v1"
	"github.com/o-mid/engagepulse/internal/api/grpcapi"
	"github.com/o-mid/engagepulse/internal/api/httpapi"
	"github.com/o-mid/engagepulse/internal/config"
	"github.com/o-mid/engagepulse/internal/kafka"
	"github.com/o-mid/engagepulse/internal/metrics"
	"github.com/o-mid/engagepulse/internal/outbox"
	"github.com/o-mid/engagepulse/internal/store"
	"github.com/o-mid/engagepulse/internal/tracing"
	"github.com/o-mid/engagepulse/internal/worker"
)

type App struct {
	logger *slog.Logger
	store  *store.Store
	cfg    config.Config
}

func New(cfg config.Config) *App {
	level := slog.LevelInfo
	switch cfg.LogLevel {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	return &App{cfg: cfg, logger: logger}
}

func (a *App) Run(ctx context.Context) error {
	tp, err := tracing.Setup()
	if err != nil {
		return fmt.Errorf("tracing: %w", err)
	}
	defer func() { _ = tp.Shutdown(context.Background()) }()

	st, err := store.Open(ctx, a.cfg.DatabaseURL)
	if err != nil {
		return err
	}
	a.store = st
	defer a.store.Close()

	if err = a.store.Migrate(ctx); err != nil {
		return fmt.Errorf("migrate: %w", err)
	}

	// Normal events and failed-event copies use two different Kafka topics.
	pub := kafka.NewProducer(a.cfg.KafkaBrokers, a.cfg.KafkaTopic)
	defer func() { _ = pub.Close() }()

	dlq := kafka.NewProducer(a.cfg.KafkaBrokers, a.cfg.KafkaDLQTopic)
	defer func() { _ = dlq.Close() }()

	outboxPub := outbox.NewPublisher(a.store, pub, a.logger)

	w := worker.New(a.store, a.logger)
	w.SetFailInject(a.cfg.FailInject)
	if a.cfg.FailInject {
		metrics.FailInject.Set(1)
	}
	consumer := kafka.NewConsumer(a.cfg.KafkaBrokers, a.cfg.KafkaTopic, "engagepulse-workers", a.logger, w.Handle, dlq)
	defer func() { _ = consumer.Close() }()

	api := httpapi.New(a.store, a.store, a.logger)
	api.SetDLQ(kafka.NewInspector(a.cfg.KafkaBrokers, a.cfg.KafkaDLQTopic))
	api.SetReady(func(ctx context.Context) error {
		return kafka.Ping(ctx, a.cfg.KafkaBrokers)
	})
	srv := &http.Server{
		Addr:              a.cfg.HTTPAddr,
		Handler:           api.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 16,
	}

	grpcSrv := grpc.NewServer(grpc.UnaryInterceptor(grpcapi.APIKeyUnaryInterceptor(a.store)))
	engagepulsev1.RegisterPlayerServiceServer(grpcSrv, grpcapi.New(a.store))
	lis, err := net.Listen("tcp", a.cfg.GRPCAddr)
	if err != nil {
		return fmt.Errorf("listen grpc: %w", err)
	}

	errCh := make(chan error, 4)
	go func() {
		a.logger.Info("http listening", "addr", a.cfg.HTTPAddr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()
	go func() {
		a.logger.Info("grpc listening", "addr", a.cfg.GRPCAddr)
		if err := grpcSrv.Serve(lis); err != nil {
			errCh <- err
		}
	}()
	go func() {
		if err := outboxPub.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			errCh <- err
		}
	}()
	go func() {
		if err := consumer.Run(ctx); err != nil && !errors.Is(err, context.Canceled) {
			errCh <- err
		}
	}()

	a.logger.Info("engagepulse ready",
		"http_addr", a.cfg.HTTPAddr,
		"grpc_addr", a.cfg.GRPCAddr,
		"kafka_topic", a.cfg.KafkaTopic,
		"kafka_dlq_topic", a.cfg.KafkaDLQTopic,
		"fail_inject", a.cfg.FailInject,
	)

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), a.cfg.ShutdownTTL)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
		grpcSrv.GracefulStop()
		return fmt.Errorf("shutdown: %w", ctx.Err())
	case err := <-errCh:
		return err
	}
}

func (a *App) Logger() *slog.Logger {
	return a.logger
}

func (a *App) Store() *store.Store {
	return a.store
}
