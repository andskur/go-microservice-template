// Package logger provides a shared logrus-based logger.
//
// The logger defaults to human-readable text on stderr. Configure switches it
// to JSON on stdout (for log shippers such as Loki) and sets the level.
// Context-aware logging goes through FromContext; packages such as tracing
// can contribute fields (e.g. trace_id) via RegisterContextExtractor without
// this package depending on them.
package logger

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"

	"github.com/sirupsen/logrus"
)

// Supported log formats.
const (
	FormatText = "text"
	FormatJSON = "json"
)

// Standard field names added to log entries.
const (
	FieldService = "service"
	FieldVersion = "version"
)

// Logger represents the shared logger wrapper.
type Logger struct {
	*logrus.Logger
}

// Options configures the shared logger.
type Options struct {
	Format  string // text (default) or json
	Level   string // logrus level name (default info)
	Service string // service name, added as a field in JSON format
	Version string // service version, added as a field in JSON format
}

// RedactedValue replaces the value of fields registered with RegisterRedactedKeys.
const RedactedValue = "[REDACTED]"

// ContextExtractor returns fields derived from ctx (e.g. trace and span IDs).
// It must be cheap and return nil when there is nothing to add.
type ContextExtractor func(ctx context.Context) logrus.Fields

var (
	instance *Logger
	once     sync.Once
	hook     = &fieldsHook{}
)

// Log returns a singleton logger instance.
func Log() *Logger {
	once.Do(func() {
		log := logrus.New()
		log.SetFormatter(textFormatter())
		log.AddHook(hook)

		instance = &Logger{log}
	})
	return instance
}

// FromContext returns a log entry bound to ctx. Fields from registered
// context extractors (such as trace_id/span_id) are added when the entry is written.
func FromContext(ctx context.Context) *logrus.Entry {
	return Log().WithContext(ctx)
}

// RegisterContextExtractor adds an extractor whose fields are attached to
// every entry that carries a context (see FromContext / WithContext).
func RegisterContextExtractor(extractor ContextExtractor) {
	if extractor == nil {
		return
	}
	hook.mu.Lock()
	defer hook.mu.Unlock()
	hook.extractors = append(hook.extractors, extractor)
}

// RegisterRedactedKeys adds field keys (case-insensitive) whose values are
// replaced with RedactedValue in every entry. It guards against a careless
// WithField with sensitive data; it does not inspect the message text.
func RegisterRedactedKeys(keys ...string) {
	hook.mu.Lock()
	defer hook.mu.Unlock()
	for _, k := range keys {
		k = strings.ToLower(strings.TrimSpace(k))
		if k == "" {
			continue
		}
		if hook.redacted == nil {
			hook.redacted = make(map[string]struct{})
		}
		hook.redacted[k] = struct{}{}
	}
}

// Configure applies opts to the shared logger. It is safe to call more than once.
func Configure(opts Options) error {
	return configure(Log().Logger, hook, opts, os.Stdout)
}

// configure applies opts to log; jsonOut is the destination for JSON output.
func configure(log *logrus.Logger, h *fieldsHook, opts Options, jsonOut io.Writer) error {
	level, err := ParseLevel(opts.Level)
	if err != nil {
		return err
	}
	format, err := ParseFormat(opts.Format)
	if err != nil {
		return err
	}

	var static logrus.Fields
	switch format {
	case FormatJSON:
		log.SetFormatter(&logrus.JSONFormatter{})
		log.SetOutput(jsonOut)
		static = logrus.Fields{}
		if opts.Service != "" {
			static[FieldService] = opts.Service
		}
		if opts.Version != "" {
			static[FieldVersion] = opts.Version
		}
	default:
		// Text keeps the historical behavior (stderr, no extra static fields).
		log.SetFormatter(textFormatter())
		log.SetOutput(os.Stderr)
	}
	log.SetLevel(level)

	h.mu.Lock()
	h.static = static
	h.mu.Unlock()
	return nil
}

// ParseFormat validates a log format name; empty means text.
func ParseFormat(format string) (string, error) {
	switch f := strings.ToLower(strings.TrimSpace(format)); f {
	case "", FormatText:
		return FormatText, nil
	case FormatJSON:
		return FormatJSON, nil
	default:
		return "", fmt.Errorf("unknown log format %q (want %q or %q)", format, FormatText, FormatJSON)
	}
}

// ParseLevel validates a log level name; empty means info.
// fatal and panic are rejected: they would silently drop every error log.
func ParseLevel(level string) (logrus.Level, error) {
	switch l := strings.ToLower(strings.TrimSpace(level)); l {
	case "":
		return logrus.InfoLevel, nil
	case "trace", "debug", "info", "warn", "warning", "error":
		return logrus.ParseLevel(l)
	default:
		return 0, fmt.Errorf("unknown log level %q (want one of trace, debug, info, warn, error)", level)
	}
}

func textFormatter() *logrus.TextFormatter {
	return &logrus.TextFormatter{FullTimestamp: true}
}

// fieldsHook adds static fields and context-derived fields to every entry
// and masks redacted keys. Fields already set on the entry take precedence.
type fieldsHook struct {
	static     logrus.Fields
	redacted   map[string]struct{}
	extractors []ContextExtractor
	mu         sync.RWMutex
}

// Levels implements logrus.Hook.
func (h *fieldsHook) Levels() []logrus.Level {
	return logrus.AllLevels
}

// Fire implements logrus.Hook.
func (h *fieldsHook) Fire(entry *logrus.Entry) error {
	h.mu.RLock()
	defer h.mu.RUnlock()

	for k, v := range h.static {
		setIfAbsent(entry, k, v)
	}
	if entry.Context != nil {
		for _, extract := range h.extractors {
			for k, v := range extract(entry.Context) {
				setIfAbsent(entry, k, v)
			}
		}
	}
	if len(h.redacted) > 0 {
		for k := range entry.Data {
			if _, ok := h.redacted[strings.ToLower(k)]; ok {
				entry.Data[k] = RedactedValue
			}
		}
	}
	return nil
}

func setIfAbsent(entry *logrus.Entry, key string, value interface{}) {
	if _, ok := entry.Data[key]; !ok {
		entry.Data[key] = value
	}
}
