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
	"log/slog"
	"slices"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/salesentity"
)

// membershipRegistrationSalesClient is the narrow write contract the
// registration flip needs: clear the contact's lockout flag, then move the
// membership to REGISTERED. Deliberately narrower than
// SalesEntityMembershipWriteClient (which the portal write path uses and
// which can also create records) so this path cannot create anything in
// Salesforce -- it only ever flips an existing membership.
// *salesentity.Client satisfies both.
type membershipRegistrationSalesClient interface {
	// UpdateContactLockout clears or sets the Contact's "Locked Out
	// [ Service Now ]" flag (Salesforce Contact.State__c).
	UpdateContactLockout(ctx context.Context, contactSfID string, lockedOut bool) error
	// UpdateProjectContactState writes the membership's State__c and returns
	// the record as Salesforce persisted it (a zero record when
	// sales-entity-service could not re-read it -- still a success).
	UpdateProjectContactState(ctx context.Context, membershipSfID, state string) (salesentity.ProjectContact, error)
}

type membershipRegistrationService struct {
	repo  repository.MembershipRegistrationRepository
	sales membershipRegistrationSalesClient
	// events is the same SalesforceEventService POST /salesforce/events is
	// backed by. Re-ingesting through it (rather than through a second copy
	// of the mapping) is what keeps the Postgres row, the DATABASE onboarding
	// step and the invited-event decision identical to a real Salesforce
	// envelope -- see RegisterInvitedMemberships step 4.
	events SalesforceEventService
	steps  repository.OnboardingStepRepository
	// publisher announces an accepted internal invitation (Welcome email);
	// nil when Event Hub is not configured.
	publisher EventPublisherService
	// cooldown holds back memberships whose registration was rejected.
	cooldown *registrationCooldown
}

// NewMembershipRegistrationService constructs a MembershipRegistrationService. events must be the
// membership-ingest-enabled SalesforceEventService (routes.go only builds this
// service when it is), otherwise the Salesforce flip would happen with no
// matching database write.
func NewMembershipRegistrationService(
	repo repository.MembershipRegistrationRepository,
	sales membershipRegistrationSalesClient,
	events SalesforceEventService,
	steps repository.OnboardingStepRepository,
	publisher EventPublisherService,
) MembershipRegistrationService {
	return &membershipRegistrationService{
		repo: repo, sales: sales, events: events, steps: steps, publisher: publisher,
		cooldown: newRegistrationCooldown(),
	}
}

// RegisterInvitedMemberships implements MembershipRegistrationService.
func (s *membershipRegistrationService) RegisterInvitedMemberships(ctx context.Context) error {
	// Same identity resolution as GET /users/me: the already-validated
	// x-user-id-token's email claim. No token is a 401; an undecodable one a
	// 400 -- the convention userService.GetMe already set.
	token := middleware.UserIDTokenFromContext(ctx)
	if token == "" {
		return &apierror.UnauthorizedError{Msg: "x-user-id-token header is required"}
	}
	email, err := emailFromJWT(token)
	if err != nil {
		return &apierror.ValidationError{Msg: "x-user-id-token: " + err.Error()}
	}

	// Projects with no Salesforce record are registered in this database
	// alone; the Salesforce flip below never sees them.
	// Best effort, like the rest of the extra work: a fault here must not stop
	// the Salesforce registration below.
	internal, err := s.repo.RegisterInternalMemberships(ctx, email)
	if err != nil {
		slog.ErrorContext(ctx, "register internal memberships failed", "err", err)
	}
	for _, m := range internal {
		s.recordInternalRegistration(ctx, m, email)
	}

	memberships, err := s.repo.InvitedMembershipsByEmail(ctx, email)
	if err != nil {
		return err
	}
	// A membership rejected a short while ago is not sent again yet.
	memberships = slices.DeleteFunc(slices.Clone(memberships), func(m repository.InvitedMembership) bool {
		return s.cooldown.active(m.MembershipSfID)
	})
	// The fast path, and by a wide margin the common one: the portal calls
	// this on every profile load and a user is only ever INVITED once per
	// membership. Nothing is logged and Salesforce is never touched.
	if len(memberships) == 0 {
		return nil
	}

	slog.InfoContext(ctx, "register memberships: flipping invited memberships to REGISTERED", "membershipCount", len(memberships))

	// firstErr is the first failure worth retrying; a rejection is not one.
	var firstErr error
	failed := 0
	for _, m := range memberships {
		err := s.registerMembership(ctx, m, email)
		if err == nil {
			continue
		}
		failed++
		// Deliberately no email in these lines: membership and contact ids
		// identify the record without putting a customer's address in the
		// logs.
		var rejected *salesentity.RejectedError
		if errors.As(err, &rejected) {
			s.cooldown.start(m.MembershipSfID)
			slog.WarnContext(ctx, "register memberships: registration rejected, not retrying until the cooldown ends",
				"membershipSfId", m.MembershipSfID, "contactSfId", m.ContactSfID,
				"status", rejected.Status, "reason", rejected.Reason, "cooldown", registrationRejectionCooldown)
			continue
		}
		if firstErr == nil {
			firstErr = err
		}
		slog.ErrorContext(ctx, "register memberships: could not register a membership",
			"membershipSfId", m.MembershipSfID, "contactSfId", m.ContactSfID, "err", err)
	}
	// A partial success is a success: the memberships that did flip are
	// registered, and the rest are retried on a later profile load, since
	// they are still INVITED. Only a total failure is reported, with the
	// first retryable error so its own status mapping survives. When every
	// failure is a rejection there is nothing the caller can do, so none is
	// reported.
	if failed == len(memberships) {
		return firstErr
	}
	return nil
}

// registerMembership performs the whole per-membership attempt and records its
// single REGISTRATION onboarding step. The three writes are guarded as one
// unit: any of them failing leaves the step FAILED, since the membership is
// only really registered when Salesforce has been flipped and Postgres has
// caught up.
func (s *membershipRegistrationService) registerMembership(ctx context.Context, m repository.InvitedMembership, email string) error {
	persisted, err := s.flipMembership(ctx, m)
	s.recordRegistrationStep(ctx, m, email, persisted, err)
	return err
}

// flipMembership performs the Salesforce writes and the re-ingest, in the one
// order that works.
//
// ORDER IS LOAD-BEARING. Salesforce's SN_T_Project_Contact trigger recomputes
// Project_Contact__c.State__c from the Contact's lockout flag on EVERY save
// (locked out -> INVITED, not locked out -> REGISTERED, unless the membership
// is DEACTIVATED). Setting the state first and clearing the flag second would
// have the trigger overwrite REGISTERED back to INVITED on the state write's
// own save. Do not reorder these two calls.
func (s *membershipRegistrationService) flipMembership(ctx context.Context, m repository.InvitedMembership) (salesentity.ProjectContact, error) {
	if err := s.sales.UpdateContactLockout(ctx, m.ContactSfID, false); err != nil {
		// The state update is skipped entirely: with the flag still set the
		// trigger would just revert it, so the call would be a no-op that
		// looked like a success.
		return salesentity.ProjectContact{}, err
	}
	persisted, err := s.sales.UpdateProjectContactState(ctx, m.MembershipSfID, domain.MembershipStateRegistered)
	if err != nil {
		return salesentity.ProjectContact{}, err
	}

	// Re-ingest so Postgres matches Salesforce before this request returns,
	// rather than whenever the ASB envelope for the same save arrives. This
	// goes through the same SalesforceEventService entry point the ASB
	// subscriber posts to, with the envelope Salesforce itself would have
	// emitted, so the mapping, the DATABASE step and the duplicate guard are
	// literally the same code -- none of it is reimplemented here.
	if err := s.events.HandleEvent(ctx, domain.SalesforceEventRequest{
		EventType:   domain.SalesforceEventUpdated,
		Entity:      domain.SalesforceEntityProjectContact,
		ReferenceID: m.MembershipSfID,
	}); err != nil {
		return persisted, err
	}
	return persisted, nil
}

// recordRegistrationStep writes REGISTRATION = SUCCEEDED / FAILED for the
// membership, best-effort: the Salesforce flip has already happened by the
// time this runs, so a failure to record it is logged, never returned.
// eventModifiedOn is the persisted record's own LastModifiedDate when
// Salesforce gave one back, so the row is stamped with the same Salesforce
// version the ingest's DATABASE step is.
func (s *membershipRegistrationService) recordRegistrationStep(
	ctx context.Context, m repository.InvitedMembership, email string,
	persisted salesentity.ProjectContact, cause error,
) {
	eventModifiedOn, ok := parseSalesforceLastModified(persisted.LastModifiedDate)
	if !ok {
		eventModifiedOn = time.Now().UTC()
	}
	contactSfID := m.ContactSfID
	step := domain.UpsertOnboardingStepRequest{
		MembershipSfID:  m.MembershipSfID,
		Step:            domain.OnboardingStepRegistration,
		Status:          domain.OnboardingStepSucceeded,
		EventType:       domain.SalesforceEventUpdated,
		EventModifiedOn: eventModifiedOn,
		Email:           email,
		ContactSfID:     &contactSfID,
		UpdatedBy:       domain.SalesforceSyncActor,
	}
	if cause != nil {
		msg := truncateOnboardingStepError(cause.Error())
		step.Status = domain.OnboardingStepFailed
		step.LastError = &msg
	}
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordRegistrationStepTimeout)
	defer cancel()
	if _, err := s.steps.Upsert(recordCtx, step); err != nil {
		slog.ErrorContext(ctx, "register memberships: recording the REGISTRATION onboarding step failed",
			"membershipSfId", m.MembershipSfID, "status", step.Status, "err", err)
	}
}

// recordRegistrationStepTimeout bounds the step write the same way
// recordDatabaseStepFailed bounds its own: the Salesforce side is already
// committed, so this must not be what makes the request time out.
const recordRegistrationStepTimeout = 3 * time.Second

// recordInternalRegistration records the REGISTRATION step and publishes the
// Welcome email event for an accepted internal invitation, best effort: the
// state is already saved, so neither may fail the request.
func (s *membershipRegistrationService) recordInternalRegistration(ctx context.Context, m domain.RegisteredInternalMembership, email string) {
	key := domain.InternalMembershipKey(m.ProjectContactID)
	now := time.Now().UTC()
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordRegistrationStepTimeout)
	defer cancel()
	if _, err := s.steps.Upsert(recordCtx, domain.UpsertOnboardingStepRequest{
		MembershipSfID:   key,
		Step:             domain.OnboardingStepRegistration,
		Status:           domain.OnboardingStepSucceeded,
		EventType:        domain.SalesforceEventUpdated,
		EventModifiedOn:  now,
		Email:            email,
		ProjectContactID: &m.ProjectContactID,
		UpdatedBy:        domain.PortalMembershipWriteActor,
	}); err != nil {
		slog.ErrorContext(ctx, "register memberships: recording the REGISTRATION step for an internal membership failed", "membershipKey", key, "err", err)
	}
	if s.publisher == nil {
		return
	}
	payload, err := json.Marshal(events.ProjectContactRegisteredPayload{
		MembershipSfID:  key,
		Email:           email,
		GivenName:       m.GivenName,
		FamilyName:      m.FamilyName,
		ProjectName:     m.ProjectName,
		ProjectKey:      m.ProjectKey,
		EventModifiedOn: now.Format(time.RFC3339Nano),
	})
	if err != nil {
		slog.ErrorContext(ctx, "register memberships: encode project_contact.registered payload", "membershipKey", key, "err", err)
		return
	}
	pubCtx, pubCancel := context.WithTimeout(context.WithoutCancel(ctx), publishInvitedTimeout)
	defer pubCancel()
	if err := s.publisher.Publish(pubCtx, events.TypeProjectContactRegistered, key, payload); err != nil {
		slog.ErrorContext(ctx, "register memberships: publish project_contact.registered", "membershipKey", key, "err", err)
	}
}
