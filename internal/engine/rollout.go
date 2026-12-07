/*
Assignment: Language Study Project - Part 3
Author: Aryaman Mehra & Mayur Valecha
Course: CSc 372
Instructor: L. McCann
TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa
Due Date: 12/07/2026

Description: Implements serialized commands and deterministic stage evaluation over the fixed 10/25/50/100 sequence. A cancellable ticker owns automatic decisions; bounded event values are copied for callers.
Language: Go 1.27.4; Go 1.20 language baseline (older toolchain execution unverified).
Ex. Packages: context, fmt, time (standard library only).
Execution: go test ./internal/engine; library, no standalone executable.
Compilation: go build ./internal/engine
Input: Explicit Config values, HTTP requests and engine commands.
Deficiencies: Automatic health monitoring stops after promotion. Rollback assumes stable is healthy and only affects future selections. Ticker scheduling can lag stage deadlines; polling resolution is at most 100ms before scheduler delays. Root lifecycle wiring is deferred.
*/
package engine

import (
	"context"
	"fmt"
	"time"
)

const eventLimit = 200 // Maximum retained deployment events, oldest first.

/*
Method: Status
Purpose: Returns a coherent detached state snapshot with complementary intended weights.
Precondition: Engine was constructed by New.
Postcondition: No mutable engine references escape.
Parameters: engine (in/out) - synchronized deployment state.
Returns: DeploymentStatus copied using the frozen constructor.
*/
func (engine *Engine) Status() DeploymentStatus {
	engine.mutex.Lock()
	defer engine.mutex.Unlock()
	return NewDeploymentStatus(engine.state, 100-engine.canaryWeight, engine.canaryWeight, engine.stage, engine.generation, engine.reason)
}

/*
Method: Events
Purpose: Returns an oldest-first copied history, including a non-nil slice when empty.
Precondition: Engine was constructed by New.
Postcondition: No mutable engine references escape.
Parameters: engine (in/out) - synchronized bounded event history.
Returns: Detached event slice, never internal backing storage.
*/
func (engine *Engine) Events() []DeploymentEvent {
	engine.mutex.Lock()
	defer engine.mutex.Unlock()
	events := make([]DeploymentEvent, len(engine.events)) // Independent backing storage prevents caller mutation.
	copy(events, engine.events)
	return events
}

/*
Method: StartRollout
Purpose: Begins a new rollout at ten percent only from idle or rolled_back; preserves cumulative outcomes.
Precondition: Engine was constructed by New.
Postcondition: No mutable engine references escape.
Parameters: engine (in/out) - synchronized state and stage counters.
Returns: Nil on success or typed InvalidStateError without mutation.
*/
func (engine *Engine) StartRollout() error {
	engine.mutex.Lock()
	defer engine.mutex.Unlock()
	if engine.state != "idle" && engine.state != "rolled_back" {
		return NewInvalidStateError("rollout can start only from idle or rolled_back")
	}
	engine.generation++
	engine.state, engine.stage, engine.canaryWeight = "rolling_out", 1, 10
	engine.stageCounter = metricCounter{}
	engine.stageEntered = time.Now()
	engine.reason = "rollout started at 10% canary"
	engine.appendEventLocked(engine.stageEntered, engine.reason)
	return nil
}

/*
Method: Rollback
Purpose: Redirects future selections to original stable while preserving completed cumulative measurements.
Precondition: Engine was constructed by New.
Postcondition: No mutable engine references escape.
Parameters: engine (in/out) - synchronized rollout state.
Returns: Nil on success or typed InvalidStateError without mutation.
*/
func (engine *Engine) Rollback() error {
	engine.mutex.Lock()
	defer engine.mutex.Unlock()
	if engine.state != "rolling_out" && engine.state != "promoted" {
		return NewInvalidStateError("rollback requires rolling_out or promoted")
	}
	engine.rollbackLocked(time.Now(), "manual rollback requested")
	return nil
}

/*
Method: Reset
Purpose: Restores idle outside a rollout, clears measurements/history and records one reset event.
Precondition: Engine was constructed by New.
Postcondition: All prior route tickets are invalid for reset counters; configured backend identities remain unchanged.
Parameters: engine (in/out) - synchronized state, epochs and metrics.
Returns: Nil on success or typed InvalidStateError without mutation.
*/
func (engine *Engine) Reset() error {
	engine.mutex.Lock()
	defer engine.mutex.Unlock()
	if engine.state == "rolling_out" {
		return NewInvalidStateError("reset is unavailable during rolling_out")
	}
	engine.generation++
	engine.resetEpoch++
	engine.state, engine.stage, engine.canaryWeight = "idle", 0, 0
	engine.reason = "deployment reset"
	engine.stageEntered = time.Time{}
	engine.counters = [2]metricCounter{}
	engine.stageCounter = metricCounter{}
	engine.rateBuckets = [1000]rateBucket{}
	engine.events = engine.events[:0]
	engine.appendEventLocked(time.Now(), engine.reason)
	return nil
}

/*
Method: evaluate
Purpose: Makes at most one stage decision using current-stage evidence while holding the same lock as commands.
Precondition: Engine was constructed by New.
Postcondition: No stale snapshot can cross a command transition; insufficient evidence never promotes.
Parameters: engine (in/out) - synchronized state and metrics.

	now (in) - actual or controlled evaluation instant.

Returns: None.
*/
func (engine *Engine) evaluate(now time.Time) {
	engine.mutex.Lock()
	defer engine.mutex.Unlock()
	if engine.state != "rolling_out" || now.Before(engine.stageEntered.Add(engine.config.StageInterval())) {
		return
	}
	if engine.stageCounter.requests < engine.config.MinimumSamples() {
		if !now.Before(engine.stageEntered.Add(engine.config.StageTimeout())) {
			engine.rollbackLocked(now, "insufficient evidence: stage timeout before minimum canary samples")
		}
		return
	}
	rate := engine.stageCounter.snapshot().ErrorRate() // Current-stage percentage; cumulative failures cannot influence this decision.
	if rate > engine.config.ErrorThreshold() {
		engine.rollbackLocked(now, fmt.Sprintf("canary error rate %.2f%% exceeds threshold %.2f%%", rate, engine.config.ErrorThreshold()))
		return
	}
	if engine.stage == 4 {
		engine.state = "promoted"
		engine.reason = "candidate promoted after validating the 100% stage; automatic monitoring stopped"
		engine.appendEventLocked(now, engine.reason)
		return
	}
	engine.stage++
	engine.canaryWeight = stageWeight(engine.stage)
	engine.stageCounter = metricCounter{}
	engine.stageEntered = now
	engine.reason = fmt.Sprintf("advanced to stage %d at %d%% canary", engine.stage, engine.canaryWeight)
	engine.appendEventLocked(now, engine.reason)
}

/*
Function: stageWeight
Purpose: Maps the fixed MVP stage sequence without mutable global slices.
Precondition: stage is within one through four.
Postcondition: No state changes.
Parameters: stage (in) - rollout stage from one through four.
Returns: Canary percentage.
*/
func stageWeight(stage int) int {
	switch stage {
	case 1:
		return 10
	case 2:
		return 25
	case 3:
		return 50
	case 4:
		return 100
	}
	return 0
}

/*
Method: rollbackLocked
Purpose: Applies automatic or manual rollback as one synchronized transition.
Precondition: Caller holds engine.mutex; state is rolling_out or promoted.
Postcondition: Future selections use stable; stage zero has no residual stage metrics.
Parameters: engine (in/out) - state and stage counters.

	now (in) - transition time.
	reason (in) - nonempty explanation.

Returns: None.
*/
func (engine *Engine) rollbackLocked(now time.Time, reason string) {
	engine.state, engine.stage, engine.canaryWeight = "rolled_back", 0, 0
	engine.stageCounter = metricCounter{}
	engine.stageEntered = time.Time{}
	engine.reason = reason
	engine.appendEventLocked(now, reason)
}

/*
Method: appendEventLocked
Purpose: Keeps the latest 200 transition events in insertion order.
Precondition: Caller holds engine.mutex.
Postcondition: History length never exceeds eventLimit; snapshots already returned remain detached.
Parameters: engine (in/out) - bounded history.

	now (in) - transition timestamp.
	message (in) - explanation.

Returns: None.
*/
func (engine *Engine) appendEventLocked(now time.Time, message string) {
	if len(engine.events) == eventLimit {
		copy(engine.events, engine.events[1:])
		engine.events = engine.events[:eventLimit-1]
	}
	engine.events = append(engine.events, NewDeploymentEvent(now, engine.state, message))
}

/*
Method: Run
Purpose: Runs one periodic controller until cancellation; overlapping Run calls return immediately.
Precondition: Engine was constructed by New.
Postcondition: Ticker stops and controller ownership is released before return; no new goroutine is spawned internally.
Parameters: engine (in/out) - controller ownership and state.

	ctx (in) - non-nil lifecycle context.

Returns: None.
*/
func (engine *Engine) Run(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	engine.mutex.Lock()
	if engine.controllerRunning {
		engine.mutex.Unlock()
		return
	}
	engine.controllerRunning = true
	engine.mutex.Unlock()
	/*
	   Function: deferred controller release callback
	   Purpose: Releases the single-controller guard on every exit.
	   Precondition: This invocation owns controllerRunning.
	   Postcondition: Another later Run invocation may acquire ownership.
	   Parameters: Captured engine (in/out) - synchronized controller guard.
	   Returns: None.
	*/
	defer func() {
		engine.mutex.Lock()
		engine.controllerRunning = false
		engine.mutex.Unlock()
	}()
	interval := engine.config.StageInterval() // Poll at stage interval or 100ms, whichever is smaller; elapsed-time gating still enforces the configured evaluation interval.
	if interval > 100*time.Millisecond {
		interval = 100 * time.Millisecond
	}
	ticker := time.NewTicker(interval) // Bounded periodic evaluation source; main owns the calling goroutine.
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if ctx.Err() != nil {
				return
			}
			// Read and decide under one lock using current time, not a stale metrics snapshot or queued tick timestamp.
			engine.evaluate(time.Now())
		}
	}
}
