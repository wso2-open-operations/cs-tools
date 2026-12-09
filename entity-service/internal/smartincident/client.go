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

// Package smartincident is the client of csm-ai-integration-service's POST /ai/smart-incidents/analyse, which groups
// one window of SRE alerts by root cause. It sends only the cleaned alert fields the request type holds. It
// authenticates with an OAuth2 client-credentials grant (a Choreo connection); with no credentials it sends no
// Authorization header (a local stack).
package smartincident

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	// defaultTimeout covers the model call (the AI service's CLAUDE_TIMEOUT, 45s by default) and its one retry.
	defaultTimeout   = 120 * time.Second
	tokenExpirySlack = 30 * time.Second
	maxResponseBytes = 1 << 20
)

// Alert is one alert type of the window: its cleaned fields only.
type Alert struct {
	ID              string    `json:"id"`
	Number          string    `json:"number"`
	Source          string    `json:"source"`
	MetricName      string    `json:"metricName"`
	Severity        string    `json:"severity"`
	Category        string    `json:"category"`
	State           string    `json:"state"`
	FirstReceivedOn time.Time `json:"firstReceivedOn"`
	LastReceivedOn  time.Time `json:"lastReceivedOn"`
	FireCount       int       `json:"fireCount"`
}

// Request is one window of one service and environment.
type Request struct {
	Service     string    `json:"service"`
	Environment string    `json:"environment"`
	WindowStart time.Time `json:"windowStart"`
	WindowEnd   time.Time `json:"windowEnd"`
	Alerts      []Alert   `json:"alerts"`
}

// RootCause is one ranked root cause.
type RootCause struct {
	Rank            int      `json:"rank"`
	Description     string   `json:"description"`
	ConfidenceScore int      `json:"confidenceScore"`
	Evidence        []string `json:"evidence"`
}

// Group is alerts that share a root cause.
type Group struct {
	Title      string      `json:"title"`
	Summary    string      `json:"summary"`
	Reasoning  string      `json:"reasoning"`
	AlertIDs   []string    `json:"alertIds"`
	RootCauses []RootCause `json:"rootCauses"`
	Leftover   bool        `json:"leftover"`
}

// Result is the window's analysis.
type Result struct {
	Groups []Group `json:"groups"`
}

// Error is a failed analysis. Permanent means a retry cannot help (the request was refused, or the AI service has
// no model configured), so the caller falls back at once.
type Error struct {
	Status    int
	Code      string
	Permanent bool
}

func (e *Error) Error() string {
	return fmt.Sprintf("smart incident analysis: status %d %s", e.Status, e.Code)
}

// Credentials is the Choreo connection's OAuth2 client credentials; empty sends no token.
type Credentials struct {
	TokenURL     string
	ClientID     string
	ClientSecret string
}

// Client calls the AI service.
type Client struct {
	baseURL    string
	creds      Credentials
	httpClient *http.Client

	mu     sync.Mutex
	token  string
	expiry time.Time
}

// NewClient returns a client of the AI service at baseURL.
func NewClient(baseURL string, creds Credentials) *Client {
	return &Client{baseURL: strings.TrimRight(baseURL, "/"), creds: creds, httpClient: &http.Client{Timeout: defaultTimeout}}
}

// Analyse sends one window and returns its groups. A 401 refreshes the token and tries once more.
func (c *Client) Analyse(ctx context.Context, req Request) (Result, error) {
	body, err := json.Marshal(req)
	if err != nil {
		return Result{}, fmt.Errorf("smart incident analysis: encode request: %w", err)
	}
	res, err := c.analyseOnce(ctx, body)
	var apiErr *Error
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized {
		c.invalidate()
		res, err = c.analyseOnce(ctx, body)
	}
	return res, err
}

func (c *Client) analyseOnce(ctx context.Context, body []byte) (Result, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/ai/smart-incidents/analyse", bytes.NewReader(body))
	if err != nil {
		return Result{}, fmt.Errorf("smart incident analysis: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	if c.creds.TokenURL != "" {
		token, err := c.accessToken(ctx)
		if err != nil {
			return Result{}, err
		}
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return Result{}, fmt.Errorf("smart incident analysis: AI service unavailable: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return Result{}, fmt.Errorf("smart incident analysis: read response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal(raw, &e)
		return Result{}, &Error{Status: resp.StatusCode, Code: e.Code, Permanent: isPermanent(resp.StatusCode, e.Code)}
	}
	var res Result
	if err := json.Unmarshal(raw, &res); err != nil {
		return Result{}, fmt.Errorf("smart incident analysis: decode response: %w", err)
	}
	return res, nil
}

// isPermanent: a refused or invalid request, or no model configured, will answer the same next time.
func isPermanent(status int, code string) bool {
	switch {
	case code == "not_configured":
		return true
	case status == http.StatusTooManyRequests, status == http.StatusUnauthorized:
		return false
	case status >= 400 && status < 500:
		return true
	}
	return false
}

type tokenResponse struct {
	AccessToken string `json:"access_token"`
	ExpiresIn   int    `json:"expires_in"`
}

func (c *Client) accessToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token != "" && time.Now().Add(tokenExpirySlack).Before(c.expiry) {
		return c.token, nil
	}
	form := url.Values{}
	form.Set("grant_type", "client_credentials")
	form.Set("client_id", c.creds.ClientID)
	form.Set("client_secret", c.creds.ClientSecret)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.creds.TokenURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", fmt.Errorf("smart incident analysis: build token request: %w", err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return "", fmt.Errorf("smart incident analysis: token endpoint unavailable: %w", err)
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return "", fmt.Errorf("smart incident analysis: read token response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("smart incident analysis: token endpoint returned %d", resp.StatusCode)
	}
	var tr tokenResponse
	if err := json.Unmarshal(raw, &tr); err != nil || tr.AccessToken == "" {
		return "", errors.New("smart incident analysis: token endpoint returned no access_token")
	}
	c.token = tr.AccessToken
	c.expiry = time.Now().Add(time.Hour)
	if tr.ExpiresIn > 0 {
		c.expiry = time.Now().Add(time.Duration(tr.ExpiresIn) * time.Second)
	}
	return c.token, nil
}

func (c *Client) invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.token, c.expiry = "", time.Time{}
}
