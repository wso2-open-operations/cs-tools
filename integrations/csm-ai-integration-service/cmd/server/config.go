// Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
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
	"fmt"
	"net/url"
	"strings"
	"time"
)

const (
	defaultClaudeModel      = "claude-sonnet-5-5"
	defaultEmailDomainModel = "claude-haiku-5-5"
	// defaultSmartIncidentModel is Claude Haiku 5.5, chosen for its cost per
	// window (2026-12-15); SMART_INCIDENT_MODEL picks another.
	defaultSmartIncidentModel = "claude-haiku-5-5"
	defaultClaudeTimeout      = 45 * time.Second
	// defaultSmartIncidentTimeout is longer than defaultClaudeTimeout: the
	// smart incident call runs the most capable model with up to 8192 output
	// tokens over up to 50 alerts. It stays under entity-service's own client
	// timeout (120s), so a slow call is a 504 here, not a dropped connection.
	defaultSmartIncidentTimeout = 90 * time.Second
)

// config is the model call's configuration, shared by every feature.
//
// APIKey is a secret: never log it. An empty APIKey means model calls are
// off: the service still starts (health answers) and the AI routes answer
// 503, so a local stack without a key still works.
//
// BaseURL is the CSM AI gateway the model calls go to; the key belongs to
// that gateway. It is required whenever APIKey is set: there is no fallback
// to the Anthropic API, where the gateway's key would only fail every call. It
// is deployment configuration: keep internal addresses out of committed files.
//
// IgnoredCatalogueVars names CATALOGUE_DIR and CATALOGUE_FILE when either is
// still set: the catalogue is the one built into the binary (see package
// catalogue) and they are no longer read, so the start warns rather than fails.
//
// EmailDomainModel is the model asked about email domains, SmartIncidentModel
// the one that groups a window of SRE alerts, and SmartIncidentTimeout that
// call's own timeout (Timeout is for the dashboard and email domain calls).
//
// EmailDomainModel is the model asked about email domains.
type config struct {
	APIKey               string
	Model                string
	Timeout              time.Duration
	BaseURL              string
	IgnoredCatalogueVars []string
	EmailDomainModel     string
	SmartIncidentModel   string
	SmartIncidentTimeout time.Duration
	APIKeyHeader         string
}

// defaultKeyHeader is the header the key goes in when CLAUDE_API_KEY_HEADER is
// unset: the Anthropic API's own.
const defaultKeyHeader = "x-api-key"

// KeyHeader is the header the key is sent in, for the startup log line (the
// name only, never the key).
func (c config) KeyHeader() string {
	if c.APIKeyHeader == "" {
		return defaultKeyHeader
	}
	return c.APIKeyHeader
}

// LongestTimeout is the longest a model call may run, for the server's write
// and shutdown timeouts.
func (c config) LongestTimeout() time.Duration {
	return max(c.Timeout, c.SmartIncidentTimeout)
}

// GatewayHost is the host model calls go to, for the startup log line:
// BaseURL's host, or "none" when model calls are off. Never the full URL, so
// a path or query carrying anything sensitive stays out of logs.
func (c config) GatewayHost() string {
	if c.BaseURL == "" {
		return "none"
	}
	u, err := url.Parse(c.BaseURL)
	if err != nil {
		return "invalid"
	}
	return u.Host
}

// Enabled reports whether a model call can be made at all.
func (c config) Enabled() bool { return c.APIKey != "" }

// loadConfig reads ANTHROPIC_API_KEY, CLAUDE_MODEL (default
// defaultClaudeModel), CLAUDE_TIMEOUT (a Go duration, default
// defaultClaudeTimeout, must be > 0), CLAUDE_BASE_URL (an absolute http or
// https URL; required when ANTHROPIC_API_KEY is set), EMAIL_DOMAIN_MODEL
// (default defaultEmailDomainModel), SMART_INCIDENT_MODEL (default
// defaultSmartIncidentModel) and SMART_INCIDENT_TIMEOUT (a Go duration,
// default defaultSmartIncidentTimeout, must be > 0), CLAUDE_API_KEY_HEADER (an
// HTTP header name, default x-api-key: the header the gateway reads the key
// from), and notes CATALOGUE_DIR and
// CATALOGUE_FILE when set, which are no longer read.
// Values are trimmed, so a key pasted with a trailing newline still works.
// Pure, so tests pass their own getenv.
func loadConfig(getenv func(string) string) (config, error) {
	timeout, err := positiveDuration(getenv, "CLAUDE_TIMEOUT", defaultClaudeTimeout)
	if err != nil {
		return config{}, err
	}
	smartIncidentTimeout, err := positiveDuration(getenv, "SMART_INCIDENT_TIMEOUT", defaultSmartIncidentTimeout)
	if err != nil {
		return config{}, err
	}
	baseURL := strings.TrimSpace(getenv("CLAUDE_BASE_URL"))
	if baseURL != "" {
		u, err := url.Parse(baseURL)
		if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return config{}, fmt.Errorf("CLAUDE_BASE_URL must be an absolute http or https URL")
		}
	}
	apiKey := strings.TrimSpace(getenv("ANTHROPIC_API_KEY"))
	if apiKey != "" && baseURL == "" {
		return config{}, fmt.Errorf("CLAUDE_BASE_URL is required when ANTHROPIC_API_KEY is set: the URL of the CSM AI gateway the key belongs to")
	}
	keyHeader := strings.TrimSpace(getenv("CLAUDE_API_KEY_HEADER"))
	if keyHeader != "" && !isHeaderName(keyHeader) {
		return config{}, fmt.Errorf("CLAUDE_API_KEY_HEADER must be an HTTP header name, such as API-Key")
	}
	var ignored []string
	for _, name := range []string{"CATALOGUE_DIR", "CATALOGUE_FILE"} {
		if strings.TrimSpace(getenv(name)) != "" {
			ignored = append(ignored, name)
		}
	}
	return config{
		APIKey:               apiKey,
		Model:                orDefault(getenv("CLAUDE_MODEL"), defaultClaudeModel),
		Timeout:              timeout,
		BaseURL:              baseURL,
		IgnoredCatalogueVars: ignored,
		EmailDomainModel:     orDefault(getenv("EMAIL_DOMAIN_MODEL"), defaultEmailDomainModel),
		SmartIncidentModel:   orDefault(getenv("SMART_INCIDENT_MODEL"), defaultSmartIncidentModel),
		SmartIncidentTimeout: smartIncidentTimeout,
		APIKeyHeader:         keyHeader,
	}, nil
}

// isHeaderName reports whether s is a valid HTTP header name (an RFC 9110
// token): no space, colon or line break can split it into another header.
func isHeaderName(s string) bool {
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case strings.ContainsRune("!#$%&'*+-.^_`|~", r):
		default:
			return false
		}
	}
	return s != ""
}

// positiveDuration reads name as a Go duration greater than zero, or def when
// it is unset.
func positiveDuration(getenv func(string) string, name string, def time.Duration) (time.Duration, error) {
	raw := strings.TrimSpace(getenv(name))
	if raw == "" {
		return def, nil
	}
	d, err := time.ParseDuration(raw)
	if err != nil {
		return 0, fmt.Errorf("%s: invalid duration %q: %w", name, raw, err)
	}
	if d <= 0 {
		return 0, fmt.Errorf("%s: duration must be > 0, got %q", name, raw)
	}
	return d, nil
}

// orDefault is raw trimmed, or def when that is empty.
func orDefault(raw, def string) string {
	if v := strings.TrimSpace(raw); v != "" {
		return v
	}
	return def
}
