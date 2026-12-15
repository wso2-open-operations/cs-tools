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
package paging

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/apierror"
)

// CaseState reads GET /cases/{id} and returns the case's state as
// entity-service sends it ("closed", "solution_proposed", ...; empty when the
// case has none), for the SME calls' case check. Only the state is decoded:
// the rest of the case is not this caller's. A failure keeps only its status,
// like SMEGitIssueAlerts, since a body can name the case or a person.
func (c *EntityClient) CaseState(ctx context.Context, caseID string) (string, error) {
	if strings.TrimSpace(caseID) == "" {
		return "", fmt.Errorf("escalation: caseId is required")
	}
	raw, err := c.do(ctx, http.MethodGet, "/cases/"+url.PathEscape(caseID), nil)
	var ae *apierror.Error
	if errors.As(err, &ae) {
		return "", &apierror.Error{StatusCode: ae.StatusCode}
	}
	if err != nil {
		return "", err
	}
	var parsed struct {
		State *string `json:"state"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("escalation: decode the case state: %w", err)
	}
	if parsed.State == nil {
		return "", nil
	}
	return *parsed.State, nil
}
