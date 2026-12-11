package internal

import (
	"testing"

	"microservice-template/config"
	"microservice-template/pkg/logger"
)

func TestConfigureLogger(t *testing.T) {
	t.Cleanup(func() {
		if err := logger.Configure(logger.Options{}); err != nil {
			t.Fatalf("reset logger: %v", err)
		}
	})

	tests := []struct {
		cfg     *config.LogConfig
		name    string
		wantErr bool
	}{
		{name: "nil config uses defaults"},
		{name: "text info", cfg: &config.LogConfig{Format: "text", Level: "info"}},
		{name: "json debug", cfg: &config.LogConfig{Format: "json", Level: "debug"}},
		{name: "bad format", cfg: &config.LogConfig{Format: "xml"}, wantErr: true},
		{name: "bad level", cfg: &config.LogConfig{Level: "chatty"}, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app, err := NewApplication()
			if err != nil {
				t.Fatalf("new app: %v", err)
			}
			app.config.Log = tt.cfg
			if err := app.ConfigureLogger(); (err != nil) != tt.wantErr {
				t.Fatalf("ConfigureLogger() err = %v, wantErr %v", err, tt.wantErr)
			}
		})
	}
}
