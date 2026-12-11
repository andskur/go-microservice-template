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

Scalar settings can come from env vars (`nats.url` -> `NATS_URL`, `nats.tls.ca_file` ->
`NATS_TLS_CA_FILE`), including the auth keys (`NATS_USER`, `NATS_PASSWORD`, `NATS_TOKEN`,
`NATS_CREDS_FILE`), so credentials can come from a Kubernetes Secret. Streams and consumers are lists, so define them in a config file
(`--config config.yaml`), or create them in code from your own config keys (see
[Streams and consumers from code](#streams-and-consumers-from-code)).

```yaml
nats:
  enabled: true                      # NATS_ENABLED (default false)
  url: nats://localhost:4222         # NATS_URL; comma-separated for a cluster
  name: microservice-template        # NATS_NAME, connection name shown by the server
  # Auth: at most one method (or none for local dev); setting more than one fails Init
  user: ""                           # NATS_USER (with password)
  password: ""                       # NATS_PASSWORD (with user)
  token: ""                          # NATS_TOKEN
  creds_file: ""                     # NATS_CREDS_FILE (.creds with JWT + NKey seed; recommended)
  tls:                               # optional; empty = system CA pool, no client certificate
    ca_file: ""                      # NATS_TLS_CA_FILE, PEM CA that signed the server certificate
    cert_file: ""                    # NATS_TLS_CERT_FILE, client certificate for mTLS (with key_file)
    key_file: ""                     # NATS_TLS_KEY_FILE, client key for mTLS (with cert_file)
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

### Authentication and TLS

- Prefer `creds_file` (a `.creds` file with a user JWT and NKey seed, e.g. mounted from a Secret):
  the client signs a server challenge, so no secret crosses the wire. `user`/`password` and `token`
  are sent to the server as they are, in cleartext unless the connection uses TLS.
- Use one account per environment (staging and prod must not share credentials), with the
  credentials delivered as env vars or a mounted file, never in a config file in git.
- For TLS, use a `tls://` URL. Set `tls.ca_file` when the server certificate comes from an internal
  CA (for example cert-manager), and `tls.cert_file` + `tls.key_file` when the server requires
  client certificates (mTLS).
- Credentials embedded in `url` (`nats://user:pass@host`, `nats://token@host`) work, and the module
  logs URLs with the userinfo replaced by `redacted`, but prefer the separate keys above.

### Streams and consumers from code

When stream names and subjects come from per-environment config (for example
`NATS_STREAM_ORACLE_PHOTO=STAGING_ORACLE_PHOTO`, `NATS_SUBJECT_ORACLE_PHOTO=staging.oracle.photo`),
create them in code with `EnsureStream` and `EnsureConsumer`. They take the same
`config.NATSStreamConfig` / `config.NATSConsumerConfig` structs as the config lists, with the same
duration parsing and checks (e.g. `max_deliver` must exceed the `backoff` entries), and are
idempotent. Call them after `Init` and before `Start` (`EnsureStream` also works after `Start`),
then bind the handler:

```go
stream := config.NATSStreamConfig{
	Name:      cfg.Oracle.PhotoStream,          // NATS_STREAM_ORACLE_PHOTO
	Subjects:  []string{cfg.Oracle.PhotoSubject}, // NATS_SUBJECT_ORACLE_PHOTO
	Retention: "workqueue",
	MaxAge:    "24h",
	Replicas:  3,
}
if err := app.nats.EnsureStream(ctx, stream); err != nil {
	return fmt.Errorf("ensure photo stream: %w", err)
}
consumer := config.NATSConsumerConfig{
	Stream:     stream.Name,
	Durable:    "oracle-photo-worker",
	AckWait:    "2m",
	MaxDeliver: 5,
	Backoff:    []string{"5s", "30s", "2m"},
}
if err := app.nats.EnsureConsumer(ctx, consumer); err != nil {
	return fmt.Errorf("ensure photo consumer: %w", err)
}
if err := app.nats.RegisterHandler(consumer.Stream, consumer.Durable, worker.Handle); err != nil {
	return fmt.Errorf("register photo worker: %w", err)
}
```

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

**Messages carry ids only.** Publish the id of a row the publisher has already committed
(e.g. `{"id":"..."}`) and have the worker load the rest from the database. The stream then
never holds personal or sensitive data (it is kept for the stream's retention and may be
replicated), the message stays small, and a redelivered message always sees the current state
of the row, not a stale copy.

```go
payload, err := json.Marshal(struct {
	ID string `json:"id"`
}{ID: order.ID.String()})
if err != nil {
	return fmt.Errorf("encode order event: %w", err)
}
_, err = s.events.Publish(ctx, "jobs.email", payload,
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
	var job struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(msg.Data(), &job); err != nil {
		return natsmod.Permanent(fmt.Errorf("decode email job: %w", err)) // poison: Term
	}
	order, err := w.orders.Get(ctx, job.ID) // load the rest from the database
	if errors.Is(err, ErrOrderNotFound) {
		return natsmod.Permanent(err) // nothing to do: Term
	}
	if err != nil {
		return fmt.Errorf("load order: %w", err) // retried
	}
	if err := w.sender.Send(ctx, order); err != nil {
		return fmt.Errorf("send email: %w", err) // retried
	}
	return nil // Ack
}
```

- **Handlers must be idempotent.** Delivery is at-least-once: the ack is not confirmed by the
  server, and a slow handler can outlive `ack_wait`, so the same message can be handled twice.
- **Handler errors must not include payload values** (or other user data): the error text is
  logged, set as the span status, and sent to the server as the `Term` reason (visible in the
  `MSG_TERMINATED` advisory). Wrap with ids and context only, as above.

The runner settles the message from the handler result; handlers must not Ack/Nak/Term themselves:

| Handler result | Action |
|---|---|
| `nil` | `Ack` |
| `natsmod.Permanent(err)` or a panic | `Term` (no redelivery) |
| other error, deliveries < `max_deliver` | `NakWithDelay`: the consumer `backoff` entry for this attempt, else `nak_delay` |
| other error, deliveries >= `max_deliver` | `Term` (gives up, logged at error level) |

Call `msg.InProgress()` from long-running handlers to extend `ack_wait`.

A panicking handler is recovered: the stack trace, the panic value's type and the subject are
logged at error level, and the message is terminated with the reason `handler panic`. The panic
value itself is not logged or sent, since it may contain payload data.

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
- `HealthCheck`: reports the module's own state only. It fails before `Init` and once the
  connection is closed (after `Stop`, or when `max_reconnects` is used up), not during a temporary
  disconnect: the client reconnects on its own and buffers publishes meanwhile, and a NATS blip must
  not take every pod out of rotation or restart it. It feeds readiness (`/ready`, today `GET /health`),
  never liveness.
- Disconnects and reconnects are logged (warn / info, URL redacted). To check whether the server is
  reachable right now, call `Ping(ctx)` (a round trip, bounded by `ctx` or `connect_timeout`) or
  read `Conn().Status()`.

## Testing

Tests in `internal/nats` run an embedded `nats-server` with JetStream (random port, `t.TempDir()`
store), so they need no external services:

```bash
go test -race ./internal/nats/...
```
