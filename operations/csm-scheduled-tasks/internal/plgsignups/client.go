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
package plgsignups

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/httpsec"
)

var tokenFetchTimeout = 10 * time.Second

// callTimeout bounds one ingest or failure call.
const callTimeout = 60 * time.Second

// Config holds the entity-service client's configuration.
type Config struct {
	BaseURL      string
	TokenURL     string
	ClientID     string
	ClientSecret string
	Scopes       []string
}

// Client calls entity-service's PLG ingest endpoints.
type Client struct {
	http    *http.Client
	baseURL string
}

// NewClient constructs a Client authenticated via the client credentials grant.
func NewClient(cfg Config) (*Client, error) {
	if err := httpsec.RequireSecureURL(cfg.TokenURL); err != nil {
		return nil, fmt.Errorf("plgsignups: token URL: %w", err)
	}
	if err := httpsec.RequireSecureURL(cfg.BaseURL); err != nil {
		return nil, fmt.Errorf("plgsignups: base URL: %w", err)
	}
	cc := clientcredentials.Config{
		ClientID:     cfg.ClientID,
		ClientSecret: cfg.ClientSecret,
		TokenURL:     cfg.TokenURL,
		Scopes:       cfg.Scopes,
	}
	tokenHTTP := &http.Client{Timeout: tokenFetchTimeout}
	httpsec.RejectInsecureRedirects(tokenHTTP)
	httpClient := cc.Client(context.WithValue(context.Background(), oauth2.HTTPClient, tokenHTTP))
	httpClient.Timeout = callTimeout
	httpsec.RejectInsecureRedirects(httpClient)

	return &Client{http: httpClient, baseURL: strings.TrimRight(cfg.BaseURL, "/")}, nil
}

// Registration is one WSO2 Cloud signup, by id only.
type Registration struct {
	CreatedOn         string `json:"createdOn,omitempty"`
	CompanyID         string `json:"companyId"`
	UserID            string `json:"userId,omitempty"`
	InitiatingProduct string `json:"initiatingProduct"`
	// ExistingOrganizationOnly adds the product to an organisation that already
	// registered and never creates one (an activation, not a registration).
	ExistingOrganizationOnly bool `json:"existingOrganizationOnly,omitempty"`
	// ActivationTrialDays is how long after registering a product can still be
	// activated: an activation later than that is answered "expired".
	ActivationTrialDays int `json:"activationTrialDays,omitempty"`
	// CountryName is where the signup came from, read from the event's request geo object; entity-service keeps it
	// on the organisation, and an empty one leaves a stored country as it is.
	CountryName string `json:"countryName,omitempty"`
	// Metadata is the signup's visit context; nil when the event had none.
	Metadata *Metadata `json:"metadata,omitempty"`
}

// Metadata is a signup's visit context: UTM of the landing URL, Initial* of the
// first visit. It identifies no person.
type Metadata struct {
	UTMSource              string `json:"utmSource,omitempty"`
	UTMMedium              string `json:"utmMedium,omitempty"`
	UTMCampaign            string `json:"utmCampaign,omitempty"`
	InitialUTMSource       string `json:"initialUtmSource,omitempty"`
	InitialUTMMedium       string `json:"initialUtmMedium,omitempty"`
	InitialUTMCampaign     string `json:"initialUtmCampaign,omitempty"`
	ReferringDomain        string `json:"referringDomain,omitempty"`
	InitialReferringDomain string `json:"initialReferringDomain,omitempty"`
	SignInMethod           string `json:"signInMethod,omitempty"`
	PreferredLanguage      string `json:"preferredLanguage,omitempty"`
	Region                 string `json:"region,omitempty"`
}

// empty reports whether no field is set.
func (m Metadata) empty() bool { return m == Metadata{} }

// Result is what became of one registration.
type Result struct {
	Status  string `json:"status"`
	Message string `json:"message"`
}

// Failure is a signup that could not be landed, recorded by ids only.
type Failure struct {
	EventID    string          `json:"eventId,omitempty"`
	EventType  string          `json:"eventType,omitempty"`
	ReceivedAt string          `json:"receivedAt,omitempty"`
	Payload    json.RawMessage `json:"payload"`
	Failure    string          `json:"failure"`
}

// Ingest lands a batch. Each registration lands on its own, so the results
// must be read: a 2xx does not mean every one landed.
func (c *Client) Ingest(ctx context.Context, regs []Registration) ([]Result, error) {
	var out struct {
		Results []Result `json:"results"`
	}
	if err := c.post(ctx, "/plg/registrations/ingest", map[string]any{"registrations": regs}, &out); err != nil {
		return nil, err
	}
	return out.Results, nil
}

// RecordFailure records one failure. entity-service keeps one open row per event id.
func (c *Client) RecordFailure(ctx context.Context, f Failure) error {
	return c.post(ctx, "/plg/ingest-failures", f, nil)
}

// maxReplyBytes caps an entity-service reply.
const maxReplyBytes = 1 << 20

func (c *Client) post(ctx context.Context, path string, payload, out any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("plgsignups: encode request: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("plgsignups: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("plgsignups: POST %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxReplyBytes+1))
	if err != nil {
		return fmt.Errorf("plgsignups: read response body: %w", err)
	}
	if len(respBody) > maxReplyBytes {
		return fmt.Errorf("plgsignups: POST %s: reply over %d bytes", path, maxReplyBytes)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return &apierror.Error{StatusCode: resp.StatusCode, Body: string(respBody)}
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(respBody, out); err != nil {
		return fmt.Errorf("plgsignups: decode response: %w", err)
	}
	return nil
}
