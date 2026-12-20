package nats

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"microservice-template/internal/reporter/reportertest"
)

// TestModule_HandlerPanicReported checks that a handler panic reaches the
// error reporter with the panic's type and config names only.
func TestModule_HandlerPanicReported(t *testing.T) {
	srv := runServer(t)
	m := newTestModule(t, testConfig(srv.ClientURL()))

	rec := &reportertest.Recorder{}
	m.SetErrorReporter(rec)

	err := m.RegisterHandler(testStream, testDurable, func(context.Context, jetstream.Msg) error {
		panic("secret user@example.com")
	})
	if err != nil {
		t.Fatalf("register: %v", err)
	}
	startModule(t, m)

	if _, err := m.Publish(context.Background(), testSubject, []byte("job")); err != nil {
		t.Fatalf("publish: %v", err)
	}
	waitFor(t, 5*time.Second, func() bool { return len(rec.Reports()) > 0 })

	reports := rec.Reports()
	if len(reports) != 1 {
		t.Fatalf("got %d reports, want 1", len(reports))
	}
	got := reports[0]

	msg, ok := got.Recovered.(string)
	if !ok || msg != "nats handler panic of type string" {
		t.Errorf("recovered = %#v, want the panic type only", got.Recovered)
	}
	if strings.Contains(msg, "secret") {
		t.Errorf("panic value leaked into the report: %q", msg)
	}

	wantTags := map[string]string{"transport": "nats", "nats.stream": testStream, "nats.durable": testDurable}
	if len(got.Tags) != len(wantTags) {
		t.Errorf("tags = %v, want %v", got.Tags, wantTags)
	}
	for k, v := range wantTags {
		if got.Tags[k] != v {
			t.Errorf("tag %s = %q, want %q", k, got.Tags[k], v)
		}
	}
}
