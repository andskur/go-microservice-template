package internal

import (
	"context"
	"testing"

	"microservice-template/config"
)

func TestNewApplication(t *testing.T) {
	app, err := NewApplication()
	if err != nil {
		t.Fatalf("NewApplication failed: %v", err)
	}

	if app == nil {
		t.Fatal("expected app, got nil")
	}

	if app.modules == nil {
		t.Error("modules manager should be initialized")
	}

	if app.modules.Count() != 0 {
		t.Errorf("expected 0 modules initially, got %d", app.modules.Count())
	}
}

func TestApp_Init_NoModules(t *testing.T) {
	app, err := NewApplication()
	if err != nil {
		t.Fatalf("NewApplication failed: %v", err)
	}

	err = app.Init()
	if err != nil {
		t.Errorf("Init should succeed with no modules: %v", err)
	}

	// Without database configured, only the service module should be registered
	if app.modules.Count() != 1 {
		t.Errorf("expected 1 module (service), got %d", app.modules.Count())
	}

	if app.Service() == nil {
		t.Error("Service should not be nil when database is not enabled")
	}
}

func TestApp_Stop(t *testing.T) {
	app, err := NewApplication()
	if err != nil {
		t.Fatalf("NewApplication failed: %v", err)
	}

	// Should be safe to call Stop even without Init
	err = app.Stop()
	if err != nil {
		t.Errorf("Stop failed: %v", err)
	}
}

func TestApp_Modules(t *testing.T) {
	app, err := NewApplication()
	if err != nil {
		t.Fatalf("NewApplication failed: %v", err)
	}

	manager := app.Modules()
	if manager == nil {
		t.Error("Modules() should return manager")
	}
}

func TestApp_Config(t *testing.T) {
	app, err := NewApplication()
	if err != nil {
		t.Fatalf("NewApplication failed: %v", err)
	}

	cfg := app.Config()
	if cfg == nil {
		t.Error("Config() should return configuration")
	}
}

func TestApp_Version(t *testing.T) {
	app, err := NewApplication()
	if err != nil {
		t.Fatalf("NewApplication failed: %v", err)
	}

	version := app.Version()
	if version == "" {
		t.Error("Version() should return non-empty string")
	}
}

func TestApp_RegisterModules_WithDatabase(t *testing.T) {
	t.Skip()
	app, err := NewApplication()
	if err != nil {
		t.Fatalf("NewApplication failed: %v", err)
	}

	app.config.Database = &config.DatabaseConfig{
		Enabled: true,
		Driver:  "postgres",
		Host:    "localhost",
		Port:    5432,
	}

	if err := app.Init(); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	if app.modules.Count() != 2 {
		t.Errorf("expected 2 modules (repository + service), got %d", app.modules.Count())
	}

	if app.Service() == nil {
		t.Error("Service should be initialized when database is enabled")
	}
}

func TestCreateAddr(t *testing.T) {
	tests := []struct { //nolint:govet // field alignment not critical in test table
		name string
		host string
		port int
		want string
	}{
		{name: "simple", host: "localhost", port: 8080, want: "localhost:8080"},
		{name: "ip", host: "127.0.0.1", port: 80, want: "127.0.0.1:80"},
		{name: "ipv6", host: "[::1]", port: 443, want: "[::1]:443"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CreateAddr(tt.host, tt.port)
			if got != tt.want {
				t.Fatalf("CreateAddr(%s, %d) = %s, want %s", tt.host, tt.port, got, tt.want)
			}
		})
	}
}

func TestApp_RegistersNamedGRPCClients(t *testing.T) {
	app, err := NewApplication()
	if err != nil {
		t.Fatalf("NewApplication failed: %v", err)
	}

	keepAlive := &config.KeepAliveConfig{Time: "10s", Timeout: "1s"}
	app.config.GRPCClients = map[string]*config.GRPCClientConfig{
		"billing":   {Address: "127.0.0.1:1", Timeout: "1s", KeepAlive: keepAlive, Enabled: true},
		"inventory": {Address: "127.0.0.1:2", Timeout: "1s", KeepAlive: keepAlive, Enabled: false},
	}

	if err := app.Init(); err != nil {
		t.Fatalf("Init failed: %v", err)
	}
	t.Cleanup(func() { _ = app.Stop() })

	// service + grpc-client-billing
	if app.modules.Count() != 2 {
		t.Fatalf("expected 2 modules, got %d", app.modules.Count())
	}
	if names := app.GRPCClients().Names(); len(names) != 1 || names[0] != "billing" {
		t.Fatalf("unexpected client names %v", names)
	}
	if _, err := app.GRPCClients().Conn("billing"); err != nil {
		t.Fatalf("Conn(billing): %v", err)
	}
	if err, ok := app.modules.HealthCheckAll(context.Background())["grpc-client-billing"]; !ok || err != nil {
		t.Fatalf("expected healthy grpc-client-billing, got present=%v err=%v", ok, err)
	}
}

func TestApp_NamedGRPCClientInitError(t *testing.T) {
	app, err := NewApplication()
	if err != nil {
		t.Fatalf("NewApplication failed: %v", err)
	}
	app.config.GRPCClients = map[string]*config.GRPCClientConfig{
		"billing": {Timeout: "1s", Enabled: true}, // missing address
	}

	if err := app.Init(); err == nil {
		t.Fatal("expected Init to fail for a client without address")
	}
}

func TestApp_WebSocketAuthValidator(t *testing.T) {
	tests := []struct {
		http    *config.HTTPConfig
		name    string
		wantErr bool
	}{
		{name: "no auth service", http: &config.HTTPConfig{}, wantErr: true},
		{name: "mock auth", http: &config.HTTPConfig{MockAuth: true}},
		{name: "auth service", http: &config.HTTPConfig{AuthService: &config.AuthServiceConfig{
			Enabled: true, Address: "127.0.0.1:1", Timeout: "1s",
		}}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			app, err := NewApplication()
			if err != nil {
				t.Fatal(err)
			}
			app.config.HTTP = tc.http // http.enabled=false
			app.config.WebSocket = &config.WebSocketConfig{
				Enabled: true, Host: "127.0.0.1", Port: 0,
				PingInterval: "54s", PongWait: "60s", WriteWait: "10s",
				Limits: &config.WSLimitsConfig{},
				Auth:   &config.WSAuthConfig{Enabled: true},
			}

			err = app.Init()
			t.Cleanup(func() { _ = app.Stop() })
			if (err != nil) != tc.wantErr {
				t.Fatalf("Init error = %v, wantErr %v", err, tc.wantErr)
			}
		})
	}
}

func TestApp_RegistersAuthClient(t *testing.T) {
	tests := []struct {
		authService *config.AuthServiceConfig
		name        string
		wantModule  bool
		wantErr     bool
	}{
		{name: "disabled", authService: &config.AuthServiceConfig{Address: "127.0.0.1:1", Timeout: "1s"}},
		{name: "enabled", wantModule: true, authService: &config.AuthServiceConfig{
			Enabled: true, Address: "127.0.0.1:1", Timeout: "1s", CacheTTL: "5s", CacheSize: 10,
		}},
		{name: "invalid", wantErr: true, authService: &config.AuthServiceConfig{Enabled: true, Timeout: "1s"}},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			app, err := NewApplication()
			if err != nil {
				t.Fatalf("NewApplication failed: %v", err)
			}
			app.config.HTTP = &config.HTTPConfig{AuthService: tc.authService} // http.enabled=false

			err = app.Init()
			if (err != nil) != tc.wantErr {
				t.Fatalf("Init error = %v, wantErr %v", err, tc.wantErr)
			}
			if tc.wantErr {
				return
			}
			t.Cleanup(func() { _ = app.Stop() })

			_, registered := app.modules.HealthCheckAll(context.Background())["auth-client"]
			if registered != tc.wantModule || (app.authValidator != nil) != tc.wantModule {
				t.Fatalf("auth-client registered=%v validator=%v, want %v",
					registered, app.authValidator != nil, tc.wantModule)
			}
		})
	}
}
