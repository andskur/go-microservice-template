# NATS JetStream Guide

The optional `internal/nats` module connects to NATS, creates JetStream streams and durable
pull consumers from config, publishes with retries and deduplication, and runs worker
handlers with ack, redelivery and max-deliver handling. It is off by default.

Built on `github.com/nats-io/nats.go` and its `jetstream` package (not the legacy
`JetStreamContext` API).

## Local server

`docker-compose.yml` has a `nats` service (pinned `nats:2.15.3-alpine`) with JetStream enabled
(`-js`), data in `./data/nats` and monitoring on port 8222 (`/healthz` is used as the healthcheck):

```bash
docker compose up -d nats
curl http://localhost:8222/healthz
```

## Configuration

Scalar settings can come from env vars (`nats.url` -> `NATS_URL`). Streams and consumers are
lists, so define them in a config file (`--config config.yaml`).

```yaml
nats:
  enabled: true                      # NATS_ENABLED (default false)
  url: nats://localhost:4222         # NATS_URL; comma-separated for a cluster
  name: microservice-template        # NATS_NAME, connection name shown by the server
  # Auth: pick one (or none for local dev)
  user: ""                           # NATS_USER
  password: ""                       # NATS_PASSWORD
  token: ""                          # NATS_TOKEN
  creds_file: ""                     # NATS_CREDS_FILE (.creds with JWT + NKey seed)
  connect_timeout: 5s                # NATS_CONNECT_TIMEOUT
  reconnect_wait: 2s                 # NATS_RECONNECT_WAIT
  max_reconnects: -1                 # NATS_MAX_RECONNECTS (-1 = forever)
  publish_timeout: 5s                # NATS_PUBLISH_TIMEOUT, per publish attempt
  publish_retries: 3                 # NATS_PUBLISH_RETRIES, extra attempts after the first
  publish_retry_wait: 200ms          # NATS_PUBLISH_RETRY_WAIT, first backoff (doubles, capped at 5s)
  nak_delay: 5s                      # NATS_NAK_DELAY, redelivery delay after a handler error
  streams:
    - name: JOBS
      subjects: ["jobs.>"]
      retention: workqueue           # limits (default) | interest | workqueue
      max_age: 24h                   # empty = unlimited
      storage: file                  # file (default) | memory
      replicas: 1
      duplicates: 2m                 # Nats-Msg-Id dedup window; empty = server default (2m)
  consumers:
    - stream: JOBS
      durable: email-worker
      filter_subject: jobs.email
      ack_wait: 30s
      max_deliver: 5                 # -1/0 = unlimited
      backoff: ["1s", "5s", "30s"]   # optional; must have fewer entries than max_deliver
      max_ack_pending: 0             # 0 = server default
      workers: 1                     # concurrent handler goroutines (default 1)
```

Streams and consumers are created or updated on `Init` (`CreateOrUpdateStream` /
`CreateOrUpdateConsumer`), so restarting with changed settings updates them in place.
Settings the server cannot change (for example storage type) make `Init` fail with the server error.

## Wiring

`internal/application.go` registers the module in `registerNATS` (infrastructure level, before the
service). `app.NATS()` returns it, or nil when disabled. Pass it by constructor injection to the code
that needs it, and depend on the `nats.Publisher` interface so tests can use a fake:

```go
type OrderService struct {
	events natsmod.Publisher // nil when NATS is disabled
}
```

Handlers must be registered before `Serve` starts the modules, e.g. at the end of `registerModules`:

```go
if app.nats != nil {
	worker := jobs.NewEmailWorker(app.svc)
	if err := app.nats.RegisterHandler("JOBS", "email-worker", worker.Handle); err != nil {
		return fmt.Errorf("register email worker: %w", err)
	}
}
```

The consumer must be listed in `nats.consumers` or already exist on the server. Configured
consumers without a handler are left alone (another service may consume them).

## Publishing

```go
_, err := s.events.Publish(ctx, "jobs.email", payload,
	natsmod.WithMsgID("order-"+order.ID.String()+"-confirmation"),
	natsmod.WithHeader("Content-Type", "application/json"),
)
```

- Waits for the stream ack. Failed attempts are retried with exponential backoff.
- Every attempt carries the same `Nats-Msg-Id`, so a retry after a lost ack is not stored twice.
  Without `WithMsgID` a random ID is generated per call (dedups its own retries only); pass a stable
  business key to also dedup re-publishes from other calls or processes within the stream's
  `duplicates` window.
- `WithExpectStream("JOBS")` fails the publish if the subject is not stored in that stream.

### Publish after commit and the outbox caveat

Publishing after the database transaction commits, with retries and a msg-id, gives at-least-once
delivery while the process stays alive. If the process dies (or every retry fails) between the commit
and the publish, the event is lost. When that matters, use a transactional outbox: insert the event in
an `outbox` table in the same transaction, and have a relay loop publish pending rows with
`WithMsgID(<outbox row id>)` and mark them sent. The msg-id makes relay retries and crashes safe.

## Consuming

```go
func (w *EmailWorker) Handle(ctx context.Context, msg jetstream.Msg) error {
	var job EmailJob
	if err := json.Unmarshal(msg.Data(), &job); err != nil {
		return natsmod.Permanent(fmt.Errorf("decode email job: %w", err)) // poison: Term
	}
	if err := w.sender.Send(ctx, job); err != nil {
		return fmt.Errorf("send email: %w", err) // retried
	}
	return nil // Ack
}
```

The runner settles the message from the handler result; handlers must not Ack/Nak/Term themselves:

| Handler result | Action |
|---|---|
| `nil` | `Ack` |
| `natsmod.Permanent(err)` or a panic | `Term` (no redelivery) |
| other error, deliveries < `max_deliver` | `NakWithDelay`: the consumer `backoff` entry for this attempt, else `nak_delay` |
| other error, deliveries >= `max_deliver` | `Term` (gives up, logged at error level) |

Call `msg.InProgress()` from long-running handlers to extend `ack_wait`.

## Tracing

`Publish` injects the trace context of `ctx` into the message headers and each handler's `ctx`
carries a consumer span started from the extracted context. Both use the OpenTelemetry globals
(`otel.GetTextMapPropagator()`, `otel.Tracer`), which are no-ops until an OTel setup installs a
propagator and tracer provider; nothing else needs to change.

## Lifecycle and health

- `Init`: connect (fails fast if the server is unreachable), create/update streams and consumers.
- `Start`: start one `Consume` loop per worker for each registered handler.
- `Stop`: stop consuming (buffered, unprocessed messages are redelivered after `ack_wait`), wait for
  in-flight handlers until the stop deadline, cancel the handler context if it expires, then drain and
  close the connection. Idempotent.
- `HealthCheck`: error unless the connection status is `CONNECTED`; included in `GET /health`.

## Testing

Tests in `internal/nats` run an embedded `nats-server` with JetStream (random port, `t.TempDir()`
store), so they need no external services:

```bash
go test -race ./internal/nats/...
```
