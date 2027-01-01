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
		mux.HandleFunc("GET /skills/me/capabilities", skillHandler.GetMySkillCapabilities)
		// Categories: a catalogue manager.
		mux.HandleFunc("POST /skills/categories", skillHandler.CreateSkillCategory)
		mux.HandleFunc("PATCH /skills/categories/{id}", skillHandler.UpdateSkillCategory)
		// Skill requests: anyone asks; a request reviewer decides.
		mux.HandleFunc("POST /skills/requests/check", skillHandler.CheckSkillRequest)
		mux.HandleFunc("POST /skills/requests", skillHandler.CreateSkillRequest)
		mux.HandleFunc("GET /skills/requests/mine", skillHandler.ListMySkillRequests)
		mux.HandleFunc("POST /skills/requests/{id}/withdraw", skillHandler.WithdrawSkillRequest)
		mux.HandleFunc("POST /skills/requests/search", skillHandler.SearchSkillRequests)
		mux.HandleFunc("POST /skills/requests/{id}/approve", skillHandler.ApproveSkillRequest)
		mux.HandleFunc("POST /skills/requests/{id}/reject", skillHandler.RejectSkillRequest)
		// Everybody's skills: the directory capability.
		mux.HandleFunc("POST /skills/users/search", skillHandler.SearchUserSkills)
		mux.HandleFunc("POST /skills/directory/search", skillHandler.SearchSkillDirectory)
		mux.HandleFunc("GET /skills/users/{userId}", skillHandler.GetUserSkillProfile)
		mux.HandleFunc("GET /skills/users/{userId}/history", skillHandler.GetUserSkillHistory)
	}
}
