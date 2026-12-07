/*
Assignment: Language Study Project - Part 3
Author: Aryaman Mehra & Mayur Valecha
Course: CSc 372
Instructor: L. McCann
TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa
Due Date: 12/07/2026

Description: Implements the concrete engine and real weighted reverse proxy. Atomic route tickets separate request selection from unlocked I/O; request-local body observation detects read failures, and one deferred recording path avoids double counting outcomes.
Language: Go 1.27.4; Go 1.20 language baseline (older toolchain execution unverified).
Ex. Packages: context, errors, fmt, io, log, math/rand, net, net/http, net/http/httputil, sync, time (standard library only).
Execution: go test ./internal/engine; library, no standalone executable.
Compilation: go build ./internal/engine
Input: Explicit Config values, HTTP requests and engine commands.
Deficiencies: Streaming/upgrades are outside MVP. Partial-body failures count as errors; HTTP servers abort incomplete responses, while direct handler calls retain partial output and already-sent status. HTTP keep-alive reuse is disabled to avoid Transport silently retrying stale pooled connections; transport objects are reused. No explicit retries. Dashboard/demo/root wiring are deferred.
*/
package engine

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math/rand"
	"net"
	"net/http"
	"net/http/httputil"
	"sync"
	"time"
)

/*
Type: Engine
Author: Aryaman Mehra & Mayur Valecha
Package: engine
Ex. Packages: context, math/rand, net/http/httputil, sync, time.
Inheritance: None (Go).
Purpose: Implements http.Handler and DeploymentEngine. One mutex protects routing RNG, state, generations, counters, rate buckets, history and controller ownership. Proxy pointers and config are immutable after New. Never copy an Engine after use.
Public Constants/Variables: None; all fields are private.
Constructors: New - validates configuration and initializes an idle engine.
Methods: ServeHTTP, selectRoute, Status, Metrics, Events, StartRollout, Rollback, Reset, Run, evaluate, record, appendEventLocked, rollbackLocked, recentRateLocked.
*/
type Engine struct {
	mutex             sync.Mutex                // Owns every mutable engine field; never held during network I/O.
	config            Config                    // Immutable validated operator settings.
	proxies           [2]*httputil.ReverseProxy // Immutable stable/canary proxy instances, safe for concurrent use.
	random            *rand.Rand                // Routing source accessed only while mutex is held.
	state             string                    // idle, rolling_out, promoted or rolled_back under mutex.
	canaryWeight      int                       // Intended candidate percentage; stable gets the complement.
	stage             int                       // Zero outside rollout/promotion; otherwise one through four.
	generation        uint64                    // Incremented by StartRollout and Reset for stage attribution.
	resetEpoch        uint64                    // Incremented only by Reset so earlier generations can still update retained cumulative metrics.
	reason            string                    // Explanation for current state, copied into snapshots.
	stageEntered      time.Time                 // Entry instant used to gate stage evaluation.
	counters          [2]metricCounter          // Cumulative completed outcomes for original backend identities.
	stageCounter      metricCounter             // Only outcomes selected in the current rollout generation and stage.
	rateBuckets       [1000]rateBucket          // Fixed one-millisecond buckets bounding recent completion storage.
	events            []DeploymentEvent         // Oldest-first history, capped at 200 detached values.
	controllerRunning bool                      // Prevents concurrent Run calls from creating multiple controllers.
}

/*
Type: routeSelection
Author: Aryaman Mehra & Mayur Valecha
Package: engine
Ex. Packages: None.
Inheritance: None (Go).
Purpose: Captures backend identity, rollout generation/stage and reset epoch atomically before I/O.
Public Constants/Variables: None; all fields are private.
Constructors: None; selectRoute returns a captured value.
Methods: None.
*/
type routeSelection struct {
	backend    int    // Zero means original stable; one means original canary.
	generation uint64 // Selection-time rollout generation.
	stage      int    // Selection-time stage, used only with matching generation.
	resetEpoch uint64 // Selection-time reset epoch; mismatches discard the entire completion.
}

/*
Type: outcomeWriter
Author: Aryaman Mehra & Mayur Valecha
Package: engine
Ex. Packages: net/http.
Inheritance: None (Go).
Purpose: Wraps the downstream writer to observe the final status and write failures without recording outcomes itself. Composes http.ResponseWriter through a private field.
Public Constants/Variables: None; all fields are private.
Constructors: None; ServeHTTP initializes one observer per request.
Methods: Header, WriteHeader, Write, Unwrap.
*/
type outcomeWriter struct {
	writer http.ResponseWriter // Original downstream response destination.
	status int                 // Final status, zero until headers/body are written; interim 1xx do not replace it.
	failed bool                // Handler-local flag for upstream Read or downstream Write failures; not shared across requests.
}

/*
Type: requestOutcomeKey
Author: Aryaman Mehra & Mayur Valecha
Package: engine
Ex. Packages: context.
Inheritance: None (Go).
Purpose: Identifies a handler-local outcome observer in the outbound request context without mutable package globals.
Public Constants/Variables: None; the type has no fields.
Constructors: None; ServeHTTP uses the zero value as a context key.
Methods: None.
*/
type requestOutcomeKey struct{}

/*
Type: observedBody
Author: Aryaman Mehra & Mayur Valecha
Package: engine
Ex. Packages: io.
Inheritance: None (Go); implements io.ReadCloser by composing the original body.
Purpose: Observes non-EOF upstream read failures independently of ReverseProxy panic behavior. Reads and outcome writes occur synchronously in the request handler, so no additional mutex is required.
Public Constants/Variables: None; all fields are private.
Constructors: None; observeResponse wraps each successful upstream response body.
Methods: Read, Close.
*/
type observedBody struct {
	body    io.ReadCloser  // Original upstream body, retaining ownership of its close behavior.
	outcome *outcomeWriter // Observer belonging only to the current handler invocation.
}

/*
Method: Read
Purpose: Preserves bytes and errors while marking every unexpected upstream read failure.
Precondition: body wraps a valid upstream body and handler-local observer.
Postcondition: Normal EOF remains successful; other read errors mark this request failed without changing HTTP status.
Parameters: body (in/out) - upstream stream and its request observer.

	buffer (out) - destination for actual upstream bytes.

Returns: Original byte count and read error, including a normal EOF unchanged.
*/
func (body *observedBody) Read(buffer []byte) (int, error) {
	read, err := body.body.Read(buffer) // Actual upstream bytes read and original stream error.
	if err != nil && err != io.EOF {
		body.outcome.failed = true
	}
	return read, err
}

/*
Method: Close
Purpose: Delegates resource release without suppressing or replacing the original close result.
Precondition: body wraps a valid upstream body.
Postcondition: The original body receives exactly this Close call; accounting stays in ServeHTTP.
Parameters: body (in/out) - original stream to close.
Returns: Original body Close error, unchanged.
*/
func (body *observedBody) Close() error {
	return body.body.Close()
}

/*
Function: New
Purpose: Validates configuration and creates idle routing with original stable/canary identities.
Precondition: None.
Postcondition: No listeners or background controller are started.
Parameters: config (in) - immutable explicit configuration.
Returns: Initialized Engine or nil and a configuration error.
*/
func New(config Config) (*Engine, error) {
	origins, err := validateConfig(config) // Validated backend origins and configuration failure.
	if err != nil {
		return nil, err
	}
	engine := &Engine{ // Private shared state; all counters begin at zero.
		config: config,
		random: rand.New(rand.NewSource(time.Now().UnixNano())),
		state:  "idle",
		events: make([]DeploymentEvent, 0, 200),
	}
	// Reuse one transport object, but disable connection reuse: net/http can silently retry
	// requests on stale pooled connections. One forwarding attempt must mean one outcome.
	transport := &http.Transport{ // Concurrent transport with context-bound dialing and no implicit retry on reused connections.
		Proxy:               nil,
		DialContext:         (&net.Dialer{Timeout: config.BackendTimeout(), KeepAlive: -1}).DialContext,
		DisableKeepAlives:   true,
		TLSHandshakeTimeout: config.BackendTimeout(),
		ForceAttemptHTTP2:   false,
	}
	for index, origin := range origins { // Backend identity and immutable validated target.
		proxy := httputil.NewSingleHostReverseProxy(origin) // Standard-library forwarder preserving HTTP request and response semantics.
		proxy.Transport = transport
		proxy.ErrorLog = log.New(io.Discard, "", 0)
		proxy.ErrorHandler = proxyFailure
		proxy.ModifyResponse = observeResponse
		engine.proxies[index] = proxy
	}
	return engine, nil
}

/*
Method: selectRoute
Purpose: Selects once with locked RNG and captures attribution in the same critical section.
Precondition: Engine was constructed by New.
Postcondition: Lock is released before any backend I/O.
Parameters: engine (in/out) - synchronized routing state.
Returns: Detached selection ticket.
*/
func (engine *Engine) selectRoute() routeSelection {
	engine.mutex.Lock()
	defer engine.mutex.Unlock()
	backend := 0 // Original stable unless a single random draw selects canary.
	if engine.canaryWeight == 100 || (engine.canaryWeight > 0 && engine.random.Intn(100) < engine.canaryWeight) {
		backend = 1
	}
	return routeSelection{backend: backend, generation: engine.generation, stage: engine.stage, resetEpoch: engine.resetEpoch}
}

/*
Method: ServeHTTP
Purpose: Forwards one request with a deadline and records exactly one completed outcome, including aborts.
Precondition: Engine was constructed by New.
Postcondition: Selection lock is not held across proxy I/O; deferred accounting also runs if ReverseProxy aborts a partial response.
Parameters: engine (in/out) - synchronized routing/counters.

	writer (out) - real downstream response.
	request (in) - original customer request.

Returns: None.
*/
func (engine *Engine) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	started := time.Now()                                                                                 // Latency starts before routing selection.
	selection := engine.selectRoute()                                                                     // Immutable backend and attribution captured once.
	contextWithDeadline, cancel := context.WithTimeout(request.Context(), engine.config.BackendTimeout()) // Per-request backend lifetime and release function.
	defer cancel()
	response := &outcomeWriter{writer: writer}                                               // Status observer; error handler only writes, never increments metrics.
	observedContext := context.WithValue(contextWithDeadline, requestOutcomeKey{}, response) // Carries only this request's observer to the shared response hook.
	completed := false                                                                       // ReverseProxy panics with ErrAbortHandler on failed body copy; such outcomes are failures.
	/*
	   Function: deferred outcome accounting callback
	   Purpose: Records one outcome on normal return or aborted response unwinding.
	   Precondition: Selection and response observer exist.
	   Postcondition: Exactly one completion is offered to reset/stage-aware accounting.
	   Parameters: Captured engine, selection and response (in/out); started and completed (in).
	   Returns: None.
	*/
	defer func() {
		engine.record(selection, response.status >= 500 || response.failed || !completed, time.Since(started), time.Now())
	}()
	engine.proxies[selection.backend].ServeHTTP(response, request.WithContext(observedContext))
	completed = true
}

/*
Function: proxyFailure
Purpose: Preserves real failure semantics with 504 for backend timeouts and 502 for other forwarding failures.
Precondition: Called by ReverseProxy; no final response has been sent.
Postcondition: Writes an actual error status; accounting remains solely in ServeHTTP.
Parameters: writer (out) - downstream response.

	request (in) - context for deadline classification.
	failure (in) - transport or response validation error.

Returns: None.
*/
func proxyFailure(writer http.ResponseWriter, request *http.Request, failure error) {
	var networkError net.Error // Optional timeout-capable transport error.
	if errors.Is(failure, context.DeadlineExceeded) || errors.Is(request.Context().Err(), context.DeadlineExceeded) || (errors.As(failure, &networkError) && networkError.Timeout()) {
		http.Error(writer, "backend request timed out", http.StatusGatewayTimeout)
		return
	}
	http.Error(writer, "backend request failed", http.StatusBadGateway)
}

/*
Function: observeResponse
Purpose: Installs upstream body error observation before forwarding headers and rejects unsupported upgrades.
Precondition: Called by ReverseProxy using the engine's transport and request-scoped context.
Postcondition: The body is wrapped without changing status or headers; read/close behavior is delegated unchanged.
Parameters: response (in/out) - real upstream response whose body will be observed.
Returns: Error for an unsupported upgrade or missing internal observer, otherwise nil.
*/
func observeResponse(response *http.Response) error {
	if response.StatusCode == http.StatusSwitchingProtocols {
		return fmt.Errorf("protocol upgrades are unsupported")
	}
	if response.Request == nil {
		return fmt.Errorf("upstream response is missing its request")
	}
	outcome, ok := response.Request.Context().Value(requestOutcomeKey{}).(*outcomeWriter) // Handler-local observer and presence check.
	if !ok {
		return fmt.Errorf("upstream response is missing its outcome observer")
	}
	response.Body = &observedBody{body: response.Body, outcome: outcome}
	return nil
}

/*
Method: Header
Purpose: Exposes actual downstream response headers.
Precondition: Observer wraps a valid response writer.
Postcondition: Only the response observer/downstream writer may change.
Parameters: response (in) - outcome observer.
Returns: Underlying header map required by http.ResponseWriter.
*/
func (response *outcomeWriter) Header() http.Header { return response.writer.Header() }

/*
Method: WriteHeader
Purpose: Tracks final status while allowing informational responses without finalizing accounting.
Precondition: Observer wraps a valid response writer.
Postcondition: Only the response observer/downstream writer may change.
Parameters: response (in/out) - outcome observer.

	status (in) - actual HTTP status to send.

Returns: None.
*/
func (response *outcomeWriter) WriteHeader(status int) {
	if response.status != 0 {
		return
	}
	if status >= 200 {
		response.status = status
	}
	response.writer.WriteHeader(status)
}

/*
Method: Write
Purpose: Forwards response bytes and observes downstream write errors.
Precondition: Observer wraps a valid response writer.
Postcondition: Only the response observer/downstream writer may change.
Parameters: response (in/out) - outcome observer.

	body (in) - actual upstream bytes.

Returns: Actual byte count and write error.
*/
func (response *outcomeWriter) Write(body []byte) (int, error) {
	if response.status == 0 {
		response.WriteHeader(http.StatusOK)
	}
	written, err := response.writer.Write(body) // Actual bytes forwarded and downstream failure.
	if err != nil {
		response.failed = true
	}
	return written, err
}

/*
Method: Unwrap
Purpose: Allows Go ResponseController to reach supported underlying writer operations.
Precondition: Observer wraps a valid response writer.
Postcondition: Only the response observer/downstream writer may change.
Parameters: response (in) - outcome observer.
Returns: Original writer.
*/
func (response *outcomeWriter) Unwrap() http.ResponseWriter { return response.writer }
