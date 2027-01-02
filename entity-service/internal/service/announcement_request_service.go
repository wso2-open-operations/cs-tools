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
	"strings"
	"sync"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// autoPublishClaimStaleAfter bounds how long AutoPublish's own claim on a
// row (ClaimForAutoPublish) is honored once taken. The claim is always
// released (ReleaseAutoPublishClaim) when an attempt ends, success or
// failure — this staleness window only matters if the process holding it is
// killed outright (e.g. the scheduled task's own process is terminated
// mid-tick) and never gets to run that release at all.
//
// Must stay comfortably above the handler's own request timeout
// (entity-service/internal/handler/announcement_request_handler.go's
// autoPublishHandlerTimeout, currently 11 minutes plus a write-deadline
// buffer) — a still-legitimately-running attempt must never be mistaken for
// a dead one and reclaimed out from under itself. 13 minutes leaves ~90s of
// margin above that handler timeout, and still comfortably under the
// scheduled task's own ~15-minute tick cadence, so a genuinely orphaned
// claim (the scheduled task's process killed mid-attempt, never reaching
// the release above) is recognized as stale close to the next tick anyway,
// not several ticks later.
const autoPublishClaimStaleAfter = repository.PublishClaimStaleAfter

// autoPublishFanOutConcurrency bounds how many projects' case creation (and,
// for a security announcement, tag attach) AutoPublish runs at once. Mirrors
// the CSM portal webapp's own ANNOUNCEMENT_CASE_CREATE_CONCURRENCY_LIMIT for
// the manual Publish path (usePublishAnnouncementRequest.ts) — the same
// conservative starting point already proven safe there, not a number
// invented fresh for this path.
const autoPublishFanOutConcurrency = 5

// autoPublishSecurityTagLabel must match the webapp's own
// SECURITY_ANNOUNCEMENT_TAG_LABEL constant
// (CreateCustomerAnnouncementForm.tsx) exactly — AutoPublish attaches the
// identical tag a manual, browser-driven Publish would, just from a
// different (server-side) caller.
const autoPublishSecurityTagLabel = "Security Announcement"

// caseFanOutClient is the narrow subset of CaseService AutoPublish needs to
// create real cases and attach the mandatory security tag, in-process. This
// can't go through the public HTTP case-creation endpoints at all — both
// CaseService.CreateCase and AddCaseTag hard-require a real browser user's
// x-user-id-token to resolve who's acting (see case_service.go), which
// neither this service nor a scheduled job ever has. Calling the same
// CaseService methods directly, in-process, sidesteps that entirely: the
// actor is already known from the announcement_request row itself (CreatedBy
// for CreateCase, CreatedByEmail for AddCaseTagAs — see each call site for
// why), so there's nothing to resolve from a token at all. AddCaseTagAs is
// deliberately used here instead of AddCaseTag: the latter still hard-fails
// with "x-user-id-token header is required" on this caller's token-less
// ctx (found live — every AutoPublish tag attach failed on a security
// announcement until this was fixed), the former was built specifically so
// this caller doesn't need one.
type caseFanOutClient interface {
	CreateCase(ctx context.Context, req domain.CreateCaseRequest) (domain.CreateCaseResponse, error)
	AddCaseTagAs(ctx context.Context, caseID, label, actorEmail string) (domain.Tag, error)
}

type announcementRequestService struct {
	repo   repository.AnnouncementRequestRepository
	cases  caseFanOutClient
	access AccessService
	// approvals and notifier are set by WithAnnouncementApprovals; without them
	// no approval email is published (the approval request itself is still
	// opened and decided by the repository).
	approvals repository.ApprovalRequestRepository
	notifier  *approvalNotifier
}

// WithAnnouncementApprovals attaches the approval request lookup and the
// approval.requested / approval.decided publisher to an announcement request
// service. publisher may be nil. A no-op if svc is not the Postgres
// *announcementRequestService.
func WithAnnouncementApprovals(svc AnnouncementRequestService, approvals repository.ApprovalRequestRepository, publisher EventPublisherService) AnnouncementRequestService {
	if as, ok := svc.(*announcementRequestService); ok {
		as.approvals = approvals
		as.notifier = newApprovalNotifier(publisher)
	}
	return svc
}

// NewAnnouncementRequestService constructs an AnnouncementRequestService
// backed by the given repository. cases/access back AutoPublish only (see
// its own doc comment) — every other method here ignores both.
func NewAnnouncementRequestService(repo repository.AnnouncementRequestRepository, cases caseFanOutClient, access AccessService) AnnouncementRequestService {
	return &announcementRequestService{repo: repo, cases: cases, access: access}
}

// requireInternalCaller rejects anyone whose AccessScope is not Unrestricted,
// and any read-only caller too, since auto-publish changes data. Mirrors onboarding_step_service.go's/sla_status_service.go's own helper
// of the same name and same reasoning: AutoPublish has no per-caller scope
// short of "internal service" that would be safe to hand this out under, the
// same rationale sla_status_service.go's own copy documents.
func (s *announcementRequestService) requireInternalCaller(ctx context.Context) error {
	return RequireInternalWriter(ctx, s.access, "auto-publish is only available to internal services")
}

// CreateDraft implements AnnouncementRequestService.
func (s *announcementRequestService) CreateDraft(ctx context.Context, req domain.CreateAnnouncementRequestRequest) (domain.AnnouncementRequest, error) {
	if req.Kind != domain.AnnouncementRequestKindCustomer && req.Kind != domain.AnnouncementRequestKindEOL {
		return domain.AnnouncementRequest{}, &apierror.ValidationError{Msg: "kind must be \"customer\" or \"eol\""}
	}
	if strings.TrimSpace(req.CreatedBy) == "" {
		return domain.AnnouncementRequest{}, &apierror.ValidationError{Msg: "createdBy is required"}
	}
	return s.repo.Create(ctx, req)
}

// Get implements AnnouncementRequestService.
func (s *announcementRequestService) Get(ctx context.Context, id string) (domain.AnnouncementRequest, error) {
	if strings.TrimSpace(id) == "" {
		return domain.AnnouncementRequest{}, &apierror.ValidationError{Msg: "id is required"}
	}
	return s.repo.Get(ctx, id)
}

// Search implements AnnouncementRequestService.
func (s *announcementRequestService) Search(ctx context.Context, req domain.SearchAnnouncementRequestsRequest) (domain.SearchAnnouncementRequestsResponse, error) {
	if err := normalizePagination(&req.Pagination); err != nil {
		return domain.SearchAnnouncementRequestsResponse{}, err
	}
	if req.State != nil && !isValidAnnouncementRequestState(*req.State) {
		return domain.SearchAnnouncementRequestsResponse{}, &apierror.ValidationError{Msg: "state must be one of: draft, pending_approval, approved, published"}
	}
	for _, st := range req.States {
		if !isValidAnnouncementRequestState(st) {
			return domain.SearchAnnouncementRequestsResponse{}, &apierror.ValidationError{Msg: "states must each be one of: draft, pending_approval, approved, published"}
		}
	}
	// "Combined" means the field was sent at all, so these compare against nil
	// rather than len(): an explicit `"states": []` decodes to a non-nil empty
	// slice, and a request that names both fields is contradictory even when
	// one of them is empty. States on its own, empty or omitted, still just
	// means "no state filter."
	if req.State != nil && req.States != nil {
		return domain.SearchAnnouncementRequestsResponse{}, &apierror.ValidationError{Msg: "state cannot be combined with states"}
	}
	if req.ReadyForScheduledPublish && (req.State != nil || req.States != nil) {
		return domain.SearchAnnouncementRequestsResponse{}, &apierror.ValidationError{Msg: "readyForScheduledPublish cannot be combined with state or states"}
	}

	requests, total, err := s.repo.Search(ctx, req)
	if err != nil {
		return domain.SearchAnnouncementRequestsResponse{}, err
	}
	return domain.SearchAnnouncementRequestsResponse{
		Requests: requests,
		Total:    total,
		Limit:    req.Pagination.Limit,
		Offset:   req.Pagination.Offset,
		HasMore:  req.Pagination.Offset+len(requests) < total,
	}, nil
}

// Update implements AnnouncementRequestService.
//
// What actually happens is entirely decided by the row's *current* state,
// not by anything the caller chooses:
//   - draft: a plain field update, no state change.
//   - pending_approval: the same field update, but also reverts to draft
//     as one atomic side effect (clearing the dry-run record and the
//     frozen audience snapshot) — the content is out for real review over
//     email, so a silent change under the reviewer isn't safe, and the old
//     dry run no longer describes whatever's about to be re-submitted.
//   - approved: subject/description/security-flag may still be updated in
//     place with no state change and no audience change — a human has
//     already said yes over email, so this is a deliberate trade-off,
//     accepted explicitly: a post-approval edit is not re-verified against
//     a fresh dry run before Publish. AudienceDefinition is rejected here
//     (the approved snapshot must never silently change).
//   - published: rejected — nothing about a published request is editable
//     through this entity; the real cases it fanned out into are the
//     record from this point on.
func (s *announcementRequestService) Update(ctx context.Context, id string, req domain.UpdateAnnouncementRequestRequest) (domain.AnnouncementRequest, error) {
	if strings.TrimSpace(req.ActorID) == "" {
		return domain.AnnouncementRequest{}, &apierror.ValidationError{Msg: "actorId is required"}
	}

	current, err := s.repo.Get(ctx, id)
	if err != nil {
		return domain.AnnouncementRequest{}, err
	}

	switch current.State {
	case domain.AnnouncementRequestStateDraft:
		return s.repo.Update(ctx, id, domain.AnnouncementRequestStateDraft, req)
	case domain.AnnouncementRequestStatePendingApproval:
		return s.repo.RevertToDraft(ctx, id, req)
	case domain.AnnouncementRequestStateApproved:
		if len(req.AudienceDefinition) > 0 {
			return domain.AnnouncementRequest{}, &apierror.ValidationError{Msg: "audience cannot be changed on an approved request — the approved audience snapshot is frozen"}
		}
		// The approval covers the text an approver saw. A change to it takes the
		// request back to draft, so it is reviewed again before anyone sends it.
		if announcementContentChanged(current, req) {
			return s.repo.RevertToDraft(ctx, id, req)
		}
		return s.repo.Update(ctx, id, domain.AnnouncementRequestStateApproved, req)
	default: // published
		return domain.AnnouncementRequest{}, &apierror.ConflictError{Msg: "a published announcement request cannot be edited"}
	}
}

// announcementContentChanged reports whether req would change what an approver
// reviewed: the subject, the description or the security flag.
func announcementContentChanged(current domain.AnnouncementRequest, req domain.UpdateAnnouncementRequestRequest) bool {
	return (req.Subject != nil && *req.Subject != current.Subject) ||
		(req.Description != nil && *req.Description != current.Description) ||
		(req.IsSecurityAnnouncement != nil && *req.IsSecurityAnnouncement != current.IsSecurityAnnouncement)
}

// RecordDryRun implements AnnouncementRequestService. Allowed only from
// draft — recording a dry run against a request that's already left draft
// makes no sense (pending_approval/approved already snapshot a specific
// version, and a published request is done).
func (s *announcementRequestService) RecordDryRun(ctx context.Context, id string, req domain.RecordAnnouncementDryRunRequest) (domain.AnnouncementRequest, error) {
	if strings.TrimSpace(req.CaseID) == "" {
		return domain.AnnouncementRequest{}, &apierror.ValidationError{Msg: "caseId is required"}
	}
	if strings.TrimSpace(req.ActorID) == "" {
		return domain.AnnouncementRequest{}, &apierror.ValidationError{Msg: "actorId is required"}
	}

	current, err := s.repo.Get(ctx, id)
	if err != nil {
		return domain.AnnouncementRequest{}, err
	}
	if current.State != domain.AnnouncementRequestStateDraft {
		return domain.AnnouncementRequest{}, &apierror.ConflictError{Msg: "a dry run can only be recorded while the request is in draft, not " + string(current.State)}
	}
	return s.repo.RecordDryRun(ctx, id, req)
}

// Submit implements AnnouncementRequestService. Rejects unless the current
// state is draft and a dry run has already been recorded — the dry-run case
// is the only preview the approver ever sees (there is no other rendering
// surface in this slice), so submitting without one would send an approval
// request for content nobody has actually looked at rendered.
func (s *announcementRequestService) Submit(ctx context.Context, id string, req domain.SubmitAnnouncementRequestRequest) (domain.AnnouncementRequest, error) {
	if strings.TrimSpace(req.ActorID) == "" {
		return domain.AnnouncementRequest{}, &apierror.ValidationError{Msg: "actorId is required"}
	}
	if len(req.ResolvedProjectIDs) == 0 {
		return domain.AnnouncementRequest{}, &apierror.ValidationError{Msg: "resolvedProjectIds must not be empty"}
	}

	email, err := newApprovalEmail(req.SendEmail, req.NotifyEmails, req.CCEmails, req.Message)
	if err != nil {
		return domain.AnnouncementRequest{}, err
	}
	current, err := s.repo.Get(ctx, id)
	if err != nil {
		return domain.AnnouncementRequest{}, err
	}
	if current.State != domain.AnnouncementRequestStateDraft {
		return domain.AnnouncementRequest{}, &apierror.ConflictError{Msg: "only a draft can be submitted for approval, not " + string(current.State)}
	}
	if current.DryRunCaseID == nil {
		return domain.AnnouncementRequest{}, &apierror.ConflictError{Msg: "a dry run must be recorded before submitting for approval"}
	}
	submitted, err := s.repo.Submit(ctx, id, req)
	if err != nil {
		return domain.AnnouncementRequest{}, err
	}
	s.announceApproval(ctx, domain.ApprovalEntityAnnouncement, submitted.ID, email, false)
	return submitted, nil
}

// announceApproval publishes the approval event for the announcement's newest
// approval request: requested after a submit, decided after an approval. It
// never fails the call it follows.
func (s *announcementRequestService) announceApproval(ctx context.Context, entityType, entityID string, email approvalEmail, decided bool) {
	if s.approvals == nil || s.notifier == nil {
		return
	}
	// The approval has already committed: a caller that has gone away must not
	// stop the notice, so it runs on a detached, bounded context.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), approvalPublishTimeout)
	defer cancel()
	row, err := s.approvals.LatestForEntity(ctx, entityType, entityID)
	if err != nil || row == nil {
		slog.ErrorContext(ctx, "announcement approval: could not read the approval request to announce", "entityType", entityType, "entityId", entityID)
		return
	}
	if decided {
		s.notifier.decided(ctx, *row, approvalCreatorEmail(ctx, s.approvals, *row))
		return
	}
	*row = saveApprovalEmail(ctx, s.approvals, *row, email)
	if !email.Send {
		return
	}
	banner, announcement := approvalPreviewForEmail(ctx, s.approvals, *row)
	s.notifier.requested(ctx, *row, approvalFirstNames(ctx, s.approvals, row.Recipients), banner, announcement)
}

// Approve implements AnnouncementRequestService. Rejects unless the current
// state is pending_approval. There is no approver-role check here: whether the
// caller may approve (the approver role or an admin) is csm-portal-backend's
// route check, as for banners. The rule kept here is the second person: the
// repository refuses (403 approval_self_decision) the person who wrote or
// submitted the announcement, under the row lock, and decides the announcement's
// approval request in the same transaction.
func (s *announcementRequestService) Approve(ctx context.Context, id, actorID, actorEmail string) (domain.AnnouncementRequest, error) {
	if strings.TrimSpace(actorID) == "" {
		return domain.AnnouncementRequest{}, &apierror.ValidationError{Msg: "actorId is required"}
	}

	current, err := s.repo.Get(ctx, id)
	if err != nil {
		return domain.AnnouncementRequest{}, err
	}
	if current.State != domain.AnnouncementRequestStatePendingApproval {
		return domain.AnnouncementRequest{}, &apierror.ConflictError{Msg: "only a request pending approval can be approved, not " + string(current.State)}
	}
	approved, err := s.repo.Approve(ctx, id, actorID, actorEmail)
	if err != nil {
		return domain.AnnouncementRequest{}, err
	}
	s.announceApproval(ctx, domain.ApprovalEntityAnnouncement, approved.ID, approvalEmail{}, true)
	return approved, nil
}

// MarkPublished implements AnnouncementRequestService. Rejects unless the
// current state is approved. This never creates the real per-project cases
// itself — the caller (the webapp's own publish flow) does that fan-out
// exactly as it already does today; this call only records that it
// happened, by whom, when, and which case ids resulted.
func (s *announcementRequestService) MarkPublished(ctx context.Context, id, actorID, actorEmail string, caseIDs []string) (domain.AnnouncementRequest, error) {
	if strings.TrimSpace(actorID) == "" {
		return domain.AnnouncementRequest{}, &apierror.ValidationError{Msg: "actorId is required"}
	}
	if len(caseIDs) == 0 {
		return domain.AnnouncementRequest{}, &apierror.ValidationError{Msg: "caseIds must not be empty"}
	}

	current, err := s.repo.Get(ctx, id)
	if err != nil {
		return domain.AnnouncementRequest{}, err
	}
	if current.State != domain.AnnouncementRequestStateApproved {
		return domain.AnnouncementRequest{}, &apierror.ConflictError{Msg: "only an approved request can be published, not " + string(current.State)}
	}
	// Anyone the CSM portal backend lets create announcements may send an
	// approved one, not only its creator: the creator can be away when it is
	// due, and the approval is what authorises the send. The route's own
	// permission is the one check, and the cases are attributed to whoever
	// sends them.
	return s.repo.MarkPublished(ctx, id, actorID, actorEmail, caseIDs)
}

// Schedule implements AnnouncementRequestService. Sets or clears (nil)
// scheduledFor for an approved request -- open to anyone who may publish it,
// as scheduling is only choosing when Publish happens. A non-nil
// scheduledFor must be strictly in the future; scheduling "now" or the past
// makes no sense here -- use Publish directly instead.
func (s *announcementRequestService) Schedule(ctx context.Context, id, actorID, actorEmail string, scheduledFor *time.Time) (domain.AnnouncementRequest, error) {
	if strings.TrimSpace(actorID) == "" {
		return domain.AnnouncementRequest{}, &apierror.ValidationError{Msg: "actorId is required"}
	}
	if scheduledFor != nil && !scheduledFor.After(time.Now()) {
		return domain.AnnouncementRequest{}, &apierror.ValidationError{Msg: "scheduledFor must be in the future"}
	}

	current, err := s.repo.Get(ctx, id)
	if err != nil {
		return domain.AnnouncementRequest{}, err
	}
	if current.State != domain.AnnouncementRequestStateApproved {
		return domain.AnnouncementRequest{}, &apierror.ConflictError{Msg: "only an approved request can be scheduled, not " + string(current.State)}
	}
	return s.repo.SetSchedule(ctx, id, scheduledFor)
}

// ClaimPublish implements AnnouncementRequestService. Only an approved request
// can be claimed; the claim is the same one AutoPublish takes, so a person's
// send and the scheduled one exclude each other too.
func (s *announcementRequestService) ClaimPublish(ctx context.Context, id, actorID string) (domain.AnnouncementRequest, error) {
	if strings.TrimSpace(actorID) == "" {
		return domain.AnnouncementRequest{}, &apierror.ValidationError{Msg: "actorId is required"}
	}
	current, err := s.repo.Get(ctx, id)
	if err != nil {
		return domain.AnnouncementRequest{}, err
	}
	if current.State != domain.AnnouncementRequestStateApproved {
		return domain.AnnouncementRequest{}, &apierror.ConflictError{Msg: "only an approved request can be published, not " + string(current.State)}
	}
	return s.repo.ClaimForPublish(ctx, id, autoPublishClaimStaleAfter)
}

// ReleasePublishClaim implements AnnouncementRequestService.
func (s *announcementRequestService) ReleasePublishClaim(ctx context.Context, id, actorID string) (domain.AnnouncementRequest, error) {
	if strings.TrimSpace(actorID) == "" {
		return domain.AnnouncementRequest{}, &apierror.ValidationError{Msg: "actorId is required"}
	}
	if err := s.repo.ReleaseAutoPublishClaim(ctx, id); err != nil {
		return domain.AnnouncementRequest{}, err
	}
	return s.repo.Get(ctx, id)
}

// AutoPublish implements AnnouncementRequestService. Internal-caller-only
// (see requireInternalCaller) — the automatic-publish path
// operations/csm-scheduled-tasks' publish_scheduled_announcements sub-cron
// calls once ScheduledFor has arrived. Runs the identical fan-out a manual,
// browser-driven Publish does (create a case per unresolved project, attach
// the mandatory security tag, record the outcome to the delivery ledger,
// mark published once every project has succeeded) but in-process, using
// the row's own CreatedBy/CreatedByEmail for case attribution — there is no
// browser session to authenticate this call with at all, unlike the
// webapp's own usePublishAnnouncementRequest hook, which remains completely
// unchanged and still drives the manual path itself.
//
// Resumable exactly like the manual flow's own hydration: it reads
// ListDeliveries first and only attempts whatever's still outstanding, so
// calling this repeatedly for the same request (as the sub-cron does, once
// per tick, until it succeeds) never re-creates an already-succeeded
// project's case. A pass that still has outstanding failures or tag
// failures returns a ConflictError and leaves the row approved — the next
// tick retries just what's left, identical to the manual "Retry failed
// projects" button.
//
// Bounded-concurrent (autoPublishFanOutConcurrency projects at once), not
// fully sequential and not unbounded — mirroring the webapp's own fan-out
// (usePublishAnnouncementRequest.ts), which limits concurrency for the same
// reason this now does too: a large announcement's audience (well into the
// thousands of projects) makes one-at-a-time impractically slow, but
// unbounded concurrency would throw an unbounded burst of CreateCase/
// AddCaseTagAs calls at the database all at once.
//
// Every project's outcome is recorded to the delivery ledger the moment
// it's known, not batched into one call at the end of the whole fan-out —
// this request runs under its own extended handler timeout (see
// AutoPublishAnnouncementRequest's own doc comment), not the global 30s
// default, but a batch large enough to still exceed even that would
// otherwise have every already-created case for that pass silently lost
// from the ledger the instant the context is cancelled, causing the next
// tick to recreate them. Each per-item ledger write uses
// context.WithoutCancel(ctx) for the same reason: the call it's recording
// already happened for real (a case now exists, or a tag attach already
// failed) regardless of whether this request's own deadline has since
// passed, so recording it must not be aborted by that same cancellation.
//
// A ledger-write failure (recordNow returning an error) does not abort the
// rest of the batch the way it once did when this loop was sequential —
// every already-launched project's own outcome is still recorded
// regardless, and only the first such error is returned once the whole
// batch finishes. Aborting mid-batch would leave every concurrently
// in-flight project's real outcome (a case that now genuinely exists)
// unrecorded, which the next tick would then have no way to distinguish
// from a project that was never attempted at all.
//
// Guarded by ClaimForAutoPublish/ReleaseAutoPublishClaim so two overlapping
// AutoPublish attempts for the same row (e.g. a tick that's still running
// when the next one starts) can't both fan out to the same projects at
// once. This does NOT close the narrower race against a manual, browser-
// driven Publish click landing in the same window — that flow has no
// notion of this claim at all, and closing that would mean changing the
// manual Publish flow itself, which is explicitly out of scope (Publish now
// stays untouched). Accepted as a known, narrow residual risk: it needs a
// human to click Publish at almost the exact moment a tick is mid-fan-out
// for that same request.
func (s *announcementRequestService) AutoPublish(ctx context.Context, id string) (domain.AnnouncementRequest, error) {
	if err := s.requireInternalCaller(ctx); err != nil {
		return domain.AnnouncementRequest{}, err
	}

	current, err := s.repo.Get(ctx, id)
	if err != nil {
		return domain.AnnouncementRequest{}, err
	}
	if current.State != domain.AnnouncementRequestStateApproved {
		return domain.AnnouncementRequest{}, &apierror.ConflictError{Msg: "only an approved request can be auto-published, not " + string(current.State)}
	}
	if current.ScheduledFor == nil || current.ScheduledFor.After(time.Now()) {
		return domain.AnnouncementRequest{}, &apierror.ConflictError{Msg: "this request's scheduled time has not arrived"}
	}
	if len(current.ResolvedProjectIDs) == 0 {
		return domain.AnnouncementRequest{}, &apierror.ConflictError{Msg: "this request has no resolved audience to publish to"}
	}
	if current.IsSecurityAnnouncement && (current.CreatedByEmail == nil || *current.CreatedByEmail == "") {
		// AddCaseTagAs needs a real actor email -- there's no token on this
		// caller's ctx to fall back to resolving one from (see
		// caseFanOutClient's own doc comment). Every request submitted since
		// CreatedByEmail existed has one; a row from before that still
		// wouldn't be safe to guess an actor for.
		return domain.AnnouncementRequest{}, &apierror.ConflictError{Msg: "this security announcement has no recorded creator email to attach the tag as"}
	}

	current, err = s.repo.ClaimForAutoPublish(ctx, id, autoPublishClaimStaleAfter)
	if err != nil {
		return domain.AnnouncementRequest{}, err
	}
	defer func() {
		if releaseErr := s.repo.ReleaseAutoPublishClaim(context.WithoutCancel(ctx), id); releaseErr != nil {
			slog.ErrorContext(ctx, "auto-publish: failed to release claim", "announcementRequestID", id, "error", releaseErr)
		}
	}()

	deliveries, err := s.repo.ListDeliveries(ctx, id)
	if err != nil {
		return domain.AnnouncementRequest{}, err
	}

	// Resolved once, nil-safe, reused by both the tag-attach loops below and
	// MarkPublished at the end: the guard above only proves CreatedByEmail
	// is set when IsSecurityAnnouncement is true *right now* -- a stale
	// tag-failed delivery from before an edit toggled that flag off is a
	// state this code doesn't otherwise reach, but this avoids a nil
	// dereference in the tag-attach loops either way.
	var actorEmail string
	if current.CreatedByEmail != nil {
		actorEmail = *current.CreatedByEmail
	}

	succeeded := make(map[string]bool, len(deliveries))
	caseIDByProject := make(map[string]string, len(deliveries))
	failedTagCaseByProject := make(map[string]string)
	for _, d := range deliveries {
		switch d.Status {
		case domain.AnnouncementRequestDeliveryStatusSucceeded:
			succeeded[d.ProjectID] = true
			if d.CaseID != nil {
				caseIDByProject[d.ProjectID] = *d.CaseID
			}
		case domain.AnnouncementRequestDeliveryStatusTagFailed:
			// The case is real either way — must not be re-created, only
			// its tag retried below.
			succeeded[d.ProjectID] = true
			if d.CaseID != nil {
				caseIDByProject[d.ProjectID] = *d.CaseID
				failedTagCaseByProject[d.ProjectID] = *d.CaseID
			}
		}
		// failed: nothing to seed — case creation is retried in the pending
		// loop below, same as a project with no delivery row at all.
	}

	// recordNow persists one project's outcome immediately — see this
	// method's own doc comment for why this can't wait until the end of
	// the whole fan-out.
	recordNow := func(entry domain.RecordAnnouncementRequestDeliveryInput) error {
		_, err := s.RecordDeliveries(context.WithoutCancel(ctx), id, current.CreatedBy, []domain.RecordAnnouncementRequestDeliveryInput{entry})
		return err
	}

	// mu guards every piece of state below that's written from more than one
	// goroutine: stillFailingTags/stillFailingCases (both phases), caseIDByProject
	// (phase two only), and firstErr (both). recordNow's own network call
	// and DB write need no locking of their own — s.repo's pool is already
	// safe for concurrent use, and each call records a different project.
	var (
		mu               sync.Mutex
		stillFailingTags []string
		firstErr         error
		// deferredWork is set (from the sequential launching loops below, never
		// from a spawned goroutine, so it needs no lock of its own) when ctx
		// expires before every project could even be attempted. Without this,
		// a project skipped entirely (never launched, so never added to
		// stillFailingCases/stillFailingTags either) would be silently treated
		// as if it didn't exist -- letting the "nothing left failing" check
		// below reach MarkPublished for a batch that was actually incomplete.
		deferredWork bool
	)
	recordFirstErr := func(err error) {
		mu.Lock()
		defer mu.Unlock()
		if firstErr == nil {
			firstErr = err
		}
	}

	// Retry any earlier tag failures first, reusing the case that already
	// exists rather than creating a second one for the same project. Bounded
	// concurrent, same as the fan-out below — see this method's own doc
	// comment for why. Each launch acquires its semaphore slot via ctx so a
	// launch that's still waiting for a slot when ctx expires (autoPublishHandlerTimeout)
	// gives up instead of eventually launching real, already-doomed work --
	// see recordNow's own doc comment for why work already launched still
	// gets its outcome recorded regardless.
	var tagRetryWG sync.WaitGroup
	tagRetrySem := make(chan struct{}, autoPublishFanOutConcurrency)
	for projectID, caseID := range failedTagCaseByProject {
		select {
		case tagRetrySem <- struct{}{}:
		case <-ctx.Done():
			deferredWork = true
			continue
		}
		tagRetryWG.Add(1)
		go func(projectID, caseID string) {
			defer tagRetryWG.Done()
			defer func() { <-tagRetrySem }()
			if _, err := s.cases.AddCaseTagAs(ctx, caseID, autoPublishSecurityTagLabel, actorEmail); err != nil {
				mu.Lock()
				stillFailingTags = append(stillFailingTags, projectID)
				mu.Unlock()
				if err := recordNow(domain.RecordAnnouncementRequestDeliveryInput{ProjectID: projectID, CaseID: &caseID, Status: domain.AnnouncementRequestDeliveryStatusTagFailed}); err != nil {
					recordFirstErr(err)
				}
				return
			}
			if err := recordNow(domain.RecordAnnouncementRequestDeliveryInput{ProjectID: projectID, CaseID: &caseID, Status: domain.AnnouncementRequestDeliveryStatusSucceeded}); err != nil {
				recordFirstErr(err)
			}
		}(projectID, caseID)
	}
	tagRetryWG.Wait()

	// Fan out to every resolved project with no successful delivery yet.
	// Bounded concurrent — see this method's own doc comment.
	var (
		fanOutWG          sync.WaitGroup
		stillFailingCases []string
	)
	fanOutSem := make(chan struct{}, autoPublishFanOutConcurrency)
	for _, projectID := range current.ResolvedProjectIDs {
		if succeeded[projectID] {
			continue
		}
		select {
		case fanOutSem <- struct{}{}:
		case <-ctx.Done():
			deferredWork = true
			continue
		}
		fanOutWG.Add(1)
		go func(projectID string) {
			defer fanOutWG.Done()
			defer func() { <-fanOutSem }()

			created, err := s.cases.CreateCase(ctx, domain.CreateCaseRequest{
				CreatedBy:              current.CreatedBy,
				Type:                   "announcement",
				ProjectID:              projectID,
				Subject:                current.Subject,
				Description:            current.Description,
				IsSecurityAnnouncement: current.IsSecurityAnnouncement,
			})
			if err != nil {
				mu.Lock()
				stillFailingCases = append(stillFailingCases, projectID)
				mu.Unlock()
				if err := recordNow(domain.RecordAnnouncementRequestDeliveryInput{ProjectID: projectID, Status: domain.AnnouncementRequestDeliveryStatusFailed}); err != nil {
					recordFirstErr(err)
				}
				return
			}
			caseID := created.Case.ID
			mu.Lock()
			caseIDByProject[projectID] = caseID
			mu.Unlock()
			if current.IsSecurityAnnouncement {
				if _, err := s.cases.AddCaseTagAs(ctx, caseID, autoPublishSecurityTagLabel, actorEmail); err != nil {
					// The case is real — this project must not be treated as
					// delivered until the tag actually attaches (see the type
					// doc comment on AnnouncementRequestDeliveryStatus), so it
					// has to block MarkPublished below exactly like a retried
					// tag failure does.
					mu.Lock()
					stillFailingTags = append(stillFailingTags, projectID)
					mu.Unlock()
					if err := recordNow(domain.RecordAnnouncementRequestDeliveryInput{ProjectID: projectID, CaseID: &caseID, Status: domain.AnnouncementRequestDeliveryStatusTagFailed}); err != nil {
						recordFirstErr(err)
					}
					return
				}
			}
			if err := recordNow(domain.RecordAnnouncementRequestDeliveryInput{ProjectID: projectID, CaseID: &caseID, Status: domain.AnnouncementRequestDeliveryStatusSucceeded}); err != nil {
				recordFirstErr(err)
			}
		}(projectID)
	}
	fanOutWG.Wait()

	if firstErr != nil {
		return domain.AnnouncementRequest{}, firstErr
	}

	if deferredWork || len(stillFailingCases) > 0 || len(stillFailingTags) > 0 {
		msg := fmt.Sprintf(
			"not yet fully delivered — %d project(s) failed case creation, %d project(s) failed the security tag",
			len(stillFailingCases), len(stillFailingTags),
		)
		if deferredWork {
			msg += "; some project work was deferred because the context expired"
		}
		msg += "; will retry next tick"
		return domain.AnnouncementRequest{}, &apierror.ConflictError{Msg: msg}
	}

	caseIDs := make([]string, 0, len(caseIDByProject))
	for _, caseID := range caseIDByProject {
		caseIDs = append(caseIDs, caseID)
	}
	return s.MarkPublished(context.WithoutCancel(ctx), id, current.CreatedBy, actorEmail, caseIDs)
}

// AddUpdate implements AnnouncementRequestService. Rejects unless the current
// state is published. The follow-up is saved pending approval and sent for
// approval like the announcement was: nothing reaches a customer until an
// approver approves it and a person posts it. Anyone the CSM portal backend
// lets create announcements may add one, as for Publish.
func (s *announcementRequestService) AddUpdate(ctx context.Context, id string, req domain.CreateAnnouncementRequestUpdateRequest) (domain.AnnouncementRequestUpdate, error) {
	if strings.TrimSpace(req.ActorID) == "" {
		return domain.AnnouncementRequestUpdate{}, &apierror.ValidationError{Msg: "actorId is required"}
	}
	if strings.TrimSpace(req.Content) == "" {
		return domain.AnnouncementRequestUpdate{}, &apierror.ValidationError{Msg: "content is required"}
	}
	email, err := newApprovalEmail(req.SendEmail, req.NotifyEmails, req.CCEmails, req.Message)
	if err != nil {
		return domain.AnnouncementRequestUpdate{}, err
	}

	current, err := s.repo.Get(ctx, id)
	if err != nil {
		return domain.AnnouncementRequestUpdate{}, err
	}
	if current.State != domain.AnnouncementRequestStatePublished {
		return domain.AnnouncementRequestUpdate{}, &apierror.ConflictError{Msg: "an update can only be posted for a published request, not " + string(current.State)}
	}
	update, err := s.repo.CreateUpdate(ctx, id, req.Content, req.ActorID, req.ActorEmail)
	if err != nil {
		return domain.AnnouncementRequestUpdate{}, err
	}
	s.announceApproval(ctx, domain.ApprovalEntityAnnouncementUpdate, update.ID, email, false)
	return update, nil
}

// ClaimUpdatePost implements AnnouncementRequestService: only an approved
// follow-up can be claimed, and only by one person at a time.
func (s *announcementRequestService) ClaimUpdatePost(ctx context.Context, id, updateID, actorID string) (domain.AnnouncementRequestUpdate, error) {
	if strings.TrimSpace(actorID) == "" {
		return domain.AnnouncementRequestUpdate{}, &apierror.ValidationError{Msg: "actorId is required"}
	}
	return s.repo.ClaimUpdatePost(ctx, id, updateID, autoPublishClaimStaleAfter)
}

// ReleaseUpdatePostClaim implements AnnouncementRequestService.
func (s *announcementRequestService) ReleaseUpdatePostClaim(ctx context.Context, id, updateID, actorID string) (domain.AnnouncementRequestUpdate, error) {
	if strings.TrimSpace(actorID) == "" {
		return domain.AnnouncementRequestUpdate{}, &apierror.ValidationError{Msg: "actorId is required"}
	}
	if err := s.repo.ReleaseUpdatePostClaim(ctx, id, updateID); err != nil {
		return domain.AnnouncementRequestUpdate{}, err
	}
	return s.repo.GetUpdate(ctx, id, updateID)
}

// RecordUpdateDeliveries implements AnnouncementRequestService.
func (s *announcementRequestService) RecordUpdateDeliveries(ctx context.Context, id, updateID string, req domain.RecordAnnouncementUpdateDeliveriesRequest) (domain.AnnouncementRequestUpdate, error) {
	if strings.TrimSpace(req.ActorID) == "" {
		return domain.AnnouncementRequestUpdate{}, &apierror.ValidationError{Msg: "actorId is required"}
	}
	if len(req.CaseIDs) == 0 {
		return domain.AnnouncementRequestUpdate{}, &apierror.ValidationError{Msg: "caseIds must not be empty"}
	}
	for _, c := range req.CaseIDs {
		if strings.TrimSpace(c) == "" || len(c) > 100 {
			return domain.AnnouncementRequestUpdate{}, &apierror.ValidationError{Msg: "caseIds must be non-empty and at most 100 characters each"}
		}
	}
	return s.repo.RecordUpdateDeliveries(ctx, id, updateID, req.CaseIDs)
}

// MarkUpdatePosted implements AnnouncementRequestService: records that the
// browser's fan-out put the approved follow-up on the cases. It is refused
// (409) while any case the announcement created has no delivery recorded, so a
// follow-up is never marked posted without having been sent.
func (s *announcementRequestService) MarkUpdatePosted(ctx context.Context, id, updateID, actorID string) (domain.AnnouncementRequestUpdate, error) {
	if strings.TrimSpace(actorID) == "" {
		return domain.AnnouncementRequestUpdate{}, &apierror.ValidationError{Msg: "actorId is required"}
	}
	announcement, err := s.repo.Get(ctx, id)
	if err != nil {
		return domain.AnnouncementRequestUpdate{}, err
	}
	update, err := s.repo.GetUpdate(ctx, id, updateID)
	if err != nil {
		return domain.AnnouncementRequestUpdate{}, err
	}
	posted := make(map[string]bool, len(update.PostedCaseIDs))
	for _, c := range update.PostedCaseIDs {
		posted[c] = true
	}
	missing := 0
	for _, c := range announcement.PublishedCaseIDs {
		if !posted[c] {
			missing++
		}
	}
	if missing > 0 {
		return domain.AnnouncementRequestUpdate{}, &apierror.ConflictError{Msg: fmt.Sprintf("the follow-up has not been posted to %d of the announcement's cases yet", missing)}
	}
	return s.repo.MarkUpdatePosted(ctx, id, updateID, actorID)
}

// ListUpdates implements AnnouncementRequestService.
func (s *announcementRequestService) ListUpdates(ctx context.Context, id string) (domain.SearchAnnouncementRequestUpdatesResponse, error) {
	if strings.TrimSpace(id) == "" {
		return domain.SearchAnnouncementRequestUpdatesResponse{}, &apierror.ValidationError{Msg: "id is required"}
	}
	// Confirms the request itself exists (a NotFoundError, not an empty
	// list, for a bad id) before listing what may legitimately be zero
	// updates for a real one.
	if _, err := s.repo.Get(ctx, id); err != nil {
		return domain.SearchAnnouncementRequestUpdatesResponse{}, err
	}
	updates, err := s.repo.ListUpdates(ctx, id)
	if err != nil {
		return domain.SearchAnnouncementRequestUpdatesResponse{}, err
	}
	return domain.SearchAnnouncementRequestUpdatesResponse{Updates: updates}, nil
}

var validAnnouncementRequestDeliveryStatus = map[domain.AnnouncementRequestDeliveryStatus]bool{
	domain.AnnouncementRequestDeliveryStatusSucceeded: true,
	domain.AnnouncementRequestDeliveryStatusTagFailed: true,
	domain.AnnouncementRequestDeliveryStatusFailed:    true,
}

// RecordDeliveries implements AnnouncementRequestService. Rejects unless the
// current state is approved -- the state Publish's own fan-out runs in,
// before the request reaches published. Every delivery's projectId must be
// one this request actually resolved to (current.ResolvedProjectIDs); a
// caller recording a delivery for any other project is a bug in the caller,
// not a legitimate partial-batch case.
func (s *announcementRequestService) RecordDeliveries(ctx context.Context, id, actorID string, deliveries []domain.RecordAnnouncementRequestDeliveryInput) (domain.SearchAnnouncementRequestDeliveriesResponse, error) {
	if strings.TrimSpace(actorID) == "" {
		return domain.SearchAnnouncementRequestDeliveriesResponse{}, &apierror.ValidationError{Msg: "actorId is required"}
	}
	if len(deliveries) == 0 {
		return domain.SearchAnnouncementRequestDeliveriesResponse{}, &apierror.ValidationError{Msg: "deliveries must not be empty"}
	}

	current, err := s.repo.Get(ctx, id)
	if err != nil {
		return domain.SearchAnnouncementRequestDeliveriesResponse{}, err
	}
	if current.State != domain.AnnouncementRequestStateApproved {
		return domain.SearchAnnouncementRequestDeliveriesResponse{}, &apierror.ConflictError{Msg: "deliveries can only be recorded while the request is approved, not " + string(current.State)}
	}

	resolved := make(map[string]bool, len(current.ResolvedProjectIDs))
	for _, p := range current.ResolvedProjectIDs {
		resolved[p] = true
	}
	for i, d := range deliveries {
		if strings.TrimSpace(d.ProjectID) == "" {
			return domain.SearchAnnouncementRequestDeliveriesResponse{}, &apierror.ValidationError{Msg: fmt.Sprintf("deliveries[%d].projectId is required", i)}
		}
		if !resolved[d.ProjectID] {
			return domain.SearchAnnouncementRequestDeliveriesResponse{}, &apierror.ValidationError{Msg: fmt.Sprintf("deliveries[%d].projectId %q is not part of this request's resolved audience", i, d.ProjectID)}
		}
		if !validAnnouncementRequestDeliveryStatus[d.Status] {
			return domain.SearchAnnouncementRequestDeliveriesResponse{}, &apierror.ValidationError{Msg: fmt.Sprintf("deliveries[%d].status must be one of: succeeded, tag_failed, failed", i)}
		}
		if (d.Status == domain.AnnouncementRequestDeliveryStatusSucceeded || d.Status == domain.AnnouncementRequestDeliveryStatusTagFailed) &&
			(d.CaseID == nil || strings.TrimSpace(*d.CaseID) == "") {
			return domain.SearchAnnouncementRequestDeliveriesResponse{}, &apierror.ValidationError{Msg: fmt.Sprintf("deliveries[%d].caseId is required for status %q", i, d.Status)}
		}
		if d.Status == domain.AnnouncementRequestDeliveryStatusFailed && d.CaseID != nil {
			return domain.SearchAnnouncementRequestDeliveriesResponse{}, &apierror.ValidationError{Msg: fmt.Sprintf("deliveries[%d].caseId must be omitted for status %q — a failed delivery never has a real case", i, d.Status)}
		}
	}

	saved, err := s.repo.UpsertDeliveries(ctx, id, deliveries)
	if err != nil {
		return domain.SearchAnnouncementRequestDeliveriesResponse{}, err
	}
	return domain.SearchAnnouncementRequestDeliveriesResponse{Deliveries: saved}, nil
}

// ListDeliveries implements AnnouncementRequestService.
func (s *announcementRequestService) ListDeliveries(ctx context.Context, id string) (domain.SearchAnnouncementRequestDeliveriesResponse, error) {
	if strings.TrimSpace(id) == "" {
		return domain.SearchAnnouncementRequestDeliveriesResponse{}, &apierror.ValidationError{Msg: "id is required"}
	}
	if _, err := s.repo.Get(ctx, id); err != nil {
		return domain.SearchAnnouncementRequestDeliveriesResponse{}, err
	}
	deliveries, err := s.repo.ListDeliveries(ctx, id)
	if err != nil {
		return domain.SearchAnnouncementRequestDeliveriesResponse{}, err
	}
	return domain.SearchAnnouncementRequestDeliveriesResponse{Deliveries: deliveries}, nil
}

func isValidAnnouncementRequestState(s domain.AnnouncementRequestState) bool {
	switch s {
	case domain.AnnouncementRequestStateDraft,
		domain.AnnouncementRequestStatePendingApproval,
		domain.AnnouncementRequestStateApproved,
		domain.AnnouncementRequestStatePublished:
		return true
	default:
		return false
	}
}
