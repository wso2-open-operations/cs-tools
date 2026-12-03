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

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/alertsource/model"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// AlertIncidents creates incidents and adds their work notes; IncidentService satisfies it.
type AlertIncidents interface {
	CreateIncident(ctx context.Context, req domain.CreateIncidentRequest) (domain.CreateIncidentResponse, error)
	UpdateIncident(ctx context.Context, req domain.UpdateIncidentRequest) (domain.UpdateIncidentResponse, error)
}

// AlertProcessorConfig tunes the alert processor.
type AlertProcessorConfig struct {
	// Live raises incidents (ALERTING_VERSION v2). Off (hybrid), every decision is only logged, with what would have been done.
	Live bool
	// CallerID is the user incidents are raised by; required when Live.
	CallerID string
	// DefaultServiceID is the service an incident gets when its alert names no service, or one CSM does not have.
	DefaultServiceID string
	// MaxIncidentAge is how old an open incident may be and still take new alerts of its fingerprint; 0 is no limit.
	MaxIncidentAge time.Duration
	// RelatedIncidentWindow is how long after an incident of the fingerprint was resolved a firing alert opens a new
	// incident linked to it (parent_incident_id) instead of one with no link; 0 links nothing.
	RelatedIncidentWindow time.Duration
	// PortalBaseURL is the CSM portal's address (CSM_PORTAL_BASE_URL); the work notes link each alert id to its page
	// there. Empty links it by the portal path alone when RelativeAlertLinks, else leaves it as text.
	PortalBaseURL string
	// RelativeAlertLinks lets a note link an alert by its portal path when PortalBaseURL is empty. Set it only when the
	// notes are read in the portal alone: a note mirrored to ServiceNow (dual-write) would resolve the path there.
	RelativeAlertLinks bool
}

// alertProcessorActor is the created_by of the incidents the processor raises.
const alertProcessorActor = "alert-processor"

// alertProcessTimeout bounds one alert's decision, incident create and work note.
const alertProcessTimeout = 60 * time.Second

// alertServiceCacheTTL is how long a service name's id is reused.
const alertServiceCacheTTL = 10 * time.Minute

// errAlertUnreadable marks an event the processor can never decide on, so it is dropped at once instead of retried.
var errAlertUnreadable = errors.New("the alert cannot be read")

// AlertProcessor turns the alerts the queue consumer stored into incidents: it joins an alert to the open incident of
// its fingerprint, with a work note, or raises one, and links the alert to that incident.
type AlertProcessor struct {
	repo      repository.AlertProcessorRepository
	incidents AlertIncidents
	cfg       AlertProcessorConfig

	servicesMu sync.Mutex
	services   map[string]cachedServiceID
	now        func() time.Time
}

type cachedServiceID struct {
	id      string
	readOn  time.Time
	missing bool
}

// NewAlertProcessor returns an AlertProcessor; HandleEvent is its alert.created consumer's handler.
func NewAlertProcessor(repo repository.AlertProcessorRepository, incidents AlertIncidents, cfg AlertProcessorConfig) *AlertProcessor {
	return &AlertProcessor{
		repo:      repo,
		incidents: incidents,
		cfg:       cfg,
		services:  map[string]cachedServiceID{},
		now:       time.Now,
	}
}

// HandleEvent acts on one alert.created event: it decides the alert the event carries. An event that is not
// alert.created, or cannot be read, is skipped, and so is an alert already linked to an incident (a redelivered event).
// An error no retry can fix (an unreadable alert, a create CSM refuses) is logged and the event is acknowledged; any
// other error is returned, so the consumer retries the event in place before it drops it.
func (p *AlertProcessor) HandleEvent(ctx context.Context, value []byte) error {
	var env events.Envelope
	if err := json.Unmarshal(value, &env); err != nil {
		slog.WarnContext(ctx, "alert processor: skipping an alert event that cannot be read", "err", err)
		return nil
	}
	if env.Type != events.TypeAlertCreated || env.EntityID == "" {
		slog.WarnContext(ctx, "alert processor: skipping an event that is not alert.created", "type", env.Type)
		return nil
	}
	processCtx, cancel := context.WithTimeout(ctx, alertProcessTimeout)
	defer cancel()
	err := p.process(processCtx, env.EntityID, env.Payload)
	if err == nil {
		return nil
	}
	if isPermanentAlertError(err) {
		// No incident was raised for this alert; log at ERROR so log-based alerting pages someone.
		slog.ErrorContext(ctx, "alert processor: the alert cannot be decided, no incident was raised for it", "alertId", env.EntityID, "err", err)
		return nil
	}
	slog.WarnContext(ctx, "alert processor: deciding an alert failed; the event is retried", "alertId", env.EntityID, "err", err)
	return err
}

// isPermanentAlertError reports an error no retry can fix: an unreadable alert, or a create CSM refuses as invalid.
func isPermanentAlertError(err error) bool {
	var validation *apierror.ValidationError
	return errors.Is(err, errAlertUnreadable) || errors.As(err, &validation)
}

// process decides one alert under its fingerprint's lock, holding its row, so it is decided once. The decision, in order:
//  1. an open incident of the fingerprint (by correlation tag, so alert-core's open incidents count too) takes the alert
//     (ATTACHED), with a Duplicate or OK work note of its own;
//  2. a resolving alert (OK, Clear) with no open incident raises nothing (IGNORED);
//  3. a firing alert that a resolving alert received after it already cleared raises nothing (IGNORED): the resolve
//     was decided first;
//  4. otherwise an incident is raised: linked to the fingerprint's incident resolved within the related incident window
//     (RELATED), else with no link (CREATED).
//
// Before all of these, a create of this alert that already reached CSM on an earlier attempt is found by its tag and linked.
//
// In hybrid (not Live) the same decision is only logged, as a shadow decision, and nothing is raised, noted or linked.
func (p *AlertProcessor) process(ctx context.Context, id string, payload json.RawMessage) error {
	// The payload is the transformed alert, which always has its raw payload; one without it was not published by the consumer.
	var alert model.Alert
	if err := json.Unmarshal(payload, &alert); err != nil {
		return fmt.Errorf("%w: %v", errAlertUnreadable, err)
	}
	if alert.RawPayload == "" {
		return fmt.Errorf("%w: the event carries no alert", errAlertUnreadable)
	}
	level, recognized := alertSeverity(alert.Severity)
	if !recognized {
		slog.WarnContext(ctx, "alert processor: unrecognised severity label, treating it as critical", "alertId", id, "severity", alert.Severity)
	}
	fingerprint := model.Fingerprint(alert)
	return p.repo.WithFingerprintLock(ctx, fingerprint, func(tx repository.AlertFingerprintTx) error {
		stored, found, err := tx.AlertToDecide(ctx, id)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("%w: alert %s is not stored", errAlertUnreadable, id)
		}
		if stored.IncidentID != "" {
			slog.DebugContext(ctx, "alert processor: the alert is already linked to its incident", "alertId", id, "incidentId", stored.IncidentID)
			return nil
		}
		return p.decide(ctx, tx, id, stored, alert, fingerprint, level)
	})
}

// decide picks what to do with one alert and, when Live, does it: raises or joins the incident, writes the attach's
// work note and links the alert. A failure rolls the transaction back, so a retry decides the alert afresh.
func (p *AlertProcessor) decide(ctx context.Context, tx repository.AlertFingerprintTx, id string, stored domain.AlertToDecide,
	alert model.Alert, fingerprint string, level int) error {
	prefix := alertTagPrefix(fingerprint)
	tag := alertCorrelationTag(fingerprint, stored.ReceivedOn)
	if p.cfg.Live {
		// A create of this alert whose link was lost (a crash, a failed commit after CSM committed) is found first, by the
		// alert's own tag, so the retry links it as it was raised instead of noting it as a repeat of itself.
		ownID, own, err := tx.IncidentByCorrelationID(ctx, tag)
		if err != nil {
			return err
		}
		if own {
			if err := tx.LinkIncident(ctx, id, ownID); err != nil {
				return err
			}
			logDecision(ctx, id, stored.Tier, domain.AlertDecisionCreated, ownID)
			return nil
		}
	}
	openID, open, err := tx.OpenIncidentByTagPrefix(ctx, prefix, p.cfg.MaxIncidentAge)
	if err != nil {
		return err
	}
	if open {
		if !p.cfg.Live {
			logShadowDecision(ctx, id, domain.AlertShadowWouldAttach, openID)
			return nil
		}
		if err := tx.LinkIncident(ctx, id, openID); err != nil {
			return err
		}
		if err := p.writeRepeatNote(ctx, id, alert, level, openID); err != nil {
			return err
		}
		logDecision(ctx, id, stored.Tier, domain.AlertDecisionAttached, openID)
		return nil
	}
	ignored := alertIsResolving(level)
	if !ignored {
		if ignored, err = tx.ResolvedLater(ctx, alert, stored.ReceivedOn); err != nil {
			return err
		} else if ignored {
			slog.InfoContext(ctx, "alert processor: a later alert already resolved this one, raising nothing", "alertId", id)
		}
	}
	if ignored {
		if !p.cfg.Live {
			logShadowDecision(ctx, id, domain.AlertShadowWouldIgnore, "")
			return nil
		}
		logDecision(ctx, id, stored.Tier, domain.AlertDecisionIgnored, "")
		return nil
	}

	var parentID string
	if p.cfg.RelatedIncidentWindow > 0 {
		resolvedID, found, err := tx.RecentlyResolvedIncidentByTagPrefix(ctx, prefix, p.cfg.RelatedIncidentWindow)
		if err != nil {
			return err
		}
		if found {
			parentID = resolvedID
		}
	}
	decision, shadow := domain.AlertDecisionCreated, domain.AlertShadowWouldCreate
	if parentID != "" {
		decision, shadow = domain.AlertDecisionRelated, domain.AlertShadowWouldRelate
	}
	if !p.cfg.Live {
		logShadowDecision(ctx, id, shadow, parentID)
		return nil
	}

	// A create whose result was lost was found by its tag above, so nothing was raised for this alert yet.
	incidentID, err := p.createIncident(ctx, id, stored.Tier, alert, level, tag, parentID)
	if err != nil {
		return err
	}
	if err := tx.LinkIncident(ctx, id, incidentID); err != nil {
		return err
	}
	logDecision(ctx, id, stored.Tier, decision, incidentID)
	return nil
}

func logDecision(ctx context.Context, id string, tier domain.AlertTier, decision, incidentID string) {
	slog.InfoContext(ctx, "alert processor: alert decided", "alertId", id, "tier", tier, "decision", decision, "incidentId", incidentID)
}

// logShadowDecision is hybrid mode's record of what v2 would have done; nothing else is kept of it.
func logShadowDecision(ctx context.Context, id, shadowDecision, incidentID string) {
	slog.InfoContext(ctx, "alert processor: alert shadowed", "alertId", id, "shadowDecision", shadowDecision, "incidentId", incidentID)
}

// writeRepeatNote adds an attached alert's own work note to its incident: "Duplicate alert received." for a firing alert,
// "OK alert received." for a resolving one. A note the incident will never take (invalid, or the incident is gone) is
// logged and dropped; any other failure is returned, so the attach is rolled back and retried.
func (p *AlertProcessor) writeRepeatNote(ctx context.Context, id string, alert model.Alert, level int, incidentID string) error {
	note := alertRepeatNote(p.alertLinks(), id, alert, alertIsResolving(level))
	noteCtx := auth.WithIdentity(ctx, auth.Identity{ClientID: alertProcessorActor})
	_, err := p.incidents.UpdateIncident(noteCtx, domain.UpdateIncidentRequest{ID: incidentID, WorkNotes: &note})
	if err == nil {
		return nil
	}
	if isPermanentNoteError(err) {
		slog.WarnContext(ctx, "alert processor: the incident refused an alert's work note; dropping it", "alertId", id, "incidentId", incidentID, "err", err)
		return nil
	}
	return fmt.Errorf("write the work note of alert %s: %w", id, err)
}

// alertLinks is how the work notes link an alert id to its portal page.
func (p *AlertProcessor) alertLinks() alertLinks {
	return alertLinks{baseURL: p.cfg.PortalBaseURL, relative: p.cfg.RelativeAlertLinks}
}

// isPermanentNoteError reports a note the incident will never take: invalid, or the incident is gone.
func isPermanentNoteError(err error) bool {
	var validation *apierror.ValidationError
	var notFound *apierror.NotFoundError
	return errors.As(err, &validation) || errors.As(err, &notFound)
}

// createIncident raises the incident for an alert as alert-core does: no assignment group (the service's support group
// is used), the creation note as its first work note, and the correlation tag. parentID, when set, links it to the
// fingerprint's recently resolved incident, which is left as it is.
func (p *AlertProcessor) createIncident(ctx context.Context, id string, tier domain.AlertTier, alert model.Alert, level int, tag, parentID string) (string, error) {
	serviceID, err := p.serviceID(ctx, alert.Service)
	if err != nil {
		return "", err
	}
	impact, urgency := alertImpactUrgency(level)
	note := alertCreationNote(p.alertLinks(), id, alert, parentID)
	req := domain.CreateIncidentRequest{
		CallerID:      p.cfg.CallerID,
		Category:      alertIncidentCategory(alert.Category),
		ServiceID:     serviceID,
		Impact:        impact,
		Urgency:       urgency,
		Subject:       alertIncidentSubject(alert),
		WorkNotes:     &note,
		ContactType:   alertContactType(alert.Source),
		CorrelationID: &tag,
	}
	if parentID != "" {
		req.ParentIncidentID = &parentID
	}
	createCtx := auth.WithIdentity(ctx, auth.Identity{ClientID: alertProcessorActor})
	resp, err := p.incidents.CreateIncident(createCtx, req)
	if err != nil {
		return "", fmt.Errorf("create incident: %w", err)
	}
	if resp.Incident.ID == "" {
		return "", errors.New("create incident: no incident id in the response")
	}
	slog.InfoContext(ctx, "alert processor: incident raised", "alertId", id, "incidentId", resp.Incident.ID,
		"incidentNumber", resp.Incident.Number, "tier", tier, "correlationId", tag, "parentIncidentId", parentID)
	return resp.Incident.ID, nil
}

// serviceID resolves the alert's service name to a CSM service, falling back to the default service when the alert
// names none or CSM has no service of that name. A lookup error is returned, never replaced by the default, so the
// alert is retried rather than raised against the wrong service.
func (p *AlertProcessor) serviceID(ctx context.Context, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return p.cfg.DefaultServiceID, nil
	}
	key := strings.ToLower(name)
	p.servicesMu.Lock()
	cached, ok := p.services[key]
	p.servicesMu.Unlock()
	if ok && p.now().Sub(cached.readOn) < alertServiceCacheTTL {
		if cached.missing {
			return p.cfg.DefaultServiceID, nil
		}
		return cached.id, nil
	}
	id, found, err := p.repo.ServiceIDByName(ctx, name)
	if err != nil {
		return "", err
	}
	p.servicesMu.Lock()
	p.services[key] = cachedServiceID{id: id, readOn: p.now(), missing: !found}
	p.servicesMu.Unlock()
	if !found {
		slog.WarnContext(ctx, "alert processor: no service with the alert's service name, using the default service", "service", name)
		return p.cfg.DefaultServiceID, nil
	}
	return id, nil
}
