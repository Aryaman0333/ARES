/*
Assignment: Language Study Project - Part 3
Author: Aryaman Mehra & Mayur Valecha
Course: CSc 372
Instructor: L. McCann
TAs: Muhammad Bilal, Hansen Pranata, Claire Srodawa
Due Date: 12/07/2026

Description: Validates immutable Config inputs with URL parsing and normalized origin comparisons. Rejects unsafe listener recursion without resolving trusted DNS aliases.
Language: Go 1.27.4; Go 1.20 language baseline (older toolchain execution unverified).
Ex. Packages: fmt, math, net, net/url, strconv, strings (standard library only).
Execution: go test ./internal/engine; library, no standalone executable.
Compilation: go build ./internal/engine
Input: Explicit Config values, HTTP requests and engine commands.
Deficiencies: Validation intentionally does not resolve DNS aliases, as specified. Defaults are explicit Config inputs supplied by future command-line wiring; NewConfig itself is unchanged.
*/
package engine

import (
	"fmt"
	"math"
	"net"
	"net/url"
	"strconv"
	"strings"
)

/*
Function: validateConfig
Purpose: Rejects invalid origins, listener addresses and rollout settings before creating a serving engine.
Precondition: None.
Postcondition: No network lookup or listener creation occurs.
Parameters: config (in) - immutable operator inputs.
Returns: Parsed stable/canary origins or an explanatory error.
*/
func validateConfig(config Config) ([2]*url.URL, error) {
	var origins [2]*url.URL                               // Validated original backend identities.
	proxyPort, err := listenerPort(config.ProxyAddress()) // Customer listener port and validation failure.
	if err != nil {
		return origins, fmt.Errorf("proxy address: %w", err)
	}
	adminPort, err := listenerPort(config.AdminAddress()) // Dashboard listener port and validation failure.
	if err != nil {
		return origins, fmt.Errorf("admin address: %w", err)
	}
	if proxyPort == adminPort {
		return origins, fmt.Errorf("proxy and admin ports must differ")
	}
	for index, raw := range []string{config.StableURL(), config.CanaryURL()} { // Backend identity and configured origin text.
		origin, err := parseOrigin(raw) // Parsed origin and syntax/semantic validation failure.
		if err != nil {
			return origins, fmt.Errorf("backend %d: %w", index, err)
		}
		port := originPort(origin)                 // Effective port, including scheme default.
		host := strings.ToLower(origin.Hostname()) // Case-normalized host for local recursion checks.
		address := net.ParseIP(host)               // Literal IP, or nil for a hostname; no DNS resolution.
		if (host == "localhost" || (address != nil && address.IsLoopback())) && (port == proxyPort || port == adminPort) {
			return origins, fmt.Errorf("backend %d routes to an ARES listener", index)
		}
		origins[index] = origin
	}
	if canonicalOrigin(origins[0]) == canonicalOrigin(origins[1]) {
		return origins, fmt.Errorf("backend origins must differ")
	}
	if config.MinimumSamples() == 0 {
		return origins, fmt.Errorf("minimum samples must be positive")
	}
	threshold := config.ErrorThreshold() // Maximum healthy error percentage.
	if math.IsNaN(threshold) || math.IsInf(threshold, 0) || threshold < 0 || threshold > 100 {
		return origins, fmt.Errorf("error threshold must be finite and within [0,100]")
	}
	if config.StageInterval() <= 0 || config.BackendTimeout() <= 0 || config.StageTimeout() <= 0 {
		return origins, fmt.Errorf("engine durations must be positive")
	}
	if config.StageTimeout() < config.StageInterval() {
		return origins, fmt.Errorf("stage timeout must be at least stage interval")
	}
	return origins, nil
}

/*
Function: listenerPort
Purpose: Validates an explicit IPv4 loopback listener without opening it.
Precondition: None.
Postcondition: No I/O occurs.
Parameters: address (in) - listener host:port.
Returns: Numeric port or validation error.
*/
func listenerPort(address string) (int, error) {
	host, port, err := net.SplitHostPort(address) // Listener host, textual port and parse failure.
	if err != nil || host != "127.0.0.1" {
		return 0, fmt.Errorf("listener must use 127.0.0.1 and an explicit port")
	}
	return parsePort(port)
}

/*
Function: parsePort
Purpose: Rejects empty, nondecimal, zero and out-of-range TCP ports.
Precondition: None.
Postcondition: Input is unchanged.
Parameters: text (in) - decimal port string.
Returns: Port within 1–65535 or validation error.
*/
func parsePort(text string) (int, error) {
	for _, digit := range text { // Unused position and decimal character under validation.
		if digit < '0' || digit > '9' {
			return 0, fmt.Errorf("port must contain decimal digits only")
		}
	}
	port, err := strconv.Atoi(text) // Numeric port and conversion failure.
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("port must be within 1–65535")
	}
	return port, nil
}

/*
Function: parseOrigin
Purpose: Accepts only absolute HTTP(S) origins without credentials, prefixes, queries or fragments.
Precondition: None.
Postcondition: No DNS or HTTP requests occur.
Parameters: raw (in) - configured backend URL.
Returns: Private parsed URL or validation error.
*/
func parseOrigin(raw string) (*url.URL, error) {
	origin, err := url.Parse(raw) // Parsed backend origin and URL syntax failure.
	if err != nil {
		return nil, fmt.Errorf("invalid origin URL: %w", err)
	}
	origin.Scheme = strings.ToLower(origin.Scheme)
	if (origin.Scheme != "http" && origin.Scheme != "https") || origin.Hostname() == "" || origin.Opaque != "" || origin.User != nil {
		return nil, fmt.Errorf("backend must be an absolute HTTP(S) origin without user info")
	}
	if (origin.Path != "" && origin.Path != "/") || origin.RawPath != "" || origin.RawQuery != "" || origin.ForceQuery || origin.Fragment != "" || strings.Contains(raw, "#") {
		return nil, fmt.Errorf("backend origin cannot include a path prefix, query or fragment")
	}
	if strings.HasSuffix(origin.Host, ":") {
		return nil, fmt.Errorf("backend port cannot be empty")
	}
	if origin.Port() != "" {
		if _, err := parsePort(origin.Port()); err != nil { // Discarded validated port and backend-port validation failure.
			return nil, err
		} // Discarded numeric port and validation failure.
	}
	// Unbracketed IPv6 is ambiguous as a URL authority; bracketed literals are required.
	if strings.Contains(origin.Hostname(), ":") && (!strings.HasPrefix(origin.Host, "[") || net.ParseIP(origin.Hostname()) == nil) {
		return nil, fmt.Errorf("IPv6 backend hosts must be bracketed IP literals")
	}
	origin.Path = ""
	return origin, nil
}

/*
Function: originPort
Purpose: Obtains the normalized effective TCP port for a validated URL.
Precondition: parseOrigin succeeded.
Postcondition: Origin is unchanged.
Parameters: origin (in) - parsed and validated HTTP(S) origin.
Returns: Explicit port or HTTP(S) default.
*/
func originPort(origin *url.URL) int {
	if origin.Port() != "" {
		port, _ := strconv.Atoi(origin.Port()) // Validated numeric port; conversion cannot fail here.
		return port
	}
	if origin.Scheme == "https" {
		return 443
	}
	return 80
}

/*
Function: canonicalOrigin
Purpose: Normalizes scheme, host case, default port and root path for identity checks.
Precondition: parseOrigin succeeded.
Postcondition: Origin is unchanged.
Parameters: origin (in) - validated origin.
Returns: Canonical origin identity.
*/
func canonicalOrigin(origin *url.URL) string {
	return strings.ToLower(origin.Scheme) + "://" + net.JoinHostPort(strings.ToLower(origin.Hostname()), strconv.Itoa(originPort(origin)))
}
