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
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
)

// billingClient is the part of BillingClient the applier calls.
type billingClient interface {
	ListSubscriptions(ctx context.Context, orgID string) ([]Subscription, error)
	ListBillingAccounts(ctx context.Context, orgID string) ([]BillingAccount, error)
	CreateBillingAccount(ctx context.Context, orgID string) (string, error)
	UpdateSubscription(ctx context.Context, orgID, subscriptionID string, update SubscriptionUpdate) error
	UpdateContract(ctx context.Context, orgID, subscriptionID string, update ContractUpdate) error
	CreateEntitlementOverride(ctx context.Context, orgID string, override CreditOverride) error
}

// ErrSubscriptionGone is returned when the subscription an upgrade names is
// no longer one of the organization's.
var ErrSubscriptionGone = errors.New("the subscription is no longer in WSO2 Cloud")

// ErrSubscriptionProduct is returned when the subscription an upgrade names is
// for another product than the request says: the plan was checked against the
// request's product, so it is not a plan of that subscription. Nothing is
// changed; the request has to be raised again.
var ErrSubscriptionProduct = errors.New("the subscription is for another product")

// ErrBillingAccountUnclear is returned when the organization has several
// active wire billing accounts and its subscriptions do not show which one to
// use. Nothing is created, so no further wire account is added.
var ErrBillingAccountUnclear = errors.New("the organization has several wire billing accounts and none is clearly the one to use")

// BillingApplier applies an approved upgrade through WSO2 Cloud's billing
// admin API, as WSO2 Cloud's own admin script does: it skips a subscription
// already on the plan, picks the organization's wire billing account (or
// creates one when it has none), records it on the request, then moves the
// subscription to the Enterprise plan on that account. An AI credit raise
// creates a "replace" entitlement override with the new allowance. Every
// other request type returns ErrNotAvailable.
type BillingApplier struct {
	Client billingClient
}

// Apply runs the upgrade. Moving a subscription to the plan it is on is
// skipped, and the billing account is reused once recorded, so an approval
// that failed part-way can be retried.
func (a BillingApplier) Apply(ctx context.Context, req Request, rec Recorder) error {
	switch req.Type {
	case TypeUpgradeOrganization:
		return a.applyUpgrade(ctx, req, rec)
	case TypeRaiseAICreditLimit:
		return a.applyCreditLimit(ctx, req)
	default:
		return ErrNotAvailable
	}
}

// maxOverrideReason caps the reason sent with an override.
const maxOverrideReason = 1000

// applyCreditLimit replaces the organization's AI credit allowance until the
// end (UTC) of the request's last day. Repeating it creates the same override
// again, which ends the one before it, so a failed approval can be retried.
func (a BillingApplier) applyCreditLimit(ctx context.Context, req Request) error {
	if req.CreditLimit == nil || *req.CreditLimit < 1 {
		return errors.New("the AI credit request names no allowance")
	}
	expires, err := time.Parse(time.DateOnly, deref(req.CreditLimitExpiresOn))
	if err != nil {
		return errors.New("the AI credit request names no end date")
	}
	reason := planChangeNotes(req)
	if r := []rune(reason); len(r) > maxOverrideReason {
		reason = string(r[:maxOverrideReason])
	}
	override := CreditOverride{
		Metric:        AICreditsMetric,
		Product:       AICreditsProduct,
		Operation:     "replace",
		OverrideLimit: *req.CreditLimit,
		ExpiresAt:     expires.Add(24*time.Hour - time.Second).UTC().Format(time.RFC3339),
		Reason:        reason,
	}
	if err := a.Client.CreateEntitlementOverride(ctx, req.TargetID, override); err != nil {
		return fmt.Errorf("create entitlement override: %w", err)
	}
	return nil
}

// applyUpgrade runs an upgrade (see BillingApplier).
func (a BillingApplier) applyUpgrade(ctx context.Context, req Request, rec Recorder) error {
	subscriptionID, planCode := deref(req.SubscriptionID), deref(req.PlanCode)
	if subscriptionID == "" || planCode == "" {
		return errors.New("the upgrade request names no subscription or plan")
	}
	subs, err := a.Client.ListSubscriptions(ctx, req.TargetID)
	if err != nil {
		return fmt.Errorf("list subscriptions: %w", err)
	}
	i := slices.IndexFunc(subs, func(s Subscription) bool { return s.ID == subscriptionID })
	if i < 0 {
		return ErrSubscriptionGone
	}
	if subs[i].Product != deref(req.Product) {
		return ErrSubscriptionProduct
	}
	if subs[i].PlanCode == planCode {
		// Already on the plan (a retry after the change went through, or a change made
		// elsewhere): the plan change is skipped, as WSO2 Cloud's guide says. The approved
		// contract end is still sent, as the guide's "extend a contract" (the subscription is
		// on an Enterprise plan billed by wire), so it is never recorded as applied while the
		// term it named was not; sending it again on a retry changes nothing.
		contractEnd := deref(req.ContractEnd)
		if contractEnd == "" {
			slog.InfoContext(ctx, "wso2 cloud: subscription already on the plan, nothing to change",
				"requestId", req.ID, "number", req.Number, "subscriptionId", subscriptionID)
			return nil
		}
		slog.InfoContext(ctx, "wso2 cloud: subscription already on the plan, only the contract end is sent",
			"requestId", req.ID, "number", req.Number, "subscriptionId", subscriptionID)
		update := ContractUpdate{ContractEnd: contractEnd, Notes: planChangeNotes(req)}
		if err := a.Client.UpdateContract(ctx, req.TargetID, subscriptionID, update); err != nil {
			return fmt.Errorf("update contract end: %w", err)
		}
		return nil
	}
	accountID := deref(req.BillingAccountID)
	if accountID == "" {
		if accountID, err = a.billingAccount(ctx, req, subs, rec); err != nil {
			return err
		}
	}
	update := SubscriptionUpdate{
		PlanCode:         planCode,
		BillingAccountID: accountID,
		BillingPeriod:    BillingPeriodMonthly,
		ContractEnd:      deref(req.ContractEnd),
		Notes:            planChangeNotes(req),
	}
	if err := a.Client.UpdateSubscription(ctx, req.TargetID, subscriptionID, update); err != nil {
		return fmt.Errorf("update subscription: %w", err)
	}
	return nil
}

// billingAccount picks the wire account the upgrade is billed to and records
// it on the request: the organization's only active wire account, or among
// several the one its subscriptions are already on; with none, a new one.
func (a BillingApplier) billingAccount(ctx context.Context, req Request, subs []Subscription, rec Recorder) (string, error) {
	accounts, err := a.Client.ListBillingAccounts(ctx, req.TargetID)
	if err != nil {
		return "", fmt.Errorf("list billing accounts: %w", err)
	}
	var wire []string
	for _, acc := range accounts {
		if strings.EqualFold(acc.Channel, "wire") && strings.EqualFold(acc.Status, "active") && acc.ID != "" {
			wire = append(wire, acc.ID)
		}
	}
	var picked string
	switch len(wire) {
	case 0:
		created, err := a.Client.CreateBillingAccount(ctx, req.TargetID)
		if err != nil {
			return "", fmt.Errorf("create billing account: %w", err)
		}
		if err := rec.RecordBillingAccount(ctx, created); err != nil {
			// The account exists in WSO2 Cloud but the request does not know
			// it. A retry finds it (the only wire account) and reuses it;
			// logged with its id all the same.
			slog.ErrorContext(ctx, "wso2 cloud: billing account created but not recorded on the request",
				"requestId", req.ID, "number", req.Number, "billingAccountId", created, "err", err)
			return "", fmt.Errorf("record billing account: %w", err)
		}
		return created, nil
	case 1:
		picked = wire[0]
	default:
		var used []string
		for _, s := range subs {
			if slices.Contains(wire, s.BillingAccountID) && !slices.Contains(used, s.BillingAccountID) {
				used = append(used, s.BillingAccountID)
			}
		}
		if len(used) != 1 {
			return "", ErrBillingAccountUnclear
		}
		picked = used[0]
	}
	if err := rec.RecordBillingAccount(ctx, picked); err != nil {
		return "", fmt.Errorf("record billing account: %w", err)
	}
	return picked, nil
}

// planChangeNotes, the notes of a plan change or an override, names the CSM request, so the change can be traced in WSO2
// Cloud's audit log, followed by the requester's optional note.
func planChangeNotes(req Request) string {
	notes := "CSM portal request " + req.Number
	if note := deref(req.Reason); note != "" {
		notes += ": " + note
	}
	return notes
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return strings.TrimSpace(*s)
}
