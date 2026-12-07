/*
Assignment: Language Study Project - Part 3
Author: Aryaman Mehra & Mayur Valecha
Course: CSc 372
Instructor: L. McCann
TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa
Due Date: 12/07/2026

Description: Tests actual standard-library HTTP forwarding against two local servers, deterministic weighted routing and single accounting of real HTTP and transport failures.
Language: Go 1.27.4; Go 1.20 language baseline (older toolchain execution unverified).
Ex. Packages: context, errors, io, math/rand, net/http, net/http/httptest, strconv, strings, sync, sync/atomic, testing, testing/iotest, time (standard library only).
Execution: go test ./internal/engine -v; library, no standalone executable.
Compilation: go test -c ./internal/engine
Input: Deterministic fixtures and local httptest servers; no external network.
Deficiencies: Intermediate weight tests compare deterministic draws, not statistical reliability claims. Streaming and upgrades are outside MVP. Root/dashboard integration remains deferred.
*/
package engine

import (
	"context"
	"errors"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/iotest"
	"time"
)

/*
Function: backendFixture
Purpose: Starts one real local backend responding with a chosen identity and actual status.
Precondition: None.
Postcondition: Local test server owns its listener.
Parameters: identity (in) - response body/header marker.

	status (in) - HTTP response code.

Returns: Running httptest server; caller must close it.
*/
func backendFixture(identity string, status int) *httptest.Server {
	// Callback inputs are the downstream writer (out) and backend request (in);
	// it emits the selected real backend identity without touching engine state.
	return httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("X-Backend", identity)
		writer.WriteHeader(status)
		_, _ = io.WriteString(writer, identity)
	}))
}

/*
Function: proxyFixture
Purpose: Creates an engine targeting two independently listening backend fixtures.
Precondition: Servers are running.
Postcondition: Backend identities are fixed.
Parameters: t (in/out) - reporter.

	stable (in) - original stable server.
	canary (in) - original candidate server.

Returns: Validated engine.
*/
func proxyFixture(t *testing.T, stable, canary *httptest.Server) *Engine {
	t.Helper()
	config := testConfig() // Explicit baseline settings with isolated dynamic backend ports.
	config.stableURL, config.canaryURL = stable.URL, canary.URL
	return mustEngine(t, config)
}

/*
Function: TestProxyForwarding
Purpose: Verifies real POST method, escaped path, query, body, upstream status and response headers.
Precondition: None.
Postcondition: Test reports failures and cleans up local resources.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestProxyForwarding(t *testing.T) {
	received := make(chan string, 1) // Backend observation delivered without concurrent test reporter calls.
	/*
		Function: test callback
		Purpose: Backend callback captures the exact forwarded request and responds with HTTP 201.
		Precondition: Enclosing test owns live fixtures; shared state is accessed through synchronization.
		Postcondition: Only the documented fixtures or engine API are affected.
		Parameters: writer (out) - real backend response; request (in) - forwarded customer input; captured fixtures (in/out) - observations and gates.
		Returns: None.
	*/
	stable := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body) // Actual forwarded bytes and read failure.
		if err != nil {
			received <- "body read failed"
		} else {
			received <- request.Method + " " + request.URL.EscapedPath() + "?" + request.URL.RawQuery + " " + string(body) + " " + request.Header.Get("X-Test")
		}
		writer.Header().Set("X-Upstream", "preserved")
		writer.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(writer, "actual response")
	})) // Independent original stable backend.
	defer stable.Close()
	canary := backendFixture("canary", http.StatusOK) // Independent candidate, unused at initial zero weight.
	defer canary.Close()
	engine := proxyFixture(t, stable, canary)                                                                            // Idle real forwarding engine.
	request := httptest.NewRequest(http.MethodPost, "http://ares.local/a%2Fb?x=one&x=two", strings.NewReader("payload")) // Customer POST with escaped path and repeated query keys.
	request.Header.Set("X-Test", "forwarded")
	response := httptest.NewRecorder() // Actual downstream output captured for assertions.
	engine.ServeHTTP(response, request)
	if response.Code != http.StatusCreated || response.Body.String() != "actual response" || response.Header().Get("X-Upstream") != "preserved" {
		t.Fatalf("response: %d %q %v", response.Code, response.Body.String(), response.Header())
	}
	if actual := <-received; actual != "POST /a%2Fb?x=one&x=two payload forwarded" { // Actual method/path/query/body/header observation from the backend.
		t.Errorf("backend observed %q", actual)
	} // Actual backend observation.
	if engine.Metrics().Stable().Requests() != 1 || engine.Metrics().Canary().Requests() != 0 {
		t.Fatal("forwarded request not counted exactly once for stable")
	}
}

/*
Function: TestProxyRoutingWeights
Purpose: Uses a seeded source and deterministic draw counts to verify exact endpoints and intermediate routing.
Precondition: None.
Postcondition: Test reports failures and cleans up local resources.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestProxyRoutingWeights(t *testing.T) {
	stable := backendFixture("stable", http.StatusOK) // Real original stable server.
	defer stable.Close()
	canary := backendFixture("canary", http.StatusOK) // Real original candidate server.
	defer canary.Close()
	engine := proxyFixture(t, stable, canary)          // Mutable private routing setup is guarded by the same production lock.
	for _, weight := range []int{0, 10, 25, 50, 100} { // Unused index and intended candidate percentage.
		engine.mutex.Lock()
		engine.canaryWeight = weight
		engine.random = rand.New(rand.NewSource(372))
		engine.mutex.Unlock()
		expectedRandom := rand.New(rand.NewSource(372)) // Independent oracle for exact seeded draw sequence.
		var actualCanary int                            // Observed candidate responses, never a probabilistic assertion.
		var expectedCanary int                          // Deterministically expected candidate draws.
		for index := 0; index < 100; index++ {          // Request number in this routing sample.
			response := httptest.NewRecorder() // Real proxy response with upstream backend identity.
			engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
			if response.Body.String() == "canary" {
				actualCanary++
			}
			if weight == 100 || (weight > 0 && expectedRandom.Intn(100) < weight) {
				expectedCanary++
			}
		}
		if actualCanary != expectedCanary {
			t.Errorf("weight %d: canary=%d expected=%d", weight, actualCanary, expectedCanary)
		}
	}
	if engine.Metrics().Stable().Requests()+engine.Metrics().Canary().Requests() != 500 {
		t.Fatal("routing outcomes were lost or duplicated")
	}
}

/*
Function: TestProxyResponseAccounting
Purpose: Preserves real 2xx/4xx/5xx statuses and counts only 5xx as deployment failures.
Precondition: None.
Postcondition: Test reports failures and cleans up local resources.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestProxyResponseAccounting(t *testing.T) {
	for _, status := range []int{200, 400, 404, 500, 503} { // Unused index and actual upstream status.
		stable := backendFixture("stable", status) // Real backend producing the status under test.
		canary := backendFixture("canary", 200)    // Independent unused backend.
		engine := proxyFixture(t, stable, canary)  // Isolated outcome counters.
		response := httptest.NewRecorder()         // Actual downstream output.
		engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
		metrics := engine.Metrics().Stable() // Detached completed stable outcome.
		if response.Code != status || metrics.Requests() != 1 || (metrics.Errors() == 1) != (status >= 500) {
			t.Errorf("status %d: response=%d metrics=%v", status, response.Code, metrics)
		}
		stable.Close()
		canary.Close()
	}
}

/*
Function: TestProxyUnavailableAndTimeout
Purpose: Verifies actual 502/504 failures and single accounting without assuming dispatch before a short deadline.
Precondition: None.
Postcondition: Test reports failures and cleans up local resources.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestProxyUnavailableAndTimeout(t *testing.T) {
	unavailable := backendFixture("closed", 200) // Obtain an actual local listener address before closing it.
	unavailable.Close()
	canary := backendFixture("canary", 200) // Live independent candidate server.
	defer canary.Close()
	engine := proxyFixture(t, unavailable, canary) // Engine targeting a genuinely unavailable stable origin.
	response := httptest.NewRecorder()             // Actual transport failure output.
	engine.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/checkout", strings.NewReader("payload")))
	if response.Code != 502 || engine.Metrics().Stable().Requests() != 1 || engine.Metrics().Stable().Errors() != 1 {
		t.Fatalf("unavailable backend: %d %v", response.Code, engine.Metrics())
	}
	/*
		Function: test callback
		Purpose: Slow-backend callback waits for real deadline cancellation instead of sleeping.
		Precondition: Enclosing test owns live fixtures; shared state is accessed through synchronization.
		Postcondition: Only the documented fixtures or engine API are affected.
		Parameters: writer (out) - real backend response; request (in) - forwarded customer input; captured fixtures (in/out) - observations and gates.
		Returns: None.
	*/
	slow := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = io.Copy(io.Discard, request.Body)
		<-request.Context().Done()
	})) // Real backend that cannot finish before the configured request deadline.
	defer slow.Close()
	config := testConfig() // Small bounded timeout used only for this deadline test.
	config.stableURL, config.canaryURL = slow.URL, canary.URL
	config.backendTimeout = 25 * time.Millisecond
	engine = mustEngine(t, config)
	response = httptest.NewRecorder()
	engine.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/checkout", strings.NewReader("payload")))
	// Expiration during dialing is also a valid timeout; dispatch and replay are tested separately.
	if response.Code != 504 || engine.Metrics().Stable().Requests() != 1 || engine.Metrics().Stable().Errors() != 1 {
		t.Fatalf("deadline: status=%d metrics=%v", response.Code, engine.Metrics())
	}
}

/*
Function: waitSignal
Purpose: Bounds waits for actual backend entry or proxy completion.
Precondition: Signal is eventually sent or closed.
Postcondition: Failure is reported if the event exceeds the bounded wait.
Parameters: t (in/out) - test reporter.

	signal (in) - event channel.

Returns: None.
*/
func waitSignal(t *testing.T, signal <-chan struct{}) {
	t.Helper()
	select {
	case <-signal:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for HTTP test event")
	}
}

/*
Function: TestProxyResetWithInFlight
Purpose: Proves reset is callable during backend I/O and late pre-reset completions cannot repopulate counters.
Precondition: None.
Postcondition: Test reports failures and cleans up local resources.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestProxyResetWithInFlight(t *testing.T) {
	entered := make(chan struct{}, 1) // First backend request entry notification.
	release := make(chan struct{}, 1) // Explicit completion gate, closed during cleanup if assertions fail.
	var calls atomic.Int64            // Makes only the first backend request wait.
	/*
		Function: test callback
		Purpose: Backend callback gates the first real response, allowing Reset while network I/O is pending.
		Precondition: Enclosing test owns live fixtures; shared state is accessed through synchronization.
		Postcondition: Only the documented fixtures or engine API are affected.
		Parameters: writer (out) - real backend response; request (in) - forwarded customer input; captured fixtures (in/out) - observations and gates.
		Returns: None.
	*/
	stable := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if calls.Add(1) == 1 {
			entered <- struct{}{}
			<-release
		}
		_, _ = io.WriteString(writer, "stable")
	})) // Real blocked original stable backend.
	defer stable.Close()
	defer close(release)
	canary := backendFixture("canary", 200) // Independent candidate identity.
	defer canary.Close()
	engine := proxyFixture(t, stable, canary) // Idle engine with a request about to become stale across reset.
	done := make(chan struct{})               // Confirms deferred request accounting has finished.
	/*
		Function: test callback
		Purpose: Request callback performs real forwarding while the test commands the same engine.
		Precondition: Enclosing test owns live fixtures; shared state is accessed through synchronization.
		Postcondition: Only the documented fixtures or engine API are affected.
		Parameters: Captured engine (in/out) - synchronized API; test reporter and completion channels (in/out) - bounded test coordination.
		Returns: None.
	*/
	go func() {
		engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		close(done)
	}()
	waitSignal(t, entered)
	resetDone := make(chan struct{}) // Bounded command completion check, proving no I/O-held mutex.
	/*
		Function: test callback
		Purpose: Command callback resets the engine while stable is still blocked.
		Precondition: Enclosing test owns live fixtures; shared state is accessed through synchronization.
		Postcondition: Only the documented fixtures or engine API are affected.
		Parameters: Captured engine (in/out) - synchronized API; test reporter and completion channels (in/out) - bounded test coordination.
		Returns: None.
	*/
	go func() {
		if err := engine.Reset(); err != nil { // Actual reset command result; only permitted states may succeed.
			t.Error(err)
		}
		close(resetDone)
	}() // Actual reset rejection if any.
	waitSignal(t, resetDone)
	release <- struct{}{}
	waitSignal(t, done)
	if engine.Metrics().Stable().Requests() != 0 || engine.Metrics().RequestsPerSecond() != 0 || engine.Status().Generation() != 1 {
		t.Fatal("old reset request repopulated measurements")
	}
	engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	if engine.Metrics().Stable().Requests() != 1 {
		t.Fatal("new reset-epoch request missing")
	}
}

/*
Function: TestProxyLateStageCompletion
Purpose: Keeps a real candidate request pending across stage advancement and excludes it from the next stage.
Precondition: None.
Postcondition: Test reports failures and cleans up local resources.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestProxyLateStageCompletion(t *testing.T) {
	entered := make(chan struct{}, 1) // Candidate selection has reached its actual backend.
	release := make(chan struct{}, 1) // Controls completion after a deterministic stage change.
	/*
		Function: test callback
		Purpose: Backend callback blocks a selected candidate until the test advances the stage.
		Precondition: Enclosing test owns live fixtures; shared state is accessed through synchronization.
		Postcondition: Only the documented fixtures or engine API are affected.
		Parameters: writer (out) - real backend response; request (in) - forwarded customer input; captured fixtures (in/out) - observations and gates.
		Returns: None.
	*/
	canary := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		entered <- struct{}{}
		<-release
		_, _ = io.WriteString(writer, "canary")
	})) // Real slow candidate.
	defer canary.Close()
	defer close(release)
	stable := backendFixture("stable", 200) // Independent original stable identity.
	defer stable.Close()
	engine := proxyFixture(t, stable, canary)     // Engine configured for the two real backend listeners.
	if err := engine.StartRollout(); err != nil { // Actual start command result checked against the expected transition.
		t.Fatal(err)
	} // Actual initial stage command.
	engine.mutex.Lock()
	engine.canaryWeight = 100
	engine.mutex.Unlock()
	done := make(chan struct{}) // Request completion and final accounting notification.
	/*
		Function: test callback
		Purpose: Request callback captures stage one through production routing, then waits on the backend.
		Precondition: Enclosing test owns live fixtures; shared state is accessed through synchronization.
		Postcondition: Only the documented fixtures or engine API are affected.
		Parameters: Captured engine (in/out) - synchronized API; test reporter and completion channels (in/out) - bounded test coordination.
		Returns: None.
	*/
	go func() {
		engine.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		close(done)
	}()
	waitSignal(t, entered)
	feedStage(engine, 50, 0)
	engine.evaluate(stageDue(engine))
	if engine.Status().Stage() != 2 {
		t.Fatal("stage did not advance with request in flight")
	}
	release <- struct{}{}
	waitSignal(t, done)
	metrics := engine.Metrics() // Actual late outcome included cumulatively but excluded from stage two.
	if metrics.Canary().Requests() != 51 || metrics.StageCanary().Requests() != 0 {
		t.Fatalf("late outcome attribution: %v", metrics)
	}
	if err := engine.Rollback(); err != nil { // Actual rollback command result checked against the expected transition.
		t.Fatal(err)
	} // Manual rollback must retain completed candidate totals.
	response := httptest.NewRecorder() // Post-rollback customer response from original stable.
	engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Body.String() != "stable" || engine.Metrics().Canary().Requests() != 51 {
		t.Fatal("rollback did not preserve original backend identities")
	}
}

/*
Function: TestProxyRealRolloutOutcomes
Purpose: Uses only real HTTP outcomes for healthy promotion and faulty rollback with deterministic stage evaluation.
Precondition: None.
Postcondition: Test reports failures and cleans up local resources.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestProxyRealRolloutOutcomes(t *testing.T) {
	for _, faulty := range []bool{false, true} { // Unused index and real candidate failure scenario.
		stable := backendFixture("stable", 200) // Original stable remains healthy and running.
		status := 200                           // Candidate actually returns success or HTTP 500.
		if faulty {
			status = 500
		}
		canary := backendFixture("canary", status) // Independent real backend with disclosed test failure status.
		engine := proxyFixture(t, stable, canary)  // Concrete engine; no synthetic record calls in this test.
		engine.config.minimumSamples = 3
		engine.random = rand.New(rand.NewSource(372))
		if err := engine.StartRollout(); err != nil { // Actual start command result checked against the expected transition.
			t.Fatal(err)
		} // Actual engine command.
		var forwarded uint64                                                              // Actual completed HTTP calls offered to the proxy.
		for stage := 1; stage <= 4 && engine.Status().State() == "rolling_out"; stage++ { // Each stage gathers actual random candidate traffic.
			for attempt := 0; attempt < 1000 && engine.Metrics().StageCanary().Requests() < 3; attempt++ { // Bounded deterministic traffic sample.
				response := httptest.NewRecorder() // Actual response; no invented success or metrics.
				engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/checkout", nil))
				forwarded++
			}
			if engine.Metrics().StageCanary().Requests() < 3 {
				t.Fatal("seeded traffic failed to gather stage evidence")
			}
			engine.evaluate(stageDue(engine))
		}
		metrics := engine.Metrics() // Real measured counts, not predefined benchmark expectations.
		if metrics.Stable().Requests()+metrics.Canary().Requests() != forwarded || metrics.Stable().Errors() != 0 {
			t.Fatalf("real outcome accounting: %v", metrics)
		}
		if faulty {
			if engine.Status().State() != "rolled_back" || metrics.Canary().Errors() != metrics.Canary().Requests() {
				t.Fatal("actual candidate failures did not trigger rollback")
			}
			response := httptest.NewRecorder() // Future request must reach original stable after rollback.
			engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
			if response.Body.String() != "stable" {
				t.Fatal("post-rollback request missed stable")
			}
		} else if engine.Status().State() != "promoted" || metrics.Canary().Requests() < 12 {
			t.Fatal("real healthy evidence did not validate all four stages")
		}
		stable.Close()
		canary.Close()
	}
}

/*
Function: TestProxyConcurrentRequests
Purpose: Verifies exact outcome counts for concurrent real traffic and detached snapshots.
Precondition: None.
Postcondition: All workers finish and local servers are closed.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestProxyConcurrentRequests(t *testing.T) {
	stable := backendFixture("stable", 200) // Original backend with successful real responses.
	defer stable.Close()
	canary := backendFixture("canary", 500) // Candidate with actual HTTP failures.
	defer canary.Close()
	engine := proxyFixture(t, stable, canary)     // Shared concrete engine for all HTTP workers.
	if err := engine.StartRollout(); err != nil { // Unexpected initial transition failure.
		t.Fatal(err)
	}
	engine.mutex.Lock()
	engine.canaryWeight = 50
	engine.mutex.Unlock()
	var workers sync.WaitGroup              // Joins a bounded set of real forwarding workers.
	for worker := 0; worker < 8; worker++ { // Worker number; no private state is shared without synchronization.
		workers.Add(1)
		/*
		   Function: concurrent HTTP worker callback
		   Purpose: Sends real requests and reads metrics concurrently.
		   Precondition: Both test backends are running.
		   Postcondition: Worker joins after twenty completed calls.
		   Parameters: Captured engine and workers (in/out); t (in/out) - reporter.
		   Returns: None.
		*/
		go func() {
			defer workers.Done()
			for request := 0; request < 20; request++ { // Completed request index for this worker.
				response := httptest.NewRecorder() // Actual backend output, local to this request.
				engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
				if response.Code != 200 && response.Code != 500 {
					t.Errorf("unexpected status %d", response.Code)
				}
				_ = engine.Metrics()
			}
		}()
	}
	workers.Wait()
	metrics := engine.Metrics() // Final coherent actual outcome totals.
	if metrics.Stable().Requests()+metrics.Canary().Requests() != 160 || metrics.Stable().Errors() != 0 || metrics.Canary().Errors() != metrics.Canary().Requests() || metrics.StageCanary().Requests() != metrics.Canary().Requests() {
		t.Fatalf("concurrent HTTP counts: %v", metrics)
	}
}

/*
Function: TestProxyTruncatedResponse
Purpose: Counts an actual upstream body-read failure once even after success headers were sent.
Precondition: None.
Postcondition: Backend, proxy listener and client resources are closed.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestProxyTruncatedResponse(t *testing.T) {
	/*
	   Function: truncated backend callback
	   Purpose: Sends fewer actual bytes than its declared Content-Length.
	   Precondition: Local test server owns writer.
	   Postcondition: The connection closes with an incomplete HTTP body.
	   Parameters: writer (out) - real backend response; request (in) - customer request.
	   Returns: None.
	*/
	stable := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(writer, "short")
	})) // Local backend injecting an actual HTTP framing failure.
	defer stable.Close()
	canary := backendFixture("canary", 200) // Independent candidate, unused in idle.
	defer canary.Close()
	engine := proxyFixture(t, stable, canary) // Real handler under a server context so ReverseProxy aborts incomplete responses.
	proxy := httptest.NewServer(engine)       // Actual downstream connection observes an aborted response.
	defer proxy.Close()
	client := proxy.Client() // Local HTTP client for the real proxy listener.
	client.Timeout = time.Second
	response, err := client.Get(proxy.URL) // Real response or transport failure caused by the abort.
	if err == nil {
		_, readError := io.ReadAll(response.Body) // Discarded partial body and expected framing failure.
		response.Body.Close()
		if readError == nil {
			t.Fatal("truncated upstream unexpectedly delivered a complete body")
		}
	}
	/*
	   Function: completed abort predicate
	   Purpose: Waits for deferred accounting after the downstream connection aborts.
	   Precondition: The proxy has handled the truncated response.
	   Postcondition: No state changes.
	   Parameters: Captured engine (in/out) - synchronized snapshot source.
	   Returns: Whether the failed request has completed accounting.
	*/
	waitUntil(t, func() bool { return engine.Metrics().Stable().Requests() == 1 })
	if engine.Metrics().Stable().Errors() != 1 {
		t.Fatal("upstream body failure was not counted exactly once")
	}
}

/*
Type: roundTripFixture
Author: Aryaman Mehra & Mayur Valecha
Package: engine
Ex. Packages: net/http.
Inheritance: None (Go); implements http.RoundTripper through a function adapter.
Purpose: Controls pre-dispatch cancellation deterministically without altering production transports.
Public Constants/Variables: None; this is a private function type with no fields.
Constructors: None; tests convert their documented callback to this type.
Methods: RoundTrip.
*/
type roundTripFixture func(*http.Request) (*http.Response, error)

/*
Method: RoundTrip
Purpose: Runs the test-controlled forwarding operation.
Precondition: fixture is non-nil.
Postcondition: Only the callback's documented fixtures are affected.
Parameters: fixture (in) - test callback; request (in) - outbound request and deadline.
Returns: Callback response and error unchanged.
*/
func (fixture roundTripFixture) RoundTrip(request *http.Request) (*http.Response, error) {
	return fixture(request)
}

/*
Function: TestProxyTimeoutBeforeDispatch
Purpose: Verifies a configured deadline can expire before any backend dispatch and still count once as a 504 error.
Precondition: None.
Postcondition: No network operation is issued by the controlled transport.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestProxyTimeoutBeforeDispatch(t *testing.T) {
	config := testConfig() // Explicit settings with a short deadline and no listener requirements.
	config.backendTimeout = 25 * time.Millisecond
	engine := mustEngine(t, config) // Engine whose transport is controlled only by this unit test.
	/*
		Function: pre-dispatch timeout callback
		Purpose: Models waiting for a connection until the actual request deadline expires.
		Precondition: Request carries the engine's deadline.
		Postcondition: No backend is contacted or response fabricated.
		Parameters: request (in) - outbound deadline-bearing request.
		Returns: Nil response and the actual context deadline error.
	*/
	engine.proxies[0].Transport = roundTripFixture(func(request *http.Request) (*http.Response, error) {
		<-request.Context().Done()
		return nil, request.Context().Err()
	})
	response := httptest.NewRecorder() // Actual error response written by the engine.
	engine.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/checkout", strings.NewReader("payload")))
	if response.Code != 504 || engine.Metrics().Stable().Requests() != 1 || engine.Metrics().Stable().Errors() != 1 {
		t.Fatalf("pre-dispatch deadline: status=%d metrics=%v", response.Code, engine.Metrics())
	}
}

/*
Function: TestProxyPostNoReplay
Purpose: Proves a fully received POST is not replayed after its real backend connection closes before response headers.
Precondition: None.
Postcondition: Gated request and local backend resources finish within bounded waits.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestProxyPostNoReplay(t *testing.T) {
	entered := make(chan struct{}, 1) // Signals that the backend consumed the POST body.
	release := make(chan struct{}, 1) // Allows the test to close the connection only after confirmed dispatch.
	var calls atomic.Int64            // Actual backend dispatch count, independent of timing before arrival.
	/*
		Function: dispatched POST failure callback
		Purpose: Consumes a real POST, announces dispatch and then closes its connection without a response.
		Precondition: The local HTTP/1 test server supports hijacking.
		Postcondition: The genuine connection failure reaches the proxy transport.
		Parameters: writer (in/out) - hijackable connection owner; request (in) - actual POST; captured gates and calls (in/out) - test coordination; t (in/out) - reporter.
		Returns: None.
	*/
	stable := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = io.Copy(io.Discard, request.Body)
		calls.Add(1)
		entered <- struct{}{}
		<-release
		connection, _, err := writer.(http.Hijacker).Hijack() // Backend connection, unused buffered reader/writer and hijack failure.
		if err != nil {
			t.Error(err)
			return
		}
		connection.Close()
	})) // Real backend with a synchronized connection failure after POST receipt.
	defer stable.Close()
	defer close(release)
	canary := backendFixture("canary", 200) // Independent, unused candidate.
	defer canary.Close()
	engine := proxyFixture(t, stable, canary) // Idle engine forwarding the POST once to stable.
	response := httptest.NewRecorder()        // Read only after the completion channel establishes synchronization.
	done := make(chan struct{})               // Signals completion of forwarding and deferred accounting.
	/*
		Function: no-replay request callback
		Purpose: Sends one real POST while the test synchronizes backend receipt and failure.
		Precondition: Backends and engine are initialized.
		Postcondition: Closes done only after outcome accounting finishes.
		Parameters: Captured engine and response (in/out) - forwarding and output; done (out) - completion notification.
		Returns: None.
	*/
	go func() {
		engine.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/checkout", strings.NewReader("payload")))
		close(done)
	}()
	waitSignal(t, entered)
	release <- struct{}{}
	waitSignal(t, done)
	if calls.Load() != 1 || response.Code != 502 || engine.Metrics().Stable().Requests() != 1 || engine.Metrics().Stable().Errors() != 1 {
		t.Fatalf("POST replay/accounting: calls=%d status=%d metrics=%v", calls.Load(), response.Code, engine.Metrics())
	}
}

/*
Function: TestProxyTruncatedResponseDirect
Purpose: Regresses incomplete upstream bodies during direct ServeHTTP calls without a server context.
Precondition: None.
Postcondition: Headers remain 200 while the incomplete outcome counts once as an error.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestProxyTruncatedResponseDirect(t *testing.T) {
	/*
		Function: direct truncated backend callback
		Purpose: Sends five bytes while declaring a one-hundred-byte body.
		Precondition: Local test server owns the response writer.
		Postcondition: Closing the response produces an actual unexpected EOF.
		Parameters: writer (out) - real response; request (in) - forwarded input.
		Returns: None.
	*/
	stable := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(writer, "short")
	})) // Real upstream framing failure, rather than a simulated metric.
	defer stable.Close()
	canary := backendFixture("canary", 200) // Independent candidate, unused at zero weight.
	defer canary.Close()
	engine := proxyFixture(t, stable, canary) // Engine invoked without http.ServerContextKey.
	response := httptest.NewRecorder()        // Captures already-sent status and actual partial bytes.
	engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != 200 || response.Body.String() != "short" || engine.Metrics().Stable().Requests() != 1 || engine.Metrics().Stable().Errors() != 1 {
		t.Fatalf("direct truncated body: status=%d body=%q metrics=%v", response.Code, response.Body.String(), engine.Metrics())
	}
}

/*
Function: TestProxyCompleteResponseBody
Purpose: Verifies a complete multi-read upstream body and normal EOF remain successful.
Precondition: None.
Postcondition: The full original payload is forwarded and counted once without errors.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestProxyCompleteResponseBody(t *testing.T) {
	payload := strings.Repeat("data", 20*1024) // Finite body larger than the proxy's normal copy buffer.
	/*
		Function: complete backend callback
		Purpose: Delivers the actual full payload with an accurate declared length.
		Precondition: Payload is immutable for the server lifetime.
		Postcondition: Normal EOF follows all advertised bytes.
		Parameters: writer (out) - real response; request (in) - forwarded input; captured payload (in) - source bytes.
		Returns: None.
	*/
	stable := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		_, _ = io.WriteString(writer, payload)
	})) // Real successful response with multiple body reads.
	defer stable.Close()
	canary := backendFixture("canary", 200) // Independent original candidate.
	defer canary.Close()
	engine := proxyFixture(t, stable, canary) // Idle real forwarding engine.
	response := httptest.NewRecorder()        // Actual forwarded complete response.
	engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != 200 || response.Body.String() != payload || engine.Metrics().Stable().Requests() != 1 || engine.Metrics().Stable().Errors() != 0 {
		t.Fatalf("complete body: status=%d bytes=%d metrics=%v", response.Code, response.Body.Len(), engine.Metrics())
	}
}

/*
Function: TestProxyDeadlineAfterHeaders
Purpose: Verifies the configured backend deadline classifies a body-read timeout after actual response headers without replacing their status.
Precondition: None.
Postcondition: The actual partial 200 response remains intact; one failed outcome is recorded.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestProxyDeadlineAfterHeaders(t *testing.T) {
	/*
		Function: stalled response-body callback
		Purpose: Flushes response headers and a prefix, then waits for the real proxy deadline to cancel the request.
		Precondition: The local HTTP test writer supports flushing.
		Postcondition: The unfinished response is interrupted by context cancellation, without sleeping.
		Parameters: writer (out) - real partial response; request (in) - backend context carrying connection cancellation.
		Returns: None.
	*/
	stable := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(writer, "prefix")
		writer.(http.Flusher).Flush()
		<-request.Context().Done()
	})) // Actual backend that sends headers and then cannot complete its body.
	defer stable.Close()
	canary := backendFixture("canary", 200) // Independent unused candidate.
	defer canary.Close()
	engine := proxyFixture(t, stable, canary) // Uses the specified default three-second deadline, not a narrow dispatch-timing assumption.
	response := httptest.NewRecorder()        // Observes the status already committed before the body times out.
	engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil))
	if response.Code != 200 || response.Body.String() != "prefix" || engine.Metrics().Stable().Requests() != 1 || engine.Metrics().Stable().Errors() != 1 {
		t.Fatalf("post-header deadline: status=%d body=%q metrics=%v", response.Code, response.Body.String(), engine.Metrics())
	}
}

/*
Function: TestProxyClientCancellationBeforeHeaders
Purpose: Verifies explicit caller cancellation after confirmed dispatch remains a transport failure with existing 502 classification.
Precondition: None.
Postcondition: One failed outcome is recorded and both backend/request goroutines finish.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestProxyClientCancellationBeforeHeaders(t *testing.T) {
	entered := make(chan struct{}) // Announces actual backend dispatch before cancellation.
	/*
		Function: canceled backend callback
		Purpose: Receives a real request but sends no headers before the caller cancels.
		Precondition: Exactly one request is sent by this test.
		Postcondition: Returns when the upstream connection is canceled.
		Parameters: writer (out) - unused response; request (in) - canceled backend context; captured entered (out) - arrival notification.
		Returns: None.
	*/
	stable := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		close(entered)
		<-request.Context().Done()
	})) // Actual backend waiting for caller-driven cancellation.
	defer stable.Close()
	canary := backendFixture("canary", 200) // Independent unused candidate.
	defer canary.Close()
	engine := proxyFixture(t, stable, canary)               // Real forwarding and failure-classification implementation.
	ctx, cancel := context.WithCancel(context.Background()) // Caller-owned cancellation, distinct from the engine deadline.
	defer cancel()
	response := httptest.NewRecorder() // Read only after the handler completion notification.
	done := make(chan struct{})        // Synchronizes response inspection with deferred accounting.
	/*
		Function: cancelable request callback
		Purpose: Forwards until explicit caller cancellation terminates the backend request.
		Precondition: Live backend and caller context exist.
		Postcondition: Closes done after forwarding and accounting complete.
		Parameters: Captured engine and response (in/out) - forwarding/output; ctx (in) - caller lifecycle; done (out) - completion signal.
		Returns: None.
	*/
	go func() {
		engine.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/", nil).WithContext(ctx))
		close(done)
	}()
	waitSignal(t, entered)
	cancel()
	waitSignal(t, done)
	if response.Code != 502 || engine.Metrics().Stable().Requests() != 1 || engine.Metrics().Stable().Errors() != 1 {
		t.Fatalf("caller cancellation: status=%d metrics=%v", response.Code, engine.Metrics())
	}
}

/*
Function: TestProxyClientCancellationAfterHeaders
Purpose: Verifies a real downstream client canceling a partial response records one transport failure without replacing committed headers.
Precondition: None.
Postcondition: Backend and proxy finish after cancellation; real client resources are closed.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestProxyClientCancellationAfterHeaders(t *testing.T) {
	/*
		Function: partial response callback
		Purpose: Sends a flushed finite response prefix and waits for downstream cancellation to propagate.
		Precondition: The local test server supports HTTP flushing.
		Postcondition: Cancellation interrupts the pending body read at the proxy.
		Parameters: writer (out) - real response prefix; request (in) - backend lifecycle context.
		Returns: None.
	*/
	stable := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		_, _ = io.WriteString(writer, "prefix")
		writer.(http.Flusher).Flush()
		<-request.Context().Done()
	})) // Chunked response allows the real client to observe headers/prefix before cancellation.
	defer stable.Close()
	canary := backendFixture("canary", 200) // Independent unused candidate.
	defer canary.Close()
	engine := proxyFixture(t, stable, canary) // Actual proxy handler, including body observation and deferred accounting.
	proxy := httptest.NewServer(engine)       // Real downstream HTTP connection and server context.
	defer proxy.Close()
	ctx, cancel := context.WithCancel(context.Background()) // Caller cancellation released during cleanup or after prefix receipt.
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, proxy.URL, nil) // Real client request and constructor failure.
	if err != nil {
		t.Fatal(err)
	}
	client := proxy.Client() // Bounded real downstream client.
	client.Timeout = 5 * time.Second
	response, err := client.Do(request) // Actual upstream-derived headers or transport failure.
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	prefix := make([]byte, len("prefix"))                         // Bytes proving body forwarding started before caller cancellation.
	if _, err := io.ReadFull(response.Body, prefix); err != nil { // Actual prefix read failure.
		t.Fatal(err)
	}
	if response.StatusCode != 200 || string(prefix) != "prefix" {
		t.Fatalf("unexpected response before cancel: status=%d prefix=%q", response.StatusCode, prefix)
	}
	cancel()
	_, err = io.ReadAll(response.Body)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("client read after cancellation: %v", err)
	}
	/*
		Function: canceled outcome predicate
		Purpose: Waits for actual server-side accounting after the client connection aborts.
		Precondition: Client cancellation was issued after receiving the response prefix.
		Postcondition: No state changes.
		Parameters: Captured engine (in/out) - synchronized snapshot source.
		Returns: Whether the one canceled request has completed accounting.
	*/
	waitUntil(t, func() bool { return engine.Metrics().Stable().Requests() == 1 })
	if engine.Metrics().Stable().Errors() != 1 {
		t.Fatal("client cancellation was not counted once as a transport failure")
	}
}

/*
Type: closeTrackingBody
Author: Aryaman Mehra & Mayur Valecha
Package: engine
Ex. Packages: io.
Inheritance: None (Go); implements io.ReadCloser by composing an io.Reader.
Purpose: Verifies body observation preserves underlying Close calls and errors.
Public Constants/Variables: None; all fields are private.
Constructors: None; TestObservedBodyReadAndClose creates explicit fixtures.
Methods: Read, Close.
*/
type closeTrackingBody struct {
	reader     io.Reader // Actual deterministic complete or error-producing byte stream.
	closeCalls int       // Number of Close calls delegated by the production wrapper.
	closeError error     // Original close result that must not be swallowed or replaced.
}

/*
Method: Read
Purpose: Supplies the fixture's actual byte stream and read result unchanged.
Precondition: body.reader is non-nil.
Postcondition: Only the underlying reader position may change.
Parameters: body (in/out) - fixture reader; buffer (out) - byte destination.
Returns: Underlying byte count and error.
*/
func (body *closeTrackingBody) Read(buffer []byte) (int, error) {
	return body.reader.Read(buffer)
}

/*
Method: Close
Purpose: Records closure and returns the original configured close error.
Precondition: None.
Postcondition: closeCalls increases once per invocation.
Parameters: body (in/out) - closure-count fixture.
Returns: Configured close error unchanged.
*/
func (body *closeTrackingBody) Close() error {
	body.closeCalls++
	return body.closeError
}

/*
Function: TestObservedBodyReadAndClose
Purpose: Checks normal EOF versus unexpected EOF and proves Close delegation preserves its exact result.
Precondition: None.
Postcondition: Each original fixture is closed once; read results and bytes are preserved.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestObservedBodyReadAndClose(t *testing.T) {
	for _, failure := range []error{nil, io.ErrUnexpectedEOF} { // Unused position and terminal stream failure, with nil representing normal EOF.
		var reader io.Reader = strings.NewReader("payload") // Original bytes delivered before the terminal stream result.
		if failure != nil {
			reader = io.MultiReader(reader, iotest.ErrReader(failure))
		}
		closeError := errors.New("original close error")                       // Distinct original error whose identity must be preserved.
		original := &closeTrackingBody{reader: reader, closeError: closeError} // Instrumented underlying resource, independent of production accounting.
		outcome := &outcomeWriter{writer: httptest.NewRecorder()}              // Handler-local observation destination.
		body := &observedBody{body: original, outcome: outcome}                // Production read/close wrapper under test.
		payload, err := io.ReadAll(body)                                       // Actual bytes and terminal read result from the observed stream.
		if string(payload) != "payload" || err != failure || outcome.failed != (failure != nil) {
			t.Fatalf("read behavior: payload=%q error=%v failed=%v", payload, err, outcome.failed)
		}
		if err := body.Close(); err != closeError || original.closeCalls != 1 { // Delegated close error and original invocation count.
			t.Fatalf("close behavior: error=%v calls=%d", err, original.closeCalls)
		}
	}
}
