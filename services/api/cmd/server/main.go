// Command server runs the vyracom control plane.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/getsentry/sentry-go"
	sentryhttp "github.com/getsentry/sentry-go/http"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"vyracom/migrations"
	"vyracom/services/api/internal/auth"
	"vyracom/services/api/internal/livekit"
	"vyracom/services/api/internal/rooms"
)

func main() {
	sentryErr := sentry.Init(sentryOptions())
	slog.SetDefault(slog.New(logHandler()))
	if sentryErr != nil {
		slog.Error("sentry disabled", "err", sentryErr)
	}
	err := run()
	if err != nil {
		slog.Error("server stopped", "err", err)
	}
	sentry.Flush(2 * time.Second)
	if err != nil {
		os.Exit(1)
	}
}

func required(name string) string {
	v := os.Getenv(name)
	if v == "" {
		slog.Error("missing environment variable", "name", name)
		os.Exit(1)
	}
	return v
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	origin := required("PUBLIC_ORIGIN") // for example https://app.example.com
	secret := required("APP_SECRET")
	if len(secret) < 32 {
		return errors.New("APP_SECRET must be at least 32 characters")
	}
	db, err := pgxpool.New(ctx, required("DATABASE_URL"))
	if err != nil {
		return err
	}
	defer db.Close()
	if err := migrations.Apply(ctx, db); err != nil {
		return err
	}

	svc := &rooms.Service{
		DB:     db,
		Media:  livekit.New(required("LIVEKIT_URL"), required("LIVEKIT_API_KEY"), required("LIVEKIT_API_SECRET")),
		Digest: auth.Digester(secret),
	}
	go svc.Run(ctx)

	// The edge proxy serves LiveKit signaling on the same origin, under /rtc.
	api := &http.Server{
		Addr: ":8080",
		Handler: sentryhttp.New(sentryhttp.Options{Repanic: true}).Handle(svc.Handler(rooms.Config{
			LiveKitURL:   "ws" + strings.TrimPrefix(origin, "http"),
			SecureCookie: strings.HasPrefix(origin, "https://"),
			TrustProxy:   os.Getenv("TRUST_PROXY") == "true",
			JoinLimit:    20,
		})),
		ReadTimeout: 10 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 2 * time.Minute,
	}
	// Metrics use their own port so the edge can never expose them.
	metrics := &http.Server{Addr: ":9090", Handler: promhttp.Handler(), ReadTimeout: 10 * time.Second}

	failed := make(chan error, 2)
	for _, srv := range []*http.Server{api, metrics} {
		go func() { failed <- srv.ListenAndServe() }()
	}
	slog.Info("listening", "addr", api.Addr)
	select {
	case err := <-failed:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	return api.Shutdown(shutdown)
}
