package grpc

import (
	"context"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"microservice-template/internal/reporter/reportertest"
)

func TestRecoveryInterceptor_ReportsPanic(t *testing.T) {
	t.Parallel()

	rec := &reportertest.Recorder{}
	interceptor := recoveryInterceptor(rec)

	handler := func(_ context.Context, _ interface{}) (interface{}, error) {
		panic("boom")
	}

	info := &grpc.UnaryServerInfo{FullMethod: "/userservice.UserService/GetUser"}
	_, err := interceptor(context.Background(), "req", info, handler)
	if status.Code(err) != codes.Internal {
		t.Fatalf("expected Internal, got %v", err)
	}

	reports := rec.Reports()
	if len(reports) != 1 {
		t.Fatalf("expected 1 report, got %d", len(reports))
	}
	if reports[0].Recovered != "boom" {
		t.Fatalf("recovered = %v, want boom", reports[0].Recovered)
	}
	if reports[0].Tags["transport"] != "grpc" || reports[0].Tags["grpc.method"] != info.FullMethod {
		t.Fatalf("unexpected tags: %v", reports[0].Tags)
	}
}

func TestRecoveryInterceptor_NoReportWithoutPanic(t *testing.T) {
	t.Parallel()

	rec := &reportertest.Recorder{}
	interceptor := recoveryInterceptor(rec)

	handler := func(_ context.Context, _ interface{}) (interface{}, error) {
		return "ok", nil
	}

	if _, err := interceptor(context.Background(), "req", nil, handler); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if n := len(rec.Reports()); n != 0 {
		t.Fatalf("expected no reports, got %d", n)
	}
}
