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

// AttachmentStatus is the lifecycle state of an attachment row as it is listed
// by POST /attachments/search. Only complete rows are listed.
type AttachmentStatus string

const (
	// AttachmentStatusComplete marks a row whose file is confirmed present in
	// Azure Blob Storage (or was migrated there).
	AttachmentStatusComplete AttachmentStatus = "complete"
	// AttachmentStatusDeleted marks a row a person deleted. It is listed only
	// when the CSM portal backend asks for deleted rows (see
	// SearchAttachmentsRequest.DeletedOnly); it has no file and no link.
	AttachmentStatusDeleted AttachmentStatus = "deleted"
	// AttachmentStatusExpired marks a row whose file was removed because its work
	// item stayed closed past the retention period. Listed like a deleted one, and
	// told apart from it so a client can say why the file is gone.
	AttachmentStatusExpired AttachmentStatus = "expired"
)

// Attachment represents a file attachment linked to a reference entity.
type Attachment struct {
	ID            string        `json:"id"`
	ReferenceID   string        `json:"referenceId"`
	ReferenceType ReferenceType `json:"referenceType"`
	Name          string        `json:"name"`
	Type          string        `json:"type"`
	SizeBytes     int           `json:"sizeBytes"`
	Description   *string       `json:"description"`
	// CreatedBy is the canonical user reference for whoever uploaded the
	// attachment. Its id is populated when the backing data source resolved the
	// uploader to a real user record, and null otherwise. See UserReference.
	CreatedBy   *UserReference `json:"createdBy"`
	CreatedOn   time.Time      `json:"createdOn"`
	DownloadURL *string        `json:"downloadUrl"`
	PreviewURL  *string        `json:"previewUrl"`
	// StorageKey identifies the file's location in Azure Blob Storage. Nil for a
	// row that has no file of its own recorded.
	StorageKey *string `json:"storageKey,omitempty"`
	// Status is the lifecycle state -- see AttachmentStatus.
	Status AttachmentStatus `json:"status,omitempty"`
	// DeletedOn and DeletedBy say when and by whom a deleted attachment was
	// deleted. Set only on a row whose Status is AttachmentStatusDeleted.
	DeletedOn *time.Time     `json:"deletedOn,omitempty"`
	DeletedBy *UserReference `json:"deletedBy,omitempty"`
}

// ReferenceType identifies the entity type an attachment is associated with.
type ReferenceType string

const (
	ReferenceTypeCase          ReferenceType = "case"
	ReferenceTypeConversation  ReferenceType = "conversation"
	ReferenceTypeChangeRequest ReferenceType = "change_request"
	ReferenceTypeDeployment    ReferenceType = "deployment"
	ReferenceTypeIncident      ReferenceType = "incident"
)

// SearchAttachmentsRequest is the input for POST /attachments/search.
type SearchAttachmentsRequest struct {
	ReferenceID   string        `json:"referenceId"`
	ReferenceType ReferenceType `json:"referenceType"`
	Pagination    Pagination    `json:"pagination"`
	// DeletedOnly lists the deleted attachments of the reference INSTEAD of the
	// available ones (total and paging are of the deleted rows), most recently
	// deleted first. Honoured only from the CSM portal backend (CSM_PORTAL_BACKEND_CLIENT_ID),
	// which sets it for a portal admin; from any other caller it is ignored.
	// Not read for "deployment".
	DeletedOnly bool `json:"deletedOnly,omitempty"`
}

// SearchAttachmentsResponse is the paginated result of an attachment search.
// HasMore is true when additional pages are available beyond the current offset.
type SearchAttachmentsResponse struct {
	Attachments []Attachment `json:"attachments"`
	Total       int          `json:"total"`
	Limit       int          `json:"limit"`
	Offset      int          `json:"offset"`
	HasMore     bool         `json:"hasMore"`
}
