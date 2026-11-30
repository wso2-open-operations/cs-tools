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
	// Live raises incidents (ALERTING_VERSION v2). Off (hybrid), every alert is SHADOWED with what would have been done.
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
	// WorkNoteRollupInterval is the least time between two work notes the alerts add to one incident: alerts attached
	// in between wait, and the next note sums them all up. 0 writes a note for every alert at once.
	WorkNoteRollupInterval time.Duration
	// Owner names this replica on the claims it takes.
	Owner string
}

// alertProcessorActor is the created_by of the incidents the processor raises.
const alertProcessorActor = "alert-processor"

// alertClaimLease is how long a claimed alert is this replica's; an alert whose replica died is claimed again after it.
const alertClaimLease = 2 * time.Minute

// alertProcessTimeout bounds one alert's decision and incident create, well inside the lease.
const alertProcessTimeout = 60 * time.Second

// alertMaxAttempts is how many failed attempts make an alert FAILED.
const alertMaxAttempts = 8

// Failed attempts are retried after alertRetryBase, doubling up to alertRetryMax.
const (
	alertRetryBase = 5 * time.Second
	alertRetryMax  = 5 * time.Minute
)

// alertServiceCacheTTL is how long a service name's id is reused.
const alertServiceCacheTTL = 10 * time.Minute

// alertNoteFlushBatch is how many incidents one sweep writes rolled-up work notes for; the rest wait for the next.
const alertNoteFlushBatch = 50

// alertNoteTimeout bounds one rolled-up work note, its lock and its write.
const alertNoteTimeout = 30 * time.Second

// errAlertUnreadable marks a stored alert the processor can never decide on, so it fails at once instead of being retried.
var errAlertUnreadable = errors.New("the stored alert cannot be read")

// AlertProcessor turns the alerts the queue consumer stored into incidents: it joins an alert to the open incident of
// its fingerprint, or raises one, and records the decision on the alert row.
type AlertProcessor struct {
	repo      repository.AlertProcessorRepository
	incidents AlertIncidents
	cfg       AlertProcessorConfig
	now       func() time.Time

	servicesMu sync.Mutex
	services   map[string]cachedServiceID
}

type cachedServiceID struct {
	id      string
	readOn  time.Time
	missing bool
}

// NewAlertProcessor returns an AlertProcessor; HandleEvent is its alert.created consumer's handler.
func NewAlertProcessor(repo repository.AlertProcessorRepository, incidents AlertIncidents, cfg AlertProcessorConfig) *AlertProcessor {
	if cfg.Owner == "" {
		cfg.Owner = alertProcessorActor
	}
	return &AlertProcessor{
		repo:      repo,
		incidents: incidents,
		cfg:       cfg,
		now:       time.Now,
		services:  map[string]cachedServiceID{},
	}
}

// HandleEvent acts on one alert.created event: it claims the alert the event names and decides it. An event that is
// not alert.created, cannot be read, or names an alert with nothing left to decide (already decided, sent back to the
// outbox by a failed attempt, or claimed by another replica) is acknowledged and skipped. Only a failed claim returns
// an error: the consumer retries it briefly, then drops the record, and the sweep publishes the alert
// again. A failed decision is recorded on the alert and is not an error here, so it never holds the partition.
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
	var payload events.AlertCreatedPayload
	if err := json.Unmarshal(env.Payload, &payload); err != nil {
		slog.WarnContext(ctx, "alert processor: skipping an alert event whose payload cannot be read", "alertId", env.EntityID, "err", err)
		return nil
	}
	if len(payload.Alert) == 0 {
		// An event from a build that did not carry the alert. The alert stays published and undecided, so the sweep
		// sends it again, with the alert, once it counts as stale.
		slog.InfoContext(ctx, "alert processor: skipping an alert event without the alert; the sweep publishes it again", "alertId", env.EntityID)
		return nil
	}
	receivedOn, err := time.Parse(time.RFC3339Nano, payload.ReceivedOn)
	if err != nil {
		slog.WarnContext(ctx, "alert processor: skipping an alert event with an unreadable receivedOn", "alertId", env.EntityID, "err", err)
		return nil
	}
	attempts, ok, err := p.repo.ClaimAlert(ctx, env.EntityID, p.cfg.Owner, alertClaimLease)
	if err != nil {
		return err
	}
	if !ok {
		slog.DebugContext(ctx, "alert processor: nothing left to decide for this event", "alertId", env.EntityID)
		return nil
	}
	p.handle(ctx, domain.ClaimedAlert{
		ID: env.EntityID, Source: payload.Source, Alert: payload.Alert, Fingerprint: payload.Fingerprint,
		Tier: domain.AlertTier(payload.Tier), ReceivedOn: receivedOn, Attempts: attempts,
	})
	return nil
}

// handle decides one alert and records the outcome, or counts a failed attempt.
func (p *AlertProcessor) handle(ctx context.Context, claimed domain.ClaimedAlert) {
	processCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), alertProcessTimeout)
	defer cancel()
	outcome, err := p.process(processCtx, claimed)
	if err == nil {
		slog.InfoContext(ctx, "alert processor: alert decided", "alertId", claimed.ID, "tier", claimed.Tier, "status", outcome.Status,
			"decision", outcome.Decision, "incidentId", outcome.IncidentID, "shadowDecision", outcome.ShadowDecision)
		return
	}
	if errors.Is(err, repository.ErrAlertClaimLost) {
		slog.WarnContext(ctx, "alert processor: claim expired before the decision was recorded, another worker has the alert", "alertId", claimed.ID)
		return
	}
	attempts := claimed.Attempts + 1
	failed := attempts >= alertMaxAttempts || isPermanentAlertError(err)
	next := p.now().Add(alertRetryDelay(attempts))
	recordCtx, cancelRecord := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancelRecord()
	if recordErr := p.repo.RecordFailure(recordCtx, claimed.ID, p.cfg.Owner, err.Error(), next, failed); recordErr != nil {
		slog.ErrorContext(ctx, "alert processor: could not record a failed attempt; the alert is retried when its claim expires",
			"alertId", claimed.ID, "err", err, "recordErr", recordErr)
		return
	}
	if failed {
		// FAILED means no incident was raised for this alert; log at ERROR so log-based alerting pages someone.
		slog.ErrorContext(ctx, "alert processor: alert FAILED, no incident was raised for it", "alertId", claimed.ID, "attempts", attempts, "err", err)
		return
	}
	slog.WarnContext(ctx, "alert processor: attempt failed, will retry", "alertId", claimed.ID, "attempts", attempts, "retryAt", next, "err", err)
}

// alertRetryDelay grows alertRetryBase by doubling per attempt, up to alertRetryMax.
func alertRetryDelay(attempts int) time.Duration {
	d := alertRetryBase
	for i := 1; i < attempts && d < alertRetryMax; i++ {
		d *= 2
	}
	return min(d, alertRetryMax)
}

// isPermanentAlertError reports an error no retry can fix: an unreadable alert, or a create CSM refuses as invalid.
func isPermanentAlertError(err error) bool {
	var validation *apierror.ValidationError
	return errors.Is(err, errAlertUnreadable) || errors.As(err, &validation)
}

// process decides one alert under its fingerprint's lock. The decision, in order:
//  1. an open incident of the fingerprint (by correlation tag, so alert-core's open incidents count too) takes the alert
//     (ATTACHED), which a rolled-up work note covers later;
//  2. a resolving alert (OK, Clear) with no open incident raises nothing (IGNORED);
//  3. a firing alert that a resolving alert received after it already cleared raises nothing (IGNORED): the resolve
//     was decided first;
//  4. otherwise an incident is raised: linked to the fingerprint's incident resolved within the related incident window
//     (RELATED), else with no link (CREATED). A create that already reached CSM on an earlier attempt is found by its tag.
//
// In hybrid (not Live) the same decision is recorded as SHADOWED with shadow_decision, and nothing is raised or noted.
func (p *AlertProcessor) process(ctx context.Context, claimed domain.ClaimedAlert) (domain.AlertProcessorOutcome, error) {
	var alert model.Alert
	if len(claimed.Alert) == 0 || claimed.Fingerprint == "" {
		return domain.AlertProcessorOutcome{}, fmt.Errorf("%w: no normalised alert or fingerprint", errAlertUnreadable)
	}
	if err := json.Unmarshal(claimed.Alert, &alert); err != nil {
		return domain.AlertProcessorOutcome{}, fmt.Errorf("%w: %v", errAlertUnreadable, err)
	}
	level, recognized := alertSeverity(alert.Severity)
	if !recognized {
		slog.WarnContext(ctx, "alert processor: unrecognised severity label, treating it as critical", "alertId", claimed.ID, "severity", alert.Severity)
	}

	var outcome domain.AlertProcessorOutcome
	err := p.repo.WithFingerprintLock(ctx, claimed.Fingerprint, func(tx repository.AlertFingerprintTx) error {
		var err error
		outcome, err = p.decide(ctx, tx, claimed, alert, level)
		if err != nil {
			return err
		}
		if err := tx.RecordOutcome(ctx, claimed.ID, p.cfg.Owner, outcome); err != nil {
			return err
		}
		if outcome.Decision == domain.AlertDecisionAttached {
			return p.noteIfDue(ctx, tx, outcome.IncidentID)
		}
		return nil
	})
	return outcome, err
}

// decide picks the outcome for one alert, raising the incident when Live calls for one.
func (p *AlertProcessor) decide(ctx context.Context, tx repository.AlertFingerprintTx, claimed domain.ClaimedAlert, alert model.Alert, level int) (domain.AlertProcessorOutcome, error) {
	prefix := alertTagPrefix(claimed.Fingerprint)
	openID, open, err := tx.OpenIncidentByTagPrefix(ctx, prefix, p.cfg.MaxIncidentAge)
	if err != nil {
		return domain.AlertProcessorOutcome{}, err
	}
	if open {
		if !p.cfg.Live {
			return shadowOutcome(domain.AlertShadowWouldAttach, openID), nil
		}
		return processedOutcome(domain.AlertDecisionAttached, openID, false), nil
	}
	ignored := alertIsResolving(level)
	if !ignored {
		if ignored, err = tx.ResolvedLater(ctx, claimed.Fingerprint, claimed.ReceivedOn); err != nil {
			return domain.AlertProcessorOutcome{}, err
		} else if ignored {
			slog.InfoContext(ctx, "alert processor: a later alert already resolved this one, raising nothing", "alertId", claimed.ID)
		}
	}
	if ignored {
		if !p.cfg.Live {
			return shadowOutcome(domain.AlertShadowWouldIgnore, ""), nil
		}
		return processedOutcome(domain.AlertDecisionIgnored, "", false), nil
	}

	var parentID string
	if p.cfg.RelatedIncidentWindow > 0 {
		id, found, err := tx.RecentlyResolvedIncidentByTagPrefix(ctx, prefix, p.cfg.RelatedIncidentWindow)
		if err != nil {
			return domain.AlertProcessorOutcome{}, err
		}
		if found {
			parentID = id
		}
	}
	decision, shadow := domain.AlertDecisionCreated, domain.AlertShadowWouldCreate
	if parentID != "" {
		decision, shadow = domain.AlertDecisionRelated, domain.AlertShadowWouldRelate
	}
	if !p.cfg.Live {
		return shadowOutcome(shadow, parentID), nil
	}

	tag := alertCorrelationTag(claimed.Fingerprint, claimed.ReceivedOn)
	// A create whose result was lost (a crash, a timeout after CSM committed) is found here instead of raised twice.
	if id, found, err := tx.IncidentByCorrelationID(ctx, tag); err != nil {
		return domain.AlertProcessorOutcome{}, err
	} else if found {
		return processedOutcome(decision, id, true), nil
	}
	id, err := p.createIncident(ctx, claimed, alert, level, tag, parentID)
	if err != nil {
		return domain.AlertProcessorOutcome{}, err
	}
	// The incident was created with this alert's note, so the alert counts as noted.
	return processedOutcome(decision, id, true), nil
}

func processedOutcome(decision, incidentID string, noted bool) domain.AlertProcessorOutcome {
	return domain.AlertProcessorOutcome{Status: domain.AlertStatusProcessed, Decision: decision, IncidentID: incidentID, Noted: noted}
}

func shadowOutcome(decision, incidentID string) domain.AlertProcessorOutcome {
	return domain.AlertProcessorOutcome{Status: domain.AlertStatusShadowed, ShadowDecision: decision, ShadowIncidentID: incidentID}
}

// noteIfDue writes the incident's rolled-up work note when its last one is older than the work note roll-up interval,
// and records the alerts it covers as noted, in the caller's transaction under the fingerprint lock, so an attach and
// a sweep never both write it. A note the incident service refuses or fails to write is logged and left for the next
// sweep; only a database error is returned (the transaction is then unusable).
func (p *AlertProcessor) noteIfDue(ctx context.Context, tx repository.AlertFingerprintTx, incidentID string) error {
	due, err := tx.NoteDue(ctx, incidentID, p.cfg.WorkNoteRollupInterval)
	if err != nil || !due {
		return err
	}
	summary, ok, err := tx.PendingNoteSummary(ctx, incidentID)
	if err != nil || !ok {
		return err
	}
	var latest model.Alert
	if err := json.Unmarshal(summary.Latest, &latest); err != nil {
		slog.WarnContext(ctx, "alert processor: the latest alert of a work note cannot be read; noting it without its fields",
			"alertId", summary.LatestID, "err", err)
	}
	note := alertRollupNote(summary, latest)
	noteCtx := auth.WithIdentity(ctx, auth.Identity{ClientID: alertProcessorActor})
	if _, err := p.incidents.UpdateIncident(noteCtx, domain.UpdateIncidentRequest{ID: incidentID, WorkNotes: &note}); err != nil {
		if !isPermanentNoteError(err) {
			slog.WarnContext(ctx, "alert processor: writing a rolled-up work note failed; the sweep tries again",
				"incidentId", incidentID, "alerts", summary.Firing+summary.Resolving, "err", err)
			return nil
		}
		// The incident takes no note (gone, or refused): drop it rather than retry it for ever.
		slog.WarnContext(ctx, "alert processor: the incident refused a rolled-up work note; dropping it",
			"incidentId", incidentID, "alerts", summary.Firing+summary.Resolving, "err", err)
	}
	n, err := tx.MarkNoted(ctx, incidentID, summary.LatestID)
	if err != nil {
		return err
	}
	slog.InfoContext(ctx, "alert processor: rolled-up work note written", "incidentId", incidentID, "alerts", n,
		"duplicates", summary.Firing, "oks", summary.Resolving)
	return nil
}

// isPermanentNoteError reports a note the incident will never take: invalid, or the incident is gone.
func isPermanentNoteError(err error) bool {
	var validation *apierror.ValidationError
	var notFound *apierror.NotFoundError
	return errors.As(err, &validation) || errors.As(err, &notFound)
}

// FlushWorkNotes writes the rolled-up work notes that are due and that no new alert triggered: the alerts a burst
// attached after an incident's last note. The sweep calls it every pass. Nothing is noted in hybrid.
func (p *AlertProcessor) FlushWorkNotes(ctx context.Context) {
	if !p.cfg.Live {
		return
	}
	due, err := p.repo.IncidentsWithDueNotes(ctx, p.cfg.WorkNoteRollupInterval, alertNoteFlushBatch)
	if err != nil {
		if ctx.Err() == nil {
			slog.ErrorContext(ctx, "alert processor: finding work notes that are due failed", "err", err)
		}
		return
	}
	for _, d := range due {
		if ctx.Err() != nil {
			return
		}
		noteCtx, cancel := context.WithTimeout(ctx, alertNoteTimeout)
		err := p.repo.WithFingerprintLock(noteCtx, d.Fingerprint, func(tx repository.AlertFingerprintTx) error {
			return p.noteIfDue(noteCtx, tx, d.IncidentID)
		})
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.ErrorContext(ctx, "alert processor: writing a due work note failed; the next sweep tries again", "incidentId", d.IncidentID, "err", err)
		}
	}
}

// createIncident raises the incident for an alert as alert-core does: no assignment group (the service's support group
// is used), the creation note as its first work note, and the correlation tag. parentID, when set, links it to the
// fingerprint's recently resolved incident, which is left as it is.
func (p *AlertProcessor) createIncident(ctx context.Context, claimed domain.ClaimedAlert, alert model.Alert, level int, tag, parentID string) (string, error) {
	serviceID, err := p.serviceID(ctx, alert.Service)
	if err != nil {
		return "", err
	}
	impact, urgency := alertImpactUrgency(level)
	note := alertCreationNote(claimed.ID, alert, parentID)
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
	slog.InfoContext(ctx, "alert processor: incident raised", "alertId", claimed.ID, "incidentId", resp.Incident.ID,
		"incidentNumber", resp.Incident.Number, "tier", claimed.Tier, "correlationId", tag, "parentIncidentId", parentID)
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
