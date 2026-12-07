/*
Assignment: Language Study Project - Part 3
Author: Aryaman Mehra & Mayur Valecha
Course: CSc 372
Instructor: L. McCann
TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa
Due Date: 12/07/2026

Description: Runs one local synthetic storefront backend with a fixed two-item catalog, exact checkout JSON validation, controllable latency and probabilistic real HTTP 500 failures. HTML assets are embedded so v1 and v2 use the same UI.
Language: Go 1.27.4 (verified toolchain); Go 1.20 baseline, older toolchain execution unverified.
Ex. Packages: bytes, embed, encoding/json, errors, flag, fmt, io, math, math/rand, net, net/http, os, strconv, strings, time (standard library and repository packages only).
Execution: go run ./demo --port 8081 --version v1 --error-rate 0; start a second process with --port 8082 --version v2.
Compilation: go build -o /tmp/ares-demo ./demo
Input: Command-line flags and HTTP requests to 127.0.0.1 only.
Deficiencies: Simulated checkout has no persistence, payments or authentication. Injected failures and latency are demonstration fixtures, not production behavior.
*/

package main

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"math/rand"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

//go:embed web/*
var storefrontAssets embed.FS // Immutable embedded HTML, CSS and JavaScript for both versions.

/*
Type: product
Author: Aryaman Mehra & Mayur Valecha
Package: main (demo executable)
Ex. Packages: None.
Inheritance: None.
Purpose: Stores a synthetic catalog item using private fields.
Public Constants/Variables: None.
Constructors: None; catalogProducts returns fresh values.
Methods: None.
*/
type product struct {
	id    string  // Stable catalog identifier accepted by checkout.
	name  string  // Display name shown in the storefront.
	price float64 // Synthetic USD price used as the checkout total.
}

/*
Function: main
Purpose: Parses demo flags, validates them, and starts the backend on loopback.
Precondition: Command-line flags follow Section 15.2.
Postcondition: A valid configuration serves until the process is stopped; invalid configuration exits nonzero.
Parameters: None.
Returns: None.
*/
func main() {
	port := flag.Int("port", 8081, "loopback TCP port (1-65535)")                                     // Local backend port.
	version := flag.String("version", "v1", "backend version displayed in successful checkouts")      // Configured response version.
	errorRate := flag.Float64("error-rate", 0, "simulated valid-checkout failure percentage (0-100)") // Failure probability percentage.
	latency := flag.Duration("latency", 20*time.Millisecond, "delay applied to valid checkouts")      // Valid checkout delay.
	flag.Parse()
	if flag.NArg() != 0 { // Section 15.2 disallows positional arguments.
		fail("positional arguments are not accepted")
	}
	if err := validateDemoConfig(*port, *version, *errorRate, *latency); err != nil { // Reject unsafe settings before listening.
		fail(err.Error())
	}
	address := net.JoinHostPort("127.0.0.1", strconv.Itoa(*port))                                                                      // Bind only to IPv4 loopback.
	server := &http.Server{Addr: address, Handler: newDemoHandler(*version, *errorRate, *latency), ReadHeaderTimeout: 5 * time.Second} // Bounded header read protects local serving from stalled headers.
	fmt.Printf("ARES demo %s listening at http://%s (error rate %.1f%%, checkout latency %s)\n", *version, address, *errorRate, *latency)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) { // Report unexpected listener failures.
		fail(err.Error())
	}
}

/*
Function: validateDemoConfig
Purpose: Validates demo port, response version, failure percentage and delay.
Precondition: Values came from standard-library flag parsing or a test.
Postcondition: No listener or mutable state is changed.
Parameters: port (in) - loopback port.

	version (in) - nonempty response version.
	errorRate (in) - configured percentage.
	latency (in) - per-valid-checkout delay.

Returns: Nil for valid settings or descriptive error.
*/
func validateDemoConfig(port int, version string, errorRate float64, latency time.Duration) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("port must be between 1 and 65535")
	}
	if strings.TrimSpace(version) == "" {
		return fmt.Errorf("version must be nonempty")
	}
	if math.IsNaN(errorRate) || math.IsInf(errorRate, 0) || errorRate < 0 || errorRate > 100 {
		return fmt.Errorf("error-rate must be finite and between 0 and 100")
	}
	if latency < 0 {
		return fmt.Errorf("latency must not be negative")
	}
	return nil
}

/*
Function: newDemoHandler
Purpose: Creates a concurrent-safe HTTP handler for the shared storefront, catalog and checkout endpoints.
Precondition: Configuration passed validateDemoConfig.
Postcondition: Each request is handled independently; only valid checkouts incur delay or injected failure.
Parameters: version (in) - response backend version.

	errorRate (in) - valid checkout failure percentage.
	latency (in) - valid checkout delay.

Returns: Handler for mounting on the demo listener or httptest server.
*/
func newDemoHandler(version string, errorRate float64, latency time.Duration) http.Handler {
	mux := http.NewServeMux() // Isolated route table per backend instance.
	/*
		Function: callback
		Purpose: Serves the storefront root and rejects unknown non-API paths.
		Precondition: The immutable demo handler configuration is validated.
		Postcondition: Writes one asset or JSON 404 response.
		Parameters: response (out) - HTTP response; request (in) - current request; captured configuration/fixtures (in-out) - route-specific state.
		Returns: None.
	*/
	mux.HandleFunc("/", func(response http.ResponseWriter, request *http.Request) { // Route storefront and unknown non-API paths.
		if request.URL.Path != "/" {
			writeDemoError(response, http.StatusNotFound, "not found", "")
			return
		}
		serveDemoAsset(response, request, "web/index.html", "text/html; charset=utf-8")
	})
	/*
		Function: callback
		Purpose: Serves the shared embedded stylesheet.
		Precondition: Embedded stylesheet exists.
		Postcondition: Delegates GET/HEAD and method handling to serveDemoAsset.
		Parameters: response (out) - HTTP response; request (in) - current request; captured configuration/fixtures (in-out) - route-specific state.
		Returns: None.
	*/
	mux.HandleFunc("/style.css", func(response http.ResponseWriter, request *http.Request) { // Serve shared storefront styles.
		serveDemoAsset(response, request, "web/style.css", "text/css; charset=utf-8")
	})
	/*
		Function: callback
		Purpose: Serves the shared embedded storefront behavior.
		Precondition: Embedded JavaScript exists.
		Postcondition: Delegates GET/HEAD and method handling to serveDemoAsset.
		Parameters: response (out) - HTTP response; request (in) - current request; captured configuration/fixtures (in-out) - route-specific state.
		Returns: None.
	*/
	mux.HandleFunc("/app.js", func(response http.ResponseWriter, request *http.Request) { // Serve shared storefront behavior.
		serveDemoAsset(response, request, "web/app.js", "text/javascript; charset=utf-8")
	})
	/*
		Function: callback
		Purpose: Serializes the frozen synthetic catalog for GET requests.
		Precondition: Handler is initialized.
		Postcondition: Returns only copied catalog values or the documented method error.
		Parameters: response (out) - HTTP response; request (in) - current request; captured configuration/fixtures (in-out) - route-specific state.
		Returns: None.
	*/
	mux.HandleFunc("/products", func(response http.ResponseWriter, request *http.Request) { // Return the fixed synthetic catalog.
		if request.Method != http.MethodGet {
			writeDemoError(response, http.StatusMethodNotAllowed, "method not allowed", http.MethodGet)
			return
		}
		catalog := make([]map[string]any, 0, 2)  // Fresh JSON-safe catalog rows for this response.
		for _, item := range catalogProducts() { // Convert private product values to the fixed wire schema.
			catalog = append(catalog, map[string]any{"id": item.id, "name": item.name, "price": item.price})
		}
		writeDemoJSON(response, http.StatusOK, catalog)
	})
	/*
		Function: callback
		Purpose: Validates checkout, applies cancellable fixture latency and returns an actual success or injected HTTP 500.
		Precondition: Handler configuration is valid.
		Postcondition: Only valid checkout requests incur injected latency or failures.
		Parameters: response (out) - HTTP response; request (in) - checkout body/context; captured version, errorRate and latency (in) - immutable validated configuration.
		Returns: None.
	*/
	mux.HandleFunc("/checkout", func(response http.ResponseWriter, request *http.Request) { // Validate and simulate one checkout request.
		if request.Method != http.MethodPost {
			writeDemoError(response, http.StatusMethodNotAllowed, "method not allowed", http.MethodPost)
			return
		}
		total, err := decodeCheckout(request.Body) // Reject malformed/unknown product payloads before latency or randomness.
		if err != nil {
			writeDemoError(response, http.StatusBadRequest, err.Error(), "")
			return
		}
		if latency > 0 { // Valid checkouts alone receive configured latency.
			timer := time.NewTimer(latency) // Cancellable delay for this request.
			select {
			case <-timer.C:
			case <-request.Context().Done():
				timer.Stop()
				return
			}
		}
		if rand.Float64()*100 < errorRate { // Standard library global source is safe for concurrent requests.
			writeDemoError(response, http.StatusInternalServerError, "simulated checkout failure", "")
			return
		}
		writeDemoJSON(response, http.StatusOK, map[string]any{"version": version, "success": true, "total": total, "free_shipping": version == "v2"})
	})
	return mux
}

/*
Function: catalogProducts
Purpose: Returns a fresh copy of the frozen two-product synthetic catalog.
Precondition: None.
Postcondition: Mutating the returned slice cannot change shared catalog data.
Parameters: None.
Returns: Mug and shirt catalog values in contract order.
*/
func catalogProducts() []product {
	return []product{{id: "mug", name: "ARES Mug", price: 12.5}, {id: "shirt", name: "ARES Shirt", price: 20}}
}

/*
Function: decodeCheckout
Purpose: Requires exactly one JSON object with a single known product_id field and no trailing JSON.
Precondition: body is an HTTP request body, possibly empty or malformed.
Postcondition: Body is consumed once; no delay or simulated outcome occurs here.
Parameters: body (in) - checkout JSON stream.
Returns: Product total in USD or a safe validation error.
*/
func decodeCheckout(body io.Reader) (float64, error) {
	encoded, err := io.ReadAll(io.LimitReader(body, 1<<20+1)) // Bound untrusted local request bodies to one MiB.
	if err != nil {
		return 0, fmt.Errorf("could not read checkout request")
	}
	if len(encoded) > 1<<20 {
		return 0, fmt.Errorf("checkout request is too large")
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded)) // Token parsing catches duplicate as well as extra object fields.
	opening, err := decoder.Token()                      // First token must open one JSON object.
	if err != nil {
		return 0, fmt.Errorf("checkout request must contain a valid product_id")
	}
	openingDelimiter, objectOpened := opening.(json.Delim) // Opening token kind for structural validation.
	if !objectOpened || openingDelimiter != '{' {
		return 0, fmt.Errorf("checkout request must be one JSON object")
	}
	if !decoder.More() { // Empty objects do not provide the required identifier.
		return 0, fmt.Errorf("product_id is required")
	}
	fieldName, err := decoder.Token() // The sole permitted object member name.
	if err != nil || fieldName != "product_id" {
		return 0, fmt.Errorf("checkout request may contain only product_id")
	}
	var productID string                               // Required catalog identifier decoded as a JSON string.
	if err := decoder.Decode(&productID); err != nil { // Product identifier decoding failure.
		return 0, fmt.Errorf("product_id must be a string")
	}
	if decoder.More() { // Reject additional fields, including duplicate product_id keys.
		return 0, fmt.Errorf("checkout request must contain exactly one field")
	}
	closing, err := decoder.Token() // The object must close before any trailing-data check.
	if err != nil || closing != json.Delim('}') {
		return 0, fmt.Errorf("checkout request must contain one JSON object")
	}
	var trailing any                                               // Additional JSON value, if any, is rejected.
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) { // Trailing-value result; only normal EOF is valid.
		return 0, fmt.Errorf("checkout request must contain exactly one JSON object")
	}
	if strings.TrimSpace(productID) == "" {
		return 0, fmt.Errorf("product_id is required")
	}
	for _, item := range catalogProducts() { // Match only the frozen known identifiers.
		if productID == item.id {
			return item.price, nil
		}
	}
	return 0, fmt.Errorf("unknown product_id")
}

/*
Function: serveDemoAsset
Purpose: Serves one embedded storefront resource for GET or HEAD.
Precondition: assetPath and contentType are compile-time-owned values.
Postcondition: Unknown asset methods return 405; HEAD never writes the asset body.
Parameters: response (out) - HTTP response writer.

	request (in) - asset request.
	assetPath (in) - embedded file path.
	contentType (in) - exact MIME type.

Returns: None.
*/
func serveDemoAsset(response http.ResponseWriter, request *http.Request, assetPath string, contentType string) {
	if request.Method != http.MethodGet && request.Method != http.MethodHead {
		writeDemoError(response, http.StatusMethodNotAllowed, "method not allowed", "GET, HEAD")
		return
	}
	content, err := storefrontAssets.ReadFile(assetPath) // Read embedded content before response headers.
	if err != nil {
		writeDemoError(response, http.StatusInternalServerError, "internal server error", "")
		return
	}
	response.Header().Set("Content-Type", contentType)
	response.Header().Set("Cache-Control", "no-cache")
	response.WriteHeader(http.StatusOK)
	if request.Method == http.MethodGet {
		_, _ = response.Write(content)
	}
}

/*
Function: writeDemoJSON
Purpose: Encodes demo JSON before writing a successful status.
Precondition: value consists of JSON-supported catalog or checkout values.
Postcondition: Encoding failure returns a generic JSON 500 instead of partial success.
Parameters: response (out) - response writer.

	status (in) - successful HTTP status.
	value (in) - JSON response value.

Returns: None.
*/
func writeDemoJSON(response http.ResponseWriter, status int, value any) {
	encoded, err := json.Marshal(value) // Marshal before writing status or content.
	if err != nil {
		writeDemoError(response, http.StatusInternalServerError, "internal server error", "")
		return
	}
	response.Header().Set("Content-Type", "application/json; charset=utf-8")
	response.Header().Set("Cache-Control", "no-store")
	response.WriteHeader(status)
	_, _ = response.Write(encoded)
}

/*
Function: writeDemoError
Purpose: Emits the exact one-field demo error schema and optional Allow header.
Precondition: reason is nonempty.
Postcondition: One JSON error body and no permissive CORS headers are written.
Parameters: response (out) - response writer.

	status (in) - HTTP error status.
	reason (in) - safe human-readable error.
	allow (in) - allowed methods or empty when absent.

Returns: None.
*/
func writeDemoError(response http.ResponseWriter, status int, reason string, allow string) {
	response.Header().Set("Content-Type", "application/json; charset=utf-8")
	response.Header().Set("Cache-Control", "no-store")
	if allow != "" {
		response.Header().Set("Allow", allow)
	}
	encoded, _ := json.Marshal(map[string]string{"error": reason}) // String-only error payload is always encodable.
	response.WriteHeader(status)
	_, _ = response.Write(encoded)
}

/*
Function: fail
Purpose: Writes a safe startup error and exits with a nonzero status.
Precondition: message describes a flag/configuration/listener failure.
Postcondition: Process terminates with status one.
Parameters: message (in) - diagnostic for the local operator.
Returns: None.
*/
func fail(message string) {
	fmt.Fprintln(os.Stderr, message)
	os.Exit(1)
}
