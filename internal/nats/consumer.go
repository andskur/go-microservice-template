package nats

import (
	"context"
	"errors"
	"fmt"
	"runtime/debug"
	"time"

	"github.com/nats-io/nats.go/jetstream"
	"go.opentelemetry.io/otel/codes"

	"microservice-template/internal/reporter"
	"microservice-template/pkg/logger"
)

// Handler processes one JetStream message. The runner acknowledges the
// message based on the result, so handlers must not Ack/Nak/Term themselves:
//   - nil: Ack.
//   - error wrapped with Permanent: Term (poison message, never redelivered).
//   - other error: Nak with delay, or Term once max_deliver attempts are used up.
//
// Handlers may call msg.InProgress() to extend the ack deadline for long work.
// ctx carries the consumer span (parented to the producer's trace) and is
// canceled if Stop's deadline expires before the handler returns.
type Handler func(ctx context.Context, msg jetstream.Msg) error

// permanentError marks an error that must not be retried.
type permanentError struct{ err error }

func (e *permanentError) Error() string { return e.err.Error() }
func (e *permanentError) Unwrap() error { return e.err }

// Permanent wraps err so the consumer runner terminates the message (Term)
// instead of scheduling a redelivery. Use it for poison messages (e.g. invalid payload).
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return &permanentError{err: err}
}

// IsPermanent reports whether err was wrapped with Permanent.
func IsPermanent(err error) bool {
	var p *permanentError
	return errors.As(err, &p)
}

// subscription binds a handler to a consumer.
type subscription struct {
	handler Handler
	stream  string
	durable string
}

// RegisterHandler binds a handler to the durable pull consumer stream/durable.
// It must be called before Start; the consumer is either listed in
// nats.consumers or already exists on the server.
func (m *Module) RegisterHandler(stream, durable string, handler Handler) error {
	if handler == nil {
		return errors.New("nats handler must not be nil")
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	if m.started {
		return fmt.Errorf("register handler for %s: module already started", consumerKey(stream, durable))
	}
	key := consumerKey(stream, durable)
	if _, ok := m.subs[key]; ok {
		return fmt.Errorf("handler for consumer %s already registered", key)
	}
	m.subs[key] = subscription{stream: stream, durable: durable, handler: handler}
	return nil
}

// startConsumers starts the registered handlers. Callers hold m.mu.
func (m *Module) startConsumers(ctx context.Context) error {
	for key, sub := range m.subs {
		cons, ok := m.consumers[key]
		if !ok {
			var err error
			if cons, err = m.js.Consumer(ctx, sub.stream, sub.durable); err != nil {
				return fmt.Errorf("lookup consumer %s: %w", key, err)
			}
		}

		info := cons.CachedInfo()
		workers := max(m.workers[key], 1)
		for range workers {
			cc, err := cons.Consume(m.messageHandler(sub, info.Config),
				jetstream.ConsumeErrHandler(func(_ jetstream.ConsumeContext, err error) {
					logger.Log().Warnf("nats consumer %s: %v", key, err)
				}))
			if err != nil {
				return fmt.Errorf("consume %s: %w", key, err)
			}
			m.consumeCtxs = append(m.consumeCtxs, cc)
		}
		logger.Log().Infof("nats consumer %s started with %d worker(s)", key, workers)
	}
	return nil
}

// messageHandler wraps a Handler with tracing, in-flight tracking and ack handling.
func (m *Module) messageHandler(sub subscription, cfg jetstream.ConsumerConfig) jetstream.MessageHandler {
	return func(msg jetstream.Msg) {
		m.inflight.Add(1)
		defer m.inflight.Done()

		ctx, span := startConsumerSpan(m.runCtx, msg.Subject(), sub.durable, msg.Headers())
		defer span.End()

		// Only config names are tagged: the subject may carry message data.
		ctx = reporter.WithScope(ctx)
		reporter.SetTag(ctx, "transport", "nats")
		reporter.SetTag(ctx, "nats.stream", sub.stream)
		reporter.SetTag(ctx, "nats.durable", sub.durable)

		err := m.safeHandle(ctx, sub.handler, msg)
		if err != nil {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		if ackErr := m.settle(msg, cfg, err); ackErr != nil {
			logger.Log().Errorf("nats consumer %s: settle message on %s: %v",
				consumerKey(sub.stream, sub.durable), msg.Subject(), ackErr)
		}
	}
}

// safeHandle runs the handler, converting panics into permanent errors. The
// stack and the panic value's type are logged so poison messages can be
// debugged; the panic value itself is not logged, traced, reported or sent as
// the Term reason, because it may carry payload data. The error reporter gets
// the panic's type only.
func (m *Module) safeHandle(ctx context.Context, handler Handler, msg jetstream.Msg) (err error) {
	defer func() {
		if r := recover(); r != nil {
			logger.Log().Errorf("nats: handler panic (%T) on %s\n%s", r, msg.Subject(), debug.Stack())
			reporter.OrNop(m.reporter).Recover(ctx, fmt.Sprintf("nats handler panic of type %T", r))
			err = Permanent(errors.New("handler panic"))
		}
	}()
	return handler(ctx, msg)
}

// settle acknowledges msg according to the handler result.
func (m *Module) settle(msg jetstream.Msg, cfg jetstream.ConsumerConfig, handlerErr error) error {
	if handlerErr == nil {
		return msg.Ack()
	}

	var delivered uint64 = 1
	if md, err := msg.Metadata(); err == nil {
		delivered = md.NumDelivered
	}

	if IsPermanent(handlerErr) {
		logger.Log().Errorf("nats: terminating message on %s: %v", msg.Subject(), handlerErr)
		return msg.TermWithReason(handlerErr.Error())
	}
	if cfg.MaxDeliver > 0 && delivered >= uint64(cfg.MaxDeliver) {
		logger.Log().Errorf("nats: giving up on message on %s after %d deliveries: %v",
			msg.Subject(), delivered, handlerErr)
		return msg.TermWithReason("max deliver reached: " + handlerErr.Error())
	}

	delay := m.nakDelay(cfg, delivered)
	logger.Log().Warnf("nats: handler failed for %s (delivery %d), redelivering in %s: %v",
		msg.Subject(), delivered, delay, handlerErr)
	return msg.NakWithDelay(delay)
}

// nakDelay returns the redelivery delay: the consumer backoff entry for this
// delivery if configured, otherwise nats.nak_delay.
func (m *Module) nakDelay(cfg jetstream.ConsumerConfig, delivered uint64) time.Duration {
	if n := uint64(len(cfg.BackOff)); n > 0 {
		idx := min(max(delivered, 1), n) - 1
		return cfg.BackOff[idx]
	}
	return m.settings.nakDelay
}
