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

package service

// The rules alert-core (integrations/sre-alert-core-service) uses to turn an alert into a CSM incident, copied so an
// incident the alert processor raises looks exactly like one alert-core raised: severity, impact and urgency
// (internal/model), category, subject, contact type, correlation tag, creation note (internal/notify) and the work note
// of a repeat (model.BuildWorkNote, rolled up here when several arrive between notes). Keep the two
// copies in step until alert-core is retired. Alert mute rules are not applied yet (phase 2).

import (
	"fmt"
	"html"
	"net/url"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertsource/model"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// alertSeverities maps a severity label to alert-core's 0-5 scale.
var alertSeverities = map[string]int{
	"critical": 1,
	"major":    2,
	"minor":    3,
	"warning":  4,
	"ok":       5,
	"clear":    0,
}

// alertSeverity is the label's level; an unknown label counts as critical (1), so a typo pages rather than hides.
func alertSeverity(label string) (level int, recognized bool) {
	if n, ok := alertSeverities[strings.ToLower(strings.TrimSpace(label))]; ok {
		return n, true
	}
	return 1, false
}

// alertIsResolving reports whether a severity level is a recovery signal (OK or Clear).
func alertIsResolving(level int) bool {
	return level == 5 || level == 0
}

// alertImpactUrgency maps a severity level to the incident's impact and urgency.
func alertImpactUrgency(level int) (domain.IncidentImpact, domain.IncidentUrgency) {
	switch level {
	case 2:
		return "MEDIUM", "HIGH"
	case 3:
		return "MEDIUM", "MEDIUM"
	case 4:
		return "MEDIUM", "LOW"
	case 5:
		return "LOW", "LOW"
	default:
		return "HIGH", "HIGH"
	}
}

// alertIncidentCategory is SECURITY or INQUIRY when the alert says so, else SERVICE_INTERRUPTION.
func alertIncidentCategory(category string) domain.IncidentCategory {
	switch strings.ToLower(strings.TrimSpace(category)) {
	case "security":
		return "SECURITY"
	case "inquiry":
		return "INQUIRY"
	default:
		return "SERVICE_INTERRUPTION"
	}
}

// alertIncidentSubject is the metric name, or the service when the alert has no metric name.
func alertIncidentSubject(a model.Alert) string {
	if a.MetricName != "" {
		return a.MetricName
	}
	return a.Service
}

// alertContactTypes maps a normalised source to its incident contact type; other sources send none.
var alertContactTypes = map[string]domain.IncidentContactType{
	"azure":             "AZURE",
	"azuremonitor":      "AZURE",
	"site24x7":          "SITE_247",
	"site247":           "SITE_247",
	"sentinel":          "SENTINEL",
	"azuresentinel":     "SENTINEL",
	"microsoftsentinel": "SENTINEL",
}

// alertContactType returns the contact type for an alert source, or nil.
func alertContactType(source string) *domain.IncidentContactType {
	var b strings.Builder
	for _, r := range strings.ToLower(source) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	if ct, ok := alertContactTypes[b.String()]; ok {
		return &ct
	}
	return nil
}

// alertTagPrefix is the start of every correlation tag of a fingerprint, which finds its incidents.
func alertTagPrefix(fingerprint string) string {
	return "[fp:" + fingerprint[:min(len(fingerprint), 12)] + ":"
}

// alertCorrelationTag is alert-core's correlation id: the fingerprint's first 12 characters and the first alert's
// arrival in milliseconds. The same alert always gives the same tag, so a retried create finds the first one.
func alertCorrelationTag(fingerprint string, firstSeen time.Time) string {
	return fmt.Sprintf("%s%d]", alertTagPrefix(fingerprint), firstSeen.UnixMilli())
}

// alertCreationNote is the work note an incident is created with, in the shape of the duplicate note: the alert, linked to
// its portal page, with its metric and source. An incident linked to a recently resolved one (parentID) says so after.
func alertCreationNote(portalBaseURL, alertID string, a model.Alert, parentID string) string {
	note := fmt.Sprintf("New alert received.<br>Alert: %s<br>Metric: %s<br>Source: %s",
		alertLink(portalBaseURL, alertID), html.EscapeString(alertOrNA(a.MetricName)), html.EscapeString(alertOrNA(a.Source)))
	if parentID != "" {
		note += "<br>The alert fired again soon after its previous incident was resolved; that incident is linked as the parent."
	}
	return note
}

// alertLink is the alert id as a link to its page in the CSM portal, or the id as text when no portal URL is configured.
func alertLink(portalBaseURL, alertID string) string {
	base := strings.TrimRight(strings.TrimSpace(portalBaseURL), "/")
	if base == "" || alertID == "" {
		return html.EscapeString(alertID)
	}
	return fmt.Sprintf(`<a href="%s">%s</a>`, html.EscapeString(base+"/operations/alerts/"+url.PathEscape(alertID)), html.EscapeString(alertID))
}

// alertRollupNote is the work note for the alerts attached to an incident since its last note, its alert id linked to
// the alert's portal page. One alert gets alert-core's note (model.BuildWorkNote: "Duplicate" for a firing alert, "OK" for a resolving one);
// several get one note with their counts, when they arrived, and the newest one's alert, metric and source.
func alertRollupNote(portalBaseURL string, s domain.AlertNoteSummary, latest model.Alert) string {
	metric, source := alertOrNA(latest.MetricName), alertOrNA(latest.Source)
	if s.Firing+s.Resolving == 1 {
		kind := "Duplicate"
		if s.Resolving == 1 {
			kind = "OK"
		}
		return fmt.Sprintf("%s alert received.<br>Alert: %s<br>Metric: %s<br>Source: %s",
			kind, alertLink(portalBaseURL, s.LatestID), html.EscapeString(metric), html.EscapeString(source))
	}
	var lines []string
	switch {
	case s.Firing == 1:
		lines = append(lines, "<b>Duplicate alert received.</b>")
	case s.Firing > 1:
		lines = append(lines, fmt.Sprintf("<b>%d duplicate alerts received.</b>", s.Firing))
	}
	switch {
	case s.Resolving == 1:
		lines = append(lines, "<b>OK alert received.</b>")
	case s.Resolving > 1:
		lines = append(lines, fmt.Sprintf("<b>%d OK alerts received.</b>", s.Resolving))
	}
	const layout = "2006-01-02 15:04:05 MST"
	lines = append(lines,
		"First: "+s.FirstSeen.UTC().Format(layout),
		"Last: "+s.LastSeen.UTC().Format(layout),
		"Latest alert: "+alertLink(portalBaseURL, s.LatestID),
		"Metric: "+html.EscapeString(metric),
		"Source: "+html.EscapeString(source))
	return strings.Join(lines, "<br>")
}

// alertOrNA is alert-core's firstNonEmpty(v, "N/A").
func alertOrNA(v string) string {
	if v == "" {
		return "N/A"
	}
	return v
}
