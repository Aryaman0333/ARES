/*
Assignment: Language Study Project - Part 3
Author: Aryaman Mehra & Mayur Valecha
Course: CSc 372
Instructor: L. McCann
TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa
Due Date: 12/07/2026

Description: Hosts an opt-in browser regression fixture around the actual embedded dashboard HTML and JavaScript. Test-only fetch gates exercise cancellation, settlement, recovery, persistent feedback and duplicate-command prevention without a JavaScript runtime dependency.
Language: Go 1.27.4 (verified toolchain); Go 1.20 baseline, older toolchain execution unverified.
Ex. Packages: encoding/json, net/http, net/http/httptest, os, strings, testing, time (standard library and repository packages only).
Execution: ARES_BROWSER_TEST=1 go test ./internal/dashboard -run TestDashboardBrowserRegressions -v; open the printed loopback URL in a browser.
Compilation: go test ./internal/dashboard
Input: Browser visiting the printed URL and reporting fixture assertions.
Deficiencies: Skipped unless explicitly enabled because Go cannot launch a browser portably using only the standard library. This checks frontend behavior with disclosed test responses, not integrated rollout behavior.
*/
package dashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

/*
Function: TestDashboardBrowserRegressions
Purpose: Runs opt-in regressions in a real browser using the production dashboard script and test-only fetch controls.
Precondition: A browser can visit the printed local URL when ARES_BROWSER_TEST=1.
Postcondition: Browser assertions are checked, the server closes, and fixture scripts are never embedded in production.
Parameters: t (in-out) - test reporter.
Returns: None.
*/
func TestDashboardBrowserRegressions(t *testing.T) {
	if os.Getenv("ARES_BROWSER_TEST") != "1" {
		t.Skip("opt-in: set ARES_BROWSER_TEST=1 and open the printed browser URL")
	}
	page, err := dashboardAssets.ReadFile("web/index.html") // Actual production page and embedded read failure.
	if err != nil {
		t.Fatal(err)
	}
	html := strings.Replace(string(page), `<script src="/app.js" defer></script>`, `<script src="/review/browser_fixture.js"></script><script src="/app.js" defer></script><script src="/review/browser_regression.js" defer></script>`, 1) // Install fetch controls before the actual application starts.
	reports := make(chan map[string]bool, 1)                                                                                                                                                                                                // Browser's final named assertions, transferred without shared mutable maps.
	handler := New(newFakeEngine())                                                                                                                                                                                                         // Actual asset handler and concurrent-safe HTTP contract fixture.
	/*
		Function: browser fixture HTTP callback
		Purpose: Serves production assets plus opt-in test scripts and receives browser results.
		Precondition: Captured HTML, handler and reports channel are initialized.
		Postcondition: Only explicit test routes differ from the production handler.
		Parameters: response (out) - real HTTP response; request (in) - browser request; captured reports (out) - completed assertions; html and handler (in) - fixture content.
		Returns: None.
	*/
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch request.URL.Path {
		case "/":
			response.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = response.Write([]byte(html))
		case "/review/browser_fixture.js", "/review/browser_regression.js":
			name := strings.TrimPrefix(request.URL.Path, "/review/") // One of two exact test-owned filenames.
			content, readError := os.ReadFile("testdata/" + name)    // Local test script and read failure.
			if readError != nil {
				http.Error(response, "fixture unavailable", http.StatusInternalServerError)
				return
			}
			response.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			_, _ = response.Write(content)
		case "/review/report":
			if request.Method != http.MethodPost {
				response.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			var result map[string]bool                                                            // Completed assertions decoded from the browser fixture.
			if decodeError := json.NewDecoder(request.Body).Decode(&result); decodeError != nil { // Browser report decoding failure.
				http.Error(response, "invalid report", http.StatusBadRequest)
				return
			}
			select {
			case reports <- result:
				response.WriteHeader(http.StatusNoContent)
			default:
				response.WriteHeader(http.StatusConflict)
			}
		default:
			handler.ServeHTTP(response, request)
		}
	})) // Real local server, closed when the browser completes or the bounded wait fails.
	defer server.Close()
	t.Logf("Browser regression URL: %s", server.URL)
	select {
	case report := <-reports: // Fully settled browser test results.
		for _, name := range []string{"sibling_cancel", "settlement_guard", "timeout", "recovery", "command_feedback", "duplicate_command"} { // Required assertion names; omitted results cannot pass silently.
			if !report[name] {
				t.Errorf("browser regression failed: %s", name)
			}
		}
	case <-time.After(90 * time.Second):
		t.Fatal("browser did not report within 90 seconds")
	}
}
