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
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/salesentity"
)

// WSO2CloudSalesforce is the part of the REST sales-entity client a WSO2 Cloud upgrade uses. Satisfied by
// *salesentity.Client.
type WSO2CloudSalesforce interface {
	FindOrganization(ctx context.Context, organizationID string) (salesentity.Organization, bool, error)
	FindCustomer(ctx context.Context, id string) (salesentity.Customer, bool, error)
	ActiveOpportunities(ctx context.Context, accountID string, limit int) ([]salesentity.Opportunity, error)
	AccountProjects(ctx context.Context, accountID string, limit int) ([]salesentity.Project, error)
	AccountOrganizations(ctx context.Context, accountID string, limit int) ([]salesentity.Organization, error)
	LinkOrganization(ctx context.Context, in salesentity.LinkOrganizationInput, correlationID string) (salesentity.Organization, error)
}

// wso2CloudActiveOpportunityLimit caps the active opportunities listed for an account: one is enough to allow an
// upgrade, a few let the person see which.
const wso2CloudActiveOpportunityLimit = 10

// wso2CloudAccountProjectLimit caps an account's projects (and the org records under it) read for a customer
// upgrade. A customer has a handful; a project past the cap cannot be chosen, and an account whose org records fill
// the cap is refused, because a project's org may be among those not read.
const wso2CloudAccountProjectLimit = 100

// wso2CloudRegions are the WSO2 Cloud regions an org can be in: the values of Organization__c's region picklist.
var wso2CloudRegions = []string{"us", "eu"}

// salesforceAccountIDRe is an Account Id: the 001 key prefix, 15 or 18 characters.
var salesforceAccountIDRe = regexp.MustCompile(`^001[A-Za-z0-9]{12}(?:[A-Za-z0-9]{3})?$`)

// salesforceRecordIDRe is any Salesforce record Id, 15 or 18 characters. A Project__c's key prefix is set per org,
// so a project Id is only checked for shape; whether it is the account's is asked of Salesforce.
var salesforceRecordIDRe = regexp.MustCompile(`^[A-Za-z0-9]{15}(?:[A-Za-z0-9]{3})?$`)

// wso2CloudNoTimeReason is the failed link's reason when too little of the request's deadline was left to try the link.
const wso2CloudNoTimeReason = "there was no time left to link the organization in Salesforce before the request's deadline; try the link again"

// wso2CloudNoHandleReason is the failed link's reason when the caller could not read the org's handle from WSO2 Cloud.
const wso2CloudNoHandleReason = "the organization's handle could not be read from WSO2 Cloud, so it was not linked in Salesforce; try the link again"

const msgSalesforceNotConnected = "Salesforce is not connected to this service, so a customer upgrade cannot be checked or linked"

// Deadlines of a Salesforce link. The link call gets at most wso2CloudLinkTimeout, and always leaves
// wso2CloudLinkRecordTime of the request's own deadline, so its outcome can still be stored when Salesforce is slow;
// the outcome is stored on a context of its own, so a caller that gave up does not leave it unrecorded.
const (
	wso2CloudLinkTimeout    = 20 * time.Second
	wso2CloudLinkRecordTime = 5 * time.Second
)

// normalizeWSO2CloudUpgradeKind checks an upgrade's kind and the Salesforce fields that go with it, and sets them on
// out: a customer upgrade names an Account Id, a Project Id and a region; an internal one only a region.
func normalizeWSO2CloudUpgradeKind(kind *domain.WSO2CloudUpgradeKind, sfAccountID, sfProjectID, region *string, out *domain.CreateWSO2CloudRequestRequest) error {
	if kind == nil {
		return &apierror.ValidationError{Msg: "upgradeKind is required for an upgrade_organization request (customer or internal)"}
	}
	switch *kind {
	case domain.WSO2CloudUpgradeInternal:
		if sfAccountID != nil {
			return &apierror.ValidationError{Msg: "salesforceAccountId is only accepted on a customer upgrade"}
		}
		if sfProjectID != nil {
			return &apierror.ValidationError{Msg: "salesforceProjectId is only accepted on a customer upgrade"}
		}
	case domain.WSO2CloudUpgradeCustomer:
		if sfAccountID == nil {
			return &apierror.ValidationError{Msg: "salesforceAccountId is required for a customer upgrade"}
		}
		if !salesforceAccountIDRe.MatchString(*sfAccountID) {
			return &apierror.ValidationError{Msg: "salesforceAccountId must be a Salesforce Account Id (15 or 18 characters, starting with 001)"}
		}
		if sfProjectID == nil {
			return &apierror.ValidationError{Msg: "salesforceProjectId is required for a customer upgrade: the account's project the organization is linked to"}
		}
		if !salesforceRecordIDRe.MatchString(*sfProjectID) {
			return &apierror.ValidationError{Msg: "salesforceProjectId must be a Salesforce Id (15 or 18 characters)"}
		}
	default:
		return apierror.InvalidValue("upgradeKind", string(*kind), "upgrade kind",
			[]string{string(domain.WSO2CloudUpgradeCustomer), string(domain.WSO2CloudUpgradeInternal)})
	}
	// Every upgrade is applied through its region's billing API, so both kinds
	// name the region.
	if region == nil {
		return &apierror.ValidationError{Msg: "region is required for an upgrade_organization request"}
	}
	r := strings.ToLower(*region)
	if !slices.Contains(wso2CloudRegions, r) {
		return apierror.InvalidValue("region", *region, "WSO2 Cloud region", wso2CloudRegions)
	}
	out.UpgradeKind, out.SalesforceAccountID, out.SalesforceProjectID, out.Region = kind, sfAccountID, sfProjectID, &r
	return nil
}

func (s *wso2CloudRequestService) salesforceClient() (WSO2CloudSalesforce, error) {
	if s.salesforce == nil {
		return nil, &apierror.ServiceUnavailableError{Msg: msgSalesforceNotConnected}
	}
	return s.salesforce, nil
}

// salesforceAccount reads an Account, its active opportunities and its projects (each with the org already linked
// to it, if any); false when there is no Account with that id.
func (s *wso2CloudRequestService) salesforceAccount(ctx context.Context, accountID string) (domain.WSO2CloudSalesforceAccount, bool, error) {
	sf, err := s.salesforceClient()
	if err != nil {
		return domain.WSO2CloudSalesforceAccount{}, false, err
	}
	cust, ok, err := sf.FindCustomer(ctx, accountID)
	if err != nil || !ok {
		return domain.WSO2CloudSalesforceAccount{}, false, err
	}
	opps, err := sf.ActiveOpportunities(ctx, cust.ID, wso2CloudActiveOpportunityLimit)
	if err != nil {
		return domain.WSO2CloudSalesforceAccount{}, false, err
	}
	out := domain.WSO2CloudSalesforceAccount{
		ID: cust.ID, Name: cust.Name, HasActiveSubscription: len(opps) > 0,
		ActiveOpportunities: make([]domain.WSO2CloudSalesforceOpportunity, 0, len(opps)),
	}
	for _, o := range opps {
		out.ActiveOpportunities = append(out.ActiveOpportunities, domain.WSO2CloudSalesforceOpportunity{
			ID: o.ID, Name: o.Name, EndDate: o.SupportAccountEndDateRollUp,
		})
	}
	projects, err := s.accountProjects(ctx, sf, cust.ID)
	if err != nil {
		return domain.WSO2CloudSalesforceAccount{}, false, err
	}
	out.Projects = projects
	return out, true, nil
}

// accountProjects lists an account's projects, each with the org already linked to it (from the org records under
// the account: a record links one org to at most one project).
func (s *wso2CloudRequestService) accountProjects(ctx context.Context, sf WSO2CloudSalesforce, accountID string) ([]domain.WSO2CloudSalesforceProject, error) {
	projects, err := sf.AccountProjects(ctx, accountID, wso2CloudAccountProjectLimit)
	if err != nil {
		return nil, err
	}
	orgs, err := sf.AccountOrganizations(ctx, accountID, wso2CloudAccountProjectLimit)
	if err != nil {
		return nil, err
	}
	// A full page means there may be more records than were read, so a project with no org in it is not proven free:
	// the project's org could be one of the rows left out. Say so rather than offer a project that may be taken.
	if len(orgs) >= wso2CloudAccountProjectLimit {
		return nil, &apierror.ConflictError{
			Msg: fmt.Sprintf("this Salesforce account has %d or more organization records, too many to tell which of its projects are free; check the project in Salesforce", wso2CloudAccountProjectLimit)}
	}
	out := make([]domain.WSO2CloudSalesforceProject, 0, len(projects))
	for _, p := range projects {
		project := domain.WSO2CloudSalesforceProject{ID: p.ID, Name: p.Name, Key: p.Key}
		for _, o := range orgs {
			if o.ProjectID != nil && salesentity.SalesforceIDEqual(*o.ProjectID, p.ID) && o.OrganizationID != nil {
				project.Organization = &domain.WSO2CloudSalesforceProjectOrgLink{
					OrganizationID: strings.ToLower(*o.OrganizationID), Handle: o.Handle,
				}
				break
			}
		}
		out = append(out, project)
	}
	return out, nil
}

// upgradeProject is the account's project a customer upgrade of orgID links to: it must be one of the account's
// projects, with no other org linked to it. It returns the project as Salesforce spells its Id.
func upgradeProject(account domain.WSO2CloudSalesforceAccount, projectID, orgID string) (domain.WSO2CloudSalesforceProject, error) {
	for _, p := range account.Projects {
		if !salesentity.SalesforceIDEqual(p.ID, projectID) {
			continue
		}
		if p.Organization != nil && !strings.EqualFold(p.Organization.OrganizationID, orgID) {
			return p, &apierror.ConflictError{
				Msg:  "this project is already linked to another WSO2 Cloud organization; choose another project of the account",
				Code: apierror.CodeWSO2CloudProjectTaken,
			}
		}
		return p, nil
	}
	return domain.WSO2CloudSalesforceProject{}, &apierror.ValidationError{Msg: "salesforceProjectId is not a project of this Salesforce account"}
}

// customerAccount is the Account a customer upgrade names, which must exist and have an active subscription.
func (s *wso2CloudRequestService) customerAccount(ctx context.Context, accountID string) (domain.WSO2CloudSalesforceAccount, error) {
	account, ok, err := s.salesforceAccount(ctx, accountID)
	if err != nil {
		return account, err
	}
	if !ok {
		return account, &apierror.ValidationError{Msg: "salesforceAccountId: Salesforce has no account with this id"}
	}
	if !account.HasActiveSubscription {
		return account, &apierror.ConflictError{
			Msg:  "this Salesforce account has no active subscription (an active opportunity), which a customer upgrade needs",
			Code: apierror.CodeWSO2CloudNoSubscription,
		}
	}
	return account, nil
}

// checkCustomerUpgradeLinkable checks, before WSO2 Cloud is changed, that a customer upgrade's Salesforce link can
// still be made: the account exists and has an active subscription, the project is the account's and free (no other
// org linked to it in Salesforce, and no other org's customer upgrade here naming it that is pending, or approved but
// not linked yet), and the org's own Salesforce record is not linked to another project or under another account that
// has a subscription (the link would be refused: ORG_HAS_PROJECT, ORG_OTHER_ACCOUNT). It runs when the request is
// raised and again when it is claimed for approval, since Salesforce can change in between. requestID is the request's
// own id ("" when raising it). It returns the account and project Ids as Salesforce spells them.
func (s *wso2CloudRequestService) checkCustomerUpgradeLinkable(ctx context.Context, requestID, orgID, accountID, projectID string) (string, string, error) {
	account, err := s.customerAccount(ctx, accountID)
	if err != nil {
		return "", "", err
	}
	project, err := upgradeProject(account, projectID, orgID)
	if err != nil {
		return "", "", err
	}
	booked, err := s.repo.ProjectBookedByOtherOrg(ctx, project.ID, orgID, requestID)
	if err != nil {
		return "", "", err
	}
	if booked {
		return "", "", &apierror.ConflictError{
			Msg:  "another WSO2 Cloud organization's customer upgrade already names this project and is pending or not linked yet; choose another project of the account",
			Code: apierror.CodeWSO2CloudProjectTaken,
		}
	}
	sf, err := s.salesforceClient()
	if err != nil {
		return "", "", err
	}
	org, found, err := sf.FindOrganization(ctx, strings.ToLower(orgID))
	if err != nil {
		return "", "", err
	}
	if !found {
		return account.ID, project.ID, nil
	}
	if org.ProjectID != nil && *org.ProjectID != "" && !salesentity.SalesforceIDEqual(*org.ProjectID, project.ID) {
		return "", "", &apierror.ConflictError{
			Msg: "the organization's Salesforce record is already linked to another project, so it could not be linked to this one; check it in Salesforce first",
		}
	}
	if org.CustomerID != nil && *org.CustomerID != "" && !salesentity.SalesforceIDEqual(*org.CustomerID, account.ID) {
		opps, err := sf.ActiveOpportunities(ctx, *org.CustomerID, 1)
		if err != nil {
			return "", "", err
		}
		if len(opps) > 0 {
			return "", "", &apierror.ConflictError{
				Msg: "the organization's Salesforce record is under another account that has an active subscription, so it would not be moved to this one; check which account is right in Salesforce first",
			}
		}
	}
	return account.ID, project.ID, nil
}

// SalesforceOrganization says what Salesforce knows about a WSO2 Cloud org: its Organization__c record and the
// account it is under (with that account's subscription), or neither when it has no record yet.
func (s *wso2CloudRequestService) SalesforceOrganization(ctx context.Context, orgID string) (domain.WSO2CloudSalesforceStatus, error) {
	if err := RequireInternalCaller(ctx, s.access, wso2CloudRequestForbiddenMsg); err != nil {
		return domain.WSO2CloudSalesforceStatus{}, err
	}
	if err := validateUUIDs("orgId", []string{orgID}); err != nil {
		return domain.WSO2CloudSalesforceStatus{}, err
	}
	sf, err := s.salesforceClient()
	if err != nil {
		return domain.WSO2CloudSalesforceStatus{}, err
	}
	rec, ok, err := sf.FindOrganization(ctx, strings.ToLower(orgID))
	if err != nil || !ok {
		return domain.WSO2CloudSalesforceStatus{}, err
	}
	out := domain.WSO2CloudSalesforceStatus{Record: &domain.WSO2CloudSalesforceRecord{
		ID: rec.ID, Handle: rec.Handle, Region: rec.Region, ProjectID: rec.ProjectID,
	}}
	if rec.CustomerID == nil || *rec.CustomerID == "" {
		return out, nil
	}
	account, found, err := s.salesforceAccount(ctx, *rec.CustomerID)
	if err != nil {
		return domain.WSO2CloudSalesforceStatus{}, err
	}
	if found {
		out.Account = &account
	}
	return out, nil
}

// SalesforceAccount reads a Salesforce Account and whether it has an active subscription, so the person raising a
// customer upgrade can check the id before submitting it. An unknown id is a NotFoundError.
func (s *wso2CloudRequestService) SalesforceAccount(ctx context.Context, accountID string) (domain.WSO2CloudSalesforceAccount, error) {
	if err := RequireInternalCaller(ctx, s.access, wso2CloudRequestForbiddenMsg); err != nil {
		return domain.WSO2CloudSalesforceAccount{}, err
	}
	accountID = strings.TrimSpace(accountID)
	if !salesforceAccountIDRe.MatchString(accountID) {
		return domain.WSO2CloudSalesforceAccount{}, &apierror.ValidationError{Msg: "accountId must be a Salesforce Account Id (15 or 18 characters, starting with 001)"}
	}
	account, ok, err := s.salesforceAccount(ctx, accountID)
	if err != nil {
		return account, err
	}
	if !ok {
		return account, &apierror.NotFoundError{Msg: "Salesforce has no account with this id"}
	}
	return account, nil
}

// RequestSalesforceAccount reads, again, the Account a customer upgrade names, so the CSM backend can refuse to
// approve one whose subscription has lapsed since it was raised. Only a customer upgrade has one.
func (s *wso2CloudRequestService) RequestSalesforceAccount(ctx context.Context, id string) (domain.WSO2CloudSalesforceAccount, error) {
	if err := RequireInternalCaller(ctx, s.access, wso2CloudRequestForbiddenMsg); err != nil {
		return domain.WSO2CloudSalesforceAccount{}, err
	}
	r, err := s.customerUpgrade(ctx, id)
	if err != nil {
		return domain.WSO2CloudSalesforceAccount{}, err
	}
	account, ok, err := s.salesforceAccount(ctx, *r.SalesforceAccountID)
	if err != nil {
		return account, err
	}
	if !ok {
		return account, &apierror.NotFoundError{Msg: "Salesforce no longer has the account this request names"}
	}
	return account, nil
}

// LinkSalesforce records an approved customer upgrade's org in Salesforce: its Organization__c record is created or
// updated under the request's account, with the org's handle and region (Sales Entity's link, safe to repeat). The
// outcome is stored on the request and returned with it; a refusal or an unreachable Salesforce is a failed link with
// the reason, not an error, so it can be retried. A request already linked is returned as it is.
//
// handle is the org's handle as the caller has just read it from WSO2 Cloud: requests do not store it (the Directory
// API's terms). Blank means it could not be read, and the link is recorded as failed without calling Salesforce.
//
// A link whose answer never came (Salesforce too slow, or the caller gave up) is stored as failed: the link is safe to
// repeat, so a retry settles whether it reached Salesforce. A late failure never overwrites a recorded link.
func (s *wso2CloudRequestService) LinkSalesforce(ctx context.Context, id, handle string) (domain.WSO2CloudRequest, error) {
	by, err := s.requireCSMPortalBackend(ctx)
	if err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	ctx = repository.WithAuditActor(ctx, by)
	if err := rejectNUL("handle", &handle); err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	handle = strings.TrimSpace(handle)
	if utf8.RuneCountInString(handle) > maxWSO2CloudHandleLength {
		return domain.WSO2CloudRequest{}, &apierror.ValidationError{Msg: fmt.Sprintf("handle must be at most %d characters", maxWSO2CloudHandleLength)}
	}
	r, err := s.customerUpgrade(ctx, id)
	if err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	if r.Status != domain.WSO2CloudRequestApproved {
		return domain.WSO2CloudRequest{}, &apierror.ConflictError{Msg: "only an approved request is linked in Salesforce; this one is " + string(r.Status)}
	}
	if r.SalesforceLinkStatus != nil && *r.SalesforceLinkStatus == domain.WSO2CloudSalesforceLinked {
		return r, nil
	}
	sf, err := s.salesforceClient()
	if err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	status, reason := domain.WSO2CloudSalesforceLinked, (*string)(nil)
	if handle == "" {
		msg := wso2CloudNoHandleReason
		status, reason = domain.WSO2CloudSalesforceFailed, &msg
		slog.WarnContext(ctx, "wso2 cloud request: salesforce link skipped, no org handle", "requestId", r.ID)
	} else if budget, ok := linkTimeout(ctx); !ok {
		msg := wso2CloudNoTimeReason
		status, reason = domain.WSO2CloudSalesforceFailed, &msg
		slog.WarnContext(ctx, "wso2 cloud request: salesforce link skipped, no time left", "requestId", r.ID)
	} else {
		linkCtx, cancelLink := context.WithTimeout(ctx, budget)
		_, linkErr := sf.LinkOrganization(linkCtx, salesentity.LinkOrganizationInput{
			OrganizationID: strings.ToLower(r.TargetID),
			Handle:         handle,
			Region:         *r.Region,
			CustomerID:     *r.SalesforceAccountID,
			ProjectID:      derefString(r.SalesforceProjectID),
			AllowMove:      s.moveAllowed(linkCtx, sf, r),
		}, r.Number)
		cancelLink()
		if linkErr != nil {
			msg := salesforceLinkFailure(linkErr)
			status, reason = domain.WSO2CloudSalesforceFailed, &msg
			slog.WarnContext(ctx, "wso2 cloud request: salesforce link failed", "requestId", r.ID, "reason", msg)
		}
	}
	recordCtx, cancelRecord := context.WithTimeout(context.WithoutCancel(ctx), wso2CloudLinkRecordTime)
	defer cancelRecord()
	updated, err := s.repo.SetSalesforceLink(recordCtx, r.ID, status, reason)
	if err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	if updated == nil {
		// Linked meanwhile by another call (a late failure must not overwrite that), or no longer approved.
		current, err := s.customerUpgrade(recordCtx, id)
		if err != nil {
			return domain.WSO2CloudRequest{}, err
		}
		if current.SalesforceLinkStatus != nil && *current.SalesforceLinkStatus == domain.WSO2CloudSalesforceLinked {
			return current, nil
		}
		return domain.WSO2CloudRequest{}, &apierror.ConflictError{Msg: "this request is no longer an approved customer upgrade"}
	}
	if err := ctx.Err(); err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	return *updated, nil
}

// moveAllowed says whether the link may move the org's Salesforce record from the account it is under to the
// request's account. An org is created under a default account while the customer may pay through another, so a
// record under an account with no active subscription is moved. One under an account that has a subscription is
// not: that is more likely a wrong account id than a default account, and moving it would take the org from a
// paying customer, so the link is refused (ORG_OTHER_ACCOUNT) and a person decides. A read that fails moves nothing.
func (s *wso2CloudRequestService) moveAllowed(ctx context.Context, sf WSO2CloudSalesforce, r domain.WSO2CloudRequest) bool {
	org, found, err := sf.FindOrganization(ctx, r.TargetID)
	if err != nil {
		slog.WarnContext(ctx, "wso2 cloud request: could not read the org's salesforce record before linking", "requestId", r.ID, "err", err)
		return false
	}
	if !found || org.CustomerID == nil || salesentity.SalesforceIDEqual(*org.CustomerID, *r.SalesforceAccountID) {
		return false
	}
	opps, err := sf.ActiveOpportunities(ctx, *org.CustomerID, 1)
	if err != nil {
		slog.WarnContext(ctx, "wso2 cloud request: could not read the current account's subscription before linking", "requestId", r.ID, "err", err)
		return false
	}
	return len(opps) == 0
}

// linkTimeout is how long the link call may take: wso2CloudLinkTimeout, cut so wso2CloudLinkRecordTime of the
// request's deadline is left to store the outcome. false means no time is left for the call: it is skipped and the
// outcome recorded as a failed link, which can be retried.
func linkTimeout(ctx context.Context) (time.Duration, bool) {
	d := wso2CloudLinkTimeout
	if deadline, ok := ctx.Deadline(); ok {
		if left := time.Until(deadline) - wso2CloudLinkRecordTime; left < d {
			d = left
		}
	}
	return d, d > 0
}

// customerUpgrade reads a request that must be a customer upgrade.
func (s *wso2CloudRequestService) customerUpgrade(ctx context.Context, id string) (domain.WSO2CloudRequest, error) {
	if err := validateUUIDs("id", []string{id}); err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	r, err := s.repo.Get(ctx, id)
	if err != nil {
		return domain.WSO2CloudRequest{}, err
	}
	if r.UpgradeKind == nil || *r.UpgradeKind != domain.WSO2CloudUpgradeCustomer || r.SalesforceAccountID == nil || r.Region == nil {
		return domain.WSO2CloudRequest{}, &apierror.ValidationError{Msg: "only a customer upgrade has a Salesforce account"}
	}
	return r, nil
}

// salesforceLinkCodeRe is the shape of Sales Entity's refusal codes; anything else is not quoted.
var salesforceLinkCodeRe = regexp.MustCompile(`^[A-Z][A-Z_]{0,39}$`)

// salesforceLinkFailure is the reason a link failed, written for the person who will put it right.
func salesforceLinkFailure(err error) string {
	var refused *salesentity.LinkRefusedError
	var unavailable *apierror.ServiceUnavailableError
	var unauthorized *apierror.UnauthorizedError
	switch {
	case errors.As(err, &refused):
		switch refused.Code {
		case "ORG_OTHER_ACCOUNT":
			return "The organization's Salesforce record is under another account and was not moved: a record is moved only from an account known to have no active subscription. Check which account is right, move the record in Salesforce if needed, then retry."
		case "ACCOUNT_NOT_FOUND":
			return "Salesforce has no account with this request's account id."
		case "HANDLE_TAKEN":
			return "Another Salesforce organization record already has this handle."
		case "ORG_HAS_PROJECT":
			return "The organization's Salesforce record is already linked to another project. Check it in Salesforce, then retry."
		case "PROJECT_HAS_ORG":
			return "The chosen Salesforce project is already linked to another organization. Check it in Salesforce, then retry."
		case "PROJECT_OTHER_ACCOUNT", "PROJECT_NOT_FOUND":
			return "The chosen Salesforce project is not a project of this request's account. Check it in Salesforce, then retry."
		case "INVALID_INPUT":
			return "Salesforce refused the organization's details (its id, handle or region)."
		}
		if salesforceLinkCodeRe.MatchString(refused.Code) {
			return "Salesforce refused the link (" + refused.Code + ")."
		}
		return "Salesforce refused the link."
	case errors.As(err, &unauthorized):
		return "This service is not allowed to write to Salesforce. Ask for its access to be checked, then retry."
	case errors.Is(err, context.Canceled):
		return "The link was interrupted before Salesforce answered, so it may or may not have been made. Retry to make sure."
	case errors.As(err, &unavailable), errors.Is(err, context.DeadlineExceeded):
		return "Salesforce could not be reached. Retry later."
	default:
		return "The link could not be completed. Retry later."
	}
}
