package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/getsentry/sentry-go"
	sentryhttp "github.com/getsentry/sentry-go/http"
)

func TestSentryReportsErrorsWithoutRequestContent(t *testing.T) {
	transport := &sentry.MockTransport{}
	options := sentryOptions()
	options.Dsn, options.Transport = "https://key@example.com/1", transport
	if err := sentry.Init(options); err != nil {
		t.Fatal(err)
	}
	log := slog.New(issues{})

	h := sentryhttp.New(sentryhttp.Options{}).HandleFunc(func(_ http.ResponseWriter, r *http.Request) {
		log.InfoContext(r.Context(), "ignored", "err", errors.New("info"))
		log.ErrorContext(r.Context(), "ignored", "err", fmt.Errorf("query: %w", context.Canceled))
		log.ErrorContext(r.Context(), "request failed", "err", errors.New("boom"))
	})
	r := httptest.NewRequest("POST", "/v1/rooms?q=secret-query", strings.NewReader(`{"invitation":"secret-body"}`))
	r.RemoteAddr = "203.0.113.7:1234"
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Cookie", "session=secret-cookie")
	r.Header.Set("X-Forwarded-For", "203.0.113.7")
	h(httptest.NewRecorder(), r)
	sentry.Flush(sentry.DefaultFlushTimeout)

	var reported []string
	for _, e := range transport.Events() {
		for _, x := range e.Exception {
			reported = append(reported, x.Value)
		}
		body, err := json.Marshal(e)
		if err != nil {
			t.Fatal(err)
		}
		for _, secret := range []string{"secret-", "203.0.113.7"} {
			if strings.Contains(string(body), secret) {
				t.Errorf("event contains %q: %s", secret, body)
			}
		}
	}
	if len(reported) != 1 || reported[0] != "boom" {
		t.Errorf("reported %q, want only boom", reported)
	}
}
