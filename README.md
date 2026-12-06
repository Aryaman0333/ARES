# ARES — Automated Rollout Evaluation System

University of Arizona **CSc 372, Language Study Project — Part 3**. Authors:
**Aryaman Mehra and Mayur Valecha**. Instructor: L. McCann. TAs: Muhammad Bilal,
Hansen Pranata, Claire Srodawa. Due **December 7, 2026**.

ARES is planned as a local reverse proxy and canary rollout evaluator using real
HTTP outcomes. The authoritative specification is [requirements.md](requirements.md).
**Current status: Phase 0 shared foundation only; awaiting human contract review.**

Implemented: concurrent engine interface (no concrete implementation), immutable
snapshot/configuration types, constructors/getters, explicit snapshot JSON
marshaling, a typed invalid-transition error, and focused contract tests. The
future dashboard, demo and traffic directories are preserved with `.gitkeep`.
No external dependencies are used.

The proxy, rollout controller, metrics collection, dashboard, storefront, traffic
generator and root executable are **not implemented**. `go run .` and the demo
commands in the specification are future commands, not currently runnable features.

Ownership:

- Aryaman: engine, configuration validation, root wiring/lifecycle; coordinates integration tests.
- Mayur: dashboard/assets, demo storefront/server, traffic tool; coordinates README edits.
- Shared review: contract, module, requirements and integration boundaries.

The complete proposed constructor/accessor signatures, exact flags/defaults,
endpoint schemas and error classification are in **requirements.md section 15**.
Both authors must review that proposal before parallel implementation. Config's
constructor stores raw values; future `engine.New` must validate them before use.
No instructor exception for public mutable fields is assumed.

Verified December 6, 2026 with **Go 1.27.4 darwin/arm64**. `go.mod` declares Go
1.20; execution with a Go 1.20 toolchain has not been verified. From the root:

```sh
gofmt -w internal/engine/contract.go internal/engine/contract_test.go
go test ./...
go vet ./...
go build ./...
go test -race ./...
go test -cover ./...
```

Actual results: all five Go checks passed (exit 0); eight contract test functions;
**100.0% statement coverage for `ares/internal/engine` only**. Race testing passed
for this value-only foundation; it does not validate future engine concurrency.
Build checks the shared library only. Source was manually reviewed for section 10
comment coverage. No browser or rollout demonstration exists to verify yet.

The first test run passed using the default cache; subsequent initial vet/build/
race attempts were blocked by sandbox access to the default Go cache. All five
checks above were then successfully run with `GOCACHE=/private/tmp/ares-phase0-go-cache`
prefixed to each command. This is an environment workaround, not a project setting.

Recorded plan adjustments: private DTO APIs replace the unapproved exported-field
proposal; Config is defined in `contract.go`; a shared typed error, contract test
file and directory placeholders supplement the original file plan. No commits,
branches, pushes or remote changes were made. Full MVP acceptance, policy and
submission verification remain outstanding; Phase 0 stops for both authors' review.
