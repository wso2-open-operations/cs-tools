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

// Product discussion dashboard (phase 4). One set of definitions (service package,
// BuildProductDiscussionDashboard) feeds GET /product-work-items/dashboard and
// GET /reports/product-discussions.

// ProductDiscussionDashboardMapping is the part of a product_repo_mapping row the
// dashboard resolves an issue's product with. lead_emails is deliberately absent.
type ProductDiscussionDashboardMapping struct {
	ProductName        string
	Owner              string
	Repository         string
	GithubLabel        string
	IsActive           bool
	BoardProjectNumber *int
}

// ProductDiscussionDashboardCase is the case an issue AFFECTS through its active link.
// Open is true when that work item is case-like and not closed.
type ProductDiscussionDashboardCase struct {
	ID      string
	Number  string
	Subject string
	Open    bool
}

// ProductDiscussionDashboardRow is one PRODUCT_DISCUSSION work item with a github_issue_link
// that is not DELETED, with every fact the dashboard definitions read. Never serialised.
type ProductDiscussionDashboardRow struct {
	ID                 string
	Number             string
	Title              string
	Owner              string
	Repository         string
	IssueNumber        int
	HTMLURL            *string
	GitHubState        string
	BoardStatus        *string
	BoardProjectNumber *int
	Labels             []string
	// OpenedOn is github_created_on, else the work item's created_on.
	OpenedOn       time.Time
	GitHubClosedOn *time.Time
	LastSyncedOn   *time.Time
	Priority       *string
	OpenedByEmail  *string
	// BoardWaitsOn is waits_on of the newest board move into the current board status.
	BoardWaitsOn string
	// The occurred_on of the newest status event of each kind (nil: none).
	LatestBoardEventOn    *time.Time
	LatestReopenEventOn   *time.Time
	LatestWOCEventOn      *time.Time
	LatestResolvedEventOn *time.Time
	// LatestClosedEventOn is the newest board move (raw status set) into CLOSED.
	LatestClosedEventOn *time.Time
	// Case is nil when the issue has no active AFFECTS link (unmatched).
	Case *ProductDiscussionDashboardCase
	// Cases are every case with an active AFFECTS link, the originating one first (Case is Cases[0] when set).
	Cases []ProductDiscussionDashboardCase
	Clock *ProductDiscussionClock
	// GitHubUpdatedOn is github_issue_link.github_updated_on; BoardStatusRaw the board column
	// as GitHub names it; ResponseClock the newest RESPONSE clock. The product-lead
	// dashboard reads them; the phase 4 dashboard does not.
	GitHubUpdatedOn *time.Time
	BoardStatusRaw  *string
	ResponseClock   *ProductDiscussionClock
}

// ProductDiscussionLead is one lead email of an active product_repo_mapping row.
type ProductDiscussionLead struct {
	ProductName string
	Email       string
}

// ProductDiscussionRecipient is a distinct lead email with the products that list it.
type ProductDiscussionRecipient struct {
	Email        string   `json:"email"`
	ProductNames []string `json:"productNames"`
}

// ProductDiscussionRecipients is the answer of GET /reports/product-discussions/recipients.
type ProductDiscussionRecipients struct {
	Leads []ProductDiscussionRecipient `json:"leads"`
}

// ProductDiscussionDashboardSLACounts counts open issues by SLA state. None also
// holds an open issue whose newest clock is already finished (MET).
type ProductDiscussionDashboardSLACounts struct {
	OK       int `json:"ok"`
	AtRisk   int `json:"atRisk"`
	Breached int `json:"breached"`
	Paused   int `json:"paused"`
	None     int `json:"none"`
}

// ProductDiscussionDashboardTotals are the headline numbers (filtered products).
type ProductDiscussionDashboardTotals struct {
	Open                  int `json:"open"`
	OpenedInPeriod        int `json:"openedInPeriod"`
	ResolvedInPeriod      int `json:"resolvedInPeriod"`
	WaitingOnCs           int `json:"waitingOnCs"`
	WaitingOnProductTeam  int `json:"waitingOnProductTeam"`
	UnmatchedOpen         int `json:"unmatchedOpen"`
	NonStandardColumnOpen int `json:"nonStandardColumnOpen"`
	ProductDiscussionDashboardSLAFigures
}

// ProductDiscussionDashboardSLAFigures is the SLA part shared by the totals and a product row.
type ProductDiscussionDashboardSLAFigures struct {
	OpenBySLA            ProductDiscussionDashboardSLACounts `json:"openBySla"`
	SLAMet               int                                 `json:"slaMet"`
	SLABreached          int                                 `json:"slaBreached"`
	CompliancePercentage *float64                            `json:"compliancePercentage"`
}

// ProductDiscussionDashboardTrendPoint is one bucket of the trend.
type ProductDiscussionDashboardTrendPoint struct {
	Start    time.Time `json:"start"`
	End      time.Time `json:"end"`
	Opened   int       `json:"opened"`
	Resolved int       `json:"resolved"`
}

// ProductDiscussionDashboardProduct is the figures of one product (or one unmapped repository).
type ProductDiscussionDashboardProduct struct {
	ProductName          *string `json:"productName"`
	Owner                string  `json:"owner"`
	Repository           string  `json:"repository"`
	Open                 int     `json:"open"`
	OpenedInPeriod       int     `json:"openedInPeriod"`
	ResolvedInPeriod     int     `json:"resolvedInPeriod"`
	WaitingOnCs          int     `json:"waitingOnCs"`
	WaitingOnProductTeam int     `json:"waitingOnProductTeam"`
	ProductDiscussionDashboardSLAFigures
}

// ProductDiscussionDashboardItem is one issue in a list of the dashboard.
type ProductDiscussionDashboardItem struct {
	ID          string                    `json:"id"`
	Number      string                    `json:"number"`
	Title       string                    `json:"title"`
	ProductName *string                   `json:"productName"`
	Owner       string                    `json:"owner"`
	Repository  string                    `json:"repository"`
	IssueNumber int                       `json:"issueNumber"`
	HTMLURL     *string                   `json:"htmlUrl"`
	BoardStatus *string                   `json:"boardStatus"`
	Priority    *string                   `json:"priority"`
	OpenedOn    time.Time                 `json:"openedOn"`
	WocSince    *time.Time                `json:"wocSince"`
	Case        *ProductDiscussionCaseRef `json:"case"`
	// LinkedCases are every case with an active AFFECTS link, originating first. Always an array.
	LinkedCases   []ProductDiscussionCaseRef `json:"linkedCases"`
	OpenedByEmail *string                    `json:"openedByEmail"`
	SLA           ProductDiscussionSLA       `json:"sla"`
}

// ProductDiscussionDashboardAgeBucket is one band of the waiting-on-CS ageing.
type ProductDiscussionDashboardAgeBucket struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

// ProductDiscussionDashboardAgeing is the waiting-on-CS ageing.
type ProductDiscussionDashboardAgeing struct {
	Buckets []ProductDiscussionDashboardAgeBucket `json:"buckets"`
	Oldest  []ProductDiscussionDashboardItem      `json:"oldest"`
}

// ProductDiscussionDashboardBlockingIssue is an open product-team issue that blocks a case.
type ProductDiscussionDashboardBlockingIssue struct {
	ID          string    `json:"id"`
	Number      string    `json:"number"`
	Title       string    `json:"title"`
	ProductName *string   `json:"productName"`
	BoardStatus *string   `json:"boardStatus"`
	OpenedOn    time.Time `json:"openedOn"`
}

// ProductDiscussionDashboardBlockedCase is a case blocked by product-team work.
type ProductDiscussionDashboardBlockedCase struct {
	CaseID         string                                    `json:"caseId"`
	CaseNumber     string                                    `json:"caseNumber"`
	Subject        string                                    `json:"subject"`
	Issues         []ProductDiscussionDashboardBlockingIssue `json:"issues"`
	OldestOpenedOn time.Time                                 `json:"oldestOpenedOn"`
}

// ProductDiscussionDashboardBlockedProduct counts the blocked cases of one product.
type ProductDiscussionDashboardBlockedProduct struct {
	ProductName *string `json:"productName"`
	Owner       string  `json:"owner"`
	Repository  string  `json:"repository"`
	Cases       int     `json:"cases"`
}

// ProductDiscussionDashboardBlocked is the cases blocked by product teams.
type ProductDiscussionDashboardBlocked struct {
	Total     int                                        `json:"total"`
	ByProduct []ProductDiscussionDashboardBlockedProduct `json:"byProduct"`
	Cases     []ProductDiscussionDashboardBlockedCase    `json:"cases"`
}

// ProductDiscussionDashboard is the answer of GET /product-work-items/dashboard and the
// data of GET /reports/product-discussions.
type ProductDiscussionDashboard struct {
	PeriodStart  time.Time                              `json:"periodStart"`
	PeriodEnd    time.Time                              `json:"periodEnd"`
	GeneratedOn  time.Time                              `json:"generatedOn"`
	Bucket       string                                 `json:"bucket"`
	Products     []string                               `json:"products"`
	Totals       ProductDiscussionDashboardTotals       `json:"totals"`
	Trend        []ProductDiscussionDashboardTrendPoint `json:"trend"`
	ByProduct    []ProductDiscussionDashboardProduct    `json:"byProduct"`
	WocAgeing    ProductDiscussionDashboardAgeing       `json:"wocAgeing"`
	BlockedCases ProductDiscussionDashboardBlocked      `json:"blockedCases"`
	BreachedOpen []ProductDiscussionDashboardItem       `json:"breachedOpen"`
}
