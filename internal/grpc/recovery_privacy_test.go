package grpc

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/status"

	"microservice-template/pkg/logger"
)

type sensitivePanic struct {
	Email string
	Note  string
}

func TestRecoveryInterceptor_DoesNotLogPanicValue(t *testing.T) {
	log := logger.Log()
	var buf bytes.Buffer
	prevOut := log.Out
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prevOut) })

	handler := func(context.Context, interface{}) (interface{}, error) {
		panic(sensitivePanic{Email: "x@y.z", Note: "peanuts"})
	}
	_, err := recoveryInterceptor()(context.Background(), "req",
		&grpc.UnaryServerInfo{FullMethod: "/test.Method"}, handler)

	out := buf.String()
	if !strings.Contains(out, "grpc.sensitivePanic") {
		t.Fatalf("expected the panic type in the log, got %q", out)
	}
	for _, leak := range []string{"x@y.z", "peanuts"} {
		if strings.Contains(out, leak) || strings.Contains(status.Convert(err).Message(), leak) {
			t.Fatalf("panic value %q leaked (log %q, status %v)", leak, out, err)
		}
	}
}
