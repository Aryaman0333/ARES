/*
Assignment: Language Study Project - Part 3
Author: Aryaman Mehra & Mayur Valecha
Course: CSc 372
Instructor: L. McCann
TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa
Due Date: 12/07/2026

Description: Tests local-origin and flag validation, response classification, bounded cancellation, real checkout payloads and concurrent synchronized statistics with httptest servers.
Language: Go 1.27.4 (developed with the downloaded Go toolchain).
Ex. Packages: context, io, net/http, net/http/httptest, strings, sync, testing, time (standard library only).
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
	"sync"
	"testing"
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
	validTargets := []string{"http://127.0.0.1:8080", "http://127.42.5.8:8080/", "http://[::1]:9000", "http://localhost"} // Permitted local origins.
	for _, target := range validTargets {                                                                                 // Each valid local origin parses without network access.
		if _, err := validateTrafficConfig(target, 1, time.Second, time.Millisecond); err != nil {
			t.Errorf("valid target %q rejected: %v", target, err)
		}
	}
	invalidTargets := []string{"https://127.0.0.1", "http://example.com", "http://localhost/store", "http://localhost/?q=1", "http://user@localhost", "http://127.0.0.1:70000", "not-a-url"} // Unsupported scheme, nonlocal or non-origin inputs.
	for _, target := range invalidTargets {                                                                                                                                                  // Each unsafe input must fail before requests are created.
		if _, err := validateTrafficConfig(target, 1, time.Second, time.Millisecond); err == nil {
			t.Errorf("invalid target %q accepted", target)
		}
	}
	for _, testCase := range []struct {
		users    int           // Candidate concurrency.
		duration time.Duration // Candidate total duration.
		interval time.Duration // Candidate per-user spacing.
	}{
		{users: 0, duration: time.Second, interval: time.Millisecond},
		{users: 1, duration: 0, interval: time.Millisecond},
		{users: 1, duration: time.Second, interval: 0},
	} { // Every workload count and duration must be positive.
		if _, err := validateTrafficConfig("http://127.0.0.1:8080", testCase.users, testCase.duration, testCase.interval); err == nil {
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
	var requestCount int                                                                                      // Counts actual requests received by the test server.
	var countMutex sync.Mutex                                                                                 // Protects requestCount across HTTP handler goroutines.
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
	ctx, cancel := context.WithCancel(context.Background())                 // Explicit cancellation exercised below.
	client := &http.Client{Timeout: requestTimeout}                         // Same reusable deadline client as the CLI.
	result := make(chan *trafficStats, 1)                                   // Receives fully joined worker summary.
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
	var requests int                                                                                          // Number of requests received by the local redirect fixture.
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
	result := stats.snapshot()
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
