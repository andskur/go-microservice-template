# Task 5: Docker Compose (Template)

Objective: orchestrate all services plus dependencies.

Template Steps (fill from requirements)
- Pre-build: copy protocols into each service and update Dockerfiles to copy protocols first and use correct binary names.
- Migration strategy: a `migrate` service built from the service image running `migrate up` (migrations are embedded in the binary), with the service depending on it (`service_completed_successfully`).
- Write docker-compose.yml with services, builds/images, env vars (explicitly enable modules), networks, volumes, health checks.
- Add .env (compose) with shared settings.
- Build and start: `docker-compose build`, `docker-compose up -d`.
- Verify: `docker-compose ps`, health endpoints/grpc health.

Notes
- Ensure GRPC_ENABLED/HTTP_ENABLED/DATABASE_ENABLED and GRPC_CLIENTS_<NAME>_ADDRESS are set per service (modules default to false).
- Service discovery: service names and registration must match proto (case-sensitive).

Verification
- All containers healthy; services can talk to each other.

Confirmation required: show compose status/logs; await user before integration tests.
