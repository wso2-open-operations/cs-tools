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

// Product-lead dashboard: the read-only figures GET /product-work-items/lead-dashboard,
// .../timeseries and .../items answer with, and the rows its daily snapshot keeps. Every
// array is serialised as [] when empty, never null; a priority is a string or null
// (untracked).

// ProductLeadClockBudget is the budget and calendar of one clock of a priority tier.
type ProductLeadClockBudget struct {
	BudgetSeconds int64  `json:"budgetSeconds"`
	Schedule      string `json:"schedule"`
}

// ProductLeadPolicy is an active sla_policy row of product discussions, as the tier list
// is read from it.
type ProductLeadPolicy struct {
	Name            string
	Target          string // RESPONSE or RESOLUTION
	DurationSeconds float64
	Schedule        string
	StartCondition  string
}

// ProductLeadStatus is one entry of the board status map.
type ProductLeadStatus struct {
	IsTerminal       bool
	RawStatus        string
	NormalizedStatus string
	WaitsOn          string
}

// ProductLeadSnapshotRow is one row of product_discussion_sla_snapshot. SnapshotDate is
// YYYY-MM-DD.
type ProductLeadSnapshotRow struct {
	SnapshotDate          string
	WorkItemID            string
	Priority              *string
	Status                *string
	WaitsOn               string
	AcknowledgementBucket string
	ResolutionBucket      string
	OnProductSide         bool
}

// ProductLeadSnapshotResult is the answer of POST /product-work-items/sla-snapshots.
type ProductLeadSnapshotResult struct {
	SnapshotDate string `json:"snapshotDate"`
	Written      int    `json:"written"`
	Deleted      int    `json:"deleted"`
}

// SLA bucket names of a discussion for one clock.
const (
	ProductLeadBucketViolated = "violated"
	ProductLeadBucketAtRisk   = "atRisk"
	ProductLeadBucketOnTrack  = "onTrack"
	ProductLeadBucketPaused   = "paused"
	ProductLeadBucketFinished = "finished"
	ProductLeadBucketNone     = "none"
)

// ProductLeadSlaCounts counts open discussions by SLA bucket of one clock.
type ProductLeadSlaCounts struct {
	Violated int `json:"violated"`
	AtRisk   int `json:"atRisk"`
	OnTrack  int `json:"onTrack"`
	Paused   int `json:"paused"`
	Finished int `json:"finished"`
	None     int `json:"none"`
}

// ProductLeadByClock holds one value per clock.
type ProductLeadByClock[T any] struct {
	Acknowledgement T `json:"acknowledgement"`
	Resolution      T `json:"resolution"`
}

// ProductLeadStat is a headline count, its change since yesterday and 16 daily values
// (the 15 snapshot days before today, then today).
type ProductLeadStat struct {
	N     int   `json:"n"`
	Delta int   `json:"delta"`
	Spark []int `json:"spark"`
}

// ProductLeadFilters echoes the filters of the request.
type ProductLeadFilters struct {
	Products   []string `json:"products"`
	Priorities []string `json:"priorities"`
}

// ProductLeadProductOption is a product (or an unmapped repository, ProductName null).
type ProductLeadProductOption struct {
	ProductName *string `json:"productName"`
	Owner       string  `json:"owner"`
	Repository  string  `json:"repository"`
}

// ProductLeadPriorityOption is a priority tier with the budgets of its two clocks (null:
// the tier has no such clock).
type ProductLeadPriorityOption struct {
	Priority        string                  `json:"priority"`
	Acknowledgement *ProductLeadClockBudget `json:"acknowledgement"`
	Resolution      *ProductLeadClockBudget `json:"resolution"`
}

// ProductLeadStatusOption is an effective state an open discussion can carry.
type ProductLeadStatusOption struct {
	Status  string `json:"status"`
	WaitsOn string `json:"waitsOn"`
}

// ProductLeadOptions are the values the dashboard's filters offer.
type ProductLeadOptions struct {
	Products   []ProductLeadProductOption  `json:"products"`
	Priorities []ProductLeadPriorityOption `json:"priorities"`
	Statuses   []ProductLeadStatusOption   `json:"statuses"`
}

// ProductLeadHero is the headline tiles.
type ProductLeadHero struct {
	Violated    ProductLeadByClock[ProductLeadStat] `json:"violated"`
	AtRisk      ProductLeadByClock[ProductLeadStat] `json:"atRisk"`
	ProductSide ProductLeadStat                     `json:"productSide"`
}

// ProductLeadProductRow is the SLA load of one product.
type ProductLeadProductRow struct {
	ProductName *string                                  `json:"productName"`
	Owner       string                                   `json:"owner"`
	Repository  string                                   `json:"repository"`
	Open        int                                      `json:"open"`
	Sla         ProductLeadByClock[ProductLeadSlaCounts] `json:"sla"`
	Worst       bool                                     `json:"worst"`
}

// ProductLeadPriorityRow is the SLA load of one priority tier (Priority null: untracked).
type ProductLeadPriorityRow struct {
	Priority *string                                  `json:"priority"`
	Open     int                                      `json:"open"`
	Sla      ProductLeadByClock[ProductLeadSlaCounts] `json:"sla"`
}

// ProductLeadPriorityCount is a count of one priority (null: untracked).
type ProductLeadPriorityCount struct {
	Priority *string `json:"priority"`
	N        int     `json:"n"`
}

// ProductLeadVolumeWeek is the discussions opened in one week (WeekStart is the Monday,
// YYYY-MM-DD, Asia/Kolkata).
type ProductLeadVolumeWeek struct {
	WeekStart  string                     `json:"weekStart"`
	Total      int                        `json:"total"`
	ByPriority []ProductLeadPriorityCount `json:"byPriority"`
}

// ProductLeadVolume is the opening volume of one product over the last 12 weeks.
type ProductLeadVolume struct {
	ProductName *string                 `json:"productName"`
	Owner       string                  `json:"owner"`
	Repository  string                  `json:"repository"`
	Total       int                     `json:"total"`
	Weeks       []ProductLeadVolumeWeek `json:"weeks"`
}

// ProductLeadDashboard is the answer of GET /product-work-items/lead-dashboard.
type ProductLeadDashboard struct {
	GeneratedOn time.Time                `json:"generatedOn"`
	Filters     ProductLeadFilters       `json:"filters"`
	Options     ProductLeadOptions       `json:"options"`
	Hero        ProductLeadHero          `json:"hero"`
	Open        int                      `json:"open"`
	ByProduct   []ProductLeadProductRow  `json:"byProduct"`
	ByPriority  []ProductLeadPriorityRow `json:"byPriority"`
	Volume      []ProductLeadVolume      `json:"volume"`
}

// ProductLeadSeries is one line of the trend.
type ProductLeadSeries struct {
	Key    string `json:"key"`
	Label  string `json:"label"`
	Points []int  `json:"points"`
}

// ProductLeadTimeseries is the answer of GET /product-work-items/lead-dashboard/timeseries.
// Clock is null for metric "open" asked without a clock.
type ProductLeadTimeseries struct {
	Days    int                 `json:"days"`
	Metric  string              `json:"metric"`
	GroupBy string              `json:"groupBy"`
	Clock   *string             `json:"clock"`
	Dates   []string            `json:"dates"`
	Series  []ProductLeadSeries `json:"series"`
}

// ProductLeadItemClock is one clock of a listed discussion.
type ProductLeadItemClock struct {
	Bucket string               `json:"bucket"`
	Sla    ProductDiscussionSLA `json:"sla"`
}

// ProductLeadItem is one open discussion of the items list. It carries no case, account,
// team or opener.
type ProductLeadItem struct {
	ID              string               `json:"id"`
	Number          string               `json:"number"`
	Title           string               `json:"title"`
	ProductName     *string              `json:"productName"`
	Owner           string               `json:"owner"`
	Repository      string               `json:"repository"`
	IssueNumber     int                  `json:"issueNumber"`
	HTMLURL         *string              `json:"htmlUrl"`
	Status          string               `json:"status"`
	BoardStatusRaw  *string              `json:"boardStatusRaw"`
	WaitsOn         string               `json:"waitsOn"`
	Priority        *string              `json:"priority"`
	OpenedOn        time.Time            `json:"openedOn"`
	UpdatedOn       *time.Time           `json:"updatedOn"`
	Acknowledgement ProductLeadItemClock `json:"acknowledgement"`
	Resolution      ProductLeadItemClock `json:"resolution"`
}

// ProductLeadItems is the answer of GET /product-work-items/lead-dashboard/items.
type ProductLeadItems struct {
	Items  []ProductLeadItem `json:"items"`
	Total  int               `json:"total"`
	Limit  int               `json:"limit"`
	Offset int               `json:"offset"`
}
