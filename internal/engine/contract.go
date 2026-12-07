/*
Assignment: Language Study Project - Part 3
Author: Aryaman Mehra & Mayur Valecha
Course: CSc 372
Instructor: L. McCann
TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa
Due Date: 12/07/2026

Description: Defines immutable shared snapshots, JSON encoding, configuration values and the concurrent engine interface. Private value fields and explicit JSON maps prevent callers from mutating engine-owned state. No engine behavior is implemented here.
Language: Go 1.27.4 (developed and tested toolchain).
Ex. Packages: encoding/json, time (standard library only).
Execution: go test ./internal/engine (library; no executable yet).
Compilation: go build ./internal/engine
Input: Constructor arguments from future engine, dashboard mocks and application wiring.
Deficiencies: This file defines shared values and interfaces, not runtime behavior. Constructors copy supplied values without semantic validation; engine construction validates Config, and snapshot producers must maintain the documented invariants. JSON decoding into private DTO fields is not provided.
*/

package engine

import (
	"encoding/json"
	"time"
)

/*
Type: DeploymentEngine
Author: Aryaman Mehra & Mayur Valecha
Package: engine
Ex. Packages: None.
Inheritance: None (Go).
Purpose: Separates concurrent rollout operations from dashboard HTTP handling. Implementations must return detached snapshots and copied event slices, oldest first, bounded to the latest 200. Invalid commands return errors without mutation.
Public Constants/Variables: None.
Constructors: None; future New constructs *Engine.
Methods: Status, Metrics, Events, StartRollout, Rollback, Reset.
*/
type DeploymentEngine interface {
	/*
	   Method: Status
	   Purpose: Returns a coherent rollout state snapshot.
	   Precondition: Implementation supports concurrent calls.
	   Postcondition: No internal mutable references escape; invalid commands leave state unchanged.
	   Parameters: Implementing engine (in-out) - synchronized deployment state.
	   Returns: Detached value snapshot.
	*/
	Status() DeploymentStatus
	/*
	   Method: Metrics
	   Purpose: Returns coherent cumulative and current-stage measurements.
	   Precondition: Implementation supports concurrent calls.
	   Postcondition: No internal mutable references escape; invalid commands leave state unchanged.
	   Parameters: Implementing engine (in-out) - synchronized deployment state.
	   Returns: Detached value snapshot.
	*/
	Metrics() MetricsSnapshot
	/*
	   Method: Events
	   Purpose: Returns a copied oldest-first history, with a non-nil empty slice if empty.
	   Precondition: Implementation supports concurrent calls.
	   Postcondition: No internal mutable references escape; invalid commands leave state unchanged.
	   Parameters: Implementing engine (in-out) - synchronized deployment state.
	   Returns: Detached value snapshot.
	*/
	Events() []DeploymentEvent
	/*
	   Method: StartRollout
	   Purpose: Starts at ten percent only from idle or rolled_back; increments generation.
	   Precondition: Implementation supports concurrent calls.
	   Postcondition: No internal mutable references escape; invalid commands leave state unchanged.
	   Parameters: Implementing engine (in-out) - synchronized deployment state.
	   Returns: Nil on success; *InvalidStateError for an invalid transition, or another error for an unexpected failure.
	*/
	StartRollout() error
	/*
	   Method: Rollback
	   Purpose: Routes future selections to stable only from rolling_out or promoted.
	   Precondition: Implementation supports concurrent calls.
	   Postcondition: No internal mutable references escape; invalid commands leave state unchanged.
	   Parameters: Implementing engine (in-out) - synchronized deployment state.
	   Returns: Nil on success; *InvalidStateError for an invalid transition, or another error for an unexpected failure.
	*/
	Rollback() error
	/*
	   Method: Reset
	   Purpose: Restores idle outside rolling_out; increments generation and clears history/counters before recording reset.
	   Precondition: Implementation supports concurrent calls.
	   Postcondition: No internal mutable references escape; invalid commands leave state unchanged.
	   Parameters: Implementing engine (in-out) - synchronized deployment state.
	   Returns: Nil on success; *InvalidStateError for an invalid transition, or another error for an unexpected failure.
	*/
	Reset() error
}

/*
Type: DeploymentStatus
Author: Aryaman Mehra & Mayur Valecha
Package: engine
Ex. Packages: encoding/json.
Inheritance: None (Go).
Purpose: Carries rollout state, intended weights and epoch identity without exposing mutable fields.
Public Constants/Variables: None; all fields are private.
Constructors: NewDeploymentStatus - copies the supplied snapshot values.
Methods: State, StableWeight, CanaryWeight, Stage, Generation, Reason, MarshalJSON.
*/
type DeploymentStatus struct {
	state        string // Rollout state: idle, rolling_out, promoted, or rolled_back.
	stableWeight int    // Intended original stable backend percentage.
	canaryWeight int    // Intended original candidate backend percentage.
	stage        int    // Stage zero outside rollout/promotion, otherwise one through four.
	generation   uint64 // Rollout or reset epoch identifying captured outcomes.
	reason       string // Human-readable explanation of the current state.
}

/*
Function: NewDeploymentStatus
Purpose: Copies supplied values into an immutable snapshot.
Precondition: Caller supplies a coherent state snapshot satisfying section 4 invariants.
Postcondition: Arguments are retained by value, without normalization or validation.
Parameters: state (in) - Rollout state: idle, rolling_out, promoted, or rolled_back.

	stableWeight (in) - Intended original stable backend percentage.
	canaryWeight (in) - Intended original candidate backend percentage.
	stage (in) - Stage zero outside rollout/promotion, otherwise one through four.
	generation (in) - Rollout or reset epoch identifying captured outcomes.
	reason (in) - Human-readable explanation of the current state.

Returns: DeploymentStatus containing the supplied values.
*/
func NewDeploymentStatus(state string, stableWeight int, canaryWeight int, stage int, generation uint64, reason string) DeploymentStatus {
	return DeploymentStatus{
		state:        state,
		stableWeight: stableWeight,
		canaryWeight: canaryWeight,
		stage:        stage,
		generation:   generation,
		reason:       reason,
	}
}

/*
Method: State
Purpose: Rollout state: idle, rolling_out, promoted, or rolled_back.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: snapshot (in) - detached snapshot to inspect.
Returns: string copied from the private field.
*/
func (snapshot DeploymentStatus) State() string {
	return snapshot.state
}

/*
Method: StableWeight
Purpose: Intended original stable backend percentage.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: snapshot (in) - detached snapshot to inspect.
Returns: int copied from the private field.
*/
func (snapshot DeploymentStatus) StableWeight() int {
	return snapshot.stableWeight
}

/*
Method: CanaryWeight
Purpose: Intended original candidate backend percentage.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: snapshot (in) - detached snapshot to inspect.
Returns: int copied from the private field.
*/
func (snapshot DeploymentStatus) CanaryWeight() int {
	return snapshot.canaryWeight
}

/*
Method: Stage
Purpose: Stage zero outside rollout/promotion, otherwise one through four.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: snapshot (in) - detached snapshot to inspect.
Returns: int copied from the private field.
*/
func (snapshot DeploymentStatus) Stage() int {
	return snapshot.stage
}

/*
Method: Generation
Purpose: Rollout or reset epoch identifying captured outcomes.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: snapshot (in) - detached snapshot to inspect.
Returns: uint64 copied from the private field.
*/
func (snapshot DeploymentStatus) Generation() uint64 {
	return snapshot.generation
}

/*
Method: Reason
Purpose: Human-readable explanation of the current state.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: snapshot (in) - detached snapshot to inspect.
Returns: string copied from the private field.
*/
func (snapshot DeploymentStatus) Reason() string {
	return snapshot.reason
}

/*
Method: MarshalJSON
Purpose: Encodes every required JSON key, including zero values.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: snapshot (in) - detached snapshot to encode.
Returns: JSON bytes and nil, or nil and the encoding error; no partial success.
*/
func (snapshot DeploymentStatus) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]any{
		"state":         snapshot.state,
		"stable_weight": snapshot.stableWeight,
		"canary_weight": snapshot.canaryWeight,
		"stage":         snapshot.stage,
		"generation":    snapshot.generation,
		"reason":        snapshot.reason,
	})
}

/*
Type: BackendMetrics
Author: Aryaman Mehra & Mayur Valecha
Package: engine
Ex. Packages: encoding/json.
Inheritance: None (Go).
Purpose: Carries completed-request counts and derived rates/latency; zero samples are not evidence of health.
Public Constants/Variables: None; all fields are private.
Constructors: NewBackendMetrics - copies the supplied snapshot values.
Methods: Requests, Errors, ErrorRate, AvgLatencyMS, MarshalJSON.
*/
type BackendMetrics struct {
	requests     uint64  // Completed requests since the relevant counter reset.
	errors       uint64  // Completed requests with HTTP 5xx or transport failures.
	errorRate    float64 // Failure percentage from zero through 100; zero without samples.
	avgLatencyMS float64 // Mean elapsed request duration in milliseconds; zero without samples.
}

/*
Function: NewBackendMetrics
Purpose: Copies supplied values into an immutable snapshot.
Precondition: Caller supplies a coherent snapshot satisfying section 4 invariants; numeric rates are finite.
Postcondition: Arguments are retained by value, without normalization or validation.
Parameters: requests (in) - Completed requests since the relevant counter reset.

	errors (in) - Completed requests with HTTP 5xx or transport failures.
	errorRate (in) - Failure percentage from zero through 100; zero without samples.
	avgLatencyMS (in) - Mean elapsed request duration in milliseconds; zero without samples.

Returns: BackendMetrics containing the supplied values.
*/
func NewBackendMetrics(requests uint64, errors uint64, errorRate float64, avgLatencyMS float64) BackendMetrics {
	return BackendMetrics{
		requests:     requests,
		errors:       errors,
		errorRate:    errorRate,
		avgLatencyMS: avgLatencyMS,
	}
}

/*
Method: Requests
Purpose: Completed requests since the relevant counter reset.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: snapshot (in) - detached snapshot to inspect.
Returns: uint64 copied from the private field.
*/
func (snapshot BackendMetrics) Requests() uint64 {
	return snapshot.requests
}

/*
Method: Errors
Purpose: Completed requests with HTTP 5xx or transport failures.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: snapshot (in) - detached snapshot to inspect.
Returns: uint64 copied from the private field.
*/
func (snapshot BackendMetrics) Errors() uint64 {
	return snapshot.errors
}

/*
Method: ErrorRate
Purpose: Failure percentage from zero through 100; zero without samples.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: snapshot (in) - detached snapshot to inspect.
Returns: float64 copied from the private field.
*/
func (snapshot BackendMetrics) ErrorRate() float64 {
	return snapshot.errorRate
}

/*
Method: AvgLatencyMS
Purpose: Mean elapsed request duration in milliseconds; zero without samples.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: snapshot (in) - detached snapshot to inspect.
Returns: float64 copied from the private field.
*/
func (snapshot BackendMetrics) AvgLatencyMS() float64 {
	return snapshot.avgLatencyMS
}

/*
Method: MarshalJSON
Purpose: Encodes every required JSON key, including zero values.
Precondition: Floating-point fields must be finite.
Postcondition: Receiver is unchanged.
Parameters: snapshot (in) - detached snapshot to encode.
Returns: JSON bytes and nil, or nil and the encoding error; no partial success.
*/
func (snapshot BackendMetrics) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]any{
		"requests":       snapshot.requests,
		"errors":         snapshot.errors,
		"error_rate":     snapshot.errorRate,
		"avg_latency_ms": snapshot.avgLatencyMS,
	})
}

/*
Type: MetricsSnapshot
Author: Aryaman Mehra & Mayur Valecha
Package: engine
Ex. Packages: encoding/json.
Inheritance: None (Go).
Purpose: Composes BackendMetrics values for both original backends and the current stage, plus recent request rate.
Public Constants/Variables: None; all fields are private.
Constructors: NewMetricsSnapshot - copies the supplied snapshot values.
Methods: Stable, Canary, StageCanary, RequestsPerSecond, MarshalJSON.
*/
type MetricsSnapshot struct {
	stable            BackendMetrics // Cumulative metrics for the original stable backend.
	canary            BackendMetrics // Cumulative metrics for the original candidate backend.
	stageCanary       BackendMetrics // Candidate metrics attributed to the current generation and stage.
	requestsPerSecond float64        // Completed requests during the preceding one-second interval.
}

/*
Function: NewMetricsSnapshot
Purpose: Copies supplied values into an immutable snapshot.
Precondition: Caller supplies a coherent snapshot satisfying section 4 invariants; numeric rates are finite.
Postcondition: Arguments are retained by value, without normalization or validation.
Parameters: stable (in) - Cumulative metrics for the original stable backend.

	canary (in) - Cumulative metrics for the original candidate backend.
	stageCanary (in) - Candidate metrics attributed to the current generation and stage.
	requestsPerSecond (in) - Completed requests during the preceding one-second interval.

Returns: MetricsSnapshot containing the supplied values.
*/
func NewMetricsSnapshot(stable BackendMetrics, canary BackendMetrics, stageCanary BackendMetrics, requestsPerSecond float64) MetricsSnapshot {
	return MetricsSnapshot{
		stable:            stable,
		canary:            canary,
		stageCanary:       stageCanary,
		requestsPerSecond: requestsPerSecond,
	}
}

/*
Method: Stable
Purpose: Cumulative metrics for the original stable backend.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: snapshot (in) - detached snapshot to inspect.
Returns: BackendMetrics copied from the private field.
*/
func (snapshot MetricsSnapshot) Stable() BackendMetrics {
	return snapshot.stable
}

/*
Method: Canary
Purpose: Cumulative metrics for the original candidate backend.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: snapshot (in) - detached snapshot to inspect.
Returns: BackendMetrics copied from the private field.
*/
func (snapshot MetricsSnapshot) Canary() BackendMetrics {
	return snapshot.canary
}

/*
Method: StageCanary
Purpose: Candidate metrics attributed to the current generation and stage.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: snapshot (in) - detached snapshot to inspect.
Returns: BackendMetrics copied from the private field.
*/
func (snapshot MetricsSnapshot) StageCanary() BackendMetrics {
	return snapshot.stageCanary
}

/*
Method: RequestsPerSecond
Purpose: Completed requests during the preceding one-second interval.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: snapshot (in) - detached snapshot to inspect.
Returns: float64 copied from the private field.
*/
func (snapshot MetricsSnapshot) RequestsPerSecond() float64 {
	return snapshot.requestsPerSecond
}

/*
Method: MarshalJSON
Purpose: Encodes every required JSON key, including zero values.
Precondition: Floating-point fields must be finite.
Postcondition: Receiver is unchanged.
Parameters: snapshot (in) - detached snapshot to encode.
Returns: JSON bytes and nil, or nil and the encoding error; no partial success.
*/
func (snapshot MetricsSnapshot) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]any{
		"stable":              snapshot.stable,
		"canary":              snapshot.canary,
		"stage_canary":        snapshot.stageCanary,
		"requests_per_second": snapshot.requestsPerSecond,
	})
}

/*
Type: DeploymentEvent
Author: Aryaman Mehra & Mayur Valecha
Package: engine
Ex. Packages: encoding/json, time.
Inheritance: None (Go).
Purpose: Carries the time, state and explanation of one deployment event as a detached value.
Public Constants/Variables: None; all fields are private.
Constructors: NewDeploymentEvent - copies the supplied snapshot values.
Methods: Timestamp, State, Message, MarshalJSON.
*/
type DeploymentEvent struct {
	timestamp time.Time // Event instant, serialized using time.Time RFC3339 JSON.
	state     string    // Rollout state when the event was recorded.
	message   string    // Human-readable transition or evaluation explanation.
}

/*
Function: NewDeploymentEvent
Purpose: Copies supplied values into an immutable snapshot.
Precondition: Caller supplies an event with a valid state and RFC3339-representable timestamp.
Postcondition: Arguments are retained by value, without normalization or validation.
Parameters: timestamp (in) - Event instant, serialized using time.Time RFC3339 JSON.

	state (in) - Rollout state when the event was recorded.
	message (in) - Human-readable transition or evaluation explanation.

Returns: DeploymentEvent containing the supplied values.
*/
func NewDeploymentEvent(timestamp time.Time, state string, message string) DeploymentEvent {
	return DeploymentEvent{
		timestamp: timestamp,
		state:     state,
		message:   message,
	}
}

/*
Method: Timestamp
Purpose: Event instant, serialized using time.Time RFC3339 JSON.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: snapshot (in) - detached snapshot to inspect.
Returns: time.Time copied from the private field.
*/
func (snapshot DeploymentEvent) Timestamp() time.Time {
	return snapshot.timestamp
}

/*
Method: State
Purpose: Rollout state when the event was recorded.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: snapshot (in) - detached snapshot to inspect.
Returns: string copied from the private field.
*/
func (snapshot DeploymentEvent) State() string {
	return snapshot.state
}

/*
Method: Message
Purpose: Human-readable transition or evaluation explanation.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: snapshot (in) - detached snapshot to inspect.
Returns: string copied from the private field.
*/
func (snapshot DeploymentEvent) Message() string {
	return snapshot.message
}

/*
Method: MarshalJSON
Purpose: Encodes every required JSON key, including zero values.
Precondition: Timestamp must be representable by time.Time.MarshalJSON.
Postcondition: Receiver is unchanged; time.Time handles RFC3339 timestamp formatting.
Parameters: snapshot (in) - detached snapshot to encode.
Returns: JSON bytes and nil, or nil and the encoding error; no partial success.
*/
func (snapshot DeploymentEvent) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]any{
		"timestamp": snapshot.timestamp,
		"state":     snapshot.state,
		"message":   snapshot.message,
	})
}

/*
Type: Config
Author: Aryaman Mehra & Mayur Valecha
Package: engine
Ex. Packages: time.
Inheritance: None (Go).
Purpose: Stores operator inputs privately for future validation by New. Immutable getters let wiring and tests share configuration without mutable fields. No defaults are applied implicitly.
Public Constants/Variables: None; all fields are private.
Constructors: NewConfig - copies all nine explicit inputs.
Methods: StableURL, CanaryURL, ProxyAddress, AdminAddress, StageInterval, MinimumSamples, ErrorThreshold, BackendTimeout, StageTimeout.
*/
type Config struct {
	stableURL      string        // Original stable backend origin URL.
	canaryURL      string        // Original candidate backend origin URL.
	proxyAddress   string        // Local customer listener address.
	adminAddress   string        // Local dashboard listener address.
	stageInterval  time.Duration // Minimum interval before each stage evaluation.
	minimumSamples uint64        // Required completed candidate requests per stage.
	errorThreshold float64       // Maximum healthy error percentage, inclusive.
	backendTimeout time.Duration // Per-request backend deadline.
	stageTimeout   time.Duration // Maximum time allowed to collect stage evidence.
}

/*
Function: NewConfig
Purpose: Stores explicit configuration inputs for later validation by New.
Precondition: None; raw operator inputs may be invalid.
Postcondition: All arguments are copied unchanged; no validation, defaults, I/O or mutable references.
Parameters: stableURL (in) - Original stable backend origin URL.

	canaryURL (in) - Original candidate backend origin URL.
	proxyAddress (in) - Local customer listener address.
	adminAddress (in) - Local dashboard listener address.
	stageInterval (in) - Minimum interval before each stage evaluation.
	minimumSamples (in) - Required completed candidate requests per stage.
	errorThreshold (in) - Maximum healthy error percentage, inclusive.
	backendTimeout (in) - Per-request backend deadline.
	stageTimeout (in) - Maximum time allowed to collect stage evidence.

Returns: Config value; future New(config) rejects invalid settings before serving.
*/
func NewConfig(stableURL string, canaryURL string, proxyAddress string, adminAddress string, stageInterval time.Duration, minimumSamples uint64, errorThreshold float64, backendTimeout time.Duration, stageTimeout time.Duration) Config {
	return Config{
		stableURL:      stableURL,
		canaryURL:      canaryURL,
		proxyAddress:   proxyAddress,
		adminAddress:   adminAddress,
		stageInterval:  stageInterval,
		minimumSamples: minimumSamples,
		errorThreshold: errorThreshold,
		backendTimeout: backendTimeout,
		stageTimeout:   stageTimeout,
	}
}

/*
Method: StableURL
Purpose: Original stable backend origin URL.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: config (in) - immutable operator inputs.
Returns: string copied from the private field.
*/
func (config Config) StableURL() string {
	return config.stableURL
}

/*
Method: CanaryURL
Purpose: Original candidate backend origin URL.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: config (in) - immutable operator inputs.
Returns: string copied from the private field.
*/
func (config Config) CanaryURL() string {
	return config.canaryURL
}

/*
Method: ProxyAddress
Purpose: Local customer listener address.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: config (in) - immutable operator inputs.
Returns: string copied from the private field.
*/
func (config Config) ProxyAddress() string {
	return config.proxyAddress
}

/*
Method: AdminAddress
Purpose: Local dashboard listener address.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: config (in) - immutable operator inputs.
Returns: string copied from the private field.
*/
func (config Config) AdminAddress() string {
	return config.adminAddress
}

/*
Method: StageInterval
Purpose: Minimum interval before each stage evaluation.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: config (in) - immutable operator inputs.
Returns: time.Duration copied from the private field.
*/
func (config Config) StageInterval() time.Duration {
	return config.stageInterval
}

/*
Method: MinimumSamples
Purpose: Required completed candidate requests per stage.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: config (in) - immutable operator inputs.
Returns: uint64 copied from the private field.
*/
func (config Config) MinimumSamples() uint64 {
	return config.minimumSamples
}

/*
Method: ErrorThreshold
Purpose: Maximum healthy error percentage, inclusive.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: config (in) - immutable operator inputs.
Returns: float64 copied from the private field.
*/
func (config Config) ErrorThreshold() float64 {
	return config.errorThreshold
}

/*
Method: BackendTimeout
Purpose: Per-request backend deadline.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: config (in) - immutable operator inputs.
Returns: time.Duration copied from the private field.
*/
func (config Config) BackendTimeout() time.Duration {
	return config.backendTimeout
}

/*
Method: StageTimeout
Purpose: Maximum time allowed to collect stage evidence.
Precondition: None.
Postcondition: Receiver is unchanged.
Parameters: config (in) - immutable operator inputs.
Returns: time.Duration copied from the private field.
*/
func (config Config) StageTimeout() time.Duration {
	return config.stageTimeout
}

/*
Type: InvalidStateError
Author: Aryaman Mehra & Mayur Valecha
Package: engine
Ex. Packages: None.
Inheritance: None (Go).
Purpose: Identifies rejected state transitions so dashboard handlers can distinguish HTTP 409 from unexpected HTTP 500 failures. Implements the standard error interface.
Public Constants/Variables: None; all fields are private.
Constructors: NewInvalidStateError - copies the rejection reason.
Methods: Error - returns the rejection reason.
*/
type InvalidStateError struct {
	reason string // Explanation of the rejected command; must be nonempty.
}

/*
Function: NewInvalidStateError
Purpose: Creates a typed invalid-transition error for dashboard classification.
Precondition: reason is nonempty.
Postcondition: Reason is copied; no engine state is changed.
Parameters: reason (in) - human-readable rejection explanation.
Returns: Pointer implementing error; no mutable fields are exported.
*/
func NewInvalidStateError(reason string) *InvalidStateError {
	return &InvalidStateError{reason: reason}
}

/*
Method: Error
Purpose: Returns the human-readable state-transition rejection.
Precondition: failure is non-nil.
Postcondition: Receiver is unchanged.
Parameters: failure (in) - invalid-transition error to inspect.
Returns: Stored rejection reason.
*/
func (failure *InvalidStateError) Error() string {
	return failure.reason
}
