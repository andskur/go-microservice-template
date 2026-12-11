package sentry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	sentrygo "github.com/getsentry/sentry-go"

	"microservice-template/internal/reporter"
)

// birthRequest mimics a request of a service that handles sensitive personal
// data (birth date and place, free-text note).
type birthRequest struct {
	BirthDate  string
	BirthPlace string
	Note       string
}

var (
	errPlaceNotFound = errors.New("place not found")

	sensitiveRequest = birthRequest{BirthDate: "1990-01-02 03:04", BirthPlace: "Riga", Note: "my secret note"}
)

// sensitiveValues are the values that must never reach Sentry.
func sensitiveValues() []string {
	return []string{sensitiveRequest.BirthDate, sensitiveRequest.BirthPlace, sensitiveRequest.Note}
}

// redactPlaceErrors is what a service registers to redact error messages it
// cannot keep free of user input: it keeps the sentinel and drops the rest.
func redactPlaceErrors(event *sentrygo.Event, hint *sentrygo.EventHint) *sentrygo.Event {
	if hint == nil || !errors.Is(hint.OriginalException, errPlaceNotFound) {
		return event
	}
	for i := range event.Exception {
		event.Exception[i].Value = errPlaceNotFound.Error()
	}
	return event
}

// assertNoSensitiveData fails when any sensitive value appears anywhere in the
// serialized events.
func assertNoSensitiveData(t *testing.T, events []*sentrygo.Event) {
	t.Helper()

	for i, ev := range events {
		raw, err := json.Marshal(ev)
		if err != nil {
			t.Fatalf("marshal event %d: %v", i, err)
		}
		for _, v := range sensitiveValues() {
			if strings.Contains(string(raw), v) {
				t.Fatalf("event %d contains %q:\n%s", i, v, raw)
			}
		}
	}
}

func TestSensitiveDataNeverSent(t *testing.T) {
	m, transport := newTestModule(t, validConfig(), WithEventFilter(redactPlaceErrors))
	hub := m.hub.Load()

	// A later log hook (logrus/slog) would add log lines as breadcrumbs.
	hub.AddBreadcrumb(&sentrygo.Breadcrumb{Message: fmt.Sprintf("request %+v", sensitiveRequest)}, nil)
	hub.Scope().AddBreadcrumb(&sentrygo.Breadcrumb{Message: sensitiveRequest.Note}, 10)

	ctx := reporter.WithScope(context.Background())
	reporter.SetUserID(ctx, "user-1")

	// Panic with the request struct: reported by its type only.
	func() {
		defer func() {
			if r := recover(); r != nil {
				m.Recover(ctx, r)
			}
		}()
		panic(sensitiveRequest)
	}()
	// Panic with a pointer to it.
	m.Recover(ctx, &sensitiveRequest)
	// Error built from user input: redacted by the service filter.
	m.CaptureException(ctx, fmt.Errorf("oracle: place %s: %w", sensitiveRequest.BirthPlace, errPlaceNotFound))

	events := transport.Events()
	if len(events) != 3 {
		t.Fatalf("expected 3 events, got %d", len(events))
	}
	assertNoSensitiveData(t, events)

	if got, want := events[0].Message, "panic of type sentry.birthRequest"; got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
	if got, want := events[1].Message, "panic of type *sentry.birthRequest"; got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
	for _, ev := range events {
		if len(ev.Breadcrumbs) != 0 {
			t.Fatalf("breadcrumbs sent: %+v", ev.Breadcrumbs)
		}
		if ev.User.ID != "user-1" {
			t.Fatalf("user id = %q, want user-1", ev.User.ID)
		}
	}
}

func TestSafePanicValue(t *testing.T) {
	err := errors.New("boom")

	tests := []struct {
		in   any
		want any
		name string
	}{
		{name: "error kept", in: err, want: err},
		{name: "string kept", in: "boom", want: "boom"},
		{name: "struct type only", in: sensitiveRequest, want: "panic of type sentry.birthRequest"},
		{name: "int type only", in: 42, want: "panic of type int"},
		{name: "map type only", in: map[string]string{"email": "a@b.c"}, want: "panic of type map[string]string"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := safePanicValue(tt.in); got != tt.want {
				t.Fatalf("safePanicValue(%T) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

func TestEventFilters(t *testing.T) {
	var calls []string
	tag := func(name string) EventFilter {
		return func(ev *sentrygo.Event, _ *sentrygo.EventHint) *sentrygo.Event {
			calls = append(calls, name)
			// Filters run after the scrubber.
			if ev.User.Email != "" {
				t.Errorf("filter %s ran before scrubEvent", name)
			}
			return ev
		}
	}
	dropSecret := func(ev *sentrygo.Event, _ *sentrygo.EventHint) *sentrygo.Event {
		if strings.Contains(ev.Message, "secret") {
			return nil
		}
		return ev
	}

	m, transport := newTestModule(t, validConfig(),
		WithEventFilter(tag("first")), WithEventFilter(nil), WithEventFilter(dropSecret), WithEventFilter(tag("last")))
	m.hub.Load().Scope().SetUser(sentrygo.User{ID: "u1", Email: "jane@example.com"})

	m.Recover(context.Background(), "secret value")
	m.Recover(context.Background(), "plain")

	events := transport.Events()
	if len(events) != 1 || events[0].Message != "plain" {
		t.Fatalf("expected only the plain event, got %+v", events)
	}
	if want := []string{"first", "first", "last"}; strings.Join(calls, ",") != strings.Join(want, ",") {
		t.Fatalf("filter calls = %v, want %v", calls, want)
	}
}

func TestTransactionsScrubbed(t *testing.T) {
	cfg := validConfig()
	cfg.TracesSampleRate = 1

	var filtered bool
	m, transport := newTestModule(t, cfg, WithEventFilter(func(ev *sentrygo.Event, _ *sentrygo.EventHint) *sentrygo.Event {
		filtered = true
		return ev
	}))
	hub := m.hub.Load()
	hub.Scope().SetUser(sentrygo.User{ID: "u1", Email: "jane@example.com"})
	hub.AddBreadcrumb(&sentrygo.Breadcrumb{Message: sensitiveRequest.Note}, nil)

	ctx := sentrygo.SetHubOnContext(context.Background(), hub)
	span := sentrygo.StartTransaction(ctx, "test")
	span.Finish()

	events := transport.Events()
	if len(events) != 1 || events[0].Type != "transaction" {
		t.Fatalf("expected 1 transaction, got %+v", events)
	}
	if !filtered {
		t.Fatalf("event filters did not run on the transaction")
	}
	if events[0].User.Email != "" {
		t.Fatalf("transaction user not scrubbed: %+v", events[0].User)
	}
	assertNoSensitiveData(t, events)
}
