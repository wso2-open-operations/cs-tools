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
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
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
	// GitHub's own limits: a title is at most 256 characters and a body at most 65,536.
	maxProductDiscussionTitleChars = 256
	maxProductDiscussionBodyChars  = 65536
	maxIdempotencyKeyChars         = 200

	msgProductRepoNotMapped = "No GitHub repository is mapped for this product."
	msgProductTitleInvalid  = "A title of up to 256 characters is required."
	msgProductBodyTooLong   = "The issue description is too long."
	msgProductUpstream      = "The GitHub issue could not be created. Please try again later."
	msgProductRateLimited   = "GitHub is limiting requests right now. Please try again shortly."
	msgProductNotRecorded   = "The issue was created on GitHub but could not be recorded yet. Please retry the same request."

	productWorkItemForbidden = "product discussions are available to WSO2 staff only"

	// productRequestLease is how long a PENDING attempt that has recorded no
	// outcome counts as still running. It must exceed productGitHubPhaseTimeout,
	// the longest an attempt can spend between claiming the row and recording
	// GITHUB_CREATED, or a second attempt could start while the first is mid-call.
	productRequestLease = 2 * time.Minute
	// productAmbiguousLease is the least time since its last write that a PENDING
	// row carrying an ambiguity note (an earlier attempt may have created the
	// issue) must have before another attempt may resume it. GitHub's issue list
	// can lag a create by a few seconds, so an immediate retry's earlier-issue
	// search could miss the new issue and create a second one.
	productAmbiguousLease = 60 * time.Second
	// productGitHubPhaseTimeout bounds the earlier-issue search plus the create.
	productGitHubPhaseTimeout = 90 * time.Second
	// productDetailTimeout bounds the best-effort read of the created issue.
	productDetailTimeout = 15 * time.Second
	// productRecordTimeout bounds the database steps that must run even when the
	// caller has gone away.
	productRecordTimeout = 10 * time.Second

	// adoptionMaxPages bounds the earlier-issue search: a page holds up to 100
	// issues updated since the request was first made.
	adoptionMaxPages = 5
	adoptionPageSize = 100

	// productTwinWindow is how close in creation time two requests of the same requester, case and
	// request hash must be to be twins: one request sent twice under two keys (a lost answer, a
	// reopened dialog). A twin's issue is the same issue; a request that changed anything, or came
	// later, is a new one.
	productTwinWindow = 15 * time.Minute
	// productRecoverAfter and productRecoverWithin bound the reconcile's recovery of
	// creation requests left unfinished: older than the first, younger than the second.
	productRecoverAfter  = 10 * time.Minute
	productRecoverWithin = 24 * time.Hour
)

// UpstreamFailureError is a refusal that is the engineering entity's (and so
// GitHub's) rather than the caller's: 502, or 503 with a Retry-After when GitHub
// is rate limiting. Msg is caller-safe; nothing from the upstream body is in it.
type UpstreamFailureError struct {
	Status     int
	Msg        string
	RetryAfter time.Duration
	// Code, when set, is the refusal's machine-readable errorCode (apierror/codes.go).
	Code string
}

func (e *UpstreamFailureError) Error() string { return e.Msg }

// ProductWorkItemService creates the internal counterpart of a case's GitHub issue.
type ProductWorkItemService interface {
	// CreateProductWorkItem files the GitHub issue for a case and registers it.
	// created is false when the answer is the stored result of an earlier,
	// completed request with the same idempotency key.
	CreateProductWorkItem(ctx context.Context, req domain.CreateProductWorkItemRequest) (resp domain.CreateProductWorkItemResponse, created bool, err error)
}

// productWorkItemEngineering is the engineering entity calls this service makes.
type productWorkItemEngineering interface {
	CreateIssue(ctx context.Context, org, owner, repo, title, body string, labels []string) (engineeringentity.IssueRef, error)
	GetIssueDetail(ctx context.Context, org, owner, repo string, number int) (engineeringentity.IssueDetail, error)
	ListIssueDetails(ctx context.Context, org, owner, repo string, q engineeringentity.ListIssueDetailsQuery) ([]engineeringentity.IssueDetail, error)
}

// productRepoMappingLister is the catalogue of product repositories.
type productRepoMappingLister interface {
	ListActive(ctx context.Context) ([]domain.ProductRepoMapping, error)
}

// productWorkItemCases is the slice of CaseService the create uses: the same
// tag and comment paths POST /cases/{id}/tags and /comments take.
type productWorkItemCases interface {
	AddCaseTagAs(ctx context.Context, caseID, label, actorEmail string) (domain.Tag, error)
	CreateCaseCommentAs(ctx context.Context, req domain.CreateCaseCommentRequest, actorEmail string) (domain.CreateCaseCommentResponse, error)
}

// patchCaseTag is the case tag an untracked patch adds: billing reads it.
const patchCaseTag = "patch"

type productWorkItemService struct {
	eng      productWorkItemEngineering
	repo     repository.ProductWorkItemRepository
	mappings productRepoMappingLister
	cases    productWorkItemCases
	access   AccessService
	tagRule  ProductDiscussionCaseTagRule // nil: s_dip is not maintained (WithProductCaseTagRule)
	sla      WorkItemSLAEngine            // nil: no SLA clock at creation (WithProductWorkItemSLA)
	// portalBaseURL is the CSM portal address (WithProductWorkItemPortalBaseURL); "" leaves the
	// link out of the creation work note.
	portalBaseURL string
}

// NewProductWorkItemService constructs a ProductWorkItemService.
func NewProductWorkItemService(eng productWorkItemEngineering, repo repository.ProductWorkItemRepository, mappings productRepoMappingLister, cases productWorkItemCases, access AccessService) ProductWorkItemService {
	return &productWorkItemService{eng: eng, repo: repo, mappings: mappings, cases: cases, access: access}
}

// productRequestFingerprint is the canonical form of a request, without its
// idempotency key (and without the ignored repoOverride), that the request hash
// is taken over. Field order is the struct's, so the encoding is stable.
type productRequestFingerprint struct {
	Title                string `json:"title"`
	Description          string `json:"description"`
	Reason               string `json:"reason"`
	UpdateLevel          string `json:"updateLevel"`
	PublicIssueURL       string `json:"publicIssueUrl"`
	Regression           bool   `json:"regression"`
	HotFixRequired       bool   `json:"hotFixRequired"`
	IssueTypeLabel       string `json:"issueTypeLabel"`
	PriorityLevel        string `json:"priorityLevel"`
	OnboardingInProgress bool   `json:"onboardingInProgress"`

	// Omitted when empty, so a request without them hashes as it did before they
	// existed and an identical retry across the deploy is not refused.
	PriorityJustification string `json:"priorityJustification,omitempty"`
	ReproducingSteps      string `json:"reproducingSteps,omitempty"`
	HotFixReason          string `json:"hotFixReason,omitempty"`
	RelatedInternalIssues string `json:"relatedInternalIssues,omitempty"`
	BusinessUseCase       string `json:"businessUseCase,omitempty"`
	RelatedGitIssues      string `json:"relatedGitIssues,omitempty"`
}

func hashProductRequest(req domain.CreateProductWorkItemRequest) string {
	sum := sha256.Sum256(canonicalProductRequest(req))
	return hex.EncodeToString(sum[:])
}

// canonicalProductRequest is the canonical encoding of a request that the hash is taken over.
// It is only hashed: nothing of it is stored.
func canonicalProductRequest(req domain.CreateProductWorkItemRequest) []byte {
	b, _ := json.Marshal(productRequestFingerprint{
		Title: req.Title, Description: req.Description, Reason: strings.TrimSpace(req.Reason),
		UpdateLevel: req.UpdateLevel, PublicIssueURL: req.PublicIssueURL,
		Regression: req.Regression, HotFixRequired: req.HotFixRequired,
		IssueTypeLabel: strings.TrimSpace(req.IssueTypeLabel), PriorityLevel: strings.TrimSpace(req.PriorityLevel),
		OnboardingInProgress:  req.OnboardingInProgress,
		PriorityJustification: strings.TrimSpace(req.PriorityJustification),
		ReproducingSteps:      strings.TrimSpace(req.ReproducingSteps),
		HotFixReason:          strings.TrimSpace(req.HotFixReason),
		RelatedInternalIssues: strings.TrimSpace(req.RelatedInternalIssues),
		BusinessUseCase:       strings.TrimSpace(req.BusinessUseCase),
		RelatedGitIssues:      strings.TrimSpace(req.RelatedGitIssues),
	})
	return b
}

// creationSnapshot is all an unfinished creation request keeps of its request, in the
// response column: the kind and the title. That is what the reconcile's recovery needs to find
// an orphan's issue (title, the case's WSO2 id and the requester, which are the case's and the
// row's own). The description and every other text of the issue are never stored.
type creationSnapshot struct {
	Kind  string `json:"kind"`
	Title string `json:"title"`
}

func creationSnapshotOf(kind, title string) []byte {
	b, _ := json.Marshal(creationSnapshot{Kind: kind, Title: title})
	return b
}

// titleFromSnapshot reads the title of a stored snapshot.
func titleFromSnapshot(raw []byte) (string, error) {
	var f creationSnapshot
	if len(raw) == 0 {
		return "", errNoStoredTitle
	}
	if err := json.Unmarshal(raw, &f); err != nil {
		return "", fmt.Errorf("%w: %v", errNoStoredTitle, err)
	}
	if strings.TrimSpace(f.Title) == "" {
		return "", errNoStoredTitle
	}
	return f.Title, nil
}

// errRecoveredWithoutRequest stands for the request's missing text in finishCreation: a
// request the reconcile recovers has only a title, so labels, priority and the public issue
// URL come from the issue itself.
var errRecoveredWithoutRequest = errors.New("recovered creation request: no stored request text")

// productWorkItemKind is the kind a request creates: only Type/Patch is
// untracked (patches have no work item yet); every other issue type is a product discussion.
func productWorkItemKind(req domain.CreateProductWorkItemRequest) string {
	if strings.TrimSpace(req.IssueTypeLabel) == patchIssueTypeLabel {
		return domain.ProductWorkItemKindUntrackedPatch
	}
	return domain.ProductWorkItemKindProductDiscussion
}

// CreateProductWorkItem implements ProductWorkItemService.
//
// The create is idempotent on (case, idempotencyKey), recorded in
// work_item_creation_request, because it spans two systems that cannot share a
// transaction: GitHub (a created issue cannot be rolled back) and Postgres.
// The order is: record PENDING, create on GitHub, record GITHUB_CREATED at once,
// then register in one database transaction. Whatever stops in between, a retry
// with the same key finishes the job instead of filing a second issue:
//
//   - COMPLETED: the stored response is returned (200).
//   - GITHUB_CREATED: GitHub is skipped; registration is finished.
//   - FAILED (a 4xx: GitHub did not create it): the create is retried.
//   - PENDING with a recorded ambiguous outcome (timeout, 5xx, network; once
//     productAmbiguousLease has passed) or an expired lease: an earlier attempt may have created the issue, so the
//     repository's recent Origin/CS issues are searched for one with this
//     request's title and footer lines; a match is adopted, else the issue is
//     created.
//   - PENDING with no outcome and a live lease: another attempt is running; 409
//     request_in_progress, nothing is done.
//
// REMAINING WINDOW. The database steps of every attempt for one (case, key) are
// serialised by a transaction-scoped advisory lock and a fresh read of the row,
// but the lock cannot be held across the GitHub call. What stops two attempts
// both creating is the lease: a claimed row is "in flight" for
// productRequestLease (2 minutes), longer than productGitHubPhaseTimeout (90 s),
// the most one attempt can spend before it records GITHUB_CREATED. A row an
// attempt left ambiguous (timeout, 5xx, a failed GITHUB_CREATED write) may be
// resumed only productAmbiguousLease (60 s) after its last write, so GitHub's
// issue list has had time to show an issue the earlier attempt created. A
// duplicate issue is therefore possible only if an attempt outlives its lease
// (its process is frozen for over 30 s past the deadline) or GitHub's list still
// does not show an issue a minute after it was created, when the adoption search
// runs. Such a duplicate carries the same title and footer, so it is easy to
// find and close.
func (s *productWorkItemService) CreateProductWorkItem(ctx context.Context, req domain.CreateProductWorkItemRequest) (domain.CreateProductWorkItemResponse, bool, error) {
	if err := RequireInternalCaller(ctx, s.access, productWorkItemForbidden); err != nil {
		return domain.CreateProductWorkItemResponse{}, false, err
	}
	email := strings.TrimSpace(auth.IdentityFromContext(ctx).UserEmail)
	if email == "" {
		return domain.CreateProductWorkItemResponse{}, false, &apierror.ValidationError{Msg: "A signed-in user is required to file a GitHub issue."}
	}
	if err := validateProductWorkItemRequest(&req); err != nil {
		return domain.CreateProductWorkItemResponse{}, false, err
	}

	kase, err := s.repo.LoadCase(ctx, req.CaseID)
	if err != nil {
		return domain.CreateProductWorkItemResponse{}, false, err
	}
	kind := productWorkItemKind(req)
	cr, err := s.repo.BeginCreationRequest(ctx, repository.BeginCreationParams{
		CaseID: req.CaseID, Key: req.IdempotencyKey, Hash: hashProductRequest(req), Kind: kind, Actor: email,
		Lease: productRequestLease, AmbiguousLease: productAmbiguousLease, Snapshot: creationSnapshotOf(kind, req.Title),
	})
	if err != nil {
		return domain.CreateProductWorkItemResponse{}, false, err
	}

	switch {
	case cr.RequestHash != hashProductRequest(req):
		return domain.CreateProductWorkItemResponse{}, false, &apierror.ConflictError{
			Msg: "This idempotency key was already used for a different request.", Code: apierror.CodeIdempotencyKeyReused}
	case cr.Status == repository.CreationStatusCompleted:
		var stored domain.CreateProductWorkItemResponse
		if err := json.Unmarshal(cr.Response, &stored); err != nil {
			return domain.CreateProductWorkItemResponse{}, false, fmt.Errorf("stored response of creation request %s: %w", cr.ID, err)
		}
		return stored, false, nil
	case cr.InFlight:
		return domain.CreateProductWorkItemResponse{}, false, &apierror.ConflictError{
			Msg: "A request with this idempotency key is still being processed. Please retry shortly.", Code: apierror.CodeRequestInProgress}
	}

	// A row that knows its issue only finishes registration. A PENDING row is about to go to
	// GitHub: its twins (the same request under another key) are asked first.
	var twins []repository.CreationRequest
	if cr.Status == repository.CreationStatusPending {
		view, err := s.twinsOf(ctx, cr, email)
		if err != nil {
			return domain.CreateProductWorkItemResponse{}, false, err
		}
		switch {
		case view.completed != nil:
			ans, err := s.serveCompleted(ctx, cr, email, *view.completed)
			if err != nil {
				return domain.CreateProductWorkItemResponse{}, false, err
			}
			return ans.resp, ans.created, nil
		case view.inFlight:
			// Frees this key's own row (FAILED when it never touched GitHub, else a short ambiguity
			// lease), so its replay is not held for the full lease and asks the twins again.
			s.recordOutcome(ctx, cr.ID, email, "an identical request of this user is still being processed", ownsRow(cr))
			return domain.CreateProductWorkItemResponse{}, false, &apierror.ConflictError{
				Msg: "An identical request is still being processed. Please retry shortly.", Code: apierror.CodeRequestInProgress}
		}
		twins = view.open
	}
	return s.runCreation(ctx, req, kase, kind, cr, email, twins, false)
}

// servedAnswer is the answer of a request that a twin finished.
type servedAnswer struct {
	resp    domain.CreateProductWorkItemResponse
	created bool
}

// twinView is what a request's twins say.
type twinView struct {
	// completed is a COMPLETED twin, whose answer this request returns.
	completed *repository.CreationRequest
	// inFlight is true when another attempt is running a twin.
	inFlight bool
	// open are the unfinished twins that nobody is running, whose issue may exist on GitHub.
	open []repository.CreationRequest
}

// twinsOf reads the twins of cr (same case, requester and request hash, created within
// productTwinWindow of it) and sorts them out. A failed read records the outcome on cr's own row.
func (s *productWorkItemService) twinsOf(ctx context.Context, cr repository.CreationRequest, email string) (twinView, error) {
	requester := strings.TrimSpace(cr.CreatedBy)
	if requester == "" {
		requester = email
	}
	twins, err := s.repo.FindTwinCreations(ctx, repository.TwinCreationParams{
		CaseID: cr.CaseID, Requester: requester, Hash: cr.RequestHash, ExcludeID: cr.ID, Around: cr.CreatedOn, Within: productTwinWindow,
	})
	if err != nil {
		s.recordOutcome(ctx, cr.ID, email, "twin check failed: "+err.Error(), ownsRow(cr))
		return twinView{}, err
	}
	var v twinView
	for i := range twins {
		t := twins[i]
		switch {
		case t.Status == repository.CreationStatusCompleted:
			if v.completed == nil {
				v.completed = &twins[i]
			}
		case repository.CreationInFlight(t, productRequestLease, productAmbiguousLease):
			v.inFlight = true
		default:
			v.open = append(v.open, t)
		}
	}
	return v, nil
}

// serveCompleted records cr as served by the COMPLETED twin (same work item and answer) and
// returns the twin's answer. A failure to record is logged only: the twin holds the work.
func (s *productWorkItemService) serveCompleted(ctx context.Context, cr repository.CreationRequest, email string, twin repository.CreationRequest) (*servedAnswer, error) {
	var stored domain.CreateProductWorkItemResponse
	if err := json.Unmarshal(twin.Response, &stored); err != nil {
		return nil, fmt.Errorf("stored response of creation request %s: %w", twin.ID, err)
	}
	dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), productRecordTimeout)
	defer cancel()
	if err := s.repo.CompleteServedRequest(dbCtx, cr.ID, email, twin.ID, twin.WorkItemID, twin.Response); err != nil {
		slog.ErrorContext(ctx, "product work item: a request served by its twin could not be recorded; a replay of its key asks again",
			"caseId", cr.CaseID, "request", cr.ID, "servedBy", twin.ID, "err", err)
	}
	return &servedAnswer{resp: stored}, nil
}

// isTwin reports whether other is a twin of cr: the same request (case, requester, hash) under
// another key.
func isTwin(cr, other repository.CreationRequest) bool {
	return other.ID != cr.ID && other.CaseID == cr.CaseID && other.CreatedBy == cr.CreatedBy && other.RequestHash == cr.RequestHash
}

// pickTwin returns the twin of cr among the requests, a COMPLETED one first; nil when none.
func pickTwin(cr repository.CreationRequest, reqs []repository.CreationRequest) *repository.CreationRequest {
	var found *repository.CreationRequest
	for i := range reqs {
		if !isTwin(cr, reqs[i]) {
			continue
		}
		if reqs[i].Status == repository.CreationStatusCompleted {
			return &reqs[i]
		}
		if found == nil {
			found = &reqs[i]
		}
	}
	return found
}

// twinHolding returns the twin of cr that records the GitHub issue ref, nil when none does.
func (s *productWorkItemService) twinHolding(ctx context.Context, cr repository.CreationRequest, ref repository.GitHubIssueRef) (*repository.CreationRequest, error) {
	claims, err := s.repo.IssueClaims(ctx, ref.Owner, ref.Repository, ref.Number)
	if err != nil {
		return nil, err
	}
	return pickTwin(cr, claims.Requests), nil
}

// serveHeldByTwin ends cr when a twin already holds the issue cr found or filed: a COMPLETED twin's
// answer is returned; a twin that has the issue but is not finished is finished here, under its
// own key and the lease logic of any attempt (nothing is filed: it knows its issue), and cr is
// served by it. A twin another attempt is running is a 409.
func (s *productWorkItemService) serveHeldByTwin(ctx context.Context, req domain.CreateProductWorkItemRequest, kase repository.ProductWorkItemCase,
	cr repository.CreationRequest, email string, twin repository.CreationRequest) (*servedAnswer, error) {
	if twin.Status == repository.CreationStatusCompleted {
		return s.serveCompleted(ctx, cr, email, twin)
	}
	inProgress := func() error {
		s.recordOutcome(ctx, cr.ID, email, "an identical request of this user holds the issue and is still being finished", ownsRow(cr))
		return &apierror.ConflictError{Msg: "An identical request is still being processed. Please retry shortly.", Code: apierror.CodeRequestInProgress}
	}
	claimed, err := s.repo.BeginCreationRequest(ctx, repository.BeginCreationParams{
		CaseID: twin.CaseID, Key: twin.IdempotencyKey, Hash: twin.RequestHash, Kind: twin.Kind, Actor: email,
		Lease: productRequestLease, AmbiguousLease: productAmbiguousLease,
	})
	if err != nil {
		s.recordOutcome(ctx, cr.ID, email, "claiming the twin that holds the issue failed: "+err.Error(), ownsRow(cr))
		return nil, err
	}
	switch {
	case claimed.Status == repository.CreationStatusCompleted:
		return s.serveCompleted(ctx, cr, email, claimed)
	case claimed.InFlight || claimed.Status != repository.CreationStatusGitHubCreated:
		return nil, inProgress()
	}
	otherReq := req
	otherReq.CaseID, otherReq.IdempotencyKey = claimed.CaseID, claimed.IdempotencyKey
	slog.InfoContext(ctx, "product work item: a twin already holds the issue; finishing its registration",
		"caseId", req.CaseID, "request", claimed.ID, "servedRequest", cr.ID)
	resp, _, err := s.runCreation(ctx, otherReq, kase, claimed.Kind, claimed, email, nil, true)
	if err != nil {
		s.recordOutcome(ctx, cr.ID, email, "finishing the twin that holds the issue failed: "+err.Error(), ownsRow(cr))
		return nil, err
	}
	answer, merr := json.Marshal(resp)
	if merr == nil {
		var workItemID *string
		if resp.WorkItem != nil && resp.WorkItem.ID != "" {
			workItemID = &resp.WorkItem.ID
		}
		dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), productRecordTimeout)
		merr = s.repo.CompleteServedRequest(dbCtx, cr.ID, email, claimed.ID, workItemID, answer)
		cancel()
	}
	if merr != nil {
		slog.ErrorContext(ctx, "product work item: a request served by its twin could not be recorded; a replay of its key asks again",
			"caseId", req.CaseID, "request", cr.ID, "servedBy", claimed.ID, "err", merr)
	}
	return &servedAnswer{resp: resp, created: true}, nil
}

// runCreation finishes a creation request this call holds: the GitHub issue (an
// earlier attempt's, adopted, or a new one), then the registration. twins are the unfinished twins
// nobody is running; viaTwin is true when this call finishes a twin's row on behalf of another.
func (s *productWorkItemService) runCreation(ctx context.Context, req domain.CreateProductWorkItemRequest, kase repository.ProductWorkItemCase,
	kind string, cr repository.CreationRequest, email string, twins []repository.CreationRequest, viaTwin bool) (domain.CreateProductWorkItemResponse, bool, error) {
	var err error
	mapping, mappingLabel, mapErr := s.resolveRepository(ctx, kase)
	err = mapErr
	var ref repository.GitHubIssueRef
	if cr.Status == repository.CreationStatusGitHubCreated && cr.GitHubNumber != nil && cr.GitHubOwner != nil && cr.GitHubRepository != nil {
		// GitHub already has the issue: finish registration, whatever the case or
		// mapping look like now.
		ref = repository.GitHubIssueRef{Owner: *cr.GitHubOwner, Repository: *cr.GitHubRepository, Number: *cr.GitHubNumber,
			NodeID: derefString(cr.GitHubNodeID), HTMLURL: derefString(cr.GitHubHTMLURL)}
		if !viaTwin {
			if t, terr := s.twinHolding(ctx, cr, ref); terr != nil {
				s.recordOutcome(ctx, cr.ID, email, "reading who holds the issue failed: "+terr.Error(), false)
				return domain.CreateProductWorkItemResponse{}, false, terr
			} else if t != nil {
				ans, aerr := s.serveHeldByTwin(ctx, req, kase, cr, email, *t)
				if aerr != nil {
					return domain.CreateProductWorkItemResponse{}, false, aerr
				}
				return ans.resp, ans.created, nil
			}
		}
	} else {
		if err == nil {
			err = checkCaseState(kase)
		}
		if err != nil {
			s.recordOutcome(ctx, cr.ID, email, "refused before GitHub: "+err.Error(), ownsRow(cr))
			return domain.CreateProductWorkItemResponse{}, false, err
		}
		var served *servedAnswer
		ref, served, err = s.fileIssue(ctx, req, kase, mapping, mappingLabel, cr, email, twins)
		if err != nil {
			return domain.CreateProductWorkItemResponse{}, false, err
		}
		if served != nil {
			return served.resp, served.created, nil
		}
	}

	resp, created, err := s.finishCreation(ctx, req, kase, kind, cr, email, ref, mapping, mapErr)
	var ce *apierror.ConflictError
	if err != nil && !viaTwin && errors.As(err, &ce) && ce.Code != apierror.CodeRequestInProgress {
		// "Already linked": a twin may have registered this very issue.
		if t, terr := s.twinHolding(ctx, cr, ref); terr == nil && t != nil {
			ans, aerr := s.serveHeldByTwin(ctx, req, kase, cr, email, *t)
			if aerr != nil {
				return domain.CreateProductWorkItemResponse{}, false, aerr
			}
			return ans.resp, ans.created, nil
		}
	}
	return resp, created, err
}

// finishCreation registers the GitHub issue ref of a creation request: the work
// item, its links, the work note and the case tag, then COMPLETED. The create
// path, a retry under a new key and the reconcile's recovery all end here.
func (s *productWorkItemService) finishCreation(ctx context.Context, req domain.CreateProductWorkItemRequest, kase repository.ProductWorkItemCase,
	kind string, cr repository.CreationRequest, email string, ref repository.GitHubIssueRef,
	mapping domain.ProductRepoMapping, mapErr error) (domain.CreateProductWorkItemResponse, bool, error) {
	// Best effort: node id, canonical URL and timestamp. A failed read costs
	// nothing that matters; a later sync fills node_id.
	var createdOn *time.Time
	var detailLabels []string
	var detailBody string
	detailCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), productDetailTimeout)
	detail, derr := s.eng.GetIssueDetail(detailCtx, ref.Owner, ref.Owner, ref.Repository, ref.Number)
	cancel()
	if derr == nil {
		ref.NodeID = detail.NodeID
		detailLabels = detail.Labels
		if detail.Body != nil {
			detailBody = *detail.Body
		}
		if detail.HTMLURL != "" {
			ref.HTMLURL = detail.HTMLURL
		}
		if t, perr := time.Parse(time.RFC3339, detail.CreatedAt); perr == nil {
			createdOn = &t
		}
	} else {
		slog.WarnContext(ctx, "product work item: reading the created issue failed; using the built URL",
			"caseId", req.CaseID, "repo", ref.Owner+"/"+ref.Repository, "number", ref.Number, "err", derr)
	}
	if ref.HTMLURL == "" {
		ref.HTMLURL = fmt.Sprintf("https://github.com/%s/%s/issues/%d", ref.Owner, ref.Repository, ref.Number)
	}

	params := repository.RegisterParams{
		RequestID: cr.ID, CaseID: req.CaseID, CaseKey: req.IdempotencyKey, Actor: email, ActorEmail: email,
		Issue: ref, GitHubCreatedOn: createdOn,
		Respond: func(workItemID, number string) any {
			resp := domain.CreateProductWorkItemResponse{
				Message: "GitHub issue created.",
				Issue:   domain.ProductWorkItemIssue{URL: ref.HTMLURL, Number: ref.Number, Repo: ref.Owner + "/" + ref.Repository},
				Kind:    kind,
			}
			if workItemID != "" {
				resp.WorkItem = &domain.ProductWorkItemRef{ID: workItemID, Number: number}
			}
			return resp
		},
	}
	// The rest runs even if the caller has gone away: the issue exists. Each step gets its own
	// deadline, so a slow step (the work note runs the case service's follow-ups) cannot use up
	// the next one's and turn a recorded note into a 503 whose retry writes it again. The
	// database steps keep productRecordTimeout; the note gets productLinkEffectsTimeout, as the
	// link's work note does. Together with the detail read they stay well inside
	// productRequestLease (15 s + 10 + 10 + 30 + 10 s against 2 minutes), so a retry cannot
	// resume this tail while it still runs.
	stepCtx := func(d time.Duration) (context.Context, context.CancelFunc) {
		return context.WithTimeout(context.WithoutCancel(ctx), d)
	}
	// A failed tail frees the request's lease at once (a note on the row), so the retry the caller
	// is told to make is not refused as "in progress".
	notRecorded := func(step string, err error) error {
		s.recordOutcome(ctx, cr.ID, email, "registration stopped at "+step, false)
		var nfe *apierror.NotFoundError
		var ce *apierror.ConflictError
		if errors.As(err, &nfe) || errors.As(err, &ce) {
			return err
		}
		slog.ErrorContext(ctx, "product work item: the issue was created but a later step failed; a retry with the same key resumes there",
			"step", step, "caseId", req.CaseID, "repo", ref.Owner+"/"+ref.Repository, "number", ref.Number, "url", ref.HTMLURL, "err", err)
		return &apierror.ServiceUnavailableError{Msg: msgProductNotRecorded}
	}

	// pdWorkItemID and pdNumber name the registered product discussion (set by step 1, which
	// fills them on both the fresh and the already-registered path); the creation note quotes them.
	var pdWorkItemID, pdNumber string

	// 1. Registration (product discussion only): rows in one transaction, work_item_id
	//    on the request, status still GITHUB_CREATED. A retry that finds a work
	//    item already recorded skips this and never inserts a second one.
	if kind == domain.ProductWorkItemKindProductDiscussion {
		priority := ""
		if strings.TrimSpace(req.IssueTypeLabel) == discussionIssueTypeLabel {
			priority = productDiscussionPriority(githubPriorityLabel(req.PriorityLevel))
		}
		params.Title = req.Title
		params.Priority = priority
		params.ABTTeam = kase.Team
		params.PublicIssueURL = strings.TrimSpace(req.PublicIssueURL)
		// The labels as sent; if the mapping can no longer be resolved (a
		// resumed registration), the issue's own.
		if mapErr == nil {
			params.Labels = buildProductDiscussionLabels(mappingLabelForLabels(mapping), req)
		} else {
			params.Labels = detailLabels
		}
		// The category is the Type label that was applied, as every webhook and
		// reconciliation will rewrite it.
		params.Category = issueCategoryFromLabels(params.Labels)
		if mapErr != nil {
			// No request text (a recovered request, or a mapping that no longer resolves):
			// what the issue itself says fills the gaps.
			if params.Priority == "" {
				params.Priority = issuePriorityFromLabels(params.Labels)
			}
			if params.PublicIssueURL == "" && detailBody != "" {
				params.PublicIssueURL = ParseProductDiscussionFooter(detailBody).PublicIssueURL
			}
		}
		regCtx, regCancel := stepCtx(productRecordTimeout)
		out, err := s.repo.RegisterProductDiscussion(regCtx, params)
		regCancel()
		if err != nil {
			return domain.CreateProductWorkItemResponse{}, false, notRecorded("register", err)
		}
		if out.Replayed {
			return s.storedResponse(out, false, cr.ID)
		}
		pdWorkItemID, pdNumber = out.WorkItemID, out.Number
	}

	// 2. The case's patch tag (idempotent by label) and the creation work note
	//    ("Product discussion opened: <PD number> - <portal link>", or "GitHub issue
	//    filed: <url>" for an untracked patch), through the case service so its follow-ups (comment_added
	//    event, dual-write ServiceNow mirror, watch list) run as for any note.
	if kind == domain.ProductWorkItemKindUntrackedPatch {
		tagCtx, tagCancel := stepCtx(productRecordTimeout)
		_, err := s.cases.AddCaseTagAs(tagCtx, req.CaseID, patchCaseTag, email)
		tagCancel()
		if err != nil {
			return domain.CreateProductWorkItemResponse{}, false, notRecorded("patch tag", err)
		}
	}
	noteContent := "GitHub issue filed: " + ref.HTMLURL
	if kind == domain.ProductWorkItemKindProductDiscussion {
		link := productDiscussionPortalURL(s.portalBaseURL, pdWorkItemID)
		switch {
		case pdNumber != "" && link != "":
			noteContent = "Product discussion opened: " + pdNumber + " - " + link
		case pdNumber != "":
			noteContent = "Product discussion opened: " + pdNumber
		case link != "":
			noteContent = "Product discussion opened - " + link
		}
	}
	noteCtx, noteCancel := stepCtx(productLinkEffectsTimeout)
	_, err := s.cases.CreateCaseCommentAs(noteCtx, domain.CreateCaseCommentRequest{
		CaseID: req.CaseID, Type: domain.CommentTypeWorkNote, Content: noteContent,
	}, email)
	noteCancel()
	if err != nil {
		return domain.CreateProductWorkItemResponse{}, false, notRecorded("work note", err)
	}

	// 3. COMPLETED with the stored response.
	//
	// REMAINING DUPLICATE-NOTE WINDOW: the note is written by the case service in
	// its own transaction, so it cannot commit together with this write. If the
	// note succeeds and this COMPLETED write then fails (or the process dies
	// between them), the retry sees GITHUB_CREATED and writes the note a second
	// time. The tag cannot duplicate (it is idempotent by label); a second
	// creation note ("Product discussion opened" / "GitHub issue filed") on the case is the whole cost.
	completeCtx, completeCancel := stepCtx(productRecordTimeout)
	out, err := s.repo.CompleteRequest(completeCtx, params)
	completeCancel()
	if err != nil {
		return domain.CreateProductWorkItemResponse{}, false, notRecorded("complete", err)
	}

	// 4. s_dip: the new issue is open, so the rule adds it. After COMPLETED, so
	//    a slow rule cannot delay COMPLETED and fail a request whose issue was
	//    filed; best effort (logged, never returned). A request that dies before
	//    this point is converged by its retry or by the next rule run.
	//    The SLA clock is registered here too (back-dated to the issue's GitHub
	//    creation), so a board that does not auto-add new issues still gets a
	//    clock before the first status event or the hourly reconciliation.
	resp, created, err := s.storedResponse(out, !out.Replayed, cr.ID)
	if err == nil && kind == domain.ProductWorkItemKindProductDiscussion {
		if s.sla != nil && resp.WorkItem != nil && resp.WorkItem.ID != "" {
			slaCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), productCaseTagRuleTimeout)
			if regErr := s.sla.RegisterWorkItemClocks(slaCtx, resp.WorkItem.ID); regErr != nil {
				slog.ErrorContext(ctx, "product discussion: SLA clock not registered at creation; the next status event or reconciliation registers it",
					"workItemId", resp.WorkItem.ID, "err", regErr)
			}
			cancel()
		}
		applyCaseTagRule(ctx, s.tagRule, req.CaseID)
	}
	return resp, created, err
}

// CreationRecoveryOutcome is what the reconcile's recovery did with one request.
type CreationRecoveryOutcome int

const (
	// CreationSkipped: nothing done (finished, or another attempt holds it).
	CreationSkipped CreationRecoveryOutcome = iota
	// CreationRecovered: the issue was found (or already known) and registered.
	CreationRecovered
	// CreationAbandoned: no issue exists; the request is FAILED.
	CreationAbandoned
)

// ProductCreationRecovery finishes creation requests left unfinished (the answer
// lost, the process gone) for the product discussion reconcile.
type ProductCreationRecovery interface {
	// ListStaleCreations lists unfinished requests last written more than 10
	// minutes ago and created less than 24 hours ago, by id after afterID.
	ListStaleCreations(ctx context.Context, afterID string, limit int) ([]repository.CreationRequest, error)
	// RecoverCreation runs the earlier-issue search for one: an issue found is
	// registered exactly as the create path does (or the request is served by the twin that holds
	// it), a complete search that finds none marks the request FAILED, and a definite error
	// (case or mapping gone, issue linked elsewhere) abandons it with the reason. It never
	// creates an issue. A transient error (engineering entity failure, a search that stopped at
	// its page limit) is returned and the request stays for the next run.
	RecoverCreation(ctx context.Context, stale repository.CreationRequest) (CreationRecoveryOutcome, error)
}

// AsProductCreationRecovery returns the recovery side of a service built by
// NewProductWorkItemService, nil for any other.
func AsProductCreationRecovery(svc ProductWorkItemService) ProductCreationRecovery {
	if s, ok := svc.(*productWorkItemService); ok {
		return s
	}
	return nil
}

// ListStaleCreations implements ProductCreationRecovery.
func (s *productWorkItemService) ListStaleCreations(ctx context.Context, afterID string, limit int) ([]repository.CreationRequest, error) {
	return s.repo.ListStaleCreations(ctx, afterID, productRecoverAfter, productRecoverWithin, limit)
}

// errAdoptionTruncated is a recovery whose earlier-issue search stopped at its page limit: not
// finding the issue then proves nothing.
var errAdoptionTruncated = errors.New("the earlier-issue search stopped at its page limit; the request is kept for the next run")

// definiteRecoveryError reports whether a recovery failed for a reason a later run cannot change:
// the case is gone, the repository is not mapped, the request's stored title is unusable, or the
// issue is already linked to another work item. Engineering entity failures, rate limits,
// timeouts, a truncated search and database errors are transient.
func definiteRecoveryError(err error) bool {
	var nfe *apierror.NotFoundError
	var ve *apierror.ValidationError
	var ce *apierror.ConflictError
	switch {
	case errors.As(err, &nfe), errors.As(err, &ve):
		return true
	case errors.As(err, &ce):
		return ce.Code != apierror.CodeRequestInProgress
	}
	return errors.Is(err, errNoStoredTitle)
}

var errNoStoredTitle = errors.New("the creation request carries no stored title")

// RecoverCreation implements ProductCreationRecovery.
func (s *productWorkItemService) RecoverCreation(ctx context.Context, stale repository.CreationRequest) (CreationRecoveryOutcome, error) {
	// The caller is the reconcile's service credential; the work is the requester's,
	// written under their email, so the database steps run with the system scope.
	ctx = repository.WithSystemIdentity(ctx)
	email := strings.TrimSpace(stale.CreatedBy)
	// Claimed under its own key with the lease logic of any attempt (the claim keeps the status:
	// a GITHUB_CREATED request is claimed for its tail, so a user retry cannot run it too).
	cr, err := s.repo.BeginCreationRequest(ctx, repository.BeginCreationParams{
		CaseID: stale.CaseID, Key: stale.IdempotencyKey, Hash: stale.RequestHash, Kind: stale.Kind, Actor: email,
		Lease: productRequestLease, AmbiguousLease: productAmbiguousLease,
	})
	if err != nil {
		return CreationSkipped, err
	}
	switch {
	case cr.Status == repository.CreationStatusCompleted || cr.InFlight:
		return CreationSkipped, nil
	case cr.RetryOfFailed:
		s.recordOutcome(ctx, cr.ID, email, "returned: failed definitely before the recovery claimed it", true)
		return CreationSkipped, nil
	}
	outcome, err := s.recoverClaimed(ctx, cr, email)
	switch {
	case err == nil:
		return outcome, nil
	case definiteRecoveryError(err):
		s.abandonCreation(ctx, cr.ID, email, "abandoned by the reconcile: "+err.Error())
		return CreationAbandoned, nil
	}
	// Transient: free the lease so the next run (or a retry) is not held up, and try again then.
	s.recordOutcome(ctx, cr.ID, email, "recovery failed, to be retried: "+err.Error(), false)
	return CreationSkipped, err
}

// recoverClaimed is the recovery of one request this call holds.
func (s *productWorkItemService) recoverClaimed(ctx context.Context, cr repository.CreationRequest, email string) (CreationRecoveryOutcome, error) {
	// Only the title was kept: recovery adopts an issue GitHub already has, it never creates one.
	title, err := titleFromSnapshot(cr.Response)
	if err != nil {
		return CreationSkipped, err
	}
	req := domain.CreateProductWorkItemRequest{CaseID: cr.CaseID, IdempotencyKey: cr.IdempotencyKey, Title: title}
	kase, err := s.repo.LoadCase(ctx, cr.CaseID)
	if err != nil {
		return CreationSkipped, err
	}
	mapping, _, mapErr := s.resolveRepository(ctx, kase)
	// finishServed answers a recovery that a COMPLETED twin settled; a twin that is not finished
	// has its own request in the reconcile's list, so this one waits for it.
	finishServed := func(twin *repository.CreationRequest) (CreationRecoveryOutcome, error) {
		if twin.Status != repository.CreationStatusCompleted {
			s.recordOutcome(ctx, cr.ID, email, "waiting for an identical request that holds the issue", false)
			return CreationSkipped, nil
		}
		if _, err := s.serveCompleted(ctx, cr, email, *twin); err != nil {
			return CreationSkipped, err
		}
		return CreationRecovered, nil
	}

	var ref repository.GitHubIssueRef
	if cr.Status == repository.CreationStatusGitHubCreated && cr.GitHubNumber != nil && cr.GitHubOwner != nil && cr.GitHubRepository != nil {
		ref = repository.GitHubIssueRef{Owner: *cr.GitHubOwner, Repository: *cr.GitHubRepository, Number: *cr.GitHubNumber,
			NodeID: derefString(cr.GitHubNodeID), HTMLURL: derefString(cr.GitHubHTMLURL)}
		if t, err := s.twinHolding(ctx, cr, ref); err != nil {
			return CreationSkipped, err
		} else if t != nil {
			return finishServed(t)
		}
	} else {
		if mapErr != nil {
			return CreationSkipped, mapErr
		}
		view, err := s.twinsOf(ctx, cr, email)
		if err != nil {
			return CreationSkipped, err
		}
		switch {
		case view.completed != nil:
			return finishServed(view.completed)
		case view.inFlight:
			s.recordOutcome(ctx, cr.ID, email, "an identical request is being processed", false)
			return CreationSkipped, nil
		}
		phaseCtx, cancel := context.WithTimeout(ctx, productGitHubPhaseTimeout)
		defer cancel()
		found, err := s.findEarlierIssue(phaseCtx, mapping.Owner, mapping.Repository, cr, req.Title, kase.InternalID, email, view.open)
		if err != nil {
			return CreationSkipped, err
		}
		switch {
		case found.Issue != nil:
			ref, err = s.recordCreated(ctx, cr.ID, email, repository.GitHubIssueRef{
				Owner: mapping.Owner, Repository: mapping.Repository, Number: found.Issue.Number, NodeID: found.Issue.NodeID, HTMLURL: found.Issue.HTMLURL}, cr.CaseID)
			if errors.Is(err, repository.ErrIssueClaimed) {
				// A twin recorded it first.
				t, terr := s.twinHolding(ctx, cr, repository.GitHubIssueRef{Owner: mapping.Owner, Repository: mapping.Repository, Number: found.Issue.Number})
				if terr != nil || t == nil {
					return CreationSkipped, errors.New("the issue was recorded by another creation request")
				}
				return finishServed(t)
			}
			if err != nil {
				return CreationSkipped, err
			}
		case found.HeldByTwin != nil:
			return finishServed(found.HeldByTwin)
		case found.Truncated:
			// Not finding it proves nothing: the request stays.
			return CreationSkipped, errAdoptionTruncated
		default:
			s.abandonCreation(ctx, cr.ID, email, "abandoned by the reconcile: no GitHub issue was found for it")
			return CreationAbandoned, nil
		}
	}
	if _, _, err := s.finishCreation(ctx, req, kase, cr.Kind, cr, email, ref, mapping, errRecoveredWithoutRequest); err != nil {
		var ce *apierror.ConflictError
		if errors.As(err, &ce) {
			// "Already linked": a twin may have registered this very issue.
			if t, terr := s.twinHolding(ctx, cr, ref); terr == nil && t != nil {
				return finishServed(t)
			}
		}
		return CreationSkipped, err
	}
	return CreationRecovered, nil
}

func (s *productWorkItemService) storedResponse(out repository.RegisterOutcome, created bool, requestID string) (domain.CreateProductWorkItemResponse, bool, error) {
	var resp domain.CreateProductWorkItemResponse
	if err := json.Unmarshal(out.Response, &resp); err != nil {
		return domain.CreateProductWorkItemResponse{}, false, fmt.Errorf("response of creation request %s: %w", requestID, err)
	}
	return resp, created, nil
}

func mappingLabelForLabels(m domain.ProductRepoMapping) string {
	return strings.TrimSpace(m.GithubLabel)
}

// validateProductWorkItemRequest checks the body the way the portal backend does
// and normalises the text fields it writes into the issue and the hash.
func validateProductWorkItemRequest(req *domain.CreateProductWorkItemRequest) error {
	if !validate.IsUUID(req.CaseID) {
		return &apierror.ValidationError{Msg: fmt.Sprintf("id contains invalid UUID: %q", req.CaseID)}
	}
	req.IdempotencyKey = strings.TrimSpace(req.IdempotencyKey)
	if n := utf8.RuneCountInString(req.IdempotencyKey); n < 1 || n > maxIdempotencyKeyChars {
		return &apierror.ValidationError{Msg: "idempotencyKey is required and must be 1 to 200 characters."}
	}
	req.Title = strings.TrimSpace(req.Title)
	if n := utf8.RuneCountInString(req.Title); n < 1 || n > maxProductDiscussionTitleChars {
		return &apierror.ValidationError{Msg: msgProductTitleInvalid}
	}
	req.Description = strings.TrimSpace(req.Description)
	if utf8.RuneCountInString(req.Description) > maxProductDiscussionBodyChars {
		return &apierror.ValidationError{Msg: msgProductBodyTooLong}
	}
	return nil
}

// checkCaseState refuses a case that is not open for filing: product work items
// are created only while the case is Work in progress and Ongoing (stricter than
// the legacy github-issue route's caseGithubIssueActionableStates).
func checkCaseState(c repository.ProductWorkItemCase) error {
	if c.State != domain.CaseStateWorkInProgress || c.WorkState != domain.CaseWorkStateOngoing {
		return &apierror.ConflictError{Msg: "A product discussion can only be opened while the case is Work in progress and Ongoing."}
	}
	return nil
}

// resolveRepository finds the product's repository: the deployed product's
// catalogue name first, then its versioned display name (the lookup's prefix
// match takes a trailing version). No match is a 400. The second result is the
// label the footer falls back to when the case has no product label.
func (s *productWorkItemService) resolveRepository(ctx context.Context, c repository.ProductWorkItemCase) (domain.ProductRepoMapping, string, error) {
	names := []string{c.ProductName, c.DisplayName}
	if c.ProductName == "" && c.DisplayName == "" {
		return domain.ProductRepoMapping{}, "", &apierror.ValidationError{Msg: msgProductRepoNotMapped}
	}
	rows, err := s.mappings.ListActive(ctx)
	if err != nil {
		return domain.ProductRepoMapping{}, "", err
	}
	for _, name := range names {
		if name == "" {
			continue
		}
		if m, ok := MatchProductRepo(rows, name); ok {
			if strings.TrimSpace(m.Owner) == "" || strings.TrimSpace(m.Repository) == "" {
				break
			}
			m.Owner, m.Repository = strings.TrimSpace(m.Owner), strings.TrimSpace(m.Repository)
			// github_label is NOT NULL but may be blank; the footer then falls back
			// to the case's own product name rather than dropping the Product line.
			label := strings.TrimSpace(m.GithubLabel)
			if label == "" {
				label = names[0]
				if label == "" {
					label = names[1]
				}
			}
			return m, label, nil
		}
	}
	return domain.ProductRepoMapping{}, "", &apierror.ValidationError{Msg: msgProductRepoNotMapped}
}

// fileIssue returns the GitHub issue for the request: an earlier attempt's, when
// there may be one, else a new one. It records GITHUB_CREATED before returning.
func (s *productWorkItemService) fileIssue(ctx context.Context, req domain.CreateProductWorkItemRequest, kase repository.ProductWorkItemCase,
	mapping domain.ProductRepoMapping, footerLabel string, cr repository.CreationRequest, email string,
	twins []repository.CreationRequest) (repository.GitHubIssueRef, *servedAnswer, error) {

	footer := productDiscussionFooterContext{
		Product: firstNonEmpty(kase.ProductSlug, kase.DisplayName, kase.ProductName),
		Number:  kase.Number, InternalID: kase.InternalID, Team: kase.Team, OpenedBy: email,
	}
	body := buildProductDiscussionBody(req, footerLabel, footer)
	if utf8.RuneCountInString(body) > maxProductDiscussionBodyChars {
		s.recordOutcome(ctx, cr.ID, email, "refused before GitHub: body too long", ownsRow(cr))
		return repository.GitHubIssueRef{}, nil, &apierror.ValidationError{Msg: msgProductBodyTooLong}
	}
	labels := buildProductDiscussionLabels(mappingLabelForLabels(mapping), req)
	owner, repoName := mapping.Owner, mapping.Repository

	phaseCtx, cancel := context.WithTimeout(ctx, productGitHubPhaseTimeout)
	defer cancel()

	// Look for an issue an earlier attempt filed when there may be one: this row was not inserted
	// by this call and did not fail definitely, or an unfinished twin (the same request under
	// another key, whose attempt may have filed it) exists.
	if (!cr.Inserted && !cr.RetryOfFailed) || len(twins) > 0 {
		found, err := s.findEarlierIssue(phaseCtx, owner, repoName, cr, req.Title, kase.InternalID, email, twins)
		if err != nil {
			// Cannot tell whether the issue exists: creating could duplicate it.
			s.recordOutcome(ctx, cr.ID, email, "earlier issue search failed: "+err.Error(), false)
			return repository.GitHubIssueRef{}, nil, upstreamFailure(err)
		}
		switch {
		case found.Issue != nil:
			slog.InfoContext(ctx, "product work item: adopted the issue an earlier attempt created",
				"caseId", req.CaseID, "repo", owner+"/"+repoName, "number", found.Issue.Number)
			return s.recordCreatedOrDefer(ctx, req, kase, cr, email, repository.GitHubIssueRef{Owner: owner, Repository: repoName,
				Number: found.Issue.Number, NodeID: found.Issue.NodeID, HTMLURL: found.Issue.HTMLURL})
		case found.HeldByTwin != nil:
			ans, err := s.serveHeldByTwin(ctx, req, kase, cr, email, *found.HeldByTwin)
			return repository.GitHubIssueRef{}, ans, err
		case found.Truncated:
			// The search stopped at its page limit without an answer. As before, the issue is
			// created: refusing would leave a request that can never be filed. If the earlier
			// issue was beyond the limit this duplicates it.
			slog.WarnContext(ctx, "product work item: the earlier-issue search stopped at its page limit; creating a new issue",
				"caseId", req.CaseID, "repo", owner+"/"+repoName)
		}
	}

	// The mapping's owner is the GitHub organisation, so it is passed as both the
	// organisation and the owner the engineering entity asks for (as the portal
	// backend does); it picks its GitHub token by that organisation name.
	issue, err := s.eng.CreateIssue(phaseCtx, owner, owner, repoName, req.Title, body, labels)
	if err != nil {
		var ee *engineeringentity.Error
		switch {
		case errors.As(err, &ee) && ee.GitHubStatus == http.StatusNotFound:
			// GitHub's own 404: the mapped repository does not exist (or the token cannot see
			// it). A 404 without GitHub's status is the engineering entity's or the gateway's
			// (route, organisation, rollout) and is reported as an upstream failure below.
			s.recordOutcome(ctx, cr.ID, email, "engineering entity: repository not found", ownsRow(cr))
			return repository.GitHubIssueRef{}, nil, &apierror.ValidationError{Msg: msgProductRepoNotMapped}
		case errors.As(err, &ee) && (ee.StatusCode == http.StatusTooManyRequests || ee.GitHubStatus == http.StatusTooManyRequests ||
			(ee.GitHubStatus == http.StatusForbidden && ee.RetryAfter > 0)):
			// The engineering entity answers 500 with GitHub's status and Retry-After
			// in headers; it never answers 429 itself.
			s.recordOutcome(ctx, cr.ID, email, "engineering entity: rate limited", false)
			return repository.GitHubIssueRef{}, nil, &UpstreamFailureError{Status: http.StatusServiceUnavailable, Msg: msgProductRateLimited, RetryAfter: ee.RetryAfter}
		case errors.As(err, &ee) && (ee.GitHubStatus == http.StatusForbidden || ee.GitHubStatus == http.StatusGone || ee.GitHubStatus == http.StatusUnprocessableEntity):
			// GitHub itself refused the create: nothing was created.
			s.recordOutcome(ctx, cr.ID, email, fmt.Sprintf("GitHub refused the create (%d)", ee.GitHubStatus), ownsRow(cr))
		case errors.As(err, &ee) && ee.Definite():
			s.recordOutcome(ctx, cr.ID, email, fmt.Sprintf("engineering entity refused the create (%d)", ee.StatusCode), ownsRow(cr))
		default:
			// Timeout, 5xx, network: GitHub may have created the issue. Stay PENDING.
			s.recordOutcome(ctx, cr.ID, email, "create ended without a clear answer: "+err.Error(), false)
		}
		slog.ErrorContext(ctx, "product work item: engineering entity create failed", "caseId", req.CaseID, "repo", owner+"/"+repoName, "err", err)
		return repository.GitHubIssueRef{}, nil, upstreamFailure(err)
	}
	return s.recordCreatedOrDefer(ctx, req, kase, cr, email, repository.GitHubIssueRef{Owner: owner, Repository: repoName, Number: issue.Number, NodeID: issue.NodeID})
}

// recordCreated writes GITHUB_CREATED at once, whether or not the caller is
// still there. If it fails the issue exists unrecorded; the retry's earlier-issue
// search adopts it.
func (s *productWorkItemService) recordCreated(ctx context.Context, requestID, actor string, ref repository.GitHubIssueRef, caseID string) (repository.GitHubIssueRef, error) {
	dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), productRecordTimeout)
	defer cancel()
	if err := s.repo.RecordGitHubCreated(dbCtx, requestID, actor, ref); err != nil {
		if errors.Is(err, repository.ErrIssueClaimed) {
			return repository.GitHubIssueRef{}, err
		}
		slog.ErrorContext(ctx, "product work item: the GitHub issue exists but its creation could not be recorded; a retry will adopt it",
			"caseId", caseID, "repo", ref.Owner+"/"+ref.Repository, "number", ref.Number, "err", err)
		// Best effort: mark the row ambiguous so the retry runs the earlier-issue
		// search (after the short ambiguous lease) instead of waiting out the
		// in-flight lease.
		s.recordOutcome(ctx, requestID, actor, fmt.Sprintf("issue %s/%s#%d created but not recorded: %v", ref.Owner, ref.Repository, ref.Number, err), false)
		return repository.GitHubIssueRef{}, &apierror.ServiceUnavailableError{Msg: msgProductNotRecorded}
	}
	return ref, nil
}

// recordCreatedOrDefer is recordCreated for the create path: when another request already records
// the issue and it is a twin, cr is served by that twin instead.
func (s *productWorkItemService) recordCreatedOrDefer(ctx context.Context, req domain.CreateProductWorkItemRequest, kase repository.ProductWorkItemCase,
	cr repository.CreationRequest, email string, ref repository.GitHubIssueRef) (repository.GitHubIssueRef, *servedAnswer, error) {
	got, err := s.recordCreated(ctx, cr.ID, email, ref, req.CaseID)
	if err == nil {
		return got, nil, nil
	}
	if !errors.Is(err, repository.ErrIssueClaimed) {
		return repository.GitHubIssueRef{}, nil, err
	}
	if t, terr := s.twinHolding(ctx, cr, ref); terr == nil && t != nil {
		ans, aerr := s.serveHeldByTwin(ctx, req, kase, cr, email, *t)
		return repository.GitHubIssueRef{}, ans, aerr
	}
	s.recordOutcome(ctx, cr.ID, email, fmt.Sprintf("issue %s/%s#%d is already recorded by another request", ref.Owner, ref.Repository, ref.Number), false)
	return repository.GitHubIssueRef{}, nil, &apierror.ServiceUnavailableError{Msg: msgProductNotRecorded}
}

// ownsRow reports whether this attempt owns the row's history: it inserted it
// or claimed it after a definite failure. Only then can "GitHub certainly
// created nothing" be recorded (FAILED). A row inherited as PENDING may stand
// for an earlier attempt that created an issue, so a refusal now must leave it
// PENDING with a note, for a later retry's earlier-issue search.
func ownsRow(cr repository.CreationRequest) bool { return cr.Inserted || cr.RetryOfFailed }

// abandonCreation marks a request FAILED for good and drops its snapshot.
func (s *productWorkItemService) abandonCreation(ctx context.Context, requestID, actor, note string) {
	dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), productRecordTimeout)
	defer cancel()
	if err := s.repo.AbandonCreation(dbCtx, requestID, actor, note); err != nil {
		slog.ErrorContext(ctx, "product work item: abandoning the creation request failed", "requestId", requestID, "err", err)
	}
}

func (s *productWorkItemService) recordOutcome(ctx context.Context, requestID, actor, note string, definite bool) {
	dbCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), productRecordTimeout)
	defer cancel()
	if err := s.repo.RecordOutcome(dbCtx, requestID, actor, note, definite); err != nil {
		slog.ErrorContext(ctx, "product work item: recording the outcome failed", "requestId", requestID, "err", err)
	}
}

// upstreamFailure maps an engineering entity failure to the caller-safe answer:
// a 502 with a generic message, whatever the upstream said.
func upstreamFailure(err error) error {
	if errors.Is(err, context.Canceled) {
		return err
	}
	return &UpstreamFailureError{Status: http.StatusBadGateway, Msg: msgProductUpstream}
}

// adoptionResult is the outcome of the earlier-issue search.
type adoptionResult struct {
	// Issue is a matching issue nobody holds: the one to adopt.
	Issue *engineeringentity.IssueDetail
	// HeldByTwin is the twin of the request that already records a matching issue.
	HeldByTwin *repository.CreationRequest
	// Truncated is true when the search stopped at adoptionMaxPages with a full last page: it did
	// not see every issue, so an empty result is not "no issue exists".
	Truncated bool
}

// findEarlierIssue looks, among the repository's Origin/CS issues updated since a minute before
// the earliest of the request and its twins was made, for the issue an earlier attempt created:
// the same title, and the footer's exact "WSO2 case id" and "Opened by" lines. An issue recorded
// against another request is never adopted; one recorded by a twin is reported as HeldByTwin.
// The window starts at the earliest twin, never a later row's time: the issue may be the earlier
// row's.
func (s *productWorkItemService) findEarlierIssue(ctx context.Context, owner, repoName string, cr repository.CreationRequest, title, caseInternalID, email string,
	twins []repository.CreationRequest) (adoptionResult, error) {
	earliest := cr.CreatedOn
	for _, t := range twins {
		if t.CreatedOn.Before(earliest) {
			earliest = t.CreatedOn
		}
	}
	since := earliest.Add(-time.Minute).UTC().Format(time.RFC3339)
	wantCase := footerLine("WSO2 case id", caseInternalID)
	wantBy := footerLine("Opened by", email)
	var res adoptionResult
	lastLen := 0
	for page := 1; page <= adoptionMaxPages; page++ {
		issues, err := s.eng.ListIssueDetails(ctx, owner, owner, repoName, engineeringentity.ListIssueDetailsQuery{
			State: "all", Labels: []string{originLabel}, Since: since, PerPage: adoptionPageSize, Page: page,
		})
		if err != nil {
			return adoptionResult{}, err
		}
		if len(issues) == 0 {
			break
		}
		lastLen = len(issues)
		for i := range issues {
			d := issues[i]
			if strings.TrimSpace(d.Title) != title || d.Body == nil || !bodyHasLines(*d.Body, wantCase, wantBy) {
				continue
			}
			claims, err := s.repo.IssueClaims(ctx, owner, repoName, d.Number)
			if err != nil {
				return adoptionResult{}, err
			}
			if len(claims.Requests) == 0 && !claims.Linked {
				res.Issue = &d
				return res, nil
			}
			if t := pickTwin(cr, claims.Requests); t != nil && (res.HeldByTwin == nil || (res.HeldByTwin.Status != repository.CreationStatusCompleted && t.Status == repository.CreationStatusCompleted)) {
				res.HeldByTwin = t
			}
		}
		if page == adoptionMaxPages && lastLen >= adoptionPageSize {
			res.Truncated = true
		}
	}
	return res, nil
}

// bodyHasLines reports whether every wanted line appears in body as a whole line.
func bodyHasLines(body string, want ...string) bool {
	have := map[string]bool{}
	for _, l := range strings.Split(body, "\n") {
		have[strings.TrimRight(l, "\r")] = true
	}
	for _, w := range want {
		if !have[w] {
			return false
		}
	}
	return true
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
