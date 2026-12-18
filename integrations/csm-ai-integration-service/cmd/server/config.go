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

	"golang.org/x/net/http/httpguts"
)

const (
	defaultClaudeModel      = "claude-sonnet-5-5"
	defaultEmailDomainModel = "claude-haiku-5-5"
	defaultClaudeTimeout    = 45 * time.Second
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
// APIKeyHeader is the header the gateway reads the key from. Empty means the
// default, x-api-key. It is not a secret.
//
// IgnoredCatalogueVars names CATALOGUE_DIR and CATALOGUE_FILE when either is
// still set: the catalogue is the one built into the binary (see package
// catalogue) and they are no longer read, so the start warns rather than fails.
//
// EmailDomainModel is the model asked about email domains.
type config struct {
	APIKey               string
	Model                string
	Timeout              time.Duration
	BaseURL              string
	APIKeyHeader         string
	IgnoredCatalogueVars []string
	EmailDomainModel     string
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
// https URL; required when ANTHROPIC_API_KEY is set), CLAUDE_API_KEY_HEADER
// (optional, a valid HTTP header name; empty keeps x-api-key) and EMAIL_DOMAIN_MODEL
// (default defaultEmailDomainModel), and notes CATALOGUE_DIR and
// CATALOGUE_FILE when set, which are no longer read.
// Values are trimmed, so a key pasted with a trailing newline still works.
// Pure, so tests pass their own getenv.
func loadConfig(getenv func(string) string) (config, error) {
	timeout := defaultClaudeTimeout
	if raw := strings.TrimSpace(getenv("CLAUDE_TIMEOUT")); raw != "" {
		d, err := time.ParseDuration(raw)
		if err != nil {
			return config{}, fmt.Errorf("CLAUDE_TIMEOUT: invalid duration %q: %w", raw, err)
		}
		if d <= 0 {
			return config{}, fmt.Errorf("CLAUDE_TIMEOUT: duration must be > 0, got %q", raw)
		}
		timeout = d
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
	apiKeyHeader := strings.TrimSpace(getenv("CLAUDE_API_KEY_HEADER"))
	if apiKeyHeader != "" && !httpguts.ValidHeaderFieldName(apiKeyHeader) {
		return config{}, fmt.Errorf("CLAUDE_API_KEY_HEADER must be a valid HTTP header name")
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
		APIKeyHeader:         apiKeyHeader,
		IgnoredCatalogueVars: ignored,
		EmailDomainModel:     orDefault(getenv("EMAIL_DOMAIN_MODEL"), defaultEmailDomainModel),
	}, nil
}

// orDefault is raw trimmed, or def when that is empty.
func orDefault(raw, def string) string {
	if v := strings.TrimSpace(raw); v != "" {
		return v
	}
	return def
}
