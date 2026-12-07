/*
Assignment: Language Study Project - Part 3
Author: Aryaman Mehra & Mayur Valecha
Course: CSc 372
Instructor: L. McCann
TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa
Due Date: 12/07/2026

Description: Verifies immutable snapshot constructors/getters, exact JSON keys and values, zero values, encoding failures, and configuration copying. JSON is decoded with json.Number so uint64 precision is checked without floating-point rounding.
Language: Go 1.27.4 (developed and tested toolchain).
Ex. Packages: encoding/json, errors, math, reflect, strings, testing, time; ares/internal/engine.
Execution: go test ./internal/engine
Compilation: go test -c ./internal/engine
Input: Deterministic in-process fixtures; no network, sleeps or external data.
Deficiencies: These tests cover shared value construction, accessors and JSON encoding only. Runtime engine behavior is covered by the other engine tests; this file does not verify dashboard/demo integration or end-to-end application behavior.
*/

package engine_test

import (
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"ares/internal/engine"
)

/*
Function: assertJSON
Purpose: Compares decoded JSON structure and exact numeric text against the frozen wire contract.
Precondition: Expected JSON is valid.
Postcondition: Reports test failures without changing the snapshot.
Parameters: t (in-out) - test reporter.

	snapshot (in) - value to marshal.
	expected (in) - required wire representation.

Returns: None.
*/
func assertJSON(t *testing.T, snapshot any, expected string) {
	t.Helper()
	encoded, err := json.Marshal(snapshot) // Serialized snapshot and encoding failure.
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	actualDecoder := json.NewDecoder(strings.NewReader(string(encoded))) // Decoder preserving integer precision.
	actualDecoder.UseNumber()
	expectedDecoder := json.NewDecoder(strings.NewReader(expected)) // Required JSON decoder with matching precision.
	expectedDecoder.UseNumber()
	var actualValue any                                        // Parsed actual JSON object.
	var expectedValue any                                      // Parsed required JSON object.
	if err := actualDecoder.Decode(&actualValue); err != nil { // Actual JSON decoding failure.
		t.Fatalf("decode actual: %v", err)
	}
	if err := expectedDecoder.Decode(&expectedValue); err != nil { // Fixture JSON decoding failure.
		t.Fatalf("decode expected: %v", err)
	}
	if !reflect.DeepEqual(actualValue, expectedValue) {
		t.Errorf("JSON = %s; want %s", encoded, expected)
	}
}

/*
Function: TestDeploymentStatus
Purpose: Checks constructor accessors, populated JSON and all zero-valued wire fields.
Precondition: None.
Postcondition: Reports mismatches; no external state changes.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestDeploymentStatus(t *testing.T) {
	snapshot := engine.NewDeploymentStatus("rolling_out", 75, 25, 2, uint64(18446744073709551615), "observing") // Immutable populated fixture.
	if !reflect.DeepEqual(snapshot.State(), "rolling_out") {
		t.Errorf("State = %v", snapshot.State())
	}
	if !reflect.DeepEqual(snapshot.StableWeight(), int(75)) {
		t.Errorf("StableWeight = %v", snapshot.StableWeight())
	}
	if !reflect.DeepEqual(snapshot.CanaryWeight(), int(25)) {
		t.Errorf("CanaryWeight = %v", snapshot.CanaryWeight())
	}
	if !reflect.DeepEqual(snapshot.Stage(), int(2)) {
		t.Errorf("Stage = %v", snapshot.Stage())
	}
	if !reflect.DeepEqual(snapshot.Generation(), uint64(18446744073709551615)) {
		t.Errorf("Generation = %v", snapshot.Generation())
	}
	if !reflect.DeepEqual(snapshot.Reason(), "observing") {
		t.Errorf("Reason = %v", snapshot.Reason())
	}
	assertJSON(t, snapshot, `{"state":"rolling_out","stable_weight":75,"canary_weight":25,"stage":2,"generation":18446744073709551615,"reason":"observing"}`)
	assertJSON(t, engine.DeploymentStatus{}, `{"state":"","stable_weight":0,"canary_weight":0,"stage":0,"generation":0,"reason":""}`)
}

/*
Function: TestBackendMetrics
Purpose: Checks constructor accessors, populated JSON and all zero-valued wire fields.
Precondition: None.
Postcondition: Reports mismatches; no external state changes.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestBackendMetrics(t *testing.T) {
	snapshot := engine.NewBackendMetrics(20, 1, 5, 12.5) // Immutable populated fixture.
	if !reflect.DeepEqual(snapshot.Requests(), uint64(20)) {
		t.Errorf("Requests = %v", snapshot.Requests())
	}
	if !reflect.DeepEqual(snapshot.Errors(), uint64(1)) {
		t.Errorf("Errors = %v", snapshot.Errors())
	}
	if !reflect.DeepEqual(snapshot.ErrorRate(), float64(5)) {
		t.Errorf("ErrorRate = %v", snapshot.ErrorRate())
	}
	if !reflect.DeepEqual(snapshot.AvgLatencyMS(), float64(12.5)) {
		t.Errorf("AvgLatencyMS = %v", snapshot.AvgLatencyMS())
	}
	assertJSON(t, snapshot, `{"requests":20,"errors":1,"error_rate":5,"avg_latency_ms":12.5}`)
	assertJSON(t, engine.BackendMetrics{}, `{"requests":0,"errors":0,"error_rate":0,"avg_latency_ms":0}`)
}

/*
Function: TestMetricsSnapshot
Purpose: Checks constructor accessors, populated JSON and all zero-valued wire fields.
Precondition: None.
Postcondition: Reports mismatches; no external state changes.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestMetricsSnapshot(t *testing.T) {
	snapshot := engine.NewMetricsSnapshot(engine.NewBackendMetrics(20, 1, 5, 12.5), engine.NewBackendMetrics(10, 2, 20, 30), engine.NewBackendMetrics(5, 1, 20, 40), 7.5) // Immutable populated fixture.
	if !reflect.DeepEqual(snapshot.Stable(), engine.NewBackendMetrics(20, 1, 5, 12.5)) {
		t.Errorf("Stable = %v", snapshot.Stable())
	}
	if !reflect.DeepEqual(snapshot.Canary(), engine.NewBackendMetrics(10, 2, 20, 30)) {
		t.Errorf("Canary = %v", snapshot.Canary())
	}
	if !reflect.DeepEqual(snapshot.StageCanary(), engine.NewBackendMetrics(5, 1, 20, 40)) {
		t.Errorf("StageCanary = %v", snapshot.StageCanary())
	}
	if !reflect.DeepEqual(snapshot.RequestsPerSecond(), float64(7.5)) {
		t.Errorf("RequestsPerSecond = %v", snapshot.RequestsPerSecond())
	}
	assertJSON(t, snapshot, `{"stable":{"requests":20,"errors":1,"error_rate":5,"avg_latency_ms":12.5},"canary":{"requests":10,"errors":2,"error_rate":20,"avg_latency_ms":30},"stage_canary":{"requests":5,"errors":1,"error_rate":20,"avg_latency_ms":40},"requests_per_second":7.5}`)
	assertJSON(t, engine.MetricsSnapshot{}, `{"stable":{"requests":0,"errors":0,"error_rate":0,"avg_latency_ms":0},"canary":{"requests":0,"errors":0,"error_rate":0,"avg_latency_ms":0},"stage_canary":{"requests":0,"errors":0,"error_rate":0,"avg_latency_ms":0},"requests_per_second":0}`)
}

/*
Function: TestDeploymentEvent
Purpose: Checks constructor accessors, populated JSON and all zero-valued wire fields.
Precondition: None.
Postcondition: Reports mismatches; no external state changes.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestDeploymentEvent(t *testing.T) {
	snapshot := engine.NewDeploymentEvent(time.Date(2026, time.December, 7, 12, 30, 0, 123000000, time.UTC), "rolled_back", "failure <threshold>") // Immutable populated fixture.
	if !reflect.DeepEqual(snapshot.Timestamp(), time.Date(2026, time.December, 7, 12, 30, 0, 123000000, time.UTC)) {
		t.Errorf("Timestamp = %v", snapshot.Timestamp())
	}
	if !reflect.DeepEqual(snapshot.State(), "rolled_back") {
		t.Errorf("State = %v", snapshot.State())
	}
	if !reflect.DeepEqual(snapshot.Message(), "failure <threshold>") {
		t.Errorf("Message = %v", snapshot.Message())
	}
	assertJSON(t, snapshot, `{"timestamp":"2026-12-07T12:30:00.123Z","state":"rolled_back","message":"failure <threshold>"}`)
	assertJSON(t, engine.DeploymentEvent{}, `{"timestamp":"0001-01-01T00:00:00Z","state":"","message":""}`)
}

/*
Function: TestEncodingErrors
Purpose: Ensures unsupported numeric values and invalid timestamps return encoding errors.
Precondition: None.
Postcondition: Reports unexpected serialization success.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestEncodingErrors(t *testing.T) {
	fixtures := []any{ // Invalid values that must not produce successful JSON.
		engine.NewBackendMetrics(1, 0, math.NaN(), 0),
		engine.NewBackendMetrics(1, 0, 0, math.Inf(1)),
		engine.NewMetricsSnapshot(engine.BackendMetrics{}, engine.BackendMetrics{}, engine.BackendMetrics{}, math.Inf(-1)),
		engine.NewMetricsSnapshot(engine.NewBackendMetrics(1, 0, math.NaN(), 0), engine.BackendMetrics{}, engine.BackendMetrics{}, 0),
		engine.NewDeploymentEvent(time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC), "idle", "invalid time"),
	}
	for index, fixture := range fixtures { // Fixture position and invalid immutable value.
		if _, err := json.Marshal(fixture); err == nil { // Discarded bytes and expected encoding failure.
			t.Errorf("fixture %d unexpectedly marshaled", index)
		}
	}
}

/*
Function: TestPrivateFields
Purpose: Guards the course restriction against exported mutable instance fields.
Precondition: None.
Postcondition: Reports any exported contract field.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestPrivateFields(t *testing.T) {
	fixtures := []any{ // All shared struct types checked for exported fields.
		engine.DeploymentStatus{},
		engine.BackendMetrics{},
		engine.MetricsSnapshot{},
		engine.DeploymentEvent{},
		engine.Config{},
		*engine.NewInvalidStateError("invalid transition"),
	}

	for _, fixture := range fixtures { // Unused position and contract value under inspection.
		structure := reflect.TypeOf(fixture)                    // Field metadata for one shared type.
		for index := 0; index < structure.NumField(); index++ { // Field position in the shared struct.
			field := structure.Field(index) // Field metadata, including export visibility.
			if field.IsExported() {
				t.Errorf("%s.%s is exported", structure.Name(), field.Name)
			}
		}
	}
}

/*
Function: TestConfig
Purpose: Checks all constructor inputs are copied exactly; validation belongs to future New.
Precondition: None.
Postcondition: Reports accessor or raw-input preservation mismatches.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestConfig(t *testing.T) {
	config := engine.NewConfig("http://127.0.0.1:8081", "http://127.0.0.1:8082", "127.0.0.1:8080", "127.0.0.1:9090", 10*time.Second, uint64(50), float64(5), 3*time.Second, 60*time.Second) // Explicit default configuration fixture.
	if !reflect.DeepEqual(config.StableURL(), "http://127.0.0.1:8081") {
		t.Errorf("StableURL = %v", config.StableURL())
	}
	if !reflect.DeepEqual(config.CanaryURL(), "http://127.0.0.1:8082") {
		t.Errorf("CanaryURL = %v", config.CanaryURL())
	}
	if !reflect.DeepEqual(config.ProxyAddress(), "127.0.0.1:8080") {
		t.Errorf("ProxyAddress = %v", config.ProxyAddress())
	}
	if !reflect.DeepEqual(config.AdminAddress(), "127.0.0.1:9090") {
		t.Errorf("AdminAddress = %v", config.AdminAddress())
	}
	if !reflect.DeepEqual(config.StageInterval(), 10*time.Second) {
		t.Errorf("StageInterval = %v", config.StageInterval())
	}
	if !reflect.DeepEqual(config.MinimumSamples(), uint64(50)) {
		t.Errorf("MinimumSamples = %v", config.MinimumSamples())
	}
	if !reflect.DeepEqual(config.ErrorThreshold(), float64(5)) {
		t.Errorf("ErrorThreshold = %v", config.ErrorThreshold())
	}
	if !reflect.DeepEqual(config.BackendTimeout(), 3*time.Second) {
		t.Errorf("BackendTimeout = %v", config.BackendTimeout())
	}
	if !reflect.DeepEqual(config.StageTimeout(), 60*time.Second) {
		t.Errorf("StageTimeout = %v", config.StageTimeout())
	}
	raw := engine.NewConfig("invalid", "", "", "", -time.Second, 0, -1, 0, 0) // Deliberately invalid inputs are stored, not validated here.
	if raw.StableURL() != "invalid" || raw.StageInterval() != -time.Second || raw.ErrorThreshold() != -1 {
		t.Error("NewConfig changed raw operator inputs")
	}
}

/*
Function: TestInvalidStateError
Purpose: Verifies the shared command error preserves its reason and supports errors.As through wrapping.
Precondition: None.
Postcondition: Reports error classification or reason mismatches.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestInvalidStateError(t *testing.T) {
	failure := engine.NewInvalidStateError("cannot reset during rollout") // Shared invalid-transition fixture.
	wrapped := errors.Join(errors.New("command failed"), failure)         // Standard-library wrapper retaining error identity.
	var classified *engine.InvalidStateError                              // Typed target used by future dashboard handlers.
	if !errors.As(wrapped, &classified) || classified != failure {
		t.Fatal("invalid-state error cannot be classified")
	}
	if classified.Error() != "cannot reset during rollout" {
		t.Errorf("reason = %q", classified.Error())
	}
}
