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
	"context"
	"net/http"
	"testing"
)

const guardKnowledgeBaseName = "Route guard fixture"

// Knowledge-base writes and the manager and history reads are internal. The
// three reads the public knowledge portal makes with its own service
// credential (GET /knowledge-bases, POST /kb-articles/search and
// GET /kb-articles/{id}) are deliberately not listed.
var knowledgeBaseGuardedRoutes = []guardedRoute{
	{method: http.MethodPost, path: "/kb-articles", body: `{}`},
	{method: http.MethodPatch, path: "/kb-articles/00000000-0000-0000-0000-000000000000/state", body: `{}`},
	{method: http.MethodPatch, path: "/kb-articles/00000000-0000-0000-0000-000000000000", body: `{}`},
	{method: http.MethodDelete, path: "/kb-articles/00000000-0000-0000-0000-000000000000"},
	{method: http.MethodGet, path: "/kb-articles/00000000-0000-0000-0000-000000000000/history"},
	{method: http.MethodPost, path: "/kb-manager-users/search", body: `{}`},
	{method: http.MethodPost, path: "/kb-manager-users", body: `{}`},
	{method: http.MethodDelete, path: "/kb-manager-users", body: `{}`},
	{method: http.MethodPost, path: "/kb-manager-groups/search", body: `{}`},
	{method: http.MethodPost, path: "/kb-manager-groups", body: `{}`},
	{method: http.MethodDelete, path: "/kb-manager-groups", body: `{}`},
	{method: http.MethodPost, path: "/knowledge-bases", body: `{"name":"` + guardKnowledgeBaseName + `"}`},
	{method: http.MethodPatch, path: "/knowledge-bases/00000000-0000-0000-0000-000000000000", body: `{}`},
	{method: http.MethodPatch, path: "/knowledge-bases/00000000-0000-0000-0000-000000000000/active", body: `{}`},
}

func TestKnowledgeBaseWriteRoutesAreInternalOnly(t *testing.T) {
	assertRoutesGuarded(t, knowledgeBaseGuardedRoutes)
}

func TestKnowledgeBaseWriteRoutesRefuseACustomer(t *testing.T) {
	h, pool := newGuardHarnessWithDatabase(t)
	seedGuardCustomer(t, pool)
	t.Cleanup(func() {
		if _, err := pool.Exec(context.Background(), `DELETE FROM knowledge_base WHERE title = $1`, guardKnowledgeBaseName); err != nil {
			t.Errorf("remove the knowledge base fixture: %v", err)
		}
	})
	assertRoutesRefuseCustomer(t, h, knowledgeBaseGuardedRoutes)
}
