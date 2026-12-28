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
	"fmt"
	"log/slog"
	"strings"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// WithCaseTypeTransfer attaches the case type transfer (PATCH /cases/{id}
// with a "type") to an already-constructed CaseService, the same
// post-construction wiring as WithProductCategoryEnforcement and for the same
// reason. Without it a type change is refused as it was before this existed
// (a case type change is not supported). A no-op if svc is not a
// *caseService or repo does not implement repository.CaseTypeTransferRepository.
func WithCaseTypeTransfer(svc CaseService, repo repository.CaseRepository) CaseService {
	cs, ok := svc.(*caseService)
	if !ok {
		return svc
	}
	if tr, ok := repo.(repository.CaseTypeTransferRepository); ok {
		cs.typeTransfer = tr
	}
	return svc
}

// transferableCaseTypes are the types a case can be moved between.
// "announcement" and the hosting_* types are system-managed and are neither a
// source nor a target (the webapp's dialog offers exactly these four).
var transferableCaseTypes = map[string]bool{
	"case":                     true,
	"engagement":               true,
	"service_request":          true,
	"security_report_analysis": true,
}

// otherFieldsAlongsideType names every field of the request that may not ride
// along with a type transfer. type, severity (for "case"), issueType,
// engagementType, engagementPaymentType, catalogId, catalogItemId and
// variables are the transfer's own and are judged per target.
func otherFieldsAlongsideType(req domain.UpdateCaseRequest) []string {
	var set []string
	add := func(name string, present bool) {
		if present {
			set = append(set, name)
		}
	}
	add("state", req.State != nil)
	add("workState", req.WorkState != nil)
	add("watchList", req.WatchList != nil)
	add("addWatchers", len(req.AddWatchers) > 0)
	add("removeWatchers", len(req.RemoveWatchers) > 0)
	add("assigneeEmail", len(req.AssigneeEmail) > 0)
	add("resolutionCode", req.ResolutionCode != nil)
	add("cause", req.Cause != nil)
	add("closeNotes", req.CloseNotes != nil)
	add("parentId", req.ParentID != nil)
	add("relatedCaseId", req.RelatedCaseID != nil)
	add("autocloseHoldUntil", req.AutocloseHoldUntil != nil)
	add("subject", req.Subject != nil)
	add("description", req.Description != nil)
	add("deploymentId", req.DeploymentID != nil)
	add("deployedProductId", req.DeployedProductID != nil)
	add("bestCaseFixEta", req.BestCaseFixEta != nil)
	add("mostLikelyFixEta", req.MostLikelyFixEta != nil)
	add("worstCaseFixEta", req.WorstCaseFixEta != nil)
	add("addPublicComment", req.AddPublicComment != nil)
	add("product", req.Product != nil)
	add("publicTicket", req.PublicTicket != nil)
	add("acknowledge", req.Acknowledge != nil)
	add("workaroundProvided", req.WorkaroundProvided != nil)
	add("markFixIssued", req.MarkFixIssued != nil)
	return set
}

// validateCaseTypeTransfer validates a request that carries a type and returns
// the canonical target type, rejecting invalid transfers with these words:
//
//   - the type is one of the four transferable types (aliases such as
//     "default_case" resolved first);
//   - nothing else rides along but the transfer's own companions;
//   - "case" needs a severity AND an issue type (the severity also decides
//     Incident (S0-S3) vs Query (S4) in ServiceNow);
//   - "engagement" needs an engagement type AND a payment type;
//   - "service_request" needs a catalog, a catalog item and at least one answer;
//   - "security_report_analysis" takes no companion at all.
func validateCaseTypeTransfer(req domain.UpdateCaseRequest) (string, error) {
	if req.Type == nil {
		return "", &apierror.ValidationError{Msg: "type is required"}
	}
	target := normalizeCaseType(*req.Type)
	if !validCaseType[target] {
		return "", &apierror.ValidationError{Msg: "type contains invalid value: " + *req.Type}
	}
	if !transferableCaseTypes[target] {
		return "", &apierror.ValidationError{Msg: "type " + target + " is system-managed and cannot be a transfer target"}
	}
	if others := otherFieldsAlongsideType(req); len(others) > 0 {
		return "", &apierror.ValidationError{Msg: "type cannot be combined with any other field in the same request (got " + strings.Join(others, ", ") + ")"}
	}

	hasEngagement := req.EngagementType != nil || req.EngagementPaymentType != nil
	hasCatalog := req.CatalogID != nil || req.CatalogItemID != nil || len(req.Variables) > 0
	switch target {
	case "engagement":
		if req.EngagementType == nil {
			return "", &apierror.ValidationError{Msg: "engagementType is required when type is \"engagement\""}
		}
		if req.EngagementPaymentType == nil {
			return "", &apierror.ValidationError{Msg: "engagementPaymentType is required when type is \"engagement\""}
		}
		if hasCatalog {
			return "", &apierror.ValidationError{Msg: "catalogId, catalogItemId, and variables are only accepted when type is \"service_request\""}
		}
		if req.IssueType != nil {
			return "", &apierror.ValidationError{Msg: "issueType is only accepted when type is \"case\""}
		}
		if req.Severity != nil {
			return "", &apierror.ValidationError{Msg: "severity may only accompany type when type is \"case\""}
		}
		if !validEngagementType[*req.EngagementType] {
			return "", &apierror.ValidationError{Msg: "engagementType contains invalid value: " + string(*req.EngagementType)}
		}
		if !validEngagementPaymentType[*req.EngagementPaymentType] {
			return "", &apierror.ValidationError{Msg: "engagementPaymentType contains invalid value: " + string(*req.EngagementPaymentType)}
		}
	case "service_request":
		if req.CatalogID == nil || req.CatalogItemID == nil {
			return "", &apierror.ValidationError{Msg: "catalogId and catalogItemId are required when type is \"service_request\""}
		}
		if len(req.Variables) == 0 {
			return "", &apierror.ValidationError{Msg: "variables must contain at least one entry when type is \"service_request\""}
		}
		if hasEngagement {
			return "", &apierror.ValidationError{Msg: "engagementType and engagementPaymentType are only accepted when type is \"engagement\""}
		}
		if req.IssueType != nil {
			return "", &apierror.ValidationError{Msg: "issueType is only accepted when type is \"case\""}
		}
		if req.Severity != nil {
			return "", &apierror.ValidationError{Msg: "severity may only accompany type when type is \"case\""}
		}
		if err := validateUUIDs("catalogId", []string{*req.CatalogID}); err != nil {
			return "", err
		}
		if err := validateUUIDs("catalogItemId", []string{*req.CatalogItemID}); err != nil {
			return "", err
		}
		for i, v := range req.Variables {
			if err := validateUUIDs(fmt.Sprintf("variables[%d].id", i), []string{v.ID}); err != nil {
				return "", err
			}
		}
	case "case":
		if hasEngagement || hasCatalog {
			return "", &apierror.ValidationError{Msg: "engagementType and engagementPaymentType are only accepted when type is \"engagement\"; catalogId, catalogItemId, and variables are only accepted when type is \"service_request\""}
		}
		if req.Severity == nil {
			return "", &apierror.ValidationError{Msg: "severity is required when type is \"case\""}
		}
		if req.IssueType == nil {
			return "", &apierror.ValidationError{Msg: "issueType is required when type is \"case\""}
		}
		if !validCaseSeverity[*req.Severity] {
			return "", &apierror.ValidationError{Msg: "severity contains invalid value: " + string(*req.Severity)}
		}
		if !validCaseIssueType[*req.IssueType] {
			return "", &apierror.ValidationError{Msg: "issueType contains invalid value: " + string(*req.IssueType)}
		}
	default: // security_report_analysis
		if hasEngagement || hasCatalog {
			return "", &apierror.ValidationError{Msg: "engagementType and engagementPaymentType are only accepted when type is \"engagement\"; catalogId, catalogItemId, and variables are only accepted when type is \"service_request\""}
		}
		if req.IssueType != nil {
			return "", &apierror.ValidationError{Msg: "issueType is only accepted when type is \"case\""}
		}
		if req.Severity != nil {
			return "", &apierror.ValidationError{Msg: "severity may only accompany type when type is \"case\""}
		}
	}
	return target, nil
}

// transferCaseType implements UpdateCase for a request that carries a type: a
// case moved to Case (an Incident at S0-S3, a Query at S4), Engagement,
// Service Request or Security Report Analysis.
//
// Internal callers only: there is no ServiceNow role layer deciding this, and a
// customer must never be able to re-type a case (customer-portal's BFF forwards
// whatever PATCH a customer's session builds).
//
// The new extension row keeps the state the case already had. The case keeps
// its number, id, project, deployment, watchers, tags, comments and
// attachments: all of them live on the work item, not on the type's extension
// row.
//
// What follows a committed transfer is best-effort and never undoes it:
//   - an activity entry ("Type: Case → Engagement");
//   - the CSM SLA clocks: a case moved INTO "case" gets a fresh set for its
//     severity (S4, a Query, only has the response clock), and one moved OUT of
//     "case" has its clocks cancelled, since the severity-keyed policy no longer
//     applies. This is exactly what ReviseCaseClocks does for a severity change;
//   - time cards: re-marked billable inside the transaction when the LOW/S4
//     boundary is crossed (repository.TransferCaseType).
func (s *caseService) transferCaseType(ctx context.Context, req domain.UpdateCaseRequest) (domain.UpdateCaseResponse, error) {
	if err := RequireInternalCaller(ctx, s.access, "only internal users can change a case's type"); err != nil {
		return domain.UpdateCaseResponse{}, err
	}
	target, err := validateCaseTypeTransfer(req)
	if err != nil {
		return domain.UpdateCaseResponse{}, err
	}
	// Hand the canonical type on: "default_case" means "case" to everything below.
	req.Type = &target

	// A transfer into "case" at S0 needs a project that accepts S0, the same
	// rule as a severity change (requireProjectAcceptsS0).
	if target == "case" && req.Severity != nil && *req.Severity == domain.CaseSeverityCatastrophic {
		cv, err := s.GetCaseByID(ctx, req.ID)
		if err != nil {
			return domain.UpdateCaseResponse{}, err
		}
		projectID := ""
		if cv.ProjectDetails != nil {
			projectID = cv.ProjectDetails.ID
		}
		if err := s.requireProjectAcceptsS0(ctx, projectID); err != nil {
			return domain.UpdateCaseResponse{}, err
		}
	}

	// Resolved best-effort, like every other branch of UpdateCase that records
	// who did something: a caller whose token cannot be resolved still transfers.
	var actorEmail string
	if actor, err := s.resolveActor(ctx); err == nil {
		actorEmail = actor.Email
	}

	plan := repository.CaseTypeTransfer{
		CaseID:                req.ID,
		TargetType:            target,
		Severity:              req.Severity,
		IssueType:             req.IssueType,
		EngagementType:        req.EngagementType,
		EngagementPaymentType: req.EngagementPaymentType,
		ActorEmail:            actorEmail,
	}

	result, err := s.typeTransfer.TransferCaseType(ctx, plan, nil)
	if err != nil {
		return domain.UpdateCaseResponse{}, err
	}

	s.recordFieldChangeActivity(ctx, req.ID, "type", humanizeSnakeCase(result.PreviousType), humanizeSnakeCase(result.Type), actorEmail)

	if s.slaEngine != nil {
		switch {
		case result.Type == "case":
			s.slaEngine.ReviseCaseClocks(ctx, req.ID, result.Severity, result.ProjectID)
			s.publishCaseTypeChanged(ctx, req.ID, result)
		case result.PreviousType == "case":
			s.slaEngine.ReviseCaseClocks(ctx, req.ID, nil, result.ProjectID)
			s.publishCaseTypeChanged(ctx, req.ID, result)
		}
	}

	// A ticket that transfers INTO security_report_analysis gets the same
	// case.created event (and therefore the same Chat alert,
	// SendSecurityReportAnalysisAlert) a case genuinely created as one would —
	// reusing publishCaseCreatedEvent rather than inventing a second,
	// type-transfer-specific event, since the consuming side already knows
	// how to turn one into the right card for this type and nothing else
	// about it differs. This is the one gap "no event is published on a type
	// transfer" (this function's own history) left open in practice: an S4
	// case is never alerted on creation (isLowSeverity in dispatch.go), so a
	// case quietly transferred into security_report_analysis — now tracked
	// by Security Center, not a best-efforts support tier — would otherwise
	// never get a Chat alert at all. Gated on the DESTINATION type alone,
	// regardless of what it transferred from (a case of any severity, an
	// engagement, a service request): every one of those already had its own
	// creation alert (or, for a case, deliberately didn't, per the same
	// severity gate) for the type it WAS; this is a distinct notification
	// for the type it IS now. publishCaseCreatedEvent re-fetches the case
	// fresh via getCaseByID, so it reads the already-committed new type,
	// recipients and content — no caller-supplied fields matter here beyond
	// Type (the only one the function branches on) and the case id. Not
	// gated on the reverse direction (a ticket transferred OUT of
	// security_report_analysis) or into any other type: only this one
	// destination was asked for, and only this one needs it, since SRA is
	// the only type never otherwise reached for a case whose source
	// severity never got a creation alert.
	if result.Type == "security_report_analysis" {
		publishCaseCreatedEvent(ctx, s.publisher, s.GetCaseByID, s.announcementContactEmails, s.AccountDefaultWatcherEmails, s.AccountSRETeam, s.AccountCRETeam, domain.CreateCaseRequest{Type: "security_report_analysis"}, req.ID)
	}

	resp := domain.UpdateCaseResponse{
		Message: "Case type changed successfully.",
		Case: domain.UpdatedCase{
			ID:        req.ID,
			UpdatedOn: result.UpdatedOn,
			UpdatedBy: actorEmail,
			State:     result.State,
			Severity:  result.Severity,
			Type:      result.Type,
			WorkState: result.WorkState,
		},
	}
	// A catastrophic case cannot be a service request: it was stored one level
	// lower. The transfer did not fail; the caller is told, in a form it can
	// build a notice on.
	if d := result.SeverityDowngrade; d != nil {
		resp.Warnings = append(resp.Warnings, domain.ResponseWarning{
			Code:    domain.ResponseWarningSeverityDowngraded,
			Message: "A service request cannot have severity " + string(d.From) + "; it was set to " + string(d.To) + ".",
			From:    string(d.From),
			To:      string(d.To),
		})
	}
	return resp, nil
}

// publishCaseTypeChanged tells csm-notification-service's own SLA engine
// that this case's clocks were just revised (ReviseCaseClocks, called right
// before this by both of this function's own call sites) -- see
// events.TypeCaseTypeChanged's own doc comment for the incident this
// closes. Best-effort: a case/comment/incident create already tolerates a
// publish failure without failing the request (see publishCaseCreatedEvent's
// own doc comment for the same posture), and this is no different -- the
// type transfer itself has already committed by the time this runs.
// CaseNumber/WSO2CaseID/CaseTitle/Product/Team are resolved via a fresh
// GetCaseByID (the request/result values on hand don't carry them) purely
// for display on a future breach card; a failed read still publishes with
// them blank rather than skipping the publish altogether, since the clock
// re-sync this event exists for needs only CaseID/Priority to work
// correctly.
func (s *caseService) publishCaseTypeChanged(ctx context.Context, caseID string, result repository.CaseTypeTransferResult) {
	if s.publisher == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, publishSeverityChangedTimeout)
	defer cancel()

	priority := ""
	if result.Severity != nil {
		priority = strings.ToUpper(string(*result.Severity))
	}
	payload := events.CaseTypeChangedPayload{
		CaseID:       caseID,
		Priority:     priority,
		PreviousType: result.PreviousType,
		NewType:      result.Type,
	}
	if cv, err := s.GetCaseByID(ctx, caseID); err == nil {
		payload.CaseNumber = cv.Number
		payload.WSO2CaseID = cv.InternalID
		payload.CaseTitle = cv.Subject
		payload.Product = caseProductName(cv)
		payload.Team = caseTeamName(cv)
		payload.NewEngagementType = derefString(cv.EngagementType)
	} else {
		slog.WarnContext(ctx, "update case: could not resolve display fields for case.type_changed, publishing without them", "caseId", caseID, "err", err)
	}

	body, err := json.Marshal(payload)
	if err != nil {
		slog.ErrorContext(ctx, "update case: encode case.type_changed payload failed", "caseId", caseID, "error", err)
		return
	}
	if err := s.publisher.Publish(ctx, events.TypeCaseTypeChanged, caseID, body); err != nil {
		slog.ErrorContext(ctx, "update case: publish case.type_changed failed", "caseId", caseID)
		return
	}
	slog.InfoContext(ctx, "update case: case.type_changed published", "caseId", caseID)
}
