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

package server

import (
	"net/http"
)

// registerAttachmentRoutes registers the stored attachment routes: uploads,
// file location, deletion and cleanup.
func registerAttachmentRoutes(mux *http.ServeMux, d routeDeps) {
	var (
		storedAttachmentHandler = d.storedAttachmentHandler
	)

	if storedAttachmentHandler != nil {
		mux.HandleFunc("GET /attachments/limits", storedAttachmentHandler.Limits)
		mux.HandleFunc("POST /attachments/upload", storedAttachmentHandler.InitiateUpload)
		mux.HandleFunc("POST /attachments/upload/{id}/confirm", storedAttachmentHandler.ConfirmUpload)
		mux.HandleFunc("POST /attachments/delete", storedAttachmentHandler.DeleteAttachment)
		mux.HandleFunc("POST /attachments/uploads/cleanup", storedAttachmentHandler.CleanupUploads)
		mux.HandleFunc("POST /attachments/retention/expire", storedAttachmentHandler.ExpireClosedAttachments)
		// The files themselves: this service is the only one that reads or writes
		// Azure Blob Storage. The portal backends forward a browser's bytes here and
		// stream the answer back; the notification service reads an email's images.
		mux.HandleFunc("PUT /attachments/upload/{id}/chunks/{index}", storedAttachmentHandler.PutChunk)
		mux.HandleFunc("GET /attachments/upload/{id}/chunks", storedAttachmentHandler.ListChunks)
		mux.HandleFunc("POST /attachments/{id}/upload-links", storedAttachmentHandler.DirectUploadLinks)
		mux.HandleFunc("GET /attachments/download/{id}/content", storedAttachmentHandler.DownloadAttachment)
		mux.HandleFunc("POST /attachments/{id}/download-links", storedAttachmentHandler.DirectDownloadLink)
		mux.HandleFunc("GET /attachments/inline/{id}/content", storedAttachmentHandler.InlineImageContent)
		mux.HandleFunc("POST /attachments/uploads/cleanup/acknowledge", storedAttachmentHandler.AcknowledgeOrphans)
	}
}
