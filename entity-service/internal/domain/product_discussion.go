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

import (
	"encoding/json"
	"time"
)

// Product discussion (work item type PRODUCT_DISCUSSION) read and link models. Everything
// here is internal-only: no customer-facing route returns these shapes.

// Board and GitHub states a product discussion filter accepts.
const (
	ProductDiscussionStateOpen   = "OPEN"
	ProductDiscussionStateClosed = "CLOSED"
)

// ProductDiscussionBoardStatuses are the normalised board statuses (the CHECK list on
// github_issue_link.board_status).
var ProductDiscussionBoardStatuses = []string{
	"OPEN", "IN_PROGRESS", "WAITING_ON_PRODUCT_TEAM", "WAITING_ON_CS", "REOPENED", "RESOLVED", "CLOSED", "OTHER",
}

// ProductDiscussionGitHub is the GitHub side of a product discussion (github_issue_link).
type ProductDiscussionGitHub struct {
	Owner       string   `json:"owner"`
	Repository  string   `json:"repository"`
	IssueNumber int      `json:"issueNumber"`
	HTMLURL     *string  `json:"htmlUrl"`
	State       string   `json:"state"`
	StateReason *string  `json:"stateReason"`
	Labels      []string `json:"labels"`
}

// ProductDiscussionCaseRef names the case a product discussion affects.
type ProductDiscussionCaseRef struct {
	ID     string `json:"id"`
	Number string `json:"number"`
}

// ProductDiscussionLinkedCase is one case a product discussion has an active AFFECTS link to.
type ProductDiscussionLinkedCase struct {
	ID         string    `json:"id"`
	Number     string    `json:"number"`
	LinkSource string    `json:"linkSource"`
	LinkedOn   time.Time `json:"linkedOn"`
	// Originating is true for the link the issue was raised with (source CREATION).
	Originating bool `json:"originating"`
}

// ProductDiscussionSummary is one product discussion as the case list, the search and the
// link answers show it. Case and LinkSource/LinkedOn are the ORIGINATING link: the
// CREATION link, else the earliest active link; null when there is no active link
// (unmatched).
type ProductDiscussionSummary struct {
	ID             string                    `json:"id"`
	Number         string                    `json:"number"`
	Title          string                    `json:"title"`
	GitHub         ProductDiscussionGitHub   `json:"github"`
	BoardStatus    *string                   `json:"boardStatus"`
	BoardStatusRaw *string                   `json:"boardStatusRaw"`
	Priority       *string                   `json:"priority"`
	Category       *string                   `json:"category"`
	Case           *ProductDiscussionCaseRef `json:"case"`
	LinkSource     *string                   `json:"linkSource"`
	LinkedOn       *time.Time                `json:"linkedOn"`
	LastActivityOn *time.Time                `json:"lastActivityOn"`
	LinkState      string                    `json:"linkState"`
	// LinkedCases are every case with an active AFFECTS link, the originating one
	// (source CREATION) first, then by link time. Always an array.
	LinkedCases []ProductDiscussionLinkedCase `json:"linkedCases"`
	// ResolvedOrClosed is the effective state the s_dip rule uses: true when the
	// issue is resolved or closed (a GitHub reopen newer than the board move counts
	// as open). Such an issue cannot be linked to another case.
	ResolvedOrClosed bool `json:"resolvedOrClosed"`
	// SLA is the issue's resolution clock standing, computed at read time. Always an
	// object; State is "NONE" when the issue has no clock.
	SLA ProductDiscussionSLA `json:"sla"`
	// ResponseSLA is the issue's acknowledgement/response clock standing (P0: Response;
	// P1-P3: Acknowledgement). Always an object; State is "NONE" when it has no such clock.
	ResponseSLA ProductDiscussionSLA `json:"responseSla"`
	// NonStandardColumn is true when the issue sits in a project board column the
	// portal does not map (BoardStatus OTHER); BoardStatusRaw is that column's name.
	NonStandardColumn bool `json:"nonStandardColumn"`
	// Clock is the newest resolution clock row the repository loaded; the service
	// turns it into SLA and clears it. Never serialised.
	Clock *ProductDiscussionClock `json:"-"`
	// ResponseClock is the newest response clock row the repository loaded; the service
	// turns it into ResponseSLA and clears it. Never serialised.
	ResponseClock *ProductDiscussionClock `json:"-"`
}

// Product discussion SLA standing states.
const (
	ProductDiscussionSLANone     = "NONE"
	ProductDiscussionSLAOK       = "OK"
	ProductDiscussionSLAAtRisk   = "AT_RISK"
	ProductDiscussionSLAPaused   = "PAUSED"
	ProductDiscussionSLAMet      = "MET"
	ProductDiscussionSLABreached = "BREACHED"
)

// ProductDiscussionClock is the newest sla row of one target (RESOLUTION or RESPONSE) of a product discussion, as stored.
type ProductDiscussionClock struct {
	PolicyName           string
	Schedule             string
	Stage                string
	StartOn              time.Time
	PausedOn             *time.Time
	EndOn                *time.Time
	BudgetSeconds        float64
	BusinessPauseSeconds float64
	HasBreached          bool
	StoredPercentage     float64
}

// ProductDiscussionSLA is a product discussion's SLA standing. Seconds are business seconds on
// the clock's schedule. PausedSince is set only while State is PAUSED (or BREACHED
// on a paused clock). The zero-clock answer is State NONE with every number 0.
type ProductDiscussionSLA struct {
	State            string     `json:"state"`
	BudgetSeconds    int64      `json:"budgetSeconds"`
	ConsumedSeconds  int64      `json:"consumedSeconds"`
	RemainingSeconds int64      `json:"remainingSeconds"`
	Percentage       float64    `json:"percentage"`
	Running          bool       `json:"running"`
	PausedSince      *time.Time `json:"pausedSince"`
	// StartOn is when the clock started; EndOn when it stopped (met or breached and
	// stopped), null while it runs or is paused. Both are null when State is NONE.
	StartOn    *time.Time `json:"startOn"`
	EndOn      *time.Time `json:"endOn"`
	Priority   *string    `json:"priority"`
	PolicyName *string    `json:"policyName"`
	Schedule   *string    `json:"schedule"`
}

// ProductDiscussionPendingComment is a portal comment that is not on GitHub (yet): its
// ADD_COMMENT command is PENDING, FAILED or CANCELLED. Body is the user's own text,
// without the attribution line. A delivered comment is read from GitHub, never here.
type ProductDiscussionPendingComment struct {
	CommandID string    `json:"commandId"`
	Body      string    `json:"body"`
	Author    string    `json:"author"`
	CreatedOn time.Time `json:"createdOn"`
	Status    string    `json:"status"`
}

// Product discussion write-back (github_command): the portal's actions on the GitHub
// issue, queued and delivered by a worker.
const (
	// ProductDiscussionBoardStatusWaitingOnProductTeam is the only status the portal
	// moves an issue to.
	ProductDiscussionBoardStatusWaitingOnProductTeam = "WAITING_ON_PRODUCT_TEAM"
)

// GitHubCommand is one queued portal action. TargetStatus is set for
// SET_BOARD_STATUS only; TargetState for SET_STATE only (OPEN or CLOSED).
type GitHubCommand struct {
	ID            string     `json:"id"`
	Kind          string     `json:"kind"`
	Status        string     `json:"status"`
	Attempts      int        `json:"attempts"`
	NextAttemptOn *time.Time `json:"nextAttemptOn"`
	LastError     *string    `json:"lastError"`
	RequestedBy   string     `json:"requestedBy"`
	CreatedOn     time.Time  `json:"createdOn"`
	DeliveredOn   *time.Time `json:"deliveredOn"`
	// GitHubCommentID is the id of the GitHub comment an ADD_COMMENT posted; omitted
	// until it is delivered.
	GitHubCommentID *int64  `json:"githubCommentId,omitempty"`
	TargetStatus    *string `json:"targetStatus"`
	TargetState     *string `json:"targetState"`
}

// AddProductDiscussionCommentRequest is the body of POST /product-work-items/{id}/comments.
type AddProductDiscussionCommentRequest struct {
	Body string `json:"body"`
}

// AddProductDiscussionCommentResponse is its answer. PendingComment is omitted when
// the command of a replayed request has been delivered already.
type AddProductDiscussionCommentResponse struct {
	PendingComment *ProductDiscussionPendingComment `json:"pendingComment,omitempty"`
	Command        GitHubCommand                    `json:"command"`
}

// SetProductDiscussionBoardStatusRequest is the body of POST /product-work-items/{id}/board-status.
type SetProductDiscussionBoardStatusRequest struct {
	Status string `json:"status"`
}

// ProductDiscussionCommandResponse is the answer of the board-status, close and retry routes.
type ProductDiscussionCommandResponse struct {
	Command GitHubCommand `json:"command"`
}

// ProductDiscussionStatusEvent is one row of the issue's board status history.
type ProductDiscussionStatusEvent struct {
	ID         string    `json:"id"`
	FromStatus *string   `json:"fromStatus"`
	ToStatus   string    `json:"toStatus"`
	WaitsOn    string    `json:"waitsOn"`
	OccurredOn time.Time `json:"occurredOn"`
	Actor      *string   `json:"actor"`
	Source     string    `json:"source"`
	RawStatus  *string   `json:"rawStatus"`
}

// ProductDiscussionInfo is the info block of an issue body, parsed from its footer
// lines. A field is nil when the footer has no such line or its value is
// "undefined" or empty.
type ProductDiscussionInfo struct {
	Product        *string `json:"product"`
	UpdateLevel    *string `json:"updateLevel"`
	WSO2CaseID     *string `json:"wso2CaseId"`
	CaseNumber     *string `json:"caseNumber"`
	PublicGitIssue *string `json:"publicGitIssue"`
	ABTTeam        *string `json:"abtTeam"`
	OpenedBy       *string `json:"openedBy"`
}

// ProductDiscussionDetail is GET /product-work-items/{id}.
type ProductDiscussionDetail struct {
	ProductDiscussionSummary
	OpenedByEmail  *string    `json:"openedByEmail"`
	ABTTeam        *string    `json:"abtTeam"`
	PublicIssueURL *string    `json:"publicIssueUrl"`
	CreatedOn      time.Time  `json:"createdOn"`
	LastSyncedOn   *time.Time `json:"lastSyncedOn"`
	// PendingComments are the portal comments not on GitHub: ADD_COMMENT commands
	// that are PENDING, FAILED, or CANCELLED within the last 7 days, oldest first.
	// Always an array. The issue body and the conversation are read from GitHub.
	PendingComments []ProductDiscussionPendingComment `json:"pendingComments"`
	StatusHistory   []ProductDiscussionStatusEvent    `json:"statusHistory"`
	// Commands are the issue's PENDING and FAILED write-back commands and the 10
	// newest others, newest first.
	Commands []GitHubCommand `json:"commands"`
}

// ProductDiscussionListResponse is GET /cases/{id}/product-work-items.
type ProductDiscussionListResponse struct {
	Items []ProductDiscussionSummary `json:"items"`
}

// SearchProductDiscussionsFilters are the filters of POST /product-work-items/search.
type SearchProductDiscussionsFilters struct {
	CaseID        string   `json:"caseId"`
	GitHubState   string   `json:"githubState"`
	BoardStatuses []string `json:"boardStatuses"`
	Owner         string   `json:"owner"`
	Repository    string   `json:"repository"`
	// Unmatched selects product discussions with no active AFFECTS link.
	Unmatched bool `json:"unmatched"`
	// Query is a substring of the PD number or title (a plain number also matches
	// the GitHub issue number).
	Query string `json:"query"`
	// Mine selects issues the caller opened (work_item.created_by or
	// product_discussion.opened_by_email) or whose linked case is assigned to the caller.
	// The caller is the signed-in user of the request.
	Mine bool `json:"mine"`
	// Sort is "created" (default; newest first), "pausedSince" (oldest first; the
	// default when Mine is true) or "slaPercentage" (highest stored percentage first).
	Sort string `json:"sort"`
	// MineEmail is the resolved caller; set by the service, never read from the body.
	MineEmail string `json:"-"`
}

// Search sort orders.
const (
	ProductDiscussionSortCreated       = "created"
	ProductDiscussionSortPausedSince   = "pausedSince"
	ProductDiscussionSortSLAPercentage = "slaPercentage"
)

// SearchProductDiscussionsRequest is the body of POST /product-work-items/search.
type SearchProductDiscussionsRequest struct {
	Filters    SearchProductDiscussionsFilters `json:"filters"`
	Pagination Pagination                      `json:"pagination"`
}

// SearchProductDiscussionsResponse is the answer of POST /product-work-items/search.
type SearchProductDiscussionsResponse struct {
	Items  []ProductDiscussionSummary `json:"items"`
	Total  int                        `json:"total"`
	Limit  int                        `json:"limit"`
	Offset int                        `json:"offset"`
}

// LinkProductDiscussionRequest is the body of POST /cases/{id}/product-work-items/links:
// exactly one of WorkItemID or the Owner/Repository/IssueNumber triple.
type LinkProductDiscussionRequest struct {
	CaseID      string `json:"-"`
	WorkItemID  string `json:"workItemId"`
	Owner       string `json:"owner"`
	Repository  string `json:"repository"`
	IssueNumber int    `json:"issueNumber"`
}

// ProductDiscussionReconcileRequest is the body of POST /product-work-items/reconcile,
// the hourly pass that brings every linked product discussion up to date with GitHub.
// Cursor is the previous answer's NextCursor ("" starts a run); Limit is the most
// issues one call works on (default 200, at most 500).
type ProductDiscussionReconcileRequest struct {
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

// ProductDiscussionReconcileResponse reports one call of the reconciliation. Boards
// counts the tracking boards the call visited; ItemsChecked the board items that
// matched an active link; LinksUpdated the links whose issue fields or board
// status changed; StatusEventsWritten the board events recorded; NotOnBoard the
// linked issues of a board's repositories missing from its listing (refreshed from
// the issue itself); CommentsChecked the comments the first-response phase read and
// FirstResponsesSet the links it gave a first response; Failed the issues or boards that could not be processed (the
// cause is logged). More is true while work is left: call again with NextCursor.
// RetryAfterSeconds is set when the engineering entity answered 429: the call
// stopped, and the caller should wait that long (or give up for the day).
//
// LinksRecovered counts INACCESSIBLE links found readable again and set ACTIVE.
// StatusHistoriesChecked counts the open links whose board history was read, and
// StatusEventsRecovered the board events that read found missing. The last three
// are alert counts and are non-zero only in the call that finishes a run (More is
// false): LinksNeedingAttention is the number of INACCESSIBLE or TRANSFERRED links,
// reported in the first run of a UTC day that rechecked an INACCESSIBLE link (0
// otherwise); CommandsFailed the portal commands that went FAILED in the last 65
// minutes; CommandsStuck the commands still PENDING that crossed two hours of age
// since the previous hourly run. CreationsRecovered counts the unfinished creation
// requests (a create whose answer was lost) whose GitHub issue was found and
// registered, CreationsAbandoned those for which none exists (marked FAILED).
type ProductDiscussionReconcileResponse struct {
	Boards                 int    `json:"boards"`
	ItemsChecked           int    `json:"itemsChecked"`
	LinksUpdated           int    `json:"linksUpdated"`
	StatusEventsWritten    int    `json:"statusEventsWritten"`
	NotOnBoard             int    `json:"notOnBoard"`
	CommentsChecked        int    `json:"commentsChecked"`
	FirstResponsesSet      int    `json:"firstResponsesSet"`
	LinksRecovered         int    `json:"linksRecovered"`
	StatusHistoriesChecked int    `json:"statusHistoriesChecked"`
	StatusEventsRecovered  int    `json:"statusEventsRecovered"`
	LinksNeedingAttention  int    `json:"linksNeedingAttention"`
	CommandsFailed         int    `json:"commandsFailed"`
	CommandsStuck          int    `json:"commandsStuck"`
	CreationsRecovered     int    `json:"creationsRecovered"`
	CreationsAbandoned     int    `json:"creationsAbandoned"`
	Failed                 int    `json:"failed"`
	NextCursor             string `json:"nextCursor"`
	More                   bool   `json:"more"`
	RetryAfterSeconds      int    `json:"retryAfterSeconds,omitempty"`
}

// ProductDiscussionBackfillRequest is the body of POST /product-work-items/backfill:
// register the Origin/CS issues of one mapped repository that have no work item.
// Owner and Repository must be a product_repo_mapping row. SinceDays (default
// 180) is how far back closed issues count; every open one does. MaxIssues is the
// most issues one call considers (default 25, at most 100). DryRun writes nothing.
type ProductDiscussionBackfillRequest struct {
	Owner      string `json:"owner"`
	Repository string `json:"repository"`
	DryRun     bool   `json:"dryRun"`
	Cursor     string `json:"cursor,omitempty"`
	MaxIssues  int    `json:"maxIssues,omitempty"`
	SinceDays  int    `json:"sinceDays,omitempty"`
}

// ProductDiscussionBackfillResponse reports one call of the backfill. Considered is
// every Origin/CS issue looked at (patches and pull requests included). A dry run
// fills the WouldCreate* counts and writes nothing; a real run fills the Created*
// counts. AlreadyKnown issues had a link; only their missing board
// events are filled in. Unmatched issues are registered with no case link: they
// are the unmatched list. More is true while issues are left: call again with
// NextCursor. RetryAfterSeconds is set when the engineering entity answered 429.
type ProductDiscussionBackfillResponse struct {
	DryRun               bool   `json:"dryRun"`
	Considered           int    `json:"considered"`
	WouldCreateMatched   int    `json:"wouldCreateMatched"`
	WouldCreateUnmatched int    `json:"wouldCreateUnmatched"`
	CreatedMatched       int    `json:"createdMatched"`
	CreatedUnmatched     int    `json:"createdUnmatched"`
	AlreadyKnown         int    `json:"alreadyKnown"`
	SkippedPatch         int    `json:"skippedPatch"`
	SkippedPullRequest   int    `json:"skippedPullRequest"`
	StatusEventsWritten  int    `json:"statusEventsWritten"`
	Failed               int    `json:"failed"`
	FailedIssueNumbers   []int  `json:"failedIssueNumbers"`
	NextCursor           string `json:"nextCursor"`
	More                 bool   `json:"more"`
	RetryAfterSeconds    int    `json:"retryAfterSeconds,omitempty"`
}

// ProductDiscussionContent is GET /product-work-items/{id}/content: the issue body
// and conversation read live from GitHub. CSM stores none of it.
type ProductDiscussionContent struct {
	Description         *string                           `json:"description"`
	DescriptionEditedOn *time.Time                        `json:"descriptionEditedOn"`
	IssueInfo           *ProductDiscussionInfo            `json:"issueInfo"`
	Conversation        []ProductDiscussionContentComment `json:"conversation"`
	ConversationTotal   int                               `json:"conversationTotal"`
	// ConversationTruncated is true when the issue has more comments than Conversation
	// holds (the newest ones are returned).
	ConversationTruncated bool      `json:"conversationTruncated"`
	FetchedOn             time.Time `json:"fetchedOn"`
	// Stale is true when GitHub could not be read and this is an earlier copy.
	Stale bool `json:"stale"`
}

// Origins of a ProductDiscussionContentComment.
const (
	ProductDiscussionOriginPortal = "PORTAL"
	ProductDiscussionOriginGitHub = "GITHUB"
)

// ProductDiscussionContentComment is one comment of the conversation. For a PORTAL
// comment (posted through the portal) Body is the user's own text, without the
// attribution line the portal put in front of it on GitHub.
type ProductDiscussionContentComment struct {
	GitHubCommentID int64      `json:"githubCommentId"`
	Body            string     `json:"body"`
	CreatedOn       time.Time  `json:"createdOn"`
	LastEditedOn    *time.Time `json:"lastEditedOn"`
	Origin          string     `json:"origin"`
	AuthorLogin     *string    `json:"authorLogin"`
	// Author is the portal user's e-mail; PORTAL comments only.
	Author *string `json:"author"`
	// CommandID is the write-back command that posted it; PORTAL comments only.
	CommandID *string `json:"commandId"`
}

// ProductWebhookRedeliveryResponse is the answer of POST
// /product-work-items/webhook-redeliveries. NotConfigured (no hook configured) is
// answered as {"skipped":"not_configured"}. Otherwise Checked counts the events
// (guids) examined, Redelivered the redeliveries requested, Skipped the events
// filtered out or left for the next call (the cap), Failed the redelivery or
// listing calls that failed plus each mapped product repository whose id could not be resolved, GivenUp the events that already had the most redeliveries
// (informational: a scheduler must not treat it as a failed run).
type ProductWebhookRedeliveryResponse struct {
	NotConfigured bool `json:"-"`
	Checked       int  `json:"checked"`
	Redelivered   int  `json:"redelivered"`
	Skipped       int  `json:"skipped"`
	Failed        int  `json:"failed"`
	GivenUp       int  `json:"givenUp"`
}

// MarshalJSON writes the not-configured shape or the counts.
func (r ProductWebhookRedeliveryResponse) MarshalJSON() ([]byte, error) {
	if r.NotConfigured {
		return []byte(`{"skipped":"not_configured"}`), nil
	}
	type counts ProductWebhookRedeliveryResponse
	return json.Marshal(counts(r))
}
