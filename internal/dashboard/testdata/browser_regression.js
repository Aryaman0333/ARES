/*
Assignment: Language Study Project - Part 3
Authors: Aryaman Mehra & Mayur Valecha
Course: CSc 372; Instructor: L. McCann
TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa
Due Date: 12/07/2026
Description: Real-browser regressions for the production polling guard, sibling abort, finite timeout, recovery, persistent command feedback and duplicate-command prevention.
Language: JavaScript (browser); external packages: none.
Execution: ARES_BROWSER_TEST=1 go test ./internal/dashboard -run TestDashboardBrowserRegressions -v, then open the printed URL.
Input: Test-only browser_fixture.js responses and production app.js functions.
Deficiencies: Deterministic fetch fixtures isolate browser lifecycle behavior; real HTTP fault scenarios must also be smoke-tested.
*/
"use strict";

/*
Function: browserTurn
Purpose: Lets queued promise reactions and rendering settle before checking the next assertion.
Precondition: Browser event loop is running.
Postcondition: One timer turn has elapsed; no fixed-duration sleep is used.
Parameters: None.
Returns: Promise resolving on the next event-loop turn.
*/
function browserTurn() {
  // Promise callback supplies resolve (out) to the zero-delay event-loop yield.
  return new Promise((resolve) => window.setTimeout(resolve, 0));
}

/*
Function: waitForFixture
Purpose: Yields until an observable fixture condition is true, allowing native Response.json work to finish.
Precondition: predicate is read-only and becomes true during this bounded test phase.
Postcondition: Returns only after the condition is observed; throws on a stalled fixture.
Parameters: predicate (in) - observable readiness condition.
Returns: Promise resolving when ready.
*/
async function waitForFixture(predicate) {
  const deadline = Date.now() + 2000; // Bounded readiness wait; no assumption about a single event-loop turn.
  while (!predicate()) {
    if (Date.now() >= deadline) throw new Error("fixture readiness timed out");
    await browserTurn();
  }
}

/*
Function: runBrowserRegressions
Purpose: Runs named frontend regressions against the unmodified production script and reports every required result to Go.
Precondition: Production DOM/application and test fetch controls are initialized.
Postcondition: Results are visible in the page and posted through the real fetch API; production sources are never patched by the fixture.
Parameters: None.
Returns: Promise resolving after all assertions or a reported failure.
*/
async function runBrowserRegressions() {
  const results = { sibling_cancel: false, settlement_guard: false, timeout: false, recovery: false, command_feedback: false, duplicate_command: false }; // Required named assertions; omitted/failed cases cannot pass silently.
  const output = document.createElement("pre"); // Visible regression result independent of application notices.
  output.id = "browser-regression-results";
  document.body.prepend(output);
  try {
    await waitForFixture(() => document.getElementById("connection-label").textContent === "API connected"); // Read-only predicate waits for the initial real render.
    await browserTurn(); // Let final settlement release the guard before starting the first scenario.
    browserFixture.mode = "mixed";
    browserFixture.delayAbort = true;
    const failingBatch = refreshDashboard(); // Keep this promise pending while canceled siblings await settlement.
    await waitForFixture(() => browserFixture.pending.length === 2); // Read-only predicate observes both canceled siblings before the guard assertion.
    results.sibling_cancel = browserFixture.pending.length === 2 && browserFixture.active === 2;
    const callsBefore = browserFixture.calls; // Guard must prevent any additional request while siblings are unsettled.
    await refreshDashboard();
    results.settlement_guard = browserFixture.calls === callsBefore;
    for (const release of browserFixture.pending.splice(0)) release(); // Explicitly settle each already-canceled sibling.
    await failingBatch;
    browserFixture.delayAbort = false;
    browserFixture.mode = "hung";
    await refreshDashboard(); // Actual five-second production timer must abort all three stalled requests.
    results.timeout = browserFixture.active === 0 && document.getElementById("notice").textContent.includes("timed out");
    browserFixture.mode = "healthy";
    await browserFixture.intervalCallback(); // Exercise the callback used for automatic one-second recovery.
    results.recovery = browserFixture.intervalMS === 1000 && document.getElementById("connection-label").textContent === "API connected";
    await runCommand("/api/deploy");
    await refreshDashboard();
    const commandSurvived = document.getElementById("notice").textContent.includes("review rejection"); // Successful polling must retain the rejected-command reason.
    browserFixture.mode = "mixed";
    await refreshDashboard();
    const bothVisible = document.getElementById("notice").textContent.includes("review rejection") && document.getElementById("notice").textContent.includes("review status failure"); // Connection and command feedback coexist.
    browserFixture.mode = "healthy";
    await refreshDashboard();
    results.command_feedback = commandSurvived && bothVisible && document.getElementById("notice").textContent.includes("review rejection") && !document.getElementById("notice").textContent.includes("review status failure");
    browserFixture.rejectCommands = false;
    browserFixture.holdCommand = true;
    const commandCallsBefore = browserFixture.commandCalls; // Baseline for duplicate-submission assertions.
    const command = runCommand("/api/reset"); // First command remains pending until the fixture releases it.
    await runCommand("/api/reset");
    await refreshDashboard();
    const controlsDisabled = [...document.querySelectorAll(".button")].every((button) => button.disabled); // button (in) is one action whose state must remain disabled during the pending command.
    results.duplicate_command = browserFixture.commandCalls === commandCallsBefore + 1 && controlsDisabled;
    browserFixture.releaseCommand();
    await command;
    results.command_feedback = results.command_feedback && document.getElementById("notice").textContent === "";
    output.textContent = JSON.stringify(results, null, 2);
  } catch (failure) { // failure is the actual assertion or fixture error reported to the browser and Go test.
    output.textContent = `Browser regression failure: ${failure.message}\n${JSON.stringify(results, null, 2)}`;
  }
  await browserFixture.realFetch("/review/report", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(results) });
}

runBrowserRegressions();
