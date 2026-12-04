# EV_PNC_planner

Go corridor route and charging-stop optimizer implementing the layered-DAG dynamic programme (`ADR-0012`, `ADR-0015`) and `ev.trip.*` transactional outbox for the Istanbul–Bodrum EV corridor pilot.

## 1. Point of View and value pitch

- **Point of view:** Built for EV corridor drivers, the `EV_PNC` navigation/mobile experience, and downstream pilot/loyalty consumers, taking the stance that minimum **total trip time** (`drive + charging + expected queue`, `CP-NAV-001`) with deterministic reserve-SoC safety beats naive "nearest charger" routing on congested or sparse corridors (`CP-NAV-004`).
- **Business value:** Cuts driver idle waiting at highway DC hubs (`KPI-1 <= 8 min` normal, `<= 15 min` peak), keeps planned-vs-actual trip duration accurate (`KPI-2 <= 12%`), shifts peak summer traffic onto viable alternative corridor families (`KPI-4 >= 20%`), and feeds verified trip completion facts (`ev.trip.*`) to `loyalty` and `pilot-analytics` without exposing personal data (`ADR-0013`).
- **Product value:** Any consuming gateway or planner client receives an auditable, oracle-verified multi-stop charging plan across corridor families (`M`, `A1`–`A4`) with per-stop arrival/departure SoC, predicted charge duration, queue wait, and idempotent Trip saga events (`ev.trip.trip-state-changed.v1`, `ev.trip.arrival-observed.v1`).

## 2. Exposed services and contracts

Until the `PLT-70`/`PLT-76` manifest generator pilot lands, this table reflects the actual contract surface on `main` (and explicitly flags planned endpoints that live in open feature PRs or pending cards).

| Service | Interface (REST / event / MCP) | Version | Exposure (public / partner / internal) | Spec (Swagger / OpenAPI / AsyncAPI / MCP) | ASP catalog |
|---|---|---|---|---|---|
| `ev.trip.trip-state-changed.v1` | Event (Kafka CloudEvents outbox, `internal/trip`) | `v1` | internal | [`topics.csv` (`EV_PNC_docs`)](https://github.com/COPUR/EV_PNC_docs/blob/main/docs/architecture/kafka-backend/tools/topics.csv) | Pending `PLT-76` / `COPUR/Api-Souq-Plus` |
| `ev.trip.arrival-observed.v1` | Event (Kafka CloudEvents outbox, `internal/trip`) | `v1` | internal | [`topics.csv` (`EV_PNC_docs`)](https://github.com/COPUR/EV_PNC_docs/blob/main/docs/architecture/kafka-backend/tools/topics.csv) | Pending `PLT-76` / `COPUR/Api-Souq-Plus` |
| `planner-api` (`POST /v1/plan`, `GET /healthz`, `GET /readyz`) | REST (`cmd/plannerd` — planned on `main`, open in `NAV-22` / PR #1) | `v1` | internal | Pending `NAV-22` + `PLT-76` OpenAPI 3.1 contract | Pending `PLT-76` / `COPUR/Api-Souq-Plus` |

## 3. ASP registration (Api-Souq-Plus)

- **Manifest:** Pending `PLT-70` / `PLT-76` two-repo pilot (`api-manifest.yaml` not yet present on `main`; no bulk automation pushed across repos).
- **Last registered:** Not yet registered in `COPUR/Api-Souq-Plus` (gated on `PLT-76` pilot completion, `PLT-80` branding sign-off, and `planner-api` OpenAPI 3.1 publication).
- **How it stays current:** Once `PLT-76` lands, every push to `main` and every release tag will trigger the scoped `COPUR/Api-Souq-Plus` GitHub App (no cross-repo write PATs) to idempotently import `planner-api` OpenAPI 3.1 and `ev.trip.*` event specs and update the badge/version/SHA in a registry or release PR.

## 4. Architecture Vision (BDAT)

- **Vision last reviewed:** `2026-12-04 Europe/Istanbul` — Business: *pending `business-architect` review (`NAV-25`)*; Data: *pending `data-architect` review (`NAV-25`)*; Application: *pending `application-architect` review (`NAV-25`)*; Technology: *pending `technology-architect` review (`NAV-25`)*; Pipeline: *pending `cicd-devsecops` review (`NAV-25`)*. Next review due: `2027-03-04` (90-day Target-5 core cadence).
- **ADRs and diagrams:** [`ADR-0010` (events)](https://github.com/COPUR/EV_PNC_docs/blob/main/docs/architecture/kafka-backend/adr/0010-event-contracts-and-topic-conventions.md), [`ADR-0011` (outbox/sagas)](https://github.com/COPUR/EV_PNC_docs/blob/main/docs/architecture/kafka-backend/adr/0011-delivery-guarantees-and-sagas.md), [`ADR-0012` (runtime)](https://github.com/COPUR/EV_PNC_docs/blob/main/docs/architecture/kafka-backend/adr/0012-runtime-and-frameworks.md), [`ADR-0013` (log PII)](https://github.com/COPUR/EV_PNC_docs/blob/main/docs/architecture/kafka-backend/adr/0013-personal-data-on-the-log.md), [`ADR-0015` (layered-DAG DP & spatial)](https://github.com/COPUR/EV_PNC_docs/blob/main/docs/architecture/kafka-backend/adr/0015-planner-algorithm-and-spatial-structures.md), [`ADR-0021` (Zero-Python)](https://github.com/COPUR/EV_PNC_docs/blob/main/docs/adr/0021-zero-python-enterprise-stack-guardrail.md).

```mermaid
flowchart LR
  GW["EV_PNC_api-gateway\n(edge-api)"] -->|"POST /v1/plan (planned, NAV-22)"| PLN["EV_PNC_planner\n(internal/dag + internal/trip)"]
  TEL["EV_PNC_telemetry\n(telemetry-api)"] -->|"ev.telemetry.evse-availability-changed.v1\n(PLN-02)"| PLN
  PRC["EV_PNC_pricing\n(pricing-api)"] -->|"ev.pricing.price-sheet-published.v1\n(PLN-02)"| PLN
  POL["policy-api\n(Driver policies)"] -.->|"allow/block, min kW, price cap"| PLN
  PLN -->|"ev.trip.trip-state-changed.v1\n(outbox)"| LOY["EV_PNC_loyalty"]
  PLN -->|"ev.trip.trip-state-changed.v1\nev.trip.arrival-observed.v1"| ANA["EV_PNC_pilot-analytics"]
  PLN -->|"ev.trip.arrival-observed.v1"| TEL
```

### 4.1 Business (owner: `business-architect`)

- **Current state:** Core domain (`Corridor planning`, target depth **5**) with `OptimizeCorridor` layered-DAG DP (`internal/dag`) and Trip saga CloudEvents outbox (`internal/trip`) covering `CP-NAV-001` (three-component total time) and `CP-NAV-004` (reserve SoC enforcement).
- **Target vision:** Full Istanbul–Bodrum corridor (`M`, `A1`–`A4` families, `CP-GEO-001`), active re-planning (`CP-NAV-003`), summer climate-load and power-sharing curve (`CP-NAV-002`), ferry/bridge crossing wait (`CP-NAV-005`), bounded Plug&Charge preference (`CP-PNC-003`), peak calendar routing (`CP-PEAK-002`), and Trip saga lifecycle aligned with the `business-architecture-mandate.md` depth-5 artifact pack.
- **Gaps:** Missing standalone domain brief, personas/journeys, RC rule catalog inside the repo, KPI dictionary links, and live `A1`–`A4` multi-family validation on `main` (open in `NAV-24` / PR #2 and `PLN-02`; target depth pass date `2026-12-18`).

### 4.2 Data (owner: `data-architect`)

- **Current state:** In-memory `dag.Site`, `dag.Vehicle`, `dag.PlanResult` structs (`internal/dag`) and thread-safe in-memory `trip.Outbox` (`internal/trip`) producing `OutboxEvent` records (`ev.trip.trip-state-changed.v1` keyed by `tripId`, class `A-critical`, 30d retention; `ev.trip.arrival-observed.v1` keyed by `evseUid`, class `C-volume`, 7d retention; `DataClass: "pseudonymous"`, zero PII per `ADR-0013` / `DP-5`).
- **Target vision:** PostgreSQL/PostGIS (`GiST` 2 km corridor tagging per `CP-GEO-002`) + persistent transactional outbox table, `H3` resolution 8 trace reduction after 90 days (`CP-KPI-004`), and live compacted state read models populated from `ev.telemetry.evse-availability-changed.v1` and `ev.pricing.price-sheet-published.v1` (`PLN-02`).
- **Gaps:** No PostgreSQL/PostGIS persistence or durable outbox backing store on `main` yet; inbound Kafka consumers (`PLN-02`) and H3 90-day retention job (`CP-KPI-004`) are not yet implemented (`BACKLOG.md` `PLN-02`, next pass `2026-12-18`).

### 4.3 Application (owner: `application-architect`)

- **Current state:** Pure Go domain/outbox packages (`internal/dag/optimizer.go` using 5% SoC buckets with brute-force oracle test in `optimizer_test.go`; `internal/trip/outbox.go`). `cmd/plannerd` HTTP server (`POST /v1/plan`, `GET /healthz`, `GET /readyz`) is referenced in `Dockerfile` and proposed in open PR #1 (`NAV-22`), not yet on `main`.
- **Target vision:** API-first `planner-api` OpenAPI 3.1 contract consumed by `api-gateway-server` and `pilot-analytics`, 2% SoC bucket refinement + 500 km `< 2 s` benchmark gate (`ADR-0015`), active re-plan trigger (`> 5 min` delta, `CP-NAV-003`), `>= 10` / `15` min queue detour offer (`CP-IDLE-002`), and `policy-api` / `telemetry-api` / `pricing-api` port abstractions (`SDP` / `ADP` clean per `components_v2_1.csv`).
- **Gaps:** `cmd/plannerd` walking skeleton (`NAV-22` / PR #1) and 5-family 500 km benchmark (`NAV-24` / PR #2) await merge; `2%` SoC discretization, ferry/bridge module (`T-CP-06`), and `PLN-02` Kafka consumers remain open.

### 4.4 Technology (owner: `technology-architect`; `cicd-devsecops` for the pipeline)

- **Current state:** Zero-dependency Go (`go.mod` `go 1.24`; `Dockerfile` multi-stage `golang:1.27.1-alpine` builder + `alpine:3.21` non-root `uid 10001`; `ADR-0021` Zero-Python compliant); CI runs `.github/workflows/go.yml` (`go-version: "1.24.x"`, `go vet ./...`, `go test -race -v ./...`), `.github/workflows/auditor.yml` (`gitleaks`, `repository audit`, `ci-approver`), and `.github/workflows/review.yml` (Gemini reviewer pinned to `36e19a311ccfc7b4b09befa247e1b9a1ea86e251`).
- **Target vision:** Standardize `go.mod` and `.github/workflows/go.yml` on pinned `go 1.27.x` matching `ADR-0021` and `Dockerfile`, pin base images by immutable SHA-256 digest (`cvedetector` policy), add `api-manifest.yaml` ASP CI sync post-`PLT-76`, and wire PostgreSQL/PostGIS + Kafka (`Strimzi KRaft`, `ADR-0023`) + W3C `traceparent` propagation.
- **Gaps:** `go.mod` (`1.24`) and `go.yml` (`1.24.x`) lag behind `Dockerfile` (`golang:1.27.1-alpine`); `Dockerfile` fails `docker build` on `main` until `cmd/plannerd` (`NAV-22` / PR #1) lands; `Dockerfile` base tags lack `@sha256:` digests; `auditor.yml` still pins `@f00e29f8` (`EV_PNC_infra-modules`).

## 5. Domain position, rules, KPIs and compliance

- **Domain position:** `Corridor planning` / `Corridor stop & energy optimization, queue prediction, Trip saga` (`EV_PNC_planner`, core domain, target depth **5**; `Policy engine` rules currently co-located across `planner` and `EV_PNC_docs` per `business-depth-map.md`).
  - **Neighbours:**
    - Upstream suppliers: `EV_PNC_telemetry` (`telemetry-api` via `ev.telemetry.evse-availability-changed.v1`, customer-supplier), `EV_PNC_pricing` (`pricing-api` via `ev.pricing.price-sheet-published.v1`, customer-supplier), `policy-api` (driver policies, customer-supplier), `EV_PNC_ocpi-model` (Published Language).
    - Downstream consumers: `EV_PNC_api-gateway` (`edge-api` consumes `planner-api`), `EV_PNC_loyalty` (consumes `ev.trip.trip-state-changed.v1`), `EV_PNC_pilot-analytics` (consumes `ev.trip.trip-state-changed.v1`, `ev.trip.arrival-observed.v1`), `EV_PNC_telemetry` (consumes `ev.trip.arrival-observed.v1`).
- **Key business rules:**
  - `CP-NAV-001` — Rank candidate plans by `total_time = drive + predicted_charge + predicted_queue`, exposing each component.
  - `CP-NAV-003` — Re-plan active trips when a better alternative beats the current plan by `> [5]` minutes or the next EVSE goes offline.
  - `CP-NAV-004` — Optimize total time rather than nearest charger; enforce `>= [15]%` reserve SoC on sparse segments (`A1`).
  - `CP-IDLE-001` / `CP-IDLE-002` — Label queue predictions (`live` vs `historical`) and offer an alternative stop when predicted queue `> [10]` min (`[15]` min peak).
  - `CP-PNC-003` — Prefer ISO 15118-2 Plug&Charge EVSEs only for drivers with an active contract certificate and bounded to `<= [3]` min total-time cost.
  - `CP-PEAK-002` — During active peak calendar (`CP-PEAK-001`), use peak occupancy profiles and offer at least one alternative-family plan for trips `> [200]` km.
  - Authoritative spec & Gherkin acceptance: [`docs/pilot/spec.md`](https://github.com/COPUR/EV_PNC_docs/blob/main/docs/pilot/spec.md) and [`corridor-planning.feature`](https://github.com/COPUR/EV_PNC_docs/blob/main/docs/pilot/acceptance/corridor-planning.feature).
- **KPIs:** Moves `KPI-1` (average waiting time `<= 8` min normal / `<= 15` min peak), `KPI-2` (total trip duration variance `|actual - planned| / planned <= 12%`), and `KPI-4` (peak alternative-detour adoption `>= 20%`); definitions in [`docs/pilot/kpis.md`](https://github.com/COPUR/EV_PNC_docs/blob/main/docs/pilot/kpis.md).
- **Regulatory notes:** No raw personal data (`driverId`, `VIN`, `plate`, `TCKN`, email, phone, raw GPS trace) on `ev.trip.*` topics (`ADR-0013` / `DP-5`; `tripId` and `evseUid` are pseudonymous); location traces reduce to `H3` resolution 8 cells after 90 days (`CP-KPI-004`, KVKK retention policy; legal sign-off tracked on `TR-05` / `SEC` rather than invented here).
- **Requirements:** [`BACKLOG.md`](BACKLOG.md) (`PLN-01`, `PLN-02`) and [`docs/pilot/traceability.csv`](https://github.com/COPUR/EV_PNC_docs/blob/main/docs/pilot/traceability.csv) (`CP-GEO-001..003`, `CP-NAV-001..005`, `CP-IDLE-001..002`, `CP-PEAK-002`, `CP-PNC-003`, `T-CP-01..09`).
- **Business-depth rating:** **`2 / 5`** (target **`5 / 5`** per `business-architecture-mandate.md` C.4) — last reviewed `2026-12-04 Europe/Istanbul` (baseline from `business-depth-map.md`; pending `business-architect` + BDAT layer-owner sign-off on `NAV-25`). Next pass due `2026-12-18` (with `NAV-22`/`NAV-24` merge and `PLN-02` + domain brief pack).

## Verification

```bash
GOPROXY=off go vet ./... && GOPROXY=off go test -race -v ./...
```

Apache-2.0.
