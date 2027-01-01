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

// registerSkillRoutes registers the skill management routes.
func registerSkillRoutes(route routeFunc, skillHandler *handler.SkillHandler) {
	// Skill management: My Skills, the All Skills catalogue, the Skill Manager
	// and the admin's catalogue edits. The floor here only keeps the control
	// away from a caller who could not use it at all (PermWrite for every
	// change); who may add a skill to the catalogue or read everybody's skills
	// is entity-service's decision, made from the forwarded user token.
	route("GET /skills/levels", handler.PermView, skillHandler.GetSkillLevels)
	route("GET /skills/categories", handler.PermView, skillHandler.GetSkillCategories)
	route("POST /skills/search", handler.PermView, skillHandler.SearchSkills)
	route("GET /skills/me", handler.PermView, skillHandler.GetMySkills)
	route("GET /skills/me/history", handler.PermView, skillHandler.GetMySkillHistory)
	route("POST /skills/users/search", handler.PermView, skillHandler.SearchUserSkills)
	route("GET /skills/{id}", handler.PermView, skillHandler.GetSkill)
	route("POST /skills", handler.PermWrite, skillHandler.CreateSkill)
	route("PATCH /skills/{id}", handler.PermWrite, skillHandler.UpdateSkill)
	route("POST /skills/me", handler.PermWrite, skillHandler.AddMySkill)
	route("PUT /skills/me/{skillId}", handler.PermWrite, skillHandler.SetMySkillLevel)
	route("DELETE /skills/me/{skillId}", handler.PermWrite, skillHandler.RemoveMySkill)
}
