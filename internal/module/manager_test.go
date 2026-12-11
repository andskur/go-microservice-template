package module

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

// mockModule is a test double for Module interface.
type mockModule struct {
	initErr      error
	startErr     error
	stopErr      error
	healthErr    error
	name         string
	initCalled   bool
	startCalled  bool
	stopCalled   bool
	healthCalled bool
}

func (m *mockModule) Name() string { return m.name }

func (m *mockModule) Init(_ context.Context) error {
	m.initCalled = true
	return m.initErr
}

func (m *mockModule) Start(_ context.Context) error {
	m.startCalled = true
	return m.startErr
}

func (m *mockModule) Stop(_ context.Context) error {
	m.stopCalled = true
	return m.stopErr
}

func (m *mockModule) HealthCheck(_ context.Context) error {
	m.healthCalled = true
	return m.healthErr
}

func TestNewManager(t *testing.T) {
	manager := NewManager()

	if manager == nil {
		t.Fatal("expected manager, got nil")
	}

	if manager.Count() != 0 {
		t.Errorf("expected 0 modules, got %d", manager.Count())
	}
}

func TestManager_Register(t *testing.T) {
	manager := NewManager()

	mod1 := &mockModule{name: "module1"}
	mod2 := &mockModule{name: "module2"}

	manager.Register(mod1)
	manager.Register(mod2)

	if manager.Count() != 2 {
		t.Errorf("expected 2 modules, got %d", manager.Count())
	}
}

func TestManager_InitAll_Success(t *testing.T) {
	manager := NewManager()

	mod1 := &mockModule{name: "module1"}
	mod2 := &mockModule{name: "module2"}

	manager.Register(mod1)
	manager.Register(mod2)

	err := manager.InitAll(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !mod1.initCalled || !mod2.initCalled {
		t.Error("not all modules were initialized")
	}
}

func TestManager_InitAll_Failure(t *testing.T) {
	manager := NewManager()

	mod1 := &mockModule{name: "module1"}
	mod2 := &mockModule{name: "module2", initErr: errors.New("init failed")}

	manager.Register(mod1)
	manager.Register(mod2)

	err := manager.InitAll(context.Background())
	if err == nil {
		t.Fatal("expected error, got nil")
	}

	if !mod1.initCalled {
		t.Error("module1 should have been initialized")
	}
}

func TestManager_StartAll_Success(t *testing.T) {
	manager := NewManager()

	mod1 := &mockModule{name: "module1"}
	mod2 := &mockModule{name: "module2"}

	manager.Register(mod1)
	manager.Register(mod2)

	err := manager.StartAll(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !mod1.startCalled || !mod2.startCalled {
		t.Error("not all modules were started")
	}
}

func TestManager_StartAll_Failure(t *testing.T) {
	manager := NewManager()

	mod1 := &mockModule{name: "module1"}
	mod2 := &mockModule{name: "module2", startErr: errors.New("start failed")}

	manager.Register(mod1)
	manager.Register(mod2)

	err := manager.StartAll(context.Background())
	if err == nil {
		t.Fatal("expected error, got nil")
	}

	if !mod1.startCalled {
		t.Error("module1 should have been started")
	}
}

func TestManager_StopAll_Success(t *testing.T) {
	manager := NewManager()

	mod1 := &mockModule{name: "module1"}
	mod2 := &mockModule{name: "module2"}

	manager.Register(mod1)
	manager.Register(mod2)

	err := manager.StopAll(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !mod1.stopCalled || !mod2.stopCalled {
		t.Error("not all modules were stopped")
	}
}

func TestManager_StopAll_ContinuesOnError(t *testing.T) {
	manager := NewManager()

	mod1 := &mockModule{name: "module1"}
	mod2 := &mockModule{name: "module2", stopErr: errors.New("stop failed")}

	manager.Register(mod1)
	manager.Register(mod2)

	err := manager.StopAll(context.Background())
	if err == nil {
		t.Error("expected error, got nil")
	}

	// Both should be stopped despite error
	if !mod1.stopCalled || !mod2.stopCalled {
		t.Error("all modules should be stopped even if one fails")
	}
}

func TestManager_StopAll_ReverseOrder(t *testing.T) {
	manager := NewManager()

	stopOrder := make([]string, 0)
	stopOrderPtr := &stopOrder

	// Create modules that track stop order
	mod1 := &trackingModule{name: "module1", stopOrder: stopOrderPtr}
	mod2 := &trackingModule{name: "module2", stopOrder: stopOrderPtr}
	mod3 := &trackingModule{name: "module3", stopOrder: stopOrderPtr}

	manager.Register(mod1)
	manager.Register(mod2)
	manager.Register(mod3)

	manager.StopAll(context.Background())

	// Should stop in reverse order: module3, module2, module1
	if len(stopOrder) != 3 {
		t.Fatalf("expected 3 stops, got %d", len(stopOrder))
	}

	if stopOrder[0] != "module3" || stopOrder[1] != "module2" || stopOrder[2] != "module1" {
		t.Errorf("wrong stop order: %v (expected [module3, module2, module1])", stopOrder)
	}
}

// trackingModule tracks the order of Stop calls.
type trackingModule struct {
	stopOrder *[]string
	name      string
}

func (m *trackingModule) Name() string { return m.name }

func (m *trackingModule) Init(_ context.Context) error { return nil }

func (m *trackingModule) Start(_ context.Context) error { return nil }

func (m *trackingModule) Stop(_ context.Context) error {
	*m.stopOrder = append(*m.stopOrder, m.name)
	return nil
}

func (m *trackingModule) HealthCheck(_ context.Context) error { return nil }

func TestManager_HealthCheckAll(t *testing.T) {
	manager := NewManager()

	mod1 := &mockModule{name: "module1"}
	mod2 := &mockModule{name: "module2", healthErr: errors.New("unhealthy")}

	manager.Register(mod1)
	manager.Register(mod2)

	results := manager.HealthCheckAll(context.Background())

	if len(results) != 2 {
		t.Errorf("expected 2 results, got %d", len(results))
	}

	if results["module1"] != nil {
		t.Error("module1 should be healthy")
	}

	if results["module2"] == nil {
		t.Error("module2 should be unhealthy")
	}

	if !mod1.healthCalled || !mod2.healthCalled {
		t.Error("not all modules were health checked")
	}
}

func TestManager_Count(t *testing.T) {
	manager := NewManager()

	if manager.Count() != 0 {
		t.Errorf("expected 0 modules, got %d", manager.Count())
	}

	manager.Register(&mockModule{name: "module1"})

	if manager.Count() != 1 {
		t.Errorf("expected 1 module, got %d", manager.Count())
	}

	manager.Register(&mockModule{name: "module2"})
	manager.Register(&mockModule{name: "module3"})

	if manager.Count() != 3 {
		t.Errorf("expected 3 modules, got %d", manager.Count())
	}
}

// failingModule is a module whose background work can fail after Start.
type failingModule struct {
	failed chan error
	mockModule
}

func (m *failingModule) Failed() <-chan error { return m.failed }

func TestManager_FatalReportsRuntimeFailure(t *testing.T) {
	manager := NewManager()
	mod := &failingModule{mockModule: mockModule{name: "server"}, failed: make(chan error, 1)}
	manager.Register(mod)

	if err := manager.StartAll(context.Background()); err != nil {
		t.Fatalf("StartAll: %v", err)
	}

	mod.failed <- errors.New("listener closed")
	close(mod.failed)

	select {
	case err := <-manager.Fatal():
		if err == nil || !strings.Contains(err.Error(), "server") || !strings.Contains(err.Error(), "listener closed") {
			t.Fatalf("unexpected fatal error: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("expected a fatal error from the manager")
	}
}

func TestManager_NoFatalOnCleanStop(t *testing.T) {
	manager := NewManager()
	mod := &failingModule{mockModule: mockModule{name: "server"}, failed: make(chan error)}
	manager.Register(mod)

	if err := manager.StartAll(context.Background()); err != nil {
		t.Fatalf("StartAll: %v", err)
	}
	close(mod.failed) // background work ended without error

	select {
	case err := <-manager.Fatal():
		t.Fatalf("unexpected fatal error: %v", err)
	case <-time.After(100 * time.Millisecond):
	}
}

// stoppingProbe records whether the manager was already stopping when its
// Stop ran.
type stoppingProbe struct {
	manager *Manager
	mockModule
	stoppingAtStop bool
}

func (m *stoppingProbe) Stop(ctx context.Context) error {
	m.stoppingAtStop = m.manager.Stopping()
	return m.mockModule.Stop(ctx)
}

func TestManager_StoppingIsSetBeforeModulesStop(t *testing.T) {
	manager := NewManager()
	probe := &stoppingProbe{mockModule: mockModule{name: "probe"}, manager: manager}
	manager.Register(probe)

	if manager.Stopping() {
		t.Fatal("a new manager must not report stopping")
	}

	if err := manager.StopAll(context.Background()); err != nil {
		t.Fatalf("StopAll: %v", err)
	}
	if !probe.stoppingAtStop {
		t.Error("Stopping() must be true before the first module stops")
	}
	if !manager.Stopping() {
		t.Error("Stopping() must stay true after StopAll")
	}
}

func TestManager_BeginShutdown(t *testing.T) {
	manager := NewManager()
	manager.BeginShutdown()
	manager.BeginShutdown() // idempotent

	if !manager.Stopping() {
		t.Error("expected Stopping() after BeginShutdown")
	}
}

// checkModule is a module whose HealthCheck runs check.
type checkModule struct {
	check func(ctx context.Context) error
	name  string
}

func (m *checkModule) Name() string                          { return m.name }
func (m *checkModule) Init(context.Context) error            { return nil }
func (m *checkModule) Start(context.Context) error           { return nil }
func (m *checkModule) Stop(context.Context) error            { return nil }
func (m *checkModule) HealthCheck(ctx context.Context) error { return m.check(ctx) }

func TestManager_HealthCheckAll_ConcurrentAndBoundedByContext(t *testing.T) {
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })

	manager := NewManager()
	// Registered first: with serial checks it would block the others.
	manager.Register(&checkModule{name: "hang", check: func(context.Context) error {
		<-release // ignores ctx
		return nil
	}})
	manager.Register(&checkModule{name: "slow", check: func(context.Context) error {
		time.Sleep(100 * time.Millisecond)
		return nil
	}})
	manager.Register(&checkModule{name: "ok", check: func(context.Context) error { return nil }})

	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()

	start := time.Now()
	results := manager.HealthCheckAll(ctx)
	if elapsed := time.Since(start); elapsed > time.Second {
		t.Fatalf("HealthCheckAll took %v; it must return when ctx is done", elapsed)
	}

	if len(results) != 3 {
		t.Fatalf("expected 3 results, got %v", results)
	}
	if !errors.Is(results["hang"], context.DeadlineExceeded) {
		t.Errorf("hang: expected a deadline error, got %v", results["hang"])
	}
	if results["slow"] != nil || results["ok"] != nil {
		t.Errorf("slow and ok must pass concurrently with the hanging check, got %v", results)
	}
}
