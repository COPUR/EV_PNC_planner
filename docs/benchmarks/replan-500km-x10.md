# 5-Family 500 km Re-Plan Benchmark (`PLN-03` / `X-10`)

This benchmark verifies the layered-DAG dynamic programming optimizer (`internal/dag.OptimizeCorridor`, `ADR-0015`) against the `PLN-03` / `X-10` latency SLO: **5-family, 500 km corridor re-plan `p95 <= 1 s`**.

## Pipeline Flow

```mermaid
flowchart LR
    F["5 EV Vehicle Families"] --> B["Baseline 500 km Plan (40 DC fast-charge sites)"]
    B --> P1["Perturbation 1: Charger Outage (PowerKW=0)"]
    B --> P2["Perturbation 2: Queue Surge (+35 min)"]
    B --> P3["Perturbation 3: Headwind (+12% kWh/km, -10% SoC)"]
    P1 --> O["OptimizeCorridor Layered-DAG DP (5% SoC step)"]
    P2 --> O
    P3 --> O
    O --> V["Invariant Checks (Reserve SoC, Offline Exclusion)"]
    O --> M["Percentiles p50 / p95 / p99"]
    M --> G{"p95 <= 1 s SLO"}
```

## Fixture Parameters

- **Corridor**: 500.0 km, 40 fast-charging sites spaced every 12 km (`km 16` to `km 484`), DC power cycling `120–350 kW`, baseline expected queue `0–8 min`.
- **Re-plan perturbations per family** (derived from each family's baseline 500 km plan):
  1. `charger-outage`: all stops selected in the baseline plan go offline (`PowerKW = 0`).
  2. `queue-surge`: `+35 min` expected queue added to the baseline stops.
  3. `headwind-consumption`: `+12%` energy consumption and `-10%` starting SoC.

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
| `compact-city` | 203,930 | 0.1893 | 0.2590 | 0.4243 | 39,760 | 90 | PASS |
| `midsize-sedan` | 197,789 | 0.1914 | 0.2366 | 0.3719 | 39,648 | 90 | PASS |
| `family-suv` | 197,251 | 0.1905 | 0.2438 | 0.3447 | 39,840 | 90 | PASS |
| `long-range-touring` | 198,949 | 0.1905 | 0.2348 | 0.3737 | 39,541 | 89 | PASS |
| `light-commercial-van` | 168,646 | 0.1647 | 0.2050 | 0.3299 | 39,984 | 91 | PASS |
| `all-5-families` | 237,035 | 0.1995 | 0.3619 | 0.8176 | 39,754 | 90 | PASS |

### CI Race-Detector Verification (`go test -race -count=1 -v ./...`)

`TestReplan500kmFiveFamiliesP95WithinSLA` executes 450 re-plans (5 families x 3 perturbations x 30 iterations) under `-race` on every CI run and fails if any family or aggregate `p95` exceeds `1 s`:

- Aggregate (`450` samples under `-race`): `p50 = 1.166 ms`, `p95 = 1.531 ms`, `p99 = 1.868 ms`, `max = 2.162 ms` (`PASS`).

## Reproduction

```bash
GOPROXY=off go vet ./...
GOPROXY=off go test -race -v ./...
GOPROXY=off go test -run='^$' -bench=BenchmarkReplan500kmFiveFamilies -benchmem -count=3 ./internal/dag
```
