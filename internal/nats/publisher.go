package nats

import (
	"context"
	"errors"
	"fmt"
	"time"

	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
	"github.com/nats-io/nuid"
	"go.opentelemetry.io/otel/codes"

	"microservice-template/pkg/logger"
)

// maxPublishBackoff caps the exponential backoff between publish attempts.
const maxPublishBackoff = 5 * time.Second

// Publisher publishes messages to JetStream. Depend on this interface in
// services/handlers so tests can use a fake; *Module implements it.
type Publisher interface {
	Publish(ctx context.Context, subject string, data []byte, opts ...PublishOption) (*jetstream.PubAck, error)
}

var _ Publisher = (*Module)(nil)

// PublishOption customizes a single Publish call.
type PublishOption func(*publishOptions)

type publishOptions struct {
	header         natsgo.Header
	msgID          string
	expectedStream string
}

// WithMsgID sets the Nats-Msg-Id header used by JetStream to drop duplicates
// within the stream's duplicates window. Use a stable business key (e.g. the
// outbox row or entity ID + event type) so that re-publishing the same event,
// even from another process, is deduplicated. If omitted, Publish generates a
// random ID once per call, which deduplicates its own retries only.
func WithMsgID(id string) PublishOption {
	return func(o *publishOptions) { o.msgID = id }
}

// WithHeader adds a message header.
func WithHeader(key, value string) PublishOption {
	return func(o *publishOptions) {
		if o.header == nil {
			o.header = natsgo.Header{}
		}
		o.header.Add(key, value)
	}
}

// WithExpectStream makes the publish fail unless the subject is stored in the named stream.
func WithExpectStream(stream string) PublishOption {
	return func(o *publishOptions) { o.expectedStream = stream }
}

// Publish publishes data to a JetStream subject and waits for the stream ack.
//
// Failed attempts are retried (nats.publish_retries) with exponential backoff
// starting at nats.publish_retry_wait. Every attempt carries the same
// Nats-Msg-Id, so a retry after a lost ack does not store the message twice.
// The trace context of ctx is injected into the message headers.
//
// Typical use is publishing after the database transaction commits. That is
// at-least-once only while the process stays alive: if it dies between commit
// and publish, the event is lost. Use a transactional outbox (write the event
// in the same transaction, relay it with Publish + WithMsgID(outboxID)) when
// that matters.
func (m *Module) Publish(ctx context.Context, subject string, data []byte,
	opts ...PublishOption) (*jetstream.PubAck, error) {
	if m.js == nil {
		return nil, errors.New("nats module not initialized")
	}

	po := publishOptions{}
	for _, opt := range opts {
		opt(&po)
	}
	if po.msgID == "" {
		po.msgID = nuid.Next()
	}

	ctx, span := startProducerSpan(ctx, subject)
	defer span.End()

	msg := &natsgo.Msg{Subject: subject, Data: data, Header: po.header}
	injectTrace(ctx, msg)

	jsOpts := []jetstream.PublishOpt{jetstream.WithMsgID(po.msgID)}
	if po.expectedStream != "" {
		jsOpts = append(jsOpts, jetstream.WithExpectStream(po.expectedStream))
	}

	ack, err := m.publishWithRetry(ctx, msg, jsOpts)
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
		return nil, err
	}
	return ack, nil
}

// publishWithRetry publishes msg, retrying with exponential backoff.
func (m *Module) publishWithRetry(ctx context.Context, msg *natsgo.Msg,
	opts []jetstream.PublishOpt) (*jetstream.PubAck, error) {
	wait := m.settings.publishRetryWait
	attempts := m.config.PublishRetries + 1

	var lastErr error
	for attempt := 1; attempt <= attempts; attempt++ {
		ack, err := m.publishOnce(ctx, msg, opts)
		if err == nil {
			return ack, nil
		}
		lastErr = err

		if ctx.Err() != nil || attempt == attempts {
			break
		}
		logger.FromContext(ctx).Warnf("nats publish to %s failed (attempt %d/%d), retrying in %s: %v",
			msg.Subject, attempt, attempts, wait, err)

		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, fmt.Errorf("publish to %s: %w", msg.Subject, ctx.Err())
		case <-timer.C:
		}
		wait = min(wait*2, maxPublishBackoff)
	}
	return nil, fmt.Errorf("publish to %s after %d attempt(s): %w", msg.Subject, attempts, lastErr)
}

// publishOnce performs a single publish attempt bounded by nats.publish_timeout.
func (m *Module) publishOnce(ctx context.Context, msg *natsgo.Msg,
	opts []jetstream.PublishOpt) (*jetstream.PubAck, error) {
	if m.settings.publishTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, m.settings.publishTimeout)
		defer cancel()
	}
	return m.js.PublishMsg(ctx, msg, opts...)
}
