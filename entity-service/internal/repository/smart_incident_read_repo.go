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

package repository

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// SmartIncidentReader reads an incident's smart incident for the incident page. It runs under the caller's identity:
// the smart incident tables and alert are internal only (RLS), so a caller that is not internal reads nothing.
type SmartIncidentReader interface {
	// IncidentSmartIncident returns nil when the incident does not exist.
	IncidentSmartIncident(ctx context.Context, incidentID string) (*domain.IncidentSmartIncident, error)
}

const smartIncidentDetailQuery = `SELECT s.id::text, s.title, coalesce(s.summary, ''), coalesce(s.reasoning, ''), s.ai_generated,
s.leftover, s.mode, coalesce(w.analysis_status, ''), w.service, w.environment, w.opened_on, w.closes_on
FROM smart_incident s JOIN smart_incident_window w ON w.id = s.window_id
WHERE s.incident_id = $1::uuid`

const smartIncidentRootCausesQuery = `SELECT rank, description, confidence_score, evidence_alert_ids
FROM smart_incident_root_cause WHERE smart_incident_id = $1::uuid ORDER BY rank`

const smartIncidentMembersQuery = `SELECT m.alert_id::text, coalesce(a.number, ''), coalesce(a.source, ''),
coalesce(a.metric_name, ''), coalesce(a.severity, ''), a.gateway_received_on, coalesce(m.incident_id::text, ''),
coalesce(wi.number, ''), coalesce(inc.state::text, '')
FROM smart_incident_member m
LEFT JOIN alert a ON a.id = m.alert_id
LEFT JOIN incident inc ON inc.id = m.incident_id
LEFT JOIN work_item wi ON wi.id = m.incident_id
WHERE m.smart_incident_id = $1::uuid
ORDER BY a.gateway_received_on NULLS LAST, a.number`

const smartIncidentsOfMemberQuery = `SELECT DISTINCT s.incident_id::text, wi.number, coalesce(wi.subject, ''), inc.state::text
FROM smart_incident_member m
JOIN smart_incident s ON s.id = m.smart_incident_id
JOIN incident inc ON inc.id = s.incident_id
JOIN work_item wi ON wi.id = s.incident_id
WHERE m.incident_id = $1::uuid
ORDER BY wi.number`

type smartIncidentReader struct {
	db *Scoped
}

// NewSmartIncidentReader returns a SmartIncidentReader.
func NewSmartIncidentReader(db *Scoped) SmartIncidentReader {
	return &smartIncidentReader{db: db}
}

func (r *smartIncidentReader) IncidentSmartIncident(ctx context.Context, incidentID string) (*domain.IncidentSmartIncident, error) {
	var exists bool
	if err := r.db.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM incident WHERE id = $1::uuid)`, incidentID).Scan(&exists); err != nil {
		return nil, fmt.Errorf("incident smart incident: %w", err)
	}
	if !exists {
		return nil, nil
	}
	out := &domain.IncidentSmartIncident{IncidentID: incidentID, PartOf: []domain.SmartIncidentRef{}}

	var smartID string
	var d domain.SmartIncidentDetail
	err := r.db.QueryRow(ctx, smartIncidentDetailQuery, incidentID).Scan(&smartID, &d.Title, &d.Summary, &d.Reasoning,
		&d.AIGenerated, &d.Leftover, &d.Mode, &d.AnalysisStatus, &d.Service, &d.Environment, &d.WindowStart, &d.WindowEnd)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return nil, fmt.Errorf("incident smart incident: %w", err)
	default:
		if err := r.fillSmartIncident(ctx, smartID, &d); err != nil {
			return nil, err
		}
		out.SmartIncident = &d
	}

	rows, err := r.db.Query(ctx, smartIncidentsOfMemberQuery, incidentID)
	if err != nil {
		return nil, fmt.Errorf("incident smart incidents of member: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var ref domain.SmartIncidentRef
		var state string
		if err := rows.Scan(&ref.IncidentID, &ref.Number, &ref.Subject, &state); err != nil {
			return nil, fmt.Errorf("scan smart incident of member: %w", err)
		}
		ref.State = *incidentStateFromEnum(&state)
		out.PartOf = append(out.PartOf, ref)
	}
	return out, rows.Err()
}

// fillSmartIncident reads a smart incident's members, then its root causes with their evidence as alert numbers.
func (r *smartIncidentReader) fillSmartIncident(ctx context.Context, smartID string, d *domain.SmartIncidentDetail) error {
	d.Members, d.RootCauses = []domain.SmartIncidentMemberRow{}, []domain.SmartRootCauseView{}
	numbers := map[string]string{}
	rows, err := r.db.Query(ctx, smartIncidentMembersQuery, smartID)
	if err != nil {
		return fmt.Errorf("smart incident members: %w", err)
	}
	for rows.Next() {
		var m domain.SmartIncidentMemberRow
		var receivedOn *time.Time
		var state string
		if err := rows.Scan(&m.AlertID, &m.AlertNumber, &m.Source, &m.MetricName, &m.Severity, &receivedOn,
			&m.IncidentID, &m.IncidentNumber, &state); err != nil {
			rows.Close()
			return fmt.Errorf("scan smart incident member: %w", err)
		}
		m.ReceivedOn = receivedOn
		if state != "" {
			m.IncidentState = *incidentStateFromEnum(&state)
		}
		numbers[m.AlertID] = m.AlertNumber
		d.Members = append(d.Members, m)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fmt.Errorf("smart incident members: %w", err)
	}

	rows, err = r.db.Query(ctx, smartIncidentRootCausesQuery, smartID)
	if err != nil {
		return fmt.Errorf("smart incident root causes: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var rc domain.SmartRootCauseView
		var evidence []string
		if err := rows.Scan(&rc.Rank, &rc.Description, &rc.ConfidenceScore, &evidence); err != nil {
			return fmt.Errorf("scan smart incident root cause: %w", err)
		}
		rc.Evidence = []domain.SmartEvidenceAlert{}
		for _, id := range evidence {
			rc.Evidence = append(rc.Evidence, domain.SmartEvidenceAlert{AlertID: id, AlertNumber: numbers[id]})
		}
		d.RootCauses = append(d.RootCauses, rc)
	}
	return rows.Err()
}
