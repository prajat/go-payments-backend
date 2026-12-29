# Go Production Payments Backend — Complete Revision Supernote

A consolidated architectural, operational, and security reference covering all 24 episodes and 33 concept slides of the Go production-grade payments backend.

---

## Table of Contents
1. [High-Level Architecture & System Map](#1-high-level-architecture--system-map)
2. [API Gateway Design & Boundaries](#2-api-gateway-design--boundaries)
3. [Protocols & Request Lifecycles](#3-protocols--request-lifecycles)
4. [Webhooks & Delivery Security](#4-webhooks--delivery-security)
5. [Singleton Workers & Leader Election](#5-singleton-workers--leader-election)
6. [Testing Pyramid for Payment Systems](#6-testing-pyramid-for-payment-systems)
7. [Containerization & CI/CD Pipeline](#7-containerization--cicd-pipeline)
8. [Security Hardening, mTLS & OWASP API Top 10](#8-security-hardening-mtls--owasp-api-top-10)
9. [Performance Profiling & Connection Pooling](#9-performance-profiling--connection-pooling)
10. [Kubernetes Architecture, Packaging & State](#10-kubernetes-architecture-packaging--state)
11. [Zero-Downtime Operations: Shutdowns, Rollouts & HPA](#11-zero-downtime-operations-shutdowns-rollouts--hpa)
12. [Production Readiness & Chaos Engineering](#12-production-readiness--chaos-engineering)
13. [Taking It to a Real Company](#13-taking-it-to-a-real-company)
14. [Complete 24-Episode Build Roadmap](#14-complete-24-episode-build-roadmap)

---

## 1. High-Level Architecture & System Map

**Five core services that move money and can explain themselves** (later expanded to six with the `webhook` service):

* **Clients:** Communicate via **REST + JSON** to a single entry point.
* **API Gateway:** Handles **JWT validation at the edge**, rate limits, and timeouts.
* **Core Services:**
  * **`auth`:** `argon2id` password hashing, signed tokens, and token rotation (backed by PostgreSQL).
  * **`wallet`:** Double-entry ledger, holds, and internal **gRPC** interface (backed by PostgreSQL).
  * **`transfer`:** Sagas, compensation logic, and state machine orchestration (connects to PostgreSQL, Redis, and NATS JetStream).
  * **`notification`:** Idempotent consumer with dead-letter handling (consumes asynchronously from NATS JetStream).
  * **`webhook`:** Delivers signed external events to merchant servers.
* **Infrastructure:**
  * **PostgreSQL:** One database per service for strict data isolation.
  * **Redis:** Rate limits and idempotency cache.
  * **NATS JetStream:** Event streaming fed via **transactional outboxes**.
* **Observability:**
  * OpenTelemetry traces $\rightarrow$ **Jaeger**
  * Prometheus metrics $\rightarrow$ **Grafana**
  * Structured logs correlated with **trace IDs**

---

## 2. API Gateway Design & Boundaries

### Why a Gateway?
*Clients shouldn't need a map of our services.*

* **Without a gateway (*Every service is the edge*):**
  * Web and mobile clients connect directly to `auth` (`:8082`, public), `wallet` (`:8081`, public), and `transfer` (`:8083`, public).
  * Every service duplicates CORS, rate limits, and token checks, and clients are coupled to the internal topology.
* **With a gateway (*One door, one set of rules*):**
  * Clients talk to a single address (`gateway :8080`), which routes internally to `auth` (HTTP `:8082`), `wallet` (gRPC `:9081`), and `transfer`.
  * Tokens, rate limits, CORS, timeouts, and request IDs live in one place.
  * **The map stays ours:** Services can split, move, or change protocols without any client noticing.

### What Belongs in a Gateway?
*Everything about the request, nothing about the money.*

| In the Gateway | Not in the Gateway |
| :--- | :--- |
| Routing (which path goes to which service) | Business rules (balances, limits, who owns a wallet) |
| Checking access tokens (authn) | Issuing tokens or checking passwords (`auth`'s job) |
| Rate limits, body limits, and timeouts | A database, of any kind |
| CORS, request IDs, and access logs | Multi-step workflows (`transfer` service's job) |
| Translating JSON to gRPC, and errors back | Special cases for one client or one partner |

> **Golden Rule:** *Thin and boring, on purpose.* If a change to the gateway needs a product decision, the change is in the wrong place.

---

## 3. Protocols & Request Lifecycles

### REST at the Edge, gRPC Inside
*Two jobs, two protocols.*

| Dimension | REST + JSON (Edge) | gRPC + Protobuf (Inside) |
| :--- | :--- | :--- |
| **Contract** | An OpenAPI file, if someone keeps it current | A `.proto` file; both sides' code is generated from it |
| **On the wire** | Text; every field name in every message | Compact binary; fields are numbers |
| **Transport** | HTTP/1.1; one request per connection at a time | HTTP/2; many calls at once on one connection |
| **Deadlines** | A timeout each side picks for itself | Sent with every call; the server knows when to give up |
| **Streaming** | Bolted on: SSE, WebSockets | Built in, in both directions |
| **Who can call it** | Anything: browsers, `curl`, partners | Generated clients, `grpcurl` (not a browser on its own) |

* **REST at the edge:** Apps and partners we don't control—everyone speaks JSON.
* **gRPC inside:** Our services, our contracts, one repo—speed and strong types.

### Deadlines Must Travel
*A budget for the whole request, not a timeout per hop.*

* **Request Flow:** Client gives up after `2s` $\rightarrow$ Gateway sets deadline `2s from now` $\rightarrow$ Wallet gets the `1.9s` that are left $\rightarrow$ Postgres runs a query waiting for a row lock under that same budget.
* **Without propagation:**
  * *Work for nobody:* The client is gone, but the wallet keeps waiting, holding a DB connection and row locks.
  * *Retries pile on top:* The client tries again—now 2 requests do the same work, then 4.
* **With propagation:**
  * `grpc-timeout` is sent on every call so the server's context ends when the caller's does.
  * *Everything stops together:* `pgx` cancels the Postgres query; nothing keeps working for a caller who left.
* **The Rule:** Pass `ctx` to everything. Never use `context.Background()` on a request's path, and ensure every outgoing call gets a deadline, even without one from above.

---

## 4. Webhooks & Delivery Security

### Why Webhooks?
*Telling our users' servers what happened, as it happens.*

* **Polling (Late, and mostly wasted):** A merchant's server repeatedly calls `GET /v1/transfers/{id}` against our API (`pending` $\rightarrow$ `pending` $\rightarrow$ `completed`).
* **Webhooks (We call them):** Our webhook service sends `POST /webhooks` (e.g., `transfer.completed.v1`) to the merchant's server once, when it happens.
* **Core Concept:** The same idea as internal events, across a company boundary—except now the consumer is someone else's server on the internet that we don't control.

### Signing a Delivery (Standard Webhooks Scheme)
A shared specification used across multiple webhook providers:

```http
POST /webhooks
Webhook-Id:        01a1d495-5c77-7ca4-aeea-622022d5ead5  # Event ID: identical on every retry
Webhook-Timestamp: 1794567820                            # When this attempt was sent
Webhook-Signature: v1,K5oZfzN95Z9UVu1EsfQmfVNQhnkZ2pj9o9NDN/H/pI4=
```

* **Algorithm:** `HMAC-SHA256`, keyed with the endpoint's secret, computed over `id.timestamp.body` and Base64-encoded.
* **Only us, and them:** A shared secret guarantees nobody else can forge a valid signature.
* **Why sign the ID and timestamp too?** A captured delivery replayed tomorrow is still validly signed. With the **timestamp** signed, the merchant rejects it as too old; with the **ID** signed, the merchant detects it as a duplicate.

---

## 5. Singleton Workers & Leader Election

*Who runs it? Exactly one replica, and another one the moment it dies.*

| Approach | How | The Catch |
| :--- | :--- | :--- |
| **Cron, on one box** | A `crontab` | The box dies, and nobody notices for a week |
| **A lease row** | `UPDATE ... SET leader = me, expires_at = now() + 30s` | Renewals, expiry, and clocks to get right |
| **Redis** | `SET NX` with a TTL | It's our cache: a failover can lose the lock, and two lead |
| **Kubernetes Lease** | `client-go`'s leader election | Only works in Kubernetes |
| **Postgres advisory lock** *(Chosen)* | `pg_advisory_lock`, held by a DB session | The session dies, the lock goes, at once |

> **Design Principle:** *The lock lives where the data lives.* No new dependency—and if Postgres is down, there's nothing to reconcile anyway.

---

## 6. Testing Pyramid for Payment Systems

*What each layer catches, and what it costs.*

| Layer | Scope & Tools | What It Catches | Cost |
| :--- | :--- | :--- | :--- |
| **Load & End-to-End** | `k6` through the gateway | Capacity, latency, the whole system | Minutes |
| **Integration** *(Fat Middle Layer)* | Our code on real Postgres, NATS, and Redis | SQL, constraints, locks, transactions, messages | Seconds |
| **Unit** | Plain Go, nothing else running | Validation, state machine, error mapping, parsing, encoding | Milliseconds |

> **Key Insight:** *A ledger lives in its database, so our middle layer is fat.* Locks, constraint triggers, and transactions are where the money is kept right.

---

## 7. Containerization & CI/CD Pipeline

### What's in an Image?
*Everything in it ships, and everything in it can be attacked.*

| Dimension | One Stage (`golang:1.26`) | Multi-Stage (`distroless`) |
| :--- | :--- | :--- |
| **Size** | Hundreds of megabytes | A few megabytes, plus our binary |
| **Inside** | Compiler, shell, package manager, source code, module cache | Our binary, CA certificates, time zones, a nonroot user |
| **An attacker gets** | A shell, `curl`, `root`, and every tool they'd want | Nothing to run but our own program |
| **Scanners report** | CVEs in packages we never use | Almost nothing (there's almost nothing there) |

> **Rule:** *Build with everything, ship with nothing.* The Go toolchain stays in the build stage.

### A Multi-Stage Build
*One Dockerfile, two images, one of them shipped.*

* **Stage 1 — Build (`golang:1.26.5-alpine`, pinned toolchain):**
  1. Copy `go.mod` and `go.sum` $\rightarrow$ `go mod download` (re-runs only when dependencies change).
  2. Build our code $\rightarrow$ `go build ./cmd/$SERVICE` (static, stripped, stamped with its version, using cache mounts).
* **Stage 2 — What Ships (`distroless/static:nonroot`):**
  1. Contains only CA certificates, time zones, and `/etc/passwd`.
  2. Copies `/service` from Stage 1 and runs as `nonroot`.
* **One Dockerfile for five services:** They share `go.mod`, platform packages, and build steps—only the `cmd` differs (`--build-arg SERVICE=wallet`).

### The CI Pipeline (`.github/workflows/ci.yml`)
Runs on every pull request and every push to `main`:

1. **Parallel Gates:**
   * **`lint`:** `go vet`, `staticcheck`, `buf lint`, and `buf breaking`.
   * **`test`:** `make test` (unit tests, completes in seconds).
   * **`integration`:** `make test-race` (Testcontainers + Go race detector).
2. **Downstream Jobs:**
   * **`images`:** Builds all five images in parallel, cached in GitHub, pushed to **GHCR** from `main` only.
   * **`loadtest`:** Runs the whole system from the built images using `k6` with pass/fail thresholds.

---

## 8. Security Hardening, mTLS & OWASP API Top 10

### Security Hardening Overview
* **Threat model:** Map who can reach what, and what one compromised container could do.
* **mTLS between services:** A development CA, a certificate per service, and allow-lists by name.
* **Least-privilege databases:** An owner role for migrations; an app role that cannot rewrite history.
* **Reviewers & an audit log:** A reviewer role in the token; an audit record no service can edit.
* **Secrets & OWASP:** Secrets as files (never images), key rotation, and checking the OWASP API Top 10.
* **Supply chain, then live:** `govulncheck` finds 21 vulnerabilities $\rightarrow$ fix them $\rightarrow$ attack our own system.

### Threat Model: Who Can Reach What Today
| Who | Can Reach | What Stops Them |
| :--- | :--- | :--- |
| **The internet** | The gateway, on port `8080`, and nothing else | Tokens, rate limits, body limits, timeouts |
| **Our network** | Every service, Postgres, Redis, NATS | Nothing: being inside is enough |
| **One compromised container** | Our network, its keys, its database password | Nothing, again |

> **Core Mindset:** *Assume one container falls* (a vulnerable library, a leaked key, a bad deploy). Least privilege decides how far the attacker gets from there.

### Mutual TLS (mTLS)
*Both ends prove who they are, with certificates from a CA they both trust.*

* **TLS, as usual:** The server shows a certificate; the client checks it against a CA it trusts.
* **Mutual:** The client shows one too; the server checks it against the same CA.
* **The name is the identity:** `DNS:transfer`, signed by our CA; an allow-list decides what that name may call.
* **Short lifetimes:** A week in dev, hours in production—a stolen key expires on its own.
* **Or a service mesh:** Istio and Linkerd do this for every hop in a sidecar and rotate certificates daily using SPIFFE IDs. Building it in Go makes it understood and portable anywhere.

### OWASP API Security Top 10
| # | Risk | Our Mitigation |
| :--- | :--- | :--- |
| **1** | **Object level authorization** | Someone else's wallet or transfer returns `404` |
| **2** | **Authentication** | `argon2id`, 15-minute access tokens, refresh rotation with reuse detection |
| **3** | **Property level authorization** | Strict JSON (an unknown field is a `400`); responses from explicit types |
| **4** | **Resource consumption** | Body limits, rate limits, timeouts, max 1 year per statement |
| **5** | **Function level authorization** | Allow-lists by certificate; a dedicated reviewer role |
| **6** | **Sensitive business flows** | Velocity limits and manual reviews |
| **7** | **Server-side request forgery (SSRF)** | Webhook addresses checked *after* DNS resolution |
| **8** | **Security misconfiguration** | Security headers; FX development rates refused in production |
| **9** | **Inventory** | One front door; `/internal/` is never routed |
| **10** | **Unsafe consumption of APIs** | An upstream's error details stay in our logs |

---

## 9. Performance Profiling & Connection Pooling

### Go Profiling (`pprof`)
*What a running Go program is doing, sampled.*

| Profile | Answers | How |
| :--- | :--- | :--- |
| `profile` | Where the CPU time goes | 100 samples/second for `?seconds=` |
| `allocs` | Who allocates, and how much | Every allocation since the start, sampled |
| `heap` | What's in memory right now | Live objects, for hunting leaks |
| `goroutine` | What every goroutine is waiting on | A stack trace for each one |

> **Security Rule:** *Never on the public port.* A profile shows how our code works, a goroutine dump shows what it's doing, and a 30-second CPU profile is work anyone could force us to do. Keep it on an internal port, behind mTLS, for ops only.

### Sizing a Connection Pool
*Connections are a budget, not a speed dial.*

| Setting | Ours, and Why |
| :--- | :--- |
| **`MaxConns`** | `10` per service. Busy connections = queries/sec $\times$ time/query: $80 \times 5\text{ ms} = 0.4$ |
| **The budget** | $5\text{ services} \times 10\text{ conns} \times 2\text{ replicas} = 100 = \text{Postgres } \texttt{max\_connections}$. Past that, add a pooler like **PgBouncer** |
| **`MinConns` & lifetimes** | `2` warm; recycled hourly with jitter; idle connections closed after `15` minutes |
| **HTTP between services** | Gateway keeps `100` idle connections per service (Go's default is `2`, after which it does a new handshake) |
| **gRPC** | One connection per process, many calls multiplexed on it—nothing to pool |

> **Why more connections aren't faster:** Postgres runs one process per connection on the same CPU cores. Past a few per core, they queue inside Postgres instead of in our pool, where we can't see them.

---

## 10. Kubernetes Architecture, Packaging & State

*A `kind` cluster, one Helm chart for six services, probes, config and secrets, rolling deploys with no failed requests, and autoscaling with the HPA.*

### Why Kubernetes?
*Compose runs containers on one machine. Kubernetes keeps a fleet in the state you declared.*

* **Scheduling:** Pods go wherever there's room across many machines; replicas spread out.
* **Self-healing:** A crashed container restarts; a dead machine's pods start somewhere else.
* **Rolling updates:** One pod at a time, gated by readiness, and one command back to roll back.
* **Autoscaling & declarative config:** Replicas follow the load; everything is YAML in Git, applied the same way every time.
* **The price:** Dozens of new concepts and a control plane to run or pay for. A small team with one service on one machine doesn't need it—and managed Kubernetes removes the control plane, not the concepts.

### Core Kubernetes Objects
*Each one is a record of what we want. Controllers make it so, and keep it so.*

| Object | What It Is |
| :--- | :--- |
| **Pod** | One or more containers that run together with one IP address; replaceable, never repaired |
| **Deployment** | "Keep $N$ pods of this template running" and how to roll out a new template |
| **Service** | A stable name and address in front of a changing set of pods, found by their labels |
| **ConfigMap & Secret** | Settings and credentials, mounted as environment variables or files |
| **StatefulSet & PVC** | Pods with a stable name and a disk of their own (databases) |
| **HPA, PDB & NetworkPolicy** | How many replicas, how many may be down at once, and who may talk to whom |

### ConfigMaps & Secrets
*Same mechanism, different care.*

* **ConfigMap:** Addresses, limits, log formats—fine to read, fine in the chart.
* **Secret:** Keys, certificates, passwords—**base64 is encoding, not encryption**.
* **What protects a Secret:** RBAC on who may read it, encryption at rest in `etcd`, and mounting it only where needed.
* **Never in Git:** Not in the chart, not in values files—base64 in a repository is a leak.
* **In production:** **External Secrets** syncs from Vault or a cloud secret manager; **Sealed Secrets** encrypts them so Git can hold them; **`cert-manager`** issues and renews certificates.

### State in a Cluster
*Pods are cattle. Databases aren't.*

* **StatefulSet:** `postgres-0` always; started and stopped in order; attached to the same disk every time.
* **PersistentVolumeClaim (PVC):** *"Two gigabytes, please"*—`kind`'s provisioner answers with a folder on its node.
* **What our local file doesn't do:** Replicas, failover, backups, upgrades—just one of each for a laptop.
* **Production:** A managed database, or an operator like **CloudNativePG** and NATS's own chart with three servers.

### Helm vs. Kustomize
*Six services, one shape.*

* **Kustomize:** Plain YAML and patches per environment, built into `kubectl`—but requires six near-identical Deployments.
* **Helm:** Go templates and values—one template, a loop over our services.
* **Releases:** `helm install`, `upgrade`, `history`, `rollback` track what's deployed and what came before.
* **A values file per environment:** `values.yaml` holds what's always true; `values-kind.yaml` holds only what differs locally.
* **Templates are code:** Keep them boring; use `helm lint` and `helm template` to read what they produce; when in doubt, write it out.

### gRPC Behind a Kubernetes Service
*Kubernetes balances connections. gRPC keeps one.*

* **A normal Service:** One virtual IP; each connection goes to one pod, so one HTTP/2 connection carries every call to that single pod.
* **A headless Service:** No virtual IP; DNS answers with every ready pod's IP address.
* **Client-side `round_robin`:** The client opens a connection to every address and calls take turns.
* **New pods?** The client looks up DNS only now and then—configuring a **maximum connection age** makes re-resolution regular.
* **Or a service mesh:** Linkerd or Istio balance every request at Layer 7 in a sidecar—same result, more moving parts.

---

## 11. Zero-Downtime Operations: Shutdowns, Rollouts & HPA

### How a Pod Stops
*A rolling update stops pods all day long.*

| When | What Happens |
| :--- | :--- |
| **`0 s`** | Pod is marked `Terminating` and taken out of its Services (every node hears about it a moment later) |
| **`0 s`** | `SIGTERM` arrives; readiness fails, and we keep serving during a **5-second drain delay** |
| **`5 s`** | The servers shut down; requests in flight finish within **10 seconds** |
| **`30 s`** | `terminationGracePeriodSeconds`: anything still running gets `SIGKILL` |

* **`preStop: sleep`:** For programs that stop the moment they receive `SIGTERM`, a `preStop` hook waits first; our Go services drain by themselves.

### A Rolling Update (`maxSurge: 1`, `maxUnavailable: 0`)
* **One new pod:** Its `initContainer` migrates the DB, the app starts, and its readiness probe passes.
* **Then one old pod goes:** Taken out of the Service, drained, and stopped—repeat until all pods are new.
* **Old and new, side by side:** Both versions serve simultaneously, so every change must work with both (**expand, then contract**).
* **A new pod that never gets ready:** The rollout stops there, old pods keep serving, and nothing is lost but time.

### The Horizontal Pod Autoscaler (HPA)
*Replicas follow the load.*

* **`metrics-server`:** Asks every kubelet for its pods' CPU and memory; `kubectl top` and the HPA read it.
* **The rule:** $\left\lceil \text{replicas} \times \frac{\text{usage}}{\text{target}} \right\rceil$, evaluated every **15 seconds**.
* **Usage is a share of the request:** $70\%$ of $50\text{ millicores} = 35\text{m}$—requests must be measured, not guessed.
* **Up fast, down slowly:** Scales down only after **5 minutes** of lower load to prevent flapping.
* **The Deployment gives up its replicas:** With an HPA, the Helm chart must not set `replicas`—otherwise every upgrade resets the replica count.

---

## 12. Production Readiness & Chaos Engineering

### What Production Adds (Around the Chart, Not Inside Services)
* **A real way in:** An Ingress or the Gateway API, with TLS certificates from `cert-manager`.
* **A registry:** Images tagged with their commit, signed, and scanned for vulnerabilities.
* **GitOps:** Argo CD or Flux applies the chart from Git—every change reviewed, every state a commit.
* **Observability:** Prometheus Operator discovers every replica; logs and traces leave the node.
* **Capacity & state:** Nodes in three zones, a cluster autoscaler for machines, and managed Postgres & NATS (or operators).

### Chaos Engineering & Game Day
*Experiments that show a system survives what production will do to it.*

* **A steady state:** What normal looks like in numbers—for us, transfers complete and the books balance.
* **A hypothesis:** Written down first (e.g., *"when the wallet dies, transfers wait, then complete"*).
* **Real faults:** A crash (`docker kill`), a dependency down (NATS down), a slow or cut network (**Toxiproxy**), and a database restart (Postgres restarted).
* **A small blast radius:** Start on a laptop, then staging, then a slice of production—with a way to stop at once.
* **Find out on our schedule:** Everything here will happen in production anyway at 3:00 AM. Netflix's Chaos Monkey kills servers during working hours so people are there to see what breaks.
* **Final verification:** Proving **invariants** and **reconciliation** so the ledger still balances to the cent.

---

## 13. Taking It to a Real Company

*What we'd do next, with real money and real customers.*

* **Managed data:** Postgres with failover, backups, and point-in-time recovery (PITR); NATS clustered across three zones.
* **A real payment provider (PSP):** Cards and bank transfers through a PSP; their webhooks reconciled against our ledger every day.
* **PCI DSS, and staying out of it:** Card numbers never touch our servers—use tokens from the provider to maintain a small, audited scope.
* **Compliance:** KYC and AML checks, data residency, and audits that read our immutable audit log.
* **More than one region:** Survive the outage of a whole data center—and confront the hardest question: *where does the ledger live?*
* **Event sourcing?** Our ledger is already append-only; going all the way buys full history and replays, at the cost of harder schema changes and simple queries.
* **And people:** SLOs that define what "good enough" is, alerts that wake someone only when it matters, runbooks, on-call rotations, and blameless postmortems.

---

## 14. Complete 24-Episode Build Roadmap

*Six services (`gateway`, `auth`, `wallet`, `transfer`, `notification`, `webhook`), one ledger, and a branch for every episode.*

### Part 1 — Episodes 1–14
| Episodes | Milestone | Core Topics |
| :--- | :--- | :--- |
| **01–05** | **Foundations** | Double-entry ledger, `sqlc` and `pgx`, config, logs, errors, the Wallet API |
| **06–07** | **Moving money safely** | Row locks in a fixed order, idempotency keys |
| **08–10** | **Services** | Auth with JWTs, gRPC with deadlines, an API gateway |
| **11–13** | **Events** | NATS JetStream and the transactional outbox, transfers as sagas, notifications |
| **14** | **Observability** | A trace across every hop, metrics, dashboards |

### Part 2 — Episodes 15–24
| Episodes | Milestone | Core Topics |
| :--- | :--- | :--- |
| **15–16** | **Production-ready** | Tests on real databases, `k6` load testing, distroless images, CI |
| **17–20** | **Payment features** | Signed webhooks, currencies, fraud checks, reconciliation |
| **21–23** | **Hardening and scale** | mTLS and least privilege, measured performance (`pprof`/pooling), Kubernetes |
| **24** | **Chaos** | Broken on purpose—and the books still balance |