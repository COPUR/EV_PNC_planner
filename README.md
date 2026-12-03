# EV_PNC_planner

Go corridor route & charging stop optimizer implementing the layered-DAG dynamic programme (`ADR-0012 rev 0.4`, `ADR-0015`) with brute-force oracle verification and `ev.trip.*` CloudEvents outbox. Provisioned as a Wave 2 commercial service (`X-12`, zero Kotlin).

## Capabilities & Endpoints

- **Layered-DAG Optimizer (`internal/dag`)**: Corridor stop & leave-SoC optimization (`ADR-0015`), verified against a brute-force oracle test (`optimizer_test.go`).
- **HTTP Service (`cmd/plannerd`)**: `POST /v1/plan`, `GET /healthz`, `GET /readyz`.
- **Transactional Outbox (`internal/trip`)**: Emits `ev.trip.trip-state-changed.v1` (`ADR-0010`, `ADR-0011`).
- **Runtime**: Go (`go.mod` `1.24` / zero external module dependencies, `GOPROXY=off`, non-root `Dockerfile` `uid 10001`).

## Verification
```bash
GOPROXY=off go vet ./... && GOPROXY=off go test -race -v ./...
GOPROXY=off go test -run='^$' -bench=BenchmarkReplan500kmFiveFamilies -benchmem -count=3 ./internal/dag
```

See [docs/benchmarks/replan-500km-x10.md](docs/benchmarks/replan-500km-x10.md) for the 5-family 500 km re-plan benchmark methodology and measured `p50`/`p95`/`p99` baseline (`PLN-03` / `X-10`).

Apache-2.0.
