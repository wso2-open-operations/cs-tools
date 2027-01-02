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

// --- account closure process (ACP) bulk read ---

// SearchACPProjectsRequest is the input for POST /acp/projects/search.
type SearchACPProjectsRequest struct {
	// Limit is the page size: 50 when unset, at most 100.
	Limit int `json:"limit"`
	// AfterID is the nextAfterId of the previous page; empty for the first page.
	AfterID string `json:"afterId"`
}

// SearchACPProjectsResponse is one keyset page of open projects, ordered by id.
type SearchACPProjectsResponse struct {
	Projects []ACPProject `json:"projects"`
	// NextAfterID is the cursor of the next page, nil on the last one.
	NextAfterID *string `json:"nextAfterId"`
}

// ACPProject is an open project with everything the closure process reads about
// it. The project fields have the names and formats of ProjectView.
type ACPProject struct {
	ID               string           `json:"id"`
	Name             string           `json:"name"`
	Key              string           `json:"key"`
	SfID             *string          `json:"sfId"`
	SubscriptionType SubscriptionType `json:"subscriptionType"`
	StartDate        *time.Time       `json:"startDate"`
	EndDate          *time.Time       `json:"endDate"`
	ProjectClosureFields
	// Account is nil when the project has no linked account.
	Account *ACPAccount `json:"account"`
	// Opportunities are the linked opportunities with at least one unpaid
	// invoice, each once.
	Opportunities []ACPOpportunity `json:"opportunities"`
}

// ACPAccount is a project's account, with the names and formats of AccountDetail.
type ACPAccount struct {
	ID                    string     `json:"id"`
	Name                  string     `json:"name"`
	IsPartner             *bool      `json:"isPartner"`
	HasPrimaryPartner     *bool      `json:"hasPrimaryPartner"`
	LifeCycle             *string    `json:"lifeCycle"`
	AccountManager        *PersonRef `json:"accountManager"`
	RenewalAccountManager *PersonRef `json:"renewalAccountManager"`
	TechnicalOwner        *PersonRef `json:"technicalOwner"`
}

// ACPOpportunity is an Opportunity with its unpaid invoices.
type ACPOpportunity struct {
	Opportunity
	// Invoices are the opportunity's invoices that have no paid date.
	Invoices []Invoice `json:"invoices"`
}
