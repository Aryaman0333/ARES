/*
Assignment: Language Study Project - Part 3
Author: Aryaman Mehra & Mayur Valecha
Course: CSc 372
Instructor: L. McCann
TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa
Due Date: 12/07/2026

Description: Checks the frozen CLI and transactional listener ownership, then
exercises normal, failed and bounded forced shutdown over real local connections.
Channels synchronize in-flight work; deadlines bound failures without assuming dispatch speed.
Language: Go 1.27.4; Go 1.20 language baseline (older toolchain execution unverified).
Ex. Packages: bytes, context, errors, io, net, net/http, net/http/httptest,
strings, testing, time, ares/internal/engine (standard library and repository only).
Execution: go test . -v; go test -race .
Compilation: go test -c -o /tmp/ares-root.test .
Input: Local ephemeral listeners, command argument tables and controlled HTTP handlers.
Deficiencies: Signal registration is exercised by the actual executable rehearsal;
tests cancel the same application context directly. No external network required.
*/
package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ares/internal/engine"
)

/*
Function: TestCLIContract
Purpose: Verifies exact defaults, every override, help success and rejection before startup.
Precondition: None.
Postcondition: Invalid arguments never start workers or bind fixed ports.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestCLIContract(t *testing.T) {
	config, err := parseConfig(nil, io.Discard) // Frozen defaults and parse result.
	if err != nil {
		t.Fatal(err)
	}
	if config.StableURL() != "http://127.0.0.1:8081" || config.CanaryURL() != "http://127.0.0.1:8082" || config.ProxyAddress() != "127.0.0.1:8080" || config.AdminAddress() != "127.0.0.1:9090" || config.StageInterval() != 10*time.Second || config.MinimumSamples() != 50 || config.ErrorThreshold() != 5 || config.BackendTimeout() != 3*time.Second || config.StageTimeout() != 60*time.Second {
		t.Fatalf("unexpected defaults: %#v", config)
	}
	config, err = parseConfig([]string{"--stable", "https://stable.example", "--canary", "https://candidate.example", "--proxy-addr", "127.0.0.1:40001", "--admin-addr", "127.0.0.1:40002", "--stage-interval", "20ms", "--min-samples", "7", "--error-threshold", "2.5", "--backend-timeout", "1s", "--stage-timeout", "4s"}, io.Discard)
	if err != nil || config.StableURL() != "https://stable.example" || config.CanaryURL() != "https://candidate.example" || config.ProxyAddress() != "127.0.0.1:40001" || config.AdminAddress() != "127.0.0.1:40002" || config.StageInterval() != 20*time.Millisecond || config.MinimumSamples() != 7 || config.ErrorThreshold() != 2.5 || config.BackendTimeout() != time.Second || config.StageTimeout() != 4*time.Second {
		t.Fatalf("override mismatch: %#v, %v", config, err)
	}
	for _, help := range []string{"--help", "-h"} { // Both supported successful help spellings.
		var output bytes.Buffer                                                                                                                              // Captured usage text.
		if code := runCommand(context.Background(), []string{help}, io.Discard, &output); code != 0 || !strings.Contains(output.String(), "stage-timeout") { // Actual exit status and complete usage.
			t.Fatalf("help %s: code %d, %s", help, code, output.String())
		}
	}
	for _, arguments := range [][]string{{"extra"}, {"--", "extra"}, {"--unknown"}, {"--min-samples", "-1"}, {"--min-samples", "0"}, {"--stable", "http://127.0.0.1:8080"}, {"--error-threshold", "NaN"}, {"--stage-interval", "0"}, {"--stage-timeout", "1s"}, {"--admin-addr", "127.0.0.1:8080"}} { // Invalid syntax and representative engine validation failures.
		var diagnostics bytes.Buffer                                                                                            // Meaningful rejection explanation.
		if code := runCommand(context.Background(), arguments, io.Discard, &diagnostics); code != 2 || diagnostics.Len() == 0 { // Invalid-input exit code and diagnostic assertion.
			t.Fatalf("arguments %q: code %d, %s", arguments, code, diagnostics.String())
		}
	}
}

/*
Function: TestPartialListenerFailure
Purpose: Proves real second-listener failure closes the first acquired socket and reports startup failure.
Precondition: Local loopback listeners are available.
Postcondition: No application workers start and no customer listener remains open.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestPartialListenerFailure(t *testing.T) {
	proxy := testListener(t) // Preacquired customer socket, transferred to the startup transaction.
	defer proxy.Close()
	occupied := testListener(t) // Actual occupied admin address makes the second net.Listen fail.
	defer occupied.Close()
	config := engine.NewConfig("http://stable.example", "http://candidate.example", proxy.Addr().String(), occupied.Addr().String(), time.Second, 1, 5, time.Second, time.Second) // Valid config, so only binding can fail.
	deployment, err := engine.New(config)                                                                                                                                         // Actual engine, with no background workers.
	if err != nil {
		t.Fatal(err)
	}
	calls := 0 // Sequential acquisition count; startup does not invoke this concurrently.
	/*
	 Function: listener acquisition callback
	 Purpose: Transfers the held first listener, then attempts the real conflicting admin bind.
	 Precondition: Called sequentially by openApplication.
	 Postcondition: The second acquisition fails with an actual bind error.
	 Parameters: network, address (in) - requested bind; captured calls (in/out), proxy (in) - acquisition fixture.
	 Returns: Listener or real bind error.
	*/
	app, err := openApplication(config, deployment, func(network, address string) (net.Listener, error) {
		calls++
		if calls == 1 {
			return proxy, nil
		}
		return net.Listen(network, address)
	}) // Unstarted result and contextual admin failure.
	if app != nil || err == nil || !strings.Contains(err.Error(), "admin listener") || calls != 2 {
		t.Fatalf("partial startup: %v, %v, calls=%d", app, err, calls)
	}
	replacement, err := net.Listen("tcp", proxy.Addr().String()) // Rebinding proves closure, without relying on connection timing.
	if err != nil {
		t.Fatalf("proxy listener leaked: %v", err)
	}
	replacement.Close()
	var diagnostics bytes.Buffer                                                                                                                               // Public command's startup error text.
	arguments := []string{"--proxy-addr", occupied.Addr().String(), "--admin-addr", proxy.Addr().String()}                                                     // First bind must also report cleanly.
	if code := runCommand(context.Background(), arguments, io.Discard, &diagnostics); code != 1 || !strings.Contains(diagnostics.String(), "proxy listener") { // CLI startup failure status.
		t.Fatalf("startup reporting: code %d, %s", code, diagnostics.String())
	}
}

/*
Function: testListener
Purpose: Reserves an actual ephemeral IPv4 loopback socket.
Precondition: Local sockets may be opened.
Postcondition: Caller owns closure; no port reservation race is introduced.
Parameters: t (in/out) - test reporter.
Returns: Held listener with a nonzero port.
*/
func testListener(t *testing.T) net.Listener {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0") // Held socket and bind error.
	if err != nil {
		t.Fatal(err)
	}
	return listener
}

/*
Function: awaitApplication
Purpose: Joins a lifecycle result within a bounded test deadline.
Precondition: done receives one application run result.
Postcondition: Failure cannot hang the test suite indefinitely.
Parameters: t (in/out) - reporter; done (in) - result channel.
Returns: Actual lifecycle result.
*/
func awaitApplication(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done: // Joined application result.
		return err
	case <-time.After(3 * time.Second):
		t.Fatal("application did not stop within three seconds")
		return nil
	}
}

/*
Function: TestApplicationCancellation
Purpose: Verifies graceful active-request draining, forced deadline handling, controller completion and closed listeners.
Precondition: Local sockets may be opened.
Postcondition: Every request/serving worker is joined and all backend fixtures close.
Parameters: t (in/out) - reporter.
Returns: None.
*/
func TestApplicationCancellation(t *testing.T) {
	for _, force := range []bool{false, true} { // Graceful release versus deliberately stalled active request.
		entered := make(chan struct{}) // Signals confirmed backend dispatch, independent of machine speed.
		release := make(chan struct{}) // Controls request completion after application cancellation.
		/*
		  Function: active backend callback
		  Purpose: Holds a dispatched request until released or its client connection is canceled.
		  Precondition: Exactly one proxy request is issued.
		  Postcondition: Handler exits on either test release or forced connection closure.
		  Parameters: response (out), request (in) - HTTP exchange; captured entered (out), release (in) - synchronization.
		  Returns: None.
		*/
		backend := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
			close(entered)
			select {
			case <-release:
				_, _ = response.Write([]byte("complete"))
			case <-request.Context().Done():
			}
		})) // Controlled real stable backend.
		defer backend.Close()                                                                                            // Failure-path cleanup also covers assertions before normal teardown.
		app, proxy, admin := testApplication(t, backend.URL, "http://127.0.0.1:1", 100*time.Millisecond, 2, time.Second) // Real wired application and origins.
		app.grace = time.Second
		if force {
			app.grace = 100 * time.Millisecond
		}
		ctx, cancel := context.WithCancel(context.Background()) // Application cancellation control.
		defer cancel()                                          // Stop lifecycle workers even if an assertion exits this test early.
		done := make(chan error, 1)                             // Joined lifecycle result.
		/*
		  Function: application callback
		  Purpose: Runs the actual lifecycle while the test controls a live request.
		  Precondition: app is new.
		  Postcondition: done receives the complete shutdown result.
		  Parameters: Captured app (in/out), ctx (in), done (out) - lifecycle fixture.
		  Returns: None.
		*/
		go func() { done <- app.run(ctx) }()
		requestDone := make(chan error, 1) // Complete client outcome, joined below.
		/*
		  Function: request callback
		  Purpose: Issues one real proxy request and consumes its complete body.
		  Precondition: app listeners have already been acquired.
		  Postcondition: Response body closes and client result is delivered.
		  Parameters: Captured proxy (in), requestDone (out) - real client exchange.
		  Returns: None.
		*/
		go func() {
			client := &http.Client{Timeout: 2 * time.Second} // Bounded independent client.
			response, err := client.Get(proxy)               // Actual customer response and dispatch/read failure.
			if err == nil {
				_, err = io.Copy(io.Discard, response.Body)
				response.Body.Close()
			}
			requestDone <- err
		}()
		select {
		case <-entered:
		case <-time.After(2 * time.Second):
			cancel()
			t.Fatal("backend never dispatched")
		}
		cancel()
		if !force {
			close(release)
		}
		err := awaitApplication(t, done) // Must include serving/controller termination.
		if force && !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("forced shutdown error = %v", err)
		}
		if !force && err != nil {
			t.Errorf("graceful shutdown: %v", err)
		}
		select {
		case requestError := <-requestDone: // Joined client completion.
			if !force && requestError != nil {
				t.Errorf("graceful request failed: %v", requestError)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("request leaked")
		}
		if force {
			close(release)
		}
		backend.Close()
		for _, origin := range []string{proxy, admin} { // Both serving addresses must be closed after run returns.
			connection, dialError := net.DialTimeout("tcp", strings.TrimPrefix(origin, "http://"), 100*time.Millisecond) // Actual post-shutdown connection attempt.
			if dialError == nil {
				connection.Close()
				t.Errorf("listener remained open: %s", origin)
			}
		}
	}
}

/*
Function: TestUnexpectedServerFailure
Purpose: Proves an unexpected admin listener failure cancels the controller and closes the customer server.
Precondition: Local listeners are available.
Postcondition: All application workers are joined and the sibling socket can be rebound.
Parameters: t (in/out) - reporter.
Returns: None.
*/
func TestUnexpectedServerFailure(t *testing.T) {
	app, _, _ := testApplication(t, "http://stable.example", "http://candidate.example", time.Second, 1, time.Second) // Fully wired real engine.
	done := make(chan error, 1)                                                                                       // Lifecycle result after induced listener failure.
	/*
	 Function: failing application callback
	 Purpose: Runs the lifecycle while a listener is deliberately closed.
	 Precondition: app is unstarted.
	 Postcondition: done receives the coordinated shutdown result.
	 Parameters: Captured app (in/out), done (out) - test lifecycle.
	 Returns: None.
	*/
	go func() { done <- app.run(context.Background()) }()
	app.listeners[1].Close()
	if err := awaitApplication(t, done); err == nil || !strings.Contains(err.Error(), "admin server") { // Unexpected server result must remain visible.
		t.Fatalf("unexpected failure not reported: %v", err)
	}
	replacement, err := net.Listen("tcp", app.listeners[0].Addr().String()) // Proves sibling socket cleanup.
	if err != nil {
		t.Fatal(err)
	}
	replacement.Close()
}
