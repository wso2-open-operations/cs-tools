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
	"log/slog"
	"net/http"
	"net/url"
	"strings"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/apierror"
)

// caseResponseReader says whether a case's response SLA is already met.
// Satisfied by *EntityClient.
type caseResponseReader interface {
	CaseResponseMet(ctx context.Context, caseID string) (bool, error)
}

// CaseResponseMet reads the case's RESPONSE clock (GET
// /sla-status/clock-state, the latest clock whatever its stage) and reports
// whether it is met: ACHIEVED (an engineer replied, or the case was closed)
// or COMPLETED. A running, paused or breached clock is not met, nor is one
// CANCELLED: converting an unanswered case into a security report cancels
// its clock, and that case still needs an answer. No clock is not met. A
// failure keeps only its status, like CaseState.
func (c *EntityClient) CaseResponseMet(ctx context.Context, caseID string) (bool, error) {
	if strings.TrimSpace(caseID) == "" {
		return false, fmt.Errorf("escalation: caseId is required")
	}
	path := "/sla-status/clock-state?workItemId=" + url.QueryEscape(caseID) + "&target=RESPONSE"
	raw, err := c.do(ctx, http.MethodGet, path, nil)
	var ae *apierror.Error
	if errors.As(err, &ae) {
		return false, &apierror.Error{StatusCode: ae.StatusCode}
	}
	if err != nil {
		return false, err
	}
	var parsed struct {
		Found bool   `json:"found"`
		Stage string `json:"stage"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return false, fmt.Errorf("escalation: decode the response clock: %w", err)
	}
	if !parsed.Found {
		return false, nil
	}
	switch strings.ToUpper(strings.TrimSpace(parsed.Stage)) {
	case "ACHIEVED", "COMPLETED":
		return true, nil
	}
	return false, nil
}

// caseResponseMet reports whether a case.created should start no chain
// because the case's response SLA is already met. No reader, or a read that
// fails, never silences a case: it pages.
func (e *Engine) caseResponseMet(ctx context.Context, caseID string) bool {
	if e.responses == nil {
		return false
	}
	met, err := e.responses.CaseResponseMet(ctx, caseID)
	if err != nil {
		attrs := []any{"incidentId", caseID, "ladder", ladderName(e.cfg.Kind)}
		var ae *apierror.Error
		if errors.As(err, &ae) {
			attrs = append(attrs, "statusCode", ae.StatusCode)
		} else {
			attrs = append(attrs, "errKind", fmt.Sprintf("%T", err))
		}
		slog.WarnContext(ctx, "escalation: could not read the case's response SLA; paging it", attrs...)
		return false
	}
	return met
}
