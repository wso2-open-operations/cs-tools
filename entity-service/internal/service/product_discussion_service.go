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
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/engineeringentity"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/validate"
)

const (
	msgProductDiscussionNotFound = "product discussion not found"
	msgLinkRepoNotMapped         = "This repository is not mapped to a product."
	msgGitHubIssueNotFound       = "GitHub issue not found (pull requests cannot be linked)."
	msgLinkPatchRefused          = "Patch issues are not tracked as product discussions."
	msgLinkCaseClosed            = "A closed case cannot be linked to a product discussion."
	msgLinkIssueResolved         = "This product discussion is resolved or closed. Only an open discussion can be linked to another case."
	msgUnlinkOriginating         = "This case is the one the product discussion was raised from; that link cannot be removed."
	msgLinkInactiveIssue         = "The GitHub issue is no longer linked to this product discussion."
	msgLinkBeingCreated          = "This GitHub issue is being registered from a case right now. Please retry shortly."
	maxWorkItemSubjectChars      = 255
	// productLinkDetailTimeout bounds the GitHub read made to register an issue.
	productLinkDetailTimeout = 30 * time.Second
	// productCreationClaimWindow is how long a create request's claim on an issue
	// lasts without progress. It stays well above one Create attempt's post-GitHub
	// work and the request leases, so a live create or an immediate retry is protected.
	productCreationClaimWindow = 10 * time.Minute
	// productLinkEffectsTimeout bounds the work note and GitHub comment a link or
	// unlink writes after it commits.
	productLinkEffectsTimeout = 30 * time.Second
)

// ProductDiscussionService reads product discussions and links them to cases. Every method
// is for internal callers only.
type ProductDiscussionService interface {
	// ListForCase returns the product discussions with an active AFFECTS link to the case.
	ListForCase(ctx context.Context, caseID string) (domain.ProductDiscussionListResponse, error)
	Get(ctx context.Context, id string) (domain.ProductDiscussionDetail, error)
	Search(ctx context.Context, req domain.SearchProductDiscussionsRequest) (domain.SearchProductDiscussionsResponse, error)
	// Link links a product discussion to the case, registering it from GitHub first when
	// it is given by repository and issue number and is not known yet. An issue may
	// be linked to many cases; it must be open. created is false when the case
	// already had an active link to the issue: a no-op that writes nothing.
	Link(ctx context.Context, req domain.LinkProductDiscussionRequest) (summary domain.ProductDiscussionSummary, created bool, err error)
	// Unlink deactivates the link; 404 when there is no active one, 409
	// originating_link for the link the issue was raised with (the originating case's).
	Unlink(ctx context.Context, caseID, workItemID string) error
}

// productDiscussionEngineering is the engineering entity call the link makes.
type productDiscussionEngineering interface {
	GetIssueDetail(ctx context.Context, org, owner, repo string, number int) (engineeringentity.IssueDetail, error)
}

// productDiscussionLinkCases is the slice of CaseService the link's work notes use.
type productDiscussionLinkCases interface {
	CreateCaseCommentAs(ctx context.Context, req domain.CreateCaseCommentRequest, actorEmail string) (domain.CreateCaseCommentResponse, error)
}

// productDiscussionLinkCommands queues the link's GitHub comment through the write-back queue.
type productDiscussionLinkCommands interface {
	InsertPortalComment(ctx context.Context, in repository.PortalCommentInput) (repository.PortalCommentResult, error)
	UserDisplayName(ctx context.Context, email string) (string, error)
}

type productDiscussionService struct {
	eng      productDiscussionEngineering
	repo     repository.ProductDiscussionRepository
	access   AccessService
	tagRule  ProductDiscussionCaseTagRule  // nil: s_dip is not maintained (WithProductDiscussionCaseTagRule)
	cases    productDiscussionLinkCases    // nil: no work notes (WithProductDiscussionLinkEffects)
	commands productDiscussionLinkCommands // nil: no GitHub comment (WithProductDiscussionLinkEffects)
	sla      WorkItemSLAEngine             // nil: no SLA clock at manual registration (WithProductDiscussionSLA)
	bots     map[string]bool               // the portal's own GitHub logins; nil: none (WithProductDiscussionBotLogins)
	now      func() time.Time              // the SLA standing's "now"; time.Now when nil
	// portalBaseURL is the CSM portal address (WithProductDiscussionPortalBaseURL); "" leaves the
	// link out of the case work note.
	portalBaseURL string
}

func (s *productDiscussionService) clockNow() time.Time {
	if s.now != nil {
		return s.now()
	}
	return time.Now()
}

func (s *productDiscussionService) withStanding(sum domain.ProductDiscussionSummary) domain.ProductDiscussionSummary {
	one := []domain.ProductDiscussionSummary{sum}
	s.standing(one)
	return one[0]
}

// standing fills the SLA field of the summaries in place.
func (s *productDiscussionService) standing(items []domain.ProductDiscussionSummary) {
	applyStanding(items, s.clockNow())
}

// NewProductDiscussionService constructs a ProductDiscussionService.
func NewProductDiscussionService(eng productDiscussionEngineering, repo repository.ProductDiscussionRepository, access AccessService) ProductDiscussionService {
	return &productDiscussionService{eng: eng, repo: repo, access: access}
}

func (s *productDiscussionService) internalCaller(ctx context.Context) error {
	return RequireInternalCaller(ctx, s.access, productWorkItemForbidden)
}

func (s *productDiscussionService) ListForCase(ctx context.Context, caseID string) (domain.ProductDiscussionListResponse, error) {
	if err := s.internalCaller(ctx); err != nil {
		return domain.ProductDiscussionListResponse{}, err
	}
	if !validate.IsUUID(caseID) {
		return domain.ProductDiscussionListResponse{}, &apierror.ValidationError{Msg: fmt.Sprintf("id contains invalid UUID: %q", caseID)}
	}
	if _, err := s.repo.LoadCase(ctx, caseID); err != nil { // 404 unless case-like
		return domain.ProductDiscussionListResponse{}, err
	}
	items, err := s.repo.ListForCase(ctx, caseID)
	s.standing(items)
	return domain.ProductDiscussionListResponse{Items: items}, err
}

func (s *productDiscussionService) Get(ctx context.Context, id string) (domain.ProductDiscussionDetail, error) {
	if err := s.internalCaller(ctx); err != nil {
		return domain.ProductDiscussionDetail{}, err
	}
	if !validate.IsUUID(id) {
		return domain.ProductDiscussionDetail{}, &apierror.ValidationError{Msg: fmt.Sprintf("id contains invalid UUID: %q", id)}
	}
	d, err := s.repo.GetDetail(ctx, id)
	if err != nil {
		return d, err
	}
	one := []domain.ProductDiscussionSummary{d.ProductDiscussionSummary}
	s.standing(one)
	d.ProductDiscussionSummary = one[0]
	return d, nil
}

func (s *productDiscussionService) Search(ctx context.Context, req domain.SearchProductDiscussionsRequest) (domain.SearchProductDiscussionsResponse, error) {
	if err := s.internalCaller(ctx); err != nil {
		return domain.SearchProductDiscussionsResponse{}, err
	}
	f := &req.Filters
	if f.CaseID = strings.TrimSpace(f.CaseID); f.CaseID != "" && !validate.IsUUID(f.CaseID) {
		return domain.SearchProductDiscussionsResponse{}, &apierror.ValidationError{Msg: fmt.Sprintf("caseId contains invalid UUID: %q", f.CaseID)}
	}
	if f.CaseID != "" && f.Unmatched {
		return domain.SearchProductDiscussionsResponse{}, &apierror.ValidationError{Msg: "caseId and unmatched cannot be combined."}
	}
	f.GitHubState = strings.ToUpper(strings.TrimSpace(f.GitHubState))
	if f.GitHubState != "" && f.GitHubState != domain.ProductDiscussionStateOpen && f.GitHubState != domain.ProductDiscussionStateClosed {
		return domain.SearchProductDiscussionsResponse{}, &apierror.ValidationError{Msg: "githubState must be OPEN or CLOSED."}
	}
	for i, b := range f.BoardStatuses {
		b = strings.TrimSpace(b)
		if !slices.Contains(domain.ProductDiscussionBoardStatuses, b) {
			return domain.SearchProductDiscussionsResponse{}, &apierror.ValidationError{Msg: fmt.Sprintf("boardStatuses contains an unknown status: %q", b)}
		}
		f.BoardStatuses[i] = b
	}
	f.Owner, f.Repository = strings.TrimSpace(f.Owner), strings.TrimSpace(f.Repository)
	f.Query = strings.TrimSpace(f.Query)
	if err := validateSearchQuery(f.Query); err != nil {
		return domain.SearchProductDiscussionsResponse{}, err
	}
	switch f.Sort = strings.TrimSpace(f.Sort); f.Sort {
	case "":
		f.Sort = domain.ProductDiscussionSortCreated
		if f.Mine {
			f.Sort = domain.ProductDiscussionSortPausedSince
		}
	case domain.ProductDiscussionSortCreated, domain.ProductDiscussionSortPausedSince, domain.ProductDiscussionSortSLAPercentage:
	default:
		return domain.SearchProductDiscussionsResponse{}, &apierror.ValidationError{Msg: "sort must be created, pausedSince or slaPercentage."}
	}
	f.MineEmail = ""
	if f.Mine {
		if f.MineEmail = strings.TrimSpace(auth.IdentityFromContext(ctx).UserEmail); f.MineEmail == "" {
			return domain.SearchProductDiscussionsResponse{}, &apierror.ValidationError{Msg: "mine requires a signed-in user."}
		}
	}
	if err := normalizePagination(&req.Pagination); err != nil {
		return domain.SearchProductDiscussionsResponse{}, err
	}
	items, total, err := s.repo.Search(ctx, *f, req.Pagination)
	if err != nil {
		return domain.SearchProductDiscussionsResponse{}, err
	}
	s.standing(items)
	return domain.SearchProductDiscussionsResponse{Items: items, Total: total, Limit: req.Pagination.Limit, Offset: req.Pagination.Offset}, nil
}

func (s *productDiscussionService) Unlink(ctx context.Context, caseID, workItemID string) error {
	if err := s.internalCaller(ctx); err != nil {
		return err
	}
	email := strings.TrimSpace(auth.IdentityFromContext(ctx).UserEmail)
	if email == "" {
		return &apierror.ValidationError{Msg: "A signed-in user is required to unlink a product discussion."}
	}
	ok, err := s.repo.Unlink(ctx, caseID, workItemID, email)
	if errors.Is(err, repository.ErrOriginatingCaseLink) {
		return &apierror.ConflictError{Msg: msgUnlinkOriginating, Code: apierror.CodeOriginatingLink}
	}
	if err != nil {
		return err
	}
	if !ok {
		return &apierror.NotFoundError{Msg: "no active link between this product discussion and the case"}
	}
	// The note's text needs the issue; a failed read only skips the note.
	if sum, serr := s.repo.GetSummary(ctx, workItemID); serr != nil {
		slog.ErrorContext(ctx, "product discussion unlink: reading the issue for the case note failed", "caseId", caseID, "workItemId", workItemID, "err", serr)
	} else {
		s.unlinkEffects(ctx, caseID, sum, email)
	}
	applyCaseTagRule(ctx, s.tagRule, caseID)
	return nil
}

// productDiscussionPortalURL is the CSM portal page of a product discussion, "" when
// the portal address (CSM_PORTAL_BASE_URL) or the id is unknown.
func productDiscussionPortalURL(base, workItemID string) string {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" || workItemID == "" {
		return ""
	}
	return base + "/product-discussions/" + url.PathEscape(workItemID)
}

// linkedIssue is what the link's side effects say about the issue.
type linkedIssue struct {
	workItemID, number string // number = the PD number
}

func issueFromSummary(sum domain.ProductDiscussionSummary) linkedIssue {
	return linkedIssue{workItemID: sum.ID, number: sum.Number}
}

// effectsContext is the context of the best-effort writes after a commit: it
// outlives the request, bounded by productLinkEffectsTimeout.
func (s *productDiscussionService) effectsContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), productLinkEffectsTimeout)
}

// userName is the cleaned display name of the user, the email when unknown.
func (s *productDiscussionService) userName(ctx context.Context, email string) string {
	if s.commands == nil {
		return email
	}
	n, err := s.commands.UserDisplayName(ctx, email)
	if err != nil {
		slog.WarnContext(ctx, "product discussion link: reading the user's name failed; using the email", "err", err)
	}
	if n = cleanDisplayName(n); n != "" {
		return n
	}
	return email
}

// linkEffects writes what a new link leaves behind, after it committed: a work
// note on the case and a comment on the GitHub issue. Best effort: every failure
// is logged and never fails the request.
func (s *productDiscussionService) linkEffects(ctx context.Context, kase repository.ProductWorkItemCase, issue linkedIssue, linkID, email string) {
	if s.cases == nil && s.commands == nil {
		return
	}
	ctx, cancel := s.effectsContext(ctx)
	defer cancel()
	name := s.userName(ctx, email)
	if s.cases != nil {
		content := fmt.Sprintf("Linked to product discussion %s by %s", issue.number, name)
		if link := productDiscussionPortalURL(s.portalBaseURL, issue.workItemID); link != "" {
			content += ": " + link
		}
		if _, err := s.cases.CreateCaseCommentAs(ctx, domain.CreateCaseCommentRequest{
			CaseID: kase.ID, Type: domain.CommentTypeWorkNote, Content: content,
		}, email); err != nil {
			slog.ErrorContext(ctx, "product discussion link: the case work note could not be written", "caseId", kase.ID, "workItemId", issue.workItemID, "err", err)
		}
	}
	if s.commands == nil {
		return
	}
	if kase.Number == "" {
		slog.WarnContext(ctx, "product discussion link: the case has no number; no GitHub comment is queued", "caseId", kase.ID, "workItemId", issue.workItemID)
		return
	}
	// Only the case number goes to GitHub: no account or customer data.
	text := fmt.Sprintf("Also affects WSO2 case %s (linked by %s).", kase.Number, name)
	if _, err := s.commands.InsertPortalComment(ctx, repository.PortalCommentInput{
		WorkItemID: issue.workItemID, Text: text, GitHubBody: text,
		IdempotencyKey: "case-link:" + linkID, RequestedBy: email,
	}); err != nil {
		slog.ErrorContext(ctx, "product discussion link: the GitHub comment could not be queued", "caseId", kase.ID, "workItemId", issue.workItemID, "err", err)
	}
}

// unlinkEffects writes the case work note of an unlink. Nothing goes to GitHub.
func (s *productDiscussionService) unlinkEffects(ctx context.Context, caseID string, sum domain.ProductDiscussionSummary, email string) {
	if s.cases == nil {
		return
	}
	issue := issueFromSummary(sum)
	ctx, cancel := s.effectsContext(ctx)
	defer cancel()
	name := s.userName(ctx, email)
	if _, err := s.cases.CreateCaseCommentAs(ctx, domain.CreateCaseCommentRequest{
		CaseID: caseID, Type: domain.CommentTypeWorkNote,
		Content: fmt.Sprintf("Unlinked from product discussion %s by %s", issue.number, name),
	}, email); err != nil {
		slog.ErrorContext(ctx, "product discussion unlink: the case work note could not be written", "caseId", caseID, "workItemId", issue.workItemID, "err", err)
	}
}

// validateLinkTarget refuses an issue that cannot be linked to another case.
func (s *productDiscussionService) validateLinkTarget(ctx context.Context, t repository.ProductDiscussionLinkTarget) error {
	if t.ResolvedOrClosed {
		return &apierror.ConflictError{Msg: msgLinkIssueResolved, Code: apierror.CodeIssueResolved}
	}
	if isPatchIssue(t.Labels) {
		return &apierror.ValidationError{Msg: msgLinkPatchRefused}
	}
	if t.LinkState != "ACTIVE" {
		return &apierror.ConflictError{Msg: msgLinkInactiveIssue, Code: apierror.CodeLinkInactive}
	}
	if inFlight, err := s.repo.IssueBeingCreated(ctx, t.Owner, t.Repository, t.IssueNumber, productCreationClaimWindow); err != nil {
		return err
	} else if inFlight {
		return &apierror.ConflictError{Msg: msgLinkBeingCreated, Code: apierror.CodeRequestInProgress}
	}
	return nil
}

// Link implements ProductDiscussionService.
func (s *productDiscussionService) Link(ctx context.Context, req domain.LinkProductDiscussionRequest) (domain.ProductDiscussionSummary, bool, error) {
	var zero domain.ProductDiscussionSummary
	if err := s.internalCaller(ctx); err != nil {
		return zero, false, err
	}
	email := strings.TrimSpace(auth.IdentityFromContext(ctx).UserEmail)
	if email == "" {
		return zero, false, &apierror.ValidationError{Msg: "A signed-in user is required to link a product discussion."}
	}
	if !validate.IsUUID(req.CaseID) {
		return zero, false, &apierror.ValidationError{Msg: fmt.Sprintf("id contains invalid UUID: %q", req.CaseID)}
	}
	req.WorkItemID = strings.TrimSpace(req.WorkItemID)
	req.Owner, req.Repository = strings.TrimSpace(req.Owner), strings.TrimSpace(req.Repository)
	byID := req.WorkItemID != ""
	byIssue := req.Owner != "" || req.Repository != "" || req.IssueNumber != 0
	switch {
	case byID == byIssue:
		return zero, false, &apierror.ValidationError{Msg: "Give either workItemId or owner, repository and issueNumber."}
	case byID && !validate.IsUUID(req.WorkItemID):
		return zero, false, &apierror.ValidationError{Msg: fmt.Sprintf("workItemId contains invalid UUID: %q", req.WorkItemID)}
	case byIssue && (req.Owner == "" || req.Repository == "" || req.IssueNumber < 1):
		return zero, false, &apierror.ValidationError{Msg: "owner, repository and a positive issueNumber are all required."}
	}

	kase, err := s.repo.LoadCase(ctx, req.CaseID)
	if err != nil {
		return zero, false, err
	}
	if kase.State == domain.CaseStateClosed {
		return zero, false, &apierror.ConflictError{Msg: msgLinkCaseClosed, Code: apierror.CodeCaseClosed}
	}

	workItemID, registered := req.WorkItemID, false
	if byIssue {
		workItemID, err = s.repo.FindByGitHubIssue(ctx, req.Owner, req.Repository, req.IssueNumber)
		if err != nil {
			return zero, false, err
		}
		if workItemID == "" {
			workItemID, err = s.registerFromGitHub(ctx, req, kase, email)
			if err != nil {
				return zero, false, err
			}
			if workItemID != "" {
				registered = true
			} else if workItemID, err = s.repo.FindByGitHubIssue(ctx, req.Owner, req.Repository, req.IssueNumber); err != nil {
				// Another request registered the issue first: treat it as known.
				return zero, false, err
			}
		}
	}
	if registered {
		sum, err := s.repo.GetSummary(ctx, workItemID)
		if err == nil {
			linkID, lerr := s.repo.ActiveLinkID(ctx, workItemID, req.CaseID)
			if lerr != nil || linkID == "" {
				slog.ErrorContext(ctx, "product discussion link: reading the new link failed; no case note or GitHub comment", "caseId", req.CaseID, "workItemId", workItemID, "err", lerr)
			} else {
				s.linkEffects(ctx, kase, issueFromSummary(sum), linkID, email)
			}
		}
		if s.sla != nil {
			slaCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), productCaseTagRuleTimeout)
			if regErr := s.sla.RegisterWorkItemClocks(slaCtx, workItemID); regErr != nil {
				slog.ErrorContext(ctx, "product discussion link: SLA clock not registered at manual registration; the next status event or reconciliation registers it", "workItemId", workItemID, "err", regErr)
			}
			cancel()
		}
		applyCaseTagRule(ctx, s.tagRule, req.CaseID)
		return s.withStanding(sum), true, err
	}
	if workItemID == "" {
		// The unique index refused the insert for a link the lookup cannot see
		// (the issue's node id is on another row).
		return zero, false, &apierror.ConflictError{Msg: "This GitHub issue is already linked to another work item."}
	}
	// A re-link of the same case stays a no-op even if the issue was resolved since.
	existing, err := s.repo.ActiveLinkID(ctx, workItemID, req.CaseID)
	if err != nil {
		return zero, false, err
	}
	var target repository.ProductDiscussionLinkTarget
	if existing == "" {
		if target, err = s.repo.LinkTarget(ctx, workItemID); err != nil {
			return zero, false, err
		}
		if err = s.validateLinkTarget(ctx, target); err != nil {
			return zero, false, err
		}
	}
	// LinkExisting runs on a re-link too: it writes nothing while the link is
	// there, and re-creates it if a concurrent unlink removed it after the read
	// above, so the answer never says "linked" for a case that is not.
	linkID, created, err := s.repo.LinkExisting(ctx, workItemID, req.CaseID, email)
	if err != nil {
		return zero, false, err
	}
	effects := created
	if created && existing != "" {
		// That race: the target was not read above. Without it the note and the
		// GitHub comment are skipped (logged); the link itself stands.
		if target, err = s.repo.LinkTarget(ctx, workItemID); err != nil {
			slog.ErrorContext(ctx, "product discussion link: reading the issue for the case note failed", "caseId", req.CaseID, "workItemId", workItemID, "err", err)
			effects = false
		}
	}
	if effects {
		s.linkEffects(ctx, kase, linkedIssue{workItemID: workItemID, number: target.Number}, linkID, email)
	}
	applyCaseTagRule(ctx, s.tagRule, req.CaseID)
	sum, err := s.repo.GetSummary(ctx, workItemID)
	return s.withStanding(sum), created, err
}

// registerFromGitHub reads the issue and registers it as a product discussion linked
// to the case (source MANUAL). It returns the new work item's id, or "" with a
// nil error when another request registered the issue first: the caller then
// re-reads it by its issue key.
func (s *productDiscussionService) registerFromGitHub(ctx context.Context, req domain.LinkProductDiscussionRequest, kase repository.ProductWorkItemCase, email string) (string, error) {
	owner, repoName, mapped, err := s.repo.MappedRepository(ctx, req.Owner, req.Repository)
	if err != nil {
		return "", err
	}
	if !mapped {
		return "", &apierror.ValidationError{Msg: msgLinkRepoNotMapped}
	}
	// A case's create request that has recorded this issue but not finished
	// registering it owns it: registering it here first would steal it.
	if inFlight, err := s.repo.IssueBeingCreated(ctx, owner, repoName, req.IssueNumber, productCreationClaimWindow); err != nil {
		return "", err
	} else if inFlight {
		return "", &apierror.ConflictError{Msg: msgLinkBeingCreated, Code: apierror.CodeRequestInProgress}
	}
	detailCtx, cancel := context.WithTimeout(ctx, productLinkDetailTimeout)
	defer cancel()
	// As the create path does, the mapping's owner is both the organisation and the owner.
	detail, err := s.eng.GetIssueDetail(detailCtx, owner, owner, repoName, req.IssueNumber)
	if err != nil {
		var ee *engineeringentity.Error
		switch {
		case errors.As(err, &ee) && ee.StatusCode == http.StatusNotFound:
			return "", &apierror.NotFoundError{Msg: msgGitHubIssueNotFound}
		case errors.As(err, &ee) && ee.StatusCode == http.StatusTooManyRequests:
			return "", &UpstreamFailureError{Status: http.StatusServiceUnavailable, Msg: msgProductRateLimited, RetryAfter: ee.RetryAfter}
		}
		slog.ErrorContext(ctx, "product discussion link: reading the GitHub issue failed", "repo", owner+"/"+repoName, "number", req.IssueNumber, "err", err)
		return "", upstreamFailure(err)
	}
	if isPatchIssue(detail.Labels) {
		return "", &apierror.ValidationError{Msg: msgLinkPatchRefused}
	}
	// A newly registered issue has no board status yet, so GitHub's state is its
	// effective state.
	if strings.EqualFold(detail.State, "closed") {
		return "", &apierror.ConflictError{Msg: msgLinkIssueResolved, Code: apierror.CodeIssueResolved}
	}

	title := strings.TrimSpace(detail.Title)
	if title == "" {
		title = fmt.Sprintf("%s/%s#%d", owner, repoName, req.IssueNumber)
	}
	if utf8.RuneCountInString(title) > maxWorkItemSubjectChars { // work_item.subject is VARCHAR(255)
		title = string([]rune(title)[:maxWorkItemSubjectChars])
	}
	var footer ProductDiscussionFooterInfo
	if detail.Body != nil {
		footer = ParseProductDiscussionFooter(*detail.Body)
	}
	state := domain.ProductDiscussionStateOpen
	if strings.EqualFold(detail.State, "closed") {
		state = domain.ProductDiscussionStateClosed
	}
	ref := repository.GitHubIssueRef{Owner: owner, Repository: repoName, Number: req.IssueNumber, NodeID: detail.NodeID, HTMLURL: detail.HTMLURL}
	if ref.HTMLURL == "" {
		ref.HTMLURL = fmt.Sprintf("https://github.com/%s/%s/issues/%d", owner, repoName, req.IssueNumber)
	}
	var stateReason string
	if detail.StateReason != nil {
		stateReason = *detail.StateReason
	}
	id, err := s.repo.RegisterManualProductDiscussion(ctx, repository.ManualRegisterParams{
		CaseID: req.CaseID, Actor: email, Title: title,
		Priority: issuePriorityFromLabels(detail.Labels), Category: issueCategoryFromLabels(detail.Labels),
		OpenedByEmail: footer.OpenedBy, ABTTeam: footer.ABTTeam, PublicIssueURL: footer.PublicIssueURL,
		Issue: ref, State: state, StateReason: stateReason, Labels: detail.Labels,
		GitHubCreatedOn: parseRFC3339(detail.CreatedAt), GitHubUpdatedOn: parseRFC3339(detail.UpdatedAt), GitHubClosedOn: parseRFC3339Ptr(detail.ClosedAt),
	})
	if errors.Is(err, repository.ErrGitHubIssueAlreadyLinked) {
		return "", nil // another request registered it first: re-read
	}
	if err == nil && id != "" {
		s.recordFirstResponse(ctx, id, owner, repoName, req.IssueNumber)
	}
	return id, err
}

// productDiscussionCommentLister and productDiscussionFirstResponseRepo are what the
// first-response read needs beyond the link: the issue's comments through the engineering
// entity, and the repository's candidate write. Both are optional (type-asserted).
type productDiscussionCommentLister interface {
	ListIssueComments(ctx context.Context, org, owner, repo string, number int, q engineeringentity.ListCommentsQuery) ([]engineeringentity.IssueComment, error)
}

// The engineering entity client lists comments; a client that stopped doing so would silently skip the read.
var _ productDiscussionCommentLister = (*engineeringentity.Client)(nil)

type productDiscussionFirstResponseRepo interface {
	RecordFirstResponseCandidate(ctx context.Context, c repository.FirstResponseComment) (repository.FirstResponseOutcome, error)
}

// recordFirstResponse sets first_response_on of a just-registered issue from its earliest
// comment that is neither the portal's own nor an echo of a portal comment. No comment is
// stored. Best effort: a failure is logged and the reconciliation's first-response pass
// retries it.
func (s *productDiscussionService) recordFirstResponse(ctx context.Context, workItemID, owner, repoName string, number int) {
	lister, ok := s.eng.(productDiscussionCommentLister)
	rec, ok2 := s.repo.(productDiscussionFirstResponseRepo)
	if !ok || !ok2 {
		return
	}
	readCtx, cancel := context.WithTimeout(ctx, productLinkDetailTimeout)
	defer cancel()
	// The listing's order is not pinned by a parameter, so every page is read (as the
	// reconciliation does) and the earliest comment, by creation time then id, is the one
	// considered first. A read that cannot reach the end writes nothing.
	var cands []repository.FirstResponseComment
	for page := 1; page <= reconcileMaxCommentPages; page++ {
		batch, err := lister.ListIssueComments(readCtx, owner, owner, repoName, number,
			engineeringentity.ListCommentsQuery{PerPage: reconcileCommentPageSize, Page: page})
		if err != nil {
			slog.WarnContext(ctx, "product discussion link: reading the issue's comments for its first response failed; the reconciliation retries it",
				"workItemId", workItemID, "err", err)
			return
		}
		for _, c := range batch {
			author := ""
			if c.AuthorLogin != nil {
				author = *c.AuthorLogin
			}
			if isBotLogin(s.bots, author) || repository.IsBracketBotLogin(author) {
				continue
			}
			t := parseRFC3339(c.CreatedAt)
			if t == nil {
				// Never guess "now": it could make this comment the first reply.
				slog.WarnContext(ctx, "product discussion link: a comment's createdAt could not be parsed; skipping it",
					"workItemId", workItemID, "commentId", c.ID)
				continue
			}
			cands = append(cands, repository.FirstResponseComment{
				WorkItemID: workItemID, CommentID: c.ID, Body: c.Body, Author: author, CreatedOn: *t})
		}
		if len(batch) < reconcileCommentPageSize {
			break
		}
		if page == reconcileMaxCommentPages {
			slog.WarnContext(ctx, "product discussion link: too many comment pages to find the first response; the reconciliation retries it",
				"workItemId", workItemID)
			return
		}
	}
	slices.SortStableFunc(cands, func(a, b repository.FirstResponseComment) int {
		if c := a.CreatedOn.Compare(b.CreatedOn); c != 0 {
			return c
		}
		return cmp.Compare(a.CommentID, b.CommentID)
	})
	for _, c := range cands {
		out, err := rec.RecordFirstResponseCandidate(readCtx, c)
		if err != nil {
			slog.WarnContext(ctx, "product discussion link: recording the first response failed; the reconciliation retries it",
				"workItemId", workItemID, "err", err)
			return
		}
		if out.Echo {
			continue
		}
		return // the earliest qualifying reply is applied
	}
}

func parseRFC3339(s string) *time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil
	}
	return &t
}

func parseRFC3339Ptr(s *string) *time.Time {
	if s == nil {
		return nil
	}
	return parseRFC3339(*s)
}
