/*
Assignment: Language Study Project - Part 3; Authors: Aryaman Mehra & Mayur Valecha; Course: CSc 372; Instructor: L. McCann; TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa; Due Date: 12/07/2026.
Description: Polls the real local dashboard API, renders rollout and metrics snapshots using safe text nodes, and dispatches guarded commands.
Language: JavaScript (vanilla, browser). External packages: none. Execution: embedded and served from /app.js. Input: documented dashboard JSON API. Deficiencies: browser verification is pending.
*/
"use strict";

/*
Function: element
Purpose: Looks up one dashboard element by its stable identifier.
Precondition: The index.html element exists.
Postcondition: The DOM is not changed.
Parameters: id (in) - element identifier.
Returns: matching HTMLElement.
*/
function element(id) {
  return document.getElementById(id);
}

/*
Function: requestJSON
Purpose: Requests one same-origin JSON endpoint and rejects non-success or invalid JSON responses.
Precondition: path is a same-origin API path.
Postcondition: Response body is consumed once.
Parameters: path (in) - API path.
  options (in) - optional fetch request settings.
Returns: Promise resolving to the parsed response value.
*/
async function requestJSON(path, options) {
  const response = await fetch(path, { cache: "no-store", ...options }); // Actual no-cache API response.
  const payload = await response.json(); // Parsed server response or documented JSON error.
  if (!response.ok) {
    throw new Error(payload.error || `Request failed (${response.status})`);
  }
  return payload;
}

/*
Function: formatNumber
Purpose: Displays finite numeric data with locale grouping and sensible precision.
Precondition: value is a number or number-like API value.
Postcondition: No source value is changed.
Parameters: value (in) - numeric metric.
  digits (in) - maximum decimal places.
Returns: Readable number or em dash for absent/non-finite values.
*/
function formatNumber(value, digits) {
  const numeric = Number(value); // Numeric representation of the API field.
  return Number.isFinite(numeric) ? numeric.toLocaleString(undefined, { maximumFractionDigits: digits }) : "—";
}

/*
Function: renderBackend
Purpose: Renders one backend's counts, error rate, latency and evidence status.
Precondition: metrics is a BackendMetrics JSON object and prefix names a card.
Postcondition: Text and classes reflect the latest real snapshot.
Parameters: prefix (in) - stable or canary element prefix.
  metrics (in) - backend metrics snapshot.
Returns: None.
*/
function renderBackend(prefix, metrics) {
  element(`${prefix}-requests`).textContent = formatNumber(metrics.requests, 0);
  element(`${prefix}-errors`).textContent = formatNumber(metrics.errors, 0);
  element(`${prefix}-rate`).textContent = `${formatNumber(metrics.error_rate, 1)}%`;
  element(`${prefix}-latency`).textContent = `${formatNumber(metrics.avg_latency_ms, 1)} ms`;
  const note = element(`${prefix}-health`); // Evidence note for this backend.
  const requests = Number(metrics.requests); // Completed request count.
  const failures = Number(metrics.errors); // Completed failure count.
  note.className = "health-note";
  if (!requests) {
    note.textContent = "No requests yet · health unknown";
    note.classList.add("unknown");
  } else if (!failures) {
    note.textContent = "No observed HTTP 5xx or transport failures";
    note.classList.add("healthy");
  } else {
    note.textContent = `${formatNumber(failures, 0)} failed completed request${failures === 1 ? "" : "s"}`;
    note.classList.add("unhealthy");
  }
}

/*
Function: renderEvents
Purpose: Creates a timestamped event list without parsing untrusted strings as HTML.
Precondition: events is an array of DeploymentEvent JSON values.
Postcondition: The event list contains only text nodes and time elements.
Parameters: events (in) - oldest-first event history.
Returns: None.
*/
function renderEvents(events) {
  const list = element("event-list"); // Event list container.
  list.replaceChildren();
  element("event-count").textContent = `${events.length} event${events.length === 1 ? "" : "s"}`;
  if (!events.length) {
    const empty = document.createElement("li"); // Empty-history hint.
    empty.className = "empty-event";
    empty.textContent = "No deployment events yet.";
    list.append(empty);
    return;
  }
  for (const event of [...events].reverse()) { // Newest events are easiest to scan at the top.
    const item = document.createElement("li"); // One event row.
    const stamp = document.createElement("time"); // Human-readable event timestamp.
    const message = document.createElement("span"); // Safe untrusted event text.
    const date = new Date(event.timestamp); // Browser date representation.
    stamp.className = "event-time";
    stamp.dateTime = event.timestamp;
    stamp.textContent = Number.isNaN(date.valueOf()) ? event.timestamp : date.toLocaleString();
    message.className = "event-message";
    message.textContent = event.message;
    item.append(stamp, message);
    list.append(item);
  }
}

/*
Function: renderSnapshots
Purpose: Applies status and metrics snapshots to dashboard labels, bars, state and controls.
Precondition: status and metrics conform to Section 4 JSON schemas.
Postcondition: All visible values are derived from the supplied live snapshots.
Parameters: status (in) - current deployment status.
  metrics (in) - current live metrics.
Returns: None.
*/
function renderSnapshots(status, metrics) {
  const candidateWeight = Math.max(0, Math.min(100, Number(status.canary_weight) || 0)); // Clamped intended candidate percentage.
  const stableWeight = Math.max(0, Math.min(100, Number(status.stable_weight) || 0)); // Clamped intended stable percentage.
  element("state-value").textContent = status.state.replaceAll("_", " ") || "Unknown";
  element("reason-value").textContent = status.reason || "No additional state reason.";
  element("stage-pill").textContent = `Stage ${status.stage || 0} of 4`;
  element("stable-weight").textContent = `${stableWeight}%`;
  element("canary-weight").textContent = `${candidateWeight}%`;
  element("stable-bar").style.width = `${stableWeight}%`;
  element("canary-bar").style.width = `${candidateWeight}%`;
  element("rps-value").textContent = formatNumber(metrics.requests_per_second, 1);
  renderBackend("stable", metrics.stable);
  renderBackend("canary", metrics.canary);
  element("stage-requests").textContent = formatNumber(metrics.stage_canary.requests, 0);
  element("stage-errors").textContent = formatNumber(metrics.stage_canary.errors, 0);
  element("stage-rate").textContent = `${formatNumber(metrics.stage_canary.error_rate, 1)}%`;
  element("stage-latency").textContent = `${formatNumber(metrics.stage_canary.avg_latency_ms, 1)} ms`;
  const rolling = status.state === "rolling_out"; // Whether candidate weight changes are in progress.
  element("deploy-button").disabled = rolling || status.state === "promoted";
  element("rollback-button").disabled = !rolling && status.state !== "promoted";
  element("reset-button").disabled = rolling;
  element("state-card").dataset.state = status.state;
}

let pollInProgress = false; // Prevents overlapping one-second polling requests.
let commandInProgress = false; // Prevents duplicate state-changing submissions.

/*
Function: refreshDashboard
Purpose: Polls status, metrics and event history in parallel and presents disconnected state on failure.
Precondition: Dashboard DOM and same-origin API are available.
Postcondition: The UI reflects one completed poll; overlapping polls are skipped.
Parameters: None.
Returns: Promise resolving after the poll settles.
*/
async function refreshDashboard() {
  if (pollInProgress) return;
  pollInProgress = true;
  try {
    const [status, metrics, events] = await Promise.all([requestJSON("/api/status"), requestJSON("/api/metrics"), requestJSON("/api/events")]); // Coherent-enough live API read set.
    renderSnapshots(status, metrics);
    renderEvents(events);
    element("connection-dot").className = "dot online";
    element("connection-label").textContent = "API connected";
    element("updated-at").textContent = `Updated ${new Date().toLocaleTimeString()}`;
    element("notice").textContent = "";
  } catch (failure) {
    element("connection-dot").className = "dot offline";
    element("connection-label").textContent = "API unavailable";
    element("updated-at").textContent = "Live data is stale";
    element("notice").textContent = failure.message;
    for (const button of document.querySelectorAll(".button")) button.disabled = true; // Unknown state makes controls unavailable until a fresh snapshot succeeds.
  } finally {
    pollInProgress = false;
  }
}

/*
Function: runCommand
Purpose: Dispatches one command and immediately refreshes snapshots when it succeeds.
Precondition: endpoint is one documented POST command route.
Postcondition: Duplicate submissions are blocked and command failures are shown safely.
Parameters: endpoint (in) - command route.
Returns: Promise resolving after command and refresh complete.
*/
async function runCommand(endpoint) {
  if (commandInProgress) return;
  commandInProgress = true;
  for (const button of document.querySelectorAll(".button")) button.disabled = true;
  try {
    await requestJSON(endpoint, { method: "POST" });
    await refreshDashboard();
  } catch (failure) {
    element("notice").textContent = failure.message;
  } finally {
    commandInProgress = false;
    await refreshDashboard();
  }
}

element("deploy-button").addEventListener("click", () => runCommand("/api/deploy"));
element("rollback-button").addEventListener("click", () => runCommand("/api/rollback"));
element("reset-button").addEventListener("click", () => runCommand("/api/reset"));
refreshDashboard();
window.setInterval(refreshDashboard, 1000);
