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

// WSO2CloudMAUMaxItems is the most org counts one RecordWSO2CloudMAURequest may carry.
const WSO2CloudMAUMaxItems = 500

// WSO2CloudMAUMaxMonths is the most months GET .../monthly-active-users returns.
const WSO2CloudMAUMaxMonths = 24

// WSO2CloudMAUDefaultMonths is how many months GET .../monthly-active-users returns when none is asked for.
const WSO2CloudMAUDefaultMonths = 12

// RecordWSO2CloudMAURequest is the body of POST /wso2-cloud/monthly-active-users: one month's counts for some
// orgs, as csm-scheduled-tasks' wso2_cloud_mau job read them from Moesif. A job posts a month in batches; each
// batch upserts its rows, and the last one (Final) marks the month as computed, so a month whose run stopped part
// way through is not read as computed (orgs in the batches never sent would read 0 instead of unknown).
type RecordWSO2CloudMAURequest struct {
	// Month is YYYY-MM.
	Month string `json:"month"`
	// ComputedAt is when the counts were read from Moesif.
	ComputedAt time.Time `json:"computedAt"`
	// Items is required: an empty list is a computed month in which no org had activity, a missing or null one is
	// refused.
	Items []WSO2CloudOrgMAUItem `json:"items"`
	// Final is true on the computation's last batch. Until a computation's last batch arrives, a month never
	// computed before stays unknown; a month computed before keeps reading as computed (an org a failed batch left
	// out keeps its earlier count).
	Final bool `json:"final"`
}

// WSO2CloudOrgMAUItem is one org's count as the request carries it. ActiveUsers is a pointer so a missing or null
// count is refused rather than read as 0 (an explicit 0 is valid).
type WSO2CloudOrgMAUItem struct {
	OrgID       string `json:"orgId"`
	ActiveUsers *int   `json:"activeUsers"`
}

// WSO2CloudOrgMAUCount is one org's validated count, as the repository stores it.
type WSO2CloudOrgMAUCount struct {
	OrgID       string
	ActiveUsers int
}

// RecordWSO2CloudMAUResponse says how many org counts a batch wrote: a batch older than the month's latest
// computation writes none.
type RecordWSO2CloudMAUResponse struct {
	Month    string `json:"month"`
	Recorded int    `json:"recorded"`
}

// WSO2CloudOrgMAUMonth is one computed month of an org's MAU. ActiveUsers is 0 for a computed month in which the
// org had no activity.
type WSO2CloudOrgMAUMonth struct {
	// Month is YYYY-MM.
	Month       string    `json:"month"`
	ActiveUsers int       `json:"activeUsers"`
	ComputedAt  time.Time `json:"computedAt"`
}

// WSO2CloudOrgMAUResponse is the body of GET /wso2-cloud/organizations/{orgId}/monthly-active-users: the computed
// months, newest first. Empty when no month has been computed yet.
type WSO2CloudOrgMAUResponse struct {
	OrgID  string                 `json:"orgId"`
	Months []WSO2CloudOrgMAUMonth `json:"months"`
}
