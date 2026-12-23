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

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/redis/go-redis/v9"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/flows"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/abtalerts"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/chataudience"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/dispatch"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/entity"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/escalation"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/eventbus"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/inlineimages"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/mailpaging"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/middleware"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/notifications"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/paging"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/recipientlinks"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/scim"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/slaengine"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/smegitissue"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/statuspage"
)

func main() {
	loadDotEnv(".env")
	middleware.ConfigureLogger()

	// Optional logo overrides for every email; unset keeps the built-in URLs.
	notifications.SetLogoURLs(os.Getenv("EMAIL_LOGO_DARK_URL"), os.Getenv("EMAIL_LOGO_LIGHT_URL"))
	// Optional support address for the onboarding emails' "contact us" line (and
	// their default Reply-To); unset keeps the built-in address.
	if err := notifications.SetSupportAddress(os.Getenv("EMAIL_SUPPORT_ADDRESS")); err != nil {
		slog.Warn("EMAIL_SUPPORT_ADDRESS ignored; keeping the built-in address", "err", err)
	}
	// Optional company-name override for the templates' footer disclaimer/signoff
	// and the dispatch package's email subjects; unset keeps "WSO2".
	notifications.SetTemplateCompanyName(os.Getenv("EMAIL_TEMPLATE_COMPANY_NAME"))

	// Email is not yet configured for every deployment, so its config is read
	// with os.Getenv (never mustEnv) — a missing or invalid configuration only
	// surfaces as an error the first time a caller requests the email
	// channel.
	//
	// Shares the same OAuth2 client credentials app
	// (OAUTH2_CLIENT_ID/OAUTH2_CLIENT_SECRET/OAUTH2_TOKEN_URL) as
	// customerEntityClient below, rather than a dedicated EMAIL_TOKEN_URL/
	// EMAIL_CLIENT_ID/EMAIL_CLIENT_SECRET — the real email-service deployment
	// this points at authenticates every caller through the same shared
	// gateway app, scoped via EMAIL_SCOPES, not a separate per-consumer app.
	// Only BaseURL/Scopes/FromAddress are specific to this client.
	emailClient := notifications.NewEmailClient(notifications.EmailConfig{
		BaseURL:      os.Getenv("EMAIL_BASE_URL"),
		TokenURL:     os.Getenv("OAUTH2_TOKEN_URL"),
		ClientID:     os.Getenv("OAUTH2_CLIENT_ID"),
		ClientSecret: os.Getenv("OAUTH2_CLIENT_SECRET"),
		Scopes:       splitComma(os.Getenv("EMAIL_SCOPES")),
		FromAddress:  os.Getenv("EMAIL_FROM_ADDRESS"),
		ReplyTo:      splitComma(emailReplyTo()),
	})

	// Google Chat is likewise optional per deployment; a missing or malformed
	// value logs a warning and yields no spaces rather than failing startup.
	// GOOGLE_CHAT_SPACES is audience-keyed (team name, or a standing
	// audience like "Incident Monitor") — the only Chat routing config this
	// service has; there is no product-based alternative any more.
	if os.Getenv("GOOGLE_CHAT_AUDIENCE_SPACES") != "" {
		slog.Warn("GOOGLE_CHAT_AUDIENCE_SPACES is set but no longer read; it was renamed to GOOGLE_CHAT_SPACES, which is now the only Google Chat routing config")
	}
	incidentChatSpaces := parseIncidentChatSpaces(os.Getenv("INCIDENT_CHAT_SPACES"))
	incidentChatFanout := parseIncidentChatFanout(os.Getenv("INCIDENT_CHAT_FANOUT"), incidentChatSpaces)
	// The Alert Settings group -> SRE team room mapping, shared by the
	// dispatcher's incident card and the SRE ladder's replies under it; filled
	// once the paging configuration is loaded (applyIncidentRoutes).
	incidentRoutes := &notifications.IncidentRoutes{}
	googleChatClient := notifications.NewGoogleChatClient(notifications.GoogleChatConfig{
		AudienceSpaces: append(append(parseGoogleChatAudienceSpaces(os.Getenv("GOOGLE_CHAT_SPACES")),
			incidentChatSpaces...), parseSREventsWebhook(os.Getenv("SRE_EVENTS_WEBHOOK"))...),
	})

	// Twilio (the call channel, used by incident.created) is likewise
	// optional per deployment; a missing config only surfaces as an error
	// the first time dispatch requests it.
	twilioClient := notifications.NewTwilioClient(notifications.TwilioConfig{
		AccountSID:          os.Getenv("TWILIO_ACCOUNT_SID"),
		AuthToken:           os.Getenv("TWILIO_AUTH_TOKEN"),
		FromNumber:          os.Getenv("TWILIO_FROM_NUMBER"),
		MessagingServiceSid: os.Getenv("TWILIO_MESSAGING_SERVICE_SID"),
		Voice:               os.Getenv("TWILIO_VOICE"),
		Language:            os.Getenv("TWILIO_LANGUAGE"),
		APIBaseURL:          os.Getenv("TWILIO_API_BASE_URL"),
		// Without this the field was documented, settable, and read by
		// nothing: every production ladder call rang for Twilio's 60s default
		// whatever an operator configured. It matters for a ladder because a
		// rung's next attempt can come due while the previous call is still
		// ringing.
		RingTimeoutSeconds: envInt("TWILIO_RING_TIMEOUT_SECONDS", 0),
	})

	// The frustration-detection escalation client (dispatch.checkFrustration,
	// case.comment_added only) is likewise optional per deployment: an unset
	// ESCALATION_DETECTOR_BASE_URL means WithFrustrationDetection below is
	// simply never called, and checkFrustration's own nil-frustrationDetector
	// check skips the step entirely rather than erroring on every comment.
	//
	// Shares the same OAuth2 client credentials app as emailClient/
	// customerEntityClient above (OAUTH2_CLIENT_ID/OAUTH2_CLIENT_SECRET/
	// OAUTH2_TOKEN_URL) rather than getting its own -- only BaseURL/Scopes
	// are specific to this client.
	var escalationClient *escalation.Client
	if baseURL := os.Getenv("ESCALATION_DETECTOR_BASE_URL"); baseURL != "" {
		escalationClient = escalation.New(escalation.Config{
			BaseURL:      baseURL,
			TokenURL:     os.Getenv("OAUTH2_TOKEN_URL"),
			ClientID:     os.Getenv("OAUTH2_CLIENT_ID"),
			ClientSecret: os.Getenv("OAUTH2_CLIENT_SECRET"),
			Scopes:       splitComma(os.Getenv("ESCALATION_DETECTOR_SCOPES")),
		})
	} else {
		slog.Warn("ESCALATION_DETECTOR_BASE_URL not set; frustration detection on case.comment_added is disabled")
	}

	// The customer entity service backs per-recipient portal-link resolution
	// (internal/recipientlinks) — optional per deployment like the channel
	// clients above (os.Getenv, not mustEnv), but unlike them, an unset
	// config doesn't just make one channel unavailable: every case.* event's
	// SendEmail is behind ResolveLinks, so a missing config makes every
	// case.* email fail instead. Warn loudly at startup so a misconfigured
	// deployment doesn't discover this silently on its first real event.
	//
	// Shares the same OAuth2 client credentials app as emailClient above
	// (OAUTH2_CLIENT_ID/OAUTH2_CLIENT_SECRET/OAUTH2_TOKEN_URL) rather than
	// getting its own — mirroring apps/csm-portal/backend's own entity
	// client, which authenticates against the same entity-service this way.
	// Only BaseURL/Scopes are specific to this client.
	customerEntityClient := entity.NewCustomerEntityClient(entity.CustomerEntityConfig{
		BaseURL:      os.Getenv("CUSTOMER_ENTITY_BASE_URL"),
		TokenURL:     os.Getenv("OAUTH2_TOKEN_URL"),
		ClientID:     os.Getenv("OAUTH2_CLIENT_ID"),
		ClientSecret: os.Getenv("OAUTH2_CLIENT_SECRET"),
		Scopes:       splitComma(os.Getenv("CUSTOMER_ENTITY_SCOPES")),
	})
	if os.Getenv("CUSTOMER_ENTITY_BASE_URL") == "" {
		slog.Warn("CUSTOMER_ENTITY_BASE_URL is not set; case.* emails will fail until it is configured")
	}
	customerPortalBaseURL := os.Getenv("CUSTOMER_PORTAL_WEB_BASE_URL")
	csmPortalBaseURL := os.Getenv("CSM_PORTAL_WEB_BASE_URL")
	// An empty base URL here doesn't fail link resolution — Resolver still
	// returns a string, just a relative one ("/cases/CASE-1" instead of
	// "https://.../cases/CASE-1") — which silently produces an email a
	// recipient can't actually click through on. Warn at startup for the
	// same reason as CUSTOMER_ENTITY_BASE_URL above: a misconfigured
	// deployment should find out now, not from a support ticket about a
	// broken link.
	if customerPortalBaseURL == "" {
		slog.Warn("CUSTOMER_PORTAL_WEB_BASE_URL is not set; recipients classified customer will get a relative (non-clickable) case link")
	}
	if csmPortalBaseURL == "" {
		slog.Warn("CSM_PORTAL_WEB_BASE_URL is not set; recipients classified CSM will get a relative (non-clickable) case link")
	}
	linkResolver := recipientlinks.New(customerEntityClient, recipientlinks.Config{
		CustomerRoles:   splitComma(os.Getenv("CUSTOMER_ROLES")),
		CSMRoles:        splitComma(os.Getenv("CSM_ROLES")),
		CustomerBaseURL: customerPortalBaseURL,
		CSMBaseURL:      csmPortalBaseURL,
	})

	// The event bus (Azure Event Hub's Kafka-compatible endpoint) is this
	// service's core purpose, unlike the notification channels above, so its
	// config is required (mustEnv) — a misconfigured deployment should fail
	// loudly at startup instead of silently accepting or dropping events.
	// This service is a pure consumer now: csm-portal-backend and
	// customer-portal-backend publish directly to eventBusCfg's topic
	// themselves (see internal/events's package doc) — there is no HTTP
	// ingest endpoint here anymore.
	eventBusCfg := eventbus.Config{
		Broker:           mustEnv("EVENT_HUB_BROKER"),
		ConnectionString: mustEnv("EVENT_HUB_CONNECTION_STRING"),
		Topic:            mustEnv("EVENT_HUB_TOPIC"),
	}
	// The dead-letter topic is a second, separate Event Hub in the same
	// namespace — also required, since a main consumer with nowhere to
	// dead-letter an exhausted record would otherwise silently drop it (see
	// eventbus.OnExhausted's doc comment).
	dlqCfg := eventbus.Config{
		Broker:           eventBusCfg.Broker,
		ConnectionString: eventBusCfg.ConnectionString,
		Topic:            mustEnv("EVENT_HUB_DLQ_TOPIC"),
	}

	dlqProducer := eventbus.NewProducer(dlqCfg)
	defer dlqProducer.Close()

	// The change-request notices ride their own topic, not case-events.
	// A consumer group reads its whole topic, so sharing one would make this
	// service's case consumer read and discard every change-request record
	// and the change-request consumer read and discard every case one --
	// a separate group isolates processing, only a separate topic isolates
	// volume. entity-service publishes here (CR_EVENT_HUB_TOPIC there).
	crCfg := eventbus.Config{
		Broker:           eventBusCfg.Broker,
		ConnectionString: eventBusCfg.ConnectionString,
		Topic:            envOrDefault("CR_EVENT_HUB_TOPIC", "cr-events"),
	}
	crDLQCfg := eventbus.Config{
		Broker:           eventBusCfg.Broker,
		ConnectionString: eventBusCfg.ConnectionString,
		Topic:            envOrDefault("CR_EVENT_HUB_DLQ_TOPIC", "cr-events-dlq"),
	}

	crDLQProducer := eventbus.NewProducer(crDLQCfg)
	defer crDLQProducer.Close()

	// The escalation ladder needs a dead-letter topic of its own, and for a
	// sharper reason than isolation.
	//
	// It shares the case topic with the dispatcher but runs a different
	// handler. Dead-lettering a ladder record onto the shared DLQ hands it to
	// the DLQ consumer, which runs dispatcher.Handle -- so an incident.created
	// whose LADDER exhausted its retries would be dispatched a second time,
	// placing another immediate call for an incident the dispatcher had
	// already handled, while the ladder itself was never retried at all. One
	// duplicate call, and still no escalation.
	escalationDLQCfg := eventbus.Config{
		Broker:           eventBusCfg.Broker,
		ConnectionString: eventBusCfg.ConnectionString,
		Topic:            envOrDefault("INCIDENT_ESCALATION_DLQ_TOPIC", "escalation-events-dlq"),
	}
	escalationDLQProducer := eventbus.NewProducer(escalationDLQCfg)
	defer escalationDLQProducer.Close()

	// The two outage emails ride their own topic as well, for the same
	// reason: entity-service's outage notice drainer publishes them there
	// (OUTAGE_EVENT_HUB_TOPIC there), and its own DLQ keeps a stuck outage
	// email out of the case and change-request dead-letter topics.
	outageCfg := eventbus.Config{
		Broker:           eventBusCfg.Broker,
		ConnectionString: eventBusCfg.ConnectionString,
		Topic:            envOrDefault("OUTAGE_EVENT_HUB_TOPIC", "outage-events"),
	}
	outageDLQCfg := eventbus.Config{
		Broker:           eventBusCfg.Broker,
		ConnectionString: eventBusCfg.ConnectionString,
		Topic:            envOrDefault("OUTAGE_EVENT_HUB_DLQ_TOPIC", "outage-events-dlq"),
	}
	outageDLQProducer := eventbus.NewProducer(outageDLQCfg)
	defer outageDLQProducer.Close()

	// The onboarding events ride their own topic too, for the same reason
	// the change-request notices do: a separate consumer group isolates
	// processing, only a separate topic isolates volume. An invitation
	// backlog must never sit behind a flood of case events, and the
	// onboarding dead-letter queue is watched on its own rather than mixed
	// into the case one. entity-service publishes project_contact.invited
	// here (PROJECT_EVENT_HUB_TOPIC there); every other type stays where
	// it is.
	projectCfg := eventbus.Config{
		Broker:           eventBusCfg.Broker,
		ConnectionString: eventBusCfg.ConnectionString,
		Topic:            envOrDefault("PROJECT_EVENT_HUB_TOPIC", "project-events"),
	}
	projectDLQCfg := eventbus.Config{
		Broker:           eventBusCfg.Broker,
		ConnectionString: eventBusCfg.ConnectionString,
		Topic:            envOrDefault("PROJECT_EVENT_HUB_DLQ_TOPIC", "project-events-dlq"),
	}

	projectDLQProducer := eventbus.NewProducer(projectDLQCfg)
	defer projectDLQProducer.Close()

	consumerGroup := envOrDefault("EVENT_HUB_CONSUMER_GROUP", "csm-notification-service")
	dlqConsumerGroup := envOrDefault("EVENT_HUB_DLQ_CONSUMER_GROUP", "csm-notification-service-dlq")
	mainConsumerCount := envInt("MAIN_CONSUMER_COUNT", 1)
	dlqConsumerCount := envInt("DLQ_CONSUMER_COUNT", 1)
	crConsumerGroup := envOrDefault("CR_CONSUMER_GROUP", "csm-notification-service-cr")
	crDLQConsumerGroup := envOrDefault("CR_DLQ_CONSUMER_GROUP", "csm-notification-service-cr-dlq")
	crConsumerCount := envInt("CR_CONSUMER_COUNT", 1)
	crDLQConsumerCount := envInt("CR_DLQ_CONSUMER_COUNT", 1)
	outageConsumerGroup := envOrDefault("OUTAGE_CONSUMER_GROUP", "csm-notification-service-outage")
	outageDLQConsumerGroup := envOrDefault("OUTAGE_DLQ_CONSUMER_GROUP", "csm-notification-service-outage-dlq")
	outageConsumerCount := envInt("OUTAGE_CONSUMER_COUNT", 1)
	outageDLQConsumerCount := envInt("OUTAGE_DLQ_CONSUMER_COUNT", 1)
	projectConsumerGroup := envOrDefault("PROJECT_CONSUMER_GROUP", "csm-notification-service-project")
	projectDLQConsumerGroup := envOrDefault("PROJECT_DLQ_CONSUMER_GROUP", "csm-notification-service-project-dlq")
	projectConsumerCount := envInt("PROJECT_CONSUMER_COUNT", 1)
	projectDLQConsumerCount := envInt("PROJECT_DLQ_CONSUMER_COUNT", 1)

	// EMAIL_DEBUG_MODE redirects the four case.* types' actual email delivery
	// to EMAIL_DEBUG_RECIPIENTS instead of each event's real resolved
	// recipients — unset/anything but "true" means real sending to real
	// recipients. Unlike a killswitch, debug mode still sends a real email
	// (see dispatch.Dispatcher.emailDebugMode's doc comment) — it's meant
	// for exercising a dev/staging deployment end-to-end without risking a
	// real mailbox. Doesn't affect Google Chat/Twilio.
	emailDebugMode := os.Getenv("EMAIL_DEBUG_MODE") == "true"
	emailDebugRecipients := splitComma(os.Getenv("EMAIL_DEBUG_RECIPIENTS"))
	if emailDebugMode {
		slog.Warn("EMAIL_DEBUG_MODE=true; case.* emails will be redirected to EMAIL_DEBUG_RECIPIENTS", "recipientCount", len(emailDebugRecipients))
	}

	// Temporary killswitch for case.* email sending entirely — checked
	// before EMAIL_DEBUG_MODE above, so it silences email regardless of
	// debug mode. Matches this repo's own AUTH_TOKEN_VALIDATOR_ENABLED
	// disable-entirely convention (apps/csm-portal/backend), the same as
	// CALL_SENDING_ENABLED below. Meant for temporarily silencing email
	// while investigating a delivery issue without also having to stop
	// exercising the rest of the pipeline (link resolution, Chat, Twilio).
	emailSendingEnabled := envBool("EMAIL_SENDING_ENABLED", true)
	// A customer-audience notice puts the recipients in BCC and uses the from
	// address as the only To, so an unset EMAIL_FROM_ADDRESS submits [""] to
	// the email service rather than failing here. Required whenever sending is
	// on, which every real deployment already satisfies.
	if emailSendingEnabled && strings.TrimSpace(os.Getenv("EMAIL_FROM_ADDRESS")) == "" {
		slog.Error("EMAIL_FROM_ADDRESS is required when EMAIL_SENDING_ENABLED is not \"false\"")
		os.Exit(1)
	}
	if !emailSendingEnabled {
		slog.Warn("EMAIL_SENDING_ENABLED=false; case.* emails will be logged, not sent")
	}

	// Temporary killswitch, matching this repo's own AUTH_TOKEN_VALIDATOR_ENABLED
	// convention (apps/csm-portal/backend), for incident.created's Twilio
	// call specifically — doesn't affect the Google Chat alert. Unlike
	// EMAIL_DEBUG_MODE above, calls have no debug-recipient equivalent, so
	// this keeps the simpler disable-entirely (log-only) shape.
	callSendingEnabled := envBool("CALL_SENDING_ENABLED", true)
	if !callSendingEnabled {
		slog.Warn("CALL_SENDING_ENABLED=false; incident.created calls will be logged, not placed")
	}

	// SLA notification killswitch, same disable-entirely convention as
	// EMAIL_SENDING_ENABLED/CALL_SENDING_ENABLED above. When false, NO
	// SLA-related message is sent: the SLA breach Google Chat card and the
	// SLA breach emails (assignee, team or CRE head, Americas). The
	// sla.tier_reached event is still published and tier tracking still
	// advances. Non-SLA alerts are unaffected.
	slaEmailSendingEnabled := envBool("SLA_EMAIL_SENDING_ENABLED", true)
	if !slaEmailSendingEnabled {
		slog.Warn("SLA_EMAIL_SENDING_ENABLED=false; SLA breach Google Chat alerts (and SLA emails) are suppressed")
	}
	// Incident SLA alerts are a separate, default-off switch (the cutover
	// convention, not the killswitch one): they need every SRE and SME team's
	// team.chat_webhook_url and group_email set first, and until they are an
	// incident's alert would reach its assignee alone. Off, the engine
	// registers no incident clock and sends nothing for one; cases are
	// tracked and alerted exactly as before either way.
	incidentSLAAlertsEnabled := envBool("INCIDENT_SLA_ALERTS_ENABLED", false)
	if incidentSLAAlertsEnabled {
		slog.Info("INCIDENT_SLA_ALERTS_ENABLED=true; incident SLA clocks are tracked and alerted to the holding team's space and group email")
	} else {
		slog.Info("INCIDENT_SLA_ALERTS_ENABLED is not true; incident SLA clocks are not tracked (case SLA alerts are unaffected)")
	}

	// Fallback on-call number (incident.created's call only) for when a
	// publisher (e.g. entity-service) can't determine which on-call number
	// applies and omits it from the payload — see
	// dispatch.Dispatcher.defaultOnCallNumber.
	defaultOnCallNumber := os.Getenv("INCIDENT_DEFAULT_CALL_TO")

	// DEFAULT_CSM_EMAIL_CC is CC'd on every case.* email's CSM-portal-link
	// group only (never the customer-portal group, never during
	// EMAIL_DEBUG_MODE) — see dispatch.Dispatcher.defaultCSMEmailCC's own
	// doc comment.
	defaultCSMEmailCC := splitComma(os.Getenv("DEFAULT_CSM_EMAIL_CC"))

	// Reads the images a comment or description references, so an email can show
	// them (see internal/inlineimages). Entity-service holds the files and returns an
	// image only when it belongs to the record the email is about; an image it
	// cannot return only costs the picture, never the email.
	inlineImages := inlineimages.New(customerEntityClient)

	dispatcher := dispatch.NewDispatcher(emailClient, googleChatClient, twilioClient, linkResolver, emailSendingEnabled, emailDebugMode, emailDebugRecipients, callSendingEnabled, defaultOnCallNumber, defaultCSMEmailCC).
		WithOnboarding(loadOnboardingConfig(customerEntityClient, emailClient)).
		// Same customerEntityClient as every other optional entity-service
		// caller above — unconditional, since NewCustomerEntityClient never
		// fails to construct; an unconfigured/unreachable entity-service only
		// surfaces as a fetch failure at call time, which
		// handleCaseCreated/handleCommentAdded already fall back from (see
		// resolveFullCaseDescription/resolveFullCommentContent).
		WithFullContentFetcher(customerEntityClient).
		WithIncidentChatFanout(incidentChatFanout).
		WithIncidentRoutes(incidentRoutes).
		// ACP_REACTIVATION_CC is CC'd on the "Back to Open state" email
		// (project.reactivated), e.g. the customer lifecycle and billing lists;
		// checked by acpReactivationCC, which stops startup on a bad entry.
		// The email goes only to the internal domains (ACP_INTERNAL_EMAIL_DOMAINS,
		// default @wso2.com): it is an internal notice.
		WithACPReactivation(acpReactivationCC(), acpInternalEmailDomains())

	// ABT case alert rules (spec.md §2.1.9), loaded by their own loop below
	// (abtalerts.Loader). On by default: with no rule saved nothing matches.
	var abtAlertRules *abtalerts.Store
	if envBool("ABT_CASE_ALERTS_ENABLED", true) && os.Getenv("CUSTOMER_ENTITY_BASE_URL") != "" {
		abtAlertRules = &abtalerts.Store{}
		dispatcher = dispatcher.WithABTAlerts(abtAlertRules)
	} else {
		slog.Info("ABT case alerts are off: ABT_CASE_ALERTS_ENABLED=false or CUSTOMER_ENTITY_BASE_URL unset")
	}

	// Status page webhooks (outage.status_page_due on sre-events): posted here
	// the moment entity-service publishes them, reported back to
	// entity-service. CLOUD_STATUS_WEBHOOK_URLS / _SECRETS take exactly
	// csm-scheduled-tasks' values. Unset, each event is reported undelivered
	// and csm-scheduled-tasks posts it on its next tick, as before. A value
	// that does not parse stops startup: every event would otherwise fail.
	if raw := strings.TrimSpace(os.Getenv("CLOUD_STATUS_WEBHOOK_URLS")); raw != "" {
		var urls, secrets map[string]string
		if err := json.Unmarshal([]byte(raw), &urls); err != nil {
			slog.Error("CLOUD_STATUS_WEBHOOK_URLS is not a JSON object of cloud slug to base URL")
			os.Exit(1)
		}
		if err := json.Unmarshal([]byte(os.Getenv("CLOUD_STATUS_WEBHOOK_SECRETS")), &secrets); err != nil {
			slog.Error(`CLOUD_STATUS_WEBHOOK_SECRETS is not a JSON object, e.g. {"default":"Secret <token>"}`)
			os.Exit(1)
		}
		statusPage, err := statuspage.New(urls, secrets)
		if err != nil {
			slog.Error("invalid status page webhook configuration", "err", err)
			os.Exit(1)
		}
		dispatcher = dispatcher.WithStatusPage(statusPage, customerEntityClient)
		slog.Info("status page webhooks enabled", "clouds", len(urls))
	} else {
		dispatcher = dispatcher.WithStatusPage(nil, customerEntityClient)
	}
	// Snapshot status pages (cloud_status.snapshot on sre-events): the pages
	// that take a cloud's complete state instead of polling. Configured
	// apart from CLOUD_STATUS_WEBHOOK_URLS on purpose: the two kinds of page
	// share no event, no URL and no secret, so neither can affect the other.
	// Unset, snapshots are consumed and dropped. A value that does not parse
	// stops startup.
	if raw := strings.TrimSpace(os.Getenv("CLOUD_STATUS_SNAPSHOT_WEBHOOK_URLS")); raw != "" {
		var urls, secrets map[string]string
		if err := json.Unmarshal([]byte(raw), &urls); err != nil {
			slog.Error("CLOUD_STATUS_SNAPSHOT_WEBHOOK_URLS is not a JSON object of cloud slug to base URL")
			os.Exit(1)
		}
		if err := json.Unmarshal([]byte(os.Getenv("CLOUD_STATUS_SNAPSHOT_WEBHOOK_SECRETS")), &secrets); err != nil {
			slog.Error(`CLOUD_STATUS_SNAPSHOT_WEBHOOK_SECRETS is not a JSON object, e.g. {"default":"Secret <token>"}`)
			os.Exit(1)
		}
		snapshotPage, err := statuspage.New(urls, secrets)
		if err != nil {
			slog.Error("invalid snapshot status page webhook configuration", "err", err)
			os.Exit(1)
		}
		dispatcher = dispatcher.WithSnapshotStatusPage(snapshotPage)
		slog.Info("snapshot status page webhooks enabled", "clouds", len(urls))
	}
	dispatcher = dispatcher.WithInlineImages(inlineImages)
	// escalationClient is a *escalation.Client, not the escalationDetector
	// interface itself -- passing it through WithFrustrationDetection
	// unconditionally when nil would store a non-nil interface wrapping a
	// nil pointer (the same "nil pointer in an interface is non-nil" trap
	// entity-service's own health handler guards against), making
	// checkFrustration's own frustrationDetector != nil check always true
	// and then panicking on DetectEscalation. Only chain it in when a real
	// client was constructed.
	if escalationClient != nil {
		dispatcher = dispatcher.WithFrustrationDetection(escalationClient)
	}

	// The main consumer's OnExhausted: publish the exhausted record to the
	// dead-letter topic instead of just logging and dropping it. The DLQ's
	// own consumer (started below) gets onExhausted=nil — there is
	// deliberately no third tier past the DLQ; see handleAttempts' doc
	// comment in eventbus/consumer.go.
	toDeadLetter := func(ctx context.Context, record eventbus.Record, handleErr error) error {
		attrs := []any{"topic", record.Topic, "partition", record.Partition,
			"offset", record.Offset, "dlqTopic", dlqCfg.Topic}
		slog.WarnContext(ctx, "eventbus: handler exhausted retries, publishing to dead-letter topic",
			append(attrs, deadLetterErrAttrs(handleErr)...)...)
		return dlqProducer.Publish(ctx, record.Key, record.Value)
	}

	// The change-request consumer dead-letters to its own topic, so a stuck
	// change-request record cannot fill the case DLQ (and the reverse).
	crToDeadLetter := func(ctx context.Context, record eventbus.Record, handleErr error) error {
		attrs := []any{"topic", record.Topic, "partition", record.Partition,
			"offset", record.Offset, "dlqTopic", crDLQCfg.Topic}
		slog.WarnContext(ctx, "eventbus: handler exhausted retries, publishing to dead-letter topic",
			append(attrs, deadLetterErrAttrs(handleErr)...)...)
		return crDLQProducer.Publish(ctx, record.Key, record.Value)
	}

	// The escalation ladder's own, for the reason escalationDLQCfg gives: a
	// record retried by the wrong handler is a duplicate call.
	escalationToDeadLetter := func(ctx context.Context, record eventbus.Record, handleErr error) error {
		attrs := []any{"topic", record.Topic, "partition", record.Partition,
			"offset", record.Offset, "dlqTopic", escalationDLQCfg.Topic}
		slog.WarnContext(ctx, "eventbus: escalation handler exhausted retries, publishing to its own dead-letter topic",
			append(attrs, deadLetterErrAttrs(handleErr)...)...)
		return escalationDLQProducer.Publish(ctx, record.Key, record.Value)
	}

	// And for the outage consumer.
	outageToDeadLetter := func(ctx context.Context, record eventbus.Record, handleErr error) error {
		attrs := []any{"topic", record.Topic, "partition", record.Partition,
			"offset", record.Offset, "dlqTopic", outageDLQCfg.Topic}
		slog.WarnContext(ctx, "eventbus: handler exhausted retries, publishing to dead-letter topic",
			append(attrs, deadLetterErrAttrs(handleErr)...)...)
		return outageDLQProducer.Publish(ctx, record.Key, record.Value)
	}

	// Same again for the onboarding consumer: a stuck invitation cannot
	// fill the case or change-request DLQ, and the reverse.
	projectToDeadLetter := func(ctx context.Context, record eventbus.Record, handleErr error) error {
		attrs := []any{"topic", record.Topic, "partition", record.Partition,
			"offset", record.Offset, "dlqTopic", projectDLQCfg.Topic}
		slog.WarnContext(ctx, "eventbus: handler exhausted retries, publishing to dead-letter topic",
			append(attrs, deadLetterErrAttrs(handleErr)...)...)
		return projectDLQProducer.Publish(ctx, record.Key, record.Value)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})

	addr := ":" + mustPort("PORT", "8080")

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		slog.Error("failed to bind", "addr", addr, "err", err)
		os.Exit(1)
	}
	slog.Info("CSM Notification Service started", "addr", addr)

	// No Auth layer in this middleware chain — inbound requests are trusted at the
	// Choreo API Manager gateway (subscription + M2M app auth), not validated again
	// in this service. The only route left is /health — Choreo's own liveness
	// probe — since this service has no other inbound HTTP surface anymore.
	srv := &http.Server{
		Handler: middleware.SecurityHeaders(
			middleware.CorrelationID(
				middleware.Logger(mux),
			),
		),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		if err := srv.Serve(ln); err != nil && err != http.ErrServerClosed {
			slog.Error("server exited", "err", err)
			os.Exit(1)
		}
	}()

	// The SLA breach-alerting engine is optional per deployment, gated on
	// REDIS_ADDR or REDIS_URL being set — unset means this engine never
	// starts, matching the "unset means don't run" convention used
	// elsewhere in this repo's own services for an optional capability
	// (e.g. apps/csm-portal/backend's EVENT_HUB_BROKER gate). It is not a
	// Kafka consumer of its own either — see internal/slaengine's own
	// CLAUDE.md section ("SLA breach alerting") for the full design:
	// RegisterClocks/ApplyStateEffects/CompleteResponseClock are called
	// directly from three of dispatcher's own handlers, on the existing
	// main consumer; only the tick itself runs on its own ticker, scanning
	// a Redis wake-index this engine computes and schedules entirely on
	// its own, not a poll of entity-service.
	//
	// This whole block — Redis connection included — runs here, BEFORE any
	// consumer starts below, specifically so dispatcher.WithSLAEngine has
	// already set Dispatcher.slaEngine before the first case.created can
	// ever reach handleCaseCreated. A consumer started first and wired
	// second would let an early, unlucky delivery see a nil slaEngine,
	// skip RegisterClocks, and still have its offset committed — silently
	// losing that one case's SLA tracking forever, since there is no
	// backfill (see RegisterClocks' own doc comment).
	//
	// REDIS_URL (a rediss://:<password>@<host>:<port> connection string,
	// parsed via redis.ParseURL) is how a managed Redis with TLS — Azure
	// Managed Redis, Azure Cache for Redis — gets configured: the "rediss"
	// scheme makes go-redis dial with TLS automatically, which a plain
	// REDIS_ADDR/REDIS_PASSWORD pair has no way to request. REDIS_ADDR/
	// REDIS_PASSWORD remain for a local, non-TLS Redis and take effect only
	// when REDIS_URL is unset.
	//
	// redisClient below is always a plain redis.NewClient, which only
	// supports a non-clustered Redis (a single logical endpoint, whether
	// that's a real standalone instance or Azure Managed Redis/Azure Cache
	// for Redis under a non-clustered or "Enterprise" clustering policy,
	// where Azure's own proxy hides the sharding). It does NOT support
	// "OSS Cluster" policy — that needs a cluster-aware redis.NewClusterClient
	// to follow MOVED/ASK redirects, which nothing here constructs. Confirm
	// the target Redis resource's clustering policy is Enterprise/
	// non-clustered before pointing REDIS_URL at it; OSS Cluster policy will
	// fail unpredictably (slaengine.Store's key operations landing on the
	// wrong shard) rather than at this construction site.
	var redisClient *redis.Client
	var slaProducer *eventbus.Producer
	var escalationConsumers []*eventbus.Consumer
	// slaDurations is the SLA duration policy fetched below, kept for the
	// Case Alerts rung email's "response SLA remaining time"; nil when the
	// fetch failed (the email then uses the published defaults).
	var slaDurations map[string]map[string]time.Duration
	// slaEngine is constructed below (only when Redis is configured) and read
	// again further down to refresh its team-group-email lookup table on the
	// same ticker as the Chat team-webhook one -- hoisted to this scope
	// (rather than a block-local :=) so it's reachable from there; nil when
	// Redis isn't configured, same as slaProducer above.
	var slaEngine *slaengine.Engine
	// slaCREHeadsEntity backs the SLA breach email's CRE head fallback; kept
	// at this scope so the escalation block below can hand the engine the
	// configured heads.cre once that configuration has loaded.
	var slaCREHeadsEntity *paging.EntityClient
	redisURL := os.Getenv("REDIS_URL")
	redisAddr := os.Getenv("REDIS_ADDR")
	if redisURL != "" || redisAddr != "" {
		var redisOpts *redis.Options
		if redisURL != "" {
			var err error
			redisOpts, err = redis.ParseURL(redisURL)
			if err != nil {
				// Deliberately not logging err itself: a malformed URL (e.g.
				// a stray unescaped '%' in the password) makes Go's
				// net/url.Parse embed the raw input string — password
				// included — in its own error message, which would
				// otherwise land straight in this log line.
				slog.Error("invalid REDIS_URL: failed to parse connection string")
				os.Exit(1)
			}
		} else {
			redisOpts = &redis.Options{Addr: redisAddr, Password: os.Getenv("REDIS_PASSWORD")}
		}
		redisClient = redis.NewClient(redisOpts)
		// The "Back to Open state" email's duplicate guard: a notice already
		// sent is not sent again when its event is redelivered.
		dispatcher.WithACPReactivationLedger(dispatch.NewRedisReactivationLedger(redisClient))

		// slaengine.EntityClient talks to the exact same entity-service as
		// customerEntityClient above — not a different backend — so it
		// reuses that same CUSTOMER_ENTITY_BASE_URL/CUSTOMER_ENTITY_SCOPES
		// pair (and the same shared OAuth2 app) rather than a redundant
		// SLA-specific one. It's still a separate client/type from
		// customerEntityClient, since internal/entity.CustomerEntityClient
		// deliberately implements only POST /users/search (see its own doc
		// comment) — not because the two point at different servers.
		//
		// Unlike customerEntityClient's own construction above (which reads
		// the OAuth2 triple with plain os.Getenv, since that feature only
		// warns-and-degrades on a missing config), mustEnv is used for all
		// four values here: once REDIS_ADDR opts into this engine, every one
		// of them is required for it to do anything at all — a missing
		// credential would otherwise silently fail the one startup call this
		// client makes.
		slaEntityClient := slaengine.NewEntityClient(slaengine.EntityConfig{
			BaseURL:      mustEnv("CUSTOMER_ENTITY_BASE_URL"),
			TokenURL:     mustEnv("OAUTH2_TOKEN_URL"),
			ClientID:     mustEnv("OAUTH2_CLIENT_ID"),
			ClientSecret: mustEnv("OAUTH2_CLIENT_SECRET"),
			Scopes:       splitComma(os.Getenv("CUSTOMER_ENTITY_SCOPES")),
		})

		// Reuses eventBusCfg's topic (the same one dispatcher's main consumer
		// reads) rather than a dedicated one — no new Azure Event Hub topic
		// needs provisioning for this feature; splitting sla.tier_reached
		// onto its own topic is a later call once a real consumer of it
		// exists.
		slaProducer = eventbus.NewProducer(eventBusCfg)

		// GET /sla-duration-policy is fetched exactly once, here, at
		// startup — not refreshed again for the life of this process. This
		// feed is no longer used by slaengine.Engine itself (which now
		// resolves each clock's real duration live, per clock, from
		// entity-service's own GetClockState/GetActiveCSMSLAClocks — see
		// RegisterClocks'/reconcileClock's own doc comments). It is kept
		// here purely because internal/paging's own rung-email feature
		// (RungEmailSending.SLADurations, below) still wants a severity ->
		// clock-type duration map for its "response SLA remaining time"
		// display — a separate, pre-existing feature this change does not
		// touch, and a real, live consumer entity-service's own endpoint
		// still serves (now computed from the real sla_policy table instead
		// of the static one it used to read — see that repo's own
		// CLAUDE.md). A failure here is logged and otherwise ignored; that
		// feature's own documented fallback ("nil; the email then uses the
		// published defaults") already handles it gracefully. The 30s
		// timeout bounds how long this can delay event consumption below by
		// at most that much.
		slaStartupCtx, slaStartupCancel := context.WithTimeout(ctx, 30*time.Second)
		durations, err := slaEntityClient.GetDurationPolicy(slaStartupCtx)
		slaStartupCancel()
		if err != nil {
			slog.Warn("slaengine: failed to fetch sla duration policy at startup, the case-paging rung email falls back to published defaults", "err", err)
		} else {
			slaDurations = durations
		}

		// The SLA breach-alerting engine itself is constructed unconditionally
		// now (no longer gated on the duration-policy fetch above succeeding):
		// it needs no startup data of its own any more, only the live
		// entity-service client it already has, wired to RegisterClocks/
		// reconcileClock. A failure of the (unrelated) rung-email duration
		// fetch above must not also disable SLA breach tracking.
		slaEngine = slaengine.NewEngine(slaengine.NewStore(redisClient), slaProducer, googleChatClient, linkResolver, slaEntityClient, slaEmailSendingEnabled, emailClient, emailDebugMode, emailDebugRecipients).
			WithIncidentSLAAlerts(incidentSLAAlertsEnabled)
		if incidentSLAAlertsEnabled {
			slaEngine = slaEngine.
				// An incident's SLA alert reaches its SRE team(s), resolved by the
				// SRE ladder's group mapping, as a case's reaches its CRE team.
				WithIncidentSLATeams(incidentRoutes.SRETeams).
				// The ticker below starts before the Alert Settings mapping is
				// applied (applyIncidentRoutes, further down); incident tiers wait
				// for it. Released by IncidentRoutingReady once that setup ends.
				// With the switch off no incident tier is ever sent, so there is
				// nothing to hold.
				HoldIncidentTiersUntilRoutingReady()
		}
		// A case with no CRE team inbox (no ABT) sends its at-risk/breach
		// email to the CRE head instead. Until the escalation configuration
		// below loads (after the ticker starts), the head is looked up by the
		// cre_head role in the leadership team; then heads.cre, when set,
		// takes over -- the same order the CRE ladder's own head rung uses.
		slaCREHeadsEntity = paging.NewEntityClient(paging.EntityConfig{
			BaseURL:      mustEnv("CUSTOMER_ENTITY_BASE_URL"),
			TokenURL:     mustEnv("OAUTH2_TOKEN_URL"),
			ClientID:     mustEnv("OAUTH2_CLIENT_ID"),
			ClientSecret: mustEnv("OAUTH2_CLIENT_SECRET"),
			Scopes:       splitComma(os.Getenv("CUSTOMER_ENTITY_SCOPES")),
		})
		slaEngine.SetCREHeads(paging.NewCREHeads(paging.LadderConfig{}, slaCREHeadsEntity))
		if abtAlertRules != nil {
			slaEngine.WithABTAlerts(abtAlertRules, googleChatClient)
		}
		dispatcher = dispatcher.WithSLAEngine(slaEngine)

		// Durable record-level dedup, see dispatch.Dispatcher.redisDedup's
		// own doc comment: closes the restart/rebalance redelivery gap the
		// in-memory done map alone can't. Shares this same redisClient with
		// slaengine.NewStore above -- no second Redis connection, no new
		// env var, same optional-per-deployment posture (nil without
		// REDIS_ADDR/REDIS_URL, exactly as before this feature existed).
		dispatcher = dispatcher.WithDurableDedup(redisClient)

		// One-shot reconciliation: rebuilds every currently-open clock's
		// Redis state from entity-service's own durable record (see
		// Engine.Reconcile's own doc comment) — the recovery path Redis
		// itself has none of. Must run here, before RunTicker starts and
		// before any consumer does (same ordering reasoning this whole
		// block's own leading comment already gives for WithSLAEngine):
		// a tick that runs before reconciliation finishes could find an
		// empty wake-index and correctly conclude there's nothing due
		// yet, but a case.created delivered before reconciliation
		// finishes is harmless either way (RegisterClocks/SetClock are
		// idempotent against whatever reconciliation later writes for
		// the same clock). Logged, not fatal: a failure here means this
		// run starts with whatever Redis already had (empty, if it was
		// genuinely just wiped) rather than refusing to serve
		// notifications at all over a recovery step failing.
		reconcileCtx, reconcileCancel := context.WithTimeout(ctx, 60*time.Second)
		if err := slaEngine.Reconcile(reconcileCtx, slaEntityClient); err != nil {
			slog.Error("slaengine: reconciliation failed, starting with whatever redis already has", "err", err)
		}
		reconcileCancel()

		// SLA_TICK_INTERVAL defaults far above the old wake-index
		// design's original 15s: this engine now schedules a wake entry
		// per tier at registration time (RegisterClocks), so a tick only
		// needs to notice whichever ones have since become due, not
		// recompute anything — 5 minutes balances alert latency against
		// a near-zero load on Redis either way.
		tickInterval := envDuration("SLA_TICK_INTERVAL", 5*time.Minute)
		go slaEngine.RunTicker(ctx, tickInterval)

		// ABT spaces' custom SLA levels: a separate check on the same interval
		// that reads the engine's clocks without changing the engine; idle
		// until a space saves a custom level. ABT_SLA_CUSTOM_LEVELS_ENABLED=false
		// turns it off alone; ABT_CASE_ALERTS_ENABLED=false and
		// SLA_EMAIL_SENDING_ENABLED=false turn it off with the rest.
		if abtAlertRules != nil && envBool("ABT_SLA_CUSTOM_LEVELS_ENABLED", true) {
			maxLookups := envInt("ABT_SLA_CUSTOM_LEVELS_MAX_LOOKUPS", slaengine.DefaultABTLevelMaxLookups)
			abtLevels := slaengine.NewABTLevelChecker(
				slaengine.NewStore(redisClient), slaEntityClient, abtAlertRules, googleChatClient,
				linkResolver, slaEmailSendingEnabled, tickInterval, maxLookups,
			)
			go abtLevels.Run(ctx)
		} else if abtAlertRules != nil {
			slog.Info("ABT custom SLA levels are off: ABT_SLA_CUSTOM_LEVELS_ENABLED=false")
		}
	}

	// Team-sourced Chat spaces: entity-service's "team" table
	// (team.chat_webhook_url, migration 0240) is now the source of truth for
	// a team's own Chat space, replacing hand-listing it in GOOGLE_CHAT_SPACES.
	// Unlike the SLA duration policy fetch above (fetched once, since that
	// data essentially never changes), this is refreshed on a ticker: an
	// operator can add or change a team's webhook URL in the database at any
	// time, and this service should pick it up without a restart. Gated on
	// CUSTOMER_ENTITY_BASE_URL like every other optional entity-service
	// feature — without it, a team simply has no Chat space unless one is
	// still listed in GOOGLE_CHAT_SPACES.
	if os.Getenv("CUSTOMER_ENTITY_BASE_URL") == "" && slaEngine != nil {
		// No entity-service: no team SLA space or group email can ever load,
		// so don't hold incident tiers for them.
		slaEngine.IncidentTeamLookupsLoaded()
	}
	if os.Getenv("CUSTOMER_ENTITY_BASE_URL") != "" {
		// Releases the incident SLA tier hold once both team lookups an
		// incident alert needs have loaded; never releases with no engine.
		incidentLookups := newIncidentTeamLookups(func() {
			if slaEngine != nil {
				slaEngine.IncidentTeamLookupsLoaded()
			}
		})
		refreshTeamAudienceSpaces := func(ctx context.Context) error {
			webhookCtx, cancelWebhooks := context.WithTimeout(ctx, 30*time.Second)
			webhooks, webhooksErr := customerEntityClient.GetTeamChatWebhooks(webhookCtx)
			cancelWebhooks()
			if webhooksErr != nil {
				// Logged, not fatal: this client keeps whatever it already
				// had (nil on the very first failed fetch, same as a team
				// simply having no configured space yet) rather than
				// crash-looping the whole service over a reachability blip.
				slog.Error("notifications: failed to refresh team chat webhooks from entity-service; keeping the previous set", "err", webhooksErr)
			} else {
				googleChatClient.SetTeamAudienceSpaces(webhooks)
			}

			// Piggybacks on this same ticker (rather than a second one) to
			// also refresh slaEngine's team.key -> group_email lookup table
			// (see Engine.SetTeamGroupEmails's own doc comment) -- a genuinely
			// independent fetch, on its own context (not shared with the
			// webhook one above, so a slow webhook call can't starve this
			// one's own budget) and always attempted regardless of whether
			// the webhook fetch above succeeded (a CodeRabbit-caught gap: an
			// early return on a webhook failure used to skip this fetch
			// entirely, silently going stale until the next scheduled tick).
			// Only when Redis (and so the SLA engine) is configured at all.
			if slaEngine != nil {
				emailCtx, cancelEmails := context.WithTimeout(ctx, 30*time.Second)
				groupEmails, emailsErr := customerEntityClient.GetTeamGroupEmails(emailCtx)
				cancelEmails()
				if emailsErr != nil {
					slog.Error("slaengine: failed to refresh team group emails from entity-service; keeping the previous set", "err", emailsErr)
				} else {
					slaEngine.SetTeamGroupEmails(groupEmails)
					incidentLookups.groupEmailsLoaded()
				}
			}

			// team.chat_webhook_url keyed by team key, in its own fetch so
			// the name-keyed spaces above are untouched by it. Two readers:
			// the Americas audience's space (the team keyed
			// chataudience.AmericasTeamKey, so a rename of that team cannot
			// break it), and, with incident SLA alerts on, the SRE teams'
			// incident SLA spaces (an incident's assignment group resolves
			// to a key). A failure keeps the previous set of both.
			slaSpacesCtx, cancelSLASpaces := context.WithTimeout(ctx, 30*time.Second)
			byKey, byKeyErr := customerEntityClient.GetTeamChatWebhooksByKey(slaSpacesCtx)
			cancelSLASpaces()
			if byKeyErr != nil {
				slog.Error("notifications: failed to refresh team chat webhooks by key from entity-service (Americas space, SRE incident SLA spaces); keeping the previous set", "err", byKeyErr)
			} else {
				googleChatClient.SetAmericasTeamSpace(byKey[chataudience.AmericasTeamKey])
				if slaEngine != nil && incidentSLAAlertsEnabled {
					googleChatClient.SetIncidentSLATeamSpaces(byKey)
					incidentLookups.slaSpacesLoaded()
				}
			}

			// The startup retry loop below gates on the two Chat-space
			// fetches (by name, and by key for the Americas space): either
			// failing leaves some team-routed card with no space, which is
			// dropped and never retried. A group-email hiccup is logged above
			// and simply retried on the next ordinary ticker interval, same
			// as any other refresh here.
			return errors.Join(webhooksErr, byKeyErr)
		}
		// Retry the initial fetch, with backoff, before consumers start --
		// not just one attempt. googlechat.go's own sendCardToAudience
		// acknowledges (never retries) a record whose audience resolves to
		// "no space configured", since that's indistinguishable from a team
		// genuinely having no Chat space. Without this, a single transient
		// entity-service failure at the moment this process starts would
		// leave every team-routed alert (SLA breach, frustration detection,
		// sr.* customer comments) looking exactly like "team has no space"
		// until the next scheduled refresh (default 5m) -- silently dropped,
		// never retried, since this was never a Kafka-level failure for
		// eventbus.Consumer to see. Bounded, not indefinite: team-routed
		// Chat is a best-effort enhancement over the static audiences (see
		// GoogleChatClient's own doc comment), not core delivery, so a
		// persistently-unreachable entity-service must not block this
		// service from starting at all.
		const (
			maxInitialTeamWebhookFetchAttempts = 5
			maxInitialTeamWebhookFetchBackoff  = 30 * time.Second
		)
		initialTeamWebhookFetchBackoff := 5 * time.Second
		for attempt := 1; attempt <= maxInitialTeamWebhookFetchAttempts; attempt++ {
			if err := refreshTeamAudienceSpaces(ctx); err == nil {
				break
			}
			if attempt == maxInitialTeamWebhookFetchAttempts {
				slog.Error("notifications: giving up retrying the initial team chat webhook fetch; team-routed Chat alerts will use only the static audiences until the next scheduled refresh", "attempts", attempt)
				break
			}
			select {
			case <-ctx.Done():
			case <-time.After(initialTeamWebhookFetchBackoff):
			}
			if ctx.Err() != nil {
				break
			}
			initialTeamWebhookFetchBackoff *= 2
			if initialTeamWebhookFetchBackoff > maxInitialTeamWebhookFetchBackoff {
				initialTeamWebhookFetchBackoff = maxInitialTeamWebhookFetchBackoff
			}
		}
		teamChatSpacesInterval := envDuration("TEAM_CHAT_SPACES_REFRESH_INTERVAL", 5*time.Minute)
		go func() {
			ticker := time.NewTicker(teamChatSpacesInterval)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					// Error already logged inside refreshTeamAudienceSpaces;
					// the ticker just keeps retrying on its own schedule.
					_ = refreshTeamAudienceSpaces(ctx)
				}
			}
		}()

		// ABT case alert rules: their own loop, started after the startup
		// fetch above and off the team-space ticker, so a slow or hung
		// entity-service delays neither consumer startup nor the team-space
		// refresh. Same interval (TEAM_CHAT_SPACES_REFRESH_INTERVAL, which
		// the abt-e2e compose override shortens); each read is bounded by
		// abtalerts.LoadTimeout, and the first is retried a few times.
		if abtAlertRules != nil {
			abtLoader := &abtalerts.Loader{
				Store:     abtAlertRules,
				Fetch:     customerEntityClient.GetABTAlertRules,
				SetSpaces: googleChatClient.SetABTAlertSpaces,
			}
			go abtLoader.Run(ctx, teamChatSpacesInterval)
		}
	}

	// Paging-number test calls (paging.test_call_requested, on this main
	// topic). Wired before the main consumer starts, like WithSLAEngine. Needs
	// Redis (one test call per person at a time) and entity-service (where
	// the result is written); without them the event is acknowledged and
	// logged.
	if redisClient != nil && os.Getenv("CUSTOMER_ENTITY_BASE_URL") != "" {
		testCallCfg, err := loadTestCallConfig()
		if err != nil {
			// The file decides what gets dialled; a broken one dials nothing.
			slog.Error("invalid escalation configuration; paging test calls are reported failed", "err", err)
			off := false
			testCallCfg.Enabled = &off
		}
		tester := paging.NewTestCaller(ctx, twilioClient, paging.NewEntityClient(paging.EntityConfig{
			BaseURL:      os.Getenv("CUSTOMER_ENTITY_BASE_URL"),
			TokenURL:     os.Getenv("OAUTH2_TOKEN_URL"),
			ClientID:     os.Getenv("OAUTH2_CLIENT_ID"),
			ClientSecret: os.Getenv("OAUTH2_CLIENT_SECRET"),
			Scopes:       splitComma(os.Getenv("CUSTOMER_ENTITY_SCOPES")),
		}), paging.NewStore(redisClient), testCallCfg, callSendingEnabled)
		dispatcher = dispatcher.WithPagingTestCalls(tester)
		slog.Info("paging test calls are enabled", "enabled", testCallCfg.On(),
			"allowListed", len(testCallCfg.AllowedNumbers) > 0, "sending", callSendingEnabled)
	} else {
		slog.Warn("paging test calls need Redis and CUSTOMER_ENTITY_BASE_URL; paging.test_call_requested will be ignored")
	}

	// Alert-email phone escalation (mail.alert.received, published by
	// csm-mail-paging-service). Off unless MAIL_ESCALATION_CONFIG names the
	// ladder file and Redis and entity-service are configured; without any of
	// them the event is acknowledged and ignored. Its own engine and Redis keys, nothing shared
	// with internal/paging but the Twilio client.
	var mailPaging *mailpaging.Engine
	if path := os.Getenv("MAIL_ESCALATION_CONFIG"); path != "" {
		switch mailCfg, err := mailpaging.Load(path); {
		case err != nil:
			slog.Error("invalid MAIL_ESCALATION_CONFIG; mail alert paging is off", "err", err)
		case redisClient == nil:
			slog.Error("MAIL_ESCALATION_CONFIG needs Redis (REDIS_URL or REDIS_ADDR); mail alert paging is off")
		case os.Getenv("CUSTOMER_ENTITY_BASE_URL") == "":
			slog.Error("MAIL_ESCALATION_CONFIG needs CUSTOMER_ENTITY_BASE_URL (phone numbers are looked up there); mail alert paging is off")
		default:
			// The same entity-service lookup the incident ladders use for a
			// person's number: their profile number, else the paging-only one.
			phones := paging.NewEntityClient(paging.EntityConfig{
				BaseURL:      os.Getenv("CUSTOMER_ENTITY_BASE_URL"),
				TokenURL:     os.Getenv("OAUTH2_TOKEN_URL"),
				ClientID:     os.Getenv("OAUTH2_CLIENT_ID"),
				ClientSecret: os.Getenv("OAUTH2_CLIENT_SECRET"),
				Scopes:       splitComma(os.Getenv("CUSTOMER_ENTITY_SCOPES")),
			})
			mailPaging = mailpaging.NewEngine(mailCfg, mailpaging.NewRedisStore(redisClient), phones, twilioClient, callSendingEnabled)
			dispatcher = dispatcher.WithMailAlertPaging(mailPaging).WithMailRuleStops(mailPaging)
			go mailPaging.RunTicker(ctx, envDuration("MAIL_ESCALATION_TICK_INTERVAL", 5*time.Second))
			slog.Info("mail alert paging is enabled", "rules", len(mailCfg.Rules), "sending", callSendingEnabled)
		}
	}

	// SME calls for a P0 Git issue opened from a case (case.github_issue_opened,
	// sre-events): rules from flows/sme.flow.yaml, teams, leads and saved
	// settings from entity-service's Alert Settings SME tab. Needs Redis and
	// CUSTOMER_ENTITY_BASE_URL; otherwise the event is logged and acknowledged.
	// The stop check reads entity-service. Wired before the consumers start,
	// like mail paging.
	if redisClient != nil && os.Getenv("CUSTOMER_ENTITY_BASE_URL") != "" {
		if flow, err := flows.LoadCaseGitIssues(); err != nil {
			slog.Error("invalid flows/sme.flow.yaml; SME calls for case Git issues are off", "err", err)
		} else {
			smeEntity := paging.NewEntityClient(paging.EntityConfig{
				BaseURL:        os.Getenv("CUSTOMER_ENTITY_BASE_URL"),
				TokenURL:       os.Getenv("OAUTH2_TOKEN_URL"),
				ClientID:       os.Getenv("OAUTH2_CLIENT_ID"),
				ClientSecret:   os.Getenv("OAUTH2_CLIENT_SECRET"),
				Scopes:         splitComma(os.Getenv("CUSTOMER_ENTITY_SCOPES")),
				NoteActorEmail: os.Getenv("INCIDENT_ESCALATION_NOTE_ACTOR"),
			})
			// The stop check: entity-service, which keeps what GitHub's
			// webhooks said about the issue (each SME repository's webhook
			// sends Issues; the organization webhook sends Projects v2
			// items). No GitHub token is read any more.
			if os.Getenv("SME_GIT_ISSUE_GITHUB_TOKEN") != "" {
				slog.Warn("SME_GIT_ISSUE_GITHUB_TOKEN is no longer read; the SME stop check reads entity-service")
			}
			checker := smegitissue.NewEntityIssueChecker(smeEntity)
			// Channel "both" posts a Chat card per round to the SME team's own
			// space (its team.chat_webhook_url, refreshed with the other team
			// spaces); the case check stops the calls on a closed or solved case.
			gitIssuePager := smegitissue.New(redisClient, smeEntity, twilioClient, checker, flow, callSendingEnabled).
				WithChat(googleChatClient, linkResolver.CSMLink).
				WithCaseState(smeEntity).
				WithStopLink(func(id string) string {
					return paging.PortalLinks{CSMBaseURL: csmPortalBaseURL}.StopLink(events.StopTargetGitIssue, id)
				})
			dispatcher = dispatcher.WithCaseGitIssuePager(gitIssuePager).WithGitIssueStops(gitIssuePager)
			go gitIssuePager.RunTicker(ctx, smegitissue.TickInterval)
			slog.Info("SME calls for case Git issues are wired (the Alert Settings SME tab switches them on)",
				"sending", callSendingEnabled)
		}
	} else {
		slog.Warn("SME calls for case Git issues need Redis and CUSTOMER_ENTITY_BASE_URL; case.github_issue_opened will be ignored")
	}

	// incident.special_ops_alert (sre-events) pages the SME through the SRE
	// engine, which is built further down, after the consumers start; until
	// it is settled below, such an alert waits rather than being dropped.
	dispatcher = dispatcher.DeferSpecialOpsPage()
	// smePager is the SRE engine when it runs with sme.enabled; settled into
	// the dispatcher once the escalation block below is done.
	var smePager *paging.Engine

	mainConsumers := startConsumers(ctx, "main", eventBusCfg, consumerGroup, mainConsumerCount, dispatcher.Handle, toDeadLetter)
	dlqConsumers := startConsumers(ctx, "dlq", dlqCfg, dlqConsumerGroup, dlqConsumerCount, dispatcher.Handle, nil)
	// Same dispatcher as the case consumers: it already routes on the
	// envelope's Type, and these two only ever receive change_request.* since
	// that is all their topic carries.
	//
	// sre-events: ONE topic for the operations notifications (change-request
	// notices and outage emails today), routed by event type like every
	// topic here. Off unless SRE_EVENT_HUB_TOPIC is set, so a deployment
	// that does not set it runs exactly the consumers it did before. When set,
	// see planSREConsumers for which consumers it replaces and which group it
	// reads with.
	plan := planSREConsumers(os.Getenv("SRE_EVENT_HUB_TOPIC"), os.Getenv("SRE_CONSUMER_GROUP"),
		os.Getenv("SRE_EVENT_HUB_DLQ_TOPIC"), os.Getenv("SRE_DLQ_CONSUMER_GROUP"),
		consumerTarget{crCfg.Topic, crConsumerGroup}, consumerTarget{crDLQCfg.Topic, crDLQConsumerGroup},
		consumerTarget{outageCfg.Topic, outageConsumerGroup}, consumerTarget{outageDLQCfg.Topic, outageDLQConsumerGroup})
	if err := validateSREPlan(plan, eventBusCfg.Topic, projectCfg.Topic); err != nil {
		slog.Error("invalid sre-events configuration", "err", err)
		os.Exit(1)
	}
	var crConsumers, crDLQConsumers, outageConsumers, outageDLQConsumers, sreConsumers, sreDLQConsumers []*eventbus.Consumer
	if plan.StartCR {
		crConsumers = startConsumers(ctx, "cr", crCfg, crConsumerGroup, crConsumerCount, dispatcher.Handle, crToDeadLetter)
	}
	if plan.StartCRDLQ {
		crDLQConsumers = startConsumers(ctx, "cr-dlq", crDLQCfg, crDLQConsumerGroup, crDLQConsumerCount, dispatcher.Handle, nil)
	}
	if plan.StartOutage {
		outageConsumers = startConsumers(ctx, "outage", outageCfg, outageConsumerGroup, outageConsumerCount, dispatcher.Handle, outageToDeadLetter)
	}
	if plan.StartOutageDLQ {
		outageDLQConsumers = startConsumers(ctx, "outage-dlq", outageDLQCfg, outageDLQConsumerGroup, outageDLQConsumerCount, dispatcher.Handle, nil)
	}
	if plan.Enabled {
		sreCfg := eventbus.Config{Broker: eventBusCfg.Broker, ConnectionString: eventBusCfg.ConnectionString, Topic: plan.SRE.Topic}
		sreDLQCfg := eventbus.Config{Broker: eventBusCfg.Broker, ConnectionString: eventBusCfg.ConnectionString, Topic: plan.SREDLQ.Topic}
		sreDLQProducer := eventbus.NewProducer(sreDLQCfg)
		defer sreDLQProducer.Close()
		sreToDeadLetter := func(ctx context.Context, record eventbus.Record, handleErr error) error {
			attrs := []any{"topic", record.Topic, "partition", record.Partition,
				"offset", record.Offset, "dlqTopic", sreDLQCfg.Topic}
			slog.WarnContext(ctx, "eventbus: handler exhausted retries, publishing to dead-letter topic",
				append(attrs, deadLetterErrAttrs(handleErr)...)...)
			return sreDLQProducer.Publish(ctx, record.Key, record.Value)
		}
		// HandleShared, not Handle: an event type this service does not
		// handle is someone else's on a shared topic, not a broken record.
		sreConsumers = startConsumers(ctx, "sre", sreCfg, plan.SRE.Group,
			envInt("SRE_CONSUMER_COUNT", 1), dispatcher.HandleShared, sreToDeadLetter)
		sreDLQConsumers = startConsumers(ctx, "sre-dlq", sreDLQCfg, plan.SREDLQ.Group,
			envInt("SRE_DLQ_CONSUMER_COUNT", 1), dispatcher.HandleShared, nil)
		slog.Info("sre-events consumer enabled", "topic", plan.SRE.Topic, "group", plan.SRE.Group,
			"dlqTopic", plan.SREDLQ.Topic, "dlqGroup", plan.SREDLQ.Group,
			"replacesCRConsumer", !plan.StartCR, "replacesOutageConsumer", !plan.StartOutage)
	}
	// Incidents on their own topic (INCIDENT_EVENT_HUB_TOPIC) still reach the
	// dispatcher. A record that exhausts its retries goes to the case DLQ,
	// where it went while incidents shared the case topic.
	var incidentConsumers []*eventbus.Consumer
	if topic, group, ok := incidentDispatchConsumer(eventBusCfg.Topic, os.Getenv("INCIDENT_EVENT_HUB_TOPIC"),
		os.Getenv("INCIDENT_CONSUMER_GROUP"), consumerGroup, plan); ok {
		incidentCfg := eventBusCfg
		incidentCfg.Topic = topic
		incidentConsumers = startConsumers(ctx, "incidents", incidentCfg, group,
			envInt("INCIDENT_CONSUMER_COUNT", 1), dispatcher.HandleShared, toDeadLetter)
		slog.Info("incident consumer enabled", "topic", topic, "group", group)
	}
	// And the same for project_contact.invited: the one dispatcher routes
	// on the envelope's Type already, and these two only ever receive the
	// onboarding events since that is all their topic carries.
	projectConsumers := startConsumers(ctx, "project", projectCfg, projectConsumerGroup, projectConsumerCount, dispatcher.Handle, projectToDeadLetter)
	projectDLQConsumers := startConsumers(ctx, "project-dlq", projectDLQCfg, projectDLQConsumerGroup, projectDLQConsumerCount, dispatcher.Handle, nil)

	// The incident call-escalation ladder (internal/paging) shares the Redis
	// connected further up (for the SLA engine, started before any consumer
	// — see that block's own doc comment) — its own keys, its own ZSET, and
	// its own consumer group on the same topic. Unlike the SLA engine, it
	// has no race with dispatcher.Handle to avoid: it uses its own
	// escalationEngine.Handle, never routed through Dispatcher, so there is
	// no reason to also pull this forward ahead of the main consumers.
	if redisClient != nil {
		// It needs one more thing than Redis, though: a roster to resolve
		// levels to people (see paging.RosterResolver for why that is
		// configuration rather than a ServiceNow lookup today). With none
		// configured, the engine is deliberately NOT started — a running
		// ladder that can never call anyone is worse than an absent one,
		// because it looks like coverage.
		roster, err := paging.ParseRoster(os.Getenv("INCIDENT_ESCALATION_ROSTER"))
		escalationChannel, channelErr := paging.ParseChannel(os.Getenv("INCIDENT_ESCALATION_CHANNEL"))

		// The configuration file governs behaviour; the environment still
		// holds the secrets. With no file, every knob keeps its previous
		// env-derived value, so an existing deployment behaves exactly as it
		// did -- see loadEscalationConfig.
		escalationCfg, cfgErr := loadEscalationConfig(escalationChannel)
		if cfgErr == nil {
			// What is saved on the Team Schedule's Alert Settings tab, for
			// every ladder, over the file's (unset PAGING_CONFIG_SOURCE is db);
			// off asks nobody.
			if mode := caseAlertSettingsMode(os.Getenv("PAGING_CONFIG_SOURCE")); mode != caseAlertSourceOff {
				escalationCfg = applyCaseAlertSettings(ctx, mode, escalationCfg, caseAlertSettingsEntity(), os.Setenv, caseAlertStartFor(redisClient))
			}
		}
		creCfg, creRunning := escalationCfg.For(paging.LadderKeyCRE)
		sreCfg, sreRunning := escalationCfg.For(paging.LadderKeySRE)
		// The SLA breach email's CRE head now follows heads.cre and
		// teams.leadership too, whether or not the CRE ladder itself runs:
		// the head is the same person either way.
		if slaEngine != nil && cfgErr == nil {
			slaEngine.SetCREHeads(paging.NewCREHeads(creCfg, slaCREHeadsEntity))
		}
		if cfgErr == nil {
			applyIncidentRoutes(sreCfg, googleChatClient, incidentRoutes)
		}
		// Routing setup has ended either way (a config that failed to load
		// applies no mapping, so an incident resolves to no SRE team and its
		// SLA alert reaches the assignee only): release the held tiers.
		if slaEngine != nil {
			slaEngine.IncidentRoutingReady()
		}
		escalationRunning := creRunning || sreRunning
		if cfgErr == nil {
			// The file wins over INCIDENT_ESCALATION_CHANNEL when there is
			// one, so there is a single answer to "what will this dial".
			escalationChannel = creCfg.Channel
		}

		usingTeamSchedule := os.Getenv("INCIDENT_ESCALATION_RESOLVER") == "team-schedule"
		startProblem := escalationStartProblem(err != nil, roster.IsEmpty(),
			usingTeamSchedule, os.Getenv("CUSTOMER_ENTITY_BASE_URL") != "")
		// A Team Schedule resolver with no teams configured can resolve almost
		// nothing: no ABT keys and no ABT type means isABT is always false,
		// the team-lead and nominee rungs return nobody, and only the two
		// heads are reachable. The ladder would start, climb, and page almost
		// no one -- which is the "worse than an absent one, because it looks
		// like coverage" case escalationStartProblem exists to prevent, just
		// arriving through configuration rather than through a missing roster.
		if startProblem == "" && usingTeamSchedule &&
			len(creCfg.Teams.ABTs) == 0 && creCfg.Teams.ABTType == "" {
			startProblem = "INCIDENT_ESCALATION_RESOLVER=team-schedule needs teams.abtType or teams.abts " +
				"in the escalation configuration; without them almost every rung resolves to nobody"
		}
		switch {
		case cfgErr != nil:
			// Never a fall back to defaults: this file decides what gets
			// dialled, so a broken one means nothing runs until it is fixed.
			slog.Error("invalid escalation configuration; both ladders are disabled", "err", cfgErr)
		case !escalationRunning:
			slog.Warn("incident call escalation is disabled by configuration",
				"configPath", os.Getenv("INCIDENT_ESCALATION_CONFIG"))
		case startProblem != "":
			// Not logging a roster decode error itself: it can quote the
			// surrounding JSON, which carries real phone numbers.
			slog.Error(startProblem + "; incident call escalation is disabled")
		case channelErr != nil:
			slog.Error("invalid INCIDENT_ESCALATION_CHANNEL; incident call escalation is disabled", "err", channelErr)
		default:
			// Same entity-service and same shared OAuth2 app as the SLA
			// engine's client above — a separate client only because this one
			// speaks to /incidents rather than the sla_clocks endpoints.
			//
			// Unlike that one, this is os.Getenv and genuinely optional. The
			// SLA engine can do nothing at all without entity-service — its
			// clocks live there. This engine's job is notifying people; the
			// execution summary is a record of what it did. A deployment (or
			// a laptop) without entity-service access should still be able to
			// run a real ladder, with the summary logged instead of written
			// back — see Engine.writeNote's nil handling.
			var escalationNotes *paging.EntityClient
			if base := os.Getenv("CUSTOMER_ENTITY_BASE_URL"); base != "" {
				escalationNotes = paging.NewEntityClient(paging.EntityConfig{
					BaseURL:      base,
					TokenURL:     os.Getenv("OAUTH2_TOKEN_URL"),
					ClientID:     os.Getenv("OAUTH2_CLIENT_ID"),
					ClientSecret: os.Getenv("OAUTH2_CLIENT_SECRET"),
					Scopes:       splitComma(os.Getenv("CUSTOMER_ENTITY_SCOPES")),
					// Who a customer case's execution summary is written as;
					// empty is paging.DefaultNoteActorEmail. Writing it needs this
					// service's client id in entity-service's M2M_CLIENT_IDS.
					NoteActorEmail: os.Getenv("INCIDENT_ESCALATION_NOTE_ACTOR"),
				})
			} else {
				slog.Warn("CUSTOMER_ENTITY_BASE_URL is not set; incident escalation will log its " +
					"execution summary instead of writing it back to the incident")
			}

			// Who each rung reaches. The Team Schedule is the real answer -
			// rota and rank, kept current by the people who own them - and the
			// hand-maintained roster is the stopgap it replaces. Reading the
			// schedule needs entity-service, so a deployment without it falls
			// back rather than starting with a resolver that cannot answer.
			//
			// Off by default: the rung model the schedule resolver implements
			// is still an assumption awaiting confirmation, and a deployment
			// should opt into it knowingly rather than inherit it on upgrade.
			// INCIDENT_ESCALATION_TEST_CALL_TO rings every roster recipient on
			// one number, fixed, so a rehearsal never reaches a real phone.
			var escalationResolver paging.Resolver = paging.NewRosterResolver(roster).
				WithTestCallTo(os.Getenv("INCIDENT_ESCALATION_TEST_CALL_TO"))
			if os.Getenv("INCIDENT_ESCALATION_RESOLVER") == "team-schedule" {
				if escalationNotes == nil {
					slog.Error("INCIDENT_ESCALATION_RESOLVER=team-schedule needs CUSTOMER_ENTITY_BASE_URL; " +
						"falling back to the configured roster")
				} else {
					// The rota holds no phone numbers. INCIDENT_ESCALATION_PHONES
					// (e-mail -> E.164) is a fallback behind the CSM profile
					// number (ProfilePhoneResolver, below); every call goes to
					// INCIDENT_ESCALATION_TEST_CALL_TO when it is set. A
					// chat-only ladder needs neither.
					phones, perr := paging.ParsePhoneBook(os.Getenv("INCIDENT_ESCALATION_PHONES"), os.Getenv("INCIDENT_ESCALATION_TEST_CALL_TO"))
					if perr != nil {
						// Not logging perr: the decode error can quote numbers.
						slog.Error("invalid INCIDENT_ESCALATION_PHONES; escalation calls will have no numbers")
					}
					escalationResolver = paging.NewTeamScheduleResolver(
						escalationNotes, resolverTeams(creCfg, sreCfg), creCfg.Rules).
						// The heads are two named people, not a team lookup.
						WithHeads(creCfg.Heads).
						// How the nominated rungs are read: which tiers exist,
						// and how many nominees a rung takes per team.
						WithAlertDuty(creCfg.AlertTiers(), creCfg.AlertDuty.PerTeam).
						// Who has gone longest without a call, for the evening
						// pairing's second call.
						WithCallHistory(paging.NewStore(redisClient)).
						// The rota holds no numbers; see ParsePhoneBook above.
						WithPhoneBook(phones)
					slog.Info("incident escalation resolves rungs from the Team Schedule (CRE and SRE ladders)")
				}
			}

			// Phone numbers. The Team Schedule says who, never how to reach
			// them, and a call plan drops anyone without a number. Each
			// person keeps their mobile on their own CSM Portal profile,
			// which the portal stores in CSM ("user".phone) as well as on
			// their Asgardeo user. entity-service gives the number to call
			// for a whole rung in one request: the profile number, else the
			// paging-only number a lead or admin stored. A valid CSM profile
			// number wins over a number named in paging-alert.yaml (the heads),
			// which is a fallback. Only INCIDENT_ESCALATION_TEST_CALL_TO is
			// never replaced.
			//
			// Asgardeo, through the SCIM operations service and the OAuth2 app
			// the onboarding flow uses, is only the fallback for people CSM
			// has no number for, until "user".phone has been filled from
			// Asgardeo. PAGING_PHONE_SCIM_FALLBACK=false turns it off (the
			// onboarding flow keeps its own use of SCIM).
			if creCfg.PhoneSource() == paging.PhoneSourceProfile {
				var profiles paging.PhoneLookup
				scimURL := strings.TrimSpace(os.Getenv("SCIM_BASE_URL"))
				switch {
				case strings.TrimSpace(os.Getenv("PAGING_PHONE_SCIM_FALLBACK")) == "false":
					slog.Info("incident escalation: PAGING_PHONE_SCIM_FALLBACK is false; recipients' numbers come from CSM only " +
						"(and paging-alert.yaml)")
				case scimURL == "":
					slog.Warn("incident escalation: SCIM_BASE_URL is not set; recipients' numbers come from CSM only " +
						"(and paging-alert.yaml)")
				default:
					profiles = scim.NewClient(scim.Config{
						BaseURL:      scimURL,
						TokenURL:     os.Getenv("OAUTH2_TOKEN_URL"),
						ClientID:     os.Getenv("OAUTH2_CLIENT_ID"),
						ClientSecret: os.Getenv("OAUTH2_CLIENT_SECRET"),
						Scopes:       splitComma(os.Getenv("SCIM_SCOPES")),
					})
					slog.Info("incident escalation falls back to recipients' Asgardeo profiles for numbers CSM does not have")
				}
				// Assigned only when present: a nil *EntityClient in the
				// interface would not compare equal to nil.
				var pagingContacts paging.PagingContactLookup
				if escalationNotes != nil {
					pagingContacts = escalationNotes
					slog.Info("incident escalation reads recipients' numbers from CSM (profile, else paging number)")
				}
				if profiles != nil || pagingContacts != nil {
					escalationResolver = paging.NewProfilePhoneResolver(escalationResolver, profiles).
						WithPagingContacts(pagingContacts)
				}
			}

			// One engine per ladder. They share the resolver, the Redis and
			// the Twilio account, and nothing else: each has its own channel,
			// its own consumer group and its own store namespace, because a
			// P0 CRE incident climbs both ladders at the same time and the
			// two must not mistake each other for a redelivery.
			// ALERTING_CALL_OUTCOME_CHECK (default true; "false" turns it off):
			// log how each placed call ended, asked of Twilio after the ring
			// timeout -- the log otherwise stops at "queued". Shared by both
			// engines; logging only.
			var callOutcomes *paging.CallOutcomeWatcher
			if envBool("ALERTING_CALL_OUTCOME_CHECK", true) {
				callOutcomes = paging.NewCallOutcomeWatcher(ctx, twilioClient)
			}

			ladders := []struct {
				kind    paging.Ladder
				name    string
				cfg     paging.LadderConfig
				running bool
				group   string
			}{
				{paging.LadderCRE, "escalation", creCfg, creRunning,
					envOrDefault("INCIDENT_ESCALATION_CONSUMER_GROUP", "csm-notification-service-escalation")},
				{paging.LadderSRE, "escalation-sre", sreCfg, sreRunning,
					envOrDefault("INCIDENT_ESCALATION_SRE_CONSUMER_GROUP", "csm-notification-service-escalation-sre")},
			}
			// The portal's Call alerts tab: every case and incident chain change
			// is reported to entity-service, from one goroutine shared by both
			// ladders. Needs the entity-service client the notes use.
			var chainReporter *paging.ChainReporter
			if escalationNotes != nil {
				chainReporter = paging.NewChainReporter(escalationNotes)
				go chainReporter.Run(ctx)
			}
			for _, l := range ladders {
				if !l.running {
					slog.Warn("incident call escalation ladder is disabled by configuration", "ladder", l.name)
					continue
				}
				// With no file, both ladders take INCIDENT_ESCALATION_CHANNEL;
				// with one, each ladder's own channel wins.
				channel := l.cfg.Channel
				if channel == "" {
					channel = escalationChannel
				}
				escalationEngine := paging.NewEngine(
					paging.DefaultPolicy,
					escalationResolver,
					twilioClient,
					googleChatClient,
					// The ladder builds its own incident link. recipientlinks
					// lost IncidentLink when incident.created stopped posting
					// a Chat alert and nothing else needed one; a rung's card
					// still has to say where to go and look.
					paging.PortalLinks{CSMBaseURL: csmPortalBaseURL},
					paging.NewStore(redisClient),
					escalationNotes,
					// The audience a rung's card posts to when the incident
					// names no product of its own. Its own variable rather
					// than the dispatcher's old DEFAULT_CHAT_PRODUCT, which
					// went away with the incident Chat alert -- the ladder's
					// room is its own decision now.
					os.Getenv("INCIDENT_ESCALATION_CHAT_AUDIENCE"),
					paging.EngineConfig{
						// Shares CALL_SENDING_ENABLED with
						// dispatch.handleIncidentCreated's single call: both
						// are the same outbound channel to the same people,
						// and splitting them would let a deployment silence
						// one and not the other.
						CallSendingEnabled: callSendingEnabled,
						// SSML is opt-in rather than the default: it changes
						// how every escalation call sounds, so a deployment
						// should hear a sample call first before switching.
						UseSSML: os.Getenv("INCIDENT_ESCALATION_SSML") == "true",
						Channel: channel,
						// Which incidents get a ladder, and what one may spend.
						Ladder: l.cfg,
						Kind:   l.kind,
						// The Special Ops page; only the SRE engine places
						// it, and it is off unless the file turns it on.
						SME: escalationCfg.SME,
						// An incident's paging replies under its card, in the spaces INCIDENT_CHAT_SPACES and INCIDENT_CHAT_FANOUT give it.
						IncidentChatFanout: incidentChatFanout,
						IncidentRoutes:     incidentRoutes,
						// Which ladders a record climbs is DefaultRouting, in
						// code -- not configurable (see paging.Config).
					},
				)
				escalationEngine.WithCallOutcomeWatcher(callOutcomes)
				if chainReporter != nil {
					escalationEngine.WithChainReporter(chainReporter)
				}

				if l.kind == paging.LadderSRE && escalationCfg.SME.Enabled {
					// The SME page runs on the dispatcher's sre-events
					// consumer, not on this engine's: the engine ignores
					// incident.special_ops_alert even when it reads that topic.
					smePager = escalationEngine
				}

				// The rung email (cre.email): one email per rung, L1 to L4.
				// It follows the service's email switches, not
				// CALL_SENDING_ENABLED, so silencing the phones leaves it on
				// and a debug run redirects it like every other email.
				if l.kind == paging.LadderCRE && l.cfg.Email.Enabled {
					escalationEngine.WithRungEmail(emailClient, paging.RungEmailSending{
						Enabled:         emailSendingEnabled,
						DebugMode:       emailDebugMode,
						DebugRecipients: emailDebugRecipients,
						SLADurations:    slaDurations,
					})
					slog.Info("case paging: rung emails are on for the CRE ladder",
						"teamLists", len(l.cfg.Email.TeamLists), "emailSendingEnabled", emailSendingEnabled,
						"emailDebugMode", emailDebugMode, "responseSLAFrom", map[bool]string{true: "sla-duration-policy", false: "published defaults"}[slaDurations != nil])
				}

				escalationCount := envInt("INCIDENT_ESCALATION_CONSUMER_COUNT", 1)
				escalationConsumers = append(escalationConsumers,
					startConsumers(ctx, l.name, eventBusCfg, l.group, escalationCount, escalationEngine.Handle, escalationToDeadLetter)...)

				// SRE incidents on their own topic (entity-service's
				// INCIDENT_EVENT_HUB_TOPIC): the SRE ladder reads it as well as
				// the shared one, which still carries the customer cases -- a
				// case S0 pages SRE. Reading both through a switch-over is
				// harmless: a redelivered trigger is a no-op (create-if-absent).
				if topic, group, ok := sreIncidentConsumer(l.kind, eventBusCfg.Topic,
					os.Getenv("INCIDENT_EVENT_HUB_TOPIC"), os.Getenv("PAGING_SRE_INCIDENT_CONSUMER_GROUP")); ok {
					incidentCfg := eventBusCfg
					incidentCfg.Topic = topic
					escalationConsumers = append(escalationConsumers,
						startConsumers(ctx, "paging-sre-incidents", incidentCfg, group, escalationCount, escalationEngine.Handle, escalationToDeadLetter)...)
					slog.Info("case paging: the SRE chain reads incidents from their own topic", "topic", topic, "group", group)
				}

				// And a consumer for that DLQ running THIS ladder's handler, so
				// a dead-lettered record gets a retry pass from the ladder that
				// failed it. Both ladders dead-letter onto the one topic, each
				// in its own consumer group; a record the other ladder failed
				// is a redelivery here, which the create-if-absent claim and
				// the stale-trigger guard already make harmless. onExhausted
				// is nil: a record that fails here too is logged and dropped.
				dlqGroup := l.group + "-dlq"
				if l.kind == paging.LadderCRE {
					dlqGroup = envOrDefault("INCIDENT_ESCALATION_DLQ_CONSUMER_GROUP", dlqGroup)
				}
				escalationDLQCount := envInt("INCIDENT_ESCALATION_DLQ_CONSUMER_COUNT", 1)
				escalationConsumers = append(escalationConsumers,
					startConsumers(ctx, l.name+"-dlq", escalationDLQCfg, dlqGroup,
						escalationDLQCount, escalationEngine.Handle, nil)...)

				// Ticks faster than the SLA engine's 15s: the shortest gap
				// between two calls in section 7.0's table is one minute
				// (P0), so a coarse tick would visibly smear a P0 ladder.
				escalationTick := envDuration("INCIDENT_ESCALATION_TICK_INTERVAL", 5*time.Second)
				go escalationEngine.RunTicker(ctx, escalationTick)

				slog.Info("incident call escalation is enabled",
					"ladder", l.name,
					"channel", string(channel),
					"ssml", os.Getenv("INCIDENT_ESCALATION_SSML") == "true",
					"sending", callSendingEnabled,
					"callOutcomeCheck", callOutcomes != nil)
				if l.kind == paging.LadderSRE && escalationCfg.SME.Enabled {
					slog.Info("case paging: incident.special_ops_alert pages the SME through the SRE engine",
						"channel", string(escalationCfg.SME.Channel))
				}
			}

			// dispatch.handleIncidentCreated's own single, immediate call to
			// INCIDENT_DEFAULT_CALL_TO predates the ladder and is NOT part of
			// the escalation specification — section 3.0's initial reaction
			// to a new incident is the Chat alert and an email, with calls
			// starting only after the priority's initial wait. Left in place
			// rather than removed, because a deployment with no roster still
			// relies on it as its only page; unset INCIDENT_DEFAULT_CALL_TO
			// to retire it once the ladder covers an environment. Logged so
			// the overlap is visible at startup rather than discovered by
			// being called twice.
			if defaultOnCallNumber != "" {
				slog.Warn("incident call escalation is enabled while INCIDENT_DEFAULT_CALL_TO is also set; " +
					"a new incident will get both the single immediate call and the escalation ladder")
			}
		}
	}

	// Settle the SME page on every path: an alert waiting in the dispatcher is
	// released either to the SRE engine or to "not configured here". Passed as
	// nil explicitly, never as a nil *paging.Engine, which would not compare
	// equal to nil inside the interface.
	if smePager != nil {
		dispatcher.WithSpecialOpsPage(smePager)
	} else {
		dispatcher.WithSpecialOpsPage(nil)
		slog.Info("case paging: no SME page here; incident.special_ops_alert is acknowledged and ignored")
	}

	<-ctx.Done()
	stop()

	for _, c := range mainConsumers {
		c.Close()
	}
	for _, c := range dlqConsumers {
		c.Close()
	}
	for _, c := range crConsumers {
		c.Close()
	}
	for _, c := range crDLQConsumers {
		c.Close()
	}
	for _, c := range outageConsumers {
		c.Close()
	}
	for _, c := range outageDLQConsumers {
		c.Close()
	}
	for _, c := range sreConsumers {
		c.Close()
	}
	for _, c := range sreDLQConsumers {
		c.Close()
	}
	for _, c := range incidentConsumers {
		c.Close()
	}
	for _, c := range projectConsumers {
		c.Close()
	}
	for _, c := range projectDLQConsumers {
		c.Close()
	}
	for _, c := range escalationConsumers {
		c.Close()
	}
	// ABT cards still being posted (case events' and SLA ones) get the same
	// few seconds, side by side, then are cancelled, so a slow ABT space
	// cannot hold up the shutdown. Both are no-ops with ABT alerts off.
	{
		abtCtx, abtCancel := context.WithTimeout(context.Background(), 5*time.Second)
		var abtStops sync.WaitGroup
		abtStops.Go(func() { dispatcher.StopABTPosts(abtCtx) })
		if slaEngine != nil {
			abtStops.Go(func() { slaEngine.StopABTPosts(abtCtx) })
		}
		abtStops.Wait()
		abtCancel()
	}
	if slaProducer != nil {
		slaProducer.Close()
	}
	if redisClient != nil {
		if err := redisClient.Close(); err != nil {
			slog.Error("failed to close redis client", "err", err)
		}
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("graceful shutdown failed", "err", err)
		os.Exit(1)
	}
	slog.Info("CSM Notification Service stopped")
}

// loadOnboardingConfig wires the project_contact.invited handler (the
// customer onboarding flow's identity + invitation-email steps — see
// dispatch.OnboardingConfig). Both steps are behind their own opt-in flag,
// CSM_MIGRATION_ONBOARD_IDENTITY_ENABLED / CSM_MIGRATION_ONBOARD_EMAIL_ENABLED (`== "true"`, default
// off — the opt-in convention EMAIL_DEBUG_MODE uses, since shipping this
// dark is the point), so a deployment without them records both steps as
// SKIPPED on entity-service's ledger and does nothing else.
//
// The SCIM operations service client authenticates with the same shared
// OAUTH2_* app as the email and entity clients above (the deployment it
// points at goes through the same gateway app, scoped via SCIM_SCOPES) —
// mirroring apps/csm-portal/backend's own SCIM client — so only
// SCIM_BASE_URL/SCIM_SCOPES are its own. os.Getenv, not mustEnv, like every
// other optional client here; a missing SCIM_BASE_URL with the identity
// flag on is warned about at startup rather than discovered on the first
// invitation.
//
// The invitation goes out through its own notifications.EmailClient —
// same email service and credentials as emailClient, but bound to
// ONBOARD_EMAIL_FROM (falling back to EMAIL_FROM_ADDRESS), since
// EmailClient fixes its From at construction and the invitation may need a
// different sender than the case.* emails. Step recording reuses
// customerEntityClient (entity.CustomerEntityClient.RecordOnboardingStep)
// — the same entity-service, same shared app; entity-service additionally
// requires this service's OAuth2 client id to be in its
// AUTH_INTERNAL_CLIENT_IDS for that endpoint.
func loadOnboardingConfig(steps *entity.CustomerEntityClient, emailClient *notifications.EmailClient) dispatch.OnboardingConfig {
	// CSM_MIGRATION_* flags are opt-in: off unless exactly "true".
	identityEnabled := envBool("CSM_MIGRATION_ONBOARD_IDENTITY_ENABLED", true)
	emailEnabled := envBool("CSM_MIGRATION_ONBOARD_EMAIL_ENABLED", true)

	scimBaseURL := os.Getenv("SCIM_BASE_URL")
	if identityEnabled && scimBaseURL == "" {
		slog.Warn("CSM_MIGRATION_ONBOARD_IDENTITY_ENABLED=true but SCIM_BASE_URL is not set; project_contact.invited identity steps will fail until it is configured")
	}
	scimClient := scim.NewClient(scim.Config{
		BaseURL:      scimBaseURL,
		TokenURL:     os.Getenv("OAUTH2_TOKEN_URL"),
		ClientID:     os.Getenv("OAUTH2_CLIENT_ID"),
		ClientSecret: os.Getenv("OAUTH2_CLIENT_SECRET"),
		Scopes:       splitComma(os.Getenv("SCIM_SCOPES")),
	})

	// The invitation reuses the main email client (same grant, same token
	// cache) and only overrides the sender when ONBOARD_EMAIL_FROM is set.
	emailFrom := strings.TrimSpace(os.Getenv("ONBOARD_EMAIL_FROM"))

	portalURL := strings.TrimRight(envOrDefault("ONBOARD_PORTAL_URL", "https://support.wso2.com"), "/")

	if identityEnabled || emailEnabled {
		slog.Info("customer onboarding steps enabled for project_contact.invited", "identity", identityEnabled, "email", emailEnabled, "portalUrl", portalURL)
	}
	return dispatch.OnboardingConfig{
		Identity:        scimClient,
		Email:           emailClient,
		Steps:           steps,
		IdentityEnabled: identityEnabled,
		EmailEnabled:    emailEnabled,
		PortalURL:       portalURL,
		EmailFrom:       emailFrom,
		ReplyTo:         emailClient.ReplyTo(),
	}
}

// defaultPagingSREIncidentConsumerGroup is the SRE chain's group on the
// incident topic. A new group, so it takes the Case Paging name; the ladders'
// existing groups keep their names, since renaming a group drops its offsets.
const defaultPagingSREIncidentConsumerGroup = "csm-notification-service-paging-sre-incidents"

// sreIncidentConsumer decides whether a ladder also reads a separate incident
// topic, and under which consumer group. Only the SRE ladder does: incidents
// are SRE work, and the CRE ladder pages from customer cases on the shared
// topic. An unset topic, or one equal to the shared topic, adds nothing.
func sreIncidentConsumer(kind paging.Ladder, mainTopic, incidentTopic, groupOverride string) (topic, group string, ok bool) {
	topic = strings.TrimSpace(incidentTopic)
	if kind != paging.LadderSRE || topic == "" || topic == mainTopic {
		return "", "", false
	}
	group = strings.TrimSpace(groupOverride)
	if group == "" {
		group = defaultPagingSREIncidentConsumerGroup
	}
	return topic, group, true
}

// incidentDispatchConsumer decides whether the dispatcher needs its own
// consumer on a separate incident topic. incident.created still has a
// dispatcher reaction (the default on-call call), so moving incidents off the
// shared topic must not move them out of the dispatcher's reach. Nothing extra
// when the topic is unset or the shared one, or when the sre-events consumer
// already reads it.
func incidentDispatchConsumer(mainTopic, incidentTopic, groupOverride, mainGroup string, plan srePlan) (topic, group string, ok bool) {
	topic = strings.TrimSpace(incidentTopic)
	if topic == "" || topic == mainTopic || (plan.Enabled && plan.SRE.Topic == topic) {
		return "", "", false
	}
	group = strings.TrimSpace(groupOverride)
	if group == "" {
		group = mainGroup + "-incidents"
	}
	return topic, group, true
}

// startConsumers starts count independent eventbus.Consumer instances, all
// joining group and consuming cfg.Topic — Kafka's own consumer-group
// rebalancing splits cfg.Topic's partitions across however many of them are
// actually running, so count is a plain concurrency knob, not something this
// function has to implement partition assignment for itself. Each instance
// runs handle (and onExhausted, on retry exhaustion) in its own goroutine,
// sharing ctx for shutdown.
//
// Before starting anything, checks cfg.Topic's real partition count and logs
// a warning (never fails startup over this) if count exceeds it — a Kafka
// consumer group never hands out more partitions than exist, so a consumer
// count higher than the partition count just leaves the excess consumers
// permanently idle rather than doing anything actively wrong.
func startConsumers(ctx context.Context, name string, cfg eventbus.Config, group string, count int, handle eventbus.Handle, onExhausted eventbus.OnExhausted) []*eventbus.Consumer {
	if partitions, err := eventbus.PartitionCount(ctx, cfg); err != nil {
		slog.Warn("failed to check partition count; skipping the consumer-count sanity check", "consumer", name, "topic", cfg.Topic, "err", err)
	} else if count > partitions {
		slog.Warn("consumer count exceeds the topic's partition count; excess consumers will sit idle",
			"consumer", name, "topic", cfg.Topic, "consumerCount", count, "partitions", partitions)
	}

	consumers := make([]*eventbus.Consumer, count)
	for i := range consumers {
		c := eventbus.NewConsumer(cfg, group)
		consumers[i] = c
		go c.Run(ctx, handle, onExhausted)
	}
	slog.Info("consumer group started", "consumer", name, "topic", cfg.Topic, "consumerGroup", group, "count", count)
	return consumers
}

func mustEnv(key string) string {
	v := os.Getenv(key)
	if v == "" {
		slog.Error("required environment variable is not set", "key", key)
		os.Exit(1)
	}
	return v
}

// envBool reads a boolean flag with its default spelled out at the call
// site. Only the literal strings "true" and "false" (after trimming) change
// the value; anything else, including unset, yields def. Killswitches such
// as EMAIL_SENDING_ENABLED default to true; every CSM_MIGRATION_* flag
// defaults to false and is turned on deliberately at cutover.
func envBool(key string, def bool) bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(key))) {
	case "true":
		return true
	case "false":
		return false
	default:
		return def
	}
}

// emailReplyTo reads EMAIL_REPLY_TO: unset means the support address, set but
// empty means no Reply-To.
func emailReplyTo() string {
	if v, ok := os.LookupEnv("EMAIL_REPLY_TO"); ok {
		return v
	}
	return notifications.SupportAddress()
}

func envOrDefault(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// envInt returns the given environment variable parsed as an int, or def if
// unset, malformed, or not positive — used for the MAIN_CONSUMER_COUNT/
// DLQ_CONSUMER_COUNT knobs, where zero or negative would be meaningless.
func envInt(key string, def int) int {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		slog.Warn("environment variable is not a valid positive integer; using default", "key", key, "value", v, "default", def)
		return def
	}
	return n
}

// envDuration returns the given environment variable parsed with
// time.ParseDuration (e.g. "15s", "2m"), or def if unset or malformed — used
// for SLA_TICK_INTERVAL, where an invalid value should fall back rather than
// fail startup, matching envInt's own default-on-malformed behavior.
func envDuration(key string, def time.Duration) time.Duration {
	v := os.Getenv(key)
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d <= 0 {
		// time.ParseDuration accepts "0s" and negative strings without
		// erroring — both would later panic time.NewTicker (its duration
		// must be > 0), so they're treated the same as a parse failure here.
		slog.Warn("environment variable is not a valid positive duration; using default", "key", key, "value", v, "default", def)
		return def
	}
	return d
}

// mustPort returns the value of the given environment variable (or def if
// unset) as a bare port number, e.g. "8080" — not an address like ":8080" or
// "localhost:8080". Exits the process if the value isn't a valid TCP port.
func mustPort(key, def string) string {
	v := envOrDefault(key, def)
	port, err := strconv.Atoi(v)
	if err != nil || port < 1 || port > 65535 {
		slog.Error("environment variable must be a plain port number (e.g. \"8080\"), not an address", "key", key, "value", v)
		os.Exit(1)
	}
	return v
}

// loadDotEnv reads a .env file and sets any unset environment variables from it.
// Silently ignored if the file does not exist; logs a warning for any other error.
func loadDotEnv(path string) {
	f, err := os.Open(path) // #nosec G304 -- path is always the hardcoded literal ".env" at the only call site
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("loadDotEnv: failed to open .env file", "err", err)
		}
		return
	}
	defer f.Close()
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		// Strip surrounding quotes from value.
		if len(v) >= 2 && ((v[0] == '"' && v[len(v)-1] == '"') || (v[0] == '\'' && v[len(v)-1] == '\'')) {
			v = v[1 : len(v)-1]
		}
		if _, present := os.LookupEnv(k); !present {
			_ = os.Setenv(k, v)
		}
	}
	if err := scanner.Err(); err != nil {
		slog.Warn("loadDotEnv: error reading .env file", "err", err)
	}
}

func splitComma(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	result := make([]string, 0, len(parts))
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			result = append(result, t)
		}
	}
	return result
}

// parseGoogleChatAudienceSpaces decodes GOOGLE_CHAT_SPACES, a JSON array of
// {"audience":"...","webhookUrl":"..."} objects — one per Chat audience (a
// team's own space, or a standing audience like "Incident Monitor"; see
// internal/chataudience). This is the only Google Chat routing config this
// service has — there is no product-based alternative. A missing or
// malformed value logs a warning and yields no spaces rather than failing
// startup, since this channel is not required for every deployment.
//
// Decodes with DisallowUnknownFields specifically so a deployment that
// still carries the old product-keyed shape ({"product","webhookUrl"})
// fails loudly here instead of silently: a plain json.Unmarshal would
// ignore the unknown "product" key, decode every entry with an empty
// Audience, and NewGoogleChatClient would then silently drop every one of
// them (see its own doc comment) — dropping every Chat alert with nothing
// but a per-send warning, and no indication at startup that the rename
// needs a config change. An entry that decodes fine but still has an empty
// audience (e.g. a hand-edited config missing the field) gets its own
// explicit error log for the same reason.
func parseGoogleChatAudienceSpaces(raw string) []notifications.GoogleChatAudienceSpace {
	if raw == "" {
		return nil
	}
	var spaces []notifications.GoogleChatAudienceSpace
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&spaces); err != nil {
		slog.Error("failed to parse GOOGLE_CHAT_SPACES; Google Chat alerts will be unavailable", "err", err)
		return nil
	}
	for i, s := range spaces {
		if strings.TrimSpace(s.Audience) == "" {
			slog.Error("GOOGLE_CHAT_SPACES entry has no audience and will be skipped", "index", i)
		}
	}
	return spaces
}

// parseIncidentChatSpaces decodes INCIDENT_CHAT_SPACES, {"<assignment group name>": "<webhook URL>"}, so onboarding a team is one .env entry.
func parseIncidentChatSpaces(raw string) []notifications.GoogleChatAudienceSpace {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var byGroup map[string]string
	if err := json.Unmarshal([]byte(raw), &byGroup); err != nil {
		slog.Error("failed to parse INCIDENT_CHAT_SPACES; incident Chat cards will not be posted", "err", err)
		return nil
	}
	spaces := make([]notifications.GoogleChatAudienceSpace, 0, len(byGroup))
	for group, webhookURL := range byGroup {
		if strings.TrimSpace(group) == "" || strings.TrimSpace(webhookURL) == "" {
			slog.Error("INCIDENT_CHAT_SPACES entry has an empty assignment group or webhook URL and will be skipped", "assignmentGroup", group)
			continue
		}
		spaces = append(spaces, notifications.GoogleChatAudienceSpace{Audience: notifications.IncidentAudience(group), WebhookURL: webhookURL})
	}
	return spaces
}

// sreEventsWebhooks is one SRE team's SRE_EVENTS_WEBHOOK entry.
type sreEventsWebhooks struct {
	// SR is the space of the SR cards (new SR, acknowledged).
	SR string `json:"sr"`
	// Comments is the space of the customer-comment alerts.
	Comments string `json:"comments"`
}

// parseSREventsWebhook decodes SRE_EVENTS_WEBHOOK, {"<team key>": {"sr":
// "<webhook URL>", "comments": "<webhook URL>"}}, keyed by team.key (e.g.
// "apollo_sre_group", matched case-insensitively), so onboarding a team is
// one more entry. Either URL may be left empty; an entry with neither, a
// blank key or a key spelled twice is skipped, and an unreadable value (an
// unknown field such as "comment", or trailing data) disables all of it.
func parseSREventsWebhook(raw string) []notifications.GoogleChatAudienceSpace {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	entries, err := decodeSREventsWebhook(raw)
	if err != nil {
		// Not the decoder's error: it can quote a misplaced webhook URL.
		slog.Error("failed to parse SRE_EVENTS_WEBHOOK; it must be a JSON object of team key to {\"sr\",\"comments\"} webhook URLs; SR and customer comment Chat alerts will use no SRE_EVENTS_WEBHOOK space")
		return nil
	}
	seen := make(map[string]int, len(entries))
	for _, e := range entries {
		seen[strings.ToLower(strings.TrimSpace(e.key))]++
	}
	// Skips log the entry's index, never its key: a misplaced webhook URL
	// would sit in the key.
	var spaces []notifications.GoogleChatAudienceSpace
	for i, e := range entries {
		norm := strings.ToLower(strings.TrimSpace(e.key))
		sr, comments := strings.TrimSpace(e.hooks.SR), strings.TrimSpace(e.hooks.Comments)
		switch {
		case norm == "":
			slog.Error("SRE_EVENTS_WEBHOOK entry has an empty team key and will be skipped", "index", i)
			continue
		case seen[norm] > 1:
			slog.Error("SRE_EVENTS_WEBHOOK team key is listed more than once and will be skipped", "index", i)
			continue
		case sr == "" && comments == "":
			slog.Error("SRE_EVENTS_WEBHOOK entry has neither an sr nor a comments webhook URL and will be skipped", "index", i)
			continue
		}
		if sr != "" {
			spaces = append(spaces, notifications.GoogleChatAudienceSpace{Audience: notifications.SRSpaceAudience(norm), WebhookURL: sr})
		}
		if comments != "" {
			spaces = append(spaces, notifications.GoogleChatAudienceSpace{Audience: notifications.SRCommentsAudience(norm), WebhookURL: comments})
		}
	}
	return spaces
}

// sreEventsWebhookEntry is one team key and its webhooks, in input order.
type sreEventsWebhookEntry struct {
	key   string
	hooks sreEventsWebhooks
}

// decodeSREventsWebhook reads SRE_EVENTS_WEBHOOK's object entry by entry
// rather than into a map, so a key spelled exactly twice is still seen twice
// (a map keeps only the last), and requires nothing but whitespace after it.
func decodeSREventsWebhook(raw string) ([]sreEventsWebhookEntry, error) {
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	var entries []sreEventsWebhookEntry
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, _ := tok.(string)
		var hooks sreEventsWebhooks
		if err := dec.Decode(&hooks); err != nil {
			return nil, err
		}
		entries = append(entries, sreEventsWebhookEntry{key: key, hooks: hooks})
	}
	if _, err := dec.Token(); err != nil {
		return nil, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("trailing data after the JSON object")
	}
	return entries, nil
}

// parseIncidentChatFanout decodes INCIDENT_CHAT_FANOUT, {"<assignment group>":
// ["<assignment group>", ...]}: the incident cards of a group with no space of
// its own -- a default group, whose incidents belong to no SRE team -- go to
// the INCIDENT_CHAT_SPACES spaces of the groups listed, e.g.
// {"Default SRE Group": ["Apollo SRE Group", "Artemis SRE Group"]}. Group
// names only, no URLs. Unset or unreadable is no fan-out: every group keeps
// its own space. spaces is INCIDENT_CHAT_SPACES, parsed, read only to warn
// about a listed group that has no space there.
func parseIncidentChatFanout(raw string, spaces []notifications.GoogleChatAudienceSpace) map[string][]string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var fanout map[string][]string
	if err := json.Unmarshal([]byte(raw), &fanout); err != nil {
		slog.Error("failed to parse INCIDENT_CHAT_FANOUT; every group's incident cards go to its own space", "err", err)
		return nil
	}
	// A group spelled twice (differing only in case or spaces) has no single list, so it keeps its own space rather than one picked by map order.
	spellings := map[string][]string{}
	for group := range fanout {
		key := strings.ToLower(strings.TrimSpace(group))
		spellings[key] = append(spellings[key], group)
	}
	for key, names := range spellings {
		if len(names) < 2 {
			continue
		}
		slog.Error("INCIDENT_CHAT_FANOUT lists one assignment group more than once, differing only in case or spaces; that group keeps its own space",
			"assignmentGroup", key)
		for _, name := range names {
			delete(fanout, name)
		}
	}
	known := map[string]bool{}
	for _, sp := range spaces {
		known[sp.Audience] = true
	}
	for group, targets := range fanout {
		for _, target := range targets {
			if !known[notifications.IncidentAudience(target)] {
				slog.Warn("INCIDENT_CHAT_FANOUT names a group with no INCIDENT_CHAT_SPACES entry; that space gets no card",
					"assignmentGroup", group, "target", target)
			}
		}
	}
	slog.Info("incident Chat cards fan out to other groups' spaces (INCIDENT_CHAT_FANOUT)", "groups", len(fanout))
	return fanout
}

// deadLetterErrAttrs describes a handler failure without reproducing it. An
// upstream failure arrives as *apierror.Error, whose Error() embeds up to 256
// bytes of the response body -- which can carry recipient addresses or other
// content this service is not allowed to log (see CLAUDE.md). The status code
// and error type are enough to find the failure upstream.
func deadLetterErrAttrs(err error) []any {
	var apiErr *apierror.Error
	if errors.As(err, &apiErr) {
		return []any{"errKind", "upstream", "status", apiErr.StatusCode}
	}
	return []any{"errKind", fmt.Sprintf("%T", err)}
}

// escalationStartProblem says why the escalation engine must not start, or ""
// when it can: it needs somebody to resolve rungs from. That is the Team
// Schedule when INCIDENT_ESCALATION_RESOLVER=team-schedule and entity-service
// is configured, and the INCIDENT_ESCALATION_ROSTER otherwise -- the roster is
// only required when it is what the ladder would actually read. A ladder that
// can never call anyone is worse than none, because it looks like coverage.
//
// A roster that is set but does not parse always stops the engine, in either
// mode: it is a configuration mistake, and starting anyway would hide it.
func escalationStartProblem(rosterInvalid, rosterEmpty, teamSchedule, entityConfigured bool) string {
	switch {
	case rosterInvalid:
		return "invalid INCIDENT_ESCALATION_ROSTER: failed to parse"
	case teamSchedule && entityConfigured:
		return ""
	case teamSchedule && rosterEmpty:
		return "INCIDENT_ESCALATION_RESOLVER=team-schedule needs CUSTOMER_ENTITY_BASE_URL, and there is no INCIDENT_ESCALATION_ROSTER to fall back to"
	case rosterEmpty:
		return "INCIDENT_ESCALATION_ROSTER is not set"
	}
	return ""
}

// loadEscalationConfig reads the escalation configuration file, or synthesises
// the pre-file behaviour when no path is set.
//
// The fallback is what keeps this change safe to deploy: a service with no
// INCIDENT_ESCALATION_CONFIG behaves exactly as it did before the file
// existed -- enabled, on whatever INCIDENT_ESCALATION_CHANNEL said, with no
// trigger conditions and no spending caps. A deployment adopts the file when
// it wants to narrow any of that, not because it was forced to all at once.
//
// INCIDENT_ESCALATION_ENABLED overrides the file's own master switch in both
// directions, so an operator can stop every ladder by setting one variable,
// without editing and shipping a file in the middle of an incident.
func loadEscalationConfig(envChannel paging.Channel) (paging.Config, error) {
	path := os.Getenv("INCIDENT_ESCALATION_CONFIG")

	cfg := paging.Config{
		Enabled: true,
		CRE:     paging.LadderConfig{Enabled: true, Channel: envChannel},
		// Only the Team Schedule knows SRE tiers. The roster resolver ignores
		// which ladder asks, so an SRE engine on it would call the same roster
		// people a second time; without a file, a roster deployment keeps the
		// CRE ladder alone, as it had before the SRE one existed.
		SRE: paging.LadderConfig{Enabled: os.Getenv("INCIDENT_ESCALATION_RESOLVER") == "team-schedule", Channel: envChannel,
			// The file's sre.timing.includeL4, for a deployment without one.
			Timing: paging.SRETiming{IncludeL4: os.Getenv("INCIDENT_ESCALATION_SRE_L4") == "true"}},
	}
	if path != "" {
		loaded, err := paging.LoadConfig(path)
		if err != nil {
			return loaded, err
		}
		cfg = loaded
		slog.Info("escalation configuration loaded",
			"configPath", path, "enabled", cfg.Enabled,
			"creChannel", string(cfg.CRE.Channel), "sreChannel", string(cfg.SRE.Channel))
	}

	if raw := os.Getenv("INCIDENT_ESCALATION_ENABLED"); raw != "" {
		on := raw == "true"
		if on != cfg.Enabled {
			slog.Warn("INCIDENT_ESCALATION_ENABLED overrides the configuration file's master switch",
				"enabled", on, "fileSaid", cfg.Enabled)
		}
		cfg.Enabled = on
	}
	return cfg, nil
}

// loadTestCallConfig reads the escalation file's testCall section. No file
// means the defaults: test calls on, to any number.
func loadTestCallConfig() (paging.TestCallConfig, error) {
	path := os.Getenv("INCIDENT_ESCALATION_CONFIG")
	if path == "" {
		return paging.TestCallConfig{}, nil
	}
	cfg, err := paging.LoadConfig(path)
	if err != nil {
		return paging.TestCallConfig{}, err
	}
	return cfg.TestCall, nil
}

// resolverTeams merges the two ladders' team keys into the one resolver both
// ladders share: the CRE section names the ABTs, the Americas team and the
// heads; the SRE section names the SRE teams. Aliases from either apply to
// both, since an assignment group means the same team whichever ladder asks.
func resolverTeams(cre, sre paging.LadderConfig) paging.TeamKeys {
	teams := cre.Teams
	teams.SRE = sre.Teams.ABTs
	// Which SRE rota pages an incident with no SRE team of its own.
	teams.DefaultRota = sre.Teams.DefaultRota
	teams.DefaultGroups = sre.Teams.DefaultGroups
	if len(sre.Teams.Aliases) > 0 {
		merged := make(map[string]string, len(cre.Teams.Aliases)+len(sre.Teams.Aliases))
		for k, v := range cre.Teams.Aliases {
			merged[k] = v
		}
		for k, v := range sre.Teams.Aliases {
			merged[k] = v
		}
		teams.Aliases = merged
	}
	return teams
}

// applyIncidentRoutes points incident cards, and the paging replies under
// them, at the SRE team rooms the Alert Settings mapping gives each
// assignment group (paging.BuildIncidentRoutes): the mapping wins over
// INCIDENT_CHAT_SPACES, and a group with no room goes to the shared SRE room.
// Logs counts only, never a URL.
func applyIncidentRoutes(sre paging.LadderConfig, chat *notifications.GoogleChatClient, routes *notifications.IncidentRoutes) {
	table := paging.BuildIncidentRoutes(sre, func(c paging.Chat) (string, bool) {
		return paging.ChatWebhookURL(c, chat, os.Getenv)
	})
	chat.SetIncidentRouteSpaces(table.Spaces)
	routes.Set(table.Fanout)
	routes.SetTeamless(table.Teamless)
	routes.SetKnownSRETeam(func(group string) bool { return paging.KnownSRETeam(sre, group) })
	routes.SetSRETeams(func(group string) []string { return paging.SRETeamsForGroup(sre, group) })
	_, fallback := table.Spaces[notifications.IncidentFallbackAudience]
	slog.Info("incident cards follow the Alert Settings group mapping",
		"mappedGroups", table.Mapped, "defaultGroupsFannedOut", len(table.Fanout), "sharedSRERoom", fallback)
	if !fallback {
		slog.Warn("incident cards: the SRE ladder has no shared room (sre.chat), so an incident whose group maps to no team room still gets no card")
	}
}

// acpReactivationCC reads ACP_REACTIVATION_CC, the CC list of the "Back to
// Open state" email, and stops startup when an entry is not an address: the
// email service would reject every send, each one retried and then
// dead-lettered.
func acpReactivationCC() []string {
	cc, err := parseACPReactivationCC(os.Getenv("ACP_REACTIVATION_CC"))
	if err != nil {
		slog.Error("invalid ACP_REACTIVATION_CC", "err", err)
		os.Exit(1)
	}
	return cc
}

// acpInternalEmailDomains reads ACP_INTERNAL_EMAIL_DOMAINS, the domains the
// "Back to Open state" email may go to, and stops startup on an entry that
// is not a domain: matched as a suffix, it could admit the wrong people.
// Empty keeps the dispatcher's default (@wso2.com).
func acpInternalEmailDomains() []string {
	domains, err := parseACPInternalEmailDomains(os.Getenv("ACP_INTERNAL_EMAIL_DOMAINS"))
	if err != nil {
		slog.Error("invalid ACP_INTERNAL_EMAIL_DOMAINS", "err", err)
		os.Exit(1)
	}
	return domains
}

// emailDomainPattern is a bare domain name: dot-separated labels of letters,
// digits and inner hyphens, at least two of them. A URL ("https://...") or a
// port fails it, so it cannot become a suffix that matches nobody.
var emailDomainPattern = regexp.MustCompile(`^(?i)[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+$`)

// parseACPInternalEmailDomains splits ACP_INTERNAL_EMAIL_DOMAINS on commas
// (entries trimmed, empty ones dropped; the leading "@" is optional) and
// refuses an entry that is not a domain name.
func parseACPInternalEmailDomains(raw string) ([]string, error) {
	domains := splitComma(raw)
	for i, d := range domains {
		if !emailDomainPattern.MatchString(strings.TrimPrefix(d, "@")) {
			return nil, fmt.Errorf("entry %d is not a domain like @example.com", i+1)
		}
	}
	return domains, nil
}

// parseACPReactivationCC splits ACP_REACTIVATION_CC on commas (entries
// trimmed, empty ones dropped) and refuses an entry that is not an address,
// naming it by position, never by value.
func parseACPReactivationCC(raw string) ([]string, error) {
	cc := splitComma(raw)
	for i, a := range cc {
		if !events.LooksLikeEmail(a) {
			return nil, fmt.Errorf("entry %d is not an email address", i+1)
		}
	}
	return cc, nil
}
