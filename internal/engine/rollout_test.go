/*
Assignment: Language Study Project - Part 3
Author: Aryaman Mehra & Mayur Valecha
Course: CSc 372
Instructor: L. McCann
TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa
Due Date: 12/07/2026

Description: Tests all valid/invalid command transitions, controlled-time health decisions, bounded copied event history and real ticker cancellation under concurrent access.
Language: Go 1.27.4; Go 1.20 language baseline (older toolchain execution unverified).
Ex. Packages: context, errors, net/http, reflect, strings, sync, testing, time (standard library only).
Execution: go test ./internal/engine -v; library, no standalone executable.
Compilation: go test -c ./internal/engine
Input: Deterministic fixtures and local httptest servers; no external network.
Deficiencies: Direct outcome fixtures isolate rollout rules deterministically; real in-flight HTTP attribution is tested in proxy_test.go. Root/dashboard integration is deferred.
*/
package engine

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

/*
Function: feedStage
Purpose: Offers deterministic current-stage outcome fixtures to production attribution logic.
Precondition: failures <= requests; rollout is active.
Postcondition: Counters change through record, without modifying weights or states.
Parameters: engine (in/out) - engine under test.

	requests (in) - completed candidate outcomes.
	failures (in) - initial outcomes classified as failed.

Returns: None.
*/
func feedStage(engine *Engine, requests, failures uint64) {
	engine.mutex.Lock()
	selection := routeSelection{backend: 1, generation: engine.generation, stage: engine.stage, resetEpoch: engine.resetEpoch} // Current synchronized attribution ticket.
	engine.mutex.Unlock()
	for index := uint64(0); index < requests; index++ { // Fixture outcome number, with the first failures marked failed.
		engine.record(selection, index < failures, time.Millisecond, time.Now())
	}
}

/*
Function: stageDue
Purpose: Reads the earliest allowed evaluation instant for deterministic tests.
Precondition: Rollout has started.
Postcondition: Engine is unchanged.
Parameters: engine (in/out) - synchronized stage timestamp.
Returns: Stage entry plus configured interval.
*/
func stageDue(engine *Engine) time.Time {
	engine.mutex.Lock()
	defer engine.mutex.Unlock()
	return engine.stageEntered.Add(engine.config.StageInterval())
}

/*
Function: engineInState
Purpose: Builds each reachable state through production commands and deterministic evaluations.
Precondition: state is idle, rolling_out, promoted or rolled_back.
Postcondition: Construction starts no controller or listener.
Parameters: t (in/out) - test reporter.

	state (in) - required reachable state.

Returns: Fresh engine in the requested state.
*/
func engineInState(t *testing.T, state string) *Engine {
	t.Helper()
	engine := mustEngine(t, testConfig()) // Independent command-transition fixture.
	if state == "idle" {
		return engine
	}
	if err := engine.StartRollout(); err != nil { // Actual start command result checked against the expected transition.
		t.Fatal(err)
	} // Unexpected start rejection.
	if state == "rolled_back" {
		if err := engine.Rollback(); err != nil { // Actual rollback command result checked against the expected transition.
			t.Fatal(err)
		} // Unexpected manual rollback rejection.
	}
	if state == "promoted" {
		for stage := 1; stage <= 4; stage++ { // Each fixed stage requires its own evidence and evaluation.
			feedStage(engine, engine.config.MinimumSamples(), 0)
			engine.evaluate(stageDue(engine))
		}
	}
	return engine
}

/*
Function: TestRolloutHealthyStages
Purpose: Verifies idle initialization, all four independently validated stages and stopped post-promotion monitoring.
Precondition: None.
Postcondition: Test reports failures and cleans up local resources.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestRolloutHealthyStages(t *testing.T) {
	engine := mustEngine(t, testConfig())  // Fresh concrete engine.
	var contract DeploymentEngine = engine // Compile-time check of the frozen interface implementation.
	var handler http.Handler = engine      // Compile-time check of the required HTTP handler implementation.
	if contract.Status().State() != "idle" || handler == nil || engine.Status().Generation() != 0 || engine.Status().StableWeight() != 100 || engine.Status().Stage() != 0 {
		t.Fatal("invalid initial state")
	}
	if events := engine.Events(); events == nil || len(events) != 0 { // Detached initial history; even empty slices must be non-nil.
		t.Fatal("initial events must be a non-nil empty slice")
	} // Detached initial history.
	engine.record(routeSelection{}, false, time.Millisecond, time.Now())
	if err := engine.StartRollout(); err != nil { // Actual start command result checked against the expected transition.
		t.Fatal(err)
	} // Unexpected initial start failure.
	for stage, weight := range []int{10, 25, 50, 100} { // Zero-based stage index and required candidate weight.
		status := engine.Status() // Coherent current routing state.
		if status.Stage() != stage+1 || status.CanaryWeight() != weight || status.State() != "rolling_out" || status.Generation() != 1 {
			t.Fatalf("stage %d: %v", stage+1, status)
		}
		feedStage(engine, 50, 0)
		due := stageDue(engine) // Exact interval boundary, without real sleeping.
		engine.evaluate(due.Add(-time.Nanosecond))
		if engine.Status().Stage() != stage+1 || engine.Status().State() != "rolling_out" {
			t.Fatal("evaluated before interval")
		}
		engine.evaluate(due)
		if stage < 3 && engine.Metrics().StageCanary().Requests() != 0 {
			t.Fatal("stage counters were not cleared")
		}
	}
	if engine.Status().State() != "promoted" || engine.Status().Stage() != 4 || engine.Status().StableWeight() != 0 || engine.Metrics().Canary().Requests() != 200 || engine.Metrics().Stable().Requests() != 1 {
		t.Fatalf("promotion: %v %v", engine.Status(), engine.Metrics())
	}
	feedStage(engine, 50, 50)
	engine.evaluate(stageDue(engine).Add(time.Hour))
	if engine.Status().State() != "promoted" {
		t.Fatal("MVP unexpectedly monitors after promotion")
	}
	if len(engine.Events()) != 5 {
		t.Fatalf("events=%d, want start + 3 advances + promotion", len(engine.Events()))
	}
	if err := engine.Rollback(); err != nil || engine.Status().StableWeight() != 100 || engine.Status().Stage() != 0 { // Actual rollback command result checked against the expected transition.
		t.Fatal("manual rollback after promotion failed")
	} // Rollback result after successful promotion.
	if engine.Metrics().Canary().Requests() != 250 || engine.Metrics().StageCanary().Requests() != 0 {
		t.Fatal("rollback must retain cumulative counters and clear stage zero")
	}
}

/*
Function: TestRolloutThresholdAndEvidence
Purpose: Checks inclusive health threshold, fault rollback and insufficient evidence wait/timeout.
Precondition: None.
Postcondition: Test reports failures and cleans up local resources.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestRolloutThresholdAndEvidence(t *testing.T) {
	for _, failures := range []uint64{1, 2} { // Unused index and failures among twenty samples: exactly 5% or above it.
		config := testConfig() // Boundary fixture with precisely twenty required outcomes.
		config.minimumSamples = 20
		engine := mustEngine(t, config)               // Independent threshold scenario.
		if err := engine.StartRollout(); err != nil { // Actual start command result checked against the expected transition.
			t.Fatal(err)
		} // Unexpected command rejection.
		feedStage(engine, 20, failures)
		engine.evaluate(stageDue(engine))
		if failures == 1 && (engine.Status().State() != "rolling_out" || engine.Status().Stage() != 2) {
			t.Fatal("inclusive 5% threshold did not advance")
		}
		if failures == 2 && (engine.Status().State() != "rolled_back" || !strings.Contains(engine.Status().Reason(), "exceeds threshold")) {
			t.Fatal("faulty stage did not roll back with a measured reason")
		}
	}
	engine := engineInState(t, "rolling_out") // Stage with no evidence.
	due := stageDue(engine)                   // First eligible evaluation instant.
	engine.evaluate(due)
	if engine.Status().Stage() != 1 || engine.Status().State() != "rolling_out" {
		t.Fatal("zero samples promoted or rolled back before timeout")
	}
	feedStage(engine, 49, 0)
	engine.mutex.Lock()
	timeout := engine.stageEntered.Add(engine.config.StageTimeout()) // Controlled exact evidence deadline.
	engine.mutex.Unlock()
	engine.evaluate(timeout.Add(-time.Nanosecond))
	if engine.Status().State() != "rolling_out" {
		t.Fatal("insufficient evidence ended stage too early")
	}
	engine.evaluate(timeout)
	if engine.Status().State() != "rolled_back" || !strings.Contains(engine.Status().Reason(), "insufficient evidence") || engine.Status().CanaryWeight() != 0 {
		t.Fatal("insufficient evidence timeout not distinguished")
	}
	engine.evaluate(timeout.Add(time.Hour))
	if engine.Status().State() != "rolled_back" {
		t.Fatal("stale evaluation changed rolled-back state")
	}
}

/*
Function: TestRolloutCommandTransitions
Purpose: Exercises every command in every reachable state; invalid transitions must leave all observable values unchanged.
Precondition: None.
Postcondition: Test reports failures and cleans up local resources.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestRolloutCommandTransitions(t *testing.T) {
	for _, state := range []string{"idle", "rolling_out", "promoted", "rolled_back"} { // Unused index and starting state.
		for command := 0; command < 3; command++ { // Start, rollback and reset command index.
			engine := engineInState(t, state)                                                                                                                                                       // Isolated state created only through valid production transitions.
			beforeStatus, beforeMetrics, beforeEvents := engine.Status(), engine.Metrics(), engine.Events()                                                                                         // Complete detached state before the command.
			commands := []func() error{engine.StartRollout, engine.Rollback, engine.Reset}                                                                                                          // Bound production commands, with no mock implementation.
			err := commands[command]()                                                                                                                                                              // Actual accepted or rejected transition.
			valid := (command == 0 && (state == "idle" || state == "rolled_back")) || (command == 1 && (state == "rolling_out" || state == "promoted")) || (command == 2 && state != "rolling_out") // Frozen transition permissions.
			if valid {
				if err != nil {
					t.Fatalf("%s command %d: %v", state, command, err)
				}
				if command == 0 && (engine.Status().Generation() != beforeStatus.Generation()+1 || engine.Status().CanaryWeight() != 10) {
					t.Fatal("start did not increment epoch or begin at 10%")
				}
				if command == 2 && (engine.Status().Generation() != beforeStatus.Generation()+1 || engine.Status().State() != "idle" || engine.Metrics().Canary().Requests() != 0 || len(engine.Events()) != 1) {
					t.Fatal("reset did not clear state and history")
				}
			} else {
				var invalid *InvalidStateError // Typed dashboard-compatible rejection target.
				if !errors.As(err, &invalid) || invalid.Error() == "" {
					t.Fatalf("%s command %d did not return typed rejection: %v", state, command, err)
				}
				// Recent-rate snapshots can age naturally; compare the persistent counters and state only.
				if !reflect.DeepEqual(engine.Status(), beforeStatus) || !reflect.DeepEqual(engine.Metrics().Stable(), beforeMetrics.Stable()) || !reflect.DeepEqual(engine.Metrics().Canary(), beforeMetrics.Canary()) || !reflect.DeepEqual(engine.Events(), beforeEvents) {
					t.Fatal("invalid command changed state")
				}
			}
		}
	}
}

/*
Function: TestRolloutEventHistory
Purpose: Verifies non-nil copied slices, insertion order, event bound and reset replacement.
Precondition: None.
Postcondition: Test reports failures and cleans up local resources.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestRolloutEventHistory(t *testing.T) {
	engine := mustEngine(t, testConfig())  // Independent bounded-history fixture.
	for index := 0; index < 110; index++ { // Each cycle adds two transition events.
		if err := engine.StartRollout(); err != nil { // Actual start command result checked against the expected transition.
			t.Fatal(err)
		} // Unexpected restart rejection.
		if err := engine.Rollback(); err != nil { // Actual rollback command result checked against the expected transition.
			t.Fatal(err)
		} // Unexpected rollback rejection.
	}
	events := engine.Events() // Detached latest two hundred events.
	if len(events) != 200 || events[0].State() != "rolling_out" || events[199].State() != "rolled_back" {
		t.Fatal("event limit/order incorrect")
	}
	for index := 1; index < len(events); index++ { // Successive retained event index.
		if events[index].Timestamp().Before(events[index-1].Timestamp()) {
			t.Fatal("events not oldest first")
		}
	}
	events[0] = NewDeploymentEvent(time.Time{}, "changed", "caller mutation")
	if engine.Events()[0].State() == "changed" {
		t.Fatal("event backing storage escaped")
	}
	if err := engine.Reset(); err != nil { // Actual reset command result; only permitted states may succeed.
		t.Fatal(err)
	} // Reset should replace all prior history.
	if len(engine.Events()) != 1 || engine.Events()[0].Message() != "deployment reset" || engine.Status().Generation() != 111 {
		t.Fatal("reset event/generation incorrect")
	}
}

/*
Function: waitUntil
Purpose: Waits for a concurrent condition with a bounded deadline and short ticker.
Precondition: condition is safe for concurrent use.
Postcondition: Both wait resources are stopped before return.
Parameters: t (in/out) - test reporter.

	condition (in) - synchronized predicate.

Returns: None.
*/
func waitUntil(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.NewTimer(2 * time.Second) // Hard bound for asynchronous controller progress.
	defer deadline.Stop()
	ticker := time.NewTicker(time.Millisecond) // Bounded polling without unbounded busy waiting.
	defer ticker.Stop()
	for !condition() {
		select {
		case <-deadline.C:
			t.Fatal("timed out waiting for controller")
		case <-ticker.C:
		}
	}
}

/*
Function: TestRunControllerCancellation
Purpose: Checks real ticker advancement, single-controller ownership and prompt cancellation.
Precondition: None.
Postcondition: Test reports failures and cleans up local resources.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestRunControllerCancellation(t *testing.T) {
	config := testConfig() // Short interval with a generous evidence deadline for scheduler variance.
	config.stageInterval, config.stageTimeout = 5*time.Millisecond, time.Second
	engine := mustEngine(t, config)                         // Actual controller fixture.
	ctx, cancel := context.WithCancel(context.Background()) // Lifecycle context and explicit stop function.
	defer cancel()
	done := make(chan struct{}) // Signals that Run has released ownership and returned.
	/*
		Function: test callback
		Purpose: Controller callback owns the call to Run and closes completion only after it returns.
		Precondition: Enclosing test owns live fixtures; shared state is accessed through synchronization.
		Postcondition: Only the documented fixtures or engine API are affected.
		Parameters: Captured engine (in/out) - synchronized API; test reporter and completion channels (in/out) - bounded test coordination.
		Returns: None.
	*/
	go func() { engine.Run(ctx); close(done) }()
	/*
		Function: test callback
		Purpose: Predicate checks controller ownership with its protecting mutex.
		Precondition: Enclosing test owns live fixtures; shared state is accessed through synchronization.
		Postcondition: Only the documented fixtures or engine API are affected.
		Parameters: Captured engine (in/out) - synchronized snapshot source; captured stage (in) - expected transition boundary.
		Returns: Whether the synchronized condition is satisfied.
	*/
	waitUntil(t, func() bool { engine.mutex.Lock(); defer engine.mutex.Unlock(); return engine.controllerRunning })
	duplicateDone := make(chan struct{}) // Detects immediate refusal to run a second controller.
	/*
		Function: test callback
		Purpose: Duplicate callback must return without starting another ticker.
		Precondition: Enclosing test owns live fixtures; shared state is accessed through synchronization.
		Postcondition: Only the documented fixtures or engine API are affected.
		Parameters: Captured engine (in/out) - synchronized API; test reporter and completion channels (in/out) - bounded test coordination.
		Returns: None.
	*/
	go func() { engine.Run(ctx); close(duplicateDone) }()
	select {
	case <-duplicateDone:
	case <-time.After(time.Second):
		t.Fatal("second controller did not return")
	}
	if err := engine.StartRollout(); err != nil { // Actual start command result checked against the expected transition.
		t.Fatal(err)
	} // Actual command consumed by the running ticker.
	for stage := 1; stage <= 4; stage++ { // Evidence for each automatic stage evaluation.
		feedStage(engine, 50, 0)
		/*
			Function: test callback
			Purpose: Predicate reads detached status; next stage or promotion confirms one real ticker decision.
			Precondition: Enclosing test owns live fixtures; shared state is accessed through synchronization.
			Postcondition: Only the documented fixtures or engine API are affected.
			Parameters: Captured engine (in/out) - synchronized snapshot source; captured stage (in) - expected transition boundary.
			Returns: Whether the synchronized condition is satisfied.
		*/
		waitUntil(t, func() bool {
			status := engine.Status() // Detached current controller state inside this predicate.
			return status.Stage() > stage || status.State() == "promoted"
		})
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("Run did not stop on cancellation")
	}
	engine.mutex.Lock()
	running := engine.controllerRunning // Guard must be released when Run returns.
	engine.mutex.Unlock()
	if running {
		t.Fatal("controller ownership leaked")
	}
	engine.Run(ctx)
	if engine.Status().State() != "promoted" {
		t.Fatal("canceled Run changed state")
	}
}

/*
Function: TestRolloutConcurrentCommands
Purpose: Stresses serialized commands/evaluations and observes coherent state/weight invariants.
Precondition: None.
Postcondition: Test reports failures and cleans up local resources.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestRolloutConcurrentCommands(t *testing.T) {
	engine := mustEngine(t, testConfig())   // Shared command-state fixture.
	var workers sync.WaitGroup              // Joins bounded competing command workers.
	for worker := 0; worker < 8; worker++ { // Command worker number; all use the same synchronized API.
		workers.Add(1)
		/*
			Function: test callback
			Purpose: Worker callback deliberately races commands, snapshots and evaluation; invalid transitions are expected errors.
			Precondition: Enclosing test owns live fixtures; shared state is accessed through synchronization.
			Postcondition: Only the documented fixtures or engine API are affected.
			Parameters: Captured engine (in/out) - synchronized API; test reporter and completion channels (in/out) - bounded test coordination.
			Returns: None.
		*/
		go func() {
			defer workers.Done()
			for index := 0; index < 100; index++ { // Operation cycle within this worker.
				_ = engine.StartRollout()
				engine.evaluate(time.Now())
				_ = engine.Rollback()
				_ = engine.Reset()
				status := engine.Status() // One atomic state/weight snapshot.
				if status.StableWeight()+status.CanaryWeight() != 100 || ((status.State() == "idle" || status.State() == "rolled_back") && (status.Stage() != 0 || status.CanaryWeight() != 0)) {
					t.Errorf("incoherent command snapshot: %v", status)
				}
				_ = engine.Events()
			}
		}()
	}
	workers.Wait()
	if len(engine.Events()) > 200 {
		t.Fatal("concurrent commands exceeded event limit")
	}
}

/*
Function: TestRolloutFinalStageEvidence
Purpose: Verifies that reaching 100% is insufficient without final-stage samples and a full interval.
Precondition: None.
Postcondition: Timeout rolls back final-stage traffic with an insufficient-evidence reason.
Parameters: t (in/out) - test reporter.
Returns: None.
*/
func TestRolloutFinalStageEvidence(t *testing.T) {
	engine := engineInState(t, "rolling_out") // Active stage-one fixture.
	for stage := 1; stage <= 3; stage++ {     // The first three stages receive enough healthy evidence.
		feedStage(engine, 50, 0)
		engine.evaluate(stageDue(engine))
	}
	engine.evaluate(stageDue(engine))
	if engine.Status().State() != "rolling_out" || engine.Status().CanaryWeight() != 100 {
		t.Fatal("100% stage promoted with zero samples")
	}
	feedStage(engine, 49, 0)
	engine.evaluate(stageDue(engine))
	if engine.Status().State() != "rolling_out" {
		t.Fatal("100% stage promoted with insufficient samples")
	}
	engine.mutex.Lock()
	timeout := engine.stageEntered.Add(engine.config.StageTimeout()) // Exact final-stage evidence deadline.
	engine.mutex.Unlock()
	engine.evaluate(timeout)
	if engine.Status().State() != "rolled_back" || !strings.Contains(engine.Status().Reason(), "insufficient evidence") {
		t.Fatal("final-stage evidence timeout did not roll back")
	}
}
