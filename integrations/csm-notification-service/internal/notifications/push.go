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

package notifications

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/oauthhttp"
)

// PushConfig is the super app push notification service's address and the
// OAuth2 client credentials it is called with.
type PushConfig struct {
	BaseURL      string
	TokenURL     string
	ClientID     string
	ClientSecret string
	Scopes       []string
}

// PushClient sends mobile push notifications through the super app's push
// notification service (POST /event), which looks up each target user's
// devices and delivers to all of them. Authenticated via the OAuth2 client
// credentials grant, as EmailClient is.
//
// NewPushClient never fails and never contacts the token endpoint; a missing
// or invalid configuration only surfaces when SendPushEvent is called.
type PushClient struct {
	http    *http.Client
	baseURL string
}

func NewPushClient(cfg PushConfig) *PushClient {
	return &PushClient{
		http: oauthhttp.NewClient(oauthhttp.Config{
			TokenURL:     cfg.TokenURL,
			ClientID:     cfg.ClientID,
			ClientSecret: cfg.ClientSecret,
			Scopes:       cfg.Scopes,
		}),
		baseURL: strings.TrimRight(cfg.BaseURL, "/"),
	}
}

// PushSourceCSM is the event source the push service knows CSM by.
const PushSourceCSM = "csm"

// PushEvent is the wire shape of POST /event.
type PushEvent struct {
	Source  string      `json:"source"`
	Target  PushTarget  `json:"target"`
	Context PushContext `json:"context"`
}

// PushTarget is who the push goes to: users by email.
type PushTarget struct {
	Users []string `json:"users"`
}

// PushContext is what the push says, and the incident a tap opens.
type PushContext struct {
	Title      string `json:"title"`
	Body       string `json:"body"`
	IncidentID string `json:"incident_id"`
}

// SendPushEvent posts one event to the push service.
func (c *PushClient) SendPushEvent(ctx context.Context, ev PushEvent) error {
	if len(ev.Target.Users) == 0 {
		return fmt.Errorf("notifications: a push needs at least one target user")
	}
	if c.baseURL == "" {
		return fmt.Errorf("notifications: push service URL is not configured")
	}
	body, err := json.Marshal(ev)
	if err != nil {
		return fmt.Errorf("notifications: marshal push event: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/event", bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("notifications: build push request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("notifications: POST /event: %w", err)
	}
	defer resp.Body.Close()
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("notifications: read push response body: %w", err)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		const maxErrBody = 256
		if len(respBody) > maxErrBody {
			respBody = respBody[:maxErrBody]
		}
		return &apierror.Error{StatusCode: resp.StatusCode, Body: string(respBody)}
	}
	return nil
}
