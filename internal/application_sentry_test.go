package internal

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"microservice-template/config"
	healthmod "microservice-template/internal/health"
)

func TestApp_Init_Sentry(t *testing.T) {
	tests := []struct {
		cfg       *config.SentryConfig
		name      string
		wantErr   string
		wantFirst string
		wantCount int
	}{
		{name: "disabled", cfg: &config.SentryConfig{Enabled: false}, wantFirst: "service", wantCount: 1},
		{
			name: "enabled",
			// No events are captured, so nothing is sent to this DSN.
			cfg:       &config.SentryConfig{Enabled: true, DSN: "https://public@sentry.invalid/1", SampleRate: 1},
			wantFirst: "sentry",
			wantCount: 2,
		},
		{name: "enabled without dsn", cfg: &config.SentryConfig{Enabled: true, SampleRate: 1}, wantErr: "sentry.dsn"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app, err := NewApplication()
			if err != nil {
				t.Fatalf("NewApplication: %v", err)
			}
			app.config.Sentry = tt.cfg
			t.Cleanup(func() { _ = app.Stop() })

			err = app.Init()
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("expected error containing %q, got %v", tt.wantErr, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("Init: %v", err)
			}

			mods := app.modules.List()
			if len(mods) != tt.wantCount || mods[0].Name() != tt.wantFirst {
				t.Fatalf("unexpected modules: count %d, first %q", len(mods), mods[0].Name())
			}
			if (app.reporter != nil) != tt.cfg.Enabled {
				t.Fatalf("reporter wired = %v, want %v", app.reporter != nil, tt.cfg.Enabled)
			}
		})
	}
}

// TestApp_SentryOutageKeepsReady checks that Sentry fits the health port's
// readiness rule: it is registered right after the health port (so it stops
// after every other module) and an unreachable Sentry never fails /ready.
func TestApp_SentryOutageKeepsReady(t *testing.T) {
	app, err := NewApplication()
	if err != nil {
		t.Fatal(err)
	}
	app.config.Health = &config.HealthConfig{Enabled: true, Host: "127.0.0.1", Port: 0}
	// Nothing listens on port 1: every send to Sentry fails.
	app.config.Sentry = &config.SentryConfig{Enabled: true, DSN: "http://public@127.0.0.1:1/1", SampleRate: 1}
	if err := app.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}

	mods := app.modules.List()
	if len(mods) < 2 || mods[0].Name() != "health" || mods[1].Name() != "sentry" {
		names := make([]string, 0, len(mods))
		for _, m := range mods {
			names = append(names, m.Name())
		}
		t.Fatalf("registration order %v, want health, sentry first", names)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.serve(ctx) }()
	t.Cleanup(func() {
		cancel()
		<-done
		_ = app.Stop() // the final flush may fail: Sentry is down
	})

	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 5 * time.Second}
	ready := func() (int, string) {
		req, _ := http.NewRequestWithContext(context.Background(), http.MethodGet,
			"http://"+app.health.Addr().String()+healthmod.ReadinessPath, http.NoBody)
		resp, err := client.Do(req)
		if err != nil {
			t.Errorf("GET /ready: %v", err)
			return 0, ""
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}

	waitFor(t, "health port listening", func() bool { return app.health.Addr() != nil })

	// Report an error while Sentry is unreachable, then probe readiness.
	app.reporter.CaptureException(context.Background(), errors.New("boom"))
	code, body := ready()
	if code != http.StatusOK {
		t.Fatalf("/ready with Sentry down: got %d (%s), want 200", code, body)
	}
	if !strings.Contains(body, `"sentry":"ok"`) {
		t.Fatalf("/ready body must report sentry ok, got %s", body)
	}
}
