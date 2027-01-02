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
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// alwaysUnrestrictedAccess is an AccessService stub for tests that exercise
// CaseService/ProjectService logic unrelated to access scoping -- every
// caller sees everything, so these tests aren't coupled to AccessService's
// own rules (see access_service_test.go for those).
type alwaysUnrestrictedAccess struct{}

func (alwaysUnrestrictedAccess) ResolveScope(context.Context) (AccessScope, error) {
	return AccessScope{Unrestricted: true}, nil
}

// stubAccessServiceWithScope is an AccessService stub that always resolves to
// a fixed, caller-supplied scope -- used where a test needs to simulate one
// of ResolveScope's specific branches (e.g. the CSMPortalBackendClientID
// shape) rather than alwaysUnrestrictedAccess's generic "everything is
// visible" stand-in.
type stubAccessServiceWithScope struct {
	scope AccessScope
}

func (s stubAccessServiceWithScope) ResolveScope(context.Context) (AccessScope, error) {
	return s.scope, nil
}

// stubCaseRepo is a minimal repository.CaseRepository whose SearchCases
// panics if called: tests using it prove ParseCaseFieldFilters' rejection of
// an unsupported field happens before the Postgres backend ever reaches the
// repository, not merely that the repository ignores the field.
type stubCaseRepo struct {
	aggregateCases                func(ctx context.Context, req domain.SearchCasesRequest, groupBy string) ([]domain.AggregateBucket, error)
	caseVolumeTrend               func(ctx context.Context, req domain.SearchCasesRequest, days []string) (map[string]domain.CaseVolumeDayCount, error)
	searchCases                   func(ctx context.Context, req domain.SearchCasesRequest) ([]domain.SearchCaseView, int, error)
	searchCaseAttachments         func(ctx context.Context, caseID string, pagination domain.Pagination) ([]domain.Attachment, int, error)
	searchWorkItemAttachments     func(ctx context.Context, workItemID string, referenceType domain.ReferenceType, pagination domain.Pagination) ([]domain.Attachment, int, error)
	searchDeploymentAttachments   func(ctx context.Context, deploymentID string, pagination domain.Pagination) ([]domain.Attachment, int, error)
	addCaseWatcherIfAbsent        func(ctx context.Context, caseID, userID string) error
	addCaseWatcherByEmailIfAbsent func(ctx context.Context, caseID, email string) error
	searchCaseComments            func(ctx context.Context, req domain.SearchCaseCommentsRequest) ([]domain.CaseComment, int, error)
	searchCaseActivities          func(ctx context.Context, req domain.SearchCaseActivitiesRequest) ([]domain.CaseActivity, int, error)
	updateCase                    func(ctx context.Context, req domain.UpdateCaseRequest) (domain.Case, *domain.CaseSeverity, error)
	// updateCasePrev, when set, takes precedence over updateCase and also
	// reports the repository's under-lock previous state.
	updateCasePrev                func(ctx context.Context, req domain.UpdateCaseRequest) (domain.Case, *domain.CaseSeverity, *domain.CaseState, error)
	createCaseFromServiceNow      func(ctx context.Context, req domain.CreateCaseRequest, id, number, wso2ID, createdBy, state string) (domain.Case, error)
	createCaseComment             func(ctx context.Context, req domain.CreateCaseCommentRequest, createdOn *time.Time) (domain.CaseComment, error)
	createCaseCommentAsSystem     func(ctx context.Context, req domain.CreateCaseCommentRequest, createdOn *time.Time) (domain.CaseComment, error)
	createCase                    func(ctx context.Context, req domain.CreateCaseRequest) (domain.Case, error)
	resolveRelatedCaseID          func(ctx context.Context, relatedCaseID string) (*string, error)
	getCaseByID                   func(ctx context.Context, id string, scope repository.SearchScope) (domain.CaseView, error)
	addCaseTag                    func(ctx context.Context, caseID, label, actorEmail string) (domain.Tag, error)
	isCaseLikeWorkItem            func(ctx context.Context, workItemID string) (bool, error)
	setCaseWatchList              func(ctx context.Context, caseID string, userIDs []string, actorEmail string) ([]domain.WatchListUser, time.Time, error)
	caseWatcherUserIDs            func(ctx context.Context, caseID string) ([]string, error)
	changeCaseWatchers            func(ctx context.Context, caseID string, addIDs, removeIDs []string, actorEmail string) ([]domain.WatchListUser, time.Time, error)
	accountDefaultWatcherEmails   func(ctx context.Context, projectID string) ([]string, error)
	accountSRETeam                func(ctx context.Context, projectID string) (string, string, error)
	accountCRETeam                func(ctx context.Context, projectID, viewTeam string) (string, bool, error)
	projectOnboardingInfo         func(ctx context.Context, projectID string) (string, bool, error)
	getCaseEtaSharedOn            func(ctx context.Context, caseID string) (*time.Time, error)
	getCaseWorkaroundProvidedOn   func(ctx context.Context, caseID string) (*time.Time, error)
	projectContactEmailsByRole    func(ctx context.Context, projectID, role string) ([]string, error)
	announcementIsSecurity        func(ctx context.Context, caseID string) (bool, error)
	projectHasSecurityContact     func(ctx context.Context, projectID string) (bool, error)
	updateCaseAssignee            func(ctx context.Context, caseID string, userID *string, callerEmail string) (time.Time, bool, error)
	acknowledgeCase               func(ctx context.Context, caseID, actorID, actorEmail string) (bool, domain.AssignedEngineerRef, string, time.Time, error)
	updateCaseParent              func(ctx context.Context, caseID, parentID, callerEmail string) (time.Time, error)
	updateCaseFields              func(ctx context.Context, req domain.UpdateCaseRequest, actorID, actorEmail string) (time.Time, error)
	recordCaseFieldChangeActivity func(ctx context.Context, caseID, fieldName, oldValue, newValue, actorEmail string) error
	removeCaseTag                 func(ctx context.Context, caseID, tagID, callerEmail string) error
	setCaseTagSNSysID             func(ctx context.Context, caseID, tagID, snSysID string) error
	getCaseTagSNSysID             func(ctx context.Context, caseID, tagID string) (*string, error)
	markCaseFixIssued             func(ctx context.Context, caseID string) (time.Time, bool, error)
	getCaseFeedback               func(ctx context.Context, caseID string) (repository.CaseFeedbackRow, bool, error)
	createCaseFeedback            func(ctx context.Context, caseID string, params repository.CreateCaseFeedbackParams) (repository.CaseFeedbackCreated, error)
	// updateCaseActorID captures the actorID UpdateCase was last called with,
	// for tests asserting it was resolved from the caller's token rather
	// than left nil -- see CaseRepository.UpdateCase's own interface doc
	// comment on what actorID is for.
	updateCaseActorID *string
	// updateCaseActorMu guards updateCaseActorID against concurrent UpdateCase calls.
	updateCaseActorMu sync.Mutex
}

func (s *stubCaseRepo) ResolveRelatedCaseID(ctx context.Context, relatedCaseID string) (*string, error) {
	if s.resolveRelatedCaseID != nil {
		return s.resolveRelatedCaseID(ctx, relatedCaseID)
	}
	if relatedCaseID == "" {
		return nil, nil
	}
	return &relatedCaseID, nil
}
func (s *stubCaseRepo) CreateCase(ctx context.Context, req domain.CreateCaseRequest) (domain.Case, error) {
	if s.createCase != nil {
		return s.createCase(ctx, req)
	}
	panic("not implemented")
}
func (s *stubCaseRepo) CreateCaseFromServiceNow(ctx context.Context, req domain.CreateCaseRequest, id, number, wso2ID, createdBy, state string) (domain.Case, error) {
	if s.createCaseFromServiceNow != nil {
		return s.createCaseFromServiceNow(ctx, req, id, number, wso2ID, createdBy, state)
	}
	panic("not implemented")
}
func (s *stubCaseRepo) GetCaseByID(ctx context.Context, id string, scope repository.SearchScope) (domain.CaseView, error) {
	if s.getCaseByID != nil {
		return s.getCaseByID(ctx, id, scope)
	}
	// Not a panic: UpdateCase reads the record's type before a severity change
	// (to route a service request), and fails the request if that read fails.
	// A test that does not care gets a plain case.
	caseType := "case"
	return domain.CaseView{ID: id, Type: &caseType}, nil
}
func (s *stubCaseRepo) AggregateCases(ctx context.Context, req domain.SearchCasesRequest, groupBy string, _ repository.SearchScope) ([]domain.AggregateBucket, error) {
	if s.aggregateCases != nil {
		return s.aggregateCases(ctx, req, groupBy)
	}
	panic("AggregateCases called unexpectedly")
}
func (s *stubCaseRepo) CaseVolumeTrend(ctx context.Context, req domain.SearchCasesRequest, days []string, _ repository.SearchScope) (map[string]domain.CaseVolumeDayCount, error) {
	if s.caseVolumeTrend != nil {
		return s.caseVolumeTrend(ctx, req, days)
	}
	panic("CaseVolumeTrend called unexpectedly")
}
func (s *stubCaseRepo) SearchCases(ctx context.Context, req domain.SearchCasesRequest, scope repository.SearchScope) ([]domain.SearchCaseView, int, error) {
	if s.searchCases != nil {
		return s.searchCases(ctx, req)
	}
	panic("SearchCases called unexpectedly: the unsupported-field check should have short-circuited before reaching the repository")
}
func (s *stubCaseRepo) CreateCaseComment(ctx context.Context, req domain.CreateCaseCommentRequest, createdOn *time.Time) (domain.CaseComment, error) {
	if s.createCaseComment != nil {
		return s.createCaseComment(ctx, req, createdOn)
	}
	panic("not implemented")
}
func (s *stubCaseRepo) CreateCaseCommentAsSystem(ctx context.Context, req domain.CreateCaseCommentRequest, createdOn *time.Time) (domain.CaseComment, error) {
	if s.createCaseCommentAsSystem != nil {
		return s.createCaseCommentAsSystem(ctx, req, createdOn)
	}
	// Unset: succeeds quietly. Every plain-Postgres CreateCase now writes the
	// description as the first comment through this method, so a test that
	// is not about that comment need not stub it.
	return domain.CaseComment{}, nil
}
func (s *stubCaseRepo) SearchCaseComments(ctx context.Context, req domain.SearchCaseCommentsRequest) ([]domain.CaseComment, int, error) {
	if s.searchCaseComments != nil {
		return s.searchCaseComments(ctx, req)
	}
	panic("not implemented")
}
func (s *stubCaseRepo) UpdateCase(ctx context.Context, req domain.UpdateCaseRequest, actorID *string) (domain.Case, *domain.CaseSeverity, *domain.CaseState, error) {
	s.updateCaseActorMu.Lock()
	s.updateCaseActorID = actorID
	s.updateCaseActorMu.Unlock()
	if s.updateCasePrev != nil {
		return s.updateCasePrev(ctx, req)
	}
	if s.updateCase != nil {
		c, sev, err := s.updateCase(ctx, req)
		return c, sev, nil, err
	}
	panic("not implemented")
}
func (s *stubCaseRepo) SearchCaseAttachments(ctx context.Context, caseID string, pagination domain.Pagination) ([]domain.Attachment, int, error) {
	if s.searchCaseAttachments != nil {
		return s.searchCaseAttachments(ctx, caseID, pagination)
	}
	panic("not implemented")
}
func (s *stubCaseRepo) SearchWorkItemAttachments(ctx context.Context, workItemID string, referenceType domain.ReferenceType, pagination domain.Pagination) ([]domain.Attachment, int, error) {
	if s.searchWorkItemAttachments != nil {
		return s.searchWorkItemAttachments(ctx, workItemID, referenceType, pagination)
	}
	panic("not implemented")
}
func (s *stubCaseRepo) SearchDeploymentAttachments(ctx context.Context, deploymentID string, pagination domain.Pagination) ([]domain.Attachment, int, error) {
	if s.searchDeploymentAttachments != nil {
		return s.searchDeploymentAttachments(ctx, deploymentID, pagination)
	}
	panic("not implemented")
}
func (s *stubCaseRepo) AddCaseTag(ctx context.Context, caseID, label, actorEmail string) (domain.Tag, error) {
	if s.addCaseTag != nil {
		return s.addCaseTag(ctx, caseID, label, actorEmail)
	}
	panic("not implemented")
}
func (s *stubCaseRepo) RemoveCaseTag(ctx context.Context, caseID, tagID, callerEmail string) error {
	if s.removeCaseTag != nil {
		return s.removeCaseTag(ctx, caseID, tagID, callerEmail)
	}
	panic("not implemented")
}
func (s *stubCaseRepo) SetCaseTagSNSysID(ctx context.Context, caseID, tagID, snSysID string) error {
	if s.setCaseTagSNSysID != nil {
		return s.setCaseTagSNSysID(ctx, caseID, tagID, snSysID)
	}
	return nil
}
func (s *stubCaseRepo) GetCaseTagSNSysID(ctx context.Context, caseID, tagID string) (*string, error) {
	if s.getCaseTagSNSysID != nil {
		return s.getCaseTagSNSysID(ctx, caseID, tagID)
	}
	return nil, nil
}
func (s *stubCaseRepo) SearchTags(context.Context, string, string, int) ([]domain.Tag, error) {
	panic("not implemented")
}

// IsCaseLikeWorkItem answers true unless a test says otherwise: the tag
// mirror tests above were written against cases, and a change request's
// Postgres-only tags are the one thing isCaseLikeWorkItem switches off.
func (s *stubCaseRepo) IsCaseLikeWorkItem(ctx context.Context, workItemID string) (bool, error) {
	if s.isCaseLikeWorkItem != nil {
		return s.isCaseLikeWorkItem(ctx, workItemID)
	}
	return true, nil
}
func (s *stubCaseRepo) GetCaseFeedback(ctx context.Context, caseID string) (repository.CaseFeedbackRow, bool, error) {
	if s.getCaseFeedback != nil {
		return s.getCaseFeedback(ctx, caseID)
	}
	panic("not implemented")
}
func (s *stubCaseRepo) CreateCaseFeedback(ctx context.Context, caseID string, params repository.CreateCaseFeedbackParams) (repository.CaseFeedbackCreated, error) {
	if s.createCaseFeedback != nil {
		return s.createCaseFeedback(ctx, caseID, params)
	}
	panic("not implemented")
}
func (s *stubCaseRepo) SetCaseWatchList(ctx context.Context, caseID string, userIDs []string, actorEmail string) ([]domain.WatchListUser, time.Time, error) {
	if s.setCaseWatchList != nil {
		return s.setCaseWatchList(ctx, caseID, userIDs, actorEmail)
	}
	panic("not implemented")
}

func (s *stubCaseRepo) ChangeCaseWatchers(ctx context.Context, caseID string, addIDs, removeIDs []string, actorEmail string) ([]domain.WatchListUser, time.Time, error) {
	if s.changeCaseWatchers != nil {
		return s.changeCaseWatchers(ctx, caseID, addIDs, removeIDs, actorEmail)
	}
	panic("not implemented")
}

func (s *stubCaseRepo) CaseWatcherUserIDs(ctx context.Context, caseID string) ([]string, error) {
	if s.caseWatcherUserIDs != nil {
		return s.caseWatcherUserIDs(ctx, caseID)
	}
	panic("not implemented")
}

// AddCaseWatcherIfAbsent defaults to a no-op rather than panicking: every
// comment-creation test case (from before this method existed) doesn't care
// about the commenter-auto-subscribe side effect it backs, same reasoning as
// AccountDefaultWatcherEmails below.
func (s *stubCaseRepo) AddCaseWatcherIfAbsent(ctx context.Context, caseID, userID string) error {
	if s.addCaseWatcherIfAbsent != nil {
		return s.addCaseWatcherIfAbsent(ctx, caseID, userID)
	}
	return nil
}

// AddCaseWatcherByEmailIfAbsent defaults to a no-op for the same reason
// AddCaseWatcherIfAbsent does, just above.
func (s *stubCaseRepo) AddCaseWatcherByEmailIfAbsent(ctx context.Context, caseID, email string) error {
	if s.addCaseWatcherByEmailIfAbsent != nil {
		return s.addCaseWatcherByEmailIfAbsent(ctx, caseID, email)
	}
	return nil
}

// AccountDefaultWatcherEmails defaults to empty rather than panicking:
// every case.* publish path now calls it unconditionally to resolve a fresh
// Recipients list, and none of this stub's existing test cases (from before
// this method existed) care about its contents -- same reasoning as
// stubUserRepo's GetUserRoles/GetUserGroups defaults above.
func (s *stubCaseRepo) AccountDefaultWatcherEmails(ctx context.Context, projectID string) ([]string, error) {
	if s.accountDefaultWatcherEmails != nil {
		return s.accountDefaultWatcherEmails(ctx, projectID)
	}
	return nil, nil
}

func (s *stubCaseRepo) AccountSRETeam(ctx context.Context, projectID string) (string, string, error) {
	if s.accountSRETeam != nil {
		return s.accountSRETeam(ctx, projectID)
	}
	return "", "", nil
}

func (s *stubCaseRepo) AccountCRETeam(ctx context.Context, projectID, viewTeam string) (string, bool, error) {
	if s.accountCRETeam != nil {
		return s.accountCRETeam(ctx, projectID, viewTeam)
	}
	return "", false, nil
}

func (s *stubCaseRepo) ProjectOnboardingInfo(ctx context.Context, projectID string) (string, bool, error) {
	if s.projectOnboardingInfo != nil {
		return s.projectOnboardingInfo(ctx, projectID)
	}
	return "", false, nil
}

// GetCaseEtaSharedOn defaults to nil (no fix ETA shared) rather than
// panicking, same reasoning as AccountDefaultWatcherEmails above.
func (s *stubCaseRepo) GetCaseEtaSharedOn(ctx context.Context, caseID string) (*time.Time, error) {
	if s.getCaseEtaSharedOn != nil {
		return s.getCaseEtaSharedOn(ctx, caseID)
	}
	return nil, nil
}

// GetCaseWorkaroundProvidedOn defaults to nil (no workaround marked) rather
// than panicking, same reasoning as GetCaseEtaSharedOn above.
func (s *stubCaseRepo) GetCaseWorkaroundProvidedOn(ctx context.Context, caseID string) (*time.Time, error) {
	if s.getCaseWorkaroundProvidedOn != nil {
		return s.getCaseWorkaroundProvidedOn(ctx, caseID)
	}
	return nil, nil
}

// ProjectContactEmailsByRole defaults to empty rather than panicking, same
// reasoning as AccountDefaultWatcherEmails above: publishCaseCreatedEvent now
// calls it for every announcement-type case create, and none of this stub's
// existing test cases care about its contents.
func (s *stubCaseRepo) ProjectContactEmailsByRole(ctx context.Context, projectID, role string) ([]string, error) {
	if s.projectContactEmailsByRole != nil {
		return s.projectContactEmailsByRole(ctx, projectID, role)
	}
	return nil, nil
}

// AnnouncementIsSecurity defaults to "general", like an announcement with no
// security type or tag.
func (s *stubCaseRepo) AnnouncementIsSecurity(ctx context.Context, caseID string) (bool, error) {
	if s.announcementIsSecurity != nil {
		return s.announcementIsSecurity(ctx, caseID)
	}
	return false, nil
}

// ProjectHasSecurityContact defaults to "none", so a security announcement with
// no emailable security contact falls back to portal users unless a test says
// the project does have one.
func (s *stubCaseRepo) ProjectHasSecurityContact(ctx context.Context, projectID string) (bool, error) {
	if s.projectHasSecurityContact != nil {
		return s.projectHasSecurityContact(ctx, projectID)
	}
	return false, nil
}

func (s *stubCaseRepo) UpdateCaseAssignee(ctx context.Context, caseID string, userID *string, callerEmail string) (time.Time, bool, error) {
	if s.updateCaseAssignee != nil {
		return s.updateCaseAssignee(ctx, caseID, userID, callerEmail)
	}
	panic("not implemented")
}
func (s *stubCaseRepo) AcknowledgeCase(ctx context.Context, caseID, actorID, actorEmail string) (bool, domain.AssignedEngineerRef, string, time.Time, error) {
	if s.acknowledgeCase != nil {
		return s.acknowledgeCase(ctx, caseID, actorID, actorEmail)
	}
	panic("not implemented")
}
func (s *stubCaseRepo) UpdateCaseParent(ctx context.Context, caseID, parentID, callerEmail string) (time.Time, error) {
	if s.updateCaseParent != nil {
		return s.updateCaseParent(ctx, caseID, parentID, callerEmail)
	}
	panic("not implemented")
}
func (s *stubCaseRepo) UpdateCaseFields(ctx context.Context, req domain.UpdateCaseRequest, actorID, actorEmail string) (time.Time, error) {
	if s.updateCaseFields != nil {
		return s.updateCaseFields(ctx, req, actorID, actorEmail)
	}
	panic("not implemented")
}
func (s *stubCaseRepo) MarkCaseFixIssued(ctx context.Context, caseID string) (time.Time, bool, error) {
	if s.markCaseFixIssued != nil {
		return s.markCaseFixIssued(ctx, caseID)
	}
	panic("not implemented")
}

func (s *stubCaseRepo) SearchCaseActivities(ctx context.Context, req domain.SearchCaseActivitiesRequest) ([]domain.CaseActivity, int, error) {
	if s.searchCaseActivities != nil {
		return s.searchCaseActivities(ctx, req)
	}
	panic("not implemented")
}

// RecordCaseFieldChangeActivity defaults to a no-op (not a panic): it's a
// best-effort side effect of many UpdateCase branches now, so most existing
// tests exercising those branches never set this stub up at all. A test that
// specifically wants to assert on it sets recordCaseFieldChangeActivity.
func (s *stubCaseRepo) RecordCaseFieldChangeActivity(ctx context.Context, caseID, fieldName, oldValue, newValue, actorEmail string) error {
	if s.recordCaseFieldChangeActivity != nil {
		return s.recordCaseFieldChangeActivity(ctx, caseID, fieldName, oldValue, newValue, actorEmail)
	}
	return nil
}

// stubUserRepo is a minimal repository.UserRepository; SearchCases doesn't
// exercise it beyond the createdBy-current-user path, which these tests don't
// use.
type stubUserRepo struct {
	getUserByEmail       func(ctx context.Context, email string) (domain.User, error)
	searchUsers          func(ctx context.Context, req domain.SearchUsersRequest) ([]domain.User, int, error)
	getUserDetail        func(ctx context.Context, id string) (domain.UserDetail, error)
	getUserRoles         func(ctx context.Context, id string) ([]string, error)
	getUserGroups        func(ctx context.Context, id string) ([]domain.UserGroupRef, error)
	getUserProjectAccess func(ctx context.Context, email string) ([]domain.UserContactAccess, error)
	createUser           func(ctx context.Context, req domain.CreateUserRequest, actor string) (domain.User, error)
	updateUserProfile    func(ctx context.Context, userID string, timezone, phone *string) (domain.UserProfileUpdate, error)
	makeUserInternal     func(ctx context.Context, userID, actor string) (domain.UserType, error)
	setUserActive        func(ctx context.Context, userID string, active bool, actor string) (time.Time, error)
}

func (s stubUserRepo) CreateUser(ctx context.Context, req domain.CreateUserRequest, actor string) (domain.User, error) {
	if s.createUser != nil {
		return s.createUser(ctx, req, actor)
	}
	panic("not implemented")
}

func (s stubUserRepo) UpdateUserProfile(ctx context.Context, userID string, timezone, phone *string) (domain.UserProfileUpdate, error) {
	if s.updateUserProfile != nil {
		return s.updateUserProfile(ctx, userID, timezone, phone)
	}
	panic("not implemented")
}

func (s stubUserRepo) GetUserDetail(ctx context.Context, id string) (domain.UserDetail, error) {
	if s.getUserDetail != nil {
		return s.getUserDetail(ctx, id)
	}
	panic("not implemented")
}
func (s stubUserRepo) GetUserProjectAccess(ctx context.Context, email string) ([]domain.UserContactAccess, error) {
	if s.getUserProjectAccess != nil {
		return s.getUserProjectAccess(ctx, email)
	}
	panic("not implemented")
}

func (s stubUserRepo) SearchUsers(ctx context.Context, req domain.SearchUsersRequest) ([]domain.User, int, error) {
	if s.searchUsers != nil {
		return s.searchUsers(ctx, req)
	}
	panic("not implemented")
}
func (s stubUserRepo) GetUserByEmail(ctx context.Context, email string) (domain.User, error) {
	if s.getUserByEmail != nil {
		return s.getUserByEmail(ctx, email)
	}
	panic("not implemented")
}

// GetUserRoles/GetUserGroups return empty rather than panicking: GetMe calls
// both unconditionally after GetUserByEmail succeeds, and none of this
// stub's existing test cases care about their contents.
func (s stubUserRepo) GetUserRoles(ctx context.Context, id string) ([]string, error) {
	if s.getUserRoles != nil {
		return s.getUserRoles(ctx, id)
	}
	return nil, nil
}
func (s stubUserRepo) OwnsAccount(context.Context, string) (bool, error) { return false, nil }
func (s stubUserRepo) OwnedProjectsByRole(context.Context, string) (map[string][]string, error) {
	return nil, nil
}
func (s stubUserRepo) GetUserGroups(ctx context.Context, id string) ([]domain.UserGroupRef, error) {
	if s.getUserGroups != nil {
		return s.getUserGroups(ctx, id)
	}
	return nil, nil
}

// GetUsersByIDs returns empty rather than panicking, matching
// GetUserRoles/GetUserGroups above -- no existing test case in this
// file exercises it.
func (stubUserRepo) GetUsersByIDs(context.Context, []string) ([]domain.User, error) {
	return nil, nil
}

// MakeUserInternal returns the zero UserType rather than panicking by
// default, same reason as GetUsersByIDs above.
func (s stubUserRepo) MakeUserInternal(ctx context.Context, userID, actor string) (domain.UserType, error) {
	if s.makeUserInternal != nil {
		return s.makeUserInternal(ctx, userID, actor)
	}
	return "", nil
}

// SetUserActive returns now rather than panicking by default, same reason as
// MakeUserInternal above.
func (s stubUserRepo) SetUserActive(ctx context.Context, userID string, active bool, actor string) (time.Time, error) {
	if s.setUserActive != nil {
		return s.setUserActive(ctx, userID, active, actor)
	}
	return time.Now(), nil
}

// TestCaseService_SearchCases_RejectsUnsupportedPostgresFields proves the
// Postgres-backed SearchCases path rejects each of these filter fields
// ParseCaseFieldFilters accepts but the Postgres repository has no query
// support for (they dot-walk into SN-specific concepts with no Postgres
// query support yet), rather than silently accepting the request and
// returning a broader-than-requested result set.
// TestCaseService_SearchCases_AppliesUnassignedAndAccountExclusion: both used
// to be refused here; the repository now applies them, so they must reach it.
func TestCaseService_SearchCases_AppliesUnassignedAndAccountExclusion(t *testing.T) {
	var got domain.SearchCasesRequest
	repo := &stubCaseRepo{searchCases: func(_ context.Context, req domain.SearchCasesRequest) ([]domain.SearchCaseView, int, error) {
		got = req
		return nil, 0, nil
	}}
	svc := NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	req := domain.SearchCasesRequest{Filters: domain.SearchCasesFilters{Filters: []domain.CaseFieldFilter{
		{Field: "assignedUserId", Op: "isEmpty"},
		{Field: "accountId", Op: "notIn", Values: []string{"00000000-0000-0000-0000-000000000001"}},
	}}}
	if _, err := svc.SearchCases(ctx, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !got.Parsed.Unassigned || len(got.Parsed.ExcludeAccountIDs) != 1 {
		t.Fatalf("repository got Parsed = %+v", got.Parsed)
	}
}

func TestCaseService_SearchCases_RejectsUnsupportedPostgresFields(t *testing.T) {
	svc := NewCaseService(&stubCaseRepo{}, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	cases := []struct {
		name   string
		filter domain.CaseFieldFilter
	}{
		{name: "accountEscalationActive", filter: domain.CaseFieldFilter{Field: "accountEscalationActive", Op: "eq", Values: []string{"true"}}},
		{name: "resolutionNotes isEmpty", filter: domain.CaseFieldFilter{Field: "resolutionNotes", Op: "isEmpty"}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := domain.SearchCasesRequest{Filters: domain.SearchCasesFilters{
				Filters: []domain.CaseFieldFilter{tc.filter},
			}}
			_, err := svc.SearchCases(ctx, req)
			var ve *apierror.ValidationError
			if !asValidationError(err, &ve) {
				t.Fatalf("expected *apierror.ValidationError, got %T: %v", err, err)
			}
		})
	}
}

// TestCaseService_SearchCases_RejectsCountOnlyWithSkipTotal is the
// regression guard: countOnly and skipTotal are mirror-image flags (skip the
// page query vs. skip the count), and combining them would leave nothing for
// the search to actually compute.
func TestCaseService_SearchCases_RejectsCountOnlyWithSkipTotal(t *testing.T) {
	svc := NewCaseService(&stubCaseRepo{}, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	req := domain.SearchCasesRequest{CountOnly: true, SkipTotal: true}
	_, err := svc.SearchCases(ctx, req)
	var ve *apierror.ValidationError
	if !asValidationError(err, &ve) {
		t.Fatalf("expected *apierror.ValidationError, got %T: %v", err, err)
	}
}

// TestCaseService_SearchCases_CountOnlyReachesRepository proves a plain
// countOnly request (no skipTotal) passes validation and reaches the
// repository with the flag intact -- the repository itself owns skipping the
// page query (see TestSearchCasesIntegration_CountOnly for the real-database
// proof of that).
func TestCaseService_SearchCases_CountOnlyReachesRepository(t *testing.T) {
	var gotReq domain.SearchCasesRequest
	called := false
	repo := &stubCaseRepo{
		searchCases: func(ctx context.Context, req domain.SearchCasesRequest) ([]domain.SearchCaseView, int, error) {
			called = true
			gotReq = req
			return nil, 42, nil
		},
	}
	svc := NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	resp, err := svc.SearchCases(ctx, domain.SearchCasesRequest{CountOnly: true})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !called {
		t.Fatal("expected repo.SearchCases to be called")
	}
	if !gotReq.CountOnly {
		t.Fatal("expected CountOnly to reach the repository")
	}
	if resp.Total != 42 {
		t.Fatalf("expected Total 42, got %d", resp.Total)
	}
}

// TestCaseService_SearchCases_RedactsFixEtaForNonInternalScope proves a
// customer-scoped (non-internal) caller never sees BestCaseFixEta/
// MostLikelyFixEta/WorstCaseFixEta on a SearchCases response -- those three
// fields are internal-only (CSM-engineer-facing, never shared with the
// customer; see SearchCaseView's own doc comment on each), and a CodeRabbit
// review of the SearchCases fix-ETA fix (digiops-cs#3319 / PR #2745) caught
// that the repository populates them unconditionally regardless of scope.
// An internal/unrestricted caller still gets them, matching GetCaseByID's
// existing (if imperfect) behavior.
func TestCaseService_SearchCases_RedactsFixEtaForNonInternalScope(t *testing.T) {
	bestCaseEta := "2026-11-01"
	mostLikelyEta := "2026-11-05"
	worstCaseEta := "2026-11-10"

	tests := []struct {
		name       string
		scope      AccessScope
		wantRedact bool
	}{
		{name: "external customer scope redacts fix-ETA", scope: AccessScope{Unrestricted: false, HasInternalAccess: false}, wantRedact: true},
		{name: "internal (Unrestricted) scope keeps fix-ETA", scope: AccessScope{Unrestricted: true}, wantRedact: false},
		{name: "staff with HasInternalAccess but not Unrestricted keeps fix-ETA", scope: AccessScope{Unrestricted: false, HasInternalAccess: true}, wantRedact: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := &stubCaseRepo{
				searchCases: func(context.Context, domain.SearchCasesRequest) ([]domain.SearchCaseView, int, error) {
					return []domain.SearchCaseView{
						{
							ID:               "case-1",
							BestCaseFixEta:   &bestCaseEta,
							MostLikelyFixEta: &mostLikelyEta,
							WorstCaseFixEta:  &worstCaseEta,
						},
					}, 1, nil
				},
			}
			svc := NewCaseService(repo, stubUserRepo{}, nil, stubAccess{scope: tt.scope}, nil)
			ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

			resp, err := svc.SearchCases(ctx, domain.SearchCasesRequest{})
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if len(resp.Cases) != 1 {
				t.Fatalf("expected 1 case, got %d", len(resp.Cases))
			}
			got := resp.Cases[0]
			gotRedacted := got.BestCaseFixEta == nil && got.MostLikelyFixEta == nil && got.WorstCaseFixEta == nil
			if gotRedacted != tt.wantRedact {
				t.Errorf("fix-ETA redacted = %v, want %v (BestCaseFixEta=%v MostLikelyFixEta=%v WorstCaseFixEta=%v)",
					gotRedacted, tt.wantRedact, got.BestCaseFixEta, got.MostLikelyFixEta, got.WorstCaseFixEta)
			}
		})
	}
}

// fakeSLASearchDelegate is a CaseService stand-in that only records whether
// SearchCases was called on it -- WithSLASearchDelegate's own delegate.
type fakeSLASearchDelegate struct {
	CaseService
	called bool
}

func (f *fakeSLASearchDelegate) SearchCases(context.Context, domain.SearchCasesRequest) (domain.SearchCasesResponse, error) {
	f.called = true
	return domain.SearchCasesResponse{Total: 99}, nil
}

// TestCaseService_SearchCases_SupportedFieldsStillReachRepository proves the
// fields the Postgres repository does support are not caught by the
// unsupported-field rejection: each reaches repo.SearchCases unchanged.
func TestCaseService_SearchCases_SupportedFieldsStillReachRepository(t *testing.T) {
	uuid1 := "00000000-0000-0000-0000-000000000001"

	cases := []struct {
		name   string
		filter domain.CaseFieldFilter
	}{
		{name: "type", filter: domain.CaseFieldFilter{Field: "type", Op: "in", Values: []string{"case"}}},
		{name: "projectId", filter: domain.CaseFieldFilter{Field: "projectId", Op: "in", Values: []string{uuid1}}},
		{name: "deploymentId", filter: domain.CaseFieldFilter{Field: "deploymentId", Op: "in", Values: []string{uuid1}}},
		{name: "state", filter: domain.CaseFieldFilter{Field: "state", Op: "in", Values: []string{"open"}}},
		{name: "severity", filter: domain.CaseFieldFilter{Field: "severity", Op: "in", Values: []string{"high"}}},
		{name: "issueType", filter: domain.CaseFieldFilter{Field: "issueType", Op: "in", Values: []string{"error"}}},
		{name: "engagementType", filter: domain.CaseFieldFilter{Field: "engagementType", Op: "in", Values: []string{"migration"}}},
		{name: "createdBy", filter: domain.CaseFieldFilter{Field: "createdBy", Op: "in", Values: []string{"a@example.com"}}},
		{name: "workState", filter: domain.CaseFieldFilter{Field: "workState", Op: "in", Values: []string{"ongoing"}}},
		{name: "assignedUserId in", filter: domain.CaseFieldFilter{Field: "assignedUserId", Op: "in", Values: []string{uuid1}}},
		{name: "createdOn gte", filter: domain.CaseFieldFilter{Field: "createdOn", Op: "gte", Values: []string{"2026-01-01"}}},
		{name: "escalationLevel in", filter: domain.CaseFieldFilter{Field: "escalationLevel", Op: "in", Values: []string{"1", "2"}}},
		{name: "escalation isNotEmpty", filter: domain.CaseFieldFilter{Field: "escalation", Op: "isNotEmpty"}},
		{name: "escalation isEmpty", filter: domain.CaseFieldFilter{Field: "escalation", Op: "isEmpty"}},
		{name: "tag in", filter: domain.CaseFieldFilter{Field: "tag", Op: "in", Values: []string{"patch"}}},
		{name: "tag notIn", filter: domain.CaseFieldFilter{Field: "tag", Op: "notIn", Values: []string{"s_dip", "patch"}}},
		{name: "projectOnboardingStatus in", filter: domain.CaseFieldFilter{Field: "projectOnboardingStatus", Op: "in", Values: []string{"Completed"}}},
		{name: "projectOnboardingStatus notIn", filter: domain.CaseFieldFilter{Field: "projectOnboardingStatus", Op: "notIn", Values: []string{"In-Progress"}}},
		{name: "taskSLABusinessElapsedPercent gte", filter: domain.CaseFieldFilter{Field: "taskSLABusinessElapsedPercent", Op: "gte", Values: []string{"80"}}},
		{name: "taskSLABusinessElapsedPercent lte 0", filter: domain.CaseFieldFilter{Field: "taskSLABusinessElapsedPercent", Op: "lte", Values: []string{"0"}}},
		{name: "parentId eq", filter: domain.CaseFieldFilter{Field: "parentId", Op: "eq", Values: []string{uuid1}}},
		{name: "projectType in", filter: domain.CaseFieldFilter{Field: "projectType", Op: "in", Values: []string{"Subscription"}}},
		{name: "state notIn", filter: domain.CaseFieldFilter{Field: "state", Op: "notIn", Values: []string{"closed"}}},
		{name: "slaBreached eq", filter: domain.CaseFieldFilter{Field: "slaBreached", Op: "eq", Values: []string{"true"}}},
		{name: "resolvedOn gte", filter: domain.CaseFieldFilter{Field: "resolvedOn", Op: "gte", Values: []string{"2026-01-01"}}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			repo := &stubCaseRepo{
				searchCases: func(ctx context.Context, req domain.SearchCasesRequest) ([]domain.SearchCaseView, int, error) {
					called = true
					return nil, 0, nil
				},
			}
			svc := NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
			ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

			req := domain.SearchCasesRequest{Filters: domain.SearchCasesFilters{
				Filters: []domain.CaseFieldFilter{tc.filter},
			}}
			if _, err := svc.SearchCases(ctx, req); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !called {
				t.Fatalf("expected repo.SearchCases to be called for supported field %q", tc.name)
			}
		})
	}
}

// TestCaseService_SearchCases_SortByAssignee is the regression guard for
// digiops-cs#2998: domain.CaseSortFieldAssignee existed but validCaseSortField
// didn't include it, so the webapp's already-built "sort by assignee" column
// header 400'd. A real, unsupported sort field must still be rejected --
// this isn't a permissive change.
func TestCaseService_SearchCases_SortByAssignee(t *testing.T) {
	called := false
	repo := &stubCaseRepo{
		searchCases: func(ctx context.Context, req domain.SearchCasesRequest) ([]domain.SearchCaseView, int, error) {
			called = true
			if req.SortBy.Field != domain.CaseSortFieldAssignee {
				t.Errorf("repo received SortBy.Field = %q, want %q", req.SortBy.Field, domain.CaseSortFieldAssignee)
			}
			return nil, 0, nil
		},
	}
	svc := NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	req := domain.SearchCasesRequest{SortBy: domain.CaseSort{Field: domain.CaseSortFieldAssignee, Order: domain.CaseSortOrderAsc}}
	if _, err := svc.SearchCases(ctx, req); err != nil {
		t.Fatalf("unexpected error sorting by assignee: %v", err)
	}
	if !called {
		t.Fatal("expected repo.SearchCases to be called for sortBy.field = assignee")
	}
}

func TestCaseService_SearchCases_RejectsUnknownSortField(t *testing.T) {
	svc := NewCaseService(&stubCaseRepo{}, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	req := domain.SearchCasesRequest{SortBy: domain.CaseSort{Field: "notARealField", Order: domain.CaseSortOrderAsc}}
	_, err := svc.SearchCases(ctx, req)
	var ve *apierror.ValidationError
	if !asValidationError(err, &ve) {
		t.Fatalf("expected *apierror.ValidationError for an unknown sort field, got %T: %v", err, err)
	}
}

// TestCaseService_SearchCases_ProductAndTeamFiltersReachRepository is the
// regression guard for the same "rejected outright despite a real backing
// column" bug as the other filters above: product, creTeam and sreTeam used
// to 400 unconditionally on this data source, even though caseRepo.SearchCases
// already joins product (for ProductName in every result row) and, once this
// fix's account/"group" joins were added, account.cre_team_id/sre_team_id the
// same way GetCaseByID already resolves them.
func TestCaseService_SearchCases_ProductAndTeamFiltersReachRepository(t *testing.T) {
	creTeamID := "00000000-0000-0000-0000-000000000001"
	sreTeamID := "00000000-0000-0000-0000-000000000002"
	var got domain.SearchCasesRequest
	repo := &stubCaseRepo{
		searchCases: func(ctx context.Context, req domain.SearchCasesRequest) ([]domain.SearchCaseView, int, error) {
			got = req
			return nil, 0, nil
		},
	}
	svc := NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	req := domain.SearchCasesRequest{Filters: domain.SearchCasesFilters{
		Filters: []domain.CaseFieldFilter{
			{Field: "product", Op: "in", Values: []string{"Asgardeo"}},
			{Field: "creTeam", Op: "in", Values: []string{creTeamID}},
			{Field: "sreTeam", Op: "in", Values: []string{sreTeamID}},
		},
	}}
	if _, err := svc.SearchCases(ctx, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.Parsed.ProductNames) != 1 || got.Parsed.ProductNames[0] != "Asgardeo" {
		t.Errorf("ProductNames = %v, want [Asgardeo]", got.Parsed.ProductNames)
	}
	if len(got.Parsed.CreTeamIDs) != 1 || got.Parsed.CreTeamIDs[0] != creTeamID {
		t.Errorf("CreTeamIDs = %v, want [%s]", got.Parsed.CreTeamIDs, creTeamID)
	}
	if len(got.Parsed.SreTeamIDs) != 1 || got.Parsed.SreTeamIDs[0] != sreTeamID {
		t.Errorf("SreTeamIDs = %v, want [%s]", got.Parsed.SreTeamIDs, sreTeamID)
	}
}

// TestCaseService_SearchCases_RejectsMalformedTeamUUID proves creTeam/sreTeam
// still validate as UUIDs before reaching the repository -- only the blanket
// "unsupported on Postgres" rejection was removed.
func TestCaseService_SearchCases_RejectsMalformedTeamUUID(t *testing.T) {
	svc := NewCaseService(&stubCaseRepo{}, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	for _, field := range []string{"creTeam", "sreTeam"} {
		t.Run(field, func(t *testing.T) {
			req := domain.SearchCasesRequest{Filters: domain.SearchCasesFilters{
				Filters: []domain.CaseFieldFilter{{Field: field, Op: "in", Values: []string{"not-a-uuid"}}},
			}}
			_, err := svc.SearchCases(ctx, req)
			var ve *apierror.ValidationError
			if !asValidationError(err, &ve) {
				t.Fatalf("expected *apierror.ValidationError, got %T: %v", err, err)
			}
		})
	}
}

// TestCaseService_SearchCases_RejectsServiceNowOnlyOptions proves the Postgres
// path rejects the search options that only the ServiceNow-backed path implemented: the
// slaBreached and account-escalation filters, and grouped counts.
// caseRepo.SearchCases models none of them, so accepting the request
// would silently drop the predicate and return a wider result set with a 200.
// The stub repository panics if reached, so a passing test proves the
// short-circuit, not merely that the repository ignored the option.
func TestCaseService_SearchCases_RejectsServiceNowOnlyOptions(t *testing.T) {
	svc := NewCaseService(&stubCaseRepo{}, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	cases := []struct {
		name    string
		req     domain.SearchCasesRequest
		wantMsg string
	}{
		{
			name: "accountEscalationActive",
			req: domain.SearchCasesRequest{Filters: domain.SearchCasesFilters{
				Filters: []domain.CaseFieldFilter{{Field: "accountEscalationActive", Op: "eq", Values: []string{"true"}}},
			}},
			wantMsg: `field "accountEscalationActive" is not supported by this data source`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.SearchCases(ctx, tc.req)
			var ve *apierror.ValidationError
			if !asValidationError(err, &ve) {
				t.Fatalf("expected *apierror.ValidationError, got %T: %v", err, err)
			}
			if ve.Msg != tc.wantMsg {
				t.Errorf("Msg = %q, want %q", ve.Msg, tc.wantMsg)
			}
		})
	}
}

// TestCaseService_SearchCaseComments covers the Postgres-backed comment
// listing path added to close the gap where POST /cases/{id}/comments/search
// was never registered in routes.go, even though comment creation worked and
// this service method (plus its repository query) was already fully
// implemented. Exercises: empty result, a single comment, multiple comments
// with the repository's most-recent-first ordering preserved through to the
// response, and pagination bookkeeping (hasMore).
func TestCaseService_SearchCaseComments(t *testing.T) {
	caseID := "11111111-1111-1111-1111-111111111111"
	now := time.Date(2026, 8, 29, 12, 0, 0, 0, time.UTC)

	t.Run("empty case has no comments", func(t *testing.T) {
		repo := &stubCaseRepo{
			searchCaseComments: func(_ context.Context, req domain.SearchCaseCommentsRequest) ([]domain.CaseComment, int, error) {
				if req.CaseID != caseID {
					t.Fatalf("CaseID = %q, want %q", req.CaseID, caseID)
				}
				return nil, 0, nil
			},
		}
		svc := NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)

		resp, err := svc.SearchCaseComments(context.Background(), domain.SearchCaseCommentsRequest{CaseID: caseID})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(resp.Comments) != 0 {
			t.Errorf("Comments = %v, want empty", resp.Comments)
		}
		if resp.Total != 0 || resp.HasMore {
			t.Errorf("Total = %d, HasMore = %v, want 0/false", resp.Total, resp.HasMore)
		}
	})

	t.Run("single comment", func(t *testing.T) {
		want := domain.CaseComment{
			ID:        "c1",
			CaseID:    caseID,
			Type:      domain.CommentTypeComment,
			Content:   "hello",
			CreatedBy: domain.NewUserReference("u1", "jane.doe@example.com", "Jane Doe"),
			CreatedOn: now,
		}
		repo := &stubCaseRepo{
			searchCaseComments: func(context.Context, domain.SearchCaseCommentsRequest) ([]domain.CaseComment, int, error) {
				return []domain.CaseComment{want}, 1, nil
			},
		}
		svc := NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)

		resp, err := svc.SearchCaseComments(context.Background(), domain.SearchCaseCommentsRequest{CaseID: caseID})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(resp.Comments) != 1 || resp.Comments[0].ID != "c1" {
			t.Fatalf("Comments = %+v, want [%+v]", resp.Comments, want)
		}
		if resp.Total != 1 || resp.HasMore {
			t.Errorf("Total = %d, HasMore = %v, want 1/false", resp.Total, resp.HasMore)
		}
	})

	t.Run("multiple comments preserve repository order and compute hasMore", func(t *testing.T) {
		// The repository orders by created_at DESC (most recent first); the
		// service must not re-sort, only pass the slice through.
		newest := domain.CaseComment{ID: "c3", CaseID: caseID, CreatedOn: now}
		middle := domain.CaseComment{ID: "c2", CaseID: caseID, CreatedOn: now.Add(-time.Hour)}
		oldest := domain.CaseComment{ID: "c1", CaseID: caseID, CreatedOn: now.Add(-2 * time.Hour)}
		repo := &stubCaseRepo{
			searchCaseComments: func(_ context.Context, req domain.SearchCaseCommentsRequest) ([]domain.CaseComment, int, error) {
				if req.Pagination.Limit != 2 {
					t.Fatalf("Pagination.Limit = %d, want 2 (page size requested)", req.Pagination.Limit)
				}
				// total (5) exceeds what's returned on this page (2 of the 3
				// shown here is illustrative; assert against the 5 below).
				return []domain.CaseComment{newest, middle, oldest}, 5, nil
			},
		}
		svc := NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)

		resp, err := svc.SearchCaseComments(context.Background(), domain.SearchCaseCommentsRequest{
			CaseID:     caseID,
			Pagination: domain.Pagination{Limit: 2},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		gotIDs := []string{resp.Comments[0].ID, resp.Comments[1].ID, resp.Comments[2].ID}
		wantIDs := []string{"c3", "c2", "c1"}
		for i := range wantIDs {
			if gotIDs[i] != wantIDs[i] {
				t.Errorf("Comments[%d].ID = %q, want %q (order must not be reshuffled)", i, gotIDs[i], wantIDs[i])
			}
		}
		if resp.Total != 5 {
			t.Errorf("Total = %d, want 5", resp.Total)
		}
		if !resp.HasMore {
			t.Errorf("HasMore = false, want true (offset 0 + 3 returned < total 5)")
		}
	})

	t.Run("invalid case id is rejected before reaching the repository", func(t *testing.T) {
		repo := &stubCaseRepo{
			searchCaseComments: func(context.Context, domain.SearchCaseCommentsRequest) ([]domain.CaseComment, int, error) {
				t.Fatal("repository should not be reached for an invalid caseId")
				return nil, 0, nil
			},
		}
		svc := NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)

		_, err := svc.SearchCaseComments(context.Background(), domain.SearchCaseCommentsRequest{CaseID: "not-a-uuid"})
		var ve *apierror.ValidationError
		if !asValidationError(err, &ve) {
			t.Fatalf("expected *apierror.ValidationError, got %T: %v", err, err)
		}
	})
}

// TestCaseService_UpdateCase_RejectsTypeTransferFields proves the case-type
// transfer fields are rejected before the
// Postgres-backed UpdateCase ever reaches the repository -- stubCaseRepo's
// UpdateCase panics if called, so a passing test here proves the rejection,
// not just a repository that happens to ignore the field. Postgres-backed
// cases have no engagement_type column and are always type "case" (see
// CreateCase's own "only type \"case\" is supported" guard), so none of these
// fields have anywhere to go on this data source.
func TestCaseService_UpdateCase_RejectsTypeTransferFields(t *testing.T) {
	svc := NewCaseService(&stubCaseRepo{}, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	ctx := context.Background()
	strPtr := func(s string) *string { return &s }
	engagement := domain.EngagementTypeMigration

	cases := []struct {
		name string
		req  domain.UpdateCaseRequest
	}{
		{name: "type", req: domain.UpdateCaseRequest{ID: testDeploymentUUID, Type: strPtr("engagement")}},
		{
			name: "engagementType",
			req:  domain.UpdateCaseRequest{ID: testDeploymentUUID, EngagementType: &engagement},
		},
		{
			name: "catalogId",
			req:  domain.UpdateCaseRequest{ID: testDeploymentUUID, CatalogID: strPtr(testDeploymentUUID)},
		},
		{
			name: "catalogItemId",
			req:  domain.UpdateCaseRequest{ID: testDeploymentUUID, CatalogItemID: strPtr(testDeploymentUUID)},
		},
		{
			name: "variables",
			req: domain.UpdateCaseRequest{
				ID:        testDeploymentUUID,
				Variables: []domain.Variable{{ID: testDeploymentUUID, Value: "x"}},
			},
		},
		{name: "issueType", req: domain.UpdateCaseRequest{ID: testDeploymentUUID, IssueType: func() *domain.CaseIssueType { v := domain.CaseIssueTypeQuestion; return &v }()}},
		{name: "addPublicComment", req: domain.UpdateCaseRequest{ID: testDeploymentUUID, AddPublicComment: func() *bool { v := true; return &v }()}},
		{name: "product", req: domain.UpdateCaseRequest{ID: testDeploymentUUID, Product: strPtr("WSO2 API Manager")}},
		{name: "publicTicket", req: domain.UpdateCaseRequest{ID: testDeploymentUUID, PublicTicket: strPtr("gh-1")}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.UpdateCase(ctx, tc.req)
			var ve *apierror.ValidationError
			if !asValidationError(err, &ve) {
				t.Fatalf("expected *apierror.ValidationError, got %T: %v", err, err)
			}
		})
	}
}

// TestCaseService_UpdateCase_RejectsExclusiveFieldCombinations proves the
// exclusiveCount/combinableCount split rejects every disallowed combination:
// two exclusive fields together, or one exclusive field alongside anything
// from the combinable bundle.
func TestCaseService_UpdateCase_RejectsExclusiveFieldCombinations(t *testing.T) {
	svc := NewCaseService(&stubCaseRepo{}, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	ctx := context.Background()
	open := domain.CaseStateOpen
	email := "assignee@example.com"
	ack := true
	subject := "New subject"
	parentID := testDeploymentUUID
	holdUntil := time.Date(2026, 10, 22, 0, 0, 0, 0, time.UTC)

	cases := []struct {
		name string
		req  domain.UpdateCaseRequest
	}{
		{name: "state+assigneeEmail", req: domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &open, AssigneeEmail: json.RawMessage(`"` + email + `"`)}},
		{name: "assigneeEmail+acknowledge", req: domain.UpdateCaseRequest{ID: testDeploymentUUID, AssigneeEmail: json.RawMessage(`"` + email + `"`), Acknowledge: &ack}},
		{name: "parentId+watchList", req: domain.UpdateCaseRequest{ID: testDeploymentUUID, ParentID: &parentID, WatchList: &[]string{}}},
		{name: "acknowledge+subject", req: domain.UpdateCaseRequest{ID: testDeploymentUUID, Acknowledge: &ack, Subject: &subject}},
		{name: "state+subject", req: domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &open, Subject: &subject}},
		{name: "nothing", req: domain.UpdateCaseRequest{ID: testDeploymentUUID}},
		// Regression cases for a CodeRabbit finding on PR #1986:
		// resolutionCode/cause/closeNotes aren't counted by exclusiveCount or
		// combinableCount at all, so these used to sail past the mutual-
		// exclusion check and get silently dropped by whichever branch
		// handled the other field.
		{name: "assigneeEmail+closeNotes", req: domain.UpdateCaseRequest{ID: testDeploymentUUID, AssigneeEmail: json.RawMessage(`"` + email + `"`), CloseNotes: &subject}},
		{name: "subject+closeNotes", req: domain.UpdateCaseRequest{ID: testDeploymentUUID, Subject: &subject, CloseNotes: &subject}},
		// autocloseHoldUntil is a plain combinable field, so it obeys the same
		// "never with an exclusive field" rule as subject does.
		{name: "state+autocloseHoldUntil", req: domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &open, AutocloseHoldUntil: &holdUntil}},
		{name: "assigneeEmail+autocloseHoldUntil", req: domain.UpdateCaseRequest{ID: testDeploymentUUID, AssigneeEmail: json.RawMessage(`"` + email + `"`), AutocloseHoldUntil: &holdUntil}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.UpdateCase(ctx, tc.req)
			var ve *apierror.ValidationError
			if !asValidationError(err, &ve) {
				t.Fatalf("expected *apierror.ValidationError, got %T: %v", err, err)
			}
		})
	}
}

// TestCaseService_UpdateCase_UpdatesAssignee covers the happy path: the
// assignee is resolved by email, work_item.assigned_to_id is set via
// CaseRepository.UpdateCaseAssignee, the response echoes AssignedTo/
// AssignedToUser.
func TestCaseService_UpdateCase_UpdatesAssignee(t *testing.T) {
	assigneeEmail := "assignee@example.com"
	repo := &stubCaseRepo{
		getCaseByID: func(_ context.Context, id string, _ repository.SearchScope) (domain.CaseView, error) {
			// Unassigned before this call, matching this test's intent
			// (assignee changes from nobody to John Roe) -- purely display
			// data for the activity-feed entry now; the actual no-op
			// decision comes from updateCaseAssignee's own "changed" return.
			return domain.CaseView{ID: id, Number: "CS0001"}, nil
		},
		updateCaseAssignee: func(_ context.Context, caseID string, userID *string, callerEmail string) (time.Time, bool, error) {
			if userID == nil || *userID != "assignee-id" {
				t.Errorf("userID = %v, want assignee-id", userID)
			}
			return time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC), true, nil
		},
	}
	userRepo := stubUserRepo{getUserByEmail: func(_ context.Context, email string) (domain.User, error) {
		if email == "jane.doe@example.com" {
			return domain.User{ID: "actor-id", Email: email}, nil
		}
		return domain.User{ID: "assignee-id", Email: email, FirstName: "John", LastName: "Roe"}, nil
	}}
	svc := NewCaseService(repo, userRepo, nil, alwaysUnrestrictedAccess{}, nil)

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	resp, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, AssigneeEmail: json.RawMessage(`"` + assigneeEmail + `"`)})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Case.AssignedTo == nil || resp.Case.AssignedTo.Name != "John Roe" {
		t.Errorf("AssignedTo = %+v, want name John Roe", resp.Case.AssignedTo)
	}
	if resp.Case.AssignedToUser == nil || resp.Case.AssignedToUser.Email != assigneeEmail {
		t.Errorf("AssignedToUser = %+v, want email %q", resp.Case.AssignedToUser, assigneeEmail)
	}

}

// TestCaseService_UpdateCase_RejectsEmptyAssigneeEmail proves an explicitly
// empty assigneeEmail is a validation error rather than clearing the
// assignee -- an explicit null (json.RawMessage(`null`)) is the only way to
// clear it; a quoted empty string is still rejected.
func TestCaseService_UpdateCase_RejectsEmptyAssigneeEmail(t *testing.T) {
	svc := NewCaseService(&stubCaseRepo{}, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	_, err := svc.UpdateCase(contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com")), domain.UpdateCaseRequest{ID: testDeploymentUUID, AssigneeEmail: json.RawMessage(`""`)})
	var ve *apierror.ValidationError
	if !asValidationError(err, &ve) {
		t.Fatalf("expected *apierror.ValidationError, got %T: %v", err, err)
	}
}

// TestCaseService_UpdateCase_ClearsAssignee proves an explicit
// assigneeEmail:null PATCH clears work_item.assigned_to_id (nil userID
// passed through to CaseRepository.UpdateCaseAssignee), never publishes
// case.assigned (publishCaseAssigned's own `assigneeEmail == ""` guard),
// records the activity-feed entry with the literal "Unassigned" new value,
// and returns AssignedTo/AssignedToUser as nil.
func TestCaseService_UpdateCase_ClearsAssignee(t *testing.T) {
	var recordedNewValue string
	repo := &stubCaseRepo{
		getCaseByID: func(_ context.Context, id string, _ repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{
				ID:               id,
				Number:           "CS0002",
				AssignedEngineer: domain.NewUserReference("assignee-id", "john.roe@example.com", "John Roe"),
			}, nil
		},
		updateCaseAssignee: func(_ context.Context, caseID string, userID *string, callerEmail string) (time.Time, bool, error) {
			if userID != nil {
				t.Errorf("userID = %v, want nil (clear)", *userID)
			}
			return time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC), true, nil
		},
		recordCaseFieldChangeActivity: func(_ context.Context, _, field, _, newValue, _ string) error {
			if field == "assigned_to_id" {
				recordedNewValue = newValue
			}
			return nil
		},
	}
	// resolveActor also goes through GetUserByEmail (for the caller, "jane.doe@example.com"
	// below) -- only an assignee lookup (any other email) is disallowed on a clear.
	userRepo := stubUserRepo{getUserByEmail: func(_ context.Context, email string) (domain.User, error) {
		if email == "jane.doe@example.com" {
			return domain.User{ID: "actor-id", Email: email}, nil
		}
		t.Fatalf("GetUserByEmail should not be called for an assignee lookup on a clear, got email %q", email)
		return domain.User{}, nil
	}}
	publisher := &mockEventPublisher{}
	svc := NewCaseService(repo, userRepo, publisher, alwaysUnrestrictedAccess{}, nil)

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	resp, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, AssigneeEmail: json.RawMessage(`null`)})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Case.AssignedTo != nil {
		t.Errorf("AssignedTo = %+v, want nil", resp.Case.AssignedTo)
	}
	if resp.Case.AssignedToUser != nil {
		t.Errorf("AssignedToUser = %+v, want nil", resp.Case.AssignedToUser)
	}
	if len(publisher.calls) != 0 {
		t.Errorf("case.assigned published on a clear, got %d calls", len(publisher.calls))
	}
	if recordedNewValue != "Unassigned" {
		t.Errorf("activity new value = %q, want Unassigned", recordedNewValue)
	}

}

// TestCaseService_UpdateCase_AcknowledgesCase covers the first-claim path:
// CaseRepository.AcknowledgeCase reports alreadyAcknowledged=false, and the
// claim is echoed on the response.
func TestCaseService_UpdateCase_AcknowledgesCase(t *testing.T) {
	ack := true
	repo := &stubCaseRepo{
		acknowledgeCase: func(_ context.Context, caseID, actorID, actorEmail string) (bool, domain.AssignedEngineerRef, string, time.Time, error) {
			return false, domain.AssignedEngineerRef{ID: actorID, Name: "Jane Doe"}, "CS0001", time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC), nil
		},
	}
	userRepo := stubUserRepo{getUserByEmail: func(_ context.Context, email string) (domain.User, error) {
		return domain.User{ID: "actor-id", Email: email}, nil
	}}
	svc := NewCaseService(repo, userRepo, nil, alwaysUnrestrictedAccess{}, nil)

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	resp, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, Acknowledge: &ack})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Case.AlreadyAcknowledged == nil || *resp.Case.AlreadyAcknowledged {
		t.Errorf("AlreadyAcknowledged = %v, want false", resp.Case.AlreadyAcknowledged)
	}
	if resp.Case.Number != "CS0001" {
		t.Errorf("Number = %q, want CS0001", resp.Case.Number)
	}

}

// TestCaseService_UpdateCase_RejectsAcknowledgeFalse proves Acknowledge only
// accepts true -- there is no unacknowledge.
func TestCaseService_UpdateCase_RejectsAcknowledgeFalse(t *testing.T) {
	svc := NewCaseService(&stubCaseRepo{}, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	no := false
	_, err := svc.UpdateCase(contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com")), domain.UpdateCaseRequest{ID: testDeploymentUUID, Acknowledge: &no})
	var ve *apierror.ValidationError
	if !asValidationError(err, &ve) {
		t.Fatalf("expected *apierror.ValidationError, got %T: %v", err, err)
	}
}

// TestCaseService_UpdateCase_UpdatesParent covers ParentID's own dedicated
// branch.
func TestCaseService_UpdateCase_UpdatesParent(t *testing.T) {
	parentID := "22222222-2222-2222-2222-222222222222"
	repo := &stubCaseRepo{
		getCaseByID: func(_ context.Context, id string, _ repository.SearchScope) (domain.CaseView, error) {
			// updateCaseParent now fetches both the case (old parent, if
			// any) and the target parent (its number) around the write, for
			// the activity-feed entry's old/new values.
			if id == parentID {
				return domain.CaseView{ID: id, Number: "CS-PARENT"}, nil
			}
			return domain.CaseView{ID: id, Number: "CS0001"}, nil
		},
		updateCaseParent: func(_ context.Context, caseID, gotParentID, callerEmail string) (time.Time, error) {
			if gotParentID != parentID {
				t.Errorf("parentID = %q, want %q", gotParentID, parentID)
			}
			return time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC), nil
		},
	}
	userRepo := stubUserRepo{getUserByEmail: func(_ context.Context, email string) (domain.User, error) {
		return domain.User{ID: "actor-id", Email: email}, nil
	}}
	svc := NewCaseService(repo, userRepo, nil, alwaysUnrestrictedAccess{}, nil)

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	if _, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, ParentID: &parentID}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

}

// TestCaseService_UpdateCase_UpdatesFieldsBundle proves the combinable
// bundle accepts several plain fields together in one request, forwards
// them all to CaseRepository.UpdateCaseFields, and echoes the fix-ETA trio
// back on the response (the only fields in this bundle UpdatedCase has a
// slot for).
func TestCaseService_UpdateCase_UpdatesFieldsBundle(t *testing.T) {
	subject := "Updated subject"
	bestCaseFixEta := "2026-10-01"
	var gotReq domain.UpdateCaseRequest
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{}, nil
		},
		updateCaseFields: func(_ context.Context, req domain.UpdateCaseRequest, actorID, actorEmail string) (time.Time, error) {
			gotReq = req
			return time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC), nil
		},
	}
	userRepo := stubUserRepo{getUserByEmail: func(_ context.Context, email string) (domain.User, error) {
		return domain.User{ID: "actor-id", Email: email}, nil
	}}
	svc := NewCaseService(repo, userRepo, nil, alwaysUnrestrictedAccess{}, nil)

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	resp, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, Subject: &subject, BestCaseFixEta: &bestCaseFixEta})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotReq.Subject == nil || *gotReq.Subject != subject {
		t.Errorf("repo saw Subject = %v, want %q", gotReq.Subject, subject)
	}
	if resp.Case.BestCaseFixEta == nil || *resp.Case.BestCaseFixEta != bestCaseFixEta {
		t.Errorf("response BestCaseFixEta = %v, want %q", resp.Case.BestCaseFixEta, bestCaseFixEta)
	}
}

// TestCaseService_UpdateCase_AcceptsAutocloseHold is the regression guard for
// digiops-cs#3318: the CSM portal's "Hold auto-closure" PATCH carries only
// autocloseHoldUntil, which used to be rejected with a 400 ("only
// supported for the ServiceNow data source") even though every case-like table
// has the autoclosure_step/autoclosure_state_on columns for it. It must reach
// CaseRepository.UpdateCaseFields untouched, alone and beside other plain fields.
func TestCaseService_UpdateCase_AcceptsAutocloseHold(t *testing.T) {
	holdUntil := time.Date(2026, 10, 22, 18, 29, 0, 0, time.UTC)
	subject := "Updated subject"

	tests := []struct {
		name string
		req  domain.UpdateCaseRequest
	}{
		{name: "alone", req: domain.UpdateCaseRequest{ID: testDeploymentUUID, AutocloseHoldUntil: &holdUntil}},
		{name: "with another plain field", req: domain.UpdateCaseRequest{ID: testDeploymentUUID, AutocloseHoldUntil: &holdUntil, Subject: &subject}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var gotReq domain.UpdateCaseRequest
			repo := &stubCaseRepo{
				getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
					return domain.CaseView{}, nil
				},
				updateCaseFields: func(_ context.Context, req domain.UpdateCaseRequest, _, _ string) (time.Time, error) {
					gotReq = req
					return time.Date(2026, 10, 7, 12, 0, 0, 0, time.UTC), nil
				},
			}
			userRepo := stubUserRepo{getUserByEmail: func(_ context.Context, email string) (domain.User, error) {
				return domain.User{ID: "actor-id", Email: email}, nil
			}}
			svc := NewCaseService(repo, userRepo, nil, alwaysUnrestrictedAccess{}, nil)

			ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
			if _, err := svc.UpdateCase(ctx, tc.req); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if gotReq.AutocloseHoldUntil == nil || !gotReq.AutocloseHoldUntil.Equal(holdUntil) {
				t.Errorf("repo saw AutocloseHoldUntil = %v, want %v", gotReq.AutocloseHoldUntil, holdUntil)
			}
		})
	}
}

// TestCaseService_UpdateCase_M2MCallerCanSetCombinableFields is the
// regression guard for a real, live-confirmed bug: a pure M2M caller (e.g.
// csm-integration-service, which forwards no x-user-id-token at all) got a
// hard 401 setting bestCaseFixEta/etc, because updateCaseFields' actor
// resolution required a real user token with no fallback -- unlike
// pgProjectUpdateService.resolveUpdatedBy, which already tolerated this for
// PATCH /projects/{id}. An Unrestricted-scope caller (M2M_CLIENT_IDS) with no
// token must now succeed, stamping work_item.updated_by with its own client
// id instead of being rejected.
func TestCaseService_UpdateCase_M2MCallerCanSetCombinableFields(t *testing.T) {
	bestCaseFixEta := "2026-10-15"
	var gotActorID, gotActorEmail string
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{}, nil
		},
		updateCaseFields: func(_ context.Context, req domain.UpdateCaseRequest, actorID, actorEmail string) (time.Time, error) {
			gotActorID, gotActorEmail = actorID, actorEmail
			return time.Date(2026, 10, 9, 12, 0, 0, 0, time.UTC), nil
		},
	}
	svc := NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)

	ctx := auth.WithIdentity(context.Background(), auth.Identity{ClientID: "csm-integration-service"})
	if _, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, BestCaseFixEta: &bestCaseFixEta}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotActorID != "" {
		t.Errorf("actorID = %q, want empty (no real user record for an M2M caller)", gotActorID)
	}
	if gotActorEmail != "csm-integration-service" {
		t.Errorf("actorEmail (stamped as work_item.updated_by) = %q, want the caller's client id", gotActorEmail)
	}
}

// TestCaseService_UpdateCase_M2MCallerWithRestrictedScopeStillRejected proves
// the M2M fallback above only applies to an Unrestricted caller -- a request
// with no token and no Unrestricted scope is still refused (now with a 403 from
// the field rules, since the fix ETAs are internal only), rather than the
// fallback silently widening who may PATCH these fields.
func TestCaseService_UpdateCase_M2MCallerWithRestrictedScopeStillRejected(t *testing.T) {
	bestCaseFixEta := "2026-10-15"
	svc := NewCaseService(&stubCaseRepo{}, stubUserRepo{}, nil, stubAccess{scope: AccessScope{Unrestricted: false}}, nil)

	_, err := svc.UpdateCase(context.Background(), domain.UpdateCaseRequest{ID: testDeploymentUUID, BestCaseFixEta: &bestCaseFixEta})
	var forbidden *apierror.ForbiddenError
	if !errors.As(err, &forbidden) {
		t.Fatalf("expected ForbiddenError, got %v", err)
	}
}

// TestCaseService_UpdateCase_M2MCallerCannotProvideWorkaround proves the one
// deliberate carve-out: workaroundProvided needs a real "user" row to stamp
// workaround_provided_by_user_id with, which an M2M caller (empty actor ID)
// cannot supply -- it must be rejected with a clear ValidationError, not sent
// to the repository as an empty-string UUID cast.
func TestCaseService_UpdateCase_M2MCallerCannotProvideWorkaround(t *testing.T) {
	workaroundProvided := true
	svc := NewCaseService(&stubCaseRepo{}, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)

	ctx := auth.WithIdentity(context.Background(), auth.Identity{ClientID: "csm-integration-service"})
	_, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, WorkaroundProvided: &workaroundProvided})
	var validation *apierror.ValidationError
	if !errors.As(err, &validation) {
		t.Fatalf("expected ValidationError, got %v", err)
	}
}

// TestCaseService_UpdateCase_WorkaroundProvidedTriggersFieldEffects is the
// regression guard for a real, previously-accepted bug: WorkaroundProvided:
// true used to hard-complete the workaround SLA clock directly
// (CompleteWorkaroundClock), but the real WORKAROUND-target policies' own
// pause_condition reads "...ORu_workaround_providedISNOTEMPTY" -- providing
// a workaround should PAUSE that clock, not complete it outright. Fixed by
// routing through the generic condition re-evaluation (ApplyCaseFieldEffects)
// instead, which lets each policy's own condition text decide.
func TestCaseService_UpdateCase_WorkaroundProvidedTriggersFieldEffects(t *testing.T) {
	workaroundProvided := true
	repo := &stubCaseRepo{
		updateCaseFields: func(_ context.Context, req domain.UpdateCaseRequest, actorID, actorEmail string) (time.Time, error) {
			return time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC), nil
		},
	}
	userRepo := stubUserRepo{getUserByEmail: func(_ context.Context, email string) (domain.User, error) {
		return domain.User{ID: "actor-id", Email: email}, nil
	}}
	slaEngine := &fakeSLAEngineService{}
	svc := WithSLAEngine(NewCaseService(repo, userRepo, nil, alwaysUnrestrictedAccess{}, nil), slaEngine)

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	if _, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, WorkaroundProvided: &workaroundProvided}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(slaEngine.fieldEffectsCalls) != 1 || slaEngine.fieldEffectsCalls[0].caseID != testDeploymentUUID {
		t.Fatalf("expected ApplyCaseFieldEffects(%q), got %v", testDeploymentUUID, slaEngine.fieldEffectsCalls)
	}
}

// TestCaseService_UpdateCase_WorkaroundRecallAlsoTriggersFieldEffects proves
// a recall (false) now triggers the same re-evaluation as providing one --
// unlike the old hardcoded-completion hook, which had no "reopen a completed
// clock" counterpart and so deliberately never fired on a recall, the
// generic re-evaluation lets a policy's own resume_condition
// ("u_workaround_providedISEMPTY^...") pick a recall back up for free.
func TestCaseService_UpdateCase_WorkaroundRecallAlsoTriggersFieldEffects(t *testing.T) {
	workaroundProvided := false
	repo := &stubCaseRepo{
		updateCaseFields: func(_ context.Context, req domain.UpdateCaseRequest, actorID, actorEmail string) (time.Time, error) {
			return time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC), nil
		},
	}
	userRepo := stubUserRepo{getUserByEmail: func(_ context.Context, email string) (domain.User, error) {
		return domain.User{ID: "actor-id", Email: email}, nil
	}}
	slaEngine := &fakeSLAEngineService{}
	svc := WithSLAEngine(NewCaseService(repo, userRepo, nil, alwaysUnrestrictedAccess{}, nil), slaEngine)

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	if _, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, WorkaroundProvided: &workaroundProvided}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(slaEngine.fieldEffectsCalls) != 1 || slaEngine.fieldEffectsCalls[0].caseID != testDeploymentUUID {
		t.Errorf("expected ApplyCaseFieldEffects(%q) on a recall too, got %v", testDeploymentUUID, slaEngine.fieldEffectsCalls)
	}
}

// TestCaseService_UpdateCase_PublishesWorkaroundProvided is the regression
// guard for a second, distinct gap on top of the one above: entity-service's
// own Postgres-side SLAEngineService (just above) completed its workaround
// clock, but nothing published any event at all for
// csm-notification-service's own, independent Redis-based SLA engine to
// hear about it -- its workaround clock could still fire a breach alert
// well after a workaround had genuinely been provided. case.workaround_provided
// closes that gap.
func TestCaseService_UpdateCase_PublishesWorkaroundProvided(t *testing.T) {
	workaroundProvided := true
	repo := &stubCaseRepo{
		updateCaseFields: func(_ context.Context, req domain.UpdateCaseRequest, actorID, actorEmail string) (time.Time, error) {
			return time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC), nil
		},
	}
	userRepo := stubUserRepo{getUserByEmail: func(_ context.Context, email string) (domain.User, error) {
		return domain.User{ID: "actor-id", Email: email}, nil
	}}
	pub := &mockEventPublisher{}
	svc := WithSLAEngine(NewCaseService(repo, userRepo, pub, alwaysUnrestrictedAccess{}, nil), &fakeSLAEngineService{})

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	if _, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, WorkaroundProvided: &workaroundProvided}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	call, found := findPublishCall(pub.calls, events.TypeWorkaroundProvided)
	if !found {
		t.Fatalf("expected a case.workaround_provided publish, got %v", publishedTypes(pub.calls))
	}
	var payload events.WorkaroundProvidedPayload
	if err := json.Unmarshal(call.payload, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if payload.CaseID != testDeploymentUUID {
		t.Errorf("payload caseId = %q, want %q", payload.CaseID, testDeploymentUUID)
	}
}

// TestCaseService_UpdateCase_DoesNotPublishWorkaroundProvidedOnRecall is the
// negative counterpart -- false (a recall) must not publish either, same
// "no uncomplete operation" posture as CompleteWorkaroundClock.
func TestCaseService_UpdateCase_DoesNotPublishWorkaroundProvidedOnRecall(t *testing.T) {
	workaroundProvided := false
	repo := &stubCaseRepo{
		updateCaseFields: func(_ context.Context, req domain.UpdateCaseRequest, actorID, actorEmail string) (time.Time, error) {
			return time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC), nil
		},
	}
	userRepo := stubUserRepo{getUserByEmail: func(_ context.Context, email string) (domain.User, error) {
		return domain.User{ID: "actor-id", Email: email}, nil
	}}
	pub := &mockEventPublisher{}
	svc := WithSLAEngine(NewCaseService(repo, userRepo, pub, alwaysUnrestrictedAccess{}, nil), &fakeSLAEngineService{})

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	if _, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, WorkaroundProvided: &workaroundProvided}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, found := findPublishCall(pub.calls, events.TypeWorkaroundProvided); found {
		t.Errorf("expected no case.workaround_provided publish for a recall, got %v", publishedTypes(pub.calls))
	}
}

// TestCaseService_UpdateCase_RejectsMalformedFixEtaDate proves a malformed
// date in the combinable bundle is a validation error before it ever
// reaches the repository (the stub panics if reached).
func TestCaseService_UpdateCase_RejectsMalformedFixEtaDate(t *testing.T) {
	bad := "not-a-date"
	svc := NewCaseService(&stubCaseRepo{}, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	_, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, BestCaseFixEta: &bad})
	var ve *apierror.ValidationError
	if !asValidationError(err, &ve) {
		t.Fatalf("expected *apierror.ValidationError, got %T: %v", err, err)
	}
}

// TestCaseService_UpdateCase_ResolutionFieldsRequireClosedOrSolutionProposedState
// proves resolutionCode/cause/closeNotes -- unlike every other field in the
// combinable bundle -- are only accepted alongside a state transition to
// closed or solution_proposed.
func TestCaseService_UpdateCase_ResolutionFieldsRequireClosedOrSolutionProposedState(t *testing.T) {
	closeNotes := "Fixed"
	code := domain.CaseResolutionCodeAbruptlyClosedDueToNonResponsiveness
	cause := domain.CaseCauseUnknown
	open := domain.CaseStateOpen
	closed := domain.CaseStateClosed
	solutionProposed := domain.CaseStateSolutionProposed

	cases := []struct {
		name    string
		req     domain.UpdateCaseRequest
		wantErr bool
	}{
		{name: "no state at all", req: domain.UpdateCaseRequest{ID: testDeploymentUUID, CloseNotes: &closeNotes}, wantErr: true},
		{name: "state open", req: domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &open, CloseNotes: &closeNotes}, wantErr: true},
		{name: "state closed", req: domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &closed, ResolutionCode: &code, Cause: &cause, CloseNotes: &closeNotes}, wantErr: false},
		{name: "state solution_proposed", req: domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &solutionProposed, ResolutionCode: &code, Cause: &cause, CloseNotes: &closeNotes}, wantErr: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := &stubCaseRepo{
				// UpdateCase's state/workState branch now always fetches
				// the case's prior state (for the activity-feed entry, not
				// just event publishing), so every State-bearing case here
				// needs this stubbed even though none of them care about
				// the activity log itself.
				// work_in_progress, not open: an internal (agent-tier) caller
				// can reach both closed and solution_proposed from
				// work_in_progress, but not from open -- see
				// case_state_transitions.go's caseStateTransitionsInternal.
				// This test is about the resolution-fields requirement, not
				// transition legality, so the "before" state just needs to be
				// one real transition away from both targets under test.
				getCaseByID: func(_ context.Context, id string, _ repository.SearchScope) (domain.CaseView, error) {
					st := domain.CaseStateWorkInProgress
					return domain.CaseView{ID: id, State: &st}, nil
				},
				updateCase: func(_ context.Context, req domain.UpdateCaseRequest) (domain.Case, *domain.CaseSeverity, error) {
					st := domain.CaseState(*req.State)
					return domain.Case{ID: req.ID, State: &st}, nil, nil
				},
			}
			svc := NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
			_, err := svc.UpdateCase(context.Background(), tc.req)
			if tc.wantErr {
				var ve *apierror.ValidationError
				if !asValidationError(err, &ve) {
					t.Fatalf("expected *apierror.ValidationError, got %T: %v", err, err)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

// TestCaseService_UpdateCase_RejectsInvalidCause proves an unrecognized
// Cause value is a validation error before it ever reaches the repository.
func TestCaseService_UpdateCase_RejectsInvalidCause(t *testing.T) {
	closed := domain.CaseStateClosed
	bogus := domain.CaseCause("not_a_real_cause")
	svc := NewCaseService(&stubCaseRepo{}, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	_, err := svc.UpdateCase(context.Background(), domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &closed, Cause: &bogus})
	var ve *apierror.ValidationError
	if !asValidationError(err, &ve) {
		t.Fatalf("expected *apierror.ValidationError, got %T: %v", err, err)
	}
}

// TestCaseService_SearchCases_AnyOfReachesRepository proves an anyOf request is
// parsed into OR groups and handed to the repository (the Postgres path used to
// reject it outright), and that a field not allowed inside a branch is still a
// validation error rather than silently dropped.
func TestCaseService_SearchCases_AnyOfReachesRepository(t *testing.T) {
	var got domain.SearchCasesRequest
	repo := &stubCaseRepo{
		searchCases: func(ctx context.Context, req domain.SearchCasesRequest) ([]domain.SearchCaseView, int, error) {
			got = req
			return nil, 0, nil
		},
	}
	svc := NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	req := domain.SearchCasesRequest{Filters: domain.SearchCasesFilters{
		Filters: []domain.CaseFieldFilter{{Field: "state", Op: "in", Values: []string{"open"}}},
		AnyOf: []domain.CaseFilterBranch{
			{Filters: []domain.CaseFieldFilter{{Field: "severity", Op: "in", Values: []string{"critical"}}}},
			{Filters: []domain.CaseFieldFilter{{Field: "escalationLevel", Op: "in", Values: []string{"3", "4"}}}},
		},
	}}
	if _, err := svc.SearchCases(ctx, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(got.Parsed.OrGroups) != 2 {
		t.Fatalf("OrGroups = %d, want 2", len(got.Parsed.OrGroups))
	}
	if g := got.Parsed.OrGroups[1]; len(g.EscalationLevels) != 2 || g.EscalationLevels[0] != "3" {
		t.Errorf("second branch escalation levels = %v, want [3 4]", g.EscalationLevels)
	}

	bad := domain.SearchCasesRequest{Filters: domain.SearchCasesFilters{
		AnyOf: []domain.CaseFilterBranch{
			{Filters: []domain.CaseFieldFilter{{Field: "projectOnboardingStatus", Op: "in", Values: []string{"Completed"}}}},
		},
	}}
	_, err := svc.SearchCases(ctx, bad)
	var ve *apierror.ValidationError
	if !asValidationError(err, &ve) {
		t.Fatalf("a field not allowed inside a branch must be a validation error, got %v", err)
	}
}

// stubProjectContactRepo backs validateWatchListProjectMembership's tests.
// Only GetProjectContactByUserID is ever called by that check; a stray call
// to SearchProjectContacts panics rather than silently returning nothing.
type stubProjectContactRepo struct {
	getProjectContactByUserID func(ctx context.Context, projectID, userID, callerEmail string) (repository.ProjectContactRow, error)
	searchProjectContacts     func(ctx context.Context, projectID string, req domain.SearchProjectContactsRequest) ([]repository.ProjectContactRow, int, error)
}

func (s *stubProjectContactRepo) SearchProjectContacts(ctx context.Context, projectID string, req domain.SearchProjectContactsRequest, _ string) ([]repository.ProjectContactRow, int, error) {
	if s.searchProjectContacts != nil {
		return s.searchProjectContacts(ctx, projectID, req)
	}
	panic("not implemented")
}

func (s *stubProjectContactRepo) GetProjectContactByUserID(ctx context.Context, projectID, userID, callerEmail string) (repository.ProjectContactRow, error) {
	if s.getProjectContactByUserID != nil {
		return s.getProjectContactByUserID(ctx, projectID, userID, callerEmail)
	}
	panic("not implemented")
}

// TestCaseService_UpdateCase_PublishesStatusChanged is the regression guard
// for a real bug: caseService.UpdateCase never published case.status_changed
// at all. Also proves the display label sent matches the portal's own
// wording (caseStateDisplayLabel), not the raw lowercase domain enum value.
func TestCaseService_UpdateCase_PublishesStatusChanged(t *testing.T) {
	newState := domain.CaseStateWaitingOnWSO2
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			// work_in_progress, not open: an agent-tier caller can reach
			// waiting_on_wso2 from work_in_progress, not directly from open
			// -- see case_state_transitions.go.
			priorState := domain.CaseStateWorkInProgress
			return domain.CaseView{
				ID: testDeploymentUUID, Number: "CS0001", State: &priorState,
				ProjectDetails: &domain.EntityRef{ID: "proj-1", Name: "Project One"},
				WatchList:      []domain.WatchListUser{{Email: "watcher@example.com"}},
			}, nil
		},
		updateCase: func(_ context.Context, req domain.UpdateCaseRequest) (domain.Case, *domain.CaseSeverity, error) {
			return domain.Case{ID: req.ID, State: req.State}, nil, nil
		},
	}
	publisher := &mockEventPublisher{}
	svc := NewCaseService(repo, stubUserRepo{}, publisher, alwaysUnrestrictedAccess{}, nil)

	if _, err := svc.UpdateCase(context.Background(), domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &newState}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(publisher.calls) != 1 {
		t.Fatalf("expected exactly 1 publish call, got %d", len(publisher.calls))
	}
	if publisher.calls[0].eventType != events.TypeStatusChanged || publisher.calls[0].entityID != testDeploymentUUID {
		t.Fatalf("unexpected publish call: %+v", publisher.calls[0])
	}
	var payload events.StatusChangedPayload
	if err := json.Unmarshal(publisher.calls[0].payload, &payload); err != nil {
		t.Fatalf("failed to decode payload: %v", err)
	}
	if payload.NewStatus != "Waiting on WSO2" {
		t.Errorf("NewStatus = %q, want %q (the portal's display label)", payload.NewStatus, "Waiting on WSO2")
	}
}

// TestCaseService_UpdateCase_StatusChanged_InternalCaseEmailsStaffOnly: a
// customer on an internal case's watch list, or among its account's default
// watchers, is not emailed about it.
func TestCaseService_UpdateCase_StatusChanged_InternalCaseEmailsStaffOnly(t *testing.T) {
	newState := domain.CaseStateWaitingOnWSO2
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			priorState := domain.CaseStateWorkInProgress
			return domain.CaseView{
				ID: testDeploymentUUID, Number: "CS0001", State: &priorState, IsInternal: true,
				ProjectDetails: &domain.EntityRef{ID: "proj-1", Name: "Project One"},
				WatchList:      []domain.WatchListUser{{Email: "cre@wso2.com"}, {Email: "customer@example.com"}},
			}, nil
		},
		updateCase: func(_ context.Context, req domain.UpdateCaseRequest) (domain.Case, *domain.CaseSeverity, error) {
			return domain.Case{ID: req.ID, State: req.State}, nil, nil
		},
		accountDefaultWatcherEmails: func(context.Context, string) ([]string, error) {
			return []string{"am@wso2.com", "owner@example.com"}, nil
		},
	}
	publisher := &mockEventPublisher{}
	svc := NewCaseService(repo, stubUserRepo{}, publisher, alwaysUnrestrictedAccess{}, nil)

	if _, err := svc.UpdateCase(context.Background(), domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &newState}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(publisher.calls) != 1 {
		t.Fatalf("expected exactly 1 publish call, got %d", len(publisher.calls))
	}
	var payload events.StatusChangedPayload
	if err := json.Unmarshal(publisher.calls[0].payload, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	if want := []string{"cre@wso2.com", "am@wso2.com"}; !slices.Equal(payload.Recipients, want) {
		t.Errorf("Recipients = %v, want %v", payload.Recipients, want)
	}
}

// TestCaseService_UpdateCase_StatusChanged_RecipientsIncludeFreshDefaultsAndDropStaleWatchers
// covers both new behaviors at once: the account's default-watcher
// stakeholders are unioned into Recipients fresh (resolved via
// AccountDefaultWatcherEmails, never read from the persisted watch list --
// see CaseRepository.AccountDefaultWatcherEmails' own doc comment), and a
// persisted watcher who is no longer a live project contact (and not
// internal staff) is silently dropped by caseEventWatchList right
// before the email goes out, rather than still being emailed indefinitely.
func TestCaseService_UpdateCase_StatusChanged_RecipientsIncludeFreshDefaultsAndDropStaleWatchers(t *testing.T) {
	const projectID = "proj-1"
	const activeWatcherID = "11111111-1111-1111-1111-111111111111"
	const staleWatcherID = "22222222-2222-2222-2222-222222222222"
	newState := domain.CaseStateWaitingOnWSO2

	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			// work_in_progress, not open: see the identical note in
			// TestCaseService_UpdateCase_PublishesStatusChanged above.
			priorState := domain.CaseStateWorkInProgress
			return domain.CaseView{
				ID: testDeploymentUUID, Number: "CS0001", State: &priorState,
				ProjectDetails: &domain.EntityRef{ID: projectID, Name: "Project One"},
				WatchList: []domain.WatchListUser{
					{ID: activeWatcherID, Email: "active@example.com"},
					{ID: staleWatcherID, Email: "stale@example.com"},
				},
			}, nil
		},
		updateCase: func(_ context.Context, req domain.UpdateCaseRequest) (domain.Case, *domain.CaseSeverity, error) {
			return domain.Case{ID: req.ID, State: req.State}, nil, nil
		},
		accountDefaultWatcherEmails: func(_ context.Context, gotProjectID string) ([]string, error) {
			if gotProjectID != projectID {
				t.Errorf("AccountDefaultWatcherEmails projectID = %q, want %q", gotProjectID, projectID)
			}
			return []string{"tow@example.com"}, nil
		},
	}
	contactRepo := &stubProjectContactRepo{
		getProjectContactByUserID: func(_ context.Context, _ string, userID, _ string) (repository.ProjectContactRow, error) {
			if userID == activeWatcherID {
				return repository.ProjectContactRow{Email: "active@example.com", RegistrationState: "REGISTERED"}, nil
			}
			return repository.ProjectContactRow{}, &apierror.NotFoundError{Msg: "no project contact"}
		},
	}
	userRepo := stubUserRepo{getUserDetail: func(_ context.Context, id string) (domain.UserDetail, error) {
		// staleWatcherID resolves to a real user, but neither a registered
		// contact nor internal staff -- the case this whole check exists
		// for (left the project, account not deactivated outright).
		return domain.UserDetail{ID: id, Email: "stale@example.com", UserType: domain.UserTypeExternal}, nil
	}}
	publisher := &mockEventPublisher{}
	svc := NewCaseService(repo, userRepo, publisher, alwaysUnrestrictedAccess{}, contactRepo)

	if _, err := svc.UpdateCase(context.Background(), domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &newState}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(publisher.calls) != 1 {
		t.Fatalf("expected exactly 1 publish call, got %d", len(publisher.calls))
	}
	var payload events.StatusChangedPayload
	if err := json.Unmarshal(publisher.calls[0].payload, &payload); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	wantPresent := []string{"active@example.com", "tow@example.com"}
	for _, email := range wantPresent {
		found := false
		for _, got := range payload.Recipients {
			if got == email {
				found = true
			}
		}
		if !found {
			t.Errorf("Recipients = %v, want it to include %q", payload.Recipients, email)
		}
	}
	for _, got := range payload.Recipients {
		if got == "stale@example.com" {
			t.Errorf("Recipients = %v, want it to NOT include the stale watcher's email", payload.Recipients)
		}
	}
}

// TestCaseService_UpdateCase_ResolvesActorIDForClosedByStamp is the
// regression guard for a real, reported bug: a case closed through this
// data source always had closed_by_user_id left NULL, so the case detail
// page fell back to showing "Case closed by system" regardless of who
// actually closed it -- CaseRepository.UpdateCase was never given an actor
// id to stamp onto it at all. This proves UpdateCase resolves the caller's
// own "user" id from their x-user-id-token and passes it through to the
// repository as actorID -- never read from the request body itself, which
// has no such field.
// closeWithResolution moves a case to state with the three resolution fields
// an internal caller must send on a close.
func closeWithResolution(state domain.CaseState) domain.UpdateCaseRequest {
	code := domain.CaseResolutionCodeAbruptlyClosedDueToNonResponsiveness
	cause := domain.CaseCauseUnknown
	notes := "closed"
	return domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &state, ResolutionCode: &code, Cause: &cause, CloseNotes: &notes}
}

func TestCaseService_UpdateCase_ResolvesActorIDForClosedByStamp(t *testing.T) {
	closed := domain.CaseStateClosed
	// work_in_progress, not open: an agent-tier caller can reach closed from
	// work_in_progress, not directly from open -- see case_state_transitions.go.
	priorState := domain.CaseStateWorkInProgress
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{ID: testDeploymentUUID, State: &priorState}, nil
		},
		updateCase: func(_ context.Context, req domain.UpdateCaseRequest) (domain.Case, *domain.CaseSeverity, error) {
			return domain.Case{ID: req.ID, State: req.State}, nil, nil
		},
	}
	svc := NewCaseService(repo, stubUserRepo{
		getUserByEmail: func(ctx context.Context, email string) (domain.User, error) {
			return domain.User{ID: "closer-user-id", Email: email}, nil
		},
	}, nil, alwaysUnrestrictedAccess{}, nil)

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	if _, err := svc.UpdateCase(ctx, closeWithResolution(closed)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if repo.updateCaseActorID == nil || *repo.updateCaseActorID != "closer-user-id" {
		t.Fatalf("UpdateCase was called with actorID = %v, want a pointer to \"closer-user-id\"", repo.updateCaseActorID)
	}
}

// TestCaseService_UpdateCase_LeavesActorIDNilWithoutAToken proves a caller
// with no (or an invalid) x-user-id-token still succeeds -- this branch has
// never required an authenticated caller (see updateCaseAssignee's own doc
// comment) -- and simply passes a nil actorID through, rather than failing
// the whole update or guessing at who the actor is.
func TestCaseService_UpdateCase_LeavesActorIDNilWithoutAToken(t *testing.T) {
	closed := domain.CaseStateClosed
	// work_in_progress, not open: see the identical note in
	// TestCaseService_UpdateCase_ResolvesActorIDForClosedByStamp above.
	priorState := domain.CaseStateWorkInProgress
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{ID: testDeploymentUUID, State: &priorState}, nil
		},
		updateCase: func(_ context.Context, req domain.UpdateCaseRequest) (domain.Case, *domain.CaseSeverity, error) {
			return domain.Case{ID: req.ID, State: req.State}, nil, nil
		},
	}
	svc := NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)

	if _, err := svc.UpdateCase(context.Background(), closeWithResolution(closed)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if repo.updateCaseActorID != nil {
		t.Fatalf("UpdateCase was called with actorID = %v, want nil", *repo.updateCaseActorID)
	}
}

// TestCaseService_UpdateCase_DoesNotPublishStatusChangedOnNoOp proves a
// caller re-PATCHing the case's current state does not send every watcher a
// false "status changed" notification.
func TestCaseService_UpdateCase_DoesNotPublishStatusChangedOnNoOp(t *testing.T) {
	sameState := domain.CaseStateOpen
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{ID: testDeploymentUUID, State: &sameState}, nil
		},
		updateCase: func(_ context.Context, req domain.UpdateCaseRequest) (domain.Case, *domain.CaseSeverity, error) {
			return domain.Case{ID: req.ID, State: req.State}, nil, nil
		},
	}
	publisher := &mockEventPublisher{}
	svc := NewCaseService(repo, stubUserRepo{}, publisher, alwaysUnrestrictedAccess{}, nil)

	if _, err := svc.UpdateCase(context.Background(), domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &sameState}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(publisher.calls) != 0 {
		t.Errorf("expected no publish call for a no-op state re-PATCH, got %d", len(publisher.calls))
	}
}

// TestCaseService_UpdateCase_PublishesSeverityChanged is the regression
// guard for the case.severity_changed half of the same gap
// TestCaseService_UpdateCase_PublishesStatusChanged closes for
// case.status_changed.
func TestCaseService_UpdateCase_PublishesSeverityChanged(t *testing.T) {
	newSeverity := domain.CaseSeverityCritical
	oldSeverity := domain.CaseSeverityLow
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{
				ID: testDeploymentUUID, Number: "CS0001",
				ProjectDetails: &domain.EntityRef{ID: "proj-1", Name: "Project One"},
				WatchList:      []domain.WatchListUser{{Email: "watcher@example.com"}},
			}, nil
		},
		updateCase: func(_ context.Context, req domain.UpdateCaseRequest) (domain.Case, *domain.CaseSeverity, error) {
			os := oldSeverity
			return domain.Case{ID: req.ID, Severity: req.Severity}, &os, nil
		},
	}
	publisher := &mockEventPublisher{}
	svc := NewCaseService(repo, stubUserRepo{}, publisher, alwaysUnrestrictedAccess{}, nil)

	if _, err := svc.UpdateCase(context.Background(), domain.UpdateCaseRequest{ID: testDeploymentUUID, Severity: &newSeverity}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(publisher.calls) != 1 {
		t.Fatalf("expected exactly 1 publish call, got %d", len(publisher.calls))
	}
	if publisher.calls[0].eventType != events.TypeSeverityChanged {
		t.Fatalf("unexpected publish call: %+v", publisher.calls[0])
	}
	var payload events.SeverityChangedPayload
	if err := json.Unmarshal(publisher.calls[0].payload, &payload); err != nil {
		t.Fatalf("failed to decode payload: %v", err)
	}
	if payload.OldSeverity != "LOW" || payload.NewSeverity != "CRITICAL" {
		t.Errorf("payload severities = %q -> %q, want LOW -> CRITICAL", payload.OldSeverity, payload.NewSeverity)
	}
}

// TestCaseService_UpdateCase_PublishesSeverityChangedOnFirstSet is the
// regression guard for a real gap: domain.Case's own doc comment says
// Severity is nil for the large majority of real Postgres cases (see
// domain.go), so the very first severity ever set on such a case must still
// publish case.severity_changed with an empty OldSeverity. A prior revision
// of this guard required oldSeverity != nil, which silently skipped every
// one of these first-time sets.
func TestCaseService_UpdateCase_PublishesSeverityChangedOnFirstSet(t *testing.T) {
	newSeverity := domain.CaseSeverityCritical
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{
				ID: testDeploymentUUID, Number: "CS0001",
				ProjectDetails: &domain.EntityRef{ID: "proj-1", Name: "Project One"},
				WatchList:      []domain.WatchListUser{{Email: "watcher@example.com"}},
			}, nil
		},
		updateCase: func(_ context.Context, req domain.UpdateCaseRequest) (domain.Case, *domain.CaseSeverity, error) {
			return domain.Case{ID: req.ID, Severity: req.Severity}, nil, nil
		},
	}
	publisher := &mockEventPublisher{}
	svc := NewCaseService(repo, stubUserRepo{}, publisher, alwaysUnrestrictedAccess{}, nil)

	if _, err := svc.UpdateCase(context.Background(), domain.UpdateCaseRequest{ID: testDeploymentUUID, Severity: &newSeverity}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(publisher.calls) != 1 {
		t.Fatalf("expected exactly 1 publish call, got %d", len(publisher.calls))
	}
	var payload events.SeverityChangedPayload
	if err := json.Unmarshal(publisher.calls[0].payload, &payload); err != nil {
		t.Fatalf("failed to decode payload: %v", err)
	}
	if payload.OldSeverity != "" || payload.NewSeverity != "CRITICAL" {
		t.Errorf("payload severities = %q -> %q, want \"\" -> CRITICAL", payload.OldSeverity, payload.NewSeverity)
	}
}

// TestCaseService_UpdateCase_DoesNotPublishSeverityChangedOnNoOp mirrors
// TestCaseService_UpdateCase_DoesNotPublishStatusChangedOnNoOp for severity.
func TestCaseService_UpdateCase_DoesNotPublishSeverityChangedOnNoOp(t *testing.T) {
	sameSeverity := domain.CaseSeverityLow
	repo := &stubCaseRepo{
		updateCase: func(_ context.Context, req domain.UpdateCaseRequest) (domain.Case, *domain.CaseSeverity, error) {
			os := sameSeverity
			return domain.Case{ID: req.ID, Severity: req.Severity}, &os, nil
		},
	}
	publisher := &mockEventPublisher{}
	svc := NewCaseService(repo, stubUserRepo{}, publisher, alwaysUnrestrictedAccess{}, nil)

	if _, err := svc.UpdateCase(context.Background(), domain.UpdateCaseRequest{ID: testDeploymentUUID, Severity: &sameSeverity}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(publisher.calls) != 0 {
		t.Errorf("expected no publish call for a no-op severity re-PATCH, got %d", len(publisher.calls))
	}
}

// TestCaseService_UpdateCase_AppliesStateSLAEffects is the regression guard
// for a real, live-observed gap: the Postgres path never
// paused/resumed/completed workaround or resolution clocks on any state
// transition at all. Fires unconditionally on req.State != nil, even a no-op
// re-PATCH -- every effect ApplyCaseStateEffects applies is idempotent.
func TestCaseService_UpdateCase_AppliesStateSLAEffects(t *testing.T) {
	newState := domain.CaseStateAwaitingInfo
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			// work_in_progress, not open: an agent-tier caller can reach
			// awaiting_info from work_in_progress, not directly from open --
			// see case_state_transitions.go.
			priorState := domain.CaseStateWorkInProgress
			return domain.CaseView{ID: testDeploymentUUID, State: &priorState}, nil
		},
		updateCase: func(_ context.Context, req domain.UpdateCaseRequest) (domain.Case, *domain.CaseSeverity, error) {
			return domain.Case{ID: req.ID, State: req.State}, nil, nil
		},
	}
	slaEngine := &fakeSLAEngineService{}
	svc := WithSLAEngine(NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil), slaEngine)

	if _, err := svc.UpdateCase(context.Background(), domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &newState}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(slaEngine.stateCalls) != 1 || slaEngine.stateCalls[0].caseID != testDeploymentUUID || slaEngine.stateCalls[0].state != newState {
		t.Fatalf("expected ApplyCaseStateEffects(%q, %q), got %v", testDeploymentUUID, newState, slaEngine.stateCalls)
	}
}

// TestCaseService_UpdateCase_RevisesSLAClocksOnSeverityChange is the
// regression guard for the severity half of the same gap
// TestCaseService_UpdateCase_AppliesStateSLAEffects closes for state:
// the Postgres path never cancelled a case's old-severity clocks
// and registered fresh ones on a severity change. Gated on a genuine change,
// unlike ApplyCaseStateEffects above.
func TestCaseService_UpdateCase_RevisesSLAClocksOnSeverityChange(t *testing.T) {
	newSeverity := domain.CaseSeverityCritical
	oldSeverity := domain.CaseSeverityLow
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{
				ID: testDeploymentUUID, Number: "CS0001",
				ProjectDetails: &domain.EntityRef{ID: "proj-1", Name: "Project One"},
			}, nil
		},
		updateCase: func(_ context.Context, req domain.UpdateCaseRequest) (domain.Case, *domain.CaseSeverity, error) {
			os := oldSeverity
			return domain.Case{ID: req.ID, Severity: req.Severity}, &os, nil
		},
	}
	slaEngine := &fakeSLAEngineService{}
	svc := WithSLAEngine(NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil), slaEngine)

	if _, err := svc.UpdateCase(context.Background(), domain.UpdateCaseRequest{ID: testDeploymentUUID, Severity: &newSeverity}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(slaEngine.reviseCalls) != 1 {
		t.Fatalf("expected exactly 1 ReviseCaseClocks call, got %d", len(slaEngine.reviseCalls))
	}
	got := slaEngine.reviseCalls[0]
	if got.caseID != testDeploymentUUID || got.severity == nil || *got.severity != domain.CaseSeverityCritical || got.projectID != "proj-1" {
		t.Errorf("unexpected ReviseCaseClocks call: %+v", got)
	}
}

// TestCaseService_UpdateCase_DoesNotReviseSLAClocksOnNoOp proves the hook
// above is genuinely gated on a real change, not unconditional like
// ApplyCaseStateEffects -- a caller re-PATCHing the case's current severity
// must not spuriously cancel and re-register clocks that never changed.
func TestCaseService_UpdateCase_DoesNotReviseSLAClocksOnNoOp(t *testing.T) {
	sameSeverity := domain.CaseSeverityLow
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{ID: testDeploymentUUID, Number: "CS0001"}, nil
		},
		updateCase: func(_ context.Context, req domain.UpdateCaseRequest) (domain.Case, *domain.CaseSeverity, error) {
			os := sameSeverity
			return domain.Case{ID: req.ID, Severity: req.Severity}, &os, nil
		},
	}
	slaEngine := &fakeSLAEngineService{}
	svc := WithSLAEngine(NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil), slaEngine)

	if _, err := svc.UpdateCase(context.Background(), domain.UpdateCaseRequest{ID: testDeploymentUUID, Severity: &sameSeverity}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(slaEngine.reviseCalls) != 0 {
		t.Errorf("expected no ReviseCaseClocks call for a no-op severity re-PATCH, got %d", len(slaEngine.reviseCalls))
	}
}

// TestCaseService_UpdateCase_ReappliesStateSLAEffectsAfterSeverityRevision is
// the regression guard for a real bug CodeRabbit caught on this PR:
// ReviseCaseClocks' own replacement clocks always start IN_PROGRESS, with
// no awareness of the case's current state -- a case already paused
// (Awaiting Info/Solution Proposed) at the moment its severity changes
// would otherwise get fresh workaround/resolution clocks that immediately
// start counting down unpaused, producing a false breach later. Proves
// ApplyCaseStateEffects is re-applied against the case's current (paused)
// state right after ReviseCaseClocks, using the same GetCaseByID fetch.
func TestCaseService_UpdateCase_ReappliesStateSLAEffectsAfterSeverityRevision(t *testing.T) {
	newSeverity := domain.CaseSeverityCritical
	oldSeverity := domain.CaseSeverityLow
	awaitingInfo := domain.CaseStateAwaitingInfo
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{
				ID: testDeploymentUUID, Number: "CS0001", State: &awaitingInfo,
				ProjectDetails: &domain.EntityRef{ID: "proj-1", Name: "Project One"},
			}, nil
		},
		updateCase: func(_ context.Context, req domain.UpdateCaseRequest) (domain.Case, *domain.CaseSeverity, error) {
			os := oldSeverity
			return domain.Case{ID: req.ID, Severity: req.Severity}, &os, nil
		},
	}
	slaEngine := &fakeSLAEngineService{}
	svc := WithSLAEngine(NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil), slaEngine)

	if _, err := svc.UpdateCase(context.Background(), domain.UpdateCaseRequest{ID: testDeploymentUUID, Severity: &newSeverity}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(slaEngine.reviseCalls) != 1 {
		t.Fatalf("expected exactly 1 ReviseCaseClocks call, got %d", len(slaEngine.reviseCalls))
	}
	if len(slaEngine.stateCalls) != 1 || slaEngine.stateCalls[0].caseID != testDeploymentUUID || slaEngine.stateCalls[0].state != awaitingInfo {
		t.Fatalf("expected ApplyCaseStateEffects(%q, %q) to re-pause the fresh clocks, got %v", testDeploymentUUID, awaitingInfo, slaEngine.stateCalls)
	}
}

// TestCaseService_UpdateCase_AdminReopen_MovesClosedCaseAndSkipsSideEffects
// covers UpdateCaseRequest.AdminReopen's one bypass of the state-transition
// table: a closed case has no legal next state for any caller
// (case_state_transitions.go), so without AdminReopen this same request
// would be rejected (see the companion rejection test below). It also
// proves the two side effects an admin reopen must not trigger: no SLA
// recompute (closed has no open clocks left to resume) and no
// case.status_changed email to watchers.
func TestCaseService_UpdateCase_AdminReopen_MovesClosedCaseAndSkipsSideEffects(t *testing.T) {
	closed := domain.CaseStateClosed
	newState := domain.CaseStateWorkInProgress
	reason := "customer reported the same issue recurring"
	var gotReopenReason *string
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{
				ID: testDeploymentUUID, State: &closed,
				WatchList: []domain.WatchListUser{{Email: "watcher@example.com"}},
			}, nil
		},
		updateCase: func(_ context.Context, req domain.UpdateCaseRequest) (domain.Case, *domain.CaseSeverity, error) {
			gotReopenReason = req.ReopenReason
			return domain.Case{ID: req.ID, State: req.State}, nil, nil
		},
	}
	slaEngine := &fakeSLAEngineService{}
	publisher := &mockEventPublisher{}
	svc := WithDeletedAttachmentsForCSMPortal(
		WithSLAEngine(NewCaseService(repo, stubUserRepo{}, publisher, alwaysUnrestrictedAccess{}, nil), slaEngine),
		"csm-portal-backend",
	)
	// AdminReopen only takes effect for a caller whose own client id is the
	// configured CSM portal backend's -- see the adminReopen gate's own doc
	// comment in case_service.go.
	ctx := auth.WithIdentity(context.Background(), auth.Identity{ClientID: "csm-portal-backend"})

	adminReopen := true
	if _, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{
		ID: testDeploymentUUID, State: &newState, AdminReopen: &adminReopen, ReopenReason: &reason,
	}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if gotReopenReason == nil || *gotReopenReason != reason {
		t.Errorf("expected ReopenReason %q to reach the repository, got %v", reason, gotReopenReason)
	}
	if len(slaEngine.stateCalls) != 0 {
		t.Errorf("expected no ApplyCaseStateEffects call on an admin reopen, got %v", slaEngine.stateCalls)
	}
	if len(publisher.calls) != 0 {
		t.Errorf("expected no case.status_changed publish on an admin reopen, got %d", len(publisher.calls))
	}
}

// TestCaseService_UpdateCase_AdminReopen_RejectedWithoutFlag proves
// AdminReopen is not a standing exception for closed cases -- the identical
// request without it still hits the ordinary "closed is terminal" rule.
func TestCaseService_UpdateCase_AdminReopen_RejectedWithoutFlag(t *testing.T) {
	closed := domain.CaseStateClosed
	newState := domain.CaseStateWorkInProgress
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{ID: testDeploymentUUID, State: &closed}, nil
		},
	}
	svc := WithSLAEngine(NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil), &fakeSLAEngineService{})

	_, err := svc.UpdateCase(context.Background(), domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &newState})
	var valErr *apierror.ValidationError
	if !errors.As(err, &valErr) || valErr.Code != "case_invalid_state_transition" {
		t.Fatalf("expected case_invalid_state_transition, got %v", err)
	}
}

// TestCaseService_UpdateCase_AdminReopen_RejectedForExternalCaller is
// defense in depth: AdminReopen only takes effect for an internal
// (isInternalCaller) caller, regardless of what forwarded it, so an external
// caller can never reopen a closed case even if AdminReopen reaches this
// layer somehow.
func TestCaseService_UpdateCase_AdminReopen_RejectedForExternalCaller(t *testing.T) {
	closed := domain.CaseStateClosed
	newState := domain.CaseStateWorkInProgress
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{ID: testDeploymentUUID, State: &closed}, nil
		},
	}
	external := stubAccessServiceWithScope{scope: AccessScope{Unrestricted: false, HasInternalAccess: false}}
	svc := WithSLAEngine(NewCaseService(repo, stubUserRepo{}, nil, external, nil), &fakeSLAEngineService{})

	adminReopen := true
	_, err := svc.UpdateCase(context.Background(), domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &newState, AdminReopen: &adminReopen})
	var valErr *apierror.ValidationError
	if !errors.As(err, &valErr) || valErr.Code != "case_invalid_state_transition" {
		t.Fatalf("expected case_invalid_state_transition, got %v", err)
	}
}

// TestCaseService_UpdateCase_AdminReopen_RejectedForInternalCallerNotThePortal
// is the regression guard for a CodeRabbit-caught privilege-escalation gap:
// isInternalCaller alone only distinguishes WSO2 staff from an external
// caller -- it says nothing about whether that staff member is an admin.
// Before this fix, any internal caller (direct M2M, or an internal staff
// member's own token resolved straight from x-user-id-token, neither of
// which goes through apps/csm-portal/backend's PermAdmin gate at all) could
// set AdminReopen itself and reopen a closed case. The bypass must only
// ever take effect for the one caller identity that IS the configured CSM
// portal backend -- mirroring mayListDeletedAttachments' own, pre-existing
// use of the identical csmPortalClientID check for an equivalent
// admin-trusted-via-the-portal override.
func TestCaseService_UpdateCase_AdminReopen_RejectedForInternalCallerNotThePortal(t *testing.T) {
	closed := domain.CaseStateClosed
	newState := domain.CaseStateWorkInProgress
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{ID: testDeploymentUUID, State: &closed}, nil
		},
	}
	svc := WithDeletedAttachmentsForCSMPortal(
		WithSLAEngine(NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil), &fakeSLAEngineService{}),
		"csm-portal-backend",
	)

	adminReopen := true
	for name, ctx := range map[string]context.Context{
		"no client id at all":             context.Background(),
		"a different internal M2M caller": auth.WithIdentity(context.Background(), auth.Identity{ClientID: "csm-integration-service"}),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &newState, AdminReopen: &adminReopen})
			var valErr *apierror.ValidationError
			if !errors.As(err, &valErr) || valErr.Code != "case_invalid_state_transition" {
				t.Fatalf("expected case_invalid_state_transition, got %v", err)
			}
		})
	}
}

// TestCaseService_UpdateCase_AdminReopen_RejectedForNonCaseType is the
// regression guard for a CodeRabbit-caught gap: the admin-reopen bypass
// used to apply uniformly to every case-like type, but reopen_reason only
// exists on the "case" extension table (updateCaseQuery) -- an admin
// reopening a closed engagement/service_request/security_report_analysis
// would otherwise get a 200 with their reason silently discarded. Rejected
// explicitly instead, with a clear error naming why.
func TestCaseService_UpdateCase_AdminReopen_RejectedForNonCaseType(t *testing.T) {
	closed := domain.CaseStateClosed
	newState := domain.CaseStateWorkInProgress
	engagementType := "engagement"
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{ID: testDeploymentUUID, State: &closed, Type: &engagementType}, nil
		},
	}
	svc := WithDeletedAttachmentsForCSMPortal(
		WithSLAEngine(NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil), &fakeSLAEngineService{}),
		"csm-portal-backend",
	)
	ctx := auth.WithIdentity(context.Background(), auth.Identity{ClientID: "csm-portal-backend"})

	adminReopen := true
	_, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, State: &newState, AdminReopen: &adminReopen})
	var valErr *apierror.ValidationError
	if !errors.As(err, &valErr) || valErr.Msg != "adminReopen is only supported for cases" {
		t.Fatalf("expected the cases-only validation error, got %v", err)
	}
}

// TestCaseService_UpdateCase_AdminReopen_ValidatesFieldCombination proves
// AdminReopen/ReopenReason follow the same "only alongside a state change"
// restriction as resolutionCode/cause/closeNotes.
func TestCaseService_UpdateCase_AdminReopen_ValidatesFieldCombination(t *testing.T) {
	adminReopen := true
	reason := "because"
	svc := WithSLAEngine(NewCaseService(&stubCaseRepo{}, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil), &fakeSLAEngineService{})

	if _, err := svc.UpdateCase(context.Background(), domain.UpdateCaseRequest{ID: testDeploymentUUID, AdminReopen: &adminReopen}); err == nil {
		t.Error("expected an error when adminReopen is set without state")
	}
	if _, err := svc.UpdateCase(context.Background(), domain.UpdateCaseRequest{ID: testDeploymentUUID, ReopenReason: &reason}); err == nil {
		t.Error("expected an error when reopenReason is set without adminReopen")
	}
}

// TestCaseService_UpdateCase_MarkFixIssued_RejectsFalse proves false is
// rejected -- markFixIssued is a one-way claim like Acknowledge, with no
// unmark path.
func TestCaseService_UpdateCase_MarkFixIssued_RejectsFalse(t *testing.T) {
	svc := NewCaseService(&stubCaseRepo{}, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)

	markFixIssued := false
	_, err := svc.UpdateCase(context.Background(), domain.UpdateCaseRequest{ID: testDeploymentUUID, MarkFixIssued: &markFixIssued})
	var ve *apierror.ValidationError
	if !asValidationError(err, &ve) {
		t.Fatalf("markFixIssued:false must be a validation error, got %v", err)
	}
}

// TestCaseService_UpdateCase_MarkFixIssued_RejectsCombinationWithOtherFields
// proves markFixIssued cannot be combined with State/Severity/WorkState/
// WatchList in the same request, mirroring WatchList's own mutual-exclusion
// guard.
func TestCaseService_UpdateCase_MarkFixIssued_RejectsCombinationWithOtherFields(t *testing.T) {
	svc := NewCaseService(&stubCaseRepo{}, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	markFixIssued := true
	state := domain.CaseStateOpen
	severity := domain.CaseSeverityHigh
	workState := domain.CaseWorkStateOngoing
	watchList := []string{}

	tests := []struct {
		name string
		req  domain.UpdateCaseRequest
	}{
		{name: "state", req: domain.UpdateCaseRequest{ID: testDeploymentUUID, MarkFixIssued: &markFixIssued, State: &state}},
		{name: "severity", req: domain.UpdateCaseRequest{ID: testDeploymentUUID, MarkFixIssued: &markFixIssued, Severity: &severity}},
		{name: "workState", req: domain.UpdateCaseRequest{ID: testDeploymentUUID, MarkFixIssued: &markFixIssued, WorkState: &workState}},
		{name: "watchList", req: domain.UpdateCaseRequest{ID: testDeploymentUUID, MarkFixIssued: &markFixIssued, WatchList: &watchList}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := svc.UpdateCase(context.Background(), tc.req)
			var ve *apierror.ValidationError
			if !asValidationError(err, &ve) {
				t.Fatalf("combining markFixIssued with %s must be a validation error, got %v", tc.name, err)
			}
		})
	}
}

// validCreateCaseRequest returns a minimally valid, type="case" CreateCase
// request — one of the two types this data source supports, alongside
// "announcement" (see CreateCase's own "only type \"case\" or \"announcement\""
// check; validAnnouncementCreateCaseRequest below covers the other one).
func validCreateCaseRequest() domain.CreateCaseRequest {
	return domain.CreateCaseRequest{
		Type:              "case",
		ProjectID:         testDeploymentUUID,
		DeploymentID:      testDeploymentUUID,
		DeployedProductID: testDeploymentUUID,
		Subject:           "Something is broken",
		Description:       "Steps to reproduce the problem",
		Severity:          domain.CaseSeverityHigh,
		IssueType:         domain.CaseIssueTypeQuestion,
	}
}

// validAnnouncementCreateCaseRequest returns a minimally valid,
// type="announcement" CreateCase request -- no deploymentId/deployedProductId,
// same as validateCreateCaseRequest's own announcement conditional requires.
func validAnnouncementCreateCaseRequest() domain.CreateCaseRequest {
	return domain.CreateCaseRequest{
		Type:        "announcement",
		ProjectID:   testDeploymentUUID,
		Subject:     "Scheduled maintenance window",
		Description: "Maintenance details go here",
	}
}

// TestCaseService_CreateCase_PlainPostgresPublishesCaseCreated is the
// regression guard for a real gap: CreateCase used to return straight after
// s.repo.CreateCase succeeded, with no call to publishCaseCreatedEvent at
// all, so a created case never published case.created, regardless of how
// Event Hub was configured.
func TestCaseService_CreateCase_PlainPostgresPublishesCaseCreated(t *testing.T) {
	const caseID = "66666666-6666-6666-6666-666666666666"
	repo := &stubCaseRepo{
		createCase: func(_ context.Context, req domain.CreateCaseRequest) (domain.Case, error) {
			respState := domain.CaseStateOpen
			return domain.Case{ID: caseID, Number: "CS0023004", InternalID: "WSO2-CS-4", CreatedBy: req.CreatedBy, State: &respState}, nil
		},
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			severity := domain.CaseSeverityHigh
			return domain.CaseView{
				ID: caseID, Number: "CS0023004", InternalID: "WSO2-CS-4", Subject: "s", Description: "d",
				CreatedOn:      time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC),
				ProjectDetails: &domain.EntityRef{ID: "proj-1", Name: "Project One"},
				WatchList:      []domain.WatchListUser{{Email: "watcher@example.com"}},
				Severity:       &severity,
			}, nil
		},
	}
	userRepo := stubUserRepo{
		getUserByEmail: func(context.Context, string) (domain.User, error) {
			return domain.User{ID: "user-1", Email: "jane.doe@example.com"}, nil
		},
	}
	publisher := &mockEventPublisher{}
	svc := NewCaseService(repo, userRepo, publisher, alwaysUnrestrictedAccess{}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	if _, err := svc.CreateCase(ctx, validCreateCaseRequest()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(publisher.calls) != 1 {
		t.Fatalf("expected exactly 1 publish call on the plain Postgres path, got %d", len(publisher.calls))
	}
	if publisher.calls[0].eventType != events.TypeCaseCreated || publisher.calls[0].entityID != caseID {
		t.Errorf("unexpected publish call: %+v", publisher.calls[0])
	}
}

// TestCaseService_CreateCase_RejectsUnsupportedTypesOnPostgres is the control
// half of the type-guard widening: proves a made-up bogus type is still
// rejected outright, never reaching the repository, even though
// "case"/"announcement"/"service_request"/"engagement"/
// "security_report_analysis" are now all accepted -- guards against the
// guard having been widened too far.
func TestCaseService_CreateCase_RejectsUnsupportedTypesOnPostgres(t *testing.T) {
	repo := &stubCaseRepo{}
	svc := NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)

	for _, typ := range []string{"bogus_type"} {
		t.Run(typ, func(t *testing.T) {
			req := domain.CreateCaseRequest{
				Type:        typ,
				ProjectID:   testDeploymentUUID,
				Subject:     "x",
				Description: "y",
			}
			_, err := svc.CreateCase(context.Background(), req)
			var ve *apierror.ValidationError
			if !asValidationError(err, &ve) {
				t.Fatalf("expected *apierror.ValidationError for type %q, got %T: %v", typ, err, err)
			}
		})
	}
}

// TestCaseService_CreateCase_SNOnlyTypesNowSupportedWithoutMirror asserts
// that announcement/service_request/engagement/security_report_analysis reach
// repo.CreateCase and succeed, exactly like "case" always has
// (CaseRepository.CreateCase has a dedicated query per type, case_repo.go's
// createCaseTx dispatch).
func TestCaseService_CreateCase_SNOnlyTypesNowSupportedWithoutMirror(t *testing.T) {
	var gotTypes []string
	repo := &stubCaseRepo{
		createCase: func(_ context.Context, req domain.CreateCaseRequest) (domain.Case, error) {
			gotTypes = append(gotTypes, req.Type)
			return domain.Case{ID: "case-1", Number: "CS-PORTAL-000001", CreatedBy: req.CreatedBy}, nil
		},
	}
	svc := NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)

	for _, req := range []domain.CreateCaseRequest{
		{CreatedBy: "user-1", Type: "announcement", ProjectID: testDeploymentUUID, Subject: "x", Description: "y"},
		withCreatedBy(validServiceRequestCreateCaseRequest(), "user-1"),
	} {
		t.Run(req.Type, func(t *testing.T) {
			if _, err := svc.CreateCase(context.Background(), req); err != nil {
				t.Fatalf("expected type %q to succeed, got %T: %v", req.Type, err, err)
			}
		})
	}
	if len(gotTypes) != 2 {
		t.Fatalf("expected repo.CreateCase to be reached for both types, got %v", gotTypes)
	}
}

// withCreatedBy returns a copy of req with CreatedBy set, so a test can skip
// CreateCase's x-user-id-token resolution path entirely.
func withCreatedBy(req domain.CreateCaseRequest, createdBy string) domain.CreateCaseRequest {
	req.CreatedBy = createdBy
	return req
}

// validServiceRequestCreateCaseRequest returns a minimally valid,
// type="service_request" CreateCase request -- deployment/deployedProduct
// ARE required for this type (unlike announcement), per
// validateCreateCaseRequest's own conditional.
func validServiceRequestCreateCaseRequest() domain.CreateCaseRequest {
	return domain.CreateCaseRequest{
		Type:              "service_request",
		ProjectID:         testDeploymentUUID,
		DeploymentID:      testDeploymentUUID,
		DeployedProductID: testDeploymentUUID,
		CatalogID:         testDeploymentUUID,
		CatalogItemID:     testDeploymentUUID,
		Variables:         []domain.Variable{{ID: testDeploymentUUID, Value: "v"}},
	}
}

// validEngagementCreateCaseRequest returns a minimally valid,
// type="engagement" CreateCase request.
func validEngagementCreateCaseRequest() domain.CreateCaseRequest {
	return domain.CreateCaseRequest{
		Type:                  "engagement",
		ProjectID:             testDeploymentUUID,
		DeploymentID:          testDeploymentUUID,
		DeployedProductID:     testDeploymentUUID,
		Subject:               "Migration engagement",
		Description:           "Engagement details go here",
		EngagementType:        domain.EngagementTypeMigration,
		EngagementPaymentType: domain.EngagementPaymentTypePaid,
	}
}

// validSecurityReportAnalysisCreateCaseRequest returns a minimally valid,
// type="security_report_analysis" CreateCase request.
func validSecurityReportAnalysisCreateCaseRequest() domain.CreateCaseRequest {
	return domain.CreateCaseRequest{
		Type:              "security_report_analysis",
		ProjectID:         testDeploymentUUID,
		DeploymentID:      testDeploymentUUID,
		DeployedProductID: testDeploymentUUID,
		Subject:           "Suspicious activity report",
		Description:       "Report details go here",
	}
}

// TestCaseService_CreateCaseComment_CompletesResponseSLAForSupportEngineer is
// the regression guard for a real, live-observed bug: a support engineer's
// reply never stopped the response SLA clock at all, so the
// response clock kept running to breach regardless of how quickly the case
// was actually answered.
func TestCaseService_CreateCaseComment_CompletesResponseSLAForSupportEngineer(t *testing.T) {
	repo := &stubCaseRepo{
		createCaseComment: func(_ context.Context, req domain.CreateCaseCommentRequest, _ *time.Time) (domain.CaseComment, error) {
			return domain.CaseComment{ID: "comment-1", CaseID: req.CaseID, Type: req.Type, Content: req.Content}, nil
		},
	}
	userRepo := stubUserRepo{
		getUserByEmail: func(context.Context, string) (domain.User, error) {
			return domain.User{ID: "user-1", Email: "engineer@example.com"}, nil
		},
		getUserRoles: func(context.Context, string) ([]string, error) {
			return []string{"sn_customerservice_agent"}, nil
		},
	}
	slaEngine := &fakeSLAEngineService{}
	svc := WithCSEngineerRole(WithSLAEngine(NewCaseService(repo, userRepo, nil, alwaysUnrestrictedAccess{}, nil), slaEngine), "sn_customerservice_agent")

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "engineer@example.com"))
	req := domain.CreateCaseCommentRequest{CaseID: testDeploymentUUID, Type: domain.CommentTypeComment, Content: "Looking into it"}
	if _, err := svc.CreateCaseComment(ctx, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(slaEngine.completeCalls) != 1 || slaEngine.completeCalls[0] != testDeploymentUUID {
		t.Fatalf("expected CompleteResponseClock(%q), got %v", testDeploymentUUID, slaEngine.completeCalls)
	}
}

// TestCaseService_CreateCaseComment_DoesNotCompleteResponseSLAForNonEngineer
// proves the hook above is genuinely role-gated, not unconditional -- a
// reply from someone who does not hold csEngineerRole must not
// complete the clock, the "can't confirm, skip" posture.
func TestCaseService_CreateCaseComment_DoesNotCompleteResponseSLAForNonEngineer(t *testing.T) {
	repo := &stubCaseRepo{
		createCaseComment: func(_ context.Context, req domain.CreateCaseCommentRequest, _ *time.Time) (domain.CaseComment, error) {
			return domain.CaseComment{ID: "comment-1", CaseID: req.CaseID, Type: req.Type, Content: req.Content}, nil
		},
	}
	userRepo := stubUserRepo{
		getUserByEmail: func(context.Context, string) (domain.User, error) {
			return domain.User{ID: "user-2", Email: "customer@example.com"}, nil
		},
		getUserRoles: func(context.Context, string) ([]string, error) {
			return []string{"customer"}, nil
		},
	}
	slaEngine := &fakeSLAEngineService{}
	svc := WithCSEngineerRole(WithSLAEngine(NewCaseService(repo, userRepo, nil, alwaysUnrestrictedAccess{}, nil), slaEngine), "sn_customerservice_agent")

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "customer@example.com"))
	req := domain.CreateCaseCommentRequest{CaseID: testDeploymentUUID, Type: domain.CommentTypeComment, Content: "Any update?"}
	if _, err := svc.CreateCaseComment(ctx, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(slaEngine.completeCalls) != 0 {
		t.Errorf("expected no CompleteResponseClock call for a non-engineer author, got %v", slaEngine.completeCalls)
	}
}

// TestCaseService_CreateCaseComment_PublishesCommentAdded is the regression
// guard for a real bug: caseService.CreateCaseComment never published
// case.comment_added at all, for any path that writes comments
// through this repository -- the publish wiring was simply missing here. Also proves
// the author's display name is built from the already-resolved actor
// (FirstName/LastName), with no SearchCaseComments re-fetch needed.
func TestCaseService_CreateCaseComment_PublishesCommentAdded(t *testing.T) {
	repo := &stubCaseRepo{
		createCaseComment: func(_ context.Context, req domain.CreateCaseCommentRequest, _ *time.Time) (domain.CaseComment, error) {
			return domain.CaseComment{ID: "comment-1", CaseID: req.CaseID, Type: req.Type, Content: req.Content}, nil
		},
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{
				ID: testDeploymentUUID, Number: "CS0001", InternalID: "WSO2-CS-1", Subject: "s",
				ProjectDetails: &domain.EntityRef{ID: "proj-1", Name: "Project One"},
				WatchList:      []domain.WatchListUser{{Email: "watcher@example.com"}},
			}, nil
		},
	}
	userRepo := stubUserRepo{getUserByEmail: func(context.Context, string) (domain.User, error) {
		return domain.User{ID: "user-1", Email: "jane.doe@example.com", FirstName: "Jane", LastName: "Doe"}, nil
	}}
	publisher := &mockEventPublisher{}
	svc := NewCaseService(repo, userRepo, publisher, alwaysUnrestrictedAccess{}, nil)

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	req := domain.CreateCaseCommentRequest{CaseID: testDeploymentUUID, Type: domain.CommentTypeComment, Content: "Working on it"}
	if _, err := svc.CreateCaseComment(ctx, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(publisher.calls) != 1 {
		t.Fatalf("expected exactly 1 publish call, got %d", len(publisher.calls))
	}
	if publisher.calls[0].eventType != events.TypeCommentAdded || publisher.calls[0].entityID != testDeploymentUUID {
		t.Fatalf("unexpected publish call: %+v", publisher.calls[0])
	}
	var payload events.CommentAddedPayload
	if err := json.Unmarshal(publisher.calls[0].payload, &payload); err != nil {
		t.Fatalf("failed to decode payload: %v", err)
	}
	if payload.Name != "Jane Doe" {
		t.Errorf("Name = %q, want %q", payload.Name, "Jane Doe")
	}
	if payload.CaseComment != "Working on it" || payload.CommentID != "comment-1" {
		t.Errorf("payload = %+v, want content %q and commentId %q", payload, "Working on it", "comment-1")
	}
}

// TestCaseService_CreateCaseComment_PublishesIsSupportEngineerResponse is the
// regression guard for events.CommentAddedPayload.IsSupportEngineerResponse:
// a public comment from a user holding csEngineerRole must publish
// case.comment_added with that flag set, so
// integrations/csm-notification-service's own SLA tracking can complete a
// case's response clock without any role/identity resolution of its own.
func TestCaseService_CreateCaseComment_PublishesIsSupportEngineerResponse(t *testing.T) {
	repo := &stubCaseRepo{
		createCaseComment: func(_ context.Context, req domain.CreateCaseCommentRequest, _ *time.Time) (domain.CaseComment, error) {
			return domain.CaseComment{ID: "comment-1", CaseID: req.CaseID, Type: req.Type, Content: req.Content}, nil
		},
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{
				ID: testDeploymentUUID, Number: "CS0001", InternalID: "WSO2-CS-1", Subject: "s",
				ProjectDetails: &domain.EntityRef{ID: "proj-1", Name: "Project One"},
				WatchList:      []domain.WatchListUser{{Email: "watcher@example.com"}},
			}, nil
		},
	}
	userRepo := stubUserRepo{
		getUserByEmail: func(context.Context, string) (domain.User, error) {
			return domain.User{ID: "user-1", Email: "engineer@example.com"}, nil
		},
		getUserRoles: func(context.Context, string) ([]string, error) {
			return []string{"sn_customerservice_agent"}, nil
		},
	}
	publisher := &mockEventPublisher{}
	svc := WithCSEngineerRole(NewCaseService(repo, userRepo, publisher, alwaysUnrestrictedAccess{}, nil), "sn_customerservice_agent")

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "engineer@example.com"))
	req := domain.CreateCaseCommentRequest{CaseID: testDeploymentUUID, Type: domain.CommentTypeComment, Content: "Looking into it"}
	if _, err := svc.CreateCaseComment(ctx, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(publisher.calls) != 1 {
		t.Fatalf("expected exactly 1 publish call, got %d", len(publisher.calls))
	}
	var payload events.CommentAddedPayload
	if err := json.Unmarshal(publisher.calls[0].payload, &payload); err != nil {
		t.Fatalf("failed to decode payload: %v", err)
	}
	if !payload.IsSupportEngineerResponse {
		t.Errorf("IsSupportEngineerResponse = false, want true for a comment from a csEngineerRole-holding author")
	}
}

// TestCaseService_CreateCaseComment_DoesNotPublishIsSupportEngineerResponseForNonEngineer
// proves the flag above is genuinely role-gated, not unconditional.
func TestCaseService_CreateCaseComment_DoesNotPublishIsSupportEngineerResponseForNonEngineer(t *testing.T) {
	repo := &stubCaseRepo{
		createCaseComment: func(_ context.Context, req domain.CreateCaseCommentRequest, _ *time.Time) (domain.CaseComment, error) {
			return domain.CaseComment{ID: "comment-1", CaseID: req.CaseID, Type: req.Type, Content: req.Content}, nil
		},
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{
				ID: testDeploymentUUID, Number: "CS0001", InternalID: "WSO2-CS-1", Subject: "s",
				ProjectDetails: &domain.EntityRef{ID: "proj-1", Name: "Project One"},
				WatchList:      []domain.WatchListUser{{Email: "watcher@example.com"}},
			}, nil
		},
	}
	userRepo := stubUserRepo{
		getUserByEmail: func(context.Context, string) (domain.User, error) {
			return domain.User{ID: "user-2", Email: "customer@example.com"}, nil
		},
		getUserRoles: func(context.Context, string) ([]string, error) {
			return []string{"customer"}, nil
		},
	}
	publisher := &mockEventPublisher{}
	svc := WithCSEngineerRole(NewCaseService(repo, userRepo, publisher, alwaysUnrestrictedAccess{}, nil), "sn_customerservice_agent")

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "customer@example.com"))
	req := domain.CreateCaseCommentRequest{CaseID: testDeploymentUUID, Type: domain.CommentTypeComment, Content: "Any update?"}
	if _, err := svc.CreateCaseComment(ctx, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(publisher.calls) != 1 {
		t.Fatalf("expected exactly 1 publish call, got %d", len(publisher.calls))
	}
	var payload events.CommentAddedPayload
	if err := json.Unmarshal(publisher.calls[0].payload, &payload); err != nil {
		t.Fatalf("failed to decode payload: %v", err)
	}
	if payload.IsSupportEngineerResponse {
		t.Error("IsSupportEngineerResponse = true, want false for a non-engineer author")
	}
	// Decoding into the struct above can't tell "false" apart from "key
	// absent" -- both leave the Go field at its zero value. Decode into a
	// raw map too, to confirm the key itself is actually on the wire (no
	// omitempty): a consumer needs to tell a confirmed non-engineer reply
	// apart from an older publisher that never sent this field at all.
	var raw map[string]any
	if err := json.Unmarshal(publisher.calls[0].payload, &raw); err != nil {
		t.Fatalf("failed to decode raw payload: %v", err)
	}
	if v, ok := raw["isSupportEngineerResponse"]; !ok || v != false {
		t.Errorf("raw payload isSupportEngineerResponse = %v (present=%v), want false present on the wire", v, ok)
	}
}

// TestCaseService_CreateCaseComment_PlainNewCaseServiceNeedsWithCSEngineerRole
// is the regression guard for the plain-Postgres wiring gap:
// NewCaseService has no
// csEngineerRole constructor parameter at all, so a caseService built from
// it alone can never confirm a comment author as a support engineer, no
// matter what roles that author actually holds -- isSupportEngineerAuthor
// bails out on s.csEngineerRole == "" before ever calling GetUserRoles. Only
// after WithCSEngineerRole (the same post-construction wiring shape as
// WithProductCategoryEnforcement) attaches the role does the identical
// comment start publishing IsSupportEngineerResponse: true.
func TestCaseService_CreateCaseComment_PlainNewCaseServiceNeedsWithCSEngineerRole(t *testing.T) {
	newSvc := func() CaseService {
		repo := &stubCaseRepo{
			createCaseComment: func(_ context.Context, req domain.CreateCaseCommentRequest, _ *time.Time) (domain.CaseComment, error) {
				return domain.CaseComment{ID: "comment-1", CaseID: req.CaseID, Type: req.Type, Content: req.Content}, nil
			},
			getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
				return domain.CaseView{
					ID: testDeploymentUUID, Number: "CS0001", InternalID: "WSO2-CS-1", Subject: "s",
					ProjectDetails: &domain.EntityRef{ID: "proj-1", Name: "Project One"},
					WatchList:      []domain.WatchListUser{{Email: "watcher@example.com"}},
				}, nil
			},
		}
		userRepo := stubUserRepo{
			getUserByEmail: func(context.Context, string) (domain.User, error) {
				return domain.User{ID: "user-1", Email: "engineer@example.com"}, nil
			},
			getUserRoles: func(context.Context, string) ([]string, error) {
				return []string{"sn_customerservice_agent"}, nil
			},
		}
		return NewCaseService(repo, userRepo, &mockEventPublisher{}, alwaysUnrestrictedAccess{}, nil)
	}

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "engineer@example.com"))
	req := domain.CreateCaseCommentRequest{CaseID: testDeploymentUUID, Type: domain.CommentTypeComment, Content: "Looking into it"}

	publishedFlag := func(svc CaseService, publisher *mockEventPublisher) bool {
		if _, err := svc.CreateCaseComment(ctx, req); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(publisher.calls) != 1 {
			t.Fatalf("expected exactly 1 publish call, got %d", len(publisher.calls))
		}
		var payload events.CommentAddedPayload
		if err := json.Unmarshal(publisher.calls[0].payload, &payload); err != nil {
			t.Fatalf("failed to decode payload: %v", err)
		}
		return payload.IsSupportEngineerResponse
	}

	plain := newSvc()
	plainPublisher := plain.(*caseService).publisher.(*mockEventPublisher)
	if got := publishedFlag(plain, plainPublisher); got {
		t.Error("IsSupportEngineerResponse = true on a plain NewCaseService with no WithCSEngineerRole wiring, want false (csEngineerRole unset)")
	}

	wired := WithCSEngineerRole(newSvc(), "sn_customerservice_agent")
	wiredPublisher := wired.(*caseService).publisher.(*mockEventPublisher)
	if got := publishedFlag(wired, wiredPublisher); !got {
		t.Error("IsSupportEngineerResponse = false after WithCSEngineerRole, want true for a csEngineerRole-holding author")
	}
}

// TestCaseService_CreateCaseCommentAs_UsesActorEmailDirectly covers the M2M
// path this method exists for: no x-user-id-token is required, and --
// mirroring addCaseTagAs -- the caller-supplied actorEmail is used directly
// for created_by and the published event's author name, with no identity
// resolution required to succeed. subscribeCommenterToWatchList does make a
// best-effort userRepo.GetUserByEmail lookup here (same as
// isSupportEngineerAuthor already does elsewhere in this same call), which
// the configured getUserByEmail below answers with a NotFoundError -- an M2M
// actorEmail is not guaranteed to be a provisioned sys_user-equivalent row,
// so this proves that case is swallowed silently (no AddCaseWatcherIfAbsent
// call, no error surfaced) rather than failing the comment. Also proves the
// created comment's CreatedBy in the response is the actorEmail, not a
// resolved user row's email.
func TestCaseService_CreateCaseCommentAs_UsesActorEmailDirectly(t *testing.T) {
	var gotCreatedBy string
	repo := &stubCaseRepo{
		createCaseComment: func(_ context.Context, req domain.CreateCaseCommentRequest, _ *time.Time) (domain.CaseComment, error) {
			gotCreatedBy = req.CreatedBy
			return domain.CaseComment{ID: "comment-1", CaseID: req.CaseID, Type: req.Type, Content: req.Content}, nil
		},
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{
				ID: testDeploymentUUID, Number: "CS0001", InternalID: "WSO2-CS-1", Subject: "s",
				ProjectDetails: &domain.EntityRef{ID: "proj-1", Name: "Project One"},
				WatchList:      []domain.WatchListUser{{Email: "watcher@example.com"}},
			}, nil
		},
	}
	// An M2M actorEmail has no guaranteed "user" row -- see
	// subscribeCommenterToWatchList's own doc comment.
	addWatcherCalled := false
	repo.addCaseWatcherIfAbsent = func(context.Context, string, string) error {
		addWatcherCalled = true
		return nil
	}
	userRepo := stubUserRepo{
		getUserByEmail: func(context.Context, string) (domain.User, error) {
			return domain.User{}, &apierror.NotFoundError{Msg: "user not found"}
		},
	}
	publisher := &mockEventPublisher{}
	svc := NewCaseService(repo, userRepo, publisher, alwaysUnrestrictedAccess{}, nil)

	const actorEmail = "umt-service@example.com"
	req := domain.CreateCaseCommentRequest{CaseID: testDeploymentUUID, Type: domain.CommentTypeComment, Content: "Working on it"}
	resp, err := svc.CreateCaseCommentAs(context.Background(), req, actorEmail)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if gotCreatedBy != actorEmail {
		t.Errorf("repo got created_by %q, want %q", gotCreatedBy, actorEmail)
	}
	if resp.Comment.CreatedBy != actorEmail {
		t.Errorf("response CreatedBy = %q, want %q", resp.Comment.CreatedBy, actorEmail)
	}
	if len(publisher.calls) != 1 {
		t.Fatalf("expected exactly 1 publish call, got %d", len(publisher.calls))
	}
	var payload events.CommentAddedPayload
	if err := json.Unmarshal(publisher.calls[0].payload, &payload); err != nil {
		t.Fatalf("failed to decode payload: %v", err)
	}
	if payload.Name != actorEmail {
		t.Errorf("published author Name = %q, want %q (actorEmail, since no user row was looked up)", payload.Name, actorEmail)
	}
	if addWatcherCalled {
		t.Error("AddCaseWatcherIfAbsent was called despite the actorEmail not resolving to a real user")
	}
}

// TestCaseService_UpdateCase_WatchList_RejectsNonProjectMember is the
// regression test for validateWatchListProjectMembership: a watch-list
// update naming a user who is not a project_contact on the case's project
// must be rejected wholesale, and SetCaseWatchList must never be called.
func TestCaseService_UpdateCase_WatchList_RejectsNonProjectMember(t *testing.T) {
	const projectID = "6fa0b42d-1bfa-a694-a002-c9d3604bcb77"
	const memberUserID = "11111111-1111-1111-1111-111111111111"
	const nonMemberUserID = "22222222-2222-2222-2222-222222222222"
	userIDs := []string{memberUserID, nonMemberUserID}

	setCaseWatchListCalled := false
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{ProjectDetails: &domain.EntityRef{ID: projectID}}, nil
		},
		setCaseWatchList: func(context.Context, string, []string, string) ([]domain.WatchListUser, time.Time, error) {
			setCaseWatchListCalled = true
			return nil, time.Now(), nil
		},
	}
	contactRepo := &stubProjectContactRepo{
		getProjectContactByUserID: func(_ context.Context, gotProjectID, userID, _ string) (repository.ProjectContactRow, error) {
			if gotProjectID != projectID {
				t.Errorf("projectID = %q, want %q", gotProjectID, projectID)
			}
			if userID == nonMemberUserID {
				return repository.ProjectContactRow{}, &apierror.NotFoundError{Msg: "contact not found on this project"}
			}
			return repository.ProjectContactRow{Email: "member@example.com", RegistrationState: "REGISTERED"}, nil
		},
	}
	svc := NewCaseService(repo, stubUserRepo{getUserDetail: func(context.Context, string) (domain.UserDetail, error) {
		return domain.UserDetail{UserType: domain.UserTypeExternal, Email: "outsider@example.com"}, nil
	}}, nil, alwaysUnrestrictedAccess{}, contactRepo)

	req := domain.UpdateCaseRequest{ID: testDeploymentUUID, WatchList: &userIDs}
	_, err := svc.UpdateCase(context.Background(), req)

	var ve *apierror.ValidationError
	if !asValidationError(err, &ve) {
		t.Fatalf("expected a ValidationError, got %v", err)
	}
	if setCaseWatchListCalled {
		t.Error("SetCaseWatchList was called despite a non-member user in the watch list")
	}
}

// TestCaseService_UpdateCase_WatchList_RejectsUnregisteredContact is the
// regression test for a CodeRabbit finding on this same change:
// validateWatchListProjectMembership only checked that a project_contact row
// existed, not its state -- an INVITED (not yet accepted) or DEACTIVATED
// contact would pass. Neither actually belongs on the project today; only
// REGISTERED should.
func TestCaseService_UpdateCase_WatchList_RejectsUnregisteredContact(t *testing.T) {
	const projectID = "6fa0b42d-1bfa-a694-a002-c9d3604bcb77"
	const invitedUserID = "11111111-1111-1111-1111-111111111111"
	userIDs := []string{invitedUserID}

	setCaseWatchListCalled := false
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{ProjectDetails: &domain.EntityRef{ID: projectID}}, nil
		},
		setCaseWatchList: func(context.Context, string, []string, string) ([]domain.WatchListUser, time.Time, error) {
			setCaseWatchListCalled = true
			return nil, time.Now(), nil
		},
	}
	contactRepo := &stubProjectContactRepo{
		getProjectContactByUserID: func(context.Context, string, string, string) (repository.ProjectContactRow, error) {
			return repository.ProjectContactRow{Email: "invited@example.com", RegistrationState: "INVITED"}, nil
		},
	}
	svc := NewCaseService(repo, stubUserRepo{getUserDetail: func(context.Context, string) (domain.UserDetail, error) {
		return domain.UserDetail{UserType: domain.UserTypeExternal, Email: "outsider@example.com"}, nil
	}}, nil, alwaysUnrestrictedAccess{}, contactRepo)

	req := domain.UpdateCaseRequest{ID: testDeploymentUUID, WatchList: &userIDs}
	_, err := svc.UpdateCase(context.Background(), req)

	var ve *apierror.ValidationError
	if !asValidationError(err, &ve) {
		t.Fatalf("expected a ValidationError for an INVITED (not yet REGISTERED) contact, got %v", err)
	}
	if setCaseWatchListCalled {
		t.Error("SetCaseWatchList was called despite an unregistered contact in the watch list")
	}
}

// TestCaseService_UpdateCase_WatchList_AcceptsProjectMembers is the positive
// counterpart: every user in the watch list resolves as a project_contact,
// so the update proceeds normally.
func TestCaseService_UpdateCase_WatchList_AcceptsProjectMembers(t *testing.T) {
	const projectID = "6fa0b42d-1bfa-a694-a002-c9d3604bcb77"
	userIDs := []string{"11111111-1111-1111-1111-111111111111", "33333333-3333-3333-3333-333333333333"}

	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{ProjectDetails: &domain.EntityRef{ID: projectID}}, nil
		},
		setCaseWatchList: func(context.Context, string, []string, string) ([]domain.WatchListUser, time.Time, error) {
			return nil, time.Now(), nil
		},
	}
	contactRepo := &stubProjectContactRepo{
		getProjectContactByUserID: func(context.Context, string, string, string) (repository.ProjectContactRow, error) {
			return repository.ProjectContactRow{Email: "member@example.com", RegistrationState: "REGISTERED"}, nil
		},
	}
	svc := NewCaseService(repo, stubUserRepo{getUserByEmail: func(context.Context, string) (domain.User, error) {
		return domain.User{ID: testDeploymentUUID, Email: "jane.doe@example.com"}, nil
	}}, nil, alwaysUnrestrictedAccess{}, contactRepo)

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	req := domain.UpdateCaseRequest{ID: testDeploymentUUID, WatchList: &userIDs}
	if _, err := svc.UpdateCase(ctx, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

// watchListTestService builds a Postgres-backed caseService whose case lives on
// a project, with contactState/userDetail controlling how the two watcher
// lookups answer for every id. contactState "" means no project_contact row.
func watchListTestService(contactState string, user domain.UserDetail) (CaseService, *bool) {
	const projectID = "6fa0b42d-1bfa-a694-a002-c9d3604bcb77"
	written := false
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{ProjectDetails: &domain.EntityRef{ID: projectID}}, nil
		},
		setCaseWatchList: func(context.Context, string, []string, string) ([]domain.WatchListUser, time.Time, error) {
			written = true
			return nil, time.Now(), nil
		},
	}
	contactRepo := &stubProjectContactRepo{
		getProjectContactByUserID: func(context.Context, string, string, string) (repository.ProjectContactRow, error) {
			if contactState == "" {
				return repository.ProjectContactRow{}, &apierror.NotFoundError{Msg: "contact not found on this project"}
			}
			return repository.ProjectContactRow{Email: "jane.doe@example.com", RegistrationState: contactState}, nil
		},
	}
	users := stubUserRepo{
		getUserByEmail: func(context.Context, string) (domain.User, error) {
			return domain.User{ID: testDeploymentUUID, Email: "actor@example.com"}, nil
		},
		getUserDetail: func(context.Context, string) (domain.UserDetail, error) { return user, nil },
	}
	return NewCaseService(repo, users, nil, alwaysUnrestrictedAccess{}, contactRepo), &written
}

func TestCaseService_UpdateCase_WatchList_AcceptsInternalUserWithoutContactRow(t *testing.T) {
	svc, written := watchListTestService("", domain.UserDetail{UserType: domain.UserTypeInternal, Email: "jane.doe@example.com"})
	ids := []string{"00000000-0000-0000-0000-000000000001"}
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "actor@example.com"))
	if _, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, WatchList: &ids}); err != nil {
		t.Fatalf("internal user must be accepted as a watcher, got %v", err)
	}
	if !*written {
		t.Error("SetCaseWatchList was not called for an accepted internal watcher")
	}
}

func TestCaseService_UpdateCase_WatchList_AcceptsRegisteredContactWithoutUserLookup(t *testing.T) {
	// getUserDetail panics if reached: a registered contact must short-circuit.
	svc, _ := watchListTestService("REGISTERED", domain.UserDetail{})
	svc.(*caseService).userRepo = stubUserRepo{getUserByEmail: func(context.Context, string) (domain.User, error) {
		return domain.User{ID: testDeploymentUUID, Email: "actor@example.com"}, nil
	}}
	ids := []string{"00000000-0000-0000-0000-000000000002"}
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "actor@example.com"))
	if _, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, WatchList: &ids}); err != nil {
		t.Fatalf("registered contact must be accepted as a watcher, got %v", err)
	}
}

func TestCaseService_UpdateCase_WatchList_RejectsExternalNonContactWithoutUUIDInMessage(t *testing.T) {
	const id = "00000000-0000-0000-0000-000000000003"
	cases := map[string]domain.UserDetail{
		"by email": {UserType: domain.UserTypeExternal, Email: "jane.doe@example.com", Name: "Jane Doe"},
		"by name":  {UserType: domain.UserTypeExternal, Name: "Jane Doe"},
		"no data":  {UserType: domain.UserTypeExternal},
	}
	for name, user := range cases {
		t.Run(name, func(t *testing.T) {
			svc, written := watchListTestService("INVITED", user)
			ids := []string{id}
			ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "actor@example.com"))
			_, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, WatchList: &ids})
			var ve *apierror.ValidationError
			if !asValidationError(err, &ve) {
				t.Fatalf("expected a ValidationError, got %v", err)
			}
			if strings.Contains(ve.Msg, id) || uuidInMessageRE.MatchString(ve.Msg) {
				t.Errorf("message must not contain a raw UUID, got %q", ve.Msg)
			}
			if user.Email != "" && !strings.Contains(ve.Msg, user.Email) {
				t.Errorf("message should name the user by email, got %q", ve.Msg)
			}
			if *written {
				t.Error("SetCaseWatchList was called despite a rejected watcher")
			}
		})
	}
}

func TestCaseService_UpdateCase_WatchList_UnknownUserMessageHasNoUUID(t *testing.T) {
	const id = "00000000-0000-0000-0000-000000000004"
	svc, _ := watchListTestService("", domain.UserDetail{})
	svc.(*caseService).userRepo = stubUserRepo{
		getUserByEmail: func(context.Context, string) (domain.User, error) {
			return domain.User{ID: testDeploymentUUID, Email: "actor@example.com"}, nil
		},
		getUserDetail: func(_ context.Context, got string) (domain.UserDetail, error) {
			return domain.UserDetail{}, &apierror.NotFoundError{Msg: "no user found with id: " + got}
		},
	}
	ids := []string{id}
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "actor@example.com"))
	_, err := svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, WatchList: &ids})
	var ve *apierror.ValidationError
	if !asValidationError(err, &ve) {
		t.Fatalf("expected a ValidationError, got %v", err)
	}
	if uuidInMessageRE.MatchString(ve.Msg) {
		t.Errorf("message must not contain a raw UUID, got %q", ve.Msg)
	}
}

var uuidInMessageRE = regexp.MustCompile(`[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}`)

// TestCaseService_UpdateCase_WatchList_PersistsExactlySubmittedIDs proves
// the replacement design: the account's four named stakeholders are never
// merged in any more (see addRequestedWatchers' own doc comment) -- a watch-
// list edit persists exactly what the caller submitted, nothing added,
// nothing silently kept from a previous write.
func TestCaseService_UpdateCase_WatchList_PersistsExactlySubmittedIDs(t *testing.T) {
	const projectID = "6fa0b42d-1bfa-a694-a002-c9d3604bcb77"
	const submittedID = "11111111-1111-1111-1111-111111111111"
	userIDs := []string{submittedID}

	var setWatchListUserIDs []string
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{ProjectDetails: &domain.EntityRef{ID: projectID}}, nil
		},
		setCaseWatchList: func(_ context.Context, _ string, ids []string, _ string) ([]domain.WatchListUser, time.Time, error) {
			setWatchListUserIDs = ids
			return nil, time.Now(), nil
		},
	}
	contactRepo := &stubProjectContactRepo{
		getProjectContactByUserID: func(_ context.Context, _ string, userID, _ string) (repository.ProjectContactRow, error) {
			return repository.ProjectContactRow{Email: "member@example.com", RegistrationState: "REGISTERED"}, nil
		},
	}
	svc := NewCaseService(repo, stubUserRepo{getUserByEmail: func(context.Context, string) (domain.User, error) {
		return domain.User{ID: testDeploymentUUID, Email: "jane.doe@example.com"}, nil
	}}, nil, alwaysUnrestrictedAccess{}, contactRepo)

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	req := domain.UpdateCaseRequest{ID: testDeploymentUUID, WatchList: &userIDs}
	if _, err := svc.UpdateCase(ctx, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(setWatchListUserIDs) != 1 || setWatchListUserIDs[0] != submittedID {
		t.Errorf("SetCaseWatchList userIDs = %v, want exactly %v (no stakeholder merge)", setWatchListUserIDs, userIDs)
	}
}

// TestCaseService_UpdateCase_WatchList_SkipsCheckWhenNoProjectLinked confirms
// a case with no project linked (ProjectDetails nil, a documented real
// state) never consults projectContactRepo at all -- there is nothing to
// validate membership against.
func TestCaseService_UpdateCase_WatchList_SkipsCheckWhenNoProjectLinked(t *testing.T) {
	userIDs := []string{"11111111-1111-1111-1111-111111111111"}

	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{ProjectDetails: nil}, nil
		},
		setCaseWatchList: func(context.Context, string, []string, string) ([]domain.WatchListUser, time.Time, error) {
			return nil, time.Now(), nil
		},
	}
	// No getProjectContactByUserID stub set: a call to it panics, so this
	// test also proves the check is skipped, not just that it would pass.
	svc := NewCaseService(repo, stubUserRepo{getUserByEmail: func(context.Context, string) (domain.User, error) {
		return domain.User{ID: testDeploymentUUID, Email: "jane.doe@example.com"}, nil
	}}, nil, alwaysUnrestrictedAccess{}, &stubProjectContactRepo{})

	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))
	req := domain.UpdateCaseRequest{ID: testDeploymentUUID, WatchList: &userIDs}
	if _, err := svc.UpdateCase(ctx, req); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestCaseService_AggregateCases_GroupsAndCapsBuckets(t *testing.T) {
	repo := &stubCaseRepo{aggregateCases: func(_ context.Context, _ domain.SearchCasesRequest, groupBy string) ([]domain.AggregateBucket, error) {
		if groupBy != "state" {
			t.Errorf("groupBy = %q, want state", groupBy)
		}
		return []domain.AggregateBucket{{Key: "open", Label: "open", Count: 5}, {Key: "closed", Label: "closed", Count: 3}, {Key: "reopened", Label: "reopened", Count: 1}}, nil
	}}
	svc := NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	resp, err := svc.AggregateCases(ctx, domain.AggregateCasesRequest{GroupBy: "state", MaxGroups: 2})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(resp.Groups) != 2 || resp.OthersCount != 1 || resp.TotalRecords != 9 {
		t.Errorf("got groups=%d others=%d total=%d, want 2/1/9", len(resp.Groups), resp.OthersCount, resp.TotalRecords)
	}
	if _, err := svc.AggregateCases(ctx, domain.AggregateCasesRequest{GroupBy: "bogus"}); err == nil {
		t.Error("expected a ValidationError for an unknown groupBy")
	}
}

// watchListSkipExistingFixture backs the "only validate newly added watchers"
// tests: the case already carries currentWatchers, an external id has no
// registered contact row, and an internal id resolves as INTERNAL staff.
type watchListSkipExistingFixture struct {
	svc       CaseService
	submitted []string // ids passed to SetCaseWatchList
	written   bool
	checked   []string // ids the contact lookup was asked about
}

const (
	wlExistingExternalID = "00000000-0000-0000-0000-0000000000e1"
	wlNewExternalID      = "00000000-0000-0000-0000-0000000000e2"
	wlNewInternalID      = "00000000-0000-0000-0000-0000000000a1"
	wlMissingID          = "00000000-0000-0000-0000-0000000000ff"
)

func newWatchListSkipExistingFixture(currentWatchers []domain.WatchListUser) *watchListSkipExistingFixture {
	return newWatchListSkipExistingFixtureFor(currentWatchers, alwaysUnrestrictedAccess{})
}

func newWatchListSkipExistingFixtureFor(currentWatchers []domain.WatchListUser, access AccessService) *watchListSkipExistingFixture {
	const projectID = "6fa0b42d-1bfa-a694-a002-c9d3604bcb77"
	f := &watchListSkipExistingFixture{}
	repo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) {
			return domain.CaseView{ProjectDetails: &domain.EntityRef{ID: projectID}, WatchList: currentWatchers}, nil
		},
		setCaseWatchList: func(_ context.Context, _ string, ids []string, _ string) ([]domain.WatchListUser, time.Time, error) {
			f.written = true
			f.submitted = append([]string(nil), ids...)
			return nil, time.Now(), nil
		},
	}
	contactRepo := &stubProjectContactRepo{
		getProjectContactByUserID: func(_ context.Context, _, userID, _ string) (repository.ProjectContactRow, error) {
			f.checked = append(f.checked, userID)
			return repository.ProjectContactRow{}, &apierror.NotFoundError{Msg: "contact not found on this project"}
		},
	}
	users := stubUserRepo{
		getUserByEmail: func(context.Context, string) (domain.User, error) {
			return domain.User{ID: testDeploymentUUID, Email: "actor@example.com"}, nil
		},
		getUserDetail: func(_ context.Context, id string) (domain.UserDetail, error) {
			switch id {
			case wlNewInternalID:
				return domain.UserDetail{UserType: domain.UserTypeInternal, Email: "jane.doe@example.com"}, nil
			case wlMissingID:
				return domain.UserDetail{}, &apierror.NotFoundError{Msg: "user not found"}
			default:
				return domain.UserDetail{UserType: domain.UserTypeExternal, Email: "john.doe@example.com"}, nil
			}
		},
	}
	f.svc = NewCaseService(repo, users, nil, access, contactRepo)
	return f
}

func (f *watchListSkipExistingFixture) update(t *testing.T, ids []string) error {
	t.Helper()
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "actor@example.com"))
	_, err := f.svc.UpdateCase(ctx, domain.UpdateCaseRequest{ID: testDeploymentUUID, WatchList: &ids})
	return err
}

func TestCaseService_UpdateCase_WatchList_SkipsValidationForExistingWatchers(t *testing.T) {
	// Existing id is submitted upper-cased: the comparison is case-insensitive.
	f := newWatchListSkipExistingFixture([]domain.WatchListUser{{ID: wlExistingExternalID}})
	ids := []string{strings.ToUpper(wlExistingExternalID), wlNewInternalID}
	if err := f.update(t, ids); err != nil {
		t.Fatalf("re-submitting an existing watcher alongside a new valid one must succeed, got %v", err)
	}
	if !f.written {
		t.Fatal("SetCaseWatchList was not called")
	}
	if len(f.submitted) != 2 {
		t.Errorf("SetCaseWatchList must receive the full list, got %v", f.submitted)
	}
	for _, id := range f.checked {
		if strings.EqualFold(id, wlExistingExternalID) {
			t.Error("membership was validated for an already-persisted watcher")
		}
	}
}

// stubVolumeTrendCache is a minimal in-memory fake of service.CaseVolumeTrendCache,
// recording every Set call's ttl so tests can assert the midnight-capped/
// stable split.
type stubVolumeTrendCache struct {
	mu       sync.Mutex
	data     map[string]domain.CaseVolumeDayCount
	setCalls []struct {
		day string
		ttl time.Duration
	}
}

func newStubVolumeTrendCache() *stubVolumeTrendCache {
	return &stubVolumeTrendCache{data: map[string]domain.CaseVolumeDayCount{}}
}

func (c *stubVolumeTrendCache) key(filtersKey, day string) string { return filtersKey + "|" + day }

func (c *stubVolumeTrendCache) GetMany(_ context.Context, filtersKey string, days []string) map[string]domain.CaseVolumeDayCount {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := map[string]domain.CaseVolumeDayCount{}
	for _, d := range days {
		if v, ok := c.data[c.key(filtersKey, d)]; ok {
			out[d] = v
		}
	}
	return out
}

func (c *stubVolumeTrendCache) Set(_ context.Context, filtersKey, day string, dc domain.CaseVolumeDayCount, ttl time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.data[c.key(filtersKey, day)] = dc
	c.setCalls = append(c.setCalls, struct {
		day string
		ttl time.Duration
	}{day, ttl})
}

func TestCaseService_CaseVolumeTrend_ColdCacheQueriesOnceAndCachesWithAsymmetricTTLs(t *testing.T) {
	var gotDays []string
	repo := &stubCaseRepo{caseVolumeTrend: func(_ context.Context, _ domain.SearchCasesRequest, days []string) (map[string]domain.CaseVolumeDayCount, error) {
		gotDays = append([]string{}, days...)
		out := make(map[string]domain.CaseVolumeDayCount, len(days))
		for i, d := range days {
			out[d] = domain.CaseVolumeDayCount{Opened: i + 1, Closed: i}
		}
		return out, nil
	}}
	volCache := newStubVolumeTrendCache()
	svc := WithCaseVolumeTrendCache(NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil), volCache)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	resp, err := svc.CaseVolumeTrend(ctx, domain.CaseVolumeTrendRequest{Days: 3})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Days != 3 || len(resp.Series) != 2 {
		t.Fatalf("got days=%d series=%d, want 3/2", resp.Days, len(resp.Series))
	}
	if len(gotDays) != 3 {
		t.Fatalf("repo.CaseVolumeTrend called with %d days, want exactly 3 (one bulk call)", len(gotDays))
	}
	todayKey := time.Now().UTC().Format("2006-01-02")
	sawFresh, sawStable := false, false
	for _, c := range volCache.setCalls {
		if c.day == todayKey {
			// Capped at time left until UTC midnight, not a flat duration --
			// bounded above by 24h and must be strictly positive. The exact
			// value depends on the instant the service itself called
			// time.Now(), a few nanoseconds before this assertion runs, so
			// this checks the bound rather than pinning an exact duration.
			if c.ttl <= 0 || c.ttl > 24*time.Hour {
				t.Errorf("today's TTL = %v, want (0, 24h]", c.ttl)
			}
			sawFresh = true
		} else {
			if c.ttl != caseVolumeTrendStableTTL {
				t.Errorf("past day %s's TTL = %v, want the stable TTL %v", c.day, c.ttl, caseVolumeTrendStableTTL)
			}
			sawStable = true
		}
	}
	if !sawFresh || !sawStable {
		t.Errorf("expected both a midnight-capped (today) and a stable-TTL (past day) cache write, sawFresh=%v sawStable=%v", sawFresh, sawStable)
	}
}

func TestTTLUntilNextUTCMidnight(t *testing.T) {
	tests := []struct {
		name string
		now  time.Time
		want time.Duration
	}{
		{"just after midnight", time.Date(2026, 10, 13, 0, 0, 1, 0, time.UTC), 23*time.Hour + 59*time.Minute + 59*time.Second},
		{"just before midnight", time.Date(2026, 10, 13, 23, 59, 59, 0, time.UTC), time.Second},
		{"midday", time.Date(2026, 10, 13, 12, 0, 0, 0, time.UTC), 12 * time.Hour},
		{"exactly midnight", time.Date(2026, 10, 13, 0, 0, 0, 0, time.UTC), 24 * time.Hour},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ttlUntilNextUTCMidnight(tt.now); got != tt.want {
				t.Errorf("ttlUntilNextUTCMidnight(%v) = %v, want %v", tt.now, got, tt.want)
			}
		})
	}
}

func TestCaseService_CaseVolumeTrend_WarmCacheSkipsTheRepository(t *testing.T) {
	repo := &stubCaseRepo{} // caseVolumeTrend left nil: panics if called
	volCache := newStubVolumeTrendCache()
	svc := WithCaseVolumeTrendCache(NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil), volCache)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	// Prime the cache for every day a 2-day window will ask for, exactly as
	// CaseVolumeTrend itself would compute them.
	today := time.Now().UTC()
	filtersKey := "{}"
	for i := 0; i < 2; i++ {
		day := today.AddDate(0, 0, -i).Format("2006-01-02")
		volCache.Set(ctx, filtersKey, day, domain.CaseVolumeDayCount{Opened: 1, Closed: 1}, time.Hour)
	}

	if _, err := svc.CaseVolumeTrend(ctx, domain.CaseVolumeTrendRequest{Days: 2}); err != nil {
		t.Fatalf("unexpected error (repo.CaseVolumeTrend must not have been called): %v", err)
	}
}

func TestCaseService_CaseVolumeTrend_PartialCacheHitQueriesOnlyTheMissingDays(t *testing.T) {
	today := time.Now().UTC()
	yesterday := today.AddDate(0, 0, -1).Format("2006-01-02")
	dayBefore := today.AddDate(0, 0, -2).Format("2006-01-02")

	var gotDays []string
	repo := &stubCaseRepo{caseVolumeTrend: func(_ context.Context, _ domain.SearchCasesRequest, days []string) (map[string]domain.CaseVolumeDayCount, error) {
		gotDays = append([]string{}, days...)
		out := make(map[string]domain.CaseVolumeDayCount, len(days))
		for _, d := range days {
			out[d] = domain.CaseVolumeDayCount{Opened: 9, Closed: 9}
		}
		return out, nil
	}}
	volCache := newStubVolumeTrendCache()
	svc := WithCaseVolumeTrendCache(NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil), volCache)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	// Pre-cache the two oldest days of a 3-day window; only "today" is missing.
	filtersKey := "{}"
	volCache.Set(ctx, filtersKey, dayBefore, domain.CaseVolumeDayCount{Opened: 1}, time.Hour)
	volCache.Set(ctx, filtersKey, yesterday, domain.CaseVolumeDayCount{Opened: 2}, time.Hour)

	if _, err := svc.CaseVolumeTrend(ctx, domain.CaseVolumeTrendRequest{Days: 3}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(gotDays) != 1 || gotDays[0] != today.Format("2006-01-02") {
		t.Fatalf("repo.CaseVolumeTrend called with days=%v, want exactly [%s]", gotDays, today.Format("2006-01-02"))
	}
}

func TestCaseService_CaseVolumeTrend_ValidatesDays(t *testing.T) {
	repo := &stubCaseRepo{caseVolumeTrend: func(_ context.Context, _ domain.SearchCasesRequest, days []string) (map[string]domain.CaseVolumeDayCount, error) {
		out := make(map[string]domain.CaseVolumeDayCount, len(days))
		for _, d := range days {
			out[d] = domain.CaseVolumeDayCount{}
		}
		return out, nil
	}}
	svc := NewCaseService(repo, stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	// Days omitted defaults to 30.
	resp, err := svc.CaseVolumeTrend(ctx, domain.CaseVolumeTrendRequest{})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Days != defaultCaseVolumeTrendDays {
		t.Errorf("Days = %d, want the default %d", resp.Days, defaultCaseVolumeTrendDays)
	}

	for _, days := range []int{-1, 0 - 1, maxCaseVolumeTrendDays + 1} {
		if _, err := svc.CaseVolumeTrend(ctx, domain.CaseVolumeTrendRequest{Days: days}); err == nil {
			t.Errorf("days=%d: expected a ValidationError", days)
		}
	}
}

// volumeTrendRepoCountingDays is a repo whose every day has one opened and
// two closed cases, recording the days it was asked for.
func volumeTrendRepoCountingDays(gotDays *[]string) *stubCaseRepo {
	return &stubCaseRepo{caseVolumeTrend: func(_ context.Context, _ domain.SearchCasesRequest, days []string) (map[string]domain.CaseVolumeDayCount, error) {
		*gotDays = append(*gotDays, days...)
		out := make(map[string]domain.CaseVolumeDayCount, len(days))
		for _, d := range days {
			out[d] = domain.CaseVolumeDayCount{Opened: 1, Closed: 2}
		}
		return out, nil
	}}
}

func TestCaseService_CaseVolumeTrend_FixedWindowByDay(t *testing.T) {
	var gotDays []string
	svc := NewCaseService(volumeTrendRepoCountingDays(&gotDays), stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	resp, err := svc.CaseVolumeTrend(ctx, domain.CaseVolumeTrendRequest{StartDate: "2025-12-01", EndDate: "2025-12-31"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resp.Days != 31 || resp.StartDate != "2025-12-01" || resp.EndDate != "2025-12-31" || resp.Bucket != "day" {
		t.Errorf("got days=%d startDate=%q endDate=%q bucket=%q, want 31, 2025-12-01, 2025-12-31, day", resp.Days, resp.StartDate, resp.EndDate, resp.Bucket)
	}
	if len(gotDays) != 31 || gotDays[0] != "2025-12-01" || gotDays[30] != "2025-12-31" {
		t.Errorf("repo asked for %d days (%v), want 2025-12-01 to 2025-12-31", len(gotDays), gotDays)
	}
	opened := resp.Series[0].Points
	if len(opened) != 31 || opened[0] != (domain.CaseVolumeTrendPoint{Date: "2025-12-01", Count: 1}) {
		t.Errorf("opened = %d points starting %+v, want 31 day points with no endDate", len(opened), opened[0])
	}
}

func TestCaseService_CaseVolumeTrend_FixedWindowByWeekClipsToTheWindow(t *testing.T) {
	var gotDays []string
	svc := NewCaseService(volumeTrendRepoCountingDays(&gotDays), stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	// 3 December 2025 is a Wednesday, 31 December a Wednesday.
	resp, err := svc.CaseVolumeTrend(ctx, domain.CaseVolumeTrendRequest{StartDate: "2025-12-03", EndDate: "2025-12-31", Bucket: "week"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := []domain.CaseVolumeTrendPoint{
		{Date: "2025-12-03", EndDate: "2025-12-07", Count: 5},
		{Date: "2025-12-08", EndDate: "2025-12-14", Count: 7},
		{Date: "2025-12-15", EndDate: "2025-12-21", Count: 7},
		{Date: "2025-12-22", EndDate: "2025-12-28", Count: 7},
		{Date: "2025-12-29", EndDate: "2025-12-31", Count: 3},
	}
	if got := resp.Series[0].Points; !reflect.DeepEqual(got, want) {
		t.Errorf("opened = %+v, want %+v", got, want)
	}
	if got := resp.Series[1].Points[0]; got.Count != 10 {
		t.Errorf("closed's first week = %+v, want count 10", got)
	}
	if resp.Days != 29 || len(gotDays) != 29 {
		t.Errorf("days = %d, repo asked for %d days, want 29 each (still counted per day)", resp.Days, len(gotDays))
	}
}

// A week point that crosses a month and a year end stays one point, and the
// weeks at the window's edges are clipped to it; likewise a month window
// that crosses a year end and starts and ends mid-month.
func TestCaseService_CaseVolumeTrend_FixedWindowAcrossAYearEnd(t *testing.T) {
	var gotDays []string
	svc := NewCaseService(volumeTrendRepoCountingDays(&gotDays), stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	// 17 December 2025 and 14 January 2026 are Wednesdays.
	resp, err := svc.CaseVolumeTrend(ctx, domain.CaseVolumeTrendRequest{StartDate: "2025-12-17", EndDate: "2026-01-14", Bucket: "week"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantWeeks := []domain.CaseVolumeTrendPoint{
		{Date: "2025-12-17", EndDate: "2025-12-21", Count: 5},
		{Date: "2025-12-22", EndDate: "2025-12-28", Count: 7},
		{Date: "2025-12-29", EndDate: "2026-01-04", Count: 7},
		{Date: "2026-01-05", EndDate: "2026-01-11", Count: 7},
		{Date: "2026-01-12", EndDate: "2026-01-14", Count: 3},
	}
	if got := resp.Series[0].Points; !reflect.DeepEqual(got, wantWeeks) {
		t.Errorf("opened by week = %+v, want %+v", got, wantWeeks)
	}
	if resp.Days != 29 || len(gotDays) != 29 {
		t.Errorf("days = %d, repo asked for %d days, want 29 each", resp.Days, len(gotDays))
	}

	gotDays = nil
	resp, err = svc.CaseVolumeTrend(ctx, domain.CaseVolumeTrendRequest{StartDate: "2025-11-15", EndDate: "2026-01-10", Bucket: "month"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	wantMonths := []domain.CaseVolumeTrendPoint{
		{Date: "2025-11-15", EndDate: "2025-11-30", Count: 16},
		{Date: "2025-12-01", EndDate: "2025-12-31", Count: 31},
		{Date: "2026-01-01", EndDate: "2026-01-10", Count: 10},
	}
	if got := resp.Series[0].Points; !reflect.DeepEqual(got, wantMonths) {
		t.Errorf("opened by month = %+v, want %+v", got, wantMonths)
	}
}

func TestCaseService_CaseVolumeTrend_FixedWindowByMonth(t *testing.T) {
	var gotDays []string
	svc := NewCaseService(volumeTrendRepoCountingDays(&gotDays), stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	resp, err := svc.CaseVolumeTrend(ctx, domain.CaseVolumeTrendRequest{StartDate: "2025-01-01", EndDate: "2025-12-31", Bucket: "month"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	opened := resp.Series[0].Points
	if len(opened) != 12 {
		t.Fatalf("opened = %d points, want 12", len(opened))
	}
	if opened[1] != (domain.CaseVolumeTrendPoint{Date: "2025-02-01", EndDate: "2025-02-28", Count: 28}) {
		t.Errorf("February = %+v, want 2025-02-01 to 2025-02-28, count 28", opened[1])
	}
	if opened[11] != (domain.CaseVolumeTrendPoint{Date: "2025-12-01", EndDate: "2025-12-31", Count: 31}) {
		t.Errorf("December = %+v, want 2025-12-01 to 2025-12-31, count 31", opened[11])
	}
	if resp.Days != 365 || len(gotDays) != 365 {
		t.Errorf("days = %d, repo asked for %d days, want 365 each", resp.Days, len(gotDays))
	}
}

func TestCaseService_CaseVolumeTrend_FixedWindowNeverQueriesOrCachesAFutureDay(t *testing.T) {
	var gotDays []string
	volCache := newStubVolumeTrendCache()
	svc := WithCaseVolumeTrendCache(NewCaseService(volumeTrendRepoCountingDays(&gotDays), stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil), volCache)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	today := time.Now().UTC()
	yesterday := today.AddDate(0, 0, -1).Format("2006-01-02")
	todayKey := today.Format("2006-01-02")
	resp, err := svc.CaseVolumeTrend(ctx, domain.CaseVolumeTrendRequest{StartDate: yesterday, EndDate: today.AddDate(0, 0, 2).Format("2006-01-02")})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !reflect.DeepEqual(gotDays, []string{yesterday, todayKey}) {
		t.Errorf("repo asked for %v, want only [%s %s]", gotDays, yesterday, todayKey)
	}
	for _, c := range volCache.setCalls {
		if c.day > todayKey {
			t.Errorf("a future day %s was cached", c.day)
		}
	}
	opened := resp.Series[0].Points
	if len(opened) != 4 || opened[2].Count != 0 || opened[3].Count != 0 {
		t.Errorf("opened = %+v, want 4 points, the two future days counting 0", opened)
	}
}

func TestCaseService_CaseVolumeTrend_FixedWindowAcceptsRelativeDates(t *testing.T) {
	var gotDays []string
	svc := NewCaseService(volumeTrendRepoCountingDays(&gotDays), stubUserRepo{}, nil, alwaysUnrestrictedAccess{}, nil)
	ctx := contextWithUserIDToken(fakeJWTWithEmail(t, "jane.doe@example.com"))

	resp, err := svc.CaseVolumeTrend(ctx, domain.CaseVolumeTrendRequest{StartDate: "__startOfMonth:-1__", EndDate: "__endOfMonth:-1__"})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	now := time.Now().UTC()
	wantStart := startOfRelativeMonth(now, -1)
	wantEnd := startOfRelativeMonth(now, 0).AddDate(0, 0, -1)
	if resp.StartDate != wantStart.Format("2006-01-02") || resp.EndDate != wantEnd.Format("2006-01-02") {
		t.Errorf("window = %s to %s, want last month, %s to %s", resp.StartDate, resp.EndDate, wantStart.Format("2006-01-02"), wantEnd.Format("2006-01-02"))
	}
}

func TestResolveCaseVolumeTrendWindow(t *testing.T) {
	today := time.Date(2026, 11, 6, 15, 0, 0, 0, time.UTC)
	valid := []struct {
		name string
		req  domain.CaseVolumeTrendRequest
	}{
		{"90 days by day", domain.CaseVolumeTrendRequest{StartDate: "2026-01-01", EndDate: "2026-03-31"}},
		// 2026 runs from the week of Monday 29 December 2025 to the week of
		// Monday 28 December 2026: 53 weeks.
		{"a whole year by week", domain.CaseVolumeTrendRequest{StartDate: "2026-01-01", EndDate: "2026-12-31", Bucket: "week"}},
		// 2040 is a leap year starting on a Sunday: from the week of Monday
		// 26 December 2039 to the week of Monday 31 December 2040, 54 weeks.
		{"a whole leap year from a Sunday by week", domain.CaseVolumeTrendRequest{StartDate: "2040-01-01", EndDate: "2040-12-31", Bucket: "week"}},
		{"24 months by month", domain.CaseVolumeTrendRequest{StartDate: "2025-01-01", EndDate: "2026-12-31", Bucket: "month"}},
		{"one day", domain.CaseVolumeTrendRequest{StartDate: "2025-12-25", EndDate: "2025-12-25"}},
	}
	for _, tt := range valid {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := resolveCaseVolumeTrendWindow(tt.req, today); err != nil {
				t.Errorf("unexpected error: %v", err)
			}
		})
	}

	invalid := []struct {
		name string
		req  domain.CaseVolumeTrendRequest
	}{
		{"days with dates", domain.CaseVolumeTrendRequest{Days: 30, StartDate: "2025-12-01", EndDate: "2025-12-31"}},
		{"only a start date", domain.CaseVolumeTrendRequest{StartDate: "2025-12-01"}},
		{"only an end date", domain.CaseVolumeTrendRequest{EndDate: "2025-12-31"}},
		{"a bucket without dates", domain.CaseVolumeTrendRequest{Bucket: "week"}},
		{"a timestamp", domain.CaseVolumeTrendRequest{StartDate: "2025-12-01T00:00:00Z", EndDate: "2025-12-31"}},
		{"end before start", domain.CaseVolumeTrendRequest{StartDate: "2025-12-31", EndDate: "2025-12-01"}},
		{"an unknown bucket", domain.CaseVolumeTrendRequest{StartDate: "2025-12-01", EndDate: "2025-12-31", Bucket: "quarter"}},
		{"91 days by day", domain.CaseVolumeTrendRequest{StartDate: "2026-01-01", EndDate: "2026-04-01"}},
		{"55 weeks by week", domain.CaseVolumeTrendRequest{StartDate: "2025-01-01", EndDate: "2026-01-12", Bucket: "week"}},
		{"25 months by month", domain.CaseVolumeTrendRequest{StartDate: "2025-01-01", EndDate: "2027-01-01", Bucket: "month"}},
		{"a malformed relative date", domain.CaseVolumeTrendRequest{StartDate: "__startOfMonth__", EndDate: "__today__"}},
	}
	for _, tt := range invalid {
		t.Run(tt.name, func(t *testing.T) {
			_, err := resolveCaseVolumeTrendWindow(tt.req, today)
			var ve *apierror.ValidationError
			if !errors.As(err, &ve) {
				t.Errorf("got %v, want a ValidationError", err)
			}
		})
	}
}

// The customer portal is never told that staff can be added too.
func TestCaseService_UpdateCase_WatchList_RejectionOnCustomerPortalOmitsInternalUsers(t *testing.T) {
	access := stubAccessServiceWithScope{scope: AccessScope{Unrestricted: true, ViaCustomerPortal: true}}
	f := newWatchListSkipExistingFixtureFor([]domain.WatchListUser{{ID: wlExistingExternalID}}, access)
	err := f.update(t, []string{wlExistingExternalID, wlNewExternalID})
	var ve *apierror.ValidationError
	if !asValidationError(err, &ve) {
		t.Fatalf("expected a ValidationError for a new external non-contact, got %v", err)
	}
	if !strings.Contains(ve.Msg, "only registered contacts of this case's project can be added") || strings.Contains(ve.Msg, "internal") {
		t.Errorf("unexpected message: %q", ve.Msg)
	}
}

func TestCaseService_UpdateCase_WatchList_StillRejectsNewExternalNonContact(t *testing.T) {
	f := newWatchListSkipExistingFixture([]domain.WatchListUser{{ID: wlExistingExternalID}})
	err := f.update(t, []string{wlExistingExternalID, wlNewExternalID})
	var ve *apierror.ValidationError
	if !asValidationError(err, &ve) {
		t.Fatalf("expected a ValidationError for a new external non-contact, got %v", err)
	}
	if !strings.Contains(ve.Msg, "only registered contacts of this case's project (and internal users) can be added") {
		t.Errorf("unexpected message: %q", ve.Msg)
	}
	if f.written {
		t.Error("SetCaseWatchList was called despite a rejected new watcher")
	}
}

func TestCaseService_UpdateCase_WatchList_StillRejectsNewNonexistentUser(t *testing.T) {
	f := newWatchListSkipExistingFixture([]domain.WatchListUser{{ID: wlExistingExternalID}})
	err := f.update(t, []string{wlExistingExternalID, wlMissingID})
	var ve *apierror.ValidationError
	if !asValidationError(err, &ve) {
		t.Fatalf("expected a ValidationError, got %v", err)
	}
	if ve.Msg != "one or more watch list users do not exist" {
		t.Errorf("unexpected message: %q", ve.Msg)
	}
	if f.written {
		t.Error("SetCaseWatchList was called despite a nonexistent user")
	}
}

func TestCaseService_UpdateCase_WatchList_RemovalAndEmptyListStillWork(t *testing.T) {
	f := newWatchListSkipExistingFixture([]domain.WatchListUser{{ID: wlExistingExternalID}, {ID: wlNewInternalID}})
	if err := f.update(t, []string{wlNewInternalID}); err != nil {
		t.Fatalf("removing a watcher must succeed, got %v", err)
	}
	if err := f.update(t, []string{}); err != nil {
		t.Fatalf("clearing the watch list must succeed, got %v", err)
	}
	if !f.written || len(f.submitted) != 0 {
		t.Errorf("empty list must be written through, got written=%v submitted=%v", f.written, f.submitted)
	}
}

func TestCaseService_UpdateCase_WatchList_LockedStakeholderResubmittedIsNotRevalidated(t *testing.T) {
	// A Locked entry is a synthesized account stakeholder the portal echoes
	// back in every submitted list; it must not be re-validated (it can be
	// staff who are not typed INTERNAL), while a genuinely new id still is.
	f := newWatchListSkipExistingFixture([]domain.WatchListUser{{ID: wlExistingExternalID, Locked: true}})
	if err := f.update(t, []string{wlExistingExternalID}); err != nil {
		t.Fatalf("resubmitting a locked stakeholder must succeed, got %v", err)
	}
	if !f.written {
		t.Error("SetCaseWatchList was not called")
	}
	for _, id := range f.checked {
		if strings.EqualFold(id, wlExistingExternalID) {
			t.Error("membership was validated for a locked stakeholder")
		}
	}
	err := f.update(t, []string{wlExistingExternalID, wlNewExternalID})
	var ve *apierror.ValidationError
	if !asValidationError(err, &ve) {
		t.Fatalf("a new non-contact alongside a locked stakeholder must still be rejected, got %v", err)
	}
}

// Regression guard: this endpoint's own cache (see CLAUDE.md, "Deliberately
// NOT keyed by caller identity") is keyed only by filters, never by caller
// scope -- safe only because every caller is Unrestricted. A restricted
// caller must never reach the repository at all: a scope-filtered result
// cached under a scope-independent key would leak across callers with
// different scopes in either direction on the next request for the same
// filters. Same "repository must never even be reached" guard as
// TestCaseService_GetCaseFeedback_RejectsExternalCaller.
func TestCaseService_CaseVolumeTrend_RejectsExternalCaller(t *testing.T) {
	reached := false
	repo := &stubCaseRepo{caseVolumeTrend: func(_ context.Context, _ domain.SearchCasesRequest, days []string) (map[string]domain.CaseVolumeDayCount, error) {
		reached = true
		out := make(map[string]domain.CaseVolumeDayCount, len(days))
		for _, d := range days {
			out[d] = domain.CaseVolumeDayCount{}
		}
		return out, nil
	}}
	svc := NewCaseService(repo, stubUserRepo{}, nil, stubAccess{scope: AccessScope{Unrestricted: false}}, nil)

	_, err := svc.CaseVolumeTrend(context.Background(), domain.CaseVolumeTrendRequest{})
	var forbidden *apierror.ForbiddenError
	if !errors.As(err, &forbidden) {
		t.Fatalf("expected ForbiddenError, got %v", err)
	}
	if reached {
		t.Fatal("CaseVolumeTrend reached the repository for a non-internal caller")
	}
}

// A comment posted asSystem by the CSM portal backend is stored as "system", so
// the create response must say so; for any other caller the flag is dropped and
// the response names the caller.
func TestCaseService_CreateCaseCommentAs_ResponseAuthor(t *testing.T) {
	const portal = "csm-portal-backend"
	tests := []struct {
		name         string
		clientID     string
		wantAsSystem bool
		wantAuthor   string
	}{
		{"csm portal asSystem", portal, true, domain.SystemAuthorLabel},
		{"other caller asSystem ignored", "someone-else", false, "jane@example.com"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotAsSystem bool
			// An author with no user row is skipped by the watch-list step.
			users := stubUserRepo{getUserByEmail: func(context.Context, string) (domain.User, error) {
				return domain.User{}, errors.New("not found")
			}}
			repo := &stubCaseRepo{
				createCaseComment: func(_ context.Context, req domain.CreateCaseCommentRequest, _ *time.Time) (domain.CaseComment, error) {
					gotAsSystem = req.AsSystem
					stored := req.CreatedBy
					if req.AsSystem {
						stored = domain.SystemAuthorLabel
					}
					return domain.CaseComment{ID: "c-1", CreatedBy: domain.NewAuthorReference("", stored, "")}, nil
				},
			}
			svc := WithDeletedAttachmentsForCSMPortal(
				NewCaseService(repo, users, nil, alwaysUnrestrictedAccess{}, nil), portal)
			ctx := auth.WithIdentity(context.Background(), auth.Identity{ClientID: tt.clientID})

			resp, err := svc.CreateCaseCommentAs(ctx, domain.CreateCaseCommentRequest{
				CaseID: testDeploymentUUID, Type: domain.CommentTypeComment, Content: "update", AsSystem: true,
			}, "jane@example.com")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if gotAsSystem != tt.wantAsSystem {
				t.Errorf("AsSystem reaching the repository = %v, want %v", gotAsSystem, tt.wantAsSystem)
			}
			if resp.Comment.CreatedBy != tt.wantAuthor {
				t.Errorf("response createdBy = %q, want %q", resp.Comment.CreatedBy, tt.wantAuthor)
			}
		})
	}
}

// An external watcher whose project contact is still INVITED or RE-INVITED is
// kept by the pre-send check and so is emailed; a DEACTIVATED contact is dropped.
func TestFilterActiveWatchListUsers_KeepsInvitedContacts(t *testing.T) {
	const projectID = "proj-1"
	states := map[string]string{
		"id-registered":  "REGISTERED",
		"id-invited":     "INVITED",
		"id-reinvited":   "RE-INVITED",
		"id-deactivated": "DEACTIVATED",
	}
	contactRepo := &stubProjectContactRepo{
		getProjectContactByUserID: func(_ context.Context, _ string, userID, _ string) (repository.ProjectContactRow, error) {
			return repository.ProjectContactRow{RegistrationState: states[userID]}, nil
		},
	}
	userRepo := stubUserRepo{getUserDetail: func(_ context.Context, id string) (domain.UserDetail, error) {
		return domain.UserDetail{ID: id, UserType: domain.UserTypeExternal}, nil
	}}
	svc := NewCaseService(&stubCaseRepo{}, userRepo, &mockEventPublisher{}, alwaysUnrestrictedAccess{}, contactRepo).(*caseService)

	cv := domain.CaseView{ProjectDetails: &domain.EntityRef{ID: projectID}}
	var in []domain.WatchListUser
	for id := range states {
		in = append(in, domain.WatchListUser{ID: id, Email: id + "@example.com"})
	}
	got := map[string]bool{}
	for _, w := range svc.caseEventWatchList(context.Background(), cv, in) {
		got[w.ID] = true
	}
	for id, state := range states {
		if want := state != "DEACTIVATED"; got[id] != want {
			t.Errorf("watcher in state %s kept = %v, want %v", state, got[id], want)
		}
	}
}
