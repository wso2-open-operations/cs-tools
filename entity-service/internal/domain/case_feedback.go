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

package domain

// --- case feedback ---

// SubmitCaseFeedbackRequest is the request body for POST /cases/{id}/feedback.
type SubmitCaseFeedbackRequest struct {
	EmojiID           string   `json:"emojiId"`
	ChipIDs           []string `json:"chipIds,omitempty"`
	AdditionalComment *string  `json:"additionalComment,omitempty"`
}

// CaseFeedbackResult is the feedback record created by a submission.
type CaseFeedbackResult struct {
	ID           string `json:"id"`
	AssessmentID string `json:"assessmentId"`
	CaseID       string `json:"caseId"`
	CreatedBy    string `json:"createdBy"`
	CreatedOn    string `json:"createdOn"`
}

// SubmitCaseFeedbackResponse is the response for POST /cases/{id}/feedback.
type SubmitCaseFeedbackResponse struct {
	Message  string             `json:"message"`
	Feedback CaseFeedbackResult `json:"feedback"`
}

// CaseFeedbackEmojiRef is the emoji reference embedded in GET /cases/{id}/feedback.
type CaseFeedbackEmojiRef struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	SelectedImage string `json:"selectedImage"`
}

// CaseFeedback is the response for GET /cases/{id}/feedback.
type CaseEmojiFeedback struct {
	ID                string               `json:"id"`
	Emoji             CaseFeedbackEmojiRef `json:"emoji"`
	ChipIDs           []string             `json:"chips"`
	AssessmentID      string               `json:"assessmentId"`
	CreatedBy         string               `json:"createdBy"`
	CreatedOn         string               `json:"createdOn"`
	AdditionalComment *string              `json:"additionalComment"`
}
