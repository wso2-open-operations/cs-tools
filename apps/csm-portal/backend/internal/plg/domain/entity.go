// Package domain holds every request/response type and enum the PLG CS portal
// exposes.
//
// Conventions:
//   - JSON field names are camelCase
//   - timestamp fields use the "On" suffix (registeredOn, createdOn)
//   - business dates keep the "Date" suffix (trialEndDate)
//   - optional response fields are pointers, so absent means JSON null, never ""
//   - enum values are UPPER_SNAKE_CASE strings matching the PostgreSQL enums
package domain

import (
	"time"
)

// ---------------------------------------------------------------------------
// Enums
// ---------------------------------------------------------------------------

// LifecycleStage is how far one organisation+platform pairing has got.
//
// The stage belongs to the pairing, not the organisation: the same customer can
// be Commercial on API Platform and still at Registration on Agent Platform.
//
// A pairing moves FORWARD along the first five, or out to ABANDONED, which is
// terminal. Nothing moves backwards — enforced by plg_check_stage_move() in the
// schema, and pre-checked in the BFF so the message is readable.
type LifecycleStage string

// The six stages, in movement order.
//
// Three things that look like stages are deliberately not: being at risk is a
// health state (a pairing can be at risk anywhere, and being so should not cost
// it its place), what a customer pays is the subscription tier, and a
// disqualified registration is an outcome — a playbook at REGISTRATION that
// ends the pairing at ABANDONED, and unlike a stage it can
// record why.
const (
	StageRegistration       LifecycleStage = "REGISTRATION"
	StagePlgCsEligible      LifecycleStage = "PLG_CS_ELIGIBLE"
	StageFirstValueAchieved LifecycleStage = "FIRST_VALUE_ACHIEVED"
	StageActivated          LifecycleStage = "ACTIVATED"
	StageCommercial         LifecycleStage = "COMMERCIAL"
	StageAbandoned          LifecycleStage = "ABANDONED"
)

// LifecycleStageOrder is the progression, and the order the diagram draws.
//
// ABANDONED is last but is not the step after COMMERCIAL — it hangs off every
// stage. Anything comparing positions to decide whether a move is forward must
// treat it as the exception it is; StageProgression below excludes it for
// exactly that reason.
var LifecycleStageOrder = []LifecycleStage{
	StageRegistration, StagePlgCsEligible, StageFirstValueAchieved,
	StageActivated, StageCommercial, StageAbandoned,
}

// StageProgression is the five stages a pairing advances through, in order.
//
// Separate from LifecycleStageOrder because ABANDONED is reachable from all of
// them and follows none of them. A caller asking "what comes next" wants this.
var StageProgression = []LifecycleStage{
	StageRegistration, StagePlgCsEligible, StageFirstValueAchieved,
	StageActivated, StageCommercial,
}

// NextStage returns the stage a progressive playbook at s carries a pairing to,
// and false when there is none — at COMMERCIAL, and at ABANDONED.
//
// A progressive playbook does not declare a destination: the destination is a
// property of the stage it sits at, so it is derived rather than authored — and
// therefore cannot be authored wrongly.
func NextStage(s LifecycleStage) (LifecycleStage, bool) {
	for i, stage := range StageProgression {
		if stage == s && i+1 < len(StageProgression) {
			return StageProgression[i+1], true
		}
	}
	return "", false
}

// CanMoveStage reports whether a pairing may move from one stage to another.
//
// Mirrors plg_check_stage_move() exactly. Duplicated deliberately: the trigger
// is the invariant and this is the courtesy, so the caller gets a sentence
// rather than a constraint violation. If the two ever disagree the trigger wins,
// which is the right way round.
func CanMoveStage(from, to LifecycleStage) bool {
	if from == StageAbandoned {
		return false // terminal
	}
	if to == StageAbandoned {
		return true // reachable from anywhere
	}
	fromIdx, toIdx := -1, -1
	for i, s := range StageProgression {
		if s == from {
			fromIdx = i
		}
		if s == to {
			toIdx = i
		}
	}
	return fromIdx >= 0 && toIdx > fromIdx
}

// HealthState is how a pairing is doing, wherever it has got to.
//
// The second axis, and the reason the stage list could shrink from nine to six.
// Set by an engineer, never derived; NONE until an engineer marks it HEALTHY or
// AT_RISK, and offers the same playbooks as HEALTHY.
type HealthState string

// The health states.
const (
	HealthNone    HealthState = "NONE"
	HealthHealthy HealthState = "HEALTHY"
	HealthAtRisk  HealthState = "AT_RISK"
)

// HealthStateOrder is the display order for filters and tiles.
var HealthStateOrder = []HealthState{HealthNone, HealthHealthy, HealthAtRisk}

// ValidHealthState is the allow-list checked in the service layer.
var ValidHealthState = map[HealthState]bool{HealthNone: true, HealthHealthy: true, HealthAtRisk: true}

// PlaybookType is what a playbook is trying to do.
type PlaybookType string

// The three kinds of playbook.
const (
	// PlaybookProgressive carries a pairing forward, to the next stage.
	PlaybookProgressive PlaybookType = "PROGRESSIVE"
	// PlaybookRecovery carries a pairing from AT_RISK back to HEALTHY, without
	// moving it.
	PlaybookRecovery PlaybookType = "RECOVERY"
	// PlaybookSustaining keeps a healthy pairing healthy where it is. It is not
	// a route out of the stage, which is exactly what distinguishes it from
	// PlaybookProgressive — the quarterly review is real work that is not
	// trying to promote anyone.
	PlaybookSustaining PlaybookType = "SUSTAINING"
)

// PlaybookTypeOrder is the order the playbook editor offers the kinds in.
var PlaybookTypeOrder = []PlaybookType{
	PlaybookProgressive, PlaybookRecovery, PlaybookSustaining,
}

// PlaybookTypeLabel is the wording the UI shows. Held here rather than in the
// webapp so the API and the screen cannot drift apart.
var PlaybookTypeLabel = map[PlaybookType]string{
	PlaybookProgressive: "Progressive Playbook",
	PlaybookRecovery:    "Recovery Playbook",
	PlaybookSustaining:  "Sustaining Playbook",
}

// ValidPlaybookType is the allow-list checked in the service layer.
var ValidPlaybookType = map[PlaybookType]bool{
	PlaybookProgressive: true, PlaybookRecovery: true, PlaybookSustaining: true,
}

// ApplicablePlaybookTypes is the mapping that decides what a pairing is offered.
//
// The same rule the plg_applicable_playbook_types SQL function holds, written
// twice on purpose — the function so SQL callers need not know it, and here so
// Go callers need not query. Keep the two in step; they are checked against
// each other by the pairing view, which serves this list from SQL.
//
// It returns a set rather than a value because a healthy pairing has two kinds
// of work available at once: the play that moves it on and the play that keeps
// it steady. Only AT_RISK narrows to a single kind, because when an account is
// in trouble neither advancing it nor maintaining it is the job in front of the
// engineer.
func ApplicablePlaybookTypes(h HealthState) []PlaybookType {
	if h == HealthAtRisk {
		return []PlaybookType{PlaybookRecovery}
	}
	return []PlaybookType{PlaybookProgressive, PlaybookSustaining}
}

// ValidLifecycleStage is the allow-list checked in the service layer.
var ValidLifecycleStage = func() map[LifecycleStage]bool {
	m := make(map[LifecycleStage]bool, len(LifecycleStageOrder))
	for _, s := range LifecycleStageOrder {
		m[s] = true
	}
	return m
}()

// TaskValueType is what one playbook task holds.
//
// Tasks are not checkboxes, because most of them never were: a research task
// wants a paragraph, a fit score wants a number, and only a bookend genuinely
// wants a tick.
type TaskValueType string

// Task value types.
const (
	// ValueBoolean is a tick. The only type the two bookends may use.
	ValueBoolean TaskValueType = "BOOLEAN"
	// ValueString is free text — for answers that are descriptions.
	ValueString TaskValueType = "STRING"
	ValueNumber TaskValueType = "NUMBER"
	// ValueChecklist is a set of predefined reasons, one or more of which is
	// ticked. It exists for the answers that are neither yes/no nor prose but a
	// choice from a known list — "why was this domain disqualified?".
	//
	// Completion is *any* reason ticked, not all of them: recording one reason is
	// recording why.
	ValueChecklist TaskValueType = "CHECKLIST"
	// ValueSingleSelect is a fixed list of answers of which exactly one is
	// chosen. CHECKLIST's sibling: same authored options, same reporting through
	// plg_run_task_reason_v, different cardinality.
	//
	// The chosen option's CODE is stored in value_text. It is a single scalar
	// answer, which is what value_text is; what distinguishes it from STRING is
	// not the storage but the options beside it, which constrain what may be
	// written there.
	ValueSingleSelect TaskValueType = "SINGLE_SELECT"
)

// TaskValueTypeOrder is the order the task editor offers the types in.
var TaskValueTypeOrder = []TaskValueType{
	ValueBoolean, ValueString, ValueNumber, ValueSingleSelect, ValueChecklist,
}

// TypeNeedsOptions reports whether a task type requires an authored answer list.
// The two list types do; nothing else may carry one.
func TypeNeedsOptions(t TaskValueType) bool {
	return t == ValueChecklist || t == ValueSingleSelect
}

// ValidTaskValueType is the allow-list checked in the service layer.
var ValidTaskValueType = map[TaskValueType]bool{
	ValueBoolean: true, ValueString: true, ValueNumber: true,
	ValueChecklist: true, ValueSingleSelect: true,
}

// SubscriptionTier is recorded by hand — there is no subscription feed.
//
// It overlaps deliberately with LifecycleStage: PAYG names the same commercial
// fact the COMMERCIAL stage does. What this adds beyond the stage is how the
// customer is paying today — FREE, mid-TRIAL, or on an extension — which the
// lifecycle cannot express.
type SubscriptionTier string

// Subscription tiers.
const (
	TierFree  SubscriptionTier = "FREE"
	TierTrial SubscriptionTier = "TRIAL"
	// TierTrialExtended is a trial that has been granted more time. It is its
	// own tier rather than a flag on TRIAL because it carries its own end date
	// and because "we already extended this one" is the single most useful
	// thing to know about a conversation that is running long.
	TierTrialExtended SubscriptionTier = "TRIAL_EXTENDED"
	TierPayg          SubscriptionTier = "PAYG"
	// TierSuspended is a customer whose trial has ended and who has not bought a
	// subscription. It has no dates to record: the trial's own are kept.
	TierSuspended SubscriptionTier = "SUSPENDED"
	// TierEnterprise is a customer on a negotiated contract. It has no trial dates.
	TierEnterprise SubscriptionTier = "ENTERPRISE"
)

// SubscriptionTierOrder is the display order for filters and the donut. It is
// the commercial progression: arrive, try, try a bit longer, lapse, pay.
var SubscriptionTierOrder = []SubscriptionTier{
	TierFree, TierTrial, TierTrialExtended, TierSuspended, TierPayg, TierEnterprise,
}

// ValidSubscriptionTier is the allow-list checked in the service layer.
var ValidSubscriptionTier = map[SubscriptionTier]bool{
	TierFree: true, TierTrial: true, TierTrialExtended: true, TierSuspended: true, TierPayg: true, TierEnterprise: true,
}

// DatedTier reports whether a tier has an end date to record. Only TRIAL and
// TRIAL_EXTENDED do; FREE, SUSPENDED and PAYG do not run out.
func DatedTier(t SubscriptionTier) bool {
	return t == TierTrial || t == TierTrialExtended
}

// RunStatus is the state of one playbook run, derived from its bookend tasks
// rather than stored.
type RunStatus string

// Run status values.
const (
	RunNotStarted RunStatus = "NOT_STARTED"
	RunActive     RunStatus = "ACTIVE"
	RunClosed     RunStatus = "CLOSED"
)

// Reserved bookend task codes. Every playbook opens with TaskCodeInitiate and
// ends with TaskCodeClose; the service layer injects them and refuses to let an
// editor remove, reorder or retype them. Completing the first makes a run
// active, completing the last closes it — which is what the work queue counts.
const (
	TaskCodeInitiate = "INITIATE_PLAYBOOK"
	TaskCodeClose    = "CLOSE_PLAYBOOK"
)

// IsBookendTask reports whether a task code is one of the two reserved bookends.
func IsBookendTask(code string) bool {
	return code == TaskCodeInitiate || code == TaskCodeClose
}

// ---------------------------------------------------------------------------
// Shared
// ---------------------------------------------------------------------------

// Pagination controls which page of results is returned.
type Pagination struct {
	Limit  int `json:"limit"`
	Offset int `json:"offset"`
}

// UserRef is a slim reference to a PLG CS engineer.
//
// ID is the identifier — `"user".id`. Email and Name are carried for display
// only and are never matched on. Keying on an email reads well right up until
// it is copied into every table that references a person.
//
// Email is still populated because a name alone is ambiguous on screen and the
// owner pickers show both. The distinction that matters is that nothing keys,
// joins or filters on it.
type UserRef struct {
	ID    string `json:"id"`
	Email string `json:"email"`
	Name  string `json:"name"`
}

// ProductRef is a slim reference to a supported WSO2 Cloud platform.
type ProductRef struct {
	ID   string `json:"id"`
	Code string `json:"code"`
	Name string `json:"name"`
}

// Product is a supported platform.
type Product struct {
	ID           string `json:"id"`
	Code         string `json:"code"`
	Name         string `json:"name"`
	DisplayOrder int    `json:"displayOrder"`
	Active       bool   `json:"active"`
}

// ---------------------------------------------------------------------------
// Lifecycle catalogue
// ---------------------------------------------------------------------------

// LifecycleStageInfo is one stage of the catalogue.
//
// StagePath is gone with the table it described. A stage no longer has a set of
// destinations to choose between: a progressive playbook goes to the next stage
// and a risk-intervention one goes nowhere, so NextStage below is a fact about
// the progression rather than a choice an author makes.
type LifecycleStageInfo struct {
	Stage        LifecycleStage `json:"stage"`
	Name         string         `json:"name"`
	DisplayOrder int            `json:"displayOrder"`
	Description  *string        `json:"description"`

	// NextStage is where a progressive playbook here carries a pairing. Nil at
	// COMMERCIAL, which has nowhere further to go, and at ABANDONED, which is
	// terminal.
	NextStage *LifecycleStage `json:"nextStage"`

	// Terminal marks ABANDONED: reachable from every stage, and with no way out.
	Terminal bool `json:"terminal"`

	// PlaybookCounts is how many playbooks exist here, by kind, across all
	// products. A stage with none authored is an author's problem, and this is
	// what lets the editor say so.
	ProgressivePlaybooks int `json:"progressivePlaybooks"`
	RecoveryPlaybooks    int `json:"recoveryPlaybooks"`
	SustainingPlaybooks  int `json:"sustainingPlaybooks"`
}

// LifecycleCatalogue is the stage list, served by GET /lifecycle.
//
// Just the stages. There is no separate path table to serve alongside them: the
// progression IS the stage order, with ABANDONED as the one exception, so each
// stage carries everything a caller would otherwise have joined for.
type LifecycleCatalogue struct {
	Stages []LifecycleStageInfo `json:"stages"`
}

// ---------------------------------------------------------------------------
// Organisation
// ---------------------------------------------------------------------------

// OrganizationSearchFilters is every filter the organisation list supports.
//
// Product, stage and tier match an organisation when *any* of its pairings
// match — the only coherent reading once the stage belongs to the pairing.
type OrganizationSearchFilters struct {
	// Query matches the Cloud organisation id only.
	Query             string             `json:"query"`
	OrganizationName  string             `json:"organizationName"`
	RegisteredEmail   string             `json:"registeredEmail"`
	ProductCodes      []string           `json:"productCodes"`
	LifecycleStages   []LifecycleStage   `json:"lifecycleStages"`
	SubscriptionTiers []SubscriptionTier `json:"subscriptionTiers"`
	OwnerIDs          []string           `json:"ownerIds"`
	RegisteredFrom    *time.Time         `json:"registeredFrom"`
	RegisteredTo      *time.Time         `json:"registeredTo"`
	Unowned           *bool              `json:"unowned"`
	// The filters below are newer than entity-service's first PLG search and
	// are left out of the body when unset (omitempty), so a search that does
	// not use them is the body an entity-service without them accepts (it
	// refuses unknown fields).
	//
	// OwnerEmails matches the organisation's PLG CS owner by email address,
	// any of them, ignoring case; a registration matches by its
	// organisation's owner. entity-service checks it.
	OwnerEmails []string `json:"ownerEmails,omitempty"`
	// CountryNames matches the organisation's country, any of them, ignoring
	// case; CountryUnknown true matches the organisations with no country.
	// A registration matches by its organisation's country. entity-service
	// checks both.
	CountryNames   []string `json:"countryNames,omitempty"`
	CountryUnknown *bool    `json:"countryUnknown,omitempty"`
	// PlaybookTask names a playbook task by its code; PlaybookAnswers matches
	// the registrations that answered it with any of these option codes,
	// PlaybookUnanswered true the ones with no answer. An organisation
	// matches when any of its registrations does. entity-service checks them.
	PlaybookTask       string   `json:"playbookTask,omitempty"`
	PlaybookAnswers    []string `json:"playbookAnswers,omitempty"`
	PlaybookUnanswered *bool    `json:"playbookUnanswered,omitempty"`
	// HealthStates matches an organisation with a pairing in any of these
	// health states; a registration matches by its own. entity-service checks it.
	HealthStates []HealthState `json:"healthStates,omitempty"`
}

// SearchOrganizationsRequest is the body of POST /organizations/search.
type SearchOrganizationsRequest struct {
	Filters    OrganizationSearchFilters `json:"filters"`
	Pagination Pagination                `json:"pagination"`
	SortBy     string                    `json:"sortBy"`
	SortOrder  string                    `json:"sortOrder"`
}

// AggregateOrganizationsRequest is the body of POST /organizations/aggregate:
// the organisations the search's filters select, counted per GroupBy ("owner"
// or "country"). MaxGroups keeps the largest groups and folds the rest into
// OthersCount; 0 keeps them all. entity-service checks both.
type AggregateOrganizationsRequest struct {
	Filters   OrganizationSearchFilters `json:"filters"`
	GroupBy   string                    `json:"groupBy"`
	MaxGroups int                       `json:"maxGroups,omitempty"`
}

// AggregateGroup is one group of an AggregateResponse. For the owner grouping,
// Key is the owner's user id (or "unowned") and Label the owner's name; for
// the country grouping, Key and Label are the country (or "unknown",
// labelled "Unknown"); for the playbook answer grouping, Key is the option
// code and Label its label (or "unanswered", labelled "Not answered").
type AggregateGroup struct {
	Key   string `json:"key"`
	Label string `json:"label"`
	Count int    `json:"count"`
}

// AggregateRegistrationsRequest is the body of POST /registrations/aggregate:
// the registrations the search's filters and UnacknowledgedOnly select,
// counted per GroupBy ("country": the registration's organisation's country;
// "playbookAnswer": its answer to Filters.PlaybookTask), with MaxGroups as an
// organisation aggregate takes it. entity-service checks the grouping and its
// limit.
type AggregateRegistrationsRequest struct {
	UnacknowledgedOnly bool                      `json:"unacknowledgedOnly"`
	Filters            OrganizationSearchFilters `json:"filters"`
	GroupBy            string                    `json:"groupBy"`
	MaxGroups          int                       `json:"maxGroups,omitempty"`
}

// AggregateResponse answers POST /organizations/aggregate, in entity-service's
// shared aggregate shape: the groups largest first, the folded rest, and every
// record the filters selected.
type AggregateResponse struct {
	Groups       []AggregateGroup `json:"groups"`
	OthersCount  int              `json:"othersCount"`
	TotalRecords int              `json:"totalRecords"`
}

// PlatformStage is one registered platform with its own lifecycle stage — the
// column that could not exist while the stage lived on the organisation.
type PlatformStage struct {
	OrgPlatformID  string         `json:"orgPlatformId"`
	Product        ProductRef     `json:"product"`
	LifecycleStage LifecycleStage `json:"lifecycleStage"`
	StageName      string         `json:"stageName"`
	RegisteredOn   time.Time      `json:"registeredOn"`
	IsNew          bool           `json:"isNew"`
}

// OrganizationSummary is one row of the organisation list — the five columns the
// requirement names, plus what the row needs to be clickable.
//
// OrganizationName and RegisteredEmail are nil for a cloud organisation, here
// and on every read type.
type OrganizationSummary struct {
	ID               string          `json:"id"`
	OrganizationName *string         `json:"organizationName"`
	MoesifCompanyID  *string         `json:"moesifCompanyId"`
	RegisteredEmail  *string         `json:"registeredEmail"`
	RegisteredName   *string         `json:"registeredName"`
	RegisteredOn     time.Time       `json:"registeredOn"`
	PlatformStages   []PlatformStage `json:"platformStages"`
	Owner            *UserRef        `json:"owner"`
}

// SearchOrganizationsResponse is the paged organisation list.
type SearchOrganizationsResponse struct {
	Organizations []OrganizationSummary `json:"organizations"`
	Total         int                   `json:"total"`
	Limit         int                   `json:"limit"`
	Offset        int                   `json:"offset"`
}

// PlatformCard is one registered platform on the overview's "Registered
// products" card, and one tab in the strip above it.
type PlatformCard struct {
	OrgPlatformID    string            `json:"orgPlatformId"`
	Product          ProductRef        `json:"product"`
	LifecycleStage   LifecycleStage    `json:"lifecycleStage"`
	StageName        string            `json:"stageName"`
	StageEnteredOn   time.Time         `json:"stageEnteredOn"`
	RegisteredOn     time.Time         `json:"registeredOn"`
	SubscriptionTier *SubscriptionTier `json:"subscriptionTier"`
	RunActive        int               `json:"runActive"`
	RunTotal         int               `json:"runTotal"`
	TaskCompleted    int               `json:"taskCompleted"`
	TaskTotal        int               `json:"taskTotal"`
	IsNew            bool              `json:"isNew"`
}

// OrganizationDetail is the overview tab: two cards, which is all it keeps.
//
// The Lead fields here are read through plg_organization_v, so a sparse second
// registration shows its registrant's values rather than blanks. FieldsInherited
// says when that happened, so the UI can mark them.
type OrganizationDetail struct {
	ID                    string    `json:"id"`
	OrganizationName      *string   `json:"organizationName"`
	CreatedOn             time.Time `json:"createdOn"`
	RegisteredEmail       *string   `json:"registeredEmail"`
	RegisteredName        *string   `json:"registeredName"`
	Owner                 *UserRef  `json:"owner"`
	CountryName           *string   `json:"countryName"`
	CompanyNameFromDomain *string   `json:"companyNameFromDomain"`
	// MoesifCompanyID is the source's stable id for the company. Kept for
	// troubleshooting and for whatever later wants to join on it.
	MoesifCompanyID *string `json:"moesifCompanyId"`
	// CloudUserID is the Cloud user id of the organisation's owner.
	CloudUserID *string `json:"cloudUserId"`
	// EmailClassification is the owner's email classification from a
	// registration playbook; nil when unanswered.
	EmailClassification *string `json:"emailClassification"`
	// RegistrationMetadata is the visit and UTM context of the earliest
	// registration; nil when that registration has none.
	RegistrationMetadata *RegistrationMetadata `json:"registrationMetadata"`
	FieldsInherited      bool                  `json:"fieldsInherited"`
	PlatformCards        []PlatformCard        `json:"platformCards"`
}

// RegistrationMetadata is what a signup said about the visit behind it. The
// UTM fields are those of the landing URL of the visit that led to the signup;
// the Initial ones are of the visitor's first visit. A field the source never
// sent is nil.
type RegistrationMetadata struct {
	UTMSource              *string `json:"utmSource"`
	UTMMedium              *string `json:"utmMedium"`
	UTMCampaign            *string `json:"utmCampaign"`
	InitialUTMSource       *string `json:"initialUtmSource"`
	InitialUTMMedium       *string `json:"initialUtmMedium"`
	InitialUTMCampaign     *string `json:"initialUtmCampaign"`
	ReferringDomain        *string `json:"referringDomain"`
	InitialReferringDomain *string `json:"initialReferringDomain"`
	SignInMethod           *string `json:"signInMethod"`
	PreferredLanguage      *string `json:"preferredLanguage"`
	// Region is the region the organisation was registered in, as the source sent it.
	Region *string `json:"region"`
}

// ---------------------------------------------------------------------------
// Identities — the reveal
// ---------------------------------------------------------------------------

// OrganizationIdentitiesRequest asks what is stored to identify organisations.
type OrganizationIdentitiesRequest struct {
	OrganizationIDs []string `json:"organizationIds"`
}

// OrganizationIdentity is what the database holds to identify one organisation.
type OrganizationIdentity struct {
	OrganizationID   string  `json:"organizationId"`
	MoesifCompanyID  *string `json:"moesifCompanyId"`
	OrganizationName *string `json:"organizationName"`
	RegisteredEmail  *string `json:"registeredEmail"`
	// OwnerUserID resolves a cloud organisation's email.
	OwnerUserID *string `json:"ownerUserId"`
	// Region is the signup region (us, eu), which picks the Cloud that answers; nil when none.
	Region *string `json:"region"`
}

// OrganizationIdentitiesResponse lists the organisations that exist; unknown ids are absent.
type OrganizationIdentitiesResponse struct {
	Identities []OrganizationIdentity `json:"identities"`
}

// PatchOrganizationRequest is the body of PATCH /organizations/{id}.
//
// Lifecycle stage is deliberately absent: it belongs to the pairing. Ownership
// is organisation-level — one CS owner handles every pairing for a customer.
type PatchOrganizationRequest struct {
	ID      string  `json:"-"`
	OwnerID *string `json:"ownerId"`
}

// ---------------------------------------------------------------------------
// Playbook templates
// ---------------------------------------------------------------------------

// MinChecklistOptions is the fewest reasons a checklist may offer.
//
// One reason is a tick box wearing a costume — there would be nothing to choose
// between — and none could never be completed at all.
const MinChecklistOptions = 2

// ChecklistOption is one reason a CHECKLIST task offers.
//
// Code and Label are separate because labels get reworded: "not a business
// domain" becoming "personal email domain" must not orphan the history that
// counted it. Analysis groups on Code; the UI shows Label.
type ChecklistOption struct {
	Code  string `json:"code"`
	Label string `json:"label"`
}

// PlaybookTask is one task in a playbook template.
type PlaybookTask struct {
	ID          string        `json:"id"`
	Code        string        `json:"code"`
	Name        string        `json:"name"`
	Description *string       `json:"description"`
	SequenceNo  int           `json:"sequenceNo"`
	ValueType   TaskValueType `json:"valueType"`
	// Options are the reasons a CHECKLIST task offers, and are empty for every
	// other type.
	Options []ChecklistOption `json:"options"`
	Active  bool              `json:"active"`
	// IsBookend marks the reserved Initiate/Close tasks: not removable, not
	// reorderable, always BOOLEAN.
	IsBookend bool `json:"isBookend"`
}

// Playbook is a template scoped to a product, a lifecycle stage AND a kind.
//
// A PROGRESSIVE playbook
// carries a pairing to the next stage; a RECOVERY one restores its health
// without moving it; a SUSTAINING one keeps a healthy pairing steady where it
// is. Which kinds a pairing is offered depends on its health, so the three
// together — product, stage, type — decide exactly which pairings ever see
// this playbook.
type Playbook struct {
	ID             string         `json:"id"`
	Product        ProductRef     `json:"product"`
	Name           string         `json:"name"`
	Description    *string        `json:"description"`
	LifecycleStage LifecycleStage `json:"lifecycleStage"`
	StageName      string         `json:"stageName"`
	PlaybookType   PlaybookType   `json:"playbookType"`
	DisplayOrder   int            `json:"displayOrder"`
	Active         bool           `json:"active"`
	Tasks          []PlaybookTask `json:"tasks"`
	RunCount       int            `json:"runCount"`
	ActiveRuns     int            `json:"activeRuns"`
	CreatedOn      time.Time      `json:"createdOn"`
	UpdatedOn      time.Time      `json:"updatedOn"`
	// Passed through from entity-service. Nil for playbooks written before
	// attribution existed; UpdatedBy need not be the author.
	AuthoredBy *UserRef `json:"authoredBy"`
	UpdatedBy  *UserRef `json:"updatedBy"`
}

// PlaybookTaskInput is one desired task in a submitted task list.
type PlaybookTaskInput struct {
	Code        string        `json:"code"`
	Name        string        `json:"name"`
	Description *string       `json:"description"`
	ValueType   TaskValueType `json:"valueType"`
	// Options are required for CHECKLIST and must be absent otherwise. A code
	// left blank is derived from the label, the same way a task's is.
	Options []ChecklistOption `json:"options"`
}

// CreatePlaybookRequest is the body of POST /products/{product}/playbooks.
type CreatePlaybookRequest struct {
	ProductCode    string              `json:"-"`
	Name           string              `json:"name"`
	Description    *string             `json:"description"`
	LifecycleStage LifecycleStage      `json:"lifecycleStage"`
	PlaybookType   PlaybookType        `json:"playbookType"`
	Tasks          []PlaybookTaskInput `json:"tasks"`
}

// PatchPlaybookRequest updates playbook metadata. The task list is replaced
// through PUT /playbooks/{id}/tasks instead.
type PatchPlaybookRequest struct {
	ID             string          `json:"-"`
	Name           *string         `json:"name"`
	Description    *string         `json:"description"`
	LifecycleStage *LifecycleStage `json:"lifecycleStage"`
	PlaybookType   *PlaybookType   `json:"playbookType"`
	Active         *bool           `json:"active"`
}

// ReplacePlaybookTasksRequest replaces a playbook's task list.
//
// Runs already in flight are never touched: instances are copies, so a template
// edit reaches new runs only. That is the whole reconciliation policy — there is
// no plan/apply prompt, and no versioning to say which revision a run started
// from.
type ReplacePlaybookTasksRequest struct {
	PlaybookID string              `json:"-"`
	Tasks      []PlaybookTaskInput `json:"tasks"`
}

// ---------------------------------------------------------------------------
// Playbook execution
// ---------------------------------------------------------------------------

// RunTask is one task instance on one playbook run.
//
// It is a copy of the template task, not a reference, so editing a template can
// never silently rewrite work already recorded. Exactly one of BoolValue /
// NumberValue / TextValue / CheckedCodes is ever set, matching ValueType, and
// IsCompleted is generated from it by the database — a status and a value cannot
// disagree.
type RunTask struct {
	ID             string        `json:"id"`
	PlaybookRunID  string        `json:"playbookRunId"`
	PlaybookTaskID string        `json:"playbookTaskId"`
	Code           string        `json:"code"`
	Name           string        `json:"name"`
	Description    *string       `json:"description"`
	SequenceNo     int           `json:"sequenceNo"`
	ValueType      TaskValueType `json:"valueType"`
	BoolValue      *bool         `json:"boolValue"`
	NumberValue    *float64      `json:"numberValue"`
	TextValue      *string       `json:"textValue"`
	// Options are the reasons this task offers, copied from the template with
	// the rest of the task. CheckedCodes are the ones ticked. Both are empty
	// unless ValueType is CHECKLIST.
	Options      []ChecklistOption `json:"options"`
	CheckedCodes []string          `json:"checkedCodes"`
	IsCompleted  bool              `json:"isCompleted"`
	CompletedOn  *time.Time        `json:"completedOn"`
	CompletedBy  *UserRef          `json:"completedBy"`
	IsBookend    bool              `json:"isBookend"`
}

// PlaybookRun is one playbook running on one pairing.
type PlaybookRun struct {
	ID            string         `json:"id"`
	OrgPlatformID string         `json:"orgPlatformId"`
	PlaybookID    string         `json:"playbookId"`
	PlaybookName  string         `json:"playbookName"`
	Description   *string        `json:"description"`
	PlaybookStage LifecycleStage `json:"playbookStage"`
	PlaybookType  PlaybookType   `json:"playbookType"`
	RunStatus     RunStatus      `json:"runStatus"`
	TaskTotal     int            `json:"taskTotal"`
	TaskCompleted int            `json:"taskCompleted"`
	NextTaskName  *string        `json:"nextTaskName"`
	AddedBy       *UserRef       `json:"addedBy"`
	CreatedOn     time.Time      `json:"createdOn"`
	Tasks         []RunTask      `json:"tasks"`
}

// RunProgress rolls run and task counts up across one pairing.
type RunProgress struct {
	RunTotal      int `json:"runTotal"`
	RunActive     int `json:"runActive"`
	RunClosed     int `json:"runClosed"`
	TaskTotal     int `json:"taskTotal"`
	TaskCompleted int `json:"taskCompleted"`
}

// Note is one entry in a pairing's comment trail. Append-only.
type Note struct {
	ID        string    `json:"id"`
	Body      string    `json:"body"`
	Author    *UserRef  `json:"author"`
	CreatedOn time.Time `json:"createdOn"`

	// UpdatedOn is nil until the note is first edited, so "edited" is derived
	// rather than stored. The body it replaced is in plg_note_revision, keyed on
	// this note's ID — which is why the portal shows that ID beside the note.
	UpdatedOn *time.Time `json:"updatedOn"`
	UpdatedBy *UserRef   `json:"updatedBy"`
}

// UpdateNoteRequest is the body of PATCH /notes/{noteId}.
//
// Only the body may change. The author, the pairing and the created date are
// not the editor's to rewrite — an edit corrects what was said, not who said it
// or when.
type UpdateNoteRequest struct {
	ID   string `json:"-"`
	Body string `json:"body"`
}

// LifecycleEntry is one stage change on one pairing.
type LifecycleEntry struct {
	ID string `json:"id"`

	// The stage half. Nil on a row that recorded only a health change — the
	// timeline shows both kinds of event, and an entry says which one it was by
	// which half is populated.
	FromStage *LifecycleStage `json:"fromStage"`
	ToStage   *LifecycleStage `json:"toStage"`
	ToName    *string         `json:"toName"`

	// The health half. Nil on a row that recorded only a stage change.
	FromHealth *HealthState `json:"fromHealth"`
	ToHealth   *HealthState `json:"toHealth"`

	// The subscription half. Nil unless this row recorded a tier change.
	FromSubscription *SubscriptionTier `json:"fromSubscription"`
	ToSubscription   *SubscriptionTier `json:"toSubscription"`

	Reason    *string   `json:"reason"`
	ChangedBy *UserRef  `json:"changedBy"`
	ChangedOn time.Time `json:"changedOn"`
}

// ProductDetail is the product tab, in the order it renders.
type ProductDetail struct {
	OrgPlatformID    string     `json:"orgPlatformId"`
	OrganizationID   string     `json:"organizationId"`
	OrganizationName *string    `json:"organizationName"`
	MoesifCompanyID  *string    `json:"moesifCompanyId"`
	Product          ProductRef `json:"product"`

	// The lifecycle diagram — both axes.
	LifecycleStage LifecycleStage `json:"lifecycleStage"`
	StageName      string         `json:"stageName"`
	StageEnteredOn time.Time      `json:"stageEnteredOn"`

	// Health, with the same treatment the stage gets: the value, when it was
	// set, and by whom. An engineer sets it; nothing derives it.
	HealthState     HealthState `json:"healthState"`
	HealthEnteredOn time.Time   `json:"healthEnteredOn"`
	HealthUpdatedBy *UserRef    `json:"healthUpdatedBy"`

	// ApplicablePlaybookTypes are the kinds this pairing is currently offered,
	// which follows from its health. Sent rather than left to the caller so the
	// mapping lives in one place — see ApplicablePlaybookTypes.
	//
	// Plural since the SUSTAINING kind arrived: a healthy pairing is offered
	// both progressive and sustaining work.
	ApplicablePlaybookTypes []PlaybookType `json:"applicablePlaybookTypes"`

	// CarriesPlaybooks is now "does a playbook of the applicable kind actually
	// exist here", not "is this stage on a path". Every stage carries playbooks
	// in principle; the useful question is whether anyone has authored one.
	CarriesPlaybooks bool `json:"carriesPlaybooks"`

	// The registration metadata tile.
	RegisteredOn    time.Time `json:"registeredOn"`
	RegisteredEmail *string   `json:"registeredEmail"`

	// The third axis, with the provenance the other two carry. Nil until
	// somebody records a tier — there is no subscription feed, so absent means
	// "nobody has said", not "free".
	SubscriptionTier      *SubscriptionTier `json:"subscriptionTier"`
	SubscriptionEnteredOn *time.Time        `json:"subscriptionEnteredOn"`
	SubscriptionUpdatedBy *UserRef          `json:"subscriptionUpdatedBy"`
	TrialEndDate          *time.Time        `json:"trialEndDate"`
	TrialExtendedDate     *time.Time        `json:"trialExtendedDate"`
	// CurrentPeriodEndDate is whichever of the two dates the CURRENT tier makes
	// live, resolved in SQL by plg_current_period_end_date so the rule has one
	// home. NULL on FREE, SUSPENDED and PAYG, which have no period that ends.
	CurrentPeriodEndDate *time.Time `json:"currentPeriodEndDate"`

	// Acknowledgement.
	AcknowledgedOn *time.Time `json:"acknowledgedOn"`
	AcknowledgedBy *UserRef   `json:"acknowledgedBy"`
	IsNew          bool       `json:"isNew"`

	// Playbook cards, plus what is available to add at this stage.
	Runs               []PlaybookRun `json:"runs"`
	Progress           RunProgress   `json:"progress"`
	AvailablePlaybooks []Playbook    `json:"availablePlaybooks"`

	// The comment trail, and this pairing's stage history. What the customer is
	// trying to build is recorded in the trail: dated, append-only, and able to
	// change without erasing what was understood before.
	Notes            []Note           `json:"notes"`
	LifecycleHistory []LifecycleEntry `json:"lifecycleHistory"`
}

// PatchOrgPlatformRequest updates one pairing. Every field is optional; at least
// one is required.
type PatchOrgPlatformRequest struct {
	OrganizationID string `json:"-"`
	ProductCode    string `json:"-"`

	// ExpectedStage is the stage the caller believed was current when it
	// decided to make this change. Sent as a precondition: the update applies
	// only while it still holds. Nil means "set it regardless" — a blind write.
	ExpectedStage *LifecycleStage `json:"expectedStage"`

	LifecycleStage *LifecycleStage `json:"lifecycleStage"`

	// Reason explains whichever axis moved, and is required whenever one does.
	//
	// One field rather than one per axis, because the history table has one
	// reason column: a request that moved two
	// axes at once would write the same sentence on both rows, which is the
	// honest outcome and not one the UI can produce — each axis has its own
	// Save button and sends its own request.
	Reason *string `json:"reason"`

	// HealthState moves the second axis. Independent of the stage: a request may
	// change either, both or neither, and a health change carries the same
	// reason field because "why" matters as much for going at-risk as for
	// moving stage.
	HealthState            *HealthState      `json:"healthState"`
	SubscriptionTier       *SubscriptionTier `json:"subscriptionTier"`
	TrialEndDate           *string           `json:"trialEndDate"`
	ClearTrialEndDate      bool              `json:"clearTrialEndDate"`
	TrialExtendedDate      *string           `json:"trialExtendedDate"`
	ClearTrialExtendedDate bool              `json:"clearTrialExtendedDate"`
}

// AttachPlaybookRequest adds a playbook to a pairing and copies its tasks.
type AttachPlaybookRequest struct {
	OrganizationID string `json:"-"`
	ProductCode    string `json:"-"`
	PlaybookID     string `json:"playbookId"`
}

// PatchRunTaskRequest records a task's value.
//
// Sending a value is what completes the task — there is no separate tick to
// forget. ClearValue exists because a JSON null cannot distinguish "not
// supplied" from "cleared".
type PatchRunTaskRequest struct {
	ID          string   `json:"-"`
	BoolValue   *bool    `json:"boolValue"`
	NumberValue *float64 `json:"numberValue"`
	TextValue   *string  `json:"textValue"`
	// CheckedCodes is the complete set of ticked reasons, not a delta. Sending
	// the whole set makes the call idempotent and means two engineers ticking at
	// once cannot interleave into a state neither chose.
	//
	// An empty array is a cleared task, which is why it is a pointer: a nil
	// slice means "not supplied" and an empty one means "none of them".
	CheckedCodes *[]string `json:"checkedCodes"`
	ClearValue   bool      `json:"clearValue"`
}

// CreateNoteRequest appends to a pairing's comment trail.
type CreateNoteRequest struct {
	OrganizationID string `json:"-"`
	ProductCode    string `json:"-"`
	Body           string `json:"body"`
}

// ---------------------------------------------------------------------------
// Registrations — the New Registrations panel
// ---------------------------------------------------------------------------

// RegistrationItem is one organisation with registrations awaiting
// acknowledgement. Platforms lists them, newest first; the top-level pairing
// fields are the newest one's.
type RegistrationItem struct {
	OrgPlatformID    string                 `json:"orgPlatformId"`
	OrganizationID   string                 `json:"organizationId"`
	OrganizationName *string                `json:"organizationName"`
	MoesifCompanyID  *string                `json:"moesifCompanyId"`
	Product          ProductRef             `json:"product"`
	RegisteredEmail  *string                `json:"registeredEmail"`
	RegisteredName   *string                `json:"registeredName"`
	RegisteredOn     time.Time              `json:"registeredOn"`
	LifecycleStage   LifecycleStage         `json:"lifecycleStage"`
	StageName        string                 `json:"stageName"`
	Owner            *UserRef               `json:"owner"`
	Platforms        []RegistrationPlatform `json:"platforms"`
}

// RegistrationPlatform is one of an organisation's listed registrations.
type RegistrationPlatform struct {
	OrgPlatformID  string         `json:"orgPlatformId"`
	Product        ProductRef     `json:"product"`
	RegisteredOn   time.Time      `json:"registeredOn"`
	LifecycleStage LifecycleStage `json:"lifecycleStage"`
	StageName      string         `json:"stageName"`
	IsNew          bool           `json:"isNew"`
}

// Dashboard drill-down dimensions: one per clickable overview chart.
const (
	DrilldownRegion              = "region"
	DrilldownEntryProduct        = "entryProduct"
	DrilldownActivatedProduct    = "activatedProduct"
	DrilldownUTMCampaign         = "utmCampaign"
	DrilldownEmailClass          = "emailClassification"
	DrilldownQualification       = "qualification"
	DrilldownQualifiedByCampaign = "qualifiedByCampaign"
	DrilldownTrend               = "registrationTrend"
)

// DashboardDrilldownRequest is the body of POST /analytics/dashboard/registrations:
// the registrations behind one chart segment. Label is the segment's raw label
// as the dashboard returned it, not the one shown on screen.
type DashboardDrilldownRequest struct {
	Dimension  string     `json:"dimension"`
	Label      string     `json:"label"`
	Outcome    string     `json:"outcome"`
	Series     string     `json:"series"`
	From       string     `json:"from"`
	To         string     `json:"to"`
	Pagination Pagination `json:"pagination"`
}

// DrilldownRegistration is one row of a drill-down table.
type DrilldownRegistration struct {
	OrgPlatformID       string         `json:"orgPlatformId"`
	OrganizationID      string         `json:"organizationId"`
	MoesifCompanyID     *string        `json:"moesifCompanyId"`
	Product             ProductRef     `json:"product"`
	RegisteredOn        time.Time      `json:"registeredOn"`
	LifecycleStage      LifecycleStage `json:"lifecycleStage"`
	StageName           string         `json:"stageName"`
	Region              *string        `json:"region"`
	UTMCampaign         *string        `json:"utmCampaign"`
	EmailClassification *string        `json:"emailClassification"`
	EligibilityOutcome  *string        `json:"eligibilityOutcome"`
}

// DashboardDrilldownResponse is one page of a drill-down.
type DashboardDrilldownResponse struct {
	Registrations []DrilldownRegistration `json:"registrations"`
	Total         int                     `json:"total"`
	Limit         int                     `json:"limit"`
	Offset        int                     `json:"offset"`
}

// SearchRegistrationsRequest is the body of POST /registrations/search.
type SearchRegistrationsRequest struct {
	UnacknowledgedOnly bool                      `json:"unacknowledgedOnly"`
	Filters            OrganizationSearchFilters `json:"filters"`
	Pagination         Pagination                `json:"pagination"`
}

// SearchRegistrationsResponse is the paged registration list.
type SearchRegistrationsResponse struct {
	Registrations []RegistrationItem `json:"registrations"`
	Total         int                `json:"total"`
	Limit         int                `json:"limit"`
	Offset        int                `json:"offset"`
}

// RegistrationVolumeTrendRequest is the body of POST
// /registrations/volume-trend: the registrations the search's filters select,
// counted by registration day over a window, the case volume trend's window.
// Days is the trailing window ending today (30 when nothing is set); StartDate,
// EndDate and Bucket ("day", "week" or "month") are a fixed one. entity-service
// checks the window and its limits.
type RegistrationVolumeTrendRequest struct {
	UnacknowledgedOnly bool                      `json:"unacknowledgedOnly"`
	Filters            OrganizationSearchFilters `json:"filters"`
	Days               int                       `json:"days,omitempty"`
	StartDate          string                    `json:"startDate,omitempty"`
	EndDate            string                    `json:"endDate,omitempty"`
	Bucket             string                    `json:"bucket,omitempty"`
}

// VolumeTrendPoint is one day, or one bucket from Date to EndDate.
type VolumeTrendPoint struct {
	Date    string `json:"date"`
	EndDate string `json:"endDate,omitempty"`
	Count   int    `json:"count"`
}

// VolumeTrendSeries is one named line of a VolumeTrendResponse.
type VolumeTrendSeries struct {
	Label  string             `json:"label"`
	Points []VolumeTrendPoint `json:"points"`
}

// VolumeTrendResponse answers POST /registrations/volume-trend in the case
// volume trend's shape, with one series, "Registered". StartDate, EndDate and
// Bucket echo a fixed window, and are absent for the trailing one.
type VolumeTrendResponse struct {
	Days      int                 `json:"days"`
	StartDate string              `json:"startDate,omitempty"`
	EndDate   string              `json:"endDate,omitempty"`
	Bucket    string              `json:"bucket,omitempty"`
	Series    []VolumeTrendSeries `json:"series"`
}

// AcknowledgeRequest claims a pairing. Acknowledging also assigns the
// organisation's CS owner, since ownership is organisation-level.
type AcknowledgeRequest struct {
	OrgPlatformID string  `json:"-"`
	OwnerID       *string `json:"ownerId"`
}

// ---------------------------------------------------------------------------
// Work queue
// ---------------------------------------------------------------------------

// QueueReason says why a pairing is in the work queue.
//
// Derived, never stored, so it cannot disagree with the runs it describes.
type QueueReason string

// Queue reasons.
const (
	// There is deliberately no "finished" reason. A pairing with everything
	// closed and nothing left to attach LEAVES the queue rather than sitting on
	// it — see plg_work_queue_v's WHERE clause.
	//
	// Old doc, kept for one release so a reader meeting the name knows where it
	// went:
	ReasonNoPlaybook QueueReason = "NO_PLAYBOOK"
	// ReasonNotStarted — a playbook is attached but nobody has ticked Initiate.
	ReasonNotStarted QueueReason = "NOT_STARTED"
	// ReasonInProgress — at least one playbook is running.
	ReasonInProgress QueueReason = "IN_PROGRESS"
)

// QueueReasonOrder is the order the queue surfaces them in: what is waiting on a
// decision before what is already moving.
var QueueReasonOrder = []QueueReason{
	ReasonNoPlaybook, ReasonNotStarted, ReasonInProgress,
}

// ValidQueueReason is the allow-list checked in the service layer.
var ValidQueueReason = map[QueueReason]bool{
	ReasonNoPlaybook: true,
	ReasonNotStarted: true, ReasonInProgress: true,
}

// WorkQueueItem is one organisation+platform pairing needing attention.
//
// The unit is the pairing, not the playbook run: a pairing enters the queue when
// it is acknowledged and leaves when it reaches a stage carrying no playbooks.
// Whose queue it is comes from the organisation's owner, read at query time —
// so reassigning a customer moves all of its pairings at once.
type WorkQueueItem struct {
	// Health, on every row. An at-risk pairing is the most valuable thing in the
	// queue and the list has to be able to say so without a second query.
	HealthState     HealthState `json:"healthState"`
	HealthEnteredOn time.Time   `json:"healthEnteredOn"`

	OrgPlatformID    string         `json:"orgPlatformId"`
	OrganizationID   string         `json:"organizationId"`
	OrganizationName *string        `json:"organizationName"`
	MoesifCompanyID  *string        `json:"moesifCompanyId"`
	Product          ProductRef     `json:"product"`
	CurrentStage     LifecycleStage `json:"currentStage"`
	StageName        string         `json:"stageName"`
	Reason           QueueReason    `json:"reason"`

	// RunActive, RunTotal and the task counts describe the whole pairing, not
	// one run.
	RunActive     int `json:"runActive"`
	RunTotal      int `json:"runTotal"`
	TaskCompleted int `json:"taskCompleted"`
	TaskTotal     int `json:"taskTotal"`
	// AvailablePlaybooks is how many could still be added at this stage.
	AvailablePlaybooks int `json:"availablePlaybooks"`

	// The running playbook and its next open task, when something is running.
	PlaybookID   *string `json:"playbookId"`
	PlaybookName *string `json:"playbookName"`
	NextTaskCode *string `json:"nextTaskCode"`
	NextTaskName *string `json:"nextTaskName"`

	Owner *UserRef `json:"owner"`
	// AcknowledgedBy is who triaged this pairing. Often but not always the
	// owner: acknowledging an already-owned customer records you without
	// reassigning them, so this answers "who picked this up" where Owner
	// answers "whose work is it now".
	AcknowledgedBy *UserRef   `json:"acknowledgedBy"`
	AcknowledgedOn *time.Time `json:"acknowledgedOn"`
	RegisteredOn   time.Time  `json:"registeredOn"`
}

// StageTile is one tile: how many pairings sit at one stage for one product.
//
// Product and stage together partition the queue — every pairing has exactly one
// of each — so the tiles sum to the list total. Grouping by playbook did not:
// a pairing with two playbooks running counted twice, and one with none counted
// nowhere.
type StageTile struct {
	LifecycleStage LifecycleStage `json:"lifecycleStage"`
	StageName      string         `json:"stageName"`
	Pairings       int            `json:"pairings"`
	// AtRisk is how many of those pairings are in trouble. A tile saying
	// "12 pairings, 4 at risk" tells an engineer where to start; one saying
	// only "12" does not.
	AtRisk int `json:"atRisk"`
	// The reason breakdown within the tile, so a tile says what kind of work it
	// holds and not merely how much.
	NoPlaybook int `json:"noPlaybook"`
	NotStarted int `json:"notStarted"`
	InProgress int `json:"inProgress"`
}

// ProductQueueGroup is the tiles for one product.
type ProductQueueGroup struct {
	Product  ProductRef  `json:"product"`
	Pairings int         `json:"pairings"`
	Tiles    []StageTile `json:"tiles"`
}

// WorkQueueFilters narrows the queue. These are exactly the four the requirement
// names, plus the owner filter.
//
// OwnerIDs is a slice like every other filter here, and there is no "mine"
// shortcut: the BFF resolves the caller to an id and sends a one-element
// OwnerIDs. entity-service has no notion of "me", which is the point of leaving
// identity in the BFF.
type WorkQueueFilters struct {
	// HealthStates narrows to healthy or at-risk pairings. Like product and
	// stage — and unlike reason — it narrows the TILES as well as the list,
	// because "show me what is at risk" is a different queue, not a subset of
	// the one on screen.
	HealthStates    []HealthState
	OwnerIDs        []string
	OrganizationIDs []string
	ProductCodes    []string
	// LifecycleStages is what a tile click narrows by, alongside the product.
	LifecycleStages []LifecycleStage
	Reasons         []QueueReason
	PlaybookIDs     []string
	TaskCodes       []string
}

// WorkQueueResponse groups the per-product tiles and the pairing list.
type WorkQueueResponse struct {
	ProductGroups []ProductQueueGroup `json:"productGroups"`
	Items         []WorkQueueItem     `json:"items"`
	Total         int                 `json:"total"`
	// ByReason counts the whole queue by reason, so the header can say what kind
	// of work is waiting without the client summing the tiles.
	ByReason map[QueueReason]int `json:"byReason"`
}

// ---------------------------------------------------------------------------
// Analytics
// ---------------------------------------------------------------------------

// AnalyticsRange bounds every analytics query.
type AnalyticsRange struct {
	From *time.Time
	To   *time.Time
}

// CountByLabel is a generic labelled count used by every breakdown chart.
type CountByLabel struct {
	Label string `json:"label"`
	Count int    `json:"count"`
}

// TimeBucketSeries is one named series across shared time buckets.
type TimeBucketSeries struct {
	Label  string `json:"label"`
	Counts []int  `json:"counts"`
}

// TimeSeries is a set of series sharing one bucket axis.
type TimeSeries struct {
	Buckets []string           `json:"buckets"`
	Series  []TimeBucketSeries `json:"series"`
}

// DashboardSummary is the three headline tiles, plus counts other pages read
// from the same payload.
type DashboardSummary struct {
	TotalOrganizations int `json:"totalOrganizations"`
	// TotalRegistrations counts pairings, not registration rows — a registration
	// is unique to the organisation+product combination.
	TotalRegistrations int `json:"totalRegistrations"`
	// NewRegistrations is never period-scoped: a backlog that disappears because
	// someone narrowed the date range is a backlog nobody clears.
	NewRegistrations int `json:"newRegistrations"`
	// PairingsNeedingAttention is the work queue's own count, read from the same
	// view — so the dashboard tile and the page it links to always agree. Not
	// period-scoped, for the same reason NewRegistrations is not.
	PairingsNeedingAttention int `json:"pairingsNeedingAttention"`
	TrialsEndingSoon         int `json:"trialsEndingSoon"`
	// UnresolvedIngestFailures is passed through from entity-service. See that
	// repo's own DashboardSummary for what it counts and why it is not
	// period-scoped.
	UnresolvedIngestFailures int `json:"unresolvedIngestFailures"`
}

// DashboardAnalytics is the single payload the dashboard consumes.
type DashboardAnalytics struct {
	Summary                       DashboardSummary `json:"summary"`
	RegistrationsByProduct        []CountByLabel   `json:"registrationsByProduct"`
	RegistrationsByLifecycleStage []CountByLabel   `json:"registrationsByLifecycleStage"`
	SubscriptionMix               []CountByLabel   `json:"subscriptionMix"`
	RegistrationsOverTime         TimeSeries       `json:"registrationsOverTime"`
	// RegistrationsByEntryProduct counts each organisation once, under its earliest registration's product.
	RegistrationsByEntryProduct []CountByLabel `json:"registrationsByEntryProduct"`
	// ActivationsByProduct counts, per product, the organisations that first opened its
	// console in the period.
	ActivationsByProduct []CountByLabel `json:"activationsByProduct"`
	// UTMCampaigns counts entry registrations by the utm_campaign of the landing URL.
	UTMCampaigns []CountByLabel `json:"utmCampaigns"`
	// RegistrationsByRegion counts entry registrations by the region they were registered in.
	RegistrationsByRegion []CountByLabel `json:"registrationsByRegion"`
	// EmailClassification counts entry registrations by the owner's email classification.
	EmailClassification []CountByLabel `json:"emailClassification"`
	// QualificationOverview counts entry registrations by eligibility outcome.
	QualificationOverview []CountByLabel `json:"qualificationOverview"`
	// QualifiedByCampaign breaks the outcomes down by utm_campaign, entry registrations only;
	// campaigns past the 10th are added together as OTHER.
	QualifiedByCampaign []CampaignQualification `json:"qualifiedByCampaign"`
}

// CampaignQualification is one utm_campaign's registrations by eligibility outcome.
type CampaignQualification struct {
	Label       string `json:"label"`
	Eligible    int    `json:"eligible"`
	Monitor     int    `json:"monitor"`
	Excluded    int    `json:"excluded"`
	NotAssessed int    `json:"notAssessed"`
	Total       int    `json:"total"`
}

// ---------------------------------------------------------------------------
// The write contract
//
// The portal spans two services, so a write cannot hold a `SELECT … FOR UPDATE`
// across the read, the decision and the write: the BFF reads, decides, and by
// the time it writes another engineer may have moved the row.
//
// So every guarded write carries the precondition the BFF decided against, and
// entity-service applies it as a WHERE clause inside one transaction. The
// answer is a row count, not a success flag — `RowsAffected: 0` means the
// precondition no longer held, and it is the BFF's job to decide whether that
// is a 409, a 403 or a no-op. This layer does not know, which is deliberate:
// the rule is the BFF's, only the atomicity is ours.
//
// See plg-docs/ENTITY-SERVICE-CONTRACT.md for the endpoint each of these serves.
// ---------------------------------------------------------------------------

// WriteResult is the answer to a guarded write that has nothing to report but
// whether it landed.
//
// RowsAffected is deliberately not a bool. A caller that wants "did it work"
// can test `> 0`, but a caller replacing a task set wants the count, and one
// shape for both means no endpoint has to invent its own.
type WriteResult struct {
	RowsAffected int `json:"rowsAffected"`
}

// Applied reports whether a guarded write's precondition still held.
func (r WriteResult) Applied() bool { return r.RowsAffected > 0 }

// AcknowledgeResult answers POST /plg/registrations/{orgPlatformId}/acknowledge.
//
// The identifiers come back because the BFF's own response is a whole
// ProductDetail, and it needs to know which pairing to reload — it cannot read
// them off a row it never locked.
type AcknowledgeResult struct {
	RowsAffected   int    `json:"rowsAffected"`
	OrganizationID string `json:"organizationId"`
	ProductCode    string `json:"productCode"`
}

// Applied reports whether the registration was still unacknowledged.
func (r AcknowledgeResult) Applied() bool { return r.RowsAffected > 0 }

// PatchPairingResult answers PATCH /plg/pairings/{orgPlatformId}.
//
// CurrentStage is the stage after the write, so a BFF that lost the race can
// tell the caller what the stage actually is rather than only that it moved.
type PatchPairingResult struct {
	RowsAffected int            `json:"rowsAffected"`
	CurrentStage LifecycleStage `json:"currentStage"`
}

// Applied reports whether the expected stage still held.
func (r PatchPairingResult) Applied() bool { return r.RowsAffected > 0 }

// AttachPlaybookResult answers POST /plg/pairings/{orgPlatformId}/playbook-runs.
//
// AlreadyAttached and a zero RowsAffected are different outcomes and must not
// be conflated: the first is success (attaching is idempotent), the second
// means the playbook was not active and the BFF should answer 400.
type AttachPlaybookResult struct {
	RowsAffected    int    `json:"rowsAffected"`
	PlaybookRunID   string `json:"playbookRunId"`
	AlreadyAttached bool   `json:"alreadyAttached"`
}

// CreatePlaybookResult answers POST /plg/playbooks.
type CreatePlaybookResult struct {
	PlaybookID string `json:"playbookId"`
}

// ---------------------------------------------------------------------------
// Users
//
// PLG does not own the users table — entity-service does, and after the merge
// it is the same table csm-portal reads. So the slice exposes a search over it
// rather than any way to write one: the CS team is administered elsewhere.
// ---------------------------------------------------------------------------

// UserSearchFilters narrows POST /plg/users/search.
//
// Emails is how the BFF resolves the caller. It is a filter rather than a
// dedicated by-email endpoint because it is also how the owner pickers work,
// and one query serving both means one place where "which engineers exist" is
// answered.
type UserSearchFilters struct {
	IDs       []string `json:"ids"`
	Emails    []string `json:"emails"`
	UserTypes []string `json:"userTypes"`
	// Active filters on users.active. Nil means "either", which the owner
	// pickers never want and an attribution lookup always does: a note written
	// by someone who has since left must still render their name.
	Active *bool `json:"active"`
	// Search matches a fragment of the name or email, case-insensitively. Empty
	// means the default page, which is what an owner picker opens with.
	Search string `json:"search"`
}

// SearchUsersRequest is the body of POST /plg/users/search.
type SearchUsersRequest struct {
	Filters    UserSearchFilters `json:"filters"`
	Pagination Pagination        `json:"pagination"`
}

// SearchUsersResponse is the reply to POST /plg/users/search.
type SearchUsersResponse struct {
	Users  []UserRef `json:"users"`
	Total  int       `json:"total"`
	Limit  int       `json:"limit"`
	Offset int       `json:"offset"`
}

// ---------------------------------------------------------------------------
// The work-queue search body
// ---------------------------------------------------------------------------

// WorkQueueSearchFilters is WorkQueueFilters with JSON tags.
//
// A separate type rather than tags on WorkQueueFilters, because the two are
// genuinely different things: WorkQueueFilters is the internal shape the
// repository builds SQL from, and this is the wire shape.
//
// It is a POST body for the same reason every other multi-filter search in
// entity-service is: eight repeatable dimensions do not belong in a query
// string, and `POST …/search` is the convention this slice is merging into.
type WorkQueueSearchFilters struct {
	HealthStates    []HealthState    `json:"healthStates"`
	OwnerIDs        []string         `json:"ownerIds"`
	OrganizationIDs []string         `json:"organizationIds"`
	ProductCodes    []string         `json:"productCodes"`
	LifecycleStages []LifecycleStage `json:"lifecycleStages"`
	Reasons         []QueueReason    `json:"reasons"`
	PlaybookIDs     []string         `json:"playbookIds"`
	TaskCodes       []string         `json:"taskCodes"`
}

// ToFilters converts the wire shape to the repository's.
func (f WorkQueueSearchFilters) ToFilters() WorkQueueFilters {
	return WorkQueueFilters{
		HealthStates:    f.HealthStates,
		OwnerIDs:        f.OwnerIDs,
		OrganizationIDs: f.OrganizationIDs,
		ProductCodes:    f.ProductCodes,
		LifecycleStages: f.LifecycleStages,
		Reasons:         f.Reasons,
		PlaybookIDs:     f.PlaybookIDs,
		TaskCodes:       f.TaskCodes,
	}
}

// SearchWorkQueueRequest is the body of POST /plg/work-queue/search.
//
// No Pagination field, deliberately. The whole queue comes back capped at 500
// rows, with the tiles computed over that same set and the frontend filtering
// and grouping from there. Adding pagination would change what the tiles mean —
// they count the queue, not the page — so it is left out rather than
// half-added.
type SearchWorkQueueRequest struct {
	Filters WorkQueueSearchFilters `json:"filters"`
}

// RunTaskShape is a task instance's declared type and the option codes it
// offers, with no value attached.
//
// Exists so the BFF can reject a value the task cannot hold — "this task is a
// tick box; send boolValue" — before attempting a write. That message is a PLG
// rule and stayed in the BFF, but the shape it needs is data, and data lives
// here. Returning just the shape rather than the whole task keeps the check one
// small read instead of loading a pairing.
type RunTaskShape struct {
	ValueType   TaskValueType `json:"valueType"`
	OptionCodes []string      `json:"optionCodes"`
}

// PairingLocation is the organisation and product a pairing id belongs to.
//
// The portal addresses a pairing as org+product everywhere, but a few routes
// carry only the pairing's own id — an acknowledgement, a task, a note. This
// turns one into the other so the caller can reload the tab it just changed.
type PairingLocation struct {
	OrganizationID string `json:"organizationId"`
	ProductCode    string `json:"productCode"`
}

// ---------------------------------------------------------------------------
// Company identity — the portal's reveal (BFF only; not mirrored)
// ---------------------------------------------------------------------------

// IdentitySource says where a revealed name and email came from.
type IdentitySource string

const (
	// IdentityFromDatabase is a name and email stored at ingest (Moesif).
	IdentityFromDatabase IdentitySource = "DATABASE"
	// IdentityFromCloud is a name and email read from the Cloud API.
	IdentityFromCloud IdentitySource = "CLOUD"
	// IdentityUnresolved: no company id, or the cloud has no such organisation.
	IdentityUnresolved IdentitySource = "UNRESOLVED"
	// IdentityFailed: the cloud could not be asked; retry.
	IdentityFailed IdentitySource = "FAILED"
)

// ResolveCompaniesRequest asks for the identity of up to 50 organisations.
type ResolveCompaniesRequest struct {
	OrganizationIDs []string `json:"organizationIds"`
}

// CompanyIdentity is one organisation's revealed identity.
type CompanyIdentity struct {
	OrganizationID   string         `json:"organizationId"`
	CompanyID        *string        `json:"companyId"`
	OrganizationName *string        `json:"organizationName"`
	Email            *string        `json:"email"`
	Source           IdentitySource `json:"source"`
}

// ResolveCompaniesResponse lists the organisations that exist; unknown ids are absent.
type ResolveCompaniesResponse struct {
	Identities []CompanyIdentity `json:"identities"`
}
