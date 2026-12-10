package nats

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nats-io/nats.go/jetstream"

	"microservice-template/config"
)

// settings holds the parsed (typed) module configuration.
type settings struct {
	connectTimeout   time.Duration
	reconnectWait    time.Duration
	publishTimeout   time.Duration
	publishRetryWait time.Duration
	nakDelay         time.Duration
}

// parseSettings converts duration strings from config into typed values.
func parseSettings(cfg *config.NATSConfig) (settings, error) {
	var (
		s   settings
		err error
	)
	fields := []struct {
		dst  *time.Duration
		name string
		val  string
	}{
		{&s.connectTimeout, "connect_timeout", cfg.ConnectTimeout},
		{&s.reconnectWait, "reconnect_wait", cfg.ReconnectWait},
		{&s.publishTimeout, "publish_timeout", cfg.PublishTimeout},
		{&s.publishRetryWait, "publish_retry_wait", cfg.PublishRetryWait},
		{&s.nakDelay, "nak_delay", cfg.NakDelay},
	}
	for _, f := range fields {
		if *f.dst, err = parseDuration(f.val); err != nil {
			return settings{}, fmt.Errorf("nats.%s: %w", f.name, err)
		}
	}
	if cfg.PublishRetries < 0 {
		return settings{}, fmt.Errorf("nats.publish_retries must be >= 0, got %d", cfg.PublishRetries)
	}
	return s, nil
}

// parseDuration parses a duration; an empty string means zero.
func parseDuration(val string) (time.Duration, error) {
	if val == "" {
		return 0, nil
	}
	d, err := time.ParseDuration(val)
	if err != nil {
		return 0, fmt.Errorf("parse duration %q: %w", val, err)
	}
	if d < 0 {
		return 0, fmt.Errorf("duration %q must not be negative", val)
	}
	return d, nil
}

// streamConfig converts a stream definition from config into a JetStream stream config.
func streamConfig(cfg config.NATSStreamConfig) (jetstream.StreamConfig, error) {
	if cfg.Name == "" {
		return jetstream.StreamConfig{}, errors.New("stream name is required")
	}
	if len(cfg.Subjects) == 0 {
		return jetstream.StreamConfig{}, fmt.Errorf("stream %s: at least one subject is required", cfg.Name)
	}

	sc := jetstream.StreamConfig{
		Name:     cfg.Name,
		Subjects: cfg.Subjects,
		Replicas: cfg.Replicas,
	}

	switch strings.ToLower(cfg.Retention) {
	case "", "limits":
		sc.Retention = jetstream.LimitsPolicy
	case "interest":
		sc.Retention = jetstream.InterestPolicy
	case "workqueue":
		sc.Retention = jetstream.WorkQueuePolicy
	default:
		return jetstream.StreamConfig{}, fmt.Errorf("stream %s: unknown retention %q (use limits, interest or workqueue)",
			cfg.Name, cfg.Retention)
	}

	switch strings.ToLower(cfg.Storage) {
	case "", "file":
		sc.Storage = jetstream.FileStorage
	case "memory":
		sc.Storage = jetstream.MemoryStorage
	default:
		return jetstream.StreamConfig{}, fmt.Errorf("stream %s: unknown storage %q (use file or memory)",
			cfg.Name, cfg.Storage)
	}

	var err error
	if sc.MaxAge, err = parseDuration(cfg.MaxAge); err != nil {
		return jetstream.StreamConfig{}, fmt.Errorf("stream %s max_age: %w", cfg.Name, err)
	}
	if sc.Duplicates, err = parseDuration(cfg.Duplicates); err != nil {
		return jetstream.StreamConfig{}, fmt.Errorf("stream %s duplicates: %w", cfg.Name, err)
	}
	return sc, nil
}

// consumerConfig converts a consumer definition from config into a durable pull consumer config.
func consumerConfig(cfg config.NATSConsumerConfig) (jetstream.ConsumerConfig, error) {
	if cfg.Stream == "" || cfg.Durable == "" {
		return jetstream.ConsumerConfig{}, errors.New("consumer stream and durable are required")
	}

	cc := jetstream.ConsumerConfig{
		Durable:       cfg.Durable,
		FilterSubject: cfg.FilterSubject,
		AckPolicy:     jetstream.AckExplicitPolicy,
		MaxDeliver:    cfg.MaxDeliver,
		MaxAckPending: cfg.MaxAckPending,
	}

	var err error
	if cc.AckWait, err = parseDuration(cfg.AckWait); err != nil {
		return jetstream.ConsumerConfig{}, fmt.Errorf("consumer %s ack_wait: %w", cfg.Durable, err)
	}
	for _, b := range cfg.Backoff {
		d, err := parseDuration(b)
		if err != nil {
			return jetstream.ConsumerConfig{}, fmt.Errorf("consumer %s backoff: %w", cfg.Durable, err)
		}
		cc.BackOff = append(cc.BackOff, d)
	}
	if len(cc.BackOff) > 0 && cc.MaxDeliver > 0 && cc.MaxDeliver <= len(cc.BackOff) {
		return jetstream.ConsumerConfig{}, fmt.Errorf("consumer %s: max_deliver (%d) must be greater than the number "+
			"of backoff entries (%d)", cfg.Durable, cc.MaxDeliver, len(cc.BackOff))
	}
	return cc, nil
}

// consumerKey identifies a consumer by stream and durable name.
func consumerKey(stream, durable string) string {
	return stream + "/" + durable
}
