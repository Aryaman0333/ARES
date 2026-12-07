/*
Assignment: Language Study Project - Part 3
Authors: Aryaman Mehra & Mayur Valecha
Course: CSc 372; Instructor: L. McCann
TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa
Due Date: 12/07/2026
Description: Test-only fetch controls loaded before the production dashboard script. Real AbortSignals govern pending responses; delayed rejection gates prove the polling guard waits for settlement.
Language: JavaScript (browser); external packages: none.
Execution: TestDashboardBrowserRegressions serves this file only in its opt-in fixture.
Input: Production API calls and regression-script mode changes.
Deficiencies: Responses are disclosed fixtures, not real engine metrics. Not embedded in production.
*/
"use strict";

const browserFixture = { // Isolated test controls; these values are never production metrics.
  realFetch: window.fetch.bind(window), // Actual fetch retained only to submit the report to the Go test server.
  mode: "healthy", // healthy, mixed or hung response behavior.
  delayAbort: false, // Holds rejected siblings until the test explicitly releases them.
  pending: [], // Rejection callbacks waiting for controlled settlement.
  active: 0, // Unsettled fixture requests.
  calls: 0, // Total fixture API requests, used to detect forbidden overlapping batches.
  commandCalls: 0, // Actual calls to the fixture's POST response path.
  rejectCommands: true, // Whether commands return the explicit rejected-command reason.
  holdCommand: false, // Whether one command waits for explicit release.
  releaseCommand: null, // Completion callback for the controlled pending command.
  intervalCallback: null, // Production polling callback retained for deterministic recovery checks.
  intervalMS: 0, // Actual period requested by the production application.
};

/*
Function: fixtureResponse
Purpose: Supplies a JSON response with the exact frozen snapshot or error schema.
Precondition: path is a known fixture API endpoint.
Postcondition: No engine or external resource is modified.
Parameters: path (in) - requested endpoint; command (in) - whether this is a POST response.
Returns: JSON-compatible Response object.
*/
function fixtureResponse(path, command) {
  const status = { state: "idle", stable_weight: 100, canary_weight: 0, stage: 0, generation: 0, reason: "Browser regression fixture; no engine connected" }; // Explicit test-only state.
  const backend = { requests: 0, errors: 0, error_rate: 0, avg_latency_ms: 0 }; // Zero-sample test-only measurements.
  let payload = status; // Selected frozen JSON value.
  let code = 200; // Actual fixture response status.
  if (command && browserFixture.rejectCommands) {
    payload = { error: "review rejection: cannot deploy" };
    code = 409;
  } else if (path === "/api/status" && browserFixture.mode === "mixed") {
    payload = { error: "review status failure" };
    code = 500;
  } else if (path === "/api/metrics") {
    payload = { stable: backend, canary: backend, stage_canary: backend, requests_per_second: 0 };
  } else if (path === "/api/events") {
    payload = [];
  }
  return new Response(JSON.stringify(payload), { status: code, headers: { "Content-Type": "application/json" } });
}

/*
Function: fixtureFetch
Purpose: Models successful, failed and stalled fetches with real signal cancellation and optional delayed settlement.
Precondition: options contains the production signal for polling requests.
Postcondition: Each request increments/decrements active exactly once; no network request is sent.
Parameters: path (in) - API route; options (in) - request settings and AbortSignal.
Returns: Promise settling under the selected response mode.
*/
function fixtureFetch(path, options = {}) {
  browserFixture.calls++;
  const command = options.method === "POST"; // Commands use a separately controlled path.
  if (command) {
    browserFixture.commandCalls++;
    if (browserFixture.holdCommand) {
      // Promise callback captures resolve (out) so the regression can finish a pending command explicitly.
      return new Promise((resolve) => { browserFixture.releaseCommand = () => resolve(fixtureResponse(path, true)); });
    }
    return Promise.resolve(fixtureResponse(path, true));
  }
  const stalls = browserFixture.mode === "hung" || (browserFixture.mode === "mixed" && path !== "/api/status"); // Mixed failures leave two sibling responses pending.
  if (!stalls) return Promise.resolve(fixtureResponse(path, false));
  browserFixture.active++;
  /*
  Function: stalled fetch promise callback
  Purpose: Wires real AbortSignal cancellation to an optionally deferred rejection.
  Precondition: This request has incremented active.
  Postcondition: Abort cleanup removes the listener and decrements active exactly once.
  Parameters: resolve (out) - unused success callback; reject (out) - abort rejection; captured options (in) - signal.
  Returns: None.
  */
  return new Promise((resolve, reject) => {
    /*
    Function: abortFixtureRequest
    Purpose: Finishes one canceled fixture request after optional settlement gating.
    Precondition: This fixture receives only one abort notification.
    Postcondition: Active count decreases and the request rejects with AbortError.
    Parameters: Captured options (in) - signal; reject (out) - promise rejection.
    Returns: None.
    */
    function abortFixtureRequest() {
      options.signal.removeEventListener("abort", abortFixtureRequest);
      /*
      Function: finishFixtureAbort
      Purpose: Settles the abort at the test-selected point.
      Precondition: Called once, directly or by the regression gate.
      Postcondition: One request is no longer active.
      Parameters: Captured reject (out) - promise rejection.
      Returns: None.
      */
      function finishFixtureAbort() {
        browserFixture.active--;
        reject(new DOMException("fixture aborted", "AbortError"));
      }
      if (browserFixture.delayAbort) browserFixture.pending.push(finishFixtureAbort);
      else finishFixtureAbort();
    }
    if (options.signal.aborted) abortFixtureRequest();
    else options.signal.addEventListener("abort", abortFixtureRequest, { once: true });
  });
}

/*
Function: capturePollInterval
Purpose: Captures the real production callback while suppressing nondeterministic interval ticks in this test fixture only.
Precondition: Called by production application initialization.
Postcondition: Tests may invoke the captured callback explicitly without overlapping real timers.
Parameters: callback (in) - production refresh function; milliseconds (in) - production period.
Returns: Fixture interval identifier.
*/
function capturePollInterval(callback, milliseconds) {
  browserFixture.intervalCallback = callback;
  browserFixture.intervalMS = milliseconds;
  return 1;
}

window.fetch = fixtureFetch;
window.setInterval = capturePollInterval;
