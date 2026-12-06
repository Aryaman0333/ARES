# ARES — Automated Rollout Evaluation System
## Master requirements and implementation contract

**Assignment:** Language Study Project — Part 3  
**Authors:** Aryaman Mehra & Mayur Valecha  
**Course:** CSc 372  
**Instructor:** L. McCann  
**TAs:** Muhammad Bilal, Hansen Pranata, Claire Srodawa  
**Due:** December 7, 2026  
**Status:** Phase 0 shared foundation implemented; section 15 is the proposed frozen contract awaiting both authors' review.

## 1. Purpose and scope
ARES is a reusable local HTTP reverse proxy and autonomous canary rollout controller. It gradually shifts incoming requests from a stable backend to a candidate backend, measures actual HTTP outcomes, and promotes or rolls back the candidate according to deterministic health rules. It is not an AI agent or a production deployment platform. It demonstrates Go networking, concurrency, synchronization, interfaces, modularity and testing. The storefront is a demonstration fixture, not the product.

The MVP must support arbitrary compatible stateless HTTP backends, configurable traffic weights, per-backend request/error/latency metrics, automatic staged promotion and rollback, manual rollback, event history, a live dashboard, a functional storefront, concurrent synthetic clients, and reproducible healthy/faulty demonstrations. All traffic and measured outcomes must be real; synthetic customers and deliberately injected failures must be disclosed.

Out of scope: Kubernetes, Docker, cloud, databases, payments, authentication, session affinity, data migration, TLS termination, persistent metrics, multiple simultaneous deployments, automatic provisioning, and production security. Rollback redirects future requests; it cannot undo completed operations or guarantee zero failures. Use localhost only. No third-party packages or frontend dependencies.

## 2. Environment and architecture
Use Go 1.27.4 (the Part 2 environment; verify locally with `go version`), standard library, HTML/CSS/vanilla JS, Git and a browser. Set go.mod to Go 1.20 if all code is compatible; verify rather than claim compatibility without testing. Use net/http, net/http/httputil, sync, context, time, encoding/json, flag, embed, math/rand and net/http/httptest as appropriate. No npm or external services. Bind listeners to 127.0.0.1. Proxy :8080; admin :9090; stable :8081; candidate :8082. Dashboard traffic never passes through the customer proxy. Embed web assets in their owning packages. All state is in memory.

Customer browser / synthetic clients -> ARES proxy -> stable or candidate HTTP server. Proxy reports outcomes to engine; controller reads stage metrics and updates routing; admin handlers call engine methods. Dashboard polls admin API. One storefront shared by both demo instances; backend version is visible in checkout response. Use one demo executable launched twice with distinct flags.

## 3. Repository and ownership
```text
ares/
  main.go                         # Aryaman: wiring, lifecycle
  internal/
    engine/
      contract.go                 # Shared: frozen types and interface
      config.go                   # Aryaman: defaults and validation
      proxy.go                    # Aryaman: routing and forwarding
      metrics.go                  # Aryaman: synchronized metrics
      rollout.go                  # Aryaman: controller and event history
      proxy_test.go               # Aryaman
      metrics_test.go             # Aryaman
      rollout_test.go             # Aryaman
    dashboard/
      dashboard.go                # Mayur: HTTP handlers and assets
      dashboard_test.go           # Mayur: mock engine tests
      web/index.html              # Mayur
      web/style.css               # Mayur
      web/app.js                  # Mayur
  demo/
    main.go                       # Mayur: demo HTTP server
    main_test.go                  # Mayur: demo tests
    web/index.html                # Mayur
    web/style.css                 # Mayur
    web/app.js                    # Mayur
  cmd/traffic/
    main.go                       # Mayur: concurrent HTTP clients
    main_test.go                  # Mayur: traffic tests
  integration_test.go             # Shared; Aryaman coordinates edits
  go.mod                          # Shared
  README.md                       # Shared; Mayur coordinates edits
  requirements.md                 # Shared
  .gitignore                      # Shared
```
26 planned files (8 Aryaman, 12 Mayur, 6 shared). Additional files only when justified and agreed. Use module `ares` and imports `ares/internal/engine`, `ares/internal/dashboard`. Engine must never import dashboard. Main wires both. Dashboard depends on the engine interface, not concrete engine internals. No shared mutable package globals. Both authors review contract changes before either agent implements them.

## 4. Shared contract (freeze first)
The interface and DTO wire format below define the baseline. Phase 0 implements private DTO fields, constructors, accessors and explicit JSON marshaling; see section 15 for the exact proposed Go API resolving the section 10 caveat. Go field names in the table describe logical values, not exported struct fields. Use exact JSON names below. All engine methods are safe for concurrent calls. Return copied slices and snapshots, never internal mutable references.

```go
type DeploymentEngine interface {
    Status() DeploymentStatus
    Metrics() MetricsSnapshot
    Events() []DeploymentEvent
    StartRollout() error
    Rollback() error
    Reset() error
}
```

Define the following in contract.go with full required comments when implementing:

| Type | Fields (Go name: type / JSON name) |
|---|---|
| DeploymentStatus | State: string / state; StableWeight: int / stable_weight; CanaryWeight: int / canary_weight; Stage: int / stage; Generation: uint64 / generation; Reason: string / reason |
| BackendMetrics | Requests: uint64 / requests; Errors: uint64 / errors; ErrorRate: float64 / error_rate; AvgLatencyMS: float64 / avg_latency_ms |
| MetricsSnapshot | Stable: BackendMetrics / stable; Canary: BackendMetrics / canary; StageCanary: BackendMetrics / stage_canary; RequestsPerSecond: float64 / requests_per_second |
| DeploymentEvent | Timestamp: time.Time / timestamp; State: string / state; Message: string / message |

ErrorRate is percentage 0–100, not fraction. Zero samples produce zero numeric rates but are not evidence of health. Timestamps serialize as RFC3339. Stage is 0 when idle/rolled back, 1–4 during rollout or promoted. Generation identifies each rollout/reset epoch. State values: idle, rolling_out, promoted, rolled_back. Stable/canary labels identify the original configured backends even after promotion. Weight means intended percentage, not exact observed proportion. Metrics counts are completed requests since reset; StageCanary is only the current stage. RequestsPerSecond is completed requests in the preceding one-second interval (or documented equivalent). Events oldest first, bounded to latest 200.

Engine constructor `New(config Config) (*Engine, error)`; `(*Engine).ServeHTTP(http.ResponseWriter, *http.Request)` handles proxy traffic; `(*Engine).Run(context.Context)` runs periodic evaluation until canceled. Dashboard constructor `New(engine.DeploymentEngine) http.Handler`. Main owns listeners, cancellation and shutdown. Use explicit constructor parameters rather than globals. Config fields and flags: stable URL, canary URL, proxy address, admin address, stage interval, minimum samples, error threshold, backend timeout, stage timeout. Agree exact Config representation during scaffold; prefer private fields with constructor/accessors. Exported DTO exception does not extend to mutable Config or Engine fields.

## 5. Proxy requirements (Aryaman)
- Validate absolute HTTP backend URLs; reject missing hosts, unsupported schemes, identical endpoints and self-routing. Bind local listeners only; backend URLs are trusted operator configuration. Reject invalid thresholds, durations, sample counts and ports before starting.
- Use httputil.ReverseProxy, preserve HTTP method/path/query/body and upstream status. Define backend URLs as origin URLs (no path prefix/query/fragment) to avoid ambiguous rewriting. Use reusable transports and enforce a 3-second default request deadline through context. No retries or replay of POST requests.
- Select backend once per request using a concurrency-safe random draw against the current canary weight. At 0% and 100% routing must be exact. Capture backend identity, generation and stage at selection time under synchronization; never hold state lock during network I/O.
- Record one outcome per completed request, including proxy errors and timeouts (502/504). HTTP 5xx and transport failures count as deployment errors; ordinary 4xx do not. Measure elapsed time from selection to completed proxy handling. Streaming/upgrades are outside MVP; document limitations. Avoid double counting when error handler and response recorder both run. Preserve real response codes; do not fake successful responses.
- In-flight requests may finish after a stage change; attribute them to the original generation/stage, never the new stage. Ignore old-generation completions after reset for new counters. Do not let stale outcomes trigger new decisions.

## 6. Metrics and rollout (Aryaman)
Use a mutex-protected coherent state or equivalently justified synchronization. Favor clarity over clever atomics. Store counts and total duration; calculate averages and rates from snapshots. Bound event history and recent-rate storage. Avoid holding locks while performing I/O or serializing HTTP responses. Controller runs in a cancellable goroutine using a ticker; use a deterministic evaluation helper for tests.

Defaults: stages 10%, 25%, 50%, 100%; evaluation interval 10s; minimum 50 completed candidate requests per stage; maximum error rate 5%; backend timeout 3s; maximum stage duration 60s. Fixed stage sequence for MVP; thresholds and durations configurable. Latency is measured/displayed, not a promotion gate in MVP.

State machine:
1. Start idle at 0% candidate. StartRollout is valid only in idle or rolled_back; increment generation, clear stage counters, enter rolling_out at 10%, record event. Retain cumulative counters until Reset.
2. Evaluate current-stage candidate metrics only after at least one interval since stage entry. If enough samples and error rate > threshold, roll back to 0% and log reason. If enough samples and rate <= threshold, advance one stage and clear stage counters. If insufficient samples, wait; at stage timeout roll back with reason insufficient evidence (not a measured failure).
3. At 100%, remain rolling_out for one final evaluation interval and minimum sample count. Only then mark promoted. Automatic health monitoring stops after promotion in this MVP; manual rollback remains available. Never claim continuous post-promotion protection.
4. Manual rollback valid during rolling_out or promoted. Set weight 0, state rolled_back, log event. No new candidate requests after the state transition except already selected/in-flight requests.
5. Reset valid outside rolling_out; restore idle, 0% candidate, increment generation, clear counters/events and record reset event. Invalid transitions return errors without state mutation. A single controller owns automatic decisions; serialize commands and evaluations to avoid races.
6. Keep stable server running throughout. Stable health is visible but not used as an automatic gate; rollback assumes stable is healthy. Document this limitation.

## 7. Admin dashboard (Mayur)
Serve embedded HTML/CSS/JS from admin listener. Poll every second; render real data, show stale/disconnected state on fetch failure. Show state, stage, intended traffic split, actual request counts, errors, error rates, average latency, requests/sec, current-stage samples, event log, and controls. Clearly distinguish intended weights from observed counts. Disable invalid controls based on state; server must also validate. No fake metrics in final UI; mock data only in development/tests. Use DOM textContent for untrusted strings. No external CDN. Charts optional; readable metric cards and bars mandatory.

| Method | Path | Response |
|---|---|---|
| GET | /api/status | DeploymentStatus JSON |
| GET | /api/metrics | MetricsSnapshot JSON |
| GET | /api/events | JSON array of DeploymentEvent |
| POST | /api/deploy | 200 with updated status |
| POST | /api/rollback | 200 with updated status |
| POST | /api/reset | 200 with updated status |

Commands have no required body. Invalid state -> 409 JSON `{ "error": "reason" }`; unsupported method -> 405 with Allow; unknown API -> 404; internal errors -> 500. JSON content type, no-store for API. No permissive CORS. Admin is localhost-only; not production authenticated. Dashboard tests use a fake implementing the frozen interface; do not wait for real engine.

## 8. Demo application and traffic generator (Mayur)
Demo flags: `--port` (8081 default), `--version` (v1 default), `--error-rate` (0–100, default 0), `--latency` (duration, default 20ms). Validate inputs. GET / serves shared storefront, GET /products returns a small static catalog, POST /checkout validates a simple product ID and returns JSON with version, success and total; candidate v2 offers a visible harmless feature such as free shipping. Invalid requests return 400; valid checkout requests fail with configured probability using actual HTTP 500. Inject delay and failures in checkout only. No payments or persisted orders. Use synthetic products and data. UI sends real checkout requests through same origin, shows returned version and success/failure; no client-side fake results.

Traffic tool flags: `--url` (http://127.0.0.1:8080), `--users` (50), `--duration` (120s), `--interval` (100ms). Launch bounded goroutines, each repeatedly sending valid POST /checkout requests; reuse HTTP client, set timeout, close response bodies, respect cancellation, wait for workers, report actual totals/success/errors/latency periodically and final summary. Distinguish HTTP 5xx, other non-2xx and transport failures where practical. No external targets in classroom demo. Test against httptest servers. Do not inflate counts or hardcode results.

## 9. Running and demonstration
Proposed commands (implement flags to match):
```sh
go run ./demo --port 8081 --version v1 --error-rate 0
go run ./demo --port 8082 --version v2 --error-rate 0
go run . --stable http://127.0.0.1:8081 --canary http://127.0.0.1:8082
go run ./cmd/traffic --url http://127.0.0.1:8080 --users 50 --duration 120s
```
Open http://127.0.0.1:8080 and http://127.0.0.1:9090. Start healthy rollout; observe 10/25/50/100 and final promotion. Reset, stop candidate, restart candidate with `--error-rate 40`, verify it is ready, then start faulty rollout. Observe actual failures, rollback and recovery. Restart traffic if duration expires. For demo use default intervals or a documented shorter interval with adequate samples. No requirement for live external internet.

Compare faulty direct-to-candidate traffic against ARES using same workload, duration, failure configuration and client count; record observed request counts and failure rates, not invented benchmark claims. Run direct comparison before or after ARES demo; never send direct traffic into ARES metrics. Report randomness and timing differences. A comparison is a demo/README result, not another engine mode.

## 10. Mandatory McCann programming style
Source: user-provided Programming Style Requirements (August 2023) and Part 2 example. Follow the principle: structure and document programs as you wish other programmers would theirs. These rules override ordinary minimal-comment Go conventions. Apply them during implementation, including test files and JavaScript functions. Use equivalent valid comment syntax in HTML/CSS. Do not remove comments to shorten code.

### 10.1 External documentation
Every Go source file begins with a block comment before package declaration. Include both authors, assignment, course, instructor, all TAs, due date, detailed file-specific problem/purpose, algorithms/data structures, actual language/version, external packages, compilation/execution and input requirements, and honest deficiencies/known bugs. Do not claim tests passed or deficiencies absent until verified. Update headers at completion. Example template:
```go
/*
Assignment: Language Study Project - Part 3
Author: Aryaman Mehra & Mayur Valecha
Course: CSc 372
Instructor: L. McCann
TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa
Due Date: 12/07/2026

Description: [File-specific purpose and techniques in our own words.]

Language: Go [actual developed and tested version]
Ex. Packages: [Actual imports and dependencies.]
Execution: go run .
Compilation: go build .
Input: [Actual input sources and operational requirements.]

Deficiencies: [Actual missing features, limitations and known bugs.]
*/
```
Adjust execution commands for demo, traffic and test files. Include equivalent file-purpose headers for web assets.

### 10.2 Support types (Go adaptation of class documentation)
Precede each support struct/interface with a block comment identifying type name, authors, package, dependencies, inheritance (none in Go; describe composition/interface implementation if relevant), purpose, public constants/fields, constructors and implemented methods. List none where applicable. Keep inventories accurate. Example:
```go
/*
Type: requestCounter
Author: Aryaman Mehra & Mayur Valecha
Package: engine
Ex. Packages: sync
Inheritance: None.
Purpose: Stores synchronized counts of completed requests.
Public Constants/Variables: None.
Constructors: newRequestCounter - creates an empty counter.
Methods: add - records one request.
         count - returns the current count.
*/
type requestCounter struct {
    mutex sync.Mutex // Protects access to the request count.
    requests uint64 // Number of completed requests.
}
```
No public mutable class/instance/global variables without instructor approval. Go adaptation: use private engine fields, constructors and accessors; no exported mutable package variables. The proposed exported JSON snapshot fields in section 4 are a potential course-style exception, not assumed approved. If approval is unavailable, use private fields with constructors/getters and explicit MarshalJSON or build JSON objects from accessors in the dashboard; agree on the revised Go contract before branching. Do not silently violate the rule. JSON wire format stays unchanged.

### 10.3 Every function and method
Use a block comment immediately before EVERY named function/method (main, constructors, helpers, handlers, tests, getters/setters, and callbacks where practical). Include Function/Method name, Purpose, Precondition, Postcondition, Parameters with direction (in/out/in-out) and purpose, Returns (or None). Document receiver purpose and direction for methods. A single block may cover a group of getters/setters as allowed by the instructor. Explain anonymous functions with adjacent comments and avoid unnecessary anonymous complexity. Example:
```go
/*
Function: errorRate
Purpose: Calculates the percentage of requests that failed.
Precondition: failures does not exceed requests.
Postcondition: Neither input is modified.
Parameters: requests (in) - number of completed requests.
            failures (in) - number of failed requests.
Returns: Failure percentage, or zero if no requests completed.
*/
func errorRate(requests, failures uint64) float64 {
    if requests == 0 {
        return 0
    }

    percentage := 100 * float64(failures) / float64(requests) // Failure percentage.

    return percentage
}
```
### 10.4 Every variable and constant
Place a brief purpose comment next to every declaration, including local variables, short declarations, constants, struct fields, loop variables, range variables, multiple assignments, error/status variables and test fixtures. Parameters and receivers are documented in function blocks. Use preceding comments if inline comments become unwieldy. Example:
```go
const minimumSamples = 50 // Minimum completed candidate requests per stage.

requests, failures := readCounts() // Completed requests and failed requests.

for index := 0; index < minimumSamples; index++ { // Index of the sample.
    // Process the next sample.
}
```
Use meaningful identifiers; conventional short loop variables are permitted but still document their purpose. Avoid nonstandard abbreviations. Explain complex code immediately before or within it, especially locks, generation attribution, rollout transitions, timeouts, cancellation and error accounting. Comments must explain why and invariants, not merely restate syntax. Keep functions focused, use blank lines between logical sections, gofmt indentation, no goto or other unconditional branching prohibited by the instructor (ordinary structured returns are appropriate). Favor clarity over speed. Review actual source manually for comment coverage; gofmt and vet do not enforce this rubric.

## 11. Testing and acceptance criteria
Each owner writes tests with the same commenting rules. Use deterministic random sources or injectable selectors where necessary; do not rely on flaky statistical assertions or long sleeps. Use httptest, controlled evaluation timestamps and bounded waits. No external network required.

- Proxy: exact 0/100 routing, intermediate weights within justified tolerance, request forwarding, status preservation, timeout and unavailable backend, no duplicate accounting.
- Metrics: zero samples, known rates/averages, concurrent updates, stage/generation isolation, reset with in-flight requests.
- Rollout: all healthy stages, final 100% validation, threshold boundary, faulty rollback, insufficient samples wait and timeout, manual rollback, invalid transitions, reset, cancellation.
- Dashboard: fake engine status/metrics/events, command dispatch, invalid methods/state, embedded assets, valid JSON.
- Demo: healthy/faulty checkout (0% and 100% deterministic cases), invalid product, version response, flag validation.
- Traffic: real requests to test server, cancellation, counts, failure handling, bounded completion.
- Integration: real local test servers, healthy promotion, faulty rollback, subsequent requests reach stable, metrics reflect actual responses. Test without requiring fixed ports.

Final commands from repository root:
```sh
gofmt -w .
go test ./...
go test -race ./...
go test -cover ./...
go vet ./...
go build ./...
```
Race detector may require platform C toolchain/CGO; verify availability and report if unavailable rather than silently skipping. Run browser demo and verify no console errors. Record actual test results and coverage in README, no invented metrics. Acceptance requires all core behavior, real dashboard data, repeatable demo, no known race failures, documented limitations, and complete commenting audit. Do not claim a coverage target was achieved without measurement.

## 12. Parallel collaboration
Both first agree on this file, exact Go contract (including private-field decision), module, flags and endpoint schemas. Create shared GitHub repository and initial commit containing requirements, go.mod, contract.go, .gitignore and any agreed scaffolding. Aryaman owns feature/deployment-engine; Mayur owns feature/dashboard-demo. Neither edits the other's files without coordination. Both agents receive this same master file plus their ownership instructions. Do not change interfaces independently. Mayur tests dashboard with fake engine; Aryaman tests engine with httptest backends. Main integration may wait for dashboard constructor, but engine package tests must run independently. Commit small working changes; review and merge via PR; sync main before final integration. Do not overwrite teammates' changes or force push. Assign shared integration test edits to Aryaman and README edits to Mayur to avoid conflicts. Both review final result.

Suggested schedule (AI-assisted estimate, not guarantee): 30–45 min contract/setup; 5–6 hours parallel implementation and component tests; 2–3 hours joint integration, documentation and rehearsal. Given Dec 7 deadline, prioritize working core over UI polish. If time is short, omit optional charts and launcher, not automatic rollback, real metrics, tests or comments.

## 13. Documentation and submission
README: purpose, architecture, requirements, commands, flags, API, demo sequence, tests/results, limitations and contributor responsibilities. Add at least two paragraphs to existing Part 2 language study document describing Part 3 and why it is interesting; use actual implemented features and results. Verify instructor submission mechanism and whether nested directories/assets require special handling; do not assume Part 2 turnin command covers this project. Keep repository private until course policy permits publication. Both authors must understand and be able to explain their code and Go concepts; verify course AI-use policy before using coding agents.

Live demo target 17–19 minutes including Part 2 and TA questions: 3 min Wilson maze; 1 min ARES motivation; 2 min architecture; 2 min demo infrastructure/concurrency; 2 min healthy rollout; 2 min faulty rollout/recovery; 2 min Go features/testing; 3–5 min questions. Prelaunch processes and rehearse both scenarios. Keep screenshots/logs as fallback, clearly distinguish recorded results from live execution.

## 14. Definition of done
Both owners approve the frozen contract; all mandatory MVP features implemented; tests/build/vet verified; race testing verified or blocker documented; style audit completed; actual healthy/faulty demo rehearsed; README and Part 3 description updated; submission verified. Any deviation from this document must be agreed, recorded and reflected in source deficiency comments. No implementation has been performed by this requirements document.

## 15. Phase 0 proposed frozen contract — review by both authors required

This section records the concrete shared foundation proposed on December 6, 2026.
It resolves the private-field caveat in sections 4 and 10; the wire names and
behavior in section 4 remain unchanged. Neither author has approved this proposal
yet. Review this section and `internal/engine/contract.go` together before parallel
implementation. Later contract changes require both authors' review.

### 15.1 Implemented foundation and representation

Module: `ares`. The installed and tested toolchain is Go 1.27.4 on darwin/arm64.
`go.mod` declares Go 1.20 as requested in section 2. Testing with Go 1.27.4 does
**not** establish that the code has been executed with a Go 1.20 toolchain.
Only standard-library packages are used.

All shared struct fields are private, including DTOs. There are no exported mutable
variables or fields and no assumed instructor exception. Constructors copy inputs;
accessors use value receivers and return copies. `MarshalJSON` uses the section 4
wire keys, always includes every field (including zero values), and delegates
RFC3339 timestamp encoding to `time.Time.MarshalJSON` (fractional seconds and
numeric UTC offsets are allowed). JSON member order is not a contract. Invalid
floating-point values or unrepresentable timestamps return serialization errors.
No JSON unmarshaling into these private structs is provided or required; HTTP
consumers decode the documented JSON and dashboard mocks use constructors.

Snapshot constructors do not validate or recompute values. The future engine must
produce coherent snapshots satisfying section 4: rates are percentages, zero
samples have zero rates/averages, counts are completed outcomes, stage/generation
attribution is preserved, and labels continue identifying original backends.
The zero `DeploymentStatus` value is serializable but is **not** an initialized
engine's status: initialize idle using `NewDeploymentStatus("idle", 100, 0, 0,
0, "")`. Initial generation is zero; StartRollout and Reset increment it.
`Events()` must return a detached slice, oldest first, latest 200 only, and a
non-nil empty slice when empty so the API emits `[]`, never `null`.
RequestsPerSecond counts completed requests in the preceding one-second interval.

Exact implemented public signatures (types are in package `engine`):

```go
type DeploymentEngine interface {
    Status() DeploymentStatus
    Metrics() MetricsSnapshot
    Events() []DeploymentEvent
    StartRollout() error
    Rollback() error
    Reset() error
}

func NewDeploymentStatus(state string, stableWeight int, canaryWeight int,
    stage int, generation uint64, reason string) DeploymentStatus
func (DeploymentStatus) State() string
func (DeploymentStatus) StableWeight() int
func (DeploymentStatus) CanaryWeight() int
func (DeploymentStatus) Stage() int
func (DeploymentStatus) Generation() uint64
func (DeploymentStatus) Reason() string
func (DeploymentStatus) MarshalJSON() ([]byte, error)

func NewBackendMetrics(requests uint64, errors uint64, errorRate float64,
    avgLatencyMS float64) BackendMetrics
func (BackendMetrics) Requests() uint64
func (BackendMetrics) Errors() uint64
func (BackendMetrics) ErrorRate() float64
func (BackendMetrics) AvgLatencyMS() float64
func (BackendMetrics) MarshalJSON() ([]byte, error)

func NewMetricsSnapshot(stable BackendMetrics, canary BackendMetrics,
    stageCanary BackendMetrics, requestsPerSecond float64) MetricsSnapshot
func (MetricsSnapshot) Stable() BackendMetrics
func (MetricsSnapshot) Canary() BackendMetrics
func (MetricsSnapshot) StageCanary() BackendMetrics
func (MetricsSnapshot) RequestsPerSecond() float64
func (MetricsSnapshot) MarshalJSON() ([]byte, error)

func NewDeploymentEvent(timestamp time.Time, state string,
    message string) DeploymentEvent
func (DeploymentEvent) Timestamp() time.Time
func (DeploymentEvent) State() string
func (DeploymentEvent) Message() string
func (DeploymentEvent) MarshalJSON() ([]byte, error)

func NewConfig(stableURL string, canaryURL string,
    proxyAddress string, adminAddress string, stageInterval time.Duration,
    minimumSamples uint64, errorThreshold float64,
    backendTimeout time.Duration, stageTimeout time.Duration) Config
func (Config) StableURL() string
func (Config) CanaryURL() string
func (Config) ProxyAddress() string
func (Config) AdminAddress() string
func (Config) StageInterval() time.Duration
func (Config) MinimumSamples() uint64
func (Config) ErrorThreshold() float64
func (Config) BackendTimeout() time.Duration
func (Config) StageTimeout() time.Duration

func NewInvalidStateError(reason string) *InvalidStateError
func (*InvalidStateError) Error() string
```

`NewConfig` stores all nine inputs verbatim; it applies no defaults, performs no
validation, and returns no error. This keeps flag parsing and engine validation
separate while making the shared value usable immediately. The zero Config is
invalid for engine construction. Future `engine.New` must validate all settings
before constructing a serving engine, including programmatically supplied Config
values. `config.go` remains Aryaman's future defaults/validation implementation;
do not redeclare Config or NewConfig there.

`InvalidStateError` is an additional shared support type needed to implement the
specified HTTP error classification without matching error strings or exporting a
mutable sentinel variable. It has one private reason field. Constructor reasons
must be nonempty. Invalid transition commands must return this error (possibly
wrapped); dashboard handlers use `errors.As` with `*engine.InvalidStateError`.
Other command errors map to 500. Commands return nil on success. All interface
methods must be safe for concurrent use; no concrete engine exists in Phase 0.

Future public entry points, **not implemented in Phase 0**, remain:

```go
// Package engine:
func New(config Config) (*Engine, error)
func (*Engine) ServeHTTP(http.ResponseWriter, *http.Request)
func (*Engine) Run(context.Context)
// Package dashboard:
func New(engine.DeploymentEngine) http.Handler
```

`Run` has no return value and stops when its context is canceled. Main owns
listeners, shutdown and starting the controller exactly once. Dashboard depends
only on DeploymentEngine, and engine never imports dashboard. The sequence of a
successful command followed by Status is safe but not atomic with respect to a
concurrent controller/command; response status is the latest snapshot read after
the command, not a promise to preserve its intermediate state.

### 15.2 Exact executable flags (future implementation)

Use Go's standard `flag` package. The documented spelling is `--name value`;
standard single-dash equivalents and `--name=value` also work. Durations use
`time.ParseDuration` syntax. No positional arguments are accepted. `--help`/`-h`
print usage and exit successfully. Invalid flags/configuration exit nonzero before
starting listeners or workers. These flags are proposals; no executable exists yet.

| Executable | Flag | Type | Default |
|---|---|---|---|
| `go run .` | `--stable` | origin URL string | `http://127.0.0.1:8081` |
| | `--canary` | origin URL string | `http://127.0.0.1:8082` |
| | `--proxy-addr` | address string | `127.0.0.1:8080` |
| | `--admin-addr` | address string | `127.0.0.1:9090` |
| | `--stage-interval` | duration | `10s` |
| | `--min-samples` | uint64 | `50` |
| | `--error-threshold` | float64 percentage | `5` |
| | `--backend-timeout` | duration | `3s` |
| | `--stage-timeout` | duration | `60s` |
| `go run ./demo` | `--port` | int | `8081` |
| | `--version` | nonempty string | `v1` |
| | `--error-rate` | float64 percentage | `0` |
| | `--latency` | duration | `20ms` |
| `go run ./cmd/traffic` | `--url` | origin URL string | `http://127.0.0.1:8080` |
| | `--users` | positive int | `50` |
| | `--duration` | positive duration | `120s` |
| | `--interval` | positive duration | `100ms` |

Config validation: HTTP(S) absolute backend origins with nonempty hosts, no user
info, non-root path, query or fragment; empty path or `/` is allowed. Backend
origins must differ after scheme/hostname case normalization, default-port
normalization and empty/root-path normalization. Both listener addresses must use
literal `127.0.0.1` and explicit ports 1–65535; proxy and admin ports must differ.
Reject loopback backend origins targeting either listener, recognizing `localhost`,
127/8 and `::1` as loopback; DNS aliases are trusted operator configuration and are
not resolved as a validation step. Both schemes remain supported per section 5.
Reject invalid backend ports. Minimum samples must be positive; threshold must be
finite and in [0,100]; all engine durations positive; stage timeout must be at
least stage interval. `--port` must be 1–65535 and demo binds `127.0.0.1`.
Demo error rate must be finite and in [0,100], and latency must be nonnegative.
Traffic URL must be a local HTTP origin (literal `127.0.0.1`, `::1` or `localhost`),
with the same origin restrictions; workers use a reusable client with a 3s request
timeout. No added executable flags are required for the MVP.

### 15.3 Dashboard HTTP contract (future implementation)

The API table in section 7 is exact. GET `/api/status` and `/api/metrics` serialize
the corresponding snapshots, GET `/api/events` serializes an event array. POST
`/api/deploy`, `/api/rollback` and `/api/reset` call the matching interface command
and on success return 200 with the current DeploymentStatus. Commands require no
body, and handlers ignore any supplied body rather than decoding a command object.
All API responses, including errors, use `Content-Type: application/json` and
`Cache-Control: no-store`. No permissive CORS headers are sent.

Every API error uses exactly `{"error":"nonempty human-readable reason"}` with
no extra fields. InvalidStateError -> 409; any other command error or snapshot
encoding failure -> 500 (generic reason `internal server error`, no partial JSON
or successful status written first). Unknown `/api` or `/api/...` routes -> 404.
Known routes with any unsupported method, including HEAD/OPTIONS, -> 405 with
`Allow: GET` or `Allow: POST` as appropriate. Unknown route takes precedence over
method checking. Reasons for 404 and 405 are `not found` and `method not allowed`.
Invalid-state reasons come from the typed error. Do not expose internal errors.
Use accessors in dashboard logic and constructors for fake engine snapshots.

Embedded assets: GET `/`, `/style.css`, `/app.js` (HEAD allowed for assets).
Serve index only at `/`; unknown non-API paths return 404 rather than index.
Assets use their normal HTML/CSS/JavaScript content types. Unknown paths and
unsupported asset methods may use the same JSON error schema; 405 assets include
`Allow: GET, HEAD`. Asset responses are outside the API no-store requirement.
Dashboard poll interval remains one second; no dashboard implementation exists yet.

### 15.4 Demo HTTP and payload contract (future implementation)

Both demo instances use the same embedded assets and static synthetic catalog.
GET `/`, `/style.css`, `/app.js` serve assets; HEAD is allowed on assets. JSON
endpoints allow only their listed methods (HEAD/OPTIONS -> 405).

| Method | Path | Successful response |
|---|---|---|
| GET | `/products` | 200 JSON array of product objects |
| POST | `/checkout` | 200 JSON checkout object |

Catalog objects have exactly `id` (string), `name` (string), `price` (number, USD).
Freeze the small demo catalog as
`[{"id":"mug","name":"ARES Mug","price":12.5},{"id":"shirt","name":"ARES Shirt","price":20}]`.
The traffic tool posts `{"product_id":"mug"}` to `/checkout`. A checkout body
contains exactly one JSON object with the single string field `product_id`; reject
missing/unknown products, malformed JSON, extra fields and trailing JSON with 400.
No quantity, payment or persistence is involved. No request Content-Type rejection
is required; supplied bodies must still be valid JSON.

A successful checkout has exactly `version` (configured string), `success` (true),
`total` (catalog price in USD), and `free_shipping` (true only for version `v2`).
Example: `{"version":"v2","success":true,"total":12.5,"free_shipping":true}`.
The flag is a disclosed harmless demo feature; no shipping charges or order records
are calculated. Validate the body first; only valid checkout requests incur the
configured delay and random failure. Injected failure returns actual HTTP 500 and
exactly `{"error":"simulated checkout failure"}`. Invalid checkout -> 400 with
the same single-field error schema and a useful nonempty validation reason.
Ordinary 400 responses must not count as engine deployment failures.

All demo JSON responses/errors use `Content-Type: application/json` and
`Cache-Control: no-store`. Unknown route -> 404 `{"error":"not found"}`;
unsupported method -> 405 `{"error":"method not allowed"}` with `Allow`.
Unknown route takes precedence. Unexpected server errors -> 500
`{"error":"internal server error"}`. No permissive CORS. Asset behavior matches
15.3. Storefront uses same-origin real requests and handles the error schema;
traffic classifies outcomes using actual HTTP status/transport results.

### 15.5 Phase boundaries, files and outstanding review

Only `internal/engine/contract.go` and focused `contract_test.go` contain Go source.
The additional test file is justified by shared serialization/private-field
verification; it supplements the section 3 plan. `.gitkeep` files preserve
`internal/dashboard/web`, `demo/web`, and `cmd/traffic` and their parent directories
without empty/invalid Go source or fake assets. Future owner files in section 3
remain uncreated until implemented. Config lives with the shared contract; future
`config.go` owns validation/default helpers, not a duplicate shared type.

No proxy, rollout controller, metrics engine, dashboard, demo, traffic generator,
root executable or integration test is implemented. Consequently `go build ./...`
checks the shared library only and `go run .` does not work yet. README reports
actual Phase 0 checks; later owners must replace those results with their own.

Both authors must review the private DTO/accessor API, raw-input Config constructor
and future validation rules, typed command error, exact flags, catalog/checkout
schema, and the additional test/placeholder files. These are recorded proposals,
not evidence of author or instructor approval. Section 12's initial commit/branch/
push steps are explicitly deferred by this Phase 0 request: no Git commits,
branches, pushes or remote changes are authorized or performed. All future MVP
acceptance criteria, course-policy/submission verification and browser rehearsal
remain outstanding. Stop after this foundation for human review.
