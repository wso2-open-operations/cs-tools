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

// registerCommentRoutes registers the comment and conversation routes.
func registerCommentRoutes(mux *http.ServeMux, d routeDeps) {
	var (
		accessSvc           = d.accessSvc
		conversationHandler = d.conversationHandler
		commentHandler      = d.commentHandler
	)

	// CreateComment/SearchComments stay open to any validated caller --
	// customer-portal-backend calls both so customers can post and read
	// comments on their own cases (SearchComments' own row-level security,
	// migrations 0147/0175/0191, is what scopes a customer to comments they
	// may see). GetComment/UpdateComment/DeleteComment/GetCommentEditHistory
	// are internalOnly: unlike create/search, no customer-facing caller uses
	// any of the four (confirmed: customer-portal-backend's own entity
	// client only ever calls CreateComment/SearchComments), and -- now that
	// none of the four performs its own author/role check any more, that
	// decision having moved entirely to csm-portal-backend (see
	// comment_service.go's own doc comments) -- leaving them open would let
	// any caller with a merely-valid token edit, delete, or read any
	// comment/its history directly, bypassing csm-portal-backend's checks
	// entirely. This does not reintroduce any per-comment author/role check
	// here; it only restricts WHO may reach these four routes at all, back to
	// the same "internal caller" boundary nearly every other mutating route
	// in this file already uses.
	mux.HandleFunc("POST /comments", commentHandler.CreateComment)
	mux.HandleFunc("POST /comments/search", commentHandler.SearchComments)
	mux.HandleFunc("GET /comments/{id}", internalOnly(accessSvc, commentHandler.GetComment))
	mux.HandleFunc("PATCH /comments/{id}", internalOnly(accessSvc, commentHandler.UpdateComment))
	mux.HandleFunc("DELETE /comments/{id}", internalOnly(accessSvc, commentHandler.DeleteComment))
	mux.HandleFunc("GET /comments/{id}/history", internalOnly(accessSvc, commentHandler.GetCommentEditHistory))

	mux.HandleFunc("POST /conversations/search", conversationHandler.SearchConversations)
	mux.HandleFunc("GET /conversations/{id}", conversationHandler.GetConversation)
	mux.HandleFunc("POST /conversations", conversationHandler.CreateConversation)
	mux.HandleFunc("PATCH /conversations/{id}", conversationHandler.UpdateConversation)
}
