/*
Assignment: Language Study Project - Part 3
Author: Aryaman Mehra & Mayur Valecha
Course: CSc 372
Instructor: L. McCann
TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa
Due Date: 12/07/2026

Description: Tests local-origin and flag validation, response classification, bounded cancellation, real checkout payloads and concurrent synchronized statistics with httptest servers.
Language: Go 1.27.4 (verified toolchain); Go 1.20 baseline, older toolchain execution unverified.
Ex. Packages: context, io, net/http, net/http/httptest, net/url, strings, sync, testing, testing/iotest, time (standard library and repository packages only).
Execution: go test ./cmd/traffic -v
Compilation: go test ./cmd/traffic
Input: Deterministic local HTTP test handlers; no external targets.
Deficiencies: Timing assertions are bounded and use cancellation, not a fixed long sleep.
*/

package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"testing/iotest"
	"time"
)

/*
Function: TestTrafficConfigValidation
Purpose: Accepts loopback origins and rejects invalid origins, external targets and nonpositive workload settings.
Precondition: None.
Postcondition: Does not send traffic or mutate external state.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestTrafficConfigValidation(t *testing.T) {
	validTargets := []string{"http://127.0.0.1:8080", "http://127.0.0.1/", "http://[::1]:9000", "http://localhost"} // Permitted local origins.
	for _, target := range validTargets {                                                                           // Each valid local origin parses without network access.
		if _, err := validateTrafficConfig(target, 1, time.Second, time.Millisecond); err != nil { // Discarded settings and unexpected local-origin rejection.
			t.Errorf("valid target %q rejected: %v", target, err)
		}
	}
	invalidTargets := []string{"https://127.0.0.1", "http://example.com", "http://localhost/store", "http://localhost/?q=1", "http://user@localhost", "http://127.0.0.1:70000", "not-a-url"} // Unsupported scheme, nonlocal or non-origin inputs.
	for _, target := range invalidTargets {                                                                                                                                                  // Each unsafe input must fail before requests are created.
		if _, err := validateTrafficConfig(target, 1, time.Second, time.Millisecond); err == nil { // Discarded settings and required invalid-origin rejection.
			t.Errorf("invalid target %q accepted", target)
		}
	}
	// testCase holds one invalid workload; the unused position is irrelevant.
	for _, testCase := range []struct {
		users    int           // Candidate concurrency.
		duration time.Duration // Candidate total duration.
		interval time.Duration // Candidate per-user spacing.
	}{
		{users: 0, duration: time.Second, interval: time.Millisecond},
		{users: 1, duration: 0, interval: time.Millisecond},
		{users: 1, duration: time.Second, interval: 0},
	} { // Every workload count and duration must be positive.
		if _, err := validateTrafficConfig("http://127.0.0.1:8080", testCase.users, testCase.duration, testCase.interval); err == nil { // Discarded settings and expected workload validation error.
			t.Errorf("invalid workload accepted: %+v", testCase)
		}
	}
}

/*
Function: TestOutcomeClassificationAndRates
Purpose: Separates successful, HTTP 5xx, other HTTP and transport failures in actual counters.
Precondition: Each record call represents a real request outcome.
Postcondition: Snapshot totals and error percentage match recorded outcomes.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestOutcomeClassificationAndRates(t *testing.T) {
	stats := newTrafficStats() // Empty concurrent counter set.
	stats.record(http.StatusOK, nil, 10*time.Millisecond)
	stats.record(http.StatusInternalServerError, nil, 20*time.Millisecond)
	stats.record(http.StatusBadRequest, nil, 30*time.Millisecond)
	stats.record(0, io.ErrUnexpectedEOF, 40*time.Millisecond)
	snapshot := stats.snapshot() // Immutable measured counters.
	if snapshot.attempts != 4 || snapshot.completed != 3 || snapshot.successes != 1 || snapshot.serverErrors != 1 || snapshot.otherHTTPErrors != 1 || snapshot.transportErrors != 1 {
		t.Errorf("outcome counters = %+v", snapshot)
	}
	if snapshot.failureCount() != 3 || snapshot.errorRate() != 75 || snapshot.avgLatency() != 25*time.Millisecond {
		t.Errorf("derived metrics failures=%d rate=%v latency=%v", snapshot.failureCount(), snapshot.errorRate(), snapshot.avgLatency())
	}
	if (statsSnapshot{}).errorRate() != 0 || (statsSnapshot{}).avgLatency() != 0 {
		t.Error("zero-attempt snapshot did not return zero values")
	}
}

/*
Function: TestWorkersSendRealRequestsAndStopOnCancellation
Purpose: Runs multiple synthetic users against httptest, verifies the agreed request body, then cancels and joins them.
Precondition: Local httptest server is running.
Postcondition: Every worker terminates and actual response counters are recorded.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestWorkersSendRealRequestsAndStopOnCancellation(t *testing.T) {
	var requestCount int      // Counts actual requests received by the test server.
	var countMutex sync.Mutex // Protects requestCount across HTTP handler goroutines.
	/*
		Function: callback
		Purpose: Validates actual worker POST payloads and records arrivals under the test mutex.
		Precondition: Local test server owns the response writer.
		Postcondition: Valid requests increment synchronized requestCount and return HTTP 200.
		Parameters: response (out) - HTTP response; request (in) - current request; captured configuration/fixtures (in-out) - route-specific state.
		Returns: None.
	*/
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) { // Real in-process checkout server.
		body, err := io.ReadAll(request.Body) // Actual request body from a worker.
		if err != nil || request.Method != http.MethodPost || request.URL.Path != "/checkout" || string(body) != checkoutPayload {
			http.Error(response, "invalid request", http.StatusBadRequest)
			return
		}
		countMutex.Lock()
		requestCount++
		countMutex.Unlock()
		response.WriteHeader(http.StatusOK)
	}))
	defer server.Close()
	settings, err := validateTrafficConfig(server.URL, 4, time.Second, 5*time.Millisecond) // Four bounded local workers.
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background()) // Explicit cancellation exercised below.
	client := &http.Client{Timeout: requestTimeout}         // Same reusable deadline client as the CLI.
	result := make(chan *trafficStats, 1)                   // Receives fully joined worker summary.
	/*
		Function: callback
		Purpose: Runs the real worker pool and sends its joined statistics to the test.
		Precondition: The local test backend is running.
		Postcondition: Publishes results only after all workers terminate.
		Parameters: Captured ctx, client and settings (in) - workload inputs; result (out) - completed statistics.
		Returns: None.
	*/
	go func() { result <- runTraffic(ctx, client, settings, io.Discard) }() // Run actual worker pool without periodic test output.
	deadline := time.After(300 * time.Millisecond)                          // Bounded observation window for requests to begin.
	for {
		countMutex.Lock()
		observed := requestCount // Snapshot test-server request count under lock.
		countMutex.Unlock()
		if observed >= 4 {
			break
		}
		select {
		case <-deadline:
			cancel()
			t.Fatal("workers did not send requests before timeout")
		case <-time.After(5 * time.Millisecond):
		}
	}
	cancel()
	select {
	case stats := <-result: // runTraffic returns only after all workers stop.
		if stats.snapshot().attempts == 0 || stats.snapshot().successes == 0 {
			t.Errorf("worker summary has no successful real requests: %+v", stats.snapshot())
		}
	case <-time.After(time.Second):
		t.Fatal("workers did not stop after context cancellation")
	}
}

/*
Function: TestClientDoesNotFollowExternalRedirect
Purpose: Ensures a local HTTP response cannot make the synthetic client issue a second request to an external website.
Precondition: The configured request target is a local httptest server.
Postcondition: Redirect is counted as a non-2xx HTTP result and remains the only server request.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestClientDoesNotFollowExternalRedirect(t *testing.T) {
	var requests int // Number of requests received by the local redirect fixture.
	/*
		Function: callback
		Purpose: Returns one local redirect that the client must not follow.
		Precondition: The test issues one synchronous measured request.
		Postcondition: Records the fixture arrival and writes HTTP 302.
		Parameters: response (out) - HTTP response; request (in) - current request; captured configuration/fixtures (in-out) - route-specific state.
		Returns: None.
	*/
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) { // Local redirect response fixture.
		requests++
		response.Header().Set("Location", "https://example.com/")
		response.WriteHeader(http.StatusFound)
	}))
	defer server.Close()
	settings, err := validateTrafficConfig(server.URL, 1, time.Second, time.Millisecond) // Valid local target.
	if err != nil {
		t.Fatal(err)
	}
	stats := newTrafficStats()                                                    // Actual redirect result counter.
	client := &http.Client{Timeout: requestTimeout, CheckRedirect: stopRedirects} // Must surface redirect instead of following it.
	measureRequest(context.Background(), client, settings.target, stats)
	result := stats.snapshot() // Detached final response classification.
	if requests != 1 || result.otherHTTPErrors != 1 || result.attempts != 1 {
		t.Errorf("redirect result local_requests=%d counters=%+v", requests, result)
	}
}

/*
Function: TestConcurrentStatistics
Purpose: Records many simultaneous outcomes and verifies no updates are lost.
Precondition: Stats recorder serializes its counter updates.
Postcondition: Snapshot contains exactly the total recorded requests.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestConcurrentStatistics(t *testing.T) {
	stats := newTrafficStats()              // Shared synchronized counters.
	var workers sync.WaitGroup              // Joins all update goroutines.
	for worker := 0; worker < 8; worker++ { // Eight independent counter writers.
		workers.Add(1)
		/*
			Function: callback
			Purpose: Records a bounded group of synchronized counter fixtures.
			Precondition: Wait-group ownership was assigned before launch.
			Postcondition: Records exactly one hundred outcomes and signals completion.
			Parameters: Captured stats (in-out) - shared synchronized counters; workers (in-out) - join tracker.
			Returns: None.
		*/
		go func() { // One concurrent update group.
			defer workers.Done()
			for count := 0; count < 100; count++ { // One hundred actual recorded fixtures per writer.
				stats.record(http.StatusOK, nil, time.Millisecond)
			}
		}()
	}
	workers.Wait()
	result := stats.snapshot() // Final synchronized counter copy.
	if result.attempts != 800 || result.successes != 800 || result.errorRate() != 0 {
		t.Errorf("concurrent stats = %+v", result)
	}
}

/*
Function: TestTrafficFrozenOriginRestrictions
Purpose: Regresses every invalid origin admitted by the audit and enforces the exact frozen host and origin syntax.
Precondition: None.
Postcondition: Invalid inputs fail before any network operation; valid literal origins remain accepted.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestTrafficFrozenOriginRestrictions(t *testing.T) {
	invalid := []string{ // Audited and equivalent origin violations, including empty delimiters.
		"http://127.42.5.8:8080", "http://localhost:", "http://localhost/?", "http://localhost/#",
		"http://localhost./", "http://[::ffff:127.0.0.1]", "http://localhost/#fragment",
		"http://localhost/?q=1", "http://localhost/%2f", "http://localhost:0", "http://localhost:65536",
		"http://localhost:invalid", "http://user@localhost", "http://localhost/prefix", "https://localhost",
		"http://::1:8080", "http://[127.0.0.1]:8080",
	}
	for _, target := range invalid { // Unused position and rejected origin text.
		if _, err := validateTrafficConfig(target, 1, time.Second, time.Millisecond); err == nil { // Discarded settings and required invalid-origin rejection. // Discarded settings and required validation failure.
			t.Errorf("accepted invalid frozen origin %q", target)
		}
	}
	for _, target := range []string{"http://localhost", "http://LOCALHOST:80/", "http://127.0.0.1:65535", "http://[::1]:8080/"} { // Unused position and permitted literal origin.
		if _, err := validateTrafficConfig(target, 1, time.Second, time.Millisecond); err != nil { // Discarded settings and unexpected local-origin rejection. // Discarded settings and unexpected validation failure.
			t.Errorf("rejected valid frozen origin %q: %v", target, err)
		}
	}
}

/*
Function: TestTrafficTruncatedResponse
Purpose: Verifies actual HTTP 200 headers followed by a truncated body count once as a transport failure.
Precondition: None.
Postcondition: Test server is closed and no successful/completed response is fabricated.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestTrafficTruncatedResponse(t *testing.T) {
	/*
		Function: truncated response callback
		Purpose: Consumes the valid request and sends fewer bytes than its declared response length.
		Precondition: Local test server owns the writer.
		Postcondition: Closing the backend response produces a genuine unexpected EOF.
		Parameters: response (out) - actual HTTP response; request (in) - actual checkout body.
		Returns: None.
	*/
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		_, _ = io.Copy(io.Discard, request.Body)
		response.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(response, "short")
	})) // Independent local backend producing an actual HTTP framing failure.
	defer server.Close()
	settings, err := validateTrafficConfig(server.URL, 1, time.Second, time.Millisecond) // Actual server target and validation result.
	if err != nil {
		t.Fatal(err)
	}
	stats := newTrafficStats() // Isolated outcome accumulator for exactly one attempt.
	measureRequest(context.Background(), server.Client(), settings.target, stats)
	result := stats.snapshot() // Final counters after the body failure and closure.
	if result.attempts != 1 || result.transportErrors != 1 || result.successes != 0 || result.completed != 0 || result.failureCount() != 1 || result.errorRate() != 100 {
		t.Fatalf("truncated response counters: %+v", result)
	}
}

/*
Function: TestTrafficBodyReadTimeout
Purpose: Verifies the actual three-second request deadline interrupts a response body after flushed HTTP 200 headers and records one transport failure.
Precondition: None.
Postcondition: Backend returns on connection cancellation and no response is reported successful.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestTrafficBodyReadTimeout(t *testing.T) {
	/*
		Function: stalled body callback
		Purpose: Sends headers/prefix and waits for the client's configured deadline rather than sleeping.
		Precondition: Local HTTP writer supports flushing.
		Postcondition: Request cancellation releases the backend handler.
		Parameters: response (out) - partial HTTP response; request (in) - actual checkout and cancellation context.
		Returns: None.
	*/
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		_, _ = io.Copy(io.Discard, request.Body)
		response.Header().Set("Content-Length", "100")
		_, _ = io.WriteString(response, "prefix")
		response.(http.Flusher).Flush()
		<-request.Context().Done()
	})) // Real backend with a response that cannot finish before the request deadline.
	defer server.Close()
	settings, err := validateTrafficConfig(server.URL, 1, time.Second, time.Millisecond) // Actual local target and validation failure.
	if err != nil {
		t.Fatal(err)
	}
	stats := newTrafficStats() // One deadline-bound attempt's real counters.
	measureRequest(context.Background(), server.Client(), settings.target, stats)
	result := stats.snapshot() // Detached counters after deadline interruption.
	if result.attempts != 1 || result.transportErrors != 1 || result.successes != 0 || result.completed != 0 {
		t.Fatalf("body timeout counters: %+v", result)
	}
}

/*
Type: trafficRoundTripFixture
Author: Aryaman Mehra & Mayur Valecha
Package: main
Ex. Packages: net/http.
Inheritance: None (Go); implements http.RoundTripper through a private function adapter.
Purpose: Supplies deterministic complete/error-producing bodies to verify closure and exactly-once accounting.
Public Constants/Variables: None; this function type has no fields.
Constructors: None; tests convert documented callbacks to the fixture type.
Methods: RoundTrip.
*/
type trafficRoundTripFixture func(*http.Request) (*http.Response, error)

/*
Method: RoundTrip
Purpose: Delegates the test's controlled response without issuing extra requests.
Precondition: fixture is non-nil.
Postcondition: Only documented test fixtures are affected.
Parameters: fixture (in) - response callback; request (in) - outgoing checkout request.
Returns: Callback response and error unchanged.
*/
func (fixture trafficRoundTripFixture) RoundTrip(request *http.Request) (*http.Response, error) {
	return fixture(request)
}

/*
Type: trackedTrafficBody
Author: Aryaman Mehra & Mayur Valecha
Package: main
Ex. Packages: io.
Inheritance: None (Go); implements io.ReadCloser by composing a reader.
Purpose: Counts response-body closure for complete and failed reads without a network race.
Public Constants/Variables: None; all fields are private.
Constructors: None; TestTrafficResponseBodyClosure initializes each fixture.
Methods: Read, Close.
*/
type trackedTrafficBody struct {
	reader io.Reader // Underlying payload and terminal read result.
	closes int       // Close calls received after body consumption.
}

/*
Method: Read
Purpose: Preserves the fixture's original read result.
Precondition: body.reader is non-nil.
Postcondition: Only the underlying reader position changes.
Parameters: body (in-out) - fixture resource; destination (out) - payload buffer.
Returns: Underlying byte count and error unchanged.
*/
func (body *trackedTrafficBody) Read(destination []byte) (int, error) {
	return body.reader.Read(destination)
}

/*
Method: Close
Purpose: Counts each delegated response-body close.
Precondition: None.
Postcondition: Exactly one counter increment per invocation.
Parameters: body (in-out) - closure counter.
Returns: Nil.
*/
func (body *trackedTrafficBody) Close() error {
	body.closes++
	return nil
}

/*
Function: TestTrafficResponseBodyClosure
Purpose: Checks complete, unexpected-EOF and deadline-error body reads are closed once and classified once.
Precondition: None.
Postcondition: Each fixture produces exactly one outcome and one Close call.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestTrafficResponseBodyClosure(t *testing.T) {
	origin, err := url.Parse("http://127.0.0.1") // Valid local origin and parsing failure.
	if err != nil {
		t.Fatal(err)
	}
	for _, failure := range []error{nil, io.ErrUnexpectedEOF, context.DeadlineExceeded} { // Unused position and final read failure, with nil representing normal EOF.
		var reader io.Reader = strings.NewReader("payload") // Actual bytes returned before the terminal stream result.
		if failure != nil {
			reader = io.MultiReader(reader, iotest.ErrReader(failure))
		}
		body := &trackedTrafficBody{reader: reader} // Original body whose closure must be preserved on every path.
		/*
			Function: controlled response callback
			Purpose: Supplies HTTP 200 headers with the selected complete or failed body.
			Precondition: Body is used by only this synchronous request.
			Postcondition: No actual network dispatch or replay occurs.
			Parameters: request (in) - original checkout; captured body (in-out) - response stream.
			Returns: Controlled HTTP response and nil transport setup error.
		*/
		client := &http.Client{Transport: trafficRoundTripFixture(func(request *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Header: make(http.Header), Body: body, Request: request}, nil
		})} // Client using the fixture only for deterministic read/close observations.
		stats := newTrafficStats() // Isolated exactly-once counters.
		measureRequest(context.Background(), client, origin, stats)
		result := stats.snapshot() // Final outcome after response body consumption and closure.
		if result.attempts != 1 || body.closes != 1 {
			t.Fatalf("attempts=%d closes=%d", result.attempts, body.closes)
		}
		if failure == nil && (result.successes != 1 || result.completed != 1 || result.transportErrors != 0) {
			t.Fatalf("normal EOF misclassified: %+v", result)
		}
		if failure != nil && (result.successes != 0 || result.completed != 0 || result.transportErrors != 1) {
			t.Fatalf("body failure misclassified: %+v", result)
		}
	}
}
