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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/wso2cloud"
)

// Messages for the refusals this handler makes itself.
const (
	errMsgWso2CloudNotPending       = "This request is no longer pending."
	errMsgWso2CloudOwnApproval      = "You cannot approve a request you raised."
	errMsgWso2CloudCancelNotAllowed = "Only the person who raised this request, or an admin, can cancel it."
	errMsgWso2CloudNotConnected     = "WSO2 Cloud is not connected yet, so the change cannot be applied. The request stays pending."
	errMsgWso2CloudApplyFailed      = "The change could not be applied in WSO2 Cloud. The request stays pending."
	errMsgWso2CloudNotAvailable     = "WSO2 Cloud does not offer this kind of change to the CSM portal yet. The request stays pending."
	errMsgWso2CloudNotAuthorized    = "WSO2 Cloud did not allow the CSM portal to make this change. The request stays pending."
	errMsgWso2CloudRefusedPrefix    = "WSO2 Cloud refused the change: "
	errMsgWso2CloudRefusedSuffix    = " The request stays pending."
	errMsgWso2CloudUnknownPlan      = "planCode is not one of the Enterprise plans configured for this product."
	errMsgWso2CloudSubscriptions    = "Failed to load the organization's subscriptions."
	errMsgWso2CloudDirNotConnected  = "WSO2 Cloud's directory is not connected here, so names and emails cannot be shown."
	errMsgWso2CloudDirBusy          = "WSO2 Cloud's directory is busy. Try again in a minute."
	errMsgWso2CloudDirFailed        = "Failed to read this from WSO2 Cloud's directory."
	errMsgWso2CloudBadHandle        = "Enter an organization's exact handle: 2 to 63 letters, digits and hyphens, starting with a letter or digit."
	errMsgWso2CloudBadMAUMonths     = "months must be a whole number from 1 to 24."
	errMsgWso2CloudHandleAmbiguous  = "More than one WSO2 Cloud organization has this handle. Search by its organization ID instead."
	errMsgWso2CloudSubsNotConnected = "WSO2 Cloud is not connected yet, so the organization's subscriptions cannot be loaded."
	errMsgWso2CloudNoSubscription   = "The customer's Salesforce account no longer has an active subscription, so this upgrade cannot be approved. The request stays pending."
	errMsgWso2CloudSalesforceCheck  = "Failed to check the customer's Salesforce subscription. The request stays pending."
	errMsgWso2CloudBadAccountID     = "Enter a Salesforce Account Id: 15 or 18 letters and digits, starting with 001."
	errMsgWso2CloudRegionRequired   = "Choose the WSO2 Cloud region the organization is in."
	errMsgWso2CloudRegionNoRequest  = "This request names no WSO2 Cloud region this environment can reach, so it cannot be applied. Cancel it and raise it again with the right region."
	errMsgWso2CloudBadDecision      = `Send {"status": "approved" or "rejected", "remark": "..."} and nothing else.`
	errMsgWso2CloudDryRunNoLink     = "WSO2 Cloud is in dry-run mode in this environment, so nothing is written to Salesforce either."
	errMsgWso2CloudRemarkTooLong    = "The remark can be at most 2000 characters."
	errMsgWso2CloudRemarkNUL        = "The remark must not contain a NUL character."
	errMsgWso2CloudBillingDown      = "WSO2 Cloud billing could not take the change just now, so nothing was changed. Try again later. The request stays pending."
	errMsgWso2CloudSubscriptionGone = "The subscription this request names is no longer in WSO2 Cloud, so nothing was changed. Cancel the request and raise it again."
	errMsgWso2CloudWrongProduct     = "The subscription this request names is for another product, so nothing was changed. Cancel the request and raise it again."
	errMsgWso2CloudAccountUnclear   = "This organization has several wire billing accounts in WSO2 Cloud and none is clearly the one to use, so nothing was changed. Ask the WSO2 Cloud billing team which account to use. The request stays pending."
)

// wso2CloudMaxRemark is entity-service's limit on a remark, in characters.
const wso2CloudMaxRemark = 2000

// wso2CloudRecordAttempts is how often the approval of an applied change is
// sent to entity-service before giving up: the change is already made, so a
// brief outage there must not leave it unrecorded.
const wso2CloudRecordAttempts = 3

// wso2CloudReleaseTimeout bounds the call that drops a claim after an approval could not be applied. It runs on a
// context of its own, so a caller that gave up does not leave the claim behind (it would lapse on its own anyway).
const wso2CloudReleaseTimeout = 5 * time.Second

// errorCodeWso2CloudRefused names a refusal by WSO2 Cloud itself (its reason is
// in the message), so a client can tell it from the portal's own refusals.
const errorCodeWso2CloudRefused = "wso2_cloud_refused"

// errorCodeWso2CloudAccountUnclear marks an upgrade WSO2 Cloud's billing
// accounts do not say which wire account to bill to.
const errorCodeWso2CloudAccountUnclear = "wso2_cloud_billing_account_unclear"

// errorCodeWso2CloudNoSubscription is entity-service's code for a customer
// upgrade whose Salesforce account has no active opportunity; the approval
// check below uses it too.
const errorCodeWso2CloudNoSubscription = "wso2_cloud_no_subscription"

// salesforceAccountIDRe is a Salesforce Account Id: the 001 key prefix, 15 or
// 18 characters.
var salesforceAccountIDRe = regexp.MustCompile(`^001[A-Za-z0-9]{12}(?:[A-Za-z0-9]{3})?$`)

// entityWso2CloudRequestClient is the entity-service call the WSO2 Cloud tab's
// requests need. It takes the raw JSON body (nil for none) and returns the raw
// answer.
type entityWso2CloudRequestClient interface {
	Wso2CloudRequestCall(ctx context.Context, method, path string, body []byte) ([]byte, error)
}

// Wso2CloudRequestHandler serves the WSO2 Cloud tab's requests. entity-service
// stores them and refuses what it can see is wrong (a second pending request of
// the same type for the same target, approving your own request, resolving one
// twice). This handler adds what entity-service cannot do: applying an approved
// change in WSO2 Cloud before it is recorded, and the cancel rule (the
// requester, or an admin).
type Wso2CloudRequestHandler struct {
	entity        entityWso2CloudRequestClient
	applier       wso2cloud.Applier
	subscriptions wso2cloud.SubscriptionLister
	aiCredits     wso2cloud.AICreditsReader
	// directory reads org handles and user emails, which are never stored.
	directory wso2cloud.Directory
	// regions are the WSO2 Cloud regions this deployment can reach.
	regions []string
	plans   wso2cloud.Plans
	access  *AccessGuard
	// dirLimiter caps each user's Directory API lookups (WithDirectoryRateLimit).
	dirLimiter *GenerateRateLimiter
	// billingLimiter caps each user's billing reads (WithBillingReadLimit).
	billingLimiter *GenerateRateLimiter
}

// errCodeWso2CloudDirectoryRateLimited is the errorCode of the 429 a user over their Directory lookup limit gets.
const errCodeWso2CloudDirectoryRateLimited = "wso2_cloud_directory_rate_limited"

// errCodeWso2CloudBillingRateLimited is the errorCode of the 429 a user over their billing read limit gets.
const errCodeWso2CloudBillingRateLimited = "wso2_cloud_billing_rate_limited"

// Defaults for WithBillingReadLimit: opening the AI credits page is two reads
// and each page of it one more, so a person browsing stays well below.
const (
	DefaultWso2CloudBillingReadLimitPerMinute = 60
	DefaultWso2CloudBillingReadLimitPerDay    = 2000
)

// Defaults for WithDirectoryRateLimit. WSO2 Cloud's Directory API allows 600
// calls a minute for all its callers together (PLG's reveal included), so one
// user must not be able to use it up: a request page reads a name or two, and
// a search is one call.
const (
	DefaultWso2CloudDirectoryLimitPerMinute = 30
	DefaultWso2CloudDirectoryLimitPerDay    = 2000
)

// NewWso2CloudRequestHandler creates a Wso2CloudRequestHandler. A nil applier
// refuses every approval (wso2cloud.NotConnected).
func NewWso2CloudRequestHandler(entity entityWso2CloudRequestClient, applier wso2cloud.Applier) *Wso2CloudRequestHandler {
	if applier == nil {
		applier = wso2cloud.NotConnected{}
	}
	return &Wso2CloudRequestHandler{entity: entity, applier: applier, plans: wso2cloud.Plans{}}
}

// WithSubscriptions lets ListSubscriptions read an organization's
// subscriptions in the given WSO2 Cloud regions. Without it the route answers
// that WSO2 Cloud is not connected.
func (h *Wso2CloudRequestHandler) WithSubscriptions(l wso2cloud.SubscriptionLister, regions []string) *Wso2CloudRequestHandler {
	h.subscriptions = l
	h.regions = regions
	return h
}

// regionMessage is what a caller is told when a region cannot be used here.
func regionMessage(err error, regions []string) string {
	var unknown *wso2cloud.RegionError
	if errors.As(err, &unknown) {
		return fmt.Sprintf("The %s region is not available in this environment. Choose one of: %s.",
			strings.ToUpper(unknown.Region), strings.ToUpper(strings.Join(regions, ", ")))
	}
	return errMsgWso2CloudRegionRequired
}

// lookupRegionOK refuses (400) a lookup whose ?region= this deployment does not
// reach, before it is counted against the person's Directory budget: a request
// refused for bad input must not use it up. No region is fine (the regions are asked in turn).
func (h *Wso2CloudRequestHandler) lookupRegionOK(w http.ResponseWriter, r *http.Request) bool {
	region := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("region")))
	if region == "" {
		return true
	}
	regions := h.regions
	if len(regions) == 0 {
		regions = wso2cloud.KnownRegions
	}
	if slices.Contains(regions, region) {
		return true
	}
	writeError(w, http.StatusBadRequest, regionMessage(&wso2cloud.RegionError{Region: region, Regions: regions}, regions))
	return false
}

// WithDirectory lets the handler read org handles and user emails from WSO2
// Cloud's Directory API. Without it, those routes answer 503 and a customer
// upgrade's Salesforce link is recorded as failed (no handle).
func (h *Wso2CloudRequestHandler) WithDirectory(d wso2cloud.Directory) *Wso2CloudRequestHandler {
	h.directory = d
	return h
}

// WithDirectoryRateLimit caps how many Directory API lookups (an org by id or
// handle, a user's email) one user can make, so one person cannot use up the
// Directory API's shared limit for everyone. A refused lookup is a 429 that
// never reaches WSO2 Cloud. Without it there is no per-user cap.
func (h *Wso2CloudRequestHandler) WithDirectoryRateLimit(l *GenerateRateLimiter) *Wso2CloudRequestHandler {
	h.dirLimiter = l
	return h
}

// allowDirectoryCall records a Directory API lookup for the caller, or writes
// the 429 and returns false when they are over their limit. A lookup that names
// no region may ask every region, so it counts once for each.
func (h *Wso2CloudRequestHandler) allowDirectoryCall(w http.ResponseWriter, r *http.Request, user *middleware.UserInfo) bool {
	if h.dirLimiter == nil {
		return true
	}
	calls := 1
	if strings.TrimSpace(r.URL.Query().Get("region")) == "" {
		calls = max(1, len(h.regions))
	}
	ok, retryAfter, daily := h.dirLimiter.AllowN(wso2CloudLimitKey(user), calls)
	if ok {
		return true
	}
	secs := retryAfterSeconds(retryAfter)
	slog.InfoContext(r.Context(), "wso2 cloud: directory lookups rate limited", "daily", daily, "retryAfterSeconds", secs)
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	msg := fmt.Sprintf("You've looked up a lot of WSO2 Cloud organizations and users in a short time. Try again in %d seconds.", secs)
	if daily {
		msg = "You've reached today's limit of WSO2 Cloud directory lookups. Try again later."
	}
	writeErrorCode(w, http.StatusTooManyRequests, msg, errCodeWso2CloudDirectoryRateLimited)
	return false
}

// WithBillingReadLimit caps how many billing reads (subscriptions, AI credit
// usage, totals and overrides) one user can make: each one writes a row to WSO2
// Cloud's audit log. A refused read is a 429 that never reaches WSO2 Cloud.
// Without it there is no per-user cap. Approvals are not counted.
func (h *Wso2CloudRequestHandler) WithBillingReadLimit(l *GenerateRateLimiter) *Wso2CloudRequestHandler {
	h.billingLimiter = l
	return h
}

// allowBillingRead records one billing read for the caller, or writes the 429
// and returns false when they are over their limit.
func (h *Wso2CloudRequestHandler) allowBillingRead(w http.ResponseWriter, r *http.Request, user *middleware.UserInfo) bool {
	if h.billingLimiter == nil {
		return true
	}
	ok, retryAfter, daily := h.billingLimiter.Allow(wso2CloudLimitKey(user))
	if ok {
		return true
	}
	secs := retryAfterSeconds(retryAfter)
	slog.InfoContext(r.Context(), "wso2 cloud: billing reads rate limited", "daily", daily, "retryAfterSeconds", secs)
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	msg := fmt.Sprintf("You've loaded a lot of WSO2 Cloud billing data in a short time. Try again in %d seconds.", secs)
	if daily {
		msg = "You've reached today's limit of WSO2 Cloud billing reads. Try again later."
	}
	writeErrorCode(w, http.StatusTooManyRequests, msg, errCodeWso2CloudBillingRateLimited)
	return false
}

// wso2CloudLimitKey is who a per-user limit counts against.
func wso2CloudLimitKey(user *middleware.UserInfo) string {
	if user.UserID != "" {
		return user.UserID
	}
	return strings.ToLower(user.Email)
}

func retryAfterSeconds(d time.Duration) int {
	return max(1, int(math.Ceil(d.Seconds())))
}

// WithPlans sets the Enterprise plans an upgrade may ask for
// (WSO2_CLOUD_ENTERPRISE_PLANS). Without any, no upgrade can be raised.
func (h *Wso2CloudRequestHandler) WithPlans(p wso2cloud.Plans) *Wso2CloudRequestHandler {
	if p == nil {
		p = wso2cloud.Plans{}
	}
	h.plans = p
	return h
}

// WithAccessGuard lets CancelRequest recognise an admin. Without it only the
// requester can cancel.
func (h *Wso2CloudRequestHandler) WithAccessGuard(g *AccessGuard) *Wso2CloudRequestHandler {
	h.access = g
	return h
}

// storedWso2CloudRequest is the part of entity-service's request record this
// handler reads before acting on it.
type storedWso2CloudRequest struct {
	wso2cloud.Request
	Status      string `json:"status"`
	RequestedBy string `json:"requestedBy"`
	// UpgradeKind is customer or internal on an upgrade; only a customer
	// upgrade is checked and linked in Salesforce.
	UpgradeKind *string `json:"upgradeKind"`
}

func (s storedWso2CloudRequest) isCustomerUpgrade() bool {
	return s.Type == "upgrade_organization" && s.UpgradeKind != nil && *s.UpgradeKind == "customer"
}

// CreateRequest handles POST /wso2-cloud-requests. The requester is taken from
// the caller's token by entity-service, never from the body.
//
// A customer upgrade raised by someone who may approve requests
// (PermApproveWso2CloudRequest) needs no second person: entity-service only
// stores one whose Salesforce account has an active subscription. Once stored it
// is approved straight away, as the requester, through the same steps as an
// approval (the subscription is checked again, the change is applied in WSO2
// Cloud, the approval is recorded, the organization is linked in Salesforce),
// and the answer is the approved request (201). If it cannot be applied the
// request stays pending and the answer is the apply error, with the request's
// id and number. Raised by anyone else it waits for an approver, like every
// other request: the subscription shows the account pays, not that this
// organization is that customer's.
func (h *Wso2CloudRequestHandler) CreateRequest(w http.ResponseWriter, r *http.Request) {
	body, callerID, ok := readScheduleBody(w, r)
	if !ok {
		return
	}
	// An upgrade must ask for a configured Enterprise plan of its product:
	// WSO2 Cloud would refuse any other plan code, but only at approval.
	// encoding/json matches keys without regard to case, as entity-service's
	// decoder does, so a respelt key cannot slip a plan past this check.
	var upgrade struct {
		Type     string  `json:"type"`
		Product  *string `json:"product"`
		PlanCode *string `json:"planCode"`
		Region   *string `json:"region"`
	}
	if err := json.Unmarshal(body, &upgrade); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	if strings.TrimSpace(upgrade.Type) == "upgrade_organization" && upgrade.PlanCode != nil &&
		(upgrade.Product == nil || !h.plans.Has(*upgrade.Product, *upgrade.PlanCode)) {
		writeError(w, http.StatusBadRequest, errMsgWso2CloudUnknownPlan)
		return
	}
	// An upgrade or an AI credit raise is applied through its region's billing
	// API, so the region must be one this deployment reaches (once WSO2 Cloud
	// is connected at all).
	if kind := strings.TrimSpace(upgrade.Type); (kind == wso2cloud.TypeUpgradeOrganization || kind == wso2cloud.TypeRaiseAICreditLimit) &&
		len(h.regions) > 0 {
		if _, err := wso2cloud.PickRegion(derefStr(upgrade.Region), h.regions); err != nil || upgrade.Region == nil {
			if err == nil {
				err = wso2cloud.ErrRegionRequired
			}
			writeError(w, http.StatusBadRequest, regionMessage(err, h.regions))
			return
		}
	}
	const fallback = "Failed to raise the request."
	created, err := h.entity.Wso2CloudRequestCall(r.Context(), http.MethodPost, "/wso2-cloud-requests", body)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity wso2 cloud request call failed", "userID", callerID, "method", http.MethodPost, "path", "/wso2-cloud-requests", "err", err)
		h.writeUpstreamError(w, err, fallback)
		return
	}
	var stored storedWso2CloudRequest
	if err := json.Unmarshal(created, &stored); err != nil || !stored.isCustomerUpgrade() || !h.mayApprove(r.Context()) {
		writeJSON(w, http.StatusCreated, created)
		return
	}
	if !uuidRe.MatchString(stored.ID) {
		slog.ErrorContext(r.Context(), "wso2 cloud: created request has no usable id", "userID", callerID)
		writeError(w, http.StatusInternalServerError, ErrMsgInternal)
		return
	}
	named := &raisedRequestWriter{ResponseWriter: w, id: stored.ID, number: stored.Number}
	h.approve(named, r, callerID, "/wso2-cloud-requests/"+strings.ToLower(stored.ID), stored, []byte(`{"status":"approved"}`), http.StatusCreated)
}

// mayApprove says whether the caller holds the permission POST
// /wso2-cloud-requests/{id}/resolve needs. Without an access guard nobody does.
func (h *Wso2CloudRequestHandler) mayApprove(ctx context.Context) bool {
	user := middleware.UserInfoFromContext(ctx)
	return user != nil && h.access != nil && h.access.Permits(PermApproveWso2CloudRequest, user.Roles)
}

// raisedRequestWriter adds the id and number of the request just raised to an
// error body: the request is stored and pending, so whoever raised it must be
// able to find it.
type raisedRequestWriter struct {
	http.ResponseWriter
	id, number string
	failed     bool
}

func (w *raisedRequestWriter) WriteHeader(status int) {
	w.failed = status >= http.StatusBadRequest
	w.ResponseWriter.WriteHeader(status)
}

func (w *raisedRequestWriter) Write(p []byte) (int, error) {
	if !w.failed {
		return w.ResponseWriter.Write(p)
	}
	var body struct {
		errorBody
		RequestID     string `json:"requestId"`
		RequestNumber string `json:"requestNumber"`
	}
	if err := json.Unmarshal(p, &body.errorBody); err != nil {
		return w.ResponseWriter.Write(p)
	}
	body.RequestID, body.RequestNumber = w.id, w.number
	if err := json.NewEncoder(w.ResponseWriter).Encode(body); err != nil {
		return 0, err
	}
	return len(p), nil
}

// SearchRequests handles POST /wso2-cloud-requests/search.
func (h *Wso2CloudRequestHandler) SearchRequests(w http.ResponseWriter, r *http.Request) {
	body, callerID, ok := readScheduleBody(w, r)
	if !ok {
		return
	}
	h.forward(w, r, callerID, http.MethodPost, "/wso2-cloud-requests/search", body, http.StatusOK, "Failed to load requests.")
}

// GetRequest handles GET /wso2-cloud-requests/{id}.
func (h *Wso2CloudRequestHandler) GetRequest(w http.ResponseWriter, r *http.Request) {
	user, id, ok := userAndID(w, r)
	if !ok {
		return
	}
	h.forward(w, r, user.UserID, http.MethodGet, "/wso2-cloud-requests/"+id, nil, http.StatusOK, "Failed to load the request.")
}

// ResolveRequest handles POST /wso2-cloud-requests/{id}/resolve, body
// {status: approved|rejected, remark?}. A rejection is recorded straight away.
// An approval is applied in WSO2 Cloud first and recorded only once that
// worked; if it cannot be applied the request stays pending. The check that
// the request is pending and not the caller's own is made here too, before the
// change is applied: entity-service makes it again when recording, but by then
// the change would already be made.
//
// A customer upgrade is checked against Salesforce first: its account must
// still have an active subscription (409, nothing applied, otherwise). Once the
// approval is recorded its org is linked to the account in Salesforce. A link
// that fails does not undo the upgrade: the answer is still 200, and the
// request shows the failed link, which an approver can retry
// (PUT /wso2-cloud-requests/{id}/salesforce-link).
func (h *Wso2CloudRequestHandler) ResolveRequest(w http.ResponseWriter, r *http.Request) {
	user, id, ok := userAndID(w, r)
	if !ok {
		return
	}
	body, callerID, ok := readScheduleBody(w, r)
	if !ok {
		return
	}
	decision, ok := decodeWso2CloudDecision(body)
	if !ok {
		writeError(w, http.StatusBadRequest, errMsgWso2CloudBadDecision)
		return
	}
	path := "/wso2-cloud-requests/" + id
	const fallback = "Failed to record the decision."
	if decision.Status != "approved" {
		// entity-service refuses a bad rejection before anything happens.
		h.forward(w, r, callerID, http.MethodPost, path+"/resolve", body, http.StatusOK, fallback)
		return
	}
	// An approval's remark is checked as entity-service checks it, because by
	// the time entity-service sees it the change is already applied.
	if decision.Remark != nil {
		remark := strings.TrimSpace(*decision.Remark)
		if strings.ContainsRune(remark, 0) {
			writeError(w, http.StatusBadRequest, errMsgWso2CloudRemarkNUL)
			return
		}
		if utf8.RuneCountInString(remark) > wso2CloudMaxRemark {
			writeError(w, http.StatusBadRequest, errMsgWso2CloudRemarkTooLong)
			return
		}
	}

	stored, ok := h.load(w, r, callerID, path, fallback)
	if !ok {
		return
	}
	if stored.Status != "pending" {
		writeError(w, http.StatusConflict, errMsgWso2CloudNotPending)
		return
	}
	// An approver who raised a customer upgrade may approve it themselves, as
	// raising it does (entity-service allows the same); everything else needs
	// someone else.
	if !stored.isCustomerUpgrade() && sameWso2CloudPerson(stored.RequestedBy, user.Email) {
		writeError(w, http.StatusForbidden, errMsgWso2CloudOwnApproval)
		return
	}
	h.approve(w, r, callerID, path, stored, body, http.StatusOK)
}

// decodeWso2CloudDecision reads a /resolve body the way entity-service does
// (keys matched without regard to case, no unknown key, nothing after the
// object). Together with the remark check in ResolveRequest, an approval
// entity-service would refuse to record is refused before the change is
// applied, not after.
func decodeWso2CloudDecision(body []byte) (struct {
	Status string  `json:"status"`
	Remark *string `json:"remark,omitempty"`
}, bool) {
	var d struct {
		Status string  `json:"status"`
		Remark *string `json:"remark,omitempty"`
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return d, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return d, false
	}
	return d, true
}

// isDryRun says whether approvals here are recorded without changing WSO2
// Cloud; then nothing is written to Salesforce either.
func (h *Wso2CloudRequestHandler) isDryRun() bool {
	_, dry := h.applier.(wso2cloud.DryRun)
	return dry
}

// approve applies a pending request in WSO2 Cloud and records the approval
// (body is the /resolve body). It first claims the request in entity-service,
// so nobody can reject or cancel it while WSO2 Cloud is being changed and a
// second approval cannot apply it twice; the claim is released if the change
// cannot be applied, and dropped when the approval is recorded. A customer
// upgrade's subscription is checked again, and its organization is linked in
// Salesforce after (not in dry-run mode). It writes the response: okStatus
// with the request, or why it could not be applied (the request then stays
// pending).
func (h *Wso2CloudRequestHandler) approve(w http.ResponseWriter, r *http.Request, callerID, path string, stored storedWso2CloudRequest, body []byte, okStatus int) {
	const fallback = "Failed to record the decision."
	claimed, err := h.entity.Wso2CloudRequestCall(r.Context(), http.MethodPost, path+"/claim", nil)
	if err != nil {
		slog.ErrorContext(r.Context(), "wso2 cloud: request not claimed", "userID", callerID, "requestId", stored.ID, "err", err)
		h.writeUpstreamError(w, err, fallback)
		return
	}
	// Apply the request as it is now, under the claim, not the copy read
	// before it: an earlier approval may have created and recorded a billing
	// account meanwhile, which must be reused.
	var current storedWso2CloudRequest
	if err := json.Unmarshal(claimed, &current); err != nil || current.ID == "" {
		slog.ErrorContext(r.Context(), "wso2 cloud: unreadable claimed request", "userID", callerID, "requestId", stored.ID)
		h.releaseClaim(r.Context(), callerID, path)
		writeError(w, http.StatusBadGateway, fallback)
		return
	}
	stored = current
	if stored.isCustomerUpgrade() && !h.subscriptionStillActive(w, r, callerID, path) {
		h.releaseClaim(r.Context(), callerID, path)
		return
	}
	rec := billingAccountRecorder{entity: h.entity, path: path + "/billing-account"}
	// WSO2 Cloud records every billing call against the person who made it:
	// the approver, or the requester of a customer upgrade.
	if err := h.applier.Apply(wso2cloud.WithActingUser(r.Context(), callerID), stored.Request, rec); err != nil {
		if errors.Is(err, wso2cloud.ErrOutcomeUnknown) {
			// WSO2 Cloud may have made the change: keep the claim (it lapses in 5 minutes, and until
			// then nobody can reject or cancel the request), raise the same alert as an applied but
			// unrecorded change, and ask for the approval again, which is safe to repeat.
			alertApprovalNotRecorded(r.Context(), callerID, stored, err)
			writeError(w, http.StatusServiceUnavailable, wso2CloudOutcomeUnknownMessage)
			return
		}
		slog.ErrorContext(r.Context(), "wso2 cloud: approved change not applied", "userID", callerID, "requestId", stored.ID, "type", stored.Type, "err", err)
		h.releaseClaim(r.Context(), callerID, path)
		writeApplyError(w, err)
		return
	}
	result, err := h.recordApproval(r.Context(), path, body)
	if err != nil {
		// The change is made in WSO2 Cloud but not recorded, even after
		// retries: the request still reads pending, and the claim keeps it
		// from being rejected or cancelled until it lapses. Logged at ERROR so
		// it can be put right; approving it again is safe (the plan change can
		// be repeated and the billing account is reused).
		alertApprovalNotRecorded(r.Context(), callerID, stored, err)
		h.writeApprovalNotRecorded(w, err)
		return
	}
	if stored.isCustomerUpgrade() && !h.isDryRun() {
		linked, err := h.entity.Wso2CloudRequestCall(r.Context(), http.MethodPut, path+"/salesforce-link", h.linkBody(r.Context(), stored))
		if err != nil {
			// The upgrade stands; the request reads approved with no link yet.
			slog.ErrorContext(r.Context(), "wso2 cloud: approved, but the salesforce link call failed", "userID", callerID, "requestId", stored.ID, "err", err)
		} else {
			result = linked
		}
	}
	writeJSON(w, okStatus, result)
}

// recordApproval sends the approval of an applied change to entity-service,
// trying again on a 5xx or a transport error (a refusal, 4xx, is final). The
// retries run on a context of their own, so a caller that gave up does not
// leave an applied change unrecorded. A retry refused with a 409 may mean an
// earlier attempt was recorded and only its answer was lost, so the request is
// read again: approved is the success it was.
func (h *Wso2CloudRequestHandler) recordApproval(ctx context.Context, path string, body []byte) ([]byte, error) {
	result, err := h.entity.Wso2CloudRequestCall(ctx, http.MethodPost, path+"/resolve", body)
	if err == nil || !retryableUpstream(err) {
		return result, err
	}
	detached := context.WithoutCancel(ctx)
	for attempt := 2; attempt <= wso2CloudRecordAttempts; attempt++ {
		time.Sleep(time.Duration(attempt-1) * wso2CloudRecordBackoff)
		attemptCtx, cancel := context.WithTimeout(detached, wso2CloudReleaseTimeout)
		result, err = h.entity.Wso2CloudRequestCall(attemptCtx, http.MethodPost, path+"/resolve", body)
		cancel()
		if err == nil {
			return result, nil
		}
		if isUpstreamConflict(err) {
			if recorded, ok := h.readApproved(detached, path); ok {
				return recorded, nil
			}
		}
		if !retryableUpstream(err) {
			return result, err
		}
	}
	return result, err
}

// readApproved reads the request again and returns it when it is approved.
func (h *Wso2CloudRequestHandler) readApproved(ctx context.Context, path string) ([]byte, bool) {
	ctx, cancel := context.WithTimeout(ctx, wso2CloudReleaseTimeout)
	defer cancel()
	raw, err := h.entity.Wso2CloudRequestCall(ctx, http.MethodGet, path, nil)
	if err != nil {
		return nil, false
	}
	var stored storedWso2CloudRequest
	if err := json.Unmarshal(raw, &stored); err != nil || stored.Status != "approved" {
		return nil, false
	}
	return raw, true
}

func isUpstreamConflict(err error) bool {
	var apiErr *apierror.Error
	return errors.As(err, &apiErr) && apiErr.StatusCode == http.StatusConflict
}

// wso2CloudRecordBackoff is the pause before each retry of recordApproval,
// growing by itself each time. A variable so tests need not wait.
var wso2CloudRecordBackoff = time.Second

// retryableUpstream says whether an entity-service call may succeed if made
// again: a 5xx or no answer at all, not a refusal.
func retryableUpstream(err error) bool {
	var apiErr *apierror.Error
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode >= 500
	}
	return true
}

// releaseClaim drops the caller's claim after an approval could not be
// applied, so the request can be decided or cancelled again at once instead of
// after the claim lapses. Best effort: a failure is logged.
func (h *Wso2CloudRequestHandler) releaseClaim(ctx context.Context, callerID, path string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), wso2CloudReleaseTimeout)
	defer cancel()
	if _, err := h.entity.Wso2CloudRequestCall(ctx, http.MethodDelete, path+"/claim", nil); err != nil {
		slog.WarnContext(ctx, "wso2 cloud: claim not released; it will lapse", "userID", callerID, "path", path, "err", err)
	}
}

// subscriptionStillActive re-reads, through entity-service, the Salesforce
// account a customer upgrade names, and refuses (409) when it no longer has an
// active subscription. It writes the response and returns false when the
// approval must not go ahead.
func (h *Wso2CloudRequestHandler) subscriptionStillActive(w http.ResponseWriter, r *http.Request, callerID, path string) bool {
	raw, err := h.entity.Wso2CloudRequestCall(r.Context(), http.MethodGet, path+"/salesforce-account", nil)
	if err != nil {
		slog.ErrorContext(r.Context(), "wso2 cloud: salesforce subscription check failed", "userID", callerID, "path", path, "err", err)
		h.writeUpstreamError(w, err, errMsgWso2CloudSalesforceCheck)
		return false
	}
	var account struct {
		HasActiveSubscription bool `json:"hasActiveSubscription"`
	}
	if err := json.Unmarshal(raw, &account); err != nil {
		slog.ErrorContext(r.Context(), "wso2 cloud: unreadable salesforce account", "userID", callerID, "path", path, "err", err)
		writeError(w, http.StatusBadGateway, errMsgWso2CloudSalesforceCheck)
		return false
	}
	if !account.HasActiveSubscription {
		writeErrorCode(w, http.StatusConflict, errMsgWso2CloudNoSubscription, errorCodeWso2CloudNoSubscription)
		return false
	}
	return true
}

// LinkSalesforce handles PUT /wso2-cloud-requests/{id}/salesforce-link: links
// an approved customer upgrade's org to its account in Salesforce again, after
// a link failed. entity-service decides whether the request can be linked and
// answers with the request and the link's outcome. In dry-run mode nothing was
// changed in WSO2 Cloud, so nothing is written to Salesforce (409).
func (h *Wso2CloudRequestHandler) LinkSalesforce(w http.ResponseWriter, r *http.Request) {
	user, id, ok := userAndID(w, r)
	if !ok {
		return
	}
	if h.isDryRun() {
		writeError(w, http.StatusConflict, errMsgWso2CloudDryRunNoLink)
		return
	}
	const fallback = "Failed to link the organization in Salesforce."
	path := "/wso2-cloud-requests/" + id
	stored, ok := h.load(w, r, user.UserID, path, fallback)
	if !ok {
		return
	}
	h.forward(w, r, user.UserID, http.MethodPut, path+"/salesforce-link", h.linkBody(r.Context(), stored), http.StatusOK, fallback)
}

// linkBody is the Salesforce link's body: the org's handle, read from WSO2
// Cloud's Directory just now (requests do not store it). When it cannot be
// read the handle is left blank, and entity-service records a failed link
// that can be retried.
func (h *Wso2CloudRequestHandler) linkBody(ctx context.Context, stored storedWso2CloudRequest) []byte {
	handle := ""
	if h.directory != nil {
		org, err := h.directory.Organization(ctx, derefStr(stored.Region), strings.ToLower(stored.TargetID))
		if err != nil {
			slog.WarnContext(ctx, "wso2 cloud: could not read the org's handle for the salesforce link", "requestId", stored.ID, "err", err)
		} else {
			handle = org.Handle
		}
	}
	body, _ := json.Marshal(map[string]string{"handle": handle})
	return body
}

// GetOrganization handles GET /wso2-cloud/organizations/{orgId}: the
// organization's name and handle, read from WSO2 Cloud's Directory each time
// (never stored). ?region= names the region; without it the regions
// are asked in turn, US first, until one knows the id.
func (h *Wso2CloudRequestHandler) GetOrganization(w http.ResponseWriter, r *http.Request) {
	h.directoryLookup(w, r, "orgId", func(ctx context.Context, region, id string) (any, error) {
		return h.directory.Organization(ctx, region, id)
	}, "This organization was not found in WSO2 Cloud.")
}

// LookupOrganization handles POST /wso2-cloud/organizations/lookup with
// {"handle": "..."}: the one organization whose handle matches exactly (case
// ignored), read from WSO2 Cloud's Directory each time (never stored). The
// Directory API has no partial, name or email search. The handle is in the
// body, not the URL, and is never logged: handles are personal data.
// ?region= names the region; without it the regions are asked in
// turn, US first, until one knows the handle.
func (h *Wso2CloudRequestHandler) LookupOrganization(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	var body struct {
		Handle string `json:"handle"`
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, errMsgWso2CloudBadHandle)
		return
	}
	if _, err := dec.Token(); err != io.EOF {
		writeError(w, http.StatusBadRequest, errMsgWso2CloudBadHandle)
		return
	}
	handle := strings.ToLower(strings.TrimSpace(body.Handle))
	if !wso2cloud.HandleRe.MatchString(handle) {
		writeError(w, http.StatusBadRequest, errMsgWso2CloudBadHandle)
		return
	}
	if h.directory == nil {
		writeError(w, http.StatusServiceUnavailable, errMsgWso2CloudDirNotConnected)
		return
	}
	if !h.lookupRegionOK(w, r) || !h.allowDirectoryCall(w, r, user) {
		return
	}
	region := strings.TrimSpace(r.URL.Query().Get("region"))
	org, err := h.directory.OrganizationByHandle(r.Context(), region, handle)
	var regionErr *wso2cloud.RegionError
	switch {
	case err == nil:
		w.Header().Set("Cache-Control", "no-store")
		writeJSONValue(w, http.StatusOK, org)
	case errors.As(err, &regionErr):
		writeError(w, http.StatusBadRequest, regionMessage(err, h.regions))
	case errors.Is(err, wso2cloud.ErrDirectoryNotFound):
		writeError(w, http.StatusNotFound, "No WSO2 Cloud organization has this handle.")
	case errors.Is(err, wso2cloud.ErrDirectoryAmbiguous):
		writeError(w, http.StatusConflict, errMsgWso2CloudHandleAmbiguous)
	case errors.Is(err, wso2cloud.ErrDirectoryNotConnected):
		writeError(w, http.StatusServiceUnavailable, errMsgWso2CloudDirNotConnected)
	case errors.Is(err, wso2cloud.ErrDirectoryBusy):
		writeError(w, http.StatusServiceUnavailable, errMsgWso2CloudDirBusy)
	default:
		slog.ErrorContext(r.Context(), "wso2 cloud: directory handle lookup failed", "userID", user.UserID, "err", err)
		writeError(w, http.StatusBadGateway, errMsgWso2CloudDirFailed)
	}
}

// GetUser handles GET /wso2-cloud/users/{userId}: the user's email, read from
// WSO2 Cloud's Directory each time (never stored).
func (h *Wso2CloudRequestHandler) GetUser(w http.ResponseWriter, r *http.Request) {
	h.directoryLookup(w, r, "userId", func(ctx context.Context, region, id string) (any, error) {
		return h.directory.User(ctx, region, id)
	}, "This user was not found in WSO2 Cloud.")
}

func (h *Wso2CloudRequestHandler) directoryLookup(w http.ResponseWriter, r *http.Request, param string,
	get func(ctx context.Context, region, id string) (any, error), notFound string) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	id := r.PathValue(param)
	if !uuidRe.MatchString(id) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}
	if h.directory == nil {
		writeError(w, http.StatusServiceUnavailable, errMsgWso2CloudDirNotConnected)
		return
	}
	if !h.lookupRegionOK(w, r) || !h.allowDirectoryCall(w, r, user) {
		return
	}
	region := strings.TrimSpace(r.URL.Query().Get("region"))
	out, err := get(r.Context(), region, strings.ToLower(id))
	var regionErr *wso2cloud.RegionError
	switch {
	case err == nil:
		// Names and emails are looked up each time; nothing on the way keeps them.
		w.Header().Set("Cache-Control", "no-store")
		writeJSONValue(w, http.StatusOK, out)
	case errors.As(err, &regionErr):
		writeError(w, http.StatusBadRequest, regionMessage(err, h.regions))
	case errors.Is(err, wso2cloud.ErrDirectoryNotFound):
		writeError(w, http.StatusNotFound, notFound)
	case errors.Is(err, wso2cloud.ErrDirectoryNotConnected):
		writeError(w, http.StatusServiceUnavailable, errMsgWso2CloudDirNotConnected)
	case errors.Is(err, wso2cloud.ErrDirectoryBusy):
		writeError(w, http.StatusServiceUnavailable, errMsgWso2CloudDirBusy)
	default:
		slog.ErrorContext(r.Context(), "wso2 cloud: directory lookup failed", "userID", user.UserID, param, id, "err", err)
		writeError(w, http.StatusBadGateway, errMsgWso2CloudDirFailed)
	}
}

// GetOrganizationSalesforce handles GET
// /wso2-cloud/organizations/{orgId}/salesforce: the org's Salesforce record and
// the account it is under, with that account's active subscriptions.
func (h *Wso2CloudRequestHandler) GetOrganizationSalesforce(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	orgID := r.PathValue("orgId")
	if !uuidRe.MatchString(orgID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}
	h.forward(w, r, user.UserID, http.MethodGet, "/wso2-cloud/organizations/"+strings.ToLower(orgID)+"/salesforce", nil, http.StatusOK, "Failed to load the organization's Salesforce details.")
}

// GetOrganizationMAU handles GET /wso2-cloud/organizations/{orgId}/monthly-active-users?months=12: the org's
// monthly active users (different people who used the WSO2 Cloud console), newest month first, as
// csm-scheduled-tasks' wso2_cloud_mau job stored them in entity-service. Counts only.
func (h *Wso2CloudRequestHandler) GetOrganizationMAU(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	orgID := r.PathValue("orgId")
	if !uuidRe.MatchString(orgID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}
	path := "/wso2-cloud/organizations/" + strings.ToLower(orgID) + "/monthly-active-users"
	if months := r.URL.Query().Get("months"); months != "" {
		n, err := strconv.Atoi(months)
		if err != nil || n < 1 || n > 24 {
			writeError(w, http.StatusBadRequest, errMsgWso2CloudBadMAUMonths)
			return
		}
		path += "?months=" + strconv.Itoa(n)
	}
	h.forward(w, r, user.UserID, http.MethodGet, path, nil, http.StatusOK, "Failed to load the organization's monthly active users.")
}

// GetSalesforceAccount handles GET /wso2-cloud/salesforce-accounts/{accountId}:
// a Salesforce account's name and active subscriptions, so the person raising
// a customer upgrade can check the id first.
func (h *Wso2CloudRequestHandler) GetSalesforceAccount(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	accountID := r.PathValue("accountId")
	if !salesforceAccountIDRe.MatchString(accountID) {
		writeError(w, http.StatusBadRequest, errMsgWso2CloudBadAccountID)
		return
	}
	h.forward(w, r, user.UserID, http.MethodGet, "/wso2-cloud/salesforce-accounts/"+accountID, nil, http.StatusOK, "Failed to load the Salesforce account.")
}

// writeApplyError says why an approved change could not be made. In every case
// the request stays pending, so it can be approved again once the cause is
// fixed (a plan change is safe to repeat and the billing account is reused).
func writeApplyError(w http.ResponseWriter, err error) {
	var refused *wso2cloud.APIError
	switch {
	case errors.Is(err, wso2cloud.ErrNotConnected):
		writeError(w, http.StatusServiceUnavailable, errMsgWso2CloudNotConnected)
	case errors.Is(err, wso2cloud.ErrNotAvailable):
		writeError(w, http.StatusServiceUnavailable, errMsgWso2CloudNotAvailable)
	case errors.Is(err, wso2cloud.ErrRegionRequired), errors.As(err, new(*wso2cloud.RegionError)):
		writeError(w, http.StatusConflict, errMsgWso2CloudRegionNoRequest)
	case errors.Is(err, wso2cloud.ErrBillingUnavailable):
		writeError(w, http.StatusServiceUnavailable, errMsgWso2CloudBillingDown)
	case errors.Is(err, wso2cloud.ErrSubscriptionGone):
		writeError(w, http.StatusConflict, errMsgWso2CloudSubscriptionGone)
	case errors.Is(err, wso2cloud.ErrSubscriptionProduct):
		writeError(w, http.StatusConflict, errMsgWso2CloudWrongProduct)
	case errors.Is(err, wso2cloud.ErrBillingAccountUnclear):
		writeErrorCode(w, http.StatusConflict, errMsgWso2CloudAccountUnclear, errorCodeWso2CloudAccountUnclear)
	case errors.Is(err, wso2cloud.ErrNotAuthorized):
		// The CSM backend's client lacks a scope, or its token was refused:
		// a configuration problem, not the approver's.
		writeError(w, http.StatusBadGateway, errMsgWso2CloudNotAuthorized)
	case errors.As(err, &refused):
		// WSO2 Cloud's own reason (a suspended subscription, usage over the
		// plan's limits, ...) is what the approver needs to act on.
		writeErrorCode(w, http.StatusConflict, errMsgWso2CloudRefusedPrefix+refused.Message+errMsgWso2CloudRefusedSuffix, errorCodeWso2CloudRefused)
	default:
		writeError(w, http.StatusBadGateway, errMsgWso2CloudApplyFailed)
	}
}

// billingAccountRecorder stores, on the request being approved, the billing
// account the applier created, through entity-service's
// POST /wso2-cloud-requests/{id}/billing-account.
type billingAccountRecorder struct {
	entity entityWso2CloudRequestClient
	path   string
}

// RecordBillingAccount tries again on a 5xx or no answer, on a context of its
// own, as recordApproval does: an account just created in WSO2 Cloud must not be
// left off the request by a brief outage or a caller that gave up. Recording the
// same account twice is safe (entity-service answers with the request).
func (b billingAccountRecorder) RecordBillingAccount(ctx context.Context, billingAccountID string) error {
	body, err := json.Marshal(map[string]string{"billingAccountId": billingAccountID})
	if err != nil {
		return err
	}
	_, err = b.entity.Wso2CloudRequestCall(ctx, http.MethodPost, b.path, body)
	detached := context.WithoutCancel(ctx)
	for attempt := 2; attempt <= wso2CloudRecordAttempts && err != nil && retryableUpstream(err); attempt++ {
		time.Sleep(time.Duration(attempt-1) * wso2CloudRecordBackoff)
		attemptCtx, cancel := context.WithTimeout(detached, wso2CloudReleaseTimeout)
		_, err = b.entity.Wso2CloudRequestCall(attemptCtx, http.MethodPost, b.path, body)
		cancel()
	}
	return err
}

// ListSubscriptions handles GET /wso2-cloud/organizations/{orgId}/subscriptions:
// the organization's product subscriptions, so an upgrade can name the one it
// moves. 503 when WSO2 Cloud is not connected.
func (h *Wso2CloudRequestHandler) ListSubscriptions(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	orgID := r.PathValue("orgId")
	if !uuidRe.MatchString(orgID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}
	lister := h.subscriptions
	if lister == nil {
		writeError(w, http.StatusServiceUnavailable, errMsgWso2CloudSubsNotConnected)
		return
	}
	region := ""
	if len(h.regions) > 0 {
		picked, err := wso2cloud.PickRegion(r.URL.Query().Get("region"), h.regions)
		if err != nil {
			writeError(w, http.StatusBadRequest, regionMessage(err, h.regions))
			return
		}
		region = picked
	}
	if !h.allowBillingRead(w, r, user) {
		return
	}
	subs, err := lister.ListSubscriptions(wso2cloud.WithActingUser(r.Context(), user.UserID), region, strings.ToLower(orgID))
	if err != nil {
		slog.ErrorContext(r.Context(), "wso2 cloud: list subscriptions failed", "userID", user.UserID, "orgId", orgID, "region", region, "err", err)
		var refused *wso2cloud.APIError
		switch {
		case errors.Is(err, wso2cloud.ErrNotConnected):
			writeError(w, http.StatusServiceUnavailable, errMsgWso2CloudSubsNotConnected)
		case errors.As(err, &refused) && (refused.Status == http.StatusNotFound || refused.Status == http.StatusBadRequest):
			// The organization is not in this region's WSO2 Cloud: most likely
			// the wrong region was chosen.
			writeError(w, http.StatusNotFound, fmt.Sprintf("This organization was not found in the %s region. Check the region.", strings.ToUpper(region)))
		default:
			writeError(w, http.StatusBadGateway, errMsgWso2CloudSubscriptions)
		}
		return
	}
	if subs == nil {
		subs = []wso2cloud.Subscription{}
	}
	writeJSONValue(w, http.StatusOK, map[string]any{"subscriptions": subs})
}

// ListRegions handles GET /wso2-cloud/regions: the WSO2 Cloud regions this
// deployment can reach, so the upgrade form offers only those.
func (h *Wso2CloudRequestHandler) ListRegions(w http.ResponseWriter, r *http.Request) {
	if middleware.UserInfoFromContext(r.Context()) == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	regions := h.regions
	if regions == nil {
		regions = []string{}
	}
	writeJSONValue(w, http.StatusOK, map[string]any{"regions": regions})
}

// ListPlans handles GET /wso2-cloud/plans: the Enterprise plans an upgrade may
// ask for, per product (WSO2_CLOUD_ENTERPRISE_PLANS).
func (h *Wso2CloudRequestHandler) ListPlans(w http.ResponseWriter, r *http.Request) {
	if middleware.UserInfoFromContext(r.Context()) == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}
	writeJSONValue(w, http.StatusOK, map[string]any{"plans": h.plans})
}

// CancelRequest handles DELETE /wso2-cloud-requests/{id}: withdraws a pending
// request. Only its requester or an admin may.
func (h *Wso2CloudRequestHandler) CancelRequest(w http.ResponseWriter, r *http.Request) {
	user, id, ok := userAndID(w, r)
	if !ok {
		return
	}
	path := "/wso2-cloud-requests/" + id
	const fallback = "Failed to cancel the request."
	stored, ok := h.load(w, r, user.UserID, path, fallback)
	if !ok {
		return
	}
	if stored.Status != "pending" {
		writeError(w, http.StatusConflict, errMsgWso2CloudNotPending)
		return
	}
	if !sameWso2CloudPerson(stored.RequestedBy, user.Email) && (h.access == nil || !h.access.Permits(PermAdmin, user.Roles)) {
		writeError(w, http.StatusForbidden, errMsgWso2CloudCancelNotAllowed)
		return
	}
	if _, err := h.entity.Wso2CloudRequestCall(r.Context(), http.MethodDelete, path, nil); err != nil {
		slog.ErrorContext(r.Context(), "entity wso2 cloud request call failed", "userID", user.UserID, "method", http.MethodDelete, "path", path, "err", err)
		h.writeUpstreamError(w, err, fallback)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// sameWso2CloudPerson says whether two staff emails may be one person: staff
// can hold an account on more than one of the company's email domains, so two
// addresses with the same part before the @, case ignored, count as one person.
// entity-service compares requesters and claim holders the same way.
func sameWso2CloudPerson(a, b string) bool {
	a, b = strings.ToLower(strings.TrimSpace(a)), strings.ToLower(strings.TrimSpace(b))
	la, _, _ := strings.Cut(a, "@")
	lb, _, _ := strings.Cut(b, "@")
	return la != "" && la == lb
}

// userAndID checks the caller is signed in and the {id} path value is a UUID.
func userAndID(w http.ResponseWriter, r *http.Request) (*middleware.UserInfo, string, bool) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return nil, "", false
	}
	id := r.PathValue("id")
	if !uuidRe.MatchString(id) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return nil, "", false
	}
	return user, strings.ToLower(id), true
}

// load reads the stored request. It writes the response and returns false when
// it cannot.
func (h *Wso2CloudRequestHandler) load(w http.ResponseWriter, r *http.Request, callerID, path, fallback string) (storedWso2CloudRequest, bool) {
	var stored storedWso2CloudRequest
	raw, err := h.entity.Wso2CloudRequestCall(r.Context(), http.MethodGet, path, nil)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity wso2 cloud request call failed", "userID", callerID, "method", http.MethodGet, "path", path, "err", err)
		h.writeUpstreamError(w, err, fallback)
		return stored, false
	}
	if err := json.Unmarshal(raw, &stored); err != nil {
		slog.ErrorContext(r.Context(), "entity wso2 cloud request: unreadable record", "userID", callerID, "path", path, "err", err)
		writeError(w, http.StatusInternalServerError, ErrMsgInternal)
		return stored, false
	}
	return stored, true
}

// forward makes a call whose answer is passed through.
func (h *Wso2CloudRequestHandler) forward(w http.ResponseWriter, r *http.Request, callerID, method, path string, body []byte, okStatus int, fallback string) {
	result, err := h.entity.Wso2CloudRequestCall(r.Context(), method, path, body)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity wso2 cloud request call failed", "userID", callerID, "method", method, "path", path, "err", err)
		h.writeUpstreamError(w, err, fallback)
		return
	}
	writeJSON(w, okStatus, result)
}

// writeUpstreamError keeps entity-service's own reason (and errorCode) for a
// refusal (400, 403, 404, 409): its messages are written for the person
// raising or deciding a request ("a lock user request for this target is
// already pending", "a remark is required to reject"). A 5xx is the fallback.
func (h *Wso2CloudRequestHandler) writeUpstreamError(w http.ResponseWriter, err error, fallback string) {
	var apiErr *apierror.Error
	if errors.As(err, &apiErr) {
		switch apiErr.StatusCode {
		case http.StatusBadRequest, http.StatusForbidden, http.StatusNotFound, http.StatusConflict:
			writeErrorCode(w, apiErr.StatusCode, upstreamErrorMessageStrict(apiErr.Body, fallback), upstreamErrorCode(apiErr.Body))
			return
		}
	}
	mapUpstreamError(w, err, fallback)
}
