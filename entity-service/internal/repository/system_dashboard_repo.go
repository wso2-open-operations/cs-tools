// Copyright (c) 2027 WSO2 LLC. (https://www.wso2.com).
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

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// SystemDashboardRepository reads system dashboards: the custom_dashboard rows
// with is_system set and no owner (migration 0294). It never reads any other
// row of the table, and writes nothing.
type SystemDashboardRepository interface {
	// List is every system dashboard with its definition, ordered by key.
	List(ctx context.Context) ([]domain.SystemDashboard, error)
	// Get is the system dashboard with this key; nil when there is none.
	Get(ctx context.Context, key string) (*domain.SystemDashboard, error)
}

type systemDashboardRepo struct {
	db *pgxpool.Pool
}

// NewSystemDashboardRepository constructs a Postgres-backed SystemDashboardRepository.
func NewSystemDashboardRepository(db *pgxpool.Pool) SystemDashboardRepository {
	return &systemDashboardRepo{db: db}
}

const systemDashboardColumns = `id::text, system_key, is_system, name, definition, created_on, updated_on`

func scanSystemDashboard(row pgx.Row) (domain.SystemDashboard, error) {
	var d domain.SystemDashboard
	err := row.Scan(&d.ID, &d.SystemKey, &d.IsSystem, &d.Name, &d.Definition, &d.CreatedOn, &d.UpdatedOn)
	return d, err
}

// List is every system dashboard ordered by key; an empty slice when there
// are none.
func (r *systemDashboardRepo) List(ctx context.Context) ([]domain.SystemDashboard, error) {
	rows, err := r.db.Query(ctx,
		`SELECT `+systemDashboardColumns+` FROM custom_dashboard
		 WHERE is_system ORDER BY system_key`)
	if err != nil {
		return nil, fmt.Errorf("list system dashboards: %w", err)
	}
	defer rows.Close()
	out := []domain.SystemDashboard{}
	for rows.Next() {
		d, err := scanSystemDashboard(rows)
		if err != nil {
			return nil, fmt.Errorf("list system dashboards: scan: %w", err)
		}
		out = append(out, d)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list system dashboards: %w", err)
	}
	return out, nil
}

// Get is the system dashboard with this key; nil when there is none.
func (r *systemDashboardRepo) Get(ctx context.Context, key string) (*domain.SystemDashboard, error) {
	d, err := scanSystemDashboard(r.db.QueryRow(ctx,
		`SELECT `+systemDashboardColumns+` FROM custom_dashboard
		 WHERE is_system AND system_key = $1`, key))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get system dashboard: %w", err)
	}
	return &d, nil
}
