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

package service

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
)

// wso2EmailDomain is WSO2's own corporate domain — mirrors
// apps/csm-portal/backend's own wso2EmailDomain constant (see that
// package's user_external_account.go).
const wso2EmailDomain = "@wso2.com"

// validateDateOnly rejects a wire value that is not a strict "YYYY-MM-DD" date. Used
// for fields (bestCaseFixEta, mostLikelyFixEta, worstCaseFixEta) whose contract with
// the integration service is a plain date string, not an RFC3339 datetime — unlike
// AutocloseHoldUntil, these arrive as *string already, so there is no JSON-time-based
// parse to lean on; the format must be checked explicitly before it is forwarded.
func validateDateOnly(field, value string) error {
	if _, err := time.Parse(dateOnlyLayout, value); err != nil {
		return &apierror.ValidationError{Msg: field + " must be a date in YYYY-MM-DD format"}
	}
	return nil
}

var validIncidentState = map[domain.IncidentState]bool{
	domain.IncidentStateNew:        true,
	domain.IncidentStateInProgress: true,
	domain.IncidentStateOnHold:     true,
	domain.IncidentStateResolved:   true,
	domain.IncidentStateClosed:     true,
	domain.IncidentStateCancelled:  true,
}

var validOutageType = map[domain.OutageType]bool{
	domain.OutageTypeOutage:      true,
	domain.OutageTypeDegradation: true,
	domain.OutageTypePlanned:     true,
}

var validChangeRequestState = map[domain.ChangeRequestState]bool{
	domain.ChangeRequestStateNew:              true,
	domain.ChangeRequestStateAssess:           true,
	domain.ChangeRequestStateAuthorize:        true,
	domain.ChangeRequestStateCustomerApproval: true,
	domain.ChangeRequestStateScheduled:        true,
	domain.ChangeRequestStateImplement:        true,
	domain.ChangeRequestStateReview:           true,
	domain.ChangeRequestStateCustomerReview:   true,
	domain.ChangeRequestStateRollback:         true,
	domain.ChangeRequestStateClosed:           true,
	domain.ChangeRequestStateCanceled:         true,
}

var validChangeRequestImpact = map[domain.ChangeRequestImpact]bool{
	domain.ChangeRequestImpactHigh:   true,
	domain.ChangeRequestImpactMedium: true,
	domain.ChangeRequestImpactLow:    true,
}

// validCallRequestStates is the set of accepted CallRequestStateType values.
var validCallRequestStates = map[domain.CallRequestStateType]struct{}{
	domain.CallRequestStatePendingOnCustomer: {},
	domain.CallRequestStatePendingOnWSO2:     {},
	domain.CallRequestStateScheduled:         {},
	domain.CallRequestStateCustomerRejected:  {},
	domain.CallRequestStateWSO2Rejected:      {},
	domain.CallRequestStateCanceled:          {},
	domain.CallRequestStateNotesPending:      {},
	domain.CallRequestStateConcluded:         {},
}

// isCanonicalUUID reports whether s matches the xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx format.
func isCanonicalUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	if s[8] != '-' || s[13] != '-' || s[18] != '-' || s[23] != '-' {
		return false
	}
	return isHex(s[0:8]) && isHex(s[9:13]) && isHex(s[14:18]) && isHex(s[19:23]) && isHex(s[24:36])
}

// caseStateDisplayLabel maps domain.CaseState to ServiceNow's own display
// label for that state — the exact inverse of snCaseLikeStateLabels' own
// lowercase-label-to-enum direction (case_state_enum's REOPENED quirk
// aside, which has no bearing here: this only needs the forward, always
// -unambiguous direction). Used by publishStatusChangedEvent so
// caseService.UpdateCase's own case.status_changed notifications read
// consistently with case.created — a consumer must not be able to tell
// which code path produced a given notification from its wording alone.
var caseStateDisplayLabel = map[domain.CaseState]string{
	domain.CaseStateOpen:             "Open",
	domain.CaseStateWorkInProgress:   "Work In Progress",
	domain.CaseStateWaitingOnWSO2:    "Waiting on WSO2",
	domain.CaseStateAwaitingInfo:     "Awaiting Info",
	domain.CaseStateReopened:         "Reopened",
	domain.CaseStateSolutionProposed: "Solution Proposed",
	domain.CaseStateClosed:           "Closed",
}

// caseProductName returns cv's deployed product's display name (e.g. "WSO2
// API Manager"), "" when the case has no deployed product. Shared by every
// publisher that needs it for a case.* payload's Product field (Google
// Chat space routing key and, for case.created, also a display line — see
// events.CaseCreatedPayload.Product's own doc comment).
func caseProductName(cv domain.CaseView) string {
	if cv.DeployedProductDetails != nil && cv.DeployedProductDetails.Product != nil {
		return cv.DeployedProductDetails.Product.Name
	}
	return ""
}

// vulnerabilityPriorityToSeverityID maps the domain VulnerabilityPriority string to the
// ServiceNow integer severity ID used by the Choreo API.
var vulnerabilityPriorityToSeverityID = map[domain.VulnerabilityPriority]int{
	domain.VulnerabilityPriorityInfo:     0,
	domain.VulnerabilityPriorityLow:      1,
	domain.VulnerabilityPriorityMedium:   2,
	domain.VulnerabilityPriorityHigh:     3,
	domain.VulnerabilityPriorityCritical: 4,
	domain.VulnerabilityPriorityUnknown:  5,
}

// validateProjectSearchFilters rejects unknown closureStatus/sortBy/sortOrder
// values and malformed end-date filters before they reach ServiceNow.
func validateProjectSearchFilters(req domain.SearchProjectsRequest) error {
	if req.ClosureStatus != "" {
		if _, ok := validClosureStatuses[req.ClosureStatus]; !ok {
			return apierror.InvalidValue("closureStatus", req.ClosureStatus, "closure state", closureStatusNames)
		}
	}
	if req.SortBy != "" {
		if _, ok := validProjectSortFields[req.SortBy]; !ok {
			return apierror.InvalidValue("sortBy", req.SortBy, "sort field", projectSortFieldNames)
		}
	}
	if _, ok := validSortOrders[req.SortOrder]; !ok {
		return apierror.InvalidValue("sortOrder", req.SortOrder, "sort order", []string{"asc", "desc"})
	}
	if req.EndDateFrom != "" {
		if _, err := time.Parse(dateOnlyLayout, req.EndDateFrom); err != nil {
			return apierror.InvalidValue("endDateFrom", req.EndDateFrom, "date", []string{"yyyy-MM-dd"})
		}
	}
	if req.EndDateTo != "" {
		if _, err := time.Parse(dateOnlyLayout, req.EndDateTo); err != nil {
			return apierror.InvalidValue("endDateTo", req.EndDateTo, "date", []string{"yyyy-MM-dd"})
		}
	}
	for _, s := range req.ExcludeClosureStates {
		if _, ok := validClosureStatuses[s]; !ok {
			return apierror.InvalidValue("excludeClosureStates", s, "closure state", closureStatusNames)
		}
	}
	for _, s := range req.ClosureStates {
		if _, ok := validClosureStatuses[s]; !ok {
			return apierror.InvalidValue("closureStates", s, "closure state", closureStatusNames)
		}
	}
	for _, r := range projectDateRanges(req) {
		if err := validateProjectDateRange(r.name, r.from, r.to); err != nil {
			return err
		}
	}
	for _, t := range req.ExcludeSubscriptionTypes {
		if _, ok := validSubscriptionTypes[t]; !ok {
			return apierror.InvalidValue("excludeSubscriptionTypes", string(t), "subscription type", subscriptionTypeNames())
		}
	}
	for _, k := range req.ExcludeProjectKeys {
		// Unlike ExcludeClosureStates/ExcludeSubscriptionTypes, project keys
		// have no fixed enum to validate against — only reject the input
		// shapes that could never be a real key and would otherwise silently
		// match nothing: empty (or, if a project's own Key were ever empty,
		// match every such project), and leading/trailing whitespace (the
		// exclusion check below matches the raw value exactly against a
		// project's own Key, so " APEXIA " would never match the real
		// "APEXIA" -- silently leaving that project eligible instead of
		// excluded, exactly the misconfiguration this endpoint exists to
		// prevent). Rejecting loudly here, rather than trimming and
		// accepting it, surfaces a bad CSM_ANNOUNCEMENT_EXCLUDED_PROJECT_KEYS
		// entry at request time instead of as a silent no-op exclusion.
		if strings.TrimSpace(k) == "" {
			return &apierror.ValidationError{Msg: "excludeProjectKeys must not contain empty values"}
		}
		if k != strings.TrimSpace(k) {
			return &apierror.ValidationError{Msg: "excludeProjectKeys must not contain leading or trailing whitespace: " + strconv.Quote(k)}
		}
	}
	// Same shapes rejected as ExcludeProjectKeys, for the same reason: an
	// empty or padded id could never equal a real Salesforce id, so it would
	// silently match nothing instead of failing loudly.
	for _, id := range req.SfIDs {
		if strings.TrimSpace(id) == "" {
			return &apierror.ValidationError{Msg: "sfIds must not contain empty values"}
		}
		if id != strings.TrimSpace(id) {
			return &apierror.ValidationError{Msg: "sfIds must not contain leading or trailing whitespace: " + strconv.Quote(id)}
		}
	}
	// A blank region would match no account, silently returning nothing. A
	// NUL cannot be bound as PostgreSQL text, so it is refused here rather
	// than failing in the repository.
	for _, r := range req.Regions {
		if strings.TrimSpace(r) == "" {
			return &apierror.ValidationError{Msg: "regions must not contain empty values"}
		}
		if strings.ContainsRune(r, 0) {
			return &apierror.ValidationError{Msg: "regions must not contain NUL characters"}
		}
	}
	if err := validateProjectConsumptionFilters(req); err != nil {
		return err
	}
	if err := validateProjectDeploymentFilters(req); err != nil {
		return err
	}
	// The repository binds these as uuid[], so a non-UUID would be a 500.
	if err := validateUUIDs("onboardingOwnerIds", req.OnboardingOwnerIDs); err != nil {
		return err
	}
	if err := validateUUIDs("onboardingOwnerTeamIds", req.OnboardingOwnerTeamIDs); err != nil {
		return err
	}
	for _, e := range req.OnboardingOwnerEmails {
		if strings.TrimSpace(e) == "" {
			return &apierror.ValidationError{Msg: "onboardingOwnerEmails must not contain empty values"}
		}
		if strings.ContainsRune(e, 0) {
			return &apierror.ValidationError{Msg: "onboardingOwnerEmails must not contain NUL characters"}
		}
	}
	return nil
}

// maxProjectDeploymentFilterValues bounds each product / version / deployment type
// list of a project search: a longer one is a mistake, and every value is bound.
const maxProjectDeploymentFilterValues = 100

// validateProjectDeploymentFilters checks the product, product version and
// deployment type filters of a project search. The ids are bound as uuid[], so a
// non-UUID would be a 500; a deployment type must be a known one (the match is
// case-insensitive), or it would silently match nothing.
func validateProjectDeploymentFilters(req domain.SearchProjectsRequest) error {
	for field, values := range map[string][]string{
		"productIds":        req.ProductIDs,
		"productVersionIds": req.ProductVersionIDs,
		"deploymentTypes":   req.DeploymentTypes,
	} {
		if len(values) > maxProjectDeploymentFilterValues {
			return &apierror.ValidationError{Msg: fmt.Sprintf("%s must not contain more than %d values", field, maxProjectDeploymentFilterValues)}
		}
	}
	if err := validateUUIDs("productIds", req.ProductIDs); err != nil {
		return err
	}
	if err := validateUUIDs("productVersionIds", req.ProductVersionIDs); err != nil {
		return err
	}
	for _, t := range req.DeploymentTypes {
		if _, ok := validDeploymentTypes[domain.DeploymentType(strings.ToLower(strings.TrimSpace(t)))]; !ok {
			return &apierror.ValidationError{Msg: fmt.Sprintf("deploymentTypes contains an unknown type %q", t)}
		}
	}
	return nil
}

// validateCreateIncidentRequest is the request validation for incident creation.
func validateCreateIncidentRequest(req domain.CreateIncidentRequest) error {
	// Reject before the insert: a value too long for this service's own
	// environment column (VARCHAR(40)) must fail with a clear message.
	if req.Environment != nil && len([]rune(*req.Environment)) > 40 {
		return &apierror.ValidationError{
			Msg: "environment must not exceed 40 characters",
		}
	}
	if req.Subject == "" {
		return &apierror.ValidationError{Msg: "subject is required"}
	}
	if req.CallerID == "" {
		return &apierror.ValidationError{Msg: "callerId is required"}
	}
	if req.Category == "" {
		return &apierror.ValidationError{Msg: "category is required"}
	}
	if req.ServiceID == "" {
		return &apierror.ValidationError{Msg: "serviceId is required"}
	}
	if req.Impact == "" {
		return &apierror.ValidationError{Msg: "impact is required"}
	}
	if req.Urgency == "" {
		return &apierror.ValidationError{Msg: "urgency is required"}
	}
	if !validIncidentCategory[req.Category] {
		return &apierror.ValidationError{Msg: "invalid category: " + string(req.Category)}
	}
	if req.Subcategory != nil && !validIncidentSubcategory[*req.Subcategory] {
		return &apierror.ValidationError{Msg: "invalid subcategory: " + string(*req.Subcategory)}
	}
	if req.ContactType != nil && !validIncidentContactType[*req.ContactType] {
		return &apierror.ValidationError{Msg: "invalid contactType: " + string(*req.ContactType)}
	}
	if !validIncidentImpact[req.Impact] {
		return &apierror.ValidationError{Msg: "invalid impact: " + string(req.Impact)}
	}
	if !validIncidentUrgency[req.Urgency] {
		return &apierror.ValidationError{Msg: "invalid urgency: " + string(req.Urgency)}
	}

	uuidFields := map[string]string{
		"callerId":  req.CallerID,
		"serviceId": req.ServiceID,
	}
	for field, val := range uuidFields {
		if err := validateUUIDs(field, []string{val}); err != nil {
			return err
		}
	}
	optionalUUIDs := map[string]*string{
		"serviceOfferingId":   req.ServiceOfferingID,
		"configurationItemId": req.ConfigurationItemID,
		// assignmentGroupId is not here: resolveAssignmentGroup validates it
		// (a blank value counts as not sent) and replaces it with its decision.
		"assignedEngineerId": req.AssignedEngineerID,
		"parentId":           req.ParentID,
		"parentIncidentId":   req.ParentIncidentID,
		"changeRequestId":    req.ChangeRequestID,
		"problemId":          req.ProblemID,
		"causedById":         req.CausedByID,
	}
	for field, val := range optionalUUIDs {
		if val != nil {
			if err := validateUUIDs(field, []string{*val}); err != nil {
				return err
			}
		}
	}
	return nil
}

var validVulnerabilityPriorities = map[domain.VulnerabilityPriority]struct{}{
	domain.VulnerabilityPriorityInfo:     {},
	domain.VulnerabilityPriorityLow:      {},
	domain.VulnerabilityPriorityMedium:   {},
	domain.VulnerabilityPriorityHigh:     {},
	domain.VulnerabilityPriorityCritical: {},
	domain.VulnerabilityPriorityUnknown:  {},
}

var validProblemState = map[domain.ProblemState]bool{
	domain.ProblemStateNew:               true,
	domain.ProblemStateAssess:            true,
	domain.ProblemStateRootCauseAnalysis: true,
	domain.ProblemStateFixInProgress:     true,
	domain.ProblemStateResolved:          true,
	domain.ProblemStateClosed:            true,
}

var validOutageCommunicationChannel = map[domain.OutageCommunicationChannel]bool{
	domain.OutageCommunicationChannelExternal:   true,
	domain.OutageCommunicationChannelInternal:   true,
	domain.OutageCommunicationChannelAdditional: true,
}

// validDeploymentTypes is the set of known DeploymentType enum values.
var validDeploymentTypes = map[domain.DeploymentType]struct{}{
	domain.DeploymentTypePrimaryProduction: {},
	domain.DeploymentTypeStaging:           {},
	domain.DeploymentTypeQA:                {},
	domain.DeploymentTypeStress:            {},
	domain.DeploymentTypeUAT:               {},
	domain.DeploymentTypeDevelopment:       {},
}

func strPtr(s string) *string { return &s }

// caseTeamName returns cv's account's CRE team display name (e.g. "Team
// Nova"), "" when the case has no account or the account has no CRE team.
// Shared by every publisher that needs it for a case.* payload's Team
// field — see events.CaseCreatedPayload.Team's own doc comment.
//
// Reads cv.AccountDetails.CreTeam, which GetCaseByID already resolves from
// the case's own embedded account object (see snCaseAccount's doc comment)
// — no extra lookup needed, unlike a fresh GET /accounts/{id} call. As of
// this field's introduction, that embedded object's creTeam/sreTeam are
// documented ("not yet available in the backing service") as not
// guaranteed to be populated by the ServiceNow integration yet, even
// though the standalone accounts endpoint does return them — this helper
// simply passes through whatever GetCaseByID resolved, so Team may come
// back empty in practice until that catches up. If it does, the fix is on
// the backing service, not here.
func caseTeamName(cv domain.CaseView) string {
	if cv.AccountDetails != nil && cv.AccountDetails.CreTeam != nil {
		return cv.AccountDetails.CreTeam.Name
	}
	return ""
}

// watchListEmails extracts the non-empty emails from a case's watch list —
// Recipients for every case.* event this file publishes is the case's
// WatchList emails only (an explicit, deliberate decision — this service
// has no other notion of who should be emailed for a case; see
// publishCaseCreated's own doc comment).
func watchListUserEmails(watchList []domain.WatchListUser) []string {
	recipients := make([]string, 0, len(watchList))
	for _, w := range watchList {
		if w.Email != "" {
			recipients = append(recipients, w.Email)
		}
	}
	return recipients
}

// resolveAnnouncementContacts is the project contacts an announcement is
// addressed to, shared by case.created and every later event so they never
// disagree. A general announcement goes to the project's PORTAL_USER contacts.
// A security announcement goes to its SECURITY_CONTACT holders, or, when the
// project has no security contact, to its PORTAL_USER contacts instead.
//
// "No security contact" is decided by the database's own predicate
// (project_has_security_contact, the one the visibility policy uses), not by
// whether any security contact has an emailable state: a security contact whose
// state is unset counts as one there, so portal users are still denied the
// announcement and must not be emailed it. emails is ProjectContactEmailsByRole;
// hasSecurityContact is CaseRepository.ProjectHasSecurityContact. If that read
// fails the project is assumed to have one (no fallback), so an error never
// widens the audience.
func resolveAnnouncementContacts(
	ctx context.Context,
	emails func(context.Context, string, string) ([]string, error),
	hasSecurityContact func(context.Context, string) (bool, error),
	projectID string,
	security bool,
) ([]string, error) {
	if security {
		securityContacts, err := emails(ctx, projectID, "SECURITY_CONTACT")
		if err != nil || len(securityContacts) > 0 {
			return securityContacts, err
		}
		has, err := hasSecurityContact(ctx, projectID)
		if err != nil {
			slog.ErrorContext(ctx, "announcement recipients: checking for a security contact failed, not falling back to portal users", "projectId", projectID, "error", err)
			return nil, nil
		}
		if has {
			return nil, nil
		}
	}
	return emails(ctx, projectID, "PORTAL_USER")
}

// isAnnouncementCase reports whether cv is an announcement.
func isAnnouncementCase(cv domain.CaseView) bool {
	return cv.Type != nil && *cv.Type == "announcement"
}

// announcementAudience is the watch list an announcement's events are
// addressed through: the project contacts holding its role (roleContacts,
// from ProjectContactEmailsByRole), each a project contact, plus the locked
// stakeholder rows of current. An announcement has no watch list of its own:
// every other row on current (its author, anyone added by a watch-list edit)
// is ignored, so the audience of every case.* event about it, case.created
// included, is the role contacts and the account's default watchers.
func announcementAudience(current []domain.WatchListUser, roleContacts []string) []domain.WatchListUser {
	out := make([]domain.WatchListUser, 0, len(roleContacts)+len(current))
	for _, w := range current {
		if w.Locked {
			out = append(out, w)
		}
	}
	for _, e := range roleContacts {
		out = append(out, domain.WatchListUser{Email: e, IsProjectContact: true})
	}
	return out
}

// caseRecipients is who a case.* event about cv emails: its watch list and its
// account's default watchers, narrowed by onlyStaffIfInternal. For an
// announcement cv.WatchList must already be its announcementAudience (the
// pre-send step that sets it for the event publishers does that), so the same
// function serves every case type.
func caseRecipients(cv domain.CaseView, defaultWatchers []string) []string {
	return onlyStaffIfInternal(cv, mergeUnique(watchListUserEmails(cv.WatchList), defaultWatchers))
}

// caseCustomerRecipients is the part of recipients who are sent the
// customer-portal link: the case's watchers who are REGISTERED, INVITED or RE-INVITED contacts of its
// project (WatchListUser.IsProjectContact), whatever their user type, so an
// internal user added as a contact is treated as a customer. A default watcher
// is never one, even when also a contact, and a locked stakeholder row is a
// default watcher by definition. Nor is the case's assigned engineer, even when
// also a contact (see withAssignedEngineer). Everyone else in recipients is sent the
// CSM-portal link. Never nil, so an empty answer reads "nobody is a contact"
// on the wire, not "not classified".
func caseCustomerRecipients(cv domain.CaseView, defaultWatchers, recipients []string) []string {
	if cv.IsInternal {
		// The customer portal hides an internal case, staff sessions included,
		// so a customer link could not open it: everyone gets the CSM link.
		return []string{}
	}
	return customerRecipientsAmong(contactEmails(cv.WatchList), withAssignedEngineer(cv, defaultWatchers), recipients)
}

// withAssignedEngineer is emails plus the case's assigned engineer's address, for
// customerRecipientsAmong's list of people who are never sent the customer link.
// A staff member who is both the engineer on a case and a contact of its project
// (an internal user acting as a customer) is sent the CSM link: the case's work
// notes exist only there. Nothing changes for a case whose engineer is not a
// contact, which is every case of a customer project. emails is not modified.
func withAssignedEngineer(cv domain.CaseView, emails []string) []string {
	if cv.AssignedEngineer == nil || strings.TrimSpace(cv.AssignedEngineer.Email) == "" {
		return emails
	}
	return append(slices.Clone(emails), cv.AssignedEngineer.Email)
}

// contactEmails is the emails of the watchers who are REGISTERED, INVITED or RE-INVITED project
// contacts and not locked stakeholders.
func contactEmails(watchList []domain.WatchListUser) []string {
	out := make([]string, 0, len(watchList))
	for _, w := range watchList {
		if w.IsProjectContact && !w.Locked && w.Email != "" {
			out = append(out, w.Email)
		}
	}
	return out
}

// customerRecipientsAmong keeps the recipients (in their own spelling) that
// are in contacts and not in defaultWatchers, comparing emails without regard
// to case.
func customerRecipientsAmong(contacts, defaultWatchers, recipients []string) []string {
	isContact := make(map[string]struct{}, len(contacts))
	for _, e := range contacts {
		isContact[strings.ToLower(e)] = struct{}{}
	}
	for _, e := range defaultWatchers {
		delete(isContact, strings.ToLower(e))
	}
	out := make([]string, 0, len(recipients))
	for _, r := range recipients {
		if _, ok := isContact[strings.ToLower(r)]; ok {
			out = append(out, r)
		}
	}
	return out
}

// recipientUserIDs maps each recipient's email (lowercased) to the user id of
// the watch-list entry with that email (stakeholders are on it, locked), for
// the consumer's send log. A recipient with no watch-list entry, such as the
// onboarding owner or an announcement's project-contact recipient, is left
// out.
func recipientUserIDs(cv domain.CaseView, recipients []string) map[string]string {
	wanted := make(map[string]struct{}, len(recipients))
	for _, r := range recipients {
		wanted[strings.ToLower(r)] = struct{}{}
	}
	ids := make(map[string]string, len(recipients))
	for _, w := range cv.WatchList {
		email := strings.ToLower(w.Email)
		if _, ok := wanted[email]; ok && w.ID != "" {
			ids[email] = w.ID
		}
	}
	return ids
}

// onlyStaffIfInternal keeps only the wso2.com addresses in recipients when cv
// is internal, which customers never see, as for a work note (filterWso2Emails).
// Applied to the complete list: a default watcher is not necessarily staff.
func onlyStaffIfInternal(cv domain.CaseView, recipients []string) []string {
	if cv.IsInternal {
		return filterWso2Emails(recipients)
	}
	return recipients
}

// vulnerabilityPriorityDisplayLabel is the Title Case rendering ServiceNow's
// own choice list sends for each severity (e.g. "Critical", not "CRITICAL" or
// "critical") -- the frontend renders a severity option's label completely
// verbatim with no capitalization of its own (ProductVulnerabilitiesFilters.tsx),
// so defaultVulnerabilityMetaSeverities must match ServiceNow's real casing
// exactly, not the Postgres data source's own ALL-CAPS enum labels.
var vulnerabilityPriorityDisplayLabel = map[domain.VulnerabilityPriority]string{
	domain.VulnerabilityPriorityInfo:     "Info",
	domain.VulnerabilityPriorityLow:      "Low",
	domain.VulnerabilityPriorityMedium:   "Medium",
	domain.VulnerabilityPriorityHigh:     "High",
	domain.VulnerabilityPriorityCritical: "Critical",
	domain.VulnerabilityPriorityUnknown:  "Unknown",
}

// validateProductUpdates rejects an update-history array containing a negative
// updateLevel or a malformed date before it is ever forwarded to the backing data
// source. It stops at (and reports) the first invalid entry rather than partially
// processing the array. A nil or empty Updates is valid (nothing to check).
func validateProductUpdates(updates []domain.ProductUpdateEntry) error {
	for i, u := range updates {
		if u.UpdateLevel < 0 {
			return &apierror.ValidationError{Msg: fmt.Sprintf("updates[%d].updateLevel must not be negative", i)}
		}
		if err := validateDateOnly(fmt.Sprintf("updates[%d].date", i), u.Date); err != nil {
			return err
		}
	}
	return nil
}

// validateHandOffRequest checks a handoff request's shape; both data
// sources apply it before doing anything.
func validateHandOffRequest(req domain.HandOffIncidentToSpecialistRequest) error {
	if err := validateUUIDs("id", []string{req.IncidentID}); err != nil {
		return err
	}
	if req.ReasonCode == "" {
		return &apierror.ValidationError{Msg: "reasonCode is required"}
	}
	if !validIncidentSpecialistHandoffReasonCode[req.ReasonCode] {
		return &apierror.ValidationError{Msg: "invalid reasonCode: " + string(req.ReasonCode)}
	}
	return nil
}

// validateExclusiveIDFilters mirrors the Ballerina reference's shared
// validateIdFilterMutualExclusivity: at most one of projectIDs, deploymentIDs,
// and deployedProductIDs may be non-empty.
func validateExclusiveIDFilters(projectIDs, deploymentIDs, deployedProductIDs []string) error {
	filled := 0
	if len(projectIDs) > 0 {
		filled++
	}
	if len(deploymentIDs) > 0 {
		filled++
	}
	if len(deployedProductIDs) > 0 {
		filled++
	}
	if filled > 1 {
		return &apierror.ValidationError{Msg: "only one of projectIds, deploymentIds, or deployedProductIds can be provided at a time"}
	}
	return nil
}

var validUserSortOrder = map[domain.UserSortOrder]bool{
	domain.UserSortOrderAsc:  true,
	domain.UserSortOrderDesc: true,
}

var validUserSortField = map[domain.UserSortField]bool{
	domain.UserSortFieldName:      true,
	domain.UserSortFieldCreatedOn: true,
	domain.UserSortFieldUpdatedOn: true,
}

// validProblemAggregateField is the allow-list for
// AggregateProblemsRequest.GroupBy, matching openapi.yaml's
// AggregateProblemsRequest.groupBy enum exactly.
var validProblemAggregateField = map[string]bool{
	"state":           true,
	"assignmentGroup": true,
}

var validOutageStatus = map[domain.OutageStatus]bool{
	domain.OutageStatusInProgress: true,
	domain.OutageStatusResolved:   true,
}

var validOutageSortOrder = map[domain.OutageSortOrder]bool{
	domain.OutageSortOrderAsc:  true,
	domain.OutageSortOrderDesc: true,
}

var validOutageSortField = map[domain.OutageSortField]bool{
	domain.OutageSortFieldBegin:     true,
	domain.OutageSortFieldEnd:       true,
	domain.OutageSortFieldNumber:    true,
	domain.OutageSortFieldCreatedOn: true,
	domain.OutageSortFieldUpdatedOn: true,
}

var validIncidentUrgency = map[domain.IncidentUrgency]bool{
	domain.IncidentUrgencyHigh:   true,
	domain.IncidentUrgencyMedium: true,
	domain.IncidentUrgencyLow:    true,
}

// validIncidentTaskAggregateField is the allow-list for
// AggregateIncidentTasksRequest.GroupBy, matching openapi.yaml's
// AggregateIncidentTasksRequest.groupBy enum exactly.
var validIncidentTaskAggregateField = map[string]bool{
	"state":           true,
	"assignmentGroup": true,
}

var validIncidentSubcategory = map[domain.IncidentSubcategory]bool{
	domain.IncidentSubcategoryDHCP:                  true,
	domain.IncidentSubcategoryOracle:                true,
	domain.IncidentSubcategoryCPU:                   true,
	domain.IncidentSubcategoryKeyboard:              true,
	domain.IncidentSubcategoryDOSDDOS:               true,
	domain.IncidentSubcategoryPrivilegeEscalations:  true,
	domain.IncidentSubcategoryThreatIntelligence:    true,
	domain.IncidentSubcategoryScansAndProbes:        true,
	domain.IncidentSubcategoryApplicationSecurity:   true,
	domain.IncidentSubcategoryConfigChangeRequest:   true,
	domain.IncidentSubcategoryIPAddress:             true,
	domain.IncidentSubcategoryFullOutage:            true,
	domain.IncidentSubcategorySQLServer:             true,
	domain.IncidentSubcategorySlowness:              true,
	domain.IncidentSubcategoryMemory:                true,
	domain.IncidentSubcategoryMouse:                 true,
	domain.IncidentSubcategoryPrivacy:               true,
	domain.IncidentSubcategoryDataBreach:            true,
	domain.IncidentSubcategorySystemCompromises:     true,
	domain.IncidentSubcategoryDNS:                   true,
	domain.IncidentSubcategoryOS:                    true,
	domain.IncidentSubcategoryDisk:                  true,
	domain.IncidentSubcategoryVPN:                   true,
	domain.IncidentSubcategoryMalware:               true,
	domain.IncidentSubcategoryVulnerability:         true,
	domain.IncidentSubcategoryUnauthorizedAccess:    true,
	domain.IncidentSubcategoryIdentityProtection:    true,
	domain.IncidentSubcategoryPhishing:              true,
	domain.IncidentSubcategoryImproperConfiguration: true,
	domain.IncidentSubcategoryInformationRequest:    true,
	domain.IncidentSubcategoryDB2:                   true,
	domain.IncidentSubcategoryPartialOutage:         true,
	domain.IncidentSubcategoryEmail:                 true,
	domain.IncidentSubcategoryMonitor:               true,
	domain.IncidentSubcategoryWireless:              true,
}

var validIncidentPriority = map[domain.IncidentPriority]bool{
	domain.IncidentPriorityCritical: true,
	domain.IncidentPriorityHigh:     true,
	domain.IncidentPriorityModerate: true,
	domain.IncidentPriorityLow:      true,
	domain.IncidentPriorityPlanning: true,
}

var validIncidentImpact = map[domain.IncidentImpact]bool{
	domain.IncidentImpactHigh:   true,
	domain.IncidentImpactMedium: true,
	domain.IncidentImpactLow:    true,
}

var validIncidentContactType = map[domain.IncidentContactType]bool{
	domain.IncidentContactTypeSelfService:   true,
	domain.IncidentContactTypeEmail:         true,
	domain.IncidentContactTypeWalkIn:        true,
	domain.IncidentContactTypeAzure:         true,
	domain.IncidentContactTypeEmailInternal: true,
	domain.IncidentContactTypeSite247:       true,
	domain.IncidentContactTypeDirect:        true,
	domain.IncidentContactTypePhone:         true,
	domain.IncidentContactTypeSentinel:      true,
	domain.IncidentContactTypeVirtualAgent:  true,
	domain.IncidentContactTypeChat:          true,
	domain.IncidentContactTypeEmailExternal: true,
}

var validIncidentCategory = map[domain.IncidentCategory]bool{
	domain.IncidentCategoryInquiry:             true,
	domain.IncidentCategoryServiceInterruption: true,
	domain.IncidentCategorySecurity:            true,
}

// validIncidentAggregateField is the allow-list for
// AggregateIncidentsRequest.GroupBy, matching openapi.yaml's
// AggregateIncidentsRequest.groupBy enum exactly.
var validIncidentAggregateField = map[string]bool{
	"state":           true,
	"assignmentGroup": true,
	"businessService": true,
}

var validGlobalSearchTables = map[string]bool{"projects": true, "cases": true}

var validGlobalSearchSortOrder = map[string]bool{"asc": true, "desc": true}

// validConversationUpdateState is the full transition allow-list PATCH
// /conversations/{id} enforces — every state a conversation can be moved to,
// not just the two the search endpoint allows filtering by.
var validConversationUpdateState = map[domain.ConversationState]bool{
	domain.ConversationStateActive:    true,
	domain.ConversationStateResolved:  true,
	domain.ConversationStateConverted: true,
	domain.ConversationStateAbandoned: true,
	domain.ConversationStateClosed:    true,
}

var validChangeRequestSortOrder = map[domain.ChangeRequestSortOrder]bool{
	domain.ChangeRequestSortOrderAsc:  true,
	domain.ChangeRequestSortOrderDesc: true,
}

var validChangeRequestSortField = map[domain.ChangeRequestSortField]bool{
	domain.ChangeRequestSortFieldCreatedOn: true,
	domain.ChangeRequestSortFieldUpdatedOn: true,
}

// validCaseGithubIssueReasons is the set of accepted CaseGithubIssueReason values.
var validCaseGithubIssueReasons = map[domain.CaseGithubIssueReason]struct{}{
	domain.CaseGithubIssueReasonDefault:   {},
	domain.CaseGithubIssueReasonMigration: {},
	domain.CaseGithubIssueReasonRDTicket:  {},
}

// validCallRequestSortOrder is the set of accepted CallRequestSortOrder values.
var validCallRequestSortOrder = map[domain.CallRequestSortOrder]bool{
	domain.CallRequestSortOrderAsc:  true,
	domain.CallRequestSortOrderDesc: true,
}

// validCallRequestSortField is the set of accepted CallRequestSortField values.
var validCallRequestSortField = map[domain.CallRequestSortField]bool{
	domain.CallRequestSortFieldCreatedOn:    true,
	domain.CallRequestSortFieldUpdatedOn:    true,
	domain.CallRequestSortFieldScheduleTime: true,
}

// uuidToSysid converts a canonical UUID string (xxxxxxxx-xxxx-xxxx-xxxx-xxxxxxxxxxxx)
// to a 32-character ServiceNow sysid by stripping the hyphens.
// Returns the input unchanged if it is not a canonical UUID.
func uuidToSysid(uuid string) string {
	if !isCanonicalUUID(uuid) {
		return uuid
	}
	return uuid[0:8] + uuid[9:13] + uuid[14:18] + uuid[19:23] + uuid[24:36]
}

// sysidToUUID converts a 32-character ServiceNow sysid to a standard UUID by
// inserting hyphens at the canonical 8-4-4-4-12 positions.
// Returns the input unchanged if it is not exactly 32 hex characters.
func sysidToUUID(sysid string) string {
	if len(sysid) != 32 || !isHex(sysid) {
		return sysid
	}
	return sysid[0:8] + "-" + sysid[8:12] + "-" + sysid[12:16] + "-" + sysid[16:20] + "-" + sysid[20:32]
}

// translateSLACondition converts one sla_policy condition column's raw text,
// exactly as the external sync job that populates sla_policy/sla writes it
// (sys_ids, "u_"-prefixed field names, numeric state/priority codes, the
// "EQ" end-of-query terminator, "^NQ"/"^OR"/"^" grouping), into the neutral
// predicate text internal/slacondition parses -- field=value joined by "^"/
// "^OR"/"^NQ", using this engine's own CaseFacts vocabulary (state/priority
// labels, case_type/product/project_type names) rather than raw codes.
//
// This is the one place in this codebase that knows both vocabularies at
// once; internal/slacondition itself stays generic, with no idea any of this
// translation ever happened (see that package's own doc comment). Only this
// adapter -- not slacondition, not the resolver, not the published contract
// -- names the previous system or its field/value conventions.
//
// Translation runs at evaluation time, on every read, rather than being a
// one-time data migration: sla_policy is written on a recurring schedule by
// the external sync job, which maps its own start/stop/pause/resume/cancel
// condition text verbatim on every delta sync and full backfill -- a
// one-off rewrite of the stored text would be silently reverted the next
// time that job runs. Evaluating the raw text fresh, every time, is what
// survives that.
//
// idempotent: a value this function doesn't recognize (not a known sys_id,
// not a known numeric code) is left exactly as it was, so running this twice
// never over-translates; a row that happens to already carry
// human-readable text (e.g. hand-authored, or touched by one of the earlier,
// now purely cosmetic, one-time cleanup migrations) translates to the exact
// same neutral text unchanged, since every value this function would
// otherwise rewrite is matched by its *raw* (sys_id/numeric) form only.
func translateSLACondition(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	tokens := strings.Split(raw, "^")
	out := make([]string, 0, len(tokens))
	for _, tok := range tokens {
		prefix := ""
		rest := tok
		switch {
		case strings.HasPrefix(tok, "NQ"):
			prefix, rest = "NQ", tok[2:]
		case strings.HasPrefix(tok, "OR"):
			prefix, rest = "OR", tok[2:]
		}
		rest = strings.TrimSpace(rest)
		if rest == "" || rest == "EQ" {
			// The empty string is a stray separator; "EQ" is the external
			// sync job's own end-of-query terminator, confirmed to appear
			// exactly once, at the very end of every condition string it
			// writes -- a no-op token this grammar has no use for.
			continue
		}
		// translateSLAClauseToken never needs to omit a token entirely any
		// more -- a clause that becomes vacuously true after translation is
		// represented as the literal "TRUE" (internal/slacondition's own
		// OpTrue), never dropped, so this token's own "^OR"/"^NQ" prefix is
		// always preserved exactly as parsed. Omitting a token here instead
		// would be WRONG outside a plain AND run: inside an OR run it can
		// turn an always-true disjunct into a missing one that changes the
		// result, and as a whole "^NQ" group it loses an always-true
		// alternative entirely -- see OpTrue's own doc comment.
		out = append(out, prefix+translateSLAClauseToken(rest))
	}
	return strings.Join(out, "^")
}

// snProblemStateKeyMap maps domain ProblemState enums to ServiceNow's raw
// problem_state numeric keys. Mirrors the SN Script Include's own
// _PROBLEM_STATE_LABELS map -- note 105 does not exist in ServiceNow's own
// numbering (a real gap, not an omission here).
var snProblemStateKeyMap = map[domain.ProblemState]int{
	domain.ProblemStateNew:               101,
	domain.ProblemStateAssess:            102,
	domain.ProblemStateRootCauseAnalysis: 103,
	domain.ProblemStateFixInProgress:     104,
	domain.ProblemStateResolved:          106,
	domain.ProblemStateClosed:            107,
}

// snCauseKey maps domain CaseCause enums to the ServiceNow integer choice
// values for sn_customerservice_case.cause on the PROD tenant (wso2),
// verified via sys_choice. Unlike resolution codes' scattered keys, prod's
// cause choice list happens to number sequentially 1-25 in picklist order.
//
// The DEV tenant (wso2sndev) configures this same field with the label text
// as its stored value instead of an integer — a real cross-tenant
// inconsistency, not a bug in this mapping. This map targets prod, the only
// tenant live customer traffic reaches; DEV-tenant testing of the cause
// field will not round-trip correctly against this mapping.
var snCauseKey = map[domain.CaseCause]int{
	domain.CaseCauseSolutionArchitecture:          1,
	domain.CaseCauseDeploymentArchitecture:        2,
	domain.CaseCauseUserErrorConfiguration:        3,
	domain.CaseCauseUserErrorProductConcept:       4,
	domain.CaseCauseUserErrorRuntime:              5,
	domain.CaseCauseUserErrorRecommendation:       6,
	domain.CaseCauseCustomizationLimitation:       7,
	domain.CaseCauseCustomizationBug:              8,
	domain.CaseCauseDocumentationGap:              9,
	domain.CaseCauseDocumentationError:            10,
	domain.CaseCauseProductLimitation:             11,
	domain.CaseCauseProductBug:                    12,
	domain.CaseCauseProductRegression:             13,
	domain.CaseCauseProductMigration:              14,
	domain.CaseCauseInfrastructureDatabase:        15,
	domain.CaseCauseInfrastructureOS:              16,
	domain.CaseCauseInfrastructureNetwork:         17,
	domain.CaseCauseInfrastructureJDK:             18,
	domain.CaseCauseInfrastructureLDAP:            19,
	domain.CaseCauseInfrastructureLoadBalancer:    20,
	domain.CaseCauseInfrastructureIAAS:            21,
	domain.CaseCauseInfrastructureExternalProduct: 22,
	domain.CaseCauseInfrastructureProxy:           23,
	domain.CaseCauseInfrastructureOther:           24,
	domain.CaseCauseUnknown:                       25,
}

// resolveCaseDefaultWatcherEmails resolves cv's account's default-
// watcher stakeholder emails fresh, for every case.* publisher below to
// union into its own WatchList-derived recipients — see
// CaseRepository.AccountDefaultWatcherEmails' own doc comment for why these
// are resolved at publish time rather than read from a persisted watch list.
// cv.ProjectDetails nil (a case with no linked project) or resolve itself
// failing both return an empty slice rather than failing the whole publish:
// the case's own WatchList recipients (if any) must still go out — a
// default-watcher lookup hiccup is exactly that, a hiccup, not a reason to
// notify no one. logContext names the caller for its own error log line
// (e.g. "create case", "update case").
func resolveCaseDefaultWatcherEmails(ctx context.Context, resolve func(context.Context, string) ([]string, error), cv domain.CaseView, logContext string) []string {
	if resolve == nil || cv.ProjectDetails == nil {
		return nil
	}
	emails, err := resolve(ctx, cv.ProjectDetails.ID)
	if err != nil {
		slog.ErrorContext(ctx, logContext+": resolving account default watchers failed", "error", err)
		return nil
	}
	return emails
}

// registerIncidentSLAClocksEvent is RegisterCaseClocks' incident call-site
// helper (registerCaseSLAClocksEvent) -- best-effort,
// nil-safe, bounded by the same applyCaseStateSLATimeout. Unlike
// registerCaseSLAClocksEvent, this needs no GetIncidentByID re-fetch: every
// call site here already computed the incident's own just-created priority
// directly (incidentPriorityFor), so there's nothing a fresh read would add.
// priority is the DB enum label text (e.g. "CRITICAL") -- domain.IncidentPriority's
// own string values already match it verbatim, so this is a plain cast, not
// a translation.
func registerIncidentSLAClocksEvent(ctx context.Context, slaEngine SLAEngineService, incidentID, priority string) {
	if slaEngine == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, applyCaseStateSLATimeout)
	defer cancel()
	p := domain.IncidentPriority(priority)
	slaEngine.RegisterIncidentClocks(ctx, incidentID, &p)
}

// publishWorkaroundProvidedEvent publishes case.workaround_provided — see
// events.WorkaroundProvidedPayload's own doc comment for why this exists.
// Factored out to a package-level function, same "follow the write"
// reasoning as publishSeverityChangedEvent's own doc comment,
// so any caller can use it without duplicating it. The payload carries only the case id —
// there's no recipient audience and no display enrichment to resolve for a
// pure tracking signal, so this needs no CaseView at all.
func publishWorkaroundProvidedEvent(ctx context.Context, publisher EventPublisherService, caseID string) {
	if publisher == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, publishWorkaroundProvidedTimeout)
	defer cancel()

	payload, err := json.Marshal(events.WorkaroundProvidedPayload{CaseID: caseID})
	if err != nil {
		slog.ErrorContext(ctx, "update case: encode case.workaround_provided payload failed", "caseId", caseID, "error", err)
		return
	}
	if err := publisher.Publish(ctx, events.TypeWorkaroundProvided, caseID, payload); err != nil {
		// Not logging err itself — see publishCaseCreatedEvent's matching
		// log line for why.
		slog.ErrorContext(ctx, "update case: publish case.workaround_provided failed", "caseId", caseID)
		return
	}
	slog.InfoContext(ctx, "update case: case.workaround_provided published", "caseId", caseID)
}

// publishStatusChangedEvent is publishStatusChanged's actual body, factored
// out to a package-level function so caseService.UpdateCase can call it too:
// event publishing should follow "did Postgres actually record this change".
// newStatus is a display label (caseStateDisplayLabel's lookup for
// caseService's own domain.CaseState value) -- never a bare enum/domain
// string, so csm-notification-service's rendered "Status changed to
// <newStatus>" reads the same everywhere. before is
// the case as fetched immediately before the update was applied — the
// caller has already used it (or the equivalent pre-update value) to
// confirm the state is actually transitioning, not a caller re-PATCHing
// the current value.
func publishStatusChangedEvent(ctx context.Context, publisher EventPublisherService, resolveAccountDefaultWatcherEmails func(context.Context, string) ([]string, error), resolveAccountCRETeam accountCRETeamResolver, caseID, newStatus string, before domain.CaseView) {
	if publisher == nil || newStatus == "" {
		return
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, publishStatusChangedTimeout)
	defer cancel()

	// A case with no project (on the Postgres data source, a service request
	// raised from a GitHub issue) has no projectId, which every case.* payload
	// requires -- csm-notification-service rejects the event (validate.go)
	// and it would only be retried into the dead-letter topic.
	if before.ProjectDetails == nil {
		slog.InfoContext(ctx, "update case: case.status_changed not published, case has no project", "caseId", caseID)
		return
	}

	defaultWatchers := resolveCaseDefaultWatcherEmails(ctx, resolveAccountDefaultWatcherEmails, before, "update case")
	recipients := caseRecipients(before, defaultWatchers)
	if len(recipients) == 0 {
		slog.InfoContext(ctx, "update case: case.status_changed not published, case has no watchers to email", "caseId", caseID)
		return
	}

	previousStatus := ""
	if before.State != nil {
		previousStatus = caseStateDisplayLabel[*before.State]
	}
	// Only for an event that is sent, and as in publishCaseCreatedEvent: the ABT lookup runs on the parent
	// context with its own timeout, and the publish gets back the time it took.
	remaining := publishStatusChangedTimeout
	if deadline, ok := ctx.Deadline(); ok {
		remaining = time.Until(deadline)
	}
	abtTeam, noABT := caseABTTeam(parent, resolveAccountCRETeam, before, "update case")
	pubCtx, pubCancel := context.WithTimeout(parent, remaining)
	defer pubCancel()

	payload, err := json.Marshal(events.StatusChangedPayload{
		ProjectID:          before.ProjectDetails.ID,
		CaseID:             caseID,
		CaseNumber:         before.Number,
		WSO2CaseID:         before.InternalID,
		CaseTitle:          before.Subject,
		NewStatus:          newStatus,
		PreviousStatus:     previousStatus,
		Recipients:         recipients,
		CustomerRecipients: caseCustomerRecipients(before, defaultWatchers, recipients),
		RecipientUserIDs:   recipientUserIDs(before, recipients),
		// For ABT case alert spaces; a status change does not alter these.
		// eventSeverity leaves out a service request's internal severity.
		Team:        caseTeamName(before),
		Severity:    strings.ToUpper(string(derefSeverity(eventSeverity(before)))),
		CaseType:    strings.ToUpper(derefString(before.Type)),
		Product:     caseProductName(before),
		ProjectName: before.ProjectDetails.Name,
		ABTTeam:     abtTeam,
		NoABT:       noABT,
	}.ABTGated())
	if err != nil {
		slog.ErrorContext(ctx, "update case: encode case.status_changed payload failed", "caseId", caseID, "error", err)
		return
	}
	if err := publisher.Publish(pubCtx, events.TypeStatusChanged, caseID, payload); err != nil {
		// Not logging err itself — see publishCaseCreatedEvent's matching
		// log line for why.
		slog.ErrorContext(ctx, "update case: publish case.status_changed failed", "caseId", caseID)
		return
	}
	slog.InfoContext(ctx, "update case: case.status_changed published", "caseId", caseID)
}

// publishSeverityChangedTimeout bounds publishSeverityChanged's own publish
// call — see publishStatusChangedTimeout's doc comment for why. Unlike
// publishCaseAcknowledgedTimeout, this doesn't need to also bound a
// GetCaseByID call: UpdateCase's own pre-PATCH enrichment (mirroring its
// status-change block) already supplies the "before" CaseView this publish
// needs.
const publishSeverityChangedTimeout = 5 * time.Second

// publishSeverityChangedEvent is publishSeverityChanged's actual body,
// factored out to a package-level function so caseService.UpdateCase can
// call it too — same "follow the write" reasoning as
// publishStatusChangedEvent's own doc comment. oldSeverity/newSeverity are
// plain severity strings (either case; upper-cased here) — the caller has
// already confirmed they actually differ, not a caller re-PATCHing the
// case's current severity.
func publishSeverityChangedEvent(ctx context.Context, publisher EventPublisherService, resolveAccountDefaultWatcherEmails func(context.Context, string) ([]string, error), resolveAccountSRETeam accountSRETeamResolver, resolveAccountCRETeam accountCRETeamResolver, caseID, oldSeverity, newSeverity string, before domain.CaseView) {
	if publisher == nil || newSeverity == "" {
		return
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, publishSeverityChangedTimeout)
	defer cancel()

	defaultWatchers := resolveCaseDefaultWatcherEmails(ctx, resolveAccountDefaultWatcherEmails, before, "update case")
	recipients := caseRecipients(before, defaultWatchers)
	if len(recipients) == 0 {
		slog.InfoContext(ctx, "update case: case.severity_changed not published, case has no watchers to email", "caseId", caseID)
		return
	}

	// before.ProjectDetails is nilable on the Postgres data source (this
	// function serves both, called directly from caseService.UpdateCase
	// too) — see publishCaseAssigned's own comment.
	projectID, projectName := "", ""
	if before.ProjectDetails != nil {
		projectID, projectName = before.ProjectDetails.ID, before.ProjectDetails.Name
	}

	sreTeamID, sreTeamName := caseSRETeam(ctx, resolveAccountSRETeam, before, "update case")
	// Only for an event that is sent, and as in publishCaseCreatedEvent: the ABT lookup runs on the parent
	// context with its own timeout, and the publish gets back the time it took.
	remaining := publishSeverityChangedTimeout
	if deadline, ok := ctx.Deadline(); ok {
		remaining = time.Until(deadline)
	}
	abtTeam, noABT := caseABTTeam(parent, resolveAccountCRETeam, before, "update case")
	pubCtx, pubCancel := context.WithTimeout(parent, remaining)
	defer pubCancel()
	payload, err := json.Marshal(events.SeverityChangedPayload{
		ProjectID:          projectID,
		CaseID:             caseID,
		CaseNumber:         before.Number,
		WSO2CaseID:         before.InternalID,
		CaseTitle:          before.Subject,
		OldSeverity:        strings.ToUpper(oldSeverity),
		NewSeverity:        strings.ToUpper(newSeverity),
		Product:            caseProductName(before),
		Team:               caseTeamName(before),
		SRETeamID:          sreTeamID,
		SRETeamName:        sreTeamName,
		Recipients:         recipients,
		CustomerRecipients: caseCustomerRecipients(before, defaultWatchers, recipients),
		RecipientUserIDs:   recipientUserIDs(before, recipients),
		ProjectName:        projectName,
		CaseType:           strings.ToUpper(derefString(before.Type)),
		ABTTeam:            abtTeam,
		NoABT:              noABT,
	}.ABTGated())
	if err != nil {
		slog.ErrorContext(ctx, "update case: encode case.severity_changed payload failed", "caseId", caseID, "error", err)
		return
	}
	if err := publisher.Publish(pubCtx, events.TypeSeverityChanged, caseID, payload); err != nil {
		// Not logging err itself — see publishCaseCreatedEvent's matching
		// log line for why.
		slog.ErrorContext(ctx, "update case: publish case.severity_changed failed", "caseId", caseID)
		return
	}
	slog.InfoContext(ctx, "update case: case.severity_changed published", "caseId", caseID)
}

// publishIncidentStopSignals sends the two events that stop a running call escalation,
// incident.acknowledged (it left NEW) and incident.assigned (an engineer took it), from the
// incident before and after an update -- the Postgres counterpart of publishEscalationSignals'
// stop half. Without them an incident created in Postgres (an alert-born SRE incident) pages
// every rung even after somebody has it. before without an ID means no baseline: nothing is sent.
func publishIncidentStopSignals(ctx context.Context, publisher EventPublisherService, req domain.UpdateIncidentRequest, before, after domain.IncidentView) {
	if publisher == nil || before.ID == nil {
		return
	}
	if req.State != nil {
		if prev, next, ok := incidentStateTransition(before, after); ok {
			publishIncidentAcknowledgedEvent(ctx, publisher, req.ID, prev, next)
		}
	}
	if req.AssignedEngineerID != nil {
		if assignee, ok := incidentAssignment(before, after); ok {
			publishIncidentAssignedEvent(ctx, publisher, req.ID, assignee, after)
		}
	}
}

// publishIncidentCreatedEvent is publishIncidentCreated's actual body,
// factored out to a package-level function. publisher may be nil, in which
// case nothing is published.
func publishIncidentCreatedEvent(ctx context.Context, publisher EventPublisherService, req domain.CreateIncidentRequest, incidentID, number, createdOn string, fetch incidentViewFetcher) {
	if publisher == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, publishIncidentCreatedTimeout)
	defer cancel()

	shortDescription := req.Subject
	if req.AdditionalComments != nil && *req.AdditionalComments != "" {
		shortDescription = *req.AdditionalComments
	}

	event := events.IncidentCreatedPayload{
		Title:            req.Subject,
		ShortDescription: shortDescription,
		Number:           number,
		ReportedAt:       snTimeToRFC3339(ctx, "sn create incident", "createdOn", createdOn),
	}
	// How it was raised, from the request until the view below says otherwise:
	// it decides whether a monitoring-raised incident climbs the SRE ladder.
	if req.ContactType != nil {
		event.ContactType = string(*req.ContactType)
	}
	if view, verr := fetchIncidentView(ctx, fetch, incidentID); verr == nil {
		if view.ContactType != nil && *view.ContactType != "" {
			event.ContactType = *view.ContactType
		}
		if view.Priority != nil {
			event.Priority = *view.Priority
		}
		if view.AssignmentGroup != nil {
			event.Team = view.AssignmentGroup.Name
		}
		event.Category = derefString(view.Category)
		event.State = derefString(view.State)
		event.Environment = derefString(view.Environment)
		if view.Service != nil {
			event.Service = view.Service.Name
		}
		// openedOn is the incident's own "when the customer reported this",
		// which is what the ladder should measure from; createdOn above is
		// only the fallback for when the read fails.
		if view.OpenedOn != nil {
			if opened := snTimeToRFC3339(ctx, "sn create incident", "openedOn", *view.OpenedOn); opened != "" {
				event.ReportedAt = opened
			}
		}
	} else {
		slog.WarnContext(ctx, "sn create incident: escalation enrichment fetch failed; publishing without escalation fields",
			"incidentId", incidentID)
	}

	payload, err := json.Marshal(event)
	if err != nil {
		slog.ErrorContext(ctx, "sn create incident: encode incident.created payload failed", "incidentId", incidentID, "error", err)
		return
	}
	if err := publisher.Publish(ctx, events.TypeIncidentCreated, incidentID, payload); err != nil {
		// Not logging err itself: it can carry a raw Event Hub client error
		// (potentially including connection/broker details), and this
		// service's own convention is to log only ids and sanitised
		// summaries (see CLAUDE.md's Security section). The full error is
		// already durably recorded in event_publish_failures by Publish
		// itself (see EventPublisherService's doc comment) for anyone who
		// needs to debug this specific failure.
		slog.ErrorContext(ctx, "sn create incident: publish incident.created failed", "incidentId", incidentID)
	}
}

// publishCommentAddedEvent is publishCommentAdded's actual body, factored
// out to a package-level function so caseService.CreateCaseComment can call
// it too — same "follow the write" reasoning as
// publishCaseCreatedEvent's own doc comment. authorName is the comment
// author's already-resolved display name — see publishCommentAdded's own
// doc comment for why resolving it stays with each caller rather than
// living here. cv is the case, already fetched by the caller — same
// pre-fetched-CaseView shape as publishStatusChangedEvent/
// publishSeverityChangedEvent's own "before" parameter, rather than a lazy
// getCaseByID callback: every caller now needs the fetched case before this
// function even runs (to decide whether there are recipients worth an
// author lookup for — see publishCommentAdded's own doc comment), so a
// callback here would only risk double-fetching. isSupportEngineerResponse
// is likewise resolved by each caller (isSupportEngineerAuthorSN here,
// caseService.isSupportEngineerAuthor on the Postgres side) rather than
// looked up here, since "is this author a support engineer" is answered via
// a different mechanism on each data source.
func publishCommentAddedEvent(ctx context.Context, publisher EventPublisherService, resolveAccountDefaultWatcherEmails func(context.Context, string) ([]string, error), resolveProjectOnboardingInfo func(context.Context, string) (string, bool, error), cv domain.CaseView, req domain.CreateCaseCommentRequest, commentID, authorName, authorEmail string, isSupportEngineerResponse bool) {
	if publisher == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, publishCommentAddedTimeout)
	defer cancel()

	// A case with no project (on the Postgres data source, a service request
	// raised from a GitHub issue) has no projectId, which every case.* payload
	// requires -- csm-notification-service rejects the event (validate.go)
	// and it would only be retried into the dead-letter topic.
	if cv.ProjectDetails == nil {
		slog.InfoContext(ctx, "create comment: case.comment_added not published, case has no project", "caseId", req.CaseID)
		return
	}

	defaultWatchers := resolveCaseDefaultWatcherEmails(ctx, resolveAccountDefaultWatcherEmails, cv, "create comment")
	recipients := caseRecipients(cv, defaultWatchers)
	if req.Type == domain.CommentTypeWorkNote {
		recipients = filterWso2Emails(recipients)
	}
	if len(recipients) == 0 {
		slog.InfoContext(ctx, "create comment: case.comment_added not published, case has no watchers to email", "caseId", req.CaseID)
		return
	}

	// Best-effort, same posture as resolveCaseDefaultWatcherEmails just
	// above: a lookup failure must not block the email reaction this
	// function primarily exists for -- the Chat alert this enriches is
	// itself a secondary, best-effort reaction on the consuming side (see
	// csm-notification-service's own checkFrustration).
	var onboardingStatus string
	var isEvaluationAccount bool
	if resolveProjectOnboardingInfo != nil && cv.ProjectDetails != nil {
		var err error
		onboardingStatus, isEvaluationAccount, err = resolveProjectOnboardingInfo(ctx, cv.ProjectDetails.ID)
		if err != nil {
			slog.WarnContext(ctx, "create comment: resolve project onboarding info for case.comment_added failed", "caseId", req.CaseID, "error", err)
		}
	}

	caseComment, caseCommentTruncated := stripInlineBase64Images(req.Content)

	payload, err := json.Marshal(events.CommentAddedPayload{
		Name:                      authorName,
		ProjectID:                 cv.ProjectDetails.ID,
		CaseID:                    req.CaseID,
		CaseNumber:                cv.Number,
		WSO2CaseID:                cv.InternalID,
		CaseTitle:                 cv.Subject,
		CaseComment:               caseComment,
		CaseCommentTruncated:      caseCommentTruncated,
		CommentID:                 commentID,
		IsInternalNote:            req.Type == domain.CommentTypeWorkNote,
		Recipients:                recipients,
		CustomerRecipients:        caseCustomerRecipients(cv, defaultWatchers, recipients),
		RecipientUserIDs:          recipientUserIDs(cv, recipients),
		AuthorEmail:               authorEmail,
		Product:                   caseProductName(cv),
		Team:                      caseTeamName(cv),
		IsEvaluationAccount:       isEvaluationAccount,
		ProjectOnboardingStatus:   onboardingStatus,
		IsSupportEngineerResponse: isSupportEngineerResponse,
		CaseType:                  strings.ToUpper(derefString(cv.Type)),
		EngagementType:            derefString(cv.EngagementType),
	})
	if err != nil {
		slog.ErrorContext(ctx, "create comment: encode case.comment_added payload failed", "caseId", req.CaseID, "error", err)
		return
	}
	if err := publisher.Publish(ctx, events.TypeCommentAdded, req.CaseID, payload); err != nil {
		// Not logging err itself — see publishCaseCreatedEvent's matching
		// log line for why.
		slog.ErrorContext(ctx, "create comment: publish case.comment_added failed", "caseId", req.CaseID)
		return
	}
	slog.InfoContext(ctx, "create comment: case.comment_added published", "caseId", req.CaseID)
}

// publishCaseAssignedTimeout bounds the same two things as
// publishStatusChangedTimeout, for UpdateCase's assigneeEmail path instead
// of its state path.
const publishCaseAssignedTimeout = 5 * time.Second

// publishCaseAcknowledgedTimeout bounds publishCaseAcknowledged's own
// GetCaseByID enrichment + publish call — see publishCaseCreatedTimeout's
// doc comment for why.
const publishCaseAcknowledgedTimeout = 5 * time.Second

// parseAssigneeEmail interprets a json.RawMessage assigneeEmail field. Call only when
// the field is known to be present (len(raw) > 0). Returns isClear=true for an explicit
// null (no email value); otherwise unmarshals the raw JSON into email and returns it.
func parseAssigneeEmail(raw json.RawMessage) (isClear bool, email string, err error) {
	if string(raw) == "null" {
		return true, "", nil
	}
	if err := json.Unmarshal(raw, &email); err != nil {
		return false, "", err
	}
	return false, email, nil
}

func nilIfEmpty(s *string) *string {
	if s != nil && *s == "" {
		return nil
	}
	return s
}

var mandatoryExcludeSubscriptionTypes = []domain.SubscriptionType{
	domain.SubscriptionTypeCloudSupport,
	domain.SubscriptionTypeCloudEvaluationSupport,
}

// mandatoryExcludeClosureStates and mandatoryExcludeSubscriptionTypes are the
// fixed exclusions SearchProjectsByProductVersion always applies — not a
// caller-supplied filter. This mirrors the real ServiceNow flow it replaces
// ("DRY RUN - Create [EOL] Product Announcements"), whose own first step
// ("Look Up Customer Project Records") applies this exact same four-condition
// exclusion unconditionally: Project Type is not Cloud Evaluation Support,
// Project Type is not Cloud Support, WSO2 Closure State is not Restricted,
// WSO2 Closure State is not Suspended. That flow gives whoever triggers it no
// way to opt out; this endpoint doesn't either.
//
// fetchEligibleProjectIDs additionally excludes any project whose contract
// has ended (EndDate in the past) — a fifth, unconditional exclusion beyond
// the four the SN flow above checks. WSO2 Closure State is frequently left
// unset (nil) for a project whose subscription simply expired rather than
// being explicitly marked "Suspended"/"Restricted", so closure-state alone
// misses it. The customer portal itself already treats an expired end date
// as equivalent to "Suspended" for access purposes (isProjectSuspended in
// apps/customer-portal/webapp/src/utils/permission.ts) and blocks the
// customer from even viewing the project — an EOL announcement audience
// must not include a project the customer portal itself considers
// inaccessible.
var mandatoryExcludeClosureStates = []string{"Restricted", "Suspended"}

// incidentUpdateTouchesPriority reports whether an update could change the
// incident's priority, directly or through impact and urgency.
func incidentUpdateTouchesPriority(req domain.UpdateIncidentRequest) bool {
	return req.Priority != nil || req.Impact != nil || req.Urgency != nil
}

// filterWso2Emails returns only the emails in emails on wso2EmailDomain,
// preserving order. Used for CommentTypeWorkNote (an internal note, never
// meant for a customer's eyes) — a case's watch list can contain both
// internal and customer emails, so publishing an internal note's
// case.comment_added event with the full, unfiltered watch list would
// notify customer watchers about a note that was never meant for them,
// regardless of how that watch list was populated.
func filterWso2Emails(emails []string) []string {
	filtered := make([]string, 0, len(emails))
	for _, e := range emails {
		if strings.HasSuffix(strings.ToLower(e), wso2EmailDomain) {
			filtered = append(filtered, e)
		}
	}
	return filtered
}

// changeRequestApprovalDecisions is the set of valid values accepted for a
// change request approval decision.
var changeRequestApprovalDecisions = map[string]bool{
	"approved": true,
	"rejected": true,
}

// caseGithubIssueActionableStates mirrors the SN scripted API's own gate
// (CaseGithubIssueUtils.isCaseActionable / ALLOWED_CASE_STATES = ['1', '10',
// '1002', '1003', '1006']). '1002' has no corresponding domain.CaseState today
// (not in snStateIDMap), so it can never be produced by this service and is
// omitted here; the four that do map are kept in sync with SN's list.
var caseGithubIssueActionableStates = map[domain.CaseState]struct{}{
	domain.CaseStateOpen:           {},
	domain.CaseStateWorkInProgress: {},
	domain.CaseStateWaitingOnWSO2:  {},
	domain.CaseStateReopened:       {},
}

// applyCaseStateSLATimeout bounds registerCaseSLAClocks'/
// applyCaseStateSLAEffects' own GetCaseByID/SLAEngineService calls — same
// reasoning as applyResponseSLATimeout.
const applyCaseStateSLATimeout = 5 * time.Second

// publishCaseCreatedEvent is publishCaseCreated's actual body, factored out
// to a package-level function. getCaseByID is the caller's own GetCaseByID
// method value.
//
// It re-fetches the case via getCaseByID rather than building the payload
// from the create response/req alone: a create response carries only a
// handful of fields, while GetCaseByID already resolves the reporter's
// display name, the project's name, and each watcher's email — exactly
// what events.CaseCreatedPayload needs and req/the create response don't
// have.
//
// announcementContacts is the caller's own announcementContactEmails method
// value (resolveAnnouncementContacts bound to the repository), used only for
// req.Type == "announcement" (see below).
//
// Only type=="case" requires a severity to publish at all: a case with no
// severity has no priority to report (CaseCreatedPayload.Priority has no
// omitempty -- a consumer always expects a real value, and "" is not a real
// priority, just derefSeverity's zero value standing in for "unset"), and
// severity is a "case"-only field (case_service.go) that the other four
// types never have. Those four types (engagement/service_request/
// security_report_analysis/announcement) publish regardless of severity —
// see "Recipients" below for how each resolves an audience with no
// watch-list-based severity concept to gate on.
//
// Recipients depends on req.Type:
//   - "case"/"engagement"/"service_request"/"security_report_analysis": the
//     case's own WatchList emails (per explicit decision — this service has
//     no other notion of "who should be emailed" for these types), unioned
//     with the account's default-watcher stakeholders resolved fresh via
//     resolveAccountDefaultWatcherEmails — see CaseRepository.
//     AccountDefaultWatcherEmails' own doc comment for why these are never
//     persisted into WatchList/work_item_watcher at all (so a later
//     stakeholder reassignment is reflected on the very next notification).
//   - "announcement": the project contacts resolveAnnouncementContacts
//     returns (PORTAL_USER, or for a security announcement the
//     SECURITY_CONTACT holders, or PORTAL_USER when the project has no
//     security contact by the database's own rule), unioned with the account's
//     default watchers. An announcement has no watch list: CreateCase does not
//     subscribe its author, and any watcher rows it has are ignored here and by
//     every later case.* event (see announcementAudience), so a project with no
//     contact in the role notifies only the default watchers, and with none of
//     those nothing is published.
//
// A case created with no recipients either way is a real, expected state
// (watchers/contacts are often added or invited after creation), not an
// error — publishing is silently skipped rather than sending a payload
// csm-notification-service's events.Validate would reject anyway for an
// empty recipients list. On the Postgres data source this is the common case
// for a case moments old: nothing has had a chance to add a watcher yet,
// same as a freshly-created ServiceNow case before anyone does.
//
// Runs synchronously (not detached/async like apps/csm-portal/backend's own
// publishAsync) so no goroutine-draining hook is needed on this service's
// shutdown path — publishCaseCreatedTimeout bounds the added latency instead.
// Any failure (enrichment or publish) is logged and does not fail case
// creation itself: the case already exists in Postgres by this point, and a
// notification-side hiccup must not be reported to the caller as a failed case
// creation. publisher may be nil, in which case nothing is published.
func publishCaseCreatedEvent(
	ctx context.Context,
	publisher EventPublisherService,
	getCaseByID func(context.Context, string) (domain.CaseView, error),
	announcementContacts func(ctx context.Context, projectID string, security bool) ([]string, error),
	resolveAccountDefaultWatcherEmails func(context.Context, string) ([]string, error),
	resolveAccountSRETeam accountSRETeamResolver,
	resolveAccountCRETeam accountCRETeamResolver,
	req domain.CreateCaseRequest,
	caseID string,
) {
	if publisher == nil {
		return
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, publishCaseCreatedTimeout)
	defer cancel()

	cv, err := getCaseByID(ctx, caseID)
	if err != nil {
		// Not logging err itself: it can carry a raw ServiceNow response
		// (potentially including response-body content), and this service's
		// own convention is to log only ids and sanitised summaries (see
		// CLAUDE.md's Security section).
		slog.ErrorContext(ctx, "create case: enrich case for case.created publish failed", "caseId", caseID)
		return
	}

	// A case with no project (on the Postgres data source, a service request
	// raised from a GitHub issue) has no projectId, which every case.* payload
	// requires -- csm-notification-service rejects the event (validate.go)
	// and it would only be retried into the dead-letter topic.
	if cv.ProjectDetails == nil {
		slog.InfoContext(ctx, "create case: case.created not published, case has no project", "caseId", caseID)
		return
	}

	if req.Type == "case" && cv.Severity == nil {
		slog.InfoContext(ctx, "create case: case.created not published, case has no severity", "caseId", caseID)
		return
	}

	defaultWatchers := resolveCaseDefaultWatcherEmails(ctx, resolveAccountDefaultWatcherEmails, cv, "create case")

	if req.Type == "announcement" {
		// An announcement has no watch list: its audience is the project
		// contacts holding the role, the same set every later event about it
		// is addressed to (see announcementAudience).
		roleContacts, err := announcementContacts(ctx, req.ProjectID, req.IsSecurityAnnouncement)
		if err != nil {
			slog.ErrorContext(ctx, "create case: resolving announcement recipients failed", "caseId", caseID, "error", err)
			return
		}
		cv.WatchList = announcementAudience(cv.WatchList, roleContacts)
	}
	recipients := caseRecipients(cv, defaultWatchers)
	// An internal case is hidden from the customer portal (see
	// caseCustomerRecipients), so nobody on it gets a customer link.
	createdCustomerRecipients := caseCustomerRecipients(cv, defaultWatchers, recipients)
	if len(recipients) == 0 {
		slog.InfoContext(ctx, "create case: case.created not published, case has no watchers to email", "caseId", caseID)
		return
	}

	reporterName := ""
	if cv.CreatedBy != nil {
		reporterName = cv.CreatedBy.Name
	}
	product := caseProductName(cv)

	description, descriptionTruncated := stripInlineBase64Images(cv.Description)
	sreTeamID, sreTeamName := caseSRETeam(ctx, resolveAccountSRETeam, cv, "create case")
	// The ABT lookup runs on the parent context with its own timeout, and the publish gets back the time it took:
	// a slow lookup costs ABT routing, never case.created or its email.
	remaining := publishCaseCreatedTimeout
	if deadline, ok := ctx.Deadline(); ok {
		remaining = time.Until(deadline)
	}
	abtTeam, noABT := caseABTTeam(parent, resolveAccountCRETeam, cv, "create case")
	pubCtx, pubCancel := context.WithTimeout(parent, remaining)
	defer pubCancel()

	payload, err := json.Marshal(events.CaseCreatedPayload{
		ReporterName:         reporterName,
		ProjectName:          cv.ProjectDetails.Name,
		ProjectID:            cv.ProjectDetails.ID,
		CaseID:               caseID,
		CaseNumber:           cv.Number,
		WSO2CaseID:           cv.InternalID,
		CaseTitle:            cv.Subject,
		CaseType:             strings.ToUpper(req.Type),
		EngagementType:       derefString(cv.EngagementType),
		Priority:             strings.ToUpper(string(derefSeverity(cv.Severity))),
		Product:              product,
		Team:                 caseTeamName(cv),
		SRETeamID:            sreTeamID,
		SRETeamName:          sreTeamName,
		CreatedAt:            cv.CreatedOn.Format(time.RFC3339),
		Description:          description,
		DescriptionTruncated: descriptionTruncated,
		Recipients:           recipients,
		CustomerRecipients:   createdCustomerRecipients,
		RecipientUserIDs:     recipientUserIDs(cv, recipients),
		ABTTeam:              abtTeam,
		NoABT:                noABT,
	}.ABTGated())
	if err != nil {
		slog.ErrorContext(ctx, "create case: encode case.created payload failed", "caseId", caseID, "error", err)
		return
	}
	if err := publisher.Publish(pubCtx, events.TypeCaseCreated, caseID, payload); err != nil {
		// Not logging err itself — see publishIncidentCreatedEvent's matching
		// log line for why (same reasoning: a raw Event Hub client error, and
		// the full error is already durably recorded in
		// event_publish_failures by Publish itself).
		slog.ErrorContext(ctx, "create case: publish case.created failed", "caseId", caseID)
		return
	}
	slog.InfoContext(ctx, "create case: case.created published", "caseId", caseID)
}

// accountSRETeamResolver looks up the SRE team of the account owning a project.
type accountSRETeamResolver func(ctx context.Context, projectID string) (id, name string, err error)

// closureStatusNames lists validClosureStatuses for error messages.
var closureStatusNames = []string{"Open", "Restricted", "Suspended"}

// incidentAssignment reports a genuine change of assignee to someone. Clearing
// the assignee, or re-sending the one already set, acknowledges nothing.
func incidentAssignment(before, after domain.IncidentView) (domain.EntityRef, bool) {
	if after.AssignedTo == nil || after.AssignedTo.ID == "" {
		return domain.EntityRef{}, false
	}
	if before.AssignedTo != nil && before.AssignedTo.ID == after.AssignedTo.ID {
		return domain.EntityRef{}, false
	}
	return *after.AssignedTo, true
}

// incidentStateTransition reports a genuine move out of NEW. Leaving NEW is
// what the escalation specification means by acknowledgement ("update the
// ticket status to Work In Progress to stop further notifications"); every
// other transition, including NEW -> NEW, leaves a running ladder alone.
func incidentStateTransition(before, after domain.IncidentView) (prev, next string, ok bool) {
	if before.State == nil || after.State == nil {
		return "", "", false
	}
	prev, next = *before.State, *after.State
	if prev == next || prev != string(domain.IncidentStateNew) {
		return "", "", false
	}
	return prev, next, true
}

// incidentViewFetcher reads the incident back for the escalation fields
// neither the create request nor its response carries: ServiceNow derives
// priority from impact and urgency, and the assigned team arrives as a sys_id.
// Both data sources have one to give. nil is allowed and is not an error --
// the event then goes out with exactly the fields it carried before the
// ladder existed, the same outcome the fetch's own failure path produces.
type incidentViewFetcher func(ctx context.Context, id string) (domain.IncidentView, error)

// isHex reports whether every byte in s is a valid hexadecimal digit.
func isHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

// projectDateRanges lists the date range filters of req (the onboarding dates
// and the licence download and usage days), by the request field prefix
// ("onboardingStartDate" for onboardingStartDateFrom/To).
func projectDateRanges(req domain.SearchProjectsRequest) []projectDateRange {
	return []projectDateRange{
		{"onboardingStartDate", req.OnboardingStartDateFrom, req.OnboardingStartDateTo},
		{"goLivePlanDate", req.GoLivePlanDateFrom, req.GoLivePlanDateTo},
		{"goLiveDate", req.GoLiveDateFrom, req.GoLiveDateTo},
		{"onboardingExpiryDate", req.OnboardingExpiryDateFrom, req.OnboardingExpiryDateTo},
		{"productionReadinessCompletionDate", req.ProductionReadinessCompletionDateFrom, req.ProductionReadinessCompletionDateTo},
		{"licenseDownloaded", req.LicenseDownloadedFrom, req.LicenseDownloadedTo},
		{"usagePublished", req.UsagePublishedFrom, req.UsagePublishedTo},
	}
}

// projectSortFieldNames lists validProjectSortFields for error messages.
var projectSortFieldNames = []string{"endDate", "goLivePlanDate", "goLiveDate", "onboardingExpiryDate", "productionReadinessCompletionDate", "licenseDownloadedOn"}

// publishCaseCreatedTimeout bounds publishCaseCreated's enrichment
// (GetCaseByID) + publish, so a slow ServiceNow or Event Hub round trip
// can't consume all of the request's own deadline (middleware.Timeout) —
// see publishCaseCreated's doc comment for why this runs synchronously
// rather than detached.
const publishCaseCreatedTimeout = 5 * time.Second

// publishCommentAddedTimeout bounds publishCommentAdded's enrichment
// (GetCaseByID plus a bounded SearchCaseComments lookup for the comment
// author's resolved display name) + publish — same reasoning as
// publishCaseCreatedTimeout.
const publishCommentAddedTimeout = 5 * time.Second

// publishIncidentAcknowledgedEvent is publishIncidentAcknowledged for any data source. A nil
// publisher publishes nothing.
func publishIncidentAcknowledgedEvent(ctx context.Context, publisher EventPublisherService, incidentID, prev, next string) {
	if publisher == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, publishIncidentEscalationSignalTimeout)
	defer cancel()

	payload, err := json.Marshal(events.IncidentAcknowledgedPayload{
		PreviousState: prev,
		NewState:      next,
	})
	if err != nil {
		slog.ErrorContext(ctx, "update incident: encode incident.acknowledged payload failed", "incidentId", incidentID, "error", err)
		return
	}
	if err := publisher.Publish(ctx, events.TypeIncidentAcknowledged, incidentID, payload); err != nil {
		// Not logging err itself, same reasoning as publishIncidentCreated:
		// it can carry raw Event Hub client detail.
		slog.ErrorContext(ctx, "update incident: publish incident.acknowledged failed", "incidentId", incidentID)
	}
}

// publishIncidentAssignedEvent is publishIncidentAssigned for any data source, so the Postgres
// incident update sends the same event. A nil publisher publishes nothing.
func publishIncidentAssignedEvent(ctx context.Context, publisher EventPublisherService, incidentID string, assignee domain.EntityRef, after domain.IncidentView) {
	if publisher == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, publishIncidentEscalationSignalTimeout)
	defer cancel()

	event := events.IncidentAssignedPayload{AssigneeID: assignee.ID, AssigneeName: assignee.Name,
		AssignedOn: time.Now().UTC().Format(time.RFC3339), Number: derefString(after.Number), UpdatedBy: after.UpdatedBy}
	if after.AssignmentGroup != nil {
		event.Team = after.AssignmentGroup.Name
	}
	payload, err := json.Marshal(event)
	if err != nil {
		slog.ErrorContext(ctx, "update incident: encode incident.assigned payload failed", "incidentId", incidentID, "error", err)
		return
	}
	if err := publisher.Publish(ctx, events.TypeIncidentAssigned, incidentID, payload); err != nil {
		// Not logging err itself, same reasoning as publishIncidentCreated.
		slog.ErrorContext(ctx, "update incident: publish incident.assigned failed", "incidentId", incidentID)
	}
}

// publishIncidentCreatedTimeout bounds publishIncidentCreated's publish call
// — see that function's doc comment for why this runs synchronously rather
// than detached.
const publishIncidentCreatedTimeout = 5 * time.Second

// publishStatusChangedTimeout bounds two separate things that share the
// same reasoning as publishCaseCreatedTimeout: UpdateCase's own pre-PATCH
// GetCaseByID enrichment/no-op check, and publishStatusChanged's own
// Publish call afterward.
const publishStatusChangedTimeout = 5 * time.Second

// publishWorkaroundProvidedTimeout bounds publishWorkaroundProvidedEvent's
// own publish call — see publishStatusChangedTimeout's doc comment for why.
// No GetCaseByID enrichment is needed: the payload carries only the case id.
const publishWorkaroundProvidedTimeout = 5 * time.Second

// dateOnlyLayout is the YYYY-MM-DD format used for date-only fields.
const dateOnlyLayout = "2006-01-02"

// snTimeToRFC3339 converts a ServiceNow datetime string to RFC3339, returning
// "" when it is absent or unparsable. Uses parseSNDateTime so it tolerates
// both formats ServiceNow is known to return (see that function's own doc
// comment); an empty result makes the consumer fall back to consume time
// rather than to a zero timestamp, which would place the whole ladder in 1970.
func snTimeToRFC3339(ctx context.Context, callSite, field, value string) string {
	if value == "" {
		return ""
	}
	t, err := parseSNDateTime(ctx, callSite, field, value)
	if err != nil {
		return ""
	}
	return t.Format(time.RFC3339)
}

// subscriptionTypeNames lists validSubscriptionTypes, sorted, for error messages.
func subscriptionTypeNames() []string {
	out := make([]string, 0, len(validSubscriptionTypes))
	for t := range validSubscriptionTypes {
		out = append(out, string(t))
	}
	sort.Strings(out)
	return out
}

// translateSLAClauseToken translates one clause (already stripped of its
// "^OR"/"^NQ" prefix) from raw to neutral field/value spelling. Never omits
// the clause: a clause that becomes vacuously true after translation is
// returned as the literal "TRUE" (internal/slacondition's OpTrue) rather
// than dropped, so translateSLACondition's caller never has to reason about
// a missing token's own "^OR"/"^NQ" prefix (see that function's own doc
// comment on why dropping would be wrong outside a plain AND run).
func translateSLAClauseToken(token string) string {
	field, rest, ok := matchSLAConditionField(token)
	if !ok {
		// Not a field this engine's case-policy vocabulary knows at all --
		// left completely unmatched, same as it would be against
		// slacondition's own knownFields. Covers incident/escalation-only
		// fields (business_service, category, active_escalation.*,
		// escalation_severity, source_table) that the resolver has already
		// decided this row is not a case policy for (see isCasePolicy) --
		// never actually evaluated, but harmless to pass through unchanged
		// regardless.
		return token
	}

	switch {
	case strings.HasPrefix(rest, "ISNOTEMPTY"):
		return field + "ISNOTEMPTY"
	case strings.HasPrefix(rest, "ISEMPTY"):
		return field + "ISEMPTY"
	case strings.HasPrefix(rest, "!="):
		value := strings.TrimSpace(rest[len("!="):])
		if field == "case_type" {
			if swapped, ok := translateIncidentQueryCaseType(value, true); ok {
				return swapped
			}
		}
		v, drop := translateSLAConditionValue(field, value)
		if drop {
			// A negated comparison against a value with nothing left to
			// compare against is vacuously true (see
			// translateSLAConditionValue's own doc comment for the one
			// remaining drop case: a malformed, empty value).
			return "TRUE"
		}
		return field + "!=" + v
	case strings.HasPrefix(rest, ">="):
		return field + ">=" + translateSLADateValue(rest[len(">="):])
	case strings.HasPrefix(rest, "NOT IN"):
		v, drop := translateSLAConditionValueList(field, rest[len("NOT IN"):])
		if drop {
			// NOT IN an empty set is vacuously true, same reasoning as "!="
			// above.
			return "TRUE"
		}
		return field + "NOT IN" + v
	case strings.HasPrefix(rest, "IN"):
		// A positive IN clause left with no real members after translation
		// (every value was known-dead) is NOT vacuously true -- membership in
		// an empty set is always false. Falling back to the untranslated
		// token keeps the clause present as a comparison against a raw
		// sys_id/code that a decoded fact value will never equal, which
		// evaluates false exactly as the real condition does.
		v, drop := translateSLAConditionValueList(field, rest[len("IN"):])
		if drop {
			return token
		}
		return field + "IN" + v
	case strings.HasPrefix(rest, "="):
		value := strings.TrimSpace(rest[len("="):])
		if field == "case_type" {
			if swapped, ok := translateIncidentQueryCaseType(value, false); ok {
				return swapped
			}
		}
		// Same reasoning as IN above: a positive equality clause whose value
		// has no translation is false, not vacuously true.
		v, drop := translateSLAConditionValue(field, value)
		if drop {
			return token
		}
		return field + "=" + v
	default:
		return token
	}
}

// validClosureStatuses is the set of values the "Update WSO2 Closure State"
// SN business rule ever computes for the overall closure state — the only
// three literal strings that rule's branches assign. Safe to enforce here
// because we own that rule's logic, unlike the closure *sub-state* fields
// (see updateProject), whose value set is set by an evolving SN Flow
// Designer process and isn't fully known.
var validClosureStatuses = map[string]struct{}{
	"Open":       {},
	"Suspended":  {},
	"Restricted": {},
}

var validIncidentSpecialistHandoffReasonCode = map[domain.IncidentSpecialistHandoffReasonCode]bool{
	domain.IncidentSpecialistHandoffReasonNoRunbook:         true,
	domain.IncidentSpecialistHandoffReasonRunbookNotWorking: true,
}

// validProjectSortFields is the set of sortBy values the project search accepts.
var validProjectSortFields = map[string]struct{}{
	"endDate":                           {},
	"goLivePlanDate":                    {},
	"goLiveDate":                        {},
	"onboardingExpiryDate":              {},
	"productionReadinessCompletionDate": {},
	"licenseDownloadedOn":               {},
}

// validSortOrders is the set of accepted SortOrder values.
var validSortOrders = map[string]struct{}{
	"":     {}, // unset defaults to the service's own default ordering
	"asc":  {},
	"desc": {},
}

// validSubscriptionTypes is the set of known SubscriptionType enum values.
var validSubscriptionTypes = map[domain.SubscriptionType]struct{}{
	domain.SubscriptionTypeDevelopmentSupport:       {},
	domain.SubscriptionTypeManagedCloudSubscription: {},
	domain.SubscriptionTypeEvaluationSubscription:   {},
	domain.SubscriptionTypeSubscription:             {},
	domain.SubscriptionTypeCloudEvaluationSupport:   {},
	domain.SubscriptionTypeInternal:                 {},
	domain.SubscriptionTypeInternalAppSupport:       {},
	domain.SubscriptionTypePlatformerSubscription:   {},
	domain.SubscriptionTypeCloudSupport:             {},
	domain.SubscriptionTypeProfessionalServices:     {},
}

// validateProjectDateRange rejects a malformed bound, and a from date after
// the to date, of the range name+"From"/name+"To".
func validateProjectDateRange(name, from, to string) error {
	var fromT, toT time.Time
	var err error
	if from != "" {
		if fromT, err = time.Parse(dateOnlyLayout, from); err != nil {
			return apierror.InvalidValue(name+"From", from, "date", []string{"yyyy-MM-dd"})
		}
	}
	if to != "" {
		if toT, err = time.Parse(dateOnlyLayout, to); err != nil {
			return apierror.InvalidValue(name+"To", to, "date", []string{"yyyy-MM-dd"})
		}
	}
	if from != "" && to != "" && fromT.After(toT) {
		return &apierror.ValidationError{Msg: name + "From must not be after " + name + "To"}
	}
	return nil
}

// matchSLAConditionField returns the longest raw alias matching the front of
// token, the neutral field name it maps to, and the unconsumed remainder
// (the operator+value suffix) -- or ok=false when nothing in
// slaConditionFieldAliases matches at all (a field outside this engine's own
// case-policy vocabulary, e.g. an incident/escalation-only field -- left
// completely unmatched here, exactly as it would be against slacondition's
// own knownFields, so it still fails closed as OpUnknown downstream).
func matchSLAConditionField(token string) (neutral, rest string, ok bool) {
	bestRaw := ""
	bestNeutral := ""
	for _, alias := range slaConditionFieldAliases {
		if strings.HasPrefix(token, alias.raw) && len(alias.raw) > len(bestRaw) {
			bestRaw = alias.raw
			bestNeutral = alias.neutral
		}
	}
	if bestRaw == "" {
		return "", token, false
	}
	return bestNeutral, token[len(bestRaw):], true
}

// parseSNDateTime parses a ServiceNow datetime string, tolerating every
// format observed in production (snDateTimeLayouts). It tries each layout in
// order and returns on the first one that matches.
//
// Before this helper existed, a bare time.Parse(snCreatedOnLayout, ...) on one
// of these fields would return an error, and callers turned that into a 500 —
// even though the underlying SN write (case update, new comment) had already
// succeeded. See the case/comment PATCH and POST paths.
//
// callSite and field identify where the value came from, for the WARN logged
// when a fallback format (anything past the first) is the one that actually
// matched: this keeps upstream format drift visible/monitorable instead of
// silently masked. If no layout matches, the original snCreatedOnLayout error
// is returned unchanged — a genuinely malformed value still fails the request.
func parseSNDateTime(ctx context.Context, callSite, field, value string) (time.Time, error) {
	var firstErr error
	for i, l := range snDateTimeLayouts {
		t, err := time.Parse(l.layout, value)
		if err != nil {
			if i == 0 {
				firstErr = err
			}
			continue
		}
		if i > 0 {
			slog.WarnContext(ctx, fmt.Sprintf("sn date field in %s format, applied fallback parse", l.desc),
				"callSite", callSite, "field", field)
		}
		return t, nil
	}
	return time.Time{}, firstErr
}

// projectDateRange is one onboarding date filter's request field prefix and
// its inclusive yyyy-MM-dd bounds.
type projectDateRange struct {
	name, from, to string
}

// publishIncidentEscalationSignalTimeout bounds the publish calls that start
// and stop the incident call-escalation ladder. Same reasoning and value as
// publishIncidentCreatedTimeout: the incident is already updated in
// ServiceNow by the time either runs, so neither may fail the update.
const publishIncidentEscalationSignalTimeout = 5 * time.Second

// translateIncidentQueryCaseType handles the one case_type distinction
// Postgres cannot represent at all: Incident vs. Query. Both sys_ids decode
// to the identical work_item.type ('CASE'), so CaseFacts.CaseType can never
// tell them apart -- but severity can. Confirmed directly: Incident is case
// severity S0-S3, Query is S4, and case_severity_enum has exactly five
// values (migration 0023), so "not S4" and "S4" are complete,
// non-overlapping characterizations of the two. This swaps the clause's
// FIELD itself from case_type to priority, rather than translating the
// VALUE the way every other case_type sys_id does, because case_type alone
// has no value that could carry this distinction.
//
//	case_type=Incident-sysid  -> priorityINS0,S1,S2,S3
//	case_type!=Incident-sysid -> priorityNOT INS0,S1,S2,S3
//	case_type=Query-sysid     -> priority=S4
//	case_type!=Query-sysid    -> priority!=S4
//
// Incident's own pair uses membership (IN/NOT IN), not "!=S4"/"=S4", even
// though the two are equivalent for a case that actually HAS a severity:
// internal/slacondition's OpNotEqual treats a missing field as "not equal to
// anything" (true) -- correct for a genuinely absent value, but wrong here,
// since a non-case-type work item (engagement, service_request, ...) always
// has an empty severity and would then satisfy a positive "priority!=S4"
// Incident condition it has no business matching, registering a bogus clock
// after e.g. a case-to-engagement type transfer (ReviseCaseClocks). OpIn/
// OpNotIn both treat a missing field as "not a member"/"not excluded"
// respectively -- false and true -- which is what every caller here actually
// needs. Query's own pair keeps "=S4"/"!=S4": OpEqual already requires
// presence (false when absent, correctly never matching a severity-less
// item), and Query's negated form needing "true on absent" is itself
// correct (a severity-less item is certainly not a Query case).
//
// negated is whether the original clause was "!=" (true) or "=" (false).
// ok=false for any other value, so the caller falls back to the generic
// case_type value translation (translateSLAConditionValue).
//
// Not applied inside an IN/NOT IN value list: confirmed absent from every
// one of the 26 real, active case-policy rows (case_type there is only ever
// a chain of "="/"!=" clauses -- see 0250_sla_policy_case_condition_enums.sql),
// so decomposing a list member into a field-swapped predicate is left
// unimplemented rather than guessed at.
func translateIncidentQueryCaseType(value string, negated bool) (translated string, ok bool) {
	switch value {
	case slaIncidentCaseTypeSysID:
		if negated {
			return "priorityNOT INS0,S1,S2,S3", true
		}
		return "priorityINS0,S1,S2,S3", true
	case slaQueryCaseTypeSysID:
		if negated {
			return "priority!=S4", true
		}
		return "priority=S4", true
	default:
		return "", false
	}
}

// translateSLAConditionValue translates one clause's value according to
// field's own vocabulary. drop=true only for a malformed, empty value -- a
// confirmed, pre-existing artifact of the raw external data (migration
// 0258's own history), not something a real policy edit would ever produce
// going forward.
func translateSLAConditionValue(field, value string) (translated string, drop bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", true
	}
	switch field {
	case "state":
		if label, ok := slaCaseStateCodes[value]; ok {
			return label, false
		}
	case "priority":
		if label, ok := slaCaseSeverityCodes[value]; ok {
			return label, false
		}
	case "case_type":
		if name, ok := slaCaseTypeSysIDs[value]; ok {
			return name, false
		}
	case "product":
		if name, ok := slaProductSysIDs[value]; ok {
			return name, false
		}
	case "project_type":
		if name, ok := slaProjectTypeSysIDs[value]; ok {
			return name, false
		}
	}
	// No translation known for this value -- left exactly as it was (a
	// value already in its neutral spelling translates to itself; a value
	// in neither vocabulary is passed through unchanged and will simply
	// fail to match any real case, the same fail-closed outcome an
	// unrecognized field already has). Covers Hosting/Hosting Query/Hosting
	// Task (deliberately not in slaCaseTypeSysIDs at all -- see that map's
	// own doc comment): a positive clause against one of their raw sys_ids
	// can never equal a real, decoded CaseType value (always false), and a
	// negated one is vacuously true -- exactly "this policy branch is
	// permanently inert," which is the intended, product-decided outcome.
	return value, false
}

// translateSLAConditionValueList is translateSLAConditionValue applied to
// every comma-separated member of an IN/NOT IN clause's value list. A
// member this drops (a blank entry) is simply omitted from the translated
// list rather than dropping the whole clause -- a membership list with the
// other, real values intact is still meaningful, unlike a single-value
// equality clause with nothing left at all.
func translateSLAConditionValueList(field, raw string) (translated string, drop bool) {
	parts := strings.Split(raw, ",")
	kept := make([]string, 0, len(parts))
	for _, p := range parts {
		v, omit := translateSLAConditionValue(field, p)
		if omit {
			continue
		}
		kept = append(kept, v)
	}
	if len(kept) == 0 {
		return "", true
	}
	return strings.Join(kept, ","), false
}

// translateSLADateValue strips the external sync job's own
// "javascript:gs.dateGenerate('YYYY-MM-DD','HH:MM:SS')" literal-date wrapper
// down to the plain YYYY-MM-DD date internal/slacondition's OpGTE clause
// parses -- both real occurrences in the live data use a midnight time, so
// nothing is lost dropping the wrapper. A value with no such wrapper (already
// a plain date) passes through unchanged.
func translateSLADateValue(value string) string {
	value = strings.TrimSpace(value)
	const prefix = "javascript:gs.dateGenerate("
	if !strings.HasPrefix(value, prefix) {
		return value
	}
	inner := strings.TrimSuffix(value[len(prefix):], ")")
	first := strings.SplitN(inner, ",", 2)[0]
	return strings.Trim(strings.TrimSpace(first), "'\"")
}

// slaCaseSeverityCodes maps the external sync job's own numeric priority
// choice-list values to this database's case_severity_enum labels, for a
// case-targeting policy specifically (see slaCaseStateCodes' own doc
// comment on why these numeric vocabularies don't carry across entity
// types).
var slaCaseSeverityCodes = map[string]string{
	"14": "S0",
	"10": "S1",
	"11": "S2",
	"12": "S3",
	"13": "S4",
}

// slaCaseStateCodes maps the external sync job's own numeric case-state
// choice-list values to this database's case_state_enum labels -- the
// mapping is specific to a policy that targets the case work item type; the
// same numeric codes mean something else entirely on an
// incident/account-escalation policy's conditions, which this engine never
// evaluates (see isCasePolicy).
var slaCaseStateCodes = map[string]string{
	"1":    "OPEN",
	"3":    "CLOSED",
	"6":    "SOLUTION_PROPOSED",
	"10":   "WORK_IN_PROGRESS",
	"18":   "AWAITING_INFO",
	"1003": "WAITING_ON_WSO2",
	"1006": "REOPENED",
}

// slaCaseTypeSysIDs maps the external sync job's own case_type sys_ids to
// this engine's own CaseFacts.CaseType vocabulary. Hand-maintained, like
// every other sys_id-keyed lookup this codebase keeps as a Go map rather
// than a database table -- a case type added
// upstream with no entry here simply never matches any real case (fails
// closed), the same limitation that map already has.
//
// Deliberately NOT here: the Incident/Query sys_ids
// (slaIncidentCaseTypeSysID/slaQueryCaseTypeSysID) -- both decode to the
// identical "case" work_item.type and so cannot be told apart through this
// map at all; they're handled separately by translateIncidentQueryCaseType,
// which swaps the clause's field to priority instead. Also deliberately NOT
// here, by explicit product decision: Hosting/Hosting Query/Hosting Task
// (won't be maintained going forward), and slaAdminTaskCaseTypeSysID (see
// its own doc comment) -- all four fall through to
// translateSLAConditionValue's generic "no translation known" path, which
// passes them through as raw, untranslated text. A real CaseType value can
// never equal a raw sys_id, so every policy gated on one of these types is
// permanently inert (a positive clause always false, a negated one
// vacuously true) -- the intended outcome for each, achieved with no
// special-case code.
var slaCaseTypeSysIDs = map[string]string{
	"5aeff1201b74c210264c997a234bcb54": "service_request",
	"ab36479047ccf510a0a29cd3846d43ee": "security_report_analysis",
	"3b8b43311b58f010cb6898aebd4bcb8f": "announcement",
	"8f8fc2c41b0bd550d64e64a2604bcb38": "engagement",
}

var slaConditionFieldAliases = []slaConditionFieldAlias{
	{"project.u_project_type", "project_type"},
	{"project_type", "project_type"},
	{"u_case_type", "case_type"},
	{"case_type", "case_type"},
	{"u_wso2_response_comment", "cs_engineer_response_comment"},
	{"cs_engineer_response_comment", "cs_engineer_response_comment"},
	{"u_fix_eta_shared", "fix_eta_shared"},
	{"fix_eta_shared", "fix_eta_shared"},
	{"u_workaround_provided", "u_workaround_provided"},
	{"sys_created_on", "sys_created_on"},
	{"opened_at", "opened_at"},
	{"priority", "priority"},
	{"state", "state"},
	{"product", "product"},
	{"account", "account"},
}

const slaIncidentCaseTypeSysID = "8d4b87bd1b18f010cb6898aebd4bcb59"

// slaProductSysIDs maps every product sys_id this database's own "product"
// table carries (product.id uses the same dashed-sys_id-as-primary-key
// convention as project_type.id below) to its name. Mirrored here, rather
// than resolved with a database read at evaluation time, because this
// translator runs per clause, per policy, per case-lifecycle event -- a
// per-call database round trip for a handful of stable reference rows (this
// table changes about as often as a new product line ships) is not worth
// the latency. A sys_id added to the real table with no entry here fails
// closed (never matches), the same accepted limitation as slaCaseTypeSysIDs.
var slaProductSysIDs = map[string]string{
	"720bf91d1bf92010cb6898aebd4bcb10": "Asgardeo",
	"7bf5811d1b8ae210a002c9d3604bcbc8": "Bijira",
	"9c2f321a1b700350a002c9d3604bcb2d": "Devant",
	"6436091d1b8ae210a002c9d3604bcb45": "Devant",
	"c81ffe3a1bb6f610a002c9d3604bcb5c": "WSO2 API Manager",
	"487a6454c3e33210af2f404599013138": "WSO2 API Manager",
	"f699281c1b2b7654182c0dc5604bcb36": "WSO2 API Manager Analytics",
	"8399e05c1b2b7654182c0dc5604bcb23": "WSO2 API Platform for Kubernetes",
	"691b4f861b746010cb6898aebd4bcbc0": "WSO2 Developer Platform",
	"7e99281c1b2b7654182c0dc5604bcb38": "WSO2 Enterprise Integrator",
	"4c8f3efa1bb6f610a002c9d3604bcbe7": "WSO2 Identity Server",
	"4799e05c1b2b7654182c0dc5604bcb24": "WSO2 Identity Server Analytics",
	"4b99281c1b2b7654182c0dc5604bcb3d": "WSO2 Integrator: BI",
	"c399281c1b2b7654182c0dc5604bcb3b": "WSO2 Integrator: MI",
	"0f99281c1b2b7654182c0dc5604bcb3e": "WSO2 MI Monitoring Dashboard",
	"487a6454c3e33210af2f404599013137": "WSO2 MI Monitoring Dashboard",
	"0b99e05c1b2b7654182c0dc5604bcb25": "WSO2 Open Banking AM",
	"487a6454c3e33210af2f404599013136": "WSO2 Open Banking AM",
	"3299281c1b2b7654182c0dc5604bcb3a": "WSO2 Open Banking BI",
	"487a6454c3e33210af2f404599013129": "WSO2 Open Banking BI",
	"487a6454c3e33210af2f404599013127": "WSO2 Open Banking IAM",
	"ba99281c1b2b7654182c0dc5604bcb37": "WSO2 Open Banking IAM",
}

// slaProjectTypeSysIDs maps every project_type sys_id this database's own
// "project_type" table carries to its name -- see slaProductSysIDs' own doc
// comment for why this is a hand-maintained map rather than a live join.
var slaProjectTypeSysIDs = map[string]string{
	"2406c2724709d190a0a29cd3846d434e": "Platformer Subscription",
	"368a07bd1b18f010cb6898aebd4bcb27": "Development Support",
	"50b8332a1bfdf0106a67caa1604bcb8e": "Professional Services",
	"87a8676c1b347410cb6898aebd4bcb76": "Managed Cloud Subscription",
	"b567f5f21bec1d109871eac5624bcb62": "Cloud Support - Platformer",
	"bf1d3c401bac7610a002c9d3604bcb69": "Regular",
	"cb0b88af1bf4f81000ae86acdd4bcbba": "Evaluation Subscription",
	"cb4a87bd1b18f010cb6898aebd4bcb4f": "Subscription",
	"ccd8dc14477a0910a0a29cd3846d434c": "Cloud Evaluation Support",
	"e411f0a61b0205109871eac5624bcb4f": "Cloud Support",
	"f50ba53d1b4cdd10d64e64a2604bcb1f": "Internal",
}

const slaQueryCaseTypeSysID = "0d5b8fbd1b18f010cb6898aebd4bcba5"

// snDateTimeLayouts is the ordered, tolerant fallback chain parseSNDateTime
// tries: snCreatedOnLayout first (the overwhelmingly common case, and the
// fast path), then each known locale variant in the order they were
// discovered in production. Add a newly observed locale variant here rather
// than another sequential if/else branch.
var snDateTimeLayouts = []snDateTimeLayout{
	{snCreatedOnLayout, "canonical"},
	{snAltCreatedOnLayout, "alternate MM-DD-YYYY"},
	{snSlashCreatedOnLayout, "alternate DD/MM/YYYY"},
}

// slaConditionFieldAlias names one raw field spelling this translator
// recognizes and the neutral field name internal/slacondition's own
// knownFields expects it to become. Matched longest-prefix-first (same
// convention as slacondition's own matchField), so "project.u_project_type"
// is never shadowed by a shorter, unrelated prefix. A field already spelled
// in its neutral form translates to itself -- see translateSLACondition's
// own doc comment on idempotency.
type slaConditionFieldAlias struct {
	raw     string
	neutral string
}

// snAltCreatedOnLayout is an alternate datetime format ServiceNow occasionally
// returns instead of snCreatedOnLayout for the same fields (createdOn, updatedOn,
// resolvedOn, autoclosureStateTime, ...). Root cause (confirmed via Choreo prod
// logs): an SN-side script include reads these fields with
// GlideRecord.getDisplayValue(), which renders per session locale, instead of
// getValue(), which is always canonical ISO. Fixing that is out of scope here
// (the SN scoped app is shared with the live customer portal) — see
// parseSNDateTime, the Go-side tolerant parser that works around it.
const snAltCreatedOnLayout = "01-02-2006 15:04:05"

// snCreatedOnLayout is the datetime format used by the Choreo API.
const snCreatedOnLayout = "2006-01-02 15:04:05"

// snDateTimeLayout names one of the layouts parseSNDateTime tries, paired
// with the description logged when it's the one that ends up matching.
type snDateTimeLayout struct {
	layout string
	desc   string
}

// snSlashCreatedOnLayout is a third datetime format ServiceNow has started
// sending for these same fields: slash-separated, day-first (DD/MM/YYYY),
// e.g. "15/10/2026 13:48:20", seen on case comment creates. Same root cause as
// snAltCreatedOnLayout (GlideRecord.getDisplayValue() rendering per session
// locale instead of the canonical getValue()), just a different locale's
// date ordering/separator.
const snSlashCreatedOnLayout = "02/01/2006 15:04:05"

// caseSRETeam is the case's account SRE team: the case view's, else Postgres's, since the ServiceNow case response may omit it.
func caseSRETeam(ctx context.Context, resolve accountSRETeamResolver, cv domain.CaseView, logContext string) (id, name string) {
	if cv.AccountDetails != nil && cv.AccountDetails.SreTeam != nil && cv.AccountDetails.SreTeam.Name != "" {
		return cv.AccountDetails.SreTeam.ID, cv.AccountDetails.SreTeam.Name
	}
	if resolve == nil || cv.ProjectDetails == nil {
		return "", ""
	}
	id, name, err := resolve(ctx, cv.ProjectDetails.ID)
	if err != nil {
		slog.ErrorContext(ctx, logContext+": resolving account SRE team failed", "error", err)
		return "", ""
	}
	return id, name
}

// abtTeamLookupTimeout bounds caseABTTeam's Postgres lookup. Callers run it on their parent context, before (or
// outside) their publish timeout, so a slow Postgres costs ABT routing (the ABT is then unknown) and never the
// case event or its email. A var so tests can shorten it.
var abtTeamLookupTimeout = 2 * time.Second

// accountCRETeamResolver looks up the ABT a case routes to (CaseService.AccountCRETeam): viewTeam classified, else the
// CRE team of the account owning projectID; name "" with known true is no ABT, known false is unknown.
type accountCRETeamResolver func(ctx context.Context, projectID, viewTeam string) (name string, known bool, err error)

// caseABTTeam is the case's ABT for ABT case alert routing: the case view's CRE team, else Postgres's, since the
// ServiceNow case response may omit it; either way Postgres says whether that team is a CRE ABT. noABT is true only
// when the lookup worked and the account has no CRE team, or its CRE team is not a CRE ABT (it routes to the "No ABT
// assigned" spaces). A failed or inconclusive lookup keeps the case view's team, or is unknown ("", false) without
// one, so such a case reaches neither an ABT's nor a no-ABT space. It looks nothing up while the ABT fields are off
// (events.ABTFieldsEnabled), since they would be dropped. The lookup has its own abtTeamLookupTimeout; pass the
// caller's parent context, not its publish context.
func caseABTTeam(ctx context.Context, resolve accountCRETeamResolver, cv domain.CaseView, logContext string) (team string, noABT bool) {
	if !events.ABTFieldsEnabled() {
		return "", false
	}
	viewTeam := caseTeamName(cv)
	if resolve == nil || cv.ProjectDetails == nil || cv.ProjectDetails.ID == "" {
		return viewTeam, false
	}
	lookupCtx, cancel := context.WithTimeout(ctx, abtTeamLookupTimeout)
	defer cancel()
	name, known, err := resolve(lookupCtx, cv.ProjectDetails.ID, viewTeam)
	if err != nil {
		slog.WarnContext(ctx, logContext+": resolving account CRE team failed, ABT unknown", "projectId", cv.ProjectDetails.ID, "error", err)
		return viewTeam, false
	}
	if !known {
		return viewTeam, false
	}
	return name, name == ""
}

// fetchIncidentView applies fetch when there is one. A nil fetcher is reported
// as an error so the caller's existing "publish without escalation fields"
// branch handles both cases identically.
func fetchIncidentView(ctx context.Context, fetch incidentViewFetcher, id string) (domain.IncidentView, error) {
	if fetch == nil {
		return domain.IncidentView{}, fmt.Errorf("no incident view fetcher configured")
	}
	return fetch(ctx, id)
}
