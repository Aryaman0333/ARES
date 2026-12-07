/*
Assignment: Language Study Project - Part 3
Author: Aryaman Mehra & Mayur Valecha
Course: CSc 372
Instructor: L. McCann
TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa
Due Date: 12/07/2026

Description: Tests all configuration validation categories, normalized origin identity and explicit valid construction without opening project listeners.
Language: Go 1.27.4; Go 1.20 language baseline (older toolchain execution unverified).
Ex. Packages: math, testing, time (standard library only).
Execution: go test ./internal/engine -v; library, no standalone executable.
Compilation: go test -c ./internal/engine
Input: Deterministic fixtures and local httptest servers; no external network.
Deficiencies: No DNS aliases are resolved. Test fixture uses private fields only inside package engine; production callers use frozen constructors/getters.
*/
package engine

import (
	"math"
	"testing"
	"time"
)

/*
Function: testConfig
Purpose: Supplies explicit valid settings without binding the configured future listeners.
Precondition: None.
Postcondition: No I/O occurs.
Parameters: None.
Returns: Valid immutable Config fixture.
*/
func testConfig() Config {
	return NewConfig("http://127.0.0.1:8081", "http://127.0.0.1:8082", "127.0.0.1:8080", "127.0.0.1:9090", 10*time.Second, 50, 5, 3*time.Second, 60*time.Second)
}

/*
Function: mustEngine
Purpose: Constructs a validated engine and fails the calling test on error.
Precondition: None.
Postcondition: No listener or controller is started.
Parameters: t (in/out) - reporter.

	config (in) - requested test configuration.

Returns: Initialized engine.
*/
func mustEngine(t *testing.T, config Config) *Engine {
	t.Helper()
	engine, err := New(config) // Constructed engine and configuration failure.
	if err != nil {
		t.Fatal(err)
	}
	return engine
}

/*
Function: TestConfigurationValidation
Purpose: Exercises every invalid Config category and confirms failed construction returns no engine.
Precondition: None.
Postcondition: Test reports failures and cleans up local resources.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestConfigurationValidation(t *testing.T) {
	invalid := []Config{ // Mutations of an otherwise-valid private-field fixture.
		{},
	}
	base := testConfig()                                                                                                                                                                                                                                                                                                                                                                                                                                            // Baseline used to isolate each invalid setting.
	for _, raw := range []string{"", "/relative", "ftp://example.com", "http://", "http://user@example.com", "http://example.com/prefix", "http://example.com/?", "http://example.com/#", "http://example.com/?x=1", "http://example.com:0", "http://example.com:65536", "http://example.com:", "http://example.com:abc", "http://::1", "http://example.com/%2F", "http://127.0.0.1:8080", "http://localhost:9090", "http://127.2.3.4:8080", "http://[::1]:9090"} { // Unused index and invalid stable origin.
		config := base // Independent fixture modified only in this test.
		config.stableURL = raw
		invalid = append(invalid, config)
	}
	for _, raw := range []string{"localhost:8080", ":8080", "0.0.0.0:8080", "127.0.0.1", "127.0.0.1:0", "127.0.0.1:65536", "127.0.0.1:+8080", "127.0.0.1:"} { // Unused index and invalid listener.
		config := base // Independent listener fixture.
		config.proxyAddress = raw
		invalid = append(invalid, config)
		config = base
		config.adminAddress = raw
		invalid = append(invalid, config)
	}
	for _, threshold := range []float64{-1, 101, math.NaN(), math.Inf(1)} { // Unused index and invalid threshold.
		config := base // Independent threshold fixture.
		config.errorThreshold = threshold
		invalid = append(invalid, config)
	}
	config := base // Reused independent fixture for discrete invalid settings.
	config.canaryURL = "http://127.0.0.1:8080"
	invalid = append(invalid, config)
	config = base
	config.adminAddress = config.proxyAddress
	invalid = append(invalid, config)
	config = base
	config.minimumSamples = 0
	invalid = append(invalid, config)
	config = base
	config.stageInterval = 0
	invalid = append(invalid, config)
	config = base
	config.backendTimeout = -time.Second
	invalid = append(invalid, config)
	config = base
	config.stageTimeout = 0
	invalid = append(invalid, config)
	config = base
	config.stageTimeout = config.stageInterval - time.Nanosecond
	invalid = append(invalid, config)
	for index, fixture := range invalid { // Fixture position and rejected immutable configuration.
		engine, err := New(fixture) // Constructor result and expected rejection.
		if err == nil || engine != nil {
			t.Errorf("fixture %d: engine=%v error=%v", index, engine, err)
		}
	}
}

/*
Function: TestOriginNormalization
Purpose: Checks default-port, host/scheme case and root-path equivalence, plus valid HTTPS/IPv6 origins.
Precondition: None.
Postcondition: Test reports failures and cleans up local resources.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestOriginNormalization(t *testing.T) {
	for _, pair := range [][2]string{{"HTTP://EXAMPLE.com/", "http://example.com:80"}, {"https://EXAMPLE.com:443", "https://example.com/"}} { // Unused index and equivalent origin pair.
		config := testConfig() // Isolated duplicate-origin configuration.
		config.stableURL, config.canaryURL = pair[0], pair[1]
		if _, err := New(config); err == nil { // Discarded engine and expected duplicate-origin rejection.
			t.Errorf("accepted identical origins %v", pair)
		} // Discarded engine and expected validation failure.
	}
	config := testConfig() // Valid nonrecursive HTTPS/IPv6 configuration.
	config.stableURL = "https://example.com/"
	config.canaryURL = "http://[::1]:8082/"
	config.errorThreshold = 100
	mustEngine(t, config)
	config.errorThreshold = 0
	mustEngine(t, config)
}
