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

package handler

import (
	"net/http"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

// CaseGitIssueRecordHandler serves POST /cases/{caseId}/github-issue-records.
type CaseGitIssueRecordHandler struct {
	svc service.CaseGitIssueRecordService
}

// NewCaseGitIssueRecordHandler constructs the handler.
func NewCaseGitIssueRecordHandler(svc service.CaseGitIssueRecordService) *CaseGitIssueRecordHandler {
	return &CaseGitIssueRecordHandler{svc: svc}
}

// Record handles POST /cases/{caseId}/github-issue-records: 201 for a new
// record, 200 when the issue was recorded already.
func (h *CaseGitIssueRecordHandler) Record(w http.ResponseWriter, r *http.Request) {
	var req domain.RecordCaseGitIssueRequest
	if !decodeRequest(w, r, &req) {
		return
	}
	g, err := h.svc.Record(r.Context(), r.PathValue("caseId"), req)
	if err != nil {
		writeServiceError(w, r, err)
		return
	}
	status := http.StatusOK
	if g.Created {
		status = http.StatusCreated
	}
	writeJSONStatus(w, status, g)
}
