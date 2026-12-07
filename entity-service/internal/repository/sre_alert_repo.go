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
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/validate"
)

// SreAlertRepository reads the alert pipeline's alert table for the portal; alert is internal only, so a caller that is not internal sees nothing.
type SreAlertRepository interface {
	Search(ctx context.Context, filters domain.SreAlertSearchFilters, sort domain.SreAlertSort, offset, limit int) ([]domain.SreAlertListItem, int, error)
	// Get finds an alert by its ALT number, which is also its id; nil when there is none.
	Get(ctx context.Context, idOrNumber string) (*domain.SreAlertDetail, error)
	// Facets lists the distinct values received since, at most limit of each.
	Facets(ctx context.Context, since time.Time, limit int) (domain.SreAlertFacets, error)
	// DeploymentAlerts lists the other alerts of an incident's deployment around its first alert; nil when there is no
	// such incident (or the caller cannot see it).
	DeploymentAlerts(ctx context.Context, q domain.DeploymentAlertsQuery) (*domain.IncidentDeploymentAlerts, error)
}

// sreAlertSortColumns maps domain.SreAlertSortFields to their columns.
var sreAlertSortColumns = map[string]string{
	"receivedOn":  "a.gateway_received_on",
	"number":      "a.number",
	"severity":    "a.severity",
	"environment": "a.environment",
	"service":     "a.service",
}

type sreAlertRepository struct {
	db *Scoped
}

// NewSreAlertRepository returns the portal's read-only view of the alert table.
func NewSreAlertRepository(db *Scoped) SreAlertRepository {
	return &sreAlertRepository{db: db}
}

// sreAlertListColumns are the columns of a list item, then its incident's (NULL when the alert has none); scanSreAlert reads them.
const sreAlertListColumns = `a.id::text, a.number, coalesce(a.source, ''), coalesce(a.service, ''), coalesce(a.environment, ''),
coalesce(a.metric_name, ''), a.severity, a.category, a.tier, a.gateway_received_on, a.created_on,
i.id::text, w.number, w.subject, i.state::text, i.priority::text, i.impact::text, i.urgency::text, i.opened_on`

// sreAlertRows is alert's rows in the columns the queries below use: id is the alert's UUID, number its ALT number.
const sreAlertRows = `(SELECT s.id, s.number, s.source, s.service, s.environment, s.metric_name, s.severity, s.category,
s.alert_identifier, s.tier, s.gateway_received_on, s.created_on, s.incident_id, s.raw_body, s.delivery_id
FROM alert s)`

// sreAlertFrom joins each alert to its incident (alert.incident_id) and the incident's work item, which holds its number and subject.
const sreAlertFrom = ` FROM ` + sreAlertRows + ` a LEFT JOIN incident i ON i.id = a.incident_id LEFT JOIN work_item w ON w.id = a.incident_id`

// sreAlertIncidentCols receives the incident columns, every one nullable.
type sreAlertIncidentCols struct {
	id, number, subject, state, priority, impact, urgency *string
	openedOn                                              *time.Time
}

func (c *sreAlertIncidentCols) dests() []any {
	return []any{&c.id, &c.number, &c.subject, &c.state, &c.priority, &c.impact, &c.urgency, &c.openedOn}
}

// ref is the incident, or nil when the alert belongs to none.
func (c *sreAlertIncidentCols) ref() *domain.SreAlertIncidentRef {
	if c.id == nil {
		return nil
	}
	deref := func(p *string) string {
		if p == nil {
			return ""
		}
		return *p
	}
	return &domain.SreAlertIncidentRef{ID: *c.id, Number: deref(c.number), Subject: deref(c.subject), State: deref(c.state),
		Priority: c.priority, Impact: deref(c.impact), Urgency: deref(c.urgency), OpenedOn: c.openedOn}
}

func sreAlertListDests(item *domain.SreAlertListItem, inc *sreAlertIncidentCols) []any {
	return append([]any{&item.ID, &item.Number, &item.Source, &item.Service, &item.Environment,
		&item.MetricName, &item.Severity, &item.Category, &item.Tier, &item.ReceivedOn, &item.CreatedOn}, inc.dests()...)
}

func (r *sreAlertRepository) Search(ctx context.Context, f domain.SreAlertSearchFilters, sort domain.SreAlertSort, offset, limit int) ([]domain.SreAlertListItem, int, error) {
	where, args := sreAlertWhere(f)
	var total int
	if err := r.db.QueryRow(ctx, `SELECT count(*)`+sreAlertFrom+where, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count alerts: %w", err)
	}
	column, ok := sreAlertSortColumns[sort.Field]
	if !ok {
		column = sreAlertSortColumns["receivedOn"]
	}
	order := "DESC"
	if sort.Order == "asc" {
		order = "ASC"
	}
	// number breaks ties, so a page boundary never repeats or skips an alert.
	query := `SELECT ` + sreAlertListColumns + sreAlertFrom + where +
		` ORDER BY ` + column + ` ` + order + ` NULLS LAST, a.number ` + order +
		` OFFSET $` + strconv.Itoa(len(args)+1) + ` LIMIT $` + strconv.Itoa(len(args)+2)
	rows, err := r.db.Query(ctx, query, append(args, offset, limit)...)
	if err != nil {
		return nil, 0, fmt.Errorf("search alerts: %w", err)
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.SreAlertListItem, error) {
		var item domain.SreAlertListItem
		var inc sreAlertIncidentCols
		if err := row.Scan(sreAlertListDests(&item, &inc)...); err != nil {
			return item, err
		}
		item.Incident = inc.ref()
		return item, nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("search alerts: %w", err)
	}
	return items, total, nil
}

// sreAlertWhere builds the WHERE clause and its arguments; every value is a parameter.
func sreAlertWhere(f domain.SreAlertSearchFilters) (string, []any) {
	var conds []string
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return "$" + strconv.Itoa(len(args))
	}
	if q := strings.TrimSpace(f.SearchQuery); q != "" {
		p := arg("%" + escapeLike(q) + "%")
		conds = append(conds, "(a.number ILIKE "+p+" OR a.service ILIKE "+p+" OR a.metric_name ILIKE "+p+
			" OR a.alert_identifier ILIKE "+p+")")
	}
	anyOf := func(column string, values []string) {
		if len(values) > 0 {
			conds = append(conds, column+" = ANY("+arg(values)+")")
		}
	}
	anyOf("a.environment", f.Environments)
	anyOf("a.service", f.Services)
	anyOf("a.severity", f.Severities)
	anyOf("a.source", f.Sources)
	if len(f.Tiers) > 0 {
		tiers := make([]string, len(f.Tiers))
		for i, t := range f.Tiers {
			tiers[i] = string(t)
		}
		anyOf("a.tier", tiers)
	}
	if id := strings.TrimSpace(f.IncidentID); id != "" {
		conds = append(conds, "a.incident_id = "+arg(id)+"::uuid")
	}
	switch f.Incident {
	case domain.SreAlertIncidentLinked:
		conds = append(conds, "a.incident_id IS NOT NULL")
	case domain.SreAlertIncidentUnlinked:
		conds = append(conds, "a.incident_id IS NULL")
	}
	if f.ReceivedFrom != nil {
		conds = append(conds, "a.gateway_received_on >= "+arg(*f.ReceivedFrom))
	}
	if f.ReceivedTo != nil {
		conds = append(conds, "a.gateway_received_on < "+arg(*f.ReceivedTo))
	}
	if len(conds) == 0 {
		return "", nil
	}
	return " WHERE " + strings.Join(conds, " AND "), args
}

// sreAlertKey is the condition Get finds an alert by: its UUID (the primary key) or its ALT number.
func sreAlertKey(idOrNumber string) string {
	if validate.IsUUID(idOrNumber) {
		return "a.id = $1::uuid"
	}
	return "a.number = $1"
}

func (r *sreAlertRepository) Get(ctx context.Context, idOrNumber string) (*domain.SreAlertDetail, error) {
	var d domain.SreAlertDetail
	var inc sreAlertIncidentCols
	var raw []byte
	dests := append(sreAlertListDests(&d.SreAlertListItem, &inc), &d.AlertIdentifier, &d.DeliveryID, &raw)
	err := r.db.QueryRow(ctx, `SELECT `+sreAlertListColumns+`, a.alert_identifier, a.delivery_id,
a.raw_body`+sreAlertFrom+` WHERE `+sreAlertKey(idOrNumber), idOrNumber).Scan(dests...)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get alert %s: %w", idOrNumber, err)
	}
	d.Incident = inc.ref()
	// The pipeline's alert model does not record which fields took a default.
	d.DefaultedFields = []domain.SreAlertDefaultedField{}
	if raw != nil {
		// raw_body is bytea; invalid UTF-8 is replaced so the body always travels as JSON text.
		text := strings.ToValidUTF8(string(raw), "�")
		d.RawBody = &text
	}
	return &d, nil
}

func (r *sreAlertRepository) Facets(ctx context.Context, since time.Time, limit int) (domain.SreAlertFacets, error) {
	facets := domain.SreAlertFacets{}
	for _, f := range []struct {
		column string
		into   *[]string
	}{
		{"environment", &facets.Environments},
		{"service", &facets.Services},
		{"severity", &facets.Severities},
		{"source", &facets.Sources},
	} {
		// The column names are fixed above, never from the request.
		rows, err := r.db.Query(ctx, `SELECT DISTINCT `+f.column+` FROM `+sreAlertRows+` a
WHERE gateway_received_on >= $1 AND coalesce(`+f.column+`, '') <> '' ORDER BY 1 LIMIT $2`, since, limit)
		if err != nil {
			return domain.SreAlertFacets{}, fmt.Errorf("alert %s values: %w", f.column, err)
		}
		values, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil {
			return domain.SreAlertFacets{}, fmt.Errorf("alert %s values: %w", f.column, err)
		}
		*f.into = append([]string{}, values...)
	}
	return facets, nil
}

// deploymentAnchorQuery reads the incident's service and its first alert: the oldest linked alert, by gateway time then
// number, whose service and environment (lower case, trimmed) are the deployment key. The alert columns are NULL when
// the incident has no alert; no row means no such incident.
const deploymentAnchorQuery = `SELECT i.service_id::text, f.gateway_received_on,
lower(btrim(coalesce(f.service, ''))), lower(btrim(coalesce(f.environment, '')))
FROM incident i
LEFT JOIN LATERAL (
  SELECT a.service, a.environment, a.gateway_received_on FROM alert a
  WHERE a.incident_id = i.id
  ORDER BY a.gateway_received_on, a.number
  LIMIT 1
) f ON true
WHERE i.id = $1::uuid`

// deploymentAlertsWhere matches the same deployment key inside the window, leaving out the incident's own alerts. The
// key is computed here and nowhere else; gateway_received_on's index bounds the rows before the key is compared.
const deploymentAlertsWhere = ` WHERE a.gateway_received_on BETWEEN $3 AND $4
AND lower(btrim(a.service)) = $1 AND lower(btrim(a.environment)) = $2
AND a.incident_id IS DISTINCT FROM $5::uuid`

func (r *sreAlertRepository) DeploymentAlerts(ctx context.Context, q domain.DeploymentAlertsQuery) (*domain.IncidentDeploymentAlerts, error) {
	var serviceID *string
	var first *time.Time
	var service, environment string
	err := r.db.QueryRow(ctx, deploymentAnchorQuery, q.IncidentID).Scan(&serviceID, &first, &service, &environment)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("incident %s first alert: %w", q.IncidentID, err)
	}
	out := &domain.IncidentDeploymentAlerts{Alerts: []domain.SreAlertListItem{}}
	switch {
	// An incident on the default service took it because CSM did not know its alert's service, so that name is no
	// deployment to group by.
	case q.DefaultServiceID != "" && serviceID != nil && strings.EqualFold(*serviceID, q.DefaultServiceID):
		out.Status = domain.DeploymentAlertsDefaultService
		return out, nil
	case first == nil:
		out.Status = domain.DeploymentAlertsNoAlerts
		return out, nil
	case service == "" || environment == "":
		out.Status = domain.DeploymentAlertsNoDeployment
		return out, nil
	}
	start, end := first.Add(-q.Window), first.Add(q.Window)
	out.Status, out.Service, out.Environment, out.WindowStart, out.WindowEnd = domain.DeploymentAlertsListed, service, environment, &start, &end
	args := []any{service, environment, start, end, q.IncidentID}
	if err := r.db.QueryRow(ctx, `SELECT count(*)`+sreAlertFrom+deploymentAlertsWhere, args...).Scan(&out.Total); err != nil {
		return nil, fmt.Errorf("count deployment alerts of incident %s: %w", q.IncidentID, err)
	}
	if out.Total == 0 {
		return out, nil
	}
	rows, err := r.db.Query(ctx, `SELECT `+sreAlertListColumns+sreAlertFrom+deploymentAlertsWhere+
		` ORDER BY a.gateway_received_on, a.number LIMIT $6`, append(args, q.Limit)...)
	if err != nil {
		return nil, fmt.Errorf("deployment alerts of incident %s: %w", q.IncidentID, err)
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (domain.SreAlertListItem, error) {
		var item domain.SreAlertListItem
		var inc sreAlertIncidentCols
		if err := row.Scan(sreAlertListDests(&item, &inc)...); err != nil {
			return item, err
		}
		item.Incident = inc.ref()
		return item, nil
	})
	if err != nil {
		return nil, fmt.Errorf("deployment alerts of incident %s: %w", q.IncidentID, err)
	}
	out.Alerts = append(out.Alerts, items...)
	return out, nil
}
