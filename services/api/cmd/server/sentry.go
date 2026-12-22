package main

import (
	"context"
	"errors"
	"log/slog"
	"os"

	"github.com/getsentry/sentry-go"
	sentryslog "github.com/getsentry/sentry-go/slog"
)

// sentryOptions reads the DSN, release and environment from SENTRY_DSN, SENTRY_RELEASE and SENTRY_ENVIRONMENT.
// Without a DSN nothing is sent.
func sentryOptions() sentry.ClientOptions {
	rate := 1.0
	if os.Getenv("SENTRY_ENVIRONMENT") == "production" {
		rate = 0.1
	}
	off := &sentry.KeyValueCollectionBehavior{Mode: sentry.CollectionOff}
	return sentry.ClientOptions{
		EnableTracing:    true,
		TracesSampleRate: rate,
		// Requests carry session cookies, invitations, rider names and addresses, so none of their content is sent.
		DataCollection: &sentry.DataCollection{
			UserInfo:    sentry.Set(false),
			Cookies:     off,
			HTTPHeaders: &sentry.HeaderCollectionConfig{Request: off, Response: off},
			HTTPBodies:  []sentry.BodyType{},
			QueryParams: off,
		},
	}
}

// logHandler writes JSON to stdout, copies every record to Sentry Logs and opens an issue for each logged error.
func logHandler() slog.Handler {
	return slog.NewMultiHandler(
		slog.NewJSONHandler(os.Stdout, nil),
		sentryslog.Option{LogLevel: []slog.Level{slog.LevelInfo, slog.LevelWarn, slog.LevelError}}.NewSentryHandler(context.Background()),
		issues{},
	)
}

// issues captures the error attribute of error records. The Sentry slog handler only sends logs.
type issues struct{}

func (issues) Enabled(_ context.Context, level slog.Level) bool { return level >= slog.LevelError }
func (h issues) WithAttrs([]slog.Attr) slog.Handler             { return h }
func (h issues) WithGroup(string) slog.Handler                  { return h }

func (issues) Handle(ctx context.Context, record slog.Record) error {
	hub := sentry.GetHubFromContext(ctx)
	if hub == nil {
		hub = sentry.CurrentHub()
	}
	record.Attrs(func(a slog.Attr) bool {
		err, ok := a.Value.Any().(error)
		// A canceled context means the client went away.
		if ok && !errors.Is(err, context.Canceled) {
			hub := hub.Clone()
			hub.Scope().SetTag("log", record.Message)
			// Most request errors are logged on the same line, so the stack alone would merge unrelated ones.
			hub.Scope().SetFingerprint([]string{"{{ default }}", err.Error()})
			hub.CaptureException(err)
		}
		return true
	})
	return nil
}
