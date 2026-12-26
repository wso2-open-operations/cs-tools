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
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/salesentity"
)

// resendInvitationCooldown bounds how often the same membership's invitation
// may be re-sent. The resend marker on the payload deliberately bypasses
// csm-notification-service's own already-sent guard, so without a cooldown
// here nothing at all stands between a double-clicked button and a person
// getting a mailbox full of invitations.
const resendInvitationCooldown = 5 * time.Minute

// salesforceMembershipWriteFailureEvent is the event_publish_failures.event_type
// under which a Salesforce write that outlived its transaction is recorded.
// See recordSalesforceOrphan for why that table rather than a new one.
const salesforceMembershipWriteFailureEvent = "salesforce.membership_write"

// SalesEntityMembershipWriteClient is the write half of the REST
// sales/sales-entity-service contract. Every method that creates something is
// preceded by a search: the endpoints are not idempotent, so searching first
// is the only thing that stops a retry (or a previously orphaned record)
// turning into a duplicate Salesforce row.
type SalesEntityMembershipWriteClient interface {
	// GetContact reads a Contact by its Salesforce Id. A membership we
	// already hold ids for is resolved through this rather than through
	// SearchContactByEmail: the linked Contact's own address may differ
	// from the address the membership was invited under (see
	// domain.UserContactAccess.ContactRecordEmail), and searching by the
	// invited address would then miss the real record.
	GetContact(ctx context.Context, id string) (salesentity.Contact, error)
	// GetProjectContact reads a membership by its Salesforce Id; the
	// deferred write's completion uses it to read back what Sales Entity
	// wrote. *salesentity.Client has it.
	GetProjectContact(ctx context.Context, id string) (salesentity.ProjectContact, error)
	SearchContactByEmail(ctx context.Context, email string) (salesentity.Contact, bool, error)
	CreateContact(ctx context.Context, in salesentity.CreateContactInput) (salesentity.Contact, error)
	SearchProjectContact(ctx context.Context, projectSfID, contactSfID string) (salesentity.ProjectContact, bool, error)
	CreateProjectContact(ctx context.Context, in salesentity.CreateProjectContactInput) (salesentity.ProjectContact, error)
	UpdateProjectContact(ctx context.Context, membershipSfID string, state *string, roles *[]string) (salesentity.ProjectContact, error)
}

// MembershipWriteDeps bundles what the portal membership writes need.
type MembershipWriteDeps struct {
	Memberships repository.ProjectMembershipRepository
	Steps       repository.OnboardingStepRepository
	SalesEntity SalesEntityMembershipWriteClient
	// Publisher may be nil (Event Hub unconfigured). An invitation then
	// writes both systems and sends no email; a resend, whose only effect is
	// the event, reports 503 instead of silently doing nothing.
	Publisher EventPublisherService
	// Failures may be nil (no pool, which cannot happen for this service,
	// or simply unwired). A Salesforce write that outlived its transaction
	// is then logged rather than recorded.
	Failures EventPublishFailureService
	Access   AccessService
	// Invitations checks an invitation before anything is written. May be
	// nil, in which case invitations are not checked beyond the request's
	// own shape.
	Invitations InvitationValidator
	// Admins says whether a customer caller is an account admin; nil refuses every customer.
	Admins repository.AccountAdminRepository
	// UserCache may be nil (Redis unconfigured). Otherwise every committed
	// write drops the affected user's cached profile.
	UserCache UserCacheInvalidator
	// WriteRequests and SalesforceWritePublisher together turn on the
	// deferred Salesforce write (see project_membership_deferred_write.go):
	// an invitation that finds sales-entity-service unavailable is committed
	// locally, recorded in salesforce_write_request, and published for this
	// service's own consumer to finish. Either nil means an outage fails
	// the invitation with 503 as before.
	WriteRequests            repository.SalesforceWriteRequestRepository
	SalesforceWritePublisher EventPublisherService
	// Partners answers which accounts partner the project's, read at
	// deferral time so the command can carry the accounts an existing
	// contact may be adopted from. Required when the two above are set.
	Partners repository.AccountPartnerRepository
	// InternalMembers adds people to projects with no Salesforce record. Nil
	// refuses every invitation to such a project.
	InternalMembers repository.InternalMembershipRepository
}

type projectMembershipWriteService struct {
	deps MembershipWriteDeps
}

// NewInternalMemberService constructs the service behind the internal-member
// routes. It needs no Salesforce connection and no feature flag: it only
// touches projects whose account is internal, and refuses every other.
func NewInternalMemberService(deps MembershipWriteDeps) InternalMemberService {
	return &projectMembershipWriteService{deps: deps}
}

// NewProjectMembershipWriteService constructs a ProjectMembershipWriteService.
//
// THE WRITE ORDERING, in one place, because every method below depends on it:
//
//  1. Open the database transaction, read the project and its account, and
//     the membership that may already be there.
//  2. Write Salesforce inside that transaction, searching before every
//     create so an existing record is adopted rather than duplicated.
//  3. Write the rows through the existing membership upsert.
//  4. Commit.
//
// Salesforce has no transaction: once its write returns it is final. The
// database does, and its rollback is free — so the participant that can be
// undone goes last. Anything that fails before the commit leaves both systems
// exactly as they were, and the caller gets an error. The one residue is a
// commit that fails after Salesforce succeeded, leaving a Salesforce record
// with no row; the search-first rule means the next write adopts it instead
// of making a second, and recordSalesforceOrphan makes it visible meanwhile.
// That same rule is also why an accidental hand edit in Salesforce is
// absorbed rather than duplicated.
func NewProjectMembershipWriteService(deps MembershipWriteDeps) ProjectMembershipWriteService {
	return &projectMembershipWriteService{deps: deps}
}

// msgNotAccountAdmin refuses a customer who can see the project but isn't an account admin.
const msgNotAccountAdmin = "only an account admin can manage this project's contacts"

// authorizeMembershipWrite allows trusted callers, and customers REGISTERED on the project who hold
// customer_admin/partner_admin. For a customer it returns their email, used as the inviter.
func (s *projectMembershipWriteService) authorizeMembershipWrite(ctx context.Context, projectID string) (customerEmail string, err error) {
	scope, err := authorizeProject(ctx, s.deps.Access, projectID)
	if err != nil {
		return "", err
	}
	if scope.Unrestricted {
		return "", nil
	}
	email := strings.TrimSpace(scope.ViewerEmail)
	if email == "" || s.deps.Admins == nil {
		return "", &apierror.ForbiddenError{Msg: msgNotAccountAdmin}
	}
	isAdmin, err := s.deps.Admins.HoldsAccountAdminRole(ctx, email)
	if err != nil {
		return "", err
	}
	if s.deps.InternalMembers != nil {
		// On an internal project, admin is that project's Admin group alone: the
		// account-wide role does not count there, and a registered Admin member
		// of this very project may manage its contacts without it.
		internal, err := s.deps.InternalMembers.IsInternalProject(ctx, projectID)
		if err != nil {
			return "", err
		}
		if internal {
			if isAdmin, err = s.deps.InternalMembers.IsProjectAdmin(ctx, projectID, email); err != nil {
				return "", err
			}
		}
	}
	if !isAdmin {
		return "", &apierror.ForbiddenError{Msg: msgNotAccountAdmin}
	}
	return email, nil
}

// Membership write operation names. They key the caller-facing message a
// missing Salesforce link produces and label the server-side log lines.
const (
	membershipOpInvite      = "invite"
	membershipOpUpdateRoles = "update-roles"
	membershipOpDeactivate  = "deactivate"
	membershipOpResend      = "resend-invitation"
)

// membershipNotLinkedMessages is what the caller is told when a write cannot
// go ahead because a row it depends on carries no Salesforce id. It is
// deliberately generic: the missing id is a data-migration gap on our side,
// the person clicking the button can do nothing about it, and naming the
// table or the column would only leak how the system is put together. The
// real cause is logged with the ids (see requireSalesforceLinks).
var membershipNotLinkedMessages = map[string]string{
	membershipOpInvite:      "This contact can't be added to the project right now. Please contact Choreo Labs support.",
	membershipOpUpdateRoles: "This contact can't be updated right now. Please contact Choreo Labs support.",
	membershipOpDeactivate:  "This contact can't be removed right now. Please contact Choreo Labs support.",
	membershipOpResend:      "This invitation can't be re-sent right now. Please contact Choreo Labs support.",
}

// membershipNotLinkedError logs why a membership write was refused for a
// missing Salesforce id and returns the caller-safe 409 for it.
//
// 409 rather than 400, 404 or 503: the request itself is well-formed (not
// 400), the project and the membership do exist (not 404), and retrying will
// not help until the data is fixed (not 503, whose message writeServiceError
// replaces with "try again later"). What stands in the way is the current
// state of the rows, which is what 409 means -- and ConflictError's message
// reaches the caller verbatim, which the portals already pass through.
//
// The address is not logged: the ids identify the row without putting a
// person's e-mail in the log.
func membershipNotLinkedError(ctx context.Context, operation, projectID string, missing []string, ids ...any) error {
	args := append([]any{"operation", operation, "projectId", projectID, "missing", missing}, ids...)
	slog.ErrorContext(ctx, "membership write refused: a row it depends on has no Salesforce id", args...)
	msg, ok := membershipNotLinkedMessages[operation]
	if !ok {
		msg = membershipNotLinkedMessages[membershipOpUpdateRoles]
	}
	return &apierror.ConflictError{Msg: msg}
}

// requireSalesforceLinks refuses a write whose project, account or existing
// membership is missing a Salesforce id it needs, BEFORE any Salesforce call.
//
// Without it the write does not fail cleanly. A project with an empty sf_id
// reaches Salesforce and is refused there with an internal validation
// message, possibly after a Contact has already been created. An existing
// membership with no sf_id is looked up by (project, contact) instead, and
// when that misses a brand new Project_Contact__c is created -- for a
// deactivation, a new DEACTIVATED record beside the real one. An existing
// membership whose Contact id is missing falls back to the address search
// and can end in a second Contact. Every one of those is a data-migration
// gap that a support engineer has to fix; none is something the write
// should paper over.
func requireSalesforceLinks(ctx context.Context, operation string, wc repository.MembershipWriteContext) error {
	var missing []string
	if strings.TrimSpace(wc.Target.ProjectSfID) == "" {
		missing = append(missing, "project.sf_id")
	}
	if strings.TrimSpace(wc.Target.AccountID) == "" || strings.TrimSpace(wc.Target.AccountSfID) == "" {
		missing = append(missing, "account.sf_id")
	}
	ids := []any{"projectSfId", wc.Target.ProjectSfID, "accountId", wc.Target.AccountID, "accountSfId", wc.Target.AccountSfID}
	if wc.Existing != nil {
		if strings.TrimSpace(wc.Existing.MembershipSfID) == "" {
			missing = append(missing, "project_contact.sf_id")
		}
		if strings.TrimSpace(wc.Existing.ContactSfID) == "" {
			missing = append(missing, "account_contact.sf_id")
		}
		ids = append(ids, "projectContactId", wc.Existing.ProjectContactID,
			"membershipSfId", wc.Existing.MembershipSfID, "contactSfId", wc.Existing.ContactSfID)
	}
	if len(missing) == 0 {
		return nil
	}
	return membershipNotLinkedError(ctx, operation, wc.Target.ProjectID, missing, ids...)
}

// Invite implements ProjectMembershipWriteService.
func (s *projectMembershipWriteService) Invite(ctx context.Context, projectID string, req domain.CreateProjectMembershipRequest) (domain.ProjectMembership, error) {
	customerEmail, err := s.authorizeMembershipWrite(ctx, projectID)
	if err != nil {
		return domain.ProjectMembership{}, err
	}
	if customerEmail != "" {
		req.InviterEmail = customerEmail
	}
	email, err := normalizeMembershipEmail(req.Email)
	if err != nil {
		return domain.ProjectMembership{}, err
	}
	roles, err := canonicalSalesforceRoles(req.Roles)
	if err != nil {
		return domain.ProjectMembership{}, err
	}
	internal, err := s.isInternalProject(ctx, projectID)
	if err != nil {
		return domain.ProjectMembership{}, err
	}
	if internal {
		if req.IsCsIntegrationUser {
			return domain.ProjectMembership{}, &apierror.ValidationError{Msg: "isCsIntegrationUser does not apply to an internal project"}
		}
		if err := checkInternalProjectRoles(roles); err != nil {
			return domain.ProjectMembership{}, err
		}
		return s.inviteInternalUser(ctx, projectID, email, req.FirstName, req.LastName, roles)
	}
	if len(roles) == 0 && !req.IsCsIntegrationUser {
		// Cheap early reject, before any Salesforce call: a roleless invite
		// for a brand-new address with the integration flag off is always a
		// mistake, and ValidateContactType (below) only runs after
		// CreateContact -- too late to stop a real Salesforce contact (and
		// its downstream sync into ServiceNow/CSM) from being created for a
		// request that was going to be rejected anyway. ValidateContactType
		// still runs later for the one case this can't catch: an existing
		// contact whose *resolved* Salesforce classification disagrees with
		// the caller's own IsCsIntegrationUser claim.
		return domain.ProjectMembership{}, &apierror.ValidationError{Msg: "roles must contain at least one role"}
	}

	var written salesforceWriteRecord
	// deferredIntent is set when the Salesforce half was deferred (see
	// deferInvite below); the response then says so instead of carrying ids.
	var deferredIntent *domain.SalesforceWriteIntent
	// deferredTarget is the project/account the deferred write lands on; the
	// command carries their Salesforce ids for sales-entity-service.
	var deferredTarget domain.MembershipWriteTarget
	res, err := s.deps.Memberships.UpsertWithin(ctx, projectID, email, func(ctx context.Context, wc repository.MembershipWriteContext) (domain.SalesforceMembershipUpsert, domain.UpsertOnboardingStepRequest, error) {
		state := domain.MembershipStateInvited
		if wc.Existing != nil {
			if !strings.EqualFold(wc.Existing.State, domain.MembershipStateDeactivated) {
				return domain.SalesforceMembershipUpsert{}, domain.UpsertOnboardingStepRequest{},
					&apierror.ConflictError{Msg: "this address is already a contact on the project; change their roles instead"}
			}
			// Bringing a deactivated contact back is a re-invitation, which
			// is a distinct Salesforce state and a distinct email.
			state = domain.MembershipStateReInvited
		}
		if err := requireSalesforceLinks(ctx, membershipOpInvite, wc); err != nil {
			return domain.SalesforceMembershipUpsert{}, domain.UpsertOnboardingStepRequest{}, err
		}
		// deferInvite is the fallback for a Salesforce outage: commit the
		// rows without ids plus a request row, and let the consumer finish
		// (project_membership_deferred_write.go). Only an outage, only a
		// first invitation; anything else is returned as the error it is.
		deferInvite := func(cause error) (domain.SalesforceMembershipUpsert, domain.UpsertOnboardingStepRequest, error) {
			if !s.canDeferInvite(ctx, wc, cause) {
				return domain.SalesforceMembershipUpsert{}, domain.UpsertOnboardingStepRequest{}, cause
			}
			// The accounts the consumer may adopt an existing contact from
			// and whose domain lists may admit the address: the project's
			// and its partners, from this database. Without them the
			// consumer cannot run the invitation checks, so a failed read
			// fails the invitation rather than deferring it unchecked.
			allowed := []string{wc.Target.AccountSfID}
			if s.deps.Partners != nil {
				partners, perr := s.deps.Partners.PartnerAccountSfIDs(ctx, wc.Target.AccountID)
				if perr != nil {
					return domain.SalesforceMembershipUpsert{}, domain.UpsertOnboardingStepRequest{}, perr
				}
				allowed = append(allowed, partners...)
			}
			slog.WarnContext(ctx, "membership write: Salesforce unavailable; deferring the invitation's Salesforce half",
				"projectId", projectID, "allowedAccounts", len(allowed), "err", cause)
			deferredTarget = wc.Target
			deferredIntent = &domain.SalesforceWriteIntent{
				Email:               email,
				FirstName:           strings.TrimSpace(req.FirstName),
				LastName:            strings.TrimSpace(req.LastName),
				Roles:               roles,
				State:               state,
				IsCsIntegrationUser: req.IsCsIntegrationUser,
				InviterEmail:        req.InviterEmail,
				AllowedAccountSfIDs: allowed,
			}
			// No onboarding step: the ledger is keyed by the membership id
			// this write does not have yet (the repository skips a blank).
			return deferredInviteUpsert(wc, *deferredIntent), domain.UpsertOnboardingStepRequest{}, nil
		}
		if s.deps.Invitations != nil {
			// Before any Salesforce write: a refused invitation must leave
			// both systems exactly as they were. The checks read Salesforce,
			// so an outage surfaces here first; the consumer re-runs them.
			if err := s.deps.Invitations.Validate(ctx, wc.Target, email, req.InviterEmail); err != nil {
				return deferInvite(err)
			}
		}
		in, rec, err := s.writeSalesforce(ctx, wc, salesforceWriteIntent{
			Email:               email,
			FirstName:           strings.TrimSpace(req.FirstName),
			LastName:            strings.TrimSpace(req.LastName),
			IsCsIntegrationUser: req.IsCsIntegrationUser,
			Roles:               roles,
			State:               state,
			SetRoles:            true,
			SetState:            true,
			ValidateContactType: func(isIntegrationUser bool) error {
				if len(roles) == 0 && !isIntegrationUser {
					// An invitation granting nothing is a mistake, not a
					// valid state: the person would be provisioned an
					// identity and see an empty portal. A role change may
					// legitimately clear the list (see UpdateRoles); a first
					// invitation may not -- except for a genuine CS
					// integration user (Salesforce's own classification,
					// resolved above -- not merely the caller's claim, which
					// could otherwise be used to invite an existing, real
					// human contact with no roles), which by definition gets
					// no Asgardeo identity and no invitation e-mail, so
					// "sees an empty portal" never applies to it.
					return &apierror.ValidationError{Msg: "roles must contain at least one role"}
				}
				return nil
			},
		})
		if err != nil {
			return deferInvite(err)
		}
		if rec.StoredState == domain.MembershipStateRegistered {
			// The contact has signed in before, so Salesforce saved REGISTERED;
			// store that too, so the echo finds no INVITED -> REGISTERED Welcome.
			in.State, rec.State = rec.StoredState, rec.StoredState
		}
		written = rec
		return in, membershipStep(in, rec), nil
	})
	if err != nil {
		if deferredIntent != nil && errors.Is(err, repository.ErrMembershipCommitFailed) {
			// Nothing reached Salesforce, so there is no orphan to record:
			// the rows and the request row rolled back together.
			slog.ErrorContext(ctx, "membership write: deferred invitation did not commit", "projectId", projectID, "err", err)
			return domain.ProjectMembership{}, &apierror.ServiceUnavailableError{Msg: "the change could not be saved; please try again"}
		}
		return domain.ProjectMembership{}, s.handleWriteError(ctx, membershipOpInvite, projectID, email, written, err)
	}
	invalidateUser(ctx, s.deps.UserCache, res.UserID, email)

	if deferredIntent != nil {
		s.publishDeferredWrite(ctx, res.SalesforceWriteRequestID, res.ProjectID, res.ProjectContactID, *deferredIntent, deferredTarget)
		return domain.ProjectMembership{
			ProjectID:        res.ProjectID,
			ProjectContactID: res.ProjectContactID,
			UserID:           res.UserID,
			Email:            email,
			State:            deferredIntent.State,
			Roles:            roles,
			SalesforceSync:   domain.SalesforceSyncPending,
		}, nil
	}

	membership := domain.ProjectMembership{
		ProjectID:        res.ProjectID,
		ProjectContactID: res.ProjectContactID,
		MembershipSfID:   written.MembershipSfID,
		ContactSfID:      written.ContactSfID,
		UserID:           res.UserID,
		Email:            email,
		State:            written.State,
		Roles:            roles,
	}
	// The portal write is the ORIGIN of this invitation, so it is the thing
	// that publishes. The Salesforce echo that follows finds the row already
	// there and stays silent (see the ingest's echo suppression), which is
	// what keeps one invitation to one email.
	s.publishInvited(ctx, membership, written, false, false)
	return membership, nil
}

// isInternalProject reports whether the project has no Salesforce record.
func (s *projectMembershipWriteService) isInternalProject(ctx context.Context, projectID string) (bool, error) {
	if s.deps.InternalMembers == nil {
		return false, nil
	}
	return s.deps.InternalMembers.IsInternalProject(ctx, projectID)
}

// internalActor is who an internal-project write is recorded as.
func internalActor(ctx context.Context) string {
	if id := auth.IdentityFromContext(ctx); id.UserEmail != "" {
		return id.UserEmail
	}
	return domain.PortalMembershipWriteActor
}

// inviteInternalUser invites someone to a project with no Salesforce record.
// Only an address in an allowed domain is accepted. The invitation is stored
// in this database alone and mailed through the usual project_contact.invited
// event, keyed by the membership's own id since there is no Salesforce one.
func (s *projectMembershipWriteService) inviteInternalUser(ctx context.Context, projectID, email, firstName, lastName string, roles []string) (domain.ProjectMembership, error) {
	if len(roles) == 0 {
		return domain.ProjectMembership{}, &apierror.ValidationError{Msg: "roles must contain at least one role"}
	}
	allowed, err := s.deps.InternalMembers.AllowedInvitationDomains(ctx)
	if err != nil {
		return domain.ProjectMembership{}, err
	}
	if !emailInDomains(email, allowed) {
		return domain.ProjectMembership{}, &apierror.ValidationError{Msg: msgInternalDomainNotAllowed}
	}
	groups, _ := mapProjectGroups(roles)
	added, err := s.deps.InternalMembers.InviteInternalMember(ctx, domain.InternalInvite{
		ProjectID: projectID, Email: email, FirstName: strings.TrimSpace(firstName), LastName: strings.TrimSpace(lastName),
		Groups: groups, Actor: internalActor(ctx),
	})
	if err != nil {
		return domain.ProjectMembership{}, err
	}
	invalidateUser(ctx, s.deps.UserCache, added.UserID, email)
	membership := domain.ProjectMembership{
		ProjectID:        added.ProjectID,
		ProjectContactID: added.ProjectContactID,
		MembershipSfID:   domain.InternalMembershipKey(added.ProjectContactID),
		UserID:           added.UserID,
		Email:            email,
		State:            added.State,
		Roles:            roles,
	}
	// Greet them by the name the user already has: an existing user's stored
	// name is kept, so the typed one (often empty) would leave the email saying
	// "Hi <email prefix>".
	givenName, familyName := strings.TrimSpace(added.FirstName), strings.TrimSpace(added.LastName)
	if givenName == "" && familyName == "" {
		givenName, familyName = strings.TrimSpace(firstName), strings.TrimSpace(lastName)
	}
	s.publishInvited(ctx, membership, salesforceWriteRecord{
		GivenName: givenName, FamilyName: familyName,
		ProjectName: added.ProjectName, ProjectKey: added.ProjectKey, LastModifiedOn: time.Now(),
	}, false, true)
	return membership, nil
}

// deactivateInternalMember deactivates a contact of a project with no
// Salesforce record, in this database alone.
// A ref naming a row id changes exactly that row.
func (s *projectMembershipWriteService) deactivateInternalMember(ctx context.Context, projectID string, ref membershipRef) error {
	var changed domain.InternalMember
	var err error
	if ref.projectContactID != "" {
		changed, err = s.deps.InternalMembers.DeactivateInternalMemberByID(ctx, projectID, ref.projectContactID, internalActor(ctx))
	} else {
		changed, err = s.deps.InternalMembers.DeactivateInternalMember(ctx, projectID, ref.email, internalActor(ctx))
		changed.Email = ref.email
	}
	if err != nil {
		return err
	}
	invalidateUser(ctx, s.deps.UserCache, changed.UserID, changed.Email)
	return nil
}

// msgNotInternalProject is the refusal when an internal-only call names a
// project that has a Salesforce record.
const msgNotInternalProject = "this project is not an internal project"

// AddInternalMember implements InternalMemberService.
func (s *projectMembershipWriteService) AddInternalMember(ctx context.Context, projectID string, req domain.CreateProjectMembershipRequest) (domain.ProjectMembership, error) {
	if _, err := s.authorizeMembershipWrite(ctx, projectID); err != nil {
		return domain.ProjectMembership{}, err
	}
	email, err := normalizeMembershipEmail(req.Email)
	if err != nil {
		return domain.ProjectMembership{}, err
	}
	roles, err := canonicalSalesforceRoles(req.Roles)
	if err != nil {
		return domain.ProjectMembership{}, err
	}
	if err := s.requireInternalProject(ctx, projectID); err != nil {
		return domain.ProjectMembership{}, err
	}
	if req.IsCsIntegrationUser {
		return domain.ProjectMembership{}, &apierror.ValidationError{Msg: "isCsIntegrationUser does not apply to an internal project"}
	}
	if err := checkInternalProjectRoles(roles); err != nil {
		return domain.ProjectMembership{}, err
	}
	return s.inviteInternalUser(ctx, projectID, email, req.FirstName, req.LastName, roles)
}

// RemoveInternalMember implements InternalMemberService.
func (s *projectMembershipWriteService) RemoveInternalMember(ctx context.Context, projectID, email string) error {
	if _, err := s.authorizeMembershipWrite(ctx, projectID); err != nil {
		return err
	}
	normalized, err := normalizeMembershipEmail(email)
	if err != nil {
		return err
	}
	if err := s.requireInternalProject(ctx, projectID); err != nil {
		return err
	}
	return s.deactivateInternalMember(ctx, projectID, membershipRef{email: normalized})
}

// UpdateInternalMemberRoles implements InternalMemberService. Unlike the
// Salesforce-backed UpdateRoles it needs at least one role, as an invitation
// does: an empty list would strip every project group.
func (s *projectMembershipWriteService) UpdateInternalMemberRoles(ctx context.Context, projectID string, req domain.UpdateInternalMembershipRolesRequest) (domain.ProjectMembership, error) {
	if _, err := s.authorizeMembershipWrite(ctx, projectID); err != nil {
		return domain.ProjectMembership{}, err
	}
	email, err := normalizeMembershipEmail(req.Email)
	if err != nil {
		return domain.ProjectMembership{}, err
	}
	roles, err := canonicalSalesforceRoles(req.Roles)
	if err != nil {
		return domain.ProjectMembership{}, err
	}
	if len(roles) == 0 {
		return domain.ProjectMembership{}, &apierror.ValidationError{Msg: "roles must contain at least one role"}
	}
	if err := s.requireInternalProject(ctx, projectID); err != nil {
		return domain.ProjectMembership{}, err
	}
	if err := checkInternalProjectRoles(roles); err != nil {
		return domain.ProjectMembership{}, err
	}
	return s.updateInternalRoles(ctx, projectID, membershipRef{email: email}, roles)
}

// checkInternalProjectRoles refuses any role but Portal user and Admin on an
// internal project. The Customer Portal only offers those two; this is the same
// rule on the server so a direct API call cannot give a person Security Contact
// or Lead there. roles are already in Salesforce's own spelling.
func checkInternalProjectRoles(roles []string) error {
	for _, r := range roles {
		if r != sfRoleLabelPortalUser && r != sfRoleLabelAdmin {
			return &apierror.ValidationError{Msg: fmt.Sprintf("role %q is not available on an internal project; use %q or %q", r, sfRoleLabelPortalUser, sfRoleLabelAdmin)}
		}
	}
	return nil
}

// requireInternalProject refuses a project that has a Salesforce record.
func (s *projectMembershipWriteService) requireInternalProject(ctx context.Context, projectID string) error {
	internal, err := s.isInternalProject(ctx, projectID)
	if err != nil {
		return err
	}
	if !internal {
		return &apierror.ValidationError{Msg: msgNotInternalProject}
	}
	return nil
}

// updateInternalRoles changes the roles of a contact of a project with no
// Salesforce record, in this database alone.
// A ref naming a row id changes exactly that row.
func (s *projectMembershipWriteService) updateInternalRoles(ctx context.Context, projectID string, ref membershipRef, roles []string) (domain.ProjectMembership, error) {
	groups, _ := mapProjectGroups(roles)
	var changed domain.InternalMember
	var err error
	if ref.projectContactID != "" {
		changed, err = s.deps.InternalMembers.SetInternalMemberGroupsByID(ctx, projectID, ref.projectContactID, groups, internalActor(ctx))
	} else {
		changed, err = s.deps.InternalMembers.SetInternalMemberGroups(ctx, projectID, ref.email, groups, internalActor(ctx))
		changed.Email = ref.email
	}
	if err != nil {
		return domain.ProjectMembership{}, err
	}
	email := changed.Email
	invalidateUser(ctx, s.deps.UserCache, changed.UserID, email)
	return domain.ProjectMembership{
		ProjectID:        changed.ProjectID,
		ProjectContactID: changed.ProjectContactID,
		MembershipSfID:   domain.InternalMembershipKey(changed.ProjectContactID),
		UserID:           changed.UserID,
		Email:            email,
		State:            changed.State,
		Roles:            roles,
	}, nil
}

// validateInternalInvitation is the dry run of inviteInternalUser: the same
// domain and existing-contact rules, with nothing written.
func (s *projectMembershipWriteService) validateInternalInvitation(ctx context.Context, projectID, email string) (domain.ProjectMembershipValidation, error) {
	allowed, err := s.deps.InternalMembers.AllowedInvitationDomains(ctx)
	if err != nil {
		return domain.ProjectMembershipValidation{}, err
	}
	if !emailInDomains(email, allowed) {
		return refusedInvitation(&apierror.ValidationError{Msg: msgInternalDomainNotAllowed})
	}
	var result domain.ProjectMembershipValidation
	existing, err := s.deps.Memberships.GetMembershipByEmail(ctx, projectID, email)
	var notFound *apierror.NotFoundError
	switch {
	case errors.As(err, &notFound):
	case err != nil:
		return domain.ProjectMembershipValidation{}, err
	case !strings.EqualFold(existing.State, domain.MembershipStateDeactivated):
		return refusedInvitation(&apierror.ConflictError{Msg: msgAlreadyProjectContact})
	default:
		result.ExistingMembershipState = existing.State
	}
	result.Valid = true
	return result, nil
}

// emailInDomains reports whether the address belongs to one of the domains.
func emailInDomains(email string, domains []string) bool {
	at := strings.LastIndex(email, "@")
	if at < 0 {
		return false
	}
	return slices.Contains(domains, strings.ToLower(email[at+1:]))
}

// msgInternalDomainNotAllowed is the refusal for an address outside the
// domains an internal project may invite.
const msgInternalDomainNotAllowed = "this email domain cannot be invited to an internal project"

// msgAlreadyProjectContact is the refusal for inviting somebody who is
// already an active contact on the project.
const msgAlreadyProjectContact = "this address is already a contact on the project; change their roles instead"

// ValidateInvitation implements ProjectMembershipWriteService.
//
// It makes Invite's decisions and none of its writes: the same caller gate,
// the same input checks, the same "already an active contact" rule and the
// same InvitationValidator, run against the project and membership read
// outside any transaction. No Salesforce record is created or changed, no
// row is written and no event is published, so a portal can ask it before
// every invitation without side effects.
//
// The answer can go stale between this call and the invitation (somebody
// else may invite the same person, or an account's domain list may change);
// Invite checks everything again, so this is advice to the person inviting,
// never a guarantee.
func (s *projectMembershipWriteService) ValidateInvitation(ctx context.Context, projectID string, req domain.ValidateProjectMembershipRequest) (domain.ProjectMembershipValidation, error) {
	customerEmail, err := s.authorizeMembershipWrite(ctx, projectID)
	if err != nil {
		return domain.ProjectMembershipValidation{}, err
	}
	if customerEmail != "" {
		req.InviterEmail = customerEmail
	}
	email, err := normalizeMembershipEmail(req.Email)
	if err != nil {
		return domain.ProjectMembershipValidation{}, err
	}

	if internal, err := s.isInternalProject(ctx, projectID); err != nil {
		return domain.ProjectMembershipValidation{}, err
	} else if internal {
		return s.validateInternalInvitation(ctx, projectID, email)
	}

	wc, err := s.deps.Memberships.ResolveWriteContext(ctx, projectID, email)
	if err != nil {
		return domain.ProjectMembershipValidation{}, err
	}
	var result domain.ProjectMembershipValidation
	if wc.Existing != nil {
		if !strings.EqualFold(wc.Existing.State, domain.MembershipStateDeactivated) {
			return refusedInvitation(&apierror.ConflictError{Msg: msgAlreadyProjectContact})
		}
		result.ExistingMembershipState = wc.Existing.State
	}
	// Same guard as Invite, before the validator reads Salesforce with these
	// ids. Answered as an INVALID refusal (not CONFLICT, which callers show as
	// "already a contact"), carrying Invite's generic support message.
	if err := requireSalesforceLinks(ctx, membershipOpInvite, wc); err != nil {
		var conflict *apierror.ConflictError
		if errors.As(err, &conflict) {
			return domain.ProjectMembershipValidation{Reason: domain.MembershipValidationInvalid, Message: conflict.Msg}, nil
		}
		return domain.ProjectMembershipValidation{}, err
	}
	if s.deps.Invitations != nil {
		if err := s.deps.Invitations.Validate(ctx, wc.Target, email, req.InviterEmail); err != nil {
			return refusedInvitation(err)
		}
	}

	contact, found, err := s.invitationContact(ctx, wc, email)
	if err != nil {
		return domain.ProjectMembershipValidation{}, err
	}
	if found {
		result.ExistingContact = validatedInvitee(contact)
	}
	result.Valid = true
	return result, nil
}

// invitationContact finds the Salesforce contact an invitation would adopt,
// so the caller can show the person inviting the name Salesforce already
// holds. Like writeSalesforce, a membership that already carries a contact
// id is resolved by that id, and by address when the id is stale or absent.
// The validator has already refused an address with more than one contact.
func (s *projectMembershipWriteService) invitationContact(ctx context.Context, wc repository.MembershipWriteContext, email string) (salesentity.Contact, bool, error) {
	if wc.Existing != nil && strings.TrimSpace(wc.Existing.ContactSfID) != "" {
		c, err := s.deps.SalesEntity.GetContact(ctx, wc.Existing.ContactSfID)
		if err == nil {
			return c, true, nil
		}
		slog.WarnContext(ctx, "invitation dry run: linked contact not readable by id, searching by address",
			"contactSfId", wc.Existing.ContactSfID, "err", err)
	}
	return s.deps.SalesEntity.SearchContactByEmail(ctx, email)
}

// refusedInvitation turns an invitation check's refusal into a dry-run
// answer. Only the three refusals an invitation can meet become an answer;
// anything else (Salesforce or the database being unavailable, say) is the
// check failing, and stays an error.
func refusedInvitation(err error) (domain.ProjectMembershipValidation, error) {
	var (
		conflict  *apierror.ConflictError
		forbidden *apierror.ForbiddenError
		invalid   *apierror.ValidationError
	)
	switch {
	case errors.As(err, &conflict):
		return domain.ProjectMembershipValidation{Reason: domain.MembershipValidationConflict, Message: conflict.Msg}, nil
	case errors.As(err, &forbidden):
		return domain.ProjectMembershipValidation{Reason: domain.MembershipValidationForbidden, Message: forbidden.Msg}, nil
	case errors.As(err, &invalid):
		return domain.ProjectMembershipValidation{Reason: domain.MembershipValidationInvalid, Message: invalid.Msg}, nil
	default:
		return domain.ProjectMembershipValidation{}, err
	}
}

func validatedInvitee(c salesentity.Contact) *domain.ValidatedInvitee {
	out := &domain.ValidatedInvitee{
		ContactSfID:         derefString(c.ID),
		Email:               derefString(c.Email),
		FirstName:           derefString(c.FirstName),
		LastName:            derefString(c.LastName),
		IsCsAdmin:           c.IsCsAdmin != nil && *c.IsCsAdmin,
		IsCsIntegrationUser: c.IsCsIntegrationUser != nil && *c.IsCsIntegrationUser,
	}
	if c.Account != nil {
		out.AccountSfID = c.Account.ID
		out.AccountClassification = c.Account.Classification
		out.IsPartnerAccount = c.Account.IsPartner
	}
	return out
}

// membershipRef names the membership a write is about: by the address it was
// invited under, or by its own row id (project_contact.id). Exactly one is
// set. The row id is the unambiguous form: the same address can be held by
// more than one row of a project, and a row id keeps the address out of the
// URL, and so out of access logs.
type membershipRef struct {
	email            string
	projectContactID string
}

// membershipRefByID validates a project_contact id taken from a path. A
// malformed value is a ValidationError; whether the row exists, and on this
// project, is the repository's question (NotFoundError).
func membershipRefByID(projectContactID string) (membershipRef, error) {
	id := strings.TrimSpace(projectContactID)
	if !uuidPattern.MatchString(id) {
		return membershipRef{}, &apierror.ValidationError{Msg: "projectContactId must be a UUID"}
	}
	return membershipRef{projectContactID: strings.ToLower(id)}, nil
}

// addressOf is the normalized address the write runs under: the ref's own when
// named by address, else the one stored on the targeted row.
func (m membershipRef) addressOf(row *domain.ProjectMembershipRow) string {
	if m.projectContactID == "" {
		return m.email
	}
	return strings.ToLower(strings.TrimSpace(row.Email))
}

// upsertWithinRef runs the write plan against the membership ref names.
func (s *projectMembershipWriteService) upsertWithinRef(ctx context.Context, projectID string, ref membershipRef, plan repository.MembershipWritePlan) (domain.SalesforceMembershipUpsertResult, error) {
	if ref.projectContactID != "" {
		return s.deps.Memberships.UpsertWithinRow(ctx, projectID, ref.projectContactID, plan)
	}
	return s.deps.Memberships.UpsertWithin(ctx, projectID, ref.email, plan)
}

// membershipRow reads the membership ref names; NotFoundError when none.
func (s *projectMembershipWriteService) membershipRow(ctx context.Context, projectID string, ref membershipRef) (domain.ProjectMembershipRow, error) {
	if ref.projectContactID != "" {
		return s.deps.Memberships.GetMembershipByID(ctx, projectID, ref.projectContactID)
	}
	return s.deps.Memberships.GetMembershipByEmail(ctx, projectID, ref.email)
}

// UpdateRoles implements ProjectMembershipWriteService.
func (s *projectMembershipWriteService) UpdateRoles(ctx context.Context, projectID, email string, req domain.UpdateProjectMembershipRolesRequest) (domain.ProjectMembership, error) {
	if _, err := s.authorizeMembershipWrite(ctx, projectID); err != nil {
		return domain.ProjectMembership{}, err
	}
	normalized, err := normalizeMembershipEmail(email)
	if err != nil {
		return domain.ProjectMembership{}, err
	}
	return s.updateRoles(ctx, projectID, membershipRef{email: normalized}, req)
}

// UpdateRolesByID implements ProjectMembershipWriteService.
func (s *projectMembershipWriteService) UpdateRolesByID(ctx context.Context, projectID, projectContactID string, req domain.UpdateProjectMembershipRolesRequest) (domain.ProjectMembership, error) {
	if _, err := s.authorizeMembershipWrite(ctx, projectID); err != nil {
		return domain.ProjectMembership{}, err
	}
	ref, err := membershipRefByID(projectContactID)
	if err != nil {
		return domain.ProjectMembership{}, err
	}
	return s.updateRoles(ctx, projectID, ref, req)
}

// updateRoles is the one body behind both UpdateRoles and UpdateRolesByID;
// the caller has authorized the write and validated ref.
func (s *projectMembershipWriteService) updateRoles(ctx context.Context, projectID string, ref membershipRef, req domain.UpdateProjectMembershipRolesRequest) (domain.ProjectMembership, error) {
	roles, err := canonicalSalesforceRoles(req.Roles)
	if err != nil {
		return domain.ProjectMembership{}, err
	}
	if internal, err := s.isInternalProject(ctx, projectID); err != nil {
		return domain.ProjectMembership{}, err
	} else if internal {
		if err := checkInternalProjectRoles(roles); err != nil {
			return domain.ProjectMembership{}, err
		}
		return s.updateInternalRoles(ctx, projectID, ref, roles)
	}

	var written salesforceWriteRecord
	// normalized is the address the write is about. By address it is known up
	// front; by row id it is the address stored on the targeted row, set once
	// the plan has read it.
	normalized := ref.email
	res, err := s.upsertWithinRef(ctx, projectID, ref, func(ctx context.Context, wc repository.MembershipWriteContext) (domain.SalesforceMembershipUpsert, domain.UpsertOnboardingStepRequest, error) {
		if wc.Existing == nil {
			return domain.SalesforceMembershipUpsert{}, domain.UpsertOnboardingStepRequest{},
				&apierror.NotFoundError{Msg: "contact not found on this project"}
		}
		if err := s.refuseUnsynced(ctx, membershipOpUpdateRoles, wc.Existing); err != nil {
			return domain.SalesforceMembershipUpsert{}, domain.UpsertOnboardingStepRequest{}, err
		}
		if err := requireSalesforceLinks(ctx, membershipOpUpdateRoles, wc); err != nil {
			return domain.SalesforceMembershipUpsert{}, domain.UpsertOnboardingStepRequest{}, err
		}
		normalized = ref.addressOf(wc.Existing)
		state := wc.Existing.State
		if strings.TrimSpace(state) == "" {
			state = domain.MembershipStateInvited
		}
		in, rec, err := s.writeSalesforce(ctx, wc, salesforceWriteIntent{
			Email:    normalized,
			Roles:    roles,
			State:    state,
			SetRoles: true,
			ExactRow: ref.projectContactID != "",
		})
		if err != nil {
			return domain.SalesforceMembershipUpsert{}, domain.UpsertOnboardingStepRequest{}, err
		}
		written = rec
		return in, membershipStep(in, rec), nil
	})
	if err != nil {
		return domain.ProjectMembership{}, s.handleWriteError(ctx, membershipOpUpdateRoles, projectID, normalized, written, err)
	}
	invalidateUser(ctx, s.deps.UserCache, res.UserID, normalized)
	return domain.ProjectMembership{
		ProjectID:        res.ProjectID,
		ProjectContactID: res.ProjectContactID,
		MembershipSfID:   written.MembershipSfID,
		ContactSfID:      written.ContactSfID,
		UserID:           res.UserID,
		Email:            normalized,
		State:            written.State,
		Roles:            roles,
	}, nil
}

// Deactivate implements ProjectMembershipWriteService.
func (s *projectMembershipWriteService) Deactivate(ctx context.Context, projectID, email string) error {
	if _, err := s.authorizeMembershipWrite(ctx, projectID); err != nil {
		return err
	}
	normalized, err := normalizeMembershipEmail(email)
	if err != nil {
		return err
	}
	return s.deactivate(ctx, projectID, membershipRef{email: normalized})
}

// DeactivateByID implements ProjectMembershipWriteService.
func (s *projectMembershipWriteService) DeactivateByID(ctx context.Context, projectID, projectContactID string) error {
	if _, err := s.authorizeMembershipWrite(ctx, projectID); err != nil {
		return err
	}
	ref, err := membershipRefByID(projectContactID)
	if err != nil {
		return err
	}
	return s.deactivate(ctx, projectID, ref)
}

// deactivate is the one body behind both Deactivate and DeactivateByID; the
// caller has authorized the write and validated ref.
func (s *projectMembershipWriteService) deactivate(ctx context.Context, projectID string, ref membershipRef) error {
	if internal, err := s.isInternalProject(ctx, projectID); err != nil {
		return err
	} else if internal {
		return s.deactivateInternalMember(ctx, projectID, ref)
	}

	var written salesforceWriteRecord
	// localOnly: the deactivation ran without a Salesforce half (see below);
	// a commit failure then has no orphan to record.
	var localOnly bool
	// See updateRoles: the address of the targeted row, once the plan has read it.
	normalized := ref.email
	res, err := s.upsertWithinRef(ctx, projectID, ref, func(ctx context.Context, wc repository.MembershipWriteContext) (domain.SalesforceMembershipUpsert, domain.UpsertOnboardingStepRequest, error) {
		if wc.Existing == nil {
			return domain.SalesforceMembershipUpsert{}, domain.UpsertOnboardingStepRequest{},
				&apierror.NotFoundError{Msg: "contact not found on this project"}
		}
		normalized = ref.addressOf(wc.Existing)
		// A row whose deferred write is still PENDING keeps its ids coming:
		// refuse. One whose write FAILED or was never published has no
		// Salesforce half to undo: deactivate it locally and close the
		// request, so an admin is never stuck with a contact they cannot
		// remove (and can invite again).
		switch req, state := s.deferredWrite(ctx, membershipOpDeactivate, wc.Existing); state {
		case deferredPending:
			slog.InfoContext(ctx, "membership write refused: the membership's Salesforce write is still pending",
				"operation", membershipOpDeactivate, "projectContactId", wc.Existing.ProjectContactID, "requestId", req.ID)
			return domain.SalesforceMembershipUpsert{}, domain.UpsertOnboardingStepRequest{},
				&apierror.ConflictError{Msg: msgSalesforceSyncPending, Code: apierror.CodeSalesforceSyncPending}
		case deferredStuck:
			slog.InfoContext(ctx, "membership write: deactivating a contact whose Salesforce write never happened; request cancelled",
				"projectContactId", wc.Existing.ProjectContactID, "requestId", req.ID, "status", req.Status)
			localOnly = true
			return localDeactivationUpsert(wc, wc.Existing, normalized, req.ID), domain.UpsertOnboardingStepRequest{}, nil
		}
		if err := requireSalesforceLinks(ctx, membershipOpDeactivate, wc); err != nil {
			return domain.SalesforceMembershipUpsert{}, domain.UpsertOnboardingStepRequest{}, err
		}
		// Deactivate, never delete: DEACTIVATED is a real value of the
		// Salesforce State__c picklist and of project_contact_state_enum,
		// and it is what the portal does today. The roles are left exactly
		// as they are -- the derived account-level admin role ignores
		// deactivated memberships, so an admin's last active project going
		// away takes their admin with it without anything being erased.
		in, rec, err := s.writeSalesforce(ctx, wc, salesforceWriteIntent{
			Email:    normalized,
			Roles:    salesforceRolesForGroups(wc.Existing.ProjectGroups),
			Groups:   wc.Existing.ProjectGroups,
			State:    domain.MembershipStateDeactivated,
			SetState: true,
			ExactRow: ref.projectContactID != "",
		})
		if err != nil {
			return domain.SalesforceMembershipUpsert{}, domain.UpsertOnboardingStepRequest{}, err
		}
		written = rec
		return in, membershipStep(in, rec), nil
	})
	if err != nil {
		if localOnly && errors.Is(err, repository.ErrMembershipCommitFailed) {
			return &apierror.ServiceUnavailableError{Msg: "the change could not be saved; please try again"}
		}
		return s.handleWriteError(ctx, membershipOpDeactivate, projectID, normalized, written, err)
	}
	invalidateUser(ctx, s.deps.UserCache, res.UserID, normalized)
	return nil
}

// ResendInvitation implements ProjectMembershipWriteService.
func (s *projectMembershipWriteService) ResendInvitation(ctx context.Context, projectID, email string) error {
	if _, err := s.authorizeMembershipWrite(ctx, projectID); err != nil {
		return err
	}
	normalized, err := normalizeMembershipEmail(email)
	if err != nil {
		return err
	}
	return s.resend(ctx, projectID, membershipRef{email: normalized})
}

// ResendInvitationByID implements ProjectMembershipWriteService.
func (s *projectMembershipWriteService) ResendInvitationByID(ctx context.Context, projectID, projectContactID string) error {
	if _, err := s.authorizeMembershipWrite(ctx, projectID); err != nil {
		return err
	}
	ref, err := membershipRefByID(projectContactID)
	if err != nil {
		return err
	}
	return s.resend(ctx, projectID, ref)
}

// resend is the one body behind both ResendInvitation and
// ResendInvitationByID; the caller has authorized the write and validated ref.
func (s *projectMembershipWriteService) resend(ctx context.Context, projectID string, ref membershipRef) error {
	row, err := s.membershipRow(ctx, projectID, ref)
	if err != nil {
		return err
	}
	// Only an OUTSTANDING invitation can be re-sent. REGISTERED means they
	// already accepted it and DEACTIVATED means they should not receive one
	// at all -- re-sending either would confuse the recipient or hand a
	// deactivated person a working sign-up link.
	//
	// RE-INVITED counts as outstanding, not as "already re-sent": it is the
	// state Invite writes when it brings a deactivated contact back, which
	// is a fresh invitation rather than a second copy of one. If the
	// notification service was down when that event was published, the
	// person sits in RE-INVITED having received nothing, and a resend is
	// exactly the retry they need. The cooldown below bounds it either way.
	if !strings.EqualFold(row.State, domain.MembershipStateInvited) &&
		!strings.EqualFold(row.State, domain.MembershipStateReInvited) {
		return &apierror.ConflictError{Msg: "only a contact in state INVITED or RE-INVITED can have their invitation re-sent"}
	}
	// A project with no Salesforce record has no Salesforce ids; its
	// membership is keyed by its own id, as at invitation.
	membershipID := row.MembershipSfID
	internal, err := s.isInternalProject(ctx, projectID)
	if err != nil {
		return err
	}
	if internal {
		membershipID = domain.InternalMembershipKey(row.ProjectContactID)
	} else {
		// A deferred invitation has nothing to re-send yet: no invitation went
		// out, and none will until its Salesforce write lands.
		if err := s.refuseUnsynced(ctx, membershipOpResend, &row); err != nil {
			return err
		}
		// The membership id keys the event and the cooldown, and the contact id
		// is what csm-notification-service provisions the identity against: a
		// resend without either would queue an e-mail nobody can act on.
		var missing []string
		if strings.TrimSpace(row.MembershipSfID) == "" {
			missing = append(missing, "project_contact.sf_id")
		}
		if strings.TrimSpace(row.ContactSfID) == "" {
			missing = append(missing, "account_contact.sf_id")
		}
		if len(missing) > 0 {
			return membershipNotLinkedError(ctx, membershipOpResend, projectID, missing,
				"projectContactId", row.ProjectContactID, "membershipSfId", row.MembershipSfID, "contactSfId", row.ContactSfID)
		}
	}
	if err := s.enforceResendCooldown(ctx, membershipID); err != nil {
		return err
	}
	if s.deps.Publisher == nil {
		// Unlike an invitation, whose database and Salesforce writes are the
		// substance of the call, a resend IS the event. Reporting success
		// with no publisher would be reporting an email nobody will send.
		return &apierror.ServiceUnavailableError{Msg: "invitation e-mails are not configured on this deployment"}
	}

	payload, err := json.Marshal(events.ProjectContactInvitedPayload{
		MembershipSfID:    membershipID,
		ContactSfID:       row.ContactSfID,
		Email:             row.Email,
		GivenName:         row.FirstName,
		FamilyName:        row.LastName,
		ProjectName:       row.ProjectName,
		ProjectKey:        row.ProjectKey,
		Roles:             salesforceRolesForGroups(row.ProjectGroups),
		IsIntegrationUser: row.IsIntegrationUser,
		Type:              row.Type,
		Resend:            true,
	})
	if err != nil {
		return fmt.Errorf("encode project_contact.invited resend payload: %w", err)
	}
	pubCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), publishInvitedTimeout)
	defer cancel()
	if err := s.deps.Publisher.Publish(pubCtx, events.TypeProjectContactInvited, membershipID, payload); err != nil {
		slog.ErrorContext(ctx, "membership write: re-publish project_contact.invited", "membershipSfId", membershipID, "err", err)
		return &apierror.ServiceUnavailableError{Msg: "the invitation could not be queued; please try again"}
	}
	return nil
}

// enforceResendCooldown refuses a resend inside resendInvitationCooldown of
// the last one, measured from the EMAIL step's updatedOn in the onboarding
// ledger -- the record of when an invitation was actually sent, written by
// csm-notification-service itself rather than guessed at here. No EMAIL step
// means none has been sent yet, so there is nothing to wait for.
func (s *projectMembershipWriteService) enforceResendCooldown(ctx context.Context, membershipSfID string) error {
	steps, err := s.deps.Steps.GetByMembership(ctx, membershipSfID)
	if err != nil {
		return err
	}
	for _, st := range steps {
		if st.Step != domain.OnboardingStepEmail {
			continue
		}
		since := time.Since(st.UpdatedOn)
		if since < resendInvitationCooldown {
			wait := (resendInvitationCooldown - since).Round(time.Second)
			return &apierror.TooManyRequestsError{Msg: fmt.Sprintf("an invitation was sent recently; try again in %s", wait)}
		}
	}
	return nil
}

// msgRowLinksNotExact is the refusal when a write keyed by membership row id
// cannot be pinned to that row's own Salesforce records.
const msgRowLinksNotExact = "the membership's Salesforce records could not be matched to this row; nothing was changed"

// salesforceWriteIntent is what one portal call wants Salesforce to end up
// saying about a membership.
type salesforceWriteIntent struct {
	Email     string
	FirstName string
	LastName  string
	// IsCsIntegrationUser is only consulted when this write creates the
	// Salesforce contact; an existing contact's own flag wins.
	IsCsIntegrationUser bool
	// Roles are canonical Salesforce Role__c labels.
	Roles []string
	// Groups overrides the project_group set derived from Roles. Only the
	// deactivate path sets it, to keep a membership's stored groups exactly
	// as they are while its state moves.
	Groups []string
	State  string
	// SetRoles/SetState select which fields an UPDATE of an existing
	// Salesforce membership actually PATCHes, so a role change does not
	// restate the state and a deactivation does not restate the roles.
	SetRoles bool
	SetState bool
	// ExactRow makes the write fail closed on the row it was handed: the
	// membership was named by its own row id, so the Salesforce half may only
	// touch that row's own Contact and membership (wc.Existing.ContactSfID and
	// MembershipSfID). No fallback to an address search or a create, and a
	// membership that does not carry the row's own id is refused, because the
	// same address can be held by other rows of the project (other accounts)
	// whose records an address lookup could land on.
	ExactRow bool
	// ValidateContactType, when set, is called with the RESOLVED contact's
	// true integration-user status -- Salesforce's own existing value for a
	// contact that already existed, IsCsIntegrationUser only for one this
	// call just created -- after the contact is searched/created but before
	// any membership write (CreateProjectContact/UpdateProjectContact). Only
	// Invite sets this, to refuse an invitation with zero roles unless the
	// contact is genuinely an integration user: validating against the raw
	// request flag instead would let a caller claim IsCsIntegrationUser for
	// an existing, real human contact and invite them with no roles. nil for
	// UpdateRoles/Deactivate, which have no such constraint.
	ValidateContactType func(isIntegrationUser bool) error
}

// salesforceWriteRecord is what the Salesforce half actually did, kept so the
// response can carry the ids and so an orphaned write can be recorded.
type salesforceWriteRecord struct {
	ContactSfID       string
	MembershipSfID    string
	State             string
	Roles             []string
	CreatedContact    bool
	CreatedMembership bool
	// StoredState is the state Salesforce returned after this write ("" when
	// it returned none); its automation may differ from the requested state.
	StoredState string
	// The rest is what project_contact.invited needs, captured here because
	// the Salesforce contact and the project are both already in hand at
	// that point and neither is worth re-reading after the commit.
	GivenName         string
	FamilyName        string
	ProjectName       string
	ProjectKey        string
	Type              string
	IsIntegrationUser bool
	// LastModifiedOn is the Salesforce record's own LastModifiedDate after
	// the write, used as the onboarding step's eventModifiedOn so the echo
	// of this very write is recognised as not newer.
	LastModifiedOn time.Time
}

// writeSalesforce is the Salesforce half of every portal membership write,
// run inside the database transaction. It searches before it creates,
// always: the create endpoints are not idempotent, so adopting an existing
// record is the only thing that keeps a retry, a hand edit in Salesforce, or
// a previously orphaned record from becoming a duplicate.
//
// The contact is resolved BY ID whenever the membership already carries one.
// The invited address and the linked Contact's own Email are not the same
// field and do drift apart on real rows (domain.UserContactAccess compares
// them for exactly that reason), so resolving a known membership by address
// can miss its Contact -- and a miss here is not a harmless retry: it would
// create a second Contact, then a second Project_Contact__c, leaving the
// real membership untouched while the role change or deactivation appears to
// have succeeded. A by-id read that fails for any reason falls back to the
// address search, so every self-healing path this had before still works.
func (s *projectMembershipWriteService) writeSalesforce(ctx context.Context, wc repository.MembershipWriteContext, intent salesforceWriteIntent) (domain.SalesforceMembershipUpsert, salesforceWriteRecord, error) {
	// preWriteModified and patched let the version stamped on this write be
	// kept strictly newer than the record's version before the PATCH.
	var preWriteModified time.Time
	var patched bool
	var rec salesforceWriteRecord
	// writtenRoles is the Role__c list Salesforce ends up with: the intent's
	// roles, plus on an update the labels the portal does not manage.
	writtenRoles := intent.Roles

	var contact salesentity.Contact
	var found bool
	var err error
	if intent.ExactRow {
		if wc.Existing == nil || strings.TrimSpace(wc.Existing.ContactSfID) == "" || strings.TrimSpace(wc.Existing.MembershipSfID) == "" {
			return domain.SalesforceMembershipUpsert{}, rec, &apierror.ConflictError{Msg: msgRowLinksNotExact}
		}
		linkedID := strings.TrimSpace(wc.Existing.ContactSfID)
		contact, err = s.deps.SalesEntity.GetContact(ctx, linkedID)
		if err != nil {
			slog.WarnContext(ctx, "membership write: linked Salesforce contact could not be read by id; refusing, not falling back to the address search",
				"projectContactId", wc.Existing.ProjectContactID, "contactSfId", linkedID, "err", err)
			return domain.SalesforceMembershipUpsert{}, rec, err
		}
		if got := strings.TrimSpace(derefString(contact.ID)); got != "" && !salesentity.SalesforceIDEqual(got, linkedID) {
			slog.ErrorContext(ctx, "membership write: Salesforce answered a different contact than the row's own; refusing",
				"projectContactId", wc.Existing.ProjectContactID, "contactSfId", linkedID, "answeredContactSfId", got)
			return domain.SalesforceMembershipUpsert{}, rec, &apierror.ConflictError{Msg: msgRowLinksNotExact}
		}
		// The row's own id, whatever the answer omitted.
		contact.ID = &linkedID
		found = true
	} else if wc.Existing != nil && strings.TrimSpace(wc.Existing.ContactSfID) != "" {
		linkedID := strings.TrimSpace(wc.Existing.ContactSfID)
		contact, err = s.deps.SalesEntity.GetContact(ctx, linkedID)
		if err != nil {
			// The id we hold no longer resolves (hand-deleted in Salesforce,
			// or the read itself failed). Fall through to the address search
			// and, if that misses too, to the create -- the behaviour before
			// the by-id lookup existed.
			slog.WarnContext(ctx, "membership write: linked Salesforce contact could not be read by id, falling back to the address search",
				"contactSfId", linkedID, "err", err)
		} else {
			found = true
		}
	}
	if !found {
		contact, found, err = s.deps.SalesEntity.SearchContactByEmail(ctx, intent.Email)
		if err != nil {
			return domain.SalesforceMembershipUpsert{}, rec, err
		}
	}
	if !found {
		first, last := intent.FirstName, intent.LastName
		if first == "" && last == "" {
			// Salesforce requires a LastName on a Contact. Falling back to
			// the local part of the address keeps an invitation that carries
			// no name at all working, rather than failing it outright.
			first, last = splitDisplayName(localPartOf(intent.Email))
			if last == "" {
				first, last = "", localPartOf(intent.Email)
			}
		}
		contact, err = s.deps.SalesEntity.CreateContact(ctx, salesentity.CreateContactInput{
			FirstName:           first,
			LastName:            last,
			Email:               intent.Email,
			AccountID:           wc.Target.AccountSfID,
			IsCsIntegrationUser: intent.IsCsIntegrationUser,
		})
		if err != nil {
			return domain.SalesforceMembershipUpsert{}, rec, err
		}
		rec.CreatedContact = true
	}
	rec.ContactSfID = strings.TrimSpace(derefString(contact.ID))
	if rec.ContactSfID == "" {
		return domain.SalesforceMembershipUpsert{}, rec, &apierror.ServiceUnavailableError{Msg: "sales/sales-entity-service returned a contact with no id"}
	}

	// The Salesforce value wins for a contact that already existed. For one
	// this call just CREATED, POST /contacts is only contracted to return an
	// id, so a response that omits isCsIntegrationUser must not be read as
	// "false" -- that would hand a machine account an Asgardeo identity,
	// global roles and an invitation e-mail. Fall back to what we asked for.
	//
	// Resolved here, before any membership write, so ValidateContactType (see
	// its own doc comment) checks the real classification rather than
	// whatever the caller merely claimed in intent.IsCsIntegrationUser.
	isIntegrationUser := contact.IsCsIntegrationUser != nil && *contact.IsCsIntegrationUser
	if rec.CreatedContact && contact.IsCsIntegrationUser == nil {
		isIntegrationUser = intent.IsCsIntegrationUser
	}
	if intent.ValidateContactType != nil {
		if err := intent.ValidateContactType(isIntegrationUser); err != nil {
			return domain.SalesforceMembershipUpsert{}, rec, err
		}
	}

	membership, mFound, err := s.deps.SalesEntity.SearchProjectContact(ctx, wc.Target.ProjectSfID, rec.ContactSfID)
	if err != nil {
		return domain.SalesforceMembershipUpsert{}, rec, err
	}
	if intent.ExactRow {
		// Only the row's own membership may be written. A missing one must not
		// be created, and one carrying another id is another row's.
		if !mFound || !salesentity.SalesforceIDEqual(strings.TrimSpace(membership.ID), strings.TrimSpace(wc.Existing.MembershipSfID)) {
			slog.ErrorContext(ctx, "membership write: the Salesforce membership is not the row's own; refusing",
				"projectContactId", wc.Existing.ProjectContactID, "membershipSfId", wc.Existing.MembershipSfID,
				"found", mFound, "foundMembershipSfId", membership.ID)
			return domain.SalesforceMembershipUpsert{}, rec, &apierror.ConflictError{Msg: msgRowLinksNotExact}
		}
		// The same record may come back as its 15 or 18 character form; the row
		// keeps the id it was stored under, so use that from here on.
		membership.ID = strings.TrimSpace(wc.Existing.MembershipSfID)
	}
	switch {
	case !mFound:
		membership, err = s.deps.SalesEntity.CreateProjectContact(ctx, salesentity.CreateProjectContactInput{
			ProjectID: wc.Target.ProjectSfID,
			ContactID: rec.ContactSfID,
			State:     intent.State,
			Role:      intent.Roles,
		})
		if err != nil {
			return domain.SalesforceMembershipUpsert{}, rec, err
		}
		rec.CreatedMembership = true
		rec.StoredState = storedMembershipState(membership)
	default:
		var state *string
		var roles *[]string
		if intent.SetState {
			state = &intent.State
		}
		if intent.SetRoles {
			// Role__c is replaced as a whole list, and the portal owns only
			// four of its labels. The rest (Business Contact, the D2 labels,
			// anything newer) are set in Salesforce and must survive a
			// portal edit, so they are read off the record just fetched.
			merged, merr := mergePortalManagedRoles(intent.Roles, membership)
			if merr != nil {
				return domain.SalesforceMembershipUpsert{}, rec, merr
			}
			writtenRoles = merged
			roles = &merged
		}
		if state != nil || roles != nil {
			preWriteModified, _ = parseSalesforceLastModified(membership.LastModifiedDate)
			patched = true
			// PATCH answers with the record it re-read, or 200 with an empty
			// body when only that re-read failed. An empty body is a zero
			// value, not an error: the write landed either way, so the id we
			// already hold is still the right one.
			updated, uerr := s.deps.SalesEntity.UpdateProjectContact(ctx, membership.ID, state, roles)
			if uerr != nil {
				return domain.SalesforceMembershipUpsert{}, rec, uerr
			}
			if strings.TrimSpace(updated.ID) != "" {
				membership = updated
				rec.StoredState = storedMembershipState(membership)
			}
		}
	}
	if intent.ExactRow {
		// The PATCH answer may spell the id in the other form: keep the stored one.
		membership.ID = strings.TrimSpace(wc.Existing.MembershipSfID)
	}
	rec.MembershipSfID = strings.TrimSpace(membership.ID)
	if rec.MembershipSfID == "" {
		return domain.SalesforceMembershipUpsert{}, rec, &apierror.ServiceUnavailableError{Msg: "sales/sales-entity-service returned a membership with no id"}
	}
	rec.State = intent.State
	rec.Roles = writtenRoles
	modified, ok := parseSalesforceLastModified(membership.LastModifiedDate)
	switch {
	case patched && (!ok || !modified.After(preWriteModified)):
		// The PATCH landed but its re-read was empty or stale, so the record
		// in hand still carries the pre-write version. This write must be
		// strictly newer than that version, at the ledger's microsecond
		// precision, or csm-notification-service reads a re-invitation as a
		// duplicate of the last one and drops its email.
		rec.LastModifiedOn = laterOf(time.Now().UTC(), preWriteModified.Add(time.Microsecond))
	case ok:
		rec.LastModifiedOn = modified
	default:
		rec.LastModifiedOn = time.Now().UTC()
	}

	// An existing Salesforce contact may belong to a different account than
	// the project's -- that is exactly what a partner contact is. A contact
	// we just created belongs to the project's account by construction.
	accountSfID := wc.Target.AccountSfID
	membershipType := domain.MembershipTypeOwnContact
	if contact.Account != nil && strings.TrimSpace(derefString(contact.Account.ID)) != "" {
		accountSfID = strings.TrimSpace(derefString(contact.Account.ID))
		if !strings.EqualFold(accountSfID, wc.Target.AccountSfID) {
			membershipType = domain.MembershipTypePartnerContact
		}
	}

	groups := intent.Groups
	if groups == nil {
		// From what Salesforce now holds, so a preserved Business Contact
		// keeps its group here too rather than waiting for an echo that
		// the version stamp below suppresses.
		groups, _ = mapProjectGroups(writtenRoles)
	}
	// isIntegrationUser was already resolved above, before the membership
	// write -- see the comment there.
	// customer/partner follow the contact's account classification, as in
	// the ingest. A contact this call just created carries no account in
	// the create response; mapGlobalRoles then treats it as a customer
	// without revoking anything.
	globalRoles := mapGlobalRoles(contact.Account, isIntegrationUser)

	first, last := strings.TrimSpace(derefString(contact.FirstName)), strings.TrimSpace(derefString(contact.LastName))
	if first == "" && last == "" {
		first, last = intent.FirstName, intent.LastName
	}
	name := strings.TrimSpace(derefString(contact.Name))
	if first == "" && last == "" && name != "" {
		first, last = splitDisplayName(name)
	}

	rec.GivenName, rec.FamilyName = first, last
	rec.ProjectName, rec.ProjectKey = wc.Target.ProjectName, wc.Target.ProjectKey
	rec.Type = membershipType
	rec.IsIntegrationUser = isIntegrationUser

	return domain.SalesforceMembershipUpsert{
		MembershipSfID:      rec.MembershipSfID,
		State:               intent.State,
		Type:                membershipType,
		Email:               intent.Email,
		Actor:               domain.PortalMembershipWriteActor,
		ProjectID:           wc.Target.ProjectID,
		ContactSfID:         rec.ContactSfID,
		ContactEmail:        intent.Email,
		ContactName:         name,
		ContactFirstName:    first,
		ContactLastName:     last,
		ContactAccountSfID:  accountSfID,
		IsCsAdmin:           contact.IsCsAdmin != nil && *contact.IsCsAdmin,
		IsCsIntegrationUser: isIntegrationUser,
		ProjectSfID:         wc.Target.ProjectSfID,
		ProjectKey:          wc.Target.ProjectKey,
		GlobalRoles:         globalRoles.Grant,
		ManagedGlobalRoles:  globalRoles.ManagedGlobal,
		ManagedAdminRoles:   globalRoles.ManagedAdmin,
		AdminRoleName:       globalRoles.AdminRole,
		ProjectGroups:       groups,
	}, rec, nil
}

// storedMembershipState is the membership's Salesforce state when it is a
// known one, else "".
func storedMembershipState(pc salesentity.ProjectContact) string {
	state, err := normalizeMembershipState(derefString(pc.State))
	if err != nil {
		return ""
	}
	return state
}

// membershipStep is the DATABASE onboarding step a portal write records, in
// the same transaction as the rows themselves.
func membershipStep(in domain.SalesforceMembershipUpsert, rec salesforceWriteRecord) domain.UpsertOnboardingStepRequest {
	contactSfID := in.ContactSfID
	return domain.UpsertOnboardingStepRequest{
		MembershipSfID: in.MembershipSfID,
		Step:           domain.OnboardingStepDatabase,
		Status:         domain.OnboardingStepSucceeded,
		EventType:      domain.PortalMembershipWriteEventType,
		// Stamped with the Salesforce record's own LastModifiedDate, not
		// with now(): the echo of this write carries that same value, and
		// the ingest's duplicate guard then recognises it as not newer and
		// leaves the row alone.
		EventModifiedOn: rec.LastModifiedOn,
		Email:           in.Email,
		ContactSfID:     &contactSfID,
		UpdatedBy:       domain.PortalMembershipWriteActor,
	}
}

// publishInvited emits project_contact.invited for a membership this service
// just invited or re-invited. internalMember is true for a contact of an internal
// account's project. Failures are logged, never returned: both
// systems have already been written, and EventPublisherService records the
// failure durably.
func (s *projectMembershipWriteService) publishInvited(ctx context.Context, m domain.ProjectMembership, rec salesforceWriteRecord, resend, internalMember bool) {
	if s.deps.Publisher == nil {
		return
	}
	// REGISTERED here is a new membership of a contact who already signed in.
	if m.State != domain.MembershipStateInvited && m.State != domain.MembershipStateReInvited && m.State != domain.MembershipStateRegistered {
		return
	}
	payload, err := json.Marshal(events.ProjectContactInvitedPayload{
		MembershipSfID:    m.MembershipSfID,
		ContactSfID:       m.ContactSfID,
		Email:             m.Email,
		GivenName:         rec.GivenName,
		FamilyName:        rec.FamilyName,
		ProjectName:       rec.ProjectName,
		ProjectKey:        rec.ProjectKey,
		Roles:             m.Roles,
		IsIntegrationUser: rec.IsIntegrationUser,
		Type:              rec.Type,
		// The Salesforce record's LastModifiedDate after this write -- the
		// same version the DATABASE step is stamped with. csm-notification-
		// service compares it with the one on its recorded EMAIL step to
		// tell a re-invitation (newer) from a duplicate (same or older);
		// without it a portal re-invitation of a contact who was invited
		// once before is indistinguishable from a duplicate and is dropped.
		EventModifiedOn: rec.LastModifiedOn.UTC().Format(time.RFC3339Nano),
		ProjectID:       m.ProjectID,
		Resend:          resend,
		// Set by the one caller that adds a contact to a project whose account is
		// internal (account.is_internal); the consumer then skips identity
		// provisioning and links to the project.
		IsInternalMember: internalMember,
	})
	if err != nil {
		slog.ErrorContext(ctx, "membership write: encode project_contact.invited payload", "membershipSfId", m.MembershipSfID, "err", err)
		return
	}
	pubCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), publishInvitedTimeout)
	defer cancel()
	if err := s.deps.Publisher.Publish(pubCtx, events.TypeProjectContactInvited, m.MembershipSfID, payload); err != nil {
		slog.ErrorContext(ctx, "membership write: publish project_contact.invited", "membershipSfId", m.MembershipSfID, "err", err)
	}
}

// handleWriteError turns the repository's error into the one the caller sees,
// recording the single case where Salesforce moved and the database did not.
func (s *projectMembershipWriteService) handleWriteError(ctx context.Context, operation, projectID, email string, rec salesforceWriteRecord, err error) error {
	if errors.Is(err, repository.ErrMembershipCommitFailed) {
		s.recordSalesforceOrphan(ctx, operation, projectID, email, rec, err)
		return &apierror.ServiceUnavailableError{Msg: "the change could not be saved; please try again"}
	}
	return err
}

// recordSalesforceOrphan durably records a Salesforce write whose transaction
// then failed to commit, so it can be retried rather than lost.
//
// It reuses event_publish_failures rather than adding a table of its own. The
// shape already fits exactly -- a type, the id the record is about, the JSON
// of what should have happened, the error, and a resolved_on for when someone
// has dealt with it -- and it already has a repository, a service, a search
// endpoint and a resolve endpoint, so the backlog is visible the day this
// ships instead of needing its own API first. The alternative, a
// salesforce_write_failures table, would have been the same five columns with
// a second copy of all of that around them. Nothing drains this automatically
// yet; recording it is the whole of the commitment here.
func (s *projectMembershipWriteService) recordSalesforceOrphan(ctx context.Context, operation, projectID, email string, rec salesforceWriteRecord, cause error) {
	entityID := rec.MembershipSfID
	if entityID == "" {
		entityID = email
	}
	slog.ErrorContext(ctx, "membership write: Salesforce was written but the transaction did not commit",
		"operation", operation, "projectId", projectID, "membershipSfId", rec.MembershipSfID, "contactSfId", rec.ContactSfID, "err", cause)
	if s.deps.Failures == nil {
		return
	}
	payload, err := json.Marshal(map[string]any{
		"operation":         operation,
		"projectId":         projectID,
		"email":             email,
		"membershipSfId":    rec.MembershipSfID,
		"contactSfId":       rec.ContactSfID,
		"state":             rec.State,
		"roles":             rec.Roles,
		"createdContact":    rec.CreatedContact,
		"createdMembership": rec.CreatedMembership,
	})
	if err != nil {
		slog.ErrorContext(ctx, "membership write: encode orphaned-write payload", "membershipSfId", rec.MembershipSfID, "err", err)
		return
	}
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()
	if _, err := s.deps.Failures.CreateEventPublishFailure(recordCtx, domain.CreateEventPublishFailureRequest{
		EventType: salesforceMembershipWriteFailureEvent,
		EntityID:  entityID,
		Payload:   payload,
		Error:     truncateOnboardingStepError(cause.Error()),
	}); err != nil {
		slog.ErrorContext(ctx, "membership write: recording the orphaned Salesforce write also failed", "membershipSfId", rec.MembershipSfID, "err", err)
	}
}

// normalizeMembershipEmail lower-cases and trims the address a membership is
// keyed by. Every layer below compares addresses case-insensitively, so
// normalizing once here keeps the response, the row and the Salesforce record
// spelling it the same way.
func normalizeMembershipEmail(raw string) (string, error) {
	email := strings.ToLower(strings.TrimSpace(raw))
	if email == "" {
		return "", &apierror.ValidationError{Msg: "email is required"}
	}
	at := strings.Index(email, "@")
	if at <= 0 || at == len(email)-1 || strings.ContainsAny(email, " \t\r\n") {
		return "", &apierror.ValidationError{Msg: "email is not a valid address"}
	}
	return email, nil
}

func localPartOf(email string) string {
	if at := strings.Index(email, "@"); at > 0 {
		return email[:at]
	}
	return email
}

// canonicalSalesforceRoles maps the caller's role strings onto Salesforce's
// own picklist spelling, rejecting anything Salesforce would not accept.
//
// The ingest logs an unknown role and carries on, which is right for a record
// Salesforce already holds -- refusing it would strip a real membership over
// a vocabulary gap. It is wrong here: this call is asking us to WRITE the
// value, and Salesforce would reject the picklist entry mid-transaction, so a
// 400 naming the role is both earlier and clearer.
func canonicalSalesforceRoles(raw []string) ([]string, error) {
	out := make([]string, 0, len(raw))
	seen := map[string]bool{}
	for _, r := range raw {
		key := strings.ToLower(strings.TrimSpace(r))
		if key == "" {
			continue
		}
		label, ok := validSalesforceRoles[key]
		if !ok {
			return nil, &apierror.ValidationError{Msg: fmt.Sprintf("roles contains unknown role %q", strings.TrimSpace(r))}
		}
		if seen[label] {
			continue
		}
		seen[label] = true
		out = append(out, label)
	}
	return out, nil
}

// mergePortalManagedRoles is the Role__c list a portal role edit writes to
// an existing Salesforce membership: the requested portal-managed labels
// (validSalesforceRoles: Portal user, Security Contact, Lead, Admin) first,
// then every other label the membership already carries, in its stored
// order — Business Contact, Business Owner/Promoter/Detractor, Technical
// Owner/Champion/Detractor, and any label this service has never seen. A
// portal-managed label the request leaves out is removed; nothing else is.
//
// The current list comes from the record the write path just fetched:
// roles (Sales Entity documents it as never null), else the raw
// semicolon-separated role. When the record carries neither, the current
// roles are unknown, and writing the requested list would silently erase
// whatever Salesforce holds, so the write fails instead (503: the caller
// may retry once Sales Entity answers in full).
func mergePortalManagedRoles(requested []string, current salesentity.ProjectContact) ([]string, error) {
	var existing []string
	switch {
	case current.Roles != nil:
		existing = current.Roles
	case current.Role != nil:
		existing = splitSalesforceRoles(*current.Role)
	default:
		return nil, &apierror.ServiceUnavailableError{Msg: "the Salesforce membership's current roles could not be read; not overwriting them"}
	}
	out := make([]string, 0, len(requested)+len(existing))
	seen := map[string]bool{}
	add := func(label string) {
		label = strings.TrimSpace(label)
		key := strings.ToLower(label)
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, label)
	}
	for _, r := range requested {
		add(r)
	}
	for _, r := range existing {
		if _, managed := validSalesforceRoles[strings.ToLower(strings.TrimSpace(r))]; managed {
			continue
		}
		add(r)
	}
	return out, nil
}

// laterOf returns the later of two instants.
func laterOf(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
