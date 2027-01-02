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
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"strings"

	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/aichatagent"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/dto"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/entity"
	"github.com/wso2-open-operations/cs-tools/apps/customer-portal/backend/internal/middleware"
)

// aiChatAgentClient abstracts the upstream AI chat agent operations used by AIChatHandler.
type aiChatAgentClient interface {
	CreateCaseClassification(ctx context.Context, req aichatagent.CaseClassificationPayload) (aichatagent.CaseClassificationResponse, error)
	CreateChat(ctx context.Context, req aichatagent.ChatPayload) (aichatagent.ChatResponse, error)
	GetRecommendations(ctx context.Context, req aichatagent.RecommendationRequest) (aichatagent.RecommendationResponse, error)
	GetConversationSummary(ctx context.Context, projectID, conversationID string) (aichatagent.ConversationSummaryResponse, error)
}

// entityConversationClient abstracts the entity-service conversation and
// comment operations used by AIChatHandler.
type entityConversationClient interface {
	SearchConversations(ctx context.Context, req entity.SearchConversationsRequest) (entity.SearchConversationsResponse, error)
	SearchComments(ctx context.Context, req entity.SearchCommentsRequest) (entity.SearchCommentsResponse, error)
	CreateComment(ctx context.Context, req entity.CreateCommentRequest) (entity.CreateCommentResponse, error)
	GetConversation(ctx context.Context, id string) (entity.ConversationDetails, error)
	CreateConversation(ctx context.Context, req entity.CreateConversationRequest) (entity.CreateConversationResponse, error)
	UpdateConversation(ctx context.Context, id string, req entity.UpdateConversationRequest) (entity.UpdateConversationResponse, error)
	// GetProject resolves the project's owning account, so a chat message is
	// billed to the account the caller belongs to rather than to the project.
	// Same method and same reason as WebSocketHandler's entityCommentCreator.
	GetProject(ctx context.Context, id string) (entity.ProjectDetailsView, error)
}

// AIChatHandler handles HTTP requests for the AI chat feature: case
// classification, KB article recommendations, conversation CRUD/search/
// messages, and conversation summaries. See WebSocketHandler for the
// real-time chat proxy and its doc comment for the comment createdBy
// override gap this handler works around the same way.
type AIChatHandler struct {
	ai     aiChatAgentClient
	entity entityConversationClient
}

// NewAIChatHandler creates an AIChatHandler backed by the given AI chat agent and entity clients.
func NewAIChatHandler(ai aiChatAgentClient, entityClient entityConversationClient) *AIChatHandler {
	return &AIChatHandler{ai: ai, entity: entityClient}
}

// resolveAccountID resolves the account that owns projectID, for the agent's
// per-account token budget. The WebSocket path does this once per connection
// (see HandleWebSocket); the REST paths have no connection to hang it on, so
// they resolve per request instead.
//
// Falls back to the project ID when entity-service reports no account, which is
// what the frontend does too (`projectDetails?.account?.id || projectId`) — the
// agent rejects an empty accountId outright.
func (h *AIChatHandler) resolveAccountID(ctx context.Context, projectID string) (string, error) {
	project, err := h.entity.GetProject(ctx, projectID)
	if err != nil {
		return "", err
	}
	if project.Account.ID == "" {
		return projectID, nil
	}
	return project.Account.ID, nil
}

// conversationReader is the one entity-client method
// requireConversationInProject needs; AIChatHandler's entityConversationClient
// and WebSocketHandler's entityCommentCreator both satisfy it.
type conversationReader interface {
	GetConversation(ctx context.Context, id string) (entity.ConversationDetails, error)
}

// requireConversationInProject reads the conversation with the caller's own
// access and confirms it belongs to projectID. It must pass before a
// conversation id taken from a request is handed to the AI chat agent, which
// has no knowledge of who may see which conversation. A conversation under
// another project is reported as not found, the same as one the caller cannot
// read, so the two cases are indistinguishable to the caller.
func requireConversationInProject(ctx context.Context, client conversationReader, projectID, conversationID string) error {
	conv, err := client.GetConversation(ctx, conversationID)
	if err != nil {
		return err
	}
	if conv.Project == nil || !strings.EqualFold(conv.Project.ID, projectID) {
		return &apierror.Error{StatusCode: http.StatusNotFound}
	}
	return nil
}

// ClassifyCase handles POST /cases/classify.
func (h *AIChatHandler) ClassifyCase(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}

	var req dto.CaseClassificationRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	result, err := h.ai.CreateCaseClassification(r.Context(), dto.BuildCaseClassificationPayload(req))
	if err != nil {
		slog.ErrorContext(r.Context(), "aichatagent CreateCaseClassification failed", "userID", user.UserID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to classify chat message.")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.MapCaseClassification(result))
}

// SearchRecommendations handles POST /conversations/recommendations/search.
func (h *AIChatHandler) SearchRecommendations(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}

	var req dto.RecommendationRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	result, err := h.ai.GetRecommendations(r.Context(), dto.BuildRecommendationRequest(req))
	if err != nil {
		slog.ErrorContext(r.Context(), "aichatagent GetRecommendations failed", "userID", user.UserID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to retrieve recommendations.")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.MapRecommendationResponse(result))
}

// SearchConversations handles POST /projects/{id}/conversations/search.
func (h *AIChatHandler) SearchConversations(w http.ResponseWriter, r *http.Request) {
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

	var req dto.ConversationSearchRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	entityReq, err := dto.BuildEntitySearchConversationsRequest(projectID, req)
	if err != nil {
		// A state id this backend cannot map is refused rather than answered.
		// Dropping it would leave the search unfiltered, which returns every
		// conversation in the project and looks like a working filter.
		if errors.Is(err, dto.ErrInvalidConversationDate) {
			writeError(w, http.StatusBadRequest, "Invalid conversation date filter.")
			return
		}
		writeError(w, http.StatusBadRequest, "Unsupported conversation state filter.")
		return
	}

	result, err := h.entity.SearchConversations(r.Context(), entityReq)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchConversations failed", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to retrieve conversations.")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.MapSearchConversations(result))
}

// GetConversationMessages handles GET /conversations/{id}/messages.
// Backed by the generic comment search (referenceType=conversation), the
// same route the portal uses for POST /comments/search.
func (h *AIChatHandler) GetConversationMessages(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	conversationID := r.PathValue("id")
	if conversationID == "" || !uuidRe.MatchString(conversationID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	limit, offset, ok := parseLimitOffsetMax(w, r, maxConversationMessagesLimit)
	if !ok {
		return
	}

	req := dto.BuildEntitySearchCommentsRequest(dto.CommentSearchRequest{
		ReferenceID:   conversationID,
		ReferenceType: string(entity.ReferenceTypeConversation),
		Pagination:    entity.Pagination{Limit: limit, Offset: offset},
	})

	result, err := h.entity.SearchComments(r.Context(), req)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity SearchComments failed", "userID", user.UserID, "conversationID", conversationID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to retrieve conversation messages.")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.MapSearchComments(result))
}

// createEntityStateResolved is entity-service's ConversationState value used
// to auto-resolve a conversation when the AI agent reports the issue solved.
const createEntityStateResolved = "RESOLVED"

// createEntityStateActive is entity-service's ConversationState value this
// handler moves a conversation to once Novera has actually replied to it.
//
// A conversation is meant to start ACTIVE ("a chat is live from its first
// message" -- see entity-service's conversationService.CreateConversation
// doc comment), but a conversation that is OPEN is never transitioned to
// ACTIVE by anything else, so one the AI agent never auto-resolves and the
// customer never manually closes/abandons/converts would show "Open" forever
// no matter how many messages are exchanged. Reported live as "the chat
// status must be Active once Novera replied, but it's shown as Open."
//
// Only ever sent when the conversation's own current state is OPEN (see
// maybeActivateConversation below) -- entity-service's UpdateConversation
// has no transition guard of its own (it writes whatever state is sent,
// unconditionally), so blindly sending ACTIVE after every reply would just
// as easily reopen a conversation the customer had already closed/abandoned/
// converted, or one the AI agent had already resolved in an earlier turn.
const createEntityStateActive = "ACTIVE"

// conversationActivator is the one entity-client method maybeActivateConversation
// needs -- both AIChatHandler's entityConversationClient and WebSocketHandler's
// entityCommentCreator satisfy it already, so this helper is shared by both
// (see websocket.go's own call site) rather than duplicated per handler.
type conversationActivator interface {
	UpdateConversation(ctx context.Context, id string, req entity.UpdateConversationRequest) (entity.UpdateConversationResponse, error)
}

// maybeActivateConversation moves a conversation from OPEN to ACTIVE,
// best-effort, after Novera has posted a reply to it -- see
// createEntityStateActive's own doc comment for why this check (rather than
// an unconditional PATCH) is needed, and why this never fails the request:
// the AI's reply has already been saved as a comment by the time this runs,
// so a failure here must not be reported as a failed turn.
func maybeActivateConversation(ctx context.Context, client conversationActivator, userID, conversationID string, currentState *string) {
	if currentState == nil || *currentState != "OPEN" {
		return
	}
	if _, err := client.UpdateConversation(ctx, conversationID, entity.UpdateConversationRequest{State: createEntityStateActive}); err != nil {
		slog.ErrorContext(ctx, "entity UpdateConversation failed to auto-activate", "userID", userID, "conversationID", conversationID, "err", summarizeErr(err))
	}
}

// CreateConversation handles POST /projects/{id}/conversations — starts a
// brand-new conversation and gets the AI agent's first response via this
// composite flow: create the conversation, call the AI agent, optionally
// fetch KB recommendations (only when both Region and Tier are supplied),
// persist the AI's reply as a comment, then auto-resolve the conversation
// if the agent reports the issue solved.
// Error-handling: conversation creation, the AI call, and comment
// persistence are all fatal (500) on failure with no compensating rollback
// of earlier steps; recommendations and auto-resolve are best-effort and
// never fail the request.
func (h *AIChatHandler) CreateConversation(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	projectID := r.PathValue("id")
	if !uuidRe.MatchString(projectID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}

	var req dto.ChatMessageRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	if req.Message == "" {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	// Resolved before the conversation is created: if this fails, no orphaned
	// conversation is left behind for a project we could not resolve.
	accountID, err := h.resolveAccountID(r.Context(), projectID)
	if err != nil {
		slog.ErrorContext(r.Context(), "failed to resolve project account", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to create a new conversation.")
		return
	}

	convResp, err := h.entity.CreateConversation(r.Context(), entity.CreateConversationRequest{
		ProjectID:      projectID,
		InitialMessage: req.Message,
	})
	if err != nil {
		slog.ErrorContext(r.Context(), "entity CreateConversation failed", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to create a new conversation.")
		return
	}
	conversationID := convResp.Conversation.ID

	chatResp, err := h.ai.CreateChat(r.Context(), aichatagent.ChatPayload{
		Message:        req.Message,
		AccountID:      accountID,
		ConversationID: conversationID,
		EnvProducts:    req.EnvProducts,
	})
	if err != nil {
		slog.ErrorContext(r.Context(), "aichatagent CreateChat failed", "userID", user.UserID, "conversationID", conversationID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to process chat message.")
		return
	}

	if req.Region != "" && req.Tier != "" {
		recResp, err := h.ai.GetRecommendations(r.Context(), aichatagent.RecommendationRequest{
			ChatHistory: []aichatagent.ChatMessage{
				{Role: "user", Content: req.Message},
				{Role: "assistant", Content: chatResp.Message},
			},
			ConversationData: aichatagent.ConversationData{
				ChatHistory: "user: " + req.Message + "\nassistant: " + chatResp.Message,
				EnvProducts: req.EnvProducts,
				Region:      req.Region,
				Tier:        req.Tier,
			},
		})
		if err != nil {
			slog.WarnContext(r.Context(), "aichatagent GetRecommendations failed for first chat invocation", "userID", user.UserID, "conversationID", conversationID, "err", summarizeErr(err))
		} else {
			chatResp.Recommendations = &recResp
		}
	}

	// An answer that was only <thinking> reasoning is empty once that is
	// removed (see aichatagent.StripThinkingBlocks), and entity-service rejects a
	// comment with no content — so there is nothing to store and the turn must
	// not fail over it. Same rule as websocket.go's handleMessage.
	if chatResp.Message != "" {
		// Attributed to the assistant, not the customer whose token relayed it —
		// see entity.CreatedByAgent.
		if _, err := h.entity.CreateComment(r.Context(), entity.CreateCommentRequest{
			ReferenceID:   conversationID,
			ReferenceType: entity.ReferenceTypeConversation,
			Type:          entity.CommentTypeComment,
			Content:       chatResp.Message,
			CreatedBy:     entity.CreatedByAgent,
		}); err != nil {
			slog.ErrorContext(r.Context(), "entity CreateComment failed for chat response", "userID", user.UserID, "conversationID", conversationID, "err", summarizeErr(err))
			mapUpstreamError(w, err, "Failed to save chat response as comment.")
			return
		}
		// convResp.Conversation.State already reflects this conversation's
		// real just-created state (ACTIVE on plain Postgres, OPEN under
		// dual-write -- see createEntityStateActive's own doc comment), so
		// no extra read is needed here the way SendConversationMessage below
		// needs one. Runs before the resolve check: if the agent's very
		// first reply also reports the issue solved, that RESOLVED write
		// must be the one that wins.
		maybeActivateConversation(r.Context(), h.entity, user.UserID, conversationID, convResp.Conversation.State)
	}

	if chatResp.Resolved != nil && *chatResp.Resolved {
		if _, err := h.entity.UpdateConversation(r.Context(), conversationID, entity.UpdateConversationRequest{State: createEntityStateResolved}); err != nil {
			// Best-effort: the main flow already succeeded, so this
			// failure is logged, not returned.
			slog.ErrorContext(r.Context(), "entity UpdateConversation failed to auto-resolve", "userID", user.UserID, "conversationID", conversationID, "err", summarizeErr(err))
		}
	}

	writeJSONValue(w, http.StatusOK, dto.MapChatResponse(chatResp))
}

// SendConversationMessage handles
// POST /projects/{projectId}/conversations/{conversationId}/messages — a
// follow-up message on an existing conversation. Unlike CreateConversation,
// no recommendations call is ever made here — recommendations are only
// attached on a conversation's first message.
func (h *AIChatHandler) SendConversationMessage(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	projectID := r.PathValue("projectId")
	conversationID := r.PathValue("conversationId")
	if !uuidRe.MatchString(projectID) || !uuidRe.MatchString(conversationID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	body, ok := readJSONBody(w, r)
	if !ok {
		return
	}

	var req dto.ChatMessageRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}
	if req.Message == "" {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	accountID, err := h.resolveAccountID(r.Context(), projectID)
	if err != nil {
		slog.ErrorContext(r.Context(), "failed to resolve project account", "userID", user.UserID, "projectID", projectID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to process conversation message.")
		return
	}

	if err := requireConversationInProject(r.Context(), h.entity, projectID, conversationID); err != nil {
		slog.WarnContext(r.Context(), "conversation is not available under the project", "userID", user.UserID, "projectID", projectID, "conversationID", conversationID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to process conversation message.")
		return
	}

	chatResp, err := h.ai.CreateChat(r.Context(), aichatagent.ChatPayload{
		Message:        req.Message,
		AccountID:      accountID,
		ConversationID: conversationID,
		EnvProducts:    req.EnvProducts,
	})
	if err != nil {
		slog.ErrorContext(r.Context(), "aichatagent CreateChat failed", "userID", user.UserID, "conversationID", conversationID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to process conversation message.")
		return
	}

	if _, err := h.entity.CreateComment(r.Context(), entity.CreateCommentRequest{
		ReferenceID:   conversationID,
		ReferenceType: entity.ReferenceTypeConversation,
		Type:          entity.CommentTypeComment,
		Content:       req.Message,
	}); err != nil {
		slog.ErrorContext(r.Context(), "entity CreateComment failed for conversation message", "userID", user.UserID, "conversationID", conversationID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to save user message as comment.")
		return
	}

	// An answer that was only <thinking> reasoning is empty once that is
	// removed (see aichatagent.StripThinkingBlocks), and entity-service rejects a
	// comment with no content — so there is nothing to store and the turn must
	// not fail over it. Same rule as websocket.go's handleMessage.
	if chatResp.Message != "" {
		// Attributed to the assistant, not the customer whose token relayed it —
		// see entity.CreatedByAgent.
		if _, err := h.entity.CreateComment(r.Context(), entity.CreateCommentRequest{
			ReferenceID:   conversationID,
			ReferenceType: entity.ReferenceTypeConversation,
			Type:          entity.CommentTypeComment,
			Content:       chatResp.Message,
			CreatedBy:     entity.CreatedByAgent,
		}); err != nil {
			slog.ErrorContext(r.Context(), "entity CreateComment failed for chat response", "userID", user.UserID, "conversationID", conversationID, "err", summarizeErr(err))
			mapUpstreamError(w, err, "Failed to save chat response as comment.")
			return
		}
		// Unlike CreateConversation, there's no just-created response object
		// carrying this conversation's current state here -- a fresh read is
		// the only way to know it before deciding whether to activate it.
		// Best-effort: a failed read just means a skipped activation attempt
		// on this turn, not a failed one -- the reply has already been saved.
		if conv, err := h.entity.GetConversation(r.Context(), conversationID); err != nil {
			slog.WarnContext(r.Context(), "entity GetConversation failed while checking state for auto-activate", "userID", user.UserID, "conversationID", conversationID, "err", summarizeErr(err))
		} else {
			// Runs before the resolve check below, same ordering reason as
			// CreateConversation's own call site.
			maybeActivateConversation(r.Context(), h.entity, user.UserID, conversationID, conv.State)
		}
	}

	if chatResp.Resolved != nil && *chatResp.Resolved {
		if _, err := h.entity.UpdateConversation(r.Context(), conversationID, entity.UpdateConversationRequest{State: createEntityStateResolved}); err != nil {
			slog.ErrorContext(r.Context(), "entity UpdateConversation failed to auto-resolve", "userID", user.UserID, "conversationID", conversationID, "err", summarizeErr(err))
		}
	}

	writeJSONValue(w, http.StatusOK, dto.MapChatResponse(chatResp))
}

// GetConversation handles GET /conversations/{id}.
func (h *AIChatHandler) GetConversation(w http.ResponseWriter, r *http.Request) {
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

	result, err := h.entity.GetConversation(r.Context(), id)
	if err != nil {
		slog.ErrorContext(r.Context(), "entity GetConversation failed", "userID", user.UserID, "conversationID", id, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to retrieve conversation details.")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.MapConversationDetails(result))
}

// UpdateConversation handles PATCH /conversations/{id}. Status must be one
// of "closed", "abandoned", or "converted" — see dto.ConversationStatusUpdate.
func (h *AIChatHandler) UpdateConversation(w http.ResponseWriter, r *http.Request) {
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

	var req dto.ConversationStatusUpdate
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
		return
	}

	entityReq, ok := dto.BuildEntityConversationStateUpdate(req)
	if !ok {
		writeError(w, http.StatusBadRequest, "Invalid conversation status. Allowed values: closed, abandoned, converted.")
		return
	}

	if _, err := h.entity.UpdateConversation(r.Context(), id, entityReq); err != nil {
		slog.ErrorContext(r.Context(), "entity UpdateConversation failed", "userID", user.UserID, "conversationID", id, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to update conversation.")
		return
	}

	w.WriteHeader(http.StatusOK)
}

// GetConversationSummary handles GET /projects/{id}/conversations/{conversationId}/summary.
func (h *AIChatHandler) GetConversationSummary(w http.ResponseWriter, r *http.Request) {
	user := middleware.UserInfoFromContext(r.Context())
	if user == nil {
		writeError(w, http.StatusUnauthorized, ErrMsgUnauthorized)
		return
	}

	projectID := r.PathValue("id")
	conversationID := r.PathValue("conversationId")
	if !uuidRe.MatchString(projectID) || !uuidRe.MatchString(conversationID) {
		writeError(w, http.StatusBadRequest, ErrMsgInvalidUUID)
		return
	}

	if err := requireConversationInProject(r.Context(), h.entity, projectID, conversationID); err != nil {
		slog.WarnContext(r.Context(), "conversation is not available under the project", "userID", user.UserID, "projectID", projectID, "conversationID", conversationID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to retrieve conversation summary.")
		return
	}

	result, err := h.ai.GetConversationSummary(r.Context(), projectID, conversationID)
	if err != nil {
		slog.ErrorContext(r.Context(), "aichatagent GetConversationSummary failed", "userID", user.UserID, "conversationID", conversationID, "err", summarizeErr(err))
		mapUpstreamError(w, err, "Failed to retrieve conversation summary.")
		return
	}

	writeJSONValue(w, http.StatusOK, dto.MapConversationSummary(result))
}

// maxConversationMessagesLimit caps GetConversationMessages' limit query
// param. Messages are served by entity-service's comment search, which rejects
// anything above dto.MaxEntityCommentSearchLimit, so the two must stay equal:
// a limit that cannot be honoured gets a 400 here instead of a silent
// truncation.
const maxConversationMessagesLimit = dto.MaxEntityCommentSearchLimit

// maxListRequestLimit is the largest limit parseAttachmentPage accepts.
const maxListRequestLimit = 100

// maxAttachmentPageSize is the largest attachment page entity-service serves.
const maxAttachmentPageSize = 50

// parseAttachmentPage parses the limit/offset query parameters of an attachment
// list, defaulting to 20/0. A limit above maxListRequestLimit is a 400. A limit
// above maxAttachmentPageSize is lowered to it: the response reports the limit
// used and the total, so a caller pages for the rest.
func parseAttachmentPage(w http.ResponseWriter, r *http.Request) (limit, offset int, ok bool) {
	limit, offset, ok = parseLimitOffsetMax(w, r, maxListRequestLimit)
	return min(limit, maxAttachmentPageSize), offset, ok
}

// parseLimitOffsetMax parses the limit/offset query parameters, defaulting to
// 20/0. Writes a 400 response and returns ok=false on an invalid value or a
// limit above maxLimit.
func parseLimitOffsetMax(w http.ResponseWriter, r *http.Request, maxLimit int) (limit, offset int, ok bool) {
	limit, offset = 20, 0
	if raw := r.URL.Query().Get("limit"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 1 || v > maxLimit {
			writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
			return 0, 0, false
		}
		limit = v
	}
	if raw := r.URL.Query().Get("offset"); raw != "" {
		v, err := strconv.Atoi(raw)
		if err != nil || v < 0 {
			writeError(w, http.StatusBadRequest, ErrMsgBadRequest)
			return 0, 0, false
		}
		offset = v
	}
	return limit, offset, true
}
