# EV_PNC_planner

Go corridor route & charging stop optimizer implementing the layered-DAG dynamic programme (`ADR-0012 rev 0.4`, `ADR-0015`) with brute-force oracle verification and `ev.trip.*` CloudEvents outbox.

## Verification
```bash
GOPROXY=off go vet ./... && GOPROXY=off go test -race -v ./...
```

Apache-2.0.
