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

package handler

import (
	"errors"
	"io"
	"log"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

// ProductDiscussionAssetHandler streams GitHub assets shown in a product discussion.
type ProductDiscussionAssetHandler struct {
	svc service.ProductDiscussionAssetService
}

// NewProductDiscussionAssetHandler constructs a ProductDiscussionAssetHandler.
func NewProductDiscussionAssetHandler(svc service.ProductDiscussionAssetService) *ProductDiscussionAssetHandler {
	return &ProductDiscussionAssetHandler{svc: svc}
}

// assetFilenameReplacer drops what could break out of a Content-Disposition value.
var assetFilenameReplacer = strings.NewReplacer("\r", "", "\n", "", "\"", "", "/", "", "\\", "")

// GetGitHubAsset handles GET /product-work-items/{id}/github-assets?url=...
// The url parameter and the asset's signed URLs are never logged.
func (h *ProductDiscussionAssetHandler) GetGitHubAsset(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	asset, err := h.svc.GetGitHubAsset(r.Context(), id, r.URL.Query().Get("url"))
	if err != nil {
		if errors.Is(err, service.ErrGitHubAssetTooLarge) {
			log.Printf("GitHub asset refused: id=%s status=%d", sanitizeLog(id), http.StatusRequestEntityTooLarge) // #nosec G706 -- id sanitized
			apierror.WriteJSON(w, http.StatusRequestEntityTooLarge, "asset is too large to display")
			return
		}
		writeProductDiscussionError(w, r, err)
		return
	}
	defer asset.Body.Close()

	h2 := w.Header()
	ct := asset.ContentType
	if ct == "" {
		ct = "application/octet-stream"
	}
	h2.Set("Content-Type", ct)
	if asset.Size >= 0 {
		h2.Set("Content-Length", strconv.FormatInt(asset.Size, 10))
	}
	// Always an attachment, never rendered as a document (an SVG could carry script); the
	// filename is added only when it survives encoding.
	h2.Set("Content-Disposition", "attachment")
	if name := assetFilenameReplacer.Replace(asset.Filename); name != "" {
		if cd := mime.FormatMediaType("attachment", map[string]string{"filename": name}); cd != "" {
			h2.Set("Content-Disposition", cd)
		}
	}
	h2.Set("Content-Security-Policy", "sandbox")
	h2.Set("X-Content-Type-Options", "nosniff")
	h2.Set("Cache-Control", "private, no-store")
	w.WriteHeader(http.StatusOK)
	if _, err := io.Copy(w, io.LimitReader(asset.Body, service.MaxGitHubAssetBytes)); err != nil {
		log.Printf("GitHub asset stream failed: id=%s status=%d", sanitizeLog(id), http.StatusOK) // #nosec G706 -- id sanitized
		return
	}
	// An asset sent without a length can run past the cap after the 200 went out: abort
	// the connection so the client sees a failed transfer, not a complete-looking file.
	if n, _ := io.ReadFull(asset.Body, make([]byte, 1)); n > 0 {
		log.Printf("GitHub asset truncated at the size cap, connection aborted: id=%s", sanitizeLog(id)) // #nosec G706 -- id sanitized
		panic(http.ErrAbortHandler)
	}
}
