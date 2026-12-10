package service

import (
	"context"
	"testing"

	"github.com/alicebob/miniredis/v2"
	goredis "github.com/redis/go-redis/v9"

	"microservice-template/internal/models"
	"microservice-template/internal/repository"
)

// moduleMockRepository is a simple in-memory repository for testing purposes.
type moduleMockRepository struct{}

func (m *moduleMockRepository) CreateUser(_ *models.User) error {
	return nil
}

func (m *moduleMockRepository) UserBy(_ *models.User, _ repository.UserGetter) error {
	return nil
}

// mockRepositoryProvider wraps a repository for testing.
type mockRepositoryProvider struct {
	repo repository.IRepository
}

func (m *mockRepositoryProvider) Repository() repository.IRepository {
	return m.repo
}

func TestModule_Lifecycle_WithRepository(t *testing.T) {
	ctx := context.Background()

	repo := &moduleMockRepository{}
	provider := &mockRepositoryProvider{repo: repo}
	mod := NewModule(provider)

	if err := mod.Init(ctx); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	if mod.Service() == nil {
		t.Fatal("Service() returned nil")
	}

	if err := mod.Start(ctx); err != nil {
		t.Fatalf("Start failed: %v", err)
	}

	if err := mod.HealthCheck(ctx); err != nil {
		t.Fatalf("HealthCheck failed: %v", err)
	}

	if err := mod.Stop(ctx); err != nil {
		t.Fatalf("Stop failed: %v", err)
	}
}

func TestModule_Lifecycle_WithoutRepository(t *testing.T) {
	ctx := context.Background()

	mod := NewModule(nil)

	if err := mod.Init(ctx); err != nil {
		t.Fatalf("Init failed: %v", err)
	}

	if mod.Service() == nil {
		t.Fatal("Service() returned nil without repository")
	}
}

func TestModule_Name(t *testing.T) {
	mod := NewModule(nil)
	if got := mod.Name(); got != "service" {
		t.Errorf("Name() = %q, want %q", got, "service")
	}
}

func TestModule_WithRedis(t *testing.T) {
	srv := miniredis.RunT(t)
	client := goredis.NewClient(&goredis.Options{Addr: srv.Addr()})
	t.Cleanup(func() { _ = client.Close() })

	tests := []struct {
		client goredis.UniversalClient
		name   string
	}{
		{name: "redis client injected", client: client},
		{name: "nil client (redis disabled)", client: nil},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mod := NewModule(nil, WithRedis(tt.client))
			if err := mod.Init(context.Background()); err != nil {
				t.Fatalf("Init failed: %v", err)
			}

			svc, ok := mod.Service().(*Service)
			if !ok {
				t.Fatalf("Service() type = %T, want *Service", mod.Service())
			}
			if svc.redis != tt.client {
				t.Fatalf("redis client = %v, want %v", svc.redis, tt.client)
			}
		})
	}
}
