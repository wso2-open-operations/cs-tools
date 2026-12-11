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

package handler

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
)

// entityABTAlertRuleClient lists the entity-service calls the ABT case alert
// spaces need.
type entityABTAlertRuleClient interface {
	ListABTAlertRules(ctx context.Context) ([]byte, error)
	CreateABTAlertRule(ctx context.Context, body []byte) ([]byte, error)
	UpdateABTAlertRule(ctx context.Context, ruleID string, body []byte) ([]byte, error)
	DeleteABTAlertRule(ctx context.Context, ruleID string) ([]byte, error)
	TestABTAlertRule(ctx context.Context, ruleID string) ([]byte, error)
}

// ABTAlertRulesHandler proxies the ABT case alert spaces: Google Chat spaces
// that get one CRE ABT's cases, every ABT's, or those with no ABT.
// entity-service decides who may, so this only checks each request's shape
// and forwards known fields. A space's webhook URL is never logged or returned.
type ABTAlertRulesHandler struct {
	entity entityABTAlertRuleClient
	// forwarder reuses Case Alerts' error mapping, which passes
	// entity-service's reason through for statuses a person can act on.
	forwarder *CaseAlertSettingsHandler
}

// NewABTAlertRulesHandler creates an ABTAlertRulesHandler.
func NewABTAlertRulesHandler(entity entityABTAlertRuleClient) *ABTAlertRulesHandler {
	return &ABTAlertRulesHandler{entity: entity, forwarder: &CaseAlertSettingsHandler{}}
}

const (
	maxABTAlertOptions = 8
	maxABTAlertSevs    = 5
	// Up to three SLA checkpoints; entity-service checks which levels.
	maxABTAlertLevels = 3
	// team.key is VARCHAR(64) and may hold spaces ("team draco", 0152).
	maxABTTeamKeyLen = 64
)

// validABTTeamKey accepts any key entity-service could hold: it checks the key
// against its CRE ABTs, so this only bounds it. "" is every ABT.
func validABTTeamKey(k string) bool {
	if !utf8.ValidString(k) || utf8.RuneCountInString(k) > maxABTTeamKeyLen {
		return false
	}
	return strings.IndexFunc(k, unicode.IsControl) < 0
}

// abtAlertOption is one alert a space takes.
type abtAlertOption struct {
	Kind       string   `json:"kind"`
	Severities []string `json:"severities"`
	SLALevels  []int    `json:"slaLevels"`
}

// abtAlertRuleBody is the fields a create or change may carry, re-encoded as
// the forwarded body. Pointers keep an absent field absent on a change.
// TeamKey "" is every ABT; NoABT true is the cases with no ABT.
// ExpectedUpdatedOn (a change only) is the space's updatedOn as the editor
// opened it; entity-service refuses the change (409) when the space was saved
// since. It is forwarded as sent, so its precision is kept.
type abtAlertRuleBody struct {
	TeamKey           *string           `json:"teamKey,omitempty"`
	NoABT             *bool             `json:"noAbt,omitempty"`
	Options           *[]abtAlertOption `json:"options,omitempty"`
	WebhookURL        *string           `json:"webhookUrl,omitempty"`
	ExpectedUpdatedOn *string           `json:"expectedUpdatedOn,omitempty"`
}

// valid checks only b's shape; entity-service checks the values.
func (b abtAlertRuleBody) valid() bool {
	if b.TeamKey != nil && !validABTTeamKey(*b.TeamKey) {
		return false
	}
	if b.Options != nil {
		if len(*b.Options) > maxABTAlertOptions {
			return false
		}
		for _, o := range *b.Options {
			if o.Kind == "" || len(o.Kind) > 32 ||
				len(o.Severities) > maxABTAlertSevs || len(o.SLALevels) > maxABTAlertLevels {
				return false
			}
			for _, sev := range o.Severities {
				if sev == "" || len(sev) > 8 {
					return false
				}
			}
		}
	}
	if b.ExpectedUpdatedOn != nil {
		if len(*b.ExpectedUpdatedOn) > 64 {
			return false
		}
		if _, err := time.Parse(time.RFC3339, *b.ExpectedUpdatedOn); err != nil {
			return false
		}
	}
	return b.WebhookURL == nil || len(*b.WebhookURL) <= maxCaseAlertWebhookLen
}

// errABTScopeConflict refuses a body that is both no ABT and one ABT's.
const errABTScopeConflict = "A space is for one ABT, every ABT, or no ABT: send noAbt true without a teamKey."

// scopeConflict reports whether b says noAbt true with a non-empty teamKey,
// or (on a change) noAbt false with no teamKey, which names no scope.
func (b abtAlertRuleBody) scopeConflict() string {
	switch {
	case b.NoABT != nil && *b.NoABT && b.TeamKey != nil && *b.TeamKey != "":
		return errABTScopeConflict
	case b.NoABT != nil && !*b.NoABT && b.TeamKey == nil:
		return "noAbt false needs a teamKey: an ABT's key, or empty for every ABT."
	}
	return ""
}

// abtAlertRuleCreateBody is a create's body: its ExpectedUpdatedOn (the
// shallower field wins in encoding/json) takes any value and is dropped, since
// a new space has no earlier version, so even a garbled one is not a 400.
type abtAlertRuleCreateBody struct {
	abtAlertRuleBody
	ExpectedUpdatedOn json.RawMessage `json:"expectedUpdatedOn,omitempty"`
}

// readABTAlertRuleBody reads a create's (create true) or a change's body.
func readABTAlertRuleBody(w http.ResponseWriter, r *http.Request, create bool) (abtAlertRuleBody, string, bool) {
	body, callerID, ok := readScheduleBody(w, r)
	if !ok {
		return abtAlertRuleBody{}, "", false
	}
	var b abtAlertRuleBody
	var err error
	if create {
		var cb abtAlertRuleCreateBody
		err = json.Unmarshal(body, &cb)
		b = cb.abtAlertRuleBody
	} else {
		err = json.Unmarshal(body, &b)
	}
	if err != nil || !b.valid() {
		writeError(w, http.StatusBadRequest, "Send only a space's ABT, alerts, and webhook URL, within their limits "+
			"(up to eight alerts, five severities, and three SLA checkpoints each), and expectedUpdatedOn as an RFC 3339 time.")
		return abtAlertRuleBody{}, "", false
	}
	if msg := b.scopeConflict(); msg != "" {
		writeError(w, http.StatusBadRequest, msg)
		return abtAlertRuleBody{}, "", false
	}
	return b, callerID, true
}

// ListABTAlertRules handles GET /team-schedule/abt-alerts/rules.
func (h *ABTAlertRulesHandler) ListABTAlertRules(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	h.forwarder.forward(w, r, user.UserID, "ListABTAlertRules", "Failed to load the ABT case alert spaces.", http.StatusOK,
		h.entity.ListABTAlertRules)
}

// CreateABTAlertRule handles POST /team-schedule/abt-alerts/rules.
func (h *ABTAlertRulesHandler) CreateABTAlertRule(w http.ResponseWriter, r *http.Request) {
	b, callerID, ok := readABTAlertRuleBody(w, r, true)
	if !ok {
		return
	}
	hasScope := b.TeamKey != nil || (b.NoABT != nil && *b.NoABT)
	if !hasScope || b.Options == nil || len(*b.Options) == 0 ||
		b.WebhookURL == nil || strings.TrimSpace(*b.WebhookURL) == "" {
		writeError(w, http.StatusBadRequest,
			"A new space needs an ABT (or every ABT, or no ABT), at least one alert, and a webhook URL.")
		return
	}
	h.forwarder.forward(w, r, callerID, "CreateABTAlertRule", "Failed to save the space.", http.StatusCreated,
		func(ctx context.Context) ([]byte, error) { return h.entity.CreateABTAlertRule(ctx, mustJSON(b)) })
}

// UpdateABTAlertRule handles PATCH /team-schedule/abt-alerts/rules/{ruleId}.
func (h *ABTAlertRulesHandler) UpdateABTAlertRule(w http.ResponseWriter, r *http.Request) {
	ruleID := r.PathValue("ruleId")
	if !uuidRe.MatchString(ruleID) {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	b, callerID, ok := readABTAlertRuleBody(w, r, false)
	if !ok {
		return
	}
	h.forwarder.forward(w, r, callerID, "UpdateABTAlertRule", "Failed to save the space.", http.StatusOK,
		func(ctx context.Context) ([]byte, error) {
			return h.entity.UpdateABTAlertRule(ctx, ruleID, mustJSON(b))
		})
}

// DeleteABTAlertRule handles DELETE /team-schedule/abt-alerts/rules/{ruleId}.
func (h *ABTAlertRulesHandler) DeleteABTAlertRule(w http.ResponseWriter, r *http.Request) {
	h.forwarder.byID(w, r, "ruleId", "DeleteABTAlertRule", "Failed to remove the space.", http.StatusNoContent,
		h.entity.DeleteABTAlertRule)
}

// TestABTAlertRule handles POST /team-schedule/abt-alerts/rules/{ruleId}/test.
func (h *ABTAlertRulesHandler) TestABTAlertRule(w http.ResponseWriter, r *http.Request) {
	h.forwarder.byID(w, r, "ruleId", "TestABTAlertRule", "Failed to send the test card.", http.StatusOK,
		h.entity.TestABTAlertRule)
}
