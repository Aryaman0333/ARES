# ARES — Automated Rollout Evaluation System

**University of Arizona · CSc 372 — Comparative Programming Languages**

**Language Study Project — Part 3**

**Authors:** Aryaman Mehra and Mayur Valecha

**Instructor:** L. McCann

**TAs:** Muhammad Bilal, Hansen Pranata, Claire Srodawa

**Deadline:** December 7, 2026, 2:00 PM Arizona time (MST, UTC−7)

**Language:** Go, with HTML, CSS and vanilla JavaScript for the embedded interfaces.

## Public language study and Part 3 program description

**[Public Go language study and Part 3 ARES description](https://docs.google.com/document/d/1bHafbjZN74MTonOZfBBGEpD2qB4PKzyG3n8W0Jk5jNY/edit?usp=sharing)**

Exact document URL:
https://docs.google.com/document/d/1bHafbjZN74MTonOZfBBGEpD2qB4PKzyG3n8W0Jk5jNY/edit?usp=sharing

Verification on December 7, 2026: an anonymous, unauthenticated plain-text export
returned HTTP 200. The document contains the Go language study and a six-paragraph
section titled **“Part 3: Creative Program — ARES (Automated Rollout Evaluation
System)”**, covering the program, Go features, implementation challenges and
historical integration results. Accessibility can change if sharing settings change.

## Overview and motivation

ARES is a working local HTTP reverse proxy and canary deployment evaluator.
Releasing a faulty application to every customer at once can expose every request
to the fault. ARES instead sends a small portion of traffic to a candidate version,
measures actual outcomes, and either expands its share or redirects future
requests to the original stable backend.

The storefront and customers are synthetic demonstration fixtures. The independent
server processes, HTTP requests, response codes, failures, measurements and
rollout decisions are real. There are no payments or persistent orders.

The application, audited components, corrections, lifecycle wiring, embedded
interfaces, unit tests, regression tests and integration tests are implemented.
[requirements.md](requirements.md) preserves the original specification and frozen
Section 15 contracts. Its Phase 0/future-implementation status passages are
historical; this README describes the completed application. No shared contract
or JSON schema was changed for final release preparation.

## How a canary deployment works

1. **Idle:** 100% of customer requests select stable V1.
2. **Start rollout:** enter `rolling_out` at 10% candidate V2.
3. **Evaluate each stage:** wait at least 10 seconds and collect at least 50
   completed candidate requests selected during that stage.
4. **Healthy evidence:** candidate error rate at or below 5% advances the intended
   candidate weight through **10% → 25% → 50% → 100%**.
5. **Faulty evidence:** candidate error rate above 5% triggers `rolled_back`,
   selecting stable for future requests. Insufficient evidence waits, then rolls
   back if the 60-second stage deadline is reached without enough samples.
6. **Final validation:** 100% remains `rolling_out` for its own elapsed-time and
   sample evaluation before `promoted`. It is not promoted immediately on entry.

HTTP 5xx, transport failures, cancellations and incomplete upstream bodies count as
engine deployment errors. Ordinary HTTP 4xx do not. Latency is measured and
shown, but **error rate—not latency—is the automatic health decision criterion**.
Zero errors with too few samples do not establish health. Weighted routing is
random per request; percentages describe intended weights, not exact observed
request proportions. At 0% and 100%, selection is exact.

## System architecture

```text
Customer browser / traffic generator
                 |
                 v
       ARES customer proxy :8080
                 |
       one weighted selection
          /              \
         v                v
 Stable demo :8081   Candidate demo :8082
      V1                    V2
          \              /
           completed outcomes
                 |
       synchronized deployment engine
       counters + stage evidence + events
                 ^
                 | periodic evaluation / commands
                 |
       controller + admin HTTP API :9090
                            ^
                            |
                 browser dashboard (1s polling)
```

Dashboard requests go directly to the admin listener and do not pass through the
customer proxy. The dashboard receives real engine snapshots through the shared
`DeploymentEngine` interface. The engine does not import the dashboard.

### Application components and ownership

| Component | Responsibility | Original ownership |
|---|---|---|
| Root `main.go` | CLI validation, both listeners, one controller, signals, bounded shutdown | Aryaman |
| `internal/engine` | Weighted forwarding, synchronized metrics, rollout decisions and bounded history | Aryaman |
| `internal/dashboard` | JSON API, embedded control dashboard and polling | Mayur |
| `demo` | Two instances of the same embedded storefront/backend with configurable faults | Mayur |
| `cmd/traffic` | Bounded concurrent checkout customers and actual outcome statistics | Mayur |
| Shared contracts and integration tests | Interface/DTO agreement and real HTTP component integration | Both authors; Aryaman coordinates integration |

The engine uses one mutex for mutable routing and rollout state, without holding
it during network I/O. Selection captures the backend, generation, stage and
reset epoch. Old-stage completions cannot become new-stage evidence; pre-reset
completions cannot contaminate reset counters. Cumulative backend metrics survive
new rollouts until reset. Events retain the latest 200 entries; recent throughput
uses a fixed 1,000-bucket millisecond ring with less than 1ms boundary quantization.

Shared DTO/configuration fields are private, with constructors and accessors;
explicit JSON marshaling preserves the agreed wire format. HTTP transport objects
are shared, but backend connection reuse is disabled to avoid implicit stale-
connection retries and preserve the single-attempt forwarding policy. No explicit
request replay is performed.

## Why Go

Goroutines support independent HTTP serving, controller evaluation and concurrent
customers. `sync.Mutex` makes shared-state ownership explicit; `sync.WaitGroup`
joins lifecycle/workload goroutines. Contexts propagate request deadlines and
cancellation. Interfaces separate dashboard behavior from the concrete engine and
allow focused dashboard tests. Structs and methods organize private state and
immutable snapshots. The standard library supplies HTTP, reverse proxying, flags,
JSON, embedded files, timers and testing without third-party runtime packages.

## Prerequisites, installation and compilation

- Previous integration and local final verification use **Go 1.27.4 darwin/arm64**.
- `go.mod` declares a **Go 1.20 language baseline**. Actual execution with a Go
  1.20 toolchain has not been verified; use the tested toolchain to reproduce results.
- Use a terminal and, for the interfaces, a modern browser. Git is needed to clone;
  `curl` is convenient for the optional API commands below.
- No Node.js, npm, Docker, database, cloud credentials, CDN or third-party Go modules
  are required. All application state is in memory and frontend assets are embedded.

```sh
git clone https://github.com/Aryaman0333/ARES.git
cd ARES
go version
go build ./...
```

GitHub access requires the team's existing repository permissions. To create named
executables instead of using `go run`, from the repository root:

```sh
mkdir -p bin
go build -o bin/ares .
go build -o bin/ares-demo ./demo
go build -o bin/ares-traffic ./cmd/traffic
```

`bin/` is ignored by Git and is not part of the source submission.

## Launch the application

Run each command from the ARES repository root in a **separate terminal**.

**Terminal 1 — stable backend**

```sh
go run ./demo --port 8081 --version v1 --error-rate 0
```

**Terminal 2 — healthy candidate backend**

```sh
go run ./demo --port 8082 --version v2 --error-rate 0
```

**Terminal 3 — ARES proxy, controller and dashboard**

```sh
go run .
```

**Terminal 4 — actual checkout workload**

```sh
go run ./cmd/traffic --users 50 --duration 120s
```

For a shorter recording, use **60 seconds** instead:

```sh
go run ./cmd/traffic --users 50 --duration 60s
```

Run one workload at a time. Start rollout promptly after traffic begins so that a
60-second recording leaves enough time for all four default evaluation intervals.
Promotion still requires sufficient samples and is not guaranteed at an exact time.

- **Customer storefront:** http://127.0.0.1:8080
- **Administrator dashboard:** http://127.0.0.1:9090

The storefront fetches `/products` and submits real same-origin `/checkout`
requests. Successful checkout displays the backend version. V2's disclosed demo
feature is `free_shipping: true`; no shipping charge or order record is created.

## Healthy deployment demonstration

1. Start the two healthy backends and ARES. Confirm the dashboard is `idle`, stable
   weight is 100% and candidate weight is 0%.
2. Open the storefront and simulate a checkout: it should show V1.
3. Start the traffic workload in Terminal 4.
4. Click **Start rollout** in the dashboard, or issue:

   ```sh
   curl -sS -X POST http://127.0.0.1:9090/api/deploy
   ```

5. Show actual samples, errors and history as candidate weights reach 10%, 25%,
   50% and 100%. Explain that the final 100% stage must be evaluated too.
6. Wait for `promoted`, then submit a storefront checkout to show V2 and its
   free-shipping indication. Labels still identify the original backend identities.
7. Let the workload finish before preparing the next experiment.

## Faulty deployment and automatic rollback demonstration

Finish the **previous workload first**. While both backends are still running,
reset the deployment outside `rolling_out`:

```sh
curl -sS -X POST http://127.0.0.1:9090/api/reset
```

If a rollout is still running, manually roll it back before resetting. Stop only
the candidate process in Terminal 2 with Ctrl-C, then restart it:

```sh
go run ./demo --port 8082 --version v2 --error-rate 40
```

Verify the candidate is ready without adding requests to engine measurements:

```sh
curl -sS http://127.0.0.1:8082/products
```

Leave stable V1 and ARES running. Start a new, sequential traffic workload, then
start rollout through the dashboard or `POST /api/deploy`. Show real HTTP 500
responses, candidate samples, the measured error rate and rollback reason. After
`rolled_back`, future customer selections are stable-only; a storefront checkout
should show V1. Requests selected before rollback may still finish afterward.
The configured 40% fault probability does not guarantee exactly 40% observed errors.

## Manual rollback and reset

```sh
curl -sS -X POST http://127.0.0.1:9090/api/rollback
curl -sS -X POST http://127.0.0.1:9090/api/reset
```

- Deploy is valid only from `idle` or `rolled_back`.
- Manual rollback is valid from `rolling_out` or `promoted`.
- Reset is valid outside `rolling_out`; it restores idle routing, increments the
  generation and clears measurements/history, leaving one reset event.
- Invalid commands return HTTP 409 with a nonempty `error` reason and do not change
  state. Commands require no request body. Reset does not restart either backend.

## Configuration flags and defaults

Standard Go flag syntax accepts `--name value`, `--name=value` and single-dash
forms. `--help` or `-h` prints usage successfully. Positional arguments are rejected.

### ARES (`go run .`)

| Flag | Default | Meaning |
|---|---|---|
| `--stable` | `http://127.0.0.1:8081` | Original stable backend origin |
| `--canary` | `http://127.0.0.1:8082` | Original candidate backend origin |
| `--proxy-addr` | `127.0.0.1:8080` | Customer listener |
| `--admin-addr` | `127.0.0.1:9090` | Admin listener |
| `--stage-interval` | `10s` | Minimum elapsed evaluation time per stage |
| `--min-samples` | `50` | Minimum completed candidate samples per current stage |
| `--error-threshold` | `5` | Maximum healthy error percentage, inclusive |
| `--backend-timeout` | `3s` | Per-forwarding request deadline |
| `--stage-timeout` | `60s` | Deadline to obtain sufficient stage evidence |

Backend origins must be distinct absolute HTTP(S) origins with valid ports and no
credentials, path prefix, query or fragment. Empty/root paths are accepted.
Listeners require literal `127.0.0.1`, distinct explicit ports 1–65535. Recognized
loopback origins targeting either listener are rejected to prevent proxy recursion;
trusted DNS aliases are not resolved during validation. Durations and minimum
samples must be positive; stage timeout must be at least the stage interval; the
error threshold must be finite and within 0–100.

### Demo backend (`go run ./demo`)

| Flag | Default | Meaning |
|---|---|---|
| `--port` | `8081` | IPv4 loopback listener port, 1–65535 |
| `--version` | `v1` | Nonempty response version; use `v2` for the candidate |
| `--error-rate` | `0` | Finite valid-checkout failure probability, 0–100 percent |
| `--latency` | `20ms` | Nonnegative delay applied only to valid checkout requests |

### Traffic generator (`go run ./cmd/traffic`)

| Flag | Default | Meaning |
|---|---|---|
| `--url` | `http://127.0.0.1:8080` | Local HTTP origin, without credentials/prefix/query/fragment |
| `--users` | `50` | Positive number of concurrent customer goroutines |
| `--duration` | `120s` | Positive total workload duration |
| `--interval` | `100ms` | Positive per-customer pause between completed attempts |

Traffic hosts are restricted to `localhost`, literal `127.0.0.1` or bracketed
`::1`. The shared client has a three-second deadline and does not follow redirects.
Each user posts `{"product_id":"mug"}` to `/checkout`, consumes the entire response
and closes its body. Body-read failures count as transport failures even if success
headers arrived. The workload deadline cancels in-flight requests and joins workers.

## REST API and assets

### Admin origin (`http://127.0.0.1:9090`)

| Method | Endpoint | Purpose / successful response |
|---|---|---|
| GET | `/api/status` | State, weights, stage, generation and reason |
| GET | `/api/metrics` | Original stable/candidate cumulative metrics, current-stage candidate metrics, recent RPS |
| GET | `/api/events` | Oldest-first bounded deployment history |
| POST | `/api/deploy` | Begin rollout; current status JSON |
| POST | `/api/rollback` | Manual rollback; current status JSON |
| POST | `/api/reset` | Restore idle and clear measurements; current status JSON |
| GET, HEAD | `/`, `/style.css`, `/app.js` | Embedded dashboard assets |

API responses use JSON and `Cache-Control: no-store`. API errors use exactly
`{"error":"human-readable reason"}`: invalid state 409, unsupported method 405
(with `Allow`), unknown route 404 and unexpected internal failure 500. API HEAD
and OPTIONS are unsupported. Separate status/metrics/events reads are safe but are
not one atomic combined snapshot. Dashboard polling uses a one-second interval,
a five-second batch deadline, sibling cancellation and batch settlement before
another batch; rejected-command feedback is retained separately from poll feedback.

### Customer proxy / demo origin

| Method | Endpoint | Purpose / response |
|---|---|---|
| GET, HEAD | `/`, `/style.css`, `/app.js` | Shared embedded storefront assets |
| GET | `/products` | Mug (`mug`, $12.50) and shirt (`shirt`, $20.00) catalog |
| POST | `/checkout` | Validate exactly one `product_id`, delay, then actual success or injected failure |

Example request: `{"product_id":"mug"}`. A healthy V2 response is
`{"version":"v2","success":true,"total":12.5,"free_shipping":true}`.
Malformed, extra-field or unknown-product checkout input returns 400. An injected
failure returns HTTP 500 with `{"error":"simulated checkout failure"}`.

## Repository structure

```text
ARES/
├── main.go                         # CLI, wiring, signals and lifecycle
├── main_test.go                    # CLI and lifecycle/startup tests
├── integration_test.go             # Real HTTP engine/dashboard integration
├── internal/
│   ├── engine/
│   │   ├── contract.go             # Frozen interface, private DTO/config APIs
│   │   ├── config.go               # Configuration validation
│   │   ├── proxy.go                # Weighted forwarding and outcome accounting
│   │   ├── metrics.go              # Mutex-protected counts and bounded RPS ring
│   │   ├── rollout.go              # Commands, evaluation, controller and history
│   │   └── *_test.go               # Contract, concurrency and failure regressions
│   └── dashboard/
│       ├── dashboard.go            # Admin API and embedded asset handler
│       ├── dashboard_test.go       # Interface-based HTTP tests
│       ├── browser_test.go         # Opt-in real-browser regression server
│       ├── testdata/               # Browser-only controlled failure fixtures
│       └── web/                    # index.html, style.css, app.js
├── demo/
│   ├── main.go                     # Configurable storefront/backend process
│   ├── main_test.go
│   └── web/                        # Shared storefront assets
├── cmd/traffic/
│   ├── main.go                     # Bounded concurrent HTTP customers
│   └── main_test.go
├── go.mod                          # Module ares; Go 1.20 language baseline
├── .gitignore
├── requirements.md                 # Original specification and shared contracts
└── README.md
```

## Testing and verification

From the repository root:

```sh
go version
gofmt -l .
go test ./...
go test -race ./...
go vet ./...
go build ./...
go test -cover ./...
git diff --check
```

`gofmt -l .` should print nothing. Race detection requires a supported Go/OS/CPU
combination and a C toolchain where required by Go. Ordinary tests use real local
HTTP servers or focused interface fixtures and require no external network.
Tests cover forwarding/weight boundaries, completed-body accounting, cancellation,
no replay, generation/stage/reset isolation, bounded metrics/history, final-stage
evidence, command validation, dashboard JSON/assets, checkout validation, traffic
URL validation, complete-body failures, and application listener/shutdown ownership.

The browser regression suite is intentionally opt-in. Its prerequisite is a modern
browser that can reach the printed local URL; no Node.js or browser package install
is required. Run this command and promptly open the URL printed in its output:

```sh
ARES_BROWSER_TEST=1 go test ./internal/dashboard -run '^TestDashboardBrowserRegressions$' -v -count=1 -timeout 120s
```

It uses the actual dashboard JavaScript with test-only controlled fetch responses
to check sibling cancellation, settlement before another batch, finite timeout,
automatic recovery, persistent command feedback and duplicate-command prevention.
These fixture responses are not production metrics and are not embedded in the
application. The test fails if a browser does not report within its bounded wait;
normal `go test ./...` skips it by design.

### Final local sanity check — December 7, 2026

Go 1.27.4 darwin/arm64: formatting verification, `go test ./...`, race detection,
vet, build and coverage checks passed. The final release uses the same application
source as the independently verified integration. Coverage matches the previous
integration run; the table below identifies both runs rather than presenting old
measurements as a new workload.

| Package | Historical integration coverage (Dec 6) | Final local sanity coverage (Dec 7) |
|---|---:|---:|
| Root application | 86.2% | 86.2% |
| Deployment engine | 96.4% | 96.4% |
| Dashboard | 94.9% | 94.9% |
| Traffic generator | 76.8% | 76.8% |
| Demo backend | 74.0% | 74.0% |

The final browser regression run passed all six named scenarios in a real Chrome
browser (31.68s). It exercised the documented test fixture, not a new full visual
review. Final sanity test/race/coverage commands were also run with `-count=1` to
avoid relying on cached test results.

### Final executable smoke test — December 7, 2026

Two **sequential 50-user, 60-second workloads** used temporary builds of the actual
application, demo and traffic executables with default rollout settings. Stable
and candidate startup, both application listeners, storefront/assets, catalog,
stable checkout, all three dashboard read APIs, promotion, reset and automatic
rollback were verified over actual local HTTP. Reset restored idle and zero counts.

| Final smoke workload measurement | Healthy candidate | Candidate configured for 40% faults |
|---|---:|---:|
| Checkout attempts | 24,103 | 24,101 |
| Successful responses | 24,100 | 23,930 |
| HTTP 5xx | 0 | 164 |
| Transport failures | 3 | 7 |
| Average attempt latency | 23.90ms | 23.80ms |
| Overall failure rate | 0.01% | 0.71% |
| Terminal rollout event after deployment | Promotion at 40.182s | Rollback at 10.082s |

Healthy stage entry events occurred at 0.000s, 10.082s, 20.083s and 30.182s,
followed by final-stage promotion at 40.182s. The faulty candidate recorded
**164 errors / 420 requests (39.05%)**, above the 5% threshold. Thirty additional
post-rollback checkouts all returned V1 and left the candidate count unchanged.
There were no transport failures in the preceding periodic progress lines;
transport failures appeared in the final duration-boundary summaries.

ARES exited with status 0 after SIGTERM; all temporary processes stopped and ports
8080, 8081, 8082 and 9090 were verified closed. These shorter smoke measurements
are separate from the historical 120-second integration measurements below.

## Historical measured integration results — December 6, 2026

Both runs used **50 concurrent simulated customers, 120 seconds each**, sequentially
with default rollout settings. These are historical integration measurements,
not the shorter final sanity workload or a higher-load reliability guarantee.

| Traffic-generator measurement | Healthy V2 | V2 configured for 40% checkout faults |
|---|---:|---:|
| Checkout attempts | 48,208 | 48,229 |
| Successful responses | 48,194 | 48,054 |
| HTTP 5xx responses | 0 | 166 |
| Transport failures | 14 | 9 |
| Average attempt latency | 23.86ms | 23.78ms |
| Overall failure rate | approximately 0.03% | approximately 0.36% |

Healthy success rate was approximately **99.97%**. The candidate was promoted after
**40.138 seconds**. At the first promotion observation the engine reported **8,708
stable requests and 7,530 candidate requests, with zero recorded errors at that
observation**. The engine's stable/candidate average latency then was approximately
21.96ms / 22.13ms.

| Healthy transition | Time after deployment |
|---|---:|
| 10% | 0.000s |
| 25% | 10.038s |
| 50% | 20.038s |
| 100% evaluation begins | 30.038s |
| Promotion after final evaluation | 40.138s |

The faulty candidate rolled back after **10.078 seconds**. Its observed candidate
error rate was **43.01%**, above the configured **5%** threshold: **166 candidate
failures / 386 candidate requests**. Thirty subsequent verification checkouts all
returned V1. The candidate request count stayed fixed while stable traffic grew.

Workload-boundary transport failures were consistent with cancellation of in-flight
requests at the duration deadline and were correctly counted as failures. They are
not successes and are not hidden from the summaries. Traffic-generator statistics
and engine statistics have different observation points and populations: the
engine also sees browser/assets and verification requests, and cannot observe a
client attempt that never reaches it. Do not combine their denominators.

Historical integration also passed twenty race-detected repetitions of the
integration/lifecycle tests. Historical browser inspection verified live data and
keyboard interactions, but mouse/screenshot/native-window automation failures
limited visual sign-off. It was not a complete pixel-level browser review.

## Implementation challenges and solutions

- **Late request completion:** capture original backend/generation/stage/reset epoch
  before I/O, then record under one mutex. Current-stage evidence cannot borrow
  samples from older stages; reset invalidates old accounting tickets.
- **Incomplete HTTP bodies:** explicitly observe upstream body read failures in
  addition to reverse-proxy abort behavior. Traffic also consumes the full body
  before classifying an attempt; bodies close and outcomes record exactly once.
- **Reliable decisions:** combine elapsed evaluation time with current-stage sample
  counts, including at 100%; insufficient traffic times out to stable.
- **Safe dashboard polling:** one bounded batch cancels siblings on failure and
  settles all requests before releasing its guard. Command feedback survives a
  subsequent successful poll.
- **Lifecycle ownership:** validate before binding; acquire both listeners before
  starting one controller and two serving loops; cancel, drain and join on signals
  or unexpected server failure, including partial-startup cleanup.
- **Course-style data encapsulation:** private fields plus documented constructors,
  accessors and explicit JSON marshaling satisfy the shared wire contract without
  assuming approval for exported mutable fields. Source headers and declaration
  comments follow the project's McCann documentation requirements.

## Known limitations

- Local demonstration, not a production-ready deployment platform. Customer and
  business actions are simulated; actual HTTP networking and decisions are used.
- No persistent order database, persistent metrics, payment handling or durable
  deployment history. Process restart loses in-memory state.
- No production authentication/authorization, session affinity/migration, database
  migrations, provisioning, TLS termination or streaming/upgrade support.
- Automatic health monitoring ends after promotion. Manual rollback is still
  available; stable health is displayed but rollback assumes stable is healthy.
- Rollback changes future selection only; it cannot undo completed requests or
  operations and cannot prevent already selected candidate requests from finishing.
- Latency is observational; only candidate error rate and sufficient samples/time
  govern automatic health decisions. Synthetic fault percentages vary by run.
- Higher-load reliability has not been established. Sequential 50-user workloads
  are the measured demonstration; previous simultaneous higher-load testing had
  transport failures and is not a supported performance claim.
- Actual Go 1.20 execution remains unverified. Tested local toolchain: Go 1.27.4.
- Browser regression checks are distinct from a full visual/responsive review;
  previous visual verification was limited by automation problems.

## Graceful shutdown

Let the traffic workload finish, then press **Ctrl-C in the ARES terminal**.
ARES handles SIGINT and SIGTERM, stops its controller, drains both HTTP servers
concurrently under one five-second deadline, closes remaining connections if the
deadline expires, and joins its serving/controller workers. Unexpected failure of
either server also shuts down the other server and controller. Startup errors are
reported with a nonzero exit status; help succeeds without binding listeners.

Stop the two demo processes with Ctrl-C as well. The demo executables use normal
process termination rather than the root application's coordinated drain; stop
them after customer traffic has ended. Check that your processes release ports
8080, 8081, 8082 and 9090 before another run. No database or external service needs
cleanup. Do not include compiled binaries, logs, `.git` or editor/OS artifacts in
the source submission; retain embedded assets and browser regression fixtures.
