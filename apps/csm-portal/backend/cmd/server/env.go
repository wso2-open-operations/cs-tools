// Copyright (c) 2027 WSO2 LLC. (https://www.wso2.com).
//
// WSO2 LLC. licenses this file to you under the Apache License,
// Version 2.0 (the "License"); you may not use this file except
// in compliance with the License.
// You may obtain a copy of the License at
//
// http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing,
// software distributed under the License is distributed on an
// "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
// KIND, either express or implied.  See the License for the
// specific language governing permissions and limitations
// under the License.

package main

import (
	"bufio"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
)

// mustHTTPSBaseURL validates value via validateHTTPSBaseURL, exiting the process
// with a logged error if it is invalid. Used for upstream services the backend
// authenticates to with an OAuth2 client, whose token and requests must not
// travel in cleartext.
func mustHTTPSBaseURL(key, value string) string {
	if err := validateHTTPSBaseURL(value); err != nil {
		// Deliberately omit the raw value from this log line: it may carry
		// embedded userinfo (e.g. "https://user:pass@host"), which would
		// otherwise write a credential straight into the startup log.
		slog.Error("invalid environment variable", "key", key, "err", err)
		os.Exit(1)
	}
	return value
}

// validateHTTPSBaseURL reports an error unless value parses as a URL with scheme
// "https", a non-empty host, no embedded userinfo (e.g.
// "https://user:pass@host/...", which could indicate a misconfigured or
// spoofed URL), no query and no fragment. A path is allowed, since API paths are
// appended to the base URL and a gateway-hosted service's base normally has one
// (such as "https://host/org/service/v1.0").
func validateHTTPSBaseURL(value string) error {
	parsed, err := url.Parse(value)
	if err != nil {
		return fmt.Errorf("not a valid URL: %w", err)
	}
	if parsed.Scheme != "https" {
		return fmt.Errorf("must use the https scheme, got %q", parsed.Scheme)
	}
	if parsed.Hostname() == "" {
		return errors.New("must include a host (e.g. \"https://host/...\")")
	}
	if parsed.User != nil {
		return errors.New("must not contain embedded userinfo (e.g. \"https://user:pass@host/...\")")
	}
	if parsed.RawQuery != "" {
		return errors.New("must not include a query string")
	}
	if parsed.Fragment != "" {
		return errors.New("must not include a fragment")
	}
	return nil
}

// optionalHTTPSBaseURL reads key and, if set, validates it exactly like
// mustHTTPSBaseURL (a configured-but-malformed URL is still a real
// misconfiguration worth failing startup over). An unset key returns "",
// leaving the dependent upstream unconfigured rather than failing startup.
func optionalHTTPSBaseURL(key string) string {
	v := os.Getenv(key)
	if v == "" {
		return ""
	}
	return mustHTTPSBaseURL(key, v)
}

func mustEnv(key string) string {
	v := os.Getenv(key)
	if v == "" {
		slog.Error("required environment variable is not set", "key", key)
		os.Exit(1)
	}
	return v
}

func envOrDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// mustPort returns the value of the given environment variable (or def if
// unset) as a bare port number, e.g. "8080" — not an address like ":8080" or
// "localhost:8080". Exits the process if the value isn't a valid TCP port.
func mustPort(key, def string) string {
	v := envOrDefault(key, def)
	port, err := strconv.Atoi(v)
	if err != nil || port < 1 || port > 65535 {
		slog.Error("environment variable must be a plain port number (e.g. \"8080\"), not an address", "key", key, "value", v)
		os.Exit(1)
	}
	return v
}

// loadDotEnv reads a .env file and sets any unset environment variables from it.
// Silently ignored if the file does not exist; logs a warning for any other error.
func loadDotEnv(path string) {
	f, err := os.Open(path) // #nosec G304 -- path is always the hardcoded literal ".env" at the only call site
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("loadDotEnv: failed to open .env file", "err", err)
		}
		return
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		// Strip surrounding quotes from value.
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		if os.Getenv(k) == "" {
			_ = os.Setenv(k, v)
		}
	}
	if err := scanner.Err(); err != nil {
		slog.Warn("loadDotEnv: error reading .env file", "err", err)
	}
}

func splitComma(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			result = append(result, t)
		}
	}
	return result
}
