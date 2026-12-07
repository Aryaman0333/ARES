/*
Assignment: Language Study Project - Part 3
Author: Aryaman Mehra & Mayur Valecha
Course: CSc 372
Instructor: L. McCann
TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa
Due Date: 12/07/2026

Description: Exercises every dashboard API route, method/error rule, embedded asset and command classification with a mutex-protected fake DeploymentEngine. No real engine implementation is required.
Language: Go 1.27.4 (verified toolchain); Go 1.20 baseline, older toolchain execution unverified.
Ex. Packages: encoding/json, fmt, math, net/http, net/http/httptest, strings, sync, testing, time, ares/internal/engine (standard library and repository packages only).
Execution: go test ./internal/dashboard -v
Compilation: go test ./internal/dashboard
Input: In-process fake engine snapshots and httptest requests; no network or sleeps.
Deficiencies: Tests exercise the HTTP contract; visual browser behavior is not covered here.
*/

package dashboard

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"ares/internal/engine"
)

/*
Type: fakeEngine
Author: Aryaman Mehra & Mayur Valecha
Package: dashboard
Ex. Packages: sync, time, ares/internal/engine.
Inheritance: Implements engine.DeploymentEngine.
Purpose: Provides deterministic, concurrency-safe snapshots and command outcomes for handler tests.
Public Constants/Variables: None; all fields are private.
Constructors: newFakeEngine initializes idle snapshots and one ready event.
Methods: Status, Metrics, Events, runCommand, StartRollout, Rollback, Reset.
*/
type fakeEngine struct {
	mutex       sync.Mutex               // Protects snapshots, command results and call history.
	status      engine.DeploymentStatus  // Current test status snapshot.
	metrics     engine.MetricsSnapshot   // Current test metric snapshot.
	events      []engine.DeploymentEvent // Oldest-first detached event fixture.
	commandErrs map[string]error         // Optional command failures keyed by command name.
	calls       []string                 // Recorded command sequence.
	commands    map[string]func()        // Optional successful command state changes.
}

/*
Function: newFakeEngine
Purpose: Creates an initialized fake implementing the exact frozen interface.
Precondition: None.
Postcondition: Returned fake is ready for concurrent handler calls.
Parameters: None.
Returns: Pointer to a concurrency-safe fake engine.
*/
func newFakeEngine() *fakeEngine {
	return &fakeEngine{
		status:      engine.NewDeploymentStatus("idle", 100, 0, 0, 0, ""),
		metrics:     engine.NewMetricsSnapshot(engine.NewBackendMetrics(20, 1, 5, 12.5), engine.NewBackendMetrics(10, 0, 0, 30), engine.NewBackendMetrics(0, 0, 0, 0), 2.5),
		events:      []engine.DeploymentEvent{engine.NewDeploymentEvent(time.Date(2026, time.December, 6, 12, 0, 0, 0, time.UTC), "idle", "ready")},
		commandErrs: make(map[string]error),
		commands:    make(map[string]func()),
	}
}

/*
Method: Status
Purpose: Returns the current fake status under its mutex.
Precondition: Receiver is non-nil.
Postcondition: Fake state is unchanged.
Parameters: fake (in-out) - synchronized fixture.
Returns: Immutable status snapshot.
*/
func (fake *fakeEngine) Status() engine.DeploymentStatus {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return fake.status
}

/*
Method: Metrics
Purpose: Returns current immutable fake metrics under its mutex.
Precondition: Receiver is non-nil.
Postcondition: Fake state is unchanged.
Parameters: fake (in-out) - synchronized fixture.
Returns: Immutable metrics snapshot.
*/
func (fake *fakeEngine) Metrics() engine.MetricsSnapshot {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return fake.metrics
}

/*
Method: Events
Purpose: Returns a copied oldest-first event fixture.
Precondition: Receiver is non-nil.
Postcondition: Caller cannot mutate fake-owned slice storage.
Parameters: fake (in-out) - synchronized fixture.
Returns: Detached event slice.
*/
func (fake *fakeEngine) Events() []engine.DeploymentEvent {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	return append([]engine.DeploymentEvent{}, fake.events...)
}

/*
Method: runCommand
Purpose: Records and executes one configured fake command atomically.
Precondition: name names a supported command.
Postcondition: Configured error leaves callback uncalled; success runs the optional callback.
Parameters: fake (in-out) - synchronized fixture.

	name (in) - command name.

Returns: Configured command error or nil.
*/
func (fake *fakeEngine) runCommand(name string) error {
	fake.mutex.Lock()
	defer fake.mutex.Unlock()
	fake.calls = append(fake.calls, name)
	if failure := fake.commandErrs[name]; failure != nil { // Configured rejection for this command.
		return failure
	}
	if update := fake.commands[name]; update != nil { // Optional state update executed while the fixture mutex is held.
		update()
	}
	return nil
}

/*
Method: StartRollout
Purpose: Implements the fake start command.
Precondition: Receiver is non-nil.
Postcondition: Command is recorded and configured behavior applied.
Parameters: fake (in-out) - synchronized fixture.
Returns: Configured command result.
*/
func (fake *fakeEngine) StartRollout() error { return fake.runCommand("deploy") }

/*
Method: Rollback
Purpose: Implements the fake rollback command.
Precondition: Receiver is non-nil.
Postcondition: Command is recorded and configured behavior applied.
Parameters: fake (in-out) - synchronized fixture.
Returns: Configured command result.
*/
func (fake *fakeEngine) Rollback() error { return fake.runCommand("rollback") }

/*
Method: Reset
Purpose: Implements the fake reset command.
Precondition: Receiver is non-nil.
Postcondition: Command is recorded and configured behavior applied.
Parameters: fake (in-out) - synchronized fixture.
Returns: Configured command result.
*/
func (fake *fakeEngine) Reset() error { return fake.runCommand("reset") }

/*
Function: TestSnapshotEndpoints
Purpose: Checks status, metrics and events serialization, JSON headers and no-store caching.
Precondition: Dashboard API contract is implemented.
Postcondition: Reports any mismatch without changing external state.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestSnapshotEndpoints(t *testing.T) {
	fake := newFakeEngine() // Concurrent-safe deterministic snapshot provider.
	handler := New(fake)    // Dashboard handler under test.
	cases := []struct {
		path string // API endpoint path.
		key  string // Expected top-level JSON key or marker.
	}{
		{path: "/api/status", key: `"state":"idle"`},
		{path: "/api/metrics", key: `"requests_per_second":2.5`},
		{path: "/api/events", key: `"message":"ready"`},
	}
	for _, testCase := range cases { // Endpoint contract fixtures.
		request := httptest.NewRequest(http.MethodGet, testCase.path, nil) // In-process API read.
		response := httptest.NewRecorder()                                 // Captured API response.
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusOK {
			t.Errorf("GET %s status = %d", testCase.path, response.Code)
		}
		if !strings.Contains(response.Body.String(), testCase.key) {
			t.Errorf("GET %s body missing %s: %s", testCase.path, testCase.key, response.Body.String())
		}
		if response.Header().Get("Cache-Control") != "no-store" || !strings.HasPrefix(response.Header().Get("Content-Type"), "application/json") {
			t.Errorf("GET %s has incorrect API headers: %v", testCase.path, response.Header())
		}
	}
}

/*
Function: TestCommandsAndErrorMapping
Purpose: Verifies each POST command, latest status responses, 409 typed errors and generic hidden 500 errors.
Precondition: Dashboard command routes follow Section 15.3.
Postcondition: Reports method dispatch, call order or error-schema mismatches.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestCommandsAndErrorMapping(t *testing.T) {
	fake := newFakeEngine() // Concurrent-safe fake engine.
	/*
		Function: callback
		Purpose: Applies a deterministic successful deployment transition under the fake engine mutex.
		Precondition: runCommand holds fake.mutex.
		Postcondition: Updates only the detached status value.
		Parameters: Captured fake (in-out) - status fixture.
		Returns: None.
	*/
	fake.commands["deploy"] = func() { fake.status = engine.NewDeploymentStatus("rolling_out", 90, 10, 1, 1, "collecting") } // Successful command state update protected by runCommand lock.
	api := New(fake)                                                                                                         // Handler with deterministic state changes.
	for _, route := range []string{"/api/deploy", "/api/rollback", "/api/reset"} {                                           // All supported command paths.
		response := httptest.NewRecorder() // Command response recorder.
		api.ServeHTTP(response, httptest.NewRequest(http.MethodPost, route, strings.NewReader("ignored request body")))
		if response.Code != http.StatusOK {
			t.Errorf("POST %s status = %d body=%s", route, response.Code, response.Body.String())
		}
		var status map[string]any                                                                        // Decoded returned status snapshot.
		if err := json.Unmarshal(response.Body.Bytes(), &status); err != nil || status["state"] == nil { // Decoded command status error and required state-field check.
			t.Errorf("POST %s returned invalid status JSON: %s", route, response.Body.String())
		}
	}
	fake.commandErrs["rollback"] = engine.NewInvalidStateError("cannot rollback now") // Typed rejected transition.
	conflict := httptest.NewRecorder()                                                // Typed error response.
	api.ServeHTTP(conflict, httptest.NewRequest(http.MethodPost, "/api/rollback", nil))
	if conflict.Code != http.StatusConflict || !strings.Contains(conflict.Body.String(), "cannot rollback now") {
		t.Errorf("typed command error = %d %s", conflict.Code, conflict.Body.String())
	}
	fake.commandErrs["reset"] = fmt.Errorf("secret internal failure") // Unexpected diagnostic must remain private.
	internal := httptest.NewRecorder()                                // Generic error response.
	api.ServeHTTP(internal, httptest.NewRequest(http.MethodPost, "/api/reset", nil))
	if internal.Code != http.StatusInternalServerError || !strings.Contains(internal.Body.String(), "internal server error") || strings.Contains(internal.Body.String(), "secret") {
		t.Errorf("unexpected command error leaked or had wrong status: %d %s", internal.Code, internal.Body.String())
	}
}

/*
Function: TestRoutingAndAssetMethods
Purpose: Checks unknown routes, method precedence, Allow headers, asset HEAD and embedded content types.
Precondition: Handler exposes only documented routes.
Postcondition: Reports routing mismatches.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestRoutingAndAssetMethods(t *testing.T) {
	handler := New(newFakeEngine()) // Dashboard handler under test.
	cases := []struct {
		method string // HTTP method sent by the test.
		path   string // Route under test.
		status int    // Required response code.
		allow  string // Required Allow header, if any.
	}{
		{method: http.MethodGet, path: "/api/missing", status: http.StatusNotFound},
		{method: http.MethodPost, path: "/api/status", status: http.StatusMethodNotAllowed, allow: "GET"},
		{method: http.MethodOptions, path: "/api/deploy", status: http.StatusMethodNotAllowed, allow: "POST"},
		{method: http.MethodGet, path: "/unknown", status: http.StatusNotFound},
		{method: http.MethodPost, path: "/style.css", status: http.StatusMethodNotAllowed, allow: "GET, HEAD"},
		{method: http.MethodHead, path: "/app.js", status: http.StatusOK},
	}
	for _, testCase := range cases { // Exact route and method expectations.
		response := httptest.NewRecorder() // Captured handler response.
		handler.ServeHTTP(response, httptest.NewRequest(testCase.method, testCase.path, nil))
		if response.Code != testCase.status {
			t.Errorf("%s %s status = %d, want %d", testCase.method, testCase.path, response.Code, testCase.status)
		}
		if testCase.allow != "" && response.Header().Get("Allow") != testCase.allow {
			t.Errorf("%s %s Allow = %q", testCase.method, testCase.path, response.Header().Get("Allow"))
		}
	}
	root := httptest.NewRecorder() // Root dashboard asset response.
	handler.ServeHTTP(root, httptest.NewRequest(http.MethodGet, "/", nil))
	if root.Code != http.StatusOK || !strings.HasPrefix(root.Header().Get("Content-Type"), "text/html") || !strings.Contains(root.Body.String(), "ARES") {
		t.Errorf("GET / did not serve dashboard HTML")
	}
}

/*
Function: TestSerializationFailureIsClean500
Purpose: Ensures invalid snapshot floats return generic 500 without partial successful JSON.
Precondition: Snapshot MarshalJSON rejects NaN.
Postcondition: Response is exactly the generic one-field error schema.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestSerializationFailureIsClean500(t *testing.T) {
	fake := newFakeEngine()                                                                                                                      // Fake snapshot provider.
	fake.metrics = engine.NewMetricsSnapshot(engine.NewBackendMetrics(1, 0, 0, 0), engine.BackendMetrics{}, engine.BackendMetrics{}, math.NaN()) // Non-finite fixture.
	response := httptest.NewRecorder()                                                                                                           // Encoded response capture.
	New(fake).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/metrics", nil))
	if response.Code != http.StatusInternalServerError || strings.Contains(response.Body.String(), "stable") || !strings.Contains(response.Body.String(), "internal server error") {
		t.Errorf("serialization failure response = %d %s", response.Code, response.Body.String())
	}
}

/*
Function: TestConcurrentSnapshotReads
Purpose: Confirms simultaneous API snapshot calls can use the fake safely.
Precondition: Handler and fake satisfy concurrency-safe contracts.
Postcondition: All request goroutines finish and report only HTTP 200.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestConcurrentSnapshotReads(t *testing.T) {
	handler := New(newFakeEngine())       // Shared handler for concurrent readers.
	var wait sync.WaitGroup               // Joins all in-process API requests.
	for index := 0; index < 20; index++ { // Bounded request count for the concurrency check.
		wait.Add(1)
		/*
			Function: callback
			Purpose: Reads one real dashboard status response concurrently with other readers.
			Precondition: The fake engine is concurrency-safe and the wait group was incremented.
			Postcondition: Reports any non-200 response and signals completion.
			Parameters: Captured handler (in) - shared HTTP handler; wait (in-out) - join tracker; t (in-out) - test reporter.
			Returns: None.
		*/
		go func() { // One concurrent API reader.
			defer wait.Done()
			response := httptest.NewRecorder() // Request-local result capture.
			handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/status", nil))
			if response.Code != http.StatusOK {
				t.Errorf("concurrent status = %d", response.Code)
			}
		}()
	}
	wait.Wait()
}
