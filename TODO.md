# EV_PNC_planner — TODO

- [x] Verify `go vet`, `go test -race`, `check-no-build-artifacts.sh`, and `audit.py --strict-pinning true`.
- [x] Benchmark 5-family 500 km re-plan p95 <= 1 s (`X-10`) — verified in `internal/dag/replan_benchmark_test.go` and `docs/benchmarks/replan-500km-x10.md`.
