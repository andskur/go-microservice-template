package internal

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"

	"microservice-template/config"
)

func TestApp_RegisterRedis(t *testing.T) {
	srv := miniredis.RunT(t)
	down := miniredis.RunT(t)
	downAddr := down.Addr()
	down.Close()

	tests := []struct {
		cfg         *config.RedisConfig
		name        string
		wantModules int
		wantClient  bool
		wantErr     bool
	}{
		{name: "nil config", cfg: nil, wantModules: 0},
		{name: "disabled", cfg: &config.RedisConfig{Address: srv.Addr()}, wantModules: 0},
		{name: "enabled", cfg: &config.RedisConfig{Enabled: true, Address: srv.Addr()}, wantModules: 1, wantClient: true},
		{
			name: "enabled but unreachable",
			cfg: &config.RedisConfig{
				Enabled: true, RequireOnStart: true, Address: downAddr, DialTimeout: "200ms",
			},
			wantModules: 1,
			wantErr:     true,
		},
		{
			name: "unreachable, require_on_start=false",
			cfg: &config.RedisConfig{
				Enabled: true, Address: downAddr, DialTimeout: "200ms", ReadTimeout: "200ms",
			},
			wantModules: 1,
			wantClient:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			app, err := NewApplication()
			if err != nil {
				t.Fatalf("NewApplication: %v", err)
			}
			app.config.Redis = tt.cfg
			t.Cleanup(func() { _ = app.Stop() })

			client, err := app.registerRedis()
			if (err != nil) != tt.wantErr {
				t.Fatalf("registerRedis error = %v, wantErr %v", err, tt.wantErr)
			}
			if (client != nil) != tt.wantClient {
				t.Fatalf("client = %v, wantClient %v", client, tt.wantClient)
			}
			if got := app.modules.Count(); got != tt.wantModules {
				t.Fatalf("modules = %d, want %d", got, tt.wantModules)
			}
		})
	}
}

func TestApp_Init_WithRedis(t *testing.T) {
	srv := miniredis.RunT(t)

	app, err := NewApplication()
	if err != nil {
		t.Fatalf("NewApplication: %v", err)
	}
	app.config.Redis = &config.RedisConfig{Enabled: true, Address: srv.Addr()}
	t.Cleanup(func() { _ = app.Stop() })

	if err := app.Init(); err != nil {
		t.Fatalf("Init: %v", err)
	}
	// redis + service
	if got := app.modules.Count(); got != 2 {
		t.Fatalf("modules = %d, want 2", got)
	}
	for name, err := range app.modules.HealthCheckAll(context.Background()) {
		if err != nil {
			t.Fatalf("module %s unhealthy: %v", name, err)
		}
	}
}
