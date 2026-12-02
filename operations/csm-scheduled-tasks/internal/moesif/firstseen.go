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

package moesif

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// defaultMaxCompanies bounds the organisations FirstSeen reads per group.
const defaultMaxCompanies = 5000

// maxGroups bounds the groups (platforms) FirstSeen reads. Moesif orders them by event
// count, so a group past the limit is reported as truncated rather than silently missing.
const maxGroups = 100

// FirstSeenQuery asks when each company was first seen, per group, among the
// events of the named actions in [From, To).
type FirstSeenQuery struct {
	From, To time.Time
	// ActionField and Actions select the events (e.g. "action_name.raw").
	ActionField string
	Actions     []string
	// GroupField splits them (e.g. "metadata.platform.raw"); CompanyField names the
	// organisation (e.g. "company_id.raw").
	GroupField, CompanyField string
	// MaxCompanies bounds the organisations read per group; <= 0 is defaultMaxCompanies.
	MaxCompanies int
}

// FirstSeen is the earliest event of one company in one group.
type FirstSeen struct {
	Group, Company string
	At             time.Time
}

// FirstSeen returns one row per (group, company): the time of its earliest event,
// so the caller reads one record for each pair instead of every event. truncated
// is true when a group holds more companies than MaxCompanies, or there are more groups
// than maxGroups, so rows are missing.
func (c *Client) FirstSeen(ctx context.Context, q FirstSeenQuery) (rows []FirstSeen, truncated bool, err error) {
	if q.ActionField == "" || len(q.Actions) == 0 || q.GroupField == "" || q.CompanyField == "" {
		return nil, false, errors.New("moesif: a first-seen query needs the action, group and company fields and the actions")
	}
	size := q.MaxCompanies
	if size <= 0 {
		size = defaultMaxCompanies
	}
	body := map[string]any{
		"size": 0,
		// The filter goes in "query": aggregations ignore a post_filter.
		"query": map[string]any{"bool": map[string]any{"filter": []map[string]any{
			{"terms": map[string]any{q.ActionField: q.Actions}},
		}}},
		"aggs": map[string]any{"group": map[string]any{
			"terms": map[string]any{"field": q.GroupField, "size": maxGroups},
			"aggs": map[string]any{"company": map[string]any{
				"terms": map[string]any{"field": q.CompanyField, "size": size},
				"aggs":  map[string]any{"first": map[string]any{"min": map[string]any{"field": "request.time"}}},
			}},
		}},
	}
	raw, err := c.search(ctx, q.From, q.To, body)
	if err != nil {
		return nil, false, err
	}

	var parsed struct {
		Aggregations struct {
			Group struct {
				// Events in the groups past maxGroups: a platform may be missing.
				Other   json.Number `json:"sum_other_doc_count"`
				Buckets []struct {
					Key     string `json:"key"`
					Company struct {
						Other   json.Number `json:"sum_other_doc_count"`
						Buckets []struct {
							Key   string `json:"key"`
							First struct {
								Value *float64 `json:"value"`
							} `json:"first"`
						} `json:"buckets"`
					} `json:"company"`
				} `json:"buckets"`
			} `json:"group"`
		} `json:"aggregations"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&parsed); err != nil {
		return nil, false, errors.New("moesif: first-seen response is unreadable")
	}
	if n, err := parsed.Aggregations.Group.Other.Int64(); err == nil && n > 0 {
		truncated = true
	}
	for _, g := range parsed.Aggregations.Group.Buckets {
		if n, err := g.Company.Other.Int64(); err == nil && n > 0 {
			truncated = true
		}
		for _, b := range g.Company.Buckets {
			if b.First.Value == nil {
				continue
			}
			ms := int64(*b.First.Value)
			rows = append(rows, FirstSeen{Group: g.Key, Company: b.Key, At: time.UnixMilli(ms).UTC()})
		}
	}
	if parsed.Aggregations.Group.Buckets == nil && len(raw) > 0 && !bytes.Contains(raw, []byte("aggregations")) {
		return nil, false, fmt.Errorf("moesif: first-seen response has no aggregations")
	}
	return rows, truncated, nil
}
