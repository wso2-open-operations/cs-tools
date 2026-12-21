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

package wso2cloud

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
)

// SubscriptionLister lists an organization's product subscriptions in a WSO2
// Cloud region, so an upgrade can name the one it moves. An empty region means
// this deployment's only region.
type SubscriptionLister interface {
	ListSubscriptions(ctx context.Context, region, orgID string) ([]Subscription, error)
}

// notConnectedSubscriptions answers every lookup with ErrNotConnected.
type notConnectedSubscriptions struct{}

func (notConnectedSubscriptions) ListSubscriptions(context.Context, string, string) ([]Subscription, error) {
	return nil, ErrNotConnected
}

// dryRunSubscriptions gives every organization the same two sample
// subscriptions, so the upgrade form can be tried on a local stack. Never in a
// real deployment: these subscriptions do not exist.
type dryRunSubscriptions struct{}

func (dryRunSubscriptions) ListSubscriptions(ctx context.Context, region, orgID string) ([]Subscription, error) {
	slog.WarnContext(ctx, "wso2 cloud: dry run, sample subscriptions returned", "orgId", orgID, "region", region)
	return []Subscription{
		{ID: "dry-run-" + orgID + "-identity", Product: "identity", PlanCode: "identity-payg", Status: "active"},
		{ID: "dry-run-" + orgID + "-integration", Product: "integration", PlanCode: "integration-free", Status: "trial", TrialEnd: "2027-01-31T00:00:00Z"},
	}, nil
}

// subscriptionWire is one subscription as the billing admin API returns it.
// The guide names id, a nested product.code and plan_code; subscription_id,
// product_code, a product given as a plain code and a nested plan are accepted
// too, because the full schema (billing-admin-api.v1.yaml) was not available
// when this was written. When it is, tighten this to the real shape.
type subscriptionWire struct {
	ID             string          `json:"id"`
	SubscriptionID string          `json:"subscription_id"`
	Product        json.RawMessage `json:"product"`
	ProductCode    string          `json:"product_code"`
	PlanCode       string          `json:"plan_code"`
	Plan           *struct {
		Code string `json:"code"`
	} `json:"plan"`
	Status           string `json:"status"`
	TrialEnd         string `json:"trial_end"`
	BillingAccountID string `json:"billing_account_id"`
	BillingAccount   *struct {
		ID string `json:"id"`
	} `json:"billing_account"`
}

// productCode reads product as an object ({"code": ...}) or a plain code.
func (r subscriptionWire) productCode() string {
	var code string
	if json.Unmarshal(r.Product, &code) == nil && code != "" {
		return code
	}
	var obj struct {
		Code string `json:"code"`
	}
	if json.Unmarshal(r.Product, &obj) == nil && obj.Code != "" {
		return obj.Code
	}
	return r.ProductCode
}

// parseSubscriptions reads a subscription list (see unwrapList).
func parseSubscriptions(raw json.RawMessage) ([]Subscription, error) {
	var rows []subscriptionWire
	if err := unwrapList(raw, &rows); err != nil {
		return nil, fmt.Errorf("decode subscriptions: %w", err)
	}
	out := make([]Subscription, 0, len(rows))
	for _, r := range rows {
		s := Subscription{ID: r.ID, Product: r.productCode(), PlanCode: r.PlanCode, Status: r.Status, TrialEnd: r.TrialEnd, BillingAccountID: r.BillingAccountID}
		if s.ID == "" {
			s.ID = r.SubscriptionID
		}
		if s.PlanCode == "" && r.Plan != nil {
			s.PlanCode = r.Plan.Code
		}
		if s.BillingAccountID == "" && r.BillingAccount != nil {
			s.BillingAccountID = r.BillingAccount.ID
		}
		if s.ID == "" {
			continue // nothing an upgrade could name
		}
		out = append(out, s)
	}
	return out, nil
}

// listKeys are the keys an object may hold a list under.
var listKeys = []string{"data", "subscriptions", "billing_accounts", "entitlement_overrides", "overrides", "items"}

// unwrapList decodes a list that is either a bare array or an object holding
// it under one of listKeys. Anything else is an error, not an empty list: an
// answer of another shape read as "no billing accounts" would create one.
func unwrapList(raw json.RawMessage, rows any) error {
	raw = bytes.TrimSpace(raw)
	if len(raw) > 0 && raw[0] == '[' {
		return json.Unmarshal(raw, rows)
	}
	var wrapped map[string]json.RawMessage
	if err := json.Unmarshal(raw, &wrapped); err != nil {
		return err
	}
	for _, key := range listKeys {
		if list, ok := wrapped[key]; ok {
			// Only an array is a list: {"data":null} decodes without error into an empty
			// one, which would read as "no billing accounts" and create another.
			if list = bytes.TrimSpace(list); len(list) == 0 || list[0] != '[' {
				return fmt.Errorf("%s: not a list", key)
			}
			if err := json.Unmarshal(list, rows); err != nil {
				return fmt.Errorf("%s: %w", key, err)
			}
			return nil
		}
	}
	return errors.New("no list in the answer")
}
