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

import "time"

// OnboardingStepName is the onboarding_step.step enum: one row per membership
// per step, the latest outcome of that step.
type OnboardingStepName string

const (
	OnboardingStepIdentity     OnboardingStepName = "IDENTITY"
	OnboardingStepDatabase     OnboardingStepName = "DATABASE"
	OnboardingStepEmail        OnboardingStepName = "EMAIL"
	OnboardingStepRegistration OnboardingStepName = "REGISTRATION"
	// OnboardingStepWelcomeEmail is the Welcome email csm-notification-service
	// sends after registration.
	OnboardingStepWelcomeEmail OnboardingStepName = "WELCOME_EMAIL"
)

// OnboardingStepStatus is the onboarding_step.status enum.
type OnboardingStepStatus string

const (
	OnboardingStepSucceeded OnboardingStepStatus = "SUCCEEDED"
	OnboardingStepFailed    OnboardingStepStatus = "FAILED"
	OnboardingStepSkipped   OnboardingStepStatus = "SKIPPED"
)

// OnboardingStep is one row of onboarding_step — see migration
// 0116_onboarding_step_table for the column semantics.
type OnboardingStep struct {
	ID               string               `json:"id"`
	MembershipSfID   string               `json:"membershipSfId"`
	ContactSfID      *string              `json:"contactSfId"`
	Email            string               `json:"email"`
	ProjectID        *string              `json:"projectId"`
	ProjectContactID *string              `json:"projectContactId"`
	Step             OnboardingStepName   `json:"step"`
	Status           OnboardingStepStatus `json:"status"`
	AttemptCount     int                  `json:"attemptCount"`
	LastError        *string              `json:"lastError"`
	EventType        string               `json:"eventType"`
	EventModifiedOn  time.Time            `json:"eventModifiedOn"`
	CreatedOn        time.Time            `json:"createdOn"`
	UpdatedOn        time.Time            `json:"updatedOn"`
	RetryCount       int                  `json:"-"` // the delayed-retry job's re-runs only (its cap)
}

// UpsertOnboardingStepRequest is the body of
// PUT /onboarding-steps/{membershipSfId}/{step}. The membership id and the
// step come from the path (json:"-"). Repeating the call for the same
// membership + step updates the row and increments attemptCount.
type UpsertOnboardingStepRequest struct {
	MembershipSfID   string               `json:"-"`
	Step             OnboardingStepName   `json:"-"`
	Status           OnboardingStepStatus `json:"status"`
	LastError        *string              `json:"lastError"`
	EventType        string               `json:"eventType"`
	EventModifiedOn  time.Time            `json:"eventModifiedOn"`
	Email            string               `json:"email"`
	ContactSfID      *string              `json:"contactSfId"`
	ProjectID        *string              `json:"projectId"`
	ProjectContactID *string              `json:"projectContactId"`
	// UpdatedBy is set by the service, not the caller.
	UpdatedBy string `json:"-"`
}

// OnboardingStepFilters narrows POST /onboarding-steps/search.
type OnboardingStepFilters struct {
	ProjectID       *string                `json:"projectId"`
	MembershipSfIDs []string               `json:"membershipSfIds"`
	Statuses        []OnboardingStepStatus `json:"statuses"`
}

// SearchOnboardingStepsRequest is the body of POST /onboarding-steps/search.
type SearchOnboardingStepsRequest struct {
	Filters    OnboardingStepFilters `json:"filters"`
	Pagination Pagination            `json:"pagination"`
}

// SearchOnboardingStepsResponse is the paginated result of a step search.
type SearchOnboardingStepsResponse struct {
	Steps  []OnboardingStep `json:"steps"`
	Total  int              `json:"total"`
	Limit  int              `json:"limit"`
	Offset int              `json:"offset"`
}

// GetOnboardingStepsResponse is the body of GET /onboarding-steps/{membershipSfId}.
type GetOnboardingStepsResponse struct {
	Steps []OnboardingStep `json:"steps"`
}
