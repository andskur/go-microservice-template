package internal

import (
	"testing"

	"microservice-template/config"
)

func TestApp_RegisterNATS(t *testing.T) {
	tests := []struct {
		cfg     *config.NATSConfig
		name    string
		wantErr bool
		wantMod bool
	}{
		{name: "not configured", cfg: nil},
		{name: "disabled", cfg: &config.NATSConfig{Enabled: false}},
		{
			name:    "enabled but unreachable",
			cfg:     &config.NATSConfig{Enabled: true, URL: "nats://127.0.0.1:1", ConnectTimeout: "200ms"},
			wantErr: true,
			wantMod: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app, err := NewApplication()
			if err != nil {
				t.Fatalf("NewApplication failed: %v", err)
			}
			app.config.NATS = tt.cfg

			err = app.registerNATS(t.Context())
			if (err != nil) != tt.wantErr {
				t.Fatalf("registerNATS error = %v, wantErr %v", err, tt.wantErr)
			}
			if (app.NATS() != nil) != tt.wantMod {
				t.Errorf("NATS() set = %v, want %v", app.NATS() != nil, tt.wantMod)
			}
		})
	}
}
