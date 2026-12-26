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
	"context"
	"log/slog"
	"net/http"
)

// wso2CloudAlertNotRecorded is the alert key on the log line written when a
// change was made in WSO2 Cloud but its approval could not be recorded in
// entity-service. Log alerts and searches match on this value: do not rename it.
const wso2CloudAlertNotRecorded = "wso2_cloud_approval_not_recorded"

// wso2CloudNotRecordedMessage tells the approver what happened and what to do.
// The claim lapses after 5 minutes; until then nobody can approve it again.
const wso2CloudNotRecordedMessage = "The change was made in WSO2 Cloud, but its approval could not be saved. " +
	"In 5 minutes, approve the request again; repeating it is safe."

// wso2CloudOutcomeUnknownMessage answers an approval whose change WSO2 Cloud may
// have made without a clear answer (wso2cloud.ErrOutcomeUnknown). The claim is kept.
const wso2CloudOutcomeUnknownMessage = "WSO2 Cloud may have made the change, but its answer was lost. " +
	"In 5 minutes, approve the request again; repeating it is safe."

// alertApprovalNotRecorded logs, at ERROR and under a fixed alert key, an
// approval whose change was (or may have been) applied in WSO2 Cloud but not
// recorded: entity-service could not record it even after retries, or WSO2
// Cloud's answer to the change was lost. The request still reads pending, so a person must approve it again
// once its claim lapses; that is safe (a plan change is not repeated, the billing
// account is reused, an AI credit override is replaced). Ids only: never a
// name, handle or email.
func alertApprovalNotRecorded(ctx context.Context, callerID string, req storedWso2CloudRequest, err error) {
	region := ""
	if req.Region != nil {
		region = *req.Region
	}
	slog.ErrorContext(ctx, "wso2 cloud: change applied but the approval was not recorded",
		"alert", wso2CloudAlertNotRecorded,
		"fix", "approve the request again after its 5-minute claim lapses",
		"userID", callerID,
		"requestId", req.ID,
		"requestNumber", req.Number,
		"type", req.Type,
		"targetId", req.TargetID,
		"region", region,
		"err", err)
}

// writeApprovalNotRecorded answers an approval whose change was applied but
// not recorded. When entity-service could not be reached (a 5xx or no answer)
// the approver is told to approve again later (503); a refusal keeps
// entity-service's reason, as before.
func (h *Wso2CloudRequestHandler) writeApprovalNotRecorded(w http.ResponseWriter, err error) {
	if retryableUpstream(err) {
		writeError(w, http.StatusServiceUnavailable, wso2CloudNotRecordedMessage)
		return
	}
	h.writeUpstreamError(w, err, "Failed to record the decision.")
}
