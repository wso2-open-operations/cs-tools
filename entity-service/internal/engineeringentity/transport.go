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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package engineeringentity

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/github"
)

// call sends one authenticated request and decodes a 2xx JSON answer into out
// (nil discards it). On 401 the token is refreshed and the request retried
// once. A non-2xx answer is a *github.Error with a fixed message: the response
// body is never echoed.
func (c *Client) call(ctx context.Context, method, path string, payload, out any) error {
	var raw []byte
	if payload != nil {
		var err error
		if raw, err = json.Marshal(payload); err != nil {
			return fmt.Errorf("engineeringentity: marshal request: %w", err)
		}
	}
	err := c.callOnce(ctx, method, path, raw, out)
	if errors.Is(err, errUnauthorized) {
		c.invalidateToken()
		if err = c.callOnce(ctx, method, path, raw, out); errors.Is(err, errUnauthorized) {
			return &github.Error{StatusCode: http.StatusUnauthorized, Message: "engineering entity service rejected the credentials"}
		}
	}
	return err
}

func (c *Client) callOnce(ctx context.Context, method, path string, payload []byte, out any) error {
	token, err := c.accessToken(ctx)
	if err != nil {
		return err
	}
	var body io.Reader
	if payload != nil {
		body = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, body)
	if err != nil {
		return fmt.Errorf("engineeringentity: build request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/json")
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			return err
		}
		// Do's error names the URL, never a header, so it carries no token.
		return fmt.Errorf("engineeringentity: %s request failed: %w", method, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if err != nil {
		return fmt.Errorf("engineeringentity: read response: %w", err)
	}
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		if out == nil {
			return nil
		}
		if err := json.Unmarshal(data, out); err != nil {
			return errors.New("engineeringentity: response is not the expected JSON")
		}
		return nil
	case resp.StatusCode == http.StatusUnauthorized:
		return errUnauthorized
	default:
		return &github.Error{StatusCode: resp.StatusCode, Message: "engineering entity service refused the request"}
	}
}
