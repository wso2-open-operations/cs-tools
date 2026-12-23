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

package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/service"
)

type fakeSnapshotDashboard struct {
	fail map[string]bool
}

func (f *fakeSnapshotDashboard) Monitors(_ context.Context, cloud string) (domain.CloudStatusMonitorsResponse, error) {
	if f.fail[cloud] {
		return nil, errors.New("monitors unavailable")
	}
	return domain.CloudStatusMonitorsResponse{"cp - us": {{DisplayName: "Control plane"}}}, nil
}
func (f *fakeSnapshotDashboard) Incidents(_ context.Context, cloud string) (domain.CloudStatusIncidentsResponse, error) {
	return domain.CloudStatusIncidentsResponse{"2026-12": {Incidents: []domain.CloudStatusIncident{{ID: "OUT-" + cloud}}}}, nil
}
func (f *fakeSnapshotDashboard) Availabilities(_ context.Context, cloud string) (domain.CloudAvailabilitiesResponse, error) {
	return domain.CloudAvailabilitiesResponse{"cp - us": {}}, nil
}
func (f *fakeSnapshotDashboard) AvailabilityHistory(context.Context, string) (domain.CloudAvailabilityHistoryResponse, error) {
	return nil, nil
}
func (f *fakeSnapshotDashboard) IncidentDetail(context.Context, string, string) (any, error) {
	return nil, nil
}

type published struct {
	eventType events.Type
	entityID  string
	payload   events.CloudStatusSnapshotPayload
}

type fakeSnapshotPublisher struct {
	events []published
	fail   bool
}

func (f *fakeSnapshotPublisher) Publish(_ context.Context, eventType events.Type, entityID string, payload json.RawMessage) error {
	if f.fail {
		return errors.New("broker down")
	}
	var p events.CloudStatusSnapshotPayload
	if err := json.Unmarshal(payload, &p); err != nil {
		return err
	}
	f.events = append(f.events, published{eventType, entityID, p})
	return nil
}
func (f *fakeSnapshotPublisher) Close() {}

func testCatalog(slugs ...string) func(ctx context.Context) (domain.CloudCatalog, error) {
	defs := make([]domain.CloudDefinition, 0, len(slugs))
	for _, s := range slugs {
		defs = append(defs, domain.CloudDefinition{Slug: s, DisplayName: strings.ToUpper(s), OfferingKey: strings.ToUpper(strings.ReplaceAll(s, "-", "_"))})
	}
	return service.NewCloudCatalogLoader(func(context.Context) ([]domain.CloudDefinition, error) { return defs, nil })
}

func TestSnapshotPublishCloudCarriesTheThreeDocuments(t *testing.T) {
	pub := &fakeSnapshotPublisher{}
	svc := service.NewCloudStatusSnapshotService(&fakeSnapshotDashboard{}, testCatalog("choreo"), pub)
	if err := svc.PublishCloud(context.Background(), "choreo", true); err != nil {
		t.Fatalf("PublishCloud: %v", err)
	}
	if len(pub.events) != 1 {
		t.Fatalf("published %d events, want 1", len(pub.events))
	}
	got := pub.events[0]
	if got.eventType != events.TypeCloudStatusSnapshot || got.entityID != "choreo" {
		t.Errorf("event = %s for %q; want cloud_status.snapshot keyed by the slug", got.eventType, got.entityID)
	}
	if got.payload.Cloud != "choreo" || !got.payload.Heartbeat {
		t.Errorf("payload cloud/heartbeat = %q/%v", got.payload.Cloud, got.payload.Heartbeat)
	}
	if _, err := time.Parse("2006-01-02T15:04:05.000Z", got.payload.GeneratedAt); err != nil {
		t.Errorf("generatedAt %q is not ISO-8601 UTC with milliseconds: %v", got.payload.GeneratedAt, err)
	}
	var monitors domain.CloudStatusMonitorsResponse
	if err := json.Unmarshal(got.payload.Monitors, &monitors); err != nil || len(monitors["cp - us"]) != 1 {
		t.Errorf("monitors document = %s", got.payload.Monitors)
	}
	var incidents domain.CloudStatusIncidentsResponse
	if err := json.Unmarshal(got.payload.Incidents, &incidents); err != nil || incidents["2026-12"].Incidents[0].ID != "OUT-choreo" {
		t.Errorf("incidents document = %s", got.payload.Incidents)
	}
	if len(got.payload.Availabilities) == 0 {
		t.Errorf("availabilities document missing")
	}
}

func TestSnapshotPublishAllContinuesPastAFailedCloud(t *testing.T) {
	pub := &fakeSnapshotPublisher{}
	svc := service.NewCloudStatusSnapshotService(&fakeSnapshotDashboard{fail: map[string]bool{"bijira": true}}, testCatalog("choreo", "bijira", "asgardeo"), pub)
	resp, err := svc.PublishAll(context.Background(), true)
	if err != nil {
		t.Fatalf("PublishAll: %v", err)
	}
	if resp.Clouds != 3 || resp.Published != 2 || strings.Join(resp.Failed, ",") != "bijira" {
		t.Errorf("resp = %+v, want 3 clouds, 2 published, bijira failed", resp)
	}
	if len(pub.events) != 2 || pub.events[0].entityID != "asgardeo" || pub.events[1].entityID != "choreo" {
		t.Errorf("published %v; want the other two, in slug order", pub.events)
	}
}

func TestSnapshotWithoutAPublisherRefuses(t *testing.T) {
	svc := service.NewCloudStatusSnapshotService(&fakeSnapshotDashboard{}, testCatalog("choreo"), nil)
	if err := svc.PublishCloud(context.Background(), "choreo", false); !errors.Is(err, service.ErrNoCloudSnapshotPublisher) {
		t.Errorf("err = %v", err)
	}
	if _, err := svc.PublishAll(context.Background(), false); !errors.Is(err, service.ErrNoCloudSnapshotPublisher) {
		t.Errorf("PublishAll err = %v", err)
	}
}

type fakeCloudStatus struct {
	service.CloudStatusService
	handled [][]string
	err     error
}

func (f *fakeCloudStatus) HandleOutages(_ context.Context, ids []string) error {
	f.handled = append(f.handled, ids)
	return f.err
}

func TestHandleOutagesPublishesASnapshotPerAffectedCloud(t *testing.T) {
	pub := &fakeSnapshotPublisher{}
	snapshots := service.NewCloudStatusSnapshotService(&fakeSnapshotDashboard{}, testCatalog("choreo", "choreo-eu"), pub)
	inner := &fakeCloudStatus{err: errors.New("decision failed")}
	affected := func(_ context.Context, outageID string) ([]string, error) {
		switch outageID {
		case "o1":
			return []string{"CHOREO", "CHOREO_EU"}, nil
		case "o2":
			return []string{"CHOREO", "UNKNOWN_OFFERING"}, nil
		}
		return nil, errors.New("no such outage")
	}
	svc := service.WithCloudStatusSnapshots(inner, snapshots, affected, testCatalog("choreo", "choreo-eu"))

	err := svc.HandleOutages(context.Background(), []string{"o1", "o2", "o3"})
	if err == nil || err.Error() != "decision failed" {
		t.Errorf("the inner decision's error must be returned; got %v", err)
	}
	if len(inner.handled) != 1 {
		t.Errorf("inner HandleOutages calls = %d", len(inner.handled))
	}
	var slugs []string
	for _, e := range pub.events {
		if e.payload.Heartbeat {
			t.Errorf("a write snapshot must not be marked heartbeat")
		}
		slugs = append(slugs, e.entityID)
	}
	if strings.Join(slugs, ",") != "choreo,choreo-eu" {
		t.Errorf("snapshots published for %v; want each affected cloud once, in order, unknown offerings skipped", slugs)
	}
}

func TestWithCloudStatusSnapshotsNilIsTheServiceItself(t *testing.T) {
	inner := &fakeCloudStatus{}
	if got := service.WithCloudStatusSnapshots(inner, nil, nil, nil); got != service.CloudStatusService(inner) {
		t.Error("nil snapshots must leave the service untouched")
	}
}

func TestHeartbeatPublishesEveryCloudOnEachTick(t *testing.T) {
	pub := &fakeSnapshotPublisher{}
	snapshots := service.NewCloudStatusSnapshotService(&fakeSnapshotDashboard{}, testCatalog("choreo", "asgardeo"), pub)
	hb := &service.CloudStatusSnapshotHeartbeat{Snapshots: snapshots, Interval: 20 * time.Millisecond}
	ctx, cancel := context.WithTimeout(context.Background(), 75*time.Millisecond)
	defer cancel()
	hb.Run(ctx)
	if n := len(pub.events); n < 4 || n%2 != 0 {
		t.Errorf("published %d snapshots in three ticks of two clouds; want an even count of at least 4", n)
	}
	for _, e := range pub.events {
		if !e.payload.Heartbeat {
			t.Fatalf("heartbeat snapshots must be marked heartbeat")
		}
	}
	none := &service.CloudStatusSnapshotHeartbeat{Snapshots: snapshots, Interval: 0}
	none.Run(context.Background()) // returns at once: no interval, no heartbeat
}
