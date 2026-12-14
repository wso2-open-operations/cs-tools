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

package config

import (
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertqueue/sqs"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/validate"
)

// AlertingVersion is a stage of the move from the v1 alert services (sre-alert-ingestion, sre-alert-core) to the
// alert pipeline in this service.
type AlertingVersion string

// Alerting versions; v1 is the default, so nothing changes until a deployment opts in.
const (
	// AlertingVersionV1 runs the v1 services only: the consumer and processor are off.
	AlertingVersionV1 AlertingVersion = "v1"
	// AlertingVersionHybrid runs the pipeline in shadow: alerts are stored and decided, and the decision is logged
	// (WOULD_*) but no incident is raised.
	AlertingVersionHybrid AlertingVersion = "hybrid"
	// AlertingVersionV2 runs the pipeline live: it raises incidents.
	AlertingVersionV2 AlertingVersion = "v2"
)

// Bounds of the alerting settings.
const (
	maxAlertConsumerConcurrency   = 64
	maxAlertRelatedIncidentWindow = 7 * 24 * time.Hour
	maxAlertSmartGroupWindow      = time.Hour
	minAlertSmartIncidentPoll     = time.Second
	maxAlertSmartIncidentPoll     = 5 * time.Minute
)

// SmartIncidentMode is ALERT_SMART_INCIDENT_MODE: off (default), shadow (windows are analysed and recorded, no
// incident is raised) or on (one incident per group).
type SmartIncidentMode string

// Smart incident modes.
const (
	SmartIncidentModeOff    SmartIncidentMode = "off"
	SmartIncidentModeShadow SmartIncidentMode = "shadow"
	SmartIncidentModeOn     SmartIncidentMode = "on"
)

// AlertConnectionsPerWorker is how many pool connections one alert consumer worker can hold at once: deciding an alert
// holds the fingerprint lock's transaction while the incident create or work note it runs takes another.
const AlertConnectionsPerWorker = 2

// AlertingConfig is the SRE alert pipeline's configuration: the queue consumer, which hands each stored
// alert over through Event Hubs, and the processor that turns it into an incident.
type AlertingConfig struct {
	// AlertingVersion picks which alert pipeline runs (ALERTING_VERSION: v1, hybrid or v2; default v1).
	AlertingVersion AlertingVersion

	// AlertServiceBusConnectionString is a shared access policy's connection string for the Azure gateway's Service
	// Bus namespace (ALERT_SERVICEBUS_CONNECTION_STRING); empty leaves Azure out.
	AlertServiceBusConnectionString string
	// AlertServiceBusPriorityQueues and AlertServiceBusStandardQueues are the queue names of each tier
	// (ALERT_SERVICEBUS_PRIORITY_QUEUES, ALERT_SERVICEBUS_STANDARD_QUEUES, comma-separated).
	AlertServiceBusPriorityQueues []string
	AlertServiceBusStandardQueues []string

	// AlertSQSPriorityQueueURLs and AlertSQSStandardQueueURLs are the SQS standard queue URLs of each tier
	// (ALERT_SQS_PRIORITY_QUEUE_URLS, ALERT_SQS_STANDARD_QUEUE_URLS, comma-separated); none leaves AWS out.
	AlertSQSPriorityQueueURLs []string
	AlertSQSStandardQueueURLs []string
	// AlertSQSDeadLetterQueueURL is where a message that cannot be read or stored goes, with its reason
	// (ALERT_SQS_DEAD_LETTER_QUEUE_URL); required with SQS queues, since nothing else keeps such a message.
	AlertSQSDeadLetterQueueURL string
	// AlertSQSRegion is the queues' region (ALERT_SQS_REGION); empty reads it from the first priority queue URL.
	AlertSQSRegion string
	// AlertSQSAccessKeyID and AlertSQSSecretAccessKey are an IAM user's keys (ALERT_SQS_ACCESS_KEY_ID,
	// ALERT_SQS_SECRET_ACCESS_KEY), set together; empty uses the default AWS credential chain.
	AlertSQSAccessKeyID     string
	AlertSQSSecretAccessKey string

	// AlertConsumerConcurrency is how many queue messages are stored and decided at once (ALERT_CONSUMER_CONCURRENCY, default 8).
	AlertConsumerConcurrency int

	// AlertProcessorCallerID is the "user" UUID alert-born incidents are raised by (ALERT_PROCESSOR_CALLER_ID);
	// required for v2.
	AlertProcessorCallerID string
	// AlertProcessorMaxIncidentAge is how old an open incident may be and still take a new firing alert of its
	// fingerprint (ALERT_PROCESSOR_MAX_INCIDENT_AGE, default 10m, 0 = no limit): one incident per fingerprint for this
	// window. A resolving alert reaches the open incident whatever its age.
	AlertProcessorMaxIncidentAge time.Duration
	// AlertRelatedIncidentWindow is how long after an incident of a fingerprint was resolved (or closed) a firing
	// alert of it opens a new incident linked to it as its parent (ALERT_RELATED_INCIDENT_WINDOW, default 2m, 0 = no
	// link, at most 7 days). It never holds a page back: the new incident pages as any other.
	AlertRelatedIncidentWindow time.Duration
	// AlertSmartGroupWindow is how far either side of an incident's first alert the incident page's deployment panel
	// looks for other alerts of the same service and environment (ALERT_SMART_GROUP_WINDOW, default 2m, at most 1h;
	// 0 lists only alerts received at the same instant). The panel reads stored alerts, so it applies in every version.
	AlertSmartGroupWindow time.Duration

	// AlertSmartIncidentMode turns the smart incident flow on (ALERT_SMART_INCIDENT_MODE: off, shadow or on; default
	// off). The per-alert flow runs unchanged in every mode.
	AlertSmartIncidentMode SmartIncidentMode
	// AlertSmartIncidentPollInterval is how often the worker assigns new alerts to windows and closes a due window
	// (ALERT_SMART_INCIDENT_POLL_INTERVAL, default 15s, 1s to 5m).
	AlertSmartIncidentPollInterval time.Duration
	// AlertSmartIncidentByCall lets a smart incident place calls like any other incident (ALERT_SMART_INCIDENT_BY_CALL:
	// on or off, true or false; default off). Off, its incident.created carries suppressPaging and
	// csm-notification-service places no call. Kept as written (lower case) so Validate can refuse any other value;
	// read it through SmartIncidentsByCall.
	AlertSmartIncidentByCall string
	// AlertSmartIncidentAIURL is csm-ai-integration-service's base URL (ALERT_SMART_INCIDENT_AI_URL); required in shadow
	// and on. The token URL, client id and secret (ALERT_SMART_INCIDENT_AI_TOKEN_URL, _CLIENT_ID, _CLIENT_SECRET) are
	// all or none; none sends no Authorization header (local use).
	AlertSmartIncidentAIURL          string
	AlertSmartIncidentAITokenURL     string
	AlertSmartIncidentAIClientID     string
	AlertSmartIncidentAIClientSecret string
}

func loadAlertingConfig() AlertingConfig {
	return AlertingConfig{
		AlertingVersion:                  AlertingVersion(strings.ToLower(strings.TrimSpace(getEnvOrDefault("ALERTING_VERSION", string(AlertingVersionV1))))),
		AlertServiceBusConnectionString:  strings.TrimSpace(os.Getenv("ALERT_SERVICEBUS_CONNECTION_STRING")),
		AlertServiceBusPriorityQueues:    envList("ALERT_SERVICEBUS_PRIORITY_QUEUES"),
		AlertServiceBusStandardQueues:    envList("ALERT_SERVICEBUS_STANDARD_QUEUES"),
		AlertSQSPriorityQueueURLs:        envList("ALERT_SQS_PRIORITY_QUEUE_URLS"),
		AlertSQSStandardQueueURLs:        envList("ALERT_SQS_STANDARD_QUEUE_URLS"),
		AlertSQSDeadLetterQueueURL:       strings.TrimSpace(os.Getenv("ALERT_SQS_DEAD_LETTER_QUEUE_URL")),
		AlertSQSRegion:                   strings.TrimSpace(os.Getenv("ALERT_SQS_REGION")),
		AlertSQSAccessKeyID:              strings.TrimSpace(os.Getenv("ALERT_SQS_ACCESS_KEY_ID")),
		AlertSQSSecretAccessKey:          os.Getenv("ALERT_SQS_SECRET_ACCESS_KEY"),
		AlertConsumerConcurrency:         envIntInRange("ALERT_CONSUMER_CONCURRENCY", 8, 1, maxAlertConsumerConcurrency),
		AlertProcessorCallerID:           strings.TrimSpace(os.Getenv("ALERT_PROCESSOR_CALLER_ID")),
		AlertProcessorMaxIncidentAge:     envDurationOrOff("ALERT_PROCESSOR_MAX_INCIDENT_AGE", 10*time.Minute),
		AlertRelatedIncidentWindow:       envDurationOrZero("ALERT_RELATED_INCIDENT_WINDOW", 2*time.Minute),
		AlertSmartGroupWindow:            envDurationOrZero("ALERT_SMART_GROUP_WINDOW", 2*time.Minute),
		AlertSmartIncidentMode:           SmartIncidentMode(strings.ToLower(strings.TrimSpace(getEnvOrDefault("ALERT_SMART_INCIDENT_MODE", string(SmartIncidentModeOff))))),
		AlertSmartIncidentPollInterval:   envDurationOrZero("ALERT_SMART_INCIDENT_POLL_INTERVAL", 15*time.Second),
		AlertSmartIncidentByCall:         strings.ToLower(strings.TrimSpace(os.Getenv("ALERT_SMART_INCIDENT_BY_CALL"))),
		AlertSmartIncidentAIURL:          strings.TrimRight(strings.TrimSpace(os.Getenv("ALERT_SMART_INCIDENT_AI_URL")), "/"),
		AlertSmartIncidentAITokenURL:     strings.TrimSpace(os.Getenv("ALERT_SMART_INCIDENT_AI_TOKEN_URL")),
		AlertSmartIncidentAIClientID:     strings.TrimSpace(os.Getenv("ALERT_SMART_INCIDENT_AI_CLIENT_ID")),
		AlertSmartIncidentAIClientSecret: os.Getenv("ALERT_SMART_INCIDENT_AI_CLIENT_SECRET"),
	}
}

// SmartIncidentsEnabled reports whether the smart incident creator runs: a mode other than off, with the pipeline on.
func (c *AlertingConfig) SmartIncidentsEnabled() bool {
	return c.AlertConsumerEnabled() && (c.AlertSmartIncidentMode == SmartIncidentModeShadow || c.AlertSmartIncidentMode == SmartIncidentModeOn)
}

// SmartIncidentsByCall reports whether a smart incident places calls (ALERT_SMART_INCIDENT_BY_CALL on or true).
func (c *AlertingConfig) SmartIncidentsByCall() bool {
	return c.AlertSmartIncidentByCall == "on" || c.AlertSmartIncidentByCall == "true"
}

// envDurationOrZero reads a duration where 0 is a meaningful value. A value that does not parse, or a negative one,
// keeps the default (logged), so a typo never switches the behaviour off.
func envDurationOrZero(key string, def time.Duration) time.Duration {
	v := strings.TrimSpace(os.Getenv(key))
	if v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil || d < 0 {
		slog.Warn("invalid duration configuration value, using the default", "key", key, "value", v, "default", def)
		return def
	}
	return d
}

// envList reads a comma-separated list, trimming each entry and dropping empty ones.
func envList(key string) []string {
	var out []string
	for _, v := range strings.Split(os.Getenv(key), ",") {
		if v = strings.TrimSpace(v); v != "" {
			out = append(out, v)
		}
	}
	return out
}

// AlertConsumerEnabled reports whether the alert pipeline (consumer, processor) runs: in hybrid and v2.
func (c *AlertingConfig) AlertConsumerEnabled() bool {
	return c.AlertingVersion == AlertingVersionHybrid || c.AlertingVersion == AlertingVersionV2
}

// AlertQueuesWithoutPipeline reports whether alert queues are configured while ALERTING_VERSION leaves the pipeline off, so they are never read.
func (c *AlertingConfig) AlertQueuesWithoutPipeline() bool {
	return !c.AlertConsumerEnabled() && (c.HasAlertServiceBus() || c.HasAlertSQS())
}

// AlertProcessorLive reports whether the processor raises incidents (v2); in hybrid it only records what it would do.
func (c *AlertingConfig) AlertProcessorLive() bool {
	return c.AlertingVersion == AlertingVersionV2
}

// HasAlertServiceBus reports whether the consumer receives from Azure Service Bus.
func (c *AlertingConfig) HasAlertServiceBus() bool {
	return c.AlertServiceBusConnectionString != "" || len(c.AlertServiceBusPriorityQueues)+len(c.AlertServiceBusStandardQueues) > 0
}

// HasAlertSQS reports whether the consumer receives from AWS SQS.
func (c *AlertingConfig) HasAlertSQS() bool {
	return len(c.AlertSQSPriorityQueueURLs)+len(c.AlertSQSStandardQueueURLs) > 0
}

// AlertSQSResolvedRegion is ALERT_SQS_REGION, else the region of the first priority queue URL.
func (c *AlertingConfig) AlertSQSResolvedRegion() string {
	if c.AlertSQSRegion != "" {
		return c.AlertSQSRegion
	}
	for _, u := range append(append([]string{}, c.AlertSQSPriorityQueueURLs...), c.AlertSQSStandardQueueURLs...) {
		if r := sqs.RegionOf(u); r != "" {
			return r
		}
	}
	return ""
}

// validateAlerting refuses a hybrid or v2 deployment that could not run the whole pipeline. v1 checks only the
// deployment panel's window, which every version uses.
func (c *Config) validateAlerting() error {
	if c.AlertSmartGroupWindow > maxAlertSmartGroupWindow {
		return fmt.Errorf("ALERT_SMART_GROUP_WINDOW (%s) must be at most %s", c.AlertSmartGroupWindow, maxAlertSmartGroupWindow)
	}
	switch c.AlertingVersion {
	case "", AlertingVersionV1:
	case AlertingVersionHybrid, AlertingVersionV2:
	default:
		return fmt.Errorf("ALERTING_VERSION must be v1, hybrid or v2, got %q", c.AlertingVersion)
	}
	if err := c.validateSmartIncidents(); err != nil {
		return err
	}
	if !c.AlertConsumerEnabled() {
		return nil
	}
	if !c.HasDatabase() {
		return fmt.Errorf("ALERTING_VERSION %s needs DB_USER, DB_PASSWORD and DB_NAME: alerts are stored in the database", c.AlertingVersion)
	}
	if c.IncidentDefaultServiceID == "" {
		return fmt.Errorf("ALERTING_VERSION %s needs INCIDENT_DEFAULT_SERVICE_ID, the service an incident gets when its alert names none", c.AlertingVersion)
	}
	if !c.HasAlertServiceBus() && !c.HasAlertSQS() {
		return fmt.Errorf("ALERTING_VERSION %s needs Azure Service Bus (ALERT_SERVICEBUS_*), AWS SQS (ALERT_SQS_*), or both", c.AlertingVersion)
	}
	if c.HasAlertServiceBus() {
		if err := c.validateAlertServiceBus(); err != nil {
			return err
		}
	}
	if c.HasAlertSQS() {
		if err := c.validateAlertSQS(); err != nil {
			return err
		}
	}
	// The consumer's workers share the pool with API traffic, so together they must leave room.
	if used := AlertConnectionsPerWorker * c.AlertConsumerConcurrency; int64(used) >= int64(c.DBPoolMaxConns) {
		return fmt.Errorf("%d connections per ALERT_CONSUMER_CONCURRENCY worker (%d) must stay below DB_POOL_MAX_CONNS (%d)",
			AlertConnectionsPerWorker, c.AlertConsumerConcurrency, c.DBPoolMaxConns)
	}
	if c.AlertRelatedIncidentWindow > maxAlertRelatedIncidentWindow {
		return fmt.Errorf("ALERT_RELATED_INCIDENT_WINDOW (%s) must be at most %s", c.AlertRelatedIncidentWindow, maxAlertRelatedIncidentWindow)
	}
	if c.AlertingVersion == AlertingVersionV2 && c.AlertProcessorCallerID == "" {
		return fmt.Errorf("ALERTING_VERSION v2 needs ALERT_PROCESSOR_CALLER_ID, the user its incidents are raised by")
	}
	if v := c.AlertProcessorCallerID; v != "" && !validate.IsUUID(v) {
		return fmt.Errorf("ALERT_PROCESSOR_CALLER_ID %q is not a valid UUID", v)
	}
	return nil
}

// validateSmartIncidents checks the smart incident flow. Off checks nothing else. shadow needs the pipeline (hybrid or
// v2), on needs it live (v2); both need a window to group by and the AI service.
func (c *Config) validateSmartIncidents() error {
	switch c.AlertSmartIncidentByCall {
	case "", "off", "false", "on", "true":
	default:
		return fmt.Errorf("ALERT_SMART_INCIDENT_BY_CALL must be on or off (or true or false), got %q", c.AlertSmartIncidentByCall)
	}
	switch c.AlertSmartIncidentMode {
	case "", SmartIncidentModeOff:
		return nil
	case SmartIncidentModeShadow, SmartIncidentModeOn:
	default:
		return fmt.Errorf("ALERT_SMART_INCIDENT_MODE must be off, shadow or on, got %q", c.AlertSmartIncidentMode)
	}
	if !c.AlertConsumerEnabled() {
		return fmt.Errorf("ALERT_SMART_INCIDENT_MODE %s needs ALERTING_VERSION hybrid or v2: it groups the pipeline's alerts", c.AlertSmartIncidentMode)
	}
	if c.AlertSmartIncidentMode == SmartIncidentModeOn && c.AlertingVersion != AlertingVersionV2 {
		return fmt.Errorf("ALERT_SMART_INCIDENT_MODE on needs ALERTING_VERSION v2: hybrid raises no incident; use shadow")
	}
	if c.AlertSmartGroupWindow <= 0 {
		return fmt.Errorf("ALERT_SMART_INCIDENT_MODE %s needs ALERT_SMART_GROUP_WINDOW above 0: it is the window alerts are grouped in", c.AlertSmartIncidentMode)
	}
	if p := c.AlertSmartIncidentPollInterval; p < minAlertSmartIncidentPoll || p > maxAlertSmartIncidentPoll {
		return fmt.Errorf("ALERT_SMART_INCIDENT_POLL_INTERVAL (%s) must be from %s to %s", p, minAlertSmartIncidentPoll, maxAlertSmartIncidentPoll)
	}
	if c.AlertSmartIncidentAIURL == "" {
		return fmt.Errorf("ALERT_SMART_INCIDENT_MODE %s needs ALERT_SMART_INCIDENT_AI_URL, csm-ai-integration-service's base URL", c.AlertSmartIncidentMode)
	}
	set := 0
	for _, v := range []string{c.AlertSmartIncidentAITokenURL, c.AlertSmartIncidentAIClientID, c.AlertSmartIncidentAIClientSecret} {
		if v != "" {
			set++
		}
	}
	if set != 0 && set != 3 {
		return fmt.Errorf("ALERT_SMART_INCIDENT_AI_TOKEN_URL, ALERT_SMART_INCIDENT_AI_CLIENT_ID and ALERT_SMART_INCIDENT_AI_CLIENT_SECRET must be set together or not at all")
	}
	// With credentials, the client secret goes to the token URL and a bearer token to the AI URL: both must be https.
	// Plain http is only for a local stack with none.
	credentials := set == 3
	if err := checkSmartIncidentURL("ALERT_SMART_INCIDENT_AI_URL", c.AlertSmartIncidentAIURL, credentials); err != nil {
		return err
	}
	if credentials {
		if err := checkSmartIncidentURL("ALERT_SMART_INCIDENT_AI_TOKEN_URL", c.AlertSmartIncidentAITokenURL, true); err != nil {
			return err
		}
	}
	return nil
}

// checkSmartIncidentURL refuses a value that is not an absolute http(s) URL with a host, and plain http when
// credentials are sent. The value is not quoted: a URL may carry a token in its query.
func checkSmartIncidentURL(name, raw string, credentials bool) error {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" {
		return fmt.Errorf("%s must be an http(s) URL with a host", name)
	}
	if credentials && u.Scheme != "https" {
		return fmt.Errorf("%s must be https when ALERT_SMART_INCIDENT_AI_CLIENT_ID and _CLIENT_SECRET are set: the secret and the token must not cross the network in clear", name)
	}
	return nil
}

// validateAlertServiceBus needs the connection string and at least one queue per tier, no queue twice (Service Bus
// names ignore case). The connection string is never quoted: it holds the key.
func (c *Config) validateAlertServiceBus() error {
	cs := c.AlertServiceBusConnectionString
	if cs == "" {
		return fmt.Errorf("ALERT_SERVICEBUS_*_QUEUES are set without ALERT_SERVICEBUS_CONNECTION_STRING")
	}
	if !strings.Contains(cs, "Endpoint=sb://") || !strings.Contains(cs, "SharedAccessKeyName=") || !strings.Contains(cs, "SharedAccessKey=") {
		return fmt.Errorf("ALERT_SERVICEBUS_CONNECTION_STRING must be a shared access policy's connection string (Endpoint=sb://...;SharedAccessKeyName=...;SharedAccessKey=...)")
	}
	if len(c.AlertServiceBusPriorityQueues) == 0 || len(c.AlertServiceBusStandardQueues) == 0 {
		return fmt.Errorf("ALERT_SERVICEBUS_PRIORITY_QUEUES and ALERT_SERVICEBUS_STANDARD_QUEUES each need at least one queue")
	}
	seen := map[string]bool{}
	for _, q := range append(append([]string{}, c.AlertServiceBusPriorityQueues...), c.AlertServiceBusStandardQueues...) {
		key := strings.ToLower(q)
		if seen[key] {
			return fmt.Errorf("Service Bus queue %q is listed more than once across ALERT_SERVICEBUS_PRIORITY_QUEUES and ALERT_SERVICEBUS_STANDARD_QUEUES", q)
		}
		seen[key] = true
	}
	return nil
}

// validateAlertSQS needs at least one queue per tier, no queue twice, every queue in one known region, and the
// access keys set together.
func (c *Config) validateAlertSQS() error {
	if len(c.AlertSQSPriorityQueueURLs) == 0 || len(c.AlertSQSStandardQueueURLs) == 0 {
		return fmt.Errorf("ALERT_SQS_PRIORITY_QUEUE_URLS and ALERT_SQS_STANDARD_QUEUE_URLS each need at least one queue")
	}
	region := c.AlertSQSResolvedRegion()
	if region == "" {
		return fmt.Errorf("the SQS queue URLs name no region; set ALERT_SQS_REGION")
	}
	seen := map[string]bool{}
	for _, u := range append(append([]string{}, c.AlertSQSPriorityQueueURLs...), c.AlertSQSStandardQueueURLs...) {
		if seen[u] {
			return fmt.Errorf("SQS queue %q is listed more than once across ALERT_SQS_PRIORITY_QUEUE_URLS and ALERT_SQS_STANDARD_QUEUE_URLS", u)
		}
		seen[u] = true
		if r := sqs.RegionOf(u); r != "" && r != region {
			return fmt.Errorf("SQS queue %q is in %s, not %s: every alert queue must be in one region", u, r, region)
		}
	}
	if (c.AlertSQSAccessKeyID == "") != (c.AlertSQSSecretAccessKey == "") {
		return fmt.Errorf("ALERT_SQS_ACCESS_KEY_ID and ALERT_SQS_SECRET_ACCESS_KEY must be set together")
	}
	// An unreadable message is dead-lettered, not stored; without a dead-letter queue it would only be given back.
	if c.AlertSQSDeadLetterQueueURL == "" {
		return fmt.Errorf("ALERT_SQS_DEAD_LETTER_QUEUE_URL is required with SQS queues: a message that cannot be read or stored is sent there")
	}
	if seen[c.AlertSQSDeadLetterQueueURL] {
		return fmt.Errorf("ALERT_SQS_DEAD_LETTER_QUEUE_URL %q is also an alert queue", c.AlertSQSDeadLetterQueueURL)
	}
	return nil
}
