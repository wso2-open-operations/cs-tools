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
	"slices"
	"strings"
	"testing"
	"time"
)

const testAlertServiceBusConnectionString = "Endpoint=sb://sbns-example.servicebus.windows.net/;SharedAccessKeyName=listen;SharedAccessKey=a2V5"

// alertingConfig is a complete hybrid configuration with both clouds.
func alertingConfig() Config {
	c := baseValidConfig()
	c.DBPoolMaxConns = 20
	c.IncidentDefaultServiceID = "00000000-0000-4000-8000-000000000001"
	c.AlertingConfig = AlertingConfig{
		AlertingVersion:                 AlertingVersionHybrid,
		AlertServiceBusConnectionString: testAlertServiceBusConnectionString,
		AlertServiceBusPriorityQueues:   []string{"priority-queue"},
		AlertServiceBusStandardQueues:   []string{"standard-queue"},
		AlertSQSPriorityQueueURLs:       []string{"https://sqs.us-east-1.amazonaws.com/000000000000/alert-priority"},
		AlertSQSStandardQueueURLs:       []string{"https://sqs.us-east-1.amazonaws.com/000000000000/alert-standard"},
		AlertSQSDeadLetterQueueURL:      "https://sqs.us-east-1.amazonaws.com/000000000000/alert-dlq",
		AlertConsumerConcurrency:        8,
		AlertProcessorCallerID:          "00000000-0000-4000-8000-000000000002",
		AlertProcessorMaxIncidentAge:    10 * time.Minute,
		AlertSmartGroupWindow:           2 * time.Minute,
	}
	return c
}

// smartIncidents turns the smart incident flow on in the given mode with a complete configuration.
func smartIncidents(mode SmartIncidentMode) func(c *Config) {
	return func(c *Config) {
		c.AlertSmartIncidentMode = mode
		c.AlertSmartIncidentPollInterval = 15 * time.Second
		c.AlertSmartIncidentAIURL = "http://ai.example:8080"
	}
}

func TestConfig_ValidateAlerting(t *testing.T) {
	tests := []struct {
		name    string
		change  func(c *Config)
		wantErr string
	}{
		{name: "complete", change: func(*Config) {}},
		{name: "v1 ignores everything else", change: func(c *Config) { c.AlertingConfig = AlertingConfig{AlertingVersion: AlertingVersionV1} }},
		// The deployment panel reads stored alerts in every version, so its window is checked under v1 too.
		{name: "v1 with a smart group window over 1h", change: func(c *Config) {
			c.AlertingConfig = AlertingConfig{AlertingVersion: AlertingVersionV1, AlertSmartGroupWindow: 2 * time.Hour}
		}, wantErr: "ALERT_SMART_GROUP_WINDOW"},
		{name: "a smart group window of 0", change: func(c *Config) { c.AlertSmartGroupWindow = 0 }},
		{name: "a smart group window of 1h", change: func(c *Config) { c.AlertSmartGroupWindow = time.Hour }},
		{name: "a smart group window over 1h", change: func(c *Config) { c.AlertSmartGroupWindow = time.Hour + time.Second }, wantErr: "ALERT_SMART_GROUP_WINDOW"},
		{name: "unknown version", change: func(c *Config) { c.AlertingVersion = "v3" }, wantErr: "ALERTING_VERSION must be"},
		{name: "no database", change: func(c *Config) { c.DBUser, c.DBPassword, c.DBName = "", "", "" }, wantErr: "DB_USER"},
		{name: "no default service", change: func(c *Config) { c.IncidentDefaultServiceID = "" }, wantErr: "INCIDENT_DEFAULT_SERVICE_ID"},
		{name: "no cloud", change: func(c *Config) {
			c.AlertServiceBusConnectionString, c.AlertServiceBusPriorityQueues, c.AlertServiceBusStandardQueues = "", nil, nil
			c.AlertSQSPriorityQueueURLs, c.AlertSQSStandardQueueURLs = nil, nil
		}, wantErr: "needs Azure Service Bus"},
		{name: "Service Bus only", change: func(c *Config) { c.AlertSQSPriorityQueueURLs, c.AlertSQSStandardQueueURLs = nil, nil }},
		{name: "SQS only", change: func(c *Config) {
			c.AlertServiceBusConnectionString, c.AlertServiceBusPriorityQueues, c.AlertServiceBusStandardQueues = "", nil, nil
		}},
		{name: "Service Bus queues without a connection string", change: func(c *Config) { c.AlertServiceBusConnectionString = "" }, wantErr: "without ALERT_SERVICEBUS_CONNECTION_STRING"},
		{name: "not a connection string", change: func(c *Config) { c.AlertServiceBusConnectionString = "sbns-example" }, wantErr: "shared access policy"},
		{name: "a Service Bus tier with no queue", change: func(c *Config) { c.AlertServiceBusStandardQueues = nil }, wantErr: "each need at least one queue"},
		{name: "a Service Bus queue twice, in another case", change: func(c *Config) {
			c.AlertServiceBusStandardQueues = []string{"Priority-Queue"}
		}, wantErr: "more than once"},
		{name: "an SQS tier with no queue", change: func(c *Config) { c.AlertSQSStandardQueueURLs = nil }, wantErr: "each need at least one queue"},
		{name: "an SQS queue twice", change: func(c *Config) { c.AlertSQSStandardQueueURLs = c.AlertSQSPriorityQueueURLs }, wantErr: "more than once"},
		{name: "SQS queues in two regions", change: func(c *Config) {
			c.AlertSQSStandardQueueURLs = []string{"https://sqs.eu-west-1.amazonaws.com/000000000000/alert-standard"}
		}, wantErr: "one region"},
		{name: "SQS URLs with no region", change: func(c *Config) {
			c.AlertSQSPriorityQueueURLs = []string{"http://localstack:4566/000000000000/p"}
			c.AlertSQSStandardQueueURLs = []string{"http://localstack:4566/000000000000/s"}
		}, wantErr: "ALERT_SQS_REGION"},
		{name: "SQS URLs with no region and ALERT_SQS_REGION", change: func(c *Config) {
			c.AlertSQSPriorityQueueURLs = []string{"http://localstack:4566/000000000000/p"}
			c.AlertSQSStandardQueueURLs = []string{"http://localstack:4566/000000000000/s"}
			c.AlertSQSRegion = "us-east-1"
		}},
		{name: "one SQS key without the other", change: func(c *Config) { c.AlertSQSAccessKeyID = "AKIAEXAMPLE" }, wantErr: "set together"},
		{name: "SQS without a dead-letter queue", change: func(c *Config) { c.AlertSQSDeadLetterQueueURL = "" }, wantErr: "ALERT_SQS_DEAD_LETTER_QUEUE_URL"},
		{name: "a dead-letter queue that is an alert queue", change: func(c *Config) { c.AlertSQSDeadLetterQueueURL = c.AlertSQSStandardQueueURLs[0] }, wantErr: "also an alert queue"},
		{name: "Service Bus alone needs no SQS dead-letter queue", change: func(c *Config) {
			c.AlertSQSPriorityQueueURLs, c.AlertSQSStandardQueueURLs, c.AlertSQSDeadLetterQueueURL = nil, nil, ""
		}},
		{name: "the workers take the whole pool", change: func(c *Config) { c.AlertConsumerConcurrency = 10 }, wantErr: "DB_POOL_MAX_CONNS"},
		{name: "the workers leave room in the pool", change: func(c *Config) { c.AlertConsumerConcurrency = 9 }},
		{name: "a related incident window of 7 days", change: func(c *Config) { c.AlertRelatedIncidentWindow = 7 * 24 * time.Hour }},
		{name: "a related incident window over 7 days", change: func(c *Config) { c.AlertRelatedIncidentWindow = 7*24*time.Hour + time.Second }, wantErr: "ALERT_RELATED_INCIDENT_WINDOW"},
		{name: "v2 without a caller", change: func(c *Config) { c.AlertingVersion = AlertingVersionV2; c.AlertProcessorCallerID = "" }, wantErr: "ALERT_PROCESSOR_CALLER_ID"},
		{name: "hybrid without a caller", change: func(c *Config) { c.AlertProcessorCallerID = "" }},
		{name: "caller that is not a UUID", change: func(c *Config) { c.AlertProcessorCallerID = "alert-core" }, wantErr: "not a valid UUID"},
		// Smart incidents.
		{name: "smart incidents off by default", change: func(c *Config) { c.AlertSmartIncidentMode = "" }},
		{name: "smart incidents shadow under hybrid", change: smartIncidents(SmartIncidentModeShadow)},
		{name: "smart incidents on under v2", change: func(c *Config) { c.AlertingVersion = AlertingVersionV2; smartIncidents(SmartIncidentModeOn)(c) }},
		{name: "smart incidents on under hybrid", change: smartIncidents(SmartIncidentModeOn), wantErr: "needs ALERTING_VERSION v2"},
		{name: "smart incidents shadow under v1", change: func(c *Config) {
			c.AlertingConfig = AlertingConfig{AlertingVersion: AlertingVersionV1}
			smartIncidents(SmartIncidentModeShadow)(c)
		}, wantErr: "needs ALERTING_VERSION hybrid or v2"},
		{name: "an unknown smart incident mode", change: func(c *Config) { c.AlertSmartIncidentMode = "live" }, wantErr: "must be off, shadow or on"},
		{name: "smart incidents by call", change: func(c *Config) {
			c.AlertingVersion = AlertingVersionV2
			smartIncidents(SmartIncidentModeOn)(c)
			c.AlertSmartIncidentByCall = "true"
		}},
		{name: "a by-call value that is neither on nor off", change: func(c *Config) {
			smartIncidents(SmartIncidentModeShadow)(c)
			c.AlertSmartIncidentByCall = "yes"
		}, wantErr: "ALERT_SMART_INCIDENT_BY_CALL must be on or off"},
		{name: "a by-call value that is neither on nor off, smart incidents off", change: func(c *Config) {
			c.AlertSmartIncidentByCall = "1"
		}, wantErr: "ALERT_SMART_INCIDENT_BY_CALL must be on or off"},
		{name: "smart incidents with no window", change: func(c *Config) {
			smartIncidents(SmartIncidentModeShadow)(c)
			c.AlertSmartGroupWindow = 0
		}, wantErr: "ALERT_SMART_GROUP_WINDOW above 0"},
		{name: "smart incidents with no AI URL", change: func(c *Config) {
			smartIncidents(SmartIncidentModeShadow)(c)
			c.AlertSmartIncidentAIURL = ""
		}, wantErr: "ALERT_SMART_INCIDENT_AI_URL"},
		{name: "smart incidents with an AI URL that is not http", change: func(c *Config) {
			smartIncidents(SmartIncidentModeShadow)(c)
			c.AlertSmartIncidentAIURL = "ai-service:8080"
		}, wantErr: "http(s) URL"},
		{name: "smart incidents with a poll interval under 1s", change: func(c *Config) {
			smartIncidents(SmartIncidentModeShadow)(c)
			c.AlertSmartIncidentPollInterval = 0
		}, wantErr: "ALERT_SMART_INCIDENT_POLL_INTERVAL"},
		{name: "smart incidents with part of the AI credentials", change: func(c *Config) {
			smartIncidents(SmartIncidentModeShadow)(c)
			c.AlertSmartIncidentAIClientID = "client"
		}, wantErr: "set together"},
		{name: "smart incidents with all the AI credentials", change: func(c *Config) {
			smartIncidents(SmartIncidentModeShadow)(c)
			c.AlertSmartIncidentAIURL = "https://ai.example"
			c.AlertSmartIncidentAITokenURL, c.AlertSmartIncidentAIClientID, c.AlertSmartIncidentAIClientSecret = "https://sts.example/token", "client", "secret"
		}},
		{name: "smart incidents with credentials and a plain http AI URL", change: func(c *Config) {
			smartIncidents(SmartIncidentModeShadow)(c)
			c.AlertSmartIncidentAITokenURL, c.AlertSmartIncidentAIClientID, c.AlertSmartIncidentAIClientSecret = "https://sts.example/token", "client", "secret"
		}, wantErr: "ALERT_SMART_INCIDENT_AI_URL must be https"},
		{name: "smart incidents with credentials and a plain http token URL", change: func(c *Config) {
			smartIncidents(SmartIncidentModeShadow)(c)
			c.AlertSmartIncidentAIURL = "https://ai.example"
			c.AlertSmartIncidentAITokenURL, c.AlertSmartIncidentAIClientID, c.AlertSmartIncidentAIClientSecret = "http://sts.example/token", "client", "secret"
		}, wantErr: "ALERT_SMART_INCIDENT_AI_TOKEN_URL must be https"},
		{name: "smart incidents with credentials and a token URL with no host", change: func(c *Config) {
			smartIncidents(SmartIncidentModeShadow)(c)
			c.AlertSmartIncidentAIURL = "https://ai.example"
			c.AlertSmartIncidentAITokenURL, c.AlertSmartIncidentAIClientID, c.AlertSmartIncidentAIClientSecret = "https:///token", "client", "secret"
		}, wantErr: "ALERT_SMART_INCIDENT_AI_TOKEN_URL must be an http(s) URL with a host"},
		{name: "smart incidents with an AI URL that is only a scheme", change: func(c *Config) {
			smartIncidents(SmartIncidentModeShadow)(c)
			c.AlertSmartIncidentAIURL = "https://"
		}, wantErr: "ALERT_SMART_INCIDENT_AI_URL must be an http(s) URL with a host"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := alertingConfig()
			tt.change(&c)
			err := c.validateAlerting()
			if tt.wantErr == "" && err != nil {
				t.Fatalf("validateAlerting() = %v, want nil", err)
			}
			if tt.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("validateAlerting() = %v, want an error mentioning %q", err, tt.wantErr)
			}
			if err != nil && strings.Contains(err.Error(), "a2V5") {
				t.Fatalf("the error quotes the Service Bus key: %v", err)
			}
		})
	}
}

func TestAlertQueuesWithoutPipeline(t *testing.T) {
	tests := []struct {
		name   string
		change func(c *AlertingConfig)
		want   bool
	}{
		{name: "hybrid runs the pipeline", change: func(*AlertingConfig) {}},
		{name: "v2 runs the pipeline", change: func(c *AlertingConfig) { c.AlertingVersion = AlertingVersionV2 }},
		{name: "v1 with queues", change: func(c *AlertingConfig) { c.AlertingVersion = AlertingVersionV1 }, want: true},
		{name: "unset version with Service Bus only", change: func(c *AlertingConfig) {
			c.AlertingVersion = ""
			c.AlertSQSPriorityQueueURLs, c.AlertSQSStandardQueueURLs = nil, nil
		}, want: true},
		{name: "v1 with SQS only", change: func(c *AlertingConfig) {
			c.AlertingVersion = AlertingVersionV1
			c.AlertServiceBusConnectionString, c.AlertServiceBusPriorityQueues, c.AlertServiceBusStandardQueues = "", nil, nil
		}, want: true},
		{name: "v1 with no queues", change: func(c *AlertingConfig) { *c = AlertingConfig{AlertingVersion: AlertingVersionV1} }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := alertingConfig()
			tt.change(&c.AlertingConfig)
			if got := c.AlertQueuesWithoutPipeline(); got != tt.want {
				t.Fatalf("AlertQueuesWithoutPipeline() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestLoad_AlertingDefaults(t *testing.T) {
	for _, key := range []string{"ALERTING_VERSION", "ALERT_CONSUMER_CONCURRENCY", "ALERT_PROCESSOR_MAX_INCIDENT_AGE", "ALERT_RELATED_INCIDENT_WINDOW", "ALERT_SMART_GROUP_WINDOW"} {
		t.Setenv(key, "")
	}
	c := Load()
	if c.AlertingVersion != AlertingVersionV1 || c.AlertConsumerEnabled() || c.AlertProcessorLive() {
		t.Errorf("version %q (enabled %v, live %v), want v1 with the pipeline off", c.AlertingVersion, c.AlertConsumerEnabled(), c.AlertProcessorLive())
	}
	if c.AlertConsumerConcurrency != 8 || c.AlertProcessorMaxIncidentAge != 10*time.Minute {
		t.Errorf("defaults = %d, %s; want 8 and 10m", c.AlertConsumerConcurrency, c.AlertProcessorMaxIncidentAge)
	}
	if c.AlertRelatedIncidentWindow != 2*time.Minute {
		t.Errorf("related incident window %s, want 2m", c.AlertRelatedIncidentWindow)
	}
	if c.AlertSmartGroupWindow != 2*time.Minute {
		t.Errorf("smart group window %s, want 2m", c.AlertSmartGroupWindow)
	}
}

func TestLoad_AlertSmartGroupWindow(t *testing.T) {
	t.Setenv("ALERT_SMART_GROUP_WINDOW", "90s")
	if c := Load(); c.AlertSmartGroupWindow != 90*time.Second {
		t.Errorf("smart group window %s, want 90s", c.AlertSmartGroupWindow)
	}
	t.Setenv("ALERT_SMART_GROUP_WINDOW", "two minutes")
	if c := Load(); c.AlertSmartGroupWindow != 2*time.Minute {
		t.Errorf("smart group window %s for a value that does not parse, want the default 2m", c.AlertSmartGroupWindow)
	}
}

func TestLoad_AlertingSettings(t *testing.T) {
	t.Setenv("ALERTING_VERSION", " V2 ")
	t.Setenv("ALERT_SERVICEBUS_PRIORITY_QUEUES", " p1 , ,p2")
	t.Setenv("ALERT_SQS_STANDARD_QUEUE_URLS", "https://sqs.ap-south-1.amazonaws.com/000000000000/s")
	t.Setenv("ALERT_PROCESSOR_MAX_INCIDENT_AGE", "0")
	t.Setenv("ALERT_RELATED_INCIDENT_WINDOW", "0")
	c := Load()
	if c.AlertRelatedIncidentWindow != 0 {
		t.Errorf("related incident window %s, want 0 (no link)", c.AlertRelatedIncidentWindow)
	}
	if c.AlertingVersion != AlertingVersionV2 || !c.AlertConsumerEnabled() || !c.AlertProcessorLive() {
		t.Errorf("version %q, want v2 enabled and live", c.AlertingVersion)
	}
	if !slices.Equal(c.AlertServiceBusPriorityQueues, []string{"p1", "p2"}) {
		t.Errorf("priority queues = %q, want the trimmed, non-empty names", c.AlertServiceBusPriorityQueues)
	}
	if c.AlertSQSResolvedRegion() != "ap-south-1" {
		t.Errorf("SQS region = %q, want ap-south-1 from the URL", c.AlertSQSResolvedRegion())
	}
	if c.AlertProcessorMaxIncidentAge != 0 {
		t.Errorf("max incident age %s, want 0 (no limit)", c.AlertProcessorMaxIncidentAge)
	}
}

func TestLoad_SmartIncidentDefaults(t *testing.T) {
	for _, key := range []string{"ALERT_SMART_INCIDENT_MODE", "ALERT_SMART_INCIDENT_POLL_INTERVAL", "ALERT_SMART_INCIDENT_BY_CALL", "ALERT_SMART_INCIDENT_AI_URL"} {
		t.Setenv(key, "")
	}
	c := Load()
	if c.AlertSmartIncidentMode != SmartIncidentModeOff || c.SmartIncidentsEnabled() {
		t.Errorf("mode %q (enabled %v), want off", c.AlertSmartIncidentMode, c.SmartIncidentsEnabled())
	}
	if c.AlertSmartIncidentPollInterval != 15*time.Second || c.SmartIncidentsByCall() {
		t.Errorf("poll %s, by call %v; want 15s and no calls", c.AlertSmartIncidentPollInterval, c.SmartIncidentsByCall())
	}
}

// ALERT_SMART_INCIDENT_BY_CALL takes on or off, and true or false; anything else is refused at validation. The old
// ALERT_SMART_INCIDENT_PAGE is not read any more.
func TestLoad_SmartIncidentByCall(t *testing.T) {
	for _, tt := range []struct {
		value string
		want  bool
	}{
		{"", false}, {"off", false}, {"OFF", false}, {"false", false}, {" False ", false},
		{"on", true}, {" On ", true}, {"true", true}, {"TRUE", true},
	} {
		t.Run(tt.value, func(t *testing.T) {
			t.Setenv("ALERT_SMART_INCIDENT_BY_CALL", tt.value)
			c := Load()
			if got := c.SmartIncidentsByCall(); got != tt.want {
				t.Errorf("by call %v for %q, want %v", got, tt.value, tt.want)
			}
		})
	}
	t.Run("the old ALERT_SMART_INCIDENT_PAGE is not read", func(t *testing.T) {
		t.Setenv("ALERT_SMART_INCIDENT_BY_CALL", "")
		t.Setenv("ALERT_SMART_INCIDENT_PAGE", "true")
		if c := Load(); c.SmartIncidentsByCall() {
			t.Error("ALERT_SMART_INCIDENT_PAGE=true placed calls; only ALERT_SMART_INCIDENT_BY_CALL may")
		}
	})
}

func TestLoad_SmartIncidentSettings(t *testing.T) {
	t.Setenv("ALERTING_VERSION", "v2")
	t.Setenv("ALERT_SMART_INCIDENT_MODE", " ON ")
	t.Setenv("ALERT_SMART_INCIDENT_POLL_INTERVAL", "5s")
	t.Setenv("ALERT_SMART_INCIDENT_BY_CALL", " ON ")
	t.Setenv("ALERT_SMART_INCIDENT_AI_URL", " http://ai:8080/ ")
	c := Load()
	if c.AlertSmartIncidentMode != SmartIncidentModeOn || !c.SmartIncidentsEnabled() {
		t.Errorf("mode %q (enabled %v), want on", c.AlertSmartIncidentMode, c.SmartIncidentsEnabled())
	}
	if c.AlertSmartIncidentPollInterval != 5*time.Second || !c.SmartIncidentsByCall() {
		t.Errorf("poll %s, by call %v; want 5s and calls", c.AlertSmartIncidentPollInterval, c.SmartIncidentsByCall())
	}
	if c.AlertSmartIncidentAIURL != "http://ai:8080" {
		t.Errorf("AI URL %q, want it trimmed, without the trailing slash", c.AlertSmartIncidentAIURL)
	}
}
