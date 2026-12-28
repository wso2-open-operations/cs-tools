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
	// one), unlike publisher below, which genuinely is optional.
	projectContactRepo repository.ProjectContactRepository
	// publisher is nil when Event Hub is not configured.
	publisher EventPublisherService
	access    AccessService
	// srDefaultSeverity is the severity a service request created without one
	// gets (SERVICE_REQUEST_DEFAULT_SEVERITY); empty means low (S4). See
	// WithServiceRequestDefaultSeverity.
	srDefaultSeverity domain.CaseSeverity
	// slaEngine registers CSM-native SLA clocks for newly created cases and
	// revises them on a severity change -- see registerCaseSLAClocksEvent's own
	// doc comment. nil unless wired via WithSLAEngine.
	slaEngine SLAEngineService
	// csEngineerRole is config.Config.CSEngineerRole (CS_ENGINEER_ROLE) --
	// the role name that marks a comment author as a support engineer (see
	// completeResponseSLAOnComment's own doc comment). ""
	// (unconfigured) means this can never be confirmed, so that hook skips
	// entirely rather than guessing.
	csEngineerRole string
	// referenceDataRepo/deployedProductRepo back CreateCase's own project-type
	// product-category allow-list enforcement
	// (validateDeployedProductCategoryForType) -- both nil unless wired via
	// WithProductCategoryEnforcement, same optional-dependency posture as
	// publisher above.
	referenceDataRepo   repository.ReferenceDataRepository
	deployedProductRepo repository.DeployedProductRepository
	// srNotices runs the service-request automation and publishes the sr.*
	// events (see SRNoticeService). nil unless wired via WithSRNotices.
	srNotices srNotifier
	// srCatalog derives a service request's subject and description from its
	// catalog answers when the caller sent none (fillServiceRequestText). nil
	// unless wired via WithServiceRequestCatalog.
	srCatalog srCatalogReader
	// csmOnlyItems backs validateCSMOnlyCatalogItem. nil unless wired via
	// WithCSMOnlyCatalogItemCheck, in which case nothing is checked.
	csmOnlyItems csmOnlyCatalogItems
	// typeTransfer backs UpdateCase's type transfer (see transferCaseType). nil
	// unless wired via WithCaseTypeTransfer, in which case a request carrying a
	// type is refused as it was before the transfer existed.
	typeTransfer repository.CaseTypeTransferRepository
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

// WithProductCategoryEnforcement attaches the optional project-type
// category-allow-list check CreateCase applies at creation time (see
// validateDeployedProductCategoryForType) to an already-constructed
// CaseService. A separate wiring step rather than extending
// NewCaseService's own signature -- those
// constructors' doc comments already establish the precedent this follows:
// every existing call site (every test) keeps working completely unchanged, since this capability is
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
// CaseService built via NewCaseService (which has no csEngineerRole
// parameter at all). Without this, isSupportEngineerAuthor always
// returns false on that path, so a comment's author can never be confirmed
// as a support engineer: the response-SLA early-completion signal and
// events.CommentAddedPayload.IsSupportEngineerResponse both silently stay
// unset by default. Same post-
// construction wiring shape as WithProductCategoryEnforcement, for the same
// reason -- NewCaseService already has 60+ call sites (every test), and a
// signature change would touch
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
// already-constructed CaseService built via NewCaseService (which has no
// slaEngine parameter at all). Without this, s.slaEngine is always nil on this
// path, so CreateCase never registers a case's SLA clocks and UpdateCase
// never revises them on a severity change -- a real, reported gap: a case
// created without it got no SLA tracking whatsoever, from creation onward, regardless of its
// severity. Same post-construction wiring shape as WithCSEngineerRole, for
// the same reason -- optional, nil-safe to omit (every slaEngine call site in
// this file already tolerates s.slaEngine == nil), and every existing
// NewCaseService call site (60+, every test)
// keeps working completely unchanged. slaEngine may itself be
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
	return req.DeletedOnly && s.isCSMPortalCaller(ctx)
}

// isCSMPortalCaller is whether the request comes from the CSM portal backend.
// An unset client id never matches.
func (s *caseService) isCSMPortalCaller(ctx context.Context) bool {
	return s.csmPortalClientID != "" && auth.IdentityFromContext(ctx).ClientID == s.csmPortalClientID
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
// every existing NewCaseService call site keeps
// working unchanged. A no-op if svc is not a *caseService or cache is nil.
func WithCaseVolumeTrendCache(svc CaseService, cache CaseVolumeTrendCache) CaseService {
	if cs, ok := svc.(*caseService); ok && cache != nil {
		cs.volumeTrendCache = cache
	}
	return svc
}

// NewCaseService constructs a CaseService backed by the given repositories.
// publisher may be nil (see caseService.publisher's own doc comment). access
// scopes GetCaseByID/SearchCases's reads (see AccessService).
// projectContactRepo backs updateCaseWatchList's project-membership check.
func NewCaseService(repo repository.CaseRepository, userRepo repository.UserRepository, publisher EventPublisherService, access AccessService, projectContactRepo repository.ProjectContactRepository) CaseService {
	return &caseService{repo: repo, userRepo: userRepo, publisher: publisher, access: access, projectContactRepo: projectContactRepo}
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
// any caller-supplied case type value, before validCaseType or the
// Postgres repo's enum cast ever sees it, so every downstream consumer only ever has to know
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
// switch on req.Type and its repo payload-building afterwards) — every
// other check in this function, and everything downstream, only ever sees
// the canonical value.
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
	// Optional on every type; validated here so a malformed value is a clean
	// 400, rather than a raw "invalid input syntax for type uuid" surfacing from the INSERT.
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
	// are deliberately omitted, not just optional.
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
// struct (publisher, ...).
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

// requireProjectAcceptsS0 refuses severity S0 (catastrophic) on a case whose
// project's type does not list S0 in project_type.accepted_severity_values
// (migrations 0130 and 0326: Managed Cloud Subscription and Internal App
// Support). The list is read, not a type name, because the customer portal
// offers S0 from the same list. A case with no
// project, or a project with no type, does not accept it either. Called only
// when a write would make a case S0: create, a severity change, a transfer
// into "case". Nil-safe like validateDeployedProductCategoryForType: without
// referenceDataRepo wired the check is skipped.
func (s *caseService) requireProjectAcceptsS0(ctx context.Context, projectID string) error {
	if s.referenceDataRepo == nil {
		return nil
	}
	if projectID != "" {
		found, projectType, err := s.referenceDataRepo.GetProjectByID(ctx, projectID)
		if err != nil {
			return err
		}
		if found && projectType != nil && slices.Contains(projectType.AcceptedSeverityValues, "S0") {
			return nil
		}
	}
	return &apierror.ValidationError{Msg: "severity catastrophic (S0) is not accepted for this project's type"}
}

// CreateCase implements CaseService.
func (s *caseService) CreateCase(ctx context.Context, req domain.CreateCaseRequest) (domain.CreateCaseResponse, error) {
	if err := validateCreateCaseRequest(&req); err != nil {
		return domain.CreateCaseResponse{}, err
	}
	// Announcement cases are created by internal, non-read-only callers only;
	// the other types keep their existing rules.
	if req.Type == "announcement" {
		if err := RequireInternalWriter(ctx, s.access, "announcement cases can only be created by internal users"); err != nil {
			return domain.CreateCaseResponse{}, err
		}
	}
	if err := s.applyServiceRequestSeverityOnCreate(ctx, &req); err != nil {
		return domain.CreateCaseResponse{}, err
	}
	// CaseRepository.CreateCase has a dedicated query per type (case_repo.go's
	// createCaseTx dispatch), so all five are supported.
	switch req.Type {
	case "case", "announcement", "service_request", "engagement", "security_report_analysis":
		// supported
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
	staffOnlyItemByStaff, err := s.isStaffOnlyItemRaisedByStaff(ctx, req)
	if err != nil {
		return domain.CreateCaseResponse{}, err
	}
	if !staffOnlyItemByStaff {
		if err := s.validateDeployedProductCategoryForType(ctx, req); err != nil {
			return domain.CreateCaseResponse{}, err
		}
	}
	if req.Type != "service_request" && req.Severity == domain.CaseSeverityCatastrophic {
		if err := s.requireProjectAcceptsS0(ctx, req.ProjectID); err != nil {
			return domain.CreateCaseResponse{}, err
		}
	}
	if err := s.validateCSMOnlyCatalogItem(ctx, req); err != nil {
		return domain.CreateCaseResponse{}, err
	}
	// A service request raised from a staff-only item is hidden from the customer.
	req.IsInternal = staffOnlyItemByStaff
	// Before both create paths: derive subject and description for a service
	// request if not already provided.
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
	// Watcher eligibility check, before anything is written. (It re-reads the
	// caller via resolveActor; that is one extra lookup, and only when a watch
	// list was actually submitted.)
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
	// SLA-clock registration is scoped to slaClockEligibleCreateTypes (see that
	// var's own doc comment for which types are covered and why). Best-effort and nil-safe: s.slaEngine is nil
	// when WithSLAEngine was never wired in (e.g. CSM_SLA_ENGINE_ENABLED=
	// false, or no database configured at all), and a missing/failed clock
	// registration must never fail case creation, which has already
	// succeeded by this point. req.Severity/req.ProjectID are used directly
	// rather than a GetCaseByID re-fetch -- the request just written already
	// carries both.
	if s.slaEngine != nil && slaClockEligibleCreateTypes[req.Type] {
		clockSeverity := &req.Severity
		if req.Type == "service_request" {
			// A service request's severity never reaches the SLA engine.
			clockSeverity = nil
		}
		s.slaEngine.RegisterCaseClocks(ctx, c.ID, clockSeverity, req.ProjectID)
	}
	if len(watcherIDs) > 0 {
		// updated_by on the watcher write is the caller's email, taken from
		// the token validateCreateWatchList already accepted.
		callerEmail, _ := emailFromJWT(middleware.UserIDTokenFromContext(ctx))
		s.addRequestedWatchers(ctx, c.ID, callerEmail, watcherIDs)
	}
	// An announcement has no watch list (it is addressed to project contacts by
	// role, see announcementAudience), so its author is not subscribed.
	if req.Type != "announcement" {
		s.subscribeCreatorToWatchList(ctx, c.ID, c.CreatedBy)
	}
	// Watchers are persisted first (immediately above) because
	// publishCaseCreatedEvent's own GetCaseByID re-fetch needs them already
	// written to resolve Recipients.
	publishCaseCreatedEvent(ctx, s.publisher, s.getCaseForSLAAndEvents, s.announcementContactEmails, s.AccountDefaultWatcherEmails, s.AccountSRETeam, s.AccountCRETeam, req, c.ID)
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

// addDescriptionAsFirstComment gives a newly created case its first comment:
// the description itself, as a COMMENT by the creator at the case's creation
// time, so the case's activity does not start without its description.
//
// Written straight to the repository: it is the case's own history, not a new
// reply, so it publishes no case.comment_added, counts as no support engineer
// response, subscribes no watcher and, carrying the case's own created_on,
// leaves updated_on alone. An announcement is skipped (its description is
// already shown), as is a blank description. Best effort: the case already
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
// Best-effort: the case already exists by the time this runs, so a failure
// here must not fail the create -- logged rather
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
// belongs on the watch list. Not called for an announcement, which has no
// watch list (CreateCase skips it).
//
// creatorIdentity is c.CreatedBy, whatever shape it actually has -- NOT
// reliably a resolved platform user id. It is one
// only when req.CreatedBy arrived empty and was resolved from the caller's
// own token; in practice (confirmed live on a real deployment) it can
// already be an email by the time CreateCase runs. Binding it
// straight into work_item_watcher's real UUID user_id column the way
// AddCaseWatcherIfAbsent (the commenter-subscribe path, which always does
// have a resolved id from its own userRepo.GetUserByEmail call) does would
// fail silently and leave the creator unsubscribed -- found live.
// AddCaseWatcherByEmailIfAbsent resolves either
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

// announcementContactEmails resolves an announcement's contacts with the shared
// rule (resolveAnnouncementContacts) against this service's repository.
func (s *caseService) announcementContactEmails(ctx context.Context, projectID string, security bool) ([]string, error) {
	return resolveAnnouncementContacts(ctx, s.repo.ProjectContactEmailsByRole, s.repo.ProjectHasSecurityContact, projectID, security)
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

// AccountCRETeam implements CaseService.
func (s *caseService) AccountCRETeam(ctx context.Context, projectID, viewTeam string) (string, bool, error) {
	return s.repo.AccountCRETeam(ctx, projectID, viewTeam)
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

// requireInternalForNonPublicComment refuses a customer-side caller writing
// anything but a public comment: work notes and activity entries are
// support-team records. Only CreateCaseComment, the entry point that acts for the
// signed-in caller, calls it; CreateCaseCommentAs and CreateInternalCaseComment
// are for allow-listed clients and for the service's own bookkeeping writes.
// An invalid type is left for createCaseCommentAs to report.
func (s *caseService) requireInternalForNonPublicComment(ctx context.Context, req domain.CreateCaseCommentRequest) error {
	if req.Type == domain.CommentTypeComment || !validCommentType[req.Type] {
		return nil
	}
	return s.requireInternalCaseCaller(ctx, "only internal users may add a "+string(req.Type)+" entry")
}

// CreateCaseComment implements CaseService.
func (s *caseService) CreateCaseComment(ctx context.Context, req domain.CreateCaseCommentRequest) (domain.CreateCaseCommentResponse, error) {
	if err := s.requireInternalForNonPublicComment(ctx, req); err != nil {
		return domain.CreateCaseCommentResponse{}, err
	}
	email, name, err := s.commentAuthor(ctx)
	if err != nil {
		return domain.CreateCaseCommentResponse{}, err
	}
	return s.createCaseCommentAs(ctx, req, email, name, false)
}

// CreateInternalCaseComment implements CaseService: CreateCaseComment with the
// row itself written as the system identity (see the interface comment).
func (s *caseService) CreateInternalCaseComment(ctx context.Context, req domain.CreateCaseCommentRequest) (domain.CreateCaseCommentResponse, error) {
	// Not gated by the caller's scope: this is the service's own bookkeeping
	// write (for example the work note recorded when a customer escalates their
	// case), made after the caller's action was already authorised, and no
	// handler exposes it.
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
	req.AsSystem = req.AsSystem && s.isCSMPortalCaller(ctx)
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
	// (never touches Event Hub): a deployment without Event Hub configured
	// must not lose SLA tracking as a side effect either.
	if req.Type == domain.CommentTypeComment {
		s.completeResponseSLAOnComment(ctx, req.CaseID, isSupportEngineerResponse)
	}

	// Event publishing follows the write -- see
	// publishCaseCreatedEvent's own doc comment for why. authorName reuses
	// the actor already resolved above.
	if s.publisher != nil {
		if cv, err := s.GetCaseByID(ctx, req.CaseID); err != nil {
			slog.ErrorContext(ctx, "create comment: enrich case for case.comment_added publish failed", "caseId", req.CaseID)
		} else {
			cv.WatchList = s.caseEventWatchList(ctx, cv, cv.WatchList)
			publishCommentAddedEvent(ctx, s.publisher, s.AccountDefaultWatcherEmails, s.ProjectOnboardingInfo, cv, req, c.ID, authorName, actorEmail, isSupportEngineerResponse)
		}
	}

	// sr.comment_added, for a comment on a service request. Independent of
	// the case.comment_added publish above, which is skipped when a case has
	// no recipients.
	if s.srNotices != nil {
		s.srNotices.OnComment(ctx, req.CaseID, c.ID, req.Type, req.Content, actorEmail, authorName, c.CreatedOn)
	}

	// Last, after every other side effect of the comment itself: the
	// case.comment_added publish above precedes the case.status_changed publish
	// this may cause.
	s.applyCustomerReplyStateTransition(ctx, req, actorEmail)

	// The stored author, not the caller: a comment posted asSystem is stored as
	// "system" and the response must not name the real poster.
	createdBy := actorEmail
	if c.CreatedBy != nil && c.CreatedBy.Email != "" {
		createdBy = c.CreatedBy.Email
	}

	return domain.CreateCaseCommentResponse{
		Message: "Comment created successfully",
		Comment: domain.CaseCommentDetail{
			ID:        c.ID,
			CreatedOn: c.CreatedOn,
			CreatedBy: createdBy,
		},
	}, nil
}

// completeResponseSLAOnComment best-effort marks the case's CSM-native
// "response" SLA clock complete (SLAEngineService.CompleteResponseClock,
// idempotent -- see repository.SLAEngineRepository.CompleteClock's own doc
// comment) when isSupportEngineerResponse is true (see
// isSupportEngineerAuthor below for how that's decided). This
// closes a real, live-observed gap: a
// support engineer's reply never stopped the response clock on this path,
// so it kept running to breach regardless of how quickly the case was
// actually answered. Uses the CS_ENGINEER_ROLE config, checked via GetUserRoles.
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
//
// An announcement has no watch list (it is addressed to project contacts by
// role, see announcementAudience), so the repository insert is a no-op for one.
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
// is WSO2's turn to act again. Only a customer-visible comment
// (req.Type == comment, never a work note), only from exactly those two
// states (not Open/Work In Progress/Reopened, never Closed), only when the
// author is a customer (see isCustomerCommentAuthor), and the move is made by
// calling this service's own UpdateCase with State: WaitingOnWSO2 in-process,
// after the comment has been written -- so the status-changed event, the
// SLA state effects, the activity-feed entry stamped with the customer as the
// actor all happen exactly as for a manual move,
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
// and ConfirmCaseAttachment for the two-step upload),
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
	customer, staffContactCandidate, scope := s.customerActivityKind(ctx)
	if !customer && !staffContactCandidate {
		return
	}

	cv, err := s.GetCaseByID(ctx, caseID)
	if err != nil {
		slog.ErrorContext(ctx, activity+" state transition not evaluated, get case failed", "caseId", caseID)
		return
	}
	// Staff on the customer portal count as the customer only on a project they
	// are a contact of.
	if !customer && !isContactOfCaseProject(scope, &cv) {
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
// applyCustomerReplyStateTransition. The caller is known: an external caller (the resolved scope
// is neither Unrestricted nor HasInternalAccess -- the same predicate as
// repository.IsExternalCaller, and the exact complement of the "internal
// caller" UpdateCase's resolution-fields requirement uses) is a registered
// portal contact posting through the customer portal, so a customer. An
// internal caller -- WSO2 staff, a mixed identity that still has internal
// access, the system identity, an M2M client -- never is, whatever roles
// the author may also hold.
//
// No role list is consulted, although the Postgres user record does carry
// roles (UserRepository.GetUserRoles): a resolved
// identity leaves it no decision to make (internal is never a customer,
// external always is), and when no identity can be resolved the move could
// not be made anyway -- GetCaseByID and every Scoped repository write refuse
// to run without one -- so a role-based fallback would be dead code. A
// scope that cannot be resolved therefore answers false: can't confirm, not
// an error, the same posture as isSupportEngineerAuthor.
func (s *caseService) isCustomerCommentAuthor(ctx context.Context) bool {
	customer, _, _ := s.customerActivityKind(ctx)
	return customer
}

// customerActivityKind says whether the caller is a customer outright, and
// whether they are WSO2 staff on the customer portal who are a contact of at
// least one project, in which case they are a customer on those projects only
// (the caller then checks the case's project against the returned scope, so the
// scope is resolved once). Neither is true, and the scope is the zero scope
// (which matches no project), when it cannot be resolved.
func (s *caseService) customerActivityKind(ctx context.Context) (customer, staffContactCandidate bool, scope AccessScope) {
	if s.access == nil {
		return false, false, AccessScope{}
	}
	scope, err := s.access.ResolveScope(ctx)
	if err != nil {
		return false, false, AccessScope{}
	}
	if !scope.Unrestricted && !scope.HasInternalAccess {
		return true, false, scope
	}
	return false, scope.ViaCustomerPortal && len(scope.ContactProjectIDs) > 0, scope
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
	// Work notes are support-team records. The comment table's row policy hides
	// them from a customer-side session; the checks here keep this path correct
	// on its own.
	internalCaller := s.callerIsInternal(ctx)
	if !internalCaller && req.Filters != nil && req.Filters.Type != nil && *req.Filters.Type == domain.CommentTypeWorkNote {
		return domain.SearchCaseCommentsResponse{}, &apierror.ForbiddenError{Msg: "only internal users may read work notes"}
	}
	// The exclusion is part of the query, so the rows and the total agree and
	// every page is full; the in-memory filter below is defence only and leaves
	// total as the repository reported it.
	req.ExcludeWorkNotes = !internalCaller
	comments, total, err := s.repo.SearchCaseComments(ctx, req)
	if err != nil {
		return domain.SearchCaseCommentsResponse{}, err
	}
	if !internalCaller {
		comments = withoutWorkNotes(comments)
	}
	return domain.SearchCaseCommentsResponse{
		Comments: comments,
		Total:    total,
		Limit:    req.Pagination.Limit,
		Offset:   req.Pagination.Offset,
		HasMore:  req.Pagination.Offset+len(comments) < total,
	}, nil
}

// isContactOfCaseProject reports whether the caller is a registered contact of
// the project the case belongs to.
func isContactOfCaseProject(scope AccessScope, c *domain.CaseView) bool {
	return c != nil && c.ProjectDetails != nil && slices.Contains(scope.ContactProjectIDs, c.ProjectDetails.ID)
}

// UpdateCase implements CaseService.
func (s *caseService) UpdateCase(ctx context.Context, req domain.UpdateCaseRequest) (domain.UpdateCaseResponse, error) {
	if err := validateUUIDs("id", []string{req.ID}); err != nil {
		return domain.UpdateCaseResponse{}, err
	}
	// A type transfer has its own path: it moves the case between extension
	// tables -- see transferCaseType. Without the wiring it falls through
	// to the refusal below, exactly as before.
	if req.Type != nil && s.typeTransfer != nil {
		return s.transferCaseType(ctx, req)
	}
	// Fields with no Postgres implementation at all: a full type transfer
	// (unless wired, above), and everything that is only ever accepted
	// as PART of one -- engagementType/engagementPaymentType/issueType/
	// catalogId/catalogItemId/variables are rejected whenever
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
		return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "type, engagementType, engagementPaymentType, issueType, catalogId, catalogItemId, variables, addPublicComment, product, and publicTicket are not supported"}
	}

	// The exclusive/combinable split below: State/Severity/WorkState/WatchList/AssigneeEmail/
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
	// closed or solution_proposed only. They have no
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
	// Who may change what: the fields only the support team owns are refused up
	// front for a customer-side caller (see case_authz.go for the table). A
	// registered contact passes the row-level policies on their own project's
	// cases, which do not tell one column from another. Decided before dispatch
	// so no branch runs for a caller it is not meant for. The scope is only
	// resolved when the request names such a field, so a request made of
	// customer-side fields behaves as before.
	if fields := internalOnlyCaseUpdateFields(req); len(fields) > 0 {
		if err := s.requireInternalCaseCaller(ctx, "only internal users may change "+strings.Join(fields, ", ")); err != nil {
			return domain.UpdateCaseResponse{}, err
		}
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
	// A service request's severity is internal and has its own, narrower path
	// (no SLA revision, no notification, no mirror write). The record's type is
	// read first and a failed read fails the request (404, 5xx): the general
	// path below must never run for a record whose type could not be
	// established. The repository refuses a service request's severity write
	// that did not come through updateServiceRequestSeverity as well.
	if req.Severity != nil {
		cv, err := s.GetCaseByID(ctx, req.ID)
		if err != nil {
			return domain.UpdateCaseResponse{}, err
		}
		if cv.Type != nil && *cv.Type == "service_request" {
			return s.updateServiceRequestSeverity(ctx, req)
		}
		// S0 needs a project that accepts it. Checked on every S0 write, even
		// for a case read as S0 already: that read is not locked, so a
		// downgrade committed after it would otherwise let S0 back unchecked.
		if *req.Severity == domain.CaseSeverityCatastrophic {
			projectID := ""
			if cv.ProjectDetails != nil {
				projectID = cv.ProjectDetails.ID
			}
			if err := s.requireProjectAcceptsS0(ctx, projectID); err != nil {
				return domain.UpdateCaseResponse{}, err
			}
		}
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
	// changed" notification, nor gain a spurious activity-feed entry)
	// and, on a genuine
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

	// isInternalCaller resolves once and is reused below rather than calling
	// ResolveScope twice for the same request. "Internal" is
	// scope.Unrestricted OR scope.HasInternalAccess, not just Unrestricted
	// alone (a mixed-identity caller). A ResolveScope failure falls back to
	// internal, but a request that is changing state returns the scope error
	// directly: an external caller whose scope can't be resolved must not be
	// silently checked against the more permissive internal transition table.
	isInternalCaller := true
	// Staff on the customer portal act as the customer on the projects they are
	// a contact of, and keep their staff rules everywhere else -- except
	// closing, which they do from the CSM portal unless they are a contact.
	staffNotContactViaPortal := false
	if scope, err := s.access.ResolveScope(ctx); err == nil {
		isInternalCaller = scope.Unrestricted || scope.HasInternalAccess
		closing := req.State != nil && *req.State == domain.CaseStateClosed
		if isInternalCaller && scope.ViaCustomerPortal {
			if isContactOfCaseProject(scope, before) {
				isInternalCaller = false
			} else if closing {
				staffNotContactViaPortal = true
			}
		}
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
	// port). A before fetch failure (before == nil, or a case with no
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
		// Checked before the transition table so the answer is 403, not 400.
		if staffNotContactViaPortal {
			return domain.UpdateCaseResponse{}, &apierror.ForbiddenError{Msg: "Choreo Labs staff close cases from the CSM portal unless they are a contact of the case's project"}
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

	// Closing a "case" needs WSO2's resolution fields from internal callers and
	// none from external ones. Not needed when the state does not change. If the
	// state or type could not be read, the fields stay required.
	if req.State != nil && (*req.State == domain.CaseStateClosed || *req.State == domain.CaseStateSolutionProposed) {
		stateUnchanged := before != nil && before.State != nil && *before.State == *req.State
		if before == nil || before.Type == nil || *before.Type == "case" {
			if isInternalCaller && stateUnchanged {
				req.ExpectedState = before.State
			}
			if isInternalCaller && !stateUnchanged {
				if req.ResolutionCode == nil || req.Cause == nil || req.CloseNotes == nil || strings.TrimSpace(*req.CloseNotes) == "" {
					return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "resolutionCode, cause, and closeNotes are required when state is closed or solution_proposed"}
				}
			} else if !isInternalCaller && (req.ResolutionCode != nil || req.Cause != nil || req.CloseNotes != nil) {
				return domain.UpdateCaseResponse{}, &apierror.ValidationError{Msg: "resolutionCode, cause, and closeNotes are not allowed for external callers"}
			}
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
	c, oldSeverity, _, err := s.repo.UpdateCase(ctx, req, actorID)
	if err != nil {
		return domain.UpdateCaseResponse{}, err
	}

	// Deliberately independent of s.publisher (never touches Event Hub) --
	// see SLAEngineService.ApplyCaseStateEffects' own doc comment: a
	// deployment without Event Hub configured must not lose SLA
	// pause/resume/completion as a side effect. req.State != nil alone is
	// enough, not a genuine-change check -- every effect
	// ApplyCaseStateEffects applies is idempotent, so a caller re-PATCHing
	// the case's own current state just redundantly re-applies the same
	// effect harmlessly.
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

	// Event publishing follows the write -- see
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
			before.WatchList = s.caseEventWatchList(ctx, *before, before.WatchList)
			publishStatusChangedEvent(ctx, s.publisher, s.AccountDefaultWatcherEmails, s.AccountCRETeam, req.ID, label, *before)
		}
	}
	if req.Severity != nil && c.Severity != nil && derefSeverity(oldSeverity) != *c.Severity {
		if cv, err := s.GetCaseByID(ctx, req.ID); err != nil {
			slog.ErrorContext(ctx, "update case: enrich case for case.severity_changed publish failed", "caseId", req.ID)
		} else {
			// Clocks are revised BEFORE the publish below, not after -- same
			// race CreateCase's ordering avoids for case.created: csm-notification-service
			// reacts to case.severity_changed by re-registering its own
			// clocks from entity-service's current state, and a publish that
			// goes out before ReviseCaseClocks commits can read the OLD
			// clocks back. Deliberately independent of s.publisher -- revising
			// SLA clocks must not depend on Event Hub being configured.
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
			cv.WatchList = s.caseEventWatchList(ctx, cv, cv.WatchList)
			publishSeverityChangedEvent(ctx, s.publisher, s.AccountDefaultWatcherEmails, s.AccountSRETeam, s.AccountCRETeam, req.ID, string(derefSeverity(oldSeverity)), string(*c.Severity), cv)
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
// (WSO2 staff, who watch cases across every project, and who only an internal
// caller may add) nor a REGISTERED project_contact on the case's own project
// (the customer's own users, scoped to a project). Unlike an assignee, which is normally an internal engineer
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
// See caseEventWatchList/isActiveProjectWatcher for this same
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
	// This is a write path: a failed scope lookup is returned as it is, never
	// downgraded to customer-side (which would report a registered staff
	// caller's request as "not a registered contact").
	scope, err := s.callerScope(ctx)
	if err != nil {
		return err
	}
	internalCaller := isInternalScope(scope)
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
		// Staff who are not registered contacts can be added by an internal
		// caller only; a customer-side caller may add registered contacts and
		// nothing else, the same rule validateCreateWatchList applies at creation.
		if user.UserType == domain.UserTypeInternal && internalCaller {
			continue
		}
		who := user.Email
		if who == "" {
			who = user.Name
		}
		if who == "" {
			who = "a requested watcher"
		}
		return &apierror.ValidationError{Msg: s.watcherRejectionMessage(ctx, who)}
	}
	return nil
}

// watcherRejectionMessage is the 400 for a new watcher who is neither a
// registered contact nor staff. Staff can be added without a contact row, but
// the customer portal never offers that, so a caller from it (or one whose
// scope cannot be resolved) is told only about registered contacts.
func (s *caseService) watcherRejectionMessage(ctx context.Context, who string) string {
	msg := fmt.Sprintf("%s cannot be added as a watcher: only registered contacts of this case's project", who)
	if scope, err := s.access.ResolveScope(ctx); err == nil && !scope.ViaCustomerPortal {
		return msg + " (and internal users) can be added"
	}
	return msg + " can be added"
}

// caseEventWatchList is the watch list a case.* event about an existing case is
// addressed through. For every type but an announcement it keeps only the
// persisted watchers in watchList who are still eligible RIGHT NOW: INTERNAL staff, or a REGISTERED, INVITED
// or RE-INVITED project_contact on cv's own project (an invited contact is
// emailed too, and never gets the CSM link; adding a watcher still needs a
// REGISTERED one, see validateWatchListProjectMembership), re-run here
// immediately before a case.* email goes out for an existing case (comment added, status/severity changed, case assigned — never case
// creation, where a just-requested watcher couldn't possibly have gone
// stale within the same request). A watcher who has since left the project
// (deactivated) is silently dropped, logged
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
//
// An announcement has no watch list: for it this returns its announcementAudience
// instead (the project contacts holding its role, resolved now, plus the locked
// stakeholder rows), so every event publisher addresses it the way case.created
// does. Whether it is a security announcement is read from the database (type
// or the "Security Announcement" tag, as its visibility policy decides) and, if
// that read fails, assumed to be, so the audience is never widened by an error.
//
// A failed role lookup is logged and not propagated: the event is best-effort
// and goes out regardless, to the stakeholder rows and so the account's default
// watchers only, so that one event does not reach the role contacts. (The four
// publishers take no error from this step, and case.created, which resolves the
// same contacts itself, skips its event on the same failure instead.)
func (s *caseService) caseEventWatchList(ctx context.Context, cv domain.CaseView, watchList []domain.WatchListUser) []domain.WatchListUser {
	if isAnnouncementCase(cv) {
		var roleContacts []string
		if cv.ProjectDetails != nil {
			// Security by the database's own rule (type or tag), read for this
			// case rather than taken from cv, whose tags load best-effort. If it
			// cannot be read the announcement is treated as security, so the
			// audience is never widened on an error.
			security, secErr := s.repo.AnnouncementIsSecurity(ctx, cv.ID)
			if secErr != nil {
				slog.ErrorContext(ctx, "case event: classifying announcement failed, treating it as security", "caseId", cv.ID, "error", secErr)
				security = true
			}
			var err error
			roleContacts, err = s.announcementContactEmails(ctx, cv.ProjectDetails.ID, security)
			if err != nil {
				slog.ErrorContext(ctx, "case event: resolving announcement recipients failed", "caseId", cv.ID, "error", err)
			}
		}
		return announcementAudience(watchList, roleContacts)
	}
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

// isLiveContactState is whether a project_contact state counts as a contact
// for case emails: REGISTERED, INVITED or RE-INVITED. DEACTIVATED and a missing
// state do not. Only this pre-send check uses it; adding a watcher still needs
// a REGISTERED contact (validateWatchListProjectMembership).
func isLiveContactState(state string) bool {
	switch state {
	case "REGISTERED", "INVITED", "RE-INVITED":
		return true
	}
	return false
}

// isActiveProjectWatcher reports whether userID is still eligible to be
// emailed about a case on projectID: either INTERNAL staff, or a
// REGISTERED, INVITED or RE-INVITED project_contact on that project — the same two-part check validateWatchListProjectMembership
// applies inline for a watch-list edit, factored out here so
// caseEventWatchList can reuse it for a pre-send re-check instead.
func (s *caseService) isActiveProjectWatcher(ctx context.Context, projectID, userID string) (bool, error) {
	contact, err := s.projectContactRepo.GetProjectContactByUserID(ctx, projectID, userID, "")
	if err == nil && isLiveContactState(contact.RegistrationState) {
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
	if err := s.guardCustomerWatcherRemoval(ctx, cv, removedWatcherIDs(cv.WatchList, userIDs)); err != nil {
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

	return domain.UpdateCaseResponse{
		Message: "Case updated successfully",
		Case: domain.UpdatedCase{
			ID:        req.ID,
			UpdatedOn: updatedOn,
			WatchList: watchers,
		},
	}, nil
}

// removedWatcherIDs returns the persisted, non-locked watchers in current who
// are missing from submitted (the full desired list), comparing ids
// case-insensitively. A locked entry is an account stakeholder, synthesized on
// every read and never persisted, so there is nothing to remove.
func removedWatcherIDs(current []domain.WatchListUser, submitted []string) []string {
	keep := make(map[string]struct{}, len(submitted))
	for _, id := range submitted {
		keep[strings.ToLower(id)] = struct{}{}
	}
	var removed []string
	for _, w := range current {
		if w.Locked || w.ID == "" {
			continue
		}
		if _, ok := keep[strings.ToLower(w.ID)]; !ok {
			removed = append(removed, w.ID)
		}
	}
	return removed
}

// guardCustomerWatcherRemoval refuses a customer-portal caller removing a
// watcher who is not a live (REGISTERED, INVITED or RE-INVITED) contact of the
// case's project, i.e. support staff the customer did not add. Only watchers
// actually on the case's watch list count: naming anyone else removes nothing.
// Callers that did not come through the customer portal, and a scope that
// cannot be resolved, are not restricted here, and a case with no project has
// nothing to check against. The customer portal enforces the same rule in its
// editor, which this keeps from being bypassed by calling the API directly.
func (s *caseService) guardCustomerWatcherRemoval(ctx context.Context, cv domain.CaseView, removeIDs []string) error {
	if len(removeIDs) == 0 || cv.ProjectDetails == nil {
		return nil
	}
	scope, err := s.access.ResolveScope(ctx)
	if err != nil || !scope.ViaCustomerPortal {
		return nil
	}
	onList := make(map[string]struct{}, len(cv.WatchList))
	for _, w := range cv.WatchList {
		if !w.Locked && w.ID != "" {
			onList[strings.ToLower(w.ID)] = struct{}{}
		}
	}
	for _, id := range removeIDs {
		if _, ok := onList[strings.ToLower(id)]; !ok {
			continue
		}
		contact, err := s.projectContactRepo.GetProjectContactByUserID(ctx, cv.ProjectDetails.ID, id, "")
		if err == nil && isLiveContactState(contact.RegistrationState) {
			continue
		}
		var notFound *apierror.NotFoundError
		if err != nil && !errors.As(err, &notFound) {
			return err
		}
		return &apierror.ValidationError{Msg: "Support engineers cannot be removed from the watch list."}
	}
	return nil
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
	if err := s.guardCustomerWatcherRemoval(ctx, cv, req.RemoveWatchers); err != nil {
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
	// a stale "not yet assigned" state and both publish the same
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

	// Event publishing/activity-feed logging both follow the write -- see
	// publishCaseCreatedEvent's own doc comment for why.
	if changed {
		s.publishCaseAssigned(ctx, req.ID, assigneeName, assigneeEmail)
		s.recordFieldChangeActivity(ctx, req.ID, "assigned_to_id", previousAssigneeName, assigneeName, actor.Email)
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
// a no-op, echoing the existing timestamp rather than erroring).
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

	return domain.UpdateCaseResponse{
		Message: "Case updated successfully",
		Case: domain.UpdatedCase{
			ID:        req.ID,
			UpdatedOn: fixIssued,
			FixIssued: &fixIssued,
		},
	}, nil
}

// publishCaseAssigned publishes case.assigned (Recipients is
// the case's watch list only, bounded by publishCaseAssignedTimeout).
// This re-fetches the case AFTER the write:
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

	cv.WatchList = s.caseEventWatchList(ctx, cv, cv.WatchList)
	defaultWatchers := resolveCaseDefaultWatcherEmails(ctx, s.AccountDefaultWatcherEmails, cv, "update case")
	recipients := caseRecipients(cv, defaultWatchers)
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
		AssigneeName:       assigneeName,
		AssigneeEmail:      assigneeEmail,
		ProjectID:          projectID,
		CaseID:             caseID,
		CaseNumber:         cv.Number,
		WSO2CaseID:         cv.InternalID,
		CaseTitle:          cv.Subject,
		Recipients:         recipients,
		CustomerRecipients: caseCustomerRecipients(cv, defaultWatchers, recipients),
		RecipientUserIDs:   recipientUserIDs(cv, recipients),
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
// domain.UpdateCaseRequest.Acknowledge's own doc comment documents. Like
// updateCaseAssignee, there is no caller-role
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

	// Only publish when this call is the one that actually claimed it -- a
	// repeat Acknowledge:true against an already-acknowledged case changed
	// nothing in Postgres, so there's nothing new to react to.
	if !alreadyAcknowledged {
		s.publishCaseAcknowledged(ctx, req.ID, ackBy.Name)
		s.recordFieldChangeActivity(ctx, req.ID, "acknowledged_by_user_id", "", ackBy.Name, actor.Email)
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

// publishCaseAcknowledged publishes case.acknowledged
// (Chat-only, no Recipients/email reaction; bounded by
// publishCaseAcknowledgedTimeout). acknowledgerName comes straight from
// CaseRepository.AcknowledgeCase's own return value (ackBy.Name) rather
// than a second lookup -- this data source computed that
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
		Severity:         strings.ToUpper(string(derefSeverity(eventSeverity(cv)))),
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
// branch, not the field bundle below, because UpdateCase
// keeps parentId fully exclusive of every other field -- see this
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

	return domain.UpdateCaseResponse{
		Message: "Case updated successfully",
		Case:    domain.UpdatedCase{ID: req.ID, UpdatedOn: updatedOn},
	}, nil
}

// updateCaseFields implements UpdateCase's combinable "plain field" bundle --
// any subset of Subject/Description/DeploymentID/DeployedProductID/
// BestCaseFixEta/MostLikelyFixEta/WorstCaseFixEta/RelatedCaseID/
// WorkaroundProvided, matching UpdateCase's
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
	// fresh read ApplyCaseFieldEffects makes is already correct .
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

	// The relational schema has no account-level escalation state.
	// ParseCaseFieldFilters accepts the predicate, so without this guard the
	// predicate would be dropped and a 200 returned with a wider result set
	// than the caller asked for: reject loudly rather than implement it here.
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
// groupable field, in display order, so empty buckets are reported as zero.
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

	// A customer-side caller never gets work notes in the feed. They are left
	// out in the query (so the total agrees) and dropped again below as a
	// second line, should a row come back anyway.
	internalCaller := s.callerIsInternal(ctx)
	if !internalCaller {
		exclude := true
		req.ExcludeWorkNotes = &exclude
	}

	activity, total, err := s.repo.SearchCaseActivities(ctx, req)
	if err != nil {
		return domain.SearchCaseActivitiesResponse{}, err
	}
	if !internalCaller {
		kept := withoutWorkNoteActivity(activity)
		total -= len(activity) - len(kept)
		activity = kept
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
	if err := s.requireInternalCaseCaller(ctx, "only internal users may tag a case"); err != nil {
		return domain.Tag{}, err
	}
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

	return tag, nil
}

// RemoveCaseTag implements CaseService.
func (s *caseService) RemoveCaseTag(ctx context.Context, caseID, tagID string) error {
	if err := validateUUIDs("caseId", []string{caseID}); err != nil {
		return err
	}
	if err := validateUUIDs("tagId", []string{tagID}); err != nil {
		return err
	}
	if err := s.requireInternalCaseCaller(ctx, "only internal users may remove a case tag"); err != nil {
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

	return s.repo.RemoveCaseTag(ctx, caseID, tagID, actorEmail)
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

	// AssessmentID is left at its zero value: there is no
	// assessment-instance concept to populate it from.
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
