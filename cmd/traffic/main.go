/*
Assignment: Language Study Project - Part 3
Author: Aryaman Mehra & Mayur Valecha
Course: CSc 372
Instructor: L. McCann
TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa
Due Date: 12/07/2026

Description: Runs a bounded pool of synthetic users that repeatedly POST the agreed valid checkout payload to a local ARES origin. Workers share one timed HTTP client, observe context cancellation, close every response body, and update mutex-protected real outcome and latency counters.
Language: Go 1.27.4 (verified toolchain); Go 1.20 baseline, older toolchain execution unverified.
Ex. Packages: context, flag, fmt, io, net/http, net/url, os, strconv, strings, sync, time (standard library and repository packages only).
Execution: go run ./cmd/traffic --url http://127.0.0.1:8080 --users 50 --duration 120s
Compilation: go build ./cmd/traffic
Input: Local HTTP origin, positive worker count, duration and per-user interval; no positional args or external targets.
Deficiencies: Workload intentionally performs valid checkout POSTs only; checkout-specific and overall workload error rates therefore share the same sample population and are labeled separately. The duration deadline cancels in-flight requests, which remain transport failures rather than being reported as successes; a healthy backend can therefore have terminal cancellation failures.
*/

package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

const requestTimeout = 3 * time.Second         // Section 15.2 per-request deadline.
const checkoutPayload = `{"product_id":"mug"}` // Fixed valid request body agreed for the demo workload.

/*
Type: trafficConfig
Author: Aryaman Mehra & Mayur Valecha
Package: main
Ex. Packages: net/url, time.
Inheritance: None.
Purpose: Holds validated local target and bounded workload settings.
Public Constants/Variables: None; all fields are private.
Constructors: validateTrafficConfig constructs a validated value.
Methods: None.
*/
type trafficConfig struct {
	target   *url.URL      // Parsed local HTTP origin; path/query/fragment are absent.
	users    int           // Number of concurrent synthetic customer goroutines.
	duration time.Duration // Total workload deadline.
	interval time.Duration // Delay between one worker's consecutive requests.
}

/*
Type: trafficStats
Author: Aryaman Mehra & Mayur Valecha
Package: main
Ex. Packages: sync, time.
Inheritance: None.
Purpose: Synchronizes actual request outcomes and accumulated latency across worker goroutines.
Public Constants/Variables: None; all fields are private.
Constructors: newTrafficStats creates empty counters.
Methods: record, snapshot.
*/
type trafficStats struct {
	mutex           sync.Mutex    // Protects all outcome counts and total latency.
	attempts        uint64        // Number of actual HTTP request attempts.
	completed       uint64        // Number of requests receiving a complete HTTP response.
	successes       uint64        // Number of 2xx responses.
	serverErrors    uint64        // Number of HTTP 5xx responses.
	otherHTTPErrors uint64        // Number of non-2xx, non-5xx responses.
	transportErrors uint64        // Number of requests failing before headers or while reading the body.
	totalLatency    time.Duration // Sum of measured per-attempt elapsed time.
}

/*
Type: statsSnapshot
Author: Aryaman Mehra & Mayur Valecha
Package: main
Ex. Packages: time.
Inheritance: None.
Purpose: Immutable copy of traffic counters for progress and final reporting.
Public Constants/Variables: None; all fields are private.
Constructors: Created by trafficStats.snapshot.
Methods: failureCount, errorRate, avgLatency.
*/
type statsSnapshot struct {
	attempts        uint64        // Number of attempted requests.
	completed       uint64        // Requests with a fully consumed HTTP response body.
	successes       uint64        // Successful 2xx responses.
	serverErrors    uint64        // HTTP 5xx responses.
	otherHTTPErrors uint64        // Other non-2xx HTTP responses.
	transportErrors uint64        // Transport errors before headers or during body consumption.
	totalLatency    time.Duration // Aggregate observed latency.
}

/*
Function: main
Purpose: Parses traffic workload flags, starts bounded local traffic and prints periodic plus final actual statistics.
Precondition: Target ARES proxy or demo backend is running locally.
Postcondition: All workers terminate by deadline; invalid settings exit nonzero before traffic begins.
Parameters: None.
Returns: None.
*/
func main() {
	target := flag.String("url", "http://127.0.0.1:8080", "local HTTP origin")                        // Local traffic destination.
	users := flag.Int("users", 50, "number of concurrent synthetic users")                            // Bounded worker count.
	duration := flag.Duration("duration", 120*time.Second, "total traffic duration")                  // Workload deadline.
	interval := flag.Duration("interval", 100*time.Millisecond, "delay between each user's requests") // Per-worker pause.
	flag.Parse()
	if flag.NArg() != 0 { // Only named flag inputs are accepted.
		failTraffic("positional arguments are not accepted")
	}
	settings, err := validateTrafficConfig(*target, *users, *duration, *interval) // Validate before starting any goroutine.
	if err != nil {
		failTraffic(err.Error())
	}
	client := &http.Client{Timeout: requestTimeout, CheckRedirect: stopRedirects} // Shared client reuses connections but never follows redirects to arbitrary hosts.
	ctx, cancel := context.WithTimeout(context.Background(), settings.duration)   // One total workload deadline.
	defer cancel()
	stats := runTraffic(ctx, client, settings, os.Stdout) // Bounded worker pool; waits for all workers before returning.
	printSummary(os.Stdout, stats.snapshot())
}

/*
Function: validateTrafficConfig
Purpose: Validates traffic settings and rejects every non-local or non-origin target.
Precondition: Inputs are raw command-line or test values.
Postcondition: Returned URL is normalized for the request path and accepted only for localhost, ::1 or literal 127.0.0.1.
Parameters: rawURL (in) - configured HTTP target.

	users (in) - worker count.
	duration (in) - overall workload length.
	interval (in) - per-worker request spacing.

Returns: Validated config or descriptive error.
*/
func validateTrafficConfig(rawURL string, users int, duration time.Duration, interval time.Duration) (trafficConfig, error) {
	parsed, err := url.Parse(rawURL) // Parse without making a network request.
	if err != nil || parsed == nil {
		return trafficConfig{}, fmt.Errorf("url must be a valid local HTTP origin")
	}
	if parsed.Scheme != "http" || parsed.Host == "" || parsed.User != nil || parsed.Opaque != "" || parsed.RawQuery != "" || parsed.ForceQuery || strings.Contains(rawURL, "#") || parsed.RawPath != "" || parsed.Path != "" && parsed.Path != "/" {
		return trafficConfig{}, fmt.Errorf("url must be an HTTP origin without credentials, path, query or fragment")
	}
	host := strings.ToLower(parsed.Hostname())                               // Case-normalized host; aliases and alternate loopback addresses are not in the frozen host set.
	localHost := host == "localhost" || host == "127.0.0.1" || host == "::1" // Exact allowed hosts from Section 15.2.
	if !localHost {
		return trafficConfig{}, fmt.Errorf("url host must be localhost, 127.0.0.1 or ::1")
	}
	if (host == "::1") != strings.HasPrefix(parsed.Host, "[") {
		return trafficConfig{}, fmt.Errorf("only the IPv6 literal ::1 may use brackets, and its brackets are required")
	}
	if strings.HasSuffix(parsed.Host, ":") {
		return trafficConfig{}, fmt.Errorf("url port must not be empty")
	}
	if parsed.Port() != "" { // Explicit ports must be valid TCP port numbers.
		port, portErr := strconv.Atoi(parsed.Port()) // Parsed explicit destination port.
		if portErr != nil || port < 1 || port > 65535 {
			return trafficConfig{}, fmt.Errorf("url port must be between 1 and 65535")
		}
	}
	if users < 1 {
		return trafficConfig{}, fmt.Errorf("users must be positive")
	}
	if duration <= 0 {
		return trafficConfig{}, fmt.Errorf("duration must be positive")
	}
	if interval <= 0 {
		return trafficConfig{}, fmt.Errorf("interval must be positive")
	}
	parsed.Path = "" // Checkout requests are appended to the origin, not a path prefix.
	parsed.RawPath = ""
	return trafficConfig{target: parsed, users: users, duration: duration, interval: interval}, nil
}

/*
Function: runTraffic
Purpose: Runs one goroutine per synthetic user and prints actual progress once per second until workers finish.
Precondition: settings is valid; client is reusable and configured with a finite timeout.
Postcondition: Context cancellation terminates every worker and the function waits for all of them.
Parameters: context (in) - total workload cancellation signal.

	client (in) - shared HTTP client.
	settings (in) - validated workload parameters.
	output (out) - progress destination.

Returns: Synchronized outcome accumulator after all workers stop.
*/
func runTraffic(context context.Context, client *http.Client, settings trafficConfig, output io.Writer) *trafficStats {
	stats := newTrafficStats()                                    // Shared synchronized outcome accumulator.
	var workers sync.WaitGroup                                    // Joins all synthetic users.
	for userIndex := 0; userIndex < settings.users; userIndex++ { // Bounded user count validated before entry.
		workers.Add(1)
		go runUser(context, client, settings, stats, &workers) // One goroutine represents one user.
	}
	finished := make(chan struct{}) // Signals all workers have returned.
	/*
		Function: callback
		Purpose: Joins all workers and signals the progress loop to finish.
		Precondition: Every worker was added before this callback started.
		Postcondition: Closes finished after every worker returns.
		Parameters: Captured workers (in-out) - wait group; finished (out) - completion channel.
		Returns: None.
	*/
	go func() { // Waiter does not mutate workload state.
		workers.Wait()
		close(finished)
	}()
	progress := time.NewTicker(time.Second) // Periodic progress reporting interval.
	defer progress.Stop()
	for {
		select {
		case <-progress.C:
			printProgress(output, stats.snapshot())
		case <-finished:
			return stats
		case <-context.Done():
			<-finished // Cancellation is observed by workers; join them before returning.
			return stats
		}
	}
}

/*
Function: runUser
Purpose: Sends repeated valid checkout POSTs for one synthetic user until cancellation.
Precondition: settings and client are valid; caller added one worker to the wait group.
Postcondition: Worker closes each response body and exits cleanly after cancellation.
Parameters: context (in) - shared total workload cancellation.

	client (in) - shared reusable HTTP client.
	settings (in) - validated target and pacing.
	stats (in-out) - synchronized outcome accumulator.
	workers (in-out) - goroutine join tracker.

Returns: None.
*/
func runUser(context context.Context, client *http.Client, settings trafficConfig, stats *trafficStats, workers *sync.WaitGroup) {
	defer workers.Done()
	for {
		select {
		case <-context.Done():
			return
		default:
		}
		measureRequest(context, client, settings.target, stats)
		timer := time.NewTimer(settings.interval) // Configured delay between this user's requests.
		select {
		case <-timer.C:
		case <-context.Done():
			timer.Stop()
			return
		}
	}
}

/*
Function: measureRequest
Purpose: Sends one actual checkout request, classifies the HTTP/transport result, measures elapsed time and closes its body.
Precondition: origin is a valid local origin; client and stats are non-nil.
Postcondition: Exactly one actual attempt is recorded, including transport failures.
Parameters: parent (in) - workload cancellation context.

	client (in) - shared timed HTTP client.
	origin (in) - local base URL.
	stats (in-out) - synchronized outcome counters.

Returns: None.
*/
func measureRequest(parent context.Context, client *http.Client, origin *url.URL, stats *trafficStats) {
	started := time.Now()                                                 // Actual attempt start used for measured latency.
	requestContext, cancel := context.WithTimeout(parent, requestTimeout) // Request-level three-second bound.
	defer cancel()
	endpoint := *origin // Local request copy; shared parsed URL remains immutable.
	endpoint.Path = "/checkout"
	request, err := http.NewRequestWithContext(requestContext, http.MethodPost, endpoint.String(), strings.NewReader(checkoutPayload)) // Real agreed checkout request.
	if err != nil {
		stats.record(0, err, time.Since(started))
		return
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request) // Shared HTTP transport reuses connections across users.
	if err != nil {
		stats.record(0, err, time.Since(started))
		return
	}
	_, readError := io.Copy(io.Discard, response.Body)                // Consume the complete body; truncated or timed-out reads are transport failures even after 2xx headers.
	_ = response.Body.Close()                                         // Close every response body on both complete and incomplete reads.
	stats.record(response.StatusCode, readError, time.Since(started)) // One accounting call per attempt; failure takes precedence over the HTTP status.
}

/*
Function: newTrafficStats
Purpose: Creates zero-valued synchronized workload counters.
Precondition: None.
Postcondition: Counters begin at zero.
Parameters: None.
Returns: Pointer to empty stats.
*/
func newTrafficStats() *trafficStats { return &trafficStats{} }

/*
Method: record
Purpose: Updates counters for one actual response or transport outcome.
Precondition: elapsed is nonnegative and one request attempt completed.
Postcondition: Exactly one attempt is added and latency is accumulated under the mutex.
Parameters: stats (in-out) - synchronized counters.

	statusCode (in) - HTTP status or zero if no response.
	failure (in) - transport/request construction failure or nil.
	elapsed (in) - time from request start through body consumption.

Returns: None.
*/
func (stats *trafficStats) record(statusCode int, failure error, elapsed time.Duration) {
	stats.mutex.Lock()
	defer stats.mutex.Unlock()
	stats.attempts++
	stats.totalLatency += elapsed
	if failure != nil {
		stats.transportErrors++
		return
	}
	stats.completed++
	switch {
	case statusCode >= 200 && statusCode < 300:
		stats.successes++
	case statusCode >= 500:
		stats.serverErrors++
	default:
		stats.otherHTTPErrors++
	}
}

/*
Method: snapshot
Purpose: Copies all counters for safe lock-free reporting.
Precondition: Receiver is non-nil.
Postcondition: Counter state is unchanged and no mutable reference escapes.
Parameters: stats (in-out) - synchronized counters.
Returns: Immutable value snapshot.
*/
func (stats *trafficStats) snapshot() statsSnapshot {
	stats.mutex.Lock()
	defer stats.mutex.Unlock()
	return statsSnapshot{attempts: stats.attempts, completed: stats.completed, successes: stats.successes, serverErrors: stats.serverErrors, otherHTTPErrors: stats.otherHTTPErrors, transportErrors: stats.transportErrors, totalLatency: stats.totalLatency}
}

/*
Method: failureCount
Purpose: Sums HTTP and transport failures from one immutable snapshot.
Precondition: None.
Postcondition: Snapshot remains unchanged.
Parameters: snapshot (in) - traffic counters.
Returns: Total number of failed attempts.
*/
func (snapshot statsSnapshot) failureCount() uint64 {
	return snapshot.serverErrors + snapshot.otherHTTPErrors + snapshot.transportErrors
}

/*
Method: errorRate
Purpose: Computes failure percentage for the actual attempted workload.
Precondition: None.
Postcondition: Snapshot remains unchanged; zero attempts yield zero.
Parameters: snapshot (in) - traffic counters.
Returns: Failure percentage from 0 through 100.
*/
func (snapshot statsSnapshot) errorRate() float64 {
	if snapshot.attempts == 0 {
		return 0
	}
	return float64(snapshot.failureCount()) * 100 / float64(snapshot.attempts)
}

/*
Method: avgLatency
Purpose: Computes arithmetic mean elapsed time per attempted request.
Precondition: None.
Postcondition: Snapshot remains unchanged; zero attempts yield zero.
Parameters: snapshot (in) - traffic counters.
Returns: Average latency as a duration.
*/
func (snapshot statsSnapshot) avgLatency() time.Duration {
	if snapshot.attempts == 0 {
		return 0
	}
	return snapshot.totalLatency / time.Duration(snapshot.attempts)
}

/*
Function: printProgress
Purpose: Prints current actual attempt counts and separate workload/checkout failure rates.
Precondition: output is writable.
Postcondition: Snapshot is not changed.
Parameters: output (out) - progress destination.

	snapshot (in) - counters at one point in time.

Returns: None.
*/
func printProgress(output io.Writer, snapshot statsSnapshot) {
	fmt.Fprintf(output, "Progress: attempts=%d completed=%d success=%d http_5xx=%d other_http=%d transport=%d workload_error_rate=%.1f%% checkout_failure_rate=%.1f%% avg_latency=%s\n", snapshot.attempts, snapshot.completed, snapshot.successes, snapshot.serverErrors, snapshot.otherHTTPErrors, snapshot.transportErrors, snapshot.errorRate(), snapshot.errorRate(), snapshot.avgLatency())
}

/*
Function: printSummary
Purpose: Prints the final real outcome totals and explicitly labels the checkout and workload denominators.
Precondition: All workers have stopped.
Postcondition: No counters or measurements are changed.
Parameters: output (out) - final summary destination.

	snapshot (in) - final copied counters.

Returns: None.
*/
func printSummary(output io.Writer, snapshot statsSnapshot) {
	fmt.Fprintf(output, "\nTraffic summary\n  Checkout attempts: %d\n  Completed HTTP responses: %d\n  Successful responses (2xx): %d\n  HTTP 5xx failures: %d\n  Other non-2xx responses: %d\n  Transport failures: %d\n  Overall workload error rate: %.2f%% (%d failures / %d attempts)\n  Checkout failure rate: %.2f%% (%d failed checkout attempts / %d checkout attempts)\n  Average attempt latency: %s\n", snapshot.attempts, snapshot.completed, snapshot.successes, snapshot.serverErrors, snapshot.otherHTTPErrors, snapshot.transportErrors, snapshot.errorRate(), snapshot.failureCount(), snapshot.attempts, snapshot.errorRate(), snapshot.failureCount(), snapshot.attempts, snapshot.avgLatency())
}

/*
Function: failTraffic
Purpose: Writes a local CLI validation or runtime error and exits nonzero.
Precondition: reason is nonempty.
Postcondition: Process terminates with status one.
Parameters: reason (in) - operator-facing error.
Returns: None.
*/
func failTraffic(reason string) {
	fmt.Fprintln(os.Stderr, reason)
	os.Exit(1)
}

/*
Function: stopRedirects
Purpose: Prevents the HTTP client from following a local server redirect to an arbitrary external host.
Precondition: Called by net/http after receiving a redirect response.
Postcondition: Redirect response is returned to the caller and classified as an HTTP outcome.
Parameters: request (in) - proposed redirect request.

	prior (in) - redirects already observed in this chain.

Returns: http.ErrUseLastResponse so the redirect itself is measured without another request.
*/
func stopRedirects(request *http.Request, prior []*http.Request) error {
	return http.ErrUseLastResponse
}
