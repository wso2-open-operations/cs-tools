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

package dashboard

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/entity"
)

// The system dashboards are the dashboards every user sees. They are rows in
// the database, read through the entity service; this backend never writes
// them. An operator adds or changes one with SQL (see the README).

// listCacheTTL is how long a fetched dashboard list is served from memory, so
// a change shows up within this long.
const listCacheTTL = 15 * time.Second

// Store is the part of the entity client the system dashboards need.
type Store interface {
	ListSystemDashboards(ctx context.Context) ([]entity.SystemDashboard, error)
}

// NewSystemRegistry builds a registry that serves the dashboards in store,
// with the shared catalogues read at startup (see LoadCatalogues; nil for
// none).
func NewSystemRegistry(store Store, presets map[string]map[string]any, sections map[string]SharedSection) *Registry {
	return &Registry{store: store, presets: presets, sections: sections}
}

// DecodeStored decodes and checks one stored definition: the dashboard JSON,
// widgets keyed "id". Shared presets and "includeSections" are expanded from
// the given catalogues (nil for none), and a reference they do not define is
// an error. The
// implied "type" filter is added to case widgets, whether or not the stored
// text carries it. key identifies the row in errors, and is the dashboard's id
// when the definition has none.
func DecodeStored(key, definition string, presets map[string]map[string]any, sections map[string]SharedSection) (Dashboard, error) {
	var d Dashboard
	if err := json.Unmarshal([]byte(definition), &d); err != nil {
		return Dashboard{}, fmt.Errorf("dashboard definitions: system dashboard %q: %w", key, err)
	}
	if d.ID == "" {
		d.ID = key
	}
	// A definition copied from a served one already carries the filter
	// finalize adds; drop it first so that is not warned about on every read.
	StripImpliedTypeFilters(&d)
	out, err := finalize([]sourced{{dashboard: d, source: fmt.Sprintf("system dashboard %q", key)}}, false, presets, sections)
	if err != nil {
		return Dashboard{}, err
	}
	return out[0], nil
}

// List returns every dashboard, ordered by display name then id for a registry
// backed by a store. A failed read is an error, never an empty list.
//
// A row that cannot be served (not JSON, or invalid) is logged and left out,
// so one bad row does not take the others with it; when every row is like that
// the read fails.
//
// The lock is not held while reading the store, so one slow or cancelled
// request does not stall the others; requests that arrive together after the
// cache expires each read it. Callers must not modify what is returned.
func (r *Registry) List(ctx context.Context) ([]Dashboard, error) {
	if r == nil {
		return nil, nil
	}
	if r.store == nil {
		return r.static, nil
	}

	r.mu.Lock()
	cached, fetchedAt := r.cache, r.fetchedAt
	r.mu.Unlock()
	if !fetchedAt.IsZero() && time.Since(fetchedAt) < listCacheTTL {
		return cached, nil
	}

	started := time.Now()
	records, err := r.store.ListSystemDashboards(ctx)
	if err != nil {
		return nil, fmt.Errorf("list system dashboards: %w", err)
	}
	dashboards, err := decodeRecords(ctx, records, r.presets, r.sections)
	if err != nil {
		return nil, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	// A read that started earlier than the cached one must not replace it.
	if started.After(r.fetchedAt) {
		r.cache, r.fetchedAt = dashboards, started
	}
	return dashboards, nil
}

// decodeRecords turns the stored rows into the dashboards to serve, in picker
// order.
func decodeRecords(ctx context.Context, records []entity.SystemDashboard, presets map[string]map[string]any, sections map[string]SharedSection) ([]Dashboard, error) {
	dashboards := make([]Dashboard, 0, len(records))
	loaded := make([]sourced, 0, len(records))
	seen := make(map[string]bool, len(records))
	for _, rec := range records {
		d, err := DecodeStored(rec.Key, rec.Definition, presets, sections)
		if err != nil {
			slog.ErrorContext(ctx, "system dashboard cannot be served; leaving it out", "key", rec.Key, "err", err)
			continue
		}
		if seen[d.ID] {
			slog.ErrorContext(ctx, "system dashboard has the same id as another; leaving it out", "key", rec.Key, "id", d.ID)
			continue
		}
		seen[d.ID] = true
		dashboards = append(dashboards, d)
		loaded = append(loaded, sourced{dashboard: d, source: fmt.Sprintf("system dashboard %q", rec.Key)})
	}
	if len(records) > 0 && len(dashboards) == 0 {
		return nil, fmt.Errorf("none of the %d stored system dashboards can be served", len(records))
	}
	// Two defaults of one type, or two dashboards claiming one team, are both
	// still served; the picker takes the first in list order.
	if err := validate(loaded, false); err != nil {
		slog.WarnContext(ctx, "system dashboards conflict with each other", "err", err)
	}

	sort.SliceStable(dashboards, func(i, j int) bool {
		a, b := strings.ToLower(dashboards[i].DisplayName), strings.ToLower(dashboards[j].DisplayName)
		if a != b {
			return a < b
		}
		return dashboards[i].ID < dashboards[j].ID
	})
	return dashboards, nil
}

// Get looks a dashboard up by id, reporting a failed read.
func (r *Registry) Get(ctx context.Context, id string) (Dashboard, bool, error) {
	dashboards, err := r.List(ctx)
	if err != nil {
		return Dashboard{}, false, err
	}
	for _, d := range dashboards {
		if d.ID == id {
			return d, true, nil
		}
	}
	return Dashboard{}, false, nil
}
