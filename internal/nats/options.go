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
	if err := validateAuth(cfg); err != nil {
		return settings{}, err
	}
	if err := validateTLS(cfg.TLS); err != nil {
		return settings{}, err
	}
	return s, nil
}

// validateAuth allows at most one auth method: user/password, token or creds_file.
func validateAuth(cfg *config.NATSConfig) error {
	var methods []string
	if cfg.User != "" || cfg.Password != "" {
		if cfg.User == "" || cfg.Password == "" {
			return errors.New("nats.user and nats.password must be set together")
		}
		methods = append(methods, "user/password")
	}
	if cfg.Token != "" {
		methods = append(methods, "token")
	}
	if cfg.CredsFile != "" {
		methods = append(methods, "creds_file")
	}
	if len(methods) > 1 {
		return fmt.Errorf("nats: set only one auth method, got %s", strings.Join(methods, ", "))
	}
	return nil
}

// validateTLS requires the client certificate and key to be set together.
func validateTLS(cfg config.NATSTLSConfig) error {
	if (cfg.CertFile == "") != (cfg.KeyFile == "") {
		return errors.New("nats.tls.cert_file and nats.tls.key_file must be set together")
	}
	return nil
}

// redactedUserinfo replaces credentials embedded in a server URL.
const redactedUserinfo = "redacted"

// redactURLs strips userinfo (user, password or token) from each entry of a
// comma-separated server URL list, so it is safe to log.
func redactURLs(urls string) string {
	parts := strings.Split(urls, ",")
	for i, p := range parts {
		parts[i] = redactURL(strings.TrimSpace(p))
	}
	return strings.Join(parts, ",")
}

// redactURL replaces the userinfo of one server URL ("nats://user:pass@host",
// "nats://token@host", "user:pass@host") with a placeholder. It works on the
// raw string rather than url.Parse: url.Redacted keeps the username (a token
// in "nats://token@host"), and unencoded passwords containing "/" or "#" do
// not parse as userinfo at all.
func redactURL(raw string) string {
	scheme, rest := "", raw
	if i := strings.Index(raw, "://"); i >= 0 {
		scheme, rest = raw[:i+3], raw[i+3:]
	}
	if at := strings.LastIndex(rest, "@"); at >= 0 {
		return scheme + redactedUserinfo + rest[at:]
	}
	return raw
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
