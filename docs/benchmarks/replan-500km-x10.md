# 5-Family 500 km Re-Plan Benchmark (`PLN-03` / `X-10`)

This benchmark verifies the layered-DAG dynamic programming optimizer (`internal/dag.OptimizeCorridor`, `ADR-0015`) against the `PLN-03` / `X-10` latency SLO: **5-family, 500 km corridor re-plan `p95 <= 1 s`**, following the `X-10` discipline (**from defaults, one lever per run, median of three, P99 reported**).

## Pipeline Flow

```mermaid
flowchart LR
    F["5 EV Vehicle Families"] --> B["Baseline 500 km Plan (40 DC fast-charge sites)"]
    B --> P1["Lever 1: Charger Outage (PowerKW=0)"]
    B --> P2["Lever 2: Queue Surge (+35 min)"]
    B --> P3["Lever 3: Headwind (+12% kWh/km)"]
    B --> P4["Lever 4: Low Initial SoC (-15% SoC)"]
    P1 --> O["OptimizeCorridor Layered-DAG DP (5% SoC step)"]
    P2 --> O
    P3 --> O
    P4 --> O
    O --> V["Full Invariants (Leg/Dest SoC, Time Sum, Offline Exclusion, Immutability)"]
    O --> M["Nearest-Rank Percentiles p50 / p95 / p99"]
    M --> G{"p95 <= 1 s SLO"}
```

## Fixture Parameters

- **Corridor**: 500.0 km, 40 fast-charging sites spaced every 12 km (`km 16` to `km 484`), DC power cycling `120–350 kW`, baseline expected queue `0–8 min`. Re-planning the full 500 km / 40-site corridor is the worst-case upper bound for mid-trip re-plans (which solve a smaller remaining corridor subgraph).
- **Single-lever re-plan perturbations per family** (each changes one lever from the family's baseline 500 km plan):
  1. `charger-outage`: all stops selected in the baseline plan go offline (`PowerKW = 0`).
  2. `queue-surge`: `+35 min` expected queue added to the baseline stops (verified against the `+35 min/stop` upper bound).
  3. `headwind-consumption`: `+12%` energy consumption only.
  4. `low-initial-soc`: `-15%` starting SoC only (`80%` -> `65%`).

| Vehicle Family | Battery (kWh) | Consumption (kWh/km) | Initial SoC (%) | Reserve SoC (%) | Max Charge SoC (%) | Cruise Speed (km/h) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| `compact-city` | 45 | 0.16 | 80 | 15 | 85 | 95 |
| `midsize-sedan` | 68 | 0.17 | 80 | 15 | 85 | 110 |
| `family-suv` | 82 | 0.21 | 80 | 15 | 85 | 110 |
| `long-range-touring` | 100 | 0.20 | 80 | 15 | 85 | 120 |
| `light-commercial-van` | 75 | 0.27 | 80 | 20 | 85 | 90 |

## Measured Baseline (Median of 3 Runs)

Measured with `go1.27.0` on `darwin/arm64` (`Apple M1 Max`), zero external dependencies (`GOPROXY=off`):

```bash
GOPROXY=off go test -run='^$' -bench=BenchmarkReplan500kmFiveFamilies -benchmem -count=3 ./internal/dag
```

| Sub-Benchmark | Median ns/op | Median `p50_ms` | Median `p95_ms` | Median `p99_ms` | B/op | Allocs/op | SLO (`p95 <= 1000 ms`) |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | --- |
| `compact-city` | 207,979 | 0.1913 | 0.2675 | 0.4964 | 39,805 | 90 | PASS |
| `midsize-sedan` | 209,729 | 0.1961 | 0.2552 | 0.3935 | 39,648 | 90 | PASS |
| `family-suv` | 194,735 | 0.1870 | 0.2333 | 0.3393 | 39,864 | 90 | PASS |
| `long-range-touring` | 202,987 | 0.1878 | 0.2345 | 0.3861 | 39,528 | 89 | PASS |
| `light-commercial-van` | 166,101 | 0.1595 | 0.1984 | 0.2879 | 39,984 | 91 | PASS |
| `all-5-families` | 197,524 | 0.1925 | 0.2321 | 0.3205 | 39,765 | 90 | PASS |

### CI Race-Detector & Coverage Verification

- `TestReplan500kmFiveFamiliesP95WithinSLA` executes **600 re-plans** (5 families x 4 single-lever perturbations x 30 iterations) under `-race`, verifying leg-by-leg SoC conservation, destination reserve SoC, total drive+charge+queue accounting, offline-site exclusion, and input slice immutability:
  - Aggregate (`600` samples under `-race`): `p50 = 1.124 ms`, `p95 = 1.373 ms`, `p99 = 1.996 ms`, `max = 2.306 ms` (`PASS`, `<= 1000 ms`).
- `TestReplan500kmFiveFamiliesConcurrentRaceSafe` verifies 80 concurrent goroutines across all 5 families and perturbations produce deterministic results with zero data races.
- `TestOptimizeCorridorBoundaryAndDefaultCases` and `TestPercentileDuration` verify optimizer validation errors, `MaxChargeSoC` fallback (`90%`), out-of-order/past-destination site filtering, and nearest-rank percentile edge cases.
- Statement coverage (`go test -race -cover -coverprofile=... ./...`): `internal/dag` = **99.2%**, module total = **85.4%**.

## Reproduction

```bash
GOPROXY=off go vet ./...
GOPROXY=off go test -race -count=1 -v ./...
GOPROXY=off go test -race -cover -coverprofile=/tmp/planner-cov.out ./... && go tool cover -func=/tmp/planner-cov.out
GOPROXY=off go test -run='^$' -bench=BenchmarkReplan500kmFiveFamilies -benchmem -count=3 ./internal/dag
```
