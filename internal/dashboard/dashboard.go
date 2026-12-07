/*
Assignment: Language Study Project - Part 3
Author: Aryaman Mehra & Mayur Valecha
Course: CSc 372
Instructor: L. McCann
TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa
Due Date: 12/07/2026

Description: Implements the localhost admin JSON API and serves embedded dashboard assets. Route dispatch is exact; JSON is fully marshaled before headers are written so encoding failures cannot leave partial successful responses.
Language: Go 1.27.4 (verified toolchain); Go 1.20 baseline, older toolchain execution unverified.
Ex. Packages: embed, encoding/json, errors, io/fs, net/http, strings, ares/internal/engine (standard library and repository packages only).
Execution: go test ./internal/dashboard; future root application mounts New on the admin listener.
Compilation: go test ./internal/dashboard
Input: In-memory engine.DeploymentEngine implementation supplied by main or tests; HTTP requests on the admin listener.
Deficiencies: Localhost-only demonstration API; no authentication or persistence by design. Separate API snapshots are not atomic across endpoints; combined engine/application wiring is outside this package.
*/

package dashboard

import (
	"embed"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"strings"

	"ares/internal/engine"
)

//go:embed web/*
var dashboardAssets embed.FS // Immutable embedded dashboard files required by go:embed.

/*
Function: New
Purpose: Creates a handler for the exact dashboard API routes and embedded assets.
Precondition: deployment is a non-nil, concurrency-safe engine implementation.
Postcondition: The returned handler exposes only documented API paths and three assets.
Parameters: deployment (in) - implementation of the frozen DeploymentEngine interface.
Returns: HTTP handler ready to mount on the admin listener.
*/
func New(deployment engine.DeploymentEngine) http.Handler {
	/*
		Function: callback
		Purpose: Routes one admin request to exact API or embedded-asset handling.
		Precondition: New received a non-nil engine interface.
		Postcondition: Dispatches one documented route without exposing engine fields.
		Parameters: response (out) - HTTP response; request (in) - admin input; deployment (in-out) - concurrency-safe shared engine interface.
		Returns: None.
	*/
	return http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) { // Route one incoming admin request.
		path := request.URL.Path                                // Exact path used for route selection.
		if strings.HasPrefix(path, "/api/") || path == "/api" { // API paths have distinct JSON errors and cache rules.
			handleAPI(response, request, deployment)
			return
		}
		handleAsset(response, request)
	})
}

/*
Function: handleAPI
Purpose: Dispatches documented API reads and commands while preserving the frozen wire schema.
Precondition: request path is /api or begins with /api/; deployment is safe for concurrent calls.
Postcondition: Every API response is JSON with no-store caching; unknown paths return 404 before method checks.
Parameters: response (out) - HTTP response writer.

	request (in) - current request.
	deployment (in-out) - shared engine interface.

Returns: None.
*/
func handleAPI(response http.ResponseWriter, request *http.Request, deployment engine.DeploymentEngine) {
	response.Header().Set("Content-Type", "application/json; charset=utf-8") // API responses are always JSON.
	response.Header().Set("Cache-Control", "no-store")                       // Live state must not be cached by browsers or proxies.

	allowedMethod := ""       // Required method for a recognized endpoint.
	switch request.URL.Path { // Select only exact contract paths.
	case "/api/status", "/api/metrics", "/api/events":
		allowedMethod = http.MethodGet
	case "/api/deploy", "/api/rollback", "/api/reset":
		allowedMethod = http.MethodPost
	default:
		writeJSONError(response, http.StatusNotFound, "not found")
		return
	}
	if request.Method != allowedMethod { // Includes HEAD and OPTIONS for API endpoints.
		response.Header().Set("Allow", allowedMethod)
		writeJSONError(response, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var value any // Detached snapshot or command result encoded after the operation completes.
	switch request.URL.Path {
	case "/api/status":
		value = deployment.Status()
	case "/api/metrics":
		value = deployment.Metrics()
	case "/api/events":
		value = deployment.Events()
	case "/api/deploy":
		if err := deployment.StartRollout(); err != nil { // Failed command is mapped without exposing unexpected internals.
			writeCommandError(response, err)
			return
		}
		value = deployment.Status()
	case "/api/rollback":
		if err := deployment.Rollback(); err != nil { // Failed command is mapped without exposing unexpected internals.
			writeCommandError(response, err)
			return
		}
		value = deployment.Status()
	case "/api/reset":
		if err := deployment.Reset(); err != nil { // Failed command is mapped without exposing unexpected internals.
			writeCommandError(response, err)
			return
		}
		value = deployment.Status()
	}
	writeJSON(response, http.StatusOK, value) // Marshal first so serialization failures remain clean 500 responses.
}

/*
Function: handleAsset
Purpose: Serves the dashboard HTML, CSS and JavaScript with exact methods and no SPA fallback.
Precondition: request is not an /api path.
Postcondition: Unknown paths return 404; assets allow GET and HEAD.
Parameters: response (out) - HTTP response writer.

	request (in) - current asset request.

Returns: None.
*/
func handleAsset(response http.ResponseWriter, request *http.Request) {
	assetPath := ""   // Embedded path selected by exact route matching.
	contentType := "" // MIME type required for the selected asset.
	switch request.URL.Path {
	case "/":
		assetPath = "web/index.html"
		contentType = "text/html; charset=utf-8"
	case "/style.css":
		assetPath = "web/style.css"
		contentType = "text/css; charset=utf-8"
	case "/app.js":
		assetPath = "web/app.js"
		contentType = "text/javascript; charset=utf-8"
	default:
		writeAssetError(response, http.StatusNotFound, "not found", "")
		return
	}
	if request.Method != http.MethodGet && request.Method != http.MethodHead { // HEAD is permitted on static assets.
		writeAssetError(response, http.StatusMethodNotAllowed, "method not allowed", "GET, HEAD")
		return
	}
	content, err := fs.ReadFile(dashboardAssets, assetPath) // Read embedded content before writing response headers.
	if err != nil {
		writeAssetError(response, http.StatusInternalServerError, "internal server error", "")
		return
	}
	response.Header().Set("Content-Type", contentType) // Explicit MIME type avoids sniffing differences.
	response.WriteHeader(http.StatusOK)
	if request.Method == http.MethodGet { // HEAD returns matching status and headers without a body.
		_, _ = response.Write(content)
	}
}

/*
Function: writeJSON
Purpose: Marshals a response value before setting a success status or writing bytes.
Precondition: value is a valid snapshot or event slice.
Postcondition: A serialization error produces only a generic JSON 500; success produces one JSON document.
Parameters: response (out) - response writer.

	status (in) - HTTP status for successful serialization.
	value (in) - value whose MarshalJSON contract defines the wire schema.

Returns: None.
*/
func writeJSON(response http.ResponseWriter, status int, value any) {
	encoded, err := json.Marshal(value) // Fully encode before writing any response body.
	if err != nil {
		writeJSONError(response, http.StatusInternalServerError, "internal server error")
		return
	}
	response.WriteHeader(status)
	_, _ = response.Write(encoded)
}

/*
Function: writeCommandError
Purpose: Maps typed invalid-state errors to 409 and hides all unexpected details behind 500.
Precondition: failure is non-nil.
Postcondition: Exactly one generic or contract-approved error object is written.
Parameters: response (out) - response writer.

	failure (in) - command error returned by DeploymentEngine.

Returns: None.
*/
func writeCommandError(response http.ResponseWriter, failure error) {
	var invalidState *engine.InvalidStateError // Typed destination used by errors.As.
	if errors.As(failure, &invalidState) {     // Preserve the documented state-transition reason.
		writeJSONError(response, http.StatusConflict, invalidState.Error())
		return
	}
	writeJSONError(response, http.StatusInternalServerError, "internal server error")
}

/*
Function: writeJSONError
Purpose: Emits the exact one-field JSON error schema for API responses.
Precondition: reason is nonempty.
Postcondition: Status and body are written once, with API headers previously set by handleAPI.
Parameters: response (out) - response writer.

	status (in) - error HTTP status.
	reason (in) - user-safe human-readable error reason.

Returns: None.
*/
func writeJSONError(response http.ResponseWriter, status int, reason string) {
	encoded, _ := json.Marshal(map[string]string{"error": reason}) // String-only schema cannot fail to marshal.
	response.WriteHeader(status)
	_, _ = response.Write(encoded)
}

/*
Function: writeAssetError
Purpose: Emits JSON errors for unknown or unsupported asset requests.
Precondition: reason is nonempty.
Postcondition: Unsupported asset methods include the exact Allow header when supplied.
Parameters: response (out) - response writer.

	status (in) - error HTTP status.
	reason (in) - safe asset error reason.
	allow (in) - allowed methods or empty string when not applicable.

Returns: None.
*/
func writeAssetError(response http.ResponseWriter, status int, reason string, allow string) {
	response.Header().Set("Content-Type", "application/json; charset=utf-8") // Asset errors use the contract JSON shape.
	if allow != "" {                                                         // Only method errors advertise allowed methods.
		response.Header().Set("Allow", allow)
	}
	encoded, _ := json.Marshal(map[string]string{"error": reason}) // String-only schema cannot fail to marshal.
	response.WriteHeader(status)
	_, _ = response.Write(encoded)
}
