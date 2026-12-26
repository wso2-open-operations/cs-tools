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

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// Case field rules: who may change what.
//
// "Internal" below means a caller whose scope is Unrestricted (an internal
// user, or an allow-listed internal client) or has internal access (a user
// with both an internal and a customer record). Every other caller is
// "customer-side": a registered contact of the case's project. Row-level
// policies already confine a customer-side caller to the projects they
// belong to, but they do not distinguish one column from another, so the
// split below is what keeps a project contact from editing the fields the
// support team owns.
//
// The table is the single place the decisions live. isInternalOnly is true
// for a field only an internal caller may set; the customer portal backend
// sends none of those (see the regression notes beside each customer-side
// field).
//
//	field                                  customer-side   note
//	state                                  limited         closed, reopened, waiting_on_wso2 only, and
//	                                                       only along caseStateTransitionsExternal. That
//	                                                       rule is enforced by the state-transition guard
//	                                                       in UpdateCase (a 400), not repeated here.
//	resolutionCode, cause, closeNotes      as state        validated by UpdateCase next to the state.
//	subject, description                   allowed         case content the contact authored.
//	deploymentId, deployedProductId        allowed         case content the contact authored.
//	watchList, addWatchers, removeWatchers limited         only registered contacts of the case's project
//	                                                       can be added (see validateWatchListProjectMembership);
//	                                                       the customer portal sends exactly these.
//	severity                               internal only   a customer picks severity when creating a case.
//	workState                              internal only
//	assigneeEmail                          internal only
//	parentId                               internal only
//	acknowledge                            internal only
//	markFixIssued                          internal only
//	bestCaseFixEta, mostLikelyFixEta,      internal only
//	  worstCaseFixEta
//	relatedCaseId                          internal only   a customer links a related case when creating one.
//	workaroundProvided                     internal only
//	autocloseHoldUntil                     internal only
//
// Comments and tags:
//
//	comment type "comment"                 allowed         the only type the customer portal writes.
//	comment type "work_note", "activity"   internal only
//	add or remove a case tag               internal only   the customer portal has no tag route.
//	edit or delete a comment               internal only   the customer portal has no such call; the routes are internal only too.
//	adminReopen, reopenReason              internal only   accepted only from the CSM portal backend's client id,
//	                                                       checked where UpdateCase decides the state
//	                                                       transition (the adminReopen condition in
//	                                                       case_service.go).
//	actorEmail                             M2M only        honored only for a trusted M2M client, and only
//	                                                       with markFixIssued: checked in CaseHandler.PatchCase
//	                                                       (case_handler.go) and by UpdateCase's own
//	                                                       "only meaningful with markFixIssued" check.
//	read of work notes (comment or         internal only   work notes are removed from the comment and
//	  activity listings)                                   activity listings of a customer-side caller;
//	                                                       "activity" typed rows stay visible.
//
// Project settings are decided in project_update_service.go with the same
// notion of "internal".

// caseUpdateFieldRule is one row of the internal-only part of the table above.
type caseUpdateFieldRule struct {
	name string
	set  func(req domain.UpdateCaseRequest) bool
}

// internalOnlyCaseUpdateRules lists the request fields only an internal
// caller may set. The names are the request's own JSON field names, so the
// refusal reads like every other field-level message.
var internalOnlyCaseUpdateRules = []caseUpdateFieldRule{
	{"severity", func(r domain.UpdateCaseRequest) bool { return r.Severity != nil }},
	{"workState", func(r domain.UpdateCaseRequest) bool { return r.WorkState != nil }},
	{"assigneeEmail", func(r domain.UpdateCaseRequest) bool { return len(r.AssigneeEmail) > 0 }},
	{"parentId", func(r domain.UpdateCaseRequest) bool { return r.ParentID != nil }},
	{"acknowledge", func(r domain.UpdateCaseRequest) bool { return r.Acknowledge != nil }},
	{"markFixIssued", func(r domain.UpdateCaseRequest) bool { return r.MarkFixIssued != nil }},
	{"bestCaseFixEta", func(r domain.UpdateCaseRequest) bool { return r.BestCaseFixEta != nil }},
	{"mostLikelyFixEta", func(r domain.UpdateCaseRequest) bool { return r.MostLikelyFixEta != nil }},
	{"worstCaseFixEta", func(r domain.UpdateCaseRequest) bool { return r.WorstCaseFixEta != nil }},
	{"relatedCaseId", func(r domain.UpdateCaseRequest) bool { return r.RelatedCaseID != nil }},
	{"workaroundProvided", func(r domain.UpdateCaseRequest) bool { return r.WorkaroundProvided != nil }},
	{"autocloseHoldUntil", func(r domain.UpdateCaseRequest) bool { return r.AutocloseHoldUntil != nil }},
}

// internalOnlyCaseUpdateFields returns the names of the fields in req that
// only an internal caller may set, in table order.
func internalOnlyCaseUpdateFields(req domain.UpdateCaseRequest) []string {
	var fields []string
	for _, rule := range internalOnlyCaseUpdateRules {
		if rule.set(req) {
			fields = append(fields, rule.name)
		}
	}
	return fields
}

// isInternalScope reports whether scope belongs to an internal caller, by the
// same two-flag test UpdateCase's state-transition guard uses: Unrestricted
// (an internal user or an allow-listed internal client) OR HasInternalAccess
// (a user with both an internal and a customer record, whose data visibility
// is still the customer's projects).
//
// Which rule applies where: this one decides who may set a support-team field,
// write or edit a comment, tag a case, or read work notes, in the case,
// comment and project-settings services, because a person who is staff stays
// staff for those actions. RequireInternalCaller (Unrestricted only) is the
// stricter test used for route-level and service-level gates that open
// data-wide access. A mixed user passes this test, but the comment table's
// row policy keys on Unrestricted alone, so such a user's work-note write or
// read is still decided by the database: the policy, not this guard, is what
// limits them to the customer-visible rows.
func isInternalScope(scope AccessScope) bool {
	return scope.Unrestricted || scope.HasInternalAccess
}

// callerScope resolves the caller's scope. It uses the access service when one
// is wired, otherwise the scope the request middleware attached to ctx; with
// neither it refuses, so a caller that cannot be placed is never treated as
// internal.
func (s *caseService) callerScope(ctx context.Context) (AccessScope, error) {
	if s.access != nil {
		return s.access.ResolveScope(ctx)
	}
	if scope, ok := repository.CallerIdentityFromContext(ctx); ok {
		return scope, nil
	}
	return AccessScope{}, &apierror.UnauthorizedError{Msg: "the caller cannot be identified"}
}

// callerIsInternal is true only when the caller's scope resolves and is
// internal. Any failure to resolve counts as customer-side: it is used where
// the answer narrows what is shown or written.
func (s *caseService) callerIsInternal(ctx context.Context) bool {
	scope, err := s.callerScope(ctx)
	return err == nil && isInternalScope(scope)
}

// requireInternalCaseCaller refuses a caller that is not internal with
// forbiddenMsg. A scope that cannot be resolved is returned as the error
// ResolveScope reported.
func (s *caseService) requireInternalCaseCaller(ctx context.Context, forbiddenMsg string) error {
	scope, err := s.callerScope(ctx)
	if err != nil {
		return err
	}
	if !isInternalScope(scope) {
		return &apierror.ForbiddenError{Msg: forbiddenMsg}
	}
	return nil
}

// withoutWorkNotes drops work notes from a comment page. The comment table's
// row policy hides them from a customer-side session at the source; this keeps
// the service correct on its own as well.
func withoutWorkNotes(comments []domain.CaseComment) []domain.CaseComment {
	out := make([]domain.CaseComment, 0, len(comments))
	for _, c := range comments {
		if c.Type != domain.CommentTypeWorkNote {
			out = append(out, c)
		}
	}
	return out
}

// withoutWorkNoteActivity is withoutWorkNotes for the activity feed, whose
// comment entries carry the comment type in CommentType.
func withoutWorkNoteActivity(activity []domain.CaseActivity) []domain.CaseActivity {
	out := make([]domain.CaseActivity, 0, len(activity))
	for _, a := range activity {
		if a.CommentType != nil && *a.CommentType == domain.CommentTypeWorkNote {
			continue
		}
		out = append(out, a)
	}
	return out
}
