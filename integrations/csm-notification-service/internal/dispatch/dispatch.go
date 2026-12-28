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

// Package dispatch is the consumer side of the event bus: it turns a
// published events.Envelope back into an actual notification send, by
// rendering the matching HTML template (internal/notifications) and calling
// the matching channel client.
package dispatch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/redis/go-redis/v9"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/abtalerts"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/chataudience"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/entity"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/escalation"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/eventbus"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/inlineimages"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/recipientlinks"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/scim"
)

// emailSender abstracts notifications.EmailClient for testability.
type emailSender interface {
	SendEmail(ctx context.Context, to, cc, bcc, replyTo []string, subject, htmlBody string, attachments []notifications.EmailAttachment) error
	// SendEmailFrom sends with an explicit sender; "" means the client's
	// own FromAddress. Lets the onboarding invitation use its own sender
	// without a second client and token cache.
	SendEmailFrom(ctx context.Context, from string, to, cc, bcc, replyTo []string, subject, htmlBody string, attachments []notifications.EmailAttachment) error
	// FromAddress is needed by a handler that BCCs its audience: the email
	// service requires a non-empty To, and the sender is the only address that
	// is always valid and discloses nothing.
	FromAddress() string
}

// googleChatSender abstracts notifications.GoogleChatClient for testability.
// Every method's first parameter is a Chat audience key (see
// internal/chataudience) — case.created/case.acknowledged/
// case.severity_changed all resolve it to the fixed
// chataudience.IncidentMonitor audience below; there is no product-based
// routing left in this service. incident.* cards go to the assignment group's
// own space (notifications.IncidentAudience, from INCIDENT_CHAT_SPACES).
type googleChatSender interface {
	SendCaseCreatedAlert(ctx context.Context, audience, severityLabel, severityColor, caseNumber, wso2CaseID, productName, title, team, caseLink string) error
	SendSecurityReportAnalysisAlert(ctx context.Context, audience, caseNumber, wso2CaseID, productName, title, team, caseLink string) error
	SendCaseAcknowledgedAlert(ctx context.Context, audience, severityLabel, severityColor, caseNumber, wso2CaseID, caseLink, acknowledgerName string) error
	SendSecurityReportAnalysisAcknowledgedAlert(ctx context.Context, audience, caseNumber, wso2CaseID, caseLink, acknowledgerName string) error
	SendSeverityChangedAlert(ctx context.Context, audience, oldSeverityLabel, oldSeverityColor, newSeverityLabel, newSeverityColor, caseNumber, wso2CaseID, productName, title, team, caseLink string) error
	SendFrustrationAlert(ctx context.Context, audience, caseNumber, wso2CaseID, productName, reason string, frustrationLevel float64, caseLink string) error
	// The sr.* cards route to the SR's SRE team (sreTeamName) as the
	// audience -- see handleSRCreated.
	SendSRCreatedAlert(ctx context.Context, audience string, a notifications.SRCreatedAlert) error
	SendSRAcknowledgedAlert(ctx context.Context, audience string, a notifications.SRAcknowledgedAlert) error
	SendSRCustomerCommentAlert(ctx context.Context, audience string, a notifications.SRCustomerCommentAlert) error
	// The incident.* cards route to the incident's assignment group (incidentAudience).
	SendIncidentCreatedAlert(ctx context.Context, audience string, a notifications.IncidentCreatedAlert) error
	SendIncidentAssignedAlert(ctx context.Context, audience string, a notifications.IncidentAssignedAlert) error
	// SendABTCaseAlert posts to an ABT case alert rule's space (an
	// abtalerts.AudiencePrefix audience).
	SendABTCaseAlert(ctx context.Context, audience string, a notifications.ABTCaseAlert) error
	// HasAudienceSpace answers "does this team have a configured Chat
	// space" — checkFrustration's own chataudience.Resolve call needs it,
	// same as internal/slaengine's identical use for SLA breach alerts, and
	// the sr.* handlers check it before claiming anything (srAudience).
	HasAudienceSpace(audience string) bool
}

// escalationDetector abstracts escalation.Client for testability — the one
// call handleCommentAdded's frustration-detection step makes, to the
// existing ai-escalate-comment-detector service.
type escalationDetector interface {
	DetectEscalation(ctx context.Context, caseID, caseNumber, product, comment string) (escalation.Result, error)
}

// slaEngineService abstracts internal/slaengine.Engine for testability — the
// first three triggers keep SLA tracking current: a new case registers its
// clocks, a status change pauses/resumes/completes them, and a qualifying
// support-engineer reply completes the response clock early. Each of those
// three calls is best-effort from this dispatcher's own point of view, same
// posture as every other independent reaction in this file (a Chat/email
// failure never fails the whole Handle call) — slaengine.Engine itself
// already logs their failures and never returns an error to call sites, so
// there is nothing for this dispatcher to join/propagate for them.
type slaEngineService interface {
	RegisterClocks(ctx context.Context, caseID, priority string, createdAt time.Time, caseNumber, wso2CaseID, caseTitle, caseType, engagementType, product, team string)
	ApplyStateEffects(ctx context.Context, caseID, newStatus string)
	CompleteResponseClock(ctx context.Context, caseID string)
	// PauseWorkaroundClock is called from handleWorkaroundProvided — the one
	// trigger here that is NOT best-effort: unlike the three above, a lost
	// pause signal has to wait for ApplyStateEffects/RecalculateFromEntity to
	// next re-derive it from entity-service, rather than being
	// re-established by this same trigger firing again (see
	// PauseWorkaroundClock's own doc comment), so its error is returned and
	// propagated, failing the record so eventbus.Consumer retries it instead
	// of silently acknowledging a pause that was never actually applied.
	PauseWorkaroundClock(ctx context.Context, caseID string) error
	// RecalculateFromEntity is called from handleSLARecalculationRequested,
	// in its own detached goroutine — see that handler's own doc comment.
	RecalculateFromEntity(ctx context.Context) error
	// ReviseClocks is called from handleSeverityChanged — see that method's
	// own doc comment.
	ReviseClocks(ctx context.Context, caseID, priority, caseNumber, wso2CaseID, caseTitle, product, team, newType, newEngagementType string)
	// RegisterIncidentClocks is called from handleIncidentCreated and
	// handleIncidentPriorityElevated -- see slaengine.Engine's own doc comment.
	RegisterIncidentClocks(ctx context.Context, incidentID, priority string, createdAt time.Time, number, title, assignmentGroup, service string)
}

// callSender abstracts notifications.TwilioClient's MakeCall for testability.
type callSender interface {
	MakeCall(ctx context.Context, to, message string) (notifications.Call, error)
}

// linkResolver abstracts recipientlinks.Resolver for testability.
type linkResolver interface {
	ResolveLinks(ctx context.Context, emails []string, projectID, caseID string) ([]recipientlinks.RecipientLink, error)
	CSMLink(caseID string) string
	// CustomerLink is the customer portal's case link, for an event that
	// already names its customer recipients.
	CustomerLink(projectID, caseID string) string
	ChangeRequestLink(audience, changeRequestID, projectID string) string
	OutageLink(outageID string) string
	// ProjectLink is a project's page in the CSM portal.
	ProjectLink(projectID string) string
	// ApprovalLink is an approval request's page in the CSM portal.
	ApprovalLink(approvalID string) string
	// PortalHomeLink is a portal's start page ("customer" or "csm"), where a
	// banner is shown.
	PortalHomeLink(audience string) string
	ServiceRequestLink(caseID string) string
	IncidentLink(incidentID string) string
	// IsCustomer classifies a single email as external (customer) vs
	// internal — handleCommentAdded's frustration-detection gate.
	IsCustomer(ctx context.Context, email string) (bool, error)
}

// identityProvisioner abstracts scim.Client for testability — the one
// operation project_contact.invited's identity step needs.
type identityProvisioner interface {
	EnsureExternalUser(ctx context.Context, email, givenName, familyName string) (scim.ExternalUser, error)
}

// fullContentFetcher abstracts entity.CustomerEntityClient's
// GetCaseDescription/GetCommentContent for testability — the re-fetch
// handleCaseCreated/handleCommentAdded make when a payload's own
// Description/CaseComment was stripped of an embedded base64 image to fit
// under Event Hub's message-size limit (see events.CaseCreatedPayload.
// DescriptionTruncated's own doc comment). An HTTP GET has no comparable
// size ceiling, so this is how the full, original content (images included)
// reaches the notification EMAIL specifically; nothing else reads it.
type fullContentFetcher interface {
	GetCaseDescription(ctx context.Context, caseID string) (string, error)
	GetCommentContent(ctx context.Context, commentID string) (string, error)
}

// inlineImageResolver rewrites the image references in a comment's or
// description's HTML to the images themselves (see internal/inlineimages), so
// the email can show them. Satisfied by *inlineimages.Resolver.
type inlineImageResolver interface {
	Resolve(ctx context.Context, html string, scope inlineimages.Scope) string
}

// onboardingStepRecorder abstracts entity.CustomerEntityClient's
// RecordOnboardingStep for testability — the one write this dispatcher
// makes back to entity-service.
type onboardingStepRecorder interface {
	RecordOnboardingStep(ctx context.Context, req entity.OnboardingStepRequest) error
	// SucceededEmailStep returns the SUCCEEDED EMAIL step on the ledger for
	// the membership, or nil when there is none -- the durable "an
	// invitation has already gone out, for this membership version" check
	// (see Dispatcher.invitationAlreadySent).
	SucceededEmailStep(ctx context.Context, membershipSfID string) (*entity.RecordedOnboardingStep, error)
	// SucceededStep is the same lookup for any step (the Welcome guard).
	SucceededStep(ctx context.Context, membershipSfID string, step entity.OnboardingStep) (*entity.RecordedOnboardingStep, error)
}

// OnboardingConfig is everything handleProjectContactInvited needs beyond
// what NewDispatcher already takes — supplied via Dispatcher.WithOnboarding
// rather than as yet more positional NewDispatcher parameters, since the
// whole feature is optional per deployment (both flags default off) and
// every other event type is untouched by it.
//
// Identity (satisfied by *scim.Client) creates the invitee's Asgardeo user
// when IdentityEnabled (CSM_MIGRATION_ONBOARD_IDENTITY_ENABLED); Email sends the
// invitation when EmailEnabled (CSM_MIGRATION_ONBOARD_EMAIL_ENABLED) — a separate
// emailSender from the Dispatcher's own, because the invitation may go out
// from a different sender address (ONBOARD_EMAIL_FROM) than the case.*
// emails, and notifications.EmailClient binds its From at construction.
// Steps (satisfied by *entity.CustomerEntityClient) records each step's
// outcome on entity-service's onboarding-step ledger, best-effort — see
// recordOnboardingStep — and is also read back for the duplicate-invitation
// check. Recording tolerates a nil Steps, but EmailEnabled does not: with
// no ledger to read there is no duplicate check, so the EMAIL step fails as
// a configuration error rather than sending unguarded. PortalURL is the
// sign-in link the invitation points at (ONBOARD_PORTAL_URL).
type OnboardingConfig struct {
	Identity        identityProvisioner
	Email           emailSender
	Steps           onboardingStepRecorder
	IdentityEnabled bool
	EmailEnabled    bool
	PortalURL       string
	// EmailFrom is the invitation's sender (ONBOARD_EMAIL_FROM); "" means
	// Email's own FromAddress.
	EmailFrom string
	// ReplyTo (EMAIL_REPLY_TO) goes on onboarding emails only.
	ReplyTo []string
}

// Dispatcher turns a published events.Envelope into an actual notification
// send.
//
// Every case.* payload carries its own Recipients list (who to email) — this
// service resolves which portal link each recipient gets (via links, see
// groupByLink), not who to notify: there's no entity-service lookup here for
// watchers/assignee/reporter, so the caller (e.g. csm-portal-backend)
// supplies the audience directly at publish time. incident.created carries
// no recipients field; its call reaction already has its own real
// destination, a phone number, in the event payload itself, and doesn't go
// through links at all.
type Dispatcher struct {
	email      emailSender
	googleChat googleChatSender
	call       callSender
	links      linkResolver

	// frustrationDetector is set via WithFrustrationDetection — nil (every
	// deployment that hasn't configured it) means handleCommentAdded skips
	// the frustration-detection step entirely, the same optional-feature
	// posture WithOnboarding's own cfg has.
	frustrationDetector escalationDetector

	// pagingTests places paging-number test calls; set via
	// WithPagingTestCalls, nil when not configured.
	pagingTests pagingTestCaller
	// mailPager starts the phone escalation for mail.alert.received; set via
	// WithMailAlertPaging, nil when not configured.
	mailPager mailAlertPager
	// caseGitIssues calls the SME leads for case.github_issue_opened; set via
	// WithCaseGitIssuePager, nil means the event is logged and acknowledged.
	caseGitIssues caseGitIssuePager
	// gitIssueStops and mailStops act on paging.stop_requested (call_stop.go).
	gitIssueStops gitIssueStopper
	mailStops     mailRuleStopper

	// specialOps is the SME page for incident.special_ops_alert; see
	// DeferSpecialOpsPage.
	specialOps *specialOpsHook

	// slaEngine is set via WithSLAEngine — nil (REDIS_ADDR/REDIS_URL unset)
	// means handleCaseCreated/handleStatusChanged/handleCommentAdded skip
	// their own SLA-tracking call entirely, same optional-feature posture as
	// frustrationDetector above.
	slaEngine slaEngineService

	// abtAlerts is set via WithABTAlerts; nil posts no ABT case alert card.
	abtAlerts abtAlertMatcher
	// abtPosts posts those cards off the record (see sendABTAlerts); started
	// by WithABTAlerts, stopped by StopABTPosts. nil when abtAlerts is.
	abtPosts *abtalerts.Poster
	// abtInFlight holds the claim key of every ABT post queued or running,
	// mapped to whether its record has finished with the key meanwhile (see
	// releaseABTKeys). abtRecordKeys holds, per baseKey, every ABT key any
	// attempt at that record matched, until the record releases them. Both
	// guarded by abtMu, which is taken before doneMu (claim/forget run under
	// it) and never while doneMu or the Poster's lock is held.
	abtMu         sync.Mutex
	abtInFlight   map[string]bool
	abtRecordKeys map[string]map[string]bool
	// abtUnlocked, when set (tests only), runs right after finishABTPost
	// ("finish") or releaseABTKeys ("release") lets go of abtMu.
	abtUnlocked func(op string)
	// abtClaimedLocked, when set (tests only), runs inside sendABTAlerts'
	// abtMu section, between a key's claim and its in-flight mark. It must
	// not take abtMu.
	abtClaimedLocked func(key string)

	// fullContent is set via WithFullContentFetcher — nil (no entity-service
	// client configured for this) means handleCaseCreated/handleCommentAdded
	// simply use the event payload's own (possibly image-stripped)
	// Description/CaseComment for the email, same as before this feature
	// existed, rather than erroring. Even when configured, a fetch failure
	// falls back to that same stripped content and logs a warning — this is
	// a best-effort enrichment of the email body, never a reason to fail or
	// delay the notification.
	fullContent fullContentFetcher
	// images is set via WithInlineImages; nil leaves an image reference as it is
	// (the email sanitizer drops it).
	images inlineImageResolver

	// emailSendingEnabled (EMAIL_SENDING_ENABLED, the disable-entirely
	// `!= "false"` convention CALL_SENDING_ENABLED below also uses) is
	// checked first, before emailDebugMode: when false, sendPerGroup logs
	// instead of calling SendEmail at all, for every group, regardless of
	// emailDebugMode/emailDebugRecipients — a stronger switch than debug
	// mode's redirect-to-a-test-list, for temporarily silencing email
	// entirely (e.g. while investigating a delivery issue) without also
	// having to stop exercising the rest of the pipeline (link resolution,
	// Chat, Twilio). Does not affect Google Chat or Twilio.
	emailSendingEnabled bool

	// emailDebugMode/emailDebugRecipients (EMAIL_DEBUG_MODE/
	// EMAIL_DEBUG_RECIPIENTS) redirect sendPerGroup's actual SendEmail calls
	// for the four case.* types to emailDebugRecipients instead of each
	// group's real resolved recipients, without touching Twilio or Google
	// Chat — real emails still go out, just to a safe test list rather than
	// real watchers/customers, so a dev/staging deployment can be exercised
	// end-to-end without risking a real mailbox. Link resolution
	// (groupByLink) still runs either way, so this doesn't mask a broken
	// recipientlinks/entity-service path — only the final recipient list is
	// swapped. If emailDebugMode is true but emailDebugRecipients is empty
	// (misconfigured), sendPerGroup logs and skips that group rather than
	// calling SendEmail with zero recipients. Only consulted when
	// emailSendingEnabled is true.
	emailDebugMode       bool
	emailDebugRecipients []string

	// statusPage / statusPageReports handle outage.status_page_due; nil until
	// WithStatusPage (CLOUD_STATUS_WEBHOOK_URLS unset).
	statusPage        statusPagePoster
	statusPageReports cloudStatusDeliveryReporter
	// snapshotPage posts cloud_status.snapshot to the pages that take
	// snapshots (WithSnapshotStatusPage); nil until configured.
	snapshotPage snapshotPoster

	// callSendingEnabled is the same kind of killswitch (CALL_SENDING_ENABLED)
	// for incident.created's Twilio call specifically — see
	// handleIncidentCreated's own doc comment.
	callSendingEnabled bool

	// defaultCSMEmailCC (DEFAULT_CSM_EMAIL_CC) is CC'd on every case.*
	// email's CSM-portal-link group ONLY — never the customer-portal
	// group, and never during EMAIL_DEBUG_MODE (a debug run must not leak
	// to this real, shared inbox just because it's redirecting the `to`
	// list to a test address) — see sendPerGroup's own doc comment for
	// exactly how the CSM group is identified (caseLink == the csmLink
	// argument each caller passes, from linkResolver.CSMLink).
	defaultCSMEmailCC []string

	// acpReactivationCC (ACP_REACTIVATION_CC) is CC'd on every "Back to Open
	// state" email (project.reactivated); set via WithACPReactivation. Empty
	// sends with no CC. Dropped in EMAIL_DEBUG_MODE, like defaultCSMEmailCC.
	acpReactivationCC []string
	// acpInternalDomains are the only domains the "Back to Open state" email
	// is sent to (ACP_INTERNAL_EMAIL_DOMAINS, set via WithACPReactivation):
	// it is an internal notice. Empty means "@wso2.com".
	acpInternalDomains []string
	// acpReactivationLedger, when set, records the "Back to Open state"
	// emails already sent (Redis), so a redelivery never sends one twice.
	acpReactivationLedger ReactivationLedger
	// acpReactivationWaitFor and acpReactivationPoll bound how long, and how
	// often, a delivery that finds the notice reserved waits for it to clear
	// (see reserveReactivation). Set with the ledger; tests shorten them.
	acpReactivationWaitFor time.Duration
	acpReactivationPoll    time.Duration

	// defaultOnCallNumber is handleIncidentCreated's fallback value for its
	// payload's own CallTo when a publisher omits it — see that function's
	// doc comment for why a publisher (e.g. entity-service) might not know
	// it itself.
	defaultOnCallNumber string

	// doneMu/done track which (record, channel) pairs have already
	// succeeded — see handleIncidentCreated's doc comment for why this
	// exists. In-memory only — the much more likely case this map
	// protects, retries within a single process's handling of one record,
	// needs nothing durable. The restart-triggered redelivery case this
	// comment used to accept as an unfixed trade-off is now closed
	// separately, one level up in Handle — see redisDedup's own doc
	// comment.
	doneMu sync.Mutex
	done   map[string]bool

	// redisDedup is set via WithDurableDedup — nil (REDIS_ADDR/REDIS_URL
	// unset, same optional-feature posture as slaEngine above) means
	// Handle's own durable record-level claim is skipped entirely, exactly
	// the behavior this service always had before it existed. When set, it
	// closes a real, reported gap the done map above explicitly could not:
	// a Kafka consumer-group rebalance or process restart can replay a
	// record from an older committed offset even though this process
	// already handled it completely and successfully — done being
	// in-memory, it has no way to remember that past its own process's
	// lifetime. A confirmed, reproduced incident showed both a
	// case.acknowledged and a case.severity_changed record getting
	// reprocessed this way, each resending its already-sent Chat card a
	// second time, well after the fact. redisDedup is checked once per
	// record in Handle, before any handler ever runs — see
	// durablyClaimRecord's own doc comment for exactly how.
	redisDedup durableDedup

	// recordsMu/records track, per baseKey (recordBaseKey — one entry per
	// distinct event content, shared by every concurrent Handle call
	// currently processing it), how many calls are currently in flight and
	// whether any of them has hit an error. handleCaseCreated/
	// handleIncidentCreated use this (via beginRecord) to decide whether
	// it's safe to eagerly release their claimed channels before
	// record.NoMoreRetries — see beginRecord's own doc comment for the real
	// bug this closed.
	recordsMu sync.Mutex
	records   map[string]*recordState

	// onboarding is handleProjectContactInvited's configuration — see
	// OnboardingConfig and WithOnboarding. Its zero value (never configured)
	// behaves as both flags off with nowhere to record steps, so a
	// project_contact.invited record is logged and acknowledged rather than
	// retried; cmd/server/main.go always sets it.
	onboarding OnboardingConfig

	// incidentChatFanout is INCIDENT_CHAT_FANOUT (WithIncidentChatFanout):
	// an assignment group, lower-cased and trimmed, whose incident cards go
	// to the INCIDENT_CHAT_SPACES spaces of the groups listed instead of a
	// space of its own -- a default group's cards to Apollo and Artemis.
	incidentChatFanout map[string][]string

	// incidentRoutes is the group fan-out from the Alert Settings mapping
	// (WithIncidentRoutes), shared with the paging engine; nil holds none.
	incidentRoutes *notifications.IncidentRoutes

	// identityExisted (guarded by doneMu, like done) remembers, per baseKey,
	// the Existed result of an identity step that already succeeded on an
	// earlier attempt at the same record — so a retry caused by a later
	// step's failure (the invitation email) doesn't re-run
	// EnsureExternalUser, which would now answer existed=true for a user
	// the previous attempt itself created, and send the "you already have
	// an account" wording to someone who has never been told they have
	// one. Released once the whole record succeeds or record.NoMoreRetries
	// is true — same lifecycle as done; see handleProjectContactInvited.
	identityExisted map[string]bool

	// now is the clock chataudience.Resolve is given, so a test can pin
	// the time of day the Americas/weekend audiences depend on. nil means
	// time.Now; see clock.
	now func() time.Time
}

// clock returns d.now(), or time.Now() when no clock is set.
func (d *Dispatcher) clock() time.Time {
	if d.now != nil {
		return d.now()
	}
	return time.Now()
}

// recordState is recordsMu/records' per-baseKey bookkeeping — see
// beginRecord's doc comment.
type recordState struct {
	refcount  int
	unhealthy bool
}

// NewDispatcher constructs a Dispatcher. See Dispatcher.emailSendingEnabled's,
// Dispatcher.emailDebugMode's, and Dispatcher.callSendingEnabled's doc
// comments for what those three controls do, and
// Dispatcher.defaultOnCallNumber's doc comment for the call fallback value.
func NewDispatcher(email emailSender, googleChat googleChatSender, call callSender, links linkResolver, emailSendingEnabled bool, emailDebugMode bool, emailDebugRecipients []string, callSendingEnabled bool, defaultOnCallNumber string, defaultCSMEmailCC []string) *Dispatcher {
	return &Dispatcher{
		email:                email,
		googleChat:           googleChat,
		call:                 call,
		links:                links,
		emailSendingEnabled:  emailSendingEnabled,
		emailDebugMode:       emailDebugMode,
		emailDebugRecipients: emailDebugRecipients,
		callSendingEnabled:   callSendingEnabled,
		defaultOnCallNumber:  defaultOnCallNumber,
		defaultCSMEmailCC:    defaultCSMEmailCC,
		done:                 make(map[string]bool),
		records:              make(map[string]*recordState),
		identityExisted:      make(map[string]bool),
	}
}

// WithACPReactivation sets the CC list of the "Back to Open state" email
// (project.reactivated) and the only domains it may be sent to ("@wso2.com"
// when none), and returns d for chaining.
func (d *Dispatcher) WithACPReactivation(cc []string, internalDomains []string) *Dispatcher {
	d.acpReactivationCC = cc
	d.acpInternalDomains = internalDomains
	return d
}

// WithACPReactivationLedger sets the durable record of "Back to Open state"
// emails already sent and returns d for chaining. Without one only the
// in-process claim guards against a second send.
func (d *Dispatcher) WithACPReactivationLedger(l ReactivationLedger) *Dispatcher {
	d.acpReactivationLedger = l
	d.acpReactivationWaitFor = reactivationSendingTTL + reactivationWaitInterval
	d.acpReactivationPoll = reactivationWaitInterval
	return d
}

// WithFrustrationDetection configures handleCommentAdded's
// frustration-detection step (see escalationDetector) and returns d for
// chaining. Not part of NewDispatcher's parameter list deliberately — same
// "optional per deployment" reasoning as WithOnboarding immediately below: a
// deployment with no detector configured gets a nil frustrationDetector, and
// handleCommentAdded skips the step entirely rather than erroring.
func (d *Dispatcher) WithFrustrationDetection(detector escalationDetector) *Dispatcher {
	d.frustrationDetector = detector
	return d
}

// WithSLAEngine configures handleCaseCreated/handleStatusChanged/
// handleCommentAdded's SLA-tracking calls (see slaEngineService) and
// returns d for chaining. Not part of NewDispatcher's parameter list
// deliberately — same "optional per deployment" reasoning as
// WithFrustrationDetection above: a deployment with no Redis configured
// gets a nil slaEngine, and all three handlers skip their own call
// entirely rather than erroring.
func (d *Dispatcher) WithSLAEngine(engine slaEngineService) *Dispatcher {
	d.slaEngine = engine
	return d
}

// abtAlertMatcher abstracts abtalerts.Store for tests.
type abtAlertMatcher interface {
	Match(a abtalerts.Alert) []string
	// Space names an audience's rules for logs.
	Space(audience string) string
}

// WithABTAlerts turns on ABT case alert rule cards for case.created,
// case.status_changed (Waiting on WSO2, Reopened), case.severity_changed and
// case.escalated, and the poster that posts them; StopABTPosts stops it.
func (d *Dispatcher) WithABTAlerts(m abtAlertMatcher) *Dispatcher {
	d.abtAlerts = m
	if m != nil && d.abtPosts == nil {
		d.abtInFlight = make(map[string]bool)
		d.abtRecordKeys = make(map[string]map[string]bool)
		d.abtPosts = abtalerts.NewPoster(abtalerts.PosterLimits{}, abtCaseFullReason)
	}
	return d
}

// abtCaseFullReason is the drop warning's reason when too many ABT case cards
// are already waiting (abtalerts.PosterWaiting, or PosterSpaceQueue for one
// space).
const abtCaseFullReason = "too many abt cards waiting"

// StopABTPosts stops posting ABT case cards: cards still waiting or being
// posted get until ctx is done, then are cancelled. cmd/server calls it on
// shutdown, after the consumers have stopped. Nothing to do with ABT alerts
// off.
func (d *Dispatcher) StopABTPosts(ctx context.Context) {
	d.abtPosts.Stop(ctx)
}

// sendABTAlerts claims every rule audience that takes alert and queues card
// for them. Every matched key is kept under baseKey until the handler
// releases the record with its other keys (releaseABTKeys, never forget), so
// a key matched on an earlier attempt is released even if a rules refresh
// dropped its space before the last one. The handler calls it after its
// other channels and does not wait: the posts run off the record
// (abtalerts.Poster), each space in its own queue, so a slow or hung ABT
// space delays neither this record, the ones behind it on the partition, nor
// other spaces' cards.
//
// Each audience has its own claim key, taken here before queueing, so a retry
// caused by another channel never reposts to a space that already got the
// card or is still being posted to. A claim is taken and marked in flight in
// one abtMu section, so a release or a post's end (each also one section)
// never sees it claimed but not in flight. A failed post is logged and never
// fails the record. A permanent rejection keeps its claim; a temporary failure, or
// a card dropped because a queue is full, it waited too long or the service
// is stopping, is released, so a retry the record gets for another channel
// after that tries it again. Logs carry the case ID and audience, never the URL.
func (d *Dispatcher) sendABTAlerts(
	ctx context.Context, baseKey, caseID string, alert abtalerts.Alert, card notifications.ABTCaseAlert,
) {
	if d.abtAlerts == nil {
		return
	}
	audiences := d.abtAlerts.Match(alert)
	if len(audiences) == 0 {
		return
	}
	var claimed []string
	d.abtMu.Lock()
	recordKeys := d.abtRecordKeys[baseKey]
	if recordKeys == nil {
		recordKeys = make(map[string]bool)
		d.abtRecordKeys[baseKey] = recordKeys
	}
	for _, audience := range audiences {
		key := baseKey + "/" + audience
		recordKeys[key] = true
		if d.claim(key) {
			if d.abtClaimedLocked != nil {
				d.abtClaimedLocked(key)
			}
			d.abtInFlight[key] = false
			claimed = append(claimed, audience)
		}
	}
	// Unlocked before queueing: a drop finishes its claim inside Enqueue.
	d.abtMu.Unlock()
	if len(claimed) == 0 {
		return
	}
	d.abtPosts.Enqueue(ctx, claimed, func(ctx context.Context, audience string) error {
		return d.googleChat.SendABTCaseAlert(ctx, audience, card)
	}, func(ctx context.Context, audience string, err error) {
		d.abtCardPosted(ctx, baseKey, caseID, alert.Kind, audience, err)
	}, func(ctx context.Context, audience, reason string) {
		slog.WarnContext(ctx, "dispatch: abt card dropped, not sent",
			"caseId", caseID, "kind", alert.Kind, "chatSpace", audience, "space", d.abtAlerts.Space(audience),
			"reason", reason)
		d.finishABTPost(baseKey+"/"+audience, false)
	})
}

// abtCardPosted logs one space's post and finishes its claim as soon as that
// space's attempt ends, so a space that failed fast is released at once, not
// after a slower space: a retry of the record meanwhile posts to it again
// (see sendABTAlerts).
func (d *Dispatcher) abtCardPosted(
	ctx context.Context, baseKey, caseID string, kind abtalerts.Kind, audience string, err error,
) {
	key := baseKey + "/" + audience
	switch {
	case err == nil:
		slog.InfoContext(ctx, "dispatch: abt card sent",
			"caseId", caseID, "kind", kind, "chatSpace", audience, "space", d.abtAlerts.Space(audience))
		d.finishABTPost(key, true)
	case errors.Is(err, notifications.ErrNoABTSpace):
		slog.InfoContext(ctx, "dispatch: abt card skipped, the space was just removed",
			"caseId", caseID, "kind", kind, "chatSpace", audience, "space", d.abtAlerts.Space(audience))
		d.finishABTPost(key, true)
	case apierror.Permanent(err):
		// Chat's own error can quote the card, so only its status is logged.
		slog.ErrorContext(ctx, "dispatch: abt space rejected the card, not retrying",
			"caseId", caseID, "kind", kind, "chatSpace", audience, "space", d.abtAlerts.Space(audience),
			"err", apierror.StatusSummary(err))
		d.finishABTPost(key, true)
	default:
		slog.ErrorContext(ctx, "dispatch: abt card not delivered, not retrying",
			"caseId", caseID, "kind", kind, "chatSpace", audience, "space", d.abtAlerts.Space(audience),
			"err", apierror.StatusSummary(err))
		d.finishABTPost(key, false)
	}
}

// finishABTPost ends key's post. keep holds the claim (sent, or rejected for
// good) until its record lets go of it; a claim the record already let go of
// while the post ran (releaseABTKeys) is forgotten now. !keep forgets it at
// once, so a later retry of the record can post again. The forget runs in
// the same abtMu section as the in-flight check, so it can never remove a
// newer delivery's claim on the key.
func (d *Dispatcher) finishABTPost(key string, keep bool) {
	d.abtMu.Lock()
	released := d.abtInFlight[key]
	delete(d.abtInFlight, key)
	if !keep || released {
		d.forget(key)
	}
	d.abtMu.Unlock()
	if d.abtUnlocked != nil {
		d.abtUnlocked("finish")
	}
}

// releaseABTKeys forgets every ABT key any attempt at baseKey matched
// (sendABTAlerts), at the end of the record, and stops keeping them. A key
// whose post is still queued or running is not forgotten yet, only marked:
// forgetting it would let a redelivery of the same record claim the space and
// post it a second card while the first is in flight. The post forgets it
// when it finishes (finishABTPost). Check and forget share one abtMu section,
// so a delivery claiming the key meanwhile is never forgotten here.
func (d *Dispatcher) releaseABTKeys(baseKey string) {
	d.abtMu.Lock()
	for key := range d.abtRecordKeys[baseKey] {
		if _, inFlight := d.abtInFlight[key]; inFlight {
			d.abtInFlight[key] = true
		} else {
			d.forget(key)
		}
	}
	delete(d.abtRecordKeys, baseKey)
	d.abtMu.Unlock()
	if d.abtUnlocked != nil {
		d.abtUnlocked("release")
	}
}

// ABT card state colours, the same as CSM Portal's state chips (STATE_COLOR
// in the webapp, its theme's info and warning colours): Open and Reopened
// blue, WoW amber.
const (
	abtOpenColor = "#0288D1"
	abtWoWColor  = "#ED6C02"
	// abtRaisedColor marks a raised severity and an escalation: the SLA at
	// Risk card's orange, as both need attention.
	abtRaisedColor = "#EA580C"
)

// abtStatusAlert maps a newStatus label to its ABT card heading and colour,
// ignoring case, spacing and underscores. Reopened goes by its label because
// ServiceNow stores a reopened case as waiting_on_wso2.
func abtStatusAlert(newStatus string) (heading, color string, ok bool) {
	switch strings.Join(strings.Fields(strings.ReplaceAll(strings.ToLower(newStatus), "_", " ")), " ") {
	case "waiting on wso2":
		return "WoW", abtWoWColor, true
	case "reopened":
		return "Reopened", abtOpenColor, true
	}
	return "", "", false
}

// abtSeverityHeading compares S0..S4 codes (S0 highest); an unknown side
// gives a plain "Severity Changed". Only a raise is coloured.
func abtSeverityHeading(oldSeverity, newSeverity string) (heading, color string) {
	oldCode, newCode := abtalerts.SeverityCode(oldSeverity), abtalerts.SeverityCode(newSeverity)
	switch {
	case oldCode == "" || newCode == "" || oldCode == newCode:
		return "Severity Changed", ""
	case newCode < oldCode:
		return "Severity Raised", abtRaisedColor
	default:
		return "Severity Lowered", ""
	}
}

// durableDedup abstracts the three Redis calls Handle's own durable
// record-level claim needs — SetNX to atomically claim-and-check (with a
// short TTL, so a crash mid-dispatch self-heals quickly instead of
// stranding the record — see durablyClaimRecord's own doc comment), Set to
// upgrade a successful claim to its full, long-lived TTL, and Del to
// release a claim on failure so a genuine retry isn't blocked. The real
// *redis.Client (cmd/server/main.go's own shared instance, the same one
// slaengine.NewStore wraps) already implements this exactly; nothing new
// needs constructing for it.
type durableDedup interface {
	SetNX(ctx context.Context, key string, value any, expiration time.Duration) *redis.BoolCmd
	Set(ctx context.Context, key string, value any, expiration time.Duration) *redis.StatusCmd
	Del(ctx context.Context, keys ...string) *redis.IntCmd
}

// WithDurableDedup configures Handle's own durable record-level claim (see
// Dispatcher.redisDedup's own doc comment) and returns d for chaining. Not
// part of NewDispatcher's parameter list deliberately — same
// "optional per deployment" reasoning as WithSLAEngine above: a deployment
// with no Redis configured gets a nil redisDedup, and Handle's own claim
// check is skipped entirely, exactly this service's behavior before this
// feature existed.
func (d *Dispatcher) WithDurableDedup(client durableDedup) *Dispatcher {
	d.redisDedup = client
	return d
}

// WithFullContentFetcher configures handleCaseCreated/handleCommentAdded's
// truncated-content re-fetch (see fullContentFetcher) and returns d for
// chaining. Not part of NewDispatcher's parameter list deliberately — same
// "optional per deployment" reasoning as WithSLAEngine above: without it,
// both handlers simply use the event payload's own content for the email,
// exactly as they did before this feature existed.
func (d *Dispatcher) WithFullContentFetcher(f fullContentFetcher) *Dispatcher {
	d.fullContent = f
	return d
}

// WithInlineImages configures the resolution of image references in an email's
// description or comment (see inlineImageResolver) and returns d for chaining.
// Optional per deployment: without it the email shows no image that is stored
// as an attachment.
func (d *Dispatcher) WithInlineImages(r inlineImageResolver) *Dispatcher {
	d.images = r
	return d
}

// withInlineImages returns html with its image references resolved, or html
// itself when no resolver is configured. Used where the body is rendered once
// (the change request notice); see lazyInlineImages for the per-group handlers.
func (d *Dispatcher) withInlineImages(ctx context.Context, html string, scope inlineimages.Scope) string {
	if d.images == nil {
		return html
	}
	return d.images.Resolve(ctx, html, scope)
}

// lazyInlineImages is withInlineImages deferred to the first call and done once
// per event, not once per recipient group. The images are read only when an
// email is actually rendered, so an event that sends nothing (sending disabled,
// no recipient left, a group already claimed by a redelivery) reads no file.
func (d *Dispatcher) lazyInlineImages(ctx context.Context, html string, scope inlineimages.Scope) func() string {
	var once sync.Once
	var out string
	return func() string {
		once.Do(func() { out = d.withInlineImages(ctx, html, scope) })
		return out
	}
}

// resolveFullCaseDescription returns the case's full, original description
// for the case.created email body when truncated is true (entity-service
// stripped an embedded base64 image to fit under Event Hub's message-size
// limit) and a fullContentFetcher is configured, falling back to stripped
// (the event payload's own, already-safe content) on any fetch failure — a
// transient entity-service hiccup must degrade the email's fidelity, never
// its delivery. Calling d.fullContent's method only when it's known
// non-nil avoids invoking a method on a nil interface, which panics
// regardless of which concrete type would otherwise have handled it. Not
// called at all when truncated is false — the common case pays no extra
// round trip.
func (d *Dispatcher) resolveFullCaseDescription(ctx context.Context, truncated bool, stripped, caseID string) string {
	if !truncated || d.fullContent == nil {
		return stripped
	}
	full, err := d.fullContent.GetCaseDescription(ctx, caseID)
	if err != nil {
		slog.WarnContext(ctx, "dispatch: fetching full case description for truncated case.created email failed, using the stripped content", "caseId", caseID, "err", err)
		return stripped
	}
	return full
}

// resolveFullCommentContent is resolveFullCaseDescription's
// case.comment_added counterpart, for CaseCommentTruncated/CaseComment.
func (d *Dispatcher) resolveFullCommentContent(ctx context.Context, truncated bool, stripped, commentID string) string {
	if !truncated || d.fullContent == nil {
		return stripped
	}
	full, err := d.fullContent.GetCommentContent(ctx, commentID)
	if err != nil {
		slog.WarnContext(ctx, "dispatch: fetching full comment content for truncated case.comment_added email failed, using the stripped content", "commentId", commentID, "err", err)
		return stripped
	}
	return full
}

// pagingTestCaller places a paging-number test call; internal/paging's
// TestCaller implements it.
type pagingTestCaller interface {
	HandleTestCall(ctx context.Context, p events.PagingTestCallRequestedPayload) error
}

// WithPagingTestCalls routes paging.test_call_requested to tc. Optional: a
// deployment without it (no Redis, no entity-service) logs and acknowledges
// the event.
func (d *Dispatcher) WithPagingTestCalls(tc pagingTestCaller) *Dispatcher {
	d.pagingTests = tc
	return d
}

// handlePagingTestCall hands a "Test call" press to the tester.
func (d *Dispatcher) handlePagingTestCall(ctx context.Context, raw json.RawMessage) error {
	var p events.PagingTestCallRequestedPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode paging.test_call_requested payload: %w", err)
	}
	if d.pagingTests == nil {
		slog.WarnContext(ctx, "dispatch: paging test calls are not configured here; ignoring the request",
			"userId", p.UserID)
		return nil
	}
	return d.pagingTests.HandleTestCall(ctx, p)
}

// mailAlertPager starts the phone escalation for mail.alert.received;
// internal/mailpaging's Engine implements it.
type mailAlertPager interface {
	HandleAlert(ctx context.Context, p events.MailAlertReceivedPayload) error
}

// WithMailAlertPaging routes mail.alert.received to p. Optional: a deployment
// without it logs and acknowledges the event.
func (d *Dispatcher) WithMailAlertPaging(p mailAlertPager) *Dispatcher {
	d.mailPager = p
	return d
}

// handleMailAlert hands a mail alert to the pager.
func (d *Dispatcher) handleMailAlert(ctx context.Context, raw json.RawMessage) error {
	var p events.MailAlertReceivedPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode mail.alert.received payload: %w", err)
	}
	if d.mailPager == nil {
		slog.InfoContext(ctx, "dispatch: mail alert paging is not configured here; ignoring the event", "rule", p.RuleName)
		return nil
	}
	return d.mailPager.HandleAlert(ctx, p)
}

// caseGitIssuePager calls the SME leads for a P0 Git issue opened from a
// case; internal/smegitissue's Pager implements it.
type caseGitIssuePager interface {
	HandleOpened(ctx context.Context, p events.CaseGitHubIssueOpenedPayload) error
}

// WithCaseGitIssuePager routes case.github_issue_opened to p. Optional: a
// deployment without it logs and acknowledges the event. Set before the
// consumers start.
func (d *Dispatcher) WithCaseGitIssuePager(p caseGitIssuePager) *Dispatcher {
	d.caseGitIssues = p
	return d
}

// handleCaseGitIssueOpened hands a recorded Git issue to the SME pager.
func (d *Dispatcher) handleCaseGitIssueOpened(ctx context.Context, raw json.RawMessage) error {
	var p events.CaseGitHubIssueOpenedPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode case.github_issue_opened payload: %w", err)
	}
	if d.caseGitIssues == nil {
		slog.InfoContext(ctx, "dispatch: SME calls for case Git issues are not configured here; ignoring the event", "caseId", p.CaseID)
		return nil
	}
	return d.caseGitIssues.HandleOpened(ctx, p)
}

// specialOpsPager places the SME page for incident.special_ops_alert; the SRE
// paging engine (internal/paging) implements it.
type specialOpsPager interface {
	HandleSpecialOpsAlert(ctx context.Context, incidentID string, p events.IncidentSpecialOpsAlertPayload) error
}

// specialOpsHook holds the SME pager. The pager is the SRE paging engine,
// which cmd/server builds after the sre-events consumers have started, so the
// hook is set up before them (DeferSpecialOpsPage) and filled in later
// (WithSpecialOpsPage): an alert arriving in between waits for it rather than
// being acknowledged with nobody paged.
type specialOpsHook struct {
	ready chan struct{}
	once  sync.Once
	pager specialOpsPager
}

// DeferSpecialOpsPage makes incident.special_ops_alert wait until
// WithSpecialOpsPage has been called. Call it before any consumer starts, and
// always follow it with WithSpecialOpsPage (nil when there is no SME page).
func (d *Dispatcher) DeferSpecialOpsPage() *Dispatcher {
	d.specialOps = &specialOpsHook{ready: make(chan struct{})}
	return d
}

// WithSpecialOpsPage routes incident.special_ops_alert to p; nil means no SME
// page here, and the alert is logged and acknowledged. Only the first call
// counts. Without DeferSpecialOpsPage it must run before any consumer starts.
func (d *Dispatcher) WithSpecialOpsPage(p specialOpsPager) *Dispatcher {
	if d.specialOps == nil {
		d.specialOps = &specialOpsHook{ready: make(chan struct{})}
	}
	h := d.specialOps
	h.once.Do(func() {
		h.pager = p
		close(h.ready)
	})
	return d
}

// handleSpecialOpsAlert hands an incident's move into a Special Ops group to
// the SME page. This dispatcher path is the only one that pages for it: the
// paging engines' own consumers ignore the type, even when they read the
// same topic, so one alert is one page (the page's Redis dedup is a second
// guard).
func (d *Dispatcher) handleSpecialOpsAlert(ctx context.Context, entityID string, raw json.RawMessage) error {
	var p events.IncidentSpecialOpsAlertPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode incident.special_ops_alert payload: %w", err)
	}
	h := d.specialOps
	if h == nil {
		slog.InfoContext(ctx, "dispatch: no SME page configured here; ignoring the Special Ops alert",
			"incidentId", p.IncidentID)
		return nil
	}
	select {
	case <-h.ready:
	case <-ctx.Done():
		return ctx.Err()
	}
	if h.pager == nil {
		slog.InfoContext(ctx, "dispatch: no SME page configured here; ignoring the Special Ops alert",
			"incidentId", p.IncidentID)
		return nil
	}
	id := entityID
	if id == "" {
		id = p.IncidentID
	}
	return h.pager.HandleSpecialOpsAlert(ctx, id, p)
}

// statusPagePoster is the slice of *statuspage.Webhook the dispatcher uses.
type statusPagePoster interface {
	Post(ctx context.Context, cloud, event, timestamp string) error
}

// cloudStatusDeliveryReporter is the slice of *entity.CustomerEntityClient
// that claims a status-page webhook and records its outcome.
type cloudStatusDeliveryReporter interface {
	ClaimCloudStatusWebhook(ctx context.Context, webhookID, claimToken string) error
	RecordCloudStatusDelivery(ctx context.Context, webhookID, claimToken string, d entity.CloudStatusDelivery) error
}

// WithStatusPage configures handleStatusPageDue and returns d for chaining.
// Optional per deployment: without it, outage.status_page_due is reported back
// as undelivered so csm-scheduled-tasks posts it on its next tick.
func (d *Dispatcher) WithStatusPage(poster statusPagePoster, reports cloudStatusDeliveryReporter) *Dispatcher {
	d.statusPage = poster
	d.statusPageReports = reports
	return d
}

// WithOnboarding configures handleProjectContactInvited (see
// OnboardingConfig) and returns d for chaining. Not part of NewDispatcher's
// parameter list deliberately: the feature is optional per deployment and
// orthogonal to every other event type.
func (d *Dispatcher) WithOnboarding(cfg OnboardingConfig) *Dispatcher {
	d.onboarding = cfg
	return d
}

// WithIncidentChatFanout sends the incident cards of each group in fanout
// (INCIDENT_CHAT_FANOUT: assignment group -> other assignment groups) to the
// INCIDENT_CHAT_SPACES spaces of the groups it lists, e.g. a default group,
// whose incidents belong to no SRE team, to both Apollo and Artemis. A group
// not in fanout keeps its own space. Returns d for chaining.
func (d *Dispatcher) WithIncidentChatFanout(fanout map[string][]string) *Dispatcher {
	d.incidentChatFanout = map[string][]string{}
	for group, targets := range fanout {
		if key := strings.ToLower(strings.TrimSpace(group)); key != "" && len(targets) > 0 {
			d.incidentChatFanout[key] = targets
		}
	}
	return d
}

// WithIncidentRoutes shares the Alert Settings group fan-out with the
// dispatcher, so an incident's card goes to the rooms its paging replies do.
func (d *Dispatcher) WithIncidentRoutes(routes *notifications.IncidentRoutes) *Dispatcher {
	d.incidentRoutes = routes
	return d
}

// beginRecord registers that a call is starting work on baseKey and returns
// a func to call exactly once, when that call is about to return, passing
// whether this call's own attempt hit any error. The returned func's result
// is true only for whichever call happens to be the last one still active
// for baseKey (refcount reaches 0) AND neither it nor any sibling that ran
// concurrently with it ever reported an error — i.e. only then is it
// provably safe to eagerly release baseKey's claimed channels before
// record.NoMoreRetries.
//
// This exists because a plain "am I the only one in flight right now"
// check, taken on its own right before returning, has a real gap: two
// concurrent calls finishing at close enough to the same instant can each
// observe the other still in flight and neither release anything, even
// though refcount is about to hit 0 — silently leaking that baseKey's
// claims forever (nothing will revisit them: NoMoreRetries only ever fires
// on a record that eventually exhausts every attempt, never one that
// succeeds first). Deciding under the same lock that performs the
// decrement — so exactly one caller ever observes "I just brought this to
// 0" — closes that gap.
//
// It also closes the specific bug CodeRabbit flagged in handleCaseCreated:
// a call that lost the claim race for every email group attempts nothing
// for email, so its own error is nil either way; the old release condition
// (chatOwned && no local errors) treated that as "fully done" and released
// chatKey while a different, still in-flight call was genuinely mid-
// SendEmail for that same record. Gating on refcount instead of on this
// call's own narrow view removes that false signal: a losing call's
// sibling is still counted as in flight until it actually returns.
func (d *Dispatcher) beginRecord(baseKey string) func(hadError bool) bool {
	d.recordsMu.Lock()
	st, ok := d.records[baseKey]
	if !ok {
		st = &recordState{}
		d.records[baseKey] = st
	}
	st.refcount++
	d.recordsMu.Unlock()

	return func(hadError bool) bool {
		d.recordsMu.Lock()
		defer d.recordsMu.Unlock()
		if hadError {
			st.unhealthy = true
		}
		st.refcount--
		if st.refcount > 0 {
			return false
		}
		delete(d.records, baseKey)
		return !st.unhealthy
	}
}

// claim atomically reserves key for the current attempt, returning true
// only if it wasn't already claimed — a single lock acquisition, unlike the
// separate check-then-later-mark pattern this replaced (alreadyDone,
// checked before an outbound call, followed by a separate markDone only
// after that call succeeds): two Handle calls racing on the same record
// (e.g. during a Kafka consumer-group rebalance transition — normally
// exclusive per partition, but not something this client's fencing is
// guaranteed to enforce down to the microsecond) could otherwise both
// observe an unclaimed key and both attempt the same outbound call before
// either one marks it done.
//
// Every call site must release a claim it doesn't end up keeping: call
// forget(key) immediately if the outbound call this claim was reserved for
// fails, so a genuine retry can reclaim it. A successful call leaves the
// claim in place — the caller's own full-record-succeeded-or-final-attempt
// check (see handleCaseCreated/handleIncidentCreated/sendPerGroup) is what
// eventually calls forget to release it for good.
func (d *Dispatcher) claim(key string) bool {
	d.doneMu.Lock()
	defer d.doneMu.Unlock()
	if d.done[key] {
		return false
	}
	d.done[key] = true
	return true
}

// forget removes key — called either to release a claim whose outbound
// call just failed (see claim's doc comment), or once every channel for a
// record has fully succeeded (or record.NoMoreRetries is true), so the map
// doesn't hold onto a successful claim forever.
func (d *Dispatcher) forget(key string) {
	d.doneMu.Lock()
	defer d.doneMu.Unlock()
	delete(d.done, key)
}

// recordBaseKey builds the per-event prefix every idempotency-tracked
// channel below keys off of. It hashes record.Value (the raw envelope
// bytes) rather than the record's Kafka coordinates (topic/partition/
// offset), which an earlier version of this used: a record that exhausts
// eventbus.Consumer's retries gets published to the dead-letter topic with
// the exact same Value but a brand new topic/partition/offset (see
// cmd/server/main.go's OnExhausted func, which republishes record.Key/
// record.Value unchanged) — keying off coordinates meant the DLQ consumer's
// very first attempt at a dead-lettered record computed a key that had
// never been claimed before, so an already-succeeded channel (e.g. a Chat
// alert sent on the main topic, before some other channel's persistent
// failure sent the record to the DLQ) got reclaimed and resent there. A
// content hash keys the same logical event identically everywhere it's
// delivered, main topic or DLQ.
func recordBaseKey(record eventbus.Record) string {
	sum := sha256.Sum256(record.Value)
	return hex.EncodeToString(sum[:])
}

// HandleShared is Handle for a topic other producers share -- sre-events,
// which carries the change-request notices and the outage emails today and is
// meant to carry more operations events later.
//
// *** AN UNKNOWN TYPE IS SKIPPED, NOT AN ERROR. *** On a topic this service
// owns, an unknown type means a broken producer, and failing it into the DLQ
// is the right signal. On a shared topic it usually means an event some other
// consumer is for; erroring would burn this consumer's retries on it and then
// dead-letter a record that was never broken. Known types are handled exactly
// as Handle handles them.
func (d *Dispatcher) HandleShared(ctx context.Context, record eventbus.Record) error {
	var env events.Envelope
	if err := json.Unmarshal(record.Value, &env); err == nil && env.Type != "" && !env.Type.IsKnown() {
		slog.InfoContext(ctx, "dispatch: event type not handled by this service on a shared topic, skipping",
			"type", string(env.Type), "topic", record.Topic)
		return nil
	}
	return d.Handle(ctx, record)
}

// durableDedupTTL bounds how long Handle's own durable record-level claim
// remembers a record as fully, successfully DONE, once dispatchByType has
// actually returned nil for it. Unlike slaengine's own clockTTL (90 days —
// a clock's own display data genuinely needs to outlive the clock itself),
// this claim exists purely to survive the one real trigger for a stale
// redelivery: a consumer-group rebalance or a process restart (deploy,
// crash, OOM). That window is realistically minutes, not months — 3 days
// is already generous slack on top of it, and keeps this from
// accumulating one key per record ever handled for anywhere near as long.
const durableDedupTTL = 3 * 24 * time.Hour

// durableDedupInProgressTTL bounds how long a claim lives BEFORE
// dispatchByType has returned anything — see durablyClaimRecord's own doc
// comment for why this must be short and separate from durableDedupTTL. A
// CodeRabbit review on an earlier version of this claim caught a real gap
// it had: claiming at the full 3-day TTL *before* dispatch meant a process
// killed mid-handler (OOM, a deploy, a crash) left the record claimed —
// indistinguishable from "succeeded" — for up to 3 days, even though it was
// never actually sent; Kafka always redelivers an unclaimed-offset record
// after such a crash (eventbus.Consumer commits only once Handle returns —
// see Consumer.Run's own doc comment), and that redelivery would have been
// wrongly skipped as a stale repeat of a record that, in truth, had never
// completed at all — turning a crash into a silently dropped notification,
// a worse failure than the duplicate-send bug this whole feature exists to
// fix. 10 minutes is comfortably above this service's own real per-record
// processing time (outbound HTTP calls included, normally well under a
// second) while still being "minutes," not "days," so a crash self-heals
// quickly rather than stranding the record.
const durableDedupInProgressTTL = 10 * time.Minute

// durableDedupKeyPrefix namespaces Handle's own claim keys in a Redis
// instance this service already shares with slaengine's own wake
// index/clock hashes/tier claims — a distinct prefix keeps the two
// families of keys from ever colliding.
const durableDedupKeyPrefix = "dispatch:handled:"

// durablyClaimRecord atomically claims baseKey for this call via Redis
// SETNX, at durableDedupInProgressTTL (NOT the full durableDedupTTL — see
// that constant's own doc comment for the crash-safety reason) —
// claimed=true means this call should go on to dispatch the record;
// claimed=false means the key already exists, which means EITHER a past
// call already fully succeeded at it (markRecordDone upgraded the key to
// durableDedupTTL) OR some call — possibly this very record's own earlier,
// now-crashed attempt — is or recently was actively working on it. Both
// are correctly treated the same way, as "don't dispatch again right now":
// the first because it is genuinely done, the second because a duplicate
// concurrent attempt must not run alongside one that may still be
// in-flight. The only case this can get wrong is a crashed attempt's own
// stale claim — bounded to durableDedupInProgressTTL, after which it
// expires and the next redelivery proceeds normally. A nil redisDedup
// (Redis not configured for this deployment) always reports claimed=true:
// this whole mechanism is simply unavailable, the same as before it
// existed, not a reason to refuse processing. A Redis error also reports
// claimed=true (fail open, logged) — never refuse to process a real event
// just because this one durability check couldn't be made; the in-memory
// done/chatKey guards elsewhere in this file still cover the common
// same-process-retry case regardless of whether this one succeeds.
func (d *Dispatcher) durablyClaimRecord(ctx context.Context, baseKey string) (claimed bool) {
	if d.redisDedup == nil {
		return true
	}
	ok, err := d.redisDedup.SetNX(ctx, durableDedupKeyPrefix+baseKey, 1, durableDedupInProgressTTL).Result()
	if err != nil {
		slog.WarnContext(ctx, "dispatch: durable dedup check failed, processing the record anyway", "err", err)
		return true
	}
	return ok
}

// markRecordDone upgrades a claim durablyClaimRecord made to the full
// durableDedupTTL, called ONLY once dispatchByType has actually returned
// nil for this record — this is the one moment a redelivery of this exact
// content should be remembered and skipped for days, not minutes. Using a
// plain Set (not SetNX) deliberately overwrites durablyClaimRecord's own
// short-lived marker unconditionally; there is nothing to race against
// here since this call owns the claim it is extending. A nil redisDedup is
// a no-op, matching durablyClaimRecord's own posture; a Redis error here is
// logged and otherwise ignored — the record did genuinely succeed either
// way, and the only consequence of this failing is that the short
// in-progress TTL (not the long done one) governs how soon a later
// redelivery would be let back through, which only reopens the original
// duplicate-send risk for a narrow window rather than losing anything.
func (d *Dispatcher) markRecordDone(ctx context.Context, baseKey string) {
	if d.redisDedup == nil {
		return
	}
	if err := d.redisDedup.Set(ctx, durableDedupKeyPrefix+baseKey, 1, durableDedupTTL).Err(); err != nil {
		slog.WarnContext(ctx, "dispatch: failed to extend durable dedup claim to its full TTL after a successful record", "err", err)
	}
}

// releaseDurableRecordClaim gives back a claim durablyClaimRecord made,
// called ONLY when dispatchByType reports an error for this record — a
// claim is never released on success (markRecordDone extends it instead).
// A record that failed has to be releasable, or a real retry (the
// overwhelmingly more common reason Handle is called twice for the same
// record) would be silently swallowed as if it were a stale redelivery.
// Takes a context already detached from the caller's own (via
// context.WithoutCancel, see Handle's own call site) specifically so a
// shutdown that cancels ctx mid-handler — which is exactly one of the
// failure paths this whole claim exists to be safe against — doesn't also
// prevent the release itself from running; with durablyClaimRecord's own
// short durableDedupInProgressTTL, a release that still fails for some
// other reason now only delays a retry by minutes, not days. A nil
// redisDedup is a no-op, matching durablyClaimRecord's own posture.
func (d *Dispatcher) releaseDurableRecordClaim(ctx context.Context, baseKey string) {
	if d.redisDedup == nil {
		return
	}
	if err := d.redisDedup.Del(ctx, durableDedupKeyPrefix+baseKey).Err(); err != nil {
		slog.WarnContext(ctx, "dispatch: failed to release durable dedup claim after a failed record, a retry may be delayed until it expires", "err", err)
	}
}

// durableDedupReleaseTimeout bounds releaseDurableRecordClaim's/
// markRecordDone's own detached context (see Handle's own call sites) —
// generous for a single Redis round trip, short enough to never meaningfully
// delay Handle's own return.
const durableDedupReleaseTimeout = 5 * time.Second

// recordRef is a best-effort set of identifying fields pulled from an
// event's envelope and payload, for attribution on an error returned from
// Handle only — never used for dispatch logic. A field is left empty when
// the envelope couldn't be decoded far enough to have one (the raw bytes
// aren't valid JSON) or the payload simply doesn't carry it. The payload
// read is deliberately lenient (plain json.Unmarshal, not decodeStrict): a
// payload events.Validate rejects for ONE missing required field has still
// decoded every other field it did carry (decodeStrict's own unmarshal step
// runs to completion before the required-field check does), so caseNumber/
// wso2CaseId/commentId are there to read even on a validation failure.
type recordRef struct {
	entityID string
	// isIncident is env.Type's own "incident."-prefix test -- incident.*
	// payloads carry no caseId/caseNumber field of their own (see events.go's
	// IncidentCreatedPayload/IncidentAssignedPayload), only a "number", and
	// the envelope's own identity is an incident id, not a case id; both the
	// field read below and the label String renders switch on this.
	isIncident bool
	commentID  string
	caseNumber string
	wso2CaseID string
}

func recordRefFor(env events.Envelope) recordRef {
	ref := recordRef{entityID: env.EntityID, isIncident: strings.HasPrefix(string(env.Type), "incident.")}
	var common struct {
		CommentID  string `json:"commentId"`
		CaseNumber string `json:"caseNumber"`
		Number     string `json:"number"`
		WSO2CaseID string `json:"wso2CaseId"`
	}
	_ = json.Unmarshal(env.Payload, &common)
	ref.commentID = common.CommentID
	if ref.isIncident {
		ref.caseNumber = common.Number
	} else {
		ref.caseNumber = common.CaseNumber
	}
	ref.wso2CaseID = common.WSO2CaseID
	return ref
}

// String renders this ref for appending to an error. wso2CaseId is
// preferred over caseNumber/number when both are present — they identify the
// same row, so reporting both is redundant; caseNumber/number only appears
// when wso2CaseId is not available. The entity id and the number-ish field
// are both labeled incidentId/number rather than caseId/caseNumber for an
// incident.* event, matching what the envelope and payload actually are.
func (r recordRef) String() string {
	var parts []string
	if r.entityID != "" {
		if r.isIncident {
			parts = append(parts, "incidentId="+r.entityID)
		} else {
			parts = append(parts, "caseId="+r.entityID)
		}
	}
	if r.commentID != "" {
		parts = append(parts, "commentId="+r.commentID)
	}
	if r.wso2CaseID != "" {
		parts = append(parts, "wso2CaseId="+r.wso2CaseID)
	} else if r.caseNumber != "" {
		if r.isIncident {
			parts = append(parts, "number="+r.caseNumber)
		} else {
			parts = append(parts, "caseNumber="+r.caseNumber)
		}
	}
	return strings.Join(parts, " ")
}

// wrapWithRef appends ref's identifying fields to err, so the
// "eventbus: handler failed" log line (which only ever logs err's own text —
// see internal/eventbus's own package doc for why that package stays
// payload-agnostic) carries enough to find the record without a DB query.
func wrapWithRef(err error, ref recordRef) error {
	if err == nil {
		return nil
	}
	if s := ref.String(); s != "" {
		return fmt.Errorf("%w [%s]", err, s)
	}
	return err
}

// Handle implements eventbus.Handle. A non-nil return causes the caller
// (eventbus.Consumer) to retry — see its package doc for the retry policy.
func (d *Dispatcher) Handle(ctx context.Context, record eventbus.Record) error {
	var env events.Envelope
	if err := json.Unmarshal(record.Value, &env); err != nil {
		return fmt.Errorf("dispatch: decode envelope: %w", err)
	}
	// Known even when env.Type turns out to be unrecognized or env.Payload
	// fails events.Validate below — see recordRefFor's own doc comment.
	ref := recordRefFor(env)
	if !env.Type.IsKnown() {
		return wrapWithRef(fmt.Errorf("dispatch: unknown event type %q", env.Type), ref)
	}
	// The only validation boundary left in this service: callers publish
	// directly to the event bus now (see events.Validate's doc comment), so
	// nothing has checked this record's required fields before it reaches
	// here.
	if err := events.Validate(env.EntityID, env.Type, env.Payload); err != nil {
		return wrapWithRef(fmt.Errorf("dispatch: invalid payload: %w", err), ref)
	}

	// Checked before dispatching to any handler, and independent of every
	// handler's own fine-grained (and in-memory-only) chatKey/done
	// tracking below — see redisDedup's own doc comment for the
	// restart/rebalance gap this closes. A record already in progress or
	// already fully handled is skipped outright, never reaching a single
	// handler.
	if ownsItsDedup(env.Type) {
		return wrapWithRef(d.dispatchByType(ctx, record, env), ref)
	}
	baseKey := recordBaseKey(record)
	if !d.durablyClaimRecord(ctx, baseKey) {
		slog.InfoContext(ctx, "dispatch: record already in progress or already processed, skipping", "type", string(env.Type))
		return nil
	}

	err := d.dispatchByType(ctx, record, env)
	// A detached, short-lived context for the release/extend call below —
	// ctx itself may already be cancelled (e.g. a shutdown interrupted
	// dispatchByType, which is exactly one of the crash-like scenarios this
	// claim exists to be safe against), and a cancelled context would make
	// either Redis call fail immediately, defeating the point.
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), durableDedupReleaseTimeout)
	defer cancel()
	if err != nil {
		d.releaseDurableRecordClaim(releaseCtx, baseKey)
	} else {
		d.markRecordDone(releaseCtx, baseKey)
	}
	return wrapWithRef(err, ref)
}

// ownsItsDedup reports whether an event type's handler keeps its own durable
// duplicate record, so Handle's record-level claim is not taken for it.
//
// project.reactivated (the "Back to Open state" email) does: its
// ReactivationLedger reserves the notice before the send and marks it sent
// after, and a delivery that finds a reservation held waits for it to be
// released, marked sent or expired. The record-level claim treats "in
// progress" like "done": after a crash between the claim and the send, the
// redelivery seconds later would find the claim held, be skipped and
// committed, and the email would never be sent. With the claim skipped, the
// redelivery reaches the handler, waits out the crashed attempt's
// reservation, and sends. The ledger also keys by project and reactivatedOn,
// not by the record's bytes, and keeps a sent notice for 30 days, not 3.
func ownsItsDedup(t events.Type) bool {
	return t == events.TypeProjectReactivated
}

// dispatchByType is Handle's own event-type switch, split out so Handle
// itself can wrap it with the durable record-level claim above without
// touching any of these cases' own logic.
func (d *Dispatcher) dispatchByType(ctx context.Context, record eventbus.Record, env events.Envelope) error {
	switch env.Type {
	case events.TypeCaseCreated:
		return d.handleCaseCreated(ctx, record, env.Payload)
	case events.TypeCommentAdded:
		return d.handleCommentAdded(ctx, record, env.Payload)
	case events.TypeStatusChanged:
		return d.handleStatusChanged(ctx, record, env.Payload)
	case events.TypeCaseAssigned:
		return d.handleCaseAssigned(ctx, record, env.Payload)
	case events.TypeCaseAcknowledged:
		return d.handleCaseAcknowledged(ctx, record, env.Payload)
	case events.TypeSeverityChanged:
		return d.handleSeverityChanged(ctx, record, env.Payload)
	case events.TypeWorkaroundProvided:
		return d.handleWorkaroundProvided(ctx, env.Payload)
	case events.TypeCaseTypeChanged:
		return d.handleCaseTypeChanged(ctx, env.Payload)
	case events.TypeIncidentCreated:
		return d.handleIncidentCreated(ctx, record, env.EntityID, env.Payload)
	case events.TypeIncidentAssigned:
		return d.handleIncidentAssigned(ctx, record, env.EntityID, env.Payload)
	case events.TypeIncidentPriorityElevated:
		// The call-escalation ladder (internal/paging) owns this event; the
		// dispatcher only registers any SLA clock the raised priority started.
		d.registerElevatedIncidentClocks(ctx, env.EntityID, env.Payload)
		return nil
	case events.TypeIncidentAcknowledged, events.TypeIncidentCommentAdded:
		// The incident call-escalation ladder (internal/paging) owns
		// these two; the notification dispatcher reacts to neither. Same
		// reasoning as the sla.* case below — erroring here would burn this
		// consumer's retries and dead-letter a perfectly valid event that
		// simply is not this consumer's concern.
		return nil
	case events.TypeCaseEscalated:
		return d.handleCaseEscalated(ctx, record, env.Payload)
	case events.TypeCRApprovalRequested:
		return d.handleCRApprovalRequested(ctx, record, env.Payload)
	case events.TypeCRPlanDateNotice:
		return d.handleCRPlanDateNotice(ctx, record, env.Payload)
	case events.TypeOutageNotificationDue, events.TypeOutageCommunicationDue:
		return d.handleOutageNotice(ctx, env.Type, env.Payload)
	case events.TypeOutageStatusPageDue:
		return d.handleStatusPageDue(ctx, env.Payload)
	case events.TypeCloudStatusSnapshot:
		return d.handleCloudStatusSnapshot(ctx, env.Payload)
	case events.TypeProjectContactInvited:
		return d.handleProjectContactInvited(ctx, record, env.Payload)
	case events.TypeProjectContactRegistered:
		return d.handleProjectContactRegistered(ctx, record, env.Payload)
	case events.TypeProjectReactivated:
		return d.handleProjectReactivated(ctx, record, env.Payload)
	case events.TypeApprovalRequested:
		return d.handleApprovalRequested(ctx, env.Payload)
	case events.TypeApprovalDecided:
		return d.handleApprovalDecided(ctx, env.Payload)
	case events.TypeSRCreated:
		return d.handleSRCreated(ctx, record, env.Payload)
	case events.TypeSRAcknowledged:
		return d.handleSRAcknowledged(ctx, record, env.Payload)
	case events.TypeSRCommentAdded:
		return d.handleSRCommentAdded(ctx, record, env.Payload)
	case events.TypePagingTestCallRequested:
		return d.handlePagingTestCall(ctx, env.Payload)
	case events.TypeMailAlertReceived:
		return d.handleMailAlert(ctx, env.Payload)
	case events.TypeCaseGitHubIssueOpened:
		return d.handleCaseGitIssueOpened(ctx, env.Payload)
	case events.TypePagingStopRequested:
		return d.handlePagingStop(ctx, env.Payload)
	case events.TypeIncidentSpecialOpsAlert:
		return d.handleSpecialOpsAlert(ctx, env.EntityID, env.Payload)
	case events.TypeSLATierReached:
		// Published by internal/slaengine's own Engine.Tick (a poller, not
		// a consumer of this topic) — nothing here reacts to it yet; it
		// exists for whatever future notification or other system consumes
		// it. Declared in KnownTypes/Validate so a malformed one is still
		// rejected, but this dispatcher's own main/DLQ consumers get a full
		// copy of this topic too and must not dead-letter a record that
		// simply isn't their concern — returning nil (not an error) is
		// required here: erroring would burn this consumer's retries for an
		// event that was never broken.
		return nil
	case events.TypeSLARecalculationRequested:
		return d.handleSLARecalculationRequested(ctx, env.Payload)
	default:
		return fmt.Errorf("dispatch: unknown event type %q", env.Type)
	}
}

// handleCaseCreated has two independent reactions: the case-created email
// (per resolved recipient link) and a Google Chat alert, always to the
// fixed chataudience.IncidentMonitor audience (no team detection, no
// per-product routing — this service has no real per-product Chat space
// need). The Chat alert always targets the CSM portal's case link
// (links.CSMLink), not a per-recipient link, since there's no per-recipient
// audience for a Chat post the way there is for email.
//
// Every reaction here — each email group and the Chat alert — has
// per-record idempotency tracking: a real-world failure mode this was
// missing until it actually happened — a persistently-failing step (e.g. a
// misconfigured email OAuth2 client) means every one of eventbus.Consumer's
// 3 retries, and then the DLQ consumer's own 3 retries, re-runs this whole
// function, so an unguarded already-succeeded channel would repost/resend
// up to 6 times for one event before the failing one is ever fixed. Email
// groups are tracked inside sendPerGroup itself (see its own doc comment);
// chatKey is tracked here directly. Both kinds are forgotten together,
// once the whole call succeeds (len(errs) == 0, so Handle is about to
// return nil — no more retries coming) or record.NoMoreRetries is true (no
// further retry coming at all, on this topic or the dead-letter one — see
// its doc comment) — never on an individual channel's own success alone,
// which would release it while other channels in this same call are still
// failing and eventbus.Consumer keeps retrying, immediately re-arming that
// channel to resend on the very next attempt. Releasing is also
// ownership-gated for both kinds — see forgetEmailGroups' doc comment for
// the live duplicate-email bug that closed.
func (d *Dispatcher) handleCaseCreated(ctx context.Context, record eventbus.Record, raw json.RawMessage) error {
	var p events.CaseCreatedPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode case.created payload: %w", err)
	}

	// Registered before anything is claimed: a concurrent call for the same
	// record (a rebalance redelivery) must count this one as in flight, or it
	// could release the keys -- the SRE room card's among them -- while this
	// call is still sending.
	baseKey := recordBaseKey(record)
	chatKey := baseKey + "/chat"
	sreRoomKey := baseKey + "/sre-room"
	endRecord := d.beginRecord(baseKey)

	// The S0 SRE room card runs beside everything below and is waited for only
	// at the end (startCaseSRERoomCard), so it reaches the room about as fast as
	// an incident's card, ahead of the SRE ladder's first rung, and the SLA
	// clocks, emails and Incident Monitor card are neither delayed nor changed.
	sreDone := closedDone
	if isCustomerCase(p.CaseType) {
		if rooms := d.caseSRERooms(ctx, events.TypeCaseCreated, p.CaseID, p.Priority, p.SRETeamName); len(rooms) > 0 && d.claim(sreRoomKey) {
			card := caseSRERoomCard(p.CaseID, p.CaseNumber, p.WSO2CaseID, p.SRETeamName, p.Priority, p.CaseTitle, p.Product, p.ProjectName, d.links.CSMLink(p.CaseID))
			card.ThreadKey = notifications.CaseS0ThreadKey(p.CaseID, record.Value)
			sreDone = d.startCaseSRERoomCard(ctx, events.TypeCaseCreated, p.CaseID, rooms, card)
		}
	}

	// Independent of, and does not block, every reaction below — see
	// slaEngineService's own doc comment. CreatedAt is RFC3339 on every
	// real publisher (see events.CaseCreatedPayload.CreatedAt); a value
	// that fails to parse skips registration rather than guessing a
	// fallback "now" that would start every clock from the wrong instant.
	//
	// A service request's SLA state stays UI-only (entity-service's own
	// sla/clock-state tables already track and expose it) -- a breach alert
	// here would route to the account's default CRE team, which is often
	// not the SRE group actually working the SR, a reported false-signal
	// problem. Rather than register clocks here and suppress the alert
	// later (slaengine.sendBreachAlert's own CaseType check still exists,
	// purely as a backstop for a clock that was already registered before
	// this skip existed), skip registration outright for this one case
	// type: there is nothing for this engine to track or wake up for, so
	// there is no reason to write it into Redis at all.
	if d.slaEngine != nil && p.CaseType != "SERVICE_REQUEST" {
		createdAt, err := time.Parse(time.RFC3339, p.CreatedAt)
		if err != nil {
			slog.WarnContext(ctx, "dispatch: case.created createdAt not RFC3339, sla clocks not registered", "caseId", p.CaseID, "createdAt", p.CreatedAt, "err", err)
		} else {
			d.slaEngine.RegisterClocks(ctx, p.CaseID, p.Priority, createdAt, p.CaseNumber, p.WSO2CaseID, p.CaseTitle, p.CaseType, p.EngagementType, p.Product, p.Team)
		}
	}

	var errs []error

	// Resolved once, outside sendPerGroup's own render callback (which runs
	// once per recipient-link group — at most two today): a truncated
	// description must be fetched exactly once per event, never once per
	// group. The Google Chat alert below deliberately keeps using p.Product/
	// p.Team/etc. (not this) — it never reads Description/CaseComment at
	// all, so it has nothing to recover here.
	fullDescription := d.resolveFullCaseDescription(ctx, p.DescriptionTruncated, p.Description, p.CaseID)
	description := d.lazyInlineImages(ctx, fullDescription, inlineimages.Scope{WorkItemID: p.CaseID})

	groups, groupUserIDs, err := d.groupByAudience(ctx, p.Recipients, p.CustomerRecipients, p.RecipientUserIDs, p.ProjectID, p.CaseID)
	if err != nil {
		errs = append(errs, err)
	} else {
		caseRef := displayCaseRef(p.CaseNumber, p.CaseID)
		subject := subjectLine(p.WSO2CaseID, p.CaseNumber, p.CaseID, p.CaseTitle)
		var emailErr error
		_, emailErr = d.sendPerGroup(ctx, baseKey, groups, groupUserIDs, subject, d.links.CSMLink(p.CaseID), func(caseLink, intendedFor string) (string, []notifications.InlineImage) {
			return notifications.RenderCaseCreatedEmail(notifications.CaseCreatedEmailData{
				ReporterName:              p.ReporterName,
				ProjectName:               p.ProjectName,
				CaseNumber:                caseRef,
				CaseTitle:                 p.CaseTitle,
				CaseType:                  emailCaseTypeLabel(p.CaseType),
				Priority:                  emailSeverityLabel(p.Priority),
				Product:                   p.Product,
				CreatedAt:                 p.CreatedAt,
				Description:               description(),
				IncidentImpactDescription: p.IncidentImpactDescription,
				CaseLink:                  caseLink,
				CommentLink:               commentLinkFor(caseLink, ""),
				IntendedFor:               intendedFor,
			})
		})
		if emailErr != nil {
			errs = append(errs, emailErr)
		}
	}

	// Chat is deliberately skipped for entity-service's three remaining
	// non-"case" types (engagement, service_request, announcement) —
	// explicit product direction: those types notify their audience by
	// email only. An exclude-list rather than an include-list on purpose:
	// CaseType is a freeform display string in general (only
	// entity-service's own real payloads use this exact UPPER_SNAKE
	// vocabulary), so anything else — including "CASE" itself, an empty
	// value, or an unrecognized one — stays chat-eligible, matching this
	// file's own established "don't suppress on an unrecognized value"
	// convention (see e.g. the unmatched-product Chat-space fallback).
	// security_report_analysis is its own case below: it does get a Chat
	// alert, just a dedicated card with no severity line (that type never
	// carries one) rather than SendCaseCreatedAlert's.
	//
	// Also skipped for a LOW/S4-severity "case" — explicit product
	// direction: S4 is WSO2's own best-efforts support tier and doesn't
	// warrant a Chat alert the way S0-S3 do. Only affects "case" in
	// practice (the other three excluded types never carry a severity at
	// all, so p.Priority is always "" for them, never "LOW").
	//
	// chatKey is simply never claimed when skipped; forgetting an unclaimed
	// key below is a harmless no-op (see Dispatcher.forget), so nothing
	// else in this function needs to change. Always resolves to the fixed
	// chataudience.IncidentMonitor audience (no team detection, no
	// per-product routing — see googleChatSender's own doc comment); an
	// unconfigured audience is a no-op inside SendCaseCreatedAlert itself,
	// not distinguishable here from a genuine send, so there's no "empty
	// product, skip" branch left the way there used to be.
	switch {
	case isLowSeverity(p.Priority):
		// No chat — see the doc comment above.
	case isSecurityReportAnalysisCaseType(p.CaseType):
		chatOwned := d.claim(chatKey)
		if chatOwned {
			caseLink := d.links.CSMLink(p.CaseID)
			title := truncateTitle(p.CaseTitle, maxChatTitleLength)
			chatErr := d.googleChat.SendSecurityReportAnalysisAlert(ctx, chataudience.IncidentMonitor, displayCaseRef(p.CaseNumber, p.CaseID), p.WSO2CaseID, p.Product, title, p.Team, caseLink)
			if chatErr != nil {
				errs = append(errs, chatErr)
				d.forget(chatKey)
			}
		}
	case !isNonCaseCaseType(p.CaseType):
		chatOwned := d.claim(chatKey)
		if chatOwned {
			caseLink := d.links.CSMLink(p.CaseID)
			title := truncateTitle(p.CaseTitle, maxChatTitleLength)
			severityLabel, severityColor := severityLabelAndColor(p.Priority)
			chatErr := d.googleChat.SendCaseCreatedAlert(ctx, chataudience.IncidentMonitor, severityLabel, severityColor, displayCaseRef(p.CaseNumber, p.CaseID), p.WSO2CaseID, p.Product, title, p.Team, caseLink)
			if chatErr != nil {
				errs = append(errs, chatErr)
				d.forget(chatKey)
			}
		}
	}

	// ABT case alert rules post at every severity: the S4 skip above is
	// Incident Monitor's alone.
	if abtKind, heading, ok := abtCreatedAlert(p.CaseType); ok {
		abtTeam, noABT := abtalerts.ResolveTeam(p.ABTTeam, p.Team, p.NoABT)
		card := notifications.ABTCaseAlert{
			Heading: heading, HeadingColor: abtOpenColor,
			Team: abtTeam, ProductName: p.Product, ProjectName: p.ProjectName,
			CaseNumber: displayCaseRef(p.CaseNumber, p.CaseID), WSO2CaseID: p.WSO2CaseID,
			CaseTitle: truncateTitle(p.CaseTitle, maxChatTitleLength), CaseLink: d.links.CSMLink(p.CaseID),
		}
		if p.Priority != "" {
			card.SeverityLabel, card.SeverityColor = severityLabelAndColor(p.Priority)
		}
		abtAlert := abtalerts.Alert{Team: abtTeam, NoABT: noABT, Kind: abtKind, Severity: p.Priority}
		d.sendABTAlerts(ctx, baseKey, p.CaseID, abtAlert, card)
	}

	// record.NoMoreRetries always forgets every key unconditionally,
	// regardless of ownership or concurrent siblings — see
	// handleIncidentCreated's matching comment for why (and why this must
	// not be record.IsFinalAttempt: a record dead-lettered off the main
	// topic gets a fresh attempt cycle on the DLQ topic under the exact
	// same content key — see recordBaseKey — so releasing on the main
	// topic's own final attempt would reopen an already-succeeded channel
	// to being reclaimed and resent there). Safe because there is no future
	// retry left to ever reclaim-and-resend a key regardless of who
	// currently holds it.
	//
	// Otherwise, only release once endRecord reports it's safe to — i.e.
	// this is the last call still in flight for baseKey, and neither it nor
	// any sibling that ran concurrently with it ever hit an error. Gating
	// on chatOwned && len(errs) == 0 alone (this function's own narrow
	// view, checked before beginRecord existed) was a real bug: a call
	// that lost the claim race for every email group attempts nothing for
	// email, so its own errs stays nil regardless — that let a losing call
	// release chatKey while a different, still in-flight call was
	// genuinely mid-SendEmail for the very same record. See beginRecord's
	// own doc comment for the full reasoning. Once endRecord confirms it's
	// safe, every group in the original groups map is released directly
	// (not just whatever this call itself happened to claim) — same
	// reasoning as the NoMoreRetries branch: confirmed safe regardless of
	// exact ownership.
	// endRecord must run exactly once per call — it decrements beginRecord's
	// refcount — so it's called unconditionally here rather than only
	// inside the else-if, even though its result is ignored on the
	// NoMoreRetries branch.
	// The SRE room card's own key is released below with the rest, so it must
	// be done first: a retry then never races the card it is about to re-claim.
	<-sreDone
	safeToRelease := endRecord(len(errs) > 0)
	if record.NoMoreRetries || safeToRelease {
		d.forget(chatKey)
		d.forget(sreRoomKey)
		d.releaseABTKeys(baseKey)
		d.forgetEmailGroups(baseKey, slices.Collect(maps.Keys(groups)))
	}

	return errors.Join(errs...)
}

// commentAuthorSystem is the display name shown for a case comment with no author name.
const commentAuthorSystem = "System"

// abtCreatedAlert maps a case.created caseType to its rule kind and heading,
// split the same way as the Incident Monitor card; ok is false for non-case
// types.
func abtCreatedAlert(caseType string) (kind abtalerts.Kind, heading string, ok bool) {
	switch {
	case isSecurityReportAnalysisCaseType(caseType):
		return abtalerts.KindSecurityReportNew, "New Security Report", true
	case abtalerts.NotACase(caseType):
		return "", "", false
	default:
		return abtalerts.KindCaseNew, "New Case", true
	}
}

// abtGatedFieldsSent reports whether a case.status_changed or case.escalated
// event carries entity-service's ABT fields (CASE_EVENTS_ABT_FIELDS_ENABLED),
// which are sent or left out together. team is the resolved ABT team
// (abtalerts.ResolveTeam). Without the fields the team is unknown, and a case
// with neither a team nor a type gets no card, rather than a wrong one. With
// them, an empty team still reaches a "No ABT assigned" space only when the
// event's noAbt confirms it (abtalerts.Alert.NoABT).
func abtGatedFieldsSent(team, caseType string) bool {
	return team != "" || caseType != ""
}

// abtSeverityFieldsSent reports whether a case.severity_changed event carries
// entity-service's ABT fields. Its team and severities predate them and are
// always sent, so only caseType (always set when the fields are on) tells.
// case.created needs no such check: its caseType predates ABT case alerts and
// is always sent.
func abtSeverityFieldsSent(caseType string) bool {
	return caseType != ""
}

// handleCommentAdded's email step is tracked the same way handleCaseCreated's
// is (see sendPerGroup's own doc comment) — a group that already sent must
// not resend just because another group in the same record is still
// failing.
func (d *Dispatcher) handleCommentAdded(ctx context.Context, record eventbus.Record, raw json.RawMessage) error {
	var p events.CommentAddedPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode case.comment_added payload: %w", err)
	}
	// A comment posted by an automated integration with no resolvable author
	// arrives with a blank Name; every reader-facing rendering below shows it
	// as "System". Defaulted once, here, before any consumer sees p.
	if strings.TrimSpace(p.Name) == "" {
		p.Name = commentAuthorSystem
	}

	d.checkFrustration(ctx, record, p)

	// Independent of, and does not block, every reaction above/below — see
	// slaEngineService's own doc comment. Entity-service has already
	// confirmed IsSupportEngineerResponse (it owns the role data); this
	// dispatcher does no role/identity resolution of its own.
	if d.slaEngine != nil && p.IsSupportEngineerResponse {
		d.slaEngine.CompleteResponseClock(ctx, p.CaseID)
	}

	recipients := p.Recipients
	if p.IsInternalNote {
		// An internal note goes only to operator-domain addresses, checked
		// here and not left to the publisher's customerRecipients: a
		// misclassified external address must still never get one (entity-service
		// applies the same rule before publishing). Nothing left is a no-op,
		// not an error, as for a note whose recipients were all customers.
		recipients = slices.DeleteFunc(slices.Clone(p.Recipients), func(e string) bool { return !recipientlinks.IsOperatorAddress(e) })
		if len(recipients) == 0 {
			slog.InfoContext(ctx, "dispatch: internal note not sent, no recipient is on the operator domain", "caseID", p.CaseID)
			return nil
		}
	}
	groups, groupUserIDs, err := d.groupByAudience(ctx, recipients, p.CustomerRecipients, p.RecipientUserIDs, p.ProjectID, p.CaseID)
	if err != nil {
		return err
	}
	if p.IsInternalNote {
		// An internal note (a work note — never meant for a customer's
		// eyes) must never be emailed to a customer-portal recipient,
		// however they ended up on this event's Recipients — entity-service
		// is one layer of that (see its own CLAUDE.md), but this must hold
		// regardless of what it published. groupByLink has already
		// classified every recipient into its own portal-audience group via
		// recipientlinks.Resolver's role-first/domain-fallback check (the
		// same "roles with internal" classification this repo uses
		// everywhere else), so keeping only the CSM-portal group is enough
		// — CSMLink is deterministic (no customer-facing equivalent, see
		// its own doc comment), so no further per-recipient lookup is
		// needed here. A work note with no internal recipients left after
		// this (e.g. entity-service only resolved external watchers) simply
		// sends nothing — sendPerGroup is a no-op over an empty map.
		csmLink := d.links.CSMLink(p.CaseID)
		for link := range groups {
			if link != csmLink {
				delete(groups, link)
				delete(groupUserIDs, link)
			}
		}
	}
	baseKey := recordBaseKey(record)
	subject := subjectLine(p.WSO2CaseID, p.CaseNumber, p.CaseID, p.CaseTitle)
	// Resolved once, outside sendPerGroup's own render callback — see
	// handleCaseCreated's identical reasoning. checkFrustration above
	// deliberately keeps using p.CaseComment (the stripped, already-delivered
	// text): frustration analysis works on the words, which survive
	// stripping untouched — only the embedded image itself is gone — so it
	// has no reason to pay for this fetch too.
	fullComment := d.resolveFullCommentContent(ctx, p.CaseCommentTruncated, p.CaseComment, p.CommentID)
	caseComment := d.lazyInlineImages(ctx, fullComment, inlineimages.Scope{WorkItemID: p.CaseID})
	owned, sendErr := d.sendPerGroup(ctx, baseKey, groups, groupUserIDs, subject, d.links.CSMLink(p.CaseID), func(caseLink, intendedFor string) (string, []notifications.InlineImage) {
		if p.IsInternalNote {
			// See events.CommentAddedPayload.IsInternalNote's own doc
			// comment: a distinct layout, and WSO2CaseID (not CaseNumber)
			// as the case reference — this audience is always wso2.com
			// staff, who recognize the internal reference, not ServiceNow's
			// own case number.
			return notifications.RenderInternalNoteEmail(p.Name, displayInternalRef(p.WSO2CaseID, p.CaseID), p.CaseTitle, caseComment(), commentLinkFor(caseLink, p.CommentID), caseLink, intendedFor)
		}
		if isAnnouncementCaseType(p.CaseType) {
			// An announcement's author is not shown to its project contacts.
			return notifications.RenderAnnouncementCommentAddedEmail(displayCaseRef(p.CaseNumber, p.CaseID), p.CaseTitle, caseComment(), commentLinkFor(caseLink, p.CommentID), caseLink, intendedFor)
		}
		return notifications.RenderCommentAddedEmail(p.Name, displayCaseRef(p.CaseNumber, p.CaseID), p.CaseTitle, caseComment(), commentLinkFor(caseLink, p.CommentID), caseLink, intendedFor)
	})
	if record.NoMoreRetries {
		d.forgetEmailGroups(baseKey, slices.Collect(maps.Keys(groups)))
	} else if sendErr == nil {
		d.forgetEmailGroups(baseKey, owned)
	}
	return sendErr
}

// checkFrustration runs ai-escalate-comment-detector's own OpenAI-backed
// analysis on a customer-authored comment and, when it crosses that
// service's own configured threshold, sends a Chat alert — routed through
// chataudience.Resolve exactly like an SLA breach alert (sendBreachAlert in
// internal/slaengine): the case's own team when it has a configured space,
// falling back to Incident Monitor, plus the Evaluation/Onboarding/Americas/
// weekend overlays. A failure on one resolved audience doesn't stop the
// others (errors.Join, same as sendBreachAlert), each logged individually.
//
// One exception: isMigrationEngagementComment (case type "engagement",
// engagement type "migration") ALSO adds chataudience.Migration on top of
// chataudience.Resolve's own decision — a migration engagement's frustration
// alert goes to both the case's own team/Incident Monitor (plus any
// Onboarding/Evaluation/Americas/weekend overlay) and the Migration
// audience, by explicit product direction.
//
// Deliberately best-effort and entirely independent of handleCommentAdded's
// own email-sending return value: a failure here (entity-service's role
// lookup, the detector call itself, or the Chat post) is logged and
// swallowed, never propagated as this record's own error — the email
// reaction to a new comment is the primary thing this handler exists for,
// and a problem with a newer, secondary feature must not cause Kafka to
// retry a comment whose email side has already succeeded.
//
// Claimed via recordBaseKey(record)+"/frustration" (the same per-record,
// content-keyed idempotency tracking as every other channel in this file —
// see claim's own doc comment), and deliberately NOT released on success the
// way handleCaseAcknowledged's/handleIncidentCreated's own single-channel
// shape does: those two are safe to forget-on-success because their own
// success/failure IS the whole function's return value, so a successful run
// is never retried at all. This call site is different — it runs
// unconditionally at the top of handleCommentAdded, whose return value is
// driven entirely by the EMAIL path below; a record retried solely because
// the email side failed would otherwise redo this step (a second OpenAI
// call, and a second Chat post) even though frustration detection itself
// already fully completed on the first attempt. Released only on
// record.NoMoreRetries (no further attempt coming, ever, on any topic — see
// recordBaseKey's own doc comment for why a DLQ redelivery shares the same
// key) — matching the exact repeated-Chat-alert-on-retry-and-DLQ-hand-off
// incident this file's own history already documents for the email/other
// Chat channels.
// isMigrationEngagementComment reports whether p landed on a migration
// engagement -- case type "engagement", engagement type "migration" --
// case/whitespace-insensitive, same convention as severityLabelAndColor.
func isMigrationEngagementComment(p events.CommentAddedPayload) bool {
	return strings.EqualFold(strings.TrimSpace(p.CaseType), "ENGAGEMENT") &&
		strings.EqualFold(strings.TrimSpace(p.EngagementType), "migration")
}

func (d *Dispatcher) checkFrustration(ctx context.Context, record eventbus.Record, p events.CommentAddedPayload) {
	if d.frustrationDetector == nil || p.IsInternalNote || p.AuthorEmail == "" || p.CaseComment == "" {
		return
	}

	frustrationKey := recordBaseKey(record) + "/frustration"
	if record.NoMoreRetries {
		// No further attempt will ever come for this record's content again
		// (main topic or DLQ) -- release unconditionally, the same
		// "regardless of who currently holds it" reasoning
		// forgetEmailGroups' own NoMoreRetries branch uses. Registered
		// before the claim attempt below (not after): on the actually-final
		// retry, claim() returning false (an earlier attempt still holds the
		// key, since nothing has forgotten it yet) would otherwise return
		// before ever reaching a forget placed after it, leaking the key
		// forever -- confirmed by a failing regression test before this
		// ordering was fixed.
		defer d.forget(frustrationKey)
	}
	if !d.claim(frustrationKey) {
		return
	}

	isCustomer, err := d.links.IsCustomer(ctx, p.AuthorEmail)
	if err != nil {
		slog.ErrorContext(ctx, "dispatch: frustration detection, classify comment author failed", "caseID", p.CaseID, "err", err)
		return
	}
	if !isCustomer {
		return
	}

	result, err := d.frustrationDetector.DetectEscalation(ctx, p.CaseID, p.CaseNumber, p.Product, p.CaseComment)
	if err != nil {
		slog.ErrorContext(ctx, "dispatch: frustration detection, detector call failed", "caseID", p.CaseID, "err", err)
		return
	}
	if !result.ShouldAlert {
		return
	}

	caseLink := d.links.CSMLink(p.CaseID)
	audiences := chataudience.Resolve(p.Team, p.IsEvaluationAccount, p.ProjectOnboardingStatus, d.clock(), d.googleChat.HasAudienceSpace)
	if isMigrationEngagementComment(p) {
		// A migration engagement's frustration alert ALSO goes to the
		// Migration audience, on top of whatever chataudience.Resolve
		// already decided (the case's own team/Incident Monitor, plus any
		// Onboarding/Evaluation/Americas/weekend overlay) -- by explicit
		// product direction, both the team actually working the case and
		// whoever is watching migration engagements should see the alert.
		found := false
		for _, a := range audiences {
			if a == chataudience.Migration {
				found = true
				break
			}
		}
		if !found {
			audiences = append(audiences, chataudience.Migration)
		}
	}
	for _, audience := range audiences {
		if err := d.googleChat.SendFrustrationAlert(ctx, audience, p.CaseNumber, p.WSO2CaseID, p.Product, result.Reason, result.FrustratedLevel, caseLink); err != nil {
			slog.ErrorContext(ctx, "dispatch: frustration detection, send chat alert failed", "caseID", p.CaseID, "audience", audience, "err", err)
		}
	}
}

// handleStatusChanged's email step is tracked the same way — see
// handleCommentAdded's doc comment.
func (d *Dispatcher) handleStatusChanged(ctx context.Context, record eventbus.Record, raw json.RawMessage) error {
	var p events.StatusChangedPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode case.status_changed payload: %w", err)
	}

	// Independent of, and does not block, the email reaction below — see
	// slaEngineService's own doc comment.
	if d.slaEngine != nil {
		d.slaEngine.ApplyStateEffects(ctx, p.CaseID, p.NewStatus)
	}

	// Registered before anything is claimed: email and the ABT cards are
	// separate channels released together on endRecord (see handleCaseCreated).
	baseKey := recordBaseKey(record)
	endRecord := d.beginRecord(baseKey)
	csmLink := d.links.CSMLink(p.CaseID)
	caseRef := displayCaseRef(p.CaseNumber, p.CaseID)
	var errs []error

	groups, groupUserIDs, err := d.groupByAudience(ctx, p.Recipients, p.CustomerRecipients, p.RecipientUserIDs, p.ProjectID, p.CaseID)
	if err != nil {
		errs = append(errs, err)
	} else {
		// Customers see Work In Progress and Waiting On WSO2 as one In
		// Progress state: they are emailed the merged label, and not at all
		// when the change is a move between the two. Only the customer-portal
		// group is affected (any link other than the CSM one); staff keep the
		// real status and every change.
		if !customerSeesStatusChange(p.PreviousStatus, p.NewStatus) {
			for caseLink := range groups {
				if caseLink != csmLink {
					delete(groups, caseLink)
					delete(groupUserIDs, caseLink)
				}
			}
		}
		title := p.CaseTitle
		if title == "" {
			// A publisher that hasn't been updated to send CaseTitle yet still
			// gets a meaningful subject rather than a blank title slot.
			title = "Status changed to " + p.NewStatus
		}
		subject := subjectLine(p.WSO2CaseID, p.CaseNumber, p.CaseID, title)
		render := func(caseLink, intendedFor string) (string, []notifications.InlineImage) {
			status := p.NewStatus
			if caseLink != csmLink {
				status = customerStatus(status)
			}
			return notifications.RenderStatusChangedEmail(
				caseRef, status, caseLink, commentLinkFor(caseLink, ""), intendedFor), nil
		}
		if _, sendErr := d.sendPerGroup(
			ctx, baseKey, groups, groupUserIDs, subject, csmLink, render,
		); sendErr != nil {
			errs = append(errs, sendErr)
		}
	}

	// Attempted even when the recipient lookup above failed. An older
	// publisher sends no Team, which matches no rule (abtGatedFieldsSent).
	abtTeam, noABT := abtalerts.ResolveTeam(p.ABTTeam, p.Team, p.NoABT)
	if heading, color, ok := abtStatusAlert(p.NewStatus); ok && !abtalerts.NotACase(p.CaseType) &&
		abtGatedFieldsSent(abtTeam, p.CaseType) {
		card := notifications.ABTCaseAlert{
			Heading: heading, HeadingColor: color, Team: abtTeam,
			ProductName: p.Product, ProjectName: p.ProjectName,
			CaseNumber: caseRef, WSO2CaseID: p.WSO2CaseID,
			CaseTitle: truncateTitle(p.CaseTitle, maxChatTitleLength), CaseLink: csmLink,
		}
		if prev := strings.TrimSpace(p.PreviousStatus); prev != "" {
			card.Detail = "was " + prev
		}
		if p.Severity != "" {
			card.SeverityLabel, card.SeverityColor = severityLabelAndColor(p.Severity)
		}
		kind := abtalerts.KindCaseWoW
		if isSecurityReportAnalysisCaseType(p.CaseType) {
			// Named, so it is told apart from a case's WoW in a shared space.
			kind = abtalerts.KindSecurityReportWoW
			card.Heading = "Security Report " + card.Heading
		}
		abtAlert := abtalerts.Alert{Team: abtTeam, NoABT: noABT, Kind: kind, Severity: p.Severity}
		d.sendABTAlerts(ctx, baseKey, p.CaseID, abtAlert, card)
	}

	safeToRelease := endRecord(len(errs) > 0)
	if record.NoMoreRetries || safeToRelease {
		d.forgetEmailGroups(baseKey, slices.Collect(maps.Keys(groups)))
		d.releaseABTKeys(baseKey)
	}
	return errors.Join(errs...)
}

// handleCRApprovalRequested emails the people a change request is waiting on.
//
// UNLIKE EVERY OTHER HANDLER HERE, it does not resolve recipients or build a
// subject. csm-flow-service's cr_approval_notice flow does both before
// publishing: the audience comes from an approval group or a project's
// contacts, and the subject reproduces ServiceNow's per-branch wording
// verbatim. Re-deriving either here would mean maintaining a second copy of
// logic that only exists to match a system being decommissioned. Only the
// subject's "[WSO2 Support]" prefix is changed, to the configured company name
// (crSubject).
//
// It also does not use groupByLink. That splits a case's recipients by which
// portal each should be linked to, and needs a caseID to do it — a change
// request has neither. Internal and customer audiences never share one notice
// (they are separate branches of the original flow), so the audience on the
// payload picks the portal for the whole send.
// crAudienceCustomer is the audience value csm-flow-service publishes for a
// notice bound for a project's contacts rather than a WSO2 approval group.
const crAudienceCustomer = "customer"

func (d *Dispatcher) handleCRApprovalRequested(ctx context.Context, record eventbus.Record, raw json.RawMessage) error {
	var p events.CRApprovalRequestedPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode change_request.approval_requested payload: %w", err)
	}
	if len(p.Recipients) == 0 {
		// The flow does not publish a notice with nobody to send to, so this is
		// a malformed event rather than a quiet state. Dropping it beats
		// burning retries on something no retry can fix.
		slog.WarnContext(ctx, "dispatch: change_request.approval_requested with no recipients, dropping",
			"changeRequestId", p.ChangeRequestID, "state", p.State)
		return nil
	}
	if p.Subject == "" {
		slog.WarnContext(ctx, "dispatch: change_request.approval_requested with no subject, dropping",
			"changeRequestId", p.ChangeRequestID)
		return nil
	}

	recipients := p.Recipients
	if !d.emailSendingEnabled {
		slog.InfoContext(ctx, "dispatch: email sending disabled, skipping CR approval notice",
			"changeRequestId", p.ChangeRequestID, "recipients", len(recipients))
		return nil
	}
	var intendedFor string
	if d.emailDebugMode {
		if len(d.emailDebugRecipients) == 0 {
			slog.WarnContext(ctx, "dispatch: email debug mode on with no debug recipients, skipping CR approval notice",
				"changeRequestId", p.ChangeRequestID)
			return nil
		}
		intendedFor = strings.Join(recipients, ", ")
		recipients = d.emailDebugRecipients
	}

	body := notifications.RenderCRApprovalRequestedEmail(notifications.CRApprovalEmailData{
		Number:        p.Number,
		State:         p.State,
		Audience:      p.Audience,
		Team:          p.Team,
		GroupName:     p.GroupName,
		RequesterName: p.RequesterName,
		ProjectName:   p.ProjectName,
		Link:          d.links.ChangeRequestLink(p.Audience, p.ChangeRequestID, p.ProjectID),
		IntendedFor:   intendedFor,
	})

	// A customer audience goes in BCC, an internal one in To.
	//
	// ServiceNow sent one email per recipient, so nobody ever saw who else was
	// notified. Collapsing that into one message is right -- the notice is
	// identical for everyone -- but it must not also publish a customer's
	// contact list to itself: a project's contacts routinely span several
	// organisations, so To would disclose addresses across companies that have
	// no relationship with each other.
	//
	// Internal notices stay in To deliberately. That audience is one WSO2
	// approval group who already know each other, and a visible To is what lets
	// them reply to the group and see that a colleague has picked it up.
	to, bcc := recipients, []string(nil)
	if p.Audience == crAudienceCustomer {
		to, bcc = []string{d.email.FromAddress()}, recipients
	}
	if err := d.email.SendEmail(ctx, to, nil, bcc, nil, crSubject(p.Subject), body, nil); err != nil {
		return fmt.Errorf("dispatch: send CR approval notice for %s: %w", p.ChangeRequestID, err)
	}
	slog.InfoContext(ctx, "dispatch: CR approval notice sent",
		"changeRequestId", p.ChangeRequestID, "number", p.Number,
		"state", p.State, "audience", p.Audience, "recipients", len(recipients))
	return nil
}

// handleCaseAssigned's email step is tracked the same way — see
// handleCommentAdded's doc comment.
func (d *Dispatcher) handleCaseAssigned(ctx context.Context, record eventbus.Record, raw json.RawMessage) error {
	var p events.CaseAssignedPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode case.assigned payload: %w", err)
	}
	groups, groupUserIDs, err := d.groupByAudience(ctx, p.Recipients, p.CustomerRecipients, p.RecipientUserIDs, p.ProjectID, p.CaseID)
	if err != nil {
		return err
	}
	baseKey := recordBaseKey(record)
	caseRef := displayCaseRef(p.CaseNumber, p.CaseID)
	title := p.CaseTitle
	if title == "" {
		// A publisher that hasn't been updated to send CaseTitle yet still
		// gets a meaningful subject rather than a blank title slot.
		title = "Case assigned"
	}
	subject := subjectLine(p.WSO2CaseID, p.CaseNumber, p.CaseID, title)
	owned, sendErr := d.sendPerGroup(ctx, baseKey, groups, groupUserIDs, subject, d.links.CSMLink(p.CaseID), func(caseLink, intendedFor string) (string, []notifications.InlineImage) {
		return notifications.RenderCaseAssignedEmail(p.AssigneeName, p.AssigneeEmail, caseRef, caseLink, commentLinkFor(caseLink, ""), intendedFor), nil
	})
	if record.NoMoreRetries {
		d.forgetEmailGroups(baseKey, slices.Collect(maps.Keys(groups)))
	} else if sendErr == nil {
		d.forgetEmailGroups(baseKey, owned)
	}
	return sendErr
}

// handleCaseAcknowledged has exactly one reaction, unlike every other
// case.* handler above: a Google Chat alert only — see
// events.CaseAcknowledgedPayload's own doc comment for why there's no
// email/Recipients concept here at all. Always resolves to the fixed
// chataudience.IncidentMonitor audience (see handleCaseCreated's own doc
// comment). With only one channel, there's no cross-channel release race
// to guard against the way beginRecord/endRecord does for
// handleCaseCreated/handleIncidentCreated — this call's own chatOwned
// already fully determines whether it's safe to release: true means this
// call either just sent successfully or found nothing to do, either way a
// real, complete outcome; false means it lost the claim race entirely and
// touched nothing, so it must never release a key a different, still
// in-flight call might rely on.
func (d *Dispatcher) handleCaseAcknowledged(ctx context.Context, record eventbus.Record, raw json.RawMessage) error {
	var p events.CaseAcknowledgedPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode case.acknowledged payload: %w", err)
	}

	chatKey := recordBaseKey(record) + "/chat"
	chatOwned := d.claim(chatKey)
	var chatErr error
	if chatOwned {
		caseLink := d.links.CSMLink(p.CaseID)
		if isSecurityReportAnalysisCaseType(p.CaseType) {
			// No severity line — see SendSecurityReportAnalysisAcknowledgedAlert's
			// own doc comment for why this type gets its own card instead of
			// severityLabelAndColor's "Unknown" fallback below.
			chatErr = d.googleChat.SendSecurityReportAnalysisAcknowledgedAlert(ctx, chataudience.IncidentMonitor, displayCaseRef(p.CaseNumber, p.CaseID), p.WSO2CaseID, caseLink, p.AcknowledgerName)
		} else {
			severityLabel, severityColor := severityLabelAndColor(p.Severity)
			chatErr = d.googleChat.SendCaseAcknowledgedAlert(ctx, chataudience.IncidentMonitor, severityLabel, severityColor, displayCaseRef(p.CaseNumber, p.CaseID), p.WSO2CaseID, caseLink, p.AcknowledgerName)
		}
		if chatErr != nil {
			d.forget(chatKey)
			chatOwned = false
		}
	}

	// Deliberately just chatOwned, not "|| record.NoMoreRetries" the way
	// every multi-channel handler's release condition reads: NoMoreRetries
	// force-releases there because a *different* concurrent call may have
	// already claimed-and-succeeded a sibling channel and returned before
	// this call even started, leaving nothing to eventually release it. That
	// scenario can't happen here — there's only one channel/claim total, so
	// whichever call actually owns it (chatOwned true) is the only call
	// that will ever release it, either here on success/skip or inline on
	// failure above. A losing call (chatOwned false) forgetting the key
	// just because NoMoreRetries is also true would release a claim a
	// different, still in-flight call (genuinely mid-SendCaseAcknowledgedAlert)
	// relies on staying held — the same class of bug beginRecord/endRecord
	// closed for handleCaseCreated/handleIncidentCreated, see those doc
	// comments.
	if chatOwned {
		d.forget(chatKey)
	}
	return chatErr
}

// handleWorkaroundProvided has no email/Chat reaction at all — unlike every
// other handler in this file, it exists purely to feed
// internal/slaengine.Engine.PauseWorkaroundClock, the same direct
// "call straight from this handler" wiring RegisterClocks/ApplyStateEffects/
// CompleteResponseClock already get from
// handleCaseCreated/handleStatusChanged/handleCommentAdded. Was
// CompleteWorkaroundClock (force-completed the clock) until a real,
// reported bug: entity-service's own matching fix made its real
// WORKAROUND-target policies pause this signal, not complete it (see that
// repo's own CLAUDE.md), and this engine's own, independent copy of the
// identical old mistake was never updated to match -- see
// PauseWorkaroundClock's own doc comment for the full story, including why
// its error is still returned (wrapped) here so eventbus.Consumer retries
// the record rather than silently acknowledging a pause that was never
// actually applied. No idempotency tracking is needed regardless of
// outcome: PauseWorkaroundClock is itself idempotent, so a redelivered
// retry is harmless. A nil slaEngine (REDIS_ADDR/REDIS_URL unset) is a
// silent no-op, same posture as every other slaEngine call site in this
// file.
func (d *Dispatcher) handleWorkaroundProvided(ctx context.Context, raw json.RawMessage) error {
	var p events.WorkaroundProvidedPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode case.workaround_provided payload: %w", err)
	}
	if d.slaEngine != nil {
		if err := d.slaEngine.PauseWorkaroundClock(ctx, p.CaseID); err != nil {
			return fmt.Errorf("dispatch: pause workaround clock: %w", err)
		}
	}
	return nil
}

// handleCaseTypeChanged reacts to a case type transfer the same way
// handleSeverityChanged reacts to a severity change (see
// events.TypeCaseTypeChanged's own doc comment for the incident this
// closes): entity-service already cancelled and/or re-registered this
// case's own SLA clocks on its side before publishing this event; this
// engine's own Redis-held tracking otherwise has no way to learn that, and
// would keep ticking a now-cancelled (or now-wrong-duration) clock down
// indefinitely. No Chat/email reaction reads this event — it exists
// purely to drive Engine.ReviseClocks, which re-syncs all three of this
// case's clock types with entity-service's current, post-transfer state
// (clearing a clock type the new facts no longer cover, rebuilding one
// they still do).
func (d *Dispatcher) handleCaseTypeChanged(ctx context.Context, raw json.RawMessage) error {
	var p events.CaseTypeChangedPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode case.type_changed payload: %w", err)
	}
	if d.slaEngine != nil {
		d.slaEngine.ReviseClocks(ctx, p.CaseID, p.Priority, p.CaseNumber, p.WSO2CaseID, p.CaseTitle, p.Product, p.Team, p.NewType, p.NewEngagementType)
	}
	return nil
}

// slaRecalculationTimeout bounds one RecalculateFromEntity run — generous
// relative to Reconcile's own 60s startup budget (cmd/server/main.go) since
// this is explicitly for recovering from a bulk entity-service data change,
// which can mean reconciling a larger active-clock set than a normal
// startup ever sees. Runs in its own goroutine, so a long run here never
// delays this consumer's own event processing.
const slaRecalculationTimeout = 10 * time.Minute

// handleSLARecalculationRequested reacts to the CSM portal's "Recalculate
// SLA" admin action (TypeSLARecalculationRequested, published once per
// click by entity-service). Unlike every other handler in this file, the
// actual work (Engine.RecalculateFromEntity: rebuild this engine's Redis
// state in place from entity-service's own durable record — see that
// method's own doc comment) is kicked off in its own detached goroutine
// rather than awaited here: a full reconciliation pages through every
// currently-active clock and must not hold up this consumer's own event
// processing or risk the record exhausting its retry budget before that
// pass finishes. The goroutine runs on its own context.Background(), not
// ctx, since ctx is cancelled the moment Handle returns and the record's
// offset is committed — well before the recalculation itself can finish.
//
// Idempotent under a redelivered record for the same reason
// RecalculateFromEntity is safe to call more than once in a row at all
// (Engine.recalculating + every write Reconcile makes being idempotent) —
// so, like CompleteResponseClock/ApplyStateEffects above and unlike
// PauseWorkaroundClock, this is best-effort: a nil slaEngine (no Redis
// configured) and a decode failure both log and return nil rather than
// failing the record, since there is no reason to burn this consumer's
// retry budget over an admin action that can simply be clicked again.
func (d *Dispatcher) handleSLARecalculationRequested(ctx context.Context, raw json.RawMessage) error {
	var p events.SLARecalculationRequestedPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		slog.ErrorContext(ctx, "dispatch: decode sla.recalculation_requested payload failed", "err", err)
		return nil
	}
	// p.RequestedByEmail is deliberately never logged -- this service's own
	// logging convention is ids and sanitised summaries only, never PII
	// like an email address. It's carried in the event payload itself for
	// any downstream consumer that genuinely needs it for audit.
	if d.slaEngine == nil {
		slog.WarnContext(ctx, "sla recalculation requested but the SLA engine is not configured, ignoring")
		return nil
	}
	slog.InfoContext(ctx, "sla recalculation requested, starting in the background", "requestedAt", p.RequestedAt)
	go func() { // #nosec G118 -- context.Background() below is intentionally detached from this request-scoped ctx, which is cancelled the moment Handle returns, well before this goroutine's own reconciliation pass can finish
		recalcCtx, cancel := context.WithTimeout(context.Background(), slaRecalculationTimeout)
		defer cancel()
		if err := d.slaEngine.RecalculateFromEntity(recalcCtx); err != nil {
			slog.ErrorContext(recalcCtx, "sla recalculation failed", "err", err)
		}
	}()
	return nil
}

// handleSeverityChanged has two independent reactions, like handleCaseCreated
// above: the severity-changed email (per resolved recipient link,
// RenderSeverityChangedEmail) and a Google Chat alert, always to the fixed
// chataudience.IncidentMonitor audience (SendSeverityChangedAlert — see
// handleCaseCreated's own doc comment). Unlike handleCaseAcknowledged
// (Chat-only, one channel, no cross-channel release race — see its own doc
// comment), this needs the same beginRecord/endRecord refcounting
// handleCaseCreated uses, for the exact same reason: two channels means a
// losing call for one channel must not release the other while a
// different, still in-flight call genuinely owns it.
func (d *Dispatcher) handleSeverityChanged(ctx context.Context, record eventbus.Record, raw json.RawMessage) error {
	var p events.SeverityChangedPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode case.severity_changed payload: %w", err)
	}

	// Independent of, and does not block, every reaction below -- see
	// slaEngineService's own doc comment. A severity change on
	// entity-service's own side cancels this case's old-severity clock(s)
	// and registers fresh ones for the new severity, but nothing before
	// this call ever told this engine's own Redis-held tracking: it kept
	// ticking down the old severity's clock, under its old duration,
	// indefinitely. ReviseClocks re-syncs all three clock types with
	// entity-service's current, post-revision state.
	if d.slaEngine != nil {
		d.slaEngine.ReviseClocks(ctx, p.CaseID, p.NewSeverity, p.CaseNumber, p.WSO2CaseID, p.CaseTitle, p.Product, p.Team, "", "")
	}

	// Registered before anything is claimed (see handleCaseCreated).
	baseKey := recordBaseKey(record)
	chatKey := baseKey + "/chat"
	sreRoomKey := baseKey + "/sre-room"
	endRecord := d.beginRecord(baseKey)

	// The S0 SRE room card runs beside everything below (see handleCaseCreated).
	sreDone := closedDone
	if rooms := d.caseSRERooms(ctx, events.TypeSeverityChanged, p.CaseID, p.NewSeverity, p.SRETeamName); len(rooms) > 0 && d.claim(sreRoomKey) {
		card := caseSRERoomCard(p.CaseID, p.CaseNumber, p.WSO2CaseID, p.SRETeamName, p.NewSeverity, p.CaseTitle, p.Product, "", d.links.CSMLink(p.CaseID))
		card.ThreadKey = notifications.CaseS0ThreadKey(p.CaseID, record.Value)
		sreDone = d.startCaseSRERoomCard(ctx, events.TypeSeverityChanged, p.CaseID, rooms, card)
	}

	var errs []error

	caseRef := displayCaseRef(p.CaseNumber, p.CaseID)
	oldLabel, oldColor := severityLabelAndColor(p.OldSeverity)
	newLabel, newColor := severityLabelAndColor(p.NewSeverity)
	emailOldLabel := emailSeverityLabel(p.OldSeverity)
	emailNewLabel := emailSeverityLabel(p.NewSeverity)

	groups, groupUserIDs, err := d.groupByAudience(ctx, p.Recipients, p.CustomerRecipients, p.RecipientUserIDs, p.ProjectID, p.CaseID)
	if err != nil {
		errs = append(errs, err)
	} else {
		title := p.CaseTitle
		if title == "" {
			// A publisher that hasn't sent CaseTitle still gets a meaningful
			// subject rather than a blank title slot — same fallback
			// handleStatusChanged/handleCaseAssigned use.
			title = "Severity changed to " + emailNewLabel
		}
		subject := subjectLine(p.WSO2CaseID, p.CaseNumber, p.CaseID, title)
		var emailErr error
		_, emailErr = d.sendPerGroup(ctx, baseKey, groups, groupUserIDs, subject, d.links.CSMLink(p.CaseID), func(caseLink, intendedFor string) (string, []notifications.InlineImage) {
			return notifications.RenderSeverityChangedEmail(caseRef, emailOldLabel, emailNewLabel, caseLink, commentLinkFor(caseLink, ""), intendedFor), nil
		})
		if emailErr != nil {
			errs = append(errs, emailErr)
		}
	}

	// The Chat alert is attempted independently of email — a broken
	// recipient-link resolution (groupByLink failing above) shouldn't also
	// suppress the Chat alert, same "both attempted even if one fails"
	// reasoning as handleIncidentCreated's own doc comment, and the same
	// shape handleCaseCreated's own chat block uses (outside its email
	// if/else, not nested inside the success branch).
	//
	// Product rule: a move TO low severity (S4) never posts to the Incident
	// Monitor chat, whatever the old severity was; a move to any higher
	// severity (S0-S3, including an upgrade from S4) always does. Only the
	// NEW severity matters. chatKey is simply never claimed when skipped;
	// forgetting an unclaimed key below is a harmless no-op.
	chatOwned := false
	if !isLowSeverity(p.NewSeverity) {
		chatOwned = d.claim(chatKey)
	}
	if chatOwned {
		caseLink := d.links.CSMLink(p.CaseID)
		title := truncateTitle(p.CaseTitle, maxChatTitleLength)
		if chatErr := d.googleChat.SendSeverityChangedAlert(ctx, chataudience.IncidentMonitor, oldLabel, oldColor, newLabel, newColor, caseRef, p.WSO2CaseID, p.Product, title, p.Team, caseLink); chatErr != nil {
			errs = append(errs, chatErr)
			d.forget(chatKey)
		}
	}

	// A rule's severities match the old or the new severity (no S4 skip). No
	// rule takes a security report's severity change: its options are new,
	// WoW and SLA, and a severity set on one would post as a case's. Team and
	// severities are sent even with CASE_EVENTS_ABT_FIELDS_ENABLED=false, but
	// caseType is not, so without it an engagement's change would look like a
	// case's: no caseType, no card (abtSeverityFieldsSent).
	if abtSeverityFieldsSent(p.CaseType) && !abtalerts.NotACase(p.CaseType) &&
		!isSecurityReportAnalysisCaseType(p.CaseType) {
		abtTeam, noABT := abtalerts.ResolveTeam(p.ABTTeam, p.Team, p.NoABT)
		abtAlert := abtalerts.Alert{
			Team: abtTeam, NoABT: noABT, Kind: abtalerts.KindCaseSeverityChanged,
			Severity: p.NewSeverity, OldSeverity: p.OldSeverity,
		}
		severityHeading, severityHeadingColor := abtSeverityHeading(p.OldSeverity, p.NewSeverity)
		d.sendABTAlerts(ctx, baseKey, p.CaseID, abtAlert, notifications.ABTCaseAlert{
			Heading: severityHeading, HeadingColor: severityHeadingColor, Team: abtTeam,
			OldSeverityLabel: oldLabel, OldSeverityColor: oldColor,
			SeverityLabel: newLabel, SeverityColor: newColor,
			ProductName: p.Product, ProjectName: p.ProjectName,
			CaseNumber: caseRef, WSO2CaseID: p.WSO2CaseID,
			CaseTitle: truncateTitle(p.CaseTitle, maxChatTitleLength), CaseLink: d.links.CSMLink(p.CaseID),
		})
	}

	// Same release reasoning as handleCaseCreated's own matching comment —
	// see its doc comment for the full explanation of endRecord/
	// record.NoMoreRetries.
	<-sreDone
	safeToRelease := endRecord(len(errs) > 0)
	if record.NoMoreRetries || safeToRelease {
		d.forget(chatKey)
		d.forget(sreRoomKey)
		d.releaseABTKeys(baseKey)
		d.forgetEmailGroups(baseKey, slices.Collect(maps.Keys(groups)))
	}

	return errors.Join(errs...)
}

// isAnnouncementCaseType reports whether caseType is an announcement
// (case-insensitive, trimmed). An empty or unknown value is not.
func isAnnouncementCaseType(caseType string) bool {
	return strings.EqualFold(strings.TrimSpace(caseType), "ANNOUNCEMENT")
}

// groupByLink resolves each recipient's own case link (see
// recipientlinks.Resolver.ResolveLinks) and buckets recipients by the link
// they resolved to — at most two buckets today, customer portal vs CSM
// portal, so recipients sharing a link still go out in one SendEmail call
// rather than one per person. Recipients is sourced from the triggering
// event's own payload (see the Dispatcher doc comment), not any
// fixed/configured list. An empty Recipients slice should have been
// rejected already by events.Validate; the explicit check here is a
// defensive backstop, not the primary guard.
// groupByLink also returns groupUserIDs, a parallel map from the same
// caseLink keys to each group's recipients' entity-service user ids (empty
// string entries omitted) — purely for logging (see sendPerGroup), never
// used to build a SendEmail call. This repo's own convention is to never
// log a raw recipient email address (see internal/entity's do() doc
// comment); a user id lets a delivery still be traced back to a specific
// recipient without one.
func (d *Dispatcher) groupByLink(ctx context.Context, recipients []string, projectID, caseID string) (groups map[string][]string, groupUserIDs map[string][]string, err error) {
	if len(recipients) == 0 {
		return nil, nil, fmt.Errorf("dispatch: event payload has no recipients")
	}
	links, err := d.links.ResolveLinks(ctx, recipients, projectID, caseID)
	if err != nil {
		return nil, nil, fmt.Errorf("dispatch: resolve recipient links: %w", err)
	}
	groups = make(map[string][]string, 2)
	groupUserIDs = make(map[string][]string, 2)
	for _, l := range links {
		groups[l.CaseLink] = append(groups[l.CaseLink], l.Email)
		if l.UserID != "" {
			groupUserIDs[l.CaseLink] = append(groupUserIDs[l.CaseLink], l.UserID)
		}
	}
	return groups, groupUserIDs, nil
}

// groupByAudience is groupByLink for the case.* email events that carry
// CustomerRecipients, which entity-service works out from the case's project
// contacts: a recipient in it gets the customer-portal link, everyone else the
// CSM-portal link, with no role lookup. An event without the field (an older
// publisher) is classified by role through groupByLink. groupUserIDs, which
// only feeds the send log (see groupByLink), comes from the event's
// recipientUserIds, so nothing is looked up; a recipient without an id there
// is simply not named in the log.
func (d *Dispatcher) groupByAudience(ctx context.Context, recipients []string, customerRecipients *[]string, userIDs map[string]string, projectID, caseID string) (groups map[string][]string, groupUserIDs map[string][]string, err error) {
	if customerRecipients == nil {
		return d.groupByLink(ctx, recipients, projectID, caseID)
	}
	if len(recipients) == 0 {
		return nil, nil, fmt.Errorf("dispatch: event payload has no recipients")
	}
	customers := make(map[string]struct{}, len(*customerRecipients))
	for _, e := range *customerRecipients {
		customers[strings.ToLower(e)] = struct{}{}
	}
	customerLink, csmLink := d.links.CustomerLink(projectID, caseID), d.links.CSMLink(caseID)
	groups = make(map[string][]string, 2)
	groupUserIDs = make(map[string][]string, 2)
	for _, e := range recipients {
		link := csmLink
		if _, ok := customers[strings.ToLower(e)]; ok {
			link = customerLink
		}
		groups[link] = append(groups[link], e)
		if id := userIDs[strings.ToLower(e)]; id != "" {
			groupUserIDs[link] = append(groupUserIDs[link], id)
		}
	}
	return groups, groupUserIDs, nil
}

// commentLinkFor appends the comment permalink fragment to a resolved case
// link. Fragments are client-side only, so the same suffix works regardless
// of which portal's URL shape caseLink has — see recipientlinks' package doc
// for why the customer portal simply ignores it today rather than erroring.
// An empty commentID (every case.* type except case.comment_added, which
// has no comment to link to) yields the bare case link.
func commentLinkFor(caseLink, commentID string) string {
	if commentID == "" {
		return caseLink
	}
	return caseLink + "#" + url.PathEscape(commentID)
}

// severityDisplay maps a case's raw severity (as entity-service sends it —
// see events.CaseCreatedPayload.Priority's own doc comment, an uppercase
// string like "CRITICAL") to the label/color the case.created and
// case.acknowledged Chat cards use — matching an existing internal
// WSO2-support Chat format: S0-catastrophic, S1-critical, S2-high,
// S3-medium. LOW (S4) is this service's own extrapolation to keep the map
// total over every domain.CaseSeverity value — the reference format never
// showed one, since low-severity cases don't usually get a Chat alert in
// practice.
var severityDisplay = map[string]struct{ label, color string }{
	"CATASTROPHIC": {"Catastrophic (P0)", "#7F1D1D"},
	"CRITICAL":     {"Critical (P1)", "#DC2626"},
	// HIGH's color is deliberately a distinctly orange hue (not a
	// red-leaning orange like Tailwind's orange-600, #EA580C, used
	// originally) — that read too close to CRITICAL's red at a glance in
	// a real Chat card, a live-testing correction.
	"HIGH":   {"High (P2)", "#F97316"},
	"MEDIUM": {"Medium (P3)", "#7C3AED"},
	"LOW":    {"Low (P4)", "#6B7280"},
}

// nonCaseCaseTypes are entity-service's own case.created CaseType values
// (strings.ToUpper(req.Type)) for the three types that never carry a
// severity and are never offered a dedicated Chat card either —
// engagement/service_request/announcement, see that service's own
// CLAUDE.md — for which handleCaseCreated skips the Google Chat alert and
// notifies by email only. security_report_analysis also never carries a
// severity but is NOT in this list — see isSecurityReportAnalysisCaseType
// below, which handleCaseCreated/handleCaseAcknowledged check first.
var nonCaseCaseTypes = map[string]bool{
	"ENGAGEMENT":      true,
	"SERVICE_REQUEST": true,
	"ANNOUNCEMENT":    true,
}

// isNonCaseCaseType reports whether caseType is one of the three types Chat
// is skipped entirely for. See handleCaseCreated's own call site comment
// for why this is an exclude-list, not an include-list.
func isNonCaseCaseType(caseType string) bool {
	return nonCaseCaseTypes[caseType]
}

// isSecurityReportAnalysisCaseType reports whether caseType is
// entity-service's "SECURITY_REPORT_ANALYSIS" CaseType value. Checked
// before isNonCaseCaseType by both handleCaseCreated and
// handleCaseAcknowledged: this type does get a Chat alert, just through a
// dedicated card with no severity line (SendSecurityReportAnalysisAlert/
// SendSecurityReportAnalysisAcknowledgedAlert) instead of the "case" cards,
// since severity is never set for it.
func isSecurityReportAnalysisCaseType(caseType string) bool {
	return caseType == "SECURITY_REPORT_ANALYSIS"
}

// isLowSeverity reports whether severity is entity-service's LOW/S4 value
// (case/whitespace-insensitive) — handleCaseCreated's own gate for skipping
// its Google Chat alert on a LOW-severity "case".
func isLowSeverity(severity string) bool {
	return strings.EqualFold(strings.TrimSpace(severity), "LOW")
}

// severityLabelAndColor resolves severity to its Chat display label/color
// (case/whitespace-insensitive), falling back to the raw (trimmed) value
// itself in a neutral gray for a severity this service doesn't recognize —
// or, when severity is blank (it's an optional field on both
// CaseCreatedPayload.Priority and CaseAcknowledgedPayload.Severity), to
// "Unknown" — never blank, so an absent or unrecognized value still
// renders something readable instead of an empty line.
func severityLabelAndColor(severity string) (label, color string) {
	if d, ok := severityDisplay[strings.ToUpper(strings.TrimSpace(severity))]; ok {
		return d.label, d.color
	}
	label = strings.TrimSpace(severity)
	if label == "" {
		label = "Unknown"
	}
	return label, "#6B7280"
}

// emailSeverityLabels maps entity-service's raw uppercase severity value
// (e.g. "HIGH", as sent on CaseCreatedPayload.Priority/SeverityChangedPayload.
// OldSeverity/NewSeverity) to the title-case "<Label>(S<n>)" format shown in
// case.created/case.severity_changed emails — S0..S4 matching entity-service's
// own case_severity_enum labels (CATASTROPHIC=S0 .. LOW=S4, see that
// service's own CLAUDE.md), not the P0..P4 notation severityLabelAndColor
// above uses for Google Chat cards. Deliberately a separate, email-specific
// convention per explicit request — not meant to be reconciled with Chat's
// own labels.
var emailSeverityLabels = map[string]string{
	"CATASTROPHIC": "Catastrophic(S0)",
	"CRITICAL":     "Critical(S1)",
	"HIGH":         "High(S2)",
	"MEDIUM":       "Medium(S3)",
	"LOW":          "Low(S4)",
}

// emailSeverityLabel resolves severity to its email display label
// (case/whitespace-insensitive), falling back to the raw trimmed value for
// anything unrecognized — including blank, which stays blank so an absent
// Priority still renders as an empty field rather than a fabricated label.
func emailSeverityLabel(severity string) string {
	if label, ok := emailSeverityLabels[strings.ToUpper(strings.TrimSpace(severity))]; ok {
		return label
	}
	return strings.TrimSpace(severity)
}

// caseTypeLabels maps entity-service's raw uppercase CaseType value (e.g.
// "SECURITY_REPORT_ANALYSIS", as sent on CaseCreatedPayload.CaseType — see
// that service's own strings.ToUpper(req.Type)) to the title-case wording
// shown in the case-created email's "Case Type" row — same "don't show raw
// enum casing to a reader" reasoning as emailSeverityLabels above.
var caseTypeLabels = map[string]string{
	"CASE":                     "Case",
	"ENGAGEMENT":               "Engagement",
	"SERVICE_REQUEST":          "Service Request",
	"SECURITY_REPORT_ANALYSIS": "Security Report Analysis",
	"ANNOUNCEMENT":             "Announcement",
}

// emailCaseTypeLabel resolves caseType to its email display label
// (case/whitespace-insensitive) via caseTypeLabels, falling back to the raw
// trimmed value for anything unrecognized rather than blanking it out.
func emailCaseTypeLabel(caseType string) string {
	if label, ok := caseTypeLabels[strings.ToUpper(strings.TrimSpace(caseType))]; ok {
		return label
	}
	return strings.TrimSpace(caseType)
}

// maxChatTitleLength bounds truncateTitle's output — long enough to still
// be informative in a Chat card, short enough that a card doesn't dominate
// the space with one case's title.
const maxChatTitleLength = 140

// truncateTitle shortens title to at most max runes, appending "..." when
// it had to cut — rune-based (not byte-based) so a multi-byte character
// never gets split mid-encoding.
func truncateTitle(title string, max int) string {
	r := []rune(title)
	if len(r) <= max {
		return title
	}
	return string(r[:max]) + "..."
}

// displayCaseRef returns caseNumber (the case's human-readable reference,
// e.g. "CS0023001") when the publisher supplied one, falling back to
// caseID (a UUID, meaningless to an end user) only so a subject/body line
// is never blank while every publisher is on a version of the schema that
// carries CaseNumber — see CaseCreatedPayload.CaseNumber's own doc comment.
func displayCaseRef(caseNumber, caseID string) string {
	if caseNumber != "" {
		return caseNumber
	}
	return caseID
}

// displayInternalRef returns wso2CaseID (the CSM portal's own case
// identifier, e.g. "WSO2-1000" — ServiceNow's u_wso2_case_id custom field,
// see events.CaseCreatedPayload.WSO2CaseID's own doc comment) when the
// publisher supplied one, falling back to caseID (the raw UUID, meaningless
// to an end user) only so the subject is never blank while a publisher
// hasn't been updated to send it yet.
func displayInternalRef(wso2CaseID, caseID string) string {
	if wso2CaseID != "" {
		return wso2CaseID
	}
	return caseID
}

// subjectLine builds every case.* email's subject in this service's one
// standard format: "[WSO2 Support] (<wso2 case id>/<case number>) <title>" —
// matching the CSM portal frontend's own "wso2CaseId / caseNumber" pairing
// (see caseIdentity.ts's caseIdLabel). The first slot is
// displayInternalRef(wso2CaseID, caseID) (falls back to the raw UUID only if
// a publisher hasn't sent WSO2CaseID yet), the second is
// displayCaseRef(caseNumber, caseID) (same fallback reasoning for
// CaseNumber). title is empty for a publisher that hasn't been updated to
// send CaseTitle yet (case.status_changed/case.assigned did not originally
// carry one) — still a valid, if less descriptive, subject rather than a
// missing one.
func subjectLine(wso2CaseID, caseNumber, caseID, title string) string {
	return fmt.Sprintf("[%s Support] (%s/%s) %s", notifications.CompanyName(), displayInternalRef(wso2CaseID, caseID), displayCaseRef(caseNumber, caseID), title)
}

// crFlowSubjectPrefix is the prefix csm-flow-service writes at the start of
// every change request subject it renders.
const crFlowSubjectPrefix = "[WSO2 Support]"

// crSubject is a change request notice's subject as the flow rendered it, with
// its crFlowSubjectPrefix naming the configured company instead, the same
// prefix subjectLine builds for a case email. The rest of the subject is the
// flow's own wording and is sent unchanged, as is a subject without the prefix.
func crSubject(subject string) string {
	rest, ok := strings.CutPrefix(subject, crFlowSubjectPrefix)
	if !ok {
		return subject
	}
	return "[" + notifications.CompanyName() + " Support]" + rest
}

// maskPhone redacts all but the last 4 characters of an E.164 phone number
// for logging — this repo's own convention is to log only ids and sanitised
// summaries, not raw PII, and a phone number is PII the same way a recipient
// email address is (see internal/recipientlinks' own equivalent reasoning).
// A number with 4 or fewer characters (never valid E.164, but defensive
// against a malformed default) is masked entirely rather than echoed as-is.
func maskPhone(phone string) string {
	if len(phone) <= 4 {
		return strings.Repeat("*", len(phone))
	}
	return strings.Repeat("*", len(phone)-4) + phone[len(phone)-4:]
}

// sendPerGroup renders and sends one email per distinct resolved link, in
// sorted link order (deterministic, rather than Go's randomized map
// iteration). render is called once per group with that group's own case
// link, so each group's body carries the portal link its recipients can
// actually open.
//
// Each group's own send is tracked with the same per-record idempotency
// mechanism handleIncidentCreated's channels use (alreadyDone/markDone),
// keyed by baseKey (see recordBaseKey) plus the group's own case link — a
// retry that resends because some OTHER group (or, for case.created, the
// Chat alert) is still failing must not resend a group that already
// succeeded. This only marks a group done on success; it never calls
// forget itself, since sendPerGroup doesn't know whether some other channel
// in the same caller (e.g. handleCaseCreated's Chat alert) still needs to
// succeed too before it's safe to release tracking — see
// forgetEmailGroups, which every caller invokes once it knows the whole
// record's outcome.
//
// When emailDebugMode is true, each group's real recipients are replaced
// with emailDebugRecipients before sending — the email still actually goes
// out (unlike the old EMAIL_SENDING_ENABLED=false log-only killswitch this
// replaced), just to a safe configured test list instead of real
// watchers/customers. A group is skipped entirely (logged, marked done —
// retrying won't fix a missing debug-recipient config) if emailDebugMode is
// true but emailDebugRecipients is empty — sending to zero recipients would
// either be rejected by the email provider or silently do nothing, neither
// of which is better than not calling it at all. render's second argument,
// intendedFor, is only ever non-empty on a debug-redirected send (the
// group's real, pre-redirect recipients, joined) — a real send always
// passes "", so every template's "Sent to:" row is omitted entirely rather
// than shown on production mail.
// inlineImageExtensions maps an InlineImage's ContentType to the file
// extension its EmailAttachment.ContentName is given — email-service
// requires a contentName on every attachment, but an inline image's name is
// otherwise never shown to the recipient (Content-Disposition: inline, not
// attachment), so any reasonably-shaped name satisfies that requirement.
// Falls back to no extension for a content type outside this small,
// deliberately narrow list — sanitizeRichText's own safeImageDataURI regex
// only ever admits one of these exact raster subtypes (never a wildcard
// "image/*", which would also let through image/svg+xml — XML, not a
// raster format, and capable of carrying active content), so this covers
// every real case; keep the two lists in sync if either ever changes.
var inlineImageExtensions = map[string]string{
	"image/png":  ".png",
	"image/jpg":  ".jpg",
	"image/jpeg": ".jpg",
	"image/gif":  ".gif",
	"image/webp": ".webp",
}

// inlineAttachments converts sanitizeRichText's own extracted images into
// the EmailAttachment shape EmailClient.SendEmail expects, each marked
// Inline with its matching ContentID — the exact pairing the returned HTML
// body's own cid:<contentId> references depend on.
func inlineAttachments(images []notifications.InlineImage) []notifications.EmailAttachment {
	if len(images) == 0 {
		return nil
	}
	attachments := make([]notifications.EmailAttachment, len(images))
	for i, img := range images {
		attachments[i] = notifications.EmailAttachment{
			ContentName: img.ContentID + inlineImageExtensions[img.ContentType],
			ContentType: img.ContentType,
			Attachment:  img.Data,
			Inline:      true,
			ContentID:   img.ContentID,
		}
	}
	return attachments
}

// sendPerGroup sends one email per distinct resolved link group — see
// groupByLink's own doc comment. csmLink (linkResolver.CSMLink(caseID),
// resolved by every caller the same way) identifies which of the (at most
// two) groups is the CSM-portal one: only that group's SendEmail call gets
// d.defaultCSMEmailCC on its cc list, and only when emailDebugMode is
// false — a debug run redirects `to` to a safe test list specifically so
// nothing goes to a real mailbox, and CC'ing the real, shared default
// inbox regardless would defeat that. The customer-portal group (any
// caseLink other than csmLink) never gets this CC, under any
// circumstances — see Dispatcher.defaultCSMEmailCC's own doc comment.
func (d *Dispatcher) sendPerGroup(ctx context.Context, baseKey string, groups, groupUserIDs map[string][]string, subject, csmLink string, render func(caseLink, intendedFor string) (string, []notifications.InlineImage)) ([]string, error) {
	var errs []error
	var owned []string
	for _, caseLink := range slices.Sorted(maps.Keys(groups)) {
		key := baseKey + "/email/" + caseLink
		if !d.claim(key) {
			continue
		}
		to := groups[caseLink]
		if !d.emailSendingEnabled {
			slog.InfoContext(ctx, "dispatch: email sending disabled (EMAIL_SENDING_ENABLED=false); not sending", "subject", subject)
			owned = append(owned, caseLink)
			continue
		}
		var cc []string
		if caseLink == csmLink && len(d.defaultCSMEmailCC) > 0 {
			cc = d.defaultCSMEmailCC
		}
		var intendedFor string
		if d.emailDebugMode {
			if len(d.emailDebugRecipients) == 0 {
				slog.WarnContext(ctx, "dispatch: EMAIL_DEBUG_MODE=true but EMAIL_DEBUG_RECIPIENTS is empty; not sending",
					"subject", subject)
				owned = append(owned, caseLink)
				continue
			}
			slog.InfoContext(ctx, "dispatch: EMAIL_DEBUG_MODE=true; redirecting email to configured debug recipients",
				"subject", subject, "realRecipientCount", len(to), "debugRecipientCount", len(d.emailDebugRecipients))
			intendedFor = strings.Join(to, ", ")
			to = d.emailDebugRecipients
			cc = nil
		}
		htmlBody, images := render(caseLink, intendedFor)
		if err := d.email.SendEmail(ctx, to, cc, nil, nil, subject, htmlBody, inlineAttachments(images)); err != nil {
			errs = append(errs, err)
			d.forget(key)
			continue
		}
		// Log the recipients' entity-service user ids, never the email
		// addresses themselves (this repo's own "no recipient emails in
		// logs" convention — see internal/entity's do() doc comment) —
		// still traceable to a specific recipient without raw PII.
		// The message says which portal's link this group got: internal users
		// for the CSM portal (staff), customers for the customer portal.
		sentMsg := "dispatch: email sent to customers"
		if caseLink == csmLink {
			sentMsg = "dispatch: email sent to internal users"
		}
		slog.InfoContext(ctx, sentMsg, "subject", subject, "recipientCount", len(to), "recipientUserIds", groupUserIDs[caseLink])
		owned = append(owned, caseLink)
	}
	return owned, errors.Join(errs...)
}

// forgetEmailGroups releases sendPerGroup's per-group idempotency tracking
// for every caseLink in caseLinks. Every caller (handleCaseCreated/
// handleCommentAdded/handleStatusChanged/handleCaseAssigned) uses this two
// different ways depending on which release condition just triggered:
//
//   - record.NoMoreRetries (no further retry coming at all, ever) passes
//     every caseLink in the original groups map — safe precisely because
//     there is no future retry left to ever reclaim-and-resend a key
//     regardless of who currently holds it, the same reasoning
//     handleIncidentCreated's own NoMoreRetries branch uses for chatKey/
//     callKey directly.
//   - the whole call succeeding this round (sendErr == nil, or
//     chatOwned && len(errs) == 0 for handleCaseCreated) passes owned —
//     sendPerGroup's own return value, i.e. exactly the groups THIS call
//     actually claimed. This is the one that must stay ownership-gated: a
//     future retry IS still coming on this branch, so releasing a group
//     this call never claimed (some other, still in-flight call already
//     owns it — see claim's doc comment for when two Handle calls can race
//     on the very same record) would let that other call's key get
//     reclaimed and resent by the next retry while the original call is
//     still mid-send. This was a real, live-observed duplicate-email bug
//     before sendPerGroup returned owned at all (every group in the
//     caller's groups map was released together, regardless of which ones
//     this call actually sent).
//
// Ranging over a nil/empty caseLinks slice (e.g. handleCaseCreated's
// groupByLink failed this attempt, so sendPerGroup was never even called)
// is a safe no-op.
func (d *Dispatcher) forgetEmailGroups(baseKey string, caseLinks []string) {
	for _, caseLink := range caseLinks {
		d.forget(baseKey + "/email/" + caseLink)
	}
}

// handleIncidentCreated places the voice call and posts the "Incident Reported" card to the assignment group's space.
//
// entity-service's own IncidentCreatedPayload.Product field is still
// accepted on the wire (decode-compatibility, unused) but no longer read
// here — see that field's own doc comment.
//
// CallTo falls back to Dispatcher.defaultOnCallNumber when the payload's
// own value is empty — a publisher that has no way to determine on-call
// rotations itself (e.g. entity-service) can omit it entirely; events.Validate
// allows this. A publisher that does know the right number per incident can
// still supply it and takes precedence over the default. If the resolved
// number is still empty (payload and default both unset), the call is
// skipped (logged, treated as succeeded) instead of calling MakeCall with
// an empty destination — that would just return a real error, which would
// otherwise burn all of eventbus.Consumer's retries and dead-letter an
// incident whose only problem is a missing operator default, not a
// transient failure.
//
// callSendingEnabled gates the whole call step (CALL_SENDING_ENABLED): when
// false, this logs what would have been called instead of calling, and
// still marks it "done" so a disabled call doesn't retry forever — the same
// log-only shape sendPerGroup's email sending used to have before
// EMAIL_DEBUG_MODE replaced it with a redirect-to-a-test-list behavior (see
// sendPerGroup's doc comment); calls have no equivalent debug-recipient
// concept, so this keeps the simpler disable-entirely shape.
//
// Two channels use handleCaseCreated's beginRecord/endRecord shape, so a retry for one never repeats the other.
func (d *Dispatcher) handleIncidentCreated(ctx context.Context, record eventbus.Record, incidentID string, raw json.RawMessage) error {
	var p events.IncidentCreatedPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode incident.created payload: %w", err)
	}

	baseKey := recordBaseKey(record)
	callKey := baseKey + "/call"
	chatKey := baseKey + "/chat"
	endRecord := d.beginRecord(baseKey)

	var errs []error

	callTo := p.CallTo
	if callTo == "" {
		callTo = d.defaultOnCallNumber
	}
	if d.claim(callKey) {
		switch {
		case p.SuppressPaging:
			slog.InfoContext(ctx, "dispatch: incident.created asks for no page (smart incident); not calling", "incident", p.Number)
		case !d.callSendingEnabled:
			slog.InfoContext(ctx, "dispatch: call sending disabled (CALL_SENDING_ENABLED=false); not calling", "to", maskPhone(callTo))
		case callTo == "":
			slog.WarnContext(ctx, "dispatch: no callTo for incident.created (payload and INCIDENT_DEFAULT_CALL_TO both empty); skipping call")
		default:
			message := fmt.Sprintf("New incident: %s. %s", p.Title, p.ShortDescription)
			placed, callErr := d.call.MakeCall(ctx, callTo, message)
			if callErr != nil {
				errs = append(errs, callErr)
				d.forget(callKey)
			} else {
				slog.InfoContext(ctx, "dispatch: incident call placed",
					"incident", p.Number, "to", maskPhone(callTo),
					"callSid", placed.SID, "callStatus", placed.Status)
			}
		}
	}

	if audiences := d.incidentAudiences(ctx, events.TypeIncidentCreated, incidentID, p.Number, p.Team); len(audiences) > 0 && d.claim(chatKey) {
		alert := notifications.IncidentCreatedAlert{
			IncidentID: incidentID,
			Number:     p.Number,
			Team:       p.Team,
			Priority:   p.Priority,
			// Title is ServiceNow's short description (the subject); the payload's ShortDescription is the additional comments.
			ShortDescription: truncateTitle(p.Title, maxChatTitleLength),
			Service:          p.Service,
			Environment:      p.Environment,
			Category:         p.Category,
			State:            p.State,
			IncidentLink:     d.links.IncidentLink(incidentID),
		}
		chatErr := d.sendToEachIncidentSpace(ctx, events.TypeIncidentCreated, incidentID, audiences, func(audience string) error {
			return d.googleChat.SendIncidentCreatedAlert(ctx, audience, alert)
		})
		if chatErr != nil {
			errs = append(errs, chatErr)
			d.forget(chatKey)
		}
	}

	// After the call and the card: registration reads each clock from
	// entity-service (with a short retry when none is found, the usual case
	// for an incident outside the SLA policies), and that must not delay the
	// page. Best effort and idempotent, so a redelivered record re-registering
	// is harmless.
	if d.slaEngine != nil {
		d.slaEngine.RegisterIncidentClocks(ctx, incidentID, p.Priority, incidentEventTime(p.ReportedAt), p.Number, p.Title, p.Team, p.Service)
	}

	// endRecord runs exactly once per call, as in handleCaseCreated.
	safeToRelease := endRecord(len(errs) > 0)
	if record.NoMoreRetries || safeToRelease {
		d.forget(callKey)
		d.forget(chatKey)
	}
	return errors.Join(errs...)
}

// registerElevatedIncidentClocks registers the SLA clocks of an incident
// whose priority was raised: entity-service's incident SLA policy starts on
// Critical/High, so the raise may have started one. Best effort and never an
// error -- the event belongs to the paging ladder, and a clock already
// registered is left as it is (SetClock keeps the same incarnation's tiers).
// The event carries no service, so the SLA card of a clock first registered
// here shows none.
func (d *Dispatcher) registerElevatedIncidentClocks(ctx context.Context, incidentID string, raw json.RawMessage) {
	if d.slaEngine == nil {
		return
	}
	var p events.IncidentPriorityElevatedPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		slog.WarnContext(ctx, "dispatch: incident.priority_elevated payload not decodable, sla clocks not registered", "incidentId", incidentID, "err", err)
		return
	}
	d.slaEngine.RegisterIncidentClocks(ctx, incidentID, p.NewPriority, incidentEventTime(p.ElevatedAt), p.Number, p.Title, p.Team, "")
}

// incidentEventTime parses an incident event's RFC 3339 timestamp, falling
// back to now: it only stands in for a clock's start when entity-service
// reports none, which a registered clock always has.
func incidentEventTime(s string) time.Time {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}
	return time.Now()
}

// handleIncidentAssigned posts the "Incident Acknowledged." reply in the incident's Chat thread.
func (d *Dispatcher) handleIncidentAssigned(ctx context.Context, record eventbus.Record, incidentID string, raw json.RawMessage) error {
	var p events.IncidentAssignedPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode incident.assigned payload: %w", err)
	}
	audiences := d.incidentAudiences(ctx, events.TypeIncidentAssigned, incidentID, p.Number, p.Team)
	if len(audiences) == 0 {
		return nil
	}
	alert := notifications.IncidentAssignedAlert{
		IncidentID:   incidentID,
		Number:       p.Number,
		AssigneeName: p.AssigneeName,
		UpdatedBy:    p.UpdatedBy,
		IncidentLink: d.links.IncidentLink(incidentID),
	}
	return d.sendChatOnly(ctx, record, func() error {
		return d.sendToEachIncidentSpace(ctx, events.TypeIncidentAssigned, incidentID, audiences, func(audience string) error {
			return d.googleChat.SendIncidentAssignedAlert(ctx, audience, alert)
		})
	})
}

// incidentAudiences maps an assignment group to the INCIDENT_CHAT_SPACES
// audiences its cards go to: the spaces of the groups INCIDENT_CHAT_FANOUT
// lists for it, else its own. A missing entry is config, not a retry.
func (d *Dispatcher) incidentAudiences(ctx context.Context, t events.Type, incidentID, number, team string) []string {
	if strings.TrimSpace(team) == "" {
		slog.InfoContext(ctx, "dispatch: incident has no assignment group, no chat alert",
			"type", string(t), "incidentId", incidentID, "number", number)
		return nil
	}
	audiences, fallback := notifications.IncidentAudiences(d.incidentRoutes, d.incidentChatFanout, team, d.googleChat.HasAudienceSpace)
	switch {
	case fallback:
		slog.InfoContext(ctx, "dispatch: assignment group maps to no SRE team room; card goes to the shared SRE room",
			"type", string(t), "incidentId", incidentID, "number", number, "assignmentGroup", team)
	case len(audiences) == 0:
		slog.InfoContext(ctx, "dispatch: assignment group has no chat space (no mapped team room, no INCIDENT_CHAT_SPACES entry), no chat alert",
			"type", string(t), "incidentId", incidentID, "number", number, "assignmentGroup", team)
	}
	return audiences
}

// sendToEachIncidentSpace posts one incident card to every audience. A
// failed card is retried with the whole record, so a space that fails while
// another took the card is logged, not returned -- a retry would post it
// twice where it landed; only a card no space took is an error.
func (d *Dispatcher) sendToEachIncidentSpace(ctx context.Context, t events.Type, incidentID string, audiences []string, send func(audience string) error) error {
	var errs []error
	for _, audience := range audiences {
		err := send(audience)
		if err == nil {
			continue
		}
		errs = append(errs, err)
		if len(audiences) > 1 {
			slog.WarnContext(ctx, "dispatch: an incident Chat space did not take the card",
				"type", string(t), "incidentId", incidentID, "audience", audience, "errSummary", chatErrSummary(err))
		}
	}
	if len(errs) < len(audiences) {
		return nil
	}
	return errors.Join(errs...)
}

// handleCRPlanDateNotice emails one turn of the plan-start-date conversation:
// a customer proposing a new date (internal audience), or WSO2 accepting or
// rejecting one (customer audience).
//
// Same division of labour as handleCRApprovalRequested — the flow resolves the
// recipients and builds the subject, both reproduced from ServiceNow verbatim,
// and this service renders and sends. The audience decides two things here:
// which portal the link points at, and whether the recipient list is visible.
func (d *Dispatcher) handleCRPlanDateNotice(ctx context.Context, record eventbus.Record, raw json.RawMessage) error {
	var p events.CRPlanDateNoticePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode change_request.plan_date_notice payload: %w", err)
	}
	if len(p.Recipients) == 0 || p.Subject == "" {
		slog.WarnContext(ctx, "dispatch: plan date notice with no recipients or subject, dropping",
			"changeRequestId", p.ChangeRequestID, "kind", p.Kind)
		return nil
	}

	recipients := p.Recipients
	if !d.emailSendingEnabled {
		slog.InfoContext(ctx, "dispatch: email sending disabled, skipping plan date notice",
			"changeRequestId", p.ChangeRequestID, "recipients", len(recipients))
		return nil
	}
	var intendedFor string
	if d.emailDebugMode {
		if len(d.emailDebugRecipients) == 0 {
			slog.WarnContext(ctx, "dispatch: email debug mode on with no debug recipients, skipping plan date notice",
				"changeRequestId", p.ChangeRequestID)
			return nil
		}
		intendedFor = strings.Join(recipients, ", ")
		recipients = d.emailDebugRecipients
	}

	body, images := notifications.RenderCRPlanDateNoticeEmail(notifications.CRPlanDateEmailData{
		Kind:             p.Kind,
		Number:           p.Number,
		ActorName:        p.ActorName,
		ProjectName:      p.ProjectName,
		ShortDescription: p.ShortDescription,
		Description:      d.withInlineImages(ctx, p.Description, inlineimages.Scope{WorkItemID: p.ChangeRequestID}),
		Link:             d.links.ChangeRequestLink(p.Audience, p.ChangeRequestID, p.ProjectID),
		IntendedFor:      intendedFor,
	})

	// Customer contacts go in BCC for the same reason as the approval notice:
	// a project's contacts span organisations, and ServiceNow sent these one
	// per person so nobody ever saw the rest of the list.
	to, bcc := recipients, []string(nil)
	if p.Audience == crAudienceCustomer {
		to, bcc = []string{d.email.FromAddress()}, recipients
	}
	if err := d.email.SendEmail(ctx, to, nil, bcc, nil, crSubject(p.Subject), body, inlineAttachments(images)); err != nil {
		return fmt.Errorf("dispatch: send plan date notice for %s: %w", p.ChangeRequestID, err)
	}
	slog.InfoContext(ctx, "dispatch: plan date notice sent",
		"changeRequestId", p.ChangeRequestID, "number", p.Number,
		"kind", p.Kind, "audience", p.Audience, "recipients", len(recipients))
	return nil
}

// handleProjectContactInvited is the consumer side of the customer
// onboarding flow (Salesforce membership → entity-service's Postgres →
// Asgardeo identity → invitation email → first-access registration): two
// sequential steps, IDENTITY then EMAIL, each recorded on entity-service's
// onboarding-step ledger (recordOnboardingStep) and each behind its own
// deployment flag (OnboardingConfig.IdentityEnabled/EmailEnabled, both
// default off).
//
// Unlike every case.* handler, there is nothing to resolve: the invitee is
// the payload's own single email address (no recipient list, no
// groupByLink, no CC), and the sign-in link is one configured portal URL,
// not a per-recipient case link. Sequential, not two independent
// reactions like handleCaseCreated's email+Chat: the email's wording
// depends on the identity step's answer (a just-created account gets the
// "welcome" template, an account that already existed gets "the project
// was added"), so a failed identity step returns before any email is
// attempted — the invitee must not be told to sign in to an account that
// doesn't exist.
//
// A resend (ProjectContactInvitedPayload.IsResend, set by entity-service
// when an admin presses "Resend invitation") is the one case that skips
// the duplicate-invitation ledger check below and uses the short reminder
// template instead of either of the other two. The identity step is
// unchanged: the SCIM endpoint is create-if-absent, so a resend simply
// finds the account the first invitation created.
//
// An integration user (IsIntegrationUser) never signs in and gets no
// email: both steps are recorded SKIPPED and nothing else happens. A step
// whose flag is off is likewise recorded SKIPPED. A step that fails records
// FAILED with the error text and returns the error, so eventbus.Consumer's
// usual retry/dead-letter path applies; a step that succeeds records
// SUCCEEDED. Recording itself is best-effort and never changes the
// handler's outcome — see recordOnboardingStep.
//
// Retry safety: EnsureExternalUser is idempotent upstream (a repeat is a
// 200), so re-running the identity step is harmless in itself — but it
// would answer existed=true for a user the previous attempt created, and
// the retry's email would then use the wrong wording. Dispatcher.
// identityExisted remembers the first successful answer per record for
// exactly that case; it's released on full success or record.NoMoreRetries
// (never IsFinalAttempt — see recordBaseKey for why a dead-lettered record
// keeps the same key on the DLQ topic). The whole attempt is guarded by a
// per-record claim() (see inflightKey below), so two Handle calls racing on
// the same record cannot both provision or both send: the loser returns an
// error and its retry runs alone, finding the winner's remembered answer.
// No claim/forget tracking is needed for the email itself: nothing after
// SendEmail can fail in a way that triggers a retry (step recording is
// best-effort), so a sent invitation is never re-sent by this handler's own
// retries.
func (d *Dispatcher) handleProjectContactInvited(ctx context.Context, record eventbus.Record, raw json.RawMessage) (retErr error) {
	var p events.ProjectContactInvitedPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode project_contact.invited payload: %w", err)
	}
	// Never the invitee's email address — this repo's own "no recipient
	// emails in logs" convention; the membership id is enough to find the
	// row (and its email) on entity-service's ledger.
	logAttrs := []any{"membershipSfId", p.MembershipSfID, "contactSfId", p.ContactSfID, "projectKey", p.ProjectKey}

	if p.IsIntegrationUser {
		d.recordOnboardingStep(ctx, p, entity.OnboardingStepIdentity, entity.OnboardingStepSkipped, nil)
		d.recordOnboardingStep(ctx, p, entity.OnboardingStepEmail, entity.OnboardingStepSkipped, nil)
		slog.InfoContext(ctx, "dispatch: project_contact.invited for an integration user; identity and email skipped", logAttrs...)
		return nil
	}

	// One attempt at a time per record. Two Handle calls racing on the same
	// record (a consumer-group rebalance, or two of this process's
	// consumers) must not both run the identity or the email step: the
	// loser fails here without touching anything and its retry runs the
	// whole sequence alone, finding whatever the winner remembered. The
	// guard covers the entire attempt, not just the SCIM call — a call that
	// arrived after the memo was written but before the winner's email
	// went out would otherwise send a second invitation. Released whenever
	// this call returns; the memo below outlives it for sequential retries.
	inflightKey := recordBaseKey(record) + "/onboarding"
	if !d.claim(inflightKey) {
		return fmt.Errorf("dispatch: onboarding for membership %s is already in progress", p.MembershipSfID)
	}
	defer d.forget(inflightKey)

	identityKey := recordBaseKey(record) + "/identity"
	defer func() {
		// Drop the remembered identity answer once no retry can ever need
		// it again: the whole record succeeded, or nothing will redeliver
		// its content anywhere (NoMoreRetries — see its doc comment).
		if retErr == nil || record.NoMoreRetries {
			d.forgetIdentityExisted(identityKey)
		}
	}()

	// Step 1 — IDENTITY.
	var existed bool
	switch {
	case p.IsInternalMember:
		// An internal person already has an account; nothing to provision.
		d.recordOnboardingStep(ctx, p, entity.OnboardingStepIdentity, entity.OnboardingStepSkipped, nil)
		slog.InfoContext(ctx, "dispatch: internal member; identity skipped", logAttrs...)
	case !d.onboarding.IdentityEnabled:
		d.recordOnboardingStep(ctx, p, entity.OnboardingStepIdentity, entity.OnboardingStepSkipped, nil)
		slog.InfoContext(ctx, "dispatch: identity provisioning disabled (CSM_MIGRATION_ONBOARD_IDENTITY_ENABLED != true); skipping", logAttrs...)
	default:
		if remembered, ok := d.rememberedIdentityExisted(identityKey); ok {
			// A previous attempt at this same record already provisioned
			// the identity (and recorded SUCCEEDED); this retry is here for
			// a later step. Reuse its answer rather than asking again — see
			// the doc comment above for why asking again gives the wrong
			// email wording.
			existed = remembered
			slog.InfoContext(ctx, "dispatch: identity already provisioned by an earlier attempt at this record; not repeating", append(logAttrs, "existed", existed)...)
			break
		}
		if d.onboarding.Identity == nil {
			err := fmt.Errorf("dispatch: identity provisioning enabled but no SCIM client configured")
			d.recordOnboardingStep(ctx, p, entity.OnboardingStepIdentity, entity.OnboardingStepFailed, err)
			return err
		}
		user, err := d.onboarding.Identity.EnsureExternalUser(ctx, p.Email, p.GivenName, p.FamilyName)
		if err != nil {
			err = fmt.Errorf("dispatch: provision identity for membership %s: %w", p.MembershipSfID, err)
			d.recordOnboardingStep(ctx, p, entity.OnboardingStepIdentity, entity.OnboardingStepFailed, err)
			return err
		}
		existed = user.Existed
		d.rememberIdentityExisted(identityKey, existed)
		d.recordOnboardingStep(ctx, p, entity.OnboardingStepIdentity, entity.OnboardingStepSucceeded, nil)
		slog.InfoContext(ctx, "dispatch: identity provisioned", append(logAttrs, "asgardeoUserId", user.ID, "existed", existed)...)
	}

	// Step 2 — EMAIL.
	switch {
	case !d.onboarding.EmailEnabled:
		d.recordOnboardingStep(ctx, p, entity.OnboardingStepEmail, entity.OnboardingStepSkipped, nil)
		slog.InfoContext(ctx, "dispatch: invitation email disabled (CSM_MIGRATION_ONBOARD_EMAIL_ENABLED != true); skipping", logAttrs...)
	case !d.emailSendingEnabled:
		// The service-wide killswitch silences this email the same way it
		// silences every other one here — recorded SKIPPED, not FAILED,
		// since retrying won't change an operator's decision.
		d.recordOnboardingStep(ctx, p, entity.OnboardingStepEmail, entity.OnboardingStepSkipped, nil)
		slog.InfoContext(ctx, "dispatch: email sending disabled (EMAIL_SENDING_ENABLED=false); not sending invitation", logAttrs...)
	default:
		to := []string{p.Email}
		var intendedFor string
		if d.emailDebugMode {
			if len(d.emailDebugRecipients) == 0 {
				d.recordOnboardingStep(ctx, p, entity.OnboardingStepEmail, entity.OnboardingStepSkipped, nil)
				slog.WarnContext(ctx, "dispatch: EMAIL_DEBUG_MODE=true but EMAIL_DEBUG_RECIPIENTS is empty; not sending invitation", logAttrs...)
				break
			}
			// Same redirect every other email here gets in debug mode: a
			// real send, just to the configured test list instead of the
			// invitee — so a staging deployment can't invite a real
			// customer contact by accident.
			slog.InfoContext(ctx, "dispatch: EMAIL_DEBUG_MODE=true; redirecting invitation to configured debug recipients", append(logAttrs, "debugRecipientCount", len(d.emailDebugRecipients))...)
			intendedFor = p.Email
			to = d.emailDebugRecipients
		}
		if d.onboarding.Email == nil {
			err := fmt.Errorf("dispatch: invitation email enabled but no email client configured")
			d.recordOnboardingStep(ctx, p, entity.OnboardingStepEmail, entity.OnboardingStepFailed, err)
			return err
		}
		if !p.IsResend && d.onboarding.Steps == nil {
			// A resend never reaches the read below, so a missing recorder
			// costs it nothing but the (best-effort) record of the send;
			// failing a deliberate resend over it would be gratuitous.
			//
			// recordOnboardingStep tolerates a nil recorder -- a step
			// outcome nobody can write down is worth a warning, not a
			// failed record. The read below is not that: without it there
			// is no duplicate check at all, and sending anyway is the
			// second invitation this whole block exists to prevent. So it
			// is a configuration error, reported the same way as the two
			// nil checks above, and the record follows the normal
			// retry/DLQ path instead of panicking inside the consumer.
			err := fmt.Errorf("dispatch: invitation email enabled but no onboarding-step ledger configured; cannot check whether an invitation was already sent")
			d.recordOnboardingStep(ctx, p, entity.OnboardingStepEmail, entity.OnboardingStepFailed, err)
			return err
		}

		// Last check before sending: has an invitation for this version of
		// the membership already gone out? (A re-invitation -- the
		// membership moved back into INVITED or RE-INVITED, say after a
		// deactivation -- is a newer version and must send again; see
		// invitationAlreadySent.) The other two guards cannot answer that. The
		// in-process claim above lives for one process, and the ingest's
		// duplicate check only recognises an unchanged Salesforce version,
		// so neither covers a redelivery after a restart, a replay from the
		// dead-letter topic, or the case this was written for -- the
		// customer portal onboarding a contact synchronously, with the
		// Salesforce event for the same contact reaching the ingest
		// afterwards as a new version.
		//
		// It is a read of shared state, not a lock, and the difference
		// matters: two replicas can both read "not sent" before either
		// sends, and a send whose SUCCEEDED write then fails leaves no
		// record for the next delivery to find. Both windows are narrow --
		// the first needs concurrent delivery of one record, which only
		// happens across a consumer-group rebalance, and the second needs
		// the ledger write and the offset commit to fail together -- and
		// the cost of losing either race is one repeated welcome e-mail.
		// Closing them properly needs an atomic reservation in
		// entity-service (claim the EMAIL step, and be told whether you
		// won); see the PR discussion. Until there is a reason to build
		// that, this catches every duplicate we can actually foresee.
		//
		// A failure to read the ledger is not a reason to send, and not a
		// reason to give up either, so it is returned and the record is
		// retried.
		//
		// A resend skips the check entirely. The guard exists to stop an
		// *accidental* second invitation -- every portal invitation also
		// writes the membership back to Salesforce, so the same contact
		// returns through the ingest as an event and would otherwise be
		// invited twice. An admin pressing "Resend invitation" is not
		// that: entity-service republishes this event with isResend set
		// precisely because the invitation should go out again. The EMAIL
		// step is still recorded either way, so the ledger's attemptCount
		// keeps showing how many invitations actually went out.
		if p.IsResend {
			slog.InfoContext(ctx, "dispatch: resend requested; not checking the invitation ledger", logAttrs...)
		} else if sent, err := d.invitationAlreadySent(ctx, p, logAttrs); err != nil {
			return fmt.Errorf("dispatch: check invitation already sent for membership %s: %w", p.MembershipSfID, err)
		} else if sent {
			break
		}

		data := notifications.ProjectContactInvitedEmailData{
			DisplayName: inviteeDisplayName(p.GivenName, p.FamilyName, p.Email),
			Email:       p.Email,
			ProjectName: displayProjectName(p.ProjectName, p.ProjectKey),
			ProjectKey:  p.ProjectKey,
			Roles:       p.Roles,
			PortalURL:   d.onboarding.PortalURL,
			IntendedFor: intendedFor,
		}
		// The "existing" wording only when the identity step actually ran
		// this record and said so. With identity disabled nothing here can
		// know whether an account exists, so the "new" template is sent
		// with AccountCreated=false: it then says neither "an account has
		// been created for you" nor "you already have one", only how to
		// sign in.
		var subject, body string
		switch {
		case p.IsInternalMember:
			// The button must open the portal: never send a relative or empty link.
			data.ProjectURL = strings.TrimRight(d.onboarding.PortalURL, "/")
			if data.ProjectURL == "" {
				err := fmt.Errorf("dispatch: no portal URL configured (ONBOARD_PORTAL_URL); not sending a dead link to membership %s", p.MembershipSfID)
				d.recordOnboardingStep(ctx, p, entity.OnboardingStepEmail, entity.OnboardingStepFailed, err)
				return err
			}
			if p.ProjectID != "" {
				data.ProjectURL += "/projects/" + url.PathEscape(p.ProjectID)
			}
			subject = "Welcome to " + notifications.CompanyName() + " Support for " + data.ProjectName
			body = notifications.RenderProjectContactAddedInternalEmail(data)
		case p.IsResend:
			// A resend always uses the reminder wording, whatever the
			// identity step answered. By now the account exists (the first
			// invitation, or this record's own identity step, created it),
			// so the "existing" template would tell someone who may never
			// have opened the first email that they already have an
			// account -- and the "new" one would welcome them a second
			// time. The reminder claims neither.
			subject = "Reminder: " + invitationSubject(data.ProjectName)
			body = notifications.RenderProjectContactInvitedReminderEmail(data)
		case d.onboarding.IdentityEnabled && existed:
			subject = invitationSubject(data.ProjectName)
			body = notifications.RenderProjectContactInvitedExistingEmail(data)
		default:
			data.AccountCreated = d.onboarding.IdentityEnabled
			subject = invitationSubject(data.ProjectName)
			body = notifications.RenderProjectContactInvitedNewEmail(data)
		}
		if err := d.onboarding.Email.SendEmailFrom(ctx, d.onboarding.EmailFrom, to, nil, nil, d.onboarding.ReplyTo, subject, body, nil); err != nil {
			err = fmt.Errorf("dispatch: send invitation for membership %s: %w", p.MembershipSfID, err)
			d.recordOnboardingStep(ctx, p, entity.OnboardingStepEmail, entity.OnboardingStepFailed, err)
			return err
		}
		d.recordOnboardingStep(ctx, p, entity.OnboardingStepEmail, entity.OnboardingStepSucceeded, nil)
		slog.InfoContext(ctx, "dispatch: invitation email sent", append(logAttrs, "existingAccount", d.onboarding.IdentityEnabled && existed, "resend", p.IsResend)...)
	}

	return nil
}

// invitationSubject is the subject of the new and existing-account invitations.
func invitationSubject(projectName string) string {
	return "Invitation To Use " + notifications.CompanyName() + " Support for " + projectName
}

// handleProjectContactRegistered sends the Welcome email after a contact's
// first sign-in. Same flags as the invitation; WELCOME_EMAIL guards duplicates.
func (d *Dispatcher) handleProjectContactRegistered(ctx context.Context, record eventbus.Record, raw json.RawMessage) error {
	var p events.ProjectContactRegisteredPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode project_contact.registered payload: %w", err)
	}
	logAttrs := []any{"membershipSfId", p.MembershipSfID, "contactSfId", p.ContactSfID, "projectKey", p.ProjectKey}
	recordStep := func(status entity.OnboardingStepStatus, lastErr error) {
		d.writeOnboardingStep(ctx, entity.OnboardingStepRequest{
			MembershipSfID:  p.MembershipSfID,
			Step:            entity.OnboardingStepWelcomeEmail,
			Status:          status,
			EventType:       string(events.TypeProjectContactRegistered),
			EventModifiedOn: parseEventModifiedOn(p.EventModifiedOn),
			Email:           p.Email,
			ContactSfID:     p.ContactSfID,
		}, lastErr)
	}
	skip := func(msg string) error {
		// A SKIPPED write may replace SUCCEEDED for the same version, so a replay must not overwrite a sent Welcome.
		if d.onboarding.Steps != nil {
			sent, err := d.onboarding.Steps.SucceededStep(ctx, p.MembershipSfID, entity.OnboardingStepWelcomeEmail)
			if err != nil {
				return fmt.Errorf("dispatch: check welcome email already sent for membership %s: %w", p.MembershipSfID, err)
			}
			if sent != nil {
				slog.InfoContext(ctx, "dispatch: welcome email already recorded as sent; not recording a skip", logAttrs...)
				return nil
			}
		}
		recordStep(entity.OnboardingStepSkipped, nil)
		slog.InfoContext(ctx, msg, logAttrs...)
		return nil
	}
	fail := func(err error) error {
		recordStep(entity.OnboardingStepFailed, err)
		return err
	}

	switch {
	case p.IsIntegrationUser:
		return skip("dispatch: project_contact.registered for an integration user; welcome email skipped")
	case !d.onboarding.EmailEnabled:
		return skip("dispatch: welcome email disabled (CSM_MIGRATION_ONBOARD_EMAIL_ENABLED != true); skipping")
	case !d.emailSendingEnabled:
		return skip("dispatch: email sending disabled (EMAIL_SENDING_ENABLED=false); not sending welcome email")
	case d.emailDebugMode && len(d.emailDebugRecipients) == 0:
		return skip("dispatch: EMAIL_DEBUG_MODE=true but EMAIL_DEBUG_RECIPIENTS is empty; not sending welcome email")
	case d.onboarding.Email == nil:
		return fail(fmt.Errorf("dispatch: welcome email enabled but no email client configured"))
	case d.onboarding.Steps == nil:
		return fail(fmt.Errorf("dispatch: welcome email enabled but no onboarding-step ledger configured; cannot check whether it was already sent"))
	}
	to := []string{p.Email}
	var intendedFor string
	if d.emailDebugMode {
		slog.InfoContext(ctx, "dispatch: EMAIL_DEBUG_MODE=true; redirecting welcome email to configured debug recipients", append(logAttrs, "debugRecipientCount", len(d.emailDebugRecipients))...)
		intendedFor = p.Email
		to = d.emailDebugRecipients
	}

	key := recordBaseKey(record) + "/welcome"
	if !d.claim(key) {
		return fmt.Errorf("dispatch: welcome email for membership %s is already in progress", p.MembershipSfID)
	}
	defer d.forget(key)

	// One Welcome per membership: any SUCCEEDED row means it already went out.
	sent, err := d.onboarding.Steps.SucceededStep(ctx, p.MembershipSfID, entity.OnboardingStepWelcomeEmail)
	if err != nil {
		return fmt.Errorf("dispatch: check welcome email already sent for membership %s: %w", p.MembershipSfID, err)
	}
	if sent != nil {
		slog.InfoContext(ctx, "dispatch: welcome email already recorded as sent; not sending again", logAttrs...)
		return nil
	}

	projectName := displayProjectName(p.ProjectName, p.ProjectKey)
	body := notifications.RenderProjectContactRegisteredEmail(notifications.ProjectContactRegisteredEmailData{
		DisplayName: inviteeDisplayName(p.GivenName, p.FamilyName, p.Email),
		ProjectName: projectName,
		ProjectKey:  p.ProjectKey,
		PortalURL:   d.onboarding.PortalURL,
		IntendedFor: intendedFor,
	})
	subject := "Welcome to " + notifications.CompanyName() + " Support for " + projectName
	if err := d.onboarding.Email.SendEmailFrom(ctx, d.onboarding.EmailFrom, to, nil, nil, d.onboarding.ReplyTo, subject, body, nil); err != nil {
		return fail(fmt.Errorf("dispatch: send welcome email for membership %s: %w", p.MembershipSfID, err))
	}
	recordStep(entity.OnboardingStepSucceeded, nil)
	slog.InfoContext(ctx, "dispatch: welcome email sent", logAttrs...)
	return nil
}

// invitationAlreadySent reports whether the ledger already records an
// invitation sent for this version of the membership, logging why when it
// does. It is the durable duplicate-invitation guard of
// handleProjectContactInvited.
//
// The ledger keeps one EMAIL row per membership, so "is there a SUCCEEDED
// EMAIL row" alone cannot tell a duplicate from a re-invitation: the first
// invitation would block every later one forever. What tells them apart is
// the membership version. Salesforce emits several UPDATED events per save
// and events are redelivered, but all of those carry the same (or, for a
// delayed delivery, an older) LastModifiedDate; a genuine re-invitation is a
// new save and carries a newer one. So the invitation counts as already
// sent only when the SUCCEEDED row's eventModifiedOn is not before the
// event's -- the same "not older" rule entity-service's step upsert applies.
//
// When either timestamp is missing or unparseable the versions cannot be
// compared, and this falls back to the conservative answer: any SUCCEEDED
// row means sent. A lost re-invitation can be recovered with a resend; a
// duplicate e-mail cannot be taken back.
func (d *Dispatcher) invitationAlreadySent(ctx context.Context, p events.ProjectContactInvitedPayload, logAttrs []any) (bool, error) {
	step, err := d.onboarding.Steps.SucceededEmailStep(ctx, p.MembershipSfID)
	if err != nil {
		return false, err
	}
	if step == nil {
		return false, nil
	}
	recordedOn, recordedOK := parseLedgerTime(step.EventModifiedOn)
	eventOn, eventOK := parseLedgerTime(p.EventModifiedOn)
	if !recordedOK || !eventOK {
		slog.WarnContext(ctx, "dispatch: cannot compare invitation versions (missing or unparseable eventModifiedOn); an invitation is already recorded as sent, so not sending again",
			append(logAttrs, "eventModifiedOn", p.EventModifiedOn, "recordedEventModifiedOn", step.EventModifiedOn)...)
		return true, nil
	}
	// Postgres keeps microseconds, so a timestamp with finer precision (only
	// the processing-time fallback has one) comes back rounded; compare at
	// the precision the ledger can actually hold, or a redelivery of that
	// same event could look newer than its own record.
	eventOn = eventOn.Truncate(time.Microsecond)
	if recordedOn.Before(eventOn) {
		slog.InfoContext(ctx, "dispatch: invitation recorded as sent for an older membership version; this is a re-invitation, sending",
			append(logAttrs, "eventModifiedOn", eventOn, "recordedEventModifiedOn", recordedOn)...)
		return false, nil
	}
	slog.InfoContext(ctx, "dispatch: invitation already recorded as sent for this membership version; not sending again",
		append(logAttrs, "eventModifiedOn", eventOn, "recordedEventModifiedOn", recordedOn)...)
	return true, nil
}

// parseLedgerTime parses an RFC 3339 eventModifiedOn. An empty, malformed or
// zero value (entity-service marshals an unset time.Time as
// 0001-01-01T00:00:00Z) is reported as absent.
func parseLedgerTime(s string) (time.Time, bool) {
	if s == "" {
		return time.Time{}, false
	}
	ts, err := time.Parse(time.RFC3339Nano, s)
	if err != nil || ts.IsZero() {
		return time.Time{}, false
	}
	return ts.UTC(), true
}

// recordOnboardingStep writes one step's outcome to entity-service's
// onboarding-step ledger (PUT /onboarding-steps/{membershipSfId}/{step}),
// best-effort: a failure to record is logged at ERROR and otherwise
// ignored. It is synchronous on purpose — the volume is a handful of
// invitations a day and the two writes per record keep IDENTITY recorded
// before EMAIL is attempted — but bounded by recordOnboardingStepTimeout
// so a slow ledger cannot hold the record for long. It must never mask the primary outcome — a step that genuinely
// succeeded must not turn into a retried (and, for email, re-sent) record
// because the ledger was briefly unreachable, and a step that failed must
// return its own error, not the ledger's. lastErr, when non-nil, becomes
// the row's lastError (entity-service keeps it only for a FAILED status).
//
// EventModifiedOn is the payload's eventModifiedOn — the Salesforce
// LastModifiedDate of the membership version this event describes. entity-
// service only applies a step write whose eventModifiedOn is not older than
// the row's stored one, so a delayed delivery of an older invitation cannot
// overwrite the outcome recorded for a newer one, while retries of the same
// version (equal timestamps) still land. Only when the payload carries no
// timestamp (entity-service could not parse the Salesforce date) does this
// fall back to the processing time.
func (d *Dispatcher) recordOnboardingStep(ctx context.Context, p events.ProjectContactInvitedPayload, step entity.OnboardingStep, status entity.OnboardingStepStatus, lastErr error) {
	d.writeOnboardingStep(ctx, entity.OnboardingStepRequest{
		MembershipSfID:  p.MembershipSfID,
		Step:            step,
		Status:          status,
		EventType:       string(events.TypeProjectContactInvited),
		EventModifiedOn: parseEventModifiedOn(p.EventModifiedOn),
		Email:           p.Email,
		ContactSfID:     p.ContactSfID,
	}, lastErr)
}

// writeOnboardingStep is recordOnboardingStep's event-agnostic core.
func (d *Dispatcher) writeOnboardingStep(ctx context.Context, req entity.OnboardingStepRequest, lastErr error) {
	if d.onboarding.Steps == nil {
		slog.WarnContext(ctx, "dispatch: no onboarding-step recorder configured; step outcome not recorded",
			"membershipSfId", req.MembershipSfID, "step", req.Step, "status", req.Status)
		return
	}
	if lastErr != nil {
		req.LastError = lastErr.Error()
	}
	// Detached from the handler's context on purpose. A shutdown or a
	// consumer-group rebalance cancels ctx, and it would cancel this write
	// too -- losing the EMAIL=SUCCEEDED row for an e-mail that has already
	// gone out. The same shutdown is likely to lose the offset commit, so
	// the record comes back on restart, finds no record of the send, and
	// invites the person twice. One cause, both failures, which is exactly
	// the coincidence the ledger check relies on being rare. The timeout
	// still bounds it, so a hung ledger cannot hold the handler.
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), recordOnboardingStepTimeout)
	defer cancel()
	if err := d.onboarding.Steps.RecordOnboardingStep(recordCtx, req); err != nil {
		slog.ErrorContext(ctx, "dispatch: failed to record onboarding step; continuing",
			"membershipSfId", req.MembershipSfID, "step", req.Step, "status", req.Status, "err", err)
		return
	}
	slog.InfoContext(ctx, "dispatch: onboarding step recorded", "membershipSfId", req.MembershipSfID, "step", req.Step, "status", req.Status)
}

// recordOnboardingStepTimeout bounds one best-effort ledger write.
const recordOnboardingStepTimeout = 5 * time.Second

// parseEventModifiedOn returns the payload's Salesforce timestamp, or
// the processing time when the payload has none (events.Validate has already
// rejected a malformed one).
func parseEventModifiedOn(eventModifiedOn string) time.Time {
	if eventModifiedOn != "" {
		if ts, err := time.Parse(time.RFC3339Nano, eventModifiedOn); err == nil {
			return ts.UTC()
		}
	}
	return time.Now().UTC()
}

// rememberIdentityExisted/rememberedIdentityExisted/forgetIdentityExisted
// are Dispatcher.identityExisted's accessors — see that field's doc comment.
func (d *Dispatcher) rememberIdentityExisted(key string, existed bool) {
	d.doneMu.Lock()
	defer d.doneMu.Unlock()
	d.identityExisted[key] = existed
}

func (d *Dispatcher) rememberedIdentityExisted(key string) (existed, ok bool) {
	d.doneMu.Lock()
	defer d.doneMu.Unlock()
	existed, ok = d.identityExisted[key]
	return existed, ok
}

func (d *Dispatcher) forgetIdentityExisted(key string) {
	d.doneMu.Lock()
	defer d.doneMu.Unlock()
	delete(d.identityExisted, key)
}

// inviteeDisplayName is how the invitation addresses its reader: the
// Salesforce given and family names joined, or — since Salesforce doesn't
// require a first name and test data frequently has neither — the email's
// local part (the part before "@"), which is at least recognisably theirs.
func inviteeDisplayName(givenName, familyName, email string) string {
	if name := strings.TrimSpace(strings.TrimSpace(givenName) + " " + strings.TrimSpace(familyName)); name != "" {
		return name
	}
	if local, _, ok := strings.Cut(email, "@"); ok && local != "" {
		return local
	}
	return email
}

// displayProjectName is the project as the invitation names it: the
// Salesforce project name, falling back to its key, then to a generic
// phrase, so neither the subject nor the body ever has an empty slot.
func displayProjectName(projectName, projectKey string) string {
	if projectName != "" {
		return projectName
	}
	if projectKey != "" {
		return projectKey
	}
	return "your project"
}

// handleOutageNotice sends one of the two outage emails. entity-service has
// already decided it is owed, worded it and named its recipients; this wraps
// it, adds the portal link and sends -- with the same sending switch and debug
// redirect as every other email here.
//
// A send failure is returned, not swallowed, so the consumer retries it and
// then dead-letters it to the outage DLQ: entity-service has already recorded
// this email as sent, so this is the last place it can be recovered.
func (d *Dispatcher) handleOutageNotice(ctx context.Context, t events.Type, raw json.RawMessage) error {
	var p events.OutageNoticePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return fmt.Errorf("dispatch: decode %s payload: %w", t, err)
	}
	recipients := p.Recipients
	if !d.emailSendingEnabled {
		slog.InfoContext(ctx, "dispatch: email sending disabled, skipping outage email",
			"type", string(t), "outageId", p.OutageID, "number", p.Number, "kind", p.Kind)
		return nil
	}
	if d.emailDebugMode {
		if len(d.emailDebugRecipients) == 0 {
			slog.WarnContext(ctx, "dispatch: email debug mode on with no debug recipients, skipping outage email",
				"type", string(t), "outageId", p.OutageID)
			return nil
		}
		recipients = d.emailDebugRecipients
	}

	link := d.links.OutageLink(p.OutageID)
	var body string
	if t == events.TypeOutageNotificationDue {
		body = notifications.RenderOutageNotificationEmail(notifications.OutageNotificationEmailData{
			PhaseWord: notifications.OutagePhaseWord(p.Kind),
			Number:    p.Number,
			Message:   p.Body,
			Link:      link,
		})
	} else {
		body = notifications.RenderOutageCommunicationEmail(notifications.OutageCommunicationEmailData{
			PhaseWord: notifications.OutagePhaseWord(p.Kind),
			Message:   p.Body,
			Link:      link,
		})
	}

	if err := d.email.SendEmail(ctx, recipients, nil, nil, nil, p.Subject, body, nil); err != nil {
		return fmt.Errorf("dispatch: send %s for outage %s (%s): %w", t, p.Number, p.Kind, err)
	}
	slog.InfoContext(ctx, "dispatch: outage email sent", "type", string(t),
		"outageId", p.OutageID, "number", p.Number, "kind", p.Kind, "recipients", len(recipients))
	return nil
}
