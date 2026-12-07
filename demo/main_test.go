/*
Assignment: Language Study Project - Part 3
Author: Aryaman Mehra & Mayur Valecha
Course: CSc 372
Instructor: L. McCann
TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa
Due Date: 12/07/2026

Description: Tests demo catalog, exact checkout validation, version-specific success payloads, deterministic configured failures, asset methods, JSON error schemas and invalid startup configuration with httptest.
Language: Go 1.27.4 (verified toolchain); Go 1.20 baseline, older toolchain execution unverified.
Ex. Packages: io, net/http, net/http/httptest, strings, testing, time (standard library and repository packages only).
Execution: go test ./demo -v
Compilation: go test ./demo
Input: Local httptest requests and deterministic error percentages; no external network.
Deficiencies: Tests exercise backend HTTP contracts, not browser rendering.
*/

package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

/*
Function: TestProductCatalog
Purpose: Checks catalog values, order, JSON fields, content type and no-store caching.
Precondition: /products implements Section 15.4.
Postcondition: Reports any catalog or header mismatch.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestProductCatalog(t *testing.T) {
	response := httptest.NewRecorder() // Captured catalog response.
	newDemoHandler("v1", 0, 0).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/products", nil))
	want := `[{"id":"mug","name":"ARES Mug","price":12.5},{"id":"shirt","name":"ARES Shirt","price":20}]` // Frozen ordered catalog JSON.
	if response.Code != http.StatusOK || response.Body.String() != want {
		t.Errorf("catalog = %d %s", response.Code, response.Body.String())
	}
	if !strings.HasPrefix(response.Header().Get("Content-Type"), "application/json") || response.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("catalog headers = %v", response.Header())
	}
}

/*
Function: TestCheckoutResponsesAndFailureRates
Purpose: Verifies both version payloads and deterministic 0/100 percent simulated failure behavior.
Precondition: Valid product_id payloads follow Section 15.4.
Postcondition: Only valid checkout outcomes are affected by configured failure percentage.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestCheckoutResponsesAndFailureRates(t *testing.T) {
	// testCase holds one independent scenario; the unused index is irrelevant.
	for _, testCase := range []struct {
		version string // Backend version to report.
		product string // Valid catalog item.
		total   string // Expected catalog total.
		free    bool   // Whether v2 feature should be enabled.
	}{
		{version: "v1", product: "mug", total: "12.5", free: false},
		{version: "v2", product: "shirt", total: "20", free: true},
	} { // Version-specific real checkout outcomes.
		body := `{"product_id":"` + testCase.product + `"}` // Agreed traffic payload.
		response := httptest.NewRecorder()                  // Captured successful response.
		newDemoHandler(testCase.version, 0, 0).ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/checkout", strings.NewReader(body)))
		want := `{"free_shipping":` + jsonBoolean(testCase.free) + `,"success":true,"total":` + testCase.total + `,"version":"` + testCase.version + `"}` // Exact key values; JSON object key order is stable in encoding/json.
		if response.Code != http.StatusOK || response.Body.String() != want {
			t.Errorf("%s checkout = %d %s; want %s", testCase.version, response.Code, response.Body.String(), want)
		}
	}
	failing := httptest.NewRecorder() // Deterministic 100% injected failure response.
	newDemoHandler("v2", 100, 0).ServeHTTP(failing, httptest.NewRequest(http.MethodPost, "/checkout", strings.NewReader(`{"product_id":"mug"}`)))
	if failing.Code != http.StatusInternalServerError || failing.Body.String() != `{"error":"simulated checkout failure"}` {
		t.Errorf("100%% failure = %d %s", failing.Code, failing.Body.String())
	}
	healthy := httptest.NewRecorder() // Deterministic 0% injected failure response.
	newDemoHandler("v1", 0, 0).ServeHTTP(healthy, httptest.NewRequest(http.MethodPost, "/checkout", strings.NewReader(`{"product_id":"mug"}`)))
	if healthy.Code != http.StatusOK {
		t.Errorf("0%% failure status = %d", healthy.Code)
	}
}

/*
Function: jsonBoolean
Purpose: Converts a boolean fixture into its JSON literal for an exact response expectation.
Precondition: None.
Postcondition: Input is unchanged.
Parameters: value (in) - boolean fixture.
Returns: JSON boolean text.
*/
func jsonBoolean(value bool) string {
	if value {
		return "true"
	}
	return "false"
}

/*
Function: TestCheckoutValidation
Purpose: Rejects malformed, empty, unknown-field, extra-field, trailing-value and unknown-product bodies with HTTP 400.
Precondition: Invalid checkout examples cover the exact one-object, one-field contract.
Postcondition: Every invalid body returns the single-field error schema without injected server failure.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestCheckoutValidation(t *testing.T) {
	bodies := []string{"", "{", `{}`, `{"product_id":"missing"}`, `{"product_id":"mug","quantity":2}`, `{"product_id":"mug","product_id":"shirt"}`, `{"product_id":"mug"} {}`, `null`, `[]`} // Bodies violating required JSON shape or catalog membership.
	for _, body := range bodies {                                                                                                                                                            // Each invalid request must be rejected before failure injection.
		response := httptest.NewRecorder() // Request-local response capture.
		newDemoHandler("v2", 100, 0).ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/checkout", strings.NewReader(body)))
		if response.Code != http.StatusBadRequest || !strings.HasPrefix(response.Body.String(), `{"error":"`) {
			t.Errorf("body %q = %d %s", body, response.Code, response.Body.String())
		}
	}
	if total, err := decodeCheckout(io.NopCloser(strings.NewReader(`{"product_id":"mug"}`))); err != nil || total != 12.5 { // Decoded product total and unexpected validation error.
		t.Errorf("valid mug decode = %v, %v", total, err)
	}
}

/*
Function: TestDemoMethodsAssetsAndUnknownRoutes
Purpose: Verifies endpoint method restrictions, Allow headers, HEAD assets and JSON unknown-route behavior.
Precondition: The demo serves only documented paths.
Postcondition: Reports route, content type or response schema mismatches.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestDemoMethodsAssetsAndUnknownRoutes(t *testing.T) {
	handler := newDemoHandler("v1", 0, 0) // Configured local backend handler.
	cases := []struct {
		method string // Request HTTP method.
		path   string // Requested endpoint.
		status int    // Expected status.
		allow  string // Expected Allow header if applicable.
	}{
		{method: http.MethodHead, path: "/products", status: http.StatusMethodNotAllowed, allow: http.MethodGet},
		{method: http.MethodGet, path: "/checkout", status: http.StatusMethodNotAllowed, allow: http.MethodPost},
		{method: http.MethodOptions, path: "/products", status: http.StatusMethodNotAllowed, allow: http.MethodGet},
		{method: http.MethodGet, path: "/missing", status: http.StatusNotFound},
		{method: http.MethodHead, path: "/style.css", status: http.StatusOK},
	}
	for _, testCase := range cases { // Required method/path responses.
		response := httptest.NewRecorder() // Captured HTTP result.
		handler.ServeHTTP(response, httptest.NewRequest(testCase.method, testCase.path, nil))
		if response.Code != testCase.status || testCase.allow != "" && response.Header().Get("Allow") != testCase.allow {
			t.Errorf("%s %s = %d Allow=%q", testCase.method, testCase.path, response.Code, response.Header().Get("Allow"))
		}
	}
	unknown := httptest.NewRecorder() // Unknown-route JSON error.
	handler.ServeHTTP(unknown, httptest.NewRequest(http.MethodGet, "/missing", nil))
	if unknown.Body.String() != `{"error":"not found"}` {
		t.Errorf("unknown route body = %s", unknown.Body.String())
	}
	root := httptest.NewRecorder() // Storefront HTML asset.
	handler.ServeHTTP(root, httptest.NewRequest(http.MethodGet, "/", nil))
	if !strings.HasPrefix(root.Header().Get("Content-Type"), "text/html") || !strings.Contains(root.Body.String(), "Ares Supply") {
		t.Error("storefront root did not serve embedded HTML")
	}
}

/*
Function: TestDemoConfigValidation
Purpose: Rejects invalid port, blank version, out-of-range/non-finite failure rate and negative latency.
Precondition: Values represent possible flag or programmatic inputs.
Postcondition: Valid configuration passes; each invalid input returns an error.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestDemoConfigValidation(t *testing.T) {
	valid := validateDemoConfig(8081, "v1", 0, 20*time.Millisecond) // Valid default-like configuration.
	if valid != nil {
		t.Fatalf("valid config: %v", valid)
	}
	// testCase holds one independent scenario; the unused index is irrelevant.
	for _, testCase := range []struct {
		port      int           // Candidate loopback port.
		version   string        // Candidate configured version.
		errorRate float64       // Candidate error percentage.
		latency   time.Duration // Candidate latency.
	}{
		{port: 0, version: "v1", errorRate: 0},
		{port: 65536, version: "v1", errorRate: 0},
		{port: 8081, version: " ", errorRate: 0},
		{port: 8081, version: "v1", errorRate: -1},
		{port: 8081, version: "v1", errorRate: 101},
		{port: 8081, version: "v1", errorRate: 0, latency: -time.Second},
	} { // Each invalid setup must fail before server startup.
		if err := validateDemoConfig(testCase.port, testCase.version, testCase.errorRate, testCase.latency); err == nil { // Expected startup validation rejection.
			t.Errorf("accepted invalid configuration: %+v", testCase)
		}
	}
}
