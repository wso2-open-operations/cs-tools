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
	"encoding/json"
	"log/slog"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// approvalPublishTimeout bounds the event publish after a request or decision
// is stored; the publish never fails the call.
const approvalPublishTimeout = 10 * time.Second

type approvalRequestService struct {
	repo                     repository.ApprovalRequestRepository
	access                   AccessService
	csmPortalBackendClientID string
	notifier                 *approvalNotifier
}

// NewApprovalRequestService constructs an ApprovalRequestService. publisher may
// be nil: nothing is then published and the call is unaffected.
//
// Who may approve (the approver role, or an admin) is csm-portal-backend's
// check, the same split as portal banners and the de-escalators: every route
// here accepts only that backend's client id acting for a signed-in person. The
// second-person rule is enforced here, on the stored request.
func NewApprovalRequestService(repo repository.ApprovalRequestRepository, access AccessService, csmPortalBackendClientID string, publisher EventPublisherService) ApprovalRequestService {
	return &approvalRequestService{
		repo: repo, access: access, csmPortalBackendClientID: csmPortalBackendClientID,
		notifier: newApprovalNotifier(publisher),
	}
}

// requireCSMPortalBackendPerson admits only the CSM portal backend acting for a
// signed-in person, and returns that person's identity.
func requireCSMPortalBackendPerson(ctx context.Context, access AccessService, clientID string) (auth.Identity, error) {
	if err := RequireInternalCaller(ctx, access, "approval requests are only available to internal callers"); err != nil {
		return auth.Identity{}, err
	}
	id := auth.IdentityFromContext(ctx)
	if strings.TrimSpace(id.UserEmail) == "" {
		return auth.Identity{}, &apierror.ForbiddenError{Msg: "approval requests can only be used by a signed-in person"}
	}
	if clientID == "" || id.ClientID != clientID {
		return auth.Identity{}, &apierror.ForbiddenError{Msg: "approval requests can only be used through the CSM Portal"}
	}
	return id, nil
}

func validApprovalEntityType(t string) bool {
	return t == domain.ApprovalEntityBanner || t == domain.ApprovalEntityAnnouncement || t == domain.ApprovalEntityAnnouncementUpdate
}

func (s *approvalRequestService) Create(ctx context.Context, req domain.CreateApprovalRequestRequest) (domain.ApprovalRequest, error) {
	id, err := requireCSMPortalBackendPerson(ctx, s.access, s.csmPortalBackendClientID)
	if err != nil {
		return domain.ApprovalRequest{}, err
	}
	email, err := newApprovalEmail(req.SendEmail, req.NotifyEmails, req.CCEmails, req.Message)
	if err != nil {
		return domain.ApprovalRequest{}, err
	}
	entityType := strings.TrimSpace(req.EntityType)
	if !validApprovalEntityType(entityType) {
		return domain.ApprovalRequest{}, &apierror.ValidationError{Msg: "entityType must be banner, announcement or announcement_update"}
	}
	if entityType == domain.ApprovalEntityAnnouncement {
		return domain.ApprovalRequest{}, &apierror.ValidationError{Msg: "an announcement is sent for approval by submitting it"}
	}
	if entityType == domain.ApprovalEntityAnnouncementUpdate {
		return domain.ApprovalRequest{}, &apierror.ValidationError{Msg: "a follow-up is sent for approval by adding it to the announcement"}
	}
	if err := validateUUIDs("entityId", []string{req.EntityID}); err != nil {
		return domain.ApprovalRequest{}, err
	}
	title := strings.TrimSpace(req.Title)
	summary := strings.TrimSpace(req.Summary)
	if utf8.RuneCountInString(title) > domain.MaxApprovalTitleRunes {
		return domain.ApprovalRequest{}, &apierror.ValidationError{Msg: "title is too long"}
	}
	if utf8.RuneCountInString(summary) > domain.MaxApprovalSummaryRunes {
		return domain.ApprovalRequest{}, &apierror.ValidationError{Msg: "summary is too long"}
	}
	row, err := s.repo.Create(ctx, repository.ApprovalRequestCreate{
		EntityType: entityType, EntityID: req.EntityID, Title: title, Summary: summary,
		RequestedBy: strings.TrimSpace(id.UserEmail),
	})
	if err != nil {
		return domain.ApprovalRequest{}, err
	}
	row = saveApprovalEmail(ctx, s.repo, row, email)
	if email.Send {
		banner, announcement := approvalPreviewForEmail(ctx, s.repo, row)
		s.notifier.requested(ctx, row, approvalFirstNames(ctx, s.repo, row.Recipients), banner, announcement)
	}
	return row, nil
}

func (s *approvalRequestService) Get(ctx context.Context, id string) (domain.ApprovalRequestDetail, error) {
	if _, err := requireCSMPortalBackendPerson(ctx, s.access, s.csmPortalBackendClientID); err != nil {
		return domain.ApprovalRequestDetail{}, err
	}
	if err := validateUUIDs("id", []string{id}); err != nil {
		return domain.ApprovalRequestDetail{}, err
	}
	row, err := s.repo.Get(ctx, id)
	if err != nil {
		return domain.ApprovalRequestDetail{}, err
	}
	if row == nil {
		return domain.ApprovalRequestDetail{}, &apierror.NotFoundError{Msg: "approval request not found"}
	}
	banner, announcement, err := s.repo.Preview(ctx, *row)
	if err != nil {
		return domain.ApprovalRequestDetail{}, err
	}
	// Stale comes from the same banner read as the preview, so the two cannot
	// disagree when the banner is edited in between.
	if row.EntityType == domain.ApprovalEntityBanner && row.Status == domain.ApprovalStatusApproved {
		row.Stale = banner == nil || row.ContentHash == nil ||
			*row.ContentHash != domain.BannerContentHash(banner.HTML, banner.VisibleInCustomerPortal, banner.VisibleInCsmPortal, banner.StartsAt, banner.ExpiresAt)
	}
	// A banner's current HTML belongs to a request that is still live. After a
	// cancel or a rejection the banner may hold a replacement draft nobody has
	// submitted, which a viewer of the approvals must not read through it.
	if row.EntityType == domain.ApprovalEntityBanner && row.Status != domain.ApprovalStatusPending && row.Status != domain.ApprovalStatusApproved {
		banner = nil
	}
	return domain.ApprovalRequestDetail{ApprovalRequest: *row, Banner: banner, Announcement: announcement}, nil
}

func (s *approvalRequestService) Search(ctx context.Context, req domain.SearchApprovalRequestsRequest) (domain.SearchApprovalRequestsResponse, error) {
	if _, err := requireCSMPortalBackendPerson(ctx, s.access, s.csmPortalBackendClientID); err != nil {
		return domain.SearchApprovalRequestsResponse{}, err
	}
	filter := repository.ApprovalRequestFilter{
		EntityType: strings.TrimSpace(req.EntityType), EntityID: strings.TrimSpace(req.EntityID),
		RequestedBy: strings.TrimSpace(req.RequestedBy),
	}
	if filter.EntityType != "" && !validApprovalEntityType(filter.EntityType) {
		return domain.SearchApprovalRequestsResponse{}, &apierror.ValidationError{Msg: "entityType must be banner, announcement or announcement_update"}
	}
	if filter.EntityID != "" {
		if err := validateUUIDs("entityId", []string{filter.EntityID}); err != nil {
			return domain.SearchApprovalRequestsResponse{}, err
		}
	}
	for _, st := range req.Statuses {
		switch st {
		case domain.ApprovalStatusPending, domain.ApprovalStatusApproved, domain.ApprovalStatusRejected, domain.ApprovalStatusCancelled:
			filter.Statuses = append(filter.Statuses, st)
		default:
			return domain.SearchApprovalRequestsResponse{}, &apierror.ValidationError{Msg: "statuses must each be pending, approved, rejected or cancelled"}
		}
	}
	page := domain.Pagination{Limit: req.Limit, Offset: req.Offset}
	if err := normalizePagination(&page); err != nil {
		return domain.SearchApprovalRequestsResponse{}, err
	}
	filter.Limit, filter.Offset = page.Limit, page.Offset
	rows, total, err := s.repo.Search(ctx, filter)
	if err != nil {
		return domain.SearchApprovalRequestsResponse{}, err
	}
	if err := s.markStale(ctx, rows); err != nil {
		return domain.SearchApprovalRequestsResponse{}, err
	}
	return domain.SearchApprovalRequestsResponse{Requests: rows, Total: total, Limit: page.Limit, Offset: page.Offset}, nil
}

func (s *approvalRequestService) Approve(ctx context.Context, id, note string) (domain.ApprovalRequest, error) {
	return s.decide(ctx, id, repository.ApprovalActionApprove, note)
}

func (s *approvalRequestService) Reject(ctx context.Context, id, note string) (domain.ApprovalRequest, error) {
	if strings.TrimSpace(note) == "" {
		return domain.ApprovalRequest{}, &apierror.ValidationError{Msg: "a note is required to reject"}
	}
	return s.decide(ctx, id, repository.ApprovalActionReject, note)
}

func (s *approvalRequestService) Cancel(ctx context.Context, id string) (domain.ApprovalRequest, error) {
	return s.decide(ctx, id, repository.ApprovalActionCancel, "")
}

func (s *approvalRequestService) decide(ctx context.Context, id, action, note string) (domain.ApprovalRequest, error) {
	who, err := requireCSMPortalBackendPerson(ctx, s.access, s.csmPortalBackendClientID)
	if err != nil {
		return domain.ApprovalRequest{}, err
	}
	if err := validateUUIDs("id", []string{id}); err != nil {
		return domain.ApprovalRequest{}, err
	}
	note = strings.TrimSpace(note)
	if utf8.RuneCountInString(note) > domain.MaxApprovalSummaryRunes {
		return domain.ApprovalRequest{}, &apierror.ValidationError{Msg: "note is too long"}
	}
	row, err := s.repo.Decide(ctx, id, repository.ApprovalDecision{
		Action: action, ActorEmail: strings.TrimSpace(who.UserEmail), ActorID: who.UserID, Note: note,
	})
	if err != nil {
		return domain.ApprovalRequest{}, err
	}
	if action != repository.ApprovalActionCancel {
		s.notifier.decided(ctx, row, approvalCreatorEmail(ctx, s.repo, row))
	}
	return row, nil
}

// markStale sets Stale on the approved banner requests whose banner no longer
// matches what was approved (or is gone).
func (s *approvalRequestService) markStale(ctx context.Context, rows []domain.ApprovalRequest) error {
	return markApprovedBannersStale(ctx, s.repo, rows)
}

func markApprovedBannersStale(ctx context.Context, repo repository.ApprovalRequestRepository, rows []domain.ApprovalRequest) error {
	var ids []string
	for _, r := range rows {
		if r.EntityType == domain.ApprovalEntityBanner && r.Status == domain.ApprovalStatusApproved {
			ids = append(ids, r.EntityID)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	hashes, err := repo.CurrentBannerHashes(ctx, ids)
	if err != nil {
		return err
	}
	for i := range rows {
		r := &rows[i]
		if r.EntityType != domain.ApprovalEntityBanner || r.Status != domain.ApprovalStatusApproved {
			continue
		}
		cur, ok := hashes[r.EntityID]
		r.Stale = !ok || r.ContentHash == nil || *r.ContentHash != cur
	}
	return nil
}

// approvalNotifier publishes approval.requested and approval.decided. A nil
// publisher publishes nothing; a failed publish is logged (EventPublisherService
// has already recorded it) and never fails the caller.
type approvalNotifier struct {
	publisher EventPublisherService
}

func newApprovalNotifier(publisher EventPublisherService) *approvalNotifier {
	return &approvalNotifier{publisher: publisher}
}

// cleanApprovalRecipients keeps well-formed plain addresses, once each ignoring
// case, never the person named in exclude, at most domain.MaxApprovalNotifyRecipients.
func cleanApprovalRecipients(candidates []string, exclude string) []string {
	seen := map[string]bool{strings.ToLower(strings.TrimSpace(exclude)): true}
	out := []string{}
	for _, c := range candidates {
		c = strings.TrimSpace(c)
		addr, err := mail.ParseAddress(c)
		if err != nil || addr.Address != c || addr.Name != "" {
			continue
		}
		key := strings.ToLower(c)
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, c)
		if len(out) == domain.MaxApprovalNotifyRecipients {
			break
		}
	}
	return out
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

// approvalPreviewForEmail reads what the request's email links to: a banner's
// portals or an announcement's sample case. A failed read only leaves the
// links out; it never stops the notice.
func approvalPreviewForEmail(ctx context.Context, repo repository.ApprovalRequestRepository, row domain.ApprovalRequest) (*domain.ApprovalBannerPreview, *domain.ApprovalAnnouncementPreview) {
	if repo == nil {
		return nil, nil
	}
	banner, announcement, err := repo.Preview(ctx, row)
	if err != nil {
		slog.WarnContext(ctx, "approval request: could not read the preview for the email", "approvalId", row.ID)
		return nil, nil
	}
	return banner, announcement
}

// approvalEmail is what the requester chose for the request email: whether to
// send it, who gets it (the approvers To, the people they added Cc) and an
// optional note (HTML) to the approvers.
type approvalEmail struct {
	Send    bool
	To, CC  []string
	Message string
}

// newApprovalEmail reads the requester's choice; sending is the default. The
// note is dropped when nothing is sent. It fails only on a note that is too long.
func newApprovalEmail(send *bool, to, cc []string, message string) (approvalEmail, error) {
	message = strings.TrimSpace(message)
	if utf8.RuneCountInString(message) > domain.MaxApprovalMessageRunes {
		return approvalEmail{}, &apierror.ValidationError{Msg: "message is too long"}
	}
	e := approvalEmail{Send: send == nil || *send, To: to, CC: cc, Message: message}
	if !e.Send {
		e.Message = ""
	}
	return e, nil
}

// cleanApprovalLists cleans the To and Cc lists together: each is well-formed,
// once each ignoring case, never the person named in exclude; an address in To
// is not repeated in Cc; together at most domain.MaxApprovalNotifyRecipients.
func cleanApprovalLists(to, cc []string, exclude string) ([]string, []string) {
	to = cleanApprovalRecipients(to, exclude)
	inTo := make(map[string]bool, len(to))
	for _, a := range to {
		inTo[strings.ToLower(a)] = true
	}
	kept := []string{}
	for _, a := range cleanApprovalRecipients(cc, exclude) {
		if inTo[strings.ToLower(a)] || len(to)+len(kept) >= domain.MaxApprovalNotifyRecipients {
			continue
		}
		kept = append(kept, a)
	}
	return to, kept
}

// saveApprovalEmail records who is emailed about the request and the note, and
// returns the row with them set. Nothing is saved when no email is sent. A
// failed write only means the decision email and a later request lose the
// lists; it never fails the request or stops the notice.
func saveApprovalEmail(ctx context.Context, repo repository.ApprovalRequestRepository, row domain.ApprovalRequest, e approvalEmail) domain.ApprovalRequest {
	if !e.Send {
		return row
	}
	row.Recipients, row.CCRecipients = cleanApprovalLists(e.To, e.CC, row.RequestedBy)
	row.Message = e.Message
	if repo == nil {
		return row
	}
	if err := repo.SetEmailDetails(ctx, row.ID, row.Recipients, row.CCRecipients, row.Message); err != nil {
		slog.ErrorContext(ctx, "approval request: could not save the email details", "approvalId", row.ID)
	}
	return row
}

// approvalFirstNames reads the approvers' first names for the greeting. A failed
// read only leaves the greeting generic.
func approvalFirstNames(ctx context.Context, repo repository.ApprovalRequestRepository, emails []string) map[string]string {
	if repo == nil || len(emails) == 0 {
		return nil
	}
	names, err := repo.FirstNames(ctx, emails)
	if err != nil {
		slog.WarnContext(ctx, "approval request: could not read the approvers' names for the email greeting", "error", err)
		return nil
	}
	return names
}

// requested publishes approval.requested to the row's Recipients (To) and
// CCRecipients (Cc), as saveApprovalEmail left them.
func (n *approvalNotifier) requested(ctx context.Context, row domain.ApprovalRequest, names map[string]string, banner *domain.ApprovalBannerPreview, announcement *domain.ApprovalAnnouncementPreview) {
	if n == nil || n.publisher == nil {
		return
	}
	if len(row.Recipients) == 0 && len(row.CCRecipients) == 0 {
		slog.WarnContext(ctx, "approval request has no approver to notify", "approvalId", row.ID, "entityType", row.EntityType)
	}
	payload := events.ApprovalRequestedPayload{
		ApprovalID: row.ID, EntityType: row.EntityType, EntityID: row.EntityID,
		Title: row.Title, Summary: deref(row.Summary),
		RequestedBy: row.RequestedBy, RequestedByName: deref(row.RequestedByName),
		RequestedOn: row.RequestedOn.UTC().Format(time.RFC3339), Recipients: row.Recipients,
		CCRecipients: row.CCRecipients, RecipientNames: names, Message: row.Message,
	}
	if banner != nil {
		payload.VisibleInCustomerPortal, payload.VisibleInCsmPortal = banner.VisibleInCustomerPortal, banner.VisibleInCsmPortal
		payload.CreatedBy = banner.CreatedBy
	}
	if announcement != nil {
		// A follow-up's email is about the text to post, not the announcement's
		// sample case.
		if row.EntityType == domain.ApprovalEntityAnnouncement {
			payload.SampleCaseID = announcement.DryRunCaseID
			payload.SampleProjectID = announcement.DryRunProjectID
		}
		payload.Audience = announcement.Audience
		for _, p := range announcement.Projects {
			payload.Projects = append(payload.Projects, events.ApprovalProject{ID: p.ID, Key: p.Key})
		}
		payload.ProjectsMore = announcement.ProjectsMore
		payload.CreatedBy = announcement.CreatedBy
	}
	n.publish(ctx, events.TypeApprovalRequested, row.ID, payload)
}

// approvalCreatorEmail is who created the thing the request is about, read for
// the decision email's copy. A failed read leaves it empty.
func approvalCreatorEmail(ctx context.Context, repo repository.ApprovalRequestRepository, row domain.ApprovalRequest) string {
	banner, announcement := approvalPreviewForEmail(ctx, repo, row)
	switch {
	case banner != nil:
		return banner.CreatedBy
	case announcement != nil:
		return announcement.CreatedBy
	}
	return ""
}

func (n *approvalNotifier) decided(ctx context.Context, row domain.ApprovalRequest, createdBy string) {
	if n == nil || n.publisher == nil {
		return
	}
	decision, by, on := events.ApprovalDecisionApproved, deref(row.ApprovedBy), row.ApprovedOn
	if row.Status == domain.ApprovalStatusRejected {
		decision, by, on = events.ApprovalDecisionRejected, deref(row.RejectedBy), row.RejectedOn
	}
	decidedOn := ""
	if on != nil {
		decidedOn = on.UTC().Format(time.RFC3339)
	}
	n.publish(ctx, events.TypeApprovalDecided, row.ID, events.ApprovalDecidedPayload{
		ApprovalID: row.ID, EntityType: row.EntityType, EntityID: row.EntityID, Title: row.Title,
		Decision: decision, DecidedBy: by, DecidedOn: decidedOn, Note: deref(row.DecisionNote),
		// The requester first, then everyone the request was emailed to, so the
		// decision reaches the same people and sits in the same thread.
		Recipients:   cleanApprovalRecipients(append([]string{row.RequestedBy}, row.Recipients...), ""),
		CCRecipients: row.CCRecipients,
		CreatedBy:    strings.TrimSpace(createdBy),
	})
}

func (n *approvalNotifier) publish(ctx context.Context, eventType events.Type, approvalID string, payload any) {
	raw, err := json.Marshal(payload)
	if err != nil {
		slog.ErrorContext(ctx, "approval: encode event payload failed", "type", string(eventType), "approvalId", approvalID, "error", err)
		return
	}
	pubCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), approvalPublishTimeout)
	defer cancel()
	if err := n.publisher.Publish(pubCtx, eventType, approvalID, raw); err != nil {
		slog.ErrorContext(ctx, "approval: publish event failed", "type", string(eventType), "approvalId", approvalID)
	}
}
