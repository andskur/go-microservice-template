package module

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"microservice-template/internal/reporter/reportertest"
)

func TestManager_ReportsFailures(t *testing.T) {
	tests := []struct {
		run      func(t *testing.T, m *Manager, mod *failingModule)
		name     string
		wantText string
	}{
		{
			name:     "runtime failure",
			wantText: "module server failed: listener closed",
			run: func(t *testing.T, m *Manager, mod *failingModule) {
				if err := m.StartAll(context.Background()); err != nil {
					t.Fatalf("StartAll: %v", err)
				}
				mod.failed <- errors.New("listener closed")
				close(mod.failed)
				select {
				case <-m.Fatal():
				case <-time.After(2 * time.Second):
					t.Fatal("expected a fatal error")
				}
			},
		},
		{
			name:     "start failure",
			wantText: "failed to start module server: bind",
			run: func(t *testing.T, m *Manager, mod *failingModule) {
				mod.startErr = errors.New("bind")
				if err := m.StartAll(context.Background()); err == nil {
					t.Fatal("expected StartAll error")
				}
			},
		},
		{
			name:     "stop failure",
			wantText: "failed to stop module server: drain",
			run: func(t *testing.T, m *Manager, mod *failingModule) {
				mod.stopErr = errors.New("drain")
				if err := m.StopAll(context.Background()); err == nil {
					t.Fatal("expected StopAll error")
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := &reportertest.Recorder{}
			m := NewManager()
			m.SetErrorReporter(rec)
			mod := &failingModule{mockModule: mockModule{name: "server"}, failed: make(chan error, 1)}
			m.Register(mod)

			tt.run(t, m, mod)

			reports := rec.Reports()
			if len(reports) != 1 {
				t.Fatalf("expected 1 report, got %d", len(reports))
			}
			if reports[0].Err == nil || !strings.Contains(reports[0].Err.Error(), tt.wantText) {
				t.Fatalf("report = %v, want %q", reports[0].Err, tt.wantText)
			}
		})
	}
}

func TestManager_NilReporterIsNop(t *testing.T) {
	m := NewManager()
	m.SetErrorReporter(nil)
	m.Register(&mockModule{name: "m", stopErr: errors.New("x")})

	if err := m.StopAll(context.Background()); err == nil {
		t.Fatal("expected StopAll error")
	}
}
