# Go Payments Backend

A production-grade, distributed payments backend built in Go. Designed around **six microservices and one double-entry ledger**, it demonstrates end-to-end financial correctness, saga orchestration, mutual TLS, zero-downtime Kubernetes deployments, and chaos-tested resilience.

## Architecture Overview

```mermaid
flowchart LR
    C[Clients<br/>REST + JSON] --> GW[API Gateway :8080<br/>JWT · Rate Limits · Timeouts]

    GW -->|HTTP| AUTH[auth<br/>Argon2id · Ed25519 JWTs]
    GW -->|gRPC + mTLS| WALLET[wallet<br/>Double-Entry Ledger · Holds]
    GW -->|HTTP / gRPC| XFER[transfer<br/>Sagas · State Machine]

    AUTH --> PG[(PostgreSQL<br/>1 DB per Service)]
    WALLET --> PG
    XFER --> PG
    XFER --> REDIS[(Redis<br/>Rate Limits · Idempotency)]
    XFER -->|Transactional Outbox| NATS[(NATS JetStream)]

    NATS -.-> NOTIF[notification<br/>Idempotent Consumer · DLQ]
    NATS -.-> WH[webhook :8085<br/>HMAC-SHA256 Signed Delivery]
    WH -->|POST /webhooks| M[Merchant Servers]
```

> **Observability across every hop:** OpenTelemetry traces (`OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318`) $\rightarrow$ **Jaeger** · Prometheus metrics $\rightarrow$ **Grafana** · Structured logs correlated with **Trace IDs**.

## Services

| Service            | Responsibility                                                                                                                                                                                        | Protocol & Storage                                    |
| :----------------- | :---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | :---------------------------------------------------- |
| **`gateway`**      | Single public entry point (`:8080`): routing, Ed25519 JWT verification, CORS, rate/body limits, timeouts, request IDs, and JSON $\leftrightarrow$ gRPC translation. Intentionally thin and stateless. | REST/JSON (Edge) $\rightarrow$ HTTP / gRPC (Internal) |
| **`auth`**         | User authentication with `argon2id`, 15-minute Ed25519-signed access tokens, and refresh token rotation with reuse detection.                                                                         | HTTP, PostgreSQL                                      |
| **`wallet`**       | Double-entry ledger, balance holds, deterministic row-lock ordering (deadlock prevention), multi-currency support, and reconciliation jobs.                                                           | gRPC, PostgreSQL                                      |
| **`transfer`**     | Multi-step payment sagas, compensation logic, state machine, idempotency keys, and velocity/fraud checks.                                                                                             | gRPC/HTTP, PostgreSQL, Redis, NATS JetStream          |
| **`notification`** | Idempotent event consumer with PostgreSQL-backed dead-letter queue (DLQ) and replay support.                                                                                                          | NATS JetStream, PostgreSQL                            |
| **`webhook`**      | External event delivery (`:8085`) to merchant servers using the **Standard Webhooks** HMAC-SHA256 signing scheme and SSRF-safe DNS validation.                                                        | NATS JetStream, PostgreSQL, HTTP                      |

## Tech Stack

- **Language & Data Access:** Go (`1.26`), `pgx/v5`, `sqlc`, `buf` (Protobuf / gRPC), `golang-migrate`
- **Databases & Messaging:** PostgreSQL (database-per-service, advisory locks, `pg_stat_statements`), Redis, NATS JetStream (transactional outbox)
- **Security:** Mutual TLS (mTLS) via custom dev CA (`cmd/devca`) with SAN allow-lists, Ed25519 JWTs, `argon2id`, Standard Webhooks (`HMAC-SHA256`), least-privilege DB roles (`_app` vs `_owner`), `govulncheck`
- **Observability & Profiling:** OpenTelemetry, Jaeger, Prometheus, Grafana, `pprof` (internal mTLS port only)
- **Testing & Chaos:** Go `testing` (`-race`), Testcontainers, `k6` (via Docker), Toxiproxy (`cmd/chaos`)
- **Containers & Orchestration:** Multi-stage `distroless/static:nonroot` Docker images, GitHub Actions CI, Kubernetes (`kind`), Helm, HPA, StatefulSets

## Key Engineering Highlights

### 1. Financial Correctness & Concurrency

- **Double-Entry Ledger:** Every movement of money is recorded as balanced, append-only ledger entries enforced by database constraints and triggers.
- **Deadlock-Free Locking & Idempotency:** Row locks are acquired in a deterministic order; Redis-backed idempotency keys prevent duplicate charges on retries.
- **Sagas & Transactional Outbox:** Multi-service transfers are orchestrated via a state machine with compensating transactions, publishing events reliably through a transactional outbox into NATS JetStream.
- **Singleton Reconciliation:** Background reconciliation runs on exactly one replica using PostgreSQL session-bound advisory locks (`pg_advisory_lock`)—if the worker dies, the lock releases immediately.

### 2. Protocols & Deadline Propagation

- **REST at the Edge, gRPC Inside:** External clients speak JSON over HTTP/1.1; internal services use strongly typed Protobuf over multiplexed HTTP/2.
- **End-to-End Deadlines:** Request budgets propagate via `ctx` and `grpc-timeout` all the way down to `pgx` queries—canceling in-flight SQL queries immediately if a client disconnects.
- **gRPC Load Balancing in Kubernetes:** Uses Headless Services with client-side `round_robin` and max connection age so HTTP/2 traffic distributes evenly across pods.

### 3. Security Hardening (OWASP API Top 10)

- **Zero-Trust Internal Network:** Services authenticate each other via **mTLS** (`DNS:<service>` identity allow-lists) rather than trusting the internal network.
- **Least-Privilege Databases:** Separate DB owner role (`<service>_owner`) for migrations; runtime app roles (`<service>_app`) cannot rewrite historical ledger or audit records.
- **Signed Webhooks:** Deliveries sign `id.timestamp.body` with `HMAC-SHA256` to prevent forgery, replay attacks, and duplicate processing. Destination URLs are validated _after_ DNS resolution to block SSRF.
- **Distroless Runtime:** A single multi-stage Dockerfile builds all six services (`--build-arg SERVICE=<name>`) into stripped, static binaries running as `nonroot` with no shell or package manager.

### 4. Performance, Kubernetes & Zero-Downtime Ops

- **Connection Pool Budgeting:** Tuned `pgxpool` (`MaxConns: 10`, `MinConns: 2`, hourly jittered recycling) and HTTP idle connection pools (`100` per service in the gateway) to stay within Postgres `max_connections`.
- **Graceful Shutdown & Rolling Updates:** `maxSurge: 1`, `maxUnavailable: 0`, 5-second drain delay on `SIGTERM` before shutting down servers, and `expand-and-contract` DB migrations via `initContainers`.
- **Autoscaling:** Horizontal Pod Autoscaler (HPA) driven by `metrics-server` with a 5-minute scale-down stabilization window.

### 5. Testing Pyramid & Chaos Engineering

- **Fat Integration Layer:** Unit tests run in milliseconds without Docker; integration tests run with `-race` against throwaway Postgres, Redis, and NATS containers; `k6` validates latency and throughput end-to-end.
- **Game Day Verified:** Tested against mid-transfer `docker kill`, NATS outages, Postgres restarts, and Toxiproxy network latency/partitions—verifying that the ledger still balances to the cent.

## Getting Started

### Prerequisites

- **Go** `1.26+`
- **Docker** & **Docker Compose** (also used to run `k6`—no local `k6` install required)
- **OpenSSL** (for generating Ed25519 JWT keys)
- **`migrate`**, **`sqlc`**, and **`buf`** (optional, for migrations and code generation)
- **`kubectl`**, **`kind`**, and **`helm`** (for local Kubernetes deployment)

### 1. Generate Keys & mTLS Certificates

```bash
# Generate Ed25519 key pair in secrets/ (private key for auth, public key for other services)
make keys

# Generate 1-week development mTLS certificates in secrets/tls/
make certs
```

### 2. Run Locally (Infrastructure + Services)

Start the backing infrastructure (Postgres, Redis, NATS, observability stack), run migrations, and launch individual services with OTLP tracing enabled automatically:

```bash
# Start backing infrastructure
docker compose up -d

# Run database migrations (defaults to SERVICE=wallet)
make migrate-up
make migrate-up SERVICE=auth
make migrate-up SERVICE=transfer
make migrate-up SERVICE=notification
make migrate-up SERVICE=webhook

# Build & run services locally (pass extra flags via ARGS, e.g. ARGS=-migrate)
make run-auth
make run-wallet
make run-transfer
make run-notification
make run-webhook
make run-gateway   # Public API on http://localhost:8080
```

> **Code Generation:** After modifying SQL queries or `.proto` definitions, regenerate code and lint contracts with:
>
> ```bash
> make generate
> ```

## Testing, Load Testing & Chaos

### Unit, Integration & Coverage

```bash
# Fast unit tests (seconds, no Docker required)
make test

# Target a specific package or test
make test PKGS=./internal/wallet TESTFLAGS='-run Transfer'

# Integration tests against throwaway Postgres, NATS, and Redis containers
make test-integration

# Full test suite with Go's race detector (matches CI)
make test-race

# Generate test coverage report (inspect with: go tool cover -html=cover.out)
make cover
```

### Load Testing (`k6`)

```bash
# Boot the full containerized stack with relaxed rate/velocity limits for load testing
make loadtest-up

# Run k6 transfer load test via Docker against http://host.docker.internal:8080
make loadtest

# Inspect end-to-end saga durations from the last load test
make sagas
```

### Chaos Engineering (`Toxiproxy`)

```bash
# Start the full stack with Toxiproxy injected between gateway -> transfer and transfer -> wallet
make chaos-up

# Execute chaos experiments and verify ledger invariants
go run ./cmd/chaos
```

## Operations & Debugging

```bash
# Inspect un-replayed dead letters in the notification service
make dead-letters

# Replay dead letters after resolving the underlying issue
make replay-dead-letters

# Check discrepancies from the latest reconciliation job run
make reconciliation

# View the top 8 slowest SQL queries across all databases (pg_stat_statements)
make slow-queries
```

## Kubernetes Deployment (`kind` + Helm)

```bash
# 1. Create the local kind cluster
kind create cluster --name payments

# 2. Load secrets (DB roles, Ed25519 keys, mTLS certs) into the cluster—never committed to Git
make k8s-secrets

# 3. Build all 6 distroless images tagged with the current git commit and load into kind
make images

# 4. Install or upgrade the shared Helm chart
make deploy
```

## CI/CD Pipeline

Every pull request and push to `main` triggers `.github/workflows/ci.yml`:

1. **`lint`** — `go vet`, `staticcheck`, `buf lint`, and `buf breaking`
2. **`test`** — `make test` (fast Go unit tests)
3. **`integration`** — `make test-race` (race-enabled integration tests with Testcontainers)
4. **`images`** — Parallel multi-stage distroless builds (pushed to GHCR from `main` only)
5. **`loadtest`** — Full-stack `k6` load test against the built container images with threshold gates

## License

This project is licensed under the MIT License.
