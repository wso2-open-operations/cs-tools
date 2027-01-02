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

// registerKnowledgeBaseRoutes registers the knowledge base article, manager and
// knowledge base routes.
func registerKnowledgeBaseRoutes(mux *http.ServeMux, d routeDeps) {
	var (
		accessSvc             = d.accessSvc
		kbArticleHandler      = d.kbArticleHandler
		kbManagerUserHandler  = d.kbManagerUserHandler
		kbManagerGroupHandler = d.kbManagerGroupHandler
		knowledgeBaseHandler  = d.knowledgeBaseHandler
	)

	// KB routes are only registered when db != nil (see the KB handler
	// construction above) -- matches the eventPublishFailureHandler
	// pattern below: referencing a method on a nil handler here would
	// panic at server startup, before any request ever arrives.
	//
	// Writes, and the manager and history reads, belong to the internal portal
	// backend. The knowledge-base list, article search and article by id are
	// shared with the knowledge portal's backend.
	if kbArticleHandler != nil {
		mux.HandleFunc("POST /kb-articles", internalOnly(accessSvc, kbArticleHandler.CreateKBArticle))
		mux.HandleFunc("GET /kb-articles/{id}", kbArticleHandler.GetKBArticle)
		mux.HandleFunc("POST /kb-articles/search", kbArticleHandler.SearchKBArticles)
		mux.HandleFunc("PATCH /kb-articles/{id}/state", internalOnly(accessSvc, kbArticleHandler.PatchKBArticleState))
		mux.HandleFunc("POST /kb-manager-users/search", internalOnly(accessSvc, kbManagerUserHandler.SearchKBManagerUsers))
		mux.HandleFunc("POST /kb-manager-users", internalOnly(accessSvc, kbManagerUserHandler.CreateKBManagerUser))
		mux.HandleFunc("DELETE /kb-manager-users", internalOnly(accessSvc, kbManagerUserHandler.DeleteKBManagerUser))
		mux.HandleFunc("POST /kb-manager-groups/search", internalOnly(accessSvc, kbManagerGroupHandler.SearchKBManagerGroups))
		mux.HandleFunc("POST /kb-manager-groups", internalOnly(accessSvc, kbManagerGroupHandler.CreateKBManagerGroup))
		mux.HandleFunc("DELETE /kb-manager-groups", internalOnly(accessSvc, kbManagerGroupHandler.DeleteKBManagerGroup))
		mux.HandleFunc("PATCH /kb-articles/{id}", internalOnly(accessSvc, kbArticleHandler.PatchKBArticleContent))
		mux.HandleFunc("GET /knowledge-bases", knowledgeBaseHandler.ListKnowledgeBases)
		mux.HandleFunc("POST /knowledge-bases", internalOnly(accessSvc, knowledgeBaseHandler.CreateKnowledgeBase))
		mux.HandleFunc("PATCH /knowledge-bases/{id}", internalOnly(accessSvc, knowledgeBaseHandler.UpdateKnowledgeBaseName))
		mux.HandleFunc("PATCH /knowledge-bases/{id}/active", internalOnly(accessSvc, knowledgeBaseHandler.SetKnowledgeBaseActive))
		mux.HandleFunc("DELETE /kb-articles/{id}", internalOnly(accessSvc, kbArticleHandler.DeleteKBArticle))
		mux.HandleFunc("GET /kb-articles/{id}/history", internalOnly(accessSvc, kbArticleHandler.ListKBArticleHistory))
	}
}
