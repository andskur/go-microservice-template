package internal

import (
	"strings"
	"testing"

	"microservice-template/config"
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
