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

package service

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

const (
	maxWSO2CloudTargetIDLength    = 255
	maxWSO2CloudHandleLength      = 255
	maxWSO2CloudReasonLength      = 2000
	maxWSO2CloudConsentLength     = 1000
	maxWSO2CloudRemarkLength      = 2000
	maxWSO2CloudProductLength     = 100
	maxWSO2CloudPlanCodeLength    = 100
	maxWSO2CloudSubscriptionIDLen = 255
	maxWSO2CloudBillingAccountLen = 255
)

var validWSO2CloudRequestType = map[domain.WSO2CloudRequestType]bool{
	domain.WSO2CloudRequestUpgradeOrganization: true,
	domain.WSO2CloudRequestDeleteOrganization:  true,
	domain.WSO2CloudRequestLockUser:            true,
	domain.WSO2CloudRequestUnlockUser:          true,
	domain.WSO2CloudRequestDisableUser:         true,
	domain.WSO2CloudRequestEnableUser:          true,
	domain.WSO2CloudRequestDeleteUser:          true,
	domain.WSO2CloudRequestRaiseAICreditLimit:  true,
}

var validWSO2CloudRequestStatus = map[domain.WSO2CloudRequestStatus]bool{
	domain.WSO2CloudRequestPending:  true,
	domain.WSO2CloudRequestApproved: true,
	domain.WSO2CloudRequestRejected: true,
}

// wso2CloudRequestNeedsReason lists the types whose requester must say why.
var wso2CloudRequestNeedsReason = map[domain.WSO2CloudRequestType]bool{
	domain.WSO2CloudRequestLockUser:           true,
	domain.WSO2CloudRequestDisableUser:        true,
	domain.WSO2CloudRequestRaiseAICreditLimit: true,
}

const (
	wso2CloudRequestForbiddenMsg = "WSO2 Cloud requests are available to internal callers only"
	wso2CloudCSMPortalOnlyMsg    = "WSO2 Cloud requests can only be decided, applied and cancelled through the CSM Portal"
)

// wso2CloudClaimTTL is how long a claim keeps a request from being rejected or cancelled while its approval is
// applied in WSO2 Cloud. It outlasts the CSM backend's request timeout, so a claim is normally dropped (when the
// approval is recorded, or released after a failure) long before it lapses; a claim left by a crash lapses on its own.
const wso2CloudClaimTTL = 5 * time.Minute

type wso2CloudRequestService struct {
	repo   repository.WSO2CloudRequestRepository
	access AccessService
	// salesforce is nil when Sales Entity is not configured: then a customer upgrade cannot be raised or linked.
	salesforce WSO2CloudSalesforce
	// csmPortalBackendClientID is the CSM portal backend's client id (CSM_PORTAL_BACKEND_CLIENT_ID). Deciding,
	// claiming, applying and cancelling a request is accepted from that client only: it checks the approver role
	// (wso2_cloud_approver or admin) and the cancel rule, which this service has no role list to check. Empty refuses
	// them all.
	csmPortalBackendClientID string
	// now is time.Now; tests replace it to put an approval either side of midnight (UTC).
	now func() time.Time
}

// NewWSO2CloudRequestService constructs a WSO2CloudRequestService. salesforce may be nil (Sales Entity not
// configured); every call that needs it is then a ServiceUnavailableError, and internal upgrades still work.
func NewWSO2CloudRequestService(repo repository.WSO2CloudRequestRepository, access AccessService, salesforce WSO2CloudSalesforce, csmPortalBackendClientID string) WSO2CloudRequestService {
	return &wso2CloudRequestService{repo: repo, access: access, salesforce: salesforce, csmPortalBackendClientID: csmPortalBackendClientID, now: time.Now}
}

// requireCSMPortalBackend admits an internal caller signed in as a person and calling through the CSM portal
// backend, and returns that person's email. The CSM backend is the one place the approver role and the cancel rule
// are checked (the same trust portal banners and de-escalation use), so these writes are refused from any other
// client.
func (s *wso2CloudRequestService) requireCSMPortalBackend(ctx context.Context) (string, error) {
	if err := RequireInternalCaller(ctx, s.access, wso2CloudRequestForbiddenMsg); err != nil {
		return "", err
	}
	email, err := wso2CloudCallerEmail(ctx)
	if err != nil {
		return "", err
	}
	if s.csmPortalBackendClientID == "" || auth.IdentityFromContext(ctx).ClientID != s.csmPortalBackendClientID {
		return "", &apierror.ForbiddenError{Msg: wso2CloudCSMPortalOnlyMsg}
	}
	return email, nil
}

// rejectNUL refuses text with a NUL character, which PostgreSQL cannot store in text columns.
func rejectNUL(field string, value *string) error {
	if value != nil && strings.ContainsRune(*value, 0) {
		return &apierror.ValidationError{Msg: field + " must not contain a NUL character"}
	}
	return nil
}

// wso2CloudCallerEmail is the person acting: requests are raised and resolved by people, so a call with no user token
// (machine-to-machine only) cannot do either.
func wso2CloudCallerEmail(ctx context.Context) (string, error) {
	email := strings.TrimSpace(auth.IdentityFromContext(ctx).UserEmail)
	if email == "" {
		return "", &apierror.UnauthorizedError{Msg: "a user token (x-user-id-token) is required: WSO2 Cloud requests are raised and resolved by people"}
	}
	return email, nil
}

func (s *wso2CloudRequestService) Create(ctx context.Context, req domain.CreateWSO2CloudRequestRequest) (domain.WSO2CloudRequest, error) {
	if err := RequireInternalCaller(ctx, s.access, wso2CloudRequestForbiddenMsg); err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	requestedBy, err := wso2CloudCallerEmail(ctx)
	if err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	clean, err := normalizeWSO2CloudRequest(req)
	if err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	if clean.UpgradeKind != nil && *clean.UpgradeKind == domain.WSO2CloudUpgradeCustomer {
		accountID, projectID, err := s.checkCustomerUpgradeLinkable(ctx, "", clean.TargetID, *clean.SalesforceAccountID, *clean.SalesforceProjectID)
		if err != nil {
			return domain.WSO2CloudRequest{}, err
		}
		// Store the Ids as Salesforce spells them (18 characters), whatever form was sent.
		clean.SalesforceAccountID, clean.SalesforceProjectID = &accountID, &projectID
	}
	return s.repo.Create(ctx, requestedBy, clean)
}

func (s *wso2CloudRequestService) Get(ctx context.Context, id string) (domain.WSO2CloudRequest, error) {
	if err := RequireInternalCaller(ctx, s.access, wso2CloudRequestForbiddenMsg); err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	if err := validateUUIDs("id", []string{id}); err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	return s.repo.Get(ctx, id)
}

func (s *wso2CloudRequestService) Search(ctx context.Context, req domain.SearchWSO2CloudRequestsRequest) (domain.SearchWSO2CloudRequestsResponse, error) {
	if err := RequireInternalCaller(ctx, s.access, wso2CloudRequestForbiddenMsg); err != nil {
		return domain.SearchWSO2CloudRequestsResponse{}, err
	}
	for _, st := range req.Filters.Statuses {
		if !validWSO2CloudRequestStatus[st] {
			return domain.SearchWSO2CloudRequestsResponse{}, &apierror.ValidationError{Msg: fmt.Sprintf("statuses contains invalid value: %q", st)}
		}
	}
	for _, t := range req.Filters.Types {
		if !validWSO2CloudRequestType[t] {
			return domain.SearchWSO2CloudRequestsResponse{}, &apierror.ValidationError{Msg: fmt.Sprintf("types contains invalid value: %q", t)}
		}
	}
	req.Filters.TargetID = trimmedOrNil(req.Filters.TargetID)
	// The repository compares the target id case-insensitively, so an organization's UUID in any case finds its
	// requests with or without a types filter. A search for organization requests only must name a UUID.
	if req.Filters.TargetID != nil && len(req.Filters.Types) > 0 &&
		!slices.ContainsFunc(req.Filters.Types, func(t domain.WSO2CloudRequestType) bool { return !isWSO2CloudOrgRequest(t) }) {
		if err := validateUUIDs("targetId", []string{*req.Filters.TargetID}); err != nil {
			return domain.SearchWSO2CloudRequestsResponse{}, err
		}
	}
	req.Filters.RequestedBy = trimmedOrNil(req.Filters.RequestedBy)
	if err := rejectNUL("targetId", req.Filters.TargetID); err != nil {
		return domain.SearchWSO2CloudRequestsResponse{}, err
	}
	if err := rejectNUL("requestedBy", req.Filters.RequestedBy); err != nil {
		return domain.SearchWSO2CloudRequestsResponse{}, err
	}
	if err := normalizePagination(&req.Pagination); err != nil {
		return domain.SearchWSO2CloudRequestsResponse{}, err
	}
	requests, total, err := s.repo.Search(ctx, req)
	if err != nil {
		return domain.SearchWSO2CloudRequestsResponse{}, err
	}
	return domain.SearchWSO2CloudRequestsResponse{
		Requests: requests,
		Total:    total,
		Limit:    req.Pagination.Limit,
		Offset:   req.Pagination.Offset,
	}, nil
}

func (s *wso2CloudRequestService) Resolve(ctx context.Context, id string, req domain.ResolveWSO2CloudRequestRequest) (domain.WSO2CloudRequest, error) {
	resolvedBy, err := s.requireCSMPortalBackend(ctx)
	if err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	ctx = repository.WithAuditActor(ctx, resolvedBy)
	if err := validateUUIDs("id", []string{id}); err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	if req.Status != domain.WSO2CloudRequestApproved && req.Status != domain.WSO2CloudRequestRejected {
		return domain.WSO2CloudRequest{}, &apierror.ValidationError{Msg: `status must be "approved" or "rejected"`}
	}
	remark := trimmedOrNil(req.Remark)
	if err := rejectNUL("remark", remark); err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	if remark != nil && utf8.RuneCountInString(*remark) > maxWSO2CloudRemarkLength {
		return domain.WSO2CloudRequest{}, &apierror.ValidationError{Msg: fmt.Sprintf("remark must be at most %d characters", maxWSO2CloudRemarkLength)}
	}
	if req.Status == domain.WSO2CloudRequestRejected && remark == nil {
		return domain.WSO2CloudRequest{}, &apierror.ValidationError{Msg: "remark is required to reject a request"}
	}

	current, err := s.repo.Get(ctx, id)
	if err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	if err := checkMayDecide(current, req.Status, resolvedBy); err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	if req.Status == domain.WSO2CloudRequestApproved {
		// An approval is recorded only by the person whose claim is still live: the change was applied under it. A
		// lapsed claim may have let someone else claim and apply the change again, so this one is refused and the
		// approver approves again, which reapplies nothing that is already in place.
		if !holdsLiveClaim(current, resolvedBy, s.now()) {
			return domain.WSO2CloudRequest{}, &apierror.ConflictError{Msg: "an approval is recorded only while the approver holds the request's claim, " +
				"and this claim has lapsed or is someone else's; approve the request again"}
		}
		// The dates are checked as of when the claim was taken, the moment the change was cleared to be applied: an
		// approval applied just before midnight (UTC) is still recorded after it, since WSO2 Cloud has already changed.
		if err := checkWSO2CloudDatesStillAhead(current, wso2CloudClaimTakenAt(current)); err != nil {
			return domain.WSO2CloudRequest{}, err
		}
	}

	resolved, err := s.repo.Resolve(ctx, id, req.Status, resolvedBy, remark)
	if err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	if resolved == nil {
		// Someone else resolved, cancelled or claimed it between the read and the write.
		return domain.WSO2CloudRequest{}, s.notActionableNow(ctx, id, "decided")
	}
	return *resolved, nil
}

// checkMayDecide refuses a decision on a request that is not pending, or by its own requester. requested_by never
// changes, so this check needs no lock. A customer upgrade needs no approval (its active subscription, checked when
// it was raised, is the proof), so its requester may approve it: the CSM backend does that as soon as it is raised.
// They still may not reject it (that is a cancel).
func checkMayDecide(current domain.WSO2CloudRequest, status domain.WSO2CloudRequestStatus, by string) error {
	if current.Status != domain.WSO2CloudRequestPending {
		return &apierror.ConflictError{Msg: "this request has already been " + string(current.Status)}
	}
	if sameWSO2CloudPerson(current.RequestedBy, by) &&
		(status != domain.WSO2CloudRequestApproved || !isCustomerUpgrade(current)) {
		return &apierror.ForbiddenError{Msg: "a requester cannot approve or reject their own request"}
	}
	return nil
}

// sameWSO2CloudPerson says whether two staff emails may be one person. Staff can hold an account on more than one of
// the company's email domains (the same name before the @), so two addresses with the same local part, case ignored,
// count as one person whatever their domains: requesting with one and approving with the other is still deciding
// one's own request. Only internal callers reach these checks, so a rare clash between two people only stops one of
// them approving, never lets anyone through. The repository matches a claim's holder the same way
// (wso2CloudSamePersonSQL).
func sameWSO2CloudPerson(a, b string) bool {
	a, b = strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	la, _, _ := strings.Cut(a, "@")
	lb, _, _ := strings.Cut(b, "@")
	return la != "" && la == lb
}

// holdsLiveClaim says whether by holds a claim on the request that has not lapsed.
func holdsLiveClaim(r domain.WSO2CloudRequest, by string, now time.Time) bool {
	return r.ApplyClaimedBy != nil && r.ApplyClaimedUntil != nil && r.ApplyClaimedUntil.After(now) &&
		sameWSO2CloudPerson(*r.ApplyClaimedBy, by)
}

// notActionableNow says why a write that needed a pending, unclaimed request found none: it is gone, no longer
// pending, or an approval is being applied (verb is what was refused: "decided", "cancelled", "claimed").
func (s *wso2CloudRequestService) notActionableNow(ctx context.Context, id, verb string) error {
	current, err := s.repo.Get(ctx, id)
	if err != nil {
		return err
	}
	if current.Status != domain.WSO2CloudRequestPending {
		return &apierror.ConflictError{Msg: "this request has already been " + string(current.Status)}
	}
	if current.ApplyClaimedBy != nil && current.ApplyClaimedUntil != nil && current.ApplyClaimedUntil.After(s.now()) {
		// Who is applying it is on the request (applyClaimedBy); it is not put in the message, which is logged.
		return &apierror.ConflictError{Msg: "this request is being approved and the change is being applied in WSO2 Cloud, so it cannot be " +
			verb + " now. Try again in a few minutes."}
	}
	return &apierror.ConflictError{Msg: "this request changed while it was being " + verb + "; try again"}
}

// Claim marks a pending request as being applied by the caller, so it cannot be rejected or cancelled while the CSM
// backend changes WSO2 Cloud. The caller must be allowed to approve it (checkMayDecide), and nobody (the caller
// included) may hold a claim that has not lapsed: a second approval started meanwhile is refused instead of applying
// the change twice. The claim is dropped when the approval is recorded, or by ReleaseClaim after a failure.
func (s *wso2CloudRequestService) Claim(ctx context.Context, id string) (domain.WSO2CloudRequest, error) {
	by, err := s.requireCSMPortalBackend(ctx)
	if err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	ctx = repository.WithAuditActor(ctx, by)
	if err := validateUUIDs("id", []string{id}); err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	current, err := s.repo.Get(ctx, id)
	if err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	if err := checkMayDecide(current, domain.WSO2CloudRequestApproved, by); err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	if err := checkWSO2CloudDatesStillAhead(current, s.now().UTC()); err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	if isCustomerUpgrade(current) && current.SalesforceAccountID != nil && current.SalesforceProjectID != nil {
		// Salesforce may have changed since the request was raised (the project taken, the org's record moved under a
		// paying account), and finding out only at the link would be after WSO2 Cloud has changed.
		if _, _, err := s.checkCustomerUpgradeLinkable(ctx, current.ID, current.TargetID, *current.SalesforceAccountID, *current.SalesforceProjectID); err != nil {
			return domain.WSO2CloudRequest{}, err
		}
	}
	claimed, err := s.repo.Claim(ctx, id, by, wso2CloudClaimTTL)
	if err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	if claimed == nil {
		return domain.WSO2CloudRequest{}, s.notActionableNow(ctx, id, "claimed")
	}
	// The Salesforce reads above take time, so midnight (UTC) may have passed since the dates were checked. Resolve
	// checks them as of when the claim was taken, so check that same moment here: otherwise WSO2 Cloud is changed
	// under a claim whose approval is then refused.
	if claimed.ApplyClaimedUntil != nil {
		if err := checkWSO2CloudDatesStillAhead(*claimed, wso2CloudClaimTakenAt(*claimed)); err != nil {
			if _, releaseErr := s.repo.ReleaseClaim(ctx, id, by); releaseErr != nil {
				// The claim lapses by itself; until then the request cannot be rejected or cancelled.
				slog.WarnContext(ctx, "wso2 cloud request: could not release a claim whose dates have passed", "requestId", id, "err", releaseErr)
			}
			return domain.WSO2CloudRequest{}, err
		}
	}
	return *claimed, nil
}

// isWSO2CloudOrgRequest says whether a request type targets an organization (a UUID), as opposed to a user.
func isWSO2CloudOrgRequest(t domain.WSO2CloudRequestType) bool {
	switch t {
	case domain.WSO2CloudRequestUpgradeOrganization, domain.WSO2CloudRequestDeleteOrganization, domain.WSO2CloudRequestRaiseAICreditLimit:
		return true
	}
	return false
}

// canonicalWSO2CloudTarget returns the target id as it is stored: an organization's UUID in lower case, so the
// same organization in another case is the same target (one pending request per type and target, and the Salesforce
// link, compare it case-insensitively). A user's id is opaque and kept as it came.
func canonicalWSO2CloudTarget(t domain.WSO2CloudRequestType, target string) string {
	if isWSO2CloudOrgRequest(t) {
		return strings.ToLower(target)
	}
	return target
}

// wso2CloudClaimTakenAt is when the request's claim was taken (UTC), worked back from when it lapses; the claim must
// be set.
func wso2CloudClaimTakenAt(r domain.WSO2CloudRequest) time.Time {
	return r.ApplyClaimedUntil.Add(-wso2CloudClaimTTL).UTC()
}

// checkWSO2CloudDatesStillAhead refuses to apply a request whose dates have passed since it was raised: an upgrade's
// contract end must still be after today and an AI credit allowance must not already have ended (both UTC, the rules
// Create checks). Otherwise WSO2 Cloud would be sent a term or an override that is already over, and the request would
// read approved for a change that never took effect. A date that does not parse is left to WSO2 Cloud.
func checkWSO2CloudDatesStillAhead(r domain.WSO2CloudRequest, now time.Time) error {
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	switch r.Type {
	case domain.WSO2CloudRequestUpgradeOrganization:
		if r.ContractEnd == nil {
			return nil
		}
		if end, err := time.Parse(time.DateOnly, *r.ContractEnd); err == nil && !end.After(today) {
			return &apierror.ConflictError{Msg: "the contract end (" + *r.ContractEnd +
				") is no longer after today; reject this request and raise it again with a later contract end"}
		}
	case domain.WSO2CloudRequestRaiseAICreditLimit:
		if r.CreditLimitExpiresOn == nil {
			return nil
		}
		if end, err := time.Parse(time.DateOnly, *r.CreditLimitExpiresOn); err == nil && end.Before(today) {
			return &apierror.ConflictError{Msg: "the new AI credit allowance would have ended on " + *r.CreditLimitExpiresOn +
				", which has passed; reject this request and raise it again with a later end date"}
		}
	}
	return nil
}

// ReleaseClaim drops the caller's claim on a request, after an approval could not be applied. Releasing a claim the
// caller does not hold (it lapsed, or the approval was recorded) is not an error.
func (s *wso2CloudRequestService) ReleaseClaim(ctx context.Context, id string) error {
	by, err := s.requireCSMPortalBackend(ctx)
	if err != nil {
		return err
	}
	ctx = repository.WithAuditActor(ctx, by)
	if err := validateUUIDs("id", []string{id}); err != nil {
		return err
	}
	_, err = s.repo.ReleaseClaim(ctx, id, by)
	return err
}

func isCustomerUpgrade(r domain.WSO2CloudRequest) bool {
	return r.Type == domain.WSO2CloudRequestUpgradeOrganization && r.UpgradeKind != nil && *r.UpgradeKind == domain.WSO2CloudUpgradeCustomer
}

func (s *wso2CloudRequestService) Delete(ctx context.Context, id string) error {
	by, err := s.requireCSMPortalBackend(ctx)
	if err != nil {
		return err
	}
	ctx = repository.WithAuditActor(ctx, by)
	if err := validateUUIDs("id", []string{id}); err != nil {
		return err
	}
	deleted, err := s.repo.Delete(ctx, id)
	if err != nil {
		return err
	}
	if deleted {
		return nil
	}
	current, err := s.repo.Get(ctx, id)
	if err != nil {
		return err
	}
	if current.Status != domain.WSO2CloudRequestPending {
		return &apierror.ConflictError{Msg: "only a pending request can be cancelled; this one has been " + string(current.Status)}
	}
	return s.notActionableNow(ctx, id, "cancelled")
}

// SetBillingAccount records the wire billing account the CSM backend created in WSO2 Cloud while approving an
// upgrade, so an approval that is retried reuses it. Only a pending upgrade takes one, and only once: the same id
// again is accepted unchanged, a different one is a ConflictError.
func (s *wso2CloudRequestService) SetBillingAccount(ctx context.Context, id string, req domain.SetWSO2CloudBillingAccountRequest) (domain.WSO2CloudRequest, error) {
	by, err := s.requireCSMPortalBackend(ctx)
	if err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	ctx = repository.WithAuditActor(ctx, by)
	if err := validateUUIDs("id", []string{id}); err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	accountID := strings.TrimSpace(req.BillingAccountID)
	if accountID == "" {
		return domain.WSO2CloudRequest{}, &apierror.ValidationError{Msg: "billingAccountId is required"}
	}
	if err := rejectNUL("billingAccountId", &accountID); err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	if utf8.RuneCountInString(accountID) > maxWSO2CloudBillingAccountLen {
		return domain.WSO2CloudRequest{}, &apierror.ValidationError{Msg: fmt.Sprintf("billingAccountId must be at most %d characters", maxWSO2CloudBillingAccountLen)}
	}
	updated, err := s.repo.SetBillingAccount(ctx, id, accountID)
	if err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	if updated != nil {
		return *updated, nil
	}
	// Nothing was written: say why.
	current, err := s.repo.Get(ctx, id)
	if err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	switch {
	case current.Type != domain.WSO2CloudRequestUpgradeOrganization:
		return domain.WSO2CloudRequest{}, &apierror.ValidationError{Msg: "only an upgrade_organization request has a billing account"}
	case current.BillingAccountID != nil && *current.BillingAccountID == accountID:
		return current, nil
	case current.BillingAccountID != nil:
		return domain.WSO2CloudRequest{}, &apierror.ConflictError{Msg: "this request already has a different billing account"}
	default:
		return domain.WSO2CloudRequest{}, &apierror.ConflictError{Msg: "this request has already been " + string(current.Status)}
	}
}

// normalizeWSO2CloudRequest trims every text field, turns blank optional text into nil, and checks the request is
// complete for its type: an upgrade names a subscription and an Enterprise plan (and may name the product, the plan it
// had, a billing period and whether to tell the customer), no other type carries any of those, and lock or disable
// needs a reason.
func normalizeWSO2CloudRequest(req domain.CreateWSO2CloudRequestRequest) (domain.CreateWSO2CloudRequestRequest, error) {
	if !validWSO2CloudRequestType[req.Type] {
		return req, apierror.InvalidValue("type", string(req.Type), "WSO2 Cloud request type", wso2CloudRequestTypeNames())
	}
	for _, f := range []struct {
		name  string
		value *string
	}{
		{"targetId", &req.TargetID}, {"reason", req.Reason},
		{"customerConsent", req.CustomerConsent}, {"product", req.Product}, {"subscriptionId", req.SubscriptionID},
		{"planCode", req.PlanCode}, {"previousPlanCode", req.PreviousPlanCode},
		{"salesforceAccountId", req.SalesforceAccountID}, {"salesforceProjectId", req.SalesforceProjectID}, {"region", req.Region},
		{"contractEnd", req.ContractEnd}, {"creditLimitExpiresOn", req.CreditLimitExpiresOn}, {"creditPlanCode", req.CreditPlanCode},
	} {
		if err := rejectNUL(f.name, f.value); err != nil {
			return req, err
		}
	}
	out := domain.CreateWSO2CloudRequestRequest{
		Type:            req.Type,
		TargetID:        canonicalWSO2CloudTarget(req.Type, strings.TrimSpace(req.TargetID)),
		Reason:          trimmedOrNil(req.Reason),
		CustomerConsent: trimmedOrNil(req.CustomerConsent),
	}
	if out.TargetID == "" {
		return req, &apierror.ValidationError{Msg: "targetId is required"}
	}
	// An organization's id is a UUID, and it goes into Sales Entity's link path, so nothing else is accepted.
	if isWSO2CloudOrgRequest(req.Type) {
		if err := validateUUIDs("targetId", []string{out.TargetID}); err != nil {
			return req, err
		}
	}
	if utf8.RuneCountInString(out.TargetID) > maxWSO2CloudTargetIDLength {
		return req, &apierror.ValidationError{Msg: fmt.Sprintf("targetId must be at most %d characters", maxWSO2CloudTargetIDLength)}
	}
	if out.Reason != nil && utf8.RuneCountInString(*out.Reason) > maxWSO2CloudReasonLength {
		return req, &apierror.ValidationError{Msg: fmt.Sprintf("reason must be at most %d characters", maxWSO2CloudReasonLength)}
	}
	if wso2CloudRequestNeedsReason[req.Type] && out.Reason == nil {
		return req, &apierror.ValidationError{Msg: "reason is required for a " + strings.ReplaceAll(string(req.Type), "_", " ") + " request"}
	}
	if out.CustomerConsent != nil && utf8.RuneCountInString(*out.CustomerConsent) > maxWSO2CloudConsentLength {
		return req, &apierror.ValidationError{Msg: fmt.Sprintf("customerConsent must be at most %d characters", maxWSO2CloudConsentLength)}
	}

	product := trimmedOrNil(req.Product)
	subscriptionID := trimmedOrNil(req.SubscriptionID)
	planCode := trimmedOrNil(req.PlanCode)
	previousPlanCode := trimmedOrNil(req.PreviousPlanCode)
	sfAccountID := trimmedOrNil(req.SalesforceAccountID)
	sfProjectID := trimmedOrNil(req.SalesforceProjectID)
	region := trimmedOrNil(req.Region)
	contractEnd := trimmedOrNil(req.ContractEnd)
	creditFields := req.CreditLimit != nil || trimmedOrNil(req.CreditLimitExpiresOn) != nil ||
		req.PreviousCreditLimit != nil || trimmedOrNil(req.CreditPlanCode) != nil
	if req.Type == domain.WSO2CloudRequestRaiseAICreditLimit {
		if product != nil || subscriptionID != nil || planCode != nil || previousPlanCode != nil ||
			req.UpgradeKind != nil || sfAccountID != nil || sfProjectID != nil || contractEnd != nil {
			return req, &apierror.ValidationError{Msg: "product, subscriptionId, planCode, previousPlanCode, upgradeKind, salesforceAccountId, salesforceProjectId and contractEnd are only accepted on an upgrade_organization request"}
		}
		if err := normalizeWSO2CloudCreditLimit(req, region, &out, time.Now().UTC()); err != nil {
			return req, err
		}
		return out, nil
	}
	if creditFields {
		return req, &apierror.ValidationError{Msg: "creditLimit, creditLimitExpiresOn, previousCreditLimit and creditPlanCode are only accepted on a raise_ai_credit_limit request"}
	}
	if req.Type != domain.WSO2CloudRequestUpgradeOrganization {
		if product != nil || subscriptionID != nil || planCode != nil || previousPlanCode != nil ||
			req.UpgradeKind != nil || sfAccountID != nil || sfProjectID != nil || region != nil || contractEnd != nil {
			return req, &apierror.ValidationError{Msg: "product, subscriptionId, planCode, previousPlanCode, upgradeKind, salesforceAccountId, salesforceProjectId, region and contractEnd are only accepted on an upgrade_organization request"}
		}
		return out, nil
	}
	if contractEnd != nil {
		if err := checkWSO2CloudContractEnd(*contractEnd, time.Now().UTC()); err != nil {
			return req, err
		}
		out.ContractEnd = contractEnd
	}
	if err := normalizeWSO2CloudUpgradeKind(req.UpgradeKind, sfAccountID, sfProjectID, region, &out); err != nil {
		return req, err
	}
	if subscriptionID == nil {
		return req, &apierror.ValidationError{Msg: "subscriptionId is required for an upgrade_organization request"}
	}
	if planCode == nil {
		return req, &apierror.ValidationError{Msg: "planCode is required for an upgrade_organization request"}
	}
	for _, f := range []struct {
		name  string
		value *string
		max   int
	}{
		{"product", product, maxWSO2CloudProductLength},
		{"subscriptionId", subscriptionID, maxWSO2CloudSubscriptionIDLen},
		{"planCode", planCode, maxWSO2CloudPlanCodeLength},
		{"previousPlanCode", previousPlanCode, maxWSO2CloudPlanCodeLength},
	} {
		if f.value != nil && utf8.RuneCountInString(*f.value) > f.max {
			return req, &apierror.ValidationError{Msg: fmt.Sprintf("%s must be at most %d characters", f.name, f.max)}
		}
	}
	if previousPlanCode != nil && *previousPlanCode == *planCode {
		return req, &apierror.ValidationError{Msg: "planCode is the plan the subscription is already on"}
	}
	out.Product, out.SubscriptionID, out.PlanCode, out.PreviousPlanCode = product, subscriptionID, planCode, previousPlanCode
	return out, nil
}

// maxWSO2CloudCreditLimit bounds a credit limit request's allowance, to catch a mistyped number.
const maxWSO2CloudCreditLimit = 100_000_000

// normalizeWSO2CloudCreditLimit checks a raise_ai_credit_limit request's own fields and copies them to out: a region
// (us or eu), the new allowance (1 to maxWSO2CloudCreditLimit), the last day it applies (today or later, and at most a
// year ahead), and, optionally, the allowance and plan the requester saw.
func normalizeWSO2CloudCreditLimit(req domain.CreateWSO2CloudRequestRequest, region *string, out *domain.CreateWSO2CloudRequestRequest, now time.Time) error {
	if region == nil {
		return &apierror.ValidationError{Msg: "region is required for a raise_ai_credit_limit request"}
	}
	r := strings.ToLower(*region)
	if !slices.Contains(wso2CloudRegions, r) {
		return apierror.InvalidValue("region", *region, "WSO2 Cloud region", wso2CloudRegions)
	}
	if req.CreditLimit == nil {
		return &apierror.ValidationError{Msg: "creditLimit is required for a raise_ai_credit_limit request"}
	}
	if *req.CreditLimit < 1 || *req.CreditLimit > maxWSO2CloudCreditLimit {
		return &apierror.ValidationError{Msg: fmt.Sprintf("creditLimit must be between 1 and %d", maxWSO2CloudCreditLimit)}
	}
	if req.PreviousCreditLimit != nil && *req.PreviousCreditLimit < 0 {
		return &apierror.ValidationError{Msg: "previousCreditLimit must not be negative"}
	}
	expires := trimmedOrNil(req.CreditLimitExpiresOn)
	if expires == nil {
		return &apierror.ValidationError{Msg: "creditLimitExpiresOn is required for a raise_ai_credit_limit request"}
	}
	end, err := time.Parse(time.DateOnly, *expires)
	if err != nil {
		return &apierror.ValidationError{Msg: "creditLimitExpiresOn must be a date (YYYY-MM-DD)"}
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	if end.Before(today) {
		return &apierror.ValidationError{Msg: "creditLimitExpiresOn must not be before today"}
	}
	if end.After(today.AddDate(1, 0, 0)) {
		return &apierror.ValidationError{Msg: "creditLimitExpiresOn must be within a year"}
	}
	planCode := trimmedOrNil(req.CreditPlanCode)
	if planCode != nil && utf8.RuneCountInString(*planCode) > maxWSO2CloudPlanCodeLength {
		return &apierror.ValidationError{Msg: fmt.Sprintf("creditPlanCode must be at most %d characters", maxWSO2CloudPlanCodeLength)}
	}
	out.Region, out.CreditLimit, out.CreditLimitExpiresOn, out.PreviousCreditLimit, out.CreditPlanCode =
		&r, req.CreditLimit, expires, req.PreviousCreditLimit, planCode
	return nil
}

// maxWSO2CloudContractYears bounds how far ahead a contract end may be, to catch a mistyped year.
const maxWSO2CloudContractYears = 10

// checkWSO2CloudContractEnd checks an upgrade's contract end: a calendar date (YYYY-MM-DD) after today (UTC) and at
// most maxWSO2CloudContractYears ahead.
func checkWSO2CloudContractEnd(value string, now time.Time) error {
	end, err := time.Parse(time.DateOnly, value)
	if err != nil {
		return &apierror.ValidationError{Msg: "contractEnd must be a date (YYYY-MM-DD)"}
	}
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	if !end.After(today) {
		return &apierror.ValidationError{Msg: "contractEnd must be after today"}
	}
	if end.After(today.AddDate(maxWSO2CloudContractYears, 0, 0)) {
		return &apierror.ValidationError{Msg: fmt.Sprintf("contractEnd must be within %d years", maxWSO2CloudContractYears)}
	}
	return nil
}

func wso2CloudRequestTypeNames() []string {
	return []string{
		string(domain.WSO2CloudRequestUpgradeOrganization), string(domain.WSO2CloudRequestDeleteOrganization),
		string(domain.WSO2CloudRequestLockUser), string(domain.WSO2CloudRequestUnlockUser),
		string(domain.WSO2CloudRequestDisableUser), string(domain.WSO2CloudRequestEnableUser),
		string(domain.WSO2CloudRequestDeleteUser), string(domain.WSO2CloudRequestRaiseAICreditLimit),
	}
}
