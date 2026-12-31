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
		mux.HandleFunc("POST /attachments/upload", storedAttachmentHandler.InitiateUpload)
		mux.HandleFunc("POST /attachments/upload/{id}/confirm", storedAttachmentHandler.ConfirmUpload)
		mux.HandleFunc("POST /attachments/delete", storedAttachmentHandler.DeleteAttachment)
		mux.HandleFunc("POST /attachments/uploads/cleanup", storedAttachmentHandler.CleanupUploads)
		// The portal backends hold the files: they ask which key to use and read.
		mux.HandleFunc("POST /attachments/upload/{id}/authorize", storedAttachmentHandler.AuthorizeUpload)
		mux.HandleFunc("POST /attachments/locate", storedAttachmentHandler.LocateAttachment)
		mux.HandleFunc("GET /attachments/inline/{id}/location", storedAttachmentHandler.InlineImageLocation)
		mux.HandleFunc("POST /attachments/inline/{id}/relocated", storedAttachmentHandler.InlineImageRelocated)
		mux.HandleFunc("POST /attachments/uploads/cleanup/acknowledge", storedAttachmentHandler.AcknowledgeOrphans)
	}
}
