# EV_PNC_planner

Go corridor route & charging stop optimizer implementing the layered-DAG dynamic programme (`ADR-0012 rev 0.4`, `ADR-0015`) with brute-force oracle verification and `ev.trip.*` CloudEvents outbox. Provisioned as a Wave 2 commercial service (`X-12`, zero Kotlin).

## Owning Squad

- **Squad:** Navigation squad (`navigation-agent`, Kaneo project `NAV`)
- **Repository:** `COPUR/EV_PNC_planner`

## Architecture

```mermaid
flowchart LR
    Client["Client / Caller"] -->|"GET /healthz, GET /readyz, POST /v1/plan"| HTTP["cmd/plannerd (HTTP API)"]
    HTTP -->|"OptimizeCorridor"| DAG["internal/dag (Layered-DAG DP Optimizer)"]
    HTTP -->|"EmitTripStateChanged"| Outbox["internal/trip (CloudEvents Outbox)"]
    Outbox -->|"ev.trip.trip-state-changed.v1"| Events["ev.trip.* Stream"]
```

## Capabilities & Endpoints

- **Layered-DAG Optimizer (`internal/dag`)**: Corridor stop & leave-SoC optimization (`ADR-0015`), verified against a brute-force oracle test (`optimizer_test.go`) with strict numeric/SoC bounds validation.
- **HTTP Service (`cmd/plannerd`)**: `POST /v1/plan` (1 MiB body limit, max 256 sorted candidate sites), `GET /healthz`, `GET /readyz`.
- **In-Memory CloudEvents Outbox (`internal/trip`)**: Bounded, thread-safe walking-skeleton outbox emitting `ev.trip.trip-state-changed.v1` and `ev.trip.arrival-observed.v1` (`ADR-0010`, `ADR-0011`; persistent Kafka/DB integration tracked in `BACKLOG.md`).
- **Runtime**: Go (`go.mod` `1.24` / zero external module dependencies, `GOPROXY=off`, non-root `Dockerfile` `uid 10001`).

## How to Run

### Local (Go)

```bash
PORT=8080 GOPROXY=off go run ./cmd/plannerd
```

Verify the running service:

```bash
curl -s http://localhost:8080/healthz
curl -s http://localhost:8080/readyz
curl -s -X POST http://localhost:8080/v1/plan \
  -H 'Content-Type: application/json' \
  -d '{
    "trip_id": "trip-demo-1",
    "total_km": 450,
    "sites": [
      {"id": "BOLU-1", "km": 150, "power_kw": 120, "expected_queue_min": 10},
      {"id": "DUZCE-2", "km": 220, "power_kw": 240, "expected_queue_min": 2},
      {"id": "GEREDE-3", "km": 310, "power_kw": 180, "expected_queue_min": 5}
    ],
    "vehicle": {
      "battery_kwh": 80,
      "consumption_kwh_per_km": 0.20,
      "initial_soc_pct": 80,
      "reserve_soc_pct": 15,
      "max_charge_soc_pct": 85,
      "cruise_speed_kmh": 100
    }
  }'
```

### Container (Docker)

```bash
docker build -t ev-pnc-planner:local .
docker run --rm -p 8080:8080 ev-pnc-planner:local
```

## How to Test

Run static analysis (`go vet`) and the full test suite with the race detector (including the end-to-end HTTP smoke test, matching `.github/workflows/go.yml`):

```bash
GOPROXY=off go vet ./... && GOPROXY=off go test -race -v ./...
```

Run only the end-to-end walking-skeleton smoke tests:

```bash
GOPROXY=off go test -race -v ./cmd/plannerd -run TestSmoke
```

On every pull request, CI runs `go vet ./...`, `go test -race -v ./...` (including `TestSmokeEndToEndPlanLifecycle`), and the shared DevSecOps auditor / gitleaks secrets scan.

Apache-2.0.
