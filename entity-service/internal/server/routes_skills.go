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

// registerSkillRoutes registers the skill catalogue, profile and
// directory routes.
func registerSkillRoutes(mux *http.ServeMux, d routeDeps) {
	var (
		skillHandler = d.skillHandler
	)

	if skillHandler != nil {
		// The catalogue: any internal caller reads it, a CSM admin edits it.
		mux.HandleFunc("GET /skills/levels", skillHandler.GetSkillLevels)
		mux.HandleFunc("GET /skills/categories", skillHandler.GetSkillCategories)
		mux.HandleFunc("POST /skills/search", skillHandler.SearchSkills)
		mux.HandleFunc("GET /skills/{id}", skillHandler.GetSkill)
		mux.HandleFunc("POST /skills", skillHandler.CreateSkill)
		mux.HandleFunc("PATCH /skills/{id}", skillHandler.UpdateSkill)
		// The caller's own profile. No person's id anywhere: it is the token's user.
		mux.HandleFunc("GET /skills/me", skillHandler.GetMySkills)
		mux.HandleFunc("POST /skills/me", skillHandler.AddMySkill)
		mux.HandleFunc("GET /skills/me/history", skillHandler.GetMySkillHistory)
		mux.HandleFunc("PUT /skills/me/{skillId}", skillHandler.SetMySkillLevel)
		mux.HandleFunc("DELETE /skills/me/{skillId}", skillHandler.RemoveMySkill)
		// Everybody's skills: a CSM admin or a CRE or SRE team lead.
		mux.HandleFunc("POST /skills/users/search", skillHandler.SearchUserSkills)
	}
}
