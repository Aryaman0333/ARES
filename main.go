/*
Assignment: Language Study Project - Part 3
Author: Aryaman Mehra & Mayur Valecha
Course: CSc 372
Instructor: L. McCann
TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa
Due Date: 12/07/2026

Description: Wires the real deployment engine to separate customer and dashboard
listeners. Validates flags before binding, acquires both listeners before starting
workers, and joins the controller and HTTP serving loops during coordinated shutdown.
Language: Go 1.27.4; Go 1.20 language baseline (older toolchain execution unverified).
Ex. Packages: context, errors, flag, fmt, io, net, net/http, os, os/signal, sync,
syscall, time, ares/internal/dashboard, ares/internal/engine (standard library and repository only).
Execution: go run . --help; go run .
Compilation: go build .
Input: Section 15 flags, local HTTP clients, SIGINT and SIGTERM.
Deficiencies: Local demonstration only; shutdown allows five seconds for active
requests before forcibly closing connections. Backend health assumptions and
post-promotion monitoring limitations are those of the existing engine.
*/
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"ares/internal/dashboard"
	"ares/internal/engine"
)

const shutdownGrace = 5 * time.Second // Shared maximum drain period for both HTTP servers.

/*
Type: application
Author: Aryaman Mehra & Mayur Valecha
Package: main
Ex. Packages: net, net/http, time, ares/internal/engine.
Inheritance: None; composes the existing engine and HTTP servers.
Purpose: Owns two listeners and the single controller lifecycle; never copied or run twice.
Public Constants/Variables: None; fields are private.
Constructors: newApplication, openApplication.
Methods: run.
*/
type application struct {
	deployment *engine.Engine  // Actual synchronized engine shared by both handlers.
	servers    [2]*http.Server // Customer and admin HTTP servers, in that order.
	listeners  [2]net.Listener // Listeners acquired before any workers are started.
	grace      time.Duration   // Total HTTP drain deadline; fixed in production, configurable in lifecycle tests.
}

/*
Function: main
Purpose: Exits with the command result after signal resources have been released.
Precondition: None.
Postcondition: All application-owned lifecycle workers have stopped before normal exit.
Parameters: None.
Returns: None.
*/
func main() {
	os.Exit(signalCommand())
}

/*
Function: signalCommand
Purpose: Translates SIGINT and SIGTERM into application cancellation.
Precondition: Standard process streams are available.
Postcondition: Signal notification is stopped before returning.
Parameters: None.
Returns: Command exit status.
*/
func signalCommand() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM) // Shared cancellation and signal registration release.
	defer stop()
	return runCommand(ctx, os.Args[1:], os.Stdout, os.Stderr)
}

/*
Function: parseConfig
Purpose: Parses exactly the frozen root flags without starting listeners or workers.
Precondition: output is a non-nil usage destination.
Postcondition: Positional arguments and flag syntax errors are rejected; engine.New owns semantic validation.
Parameters: arguments (in) - command arguments; output (out) - usage and parse diagnostics.
Returns: Raw immutable configuration or parsing error (including flag.ErrHelp).
*/
func parseConfig(arguments []string, output io.Writer) (engine.Config, error) {
	flags := flag.NewFlagSet("ares", flag.ContinueOnError) // Isolated parser permits successful help and repeatable tests.
	flags.SetOutput(output)
	stable := flags.String("stable", "http://127.0.0.1:8081", "stable backend origin")                   // Original stable identity.
	canary := flags.String("canary", "http://127.0.0.1:8082", "candidate backend origin")                // Original candidate identity.
	proxy := flags.String("proxy-addr", "127.0.0.1:8080", "customer loopback address")                   // Customer listener.
	admin := flags.String("admin-addr", "127.0.0.1:9090", "dashboard loopback address")                  // Admin listener.
	interval := flags.Duration("stage-interval", 10*time.Second, "minimum stage evaluation interval")    // Elapsed-time gate.
	samples := flags.Uint64("min-samples", 50, "minimum completed candidate samples per stage")          // Current-stage evidence gate.
	threshold := flags.Float64("error-threshold", 5, "maximum healthy candidate error percentage")       // Inclusive healthy threshold.
	backend := flags.Duration("backend-timeout", 3*time.Second, "backend request deadline")              // Forwarding deadline.
	timeout := flags.Duration("stage-timeout", 60*time.Second, "stage deadline for sufficient evidence") // Insufficient-evidence deadline.
	if err := flags.Parse(arguments); err != nil {                                                       // Flag syntax error or requested help.
		return engine.Config{}, err
	}
	if flags.NArg() != 0 {
		return engine.Config{}, fmt.Errorf("positional arguments are not accepted")
	}
	return engine.NewConfig(*stable, *canary, *proxy, *admin, *interval, *samples, *threshold, *backend, *timeout), nil
}

/*
Function: runCommand
Purpose: Reports help, validates configuration, and runs the complete application.
Precondition: ctx and stream destinations are non-nil.
Postcondition: Help/invalid input opens no listeners; a started application is fully shut down before return.
Parameters: ctx (in) - lifecycle cancellation; arguments (in) - flags; output, diagnostics (out) - informational/error streams.
Returns: Zero for help or normal cancellation, two for invalid flags/config, one for startup/runtime failures.
*/
func runCommand(ctx context.Context, arguments []string, output, diagnostics io.Writer) int {
	config, err := parseConfig(arguments, diagnostics) // Raw flag values and parse outcome.
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	if err != nil {
		fmt.Fprintf(diagnostics, "ARES: %v\n", err)
		return 2
	}
	deployment, err := engine.New(config) // Validate all values before acquiring any listener.
	if err != nil {
		fmt.Fprintf(diagnostics, "ARES configuration: %v\n", err)
		return 2
	}
	if ctx.Err() != nil {
		return 0
	}
	app, err := openApplication(config, deployment, net.Listen) // Transactional listener acquisition.
	if err != nil {
		fmt.Fprintf(diagnostics, "ARES startup: %v\n", err)
		return 1
	}
	fmt.Fprintf(output, "ARES proxy http://%s | dashboard http://%s\nstable %s | candidate %s\n", config.ProxyAddress(), config.AdminAddress(), config.StableURL(), config.CanaryURL())
	if err := app.run(ctx); err != nil { // Coordinated runtime/shutdown result.
		fmt.Fprintf(diagnostics, "ARES: %v\n", err)
		return 1
	}
	return 0
}

/*
Function: openApplication
Purpose: Acquires both listeners transactionally before constructing server ownership.
Precondition: config was validated by engine.New; deployment and listen are non-nil.
Postcondition: On failure, any already acquired listener is closed; no workers have started.
Parameters: config, deployment (in) - validated settings and real engine; listen (in) - listener acquisition, net.Listen in production.
Returns: Unstarted application or contextual startup error.
*/
func openApplication(config engine.Config, deployment *engine.Engine, listen func(string, string) (net.Listener, error)) (*application, error) {
	proxy, err := listen("tcp", config.ProxyAddress()) // First listener and acquisition failure.
	if err != nil {
		return nil, fmt.Errorf("proxy listener: %w", err)
	}
	admin, err := listen("tcp", config.AdminAddress()) // Second listener and acquisition failure.
	if err != nil {
		_ = proxy.Close()
		return nil, fmt.Errorf("admin listener: %w", err)
	}
	return newApplication(deployment, [2]net.Listener{proxy, admin}), nil
}

/*
Function: newApplication
Purpose: Mounts the actual engine and dashboard on already acquired listeners.
Precondition: Both listeners and deployment are non-nil and exclusively owned by the caller.
Postcondition: No goroutines start; returned application owns listener closure.
Parameters: deployment (in/out) - shared engine; listeners (in) - customer/admin listeners transferred to the application.
Returns: Fully wired unstarted application.
*/
func newApplication(deployment *engine.Engine, listeners [2]net.Listener) *application {
	return &application{
		deployment: deployment,
		servers: [2]*http.Server{
			{Handler: deployment, ReadHeaderTimeout: 5 * time.Second},
			{Handler: dashboard.New(deployment), ReadHeaderTimeout: 5 * time.Second},
		},
		listeners: listeners,
		grace:     shutdownGrace,
	}
}

/*
Method: run
Purpose: Starts one controller and two serving loops, then drains or forcibly closes both servers on cancellation or server failure.
Precondition: app is a new exclusively owned application; ctx is non-nil.
Postcondition: Both serving loops and the controller are joined; listeners are closed. Active connections get one shared bounded drain period.
Parameters: app (in/out) - owned lifecycle; ctx (in) - external cancellation.
Returns: Unexpected server failure or drain failure; nil for graceful cancellation.
*/
func (app *application) run(ctx context.Context) error {
	controllerContext, cancelController := context.WithCancel(ctx) // Controller stops without canceling in-flight HTTP request contexts.
	defer cancelController()
	var workers sync.WaitGroup      // Joins the controller and both Serve loops.
	failures := make(chan error, 2) // Each serving loop sends once, even while shutdown is in progress.
	workers.Add(1)
	/*
	 Function: controller callback
	 Purpose: Runs the single controller and signals completion.
	 Precondition: workers includes this callback.
	 Postcondition: Controller ticker is released before the worker finishes.
	 Parameters: Captured app (in/out), controllerContext (in), workers (in/out) - lifecycle ownership.
	 Returns: None.
	*/
	go func() {
		defer workers.Done()
		app.deployment.Run(controllerContext)
	}()
	for index, server := range app.servers { // Listener identity and associated server.
		workers.Add(1)
		/*
		  Function: serving callback
		  Purpose: Serves one listener and reports its terminal result without blocking shutdown.
		  Precondition: workers includes this callback; failures has capacity for both servers.
		  Postcondition: Its serving loop is joined by run.
		  Parameters: index, server (in) - owned listener/server; captured app (in), failures (out), workers (in/out).
		  Returns: None.
		*/
		go func(index int, server *http.Server) {
			defer workers.Done()
			failures <- fmt.Errorf("%s server: %w", []string{"proxy", "admin"}[index], server.Serve(app.listeners[index]))
		}(index, server)
	}
	var result error // First unexpected server failure, if external cancellation did not initiate shutdown.
	select {
	case <-ctx.Done():
	case result = <-failures:
	}
	cancelController()
	drainContext, cancelDrain := context.WithTimeout(context.Background(), app.grace) // One deadline shared by both concurrent drains.
	defer cancelDrain()
	drains := make(chan error, 2)        // Each Shutdown returns its drain result exactly once.
	for _, server := range app.servers { // Server whose connections must drain or close.
		/*
		  Function: shutdown callback
		  Purpose: Drains one HTTP server within the shared deadline.
		  Precondition: drains has capacity for both callbacks.
		  Postcondition: A result is delivered even if the server never began serving.
		  Parameters: server (in/out) - owned HTTP server; captured drainContext (in), drains (out).
		  Returns: None.
		*/
		go func(server *http.Server) { drains <- server.Shutdown(drainContext) }(server)
	}
	for index := 0; index < len(app.servers); index++ { // Number of completed drain callbacks.
		if err := <-drains; err != nil && result == nil { // Preserve initial failure while still observing every shutdown.
			result = fmt.Errorf("HTTP shutdown: %w", err)
		}
	}
	// Close also handles cancellation racing Serve startup: Shutdown can finish before
	// Serve registers its listener. Explicit ownership ensures every acquired socket closes.
	for index, server := range app.servers { // Server and acquired listener to release regardless of drain outcome.
		_ = server.Close()
		_ = app.listeners[index].Close()
	}
	workers.Wait()
	return result
}
