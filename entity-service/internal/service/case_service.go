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

// Package service is declared in interfaces.go.
package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/validate"
)

type caseService struct {
	// productDiscussionSearch: a search may filter on type product_discussion
	// (WithProductDiscussionSearch, set when git internals is served).
	productDiscussionSearch bool
	// csmPortalClientID is CSM_PORTAL_BACKEND_CLIENT_ID: the one caller that may
	// ask for deleted attachments in a list (SearchAttachmentsRequest.DeletedOnly).
	csmPortalClientID string
	repo              repository.CaseRepository
	userRepo          repository.UserRepository
	// projectContactRepo backs updateCaseWatchList's project-membership
	// validation (see that method's own doc comment) — never nil for a
	// Postgres-backed caseService (routes.go always constructs and passes
	// one), unlike publisher/snWriteback/snMirror below, which genuinely
	// are optional.
	projectContactRepo repository.ProjectContactRepository
	// publisher is nil when Event Hub is not configured — see
	// snCaseService.publisher's own doc comment for the same convention.
	publisher EventPublisherService
	access    AccessService
	// snWriteback/snMirror back CreateCase, UpdateCase, and CreateCaseComment's
	// ServiceNow-facing paths under DATA_SOURCE=postgres-servicenow-dual-write —
	// both nil in every other mode. Set only via NewCaseServiceWithSNWriteback
	// (see that constructor's own doc comment for why not here). snMirror
	// serves three distinct purposes, all documented at their own call sites:
	//   - UpdateCase dispatches a best-effort, asynchronous State/Severity/
	//     WorkState mirror write onto it via snWriteback, through the
	//     snFieldPatcher interface below (patchCaseFields, a bare PATCH with
	//     none of UpdateCase's own read/no-op-detection/event-publish side
	//     effects).
	//   - CreateCaseComment dispatches a best-effort, asynchronous comment
	//     mirror write onto it via snWriteback, through the snCommentMirror
	//     interface below (CreateBareCaseComment, a bare POST with none of
	//     CreateCaseComment's own state-transition/event side effects).
	//   - CreateCase calls it directly, synchronously, BEFORE writing to
	//     Postgres at all — see CreateCase's own doc comment for why create
	//     is SN-first while update/comment are Postgres-first.
	snWriteback *SNWritebackDispatcher
	snMirror    CaseService
	// slaEngine registers CSM-native SLA clocks for createCaseSNFirst's own
	// dual-write path — see registerCaseSLAClocksEvent's own doc comment for
	// why this must run here (after this service's own Postgres insert)
	// rather than inside snMirror's automatic registration. nil in every
	// other mode (plain caseService never creates a case of its own that
	// needs this — see NewCaseService).
	slaEngine SLAEngineService
	// csEngineerRole is config.Config.CSEngineerRole (CS_ENGINEER_ROLE) --
	// the same role name snCaseService's own csEngineerRole field uses,
	// shared rather than duplicated: "CS engineer" and "support engineer"
	// are the same real-world role, just checked here via a different
	// lookup (see completeResponseSLAOnComment's own doc comment). ""
	// (unconfigured) means this can never be confirmed, so that hook skips
	// entirely rather than guessing.
	csEngineerRole string
	// referenceDataRepo/deployedProductRepo back CreateCase's own project-type
	// product-category allow-list enforcement
	// (validateDeployedProductCategoryForType) -- both nil unless wired via
	// WithProductCategoryEnforcement, same optional-dependency posture as
	// publisher/snMirror above. Wired only for the plain-Postgres and
	// dual-write data sources (routes.go); DATA_SOURCE=servicenow has no
	// route to either, by explicit product decision -- see
	// WithProductCategoryEnforcement's own doc comment.
	referenceDataRepo   repository.ReferenceDataRepository
	deployedProductRepo repository.DeployedProductRepository
	// srNotices runs the service-request automation and publishes the sr.*
	// events (see SRNoticeService). nil unless wired via WithSRNotices.
	srNotices srNotifier
	// srCatalog derives a service request's subject and description from its
	// catalog answers when the caller sent none (fillServiceRequestText). nil
	// unless wired via WithServiceRequestCatalog.
	srCatalog srCatalogReader
	// typeTransfer backs UpdateCase's type transfer (see transferCaseType). nil
	// unless wired via WithCaseTypeTransfer, in which case a request carrying a
	// type is refused as it was before the transfer existed.
	typeTransfer repository.CaseTypeTransferRepository
	// slaSearchDelegate, when set, is a ServiceNow-backed CaseService
	// SearchCases forwards an entire search to -- instead of running its own
	// Postgres sla_live-backed query -- whenever the request carries an
	// SLA-shaped filter (taskSLABusinessElapsedPercent/slaBreached) and the
	// caller is internal. Wired via WithSLASearchDelegate only when
	// config.SLADataSource is servicenow; unset otherwise, in which case
	// SearchCases behaves exactly as before this field existed. Deliberately
	// a separate field from snMirror above, not a reuse of it: snMirror
	// carries dual-write's write-mirroring semantics (nil publisher/slaEngine
	// to avoid side effects, asynchronous PATCH/comment mirroring) that must
	// not apply here, and this is wanted under plain DATA_SOURCE=postgres too,
	// where snMirror is never set at all.
	slaSearchDelegate slaDelegate[CaseService]
	// volumeTrendCache backs CaseVolumeTrend's per-day caching (see that
	// method's own doc comment) -- wired via WithCaseVolumeTrendCache,
	// which routes.go always calls with either a Redis-backed or an
	// in-memory cache (see CaseVolumeTrendCache's own doc comment), so this
	// is nil only for a *caseService built directly by a test. Checked for
	// nil before use anyway, same posture as every other optional
	// dependency on this struct.
	volumeTrendCache CaseVolumeTrendCache

	// imageLinker attaches the comment images a new comment shows (nil: none).
	imageLinker InlineImageLinker
}

// srNotifier is what caseService needs from SRNoticeService; an interface so
// tests can observe the calls.
type srNotifier interface {
	OnCreated(ctx context.Context, caseID string)
	OnComment(ctx context.Context, caseID, commentID string, commentType domain.CommentType, content, authorEmail, authorName string, createdOn time.Time)
}

// WithSRNotices attaches the service-request automation to an
// already-constructed CaseService, the same post-construction wiring as
// WithCSEngineerRole and for the same reason. A no-op if svc is not a
// *caseService or n is nil.
func WithSRNotices(svc CaseService, n *SRNoticeService) CaseService {
	if cs, ok := svc.(*caseService); ok && n != nil {
		cs.srNotices = n
	}
	return svc
}

// setSLADelegate implements slaDelegateAcceptor[CaseService]; see
// WithSLASearchDelegate (sla_filters.go) and slaSearchDelegate above for the
// routing contract. There is no narrower ServiceNow endpoint that answers
// "which case ids match this SLA condition alone" (only the full case-search
// endpoint already forwards taskSLAFilter/slaBreached to ServiceNow's own
// CaseUtils), so the whole search is delegated wholesale rather than merging
// partial result sets; the delegate's own SearchCases already converts every
// id back to the same UUID shape the Postgres path returns.
func (s *caseService) setSLADelegate(delegate CaseService) {
	s.slaSearchDelegate = slaDelegate[CaseService]{backend: delegate, set: delegate != nil}
}

// WithProductCategoryEnforcement attaches the optional project-type
// category-allow-list check CreateCase applies at creation time (see
// validateDeployedProductCategoryForType) to an already-constructed
// CaseService. A separate wiring step rather than extending
// NewCaseService/NewCaseServiceWithSNWriteback's own signatures -- those
// constructors' doc comments already establish the precedent this follows:
// every existing call site (every test, every other DataSource branch in
// routes.go) keeps working completely unchanged, since this capability is
// optional and nil-safe to omit. A no-op (returns svc unchanged) if svc is
// not a *caseService -- defensive; every real construction path is.
func WithProductCategoryEnforcement(svc CaseService, referenceDataRepo repository.ReferenceDataRepository, deployedProductRepo repository.DeployedProductRepository) CaseService {
	if cs, ok := svc.(*caseService); ok {
		cs.referenceDataRepo = referenceDataRepo
		cs.deployedProductRepo = deployedProductRepo
	}
	return svc
}

// WithCSEngineerRole attaches CS_ENGINEER_ROLE to an already-constructed
// CaseService built via the plain NewCaseService (which has no
// csEngineerRole parameter at all -- unlike NewCaseServiceWithSNWriteback,
// which already takes one). Without this, isSupportEngineerAuthor always
// returns false on that path, so a comment's author can never be confirmed
// as a support engineer: the response-SLA early-completion signal and
// events.CommentAddedPayload.IsSupportEngineerResponse both silently stay
// unset for every plain DATA_SOURCE=postgres deployment. Same post-
// construction wiring shape as WithProductCategoryEnforcement, for the same
// reason -- NewCaseService already has 60+ call sites (every test, every
// other DataSource branch in routes.go), and a signature change would touch
// all of them for a capability that's optional and nil-safe to omit.
func WithCSEngineerRole(svc CaseService, csEngineerRole string) CaseService {
	if cs, ok := svc.(*caseService); ok {
		cs.csEngineerRole = csEngineerRole
	}
	return svc
}

// WithProductDiscussionSearch lets case search, aggregate and volume trend accept the
// product_discussion type filter; without it that value is a 400, as before git internals.
// Same post-construction wiring shape as WithCSEngineerRole; a no-op if svc is not a *caseService.
func WithProductDiscussionSearch(svc CaseService, on bool) CaseService {
	if cs, ok := svc.(*caseService); ok {
		cs.productDiscussionSearch = on
	}
	return svc
}

// WithInlineImageLinker attaches the linker that, when a comment is saved,
// attaches the comment images it shows to it. Same post-construction wiring shape
// as WithCSEngineerRole; a no-op if svc is not a *caseService or l is nil.
func WithInlineImageLinker(svc CaseService, l InlineImageLinker) CaseService {
	if cs, ok := svc.(*caseService); ok && l != nil {
		cs.imageLinker = l
	}
	return svc
}

// WithSLAEngine attaches the CSM-native SLA clock engine to an
// already-constructed CaseService built via the plain NewCaseService (which
// has no slaEngine parameter at all -- unlike NewCaseServiceWithSNWriteback,
// which already takes one). Without this, s.slaEngine is always nil on this
// path, so CreateCase never registers a case's SLA clocks and UpdateCase
// never revises them on a severity change -- a real, reported gap: a case
// created under plain DATA_SOURCE=postgres (no ServiceNow mirror at all) got
// no SLA tracking whatsoever, from creation onward, regardless of its
// severity. Same post-construction wiring shape as WithCSEngineerRole, for
// the same reason -- optional, nil-safe to omit (every slaEngine call site in
// this file already tolerates s.slaEngine == nil), and every existing
// NewCaseService call site (60+, every test, every other DataSource branch
// in routes.go) keeps working completely unchanged. slaEngine may itself be
// nil (config.CSMSLAEngineEnabled == false, or no database configured at
// all) -- that's the normal "engine turned off" case, not an error.
func WithDeletedAttachmentsForCSMPortal(svc CaseService, csmPortalClientID string) CaseService {
	if cs, ok := svc.(*caseService); ok {
		cs.csmPortalClientID = csmPortalClientID
	}
	return svc
}

// mayListDeletedAttachments is whether this search may list the deleted
// attachments (only those): the request asks AND the caller is the CSM portal
// backend, which passes the flag on only for a portal admin who asked (decided
// from the person's token roles there, the same trust the admin delete uses).
// Any other caller's request for it is ignored.
func (s *caseService) mayListDeletedAttachments(ctx context.Context, req domain.SearchAttachmentsRequest) bool {
	if !req.DeletedOnly || s.csmPortalClientID == "" {
		return false
	}
	return auth.IdentityFromContext(ctx).ClientID == s.csmPortalClientID
}

func WithSLAEngine(svc CaseService, slaEngine SLAEngineService) CaseService {
	if cs, ok := svc.(*caseService); ok {
		cs.slaEngine = slaEngine
	}
	return svc
}

// WithCaseVolumeTrendCache attaches the optional Redis-backed per-day cache
// CaseVolumeTrend reads through to an already-constructed CaseService. Same
// post-construction wiring shape as WithProductCategoryEnforcement/
// WithCSEngineerRole, for the same reason -- optional, nil-safe to omit, and
// every existing NewCaseService/NewCaseServiceWithSNWriteback call site keeps
// working unchanged. A no-op if svc is not a *caseService or cache is nil.
func WithCaseVolumeTrendCache(svc CaseService, cache CaseVolumeTrendCache) CaseService {
	if cs, ok := svc.(*caseService); ok && cache != nil {
		cs.volumeTrendCache = cache
	}
	return svc
}

// caseResolutionFields carries the resolution data that accompanies a
// closed/solution_proposed transition to the ServiceNow mirror.
type caseResolutionFields struct {
	Code       *domain.CaseResolutionCode
	Cause      *domain.CaseCause
	CloseNotes *string
}

// snFieldPatcher is implemented by *snCaseService (see patchCaseFields's own
// doc comment). A narrow interface — rather than adding patchCaseFields to
// the full CaseService interface, which every implementer (including the
// plain, Postgres-backed caseService itself) would then have to satisfy —
// named exactly for what UpdateCase's mirror needs: a bare PATCH with none of
// snCaseService.UpdateCase's own read-before-write behavior.
//
// asSystemUser, when true, tells patchCaseFields to issue the mirror PATCH
// without forwarding the triggering request's x-user-id-token -- the same
// "no user token" shape SNGithubCases already uses so the ServiceNow
// integration service authenticates as its own M2M ServiceNow user instead
// of impersonating any particular caller (see SNGithubCases's own doc
// comment). UpdateCase sets this when it has just defaulted
// resolutionCode/cause/closeNotes for an EXTERNAL caller closing a case:
// ServiceNow's scripted API has been observed to reject those three fields
// outright when they arrive under a customer's own identity ("resolutionCode,
// cause, and closeNotes cannot be provided by this user"), even though the
// values themselves are the system-generated defaults, not anything the
// customer supplied. Forwarding the customer's identity was never load-bearing
// here -- the values aren't the customer's own input -- so the fix is to stop
// asserting that identity for this specific mirror write, not to stop sending
// the fields (which ServiceNow's own close workflow still requires).
type snFieldPatcher interface {
	patchCaseFields(ctx context.Context, caseID string, state *domain.CaseState, severity *domain.CaseSeverity, workState *domain.CaseWorkState, markFixIssued *bool, resolution *caseResolutionFields, asSystemUser bool) (domain.UpdatedCase, error)
}

// snCommentMirror is implemented by *snCaseService (see
// CreateBareCaseComment's own doc comment). A narrow interface for the same
// reason snFieldPatcher is one: CreateCaseComment's mirror needs a bare
// POST, not the full CommentService/CaseService surface.
type snCommentMirror interface {
	CreateBareCaseComment(ctx context.Context, caseID string, commentType domain.CommentType, content string) (domain.CaseCommentDetail, error)
}

// snWatchListPatcher is implemented by *snCaseService (see
// patchCaseWatchList's own doc comment). A narrow interface for the same
// reason snFieldPatcher is one: updateCaseWatchList's mirror needs a bare
// watch-list-only PATCH, not the full CaseService surface.
type snWatchListPatcher interface {
	patchCaseWatchList(ctx context.Context, caseID string, userIDs []string) (domain.UpdatedCase, error)
}

// snAssigneePatcher is implemented by *snCaseService (see patchCaseAssignee's
// own doc comment). A narrow interface for the same reason snFieldPatcher is
// one: updateCaseAssignee's mirror needs a bare assignee-only PATCH, not the
// full CaseService surface. assigneeEmail is nil to clear the assignee and
// non-nil to set it -- an empty string can't carry that distinction.
type snAssigneePatcher interface {
	patchCaseAssignee(ctx context.Context, caseID string, assigneeEmail *string) error
}

// snAcknowledgePatcher is implemented by *snCaseService (see
// patchCaseAcknowledge's own doc comment). A narrow interface for the same
// reason snFieldPatcher is one: acknowledgeCase's mirror needs a bare
// acknowledge-only PATCH, not the full CaseService surface.
type snAcknowledgePatcher interface {
	patchCaseAcknowledge(ctx context.Context, caseID string) error
}

// snParentPatcher is implemented by *snCaseService (see patchCaseParent's own
// doc comment). A narrow interface for the same reason snFieldPatcher is
// one: updateCaseParent's mirror needs a bare parentId-only PATCH, not the
// full CaseService surface.
type snParentPatcher interface {
	patchCaseParent(ctx context.Context, caseID, parentID string) error
}

// snFieldsBundlePatcher is implemented by *snCaseService (see
// patchCaseFieldsBundle's own doc comment). A narrow interface for the same
// reason snFieldPatcher is one: updateCaseFields' mirror needs a bare PATCH
// covering the combinable "plain field" bundle, not the full CaseService
// surface.
type snFieldsBundlePatcher interface {
	patchCaseFieldsBundle(ctx context.Context, caseID string, req domain.UpdateCaseRequest) error
}

// NewCaseService constructs a CaseService backed by the given repositories.
// publisher may be nil (see caseService.publisher's own doc comment). access
// scopes GetCaseByID/SearchCases's reads (see AccessService).
// projectContactRepo backs updateCaseWatchList's project-membership check.
func NewCaseService(repo repository.CaseRepository, userRepo repository.UserRepository, publisher EventPublisherService, access AccessService, projectContactRepo repository.ProjectContactRepository) CaseService {
	return &caseService{repo: repo, userRepo: userRepo, publisher: publisher, access: access, projectContactRepo: projectContactRepo}
}

// NewCaseServiceWithSNWriteback is NewCaseService plus the wiring
// DATA_SOURCE=postgres-servicenow-dual-write needs for its case pilot (see
// config.DataSourcePostgresServiceNowDualWrite): UpdateCase's best-effort,
// asynchronous ServiceNow mirror write (WorkState only — see UpdateCase's
// own doc comment for why), and CreateCase's synchronous, SN-first creation
// (see CreateCase's own doc comment). A separate constructor rather than
// extending NewCaseService's own signature: every other call site (every
// existing test, plus every other DataSource branch in routes.go) keeps
// working completely unchanged.
//
// mirror is the ServiceNow-backed CaseService (from NewServiceNowCaseService)
// whose CreateCase/UpdateCase perform the real ServiceNow POST/PATCH. It is
// never made the active CaseService here — reads always stay on Postgres in
// this mode.
func NewCaseServiceWithSNWriteback(repo repository.CaseRepository, userRepo repository.UserRepository, publisher EventPublisherService, access AccessService, projectContactRepo repository.ProjectContactRepository, dispatcher *SNWritebackDispatcher, mirror CaseService, slaEngine SLAEngineService, csEngineerRole string) CaseService {
	return &caseService{
		repo: repo, userRepo: userRepo, publisher: publisher, access: access,
		projectContactRepo: projectContactRepo,
		snWriteback:        dispatcher,
		snMirror:           mirror,
		slaEngine:          slaEngine,
		csEngineerRole:     csEngineerRole,
	}
}

var validCaseSortField = map[domain.CaseSortField]bool{
	domain.CaseSortFieldCreatedOn: true,
	domain.CaseSortFieldUpdatedOn: true,
	domain.CaseSortFieldSeverity:  true,
	domain.CaseSortFieldState:     true,
	domain.CaseSortFieldAssignee:  true,
}

var validCaseType = map[string]bool{
	"case":                     true,
	"service_request":          true,
	"security_report_analysis": true,
	"announcement":             true,
	"engagement":               true,
}

// validCaseSearchType is the type filter allow-list of case search, aggregate and
// volume trend: every validCaseType plus product_discussion, which is a work item
// a search may list but not a type a case can be created as or transferred to.
var validCaseSearchType = func() map[string]bool {
	m := map[string]bool{"product_discussion": true}
	for t := range validCaseType {
		m[t] = true
	}
	return m
}()

// caseTypeAliases maps caller-supplied case type values this API does not
// consider canonical to the value it actually recognises. "default_case" is
// the real, currently-in-production customer-portal frontend's value for
// this type (it's ServiceNow's own raw caseType wire value, which the
// frontend was built directly against before this service's Postgres-backed
// "case" enum existed — see migrations/000008_create_cases.up.sql's
// case_type_enum) and must keep working indefinitely, not just during a
// migration window. Applying this alias is the FIRST thing that happens to
// any caller-supplied case type value, before validCaseType or any
// data-source-specific mapping (snCaseTypeMap, the Postgres repo's enum
// cast) ever sees it, so every downstream consumer only ever has to know
// about the canonical value "case".
var caseTypeAliases = map[string]string{
	"default_case": "case",
}

// normalizeCaseType resolves a caller-supplied case type value to its
// canonical form via caseTypeAliases, or returns it unchanged if it isn't an
// alias (including if it's already canonical, or altogether invalid --
// validCaseType is what rejects the latter).
func normalizeCaseType(t string) string {
	if canonical, ok := caseTypeAliases[t]; ok {
		return canonical
	}
	return t
}

var validEngagementType = map[domain.EngagementType]bool{
	domain.EngagementTypeMigration:             true,
	domain.EngagementTypeConsultancy:           true,
	domain.EngagementTypeNewFeatureImprovement: true,
	domain.EngagementTypeFollowUp:              true,
	domain.EngagementTypeOnboarding:            true,
}

var validEngagementPaymentType = map[domain.EngagementPaymentType]bool{
	domain.EngagementPaymentTypePaid: true,
	domain.EngagementPaymentTypeFOC:  true,
}

var validCaseSortOrder = map[domain.CaseSortOrder]bool{
	domain.CaseSortOrderAsc:  true,
	domain.CaseSortOrderDesc: true,
}

var validCaseState = map[domain.CaseState]bool{
	domain.CaseStateOpen:             true,
	domain.CaseStateWorkInProgress:   true,
	domain.CaseStateWaitingOnWSO2:    true,
	domain.CaseStateAwaitingInfo:     true,
	domain.CaseStateReopened:         true,
	domain.CaseStateSolutionProposed: true,
	domain.CaseStateClosed:           true,
}

var validCaseSeverity = map[domain.CaseSeverity]bool{
	domain.CaseSeverityCatastrophic: true,
	domain.CaseSeverityCritical:     true,
	domain.CaseSeverityHigh:         true,
	domain.CaseSeverityMedium:       true,
	domain.CaseSeverityLow:          true,
}

// validCaseAggregateField is the allow-list for AggregateCasesRequest.GroupBy,
// matching openapi.yaml's AggregateCasesRequest.groupBy enum exactly.
var validCaseAggregateField = map[string]bool{
	"account":  true,
	"state":    true,
	"severity": true,
	"type":     true,
	"product":  true,
	// productVersion: only with a product filter naming one product.
	"productVersion": true,
	"project":        true,
	"region":         true,
}

var validCaseIssueType = map[domain.CaseIssueType]bool{
	domain.CaseIssueTypeError:                  true,
	domain.CaseIssueTypePartialOutage:          true,
	domain.CaseIssueTypePerformanceDegradation: true,
	domain.CaseIssueTypeQuestion:               true,
	domain.CaseIssueTypeSecurityOrCompliance:   true,
	domain.CaseIssueTypeTotalOutage:            true,
}

// validCaseCause guards UpdateCase's Cause field the same way
// validCaseIssueType/validCaseSeverity guard theirs -- domain.CaseCause's own
// values already match "case".cause's case_cause_enum labels by identity
// (unlike CaseResolutionCode, which needs caseResolutionCodeToEnum's actual
// translation table in the repository package), so this is a plain
// existence check catching a typo/garbage value before it ever reaches SQL.
var validCaseCause = map[domain.CaseCause]bool{
	domain.CaseCauseSolutionArchitecture:          true,
	domain.CaseCauseDeploymentArchitecture:        true,
	domain.CaseCauseUserErrorConfiguration:        true,
	domain.CaseCauseUserErrorProductConcept:       true,
	domain.CaseCauseUserErrorRuntime:              true,
	domain.CaseCauseUserErrorRecommendation:       true,
	domain.CaseCauseCustomizationLimitation:       true,
	domain.CaseCauseCustomizationBug:              true,
	domain.CaseCauseDocumentationGap:              true,
	domain.CaseCauseDocumentationError:            true,
	domain.CaseCauseProductLimitation:             true,
	domain.CaseCauseProductBug:                    true,
	domain.CaseCauseProductRegression:             true,
	domain.CaseCauseProductMigration:              true,
	domain.CaseCauseInfrastructureDatabase:        true,
	domain.CaseCauseInfrastructureOS:              true,
	domain.CaseCauseInfrastructureNetwork:         true,
	domain.CaseCauseInfrastructureJDK:             true,
	domain.CaseCauseInfrastructureLDAP:            true,
	domain.CaseCauseInfrastructureLoadBalancer:    true,
	domain.CaseCauseInfrastructureIAAS:            true,
	domain.CaseCauseInfrastructureExternalProduct: true,
	domain.CaseCauseInfrastructureProxy:           true,
	domain.CaseCauseInfrastructureOther:           true,
	domain.CaseCauseUnknown:                       true,
	domain.CaseCauseUserMistake:                   true,
}

var validCaseWorkState = map[domain.CaseWorkState]bool{
	domain.CaseWorkStateOngoing: true,
	domain.CaseWorkStatePaused:  true,
}

// validateCreateCaseRequest validates fields common to all CreateCase data
// sources. Normalizes req.Type via normalizeCaseType FIRST (req is a
// pointer specifically so this mutation is visible to the caller's own
// switch on req.Type and its SN/repo payload-building afterwards) — every
// other check in this function, and everything downstream, only ever sees
// the canonical value.
// UUID format of ID fields is not checked here — postgres IDs are UUIDs but
// ServiceNow IDs are opaque hex strings; callers add format checks as needed.
func validateCreateCaseRequest(req *domain.CreateCaseRequest) error {
	req.Type = normalizeCaseType(req.Type)
	if req.Type == "" {
		return &apierror.ValidationError{Msg: "type is required"}
	}
	if !validCaseType[req.Type] {
		return &apierror.ValidationError{Msg: "type contains invalid value: " + req.Type}
	}
	if req.ProjectID == "" {
		return &apierror.ValidationError{Msg: "projectId is required"}
	}
	// Optional on every type; validated here (not just snCaseService's own
	// CreateCase, which already did this for its ServiceNow payload) so a
	// malformed value is a clean 400 on the Postgres path too, rather than
	// a raw "invalid input syntax for type uuid" surfacing from the INSERT.
	if req.ConversationID != "" {
		if err := validateUUIDs("conversationId", []string{req.ConversationID}); err != nil {
			return err
		}
	}
	// Same posture as conversationId: a malformed relatedCaseId must be a 400
	// before either create path writes anything. The id itself is stored on
	// "case".related_case_id (type "case" only) so the new case's Overview
	// can show the case it was created from.
	if req.RelatedCaseID != "" {
		if err := validateUUIDs("relatedCaseId", []string{req.RelatedCaseID}); err != nil {
			return err
		}
	}
	// Announcements have no deployment/deployed-product concept: these fields
	// are deliberately omitted at the ServiceNow layer, not just optional.
	if req.Type != "announcement" {
		if req.DeploymentID == "" {
			return &apierror.ValidationError{Msg: "deploymentId is required"}
		}
		if req.DeployedProductID == "" {
			return &apierror.ValidationError{Msg: "deployedProductId is required"}
		}
	}

	switch req.Type {
	case "case":
		if req.Subject == "" {
			return &apierror.ValidationError{Msg: "subject is required"}
		}
		if req.Description == "" {
			return &apierror.ValidationError{Msg: "description is required"}
		}
		if !validCaseSeverity[req.Severity] {
			return &apierror.ValidationError{Msg: "severity contains invalid value: " + string(req.Severity)}
		}
		if !validCaseIssueType[req.IssueType] {
			return &apierror.ValidationError{Msg: "issueType contains invalid value: " + string(req.IssueType)}
		}
	case "service_request":
		if req.CatalogID == "" {
			return &apierror.ValidationError{Msg: "catalogId is required for service_request"}
		}
		if req.CatalogItemID == "" {
			return &apierror.ValidationError{Msg: "catalogItemId is required for service_request"}
		}
		if len(req.Variables) == 0 {
			return &apierror.ValidationError{Msg: "variables are required for service_request"}
		}
	case "security_report_analysis":
		if req.Subject == "" {
			return &apierror.ValidationError{Msg: "subject is required for security_report_analysis"}
		}
		if req.Description == "" {
			return &apierror.ValidationError{Msg: "description is required for security_report_analysis"}
		}
	case "engagement":
		if req.Subject == "" {
			return &apierror.ValidationError{Msg: "subject is required for engagement"}
		}
		if req.Description == "" {
			return &apierror.ValidationError{Msg: "description is required for engagement"}
		}
		if !validEngagementType[req.EngagementType] {
			return &apierror.ValidationError{Msg: "engagementType contains invalid value: " + string(req.EngagementType)}
		}
		if !validEngagementPaymentType[req.EngagementPaymentType] {
			return &apierror.ValidationError{Msg: "engagementPaymentType contains invalid value: " + string(req.EngagementPaymentType)}
		}
	case "announcement":
		if req.Subject == "" {
			return &apierror.ValidationError{Msg: "subject is required for announcement"}
		}
		if req.Description == "" {
			return &apierror.ValidationError{Msg: "description is required for announcement"}
		}
	}

	return nil
}

// validateDeployedProductCategoryForType enforces a project type's own
// Default Case/SR Creation Product Category allow-list
// (project_type.default_case_product_categories for req.Type == "case",
// project_type.sr_product_categories for "service_request" -- migration
// 0130_project_type_feature_entitlement.sql,
// ReferenceDataRepository.GetProjectByID) at CreateCase time. Closes a real
// gap: these allow-lists were previously only advisory, surfaced read-only
// via GET /projects/{id}/features for the frontend's own product dropdown
// to filter against (see SearchDeployedProducts' fail-open ProductCategories
// handling) -- nothing ever stopped a caller from creating a case/SR against
// a deployed product whose category didn't match the project type's
// configured requirement at all.
//
// Only "case"/"service_request" are restricted (the two types the matrix
// actually names); every other type is unaffected. A project type with no
// allow-list configured for the request's own type ("N/A" in the matrix --
// an empty/nil slice) is unrestricted, exactly as before this check
// existed, as is a project with no project_type linked at all.
//
// A deployed product with NO category set (the majority of real rows
// today) FAILS this check once a project type restricts the request's
// type -- fail-closed, by deliberate product decision: the whole point of
// this gate is to make categorizing a deployed product matter, and the CSM
// Portal's own Create/Edit Deployed Product dialogs are what let staff set
// one. This is a stricter posture than SearchDeployedProducts' own
// fail-open NULL-category read-side filter, and deliberately so -- that
// filter exists to avoid hiding products from a list; this exists to
// enforce a real creation-time requirement.
//
// Nil-safe: a caseService with neither referenceDataRepo nor
// deployedProductRepo wired (see WithProductCategoryEnforcement) skips this
// entirely, the same posture as every other optional dependency on this
// struct (publisher, snMirror, ...) -- including on
// DATA_SOURCE=servicenow, which has no route to either Postgres-only
// repository at all.
func (s *caseService) validateDeployedProductCategoryForType(ctx context.Context, req domain.CreateCaseRequest) error {
	if s.referenceDataRepo == nil || s.deployedProductRepo == nil {
		return nil
	}
	if req.Type != "case" && req.Type != "service_request" {
		return nil
	}

	found, projectType, err := s.referenceDataRepo.GetProjectByID(ctx, req.ProjectID)
	if err != nil {
		return err
	}
	if !found || projectType == nil {
		return nil
	}

	allowed := projectType.DefaultCaseProductCategories
	fieldLabel := "case"
	if req.Type == "service_request" {
		allowed = projectType.SrProductCategories
		fieldLabel = "service request"
	}
	if len(allowed) == 0 {
		return nil
	}
	allowedLower := lowercaseAll(allowed)

	category, err := s.deployedProductRepo.GetDeployedProductCategory(ctx, req.DeployedProductID)
	if err != nil {
		return err
	}
	if category != nil {
		for _, a := range allowedLower {
			if a == *category {
				return nil
			}
		}
	}
	return &apierror.ValidationError{Msg: fmt.Sprintf(
		"deployedProductId must reference a product categorized as one of [%s] for %s creation under this project's type",
		strings.Join(allowedLower, ", "), fieldLabel,
	)}
}

// CreateCase implements CaseService.
//
// Under DATA_SOURCE=postgres-servicenow-dual-write (snMirror != nil), this
// delegates to createCaseSNFirst instead of writing to Postgres directly —
// see that method's own doc comment for why CREATE is ServiceNow-first and
// synchronous, unlike UpdateCase's Postgres-first/async WorkState mirror.
func (s *caseService) CreateCase(ctx context.Context, req domain.CreateCaseRequest) (domain.CreateCaseResponse, error) {
	if err := validateCreateCaseRequest(&req); err != nil {
		return domain.CreateCaseResponse{}, err
	}
	// announcement/service_request/engagement/security_report_analysis used to
	// exist only on the SN-first path (s.snMirror != nil): case_repo's direct
	// Postgres insert only knew how to write a "CASE" work_item row. CaseRepository.CreateCase
	// now has a dedicated query per type (case_repo.go's createCaseTx dispatch), so all five
	// are supported on both the plain-Postgres and dual-write paths alike.
	switch req.Type {
	case "case", "announcement", "service_request", "engagement", "security_report_analysis":
		// supported unconditionally, on every data source
	default:
		return domain.CreateCaseResponse{}, &apierror.ValidationError{Msg: "only type \"case\", \"announcement\", \"service_request\", \"engagement\", or \"security_report_analysis\" is supported for the Postgres data source"}
	}
	if err := validateUUIDs("projectId", []string{req.ProjectID}); err != nil {
		return domain.CreateCaseResponse{}, err
	}
	// Announcements have no deployment/deployed-product concept (same
	// reasoning as validateCreateCaseRequest's own conditional) -- req.DeploymentID/
	// req.DeployedProductID are "" for an announcement, which validateUUIDs
	// would otherwise reject as an invalid UUID. None of the other four types
	// supported here (case/service_request/engagement/security_report_analysis)
	// omit deployment/deployed-product.
	if req.Type != "announcement" {
		if err := validateUUIDs("deploymentId", []string{req.DeploymentID}); err != nil {
			return domain.CreateCaseResponse{}, err
		}
		if err := validateUUIDs("deployedProductId", []string{req.DeployedProductID}); err != nil {
			return domain.CreateCaseResponse{}, err
		}
	}
	if err := s.validateDeployedProductCategoryForType(ctx, req); err != nil {
		return domain.CreateCaseResponse{}, err
	}
	// Before both create paths: derive subject and description for a service
	// request if not already provided, and forward both onto ServiceNow and
	// Postgres.
	s.fillServiceRequestText(ctx, &req)

	// The description's inline images were uploaded as drafts before this record
	// existed. Checked BEFORE anything is created, so a bad request leaves nothing
	// half-created. Nothing runs for a description with no image in it.
	descImageEmail := ""
	if descriptionImagesApply(ctx, req) {
		var err error
		descImageEmail, err = validateDescriptionImages(ctx, s.imageLinker, req.ProjectID, req.Description)
		if err != nil {
			return domain.CreateCaseResponse{}, err
		}
	}

	// The files uploaded before this record (a security report's report) are checked
	// the same way, and a security report must have one.
	var linker any
	if s.imageLinker != nil {
		linker = s.imageLinker
	}
	reportEmail, err := validateReportDrafts(ctx, linker, req)
	if err != nil {
		return domain.CreateCaseResponse{}, err
	}

	if s.snMirror != nil {
		resp, err := s.createCaseSNFirst(ctx, req)
		if err == nil {
			linkDescriptionImages(ctx, s.imageLinker, resp.Case.ID, req.ProjectID, descImageEmail, req.Description)
			linkReportDrafts(ctx, linker, resp.Case.ID, req, reportEmail)
		}
		return resp, err
	}

	// The pure-Postgres path below (no ServiceNow mirror at all) now writes
	// every one of the five case-like types -- CaseRepository.CreateCase
	// dispatches on req.Type to its own query per type (case_repo.go), so
	// there is no longer a narrower type restriction here than the one
	// already enforced above.

	if req.CreatedBy == "" {
		token := middleware.UserIDTokenFromContext(ctx)
		if token == "" {
			return domain.CreateCaseResponse{}, &apierror.UnauthorizedError{Msg: "x-user-id-token header is required"}
		}
		email, err := emailFromJWT(token)
		if err != nil {
			return domain.CreateCaseResponse{}, &apierror.ValidationError{Msg: "x-user-id-token: " + err.Error()}
		}
		user, err := s.userRepo.GetUserByEmail(ctx, email)
		if err != nil {
			return domain.CreateCaseResponse{}, err
		}
		req.CreatedBy = user.ID
	}
	// Same watcher eligibility check as createCaseSNFirst, before anything is
	// written. (It re-reads the caller via resolveActor; that is one extra
	// lookup, and only when a watch list was actually submitted.)
	watcherIDs, err := s.validateCreateWatchList(ctx, &req)
	if err != nil {
		return domain.CreateCaseResponse{}, err
	}
	// The repository links the report files inside the create transaction (as the
	// uploader they were checked against), so a file taken by another create in between
	// fails this one instead of leaving a case without it.
	req.ReportDraftOwnerEmail = reportEmail
	c, err := s.repo.CreateCase(ctx, req)
	if err != nil {
		return domain.CreateCaseResponse{}, err
	}
	linkDescriptionImages(ctx, s.imageLinker, c.ID, req.ProjectID, descImageEmail, req.Description)
	s.addDescriptionAsFirstComment(ctx, c, req)
	// SLA-clock registration is scoped to slaClockEligibleCreateTypes -- the
	// same restriction snCaseService.CreateCase applies (see its own
	// comment and that var's own doc comment for which types are covered
	// and why). Best-effort and nil-safe: s.slaEngine is nil
	// when WithSLAEngine was never wired in (e.g. CSM_SLA_ENGINE_ENABLED=
	// false, or no database configured at all), and a missing/failed clock
	// registration must never fail case creation, which has already
	// succeeded by this point. req.Severity/req.ProjectID are used directly
	// rather than a GetCaseByID re-fetch (unlike snCaseService's own
	// registerCaseSLAClocksEvent, which needs one because ServiceNow's
	// create response doesn't echo these back) -- this is a native Postgres
	// insert, so the request just written already carries both. A real,
	// reported gap this closes: a case created under plain
	// DATA_SOURCE=postgres (no ServiceNow mirror at all) got no SLA
	// tracking whatsoever from creation onward, regardless of severity,
	// until/unless its severity happened to change later (which calls
	// ReviseCaseClocks, registering clocks as a side effect).
	if s.slaEngine != nil && slaClockEligibleCreateTypes[req.Type] {
		s.slaEngine.RegisterCaseClocks(ctx, c.ID, &req.Severity, req.ProjectID)
	}
	if len(watcherIDs) > 0 {
		// updated_by on the watcher write is the caller's email, taken from
		// the token validateCreateWatchList already accepted.
		callerEmail, _ := emailFromJWT(middleware.UserIDTokenFromContext(ctx))
		s.addRequestedWatchers(ctx, c.ID, callerEmail, watcherIDs)
	}
	s.subscribeCreatorToWatchList(ctx, c.ID, c.CreatedBy)
	// Publish case.created here too -- previously only createCaseSNFirst
	// (the SN-mirror path, reached when s.snMirror != nil) did this, so a
	// deployment with no ServiceNow mirror at all never published
	// case.created, regardless of how Event Hub was configured. Watchers are
	// persisted first (immediately above) for the same reason
	// createCaseSNFirst orders it this way: publishCaseCreatedEvent's own
	// GetCaseByID re-fetch needs them already written to resolve Recipients.
	publishCaseCreatedEvent(ctx, s.publisher, s.GetCaseByID, s.ProjectContactEmailsByRole, s.AccountDefaultWatcherEmails, s.AccountSRETeam, req, c.ID)
	// Plain Postgres only: under dual-write the SR is created in ServiceNow
	// first, where its own flow still assigns, acknowledges and announces it.
	if req.Type == "service_request" && s.srNotices != nil {
		s.srNotices.OnCreated(ctx, c.ID)
	}
	state := ""
	if c.State != nil {
		state = string(*c.State)
	}
	return domain.CreateCaseResponse{
		Message: "Case created successfully.",
		Case: domain.CreateCaseDetails{
			ID:         c.ID,
			InternalID: c.InternalID,
			Number:     c.Number,
			CreatedBy:  c.CreatedBy,
			CreatedOn:  c.CreatedOn,
			State:      state,
		},
	}, nil
}

// createCaseSNFirst implements CreateCase's DATA_SOURCE=postgres-servicenow-dual-write
// path: ServiceNow-FIRST and SYNCHRONOUS — the opposite order from
// UpdateCase's WorkState mirror (Postgres-first, ServiceNow best-effort and
// async afterward). That asymmetry is deliberate, not an inconsistency: an
// async-after-commit CREATE can leave a Postgres row with no ServiceNow
// counterpart if the background ServiceNow write then fails — a PERMANENT
// orphan, since every later comment/attachment/state-change on that case has
// no ServiceNow parent to attach to (ServiceNow is still the real backing
// store this platform proxies most writes onto). Calling ServiceNow first,
// and only writing to Postgres once that succeeds, makes that orphan
// impossible: either both systems end up with the case, or neither does. An
// UPDATE has no equivalent failure mode — the case already exists in both
// systems either way, so a failed async mirror write just leaves one field
// stale until retried, not orphaned.
//
// This call is made exactly once, with no internal retry: retrying here
// risked a worse failure than the one it absorbed. If ServiceNow's create
// actually succeeds server-side but the HTTP response back to
// entity-service is lost (timeout/network blip), a retry sends a second
// CREATE, producing a duplicate case in ServiceNow with Postgres only ever
// learning about whichever attempt's response happened to come back — an
// orphan duplicate in ServiceNow. Retry policy belongs to the caller, which
// knows whether its own request was already reattempted upstream.
//
// On success, id/number/wso2ID/createdBy come from ServiceNow's own
// response and are used AS-IS for the Postgres insert
// (CaseRepository.CreateCaseFromServiceNow) rather than generated — see
// that method's own doc comment. This is also what finally makes case
// creation possible on Postgres at all in this mode:
// CaseRepository.CreateCase's own doc comment explains why Postgres can't
// generate work_item.number/wso2_id itself (no sequence was ever added, and
// the intended format was never decided); ServiceNow being the identity
// source here sidesteps that unresolved question rather than answering it,
// which is exactly why this pilot could not have unblocked CreateCase any
// other way.
func (s *caseService) createCaseSNFirst(ctx context.Context, req domain.CreateCaseRequest) (domain.CreateCaseResponse, error) {
	// Validated before the first upstream call, so a rejected watch list
	// creates nothing anywhere. On success req.WatchList is rewritten to the
	// watchers' emails (the shape the upstream create declares, which keeps it
	// from resolving ids with the caller's own token) and watcherIDs holds
	// their user ids for the watcher rows below.
	watcherIDs, err := s.validateCreateWatchList(ctx, &req)
	if err != nil {
		return domain.CreateCaseResponse{}, err
	}
	// Resolve the related case before ServiceNow accepts the new case. A
	// lookup failure here creates nothing. A target that is not mirrored yet
	// is nil, and the Postgres insert binds NULL rather than failing after
	// ServiceNow already has the case. ServiceNow still receives RelatedCaseID.
	if req.Type == "" || req.Type == "case" {
		req.ResolvedRelatedCaseID, err = s.repo.ResolveRelatedCaseID(ctx, req.RelatedCaseID)
		if err != nil {
			return domain.CreateCaseResponse{}, err
		}
	}

	snResp, err := s.snMirror.CreateCase(ctx, req)
	if err != nil {
		// ServiceNow never accepted the case — nothing is written to
		// Postgres at all, by construction (s.repo.CreateCaseFromServiceNow
		// is simply never called on this path). No orphan gets created.
		return domain.CreateCaseResponse{}, err
	}

	// state resolves ServiceNow's raw create-response state label
	// (snResp.Case.State, e.g. "Open") to the target extension table's own
	// state enum literal, for every type on this path other than "case" --
	// see snAnnouncementStateToEnum/snServiceRequestStateToEnum/
	// snEngagementStateToEnum/snSecurityReportAnalysisStateToEnum's own doc
	// comments for why this can't just hardcode 'OPEN' the way the "case"
	// insert does. Left "" for req.Type == "case", where the repository
	// ignores it entirely (hardcodes OPEN itself, same as before this change).
	var state string
	switch req.Type {
	case "announcement":
		state, err = snAnnouncementStateToEnum(snResp.Case.State)
	case "service_request":
		state, err = snServiceRequestStateToEnum(snResp.Case.State)
	case "engagement":
		state, err = snEngagementStateToEnum(snResp.Case.State)
	case "security_report_analysis":
		state, err = snSecurityReportAnalysisStateToEnum(snResp.Case.State)
	}
	if err != nil {
		// ServiceNow already has the record at this point (same drift
		// concern CreateCaseFromServiceNow's own error path below
		// documents) -- logged loudly since nothing else records it.
		slog.ErrorContext(ctx, "sn create case: record created but its ServiceNow state could not be mapped",
			"caseId", snResp.Case.ID, "snNumber", snResp.Case.Number, "type", req.Type, "snState", snResp.Case.State, "error", err)
		return domain.CreateCaseResponse{}, err
	}

	c, err := s.repo.CreateCaseFromServiceNow(ctx, req, snResp.Case.ID, snResp.Case.Number, snResp.Case.InternalID, snResp.Case.CreatedBy, state)
	if err != nil {
		// ServiceNow already has the case at this point — this is now real
		// drift (ServiceNow has it, Postgres doesn't) needing operator
		// attention, not a safely-rejected request. Logged loudly rather
		// than only returned, since nothing else records this particular
		// failure shape (it is not a writeback failure — SNWritebackDispatcher
		// is for the opposite direction, a Postgres row with no ServiceNow
		// counterpart — so it has no sn_writeback_failures row either).
		// Still returned as an error either way: the caller never gets a
		// usable response from this request regardless.
		slog.ErrorContext(ctx, "sn create case: ServiceNow case created but the Postgres insert failed",
			"caseId", snResp.Case.ID, "snNumber", snResp.Case.Number, "error", err)
		return domain.CreateCaseResponse{}, err
	}

	// ServiceNow's own case-creation business rules already generate the
	// case's first comment (a journal entry mirroring Title/Description --
	// for a service_request, the catalog item's variables too -- plus, for
	// some catalog items, a system-authored comment like a triggered Change
	// Request) before this method ever asked for one. SearchCaseComments on
	// this data source reads Postgres's own "comment" table exclusively, so
	// without this mirror step that ServiceNow-generated entry would be
	// permanently invisible here -- a real, reported gap: "the first comment
	// should be the title and description" worked wherever comments are read
	// live from ServiceNow (plain DATA_SOURCE=servicenow), but not under
	// dual-write, where nothing ever copied it into Postgres.
	s.mirrorInitialSNComments(ctx, c.ID, req.Type, req.Description)

	// Persists whatever the caller's own req.WatchList already asked for --
	// the account's named stakeholders are deliberately NOT persisted
	// here (see addRequestedWatchers' own doc comment): they're resolved
	// fresh, straight from the account row, every time a case.* event is
	// about to be emailed instead (publishCaseCreatedEvent and friends,
	// via resolveCaseDefaultWatcherEmails), so a later stakeholder
	// reassignment is reflected on the very next notification rather than
	// staying stuck on whoever held the role at creation time.
	s.addRequestedWatchers(ctx, c.ID, c.CreatedBy, watcherIDs)
	s.subscribeCreatorToWatchList(ctx, c.ID, c.CreatedBy)

	// SLA-clock registration runs BEFORE the publish below, not after --
	// this order is load-bearing (see CreateCase's own doc comment on the
	// snCaseService.CreateCase equivalent for the full race this avoids:
	// csm-notification-service reacts to case.created by reading this
	// clock straight back from entity-service, with only a short, bounded
	// retry for "not found yet"). It still can't run any earlier than this
	// point in THIS function, though: registerCaseSLAClocksEvent inserts
	// into "sla", whose work_item_id has a hard foreign key against
	// work_item(id) (migration 0048) -- calling it before the Postgres
	// insert above succeeds (e.g. via snCaseMirrorSvc's own automatic
	// registration right after the ServiceNow POST, which routes.go now
	// disables by passing it a nil slaEngine) fails with a foreign-key
	// violation every time, since this mode's own Postgres work_item row
	// doesn't exist until that insert succeeds. A real, live-observed bug
	// this fixed: every dual-write case creation failed clock registration
	// with SQLSTATE 23503, silently (best-effort, logged only). Postgres
	// has already committed by the time this runs, so the only remaining
	// ordering constraint is "before the publish," which this now also
	// satisfies -- see registerCaseSLAClocksEvent's own doc comment.
	if slaClockEligibleCreateTypes[req.Type] {
		registerCaseSLAClocksEvent(ctx, s.slaEngine, s.GetCaseByID, c.ID)
	}

	// Only now — Postgres has confirmed the row this mode's reads actually
	// depend on, and the clocks above are already registered — is it safe
	// to publish. See publishCaseCreatedEvent's doc comment for why this
	// can't just be snCaseService's own automatic publish (that fires right
	// after the ServiceNow POST, before this Postgres insert was even
	// attempted) — same reasoning incidentService.createIncidentSNFirst
	// already established.
	publishCaseCreatedEvent(ctx, s.publisher, s.GetCaseByID, s.ProjectContactEmailsByRole, s.AccountDefaultWatcherEmails, s.AccountSRETeam, req, c.ID)

	responseState := ""
	if c.State != nil {
		responseState = string(*c.State)
	}
	return domain.CreateCaseResponse{
		Message: "Case created successfully.",
		Case: domain.CreateCaseDetails{
			ID:         c.ID,
			InternalID: c.InternalID,
			Number:     c.Number,
			CreatedBy:  c.CreatedBy,
			CreatedOn:  c.CreatedOn,
			State:      responseState,
		},
	}, nil
}

// addDescriptionAsFirstComment gives a case created on the plain PostgreSQL
// data source the first comment ServiceNow's case-creation rules write: the
// description itself, as a COMMENT by the creator at the case's creation time.
// Under dual-write that comment comes from ServiceNow (mirrorInitialSNComments);
// with no ServiceNow behind the create nothing wrote it, so the case's activity
// started without its description.
//
// Written straight to the repository, like the mirror: it is the case's own
// history, not a new reply, so it publishes no case.comment_added, counts as
// no support engineer response, subscribes no watcher and, carrying the
// case's own created_on, leaves updated_on alone. An announcement is skipped
// (its description is already shown, and the mirror drops ServiceNow's
// repeat of it), as is a blank description. Best effort: the case already
// exists, so a failure is logged and the create still succeeds. The write
// gets its own deadline (descriptionCommentTimeout) so a slow insert cannot
// use up the request's and leave the steps after it (SLA clocks, case.created)
// without time to run.
func (s *caseService) addDescriptionAsFirstComment(ctx context.Context, c domain.Case, req domain.CreateCaseRequest) {
	if req.Type == "announcement" || strings.TrimSpace(req.Description) == "" {
		return
	}
	writeCtx, cancel := context.WithTimeout(ctx, descriptionCommentTimeout)
	defer cancel()
	createdOn := c.CreatedOn
	if _, err := s.repo.CreateCaseCommentAsSystem(writeCtx, domain.CreateCaseCommentRequest{
		CaseID:    c.ID,
		Type:      domain.CommentTypeComment,
		Content:   req.Description,
		CreatedBy: c.CreatedBy,
	}, &createdOn); err != nil {
		slog.ErrorContext(ctx, "create case: writing the description as the first comment failed", "caseId", c.ID, "reason", dbFailureReason(err))
	}
}

// descriptionCommentTimeout bounds addDescriptionAsFirstComment's insert, the
// same 5s the other best-effort steps after a create get
// (publishCaseCreatedTimeout and its siblings).
const descriptionCommentTimeout = 5 * time.Second

// dbFailureReason summarises a repository error for a log line without
// repeating its text: a pgx connection error names the database host, user
// and database. A PostgreSQL error is reported by its SQLSTATE, a deadline or
// cancellation by name, anything else only as a database error.
func dbFailureReason(err error) string {
	var pgErr *pgconn.PgError
	switch {
	case errors.As(err, &pgErr):
		return "database error, SQLSTATE " + pgErr.Code
	case errors.Is(err, context.DeadlineExceeded):
		return "timed out"
	case errors.Is(err, context.Canceled):
		return "canceled"
	default:
		return "database error"
	}
}

// mirrorInitialSNComments copies the comments ServiceNow's own case-creation
// business rules already generated for the just-created case (the journal
// entry mirroring Title/Description -- plus a catalog item's variables for a
// service_request, and sometimes a system-authored comment like a triggered
// Change Request) into Postgres's own comment table. See createCaseSNFirst's
// call site for why this is needed: SearchCaseComments reads Postgres
// exclusively on this data source, so without this step ServiceNow's own
// auto-generated entries would never appear here at all.
//
// One entry is deliberately not copied: for an announcement, ServiceNow's
// origin comment that is only a repeat of the description
// (isAnnouncementOriginComment), the earliest such comment. The announcement's description is already
// stored on the work item and every reader shows it, so the repeat made the
// same body appear twice (once as the oldest comment, once as the
// description). Anything else ServiceNow wrote, and every other case type, is
// copied exactly as before.
//
// Best-effort: a failure here must not fail the case creation response,
// since ServiceNow and Postgres both already have the case row by this
// point -- same "log, don't return" posture as every other post-create side
// effect in createCaseSNFirst (addRequestedWatchers, publishCaseCreatedEvent).
func (s *caseService) mirrorInitialSNComments(ctx context.Context, caseID, caseType, description string) {
	resp, err := s.snMirror.SearchCaseComments(ctx, domain.SearchCaseCommentsRequest{
		CaseID:     caseID,
		Pagination: domain.Pagination{Limit: 20, Offset: 0},
	})
	if err != nil {
		slog.ErrorContext(ctx, "sn create case: fetch ServiceNow's initial comments for mirroring failed", "caseId", caseID, "error", err)
		return
	}
	// For an announcement, the one comment to leave out: the EARLIEST public
	// comment that only repeats the description. Only that one is the origin
	// comment; a later comment with the same text is a real post (nothing stops
	// someone repeating a body) and is copied like any other. ServiceNow's
	// search order is not relied on, so this is chosen by CreatedOn.
	originIdx := -1
	if caseType == "announcement" {
		for i, c := range resp.Comments {
			if c.Type == domain.CommentTypeComment && isAnnouncementOriginComment(description, c.Content) &&
				(originIdx == -1 || c.CreatedOn.Before(resp.Comments[originIdx].CreatedOn)) {
				originIdx = i
			}
		}
	}
	for i, c := range resp.Comments {
		// "activity" (APPROVAL_HISTORY) is ServiceNow's own audit trail and
		// is never writable through CreateCaseComment -- see that method's
		// identical restriction. Skipped, not an error.
		if c.Type == domain.CommentTypeActivity {
			continue
		}
		if i == originIdx {
			continue
		}
		createdBy := "system"
		if c.CreatedBy != nil && c.CreatedBy.Email != "" {
			createdBy = c.CreatedBy.Email
		}
		// The explicit &c.CreatedOn (every other call site passes nil, see
		// CreateCaseComment's own doc comment) preserves ServiceNow's own
		// timestamp for this comment, not when this mirror step happens to
		// run. SearchCaseComments orders by created_on DESC, so stamping
		// NOW() here instead would misorder mirrored comments relative to
		// their real ServiceNow chronology (caught in review on PR #2204).
		//
		// Written as the system (CreateCaseCommentAsSystem): ServiceNow's
		// initial comments can include WORK_NOTE rows, which an external
		// caller may not write (migration 0191), and the customer who just
		// created this case is the caller here. The case was created under that
		// caller's identity, so only this mirror of ServiceNow's own rows is
		// elevated.
		if _, err := s.repo.CreateCaseCommentAsSystem(ctx, domain.CreateCaseCommentRequest{
			CaseID:    caseID,
			Type:      c.Type,
			Content:   c.Content,
			CreatedBy: createdBy,
		}, &c.CreatedOn); err != nil {
			slog.ErrorContext(ctx, "sn create case: mirror initial ServiceNow comment failed", "caseId", caseID, "commentId", c.ID, "error", err)
		}
	}
}

// mergeUnique returns the union of a and b, deduplicated, preserving the
// order each id first appears in (every id from a, in order, then any id
// from b not already seen).
func mergeUnique(a, b []string) []string {
	seen := make(map[string]struct{}, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, ids := range [][]string{a, b} {
		for _, id := range ids {
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
			out = append(out, id)
		}
	}
	return out
}

// addRequestedWatchers persists a just-created case's explicitly requested
// watchers (the caller's own CreateCaseRequest.WatchList) to
// work_item_watcher. The account's named stakeholders (technical
// owner, secondary technical owner, account manager, renewal account
// manager, customer success manager -- migration 0012 -- plus the
// project's own onboarding owner, migration 0104, while onboarding is
// IN_PROGRESS; see AccountDefaultWatcherEmails' own doc comment) are
// deliberately NOT added here, and never
// persisted into work_item_watcher at all, on either the create or the
// update path (see updateCaseWatchList's own doc comment for its matching
// rule) -- a real, reported problem with the old design this replaces: a
// stakeholder reassignment on the account (the account's own
// technical_owner_id etc. changing) had no effect on a case's already-
// persisted watch list, so every case created before the reassignment kept
// emailing the OLD stakeholder indefinitely. These four are instead
// resolved fresh, straight from the account row, every time a case.* event
// is about to be emailed (resolveCaseDefaultWatcherEmails, called from
// publishCaseCreatedEvent and every sibling publisher) -- so the current
// titleholder always gets it, and a departed one never does, with no edit
// to any case's watch list required. A visible side effect: the four
// stakeholders no longer appear in a case's Watchers list in either
// portal's UI (fetchCaseWatchers only returns persisted work_item_watcher
// rows) -- they were never really "watching" this one case specifically,
// just standing in for "whoever holds this account role right now".
//
// Best-effort: ServiceNow already has the case by the time this runs (see
// createCaseSNFirst's own "no orphan gets created" vs. "real drift"
// distinction), so a failure here must not fail the create -- logged rather
// than returned, the same posture publishCaseCreatedEvent's own doc comment
// documents for the sibling publish step right after this one. A bad id in
// requestedWatcherIDs surfaces the same way: SetCaseWatchList's own
// foreign-key-violation handling turns it into a ValidationError, which this
// function only logs.
func (s *caseService) addRequestedWatchers(ctx context.Context, caseID, callerEmail string, requestedWatcherIDs []string) {
	if len(requestedWatcherIDs) == 0 {
		return
	}
	if _, _, err := s.repo.SetCaseWatchList(ctx, caseID, requestedWatcherIDs, callerEmail); err != nil {
		slog.ErrorContext(ctx, "create case: adding requested watchers failed", "caseId", caseID, "error", err)
	}
}

// subscribeCreatorToWatchList adds the case's own creator as a watcher, so
// whoever created it always sees its updates whether or not they named
// themselves in watchList -- same reasoning as subscribeCommenterToWatchList,
// applied at creation instead of on comment. Internal or external makes no
// difference here: that distinction has no bearing on whether the creator
// belongs on the watch list.
//
// creatorIdentity is c.CreatedBy, whatever shape it actually has -- NOT
// reliably a resolved platform user id. The plain-Postgres path's is one
// only when req.CreatedBy arrived empty and was resolved from the caller's
// own token; in practice (confirmed live on a real deployment) it can
// already be an email by the time CreateCase runs, and the ServiceNow-mirror
// path's is always ServiceNow's own raw actor string (also, in practice, an
// email) -- see CreateCaseFromServiceNow's own doc comment. Binding either
// straight into work_item_watcher's real UUID user_id column the way
// AddCaseWatcherIfAbsent (the commenter-subscribe path, which always does
// have a resolved id from its own userRepo.GetUserByEmail call) does would
// fail silently and leave the creator unsubscribed -- caught on review once
// for the ServiceNow-mirror path specifically, then found live for the
// plain-Postgres path too. AddCaseWatcherByEmailIfAbsent resolves either
// shape itself, in the same insert statement, and skips -- never guesses --
// when it matches no real user row.
//
// Additive and idempotent, so this never disturbs whatever addRequestedWatchers
// already wrote from an explicit watchList -- in either call order.
// Best-effort and silent on failure: the case has already been created by
// the time this runs, so a write failure here must never fail the request.
func (s *caseService) subscribeCreatorToWatchList(ctx context.Context, caseID, creatorIdentity string) {
	if creatorIdentity == "" {
		return
	}
	if err := s.repo.AddCaseWatcherByEmailIfAbsent(ctx, caseID, creatorIdentity); err != nil {
		slog.ErrorContext(ctx, "create case: subscribe creator to watch list failed", "caseId", caseID, "error", err)
	}
}

// Page size for the project-contact scan in validateCreateWatchList.
const watchListContactPageSize = 200

// errInvalidCreateWatchList is deliberately generic: it must not reveal which
// entry failed, because entries identify other people.
const errInvalidCreateWatchList = "watchList contains a user who cannot be added as a watcher on this project"

// validateCreateWatchList applies, once and before anything is created, the
// same eligibility rule updateCaseWatchList applies to an edit, but in a fixed
// number of queries rather than one per watcher:
//
//   - A REGISTERED contact of the case's project is always eligible (the same
//     REGISTERED-only bar as validateWatchListProjectMembership).
//   - An INTERNAL user who is not a contact is eligible only when the caller
//     is itself an internal user. An external caller (a customer) may add
//     registered project contacts and nothing else.
//   - The caller is identified from the validated user token. A request with no
//     token cannot be classified, so it is rejected as unauthenticated rather
//     than given the permissive rule. A token whose user has no platform record
//     is treated as external, the narrowest rule.
//
// Entries are all emails or all user ids (a mixed list is a validation error,
// as before). Any entry that fails the rule rejects the whole request with a
// message that does not echo it; a failed lookup fails the request too.
//
// On success req.WatchList is replaced with the accepted watchers' emails and
// the return value is their user ids (entries with no linked user are omitted
// from it), so neither the upstream create nor the watcher rows need a second
// lookup. An empty list is returned untouched.
func (s *caseService) validateCreateWatchList(ctx context.Context, req *domain.CreateCaseRequest) ([]string, error) {
	values := req.WatchList
	if len(values) == 0 {
		return nil, nil
	}

	byID, err := classifyWatchList("watchList", values)
	if err != nil {
		return nil, err
	}

	actor, err := s.resolveActor(ctx)
	var notFound *apierror.NotFoundError
	switch {
	case err == nil:
	case errors.As(err, &notFound):
		actor = domain.User{}
	default:
		return nil, err
	}
	callerIsInternal := actor.UserType == domain.UserTypeInternal

	type watcher struct{ email, userID string }
	contactsByKey := map[string]watcher{}
	for offset := 0; ; offset += watchListContactPageSize {
		rows, total, err := s.projectContactRepo.SearchProjectContacts(ctx, req.ProjectID, domain.SearchProjectContactsRequest{
			Pagination: domain.Pagination{Limit: watchListContactPageSize, Offset: offset},
		}, "")
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			if row.RegistrationState != "REGISTERED" {
				continue
			}
			w := watcher{email: row.Email}
			if row.ResolvedEmail != nil && *row.ResolvedEmail != "" {
				w.email = *row.ResolvedEmail
			}
			if row.ResolvedUserID != nil {
				w.userID = *row.ResolvedUserID
			}
			contactsByKey[strings.ToLower(row.Email)] = w
			if row.ResolvedEmail != nil {
				contactsByKey[strings.ToLower(*row.ResolvedEmail)] = w
			}
			if w.userID != "" {
				contactsByKey[strings.ToLower(w.userID)] = w
			}
		}
		if len(rows) < watchListContactPageSize || offset+len(rows) >= total {
			break
		}
	}

	accepted := make(map[string]watcher, len(values))
	var remainder []string
	for _, v := range values {
		key := strings.ToLower(v)
		if w, ok := contactsByKey[key]; ok {
			accepted[key] = w
		} else {
			remainder = append(remainder, v)
		}
	}

	if len(remainder) > 0 {
		if callerIsInternal {
			filters := domain.SearchUsersFilters{}
			lowered := make([]string, len(remainder))
			for i, v := range remainder {
				lowered[i] = strings.ToLower(v)
			}
			if byID {
				filters.UserIDs = lowered
			} else {
				filters.Emails = lowered
			}
			users, _, err := s.userRepo.SearchUsers(ctx, domain.SearchUsersRequest{
				Pagination: domain.Pagination{Limit: len(remainder), Offset: 0},
				Filters:    filters,
			})
			if err != nil {
				return nil, err
			}
			for _, u := range users {
				if u.UserType != domain.UserTypeInternal || u.Email == "" {
					continue
				}
				w := watcher{email: u.Email, userID: u.ID}
				accepted[strings.ToLower(u.Email)] = w
				accepted[strings.ToLower(u.ID)] = w
			}
		}
		rejected := 0
		for _, v := range remainder {
			if _, ok := accepted[strings.ToLower(v)]; !ok {
				rejected++
			}
		}
		if rejected > 0 {
			// Count only: entries identify people (CWE-532).
			slog.WarnContext(ctx, "create case: watch list rejected, entries not eligible as watchers",
				"requested", len(values), "rejected", rejected, "callerInternal", callerIsInternal)
			return nil, &apierror.ValidationError{Msg: errInvalidCreateWatchList}
		}
	}

	emails := make([]string, 0, len(values))
	ids := make([]string, 0, len(values))
	seenEmail := make(map[string]struct{}, len(values))
	seenID := make(map[string]struct{}, len(values))
	for _, v := range values {
		w := accepted[strings.ToLower(v)]
		if _, dup := seenEmail[strings.ToLower(w.email)]; !dup {
			seenEmail[strings.ToLower(w.email)] = struct{}{}
			emails = append(emails, w.email)
		}
		if w.userID != "" {
			if _, dup := seenID[w.userID]; !dup {
				seenID[w.userID] = struct{}{}
				ids = append(ids, w.userID)
			}
		}
	}
	req.WatchList = emails
	return ids, nil
}

// classifyWatchList reports whether every entry is a user id (true) or every
// entry is an email address (false). A mixed list, or an entry that is neither,
// is a validation error that does not echo the entry.
func classifyWatchList(field string, values []string) (allIDs bool, err error) {
	allEmail, allUUID := true, true
	for _, v := range values {
		if !emailRE.MatchString(v) {
			allEmail = false
		}
		if !validate.IsUUID(v) {
			allUUID = false
		}
	}
	switch {
	case allUUID:
		return true, nil
	case allEmail:
		return false, nil
	}
	return false, &apierror.ValidationError{
		Msg: fmt.Sprintf("%s items must all be email addresses or all be user identifiers", field),
	}
}

// GetCaseByID implements CaseService.
func (s *caseService) GetCaseByID(ctx context.Context, id string) (domain.CaseView, error) {
	scope, err := resolveScopeForID(ctx, s.access, id)
	if err != nil {
		return domain.CaseView{}, err
	}
	return s.repo.GetCaseByID(ctx, id, scope)
}

// ProjectContactEmailsByRole implements CaseService.
func (s *caseService) ProjectContactEmailsByRole(ctx context.Context, projectID, role string) ([]string, error) {
	return s.repo.ProjectContactEmailsByRole(ctx, projectID, role)
}

// AccountDefaultWatcherEmails implements CaseService.
func (s *caseService) AccountDefaultWatcherEmails(ctx context.Context, projectID string) ([]string, error) {
	return s.repo.AccountDefaultWatcherEmails(ctx, projectID)
}

// AccountSRETeam implements CaseService.
func (s *caseService) AccountSRETeam(ctx context.Context, projectID string) (string, string, error) {
	return s.repo.AccountSRETeam(ctx, projectID)
}

// ProjectOnboardingInfo implements CaseService.
func (s *caseService) ProjectOnboardingInfo(ctx context.Context, projectID string) (string, bool, error) {
	return s.repo.ProjectOnboardingInfo(ctx, projectID)
}

// GetCaseEtaSharedOn implements CaseService.
func (s *caseService) GetCaseEtaSharedOn(ctx context.Context, caseID string) (*time.Time, error) {
	return s.repo.GetCaseEtaSharedOn(ctx, caseID)
}

var validCommentType = map[domain.CommentType]bool{
	domain.CommentTypeWorkNote: true,
	domain.CommentTypeComment:  true,
	domain.CommentTypeActivity: true,
}

// commentAuthor resolves who is writing from the x-user-id-token: their email
// and display name.
func (s *caseService) commentAuthor(ctx context.Context) (email, name string, err error) {
	token := middleware.UserIDTokenFromContext(ctx)
	if token == "" {
		return "", "", &apierror.UnauthorizedError{Msg: "x-user-id-token header is required"}
	}
	email, err = emailFromJWT(token)
	if err != nil {
		return "", "", &apierror.ValidationError{Msg: "x-user-id-token: " + err.Error()}
	}
	user, err := s.userRepo.GetUserByEmail(ctx, email)
	if err != nil {
		return "", "", err
	}
	name = strings.TrimSpace(user.FirstName + " " + user.LastName)
	if name == "" {
		name = user.Email
	}
	return user.Email, name, nil
}

// CreateCaseComment implements CaseService.
func (s *caseService) CreateCaseComment(ctx context.Context, req domain.CreateCaseCommentRequest) (domain.CreateCaseCommentResponse, error) {
	email, name, err := s.commentAuthor(ctx)
	if err != nil {
		return domain.CreateCaseCommentResponse{}, err
	}
	return s.createCaseCommentAs(ctx, req, email, name, false)
}

// CreateInternalCaseComment implements CaseService: CreateCaseComment with the
// row itself written as the system identity (see the interface comment).
func (s *caseService) CreateInternalCaseComment(ctx context.Context, req domain.CreateCaseCommentRequest) (domain.CreateCaseCommentResponse, error) {
	email, name, err := s.commentAuthor(ctx)
	if err != nil {
		return domain.CreateCaseCommentResponse{}, err
	}
	return s.createCaseCommentAs(ctx, req, email, name, true)
}

// CreateCaseCommentAs implements CaseService for a caller that already knows
// the acting email and has no x-user-id-token to resolve one from -- see the
// CaseService interface's own doc comment on this method. Mirrors
// AddCaseTagAs/addCaseTagAs: no GetUserByEmail lookup happens here, since the
// actorEmail an M2M caller trusted via config.Config.M2MClientIDs claims is
// not guaranteed to be a provisioned sys_user-equivalent row -- actorEmail is
// used directly for both created_by and the published event's author name
// rather than risking a hard failure over a service account that was never
// expected to exist as a real user.
func (s *caseService) CreateCaseCommentAs(ctx context.Context, req domain.CreateCaseCommentRequest, actorEmail string) (domain.CreateCaseCommentResponse, error) {
	return s.createCaseCommentAs(ctx, req, actorEmail, actorEmail, false)
}

// createCaseCommentAs is the shared validation/create logic behind both
// CreateCaseComment (token-resolved actor) and CreateCaseCommentAs (caller-
// supplied actor) -- everything past actor resolution is identical between
// the two.
func (s *caseService) createCaseCommentAs(ctx context.Context, req domain.CreateCaseCommentRequest, actorEmail, authorName string, asSystem bool) (domain.CreateCaseCommentResponse, error) {
	if err := validateUUIDs("caseId", []string{req.CaseID}); err != nil {
		return domain.CreateCaseCommentResponse{}, err
	}
	if !validCommentType[req.Type] {
		return domain.CreateCaseCommentResponse{}, &apierror.ValidationError{Msg: "type contains invalid value: " + string(req.Type)}
	}
	if req.Content == "" {
		return domain.CreateCaseCommentResponse{}, &apierror.ValidationError{Msg: "content is required"}
	}
	// comment.created_by (migration 0040) is a free-text VARCHAR, not a
	// UUID FK -- see CaseRepository.CreateCaseComment's own doc comment.
	req.CreatedBy = actorEmail
	// At most MaxInlineImagesPerContent images and the total size limit, checked
	// before the comment is saved.
	if s.imageLinker != nil && mayHaveInlineImages(req.Content) {
		if err := s.imageLinker.ValidateCommentImages(ctx, "", req.CaseID, actorEmail, req.Content); err != nil {
			return domain.CreateCaseCommentResponse{}, err
		}
	}
	if s.imageLinker != nil {
		if err := s.imageLinker.ValidateEmbeddedImages(ctx, actorEmail, req.Content); err != nil {
			return domain.CreateCaseCommentResponse{}, err
		}
	}
	var c domain.CaseComment
	var err error
	if asSystem {
		c, err = s.repo.CreateCaseCommentAsSystem(ctx, req, nil)
	} else {
		c, err = s.repo.CreateCaseComment(ctx, req, nil)
	}
	if err != nil {
		return domain.CreateCaseCommentResponse{}, err
	}

	s.subscribeCommenterToWatchList(ctx, req.CaseID, actorEmail)

	if s.imageLinker != nil {
		s.imageLinker.LinkFromContent(ctx, c.ID, req.CaseID, actorEmail, req.Content)
	}

	// Computed once, used by both the SLA-engine hook and the published
	// event's own IsSupportEngineerResponse flag below -- see
	// isSupportEngineerAuthor's own doc comment. Only resolved when at
	// least one of them is actually configured, so a deployment with
	// neither the native SLA engine nor Event Hub publishing enabled pays
	// no extra lookup on every comment.
	var isSupportEngineerResponse bool
	if req.Type == domain.CommentTypeComment && (s.slaEngine != nil || s.publisher != nil) {
		isSupportEngineerResponse = s.isSupportEngineerAuthor(ctx, req.CaseID, actorEmail)
	}

	// Best-effort, in-process only -- deliberately not gated on s.publisher
	// (never touches Event Hub), same reasoning
	// snCaseService.applyResponseSLAOnComment's own doc comment gives for
	// its own, separate ServiceNow-mode hook: a deployment without Event
	// Hub configured must not lose SLA tracking as a side effect either.
	if req.Type == domain.CommentTypeComment {
		s.completeResponseSLAOnComment(ctx, req.CaseID, isSupportEngineerResponse)
	}

	// Event publishing follows the write, not DATA_SOURCE -- see
	// publishCaseCreatedEvent's own doc comment for why. authorName reuses
	// the actor already resolved above -- unlike snCaseService's own
	// version, this data source never needs publishCommentAdded's
	// SearchCaseComments re-fetch trick, since the create response never
	// loses the author's identity here in the first place.
	if s.publisher != nil {
		if cv, err := s.GetCaseByID(ctx, req.CaseID); err != nil {
			slog.ErrorContext(ctx, "create comment: enrich case for case.comment_added publish failed", "caseId", req.CaseID)
		} else {
			cv.WatchList = s.filterActiveWatchListUsers(ctx, cv, cv.WatchList)
			publishCommentAddedEvent(ctx, s.publisher, s.AccountDefaultWatcherEmails, s.ProjectOnboardingInfo, cv, req, c.ID, authorName, actorEmail, isSupportEngineerResponse)
		}
	}

	// sr.comment_added, for a comment on a service request. Independent of
	// the case.comment_added publish above, which is skipped when a case has
	// no recipients.
	if s.srNotices != nil {
		s.srNotices.OnComment(ctx, req.CaseID, c.ID, req.Type, req.Content, actorEmail, authorName, c.CreatedOn)
	}

	// Best-effort ServiceNow mirror write, DATA_SOURCE=postgres-servicenow-dual-write
	// only (snWriteback/snMirror are both nil otherwise — see
	// NewCaseServiceWithSNWriteback's own doc comment). Postgres has already
	// committed by this point and is fully authoritative for the comment —
	// this mirror's ONLY job is making sure ServiceNow's copy of the comment
	// text exists too. It deliberately does NOT replicate
	// snCaseService.CreateCaseComment's auto state-transition-on-reply
	// (applyCustomerReplyStateTransition) — Postgres owns the real outcome:
	// this service's own applyCustomerReplyStateTransition (below) decides
	// the move here, and the UpdateCase it goes through mirrors that one
	// state write to the previous system on its own. Uses CreateBareCaseComment
	// specifically (not the full CreateCaseComment) so neither side effect
	// ever fires twice, or fires against ServiceNow for an outcome only
	// Postgres actually decided. Fires identically for both the token-
	// resolved and M2M actorEmail paths -- the mirror doesn't care how the
	// author was resolved.
	// "activity" comments have no ServiceNow counterpart at all
	// (CreateBareCaseComment rejects the type outright -- see its own doc
	// comment) -- this is a permanent, 100%-guaranteed incompatibility, not
	// a transient failure worth recording for backfill, so skip dispatch
	// entirely rather than filling sn_writeback_failures with noise nobody
	// can ever act on.
	if s.snWriteback != nil && req.Type != domain.CommentTypeActivity {
		if m, ok := s.snMirror.(snCommentMirror); ok {
			mirrorCaseID, mirrorType, mirrorContent := req.CaseID, req.Type, req.Content
			s.snWriteback.Dispatch(ctx, "case_comment", req.CaseID, "create",
				map[string]any{"caseId": mirrorCaseID, "type": mirrorType, "content": mirrorContent},
				func(writeCtx context.Context) error {
					_, err := m.CreateBareCaseComment(writeCtx, mirrorCaseID, mirrorType, mirrorContent)
					return err
				},
			)
		}
	}

	// Last, after every other side effect of the comment itself, in the same
	// position snCaseService.CreateCaseComment calls its own
	// applyCustomerReplyStateTransition: the case.comment_added publish above
	// precedes the case.status_changed publish this may cause.
	s.applyCustomerReplyStateTransition(ctx, req, actorEmail)

	return domain.CreateCaseCommentResponse{
		Message: "Comment created successfully",
		Comment: domain.CaseCommentDetail{
			ID:        c.ID,
			CreatedOn: c.CreatedOn,
			CreatedBy: actorEmail,
		},
	}, nil
}

// completeResponseSLAOnComment best-effort marks the case's CSM-native
// "response" SLA clock complete (SLAEngineService.CompleteResponseClock,
// idempotent -- see repository.SLAEngineRepository.CompleteClock's own doc
// comment) when isSupportEngineerResponse is true (see
// isSupportEngineerAuthor below for how that's decided). This is
// caseService's own equivalent of snCaseService.applyResponseSLAOnComment,
// which caseService never reached before now -- a real, live-observed gap: a
// support engineer's reply never stopped the response clock on this path,
// so it kept running to breach regardless of how quickly the case was
// actually answered. Shares the one CS_ENGINEER_ROLE config with that hook --
// "CS engineer" and "support engineer" are the same real-world role, just
// checked here via a different lookup (GetUserRoles) than snCaseService's
// own.
//
// Skips entirely, rather than guessing, when s.slaEngine is unset (no
// database) or isSupportEngineerResponse is false -- the latter already
// covers every reason isSupportEngineerAuthor itself can't confirm
// authorship (s.csEngineerRole unset, actorEmail not resolving to a real
// user row, or the role lookup failing). None of these fail the comment
// creation itself -- the comment has already been written by the time this
// runs.
func (s *caseService) completeResponseSLAOnComment(ctx context.Context, caseID string, isSupportEngineerResponse bool) {
	if s.slaEngine == nil || !isSupportEngineerResponse {
		return
	}
	s.slaEngine.CompleteResponseClock(ctx, caseID)
}

// subscribeCommenterToWatchList adds actorEmail's resolved user as a watcher
// of caseID whenever they aren't one already -- by explicit product
// decision, a case's watch list is no longer just who was explicitly added
// to it, it's also whoever has actually commented on it (see
// fetchCaseWatchers' own doc comment for the other half of that same
// decision, the synthesized account-stakeholder entries). Scoped to this one
// case: CaseRepository.AddCaseWatcherIfAbsent only ever touches
// work_item_watcher rows keyed by this caseID, so commenting on one case
// never subscribes anyone to any other.
//
// Best-effort and silent on failure, same posture as every other
// comment-creation side effect in this file (completeResponseSLAOnComment,
// publishCommentAddedEvent): the comment itself has already been written by
// the time this runs, so a lookup or write failure here must never undo
// that or fail the request. An actorEmail that doesn't resolve to a real
// user row (the M2M CreateCaseCommentAs path deliberately has none -- see
// that method's own doc comment) is skipped the same way
// isSupportEngineerAuthor already treats it: can't confirm, not an error.
func (s *caseService) subscribeCommenterToWatchList(ctx context.Context, caseID, actorEmail string) {
	user, err := s.userRepo.GetUserByEmail(ctx, actorEmail)
	if err != nil {
		return
	}
	if err := s.repo.AddCaseWatcherIfAbsent(ctx, caseID, user.ID); err != nil {
		slog.ErrorContext(ctx, "create comment: subscribe commenter to watch list failed", "caseId", caseID)
	}
}

// isSupportEngineerAuthor resolves whether actorEmail belongs to a user
// holding s.csEngineerRole -- shared by completeResponseSLAOnComment (the
// CSM-native SLA engine's own response-clock completion, above) and the
// published case.comment_added event's own IsSupportEngineerResponse flag,
// computed once per comment rather than twice. s.csEngineerRole unset (no
// database, or the role name isn't configured), an actorEmail that doesn't
// resolve to a real user row (the M2M CreateCaseCommentAs path deliberately
// has none -- see that method's own doc comment), or a failed role lookup
// all answer false -- can't confirm, not an error.
func (s *caseService) isSupportEngineerAuthor(ctx context.Context, caseID, actorEmail string) bool {
	if s.csEngineerRole == "" {
		return false
	}
	user, err := s.userRepo.GetUserByEmail(ctx, actorEmail)
	if err != nil {
		return false
	}
	roles, err := s.userRepo.GetUserRoles(ctx, user.ID)
	if err != nil {
		slog.ErrorContext(ctx, "create comment: support-engineer role lookup failed", "caseId", caseID)
		return false
	}
	return slices.Contains(roles, s.csEngineerRole)
}

// applyCustomerReplyStateTransition moves a case-like record back to
// Waiting on WSO2 when a customer replies while it is Awaiting Info or
// Solution Proposed -- WSO2 was waiting on the customer, and a reply means it
// is WSO2's turn to act again. This is caseService's own port of
// snCaseService.applyCustomerReplyStateTransition, the previous system's
// rule, with the same semantics: only a customer-visible comment
// (req.Type == comment, never a work note), only from exactly those two
// states (not Open/Work In Progress/Reopened, never Closed), only when the
// author is a customer (see isCustomerCommentAuthor), and the move is made by
// calling this service's own UpdateCase with State: WaitingOnWSO2 in-process,
// after the comment has been written -- so the status-changed event, the
// SLA state effects, the activity-feed entry stamped with the customer as the
// actor and the dual-write mirror all happen exactly as for a manual move,
// with no duplicated logic. One rule for every record UpdateCase handles: it
// never looks at the record's type -- a case and a service request go through
// this identical path, and the repository's own UpdateCase lands the write on
// the extension row that exists.
//
// Best-effort, like every other comment-creation side effect in this file:
// the comment is already committed by the time this runs, so a failed read or
// move is logged at ERROR with the case id and never fails the comment.
//
// KNOWN GAP, the same one the previous system's function documents: the read
// here (GetCaseByID) and the write (UpdateCase, which does its own GetCaseByID
// only to decide whether to publish/record the change, then an unconditional
// UPDATE) are not atomic -- a record moved to some other state (e.g. Closed)
// in that window is still set to Waiting on WSO2. Postgres could close it
// with a conditional UPDATE, but that lives on the UpdateCase path this rule
// deliberately reuses unchanged; flagged rather than half-closed here.
func (s *caseService) applyCustomerReplyStateTransition(ctx context.Context, req domain.CreateCaseCommentRequest, actorEmail string) {
	if req.Type != domain.CommentTypeComment {
		return
	}
	if IsGithubRelayedComment(req.Content) && s.moveAwaitingInfoToWaitingOnWSO2(ctx, req.CaseID) {
		return
	}
	s.moveToWaitingOnWSO2OnCustomerActivity(ctx, req.CaseID, "customer reply")
}

// githubRelayedCommentPattern matches the "@user (GitHub Comment) <issue url>" header the GitHub relay stamps on a comment.
var githubRelayedCommentPattern = regexp.MustCompile(`^\s*@\S+ \(GitHub Comment\) \[?https://github\.com/\S+`)

// IsGithubRelayedComment reports whether a comment is a GitHub comment relayed onto a case.
func IsGithubRelayedComment(content string) bool {
	return githubRelayedCommentPattern.MatchString(content)
}

// MoveAwaitingInfoToWaitingOnWSO2 moves a case that is Awaiting Info to Waiting on WSO2 as the system, best effort.
func (s *caseService) MoveAwaitingInfoToWaitingOnWSO2(ctx context.Context, caseID string) {
	s.moveAwaitingInfoToWaitingOnWSO2(ctx, caseID)
}

// moveAwaitingInfoToWaitingOnWSO2 reports whether the case was moved; a request without a user token is attributed to the system.
func (s *caseService) moveAwaitingInfoToWaitingOnWSO2(ctx context.Context, caseID string) bool {
	ctx = withSystemActor(repository.WithSystemIdentity(ctx), domain.AutoclosureDefaultActor)
	cv, err := s.GetCaseByID(ctx, caseID)
	if err != nil {
		slog.ErrorContext(ctx, "github comment state transition not evaluated, get case failed", "caseId", caseID)
		return false
	}
	if derefState(cv.State) != domain.CaseStateAwaitingInfo {
		return false
	}
	waitingOnWSO2 := domain.CaseStateWaitingOnWSO2
	if _, err := s.UpdateCase(ctx, domain.UpdateCaseRequest{ID: caseID, State: &waitingOnWSO2}); err != nil {
		slog.ErrorContext(ctx, "move case to waiting on wso2 after github comment failed", "caseId", caseID)
		return false
	}
	return true
}

// applyCustomerAttachmentStateTransition is the attachment counterpart of
// applyCustomerReplyStateTransition: a customer who uploads a file to a case
// that is Awaiting Info or Solution Proposed has answered WSO2's request as
// surely as one who comments, so the same rule applies (the shared
// moveToWaitingOnWSO2OnCustomerActivity). Called only once an attachment is
// truly stored and complete (CreateCaseAttachment with status complete,
// ConfirmCaseAttachment for the two-step upload, and the dual-write create),
// never for a pending placeholder. Only an attachment on the case itself
// counts. The uploader is the calling identity in every one of those flows,
// so the same scope-based customer check as for comments applies.
// Best-effort: the attachment is already committed, so a failure here is
// logged and never fails the upload.
func (s *caseService) applyCustomerAttachmentStateTransition(ctx context.Context, referenceType domain.ReferenceType, caseID string) {
	if referenceType != domain.ReferenceTypeCase {
		return
	}
	s.moveToWaitingOnWSO2OnCustomerActivity(ctx, caseID, "customer attachment")
}

// ApplyCustomerAttachmentStateTransition applies the customer-attachment rule to a case a stored attachment
// (the work_item_attachment flow) has just been completed on. The caller has checked the attachment's kind.
func (s *caseService) ApplyCustomerAttachmentStateTransition(ctx context.Context, caseID string) {
	s.applyCustomerAttachmentStateTransition(ctx, domain.ReferenceTypeCase, caseID)
}

// moveToWaitingOnWSO2OnCustomerActivity is the rule shared by a customer's
// comment and a customer's attachment: when the caller is a customer and the
// record is Awaiting Info or Solution Proposed, move it to Waiting on WSO2
// through this service's own UpdateCase. activity ("customer reply" or "customer attachment") labels log lines only.
func (s *caseService) moveToWaitingOnWSO2OnCustomerActivity(ctx context.Context, caseID, activity string) {
	if !s.isCustomerCommentAuthor(ctx) {
		return
	}

	cv, err := s.GetCaseByID(ctx, caseID)
	if err != nil {
		slog.ErrorContext(ctx, activity+" state transition not evaluated, get case failed", "caseId", caseID)
		return
	}
	if derefState(cv.State) != domain.CaseStateAwaitingInfo && derefState(cv.State) != domain.CaseStateSolutionProposed {
		return
	}

	waitingOnWSO2 := domain.CaseStateWaitingOnWSO2
	if _, err := s.UpdateCase(ctx, domain.UpdateCaseRequest{ID: caseID, State: &waitingOnWSO2}); err != nil {
		slog.ErrorContext(ctx, "move case to waiting on wso2 after "+activity+" failed", "caseId", caseID)
	}
}

// isCustomerCommentAuthor answers "is this comment's author a customer" for
// applyCustomerReplyStateTransition. snCaseService has no identity layer of
// its own and answers it by looking the author up and checking CUSTOMER_ROLES;
// this data source knows the caller: an external caller (the resolved scope
// is neither Unrestricted nor HasInternalAccess -- the same predicate as
// repository.IsExternalCaller, and the exact complement of the "internal
// caller" UpdateCase's resolution-fields requirement uses) is a registered
// portal contact posting through the customer portal, so a customer. An
// internal caller -- WSO2 staff, a mixed identity that still has internal
// access, the system identity, an M2M client -- never is, whatever roles
// the author may also hold.
//
// CUSTOMER_ROLES is deliberately not consulted here, although the Postgres
// user record does carry roles (UserRepository.GetUserRoles): a resolved
// identity leaves it no decision to make (internal is never a customer,
// external always is), and when no identity can be resolved the move could
// not be made anyway -- GetCaseByID and every Scoped repository write refuse
// to run without one -- so a role-based fallback would be dead code. A
// scope that cannot be resolved therefore answers false: can't confirm, not
// an error, the same posture as isSupportEngineerAuthor.
func (s *caseService) isCustomerCommentAuthor(ctx context.Context) bool {
	if s.access == nil {
		return false
	}
	scope, err := s.access.ResolveScope(ctx)
	if err != nil {
		return false
	}
	return !scope.Unrestricted && !scope.HasInternalAccess
}

// SearchCaseComments implements CaseService.
func (s *caseService) SearchCaseComments(ctx context.Context, req domain.SearchCaseCommentsRequest) (domain.SearchCaseCommentsResponse, error) {
	if err := validateUUIDs("caseId", []string{req.CaseID}); err != nil {
		return domain.SearchCaseCommentsResponse{}, err
	}
	if err := normalizePagination(&req.Pagination); err != nil {
		return domain.SearchCaseCommentsResponse{}, err
	}
	if req.Filters != nil && req.Filters.Type != nil && !validCommentType[*req.Filters.Type] {
		return domain.SearchCaseCommentsResponse{}, &apierror.ValidationError{Msg: "filters.type contains invalid value: " + string(*req.Filters.Type)}
	}
	comments, total, err := s.repo.SearchCaseComments(ctx, req)
	if err != nil {
		return domain.SearchCaseCommentsResponse{}, err
	}
	return domain.SearchCaseCommentsResponse{
		Comments: comments,
		Total:    total,
		Limit:    req.Pagination.Limit,
		Offset:   req.Pagination.Offset,
		HasMore:  req.Pagination.Offset+len(comments) < total,
	}, nil
}

// stateChangeCommitted reports whether the UpdateCase call that just wrote
// newState committed a real state change, which is the condition for
// dispatching the mirror PATCH. committedPrev is the state the repository read
// under the row lock immediately before its own write, so it is exact even when
// a concurrent UpdateCase on the same case wrote first. The pre-write view
// (before) is only a fallback for a repository that reported no previous state,
// and an unknown previous state counts as a change (the pre-existing posture:
// better a redundant mirror write than a lost one).
func stateChangeCommitted(committedPrev *domain.CaseState, before *domain.CaseView, newState domain.CaseState) bool {
	if committedPrev != nil {
		return *committedPrev != newState
	}
	return before == nil || before.State == nil || *before.State != newState
}

// UpdateCase implements CaseService.
func (s *caseService) UpdateCase(ctx context.Context, req domain.UpdateCaseRequest) (domain.UpdateCaseResponse, error) {
	if err := validateUUIDs("id", []string{req.ID}); err != nil {
		return domain.UpdateCaseResponse{}, err
	}
	// A type transfer has its own path: it moves the case between extension
	// tables (and, under dual-write, asks ServiceNow first inside the same
	// transaction) -- see transferCaseType. Without the wiring it falls through
	// to the refusal below, exactly as before.
	if req.Type != nil && s.typeTransfer != nil {
		return s.transferCaseType(ctx, req)
	}
	// Fields with no Postgres implementation at all: a full type transfer
	// (unless wired, above), and everything sn_case_service.go's own UpdateCase only ever accepts
	// as PART of one -- engagementType/engagementPaymentType/issueType/
	// catalogId/catalogItemId/variables are rejected there too whenever
	// req.Type is nil ("... are only allowed when type is also provided").
	// addPublicComment/product/publicTicket (the "Share Fix ETA" comment
	// side effect) have no Postgres equivalent either. autocloseHoldUntil
	// is NOT in this list: every case-like extension table carries
	// autoclosure_step/autoclosure_state_on (migrations 0023/0024, the same
	// columns csm-sync-service fills from ServiceNow's u_autoclosure_step/
	// u_autoclosure_state_time), so it is a plain combinable field below.
	if req.Type != nil || req.EngagementType != nil || req.EngagementPaymentType != nil || req.IssueType != nil ||
		req.CatalogID != nil || req.CatalogItemID != nil || len(req.Variables) > 0 ||
		req.AddPublicComment != nil || req.Product != nil || req.PublicTicket != nil {
		return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "type, engagementType, engagementPaymentType, issueType, catalogId, catalogItemId, variables, addPublicComment, product, and publicTicket are only supported for the ServiceNow data source"}
	}

	// The exclusive/combinable split below mirrors sn_case_service.go's own
	// UpdateCase exactly (see that method's identically-named
	// exclusiveCount/combinableCount) -- the two data sources must accept
	// the same field combinations, not two different rulebooks for the same
	// PATCH endpoint. State/Severity/WorkState/WatchList/AssigneeEmail/
	// ParentID/Acknowledge each carry their own side effects (billable-status
	// detection, watch-list replacement, first-write-wins acknowledgement,
	// ...) and are mutually exclusive both with each other and with every
	// "plain field" in the combinable bucket.
	exclusiveCount := 0
	if req.State != nil || req.Severity != nil || req.WorkState != nil {
		exclusiveCount++
	}
	if req.WatchList != nil {
		exclusiveCount++
	}
	if len(req.AddWatchers) > 0 || len(req.RemoveWatchers) > 0 {
		exclusiveCount++
	}
	if len(req.AssigneeEmail) > 0 {
		exclusiveCount++
	}
	if req.ParentID != nil {
		exclusiveCount++
	}
	if req.Acknowledge != nil {
		exclusiveCount++
	}
	if req.MarkFixIssued != nil {
		exclusiveCount++
	}
	combinableCount := 0
	if req.Subject != nil {
		combinableCount++
	}
	if req.Description != nil {
		combinableCount++
	}
	if req.DeploymentID != nil {
		combinableCount++
	}
	if req.DeployedProductID != nil {
		combinableCount++
	}
	if req.BestCaseFixEta != nil {
		combinableCount++
	}
	if req.MostLikelyFixEta != nil {
		combinableCount++
	}
	if req.WorstCaseFixEta != nil {
		combinableCount++
	}
	if req.RelatedCaseID != nil {
		combinableCount++
	}
	if req.AutocloseHoldUntil != nil {
		combinableCount++
	}
	if req.WorkaroundProvided != nil {
		combinableCount++
	}
	const fieldList = "state, severity, workState, watchList, assigneeEmail, parentId, acknowledge, markFixIssued, " +
		"subject, description, deploymentId, deployedProductId, bestCaseFixEta, mostLikelyFixEta, " +
		"worstCaseFixEta, relatedCaseId, autocloseHoldUntil, or workaroundProvided"
	if exclusiveCount == 0 && combinableCount == 0 {
		return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "at least one of " + fieldList + " must be provided"}
	}
	if exclusiveCount > 1 || (exclusiveCount == 1 && combinableCount > 0) {
		return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "state, severity, workState, watchList, addWatchers/removeWatchers, assigneeEmail, parentId, acknowledge, and markFixIssued cannot be combined with each other or with any other field in the same request"}
	}
	// resolutionCode/cause/closeNotes ride along with a state change only --
	// same restriction sn_case_service.go's own UpdateCase enforces
	// (snResolutionStates: closed or solution_proposed only). They have no
	// meaning attached to a severity or workState change, and no meaning at
	// all without a state change in the same request. This must run before
	// the branch dispatch below: neither exclusiveCount nor combinableCount
	// counts these three fields at all (found by CodeRabbit review on
	// PR #1986), so a request like {assigneeEmail, resolutionCode} or
	// {subject, closeNotes} would otherwise sail past both checks above and
	// have its resolution fields silently dropped by whichever branch
	// handles the other field, never validated or written.
	if req.ResolutionCode != nil || req.Cause != nil || req.CloseNotes != nil {
		if req.State == nil {
			return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "resolutionCode, cause, and closeNotes are only allowed when state is also provided"}
		}
		if *req.State != domain.CaseStateClosed && *req.State != domain.CaseStateSolutionProposed {
			return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "resolutionCode, cause, and closeNotes are only allowed when state is closed or solution_proposed"}
		}
	}
	// ActorEmail is only meaningful on the MarkFixIssued branch today -- the
	// only UpdateCase field an M2M-only caller (no forwarded end-user
	// identity) can reach on the Postgres data source. Reject it combined
	// with anything else rather than silently ignoring it.
	if req.ActorEmail != nil && req.MarkFixIssued == nil {
		return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "actorEmail is only allowed when markFixIssued is also provided"}
	}
	// AdminReopen/ReopenReason ride along with a state change only, same
	// restriction as resolutionCode/cause/closeNotes just above -- see
	// UpdateCaseRequest.AdminReopen's own doc comment for what they do and
	// who is trusted to set them.
	if req.AdminReopen != nil && req.State == nil {
		return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "adminReopen is only allowed when state is also provided"}
	}
	if req.ReopenReason != nil && (req.AdminReopen == nil || !*req.AdminReopen) {
		return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "reopenReason is only allowed when adminReopen is true"}
	}
	if req.WatchList != nil {
		return s.updateCaseWatchList(ctx, req)
	}
	if len(req.AddWatchers) > 0 || len(req.RemoveWatchers) > 0 {
		return s.updateCaseWatchDelta(ctx, req)
	}
	if len(req.AssigneeEmail) > 0 {
		return s.updateCaseAssignee(ctx, req)
	}
	if req.ParentID != nil {
		return s.updateCaseParent(ctx, req)
	}
	if req.Acknowledge != nil {
		if !*req.Acknowledge {
			return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "acknowledge only accepts true"}
		}
		return s.acknowledgeCase(ctx, req)
	}
	// MarkFixIssued is mutually exclusive with every other field (exclusiveCount
	// above) and has its own persistence path (work_item.fix_issued_on, a
	// pre-existing base-schema column also csm-sync-service's mapping target
	// for u_fix_issued) entirely separate from every other UpdateCase branch --
	// split out into its own branch with an early return for the same reason
	// WatchList/AssigneeEmail/ParentID/Acknowledge are, just above.
	if req.MarkFixIssued != nil {
		if !*req.MarkFixIssued {
			return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "markFixIssued must be true; unmarking a case's fix as issued is not supported"}
		}
		return s.updateCaseMarkFixIssued(ctx, req)
	}
	if combinableCount > 0 {
		return s.updateCaseFields(ctx, req)
	}

	if req.State != nil && !validCaseState[*req.State] {
		return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "state contains invalid value: " + string(*req.State)}
	}
	if req.Severity != nil && !validCaseSeverity[*req.Severity] {
		return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "severity contains invalid value: " + string(*req.Severity)}
	}
	if req.WorkState != nil && !validCaseWorkState[*req.WorkState] {
		return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "workState contains invalid value: " + string(*req.WorkState)}
	}
	if req.Cause != nil && !validCaseCause[*req.Cause] {
		return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "cause contains invalid value: " + string(*req.Cause)}
	}

	// before is the case's full view immediately prior to this update — used
	// to detect a genuine state/workState change (a caller re-PATCHing the
	// case's current state must not send every watcher a false "status
	// changed" notification, nor gain a spurious activity-feed entry, the
	// same guard snCaseService.UpdateCase already applies) and, on a genuine
	// state change, to build case.status_changed's payload
	// (Recipients/ProjectID/etc. — see publishStatusChangedEvent). Fetched
	// whenever either field is set, regardless of s.publisher: previously
	// this was skipped entirely when nothing could possibly publish, but
	// the activity-feed write below needs it either way, unlike the
	// publish-only concern this comment used to describe alone. A fetch
	// failure here is logged and treated as "skip the publish/activity
	// entry," not a failed update: the case update itself does not depend
	// on this.
	var before *domain.CaseView
	var beforeErr error
	if req.State != nil || req.WorkState != nil {
		if cv, err := s.GetCaseByID(ctx, req.ID); err != nil {
			beforeErr = err
			slog.ErrorContext(ctx, "update case: enrich case for case.status_changed publish/activity failed", "caseId", req.ID)
		} else {
			before = &cv
		}
	}

	// isInternalCaller resolves once and is reused below (the
	// resolutionCode/cause/closeNotes requirement) rather than calling
	// ResolveScope twice for the same request. "Internal" is
	// scope.Unrestricted OR scope.HasInternalAccess, not just Unrestricted
	// alone -- see the resolutionCode block's own doc comment below for why
	// (a mixed-identity caller). A ResolveScope failure conservatively
	// resolves to internal for the resolutionCode/cause/closeNotes
	// requirement below (failing to internal there means requiring MORE
	// from the caller, never less) -- but that same fallback would be the
	// wrong direction for the state-transition guard just below, which
	// selects a MORE PERMISSIVE table for an internal caller: an external
	// caller whose scope can't be resolved must not be silently checked
	// against the internal table. A request that is changing state returns
	// the scope error directly instead of guessing.
	isInternalCaller := true
	if scope, err := s.access.ResolveScope(ctx); err == nil {
		isInternalCaller = scope.Unrestricted || scope.HasInternalAccess
	} else if req.State != nil {
		return domain.UpdateCaseResponse{}, err
	}

	// adminReopen is set inside the state-transition guard just below and
	// reused further down to skip the SLA-engine and status-changed-event
	// side effects a reopen-from-closed must not trigger (no clock to
	// resume, no "status changed" email) -- declared here so both reads are
	// in scope regardless of which branch below set it.
	var adminReopen bool

	// State-transition guard: until this was added, entity-service only
	// validated that a requested state was a real enum value (validCaseState,
	// above), never that moving to it from the case's current state was a
	// legal transition for the caller's own tier -- so a customer-facing BFF
	// forwarding a caller's own stateKey unchecked (as apps/customer-portal's
	// backend did before its own BFF-level fix) could move any case to any
	// state. This is the Postgres data source's own enforcement of the same
	// rule ServiceNow's real instance already applies natively via its own
	// workflow (the legacy ALLOWED_STATE_TRANSITIONS/SUPERUSER_STATE_TRANSITIONS
	// scoped-app tables this file's caseStateTransitionsExternal/Internal
	// port) -- sn_case_service.go needs no equivalent check of its own, since
	// ServiceNow's own business rules already reject an illegal transition
	// server-side. A before fetch failure (before == nil, or a case with no
	// State of its own type) can't confirm the current state, so this fails
	// closed rather than silently allowing an unverified transition. A real
	// GetCaseByID error (a missing case, a transient read failure) is
	// returned as-is rather than papered over with a generic "unable to
	// verify" validation error, so a nonexistent case still answers 404
	// rather than a misleading 400. A no-op re-PATCH (the requested state
	// already equals the current one) is exempt -- it isn't a transition at
	// all, just confirms the status quo, and is already handled a few lines
	// below as "no genuine change, don't publish/log it either."
	if req.State != nil {
		if before == nil {
			if beforeErr != nil {
				return domain.UpdateCaseResponse{}, beforeErr
			}
			return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "unable to verify the case's current state; try again"}
		}
		if before.State == nil {
			return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "unable to verify the case's current state; try again"}
		}
		// The auto-closure workflow (see withAutoclosureActor) closes a ticket
		// that has sat in Awaiting Info after its reminders; no staff table
		// lists that move, so it is the one transition allowed past the table.
		_, byAutoclosure := autoclosureActorFromContext(ctx)
		autoclosureClose := byAutoclosure && *req.State == domain.CaseStateClosed &&
			(*before.State == domain.CaseStateAwaitingInfo || *before.State == domain.CaseStateSolutionProposed)
		// adminReopen is the one other transition allowed past the table --
		// req.AdminReopen, set only by apps/csm-portal/backend after its own
		// PermAdmin check (see UpdateCaseRequest.AdminReopen), moving a
		// closed case to any other state. isInternalCaller alone is NOT
		// enough: it only distinguishes WSO2 staff from an external/customer
		// caller, so any internal user (not just an admin) with a valid
		// token could otherwise call this endpoint directly and set
		// AdminReopen themselves, bypassing the portal's own PermAdmin
		// check entirely -- CodeRabbit-caught gap in an earlier revision of
		// this change. The actual admin-role decision is made once, by the
		// portal backend; this additionally requires the caller's own
		// client id to BE the portal backend's configured client id
		// (s.csmPortalClientID, the same identity mayListDeletedAttachments
		// already trusts for an equivalent admin-only override), so no
		// other caller of this same domain.UpdateCaseRequest -- whatever
		// its own access level -- can ever reach this bypass on its own.
		// The non-empty check guards against an unset csmPortalClientID
		// (empty string) matching an equally-empty/unset caller client id.
		// It only ever applies to a case that is actually closed -- it
		// grants no bypass for any other transition.
		//
		// Scoped to work_item type "case" only -- CaseRepository.UpdateCase's
		// reopen_reason column write (updateCaseQuery) only exists on the
		// "case" extension table, not the other four case-like types'
		// (engagement/service_request/security_report_analysis/
		// announcement, see caseLikeExtensionUpdate). Rejected explicitly
		// here rather than silently reaching the repository and having
		// ReopenReason just disappear unpersisted -- CodeRabbit-caught gap:
		// an admin reopening one of those other types would otherwise get a
		// 200 with no signal their reason was never saved.
		if req.AdminReopen != nil && *req.AdminReopen && before.Type != nil && *before.Type != "case" {
			return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "adminReopen is only supported for cases"}
		}
		adminReopen = isInternalCaller && req.AdminReopen != nil && *req.AdminReopen &&
			s.csmPortalClientID != "" && auth.IdentityFromContext(ctx).ClientID == s.csmPortalClientID &&
			*before.State == domain.CaseStateClosed && *req.State != domain.CaseStateClosed
		if *before.State != *req.State && !autoclosureClose && !adminReopen && !isValidCaseStateTransition(isInternalCaller, *before.State, *req.State) {
			return domain.UpdateCaseResponse{}, &apierror.ValidationError{
				Msg:  fmt.Sprintf("state cannot move from %q to %q", string(*before.State), string(*req.State)),
				Code: "case_invalid_state_transition",
			}
		}
	}

	// Dual-write only: closing (or proposing a solution for) a plain "case"
	// requires all three resolution fields -- but only for an INTERNAL
	// caller (WSO2 staff). The mirrored ServiceNow write enforces this too;
	// enforcing it here keeps the stores from diverging (a Postgres-only
	// close with no resolution data can never be mirrored). Plain Postgres
	// mode keeps its current, looser behaviour.
	//
	// Scoped to type == "case" specifically -- found live as a real bug:
	// closing an engagement/service_request/security_report_analysis/
	// announcement (the other four case-like work_item types, see
	// "Case-like work_item types" elsewhere in this codebase) hit this same
	// requirement even though the webapp's own close flow for those types
	// never collects these fields. They may still send them -- every type
	// but announcement has resolution_code since migration 0184 -- they are
	// just not required, as ServiceNow leaves them empty on most closed
	// records of those types. A fetch
	// failure above (before == nil) can't confirm the type, so this still
	// conservatively requires the fields rather than silently exempting a
	// case whose type just couldn't be read.
	//
	// Also scoped to an internal caller -- found live as a second, related
	// bug: resolutionCode/cause are WSO2's own case-resolution taxonomy
	// (e.g. "Product Bug", "Infrastructure Network"), support-engineer
	// vocabulary a customer closing their own case was never meant to
	// classify their issue with. The Customer Portal's own close dialog
	// should never ask an external caller for this -- only an internal
	// (WSO2 staff) caller closing a case should be required to supply it.
	//
	// "Internal" is scope.Unrestricted OR scope.HasInternalAccess, not just
	// Unrestricted alone -- a caller whose email also carries an active
	// EXTERNAL "user" row (a mixed identity) resolves to a non-Unrestricted,
	// project-scoped AccessScope under accessService.scopeForUser's own
	// "external wins" rule for data-VISIBILITY scoping, but is still
	// genuinely WSO2 staff and must still be required to classify the
	// case -- see AccessScope.HasInternalAccess's own doc comment (a
	// CodeRabbit-caught gap in an earlier version of this fix, which used
	// Unrestricted alone and let such a caller bypass the requirement). A
	// ResolveScope failure here can't confirm the caller is external, so it
	// conservatively keeps requiring the fields, same posture as the type
	// check just above.
	//
	// An external caller is not simply exempted, either -- a second
	// CodeRabbit-caught gap: the comment above this block already asserts
	// "the mirrored data source enforces this too", i.e. ServiceNow's own
	// case-closure workflow genuinely requires these fields (confirmed via
	// snResolutionCodeKey/snCauseKey, which both exist and both already
	// cover the two defaults used below). Leaving them nil for an external
	// caller would make the best-effort, asynchronous ServiceNow mirror
	// write fail outright, leaving the mirrored case open/unresolved while
	// Postgres shows it closed -- the exact divergence this requirement
	// exists to prevent. So a missing field is defaulted instead of
	// skipped: "solved by customer" / "unknown cause" / a generic note are
	// real, valid values on both sides, not nulls -- sparing the customer
	// an internal-classification question they can't answer while still
	// keeping both stores in sync.
	//
	// REVERSED 2026-10-13: the three lines above were the whole rationale
	// for defaulting instead of leaving the fields nil, and that rationale
	// is being deliberately overridden, not found wrong. Product decision:
	// CSM must stop fabricating resolutionCode/cause/closeNotes values on a
	// customer's own close -- "solved by customer"/"unknown"/a canned note
	// are not things the customer said, and per a human operator's direct
	// recollection of the prior Ballerina-entity + Ballerina-customer-portal-
	// backend era, ServiceNow apparently never required these fields from a
	// customer-initiated close at all, so this restores that looser
	// behaviour rather than inventing new product behaviour. An external
	// close with none of the three fields supplied now proceeds with all
	// three nil, both in Postgres and in whatever reaches the async
	// ServiceNow mirror (see the dispatch below, which already omits
	// resolutionCode/cause/closeNotes from the mirror payload entirely
	// whenever all three are nil -- this was already a valid prior state,
	// e.g. an internal caller patching workState with no state change).
	//
	// This explicitly REVERSES the CodeRabbit-caught gap recorded just
	// above, including the identity-based fix that followed it in
	// production (case CS0378899: ServiceNow's scripted API rejected these
	// exact default values outright under the external caller's own
	// identity, "resolutionCode, cause, and closeNotes cannot be provided
	// by this user" -- fixed by mirroring as the integration's own M2M
	// identity whenever this block had just defaulted the fields,
	// snFieldPatcher's asSystemUser).
	//
	// CodeRabbit-caught gap in THIS revision, fixed before merge: removing
	// the defaulting did not, by itself, stop an external caller from
	// supplying resolutionCode/cause/closeNotes EXPLICITLY -- and combined
	// with asSystemUser, an explicitly-supplied value would now be written
	// to Postgres and mirrored to ServiceNow under the integration's own
	// system identity, successfully bypassing the very "this is WSO2's
	// internal classification, not a customer's to set" rule
	// CS0378899's own error message enforces. Before this fix, the
	// pre-existing code path had the opposite, accidental protection: an
	// external caller's own explicit value was previously mirrored under
	// THEIR OWN identity (asSystemUser didn't exist yet) and ServiceNow
	// itself would refuse it -- a protection that would have silently
	// disappeared the moment asSystemUser started covering this case too.
	// External callers are therefore refused outright, below, the moment
	// they supply any of the three fields for a close/solution_proposed --
	// never silently dropped, never defaulted, never accepted and
	// mirrored under a system identity. This refusal runs BEFORE
	// s.repo.UpdateCase, so a rejected request writes nothing to Postgres
	// either -- values ServiceNow would never have accepted must not get a
	// chance to exist in Postgres first and be "mirror pending" for ever.
	//
	// Whether ServiceNow's scripted API genuinely still requires these
	// three fields at all for a customer-identity close has NOT been
	// independently re-verified against a live ServiceNow tenant as part of
	// this change -- that verification is a known, explicit follow-up being
	// done separately. If SN does still hard-require them, the async mirror
	// write for an external close with no resolution fields will fail (same
	// failure mode the original comment warned about), surfacing as a
	// growing sn_writeback_failures backlog rather than a loud error here,
	// since this path is best-effort/async by design (see the "Best-effort
	// ServiceNow mirror write" comment on the dispatch block below).
	if s.snWriteback != nil && req.State != nil && (*req.State == domain.CaseStateClosed || *req.State == domain.CaseStateSolutionProposed) {
		if before == nil || before.Type == nil || *before.Type == "case" {
			if isInternalCaller {
				if req.ResolutionCode == nil || req.Cause == nil || req.CloseNotes == nil || strings.TrimSpace(*req.CloseNotes) == "" {
					return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "resolutionCode, cause, and closeNotes are required when state is closed or solution_proposed"}
				}
			} else if req.ResolutionCode != nil || req.Cause != nil || req.CloseNotes != nil {
				// External (customer) caller supplying any of the three
				// explicitly: refused, not accepted. See this block's own
				// doc comment above for why -- this is WSO2's internal
				// resolution taxonomy, never the customer's to set,
				// regardless of what identity a mirror write would later
				// run as.
				return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "resolutionCode, cause, and closeNotes are not allowed for external callers"}
			}
			// External (customer) caller supplying none of the three: no
			// requirement and no defaulting. See this block's own doc
			// comment above (2026-10-13) for why the prior auto-defaulting
			// was removed.
		}
	}

	// actorEmail/actorID are resolved best-effort, not required, since this
	// branch has never required an authenticated caller before now (no
	// permission model exists for Postgres-side case mutations yet -- see
	// updateCaseAssignee's own doc comment) and must not start rejecting a
	// caller who omits x-user-id-token just because this data source can
	// now also log field changes to work_item_activity and stamp who closed
	// a case. actorID is who the repository stamps onto closed_by_user_id
	// when this update's own state transitions to closed -- resolved here,
	// from the caller's token, never taken from the request body (see
	// CaseRepository.UpdateCase's own interface doc comment).
	var actorEmail string
	var actorID *string
	if actor, err := s.resolveActor(ctx); err == nil {
		actorEmail = actor.Email
		if actor.ID != "" {
			actorID = &actor.ID
		}
	} else if systemEmail, ok := autoclosureActorFromContext(ctx); ok {
		// The auto-closure workflow has no user token; it acts as the system user.
		actorEmail = systemEmail
		if u, uErr := s.userRepo.GetUserByEmail(ctx, systemEmail); uErr == nil && u.ID != "" {
			actorID = &u.ID
		}
	} else if systemName, ok := systemActorFromContext(ctx); ok {
		actorEmail = systemName
	}

	// oldSeverity is the case's severity immediately before this update —
	// accurate even under a concurrent update to the same case, since the
	// repository locks the row before reading it whenever req.Severity is
	// set (see CaseRepository.UpdateCase's own doc comment). Only meaningful
	// when req.Severity != nil; otherwise it's just the unchanged severity.
	// Severity's LOW/S4-boundary time-card billable recompute (and, for
	// AddCaseTag, the "patch" tag override) now happens inside
	// CaseRepository.UpdateCase/AddCaseTag's own transactions, under the
	// same row lock as the write that triggers it -- see
	// recomputeTimeCardsBillable's own doc comment for why. Nothing to call
	// from here anymore.
	c, oldSeverity, committedPrevState, err := s.repo.UpdateCase(ctx, req, actorID)
	if err != nil {
		return domain.UpdateCaseResponse{}, err
	}

	// Deliberately independent of s.publisher (never touches Event Hub) --
	// same reasoning snCaseService's own applyCaseStateSLAEffects call site
	// gives (SLAEngineService.ApplyCaseStateEffects' own doc comment): a
	// deployment without Event Hub configured must not lose SLA
	// pause/resume/completion as a side effect. req.State != nil alone is
	// enough, not a genuine-change check -- every effect
	// ApplyCaseStateEffects applies is idempotent, so a caller re-PATCHing
	// the case's own current state just redundantly re-applies the same
	// effect harmlessly. This is a real, live-observed gap this fixes: the
	// Postgres/dual-write path never paused/resumed/completed workaround or
	// resolution clocks on any state transition at all before now.
	//
	// !adminReopen: a closed case has no open clocks left to pause/resume --
	// they were all force-completed when it closed -- so there is nothing
	// for this to do on an admin reopen, by design (see
	// UpdateCaseRequest.AdminReopen's own doc comment).
	if s.slaEngine != nil && req.State != nil && c.State != nil && !adminReopen {
		s.slaEngine.ApplyCaseStateEffects(ctx, req.ID, *c.State)
	}

	// Activity-feed logging follows the write, same as event publishing
	// below -- see CaseRepository.RecordCaseFieldChangeActivity's own doc
	// comment for why this table needed a write path at all on this data
	// source. State/Severity/WorkState are mutually exclusive on this
	// request (fieldCount above), so at most one of these three fires.
	if req.State != nil && before != nil && derefState(before.State) != *req.State {
		s.recordFieldChangeActivity(ctx, req.ID, "state", caseStateDisplayLabel[derefState(before.State)], caseStateDisplayLabel[*req.State], actorEmail)
	}
	if req.Severity != nil && c.Severity != nil && derefSeverity(oldSeverity) != *c.Severity {
		s.recordFieldChangeActivity(ctx, req.ID, "severity", humanizeSnakeCase(string(derefSeverity(oldSeverity))), humanizeSnakeCase(string(*c.Severity)), actorEmail)
	}
	if req.WorkState != nil && before != nil && c.WorkState != nil && derefWorkState(before.WorkState) != *c.WorkState {
		s.recordFieldChangeActivity(ctx, req.ID, "work_state", humanizeSnakeCase(string(derefWorkState(before.WorkState))), humanizeSnakeCase(string(*c.WorkState)), actorEmail)
	}

	// Event publishing follows the write, not DATA_SOURCE -- see
	// publishCaseCreatedEvent's own doc comment for why: whatever mode
	// actually recorded this change in Postgres is the one that should
	// notify about it, so a future data-source change doesn't silently stop
	// notifications from firing. State/Severity are mutually exclusive on
	// this request (fieldCount above), so at most one of these two fires.
	//
	// !adminReopen: an admin reopen must not send a "status changed" email
	// to the case's watchers -- see UpdateCaseRequest.AdminReopen's own doc
	// comment.
	if req.State != nil && before != nil && derefState(before.State) != *req.State && !adminReopen {
		if label, ok := caseStateDisplayLabel[*req.State]; ok {
			before.WatchList = s.filterActiveWatchListUsers(ctx, *before, before.WatchList)
			publishStatusChangedEvent(ctx, s.publisher, s.AccountDefaultWatcherEmails, req.ID, label, *before)
		}
	}
	if req.Severity != nil && c.Severity != nil && derefSeverity(oldSeverity) != *c.Severity {
		if cv, err := s.GetCaseByID(ctx, req.ID); err != nil {
			slog.ErrorContext(ctx, "update case: enrich case for case.severity_changed publish failed", "caseId", req.ID)
		} else {
			// Clocks are revised BEFORE the publish below, not after -- same
			// race this package's own createCasePostgres/createCaseSNFirst
			// ordering avoids for case.created: csm-notification-service
			// reacts to case.severity_changed by re-registering its own
			// clocks from entity-service's current state, and a publish that
			// goes out before ReviseCaseClocks commits can read the OLD
			// clocks back. Deliberately independent of s.publisher -- see
			// reviseCaseSLAClocks' own doc comment (sn_case_service.go) for
			// why revising SLA clocks must not depend on Event Hub being
			// configured. A real, live-observed gap this fixes: the
			// Postgres/dual-write path never cancelled a case's old-severity
			// clocks and registered fresh ones on a severity change at all
			// before now, so they kept running against durations that no
			// longer applied to the case's real severity.
			if s.slaEngine != nil {
				projectID := ""
				if cv.ProjectDetails != nil {
					projectID = cv.ProjectDetails.ID
				}
				s.slaEngine.ReviseCaseClocks(ctx, req.ID, c.Severity, projectID)
				// ReviseCaseClocks' own replacement clocks always start
				// IN_PROGRESS, with no awareness of the case's current
				// state -- a case already paused (Awaiting Info/Solution
				// Proposed) at the moment its severity changes would
				// otherwise get fresh workaround/resolution clocks that
				// immediately start counting down unpaused, producing a
				// false breach later. Re-applying ApplyCaseStateEffects
				// against the case's already-known current state (State is
				// mutually exclusive with Severity on one request, so cv's
				// State here is unaffected by this update) re-pauses them
				// to match reality; a harmless no-op when the case isn't
				// currently paused.
				if cv.State != nil {
					s.slaEngine.ApplyCaseStateEffects(ctx, req.ID, *cv.State)
				}
			}
			cv.WatchList = s.filterActiveWatchListUsers(ctx, cv, cv.WatchList)
			publishSeverityChangedEvent(ctx, s.publisher, s.AccountDefaultWatcherEmails, s.AccountSRETeam, req.ID, string(derefSeverity(oldSeverity)), string(*c.Severity), cv)
		}
	}

	// Best-effort ServiceNow mirror write, DATA_SOURCE=postgres-servicenow-dual-write
	// only (snWriteback/snMirror are both nil otherwise — see
	// NewCaseServiceWithSNWriteback's own doc comment). Postgres has already
	// committed by this point; this fires after, asynchronously, and never
	// affects this response. UPDATE stays Postgres-first/async — unlike
	// CreateCase (see that method's own doc comment for why create is
	// SN-first/synchronous instead): a failed async mirror write here just
	// means ServiceNow's copy of an EXISTING, already-created case is stale
	// on one field until retried by hand, not a permanent orphan the way a
	// failed async case CREATE would be.
	//
	// Covers State/Severity/WorkState — fieldCount above guarantees at most
	// one of the three is set on req, so exactly one of these three branches
	// ever fires per call. State/Severity joined this mirror later than
	// WorkState did: snCaseService.UpdateCase (the ServiceNow-mode method
	// WorkState originally mirrored through) performs a live GetCaseByID
	// read against ServiceNow before its PATCH whenever State or Severity is
	// set, which this mode must never do. patchCaseFields (sn_case_service.go)
	// is the fix — a bare PATCH with none of UpdateCase's read/no-op-detection/
	// event-publish behavior — reached here through the snFieldPatcher
	// interface rather than the full snMirror.UpdateCase this method used to
	// call for WorkState. Each branch builds its own single-field mirror
	// request/payload rather than forwarding req itself, so this can never
	// accidentally carry a second field into the mirror call.
	if s.snWriteback != nil {
		if patcher, ok := s.snMirror.(snFieldPatcher); ok {
			switch {
			// Same no-op exemption as the state-transition guard above: a
			// caller resending the state the case is already in (a
			// documented read-then-write race, or a retry/double-click)
			// isn't a transition, so there is nothing for the mirror to
			// apply either. Without this guard the mirror PATCHed the
			// downstream data source with the unchanged state every time,
			// which its own workflow has no "transition to self" entry for
			// and rejects identically on every attempt -- a steady stream
			// of permanently unretried sn_writeback_failures rows for a
			// state that never actually changed.
			case req.State != nil && stateChangeCommitted(committedPrevState, before, *req.State):
				state := *req.State
				// Only mirror a genuine state change, matching the
				// activity-log/publish guards just above (before != nil &&
				// derefState(before.State) != *req.State) -- before is
				// guaranteed non-nil here whenever req.State != nil (the
				// state-transition guard earlier in this function already
				// returns before this point otherwise). Without this, a
				// no-op re-PATCH (the case already in the requested state)
				// still dispatched a PATCH that asked the downstream data
				// source to move the case to the state it's already in --
				// a self-transition most of that system's own workflows
				// don't list as a legal move from that state (observed
				// live: "Invalid transition from 'Waiting On WSO2' to
				// stateKey 1003. Allowed transitions: Closed.", stateKey
				// 1003 being Waiting On WSO2 itself), recorded as a
				// dual-write failure for a change that was never a real
				// transition in the first place. This also closes the
				// specific race applyCustomerReplyStateTransition's own
				// KNOWN GAP describes: two near-simultaneous customer
				// replies can both read the case as Awaiting Info/Solution
				// Proposed and both call UpdateCase with the same target
				// state before either write commits. The pre-write
				// `before` read above cannot close that race (both calls
				// see the old state); stateChangeCommitted therefore
				// prefers the previous state the repository read under the
				// row lock, so only the call whose write actually changed
				// the state dispatches the mirror.
				{
					// closed/solution_proposed must carry resolutionCode,
					// cause and closeNotes to the mirror: the downstream
					// data source rejects the transition without all
					// three. Postgres has already stored them above.
					var resolution *caseResolutionFields
					payload := map[string]any{"id": req.ID, "state": state}
					if req.ResolutionCode != nil || req.Cause != nil || req.CloseNotes != nil {
						resolution = &caseResolutionFields{Code: req.ResolutionCode, Cause: req.Cause, CloseNotes: req.CloseNotes}
						payload["resolutionCode"], payload["cause"], payload["closeNotes"] = req.ResolutionCode, req.Cause, req.CloseNotes
					}
					// asSystemUser's condition is kept exactly as it was when
					// introduced (case CS0378899) -- !isInternalCaller &&
					// resolution != nil -- but the validation block above now
					// refuses any external caller who supplies a non-nil
					// resolutionCode/cause/closeNotes outright, before this
					// code ever runs. So in practice, by the time control
					// reaches here, an external caller's resolution is always
					// nil (nothing to mirror, asSystemUser evaluates false) and
					// an internal caller's is handled by the isInternalCaller
					// branch (asSystemUser also false: they mirror under their
					// own identity, as always). This condition is deliberately
					// NOT simplified to `false` or removed: it is the one
					// remaining guard against resolution ever reaching this
					// dispatch as non-nil for a non-internal caller through
					// some future code path that bypasses the validation
					// block above -- keeping it is cheap insurance against
					// silently reintroducing the exact bypass CodeRabbit
					// caught (mirroring a customer-supplied resolution value
					// under a system identity that lets it slip past
					// ServiceNow's own rejection of it).
					asSystemUser := !isInternalCaller && resolution != nil
					s.snWriteback.Dispatch(ctx, "case", req.ID, "update",
						payload,
						func(writeCtx context.Context) error {
							_, err := patcher.patchCaseFields(writeCtx, req.ID, &state, nil, nil, nil, resolution, asSystemUser)
							return err
						},
					)
				}
			case req.Severity != nil:
				severity := *req.Severity
				s.snWriteback.Dispatch(ctx, "case", req.ID, "update",
					map[string]any{"id": req.ID, "severity": severity},
					func(writeCtx context.Context) error {
						_, err := patcher.patchCaseFields(writeCtx, req.ID, nil, &severity, nil, nil, nil, false)
						return err
					},
				)
			case req.WorkState != nil:
				workState := *req.WorkState
				s.snWriteback.Dispatch(ctx, "case", req.ID, "update",
					map[string]any{"id": req.ID, "workState": workState},
					func(writeCtx context.Context) error {
						_, err := patcher.patchCaseFields(writeCtx, req.ID, nil, nil, &workState, nil, nil, false)
						return err
					},
				)
			}
		}
	}

	return domain.UpdateCaseResponse{
		Message: "Case updated successfully",
		Case: domain.UpdatedCase{
			ID:         c.ID,
			UpdatedOn:  c.UpdatedOn,
			State:      c.State,
			Severity:   c.Severity,
			WorkState:  c.WorkState,
			ResolvedOn: c.ResolvedOn,
		},
	}, nil
}

// validateWatchListProjectMembership rejects a watch-list update wholesale
// (never partially applied) if any of userIDs is neither an INTERNAL user
// (WSO2 staff, who watch cases across every project) nor a REGISTERED
// project_contact on the case's own project (the customer's own users, scoped
// to a project). Unlike an assignee, which is normally an internal engineer
// with no project_contact row at all, a watcher can be either kind; this check
// deliberately covers updateCaseWatchList only, not updateCaseAssignee.
// updateCaseWatchList calls it only with the NEWLY ADDED watchers (see
// newlyAddedWatcherIDs): ids already persisted on the case are not re-checked.
//
// The project-contact lookup runs first because it is the common case for
// customer watchers; the user lookup (for the INTERNAL check) only runs for
// ids that are not a registered contact. A rejection names the user by email,
// else display name -- never by raw id -- and a user id that resolves to no
// user at all gets a generic message.
//
// Takes the case's already-fetched CaseView rather than fetching it again --
// updateCaseWatchList already has it in hand. A case with no project linked
// (ProjectDetails is nil -- a documented, real state, not an error) has
// nothing to validate watchers against, so the check is skipped rather than
// rejecting every watch-list update on such a case.
//
// See filterActiveWatchListUsers/isActiveProjectWatcher for this same
// eligibility question asked again later, pre-send, against an already-
// persisted watch list rather than a new submission -- that one drops a
// now-ineligible watcher silently instead of rejecting a request.
func (s *caseService) validateWatchListProjectMembership(ctx context.Context, cv domain.CaseView, userIDs []string) error {
	if len(userIDs) == 0 {
		return nil
	}
	if cv.ProjectDetails == nil {
		return nil
	}
	for _, userID := range userIDs {
		contact, err := s.projectContactRepo.GetProjectContactByUserID(ctx, cv.ProjectDetails.ID, userID, "")
		if err == nil && contact.RegistrationState == "REGISTERED" {
			// A row existing isn't enough -- INVITED/RE-INVITED hasn't been
			// accepted yet and DEACTIVATED no longer applies. Same
			// REGISTERED-only bar AccessService.ResolveScope and
			// user_repo.go's own GrantsCaseAccess already apply (see
			// access_repo.go's registeredContactState).
			continue
		}
		var notFound *apierror.NotFoundError
		if err != nil && !errors.As(err, &notFound) {
			return err
		}

		// Not a registered contact of this project: acceptable only if the
		// user is internal staff.
		user, uerr := s.userRepo.GetUserDetail(ctx, userID)
		if uerr != nil {
			if errors.As(uerr, &notFound) {
				return &apierror.ValidationError{Msg: "one or more watch list users do not exist"}
			}
			return uerr
		}
		if user.UserType == domain.UserTypeInternal {
			continue
		}
		who := user.Email
		if who == "" {
			who = user.Name
		}
		if who == "" {
			who = "a requested watcher"
		}
		return &apierror.ValidationError{Msg: fmt.Sprintf("%s is neither an internal user nor a registered contact on this case's project", who)}
	}
	return nil
}

// filterActiveWatchListUsers keeps only the persisted watchers in watchList
// who are still eligible RIGHT NOW: INTERNAL staff, or a REGISTERED
// project_contact on cv's own project — the same two-part check
// validateWatchListProjectMembership applies when a watcher is first added,
// re-run here immediately before a case.* email goes out for an existing
// case (comment added, status/severity changed, case assigned — never case
// creation, where a just-requested watcher couldn't possibly have gone
// stale within the same request). A watcher who has since left the project
// (deactivated, or never finished registering) is silently dropped, logged
// at INFO — routine membership drift, not a validation error the way an
// invalid *new* watch-list submission is; they were a valid watcher once,
// this only stops emailing them from this point on.
//
// A case with no linked project (cv.ProjectDetails nil) has nothing to
// check against, so every entry passes through unfiltered, same as
// validateWatchListProjectMembership's own "nothing to validate" case. A
// repository error while checking a given watcher keeps that watcher rather
// than risk silently dropping a real recipient over a transient failure —
// the one place this function is NOT symmetric with
// validateWatchListProjectMembership, which fails the whole request on the
// same error: there is no request to fail here, only a best-effort
// notification about to go out regardless.
func (s *caseService) filterActiveWatchListUsers(ctx context.Context, cv domain.CaseView, watchList []domain.WatchListUser) []domain.WatchListUser {
	if cv.ProjectDetails == nil || len(watchList) == 0 {
		return watchList
	}
	active := make([]domain.WatchListUser, 0, len(watchList))
	for _, w := range watchList {
		if w.ID == "" {
			// No resolvable user id to check membership against at all --
			// passes through rather than being dropped for an unrelated
			// reason.
			active = append(active, w)
			continue
		}
		ok, err := s.isActiveProjectWatcher(ctx, cv.ProjectDetails.ID, w.ID)
		if err != nil {
			slog.ErrorContext(ctx, "case watch list: checking active project membership failed, keeping watcher", "caseId", cv.ID, "err", err)
			active = append(active, w)
			continue
		}
		if ok {
			active = append(active, w)
			continue
		}
		slog.InfoContext(ctx, "case watch list: dropping a persisted watcher no longer eligible (left the project, not internal staff)", "caseId", cv.ID)
	}
	return active
}

// isActiveProjectWatcher reports whether userID is still eligible to watch
// a case on projectID: either INTERNAL staff, or a REGISTERED project_contact
// on that project — the same two-part check validateWatchListProjectMembership
// applies inline for a watch-list edit, factored out here so
// filterActiveWatchListUsers can reuse it for a pre-send re-check instead.
func (s *caseService) isActiveProjectWatcher(ctx context.Context, projectID, userID string) (bool, error) {
	contact, err := s.projectContactRepo.GetProjectContactByUserID(ctx, projectID, userID, "")
	if err == nil && contact.RegistrationState == "REGISTERED" {
		return true, nil
	}
	var notFound *apierror.NotFoundError
	if err != nil && !errors.As(err, &notFound) {
		return false, err
	}
	user, uerr := s.userRepo.GetUserDetail(ctx, userID)
	if uerr != nil {
		if errors.As(uerr, &notFound) {
			return false, nil
		}
		return false, uerr
	}
	return user.UserType == domain.UserTypeInternal, nil
}

// newlyAddedWatcherIDs returns the entries of submitted that are not already
// persisted watchers on the case (current is the case's present watch list),
// comparing ids case-insensitively and preserving submitted's order. Locked
// entries count as existing too: they are the account's stakeholders,
// synthesized onto every read, and the portal echoes them back in the full
// list it submits on every Follow/Unfollow/Add. They are not something the
// caller is adding, and a stakeholder who is staff but not typed INTERNAL
// would otherwise block every edit.
func newlyAddedWatcherIDs(current []domain.WatchListUser, submitted []string) []string {
	existing := make(map[string]struct{}, len(current))
	for _, w := range current {
		if w.ID == "" {
			continue
		}
		existing[strings.ToLower(w.ID)] = struct{}{}
	}
	added := make([]string, 0, len(submitted))
	for _, id := range submitted {
		if _, ok := existing[strings.ToLower(id)]; ok {
			continue
		}
		added = append(added, id)
	}
	return added
}

// updateCaseWatchList implements UpdateCase's WatchList branch: replacing
// the case's watch list wholesale with req's user ids via
// CaseRepository.SetCaseWatchList. The account's named stakeholders are
// never part of this -- see addRequestedWatchers' own doc comment for why
// they're not persisted into work_item_watcher at all, on either the create
// or the update path: they're resolved fresh from the account row at
// publish time instead, so there is nothing here for a caller to "remove"
// in the first place, and no floor to silently re-add. An explicitly empty
// (non-nil) WatchList genuinely clears every persisted watcher.
func (s *caseService) updateCaseWatchList(ctx context.Context, req domain.UpdateCaseRequest) (domain.UpdateCaseResponse, error) {
	userIDs := *req.WatchList
	if err := validateUUIDs("watchList", userIDs); err != nil {
		return domain.UpdateCaseResponse{}, err
	}

	cv, err := s.GetCaseByID(ctx, req.ID)
	if err != nil {
		return domain.UpdateCaseResponse{}, err
	}

	// The submitted list is the full desired watch list (existing + new), so
	// only a newly added watcher is checked: someone already persisted on the
	// case stays valid to re-submit even if they have since stopped being a
	// registered contact. Removing them is the caller's explicit choice.
	if err := s.validateWatchListProjectMembership(ctx, cv, newlyAddedWatcherIDs(cv.WatchList, userIDs)); err != nil {
		return domain.UpdateCaseResponse{}, err
	}

	actor, err := s.resolveActor(ctx)
	if err != nil {
		return domain.UpdateCaseResponse{}, err
	}

	watchers, updatedOn, err := s.repo.SetCaseWatchList(ctx, req.ID, userIDs, actor.Email)
	if err != nil {
		return domain.UpdateCaseResponse{}, err
	}

	// Best-effort ServiceNow mirror write, DATA_SOURCE=postgres-servicenow-dual-write
	// only (snWriteback/snMirror are both nil otherwise -- see
	// NewCaseServiceWithSNWriteback's own doc comment). Postgres has already
	// committed by this point; this fires after, asynchronously, and never
	// affects this response. Safe to mirror by id -- case CREATE is
	// ServiceNow-first under this data source (createCaseSNFirst), so req.ID
	// IS the real ServiceNow sys_id round-tripped through sysidToUUID.
	// patchCaseWatchList (sn_case_service.go) is a bare PATCH with none of
	// snCaseService.UpdateCase's own read-before-write/event-publish
	// behavior, reached through the snWatchListPatcher interface, same
	// pattern as the State/Severity/WorkState mirror above.
	if s.snWriteback != nil {
		if patcher, ok := s.snMirror.(snWatchListPatcher); ok {
			mirrorUserIDs := append([]string(nil), userIDs...)
			s.snWriteback.Dispatch(ctx, "case", req.ID, "update",
				map[string]any{"id": req.ID, "watchList": mirrorUserIDs},
				func(writeCtx context.Context) error {
					_, err := patcher.patchCaseWatchList(writeCtx, req.ID, mirrorUserIDs)
					return err
				},
			)
		}
	}

	return domain.UpdateCaseResponse{
		Message: "Case updated successfully",
		Case: domain.UpdatedCase{
			ID:        req.ID,
			UpdatedOn: updatedOn,
			WatchList: watchers,
		},
	}, nil
}

// updateCaseWatchDelta implements UpdateCase's AddWatchers/RemoveWatchers
// branch: it adds and removes the named users against whatever watch list is
// stored when the transaction runs (CaseRepository.ChangeCaseWatchers), so a
// caller holding a stale copy of the list cannot drop a watcher another user
// added meanwhile -- the failure UpdateCase's WatchList (a wholesale replace)
// has. Only newly added users are checked for project membership, like the
// replace branch. The response carries the resulting full watch list.
func (s *caseService) updateCaseWatchDelta(ctx context.Context, req domain.UpdateCaseRequest) (domain.UpdateCaseResponse, error) {
	if err := validateUUIDs("addWatchers", req.AddWatchers); err != nil {
		return domain.UpdateCaseResponse{}, err
	}
	if err := validateUUIDs("removeWatchers", req.RemoveWatchers); err != nil {
		return domain.UpdateCaseResponse{}, err
	}
	removed := make(map[string]struct{}, len(req.RemoveWatchers))
	for _, id := range req.RemoveWatchers {
		removed[strings.ToLower(id)] = struct{}{}
	}
	for _, id := range req.AddWatchers {
		if _, both := removed[strings.ToLower(id)]; both {
			return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "addWatchers and removeWatchers must not name the same user: " + id}
		}
	}

	cv, err := s.GetCaseByID(ctx, req.ID)
	if err != nil {
		return domain.UpdateCaseResponse{}, err
	}
	if err := s.validateWatchListProjectMembership(ctx, cv, newlyAddedWatcherIDs(cv.WatchList, req.AddWatchers)); err != nil {
		return domain.UpdateCaseResponse{}, err
	}

	actor, err := s.resolveActor(ctx)
	if err != nil {
		return domain.UpdateCaseResponse{}, err
	}

	watchers, updatedOn, err := s.repo.ChangeCaseWatchers(ctx, req.ID, req.AddWatchers, req.RemoveWatchers, actor.Email)
	if err != nil {
		return domain.UpdateCaseResponse{}, err
	}

	// Best-effort ServiceNow mirror (dual-write only), same as the replace
	// branch. The mirror is a whole-list PATCH, so the list is read from the
	// stored watchers when the write runs, not taken from this request: two
	// changes to one case can commit in one order and be dispatched in
	// another, and a list captured here would let the earlier commit's list
	// overwrite the later one. It is the stored rows, not the response list,
	// because the response hides stored watchers the portal does not show (an
	// external user who is no longer a project contact), which a replace would
	// then drop in ServiceNow. The account's default stakeholders are resolved,
	// never stored, so they are not in it.
	if s.snWriteback != nil {
		if patcher, ok := s.snMirror.(snWatchListPatcher); ok {
			s.snWriteback.Dispatch(ctx, "case", req.ID, "update",
				map[string]any{"id": req.ID, "addWatchers": req.AddWatchers, "removeWatchers": req.RemoveWatchers},
				func(writeCtx context.Context) error {
					storedIDs, err := s.repo.CaseWatcherUserIDs(writeCtx, req.ID)
					if err != nil {
						return err
					}
					_, err = patcher.patchCaseWatchList(writeCtx, req.ID, storedIDs)
					return err
				},
			)
		}
	}

	return domain.UpdateCaseResponse{
		Message: "Case updated successfully",
		Case: domain.UpdatedCase{
			ID:        req.ID,
			UpdatedOn: updatedOn,
			WatchList: watchers,
		},
	}, nil
}

// updateCaseAssignee implements UpdateCase's AssigneeEmail branch: resolving
// the target user, writing work_item.assigned_to_id (migration 0039,
// already read by the assignedUserId search filter and GetCaseByID's own
// AssignedEngineer), and echoing the assignee back on both AssignedTo
// (ServiceNow-shaped) and AssignedToUser (the canonical reference, per that
// field's own doc comment). Unlike ServiceNow, this data source has no
// caller-role check to enforce here (no role/permission model exists for
// Postgres-side case mutations at all yet -- see AccessService's own "not
// yet wired" list) -- deliberately left unenforced rather than invented.
//
// req.AssigneeEmail is json.RawMessage to preserve a third state beyond
// set/omit: an explicit null clears the assignee (parseAssigneeEmail's
// isClear), skipping GetUserByEmail entirely (there is no email to
// resolve) and writing assigned_to_id = NULL via CaseRepository.
// UpdateCaseAssignee's now-nilable userID parameter.
func (s *caseService) updateCaseAssignee(ctx context.Context, req domain.UpdateCaseRequest) (domain.UpdateCaseResponse, error) {
	isClear, email, err := parseAssigneeEmail(req.AssigneeEmail)
	if err != nil {
		return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "assigneeEmail must be a JSON string or null"}
	}
	if !isClear && email == "" {
		return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "assigneeEmail must not be empty"}
	}

	var assignee domain.User
	if !isClear {
		assignee, err = s.userRepo.GetUserByEmail(ctx, email)
		if err != nil {
			return domain.UpdateCaseResponse{}, err
		}
	}
	actor, err := s.resolveActor(ctx)
	if err != nil {
		return domain.UpdateCaseResponse{}, err
	}

	// previousAssigneeName is best-effort DISPLAY data only, for the
	// activity-feed entry's old value below -- fetched before the write, so
	// it can lag under a genuine concurrent race (another call reassigning
	// the case between this read and the write below), but that only means
	// an activity entry's "old" value is stale, never a duplicate
	// publish/activity write. Left "" (rather than a literal "Unassigned"
	// placeholder) when there was no previous assignee, or on a fetch
	// failure: CaseActivitiesFeed.tsx/describeAuditEntry (csm-portal webapp)
	// already render a field-change entry with no "from" arrow at all when
	// previousValue is empty, which reads as "Assigned to: X" rather than
	// the confusing "Assigned to: Unassigned -> X".
	previousAssigneeName := ""
	if cv, err := s.GetCaseByID(ctx, req.ID); err != nil {
		slog.ErrorContext(ctx, "update case: enrich case for case.assigned activity failed", "caseId", req.ID)
	} else if cv.AssignedEngineer != nil {
		previousAssigneeName = cv.AssignedEngineer.Name
	}

	// changed is the ONLY signal that gates the publish/activity-log calls
	// below, and comes from the write itself (CaseRepository.
	// UpdateCaseAssignee's own atomic UPDATE...WHERE assigned_to_id IS
	// DISTINCT FROM...RETURNING), not a separate pre-write read -- two
	// concurrent requests assigning the same case to the same engineer
	// can't both observe "unchanged" (or both "changed") this way, unlike a
	// check-then-act GetCaseByID comparison, which could let both calls see
	// a stale "not yet assigned" state and both publish/mirror the same
	// no-op, sending watchers a duplicate "case assigned" notification
	// (CodeRabbit finding on PR #1989).
	var userID *string
	if !isClear {
		userID = &assignee.ID
	}
	updatedOn, changed, err := s.repo.UpdateCaseAssignee(ctx, req.ID, userID, actor.Email)
	if err != nil {
		return domain.UpdateCaseResponse{}, err
	}

	// assigneeName/assigneeEmail feed the activity log and case.assigned
	// publish below. On a clear there is no user to derive a name from --
	// "Unassigned" is a literal, display-only value for the activity feed's
	// "changed to" entry (matching how AssignEngineerDialog.tsx already
	// displays a blank assignee); assigneeEmail stays "" so
	// publishCaseAssigned's own existing `assigneeEmail == ""` guard skips
	// the publish for free, with no fabricated placeholder in the email slot.
	assigneeName := "Unassigned"
	assigneeEmail := ""
	if !isClear {
		assigneeName = strings.TrimSpace(assignee.FirstName + " " + assignee.LastName)
		if assigneeName == "" {
			assigneeName = assignee.Email
		}
		assigneeEmail = assignee.Email
	}

	// Event publishing/activity-feed logging both follow the write, not
	// DATA_SOURCE -- see publishCaseCreatedEvent's own doc comment for why.
	if changed {
		s.publishCaseAssigned(ctx, req.ID, assigneeName, assigneeEmail)
		s.recordFieldChangeActivity(ctx, req.ID, "assigned_to_id", previousAssigneeName, assigneeName, actor.Email)
	}

	// Best-effort ServiceNow mirror write, DATA_SOURCE=postgres-servicenow-dual-write
	// only -- same Postgres-first/async posture as updateCaseWatchList's own
	// mirror above. On a clear, patcher.patchCaseAssignee receives a nil
	// pointer rather than an empty string, since an empty string is
	// ambiguous with a genuinely empty value.
	if s.snWriteback != nil {
		if patcher, ok := s.snMirror.(snAssigneePatcher); ok {
			var mirrorEmail *string
			if !isClear {
				e := assignee.Email
				mirrorEmail = &e
			}
			s.snWriteback.Dispatch(ctx, "case", req.ID, "update",
				map[string]any{"id": req.ID, "assigneeEmail": mirrorEmail},
				func(writeCtx context.Context) error {
					return patcher.patchCaseAssignee(writeCtx, req.ID, mirrorEmail)
				},
			)
		}
	}

	resp := domain.UpdateCaseResponse{
		Message: "Case updated successfully",
		Case: domain.UpdatedCase{
			ID:        req.ID,
			UpdatedOn: updatedOn,
		},
	}
	if !isClear {
		resp.Case.AssignedTo = &domain.AssignedEngineerRef{ID: assignee.ID, Name: assigneeName, Email: &assignee.Email}
		resp.Case.AssignedToUser = domain.NewUserReference(assignee.ID, assignee.Email, assigneeName)
	}
	return resp, nil
}

// updateCaseMarkFixIssued implements UpdateCase's MarkFixIssued branch:
// stamping work_item.fix_issued_on via CaseRepository.MarkCaseFixIssued
// (first-write-wins -- a case whose fix is already marked issued succeeds as
// a no-op, echoing the existing timestamp rather than erroring). The
// ServiceNow mirror write is dispatched only when this call is the one that
// actually set fix_issued for the first time (alreadySet false) -- a repeat
// call on an already-marked case changed nothing in Postgres, so there is
// nothing new to mirror and dispatching again would just be redundant noise
// in sn_writeback_failures on every retry.
func (s *caseService) updateCaseMarkFixIssued(ctx context.Context, req domain.UpdateCaseRequest) (domain.UpdateCaseResponse, error) {
	if !*req.MarkFixIssued {
		return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "markFixIssued must be true; unmarking a case's fix as issued is not supported"}
	}

	fixIssued, alreadySet, err := s.repo.MarkCaseFixIssued(ctx, req.ID)
	if err != nil {
		return domain.UpdateCaseResponse{}, err
	}

	// req.ActorEmail, once the handler has verified it against the trusted
	// M2M client set, takes priority over resolveActorOrM2M's own fallback:
	// it names the real third-party integration that triggered this call
	// (e.g. one of several consumers behind csm-integration-service, each
	// mapped to its own email there), rather than csm-integration-service's
	// single shared service-to-service client id. Best-effort either way --
	// an unresolvable caller just skips the entry.
	if !alreadySet {
		actorEmail := ""
		if req.ActorEmail != nil {
			actorEmail = *req.ActorEmail
		} else if actor, err := s.resolveActorOrM2M(ctx); err == nil {
			actorEmail = actor.Email
		}
		s.recordFieldChangeActivity(ctx, req.ID, "fix_issued_on", "", fixIssued.UTC().Format(time.RFC3339), actorEmail)
	}

	if !alreadySet && s.snWriteback != nil {
		if patcher, ok := s.snMirror.(snFieldPatcher); ok {
			markFixIssued := true
			s.snWriteback.Dispatch(ctx, "case", req.ID, "update",
				map[string]any{"id": req.ID, "markFixIssued": true},
				func(writeCtx context.Context) error {
					_, err := patcher.patchCaseFields(writeCtx, req.ID, nil, nil, nil, &markFixIssued, nil, false)
					return err
				},
			)
		}
	}

	return domain.UpdateCaseResponse{
		Message: "Case updated successfully",
		Case: domain.UpdatedCase{
			ID:        req.ID,
			UpdatedOn: fixIssued,
			FixIssued: &fixIssued,
		},
	}, nil
}

// publishCaseAssigned mirrors snCaseService.publishCaseAssigned -- see that
// function's own doc comment for the full design rationale (Recipients is
// the case's watch list only, bounded by publishCaseAssignedTimeout).
// Unlike the ServiceNow version, this re-fetches the case AFTER the write:
// updateCaseAssignee's own pre-write GetCaseByID (above) exists only to
// detect the no-op case, not to reuse as a payload source, since
// cv.ProjectDetails/cv.WatchList don't change based on the assignment
// itself either way.
func (s *caseService) publishCaseAssigned(ctx context.Context, caseID, assigneeName, assigneeEmail string) {
	if s.publisher == nil || assigneeEmail == "" {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, publishCaseAssignedTimeout)
	defer cancel()

	cv, err := s.GetCaseByID(ctx, caseID)
	if err != nil {
		slog.ErrorContext(ctx, "update case: enrich case for case.assigned publish failed", "caseId", caseID)
		return
	}

	cv.WatchList = s.filterActiveWatchListUsers(ctx, cv, cv.WatchList)
	defaultWatchers := resolveCaseDefaultWatcherEmails(ctx, s.AccountDefaultWatcherEmails, cv, "update case")
	recipients := mergeUnique(watchListUserEmails(cv.WatchList), defaultWatchers)
	if len(recipients) == 0 {
		slog.InfoContext(ctx, "update case: case.assigned not published, case has no watchers to email", "caseId", caseID)
		return
	}

	// cv.ProjectDetails is nilable on this data source (unlike ServiceNow's
	// own CaseView, where it's always populated) -- see GetCaseByID's own
	// comment on why project/deployment joins are LEFT joins here.
	projectID := ""
	if cv.ProjectDetails != nil {
		projectID = cv.ProjectDetails.ID
	}

	payload, err := json.Marshal(events.CaseAssignedPayload{
		AssigneeName:  assigneeName,
		AssigneeEmail: assigneeEmail,
		ProjectID:     projectID,
		CaseID:        caseID,
		CaseNumber:    cv.Number,
		WSO2CaseID:    cv.InternalID,
		CaseTitle:     cv.Subject,
		Recipients:    recipients,
	})
	if err != nil {
		slog.ErrorContext(ctx, "update case: encode case.assigned payload failed", "caseId", caseID, "error", err)
		return
	}
	if err := s.publisher.Publish(ctx, events.TypeCaseAssigned, caseID, payload); err != nil {
		slog.ErrorContext(ctx, "update case: publish case.assigned failed", "caseId", caseID)
		return
	}
	slog.InfoContext(ctx, "update case: case.assigned published", "caseId", caseID)
}

// acknowledgeCase implements UpdateCase's Acknowledge branch: claiming the
// case for the calling engineer via CaseRepository.AcknowledgeCase's atomic
// "first write wins" semantics -- same idempotent contract
// domain.UpdateCaseRequest.Acknowledge's own doc comment documents for the
// ServiceNow data source. Like updateCaseAssignee, there is no caller-role
// check here (no Postgres-side permission model exists yet) -- deliberately
// unenforced rather than invented.
func (s *caseService) acknowledgeCase(ctx context.Context, req domain.UpdateCaseRequest) (domain.UpdateCaseResponse, error) {
	actor, err := s.resolveActor(ctx)
	if err != nil {
		return domain.UpdateCaseResponse{}, err
	}

	alreadyAcknowledged, ackBy, number, updatedOn, err := s.repo.AcknowledgeCase(ctx, req.ID, actor.ID, actor.Email)
	if err != nil {
		return domain.UpdateCaseResponse{}, err
	}

	// Only publish/mirror when this call is the one that actually claimed
	// it -- a repeat Acknowledge:true against an already-acknowledged case
	// changed nothing in Postgres, so there's nothing new to react to. See
	// snCaseService.publishCaseAcknowledged's own doc comment for the same
	// AlreadyAcknowledged distinction on the ServiceNow data source.
	if !alreadyAcknowledged {
		s.publishCaseAcknowledged(ctx, req.ID, ackBy.Name)
		s.recordFieldChangeActivity(ctx, req.ID, "acknowledged_by_user_id", "", ackBy.Name, actor.Email)
	}

	// Only mirror to ServiceNow when this call is the one that actually
	// claimed it -- a repeat Acknowledge:true against an already-acknowledged
	// case changed nothing in Postgres, so there's nothing new to mirror.
	if !alreadyAcknowledged && s.snWriteback != nil {
		if patcher, ok := s.snMirror.(snAcknowledgePatcher); ok {
			s.snWriteback.Dispatch(ctx, "case", req.ID, "update",
				map[string]any{"id": req.ID, "acknowledge": true},
				func(writeCtx context.Context) error {
					return patcher.patchCaseAcknowledge(writeCtx, req.ID)
				},
			)
		}
	}

	return domain.UpdateCaseResponse{
		Message: "Case updated successfully",
		Case: domain.UpdatedCase{
			ID:                  req.ID,
			UpdatedOn:           updatedOn,
			Number:              number,
			AlreadyAcknowledged: &alreadyAcknowledged,
			AcknowledgedBy:      &ackBy,
		},
	}, nil
}

// publishCaseAcknowledged mirrors snCaseService.publishCaseAcknowledged --
// see that function's own doc comment for the full design rationale
// (Chat-only, no Recipients/email reaction; bounded by
// publishCaseAcknowledgedTimeout). acknowledgerName comes straight from
// CaseRepository.AcknowledgeCase's own return value (ackBy.Name) rather
// than a second lookup -- unlike ServiceNow, this data source computed that
// identity itself in the same round trip that performed the claim.
func (s *caseService) publishCaseAcknowledged(ctx context.Context, caseID, acknowledgerName string) {
	if s.publisher == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, publishCaseAcknowledgedTimeout)
	defer cancel()

	cv, err := s.GetCaseByID(ctx, caseID)
	if err != nil {
		slog.ErrorContext(ctx, "update case: enrich case for case.acknowledged publish failed", "caseId", caseID)
		return
	}

	payload, err := json.Marshal(events.CaseAcknowledgedPayload{
		CaseID:           caseID,
		CaseNumber:       cv.Number,
		WSO2CaseID:       cv.InternalID,
		Severity:         strings.ToUpper(string(derefSeverity(cv.Severity))),
		Product:          caseProductName(cv),
		Team:             caseTeamName(cv),
		AcknowledgerName: acknowledgerName,
		CaseType:         strings.ToUpper(derefString(cv.Type)),
	})
	if err != nil {
		slog.ErrorContext(ctx, "update case: encode case.acknowledged payload failed", "caseId", caseID, "error", err)
		return
	}
	if err := s.publisher.Publish(ctx, events.TypeCaseAcknowledged, caseID, payload); err != nil {
		slog.ErrorContext(ctx, "update case: publish case.acknowledged failed", "caseId", caseID)
		return
	}
	slog.InfoContext(ctx, "update case: case.acknowledged published", "caseId", caseID)
}

// updateCaseParent implements UpdateCase's ParentID branch: writing
// work_item.parent_id via CaseRepository.UpdateCaseParent. Its own dedicated
// branch, not the field bundle below, because sn_case_service.go's own
// UpdateCase keeps parentId fully exclusive of every other field -- see this
// file's exclusiveCount/combinableCount split in UpdateCase itself.
func (s *caseService) updateCaseParent(ctx context.Context, req domain.UpdateCaseRequest) (domain.UpdateCaseResponse, error) {
	if err := validateUUIDs("parentId", []string{*req.ParentID}); err != nil {
		return domain.UpdateCaseResponse{}, err
	}
	actor, err := s.resolveActor(ctx)
	if err != nil {
		return domain.UpdateCaseResponse{}, err
	}

	// oldParentNumber is best-effort display data for the activity-feed
	// entry below only -- a fetch failure just means that entry's old value
	// comes back empty, never a reason to fail the parent change itself.
	oldParentNumber := ""
	if before, err := s.GetCaseByID(ctx, req.ID); err == nil && before.ParentCase != nil {
		oldParentNumber = before.ParentCase.Number
	}

	updatedOn, err := s.repo.UpdateCaseParent(ctx, req.ID, *req.ParentID, actor.Email)
	if err != nil {
		return domain.UpdateCaseResponse{}, err
	}

	newParentNumber := ""
	if newParent, err := s.GetCaseByID(ctx, *req.ParentID); err == nil {
		newParentNumber = newParent.Number
	}
	s.recordFieldChangeActivity(ctx, req.ID, "parent_id", oldParentNumber, newParentNumber, actor.Email)

	// Best-effort ServiceNow mirror write, DATA_SOURCE=postgres-servicenow-dual-write
	// only -- same Postgres-first/async posture as every sibling branch above.
	if s.snWriteback != nil {
		if patcher, ok := s.snMirror.(snParentPatcher); ok {
			parentID := *req.ParentID
			s.snWriteback.Dispatch(ctx, "case", req.ID, "update",
				map[string]any{"id": req.ID, "parentId": parentID},
				func(writeCtx context.Context) error {
					return patcher.patchCaseParent(writeCtx, req.ID, parentID)
				},
			)
		}
	}

	return domain.UpdateCaseResponse{
		Message: "Case updated successfully",
		Case:    domain.UpdatedCase{ID: req.ID, UpdatedOn: updatedOn},
	}, nil
}

// updateCaseFields implements UpdateCase's combinable "plain field" bundle --
// any subset of Subject/Description/DeploymentID/DeployedProductID/
// BestCaseFixEta/MostLikelyFixEta/WorstCaseFixEta/RelatedCaseID/
// WorkaroundProvided, mirroring sn_case_service.go's own UpdateCase
// combinableCount group exactly (see UpdateCase's own doc comment for why
// resolutionCode/cause/closeNotes/issueType are deliberately NOT among
// them). Validates the fields this data source can express before writing
// (UUIDs, YYYY-MM-DD dates); the ones it doesn't check here are validated
// downstream anyway by the FK/date-cast Postgres itself enforces.
func (s *caseService) updateCaseFields(ctx context.Context, req domain.UpdateCaseRequest) (domain.UpdateCaseResponse, error) {
	if req.DeploymentID != nil {
		if err := validateUUIDs("deploymentId", []string{*req.DeploymentID}); err != nil {
			return domain.UpdateCaseResponse{}, err
		}
	}
	if req.DeployedProductID != nil {
		if err := validateUUIDs("deployedProductId", []string{*req.DeployedProductID}); err != nil {
			return domain.UpdateCaseResponse{}, err
		}
	}
	if req.RelatedCaseID != nil {
		if err := validateUUIDs("relatedCaseId", []string{*req.RelatedCaseID}); err != nil {
			return domain.UpdateCaseResponse{}, err
		}
	}
	if req.BestCaseFixEta != nil {
		if err := validateDateOnly("bestCaseFixEta", *req.BestCaseFixEta); err != nil {
			return domain.UpdateCaseResponse{}, err
		}
	}
	if req.MostLikelyFixEta != nil {
		if err := validateDateOnly("mostLikelyFixEta", *req.MostLikelyFixEta); err != nil {
			return domain.UpdateCaseResponse{}, err
		}
	}
	if req.WorstCaseFixEta != nil {
		if err := validateDateOnly("worstCaseFixEta", *req.WorstCaseFixEta); err != nil {
			return domain.UpdateCaseResponse{}, err
		}
	}

	// The actor is only needed to stamp workaround_provided_by_user_id and
	// work_item.updated_by -- resolved once regardless, since updated_by is
	// always written. resolveActorOrM2M (not resolveActor) so a pure M2M
	// caller with no end-user token -- e.g. csm-integration-service setting
	// a fix-ETA -- can still PATCH these fields; see that method's own doc
	// comment.
	actor, err := s.resolveActorOrM2M(ctx)
	if err != nil {
		return domain.UpdateCaseResponse{}, err
	}
	if req.WorkaroundProvided != nil && *req.WorkaroundProvided && actor.ID == "" {
		return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "workaroundProvided requires an authenticated end-user caller: a pure M2M caller has no user record to attribute it to"}
	}

	// The prior workaround stamp is read only for a workaround change: the
	// recall entry needs it. A failed read is logged and never fails the
	// update.
	var prevWorkaround *time.Time
	if req.WorkaroundProvided != nil {
		if t, err := s.repo.GetCaseWorkaroundProvidedOn(ctx, req.ID); err != nil {
			slog.ErrorContext(ctx, "update case: read prior workaround stamp for activity entry failed", "caseId", req.ID, "error", err)
		} else {
			prevWorkaround = t
		}
	}

	// The prior fix ETA dates and share stamp are read only when an ETA date
	// is in the request: the ETA entries log a genuine change only. A failed
	// read is logged and skips those entries, never the update.
	var beforeEta *domain.CaseView
	if req.BestCaseFixEta != nil || req.MostLikelyFixEta != nil || req.WorstCaseFixEta != nil {
		if cv, err := s.GetCaseByID(ctx, req.ID); err != nil {
			slog.ErrorContext(ctx, "update case: read prior fix ETAs for activity entries failed", "caseId", req.ID, "error", err)
		} else {
			beforeEta = &cv
		}
	}

	updatedOn, err := s.repo.UpdateCaseFields(ctx, req, actor.ID, actor.Email)
	if err != nil {
		return domain.UpdateCaseResponse{}, err
	}

	s.recordCaseFieldsActivity(ctx, req, prevWorkaround, beforeEta, updatedOn, actor.Email)

	// Deliberately independent of s.publisher (never touches Event Hub) --
	// same reasoning every other SLAEngineService call site in this file
	// gives. Re-checks every active clock's own pause/resume/stop/cancel
	// condition text against the case's current facts whenever this bundle
	// touches a field those conditions can reference -- WorkaroundProvided
	// (a policy's own pause_condition reads
	// "...ORu_workaround_providedISNOTEMPTY", so providing one PAUSES the
	// clock rather than completing it, and a recall is picked up for free
	// by the matching resume_condition) and the three fix-ETA values (a
	// policy's own stop_condition reads "...ORfix_eta_sharedISNOTEMPTY",
	// which repository.CaseFacts.FixEtaShared now answers from these values
	// directly -- see that field's own doc comment for why eta_shared_on,
	// a separate explicit "share with customer" action, is the wrong
	// signal here). See SLAEngineService.ApplyCaseFieldEffects' own doc
	// comment for the two hardcoded CompleteClock hooks this replaced. No
	// override needed on this data source -- s.repo.UpdateCaseFields just
	// above already committed to this service's own Postgres row, so the
	// fresh read ApplyCaseFieldEffects makes is already correct (contrast
	// snCaseService.UpdateCase's own call site, which does need one).
	if s.slaEngine != nil && (req.WorkaroundProvided != nil || req.BestCaseFixEta != nil || req.MostLikelyFixEta != nil || req.WorstCaseFixEta != nil) {
		s.slaEngine.ApplyCaseFieldEffects(ctx, req.ID, nil, nil)
	}
	// Deliberately independent of s.slaEngine above -- this is the signal
	// csm-notification-service's own Redis-based SLA engine needs to
	// complete ITS OWN workaround clock, a different tracker in a
	// different process from the SLAEngineService call just above; see
	// events.WorkaroundProvidedPayload's own doc comment for why nothing
	// published this before.
	if req.WorkaroundProvided != nil && *req.WorkaroundProvided {
		publishWorkaroundProvidedEvent(ctx, s.publisher, req.ID)
	}

	// Best-effort ServiceNow mirror write, DATA_SOURCE=postgres-servicenow-dual-write
	// only -- same Postgres-first/async posture as every sibling branch
	// above. The recorded payload carries the actual values patchCaseFieldsBundle
	// forwards to ServiceNow (every field that backing service actually
	// supports except Description -- see that method's own doc comment for
	// why), not a fixed field-name placeholder, so a manual replay off
	// sn_writeback_failures has something to replay.
	if s.snWriteback != nil {
		if patcher, ok := s.snMirror.(snFieldsBundlePatcher); ok {
			writebackPayload := map[string]any{"id": req.ID}
			if req.Subject != nil {
				writebackPayload["subject"] = *req.Subject
			}
			if req.DeploymentID != nil {
				writebackPayload["deploymentId"] = *req.DeploymentID
			}
			if req.DeployedProductID != nil {
				writebackPayload["deployedProductId"] = *req.DeployedProductID
			}
			if req.RelatedCaseID != nil {
				writebackPayload["relatedCaseId"] = *req.RelatedCaseID
			}
			if req.AutocloseHoldUntil != nil {
				writebackPayload["autocloseHoldUntil"] = formatSNDateOnly(req.AutocloseHoldUntil)
			}
			if req.BestCaseFixEta != nil {
				writebackPayload["bestCaseFixEta"] = *req.BestCaseFixEta
			}
			if req.MostLikelyFixEta != nil {
				writebackPayload["mostLikelyFixEta"] = *req.MostLikelyFixEta
			}
			if req.WorstCaseFixEta != nil {
				writebackPayload["worstCaseFixEta"] = *req.WorstCaseFixEta
			}
			if req.WorkaroundProvided != nil {
				writebackPayload["workaroundProvided"] = *req.WorkaroundProvided
			}
			s.snWriteback.Dispatch(ctx, "case", req.ID, "update", writebackPayload,
				func(writeCtx context.Context) error {
					return patcher.patchCaseFieldsBundle(writeCtx, req.ID, req)
				},
			)
		}
	}

	resp := domain.UpdatedCase{ID: req.ID, UpdatedOn: updatedOn}
	// BestCaseFixEta/MostLikelyFixEta/WorstCaseFixEta are echoed back only
	// when the update set them -- see UpdatedCase's own doc comment on each.
	// Every other field in this bundle follows ServiceNow's own "a plain
	// field write only returns {id, updatedOn, updatedBy}" contract (see
	// WorkaroundProvided's doc comment on UpdatedCase) -- the caller re-reads
	// via GetCaseByID to see the new value.
	resp.BestCaseFixEta = req.BestCaseFixEta
	resp.MostLikelyFixEta = req.MostLikelyFixEta
	resp.WorstCaseFixEta = req.WorstCaseFixEta
	return domain.UpdateCaseResponse{Message: "Case updated successfully", Case: resp}, nil
}

// recordCaseFieldsActivity logs the activity-feed entries for updateCaseFields'
// workaround and fix-ETA fields. Workaround set stores the new timestamp,
// recall stores the prior one as old (and nothing when it was not set); the
// feed renders both as date-times. The three ETA dates are logged only on a
// real change (old empty when previously unset, values "YYYY-MM-DD"), so they
// need before. When any date changed the repository also re-stamped
// eta_shared_on to the update time, logged here as an RFC 3339 UTC value.
func (s *caseService) recordCaseFieldsActivity(ctx context.Context, req domain.UpdateCaseRequest, prevWorkaround *time.Time, before *domain.CaseView, updatedOn time.Time, actorEmail string) {
	if req.WorkaroundProvided != nil {
		var prev string
		if prevWorkaround != nil {
			prev = prevWorkaround.UTC().Format(time.RFC3339)
		}
		if *req.WorkaroundProvided {
			s.recordFieldChangeActivity(ctx, req.ID, "workaround_provided_on", prev, updatedOn.UTC().Format(time.RFC3339), actorEmail)
		} else if prev != "" {
			s.recordFieldChangeActivity(ctx, req.ID, "workaround_provided_on", prev, "", actorEmail)
		}
	}
	if before == nil {
		return
	}
	changed := false
	for _, e := range []struct {
		field    string
		new, old *string
	}{
		{"best_case_eta", req.BestCaseFixEta, before.BestCaseFixEta},
		{"most_likely_eta", req.MostLikelyFixEta, before.MostLikelyFixEta},
		{"worst_case_eta", req.WorstCaseFixEta, before.WorstCaseFixEta},
	} {
		if e.new == nil || *e.new == derefString(e.old) {
			continue
		}
		changed = true
		s.recordFieldChangeActivity(ctx, req.ID, e.field, derefString(e.old), *e.new, actorEmail)
	}
	if changed {
		var prev string
		if before.EtaSharedOn != nil {
			prev = before.EtaSharedOn.UTC().Format(time.RFC3339)
		}
		s.recordFieldChangeActivity(ctx, req.ID, "eta_shared_on", prev, updatedOn.UTC().Format(time.RFC3339), actorEmail)
	}
}

// validateCaseFieldValues rejects malformed ids and unknown enum spellings in the
// fields a case search accepts both at the top level and inside an anyOf branch,
// so they fail as a validation error instead of reaching SQL as a cast error.
//
// product_discussion is accepted only when allowProductDiscussion is set (git internals is served).
func validateCaseFieldValues(g domain.CaseFilterGroup, allowProductDiscussion bool) error {
	if err := validateUUIDs("projectId", g.ProjectIDs); err != nil {
		return err
	}
	if err := validateUUIDs("deploymentId", g.DeploymentIDs); err != nil {
		return err
	}
	for _, t := range g.Types {
		if !validCaseSearchType[t] || (t == "product_discussion" && !allowProductDiscussion) {
			return &apierror.ValidationError{Msg: "type contains invalid value: " + t}
		}
	}
	for _, st := range g.States {
		if !validCaseState[st] {
			return &apierror.ValidationError{Msg: "state contains invalid value: " + string(st)}
		}
	}
	for _, sv := range g.Severities {
		if !validCaseSeverity[sv] {
			return &apierror.ValidationError{Msg: "severity contains invalid value: " + string(sv)}
		}
	}
	for _, it := range g.IssueTypes {
		if !validCaseIssueType[it] {
			return &apierror.ValidationError{Msg: "issueType contains invalid value: " + string(it)}
		}
	}
	for _, et := range g.EngagementTypes {
		if !validEngagementType[et] {
			return &apierror.ValidationError{Msg: "engagementType contains invalid value: " + string(et)}
		}
	}
	for _, ws := range g.WorkStates {
		if !validCaseWorkState[ws] {
			return &apierror.ValidationError{Msg: "workState contains invalid value: " + string(ws)}
		}
	}
	return validateUUIDs("assignedUserId", g.AssignedUserIDs)
}

// prepareCaseSearch validates and parses req's filters and applies the sort
// defaults, returning the request with Parsed populated. SearchCases and
// AggregateCases share it, so an aggregate rejects exactly what a search would.
func (s *caseService) prepareCaseSearch(ctx context.Context, req domain.SearchCasesRequest) (domain.SearchCasesRequest, error) {
	return prepareCaseSearchFilters(ctx, req, s.productDiscussionSearch)
}

// prepareCaseSearchFilters is prepareCaseSearch without the receiver (the body
// never used it), so other services -- the announcement registry -- apply the
// exact same validation and filter parsing as /cases/search.
func prepareCaseSearchFilters(ctx context.Context, req domain.SearchCasesRequest, allowProductDiscussion bool) (domain.SearchCasesRequest, error) {
	if err := validateSearchQuery(req.Filters.SearchQuery); err != nil {
		return domain.SearchCasesRequest{}, err
	}

	token := middleware.UserIDTokenFromContext(ctx)
	callerEmail, callerEmailErr := resolveCaseFilterCallerEmail(token)
	parsed, err := ParseCaseFieldFilters(req.Filters.Filters, callerEmail, callerEmailErr, time.Now().UTC())
	if err != nil {
		return domain.SearchCasesRequest{}, err
	}

	if err := validateUUIDs("projectId", parsed.ExcludeProjectIDs); err != nil {
		return domain.SearchCasesRequest{}, err
	}
	if err := validateUUIDs("creTeam", parsed.CreTeamIDs); err != nil {
		return domain.SearchCasesRequest{}, err
	}
	if err := validateUUIDs("sreTeam", parsed.SreTeamIDs); err != nil {
		return domain.SearchCasesRequest{}, err
	}
	if parsed.ParentID != nil {
		if err := validateUUIDs("parentId", []string{*parsed.ParentID}); err != nil {
			return domain.SearchCasesRequest{}, err
		}
	}
	// The same checks apply to the top-level fields and to each anyOf branch, so
	// they live in one function.
	if err := validateCaseFieldValues(domain.CaseFilterGroup{
		Types: parsed.Types, States: parsed.States, Severities: parsed.Severities,
		EngagementTypes: parsed.EngagementTypes, IssueTypes: parsed.IssueTypes,
		WorkStates: parsed.WorkStates, ProjectIDs: parsed.ProjectIDs,
		DeploymentIDs: parsed.DeploymentIDs, AssignedUserIDs: parsed.AssignedUserIDs,
	}, allowProductDiscussion); err != nil {
		return domain.SearchCasesRequest{}, err
	}

	// anyOf branches: parse into OR groups (only the ServiceNow adapter did this
	// before) and validate each branch's values exactly like the top level.
	orGroups, err := ParseCaseFieldFilterGroups(req.Filters.AnyOf)
	if err != nil {
		return domain.SearchCasesRequest{}, err
	}
	for _, g := range orGroups {
		if err := validateCaseFieldValues(g, allowProductDiscussion); err != nil {
			return domain.SearchCasesRequest{}, err
		}
	}
	parsed.OrGroups = orGroups

	if parsed.CreatedByMe {
		parsed.CreatedBy = append(parsed.CreatedBy, callerEmail)
	}

	if parsed.ClosedEndDate != nil && parsed.ClosedStartDate != nil &&
		parsed.ClosedEndDate.Before(*parsed.ClosedStartDate) {
		return domain.SearchCasesRequest{}, &apierror.ValidationError{Msg: "closedOn: lte value must not be before gte value"}
	}
	if parsed.EndCreatedDate != nil && parsed.StartCreatedDate != nil &&
		parsed.EndCreatedDate.Before(*parsed.StartCreatedDate) {
		return domain.SearchCasesRequest{}, &apierror.ValidationError{Msg: "createdOn: lte value must not be before gte value"}
	}
	if parsed.EndUpdatedDate != nil && parsed.StartUpdatedDate != nil &&
		parsed.EndUpdatedDate.Before(*parsed.StartUpdatedDate) {
		return domain.SearchCasesRequest{}, &apierror.ValidationError{Msg: "updatedOn: lte value must not be before gte value"}
	}
	// Predicates the repository does not express are rejected below rather
	// than dropped silently, which would widen the result set. resolvedOn,
	// state (in and notIn), projectType, slaBreached and the tag,
	// projectOnboardingStatus, taskSLABusinessElapsedPercent, parentId, product,
	// creTeam/sreTeam, and now accountId+in (wi.account_id = ANY(...),
	// caseFieldPredicates) predicates are implemented by caseRepo.SearchCases
	// and are absent from these guards. accountId+in used to be accepted by
	// the parser but silently dropped by the repository -- never guarded here,
	// so a caller's accountId+in filter widened to every case regardless of
	// account instead of erroring (found live: a Postgres-backed account-
	// escalations lookup returned every case in the system). Fixed by wiring
	// it into caseFieldPredicates like ProjectIDs' own identical shape;
	// accountId+notIn stays rejected below rather than silently dropping the
	// exclusion and widening the result set -- until the SR list's Advanced
	// "Customer is not one of" asked for it, and it was wired in too.
	// accountId+notIn and assignedUserId+isEmpty are applied by
	// caseRepo.SearchCases (top level only; both are refused inside anyOf).
	if parsed.ResolutionNotesEmpty {
		return domain.SearchCasesRequest{}, &apierror.ValidationError{Msg: `field "resolutionNotes" is not supported by this data source`}
	}

	// The account-escalation predicate is implemented only in the ServiceNow
	// case service (snCaseService.SearchCases); the relational schema has no
	// account-level escalation state. ParseCaseFieldFilters accepts it because
	// it is shared by both data sources, so without this guard a Postgres
	// deployment would drop the predicate and answer 200 with a wider result
	// set than the caller asked for. It stays ServiceNow-only by design: reject
	// loudly rather than implement it here.
	if parsed.HasActiveAccountEscalation != nil {
		return domain.SearchCasesRequest{}, &apierror.ValidationError{Msg: `field "accountEscalationActive" is not supported by this data source`}
	}

	req.Parsed = parsed

	if req.SortBy.Field == "" {
		req.SortBy.Field = domain.CaseSortFieldCreatedOn
	} else if !validCaseSortField[req.SortBy.Field] {
		return domain.SearchCasesRequest{}, &apierror.ValidationError{Msg: "sortBy.field must be one of: createdOn, updatedOn, severity, state, assignee"}
	}
	if req.SortBy.Order == "" {
		req.SortBy.Order = domain.CaseSortOrderDesc
	} else if !validCaseSortOrder[req.SortBy.Order] {
		return domain.SearchCasesRequest{}, &apierror.ValidationError{Msg: "sortBy.order must be one of: asc, desc"}
	}

	return req, nil
}

// validateSearchExcludeFields rejects any excludeFields value other than the
// supported ones, so a typo is a 400 rather than a silently full response.
func validateSearchExcludeFields(fields []string) error {
	for _, f := range fields {
		if f != domain.SearchExcludeFieldDescription {
			return &apierror.ValidationError{Msg: "excludeFields contains invalid value: " + f + " (supported: description)"}
		}
	}
	return nil
}

// SearchCases implements CaseService.
func (s *caseService) SearchCases(ctx context.Context, req domain.SearchCasesRequest) (domain.SearchCasesResponse, error) {
	if req.CountOnly && req.SkipTotal {
		return domain.SearchCasesResponse{}, &apierror.ValidationError{Msg: "countOnly and skipTotal cannot both be set: countOnly already skips the page query, and skipTotal would leave nothing to compute"}
	}
	if err := validateSearchExcludeFields(req.ExcludeFields); err != nil {
		return domain.SearchCasesResponse{}, err
	}
	if err := normalizePagination(&req.Pagination); err != nil {
		return domain.SearchCasesResponse{}, err
	}
	if req.GroupBy != "" {
		values, ok := caseGroupByFieldValuesPG[req.GroupBy]
		if !ok {
			return domain.SearchCasesResponse{}, &apierror.ValidationError{Msg: "groupBy must be one of: state, severity, type, engagementType, issueType, workState"}
		}
		return s.searchCasesGrouped(ctx, req, values)
	}
	req, err := s.prepareCaseSearch(ctx, req)
	if err != nil {
		return domain.SearchCasesResponse{}, err
	}
	scope, err := s.access.ResolveScope(ctx)
	if err != nil {
		return domain.SearchCasesResponse{}, err
	}

	// SLA_DATA_SOURCE=servicenow (slaSearchDelegate wired in routes.go): an
	// SLA-shaped filter is answered by ServiceNow's own live case search
	// instead of this data source's own sla_live-backed query -- internal
	// callers only, so a customer-portal-scoped caller keeps this data
	// source's own row-level security regardless of the SLA toggle. See
	// WithSLASearchDelegate's own doc comment.
	if delegate, ok := s.slaSearchDelegate.route(scope.Unrestricted,
		req.Parsed.TaskSLAFilter != nil || req.Parsed.HasBreachedSLA != nil); ok {
		return delegate.SearchCases(ctx, req)
	}

	cases, total, err := s.repo.SearchCases(ctx, req, scope)
	if err != nil {
		return domain.SearchCasesResponse{}, err
	}

	// BestCaseFixEta/MostLikelyFixEta/WorstCaseFixEta are internal-only --
	// never shared with the customer (see SearchCaseView's own doc comment
	// on each). GetCaseByID has the same exposure for a non-internal scope
	// today; that is an existing gap, not a reason to add a second copy of
	// it to this newly-populated search response.
	if !scope.Unrestricted && !scope.HasInternalAccess {
		for i := range cases {
			cases[i].BestCaseFixEta = nil
			cases[i].MostLikelyFixEta = nil
			cases[i].WorstCaseFixEta = nil
		}
	}

	return domain.SearchCasesResponse{
		Cases:  cases,
		Total:  total,
		Limit:  req.Pagination.Limit,
		Offset: req.Pagination.Offset,
	}, nil
}

// caseGroupByFieldValuesPG lists the buckets a grouped search returns for each
// groupable field, in display order, so empty buckets are reported as zero
// exactly as the ServiceNow-backed implementation does.
var caseGroupByFieldValuesPG = map[string][]string{
	"state":          {"open", "work_in_progress", "waiting_on_wso2", "awaiting_info", "reopened", "solution_proposed", "closed"},
	"severity":       {"catastrophic", "critical", "high", "medium", "low"},
	"type":           {"case", "service_request", "security_report_analysis", "announcement", "engagement"},
	"engagementType": {"migration", "consultancy", "new_feature_improvement", "follow_up", "onboarding"},
	"issueType":      {"error", "partial_outage", "performance_degradation", "question", "security_or_compliance", "total_outage"},
	"workState":      {"ongoing", "paused"},
}

// searchCasesGrouped implements SearchCases' groupBy mode on this data source.
func (s *caseService) searchCasesGrouped(ctx context.Context, req domain.SearchCasesRequest, values []string) (domain.SearchCasesResponse, error) {
	groupBy := req.GroupBy
	req.GroupBy = ""
	req, err := s.prepareCaseSearch(ctx, req)
	if err != nil {
		return domain.SearchCasesResponse{}, err
	}
	scope, err := s.access.ResolveScope(ctx)
	if err != nil {
		return domain.SearchCasesResponse{}, err
	}
	buckets, err := s.repo.AggregateCases(ctx, req, groupBy, scope)
	if err != nil {
		return domain.SearchCasesResponse{}, err
	}
	counts := make(map[string]int, len(buckets))
	for _, b := range buckets {
		counts[b.Key] = b.Count
	}
	groups := make([]domain.CaseGroup, len(values))
	total := 0
	for i, v := range values {
		groups[i] = domain.CaseGroup{Key: v, Count: counts[v]}
		total += counts[v]
	}
	return domain.SearchCasesResponse{Groups: groups, Total: total, Limit: req.Pagination.Limit, Offset: req.Pagination.Offset}, nil
}

// defaultCaseAggregateMaxGroups applies when AggregateCasesRequest.MaxGroups is omitted.
const defaultCaseAggregateMaxGroups = 10

// AggregateCases implements CaseService.
func (s *caseService) AggregateCases(ctx context.Context, req domain.AggregateCasesRequest) (domain.AggregateResponse, error) {
	if req.GroupBy == "" {
		return domain.AggregateResponse{}, &apierror.ValidationError{Msg: "groupBy is required"}
	}
	if !validCaseAggregateField[req.GroupBy] {
		return domain.AggregateResponse{}, &apierror.ValidationError{Msg: "groupBy contains invalid value: " + req.GroupBy}
	}
	search, err := s.prepareCaseSearch(ctx, domain.SearchCasesRequest{Filters: req.Filters})
	if err != nil {
		return domain.AggregateResponse{}, err
	}
	// A version is shared by several products, so versions are grouped
	// within one product only.
	if req.GroupBy == "productVersion" && !oneProductName(search.Parsed.ProductNames) {
		return domain.AggregateResponse{}, &apierror.ValidationError{Msg: `groupBy "productVersion" needs a product filter naming exactly one product`}
	}
	scope, err := s.access.ResolveScope(ctx)
	if err != nil {
		return domain.AggregateResponse{}, err
	}
	buckets, err := s.repo.AggregateCases(ctx, search, req.GroupBy, scope)
	if err != nil {
		return domain.AggregateResponse{}, err
	}
	total := 0
	for _, b := range buckets {
		total += b.Count
	}
	maxGroups := req.MaxGroups
	if maxGroups <= 0 {
		maxGroups = defaultCaseAggregateMaxGroups
	}
	if maxGroups >= len(buckets) {
		return domain.AggregateResponse{Groups: buckets, TotalRecords: total}, nil
	}
	others := 0
	for _, b := range buckets[maxGroups:] {
		others += b.Count
	}
	return domain.AggregateResponse{Groups: buckets[:maxGroups], OthersCount: others, TotalRecords: total}, nil
}

// defaultCaseVolumeTrendDays/maxCaseVolumeTrendDays bound
// CaseVolumeTrendRequest.Days and a fixed window's day bucket;
// maxCaseVolumeTrendWeeks/maxCaseVolumeTrendMonths bound its week and month
// buckets (a year of weeks, two years of months). A year spans 54 week
// starts when it is a leap year that starts on a Sunday (2012, 2040): its
// 1 January is the last day of one week and its 31 December the first of
// another.
const (
	defaultCaseVolumeTrendDays = 30
	maxCaseVolumeTrendDays     = 90
	maxCaseVolumeTrendWeeks    = 54
	maxCaseVolumeTrendMonths   = 24
)

// CaseVolumeTrendRequest.Bucket's values.
const (
	caseVolumeTrendBucketDay   = "day"
	caseVolumeTrendBucketWeek  = "week"
	caseVolumeTrendBucketMonth = "month"
)

// caseVolumeTrendStableTTL is CaseVolumeTrend's cache lifetime for a day
// that has fully elapsed (UTC) and can never change again -- comfortably
// longer than the widest trailing window (maxCaseVolumeTrendDays) rather
// than needing an explicit invalidation path, since it simply never needs
// recomputing again while it stays within any request's window. A fixed
// window can reach further back (up to maxCaseVolumeTrendMonths); a day
// older than this TTL is just recomputed once more after it expires.
// "Today" has no fixed constant of its own -- see ttlUntilNextUTCMidnight.
const caseVolumeTrendStableTTL = 120 * 24 * time.Hour

// ttlUntilNextUTCMidnight returns how much of the current UTC calendar day
// is left, as of now. This -- not a flat duration -- is "today"'s own TTL,
// applied identically to both the Redis and in-memory layers (by explicit
// product decision: the count only needs to be correct as of whenever it
// was last computed that day, not refreshed on any shorter cycle, so there
// is no reason for the two layers to differ here any more). Capping to the
// day boundary is still essential even though the value is otherwise long:
// a flat duration written a few minutes before midnight would otherwise
// still be "valid" well into the next calendar day, serving a snapshot of a
// day that has already ended instead of forcing the one-time recompute that
// actually finalizes it (after which it's cached under
// caseVolumeTrendStableTTL, correctly, since by then `day != todayKey`).
// Capping here means that recompute always happens on the very first
// request after midnight, on any pod, regardless of how recently "today"
// had been refreshed before the day ended.
func ttlUntilNextUTCMidnight(now time.Time) time.Duration {
	nextMidnight := now.Truncate(24 * time.Hour).Add(24 * time.Hour)
	return nextMidnight.Sub(now)
}

// CaseVolumeTrend implements CaseService. It returns exactly two series --
// "Opened" (by created date) and "Closed" (by closed date) -- one point per
// UTC calendar day over the trailing window, oldest first, or over a fixed
// StartDate/EndDate window, one point per day, week or month (Bucket); see
// domain.CaseVolumeTrendResponse's own doc comment for why this is fixed
// rather than an open-ended series config. Either way the counts are
// computed and cached per day, so a week or month point is the sum of its
// days and shares their cache entries.
//
// Caching (volumeTrendCache -- see that field's own doc comment; routes.go
// always wires a per-pod in-memory cache, so this is never nil): a day that
// has fully elapsed can never change again, so once computed it is cached
// for caseVolumeTrendStableTTL; "today" is cached only until UTC midnight
// (ttlUntilNextUTCMidnight), never longer, so the day it represents is
// never served stale into the next calendar day. On a cold cache this still
// costs at most ONE additional Postgres query regardless of how many days
// are missing -- CaseRepository.CaseVolumeTrend bulk-computes every missing
// day in a single statement, never one query per day -- which is what keeps
// a dashboard load cheap even right after a cache flush. Deliberately NOT
// keyed by caller scope: every real caller of this endpoint sees the same,
// portal-wide count (see service.CaseVolumeTrendCache's own doc comment for
// why that's safe here) -- only the request's own filters distinguish one
// cache entry from another.
func (s *caseService) CaseVolumeTrend(ctx context.Context, req domain.CaseVolumeTrendRequest) (domain.CaseVolumeTrendResponse, error) {
	// This endpoint's own cache (below) is deliberately NOT keyed by caller
	// scope -- see CLAUDE.md, "Deliberately NOT keyed by caller identity" --
	// which is only safe because every caller is Unrestricted. That used to
	// be an assumption about who calls this ("reached solely through the CSM
	// portal's own internal-staff dashboard"), not an enforced one: a
	// restricted-scope caller would have its own scope applied by the
	// repository on a cache miss, then have that scope-filtered result cached
	// under a scope-independent key and served back to the next caller with
	// the same filters, whatever THEIR scope is -- a cross-tenant leak in
	// either direction. Gating here, the same way GetCaseFeedback's own
	// requireInternalCaller already does in this file, makes the assumption
	// the cache design depends on an actual invariant.
	if err := RequireInternalCaller(ctx, s.access, "case volume trend is only available to internal users"); err != nil {
		return domain.CaseVolumeTrendResponse{}, err
	}
	today := time.Now().UTC()
	window, err := resolveCaseVolumeTrendWindow(req, today)
	if err != nil {
		return domain.CaseVolumeTrendResponse{}, err
	}
	search, err := s.prepareCaseSearch(ctx, domain.SearchCasesRequest{Filters: req.Filters})
	if err != nil {
		return domain.CaseVolumeTrendResponse{}, err
	}
	scope, err := s.access.ResolveScope(ctx)
	if err != nil {
		return domain.CaseVolumeTrendResponse{}, err
	}

	days := int(window.end.Sub(window.start).Hours()/24) + 1
	allDays := make([]string, days)
	for i := 0; i < days; i++ {
		allDays[i] = window.start.AddDate(0, 0, i).Format("2006-01-02")
	}
	todayKey := today.Format("2006-01-02")
	// A day after today has no cases yet: it counts 0 and is neither queried
	// nor cached, so it is never cached as 0 under the stable TTL either.
	countedDays := allDays
	for i, d := range allDays {
		if d > todayKey {
			countedDays = allDays[:i]
			break
		}
	}

	cacheEnabled := s.volumeTrendCache != nil
	var filtersKey string
	counts := make(map[string]domain.CaseVolumeDayCount, days)
	if cacheEnabled {
		filtersKey = caseVolumeFiltersKey(req.Filters)
		for day, dc := range s.volumeTrendCache.GetMany(ctx, filtersKey, countedDays) {
			counts[day] = dc
		}
	}

	missing := make([]string, 0, len(countedDays))
	for _, d := range countedDays {
		if _, ok := counts[d]; !ok {
			missing = append(missing, d)
		}
	}
	if len(missing) > 0 {
		fresh, err := s.repo.CaseVolumeTrend(ctx, search, missing, scope)
		if err != nil {
			return domain.CaseVolumeTrendResponse{}, err
		}
		for day, dc := range fresh {
			counts[day] = dc
			if cacheEnabled {
				ttl := caseVolumeTrendStableTTL
				if day == todayKey {
					ttl = ttlUntilNextUTCMidnight(today)
				}
				s.volumeTrendCache.Set(ctx, filtersKey, day, dc, ttl)
			}
		}
	}

	resp := domain.CaseVolumeTrendResponse{
		Days: days,
		Series: []domain.CaseVolumeTrendSeries{
			{Label: "Opened", Points: volumeTrendPoints(allDays, window.bucket, func(d string) int { return counts[d].Opened })},
			{Label: "Closed", Points: volumeTrendPoints(allDays, window.bucket, func(d string) int { return counts[d].Closed })},
		},
	}
	if window.fixed {
		resp.StartDate = window.start.Format("2006-01-02")
		resp.EndDate = window.end.Format("2006-01-02")
		resp.Bucket = window.bucket
	}
	return resp, nil
}

// volumeTrendPoints turns days (a window's UTC days, YYYY-MM-DD, in order),
// each counted by count, into a trend's points: a point per day, or for a
// "week" or "month" bucket a point per bucket summing its days, from the
// bucket's first day in the window (Date) to its last (EndDate). Shared by
// the case trend and the PLG registration trend.
func volumeTrendPoints(days []string, bucket string, count func(day string) int) []domain.CaseVolumeTrendPoint {
	grouped := bucket == caseVolumeTrendBucketWeek || bucket == caseVolumeTrendBucketMonth
	points := []domain.CaseVolumeTrendPoint{}
	for _, d := range days {
		if n := len(points); grouped && n > 0 && caseVolumeTrendSameBucket(points[n-1].Date, d, bucket) {
			points[n-1].Count += count(d)
			points[n-1].EndDate = d
			continue
		}
		var endDate string
		if grouped {
			endDate = d
		}
		points = append(points, domain.CaseVolumeTrendPoint{Date: d, EndDate: endDate, Count: count(d)})
	}
	return points
}

// caseVolumeTrendWindow is the inclusive span of UTC days a
// CaseVolumeTrendRequest covers and how its points are grouped. fixed is
// false for the trailing window (Days), whose response carries no
// startDate/endDate/bucket.
type caseVolumeTrendWindow struct {
	start, end time.Time
	bucket     string
	fixed      bool
}

// resolveCaseVolumeTrendWindow validates req's window fields against today
// (UTC): either the trailing Days window, or StartDate/EndDate with an
// optional Bucket, never both, and within the bucket's limit.
func resolveCaseVolumeTrendWindow(req domain.CaseVolumeTrendRequest, today time.Time) (caseVolumeTrendWindow, error) {
	today = time.Date(today.Year(), today.Month(), today.Day(), 0, 0, 0, 0, time.UTC)
	if req.StartDate == "" && req.EndDate == "" {
		if req.Bucket != "" {
			return caseVolumeTrendWindow{}, &apierror.ValidationError{Msg: "bucket needs startDate and endDate"}
		}
		days := req.Days
		if days == 0 {
			days = defaultCaseVolumeTrendDays
		}
		if days < 1 || days > maxCaseVolumeTrendDays {
			return caseVolumeTrendWindow{}, &apierror.ValidationError{Msg: fmt.Sprintf("days must be between 1 and %d", maxCaseVolumeTrendDays)}
		}
		return caseVolumeTrendWindow{start: today.AddDate(0, 0, -(days - 1)), end: today}, nil
	}
	if req.Days != 0 {
		return caseVolumeTrendWindow{}, &apierror.ValidationError{Msg: "days cannot be combined with startDate and endDate"}
	}
	if req.StartDate == "" || req.EndDate == "" {
		return caseVolumeTrendWindow{}, &apierror.ValidationError{Msg: "startDate and endDate are both required"}
	}
	start, err := parseCaseVolumeTrendDate("startDate", req.StartDate, today)
	if err != nil {
		return caseVolumeTrendWindow{}, err
	}
	end, err := parseCaseVolumeTrendDate("endDate", req.EndDate, today)
	if err != nil {
		return caseVolumeTrendWindow{}, err
	}
	if end.Before(start) {
		return caseVolumeTrendWindow{}, &apierror.ValidationError{Msg: "endDate must not be before startDate"}
	}
	bucket := req.Bucket
	if bucket == "" {
		bucket = caseVolumeTrendBucketDay
	}
	switch bucket {
	case caseVolumeTrendBucketDay:
		if days := int(end.Sub(start).Hours()/24) + 1; days > maxCaseVolumeTrendDays {
			return caseVolumeTrendWindow{}, &apierror.ValidationError{Msg: fmt.Sprintf("a day bucket covers at most %d days", maxCaseVolumeTrendDays)}
		}
	case caseVolumeTrendBucketWeek:
		if weeks := int(startOfRelativeWeek(end, 0).Sub(startOfRelativeWeek(start, 0)).Hours()/(24*7)) + 1; weeks > maxCaseVolumeTrendWeeks {
			return caseVolumeTrendWindow{}, &apierror.ValidationError{Msg: fmt.Sprintf("a week bucket covers at most %d weeks", maxCaseVolumeTrendWeeks)}
		}
	case caseVolumeTrendBucketMonth:
		if months := (end.Year()-start.Year())*12 + int(end.Month()) - int(start.Month()) + 1; months > maxCaseVolumeTrendMonths {
			return caseVolumeTrendWindow{}, &apierror.ValidationError{Msg: fmt.Sprintf("a month bucket covers at most %d months", maxCaseVolumeTrendMonths)}
		}
	default:
		return caseVolumeTrendWindow{}, &apierror.ValidationError{Msg: fmt.Sprintf("bucket must be %q, %q or %q", caseVolumeTrendBucketDay, caseVolumeTrendBucketWeek, caseVolumeTrendBucketMonth)}
	}
	return caseVolumeTrendWindow{start: start, end: end, bucket: bucket, fixed: true}, nil
}

// parseCaseVolumeTrendDate parses a window bound: a relative date
// placeholder (resolved against today, the same as a filter value's) or a
// plain YYYY-MM-DD, as a UTC day.
func parseCaseVolumeTrendDate(name, value string, today time.Time) (time.Time, error) {
	if resolved, matched, err := resolveRelativeDate(value, today); err != nil {
		return time.Time{}, err
	} else if matched {
		value = resolved
	}
	t, err := time.Parse("2006-01-02", value)
	if err != nil {
		return time.Time{}, &apierror.ValidationError{Msg: fmt.Sprintf("%s must be a YYYY-MM-DD date or a relative date, got %q", name, value)}
	}
	return t, nil
}

// caseVolumeTrendSameBucket reports whether the UTC days a and b (both
// YYYY-MM-DD) fall in the same week (Monday to Sunday) or month.
func caseVolumeTrendSameBucket(a, b, bucket string) bool {
	if bucket == caseVolumeTrendBucketMonth {
		return a[:7] == b[:7]
	}
	ta, errA := time.Parse("2006-01-02", a)
	tb, errB := time.Parse("2006-01-02", b)
	return errA == nil && errB == nil && startOfRelativeWeek(ta, 0).Equal(startOfRelativeWeek(tb, 0))
}

// caseVolumeFiltersKey encodes req.Filters into a stable string for
// CaseVolumeTrendCache's key -- two requests with byte-identical filters
// (the common case: a dashboard widget's own JSON config never changes
// between loads) share a cache entry; anything else is simply a cache miss,
// never a correctness problem.
func caseVolumeFiltersKey(filters domain.SearchCasesFilters) string {
	raw, err := json.Marshal(filters)
	if err != nil {
		return ""
	}
	return string(raw)
}

// resolveActor authenticates the caller from the x-user-id-token header
// carried on ctx and resolves it to a platform user record. It is the same
// authentication step CreateCaseComment above already performs -- there is no
// finer-grained per-case ACL check in this data source's case service beyond
// "the caller must be a known, authenticated user," so attachment mutations
// reuse it verbatim rather than inventing a new authorization pattern.
func (s *caseService) resolveActor(ctx context.Context) (domain.User, error) {
	token := middleware.UserIDTokenFromContext(ctx)
	if token == "" {
		return domain.User{}, &apierror.UnauthorizedError{Msg: "x-user-id-token header is required"}
	}
	email, err := emailFromJWT(token)
	if err != nil {
		return domain.User{}, &apierror.ValidationError{Msg: "x-user-id-token: " + err.Error()}
	}
	return s.userRepo.GetUserByEmail(ctx, email)
}

// resolveActorOrM2M is resolveActor plus an M2M fallback, mirroring
// pgProjectUpdateService.resolveUpdatedBy: with no x-user-id-token, a caller
// whose AccessScope is Unrestricted (an M2M_CLIENT_IDS client, or the CSM
// portal backend) is resolved to its own client id instead of being
// rejected outright. Used only by updateCaseFields, whose combinable-field
// bundle (bestCaseFixEta/mostLikelyFixEta/worstCaseFixEta/subject/
// description/deploymentId/deployedProductId/relatedCaseId/
// workaroundProvided) a pure M2M caller -- e.g. csm-integration-service,
// which forwards no end-user identity at all -- must be able to PATCH.
// Every other resolveActor call site (assign, acknowledge, watch list, add
// a tag, add a comment, close a case) keeps requiring a real end-user
// token: those actions' actor is meant to be a real person, not a service
// account, so they are deliberately not widened here.
//
// The returned domain.User.ID is empty on the M2M fallback (there is no
// real "user" row to attribute to) -- updateCaseFields itself rejects
// WorkaroundProvided:true in that case, since that field needs a real user
// id to stamp workaround_provided_by_user_id with. Email is used
// unconditionally to stamp work_item.updated_by, a free-text audit column
// that already accepts a client id just as well as a real email (see that
// column's own doc comment elsewhere in this codebase).
func (s *caseService) resolveActorOrM2M(ctx context.Context) (domain.User, error) {
	if middleware.UserIDTokenFromContext(ctx) != "" {
		return s.resolveActor(ctx)
	}
	if s.access == nil {
		return domain.User{}, &apierror.UnauthorizedError{Msg: "x-user-id-token header is required"}
	}
	scope, err := s.access.ResolveScope(ctx)
	if err != nil {
		return domain.User{}, err
	}
	if !scope.Unrestricted {
		return domain.User{}, &apierror.UnauthorizedError{Msg: "x-user-id-token header is required"}
	}
	clientID := auth.IdentityFromContext(ctx).ClientID
	if clientID == "" {
		clientID = "internal-client"
	}
	return domain.User{Email: clientID}, nil
}

// recordFieldChangeActivity is a best-effort wrapper around
// CaseRepository.RecordCaseFieldChangeActivity: a failure here is logged and
// otherwise ignored, since the case mutation that triggered it already
// succeeded and must not be undone -- or reported to the caller as failed --
// just because its own activity-feed entry couldn't be written. actorEmail
// empty is treated as "nothing to attribute this to" and skips the write
// entirely, rather than inserting a row with a blank user_email (see
// UpdateCase's own state/severity/workState branch for why actorEmail can be
// empty there).
func (s *caseService) recordFieldChangeActivity(ctx context.Context, caseID, fieldName, oldValue, newValue, actorEmail string) {
	if actorEmail == "" {
		return
	}
	if err := s.repo.RecordCaseFieldChangeActivity(ctx, caseID, fieldName, oldValue, newValue, actorEmail); err != nil {
		slog.ErrorContext(ctx, "update case: record field change activity failed", "caseId", caseID, "field", fieldName, "error", err)
	}
}

// humanizeSnakeCase renders a lowercase snake_case domain enum value (e.g.
// "ongoing", "catastrophic") as a space-separated Title Case display string
// (e.g. "Ongoing", "Catastrophic") for the case activity feed -- the raw
// value read poorly there next to "state"'s own caseStateDisplayLabel
// lookup, which this doesn't replace: a couple of that map's labels don't
// title-case cleanly (e.g. "waiting_on_wso2" -> "Waiting on WSO2", not
// "Waiting On Wso2"), but severity/workState's values are single words with
// no such irregularity, so a plain generic rendering is enough for them.
func humanizeSnakeCase(value string) string {
	words := strings.Split(value, "_")
	for i, w := range words {
		if w == "" {
			continue
		}
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, " ")
}

// SearchCaseAttachments implements CaseService. It lists attachment metadata
// from PostgreSQL only; the files are in Azure Blob Storage and are read by the
// portal backends.
//
// referenceType "case" reads the case's work_item_attachment rows (see
// caseRepo.SearchCaseAttachments). "change_request", "incident" and
// "conversation" are work_item subtypes and read work_item_attachment through
// CaseRepository.SearchWorkItemAttachments; "deployment" reads
// deployment_attachment through SearchDeploymentAttachments. Metadata only: a
// parent with no attachments is a successful empty result.
//
// Rows still uploading (pending), failed or deleted are not listed, so nobody
// sees a placeholder for a file that may never exist.
func (s *caseService) SearchCaseAttachments(ctx context.Context, req domain.SearchAttachmentsRequest) (domain.SearchAttachmentsResponse, error) {
	if err := validateUUIDs("referenceId", []string{req.ReferenceID}); err != nil {
		return domain.SearchAttachmentsResponse{}, err
	}
	if req.ReferenceType == domain.ReferenceTypeDeployment {
		// Deployment attachments are files in Azure Blob Storage with a row in
		// deployment_attachment: list them from Postgres.
		if err := normalizePagination(&req.Pagination); err != nil {
			return domain.SearchAttachmentsResponse{}, err
		}
		attachments, total, err := s.repo.SearchDeploymentAttachments(ctx, req.ReferenceID, req.Pagination)
		if err != nil {
			return domain.SearchAttachmentsResponse{}, err
		}
		return domain.SearchAttachmentsResponse{
			Attachments: attachments,
			Total:       total,
			Limit:       req.Pagination.Limit,
			Offset:      req.Pagination.Offset,
			HasMore:     req.Pagination.Offset+len(attachments) < total,
		}, nil
	}
	isCase := req.ReferenceType == domain.ReferenceTypeCase
	if !isCase {
		// Non-case work items (change_request, incident, conversation) are
		// backed by work_item_attachment.
		if _, ok := repository.ReferenceTypeToWorkItemType[req.ReferenceType]; !ok {
			return domain.SearchAttachmentsResponse{}, &apierror.ValidationError{Msg: fmt.Sprintf("referenceType %q is not supported for this data source: must be one of 'case', 'change_request', 'conversation', 'incident' or 'deployment'", req.ReferenceType)}
		}
	}
	if err := normalizePagination(&req.Pagination); err != nil {
		return domain.SearchAttachmentsResponse{}, err
	}

	var (
		attachments []domain.Attachment
		total       int
		err         error
	)
	if s.mayListDeletedAttachments(ctx, req) {
		ctx = repository.WithDeletedAttachmentsOnly(ctx)
	}
	if isCase {
		attachments, total, err = s.repo.SearchCaseAttachments(ctx, req.ReferenceID, req.Pagination)
	} else {
		attachments, total, err = s.repo.SearchWorkItemAttachments(ctx, req.ReferenceID, req.ReferenceType, req.Pagination)
	}
	if err != nil {
		return domain.SearchAttachmentsResponse{}, err
	}
	return domain.SearchAttachmentsResponse{
		Attachments: attachments,
		Total:       total,
		Limit:       req.Pagination.Limit,
		Offset:      req.Pagination.Offset,
		HasMore:     req.Pagination.Offset+len(attachments) < total,
	}, nil
}

// SearchCaseActivities implements CaseService.
//
// Merges comments, complete attachments, and (when req.IncludeFieldChanges
// is true) field-change entries into one feed -- see
// CaseRepository.SearchCaseActivities's own doc comment for how
// work_item_activity (migration 0055) backs the field-change branch.
func (s *caseService) SearchCaseActivities(ctx context.Context, req domain.SearchCaseActivitiesRequest) (domain.SearchCaseActivitiesResponse, error) {
	if err := validateUUIDs("caseId", []string{req.CaseID}); err != nil {
		return domain.SearchCaseActivitiesResponse{}, err
	}
	if err := normalizePagination(&req.Pagination); err != nil {
		return domain.SearchCaseActivitiesResponse{}, err
	}

	activity, total, err := s.repo.SearchCaseActivities(ctx, req)
	if err != nil {
		return domain.SearchCaseActivitiesResponse{}, err
	}

	return domain.SearchCaseActivitiesResponse{
		Activity: activity,
		Total:    total,
		Limit:    req.Pagination.Limit,
		Offset:   req.Pagination.Offset,
		HasMore:  req.Pagination.Offset+len(activity) < total,
	}, nil
}

// AddCaseTag implements CaseService.
//
// Persists via tag/work_item_tag (migration 0026) -- attaches label to
// caseID, idempotently (a repeat call for an already-attached label,
// case-insensitively, returns the existing tag rather than erroring or
// duplicating). A "patch" label on a case currently at LOW/S4 severity
// also flips its time cards non-billable -- see
// CaseRepository.recomputeTimeCardsBillable's own doc comment; that
// override now lives entirely in the repository's own transaction, not
// here.
func (s *caseService) AddCaseTag(ctx context.Context, caseID, label string) (domain.Tag, error) {
	actor, err := s.resolveActor(ctx)
	if err != nil {
		return domain.Tag{}, err
	}
	return s.addCaseTagAs(ctx, caseID, label, actor.Email)
}

// AddCaseTagAs implements CaseService for a caller that already knows the
// acting email and has no x-user-id-token to resolve one from -- see the
// CaseService interface's own doc comment on this method.
func (s *caseService) AddCaseTagAs(ctx context.Context, caseID, label, actorEmail string) (domain.Tag, error) {
	return s.addCaseTagAs(ctx, caseID, label, actorEmail)
}

// addCaseTagAs is the shared validation/attach logic behind both
// AddCaseTag (token-resolved actor) and AddCaseTagAs (caller-supplied
// actor) -- everything past actor resolution is identical between the two.
func (s *caseService) addCaseTagAs(ctx context.Context, caseID, label, actorEmail string) (domain.Tag, error) {
	if err := validateUUIDs("caseId", []string{caseID}); err != nil {
		return domain.Tag{}, err
	}
	label = strings.TrimSpace(label)
	if label == "" {
		return domain.Tag{}, &apierror.ValidationError{Msg: "label is required"}
	}
	if len(label) > 255 {
		return domain.Tag{}, &apierror.ValidationError{Msg: "label must not exceed 255 characters"}
	}

	tag, err := s.repo.AddCaseTag(ctx, caseID, label, actorEmail)
	if err != nil {
		return domain.Tag{}, err
	}

	// Best-effort ServiceNow mirror write, DATA_SOURCE=postgres-servicenow-dual-write
	// only (snWriteback/snMirror are both nil otherwise -- see
	// NewCaseServiceWithSNWriteback's own doc comment). Postgres has already
	// committed by this point; this fires after, asynchronously, and never
	// affects this response. Mirrors by label, not by the Postgres tag id
	// (which has no ServiceNow counterpart -- SN's own tag/label-entry id is
	// generated independently on its own POST) -- snMirror.AddCaseTagAs
	// (sn_case_service.go) is already a bare, idempotent-by-label POST with
	// no GET-before-write or notification side effects, so it's called
	// directly here through the full CaseService interface rather than a
	// narrower one, same as snMirror.CreateCase above.
	//
	// On success, the ServiceNow-side label_entry sys_id this mirror creates
	// is persisted back onto this specific (caseID, tag.ID) attachment
	// (migration 0135's work_item_tag.sn_sys_id) -- itself a second
	// best-effort, asynchronous write: if it fails, the attachment simply has
	// no ServiceNow mapping yet, the same "not yet mirrorable" state
	// RemoveCaseTag's mirror already tolerates (see that method's own doc
	// comment).
	//
	// Gated on the work item's type (tagMirrorApplies): this endpoint takes
	// any work item id, and a change request's tags are Postgres-only.
	if s.snWriteback != nil && s.tagMirrorApplies(ctx, caseID) {
		mirrorCaseID, mirrorTagID, mirrorLabel, mirrorActorEmail := caseID, tag.ID, label, actorEmail
		s.snWriteback.Dispatch(ctx, "case_tag", caseID, "add",
			map[string]any{"caseId": mirrorCaseID, "label": mirrorLabel},
			func(writeCtx context.Context) error {
				snTag, err := s.snMirror.AddCaseTagAs(writeCtx, mirrorCaseID, mirrorLabel, mirrorActorEmail)
				if err != nil {
					return err
				}
				snSysID := uuidToSysid(snTag.ID)
				if setErr := s.repo.SetCaseTagSNSysID(writeCtx, mirrorCaseID, mirrorTagID, snSysID); setErr != nil {
					// If the (caseID, tagID) attachment no longer exists,
					// RemoveCaseTag already ran in the gap between the
					// mirror create above and this persist -- and, having
					// found no sn_sys_id stored yet, skipped its own REMOVE
					// mirror. The ServiceNow tag this callback just created
					// would otherwise be permanently orphaned, so clean it
					// up here instead.
					var notFound *apierror.NotFoundError
					if errors.As(setErr, &notFound) {
						return s.snMirror.RemoveCaseTag(writeCtx, mirrorCaseID, snTag.ID)
					}
					slog.WarnContext(writeCtx, "sn writeback: case tag added in ServiceNow but persisting its sys_id back onto Postgres failed -- a REMOVE mirror for this attachment will keep skipping until this is fixed",
						"caseId", mirrorCaseID, "tagId", mirrorTagID, "error", setErr)
				}
				return nil
			},
		)
	}

	return tag, nil
}

// RemoveCaseTag implements CaseService.
//
// Now mirrored to ServiceNow under DATA_SOURCE=postgres-servicenow-dual-write
// (unlike its own prior state -- tagID here is the Postgres "tag" table's own
// primary key, which has no relationship to ServiceNow's own label_entry
// sys_id; migration 0135's work_item_tag.sn_sys_id closes that gap:
// AddCaseTag's mirror success path now persists it per (caseID, tagID)
// attachment -- see that method's own doc comment). ServiceNow's own
// DELETE /cases/{id}/tags/{tagId} (snCaseService.RemoveCaseTag) genuinely
// needs that sys_id, not the label: unlike AddCaseTag, it cannot be mirrored
// by label alone. The sys_id lookup happens synchronously, BEFORE the
// Postgres delete below: RemoveCaseTag deletes the work_item_tag row
// entirely, taking sn_sys_id with it, so this is the last point it can be
// read. Postgres deletion is authoritative regardless of whether a
// ServiceNow mapping was ever stored: a genuinely successful lookup that
// found no mapping is skipped silently, but a real lookup error is recorded
// as a failed writeback (sn_writeback_failures) instead of being discarded.
func (s *caseService) RemoveCaseTag(ctx context.Context, caseID, tagID string) error {
	if err := validateUUIDs("caseId", []string{caseID}); err != nil {
		return err
	}
	if err := validateUUIDs("tagId", []string{tagID}); err != nil {
		return err
	}
	actor, err := s.resolveActor(ctx)
	if err != nil {
		return err
	}
	return s.removeCaseTagAs(ctx, caseID, tagID, actor.Email)
}

// RemoveCaseTagAs implements CaseService for a caller that already knows the
// acting email and has no x-user-id-token to resolve one from (the mirror
// image of AddCaseTagAs). Everything but the actor is RemoveCaseTag: the same
// validation, the same delete and the same ServiceNow mirror.
func (s *caseService) RemoveCaseTagAs(ctx context.Context, caseID, tagID, actorEmail string) error {
	if err := validateUUIDs("caseId", []string{caseID}); err != nil {
		return err
	}
	if err := validateUUIDs("tagId", []string{tagID}); err != nil {
		return err
	}
	return s.removeCaseTagAs(ctx, caseID, tagID, actorEmail)
}

// removeCaseTagAs is the shared body behind RemoveCaseTag (token-resolved
// actor) and RemoveCaseTagAs (caller-supplied actor); the ids are validated.
func (s *caseService) removeCaseTagAs(ctx context.Context, caseID, tagID, actorEmail string) error {

	// Whether this attachment is mirrored at all: dual-write mode, and a
	// case-like work item (a change request's tags are Postgres-only -- see
	// tagMirrorApplies). Decided before the delete, since the sys_id lookup it
	// gates has to read the row while it still exists.
	mirrored := s.snWriteback != nil && s.tagMirrorApplies(ctx, caseID)

	var snSysID *string
	var snLookupErr error
	if mirrored {
		snSysID, snLookupErr = s.repo.GetCaseTagSNSysID(ctx, caseID, tagID)
	}

	if err := s.repo.RemoveCaseTag(ctx, caseID, tagID, actorEmail); err != nil {
		return err
	}

	// Best-effort ServiceNow mirror write, DATA_SOURCE=postgres-servicenow-dual-write
	// only. Postgres has already committed (the attachment is gone) by this
	// point; skip silently (not an error) if no ServiceNow mapping was ever
	// stored for it (snLookupErr == nil, snSysID == nil -- a genuinely
	// successful lookup that found no mapping). A real lookup error, though,
	// is recorded as a failed writeback rather than silently discarded: it
	// means we could not tell whether a ServiceNow mirror needs removing, so
	// it lands in sn_writeback_failures for manual backfill instead of
	// vanishing.
	if mirrored && snLookupErr != nil {
		lookupErr := snLookupErr
		s.snWriteback.Dispatch(ctx, "case_tag", caseID, "remove",
			map[string]any{"caseId": caseID, "tagId": tagID},
			func(context.Context) error {
				return lookupErr
			},
		)
	} else if mirrored && snSysID != nil && *snSysID != "" {
		mirrorCaseID, mirrorTagID := caseID, sysidToUUID(*snSysID)
		s.snWriteback.Dispatch(ctx, "case_tag", caseID, "remove",
			map[string]any{"caseId": mirrorCaseID, "tagId": tagID},
			func(writeCtx context.Context) error {
				return s.snMirror.RemoveCaseTag(writeCtx, mirrorCaseID, mirrorTagID)
			},
		)
	}

	return nil
}

// tagMirrorApplies reports whether a tag change on the work item workItemID
// is mirrored to the previous system (DATA_SOURCE=postgres-servicenow-dual-write
// only; the caller has already checked snWriteback). POST /cases/{id}/tags
// and DELETE /cases/{id}/tags/{tagId} take any work item id -- a change
// request's too (the CSM portal tags change requests through them) -- but the
// mirror POSTs to the previous system's case tag endpoint, which only a
// case-like work item (CaseRepository.IsCaseLikeWorkItem) has a record
// behind. A change request's tags are therefore Postgres-only: nothing is
// dispatched, nothing lands in sn_writeback_failures. Fails closed: when the
// type cannot be read, nothing is mirrored (logged at WARN) rather than a
// mirror against a record that may not be a case.
func (s *caseService) tagMirrorApplies(ctx context.Context, workItemID string) bool {
	caseLike, err := s.repo.IsCaseLikeWorkItem(ctx, workItemID)
	if err != nil {
		slog.WarnContext(ctx, "case tag: work item type lookup failed; not mirroring the tag change to the previous system", "caseId", workItemID, "error", err)
		return false
	}
	return caseLike
}

// SearchTags implements CaseService.
func (s *caseService) SearchTags(ctx context.Context, req domain.SearchTagsRequest) ([]domain.Tag, error) {
	if err := validateSearchQuery(req.Filters.SearchQuery); err != nil {
		return nil, err
	}
	limit := req.Limit
	if limit <= 0 {
		limit = 20
	}
	if limit > maxLimit {
		return nil, &apierror.ValidationError{Msg: fmt.Sprintf("limit cannot exceed %d", maxLimit)}
	}

	actor, err := s.resolveActor(ctx)
	if err != nil {
		return nil, err
	}

	return s.repo.SearchTags(ctx, req.Filters.SearchQuery, actor.Email, limit)
}

// requireInternalCaller rejects anyone whose AccessScope is not Unrestricted
// -- delegates to the shared RequireInternalCaller (require_internal.go).
// Backs GetCaseFeedback: a case's submitted feedback (the customer's own
// satisfaction rating/comment, meant as a one-way signal to WSO2 staff) is
// never shown back to an external/customer caller, by explicit product
// decision -- not even to the customer who submitted it, and not even for a
// case they are themselves a registered contact on. This is the identical
// "no scope short of internal is safe to hand this out under" reasoning
// slaStatusService's own requireInternalCaller already documents.
func (s *caseService) requireInternalCaller(ctx context.Context) error {
	return RequireInternalCaller(ctx, s.access, "case feedback can only be viewed by internal users")
}

// GetCaseFeedback implements CaseService.
func (s *caseService) GetCaseFeedback(ctx context.Context, id string) (domain.CaseEmojiFeedback, error) {
	if err := s.requireInternalCaller(ctx); err != nil {
		return domain.CaseEmojiFeedback{}, err
	}
	if err := validateUUIDs("id", []string{id}); err != nil {
		return domain.CaseEmojiFeedback{}, err
	}

	row, found, err := s.repo.GetCaseFeedback(ctx, id)
	if err != nil {
		return domain.CaseEmojiFeedback{}, err
	}
	if !found {
		return domain.CaseEmojiFeedback{}, &apierror.NotFoundError{Msg: "no feedback has been submitted for this case"}
	}

	// AssessmentID is left at its zero value: this data source has no
	// assessment-instance concept to populate it from, unlike the
	// ServiceNow-backed path's own sys_id.
	return domain.CaseEmojiFeedback{
		ID: row.ID,
		Emoji: domain.CaseFeedbackEmojiRef{
			ID:            row.EmojiID,
			Name:          row.EmojiName,
			SelectedImage: row.EmojiSelectedImage,
		},
		ChipIDs:           row.ChipIDs,
		CreatedBy:         row.CreatedBy,
		CreatedOn:         row.CreatedOn,
		AdditionalComment: row.AdditionalComment,
	}, nil
}

// SubmitCaseFeedback implements CaseService.
func (s *caseService) SubmitCaseFeedback(ctx context.Context, id string, req domain.SubmitCaseFeedbackRequest) (domain.SubmitCaseFeedbackResponse, error) {
	if err := validateUUIDs("id", []string{id}); err != nil {
		return domain.SubmitCaseFeedbackResponse{}, err
	}
	if err := validateUUIDs("emojiId", []string{req.EmojiID}); err != nil {
		return domain.SubmitCaseFeedbackResponse{}, err
	}
	if err := validateUUIDs("chipIds", req.ChipIDs); err != nil {
		return domain.SubmitCaseFeedbackResponse{}, err
	}

	// A caller may only submit feedback for a case they actually have access
	// to -- enforced by CreateCaseFeedback's own existence/state check
	// (case_feedback_repo.go), which runs under this same request's
	// identity (stamped onto ctx once, by callerIdentityMiddleware, before
	// this handler ever ran): work_item's own RLS policy already makes a
	// case outside the caller's scope invisible to that query, the same
	// "exists, just not yours -> NotFoundError" posture every by-id case
	// read already has. Deliberately NOT re-checked here via a second,
	// separate GetCaseByID call (an earlier revision did this) -- that
	// would have been a second, much heavier query (GetCaseByID's own
	// ~15-join case-detail hydration, plus its tags/watchers round trips)
	// re-proving something RLS already guarantees for free on the one
	// lightweight query CreateCaseFeedback already runs.
	actor, err := s.resolveActor(ctx)
	if err != nil {
		return domain.SubmitCaseFeedbackResponse{}, err
	}

	created, err := s.repo.CreateCaseFeedback(ctx, id, repository.CreateCaseFeedbackParams{
		EmojiID:           req.EmojiID,
		ChipIDs:           req.ChipIDs,
		AdditionalComment: req.AdditionalComment,
		SubmittedByUserID: actor.ID,
		ActorEmail:        actor.Email,
	})
	if err != nil {
		return domain.SubmitCaseFeedbackResponse{}, err
	}

	return domain.SubmitCaseFeedbackResponse{
		Message: "Feedback submitted successfully.",
		Feedback: domain.CaseFeedbackResult{
			ID:        created.ID,
			CaseID:    id,
			CreatedBy: actor.Email,
			CreatedOn: created.CreatedOn,
		},
	}, nil
}

// descriptionImagesApply reports whether a create request's description images
// are checked and linked. Everyone is checked, with one exception: an
// announcement created with no user behind it (the scheduled auto-publish, which
// copies an announcement request's description to one case per project). There is
// no author to own a draft, so its image references could never pass, and refusing
// them would stop the announcement from being published at all. They are left as
// written (nothing is linked, as before description images existed). A caller with
// a token, and every other case type, is always checked.
func descriptionImagesApply(ctx context.Context, req domain.CreateCaseRequest) bool {
	return !(req.Type == "announcement" && callerEmailBestEffort(ctx) == "")
}
