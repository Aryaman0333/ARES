/*
Assignment: Language Study Project - Part 3
Author: Aryaman Mehra & Mayur Valecha
Course: CSc 372
Instructor: L. McCann
TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa
Due Date: 12/07/2026

Description: Tests aggregate arithmetic, bounded recent-rate buckets, detached snapshots and reset/stage attribution with controlled times and concurrent recording.
Language: Go 1.27.4; Go 1.20 language baseline (older toolchain execution unverified).
Ex. Packages: sync, testing, time (standard library only).
Execution: go test ./internal/engine -v; library, no standalone executable.
Compilation: go test -c ./internal/engine
Input: Deterministic fixtures and local httptest servers; no external network.
Deficiencies: Direct record calls are unit-test outcome fixtures only; production recording occurs only after actual proxy handling. Recent-rate precision is one millisecond; integration HTTP cases are in proxy tests.
*/
package engine

import (
	"sync"
	"testing"
	"time"
)

/*
Function: TestMetricsAggregates
Purpose: Checks zero samples, percentages, latency averages and both original backend identities.
Precondition: None.
Postcondition: Test reports failures and cleans up local resources.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestMetricsAggregates(t *testing.T) {
	engine := mustEngine(t, testConfig()) // Empty coherent engine.
	empty := engine.Metrics()             // Zero-sample snapshot.
	if empty.Stable().Requests() != 0 || empty.Stable().ErrorRate() != 0 || empty.Stable().AvgLatencyMS() != 0 || empty.RequestsPerSecond() != 0 {
		t.Fatalf("nonzero empty metrics: %v", empty)
	}
	now := time.Now() // Shared deterministic completion instant.
	engine.record(routeSelection{backend: 0}, false, 10*time.Millisecond, now)
	engine.record(routeSelection{backend: 0}, true, 30*time.Millisecond, now)
	engine.record(routeSelection{backend: 1}, true, 15*time.Millisecond, now)
	metrics := engine.Metrics() // Detached aggregates calculated from actual recorded fixture outcomes.
	if metrics.Stable().Requests() != 2 || metrics.Stable().Errors() != 1 || metrics.Stable().ErrorRate() != 50 || metrics.Stable().AvgLatencyMS() != 20 {
		t.Errorf("stable: %v", metrics.Stable())
	}
	if metrics.Canary().Requests() != 1 || metrics.Canary().ErrorRate() != 100 || metrics.Canary().AvgLatencyMS() != 15 {
		t.Errorf("canary: %v", metrics.Canary())
	}
	if metrics.StageCanary().Requests() != 0 {
		t.Fatal("non-stage traffic entered stage counters")
	}
	engine.record(routeSelection{backend: 0}, false, time.Millisecond, now)
	if metrics.Stable().Requests() != 2 {
		t.Fatal("snapshot changed after further recording")
	}
}

/*
Function: TestMetricsStageAndResetIsolation
Purpose: Checks earlier-stage outcomes stay cumulative, earlier rollout generations are excluded from stage metrics, and reset epochs discard old outcomes.
Precondition: None.
Postcondition: Test reports failures and cleans up local resources.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestMetricsStageAndResetIsolation(t *testing.T) {
	engine := mustEngine(t, testConfig()) // Fresh attribution fixture.
	engine.mutex.Lock()
	engine.generation, engine.stage, engine.state = 1, 2, "rolling_out"
	engine.mutex.Unlock()
	now := time.Now() // Deterministic completion timestamp.
	engine.record(routeSelection{backend: 1, generation: 1, stage: 1}, true, time.Millisecond, now)
	engine.record(routeSelection{backend: 1, generation: 0, stage: 2}, true, time.Millisecond, now)
	engine.record(routeSelection{backend: 1, generation: 1, stage: 2}, false, 3*time.Millisecond, now)
	metrics := engine.Metrics() // Snapshot across retained cumulative and isolated stage counters.
	if metrics.Canary().Requests() != 3 || metrics.Canary().Errors() != 2 || metrics.StageCanary().Requests() != 1 || metrics.StageCanary().Errors() != 0 {
		t.Fatalf("stage attribution: %v", metrics)
	}
	engine.mutex.Lock()
	engine.resetEpoch++
	engine.counters = [2]metricCounter{}
	engine.stageCounter = metricCounter{}
	engine.rateBuckets = [1000]rateBucket{}
	engine.mutex.Unlock()
	engine.record(routeSelection{backend: 1, generation: 1, stage: 2}, true, time.Second, now)
	if metrics := engine.Metrics(); metrics.Canary().Requests() != 0 || metrics.StageCanary().Requests() != 0 || metrics.RequestsPerSecond() != 0 { // Detached post-reset metrics, checked for stale completions.
		t.Fatalf("old reset completion leaked: %v", metrics)
	} // Post-reset detached snapshot.
	engine.record(routeSelection{backend: 0, resetEpoch: 1}, false, time.Millisecond, now)
	if engine.Metrics().Stable().Requests() != 1 {
		t.Fatal("new-epoch request was discarded")
	}
}

/*
Function: TestMetricsRecentRate
Purpose: Verifies bounded millisecond-window boundaries, bucket rollover and expiration without sleeps.
Precondition: None.
Postcondition: Test reports failures and cleans up local resources.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestMetricsRecentRate(t *testing.T) {
	engine := mustEngine(t, testConfig()) // Isolated fixed rate ring.
	now := time.UnixMilli(1000000)        // Exact deterministic millisecond boundary.
	engine.record(routeSelection{}, false, time.Millisecond, now.Add(-999*time.Millisecond))
	engine.record(routeSelection{}, false, time.Millisecond, now.Add(-1000*time.Millisecond))
	engine.record(routeSelection{}, false, time.Millisecond, now)
	engine.mutex.Lock()
	if rate := engine.recentRateLocked(now); rate != 2 { // Observed completion count at the controlled window boundary.
		t.Errorf("boundary count=%v, want 2", rate)
	} // Count includes current and preceding 999 milliseconds.
	if rate := engine.recentRateLocked(now.Add(time.Second)); rate != 0 { // Observed count after all recorded completions expire.
		t.Errorf("expired count=%v", rate)
	} // No request history survives beyond the window.
	engine.mutex.Unlock()
	for index := 1; index <= 5000; index++ { // Successive millisecond completions exercising ring reuse.
		engine.record(routeSelection{}, false, time.Millisecond, now.Add(time.Duration(index)*time.Millisecond))
	}
	engine.mutex.Lock()
	if rate := engine.recentRateLocked(now.Add(5 * time.Second)); rate != 1000 { // Observed count after multiple ring rotations.
		t.Errorf("ring count=%v, want 1000", rate)
	} // Count remains correct after multiple complete ring rotations.
	engine.mutex.Unlock()
}

/*
Function: TestMetricsConcurrentRecording
Purpose: Uses bounded workers to verify exact aggregates while snapshots are read concurrently.
Precondition: None.
Postcondition: Test reports failures and cleans up local resources.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestMetricsConcurrentRecording(t *testing.T) {
	engine := mustEngine(t, testConfig())   // Shared synchronized fixture.
	var workers sync.WaitGroup              // Joins all bounded recording workers before final assertions.
	for worker := 0; worker < 8; worker++ { // Worker identity determines original backend.
		workers.Add(1)
		/*
			Function: test callback
			Purpose: Worker callback input identity (in) owns no shared state; record and Metrics acquire the engine lock.
			Precondition: Enclosing test owns live fixtures; shared state is accessed through synchronization.
			Postcondition: Only the documented fixtures or engine API are affected.
			Parameters: identity (in) - worker/backend index; captured engine and workers (in/out) - synchronized recording and completion; t (in/out) - reporter.
			Returns: None.
		*/
		go func(identity int) {
			defer workers.Done()
			for index := 0; index < 1000; index++ { // Per-worker completion number.
				engine.record(routeSelection{backend: identity % 2}, index%2 == 0, 2*time.Millisecond, time.Now())
				snapshot := engine.Metrics() // Coherent detached snapshot amid concurrent writes.
				if snapshot.Stable().Errors() > snapshot.Stable().Requests() || snapshot.Canary().Errors() > snapshot.Canary().Requests() {
					t.Error("incoherent concurrent snapshot")
				}
			}
		}(worker)
	}
	workers.Wait()
	metrics := engine.Metrics() // Final aggregates after every worker has completed.
	if metrics.Stable().Requests() != 4000 || metrics.Canary().Requests() != 4000 || metrics.Stable().Errors() != 2000 || metrics.Canary().Errors() != 2000 || metrics.Stable().AvgLatencyMS() != 2 {
		t.Fatalf("concurrent totals: %v", metrics)
	}
}
