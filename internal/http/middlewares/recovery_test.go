package middlewares

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"microservice-template/internal/reporter"
	"microservice-template/internal/reporter/reportertest"
)

func TestRecovery_ReportsPanic(t *testing.T) {
	rec := &reportertest.Recorder{}
	route := func(*http.Request) string { return "/api/v1/users/{email}" }

	handler := Recovery(rec, route)(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		// An inner layer (authentication) enriches the scope created by Recovery.
		reporter.SetUserID(r.Context(), "user-7")
		panic("boom")
	}))

	req := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/v1/users/x@y.z?q=1", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", w.Code)
	}

	reports := rec.Reports()
	if len(reports) != 1 {
		t.Fatalf("expected 1 report, got %d", len(reports))
	}

	got := reports[0]
	if got.Recovered != "boom" {
		t.Fatalf("recovered = %v, want boom", got.Recovered)
	}
	if got.UserID != "user-7" {
		t.Fatalf("user id = %q, want user-7", got.UserID)
	}
	want := map[string]string{"transport": "http", "http.method": http.MethodPost, "http.path": "/api/v1/users/{email}"}
	for k, v := range want {
		if got.Tags[k] != v {
			t.Fatalf("tag %s = %q, want %q", k, got.Tags[k], v)
		}
	}
}

func TestRecovery_NoRouteNoPathTag(t *testing.T) {
	rec := &reportertest.Recorder{}

	handler := Recovery(rec, nil)(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom")
	}))

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/share/secret-token", nil)
	handler.ServeHTTP(httptest.NewRecorder(), req)

	reports := rec.Reports()
	if len(reports) != 1 {
		t.Fatalf("expected 1 report, got %d", len(reports))
	}
	if path, ok := reports[0].Tags["http.path"]; ok {
		t.Fatalf("unexpected http.path tag %q", path)
	}
}

func TestRecovery_NoReportWithoutPanic(t *testing.T) {
	rec := &reportertest.Recorder{}

	handler := Recovery(rec, nil)(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))

	req := httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil)
	handler.ServeHTTP(httptest.NewRecorder(), req)

	if n := len(rec.Reports()); n != 0 {
		t.Fatalf("expected no reports, got %d", n)
	}
}
