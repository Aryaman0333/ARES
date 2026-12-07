/*
Assignment: Language Study Project - Part 3
Author: Aryaman Mehra & Mayur Valecha
Course: CSc 372
Instructor: L. McCann
TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa
Due Date: 12/07/2026

Description: Maintains coherent aggregate counts and stage/reset-aware attribution. A fixed ring of 1000 one-millisecond buckets bounds recent-rate memory even under high request volume.
Language: Go 1.27.4; Go 1.20 language baseline (older toolchain execution unverified).
Ex. Packages: time (standard library only).
Execution: go test ./internal/engine; library, no standalone executable.
Compilation: go build ./internal/engine
Input: Explicit Config values, HTTP requests and engine commands.
Deficiencies: RequestsPerSecond uses current plus preceding 999 millisecond buckets, differing from an exact timestamp window by less than 1ms at its oldest boundary (section 4 documented equivalent). Metrics are in memory only; uint64 counters/time.Duration totals assume classroom-scale workloads.
*/
package engine

import (
	"time"
)

/*
Type: metricCounter
Author: Aryaman Mehra & Mayur Valecha
Package: engine
Ex. Packages: time.
Inheritance: None (Go).
Purpose: Stores aggregate count, failures and total elapsed duration without retaining request samples.
Public Constants/Variables: None; all fields are private.
Constructors: None; zero value initialized by New and transition/reset operations.
Methods: snapshot.
*/
type metricCounter struct {
	requests uint64        // Completed outcomes in this aggregate.
	errors   uint64        // Completed outcomes classified as failed.
	latency  time.Duration // Sum of elapsed request times for mean latency.
}

/*
Type: rateBucket
Author: Aryaman Mehra & Mayur Valecha
Package: engine
Ex. Packages: None.
Inheritance: None (Go).
Purpose: Counts completions in one millisecond with constant storage, independent of request volume.
Public Constants/Variables: None; all fields are private.
Constructors: None; record fills fixed ring slots.
Methods: None.
*/
type rateBucket struct {
	millisecond int64  // Wall-clock millisecond represented by this ring slot.
	requests    uint64 // Completed outcomes assigned to that millisecond.
}

/*
Method: snapshot
Purpose: Computes finite percentage and average latency from aggregate values.
Precondition: Counter totals are coherent and failures do not exceed requests.
Postcondition: Counter is unchanged.
Parameters: counter (in) - copied aggregate.
Returns: Detached BackendMetrics with zero derived values for zero samples.
*/
func (counter metricCounter) snapshot() BackendMetrics {
	if counter.requests == 0 {
		return NewBackendMetrics(0, 0, 0, 0)
	}
	return NewBackendMetrics(counter.requests, counter.errors, 100*float64(counter.errors)/float64(counter.requests), float64(counter.latency)/float64(time.Millisecond)/float64(counter.requests))
}

/*
Method: record
Purpose: Records one completed real proxy outcome under its captured backend/reset/stage identity.
Precondition: Engine was constructed by New.
Postcondition: Old reset epochs are discarded; earlier stages/generations cannot enter current-stage counters.
Parameters: engine (in/out) - synchronized counters.

	selection (in) - immutable route ticket.
	failed (in) - transport, abort or 5xx classification.
	latency (in) - elapsed selection/handling time.
	completedAt (in) - completion instant.

Returns: None.
*/
func (engine *Engine) record(selection routeSelection, failed bool, latency time.Duration, completedAt time.Time) {
	engine.mutex.Lock()
	defer engine.mutex.Unlock()
	if selection.resetEpoch != engine.resetEpoch {
		return
	}
	counter := &engine.counters[selection.backend] // Selected original backend cumulative aggregate.
	counter.requests++
	counter.latency += latency
	if failed {
		counter.errors++
	}
	if selection.backend == 1 && selection.generation == engine.generation && selection.stage == engine.stage && engine.stage > 0 {
		engine.stageCounter.requests++
		engine.stageCounter.latency += latency
		if failed {
			engine.stageCounter.errors++
		}
	}
	millisecond := completedAt.UnixMilli()   // Completion timestamp quantized to one millisecond.
	slot := (millisecond%1000 + 1000) % 1000 // Ring index, also defined for pre-epoch deterministic test times.
	bucket := &engine.rateBuckets[slot]      // Fixed storage slot for this completion time.
	// A goroutine can be delayed before taking the lock; its expired timestamp must not evict a newer occupant.
	if bucket.requests > 0 && bucket.millisecond > millisecond {
		return
	}
	if bucket.millisecond != millisecond {
		*bucket = rateBucket{millisecond: millisecond}
	}
	bucket.requests++
}

/*
Method: Metrics
Purpose: Copies coherent counters while locked, then computes JSON-facing rates after unlocking.
Precondition: Engine was constructed by New.
Postcondition: No mutable engine references escape.
Parameters: engine (in/out) - synchronized counters.
Returns: Detached metrics snapshot including millisecond-bucketed preceding-second rate.
*/
func (engine *Engine) Metrics() MetricsSnapshot {
	engine.mutex.Lock()
	counters := engine.counters                 // Atomic copy of both original backend aggregates.
	stage := engine.stageCounter                // Current-stage aggregate from the same critical section.
	rate := engine.recentRateLocked(time.Now()) // Completion count in the most recent 1000 millisecond buckets.
	engine.mutex.Unlock()
	return NewMetricsSnapshot(counters[0].snapshot(), counters[1].snapshot(), stage.snapshot(), rate)
}

/*
Method: recentRateLocked
Purpose: Counts completions in the current and preceding 999 millisecond buckets.
Precondition: Caller holds engine.mutex.
Postcondition: Fixed ring is unchanged; no per-request history is retained.
Parameters: engine (in) - fixed completion ring.

	now (in) - snapshot instant.

Returns: Completed requests per approximately one second; boundary quantization is less than one millisecond.
*/
func (engine *Engine) recentRateLocked(now time.Time) float64 {
	var requests uint64                         // Total completed outcomes in the bounded one-second window.
	for _, bucket := range engine.rateBuckets { // Unused index and copied completion bucket.
		age := now.UnixMilli() - bucket.millisecond // Millisecond age relative to the snapshot boundary.
		if age >= 0 && age < 1000 {
			requests += bucket.requests
		}
	}
	return float64(requests)
}
