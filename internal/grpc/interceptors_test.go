package grpc

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
	logtest "github.com/sirupsen/logrus/hooks/test"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"microservice-template/pkg/logger"
)

func TestLoggingInterceptor_Success(t *testing.T) {
	t.Parallel()

	interceptor := loggingInterceptor()

	handler := func(_ context.Context, _ interface{}) (interface{}, error) {
		return "ok", nil
	}

	resp, err := interceptor(context.Background(), "req", &grpc.UnaryServerInfo{FullMethod: "/test.Method"}, handler)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp != "ok" {
		t.Fatalf("unexpected response: %v", resp)
	}
}

func TestLoggingInterceptor_Error(t *testing.T) {
	t.Parallel()

	interceptor := loggingInterceptor()

	handlerErr := errors.New("boom")
	handler := func(_ context.Context, _ interface{}) (interface{}, error) {
		return nil, handlerErr
	}

	resp, err := interceptor(context.Background(), "req", &grpc.UnaryServerInfo{FullMethod: "/test.Method"}, handler)
	if err == nil {
		t.Fatalf("expected error, got nil")
	}
	if !errors.Is(err, handlerErr) {
		t.Fatalf("expected wrapped error, got %v", err)
	}
	if resp != nil {
		t.Fatalf("expected nil response, got %v", resp)
	}
}

// TestLoggingInterceptor_ErrorLogOmitsMessage checks that the error log line
// carries only the method and status code, never the error text, which may
// contain user data such as an email address.
func TestLoggingInterceptor_ErrorLogOmitsMessage(t *testing.T) {
	hook := logtest.NewLocal(logger.Log().Logger)
	t.Cleanup(hook.Reset)

	const method = "/test.ErrorLogOmitsMessage"
	handler := func(_ context.Context, _ interface{}) (interface{}, error) {
		return nil, status.Error(codes.NotFound, "user with email someone@example.com not found")
	}

	if _, err := loggingInterceptor()(context.Background(), "req", &grpc.UnaryServerInfo{FullMethod: method}, handler); err == nil {
		t.Fatal("expected error, got nil")
	}

	var found bool
	for _, e := range hook.AllEntries() {
		if e.Data["method"] != method || e.Level != logrus.ErrorLevel {
			continue
		}
		found = true
		if e.Data["code"] != codes.NotFound.String() {
			t.Errorf("code field: got %v, want %s", e.Data["code"], codes.NotFound)
		}
		line, err := e.String()
		if err != nil {
			t.Fatalf("format entry: %v", err)
		}
		if strings.Contains(line, "someone@example.com") {
			t.Errorf("error log line leaks the error message: %s", line)
		}
	}
	if !found {
		t.Fatal("no error log entry for the failed call")
	}
}

func TestRecoveryInterceptor_NoPanic(t *testing.T) {
	t.Parallel()

	interceptor := recoveryInterceptor()

	handler := func(_ context.Context, _ interface{}) (interface{}, error) {
		return "ok", nil
	}

	resp, err := interceptor(context.Background(), "req", &grpc.UnaryServerInfo{FullMethod: "/test.Method"}, handler)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp != "ok" {
		t.Fatalf("unexpected response: %v", resp)
	}
}

func TestRecoveryInterceptor_Panic(t *testing.T) {
	t.Parallel()

	interceptor := recoveryInterceptor()

	handler := func(_ context.Context, _ interface{}) (interface{}, error) {
		panic("boom")
	}

	_, err := interceptor(context.Background(), "req", &grpc.UnaryServerInfo{FullMethod: "/test.Method"}, handler)
	if err == nil {
		t.Fatalf("expected error, got nil")
	}

	st, ok := status.FromError(err)
	if !ok {
		t.Fatalf("expected grpc status error, got %v", err)
	}

	if st.Code() != codes.Internal {
		t.Fatalf("expected Internal code, got %v", st.Code())
	}

	if st.Message() != "internal server error" {
		t.Fatalf("expected fixed message without the panic value, got %q", st.Message())
	}
}
