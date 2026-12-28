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

// Package plgoverview is the weekly PLG overview email: the Overview's charts for the last
// week and a table of the corporate, eligible registrations in it, mailed to the task's own
// audience. entity-service counts everything (GET /plg/analytics/dashboard and POST
// /plg/analytics/eligible-corporate-registrations); this task only fetches, looks each owner's
// email up in the Cloud Directory to show it masked, and renders.
package plgoverview

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/httpsec"
)

var tokenFetchTimeout = 10 * time.Second

// callTimeout bounds one entity-service call.
const callTimeout = 60 * time.Second

// maxReplyBytes caps an entity-service reply.
const maxReplyBytes = 4 << 20

// Config holds the entity-service client's configuration.
type Config struct {
	BaseURL      string
	TokenURL     string
	ClientID     string
	ClientSecret string
	Scopes       []string
}

// Client calls entity-service's PLG analytics endpoints.
type Client struct {
	http    *http.Client
	baseURL string
}

// NewClient constructs a Client authenticated via the client credentials grant.
func NewClient(cfg Config) (*Client, error) {
	if err := httpsec.RequireSecureURL(cfg.TokenURL); err != nil {
		return nil, fmt.Errorf("plgoverview: token URL: %w", err)
	}
	if err := httpsec.RequireSecureURL(cfg.BaseURL); err != nil {
		return nil, fmt.Errorf("plgoverview: base URL: %w", err)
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

// CountByLabel is one bar of a count chart.
type CountByLabel struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

// Series is one line of the registration trend.
type Series struct {
	Label  string `json:"label"`
	Counts []int  `json:"counts"`
}

// TimeSeries is the trend over its day buckets.
type TimeSeries struct {
	Buckets []string `json:"buckets"`
	Series  []Series `json:"series"`
}

// CampaignQualification is one campaign's registrations by eligibility outcome.
type CampaignQualification struct {
	Label       string `json:"label"`
	Eligible    int    `json:"eligible"`
	Monitor     int    `json:"monitor"`
	Excluded    int    `json:"excluded"`
	NotAssessed int    `json:"notAssessed"`
}

// Dashboard is the part of entity-service's dashboard payload the report draws.
type Dashboard struct {
	Summary struct {
		TotalRegistrations int `json:"totalRegistrations"`
	} `json:"summary"`
	RegistrationsOverTime       TimeSeries              `json:"registrationsOverTime"`
	RegistrationsByRegion       []CountByLabel          `json:"registrationsByRegion"`
	RegistrationsByEntryProduct []CountByLabel          `json:"registrationsByEntryProduct"`
	ActivationsByProduct        []CountByLabel          `json:"activationsByProduct"`
	UTMCampaigns                []CountByLabel          `json:"utmCampaigns"`
	EmailClassification         []CountByLabel          `json:"emailClassification"`
	QualificationOverview       []CountByLabel          `json:"qualificationOverview"`
	QualifiedByCampaign         []CampaignQualification `json:"qualifiedByCampaign"`
}

// Row is one eligible corporate registration. The owner's email is not here: only the Cloud
// user id, which the Cloud Directory turns into one.
type Row struct {
	MoesifCompanyID  *string   `json:"moesifCompanyId"`
	OwnerUserID      *string   `json:"ownerUserId"`
	Region           *string   `json:"region"`
	RegisteredOn     time.Time `json:"registeredOn"`
	EntryProduct     string    `json:"entryProduct"`
	UTMCampaign      *string   `json:"utmCampaign"`
	SubscriptionTier *string   `json:"subscriptionTier"`
}

// Eligible is the table's rows and the number the period holds in all.
type Eligible struct {
	Registrations []Row `json:"registrations"`
	Total         int   `json:"total"`
}

// Dashboard reads the Overview for the period from the given day (YYYY-MM-DD) to now.
func (c *Client) Dashboard(ctx context.Context, from, to string) (*Dashboard, error) {
	var out Dashboard
	query := "from=" + url.QueryEscape(from)
	if to != "" {
		query += "&to=" + url.QueryEscape(to)
	}
	if err := c.do(ctx, http.MethodGet, "/plg/analytics/dashboard?"+query, nil, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// EligibleRegistrations reads the corporate, eligible registrations of the period, newest first.
func (c *Client) EligibleRegistrations(ctx context.Context, from, to string, limit int) (*Eligible, error) {
	var out Eligible
	body := map[string]any{"from": from, "limit": limit}
	if to != "" {
		body["to"] = to
	}
	if err := c.do(ctx, http.MethodPost, "/plg/analytics/eligible-corporate-registrations", body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (c *Client) do(ctx context.Context, method, path string, payload, out any) error {
	var reader io.Reader
	if payload != nil {
		body, err := json.Marshal(payload)
		if err != nil {
			return fmt.Errorf("plgoverview: encode request: %w", err)
		}
		reader = bytes.NewReader(body)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return fmt.Errorf("plgoverview: build request: %w", err)
	}
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("plgoverview: %s %s: %w", method, strings.SplitN(path, "?", 2)[0], err)
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, err := io.ReadAll(io.LimitReader(resp.Body, maxReplyBytes+1))
	if err != nil {
		return fmt.Errorf("plgoverview: read response body: %w", err)
	}
	if len(respBody) > maxReplyBytes {
		return fmt.Errorf("plgoverview: reply over %d bytes", maxReplyBytes)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return &apierror.Error{StatusCode: resp.StatusCode, Body: string(respBody)}
	}
	if err := json.Unmarshal(respBody, out); err != nil {
		return fmt.Errorf("plgoverview: decode response: %w", err)
	}
	return nil
}
