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

package handler

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/dto"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/middleware"
)

// entityCaseClient abstracts the entity-service case operations used by CaseHandler.
type entityCaseClient interface {
	SearchCases(ctx context.Context, req entity.SearchCasesRequest) (entity.SearchCasesResponse, error)
	GetCase(ctx context.Context, id string) (entity.CaseView, error)
	GetProject(ctx context.Context, id string) (entity.ProjectDetailsView, error)
	CreateCase(ctx context.Context, req entity.CreateCaseRequest) (entity.CreateCaseResponse, error)
	UpdateConversation(ctx context.Context, id string, req entity.UpdateConversationRequest) (entity.UpdateConversationResponse, error)
	UpdateCase(ctx context.Context, id string, req entity.UpdateCaseRequest) (entity.UpdateCaseResponse, error)
	CreateCaseComment(ctx context.Context, caseID string, req entity.CreateCaseCommentRequest) (entity.CreateCaseCommentResponse, error)
	SearchCaseActivities(ctx context.Context, caseID string, req entity.SearchCaseActivitiesRequest) (entity.SearchCaseActivitiesResponse, error)
	GetCaseFeedback(ctx context.Context, caseID string) (entity.CaseFeedback, error)
	SubmitCaseFeedback(ctx context.Context, caseID string, req entity.SubmitCaseFeedbackRequest) (entity.SubmitCaseFeedbackResponse, error)
	CreateEscalation(ctx context.Context, req entity.CreateEscalationRequest) (entity.CreateEscalationResponse, error)
	SearchEscalations(ctx context.Context, req entity.SearchEscalationsRequest) (entity.SearchEscalationsResponse, error)
	SearchAttachments(ctx context.Context, req entity.SearchAttachmentsRequest) (entity.SearchAttachmentsResponse, error)
	SearchUsers(ctx context.Context, req entity.SearchUsersRequest) (entity.SearchUsersResponse, error)
}

// CaseHandler handles HTTP requests for case operations.
// notifyAgentTimeout bounds the detached case_created notification. The agent's
// own read deadline is shorter (sideChannelTimeout), so this is the backstop
// for a connection that neither answers nor closes, not the usual limit.
const notifyAgentTimeout = 45 * time.Second

// agentNotifier delivers a one-way message to the AI chat agent. Satisfied by
// aichatagent.WSClient.
type agentNotifier interface {
	NotifyAgent(ctx context.Context, sessionID, payload string) error
}

type CaseHandler struct {
	entity entityCaseClient
	// staff exempts WSO2 staff from the restricted-project refusal, as entity-service
	// leaves them unrestricted. nil treats every caller as a customer.
	staff middleware.StaffChecker
	// agent is nil when the AI chat agent is not configured, and on every
	// handler built by NewCaseHandler. Every call site must check it.
	agent agentNotifier
}

// NewCaseHandler creates a CaseHandler backed by the given entity client.
//
// The resulting handler does not notify the AI chat agent when a case is raised
// from a conversation; use NewCaseHandlerWithAgent for that. Kept as-is so the
// two dozen tests that construct a handler do not all have to pass a notifier
// they do not exercise.
// WithStaffChecker returns h with the staff exemption set.
func (h *CaseHandler) WithStaffChecker(c middleware.StaffChecker) *CaseHandler {
	h.staff = c
	return h
}

func NewCaseHandler(entity entityCaseClient) *CaseHandler {
	return &CaseHandler{entity: entity}
}

// NewCaseHandlerWithAgent creates a CaseHandler that also tells the AI chat
// agent when a case has been raised from one of its conversations.
func NewCaseHandlerWithAgent(entity entityCaseClient, agent agentNotifier) *CaseHandler {
	return &CaseHandler{entity: entity, agent: agent}
}

// userSearchBatchSize is the most emails, and the largest page, that
// entity-service accepts in one user search.
const userSearchBatchSize = 50

const (
	// maxWatcherChange is the most emails one case update may carry: watchList,
	// or addWatchers and removeWatchers together.
	maxWatcherChange = 200
	// watchListResolveTimeout bounds all the user searches of one case update.
	watchListResolveTimeout = 20 * time.Second
)

// uniqueEmails drops repeats that differ only in letter case, keeping the first
// spelling of each in order. It is for the resolved list only: the lookup needs
// every spelling, because entity-service matches emails exactly.
func uniqueEmails(emails []string) []string {
	seen := make(map[string]struct{}, len(emails))
	unique := make([]string, 0, len(emails))
	for _, email := range emails {
		key := strings.ToLower(email)
		if _, ok := seen[key]; !ok {
			seen[key] = struct{}{}
			unique = append(unique, email)
		}
	}
	return unique
}

// resolveWatchListUserIDs translates a caller-supplied watch list — email
// addresses, picked from the project-contact onboarding service (a Salesforce-backed
// identity space, not entity-service's own) — into entity-service's own "user"
// table ids, which is what UpdateCase's WatchList field requires (validated
// there as UUIDs). Used by PatchCase only: CreateCase forwards the emails
// as-is because entity-service resolves them itself on create.
//
// A contact whose email doesn't resolve to any entity-service user (not yet a
// registered platform user — a real, valid state for a project contact) is
// dropped from the result rather than failing the whole request on its own —
// what an all-unresolved result should mean is a call-site decision (see
// CreateCase/PatchCase). A SearchUsers failure is different in kind: this
// backend couldn't answer the question at all, which must never be
// indistinguishable from "nobody matched" — so that case returns an error
// instead of a possibly-empty result, and the caller must stop the write
// rather than silently proceeding as if no watchers had been requested.
//
// One email can belong to more than one user, and entity-service returns the
// newest first. allMatches returns every one of them, which a removal needs:
// the watcher on the case may be any of those accounts, and removing a user who
// is not watching does nothing. Otherwise only the newest is returned.
func (h *CaseHandler) resolveWatchListUserIDs(ctx context.Context, emails []string, allMatches bool) ([]string, error) {
	if len(emails) == 0 {
		return nil, nil
	}

	// Only identical spellings are dropped here. One email can belong to more
	// than one user, so a batch can match more rows than one page holds.
	lookup := slices.Compact(slices.Sorted(slices.Values(emails)))
	byEmail := make(map[string][]string, len(lookup))
	for batch := range slices.Chunk(lookup, userSearchBatchSize) {
		for offset := 0; ; {
			resp, err := h.entity.SearchUsers(ctx, entity.SearchUsersRequest{
				Pagination: entity.Pagination{Limit: userSearchBatchSize, Offset: offset},
				Filters:    entity.SearchUsersFilters{Emails: batch},
			})
			if err != nil {
				return nil, fmt.Errorf("resolve watch-list emails: %w", err)
			}
			for _, u := range resp.Users {
				key := strings.ToLower(u.Email)
				byEmail[key] = append(byEmail[key], u.ID)
			}
			if !resp.HasMore || len(resp.Users) == 0 {
				break
			}
			offset += len(resp.Users)
		}
	}
	emails = uniqueEmails(emails)

	ids := make([]string, 0, len(emails))
	unresolved := 0
	for _, email := range emails {
		matches, ok := byEmail[strings.ToLower(email)]
		if !ok {
			unresolved++
			continue
		}
		if !allMatches {
			matches = matches[:1]
		}
		ids = append(ids, matches...)
	}
	if unresolved > 0 {
		// Never log the email itself here -- it's PII (CWE-532); a count is
		// enough to notice the gap without exposing whose address it was.
		slog.WarnContext(ctx, "some watch-list emails did not resolve to a platform user, dropped from watch list",
			"requested", len(emails), "unresolved", unresolved)
	}
	return ids, nil
}

// SearchCases handles POST /projects/{id}/cases/search.
func (h *CaseHandler) SearchCases(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	projectID := r.PathValue("id")
	if projectID == "" || !uuidRe.MatchString(projectID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}

	var req dto.CaseSearchRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	result, err := h.entity.SearchCases(r.Context(), dto.BuildEntitySearchCasesRequest(projectID, req))
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchCases failed", "userID", user.UserID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to search cases.")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.MapSearchCases(result))
}

// SearchCaseAttachments handles GET /cases/{id}/attachments?limit=&offset=.
func (h *CaseHandler) SearchCaseAttachments(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	id := r.PathValue("id")
	if id == "" || !uuidRe.MatchString(id) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	limit, offset, ok := parseAttachmentPage(w, r)
	if !ok {
		return
	}

	result, err := h.entity.SearchAttachments(r.Context(), entity.SearchAttachmentsRequest{
		ReferenceID:   id,
		ReferenceType: entity.ReferenceTypeCase,
		Pagination:    entity.Pagination{Limit: limit, Offset: offset},
	})
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchAttachments failed", "userID", user.UserID, "caseID", id, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to retrieve case attachments.")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.MapCaseAttachments(result))
}

// GetCase handles GET /cases/{id}.
func (h *CaseHandler) GetCase(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	id := r.PathValue("id")
	if id == "" || !uuidRe.MatchString(id) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	result, err := h.entity.GetCase(r.Context(), id)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GetCase failed", "userID", user.UserID, "caseID", id, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to retrieve case.")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.MapCaseDetails(result))
}

// CreateCase handles POST /cases. The rich-text description may embed images as
// base64, so the body is read with maxCaseBodyBytes rather than the blanket
// 1 MiB cap. Files are uploaded after the case exists, through the Azure
// attachment routes.
func (h *CaseHandler) CreateCase(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	body, ok := readJSONBodyWithLimit(w, r, maxCaseBodyBytes)
	if !ok {
		return
	}

	var req dto.CreateCaseRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	if req.ProjectID == "" || !uuidRe.MatchString(req.ProjectID) {
		writeError(w, http.StatusBadRequest, "Project ID is required and must be a valid UUID.")
		return
	}

	// Asked with suspended projects visible: every other call leaves them out, so
	// this is the one place that can answer "suspended" instead of "not found".
	project, err := h.entity.GetProject(entity.WithSuspendedProjectsVisible(r.Context()), req.ProjectID)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GetProject failed during CreateCase", "userID", user.UserID, "projectID", req.ProjectID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to retrieve project details.")
		return
	}

	if isProjectSuspended(project) {
		slog.WarnContext(r.Context(), "request blocked: project is suspended", "userID", user.UserID, "projectID", req.ProjectID, "method", r.Method, "path", r.URL.Path)
		writeError(w, http.StatusForbidden, "Cannot create cases for a suspended project.")
		return
	}
	// A restricted project can be read but not changed, and a new case is a change.
	if isProjectRestricted(project) && !middleware.CallerIsStaff(r.Context(), h.staff) {
		slog.WarnContext(r.Context(), "request blocked: project is restricted", "userID", user.UserID, "projectID", req.ProjectID, "method", r.Method, "path", r.URL.Path)
		writeError(w, http.StatusForbidden, "Cannot create cases for a restricted project.")
		return
	}

	entityReq := dto.BuildEntityCreateCaseRequest(req)
	// CreatedBy is server-set from the authenticated caller, never from the
	// request body (the struct's json:"-" tag means a client-supplied value
	// would be silently dropped anyway, but set it explicitly for clarity).
	entityReq.CreatedBy = user.Email
	// entityReq.WatchList (copied from req.WatchList above) is forwarded as the
	// project-contact emails the caller submitted. entity-service resolves them
	// itself for each data source on create, so no id round trip is needed here
	// (that lookup is also gated to internal roles for the caller's own token).

	result, err := h.entity.CreateCase(r.Context(), entityReq)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity CreateCase failed", "userID", user.UserID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to create case.")
		return
	}

	// A case raised from a Novera chat marks that conversation Converted so it
	// stops counting as an active chat. Deliberately after the response is
	// decided and non-blocking: the case already exists, so a conversion failure
	// must not turn a successful creation into an error. entity-service does not
	// do this itself even though the id is forwarded on the create request —
	// same as the Ballerina backend, which forwards payload.conversationId and
	// still performs this update explicitly.
	if req.ConversationID != "" && uuidRe.MatchString(req.ConversationID) {
		if _, err := h.entity.UpdateConversation(r.Context(), req.ConversationID, entity.UpdateConversationRequest{State: conversationStateConverted}); err != nil {
			slog.ErrorContext(r.Context(), "entity UpdateConversation failed to mark the source conversation converted", "userID", user.UserID, "conversationID", req.ConversationID, "err", summarizeErr(err))
		}
		// The agent identifies a customer by account, and the chat path sends
		// project.Account.ID with the project id only as a fallback. Sending the
		// project id here instead would file the escalation under a different
		// identity than the conversation it belongs to.
		accountID := project.Account.ID
		if accountID == "" {
			accountID = req.ProjectID
		}
		h.notifyAgentCaseCreated(r.Context(), accountID, req.ProjectID, req.ConversationID)
	}

	writeJSONValue(w, http.StatusCreated, dto.MapCaseCreate(result))
}

// notifyAgentCaseCreated tells the AI chat agent that a case was raised from one
// of its conversations.
//
// The agent cannot observe this on its own: it marks a conversation escalated
// only when it ran a case tool itself, so a case raised from the portal left no
// trace and its effectiveness reporting read 0% escalation while cases were
// being opened. The conversation state written just above is the authoritative
// record; this is what makes it visible to the agent without it having to read
// conversation state back.
//
// Best-effort, like the conversion above: the case already exists, so a failure
// to report it must not turn a successful creation into an error. Logged at
// error so the gap is findable.
//
// Detached rather than run inline. NotifyAgent waits for an acknowledgement,
// and an agent that accepts the message but never answers would hold the
// successful 201 for up to sideChannelTimeout — during which the case exists
// and a client that gives up may retry a creation that already succeeded. The
// response must not depend on a statistic being recorded.
//
// The detached context keeps the request's values — correlation id, user token
// — without its cancellation, since the request is finished by the time this
// runs. Same idiom as entityWriteContext in contacts.go.
//
// Idempotent upstream — the agent records an escalation once per conversation
// and answers `recorded: false` for a repeat, so a retry or a second case on
// the same conversation does not inflate the count.
func (h *CaseHandler) notifyAgentCaseCreated(ctx context.Context, accountID, projectID, conversationID string) {
	if h.agent == nil {
		return
	}
	payload, err := json.Marshal(map[string]string{
		"type":           "case_created",
		"accountId":      accountID,
		"conversationId": conversationID,
	})
	if err != nil {
		slog.ErrorContext(ctx, "failed to encode case_created notification", "conversationID", conversationID, "err", summarizeErr(err))
		return
	}
	// The agent keys a session on "{project}:{conversation}", the same
	// composite the chat socket uses — the project id, not the account id.
	sessionID := projectID + ":" + conversationID
	detached := context.WithoutCancel(ctx)
	go func() {
		nctx, cancel := context.WithTimeout(detached, notifyAgentTimeout)
		defer cancel()
		if err := h.agent.NotifyAgent(nctx, sessionID, string(payload)); err != nil {
			slog.ErrorContext(nctx, "aichatagent NotifyAgent failed for case_created", "conversationID", conversationID, "err", summarizeErr(err))
		}
	}()
}

// PatchCase handles PATCH /cases/{id}.
func (h *CaseHandler) PatchCase(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	id := r.PathValue("id")
	if id == "" || !uuidRe.MatchString(id) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}

	var req dto.UpdateCaseRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	// entity-service requires exactly one of these primary fields per PATCH —
	// see dto.UpdateCaseRequest's doc comment.
	primaryFieldsSet := 0
	hasWatchDelta := len(req.AddWatchers) > 0 || len(req.RemoveWatchers) > 0
	for _, set := range []bool{req.StateKey != nil, len(req.WatchList) > 0, hasWatchDelta} {
		if set {
			primaryFieldsSet++
		}
	}
	if primaryFieldsSet != 1 {
		writeError(w, http.StatusBadRequest, "Exactly one of stateKey, watchList, or addWatchers/removeWatchers must be provided.")
		return
	}

	if len(req.WatchList)+len(req.AddWatchers)+len(req.RemoveWatchers) > maxWatcherChange {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("A watch list change cannot name more than %d users.", maxWatcherChange))
		return
	}

	entityReq := dto.BuildEntityUpdateCaseRequest(id, req)

	// No state-transition legality check here on purpose: entity-service is
	// the single, authoritative enforcer of which from->to state moves are
	// legal for a given caller (see its own CLAUDE.md, "Case state-transition
	// legality") -- it rejects an illegal move with 400 regardless of which
	// BFF forwarded the request, so this backend does not duplicate that
	// table. An earlier version of this handler carried its own copy of the
	// legacy customer-facing rule set; removed once entity-service's own
	// enforcement landed, rather than kept as a second, potentially
	// drifting copy of the same rule.

	resolveCtx, cancelResolve := context.WithTimeout(r.Context(), watchListResolveTimeout)
	defer cancelResolve()

	// req.WatchList carries project-contact emails, not entity-service user
	// ids — resolve before forwarding (see resolveWatchListUserIDs). Only
	// meaningful when WatchList is actually the field being set (StateKey is
	// the other, mutually exclusive branch validated above).
	if len(req.WatchList) > 0 {
		resolvedIDs, err := h.resolveWatchListUserIDs(resolveCtx, req.WatchList, false)
		if err != nil {
			slog.ErrorContext(r.Context(), "resolving watch-list emails failed", "userID", user.UserID, "caseID", id, "err", summarizeErr(err))
			mapUpstreamError(w, err, "Failed to resolve watch list.")
			return
		}
		if len(resolvedIDs) == 0 {
			// Every submitted email failed to resolve. Forwarding an empty
			// list here would satisfy neither this endpoint's own "exactly
			// one of stateKey/watchList" check (already passed, above) nor
			// entity-service's identical one -- UpdateCase would either 400
			// with a confusing message or (per entity-service's own
			// len(WatchList)>0 gate) silently do nothing while still
			// returning 200. Reject explicitly instead, before ever calling
			// UpdateCase.
			writeError(w, http.StatusBadRequest, "None of the provided watch list users could be found.")
			return
		}
		entityReq.WatchList = resolvedIDs
	}

	// addWatchers/removeWatchers carry emails too and are resolved the same way.
	// A remove that names nobody entity-service knows has nothing to remove, so
	// it is dropped like an unresolved add; the request is refused only when
	// nothing at all is left to apply.
	if hasWatchDelta {
		addIDs, err := h.resolveWatchListUserIDs(resolveCtx, req.AddWatchers, false)
		if err != nil {
			slog.ErrorContext(r.Context(), "resolving watcher emails failed", "userID", user.UserID, "caseID", id, "err", summarizeErr(err))
			mapUpstreamError(w, err, "Failed to resolve watch list.")
			return
		}
		removeIDs, err := h.resolveWatchListUserIDs(resolveCtx, req.RemoveWatchers, true)
		if err != nil {
			slog.ErrorContext(r.Context(), "resolving watcher emails failed", "userID", user.UserID, "caseID", id, "err", summarizeErr(err))
			mapUpstreamError(w, err, "Failed to resolve watch list.")
			return
		}
		if len(addIDs) == 0 && len(removeIDs) == 0 {
			writeError(w, http.StatusBadRequest, "None of the provided watch list users could be found.")
			return
		}
		entityReq.AddWatchers = addIDs
		entityReq.RemoveWatchers = removeIDs
	}

	result, err := h.entity.UpdateCase(r.Context(), id, entityReq)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity UpdateCase failed", "userID", user.UserID, "caseID", id, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to update case.")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.MapCaseUpdate(result))
}

// CreateCaseComment handles POST /cases/{id}/comments.
func (h *CaseHandler) CreateCaseComment(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	id := r.PathValue("id")
	if id == "" || !uuidRe.MatchString(id) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}

	var req dto.CaseCommentRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	if req.Content == "" {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	result, err := h.entity.CreateCaseComment(r.Context(), id, dto.BuildEntityCreateCaseCommentRequest(id, req))
	if err != nil {
		slog.ErrorContext(r.Context(), "entity CreateCaseComment failed", "userID", user.UserID, "caseID", id, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to add comment.")
		return
	}

	writeJSONValue(w, http.StatusCreated, dto.MapCaseComment(result))
}

// SearchCaseActivities handles POST /cases/{id}/activities/search.
func (h *CaseHandler) SearchCaseActivities(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	id := r.PathValue("id")
	if id == "" || !uuidRe.MatchString(id) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}

	var req entity.SearchCaseActivitiesRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	// Always forced server-side, never left to the request body: a customer
	// must never see a WORK_NOTE-type comment, in the page OR in totalRecords
	// -- same "restrict, don't mirror" rule as BuildEntityCreateCaseCommentRequest
	// forcing type: comment. dto.MapSearchCaseActivities still filters the
	// array client-side too (defense in depth), but entity-service excluding
	// them here is what makes totalRecords agree with what's actually shown.
	excludeWorkNotes := true
	req.ExcludeWorkNotes = &excludeWorkNotes

	result, err := h.entity.SearchCaseActivities(r.Context(), id, req)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchCaseActivities failed", "userID", user.UserID, "caseID", id, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to search case activities.")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.MapSearchCaseActivities(result))
}

// GetCaseFeedback handles GET /cases/{id}/feedback.
func (h *CaseHandler) GetCaseFeedback(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	id := r.PathValue("id")
	if id == "" || !uuidRe.MatchString(id) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	result, err := h.entity.GetCaseFeedback(r.Context(), id)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GetCaseFeedback failed", "userID", user.UserID, "caseID", id, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to retrieve feedback for the case.")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.MapCaseFeedback(result))
}

// SubmitCaseFeedback handles POST /cases/{id}/feedback. Rejected with 400
// when the case is not in the closed state.
func (h *CaseHandler) SubmitCaseFeedback(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	id := r.PathValue("id")
	if id == "" || !uuidRe.MatchString(id) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}

	var req dto.SubmitCaseFeedbackRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	if caseView, err := h.entity.GetCase(r.Context(), id); err == nil && !dto.IsCaseStateClosed(caseView.State) {
		slog.WarnContext(r.Context(), "rejected feedback submission on a non-closed case", "userID", user.UserID, "caseID", id, "state", caseView.State)
		writeError(w, http.StatusBadRequest, ErrMsgCaseNotClosedForFeedback)
		return
	}

	result, err := h.entity.SubmitCaseFeedback(r.Context(), id, dto.BuildEntitySubmitCaseFeedbackRequest(req))
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SubmitCaseFeedback failed", "userID", user.UserID, "caseID", id, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to submit feedback for the case.")
		return
	}

	writeJSONValue(w, http.StatusCreated, dto.MapSubmitCaseFeedbackResponse(result))
}

// CreateCaseEscalation handles POST /cases/{caseId}/escalations.
func (h *CaseHandler) CreateCaseEscalation(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	caseID := r.PathValue("caseId")
	if !uuidRe.MatchString(caseID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}

	var req dto.EscalationCreateRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	action, ok, errMsg := dto.ValidateEscalationAction(req)
	if !ok {
		writeError(w, http.StatusBadRequest, errMsg)
		return
	}

	result, err := h.entity.CreateEscalation(r.Context(), dto.BuildEntityCreateEscalationRequest(caseID, action, req))
	if err != nil {
		slog.ErrorContext(r.Context(), "entity CreateEscalation failed", "userID", user.UserID, "caseID", caseID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to create escalation.")
		return
	}

	writeJSONValue(w, http.StatusCreated, dto.MapEscalationCreateResponse(result))
}

// SearchCaseEscalations handles POST /cases/{caseId}/escalations/search.
// filters.caseIds is always forced to [caseId] server-side.
func (h *CaseHandler) SearchCaseEscalations(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	caseID := r.PathValue("caseId")
	if !uuidRe.MatchString(caseID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}

	var req dto.EscalationSearchRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	result, err := h.entity.SearchEscalations(r.Context(), dto.BuildEntitySearchEscalationsRequest(caseID, req))
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchEscalations failed", "userID", user.UserID, "caseID", caseID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to search escalations.")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.MapEscalationSearchResponse(result))
}

// isProjectSuspended reports whether the project is in a suspended closure state.
//
// A passed end date deliberately does not count. Contract expiry used to be
// treated as suspension here, which refused case creation the moment a contract
// lapsed; per customer request an expired project keeps working and only an
// explicit suspended (or restricted, see isProjectRestricted) closure state
// restricts it.
func isProjectSuspended(project entity.ProjectDetailsView) bool {
	return project.ClosureState != nil &&
		strings.EqualFold(strings.TrimSpace(*project.ClosureState), "suspended")
}

// isProjectRestricted reports whether the project is in the Restricted closure
// state: it can be read, but nothing in it may be changed.
func isProjectRestricted(project entity.ProjectDetailsView) bool {
	return project.ClosureState != nil &&
		strings.EqualFold(strings.TrimSpace(*project.ClosureState), "restricted")
}
