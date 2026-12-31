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

// ActivityType classifies an entry in a case activity feed.
type ActivityType string

const (
	// ActivityTypeComment is a comment or work note on the case.
	ActivityTypeComment ActivityType = "comment"
	// ActivityTypeAttachment is a file attached to the case.
	ActivityTypeAttachment ActivityType = "attachment"
	// ActivityTypeFieldChange is a recorded change to one or more case fields.
	ActivityTypeFieldChange ActivityType = "field_change"
)

// FieldChange describes a single field mutation recorded on a case.
type FieldChange struct {
	Field         string `json:"field"`
	FieldLabel    string `json:"fieldLabel"`
	PreviousValue string `json:"previousValue"`
	NewValue      string `json:"newValue"`
}

// CaseActivity is a single entry in a case activity feed. It is a discriminated
// union on Type: the shared fields are always present, while the type-specific
// fields are populated only for the matching Type (CommentType for comments;
// FileName/ContentType/SizeBytes/DownloadURL for attachments; Changes for field
// changes).
type CaseActivity struct {
	ID                 string       `json:"id"`
	Type               ActivityType `json:"type"`
	Content            string       `json:"content"`
	CreatedOn          time.Time    `json:"createdOn"`
	CreatedByFirstName string       `json:"createdByFirstName"`
	CreatedByLastName  string       `json:"createdByLastName"`
	// CreatedBy is the canonical user reference for the actor behind this
	// activity entry. Its id is always null: the activity feed carries no user
	// id. See UserReference. The actor's full display name is its name field;
	// createdByFirstName/createdByLastName remain as separate fields because a
	// full name cannot be split back into them reliably.
	CreatedBy *UserReference `json:"createdBy"`
	// CommentType is set only for Type == ActivityTypeComment.
	CommentType *CommentType `json:"commentType,omitempty"`
	// FileName, ContentType, SizeBytes, and DownloadURL are set only for
	// Type == ActivityTypeAttachment.
	FileName    string `json:"fileName,omitempty"`
	ContentType string `json:"contentType,omitempty"`
	SizeBytes   int    `json:"sizeBytes,omitempty"`
	DownloadURL string `json:"downloadUrl,omitempty"`
	// Changes is set only for Type == ActivityTypeFieldChange.
	Changes []FieldChange `json:"changes,omitempty"`
}

// SearchCaseActivitiesRequest is the input for listing the activity feed of a case.
// CaseID is populated from the URL path parameter and is not part of the JSON body.
// When IncludeFieldChanges is nil or false, only comment and attachment entries are returned.
// When ExcludeWorkNotes is true, WORK_NOTE-type comments are excluded from both the
// page and Total -- added for callers (the customer portal) that must never show an
// internal note to a customer and must not report a Total higher than what they can
// actually display (see MapSearchCaseActivities' own history in the customer-portal
// backend-v2 for the bug this closes: that BFF already filtered work notes out of the
// array client-side, but forwarded this repository's unfiltered Total unchanged).
// Nil/false preserves the original, unfiltered behavior for every other caller (the
// CSM portal, which must still see work notes and their correct count).
type SearchCaseActivitiesRequest struct {
	CaseID              string     `json:"-"`
	Pagination          Pagination `json:"pagination"`
	IncludeFieldChanges *bool      `json:"includeFieldChanges,omitempty"`
	ExcludeWorkNotes    *bool      `json:"excludeWorkNotes,omitempty"`
}

// SearchCaseActivitiesResponse is the paginated result of a case activity search.
// HasMore is true when additional pages are available beyond the current offset.
type SearchCaseActivitiesResponse struct {
	Activity []CaseActivity `json:"activity"`
	Total    int            `json:"total"`
	Limit    int            `json:"limit"`
	Offset   int            `json:"offset"`
	HasMore  bool           `json:"hasMore"`
}

// SearchIncidentActivitiesRequest is the input for listing the activity feed of an
// incident. IncidentID is populated from the URL path parameter and is not part of the
// JSON body. Shape mirrors SearchCaseActivitiesRequest exactly -- confirmed by the team
// that incidents are served by their own activities endpoint, built on the same
// underlying mechanism as the case one, though the exact response shape has not been
// exercised against a live response.
type SearchIncidentActivitiesRequest struct {
	IncidentID          string     `json:"-"`
	Pagination          Pagination `json:"pagination"`
	IncludeFieldChanges *bool      `json:"includeFieldChanges,omitempty"`
}

// SearchIncidentActivitiesResponse is the paginated result of an incident activity
// search. Shape mirrors SearchCaseActivitiesResponse exactly -- CaseActivity is reused
// as-is since an activity feed entry is not inherently case-specific.
type SearchIncidentActivitiesResponse struct {
	Activity []CaseActivity `json:"activity"`
	Total    int            `json:"total"`
	Limit    int            `json:"limit"`
	Offset   int            `json:"offset"`
	HasMore  bool           `json:"hasMore"`
}
