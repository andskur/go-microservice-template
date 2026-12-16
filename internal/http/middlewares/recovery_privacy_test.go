package middlewares

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"microservice-template/pkg/logger"
)

type sensitivePanic struct {
	Email string
	Note  string
}

func TestRecovery_DoesNotLogPanicValue(t *testing.T) {
	log := logger.Log()
	var buf bytes.Buffer
	prevOut := log.Out
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(prevOut) })

	handler := Recovery()(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(sensitivePanic{Email: "x@y.z", Note: "peanuts"})
	}))
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequestWithContext(context.Background(), http.MethodGet, "/", nil))

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d", w.Code)
	}
	out := buf.String()
	if !strings.Contains(out, "middlewares.sensitivePanic") {
		t.Fatalf("expected the panic type in the log, got %q", out)
	}
	for _, leak := range []string{"x@y.z", "peanuts"} {
		if strings.Contains(out, leak) || strings.Contains(w.Body.String(), leak) {
			t.Fatalf("panic value %q leaked (log %q)", leak, out)
		}
	}
}
