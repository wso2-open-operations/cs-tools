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

package statuspage

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
)

// Snapshot is a cloud's complete state as the page takes it.
type Snapshot struct {
	Cloud          string
	GeneratedAt    string
	Heartbeat      bool
	Monitors       json.RawMessage
	Incidents      json.RawMessage
	Availabilities json.RawMessage
}

// PostSnapshot posts a "snapshot" event to the page for cloud: the same
// path and signature as Post, with the cloud's state under "data" and
// GeneratedAt as both the timestamp and the sequence the page orders
// snapshots by. One attempt, like Post; the next snapshot supersedes a
// failed one.
func (w *Webhook) PostSnapshot(ctx context.Context, s Snapshot) error {
	base, ok := w.baseURL[s.Cloud]
	if !ok {
		return fmt.Errorf("no dashboard URL configured for cloud %q", s.Cloud)
	}
	body, err := json.Marshal(struct {
		Event     string `json:"event"`
		Timestamp string `json:"timestamp"`
		Sequence  string `json:"sequence"`
		Cloud     string `json:"cloud"`
		Heartbeat bool   `json:"heartbeat"`
		Data      struct {
			Monitors       json.RawMessage `json:"monitors"`
			Incidents      json.RawMessage `json:"incidents"`
			Availabilities json.RawMessage `json:"availabilities"`
		} `json:"data"`
	}{
		Event: "snapshot", Timestamp: s.GeneratedAt, Sequence: s.GeneratedAt, Cloud: s.Cloud, Heartbeat: s.Heartbeat,
		Data: struct {
			Monitors       json.RawMessage `json:"monitors"`
			Incidents      json.RawMessage `json:"incidents"`
			Availabilities json.RawMessage `json:"availabilities"`
		}{s.Monitors, s.Incidents, s.Availabilities},
	})
	if err != nil {
		return fmt.Errorf("encode snapshot body: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+webhookPath, bytes.NewReader(body))
	if err != nil {
		return fmt.Errorf("build snapshot request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if secret := w.secretFor(s.Cloud); secret != "" {
		req.Header.Set("X-Webhook-Signature", secret)
	}
	resp, err := w.http.Do(req)
	if err != nil {
		return fmt.Errorf("post snapshot for %s: %w", s.Cloud, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return fmt.Errorf("dashboard for %s returned %d", s.Cloud, resp.StatusCode)
	}
	return nil
}
