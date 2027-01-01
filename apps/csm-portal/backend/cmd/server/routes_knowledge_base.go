// Copyright (c) 2027 WSO2 LLC. (https://www.wso2.com).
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

package main

import (
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/handler"
)

// registerKnowledgeBaseRoutes registers the knowledge base article and knowledge
// base admin routes.
func registerKnowledgeBaseRoutes(
	route routeFunc,
	kbArticleHandler *handler.KBArticleHandler,
	kbAdminHandler *handler.KBAdminHandler,
) {
	route("POST /kb-articles", handler.PermWrite, kbArticleHandler.CreateKBArticle)
	route("GET /kb-articles/{id}", handler.PermView, kbArticleHandler.GetKBArticle)
	route("POST /kb-articles/search", handler.PermView, kbArticleHandler.SearchKBArticles)
	route("PATCH /kb-articles/{id}/state", handler.PermWrite, kbArticleHandler.PatchKBArticleState)
	route("PATCH /kb-articles/{id}", handler.PermWrite, kbArticleHandler.PatchKBArticleContent)
	route("GET /knowledge-bases", handler.PermView, kbArticleHandler.ListKnowledgeBases)
	route("POST /knowledge-bases", handler.PermAdmin, kbAdminHandler.CreateKnowledgeBase)
	route("PATCH /knowledge-bases/{id}", handler.PermAdmin, kbAdminHandler.UpdateKnowledgeBaseName)
	route("PATCH /knowledge-bases/{id}/active", handler.PermAdmin, kbAdminHandler.SetKnowledgeBaseActive)
	route("POST /kb-manager-users/search", handler.PermAdmin, kbAdminHandler.SearchKBManagerUsers)
	route("POST /kb-manager-users", handler.PermAdmin, kbAdminHandler.CreateKBManagerUser)
	route("DELETE /kb-manager-users", handler.PermAdmin, kbAdminHandler.DeleteKBManagerUser)
	route("POST /kb-manager-groups/search", handler.PermAdmin, kbAdminHandler.SearchKBManagerGroups)
	route("POST /kb-manager-groups", handler.PermAdmin, kbAdminHandler.CreateKBManagerGroup)
	route("DELETE /kb-manager-groups", handler.PermAdmin, kbAdminHandler.DeleteKBManagerGroup)
	route("GET /kb-managers/my-knowledge-bases", handler.PermView, kbArticleHandler.ListMyManagedKnowledgeBases)
	route("DELETE /kb-articles/{id}", handler.PermWrite, kbArticleHandler.DeleteKBArticle)
	route("GET /kb-articles/{id}/history", handler.PermView, kbArticleHandler.ListKBArticleHistory)
}
