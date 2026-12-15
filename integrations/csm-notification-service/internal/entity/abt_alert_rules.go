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

package entity

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/abtalerts"
)

// ABTAlertRulesPath is entity-service's internal-caller-only read of every
// saved ABT case alert rule, webhook URL included.
const ABTAlertRulesPath = "/team-schedule/abt-alerts/runtime"

// GetABTAlertRules returns every saved ABT case alert rule. The webhook URLs
// are credentials: never log them. abtalerts.NewSet does the validation.
func (c *CustomerEntityClient) GetABTAlertRules(ctx context.Context) ([]abtalerts.Rule, error) {
	respBody, err := c.do(ctx, http.MethodGet, ABTAlertRulesPath, nil)
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Rules []struct {
			ID    string   `json:"id"`
			Name  string   `json:"name"`
			Teams []string `json:"teams"`
			// NoABT is absent (false) from an entity-service without the
			// "No ABT assigned" scope.
			NoABT   bool `json:"noAbt"`
			Options []struct {
				Kind       string   `json:"kind"`
				Severities []string `json:"severities"`
				SLALevels  []int    `json:"slaLevels"`
			} `json:"options"`
			WebhookURL string `json:"webhookUrl"`
		} `json:"rules"`
	}
	if err := json.Unmarshal(respBody, &parsed); err != nil {
		// The decode error never quotes the body, which carries URLs.
		return nil, fmt.Errorf("entity: decode GetABTAlertRules response: %w", err)
	}
	rules := make([]abtalerts.Rule, 0, len(parsed.Rules))
	for _, r := range parsed.Rules {
		rule := abtalerts.Rule{ID: r.ID, Name: r.Name, Teams: r.Teams, NoABT: r.NoABT, WebhookURL: r.WebhookURL}
		for _, o := range r.Options {
			rule.Options = append(rule.Options, abtalerts.Option{
				Kind: o.Kind, Severities: o.Severities, SLALevels: o.SLALevels,
			})
		}
		rules = append(rules, rule)
	}
	return rules, nil
}
