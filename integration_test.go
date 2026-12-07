/*
Assignment: Language Study Project - Part 3
Author: Aryaman Mehra & Mayur Valecha
Course: CSc 372
Instructor: L. McCann
TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa
Due Date: 12/07/2026

Description: Integrates actual local HTTP backends, the real weighted engine,
dashboard and root lifecycle. Bounded polling waits for observable evidence;
stage-by-stage traffic stops between transitions to isolate final-stage validation.
Language: Go 1.27.4; Go 1.20 language baseline (older toolchain execution unverified).
Ex. Packages: context, encoding/json, fmt, io, net, net/http, net/http/httptest,
os, strings, testing, time, ares/internal/engine (standard library and repository only).
Execution: go test . -v; go test -race . -run 'TestIntegration|TestApplication|TestUnexpected' -count=20
Compilation: go test -c -o /tmp/ares-integration.test .
Input: Ephemeral IPv4 HTTP servers; small synthetic checkout fixtures and actual demo asset files.
Deficiencies: Fixtures provide controlled backend responses rather than importing
package-main demo handlers. The separate executable rehearsal verifies the actual
demo/traffic processes with default rollout settings. No statistical routing claim.
*/
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"ares/internal/engine"
)

/*
Type: integrationFixture
Author: Aryaman Mehra & Mayur Valecha
Package: main
Ex. Packages: net/http.
Inheritance: None; composes the real application and HTTP client.
Purpose: Carries actual proxy/admin origins and engine ownership for end-to-end tests.
Public Constants/Variables: None.
Constructors: startIntegration.
Methods: request, command, waitState, sampleStage.
*/
type integrationFixture struct {
	app      *application // Running real application, canceled and joined by test cleanup.
	proxy    string       // Ephemeral customer origin.
	admin    string       // Ephemeral dashboard origin.
	client   *http.Client // Bounded real HTTP client, with idle resources closed by cleanup.
	requests uint64       // Sequentially issued proxy requests, used to await deferred exactly-once recording.
}

/*
Function: testApplication
Purpose: Constructs a validated real engine using held ephemeral listeners, avoiding port reservation races.
Precondition: Local loopback sockets are available; backend origins are distinct.
Postcondition: No workers start; cleanup closes held sockets even if construction/assertions fail.
Parameters: t (in/out) - reporter; stable, canary (in) - backend origins; interval, timeout (in) - stage gates; minimum (in) - sample gate.
Returns: Unstarted application and customer/admin origins.
*/
func testApplication(t *testing.T, stable, canary string, interval time.Duration, minimum uint64, timeout time.Duration) (*application, string, string) {
	t.Helper()
	proxy := testListener(t) // Held customer socket.

	/*
	   Function: proxy listener cleanup callback
	   Purpose: Closes the reserved customer listener even if subsequent setup fails.
	   Precondition: proxy is acquired.
	   Postcondition: Listener closure is idempotent after application shutdown.
	   Parameters: Captured proxy (in/out) - reserved socket.
	   Returns: None.
	*/
	t.Cleanup(func() { proxy.Close() }) // Close even when engine construction fails.
	admin := testListener(t)            // Held admin socket, guaranteed a different live port.

	/*
	   Function: admin listener cleanup callback
	   Purpose: Closes the reserved dashboard listener after any test exit.
	   Precondition: admin is acquired.
	   Postcondition: No reserved admin socket remains.
	   Parameters: Captured admin (in/out) - reserved socket.
	   Returns: None.
	*/
	t.Cleanup(func() { admin.Close() })                                                                                                  // Idempotent fallback after lifecycle cleanup.
	config := engine.NewConfig(stable, canary, proxy.Addr().String(), admin.Addr().String(), interval, minimum, 5, time.Second, timeout) // Short explicit test settings, frozen constructor unchanged.
	deployment, err := engine.New(config)                                                                                                // Real engine and validation result.
	if err != nil {
		t.Fatal(err)
	}
	return newApplication(deployment, [2]net.Listener{proxy, admin}), "http://" + proxy.Addr().String(), "http://" + admin.Addr().String()
}

/*
Function: startIntegration
Purpose: Starts a complete real application and registers cancellation/join before any requests.
Precondition: Local listeners and distinct backend origins are available.
Postcondition: Application and client resources close at test completion, including failed assertions.
Parameters: t (in/out) - reporter; stable, canary (in) - backend origins; interval, timeout (in) - stage timing; minimum (in) - evidence gate.
Returns: Running integration fixture.
*/
func startIntegration(t *testing.T, stable, canary string, interval time.Duration, minimum uint64, timeout time.Duration) *integrationFixture {
	t.Helper()
	app, proxy, admin := testApplication(t, stable, canary, interval, minimum, timeout) // Application plus reserved customer/admin origins.
	ctx, cancel := context.WithCancel(context.Background())                             // Test owns complete application cancellation.
	done := make(chan error, 1)                                                         // Joined application result.
	/*
	 Function: integrated application callback
	 Purpose: Runs the actual controller and HTTP servers.
	 Precondition: app is unstarted and listeners are held.
	 Postcondition: Shutdown result is sent after lifecycle workers are joined.
	 Parameters: Captured app (in/out), ctx (in), done (out) - lifecycle fixture.
	 Returns: None.
	*/
	go func() { done <- app.run(ctx) }()
	transport := &http.Transport{}                                                                                                             // Dedicated idle pool avoids affecting other test clients.
	fixture := &integrationFixture{app: app, proxy: proxy, admin: admin, client: &http.Client{Transport: transport, Timeout: 2 * time.Second}} // Real bounded client and mounted application.
	/*
	 Function: integration cleanup callback
	 Purpose: Cancels, joins and releases client resources after every test path.
	 Precondition: app.run has been launched exactly once.
	 Postcondition: No owned serving/controller worker or idle connection remains.
	 Parameters: Captured cancel (in), done (in), t (in/out), transport (in/out) - teardown ownership.
	 Returns: None.
	*/
	t.Cleanup(func() {
		cancel()
		if err := awaitApplication(t, done); err != nil { // Actual graceful shutdown result.
			t.Errorf("integration cleanup: %v", err)
		}
		transport.CloseIdleConnections()
	})
	return fixture
}

/*
Function: integrationBackend
Purpose: Supplies controlled real checkout responses plus the actual storefront asset bytes.
Precondition: Test runs from the module root.
Postcondition: Backend closes automatically after application cleanup.
Parameters: t (in/out) - reporter; version (in) - successful response identity; status (in) - checkout response status.
Returns: Real local HTTP backend.
*/
func integrationBackend(t *testing.T, version string, status int) *httptest.Server {
	t.Helper()
	/*
	 Function: backend fixture callback
	 Purpose: Serves versioned checkout responses and repository storefront assets over actual HTTP.
	 Precondition: version/status are immutable fixture inputs.
	 Postcondition: Exactly one complete response is written per request.
	 Parameters: response (out), request (in) - HTTP exchange; captured version/status (in) - response selection.
	 Returns: None.
	*/
	backend := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/checkout" {
			response.Header().Set("Content-Type", "application/json")
			response.WriteHeader(status)
			if status >= 500 {
				_, _ = io.WriteString(response, `{"error":"controlled checkout failure"}`)
				return
			}
			_, _ = fmt.Fprintf(response, `{"version":%q,"success":true,"total":12.5,"free_shipping":%t}`, version, version == "v2")
			return
		}
		name := map[string]string{"/": "index.html", "/style.css": "style.css", "/app.js": "app.js"}[request.URL.Path] // Exact demo asset mapping; no arbitrary file paths.
		if name == "" {
			http.NotFound(response, request)
			return
		}
		content, err := os.ReadFile("demo/web/" + name) // Actual existing storefront asset and file error.
		if err != nil {
			http.Error(response, "asset unavailable", 500)
			return
		}
		_, _ = response.Write(content)
	})) // Real stable/candidate backend, not a fake engine.
	t.Cleanup(backend.Close)
	return backend
}

/*
Method: request
Purpose: Performs and fully consumes a real bounded HTTP request.
Precondition: fixture is running; origin is a local test origin.
Postcondition: The response body closes; client/read errors fail the test.
Parameters: fixture (in/out) - application client; t (in/out) - reporter; method, origin, path (in) - request target.
Returns: HTTP status and actual response body text.
*/
func (fixture *integrationFixture) request(t *testing.T, method, origin, path string) (int, string) {
	t.Helper()
	request, err := http.NewRequest(method, origin+path, strings.NewReader(`{"product_id":"mug"}`)) // Real request and construction error.
	if err != nil {
		t.Fatal(err)
	}
	response, err := fixture.client.Do(request) // Actual response and network error.
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body) // Fully consumed payload and read error.
	if err != nil {
		t.Fatal(err)
	}
	if origin == fixture.proxy {
		fixture.requests++

		/*
		   Function: completed accounting observation callback
		   Purpose: Waits for deferred proxy accounting, which can finish just after client EOF.
		   Precondition: Only this test issues customer requests.
		   Postcondition: No engine mutation occurs.
		   Parameters: Captured fixture (in) - sequential issued count and synchronized engine.
		   Returns: Whether every issued outcome has been recorded.
		*/
		awaitCondition(t, "completed proxy accounting", func() bool {
			metrics := fixture.app.deployment.Metrics() // Coherent completed-outcome snapshot.
			return metrics.Stable().Requests()+metrics.Canary().Requests() >= fixture.requests
		})
		metrics := fixture.app.deployment.Metrics() // No background traffic exists in these fixtures.
		if metrics.Stable().Requests()+metrics.Canary().Requests() != fixture.requests {
			t.Fatal("proxy request counted more than once")
		}
	}
	return response.StatusCode, string(body)
}

/*
Method: command
Purpose: Exercises the dashboard command API with an exact expected status.
Precondition: fixture is running.
Postcondition: Actual command response body is consumed and closed.
Parameters: fixture (in/out) - client/application; t (in/out) - reporter; command (in) - API action; expected (in) - HTTP status.
Returns: Actual response text.
*/
func (fixture *integrationFixture) command(t *testing.T, command string, expected int) string {
	t.Helper()
	status, body := fixture.request(t, http.MethodPost, fixture.admin, "/api/"+command) // Actual command status and JSON body.
	if status != expected {
		t.Fatalf("%s: status=%d body=%s", command, status, body)
	}
	if expected == http.StatusConflict {
		var problem map[string]string                                                                                 // Frozen single-field error object.
		if err := json.Unmarshal([]byte(body), &problem); err != nil || len(problem) != 1 || problem["error"] == "" { // Error schema decode/validation.
			t.Fatalf("invalid conflict schema: %s (%v)", body, err)
		}
	}
	return body
}

/*
Function: awaitCondition
Purpose: Polls observable state until a bounded deadline without assumptions about dispatch speed.
Precondition: condition is nonblocking and safe for repeated calls.
Postcondition: Returns only after the condition is observed or fails the test at the deadline.
Parameters: t (in/out) - reporter; description (in) - failure context; condition (in) - synchronized observation.
Returns: None.
*/
func awaitCondition(t *testing.T, description string, condition func() bool) {
	t.Helper()
	deadline := time.NewTimer(4 * time.Second) // Overall bound for local controller/request scheduling.
	defer deadline.Stop()
	ticker := time.NewTicker(2 * time.Millisecond) // Polling cadence, never used as a correctness assumption.
	defer ticker.Stop()
	for !condition() {
		select {
		case <-deadline.C:
			t.Fatalf("timed out waiting for %s", description)
		case <-ticker.C:
		}
	}
}

/*
Method: waitState
Purpose: Waits for actual synchronized engine state while its real controller runs.
Precondition: fixture is running.
Postcondition: Requested state is observed, or the bounded wait fails.
Parameters: fixture (in/out) - real engine; t (in/out) - reporter; state (in) - expected state.
Returns: None.
*/
func (fixture *integrationFixture) waitState(t *testing.T, state string) {
	t.Helper()

	/*
	   Function: state observation callback
	   Purpose: Reads a coherent engine state shared with the dashboard.
	   Precondition: Application is running.
	   Postcondition: No engine mutation occurs.
	   Parameters: Captured fixture, state (in) - engine and expected state.
	   Returns: Whether the expected state is visible.
	*/
	awaitCondition(t, state, func() bool { return fixture.app.deployment.Status().State() == state })
}

/*
Method: sampleStage
Purpose: Supplies sufficient real current-stage candidate outcomes, with no statistical routing assertion.
Precondition: The requested rollout stage is active and checkout responses complete normally.
Postcondition: Traffic stops once the current stage has sufficient evidence; all issued client requests are joined.
Parameters: fixture (in/out) - real engine/client; t (in/out) - reporter; stage (in) - expected active stage; minimum (in) - completed evidence count.
Returns: None.
*/
func (fixture *integrationFixture) sampleStage(t *testing.T, stage int, minimum uint64) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second) // Bounded evidence acquisition; no assumption about individual random draws.
	for fixture.app.deployment.Metrics().StageCanary().Requests() < minimum {
		if time.Now().After(deadline) {
			t.Fatalf("stage %d did not receive sufficient samples", stage)
		}
		if status := fixture.app.deployment.Status(); status.Stage() != stage || status.State() != "rolling_out" { // Detect an unexpected transition rather than crediting another stage.
			t.Fatalf("unexpected state while sampling stage %d: %s stage %d", stage, status.State(), status.Stage())
		}
		code, body := fixture.request(t, http.MethodPost, fixture.proxy, "/checkout") // One real weighted customer request.
		if code != 200 || !strings.Contains(body, `"success":true`) {
			t.Fatalf("healthy checkout: %d %s", code, body)
		}
	}
}

/*
Function: TestIntegrationHealthyRollout
Purpose: Verifies actual idle routing, dashboard data/assets, all healthy stages and a separately evaluated final stage.
Precondition: Local sockets and repository assets are available.
Postcondition: Promotion occurs only after four elapsed/sample gates; API metrics and events match the real engine.
Parameters: t (in/out) - reporter.
Returns: None.
*/
func TestIntegrationHealthyRollout(t *testing.T) {
	stable := integrationBackend(t, "v1", 200)                                         // Actual healthy stable backend.
	canary := integrationBackend(t, "v2", 200)                                         // Actual healthy candidate backend.
	interval := 150 * time.Millisecond                                                 // Short explicit evaluation gate; production defaults are separately rehearsed.
	fixture := startIntegration(t, stable.URL, canary.URL, interval, 3, 3*time.Second) // Real controller and both servers.
	for index := 0; index < 12; index++ {                                              // Deterministic 0% candidate routing samples.
		code, body := fixture.request(t, http.MethodPost, fixture.proxy, "/checkout") // Customer response.
		if code != 200 || !strings.Contains(body, `"version":"v1"`) {
			t.Fatalf("idle routing: %d %s", code, body)
		}
	}

	/*
	   Function: initial count observation callback
	   Purpose: Observes completed initial stable-only requests.
	   Precondition: Twelve customer requests have completed.
	   Postcondition: No engine mutation occurs.
	   Parameters: Captured fixture (in) - real engine.
	   Returns: Whether all initial requests have been recorded.
	*/
	awaitCondition(t, "initial completed metrics", func() bool { return fixture.app.deployment.Metrics().Stable().Requests() == 12 })
	if fixture.app.deployment.Metrics().Canary().Requests() != 0 {
		t.Fatal("idle reached candidate")
	}
	statusCode, statusBody := fixture.request(t, http.MethodGet, fixture.admin, "/api/status") // Actual dashboard state JSON.
	if statusCode != 200 || !strings.Contains(statusBody, `"state":"idle"`) || !strings.Contains(statusBody, `"stable_weight":100`) {
		t.Fatalf("dashboard state: %d %s", statusCode, statusBody)
	}
	for _, origin := range []string{fixture.proxy, fixture.admin} { // Actual storefront and embedded dashboard asset origins.
		for _, path := range []string{"/", "/style.css", "/app.js"} { // All documented static assets.
			code, body := fixture.request(t, http.MethodGet, origin, path) // Real asset response.
			if code != 200 || len(body) == 0 {
				t.Fatalf("asset %s%s: %d", origin, path, code)
			}
		}
	}
	fixture.command(t, "rollback", 409)
	started := fixture.command(t, "deploy", 200) // API initiates the first rollout stage.
	if !strings.Contains(started, `"canary_weight":10`) || !strings.Contains(started, `"stage":1`) {
		t.Fatalf("deploy response: %s", started)
	}
	fixture.command(t, "deploy", 409)
	fixture.command(t, "reset", 409)
	for stage := 1; stage <= 3; stage++ { // Each preceding stage receives evidence before waiting without customer traffic.
		fixture.sampleStage(t, stage, 3)

		/*
		   Function: stage observation callback
		   Purpose: Observes the next stage without generating new customer samples.
		   Precondition: The current stage has sufficient completed samples.
		   Postcondition: No proxy traffic or engine mutation occurs.
		   Parameters: Captured fixture, stage (in) - engine and current stage.
		   Returns: Whether the next stage is active.
		*/
		awaitCondition(t, fmt.Sprintf("stage %d", stage+1), func() bool { return fixture.app.deployment.Status().Stage() == stage+1 })
		if weight := fixture.app.deployment.Status().CanaryWeight(); weight != []int{10, 25, 50, 100}[stage] { // Exact frozen weight of the observed next stage.
			t.Fatalf("stage %d weight = %d", stage+1, weight)
		}
	}
	finalEntered := time.Now()                                                                                      // Observation time at the 100% stage with no final-stage customer traffic yet.
	if status := fixture.app.deployment.Status(); status.State() != "rolling_out" || status.CanaryWeight() != 100 { // Final stage must not be immediately promoted.
		t.Fatalf("100%% stage skipped: %#v", status)
	}
	// Wait beyond an evaluation interval with no samples; elapsed time alone cannot promote.
	timer := time.NewTimer(2 * interval) // Controlled evidence-free interval, not a dispatch timing assumption.
	<-timer.C
	if status := fixture.app.deployment.Status(); status.State() != "rolling_out" || fixture.app.deployment.Metrics().StageCanary().Requests() != 0 { // No producer is running during this gate.
		t.Fatalf("final stage promoted without evidence: %#v", status)
	}
	fixture.sampleStage(t, 4, 3)
	fixture.waitState(t, "promoted")
	if time.Since(finalEntered) < interval {
		t.Fatal("final evaluation interval skipped")
	}
	for index := 0; index < 8; index++ { // Deterministic 100% candidate routing after promotion.
		code, body := fixture.request(t, http.MethodPost, fixture.proxy, "/checkout") // Complete promoted response.
		if code != 200 || !strings.Contains(body, `"version":"v2"`) {
			t.Fatalf("promoted routing: %d %s", code, body)
		}
	}
	events := fixture.app.deployment.Events() // Actual transition history, preserved across polling.
	if len(events) != 5 {
		t.Fatalf("expected start, three advances and promotion: %v", events)
	}
	for index := 1; index < len(events); index++ { // Every successful stage must satisfy its own elapsed gate.
		if elapsed := events[index].Timestamp().Sub(events[index-1].Timestamp()); elapsed < interval { // Measured transition spacing.
			t.Fatalf("stage elapsed %s below %s", elapsed, interval)
		}
	}
	for _, path := range []string{"/api/metrics", "/api/events"} { // Both dashboard snapshots must reflect actual engine state.
		code, body := fixture.request(t, http.MethodGet, fixture.admin, path) // Live dashboard JSON.
		var expected []byte                                                   // JSON produced by the real engine's frozen marshalers.
		if path == "/api/events" {
			expected, _ = json.Marshal(fixture.app.deployment.Events())
		} else {
			expected, _ = json.Marshal(fixture.app.deployment.Metrics())
		}
		// RPS is clock-dependent; assert stable/canary counters separately rather than requiring two snapshots to be atomic.
		if code != 200 || !json.Valid([]byte(body)) {
			t.Fatalf("API %s: %d %s", path, code, body)
		}
		if path == "/api/events" && strings.TrimSpace(body) != string(expected) {
			t.Fatalf("events mismatch: %s vs %s", body, expected)
		}
		if path == "/api/metrics" {
			var metrics map[string]json.RawMessage // Wire object for independently decoded backend measurements.
			if err := json.Unmarshal([]byte(body), &metrics); err != nil {
				t.Fatal(err)
			} // Decode error.
			for _, backend := range []string{"stable", "canary"} { // Compare exact counters/rates/averages from the same quiescent engine.
				var actual map[string]float64 // Backend JSON fields.
				if err := json.Unmarshal(metrics[backend], &actual); err != nil {
					t.Fatal(err)
				} // Backend payload error.
				snapshot := fixture.app.deployment.Metrics().Stable() // Stable comparison, replaced for candidate identity.
				if backend == "canary" {
					snapshot = fixture.app.deployment.Metrics().Canary()
				}
				if uint64(actual["requests"]) != snapshot.Requests() || actual["errors"] != 0 || actual["error_rate"] != 0 || actual["avg_latency_ms"] <= 0 {
					t.Fatalf("metrics mismatch: %s", body)
				}
			}
		}
	}
	fixture.command(t, "rollback", 200)
	if fixture.app.deployment.Status().State() != "rolled_back" {
		t.Fatal("manual rollback failed")
	}
	fixture.command(t, "rollback", 409)
	fixture.command(t, "reset", 200)
	if status := fixture.app.deployment.Status(); status.State() != "idle" || status.StableWeight() != 100 || status.Stage() != 0 { // Coherent state after reset.
		t.Fatalf("reset state: %#v", status)
	}
	metrics := fixture.app.deployment.Metrics() // Reset epoch must clear all counters and RPS.
	if metrics.Stable().Requests() != 0 || metrics.Canary().Requests() != 0 || metrics.StageCanary().Requests() != 0 || metrics.RequestsPerSecond() != 0 || len(fixture.app.deployment.Events()) != 1 {
		t.Fatalf("reset did not clear measurements: %#v", metrics)
	}
}

/*
Function: TestIntegrationRollback
Purpose: Exercises faulty HTTP responses and unavailable candidate transport errors, automatic rollback and stable-only future routing.
Precondition: Local sockets are available.
Postcondition: Cumulative candidate failures remain after rollback; new requests exclusively reach stable.
Parameters: t (in/out) - reporter.
Returns: None.
*/
func TestIntegrationRollback(t *testing.T) {
	for _, unavailable := range []bool{false, true} { // Actual 500 responses versus connection-refused transport failures.
		stable := integrationBackend(t, "v1", 200)    // Healthy real stable backend.
		candidate := integrationBackend(t, "v2", 500) // Deterministically faulty candidate, closed for unavailable case.
		if unavailable {
			candidate.Close()
		}
		fixture := startIntegration(t, stable.URL, candidate.URL, 150*time.Millisecond, 3, 3*time.Second) // Actual weighted engine/controller.
		fixture.command(t, "deploy", 200)
		deadline := time.Now().Add(3 * time.Second) // Bound random candidate sampling without asserting ratios.
		for fixture.app.deployment.Metrics().Canary().Requests() < 3 && fixture.app.deployment.Status().State() == "rolling_out" {
			if time.Now().After(deadline) {
				t.Fatal("automatic rollback did not occur")
			}
			code, _ := fixture.request(t, http.MethodPost, fixture.proxy, "/checkout") // Real response: stable200, candidate500 or unavailable502.
			if code != 200 && ((!unavailable && code != 500) || (unavailable && code != 502)) {
				t.Fatalf("unexpected proxy status %d", code)
			}
		}
		fixture.waitState(t, "rolled_back")
		metrics := fixture.app.deployment.Metrics() // Retained actual outcomes after rollback.
		if metrics.Canary().Requests() < 3 || metrics.Canary().Errors() != metrics.Canary().Requests() || metrics.Canary().ErrorRate() != 100 || !strings.Contains(fixture.app.deployment.Status().Reason(), "exceeds threshold") {
			t.Fatalf("rollback classification: %#v, %s", metrics, fixture.app.deployment.Status().Reason())
		}
		candidateCount := metrics.Canary().Requests() // No in-flight producers remain before stable-only verification.
		for index := 0; index < 20; index++ {         // Future requests must deterministically select stable.
			code, body := fixture.request(t, http.MethodPost, fixture.proxy, "/checkout") // Actual post-rollback response.
			if code != 200 || !strings.Contains(body, `"version":"v1"`) {
				t.Fatalf("post rollback: %d %s", code, body)
			}
		}
		if fixture.app.deployment.Metrics().Canary().Requests() != candidateCount {
			t.Fatal("post-rollback candidate request")
		}
	}
}

/*
Function: TestIntegrationInsufficientEvidence
Purpose: Verifies elapsed evaluation alone cannot promote and missing samples eventually trigger a stage-timeout rollback.
Precondition: Real application can bind ephemeral listeners.
Postcondition: No proxy requests are generated, and rollback cites insufficient evidence.
Parameters: t (in/out) - reporter.
Returns: None.
*/
func TestIntegrationInsufficientEvidence(t *testing.T) {
	fixture := startIntegration(t, "http://stable.example", "http://candidate.example", 40*time.Millisecond, 50, 200*time.Millisecond) // No backend DNS occurs because no customer traffic is issued.
	fixture.command(t, "deploy", 200)
	fixture.waitState(t, "rolled_back")
	events := fixture.app.deployment.Events() // Actual start/rollback history proves no promotion and no early timeout.
	if len(events) != 2 || events[1].Timestamp().Sub(events[0].Timestamp()) < 200*time.Millisecond {
		t.Fatalf("premature or unexpected transitions: %v", events)
	}
	if !strings.Contains(fixture.app.deployment.Status().Reason(), "insufficient evidence") || fixture.app.deployment.Metrics().Canary().Requests() != 0 {
		t.Fatal("missing-evidence rollback incorrect")
	}
}
