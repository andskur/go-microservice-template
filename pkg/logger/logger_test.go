package logger

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sirupsen/logrus"
)

func TestLogSingleton(t *testing.T) {
	first := Log()
	second := Log()

	if first == nil || second == nil {
		t.Fatalf("expected logger instances, got nil")
	}

	if first != second {
		t.Fatalf("expected singleton instance, got different pointers")
	}
}

func TestLogFormatter(t *testing.T) {
	log := Log()
	formatter, ok := log.Formatter.(*logrus.TextFormatter)
	if !ok {
		t.Fatalf("expected TextFormatter, got %T", log.Formatter)
	}
	if !formatter.FullTimestamp {
		t.Fatalf("expected FullTimestamp to be true")
	}
}

func TestParseFormat(t *testing.T) {
	tests := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{in: "", want: FormatText},
		{in: "text", want: FormatText},
		{in: "JSON", want: FormatJSON},
		{in: " json ", want: FormatJSON},
		{in: "xml", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := ParseFormat(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ParseFormat(%q) err = %v, wantErr %v", tt.in, err, tt.wantErr)
			}
			if got != tt.want {
				t.Fatalf("ParseFormat(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestParseLevel(t *testing.T) {
	tests := []struct {
		in      string
		want    logrus.Level
		wantErr bool
	}{
		{in: "", want: logrus.InfoLevel},
		{in: "info", want: logrus.InfoLevel},
		{in: "DEBUG", want: logrus.DebugLevel},
		{in: "warn", want: logrus.WarnLevel},
		{in: "error", want: logrus.ErrorLevel},
		{in: "loud", wantErr: true},
		{in: "fatal", wantErr: true},
		{in: "panic", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			got, err := ParseLevel(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("ParseLevel(%q) err = %v, wantErr %v", tt.in, err, tt.wantErr)
			}
			if err != nil {
				if !strings.Contains(err.Error(), tt.in) {
					t.Fatalf("error %q should mention the bad value", err)
				}
				return
			}
			if got != tt.want {
				t.Fatalf("ParseLevel(%q) = %v, want %v", tt.in, got, tt.want)
			}
		})
	}
}

type ctxKey struct{}

func newTestLogger(t *testing.T, opts Options) (*logrus.Logger, *fieldsHook, *bytes.Buffer) {
	t.Helper()
	log := logrus.New()
	h := &fieldsHook{}
	log.AddHook(h)
	var buf bytes.Buffer
	if err := configure(log, h, opts, &buf); err != nil {
		t.Fatalf("configure: %v", err)
	}
	return log, h, &buf
}

func TestConfigureJSONShape(t *testing.T) {
	log, h, buf := newTestLogger(t, Options{Format: "json", Level: "debug", Service: "svc", Version: "v1.2.3"})
	h.extractors = append(h.extractors, func(ctx context.Context) logrus.Fields {
		if id, ok := ctx.Value(ctxKey{}).(string); ok {
			return logrus.Fields{"trace_id": id}
		}
		return nil
	})

	ctx := context.WithValue(context.Background(), ctxKey{}, "abc123")
	log.WithContext(ctx).WithField("method", "Get").Debug("hello")

	var got map[string]interface{}
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("output is not JSON: %v (%q)", err, buf.String())
	}
	want := map[string]string{
		"msg": "hello", "level": "debug", "service": "svc", "version": "v1.2.3",
		"trace_id": "abc123", "method": "Get",
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("field %q = %v, want %q", k, got[k], v)
		}
	}
	if _, ok := got["time"]; !ok {
		t.Errorf("missing time field")
	}
}

func TestConfigureJSONNoContextNoTraceFields(t *testing.T) {
	log, h, buf := newTestLogger(t, Options{Format: "json", Service: "svc"})
	h.extractors = append(h.extractors, func(context.Context) logrus.Fields {
		return logrus.Fields{"trace_id": "x"}
	})

	log.Info("plain")

	var got map[string]interface{}
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("output is not JSON: %v", err)
	}
	if _, ok := got["trace_id"]; ok {
		t.Errorf("trace_id must only be added for entries with a context")
	}
	if _, ok := got[FieldVersion]; ok {
		t.Errorf("empty version must not be added")
	}
}

func TestConfigureLevelFilters(t *testing.T) {
	log, _, buf := newTestLogger(t, Options{Format: "json", Level: "warn"})
	log.Info("dropped")
	if buf.Len() != 0 {
		t.Fatalf("info should be filtered at warn level, got %q", buf.String())
	}
}

func TestConfigureTextHasNoStaticFields(t *testing.T) {
	log, h, _ := newTestLogger(t, Options{Format: "text", Service: "svc", Version: "v1"})
	if _, ok := log.Formatter.(*logrus.TextFormatter); !ok {
		t.Fatalf("expected TextFormatter, got %T", log.Formatter)
	}
	if len(h.static) != 0 {
		t.Fatalf("text format should not add static fields, got %v", h.static)
	}
}

func TestConfigureInvalid(t *testing.T) {
	tests := []Options{{Format: "yaml"}, {Level: "verbose"}}
	for _, opts := range tests {
		log := logrus.New()
		if err := configure(log, &fieldsHook{}, opts, &bytes.Buffer{}); err == nil {
			t.Errorf("configure(%+v) expected error", opts)
		}
	}
}

func TestFromContextUsesRegisteredExtractor(t *testing.T) {
	ctx := context.WithValue(context.Background(), ctxKey{}, "id-1")
	entry := FromContext(ctx)
	if entry.Context != ctx {
		t.Fatalf("FromContext should bind the context")
	}

	// Exercise the hook directly to avoid mutating the global extractor list.
	h := &fieldsHook{extractors: []ContextExtractor{func(c context.Context) logrus.Fields {
		return logrus.Fields{"trace_id": c.Value(ctxKey{})}
	}}}
	e := logrus.NewEntry(logrus.New()).WithContext(ctx).WithField("trace_id", "explicit")
	if err := h.Fire(e); err != nil {
		t.Fatalf("Fire: %v", err)
	}
	if e.Data["trace_id"] != "explicit" {
		t.Fatalf("explicit fields must win, got %v", e.Data["trace_id"])
	}
}

func TestRedactedKeys(t *testing.T) {
	log, h, buf := newTestLogger(t, Options{Format: "json"})
	h.redacted = map[string]struct{}{"email": {}, "birth_date": {}}

	log.WithFields(logrus.Fields{"Email": "x@y.z", "birth_date": "1990-01-02", "user_id": "u-1"}).Info("hello")

	var got map[string]interface{}
	if err := json.Unmarshal(buf.Bytes(), &got); err != nil {
		t.Fatalf("decode %q: %v", buf.String(), err)
	}
	if got["Email"] != RedactedValue || got["birth_date"] != RedactedValue {
		t.Fatalf("expected redacted values, got %v", got)
	}
	if got["user_id"] != "u-1" {
		t.Fatalf("unrelated field changed: %v", got)
	}
	if strings.Contains(buf.String(), "x@y.z") || strings.Contains(buf.String(), "1990-01-02") {
		t.Fatalf("sensitive value leaked: %s", buf.String())
	}
}

func TestRegisterRedactedKeys(t *testing.T) {
	hook.mu.RLock()
	prev := hook.redacted
	hook.mu.RUnlock()
	t.Cleanup(func() {
		hook.mu.Lock()
		hook.redacted = prev
		hook.mu.Unlock()
	})

	RegisterRedactedKeys(" Note ", "")
	hook.mu.RLock()
	_, ok := hook.redacted["note"]
	_, empty := hook.redacted[""]
	hook.mu.RUnlock()
	if !ok || empty {
		t.Fatalf("expected normalized key 'note' only, got %v", hook.redacted)
	}
}
