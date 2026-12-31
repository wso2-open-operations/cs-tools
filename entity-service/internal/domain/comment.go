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

package domain

import "time"

// CommentType classifies the type of a case comment.
type CommentType string

const (
	CommentTypeWorkNote CommentType = "work_note"
	CommentTypeComment  CommentType = "comment"
	CommentTypeActivity CommentType = "activity"
)

// CaseComment represents a comment on a support case.
// InlineAttachment is an image embedded in a comment body. IDs are converted
// from ServiceNow sysids to UUIDs like every other inbound identifier.
type InlineAttachment struct {
	ID          string `json:"id"`
	FileName    string `json:"fileName"`
	ContentType string `json:"contentType"`
	DownloadURL string `json:"downloadUrl"`
	// CreatedOn is nil when the upstream supplied no parseable timestamp — never
	// a zero time, which would serialise as a real-looking year-one date.
	CreatedOn *time.Time `json:"createdOn,omitempty"`
	CreatedBy string     `json:"createdBy"`
}

type CaseComment struct {
	ID      string      `json:"id"`
	CaseID  string      `json:"caseId"`
	Type    CommentType `json:"type"`
	Content string      `json:"content"`
	// CreatedBy is the canonical user reference for the comment author. Its id
	// is populated when the backing data source resolved the author to a real
	// user record, and null otherwise — a comment can be written by an
	// automation or integration account that is not a user. See UserReference.
	CreatedBy *UserReference `json:"createdBy"`
	CreatedOn time.Time      `json:"createdOn"`
	// HasInlineAttachments / InlineAttachments describe images embedded in the
	// comment body. The upstream sends both; they were previously not decoded
	// here at all. InlineAttachments is nil (not empty) when there are none.
	HasInlineAttachments bool               `json:"hasInlineAttachments"`
	InlineAttachments    []InlineAttachment `json:"inlineAttachments,omitempty"`
}

// CreateCaseCommentRequest is the input for creating a new case comment.
// CaseID is populated from the URL path parameter and is not part of the JSON body.
type CreateCaseCommentRequest struct {
	CaseID    string      `json:"-"`
	CreatedBy string      `json:"-"`
	Type      CommentType `json:"type"`
	Content   string      `json:"content"`
	// ActorEmail is set only by an M2M caller that has no x-user-id-token to
	// resolve an acting user from (e.g. UMT via csm-integration-service).
	// The handler checks the caller's own x-jwt-assertion client id against
	// the trusted M2M client set (config.Config.M2MClientIDs) before
	// honoring it -- an arbitrary caller-supplied value is never trusted
	// as-is, since that would let any caller claim to be any user. Mutually
	// exclusive with a real x-user-id-token on the same request.
	ActorEmail *string `json:"actorEmail,omitempty"`
	// AsSystem stores the author as "system". Used only by the CSM portal for
	// announcement updates: ignored for other callers and non-announcements.
	AsSystem bool `json:"asSystem,omitempty"`
}

// CreateCaseCommentResponse is the response for creating a new case comment.
type CreateCaseCommentResponse struct {
	Message string            `json:"message"`
	Comment CaseCommentDetail `json:"comment"`
}

// CaseCommentDetail holds the core fields returned after creating a comment.
type CaseCommentDetail struct {
	ID        string    `json:"id"`
	CreatedOn time.Time `json:"createdOn"`
	CreatedBy string    `json:"createdBy"`
}

// CreateCommentRequest is the input for creating a comment on any supported reference
// entity (case, conversation, change_request, deployment, incident).
type CreateCommentRequest struct {
	ReferenceID   string        `json:"referenceId"`
	ReferenceType ReferenceType `json:"referenceType"`
	Type          CommentType   `json:"type"`
	Content       string        `json:"content"`
	// CreatedBy optionally overrides the comment's author, which ServiceNow
	// otherwise derives from the caller's own x-user-id-token. Its only current
	// use is letting an AI-assistant reply be attributed to the assistant
	// rather than to the customer whose token relayed it — pass "agent" for
	// that, matching the digiops-cs entity-service contract
	// (CommentCreatePayload.createdBy) the Ballerina customer-portal backend
	// already uses. Omitted from the upstream payload when empty, so ordinary
	// callers keep the caller-attributed default.
	CreatedBy string `json:"createdBy,omitempty"`
}

// CreateCommentResponse is the response for POST /comments.
type CreateCommentResponse struct {
	Message string            `json:"message"`
	Comment CaseCommentDetail `json:"comment"`
}

// SearchCaseCommentsRequest is the input for listing comments on a case.
// CaseID is populated from the URL path parameter and is not part of the JSON body.
type SearchCaseCommentsRequest struct {
	CaseID     string          `json:"-"`
	Filters    *CommentFilters `json:"filters"`
	Pagination Pagination      `json:"pagination"`
	// ExcludeWorkNotes leaves WORK_NOTE comments out of both the rows and the
	// total. The service sets it for a customer-side caller; it is not part of
	// the request body.
	ExcludeWorkNotes bool `json:"-"`
}

// CommentFilters holds optional filter criteria for searching case comments.
type CommentFilters struct {
	Type *CommentType `json:"type"`
}

// SearchCaseCommentsResponse is the paginated result of a case comment search.
// HasMore is true when additional pages are available beyond the current offset.
type SearchCaseCommentsResponse struct {
	Comments []CaseComment `json:"comments"`
	Total    int           `json:"total"`
	Limit    int           `json:"limit"`
	Offset   int           `json:"offset"`
	HasMore  bool          `json:"hasMore"`
}

// Comment is a generic comment associated with any reference entity type
// (case, conversation, change_request, etc.).
type Comment struct {
	ID          string      `json:"id"`
	ReferenceID string      `json:"referenceId"`
	Content     string      `json:"content"`
	Type        CommentType `json:"type"`
	CreatedOn   time.Time   `json:"createdOn"`
	// CreatedBy is the canonical user reference for the comment author. Its id
	// is populated when the backing data source resolved the author to a real
	// user record, and null otherwise. See UserReference.
	CreatedBy *UserReference `json:"createdBy"`
	// LastEditedOn is set once the comment has been edited at least once via
	// PATCH /comments/{id} (Postgres data source only -- see
	// repository.CommentRow.LastEditedAt).
	LastEditedOn *time.Time `json:"lastEditedOn,omitempty"`
	// IsDeleted reflects the comment's soft-delete state. Content is only
	// ever the caller-visible representation of a deleted comment (see
	// commentService's own visibility rule doc comment): the literal string
	// "[deleted]" for a non-admin internal caller, the real content for an
	// admin, and never returned at all to a customer caller (the row itself
	// is omitted from that caller's results).
	IsDeleted bool `json:"isDeleted,omitempty"`
	// HasInlineAttachments / InlineAttachments describe images embedded in the
	// comment body, the same shape as CaseComment's own fields above --
	// previously decoded only for the case-nested comment search
	// (SearchCaseComments), not this generic one, which silently dropped the
	// data ServiceNow already sends. InlineAttachments is nil (not empty)
	// when there are none.
	HasInlineAttachments bool               `json:"hasInlineAttachments,omitempty"`
	InlineAttachments    []InlineAttachment `json:"inlineAttachments,omitempty"`
}

// UpdateCommentRequest is the input for PATCH /comments/{id}. ID is populated
// from the URL path parameter and is not part of the JSON body.
type UpdateCommentRequest struct {
	ID      string `json:"-"`
	Content string `json:"content"`
}

// UpdateCommentResponse is the response for PATCH /comments/{id}.
type UpdateCommentResponse struct {
	Message string  `json:"message"`
	Comment Comment `json:"comment"`
}

// CommentEditHistoryEntry is one prior version of a comment's body, newest
// first, returned by GET /comments/{id}/history.
type CommentEditHistoryEntry struct {
	Body     string    `json:"body"`
	EditedBy string    `json:"editedBy"`
	EditedOn time.Time `json:"editedOn"`
}

// GetCommentEditHistoryResponse is the response for GET /comments/{id}/history.
type GetCommentEditHistoryResponse struct {
	History []CommentEditHistoryEntry `json:"history"`
}

// SearchCommentsRequest is the input for POST /comments/search.
type SearchCommentsRequest struct {
	ReferenceID   string          `json:"referenceId"`
	ReferenceType ReferenceType   `json:"referenceType"`
	Pagination    Pagination      `json:"pagination"`
	Filters       *CommentFilters `json:"filters,omitempty"`
}

// SearchCommentsResponse is the paginated result of a generic comment search.
type SearchCommentsResponse struct {
	Comments []Comment `json:"comments"`
	Total    int       `json:"total"`
	Limit    int       `json:"limit"`
	Offset   int       `json:"offset"`
	HasMore  bool      `json:"hasMore"`
}
