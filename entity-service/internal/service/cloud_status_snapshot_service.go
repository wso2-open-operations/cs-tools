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
	"sort"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
)

// CloudStatusSnapshotService publishes cloud_status.snapshot: one cloud's
// complete public status, built from the same reads the cloud status API
// serves, so a status page that takes snapshots needs no polls.
type CloudStatusSnapshotService interface {
	// PublishCloud builds and publishes the snapshot of one cloud slug.
	PublishCloud(ctx context.Context, slug string, heartbeat bool) error
	// PublishAll does so for every registered cloud, continuing past a
	// cloud that fails and naming it in the response.
	PublishAll(ctx context.Context, heartbeat bool) (domain.CloudStatusSnapshotPublishResponse, error)
}

// snapshotTimeLayout is ISO-8601 UTC with milliseconds, the layout the
// status page parses.
const snapshotTimeLayout = "2006-01-02T15:04:05.000Z"

// ErrNoCloudSnapshotPublisher: the operations topic is not configured, so
// no snapshot can leave this service.
var ErrNoCloudSnapshotPublisher = errors.New("cloud status snapshots: no event publisher configured")

type cloudStatusSnapshotService struct {
	dashboard CloudStatusDashboardService
	catalog   func(ctx context.Context) (domain.CloudCatalog, error)
	publisher EventPublisherService
	now       func() time.Time
}

// NewCloudStatusSnapshotService constructs a CloudStatusSnapshotService
// over the dashboard reads, the cloud registry and the operations topic
// publisher.
func NewCloudStatusSnapshotService(dashboard CloudStatusDashboardService, catalog func(ctx context.Context) (domain.CloudCatalog, error), publisher EventPublisherService) CloudStatusSnapshotService {
	return &cloudStatusSnapshotService{dashboard: dashboard, catalog: catalog, publisher: publisher, now: time.Now}
}

func (s *cloudStatusSnapshotService) PublishCloud(ctx context.Context, slug string, heartbeat bool) error {
	if s.publisher == nil {
		return ErrNoCloudSnapshotPublisher
	}
	// All three reads before any publish, and the generation instant
	// before the reads: a snapshot is a consistent picture as of a moment
	// no later than any document in it.
	generatedAt := s.now().UTC()
	monitors, err := s.dashboard.Monitors(ctx, slug)
	if err != nil {
		return fmt.Errorf("cloud status snapshot %s: monitors: %w", slug, err)
	}
	incidents, err := s.dashboard.Incidents(ctx, slug)
	if err != nil {
		return fmt.Errorf("cloud status snapshot %s: incidents: %w", slug, err)
	}
	availabilities, err := s.dashboard.Availabilities(ctx, slug)
	if err != nil {
		return fmt.Errorf("cloud status snapshot %s: availabilities: %w", slug, err)
	}
	rawMonitors, err := json.Marshal(monitors)
	if err != nil {
		return fmt.Errorf("cloud status snapshot %s: encode monitors: %w", slug, err)
	}
	rawIncidents, err := json.Marshal(incidents)
	if err != nil {
		return fmt.Errorf("cloud status snapshot %s: encode incidents: %w", slug, err)
	}
	rawAvailabilities, err := json.Marshal(availabilities)
	if err != nil {
		return fmt.Errorf("cloud status snapshot %s: encode availabilities: %w", slug, err)
	}
	payload, err := json.Marshal(events.CloudStatusSnapshotPayload{
		Cloud:          slug,
		GeneratedAt:    generatedAt.Format(snapshotTimeLayout),
		Heartbeat:      heartbeat,
		Monitors:       rawMonitors,
		Incidents:      rawIncidents,
		Availabilities: rawAvailabilities,
	})
	if err != nil {
		return fmt.Errorf("cloud status snapshot %s: encode: %w", slug, err)
	}
	// Keyed by the slug: a cloud's snapshots share a partition and arrive
	// in order. Publish records its own failure row; nothing more to do
	// here, the next snapshot supersedes this one.
	if err := s.publisher.Publish(ctx, events.TypeCloudStatusSnapshot, slug, payload); err != nil {
		return fmt.Errorf("cloud status snapshot %s: %w", slug, err)
	}
	slog.InfoContext(ctx, "cloud status: published snapshot",
		"cloud", slug, "heartbeat", heartbeat, "bytes", len(payload))
	return nil
}

func (s *cloudStatusSnapshotService) PublishAll(ctx context.Context, heartbeat bool) (domain.CloudStatusSnapshotPublishResponse, error) {
	if s.publisher == nil {
		return domain.CloudStatusSnapshotPublishResponse{}, ErrNoCloudSnapshotPublisher
	}
	catalog, err := s.catalog(ctx)
	if err != nil {
		return domain.CloudStatusSnapshotPublishResponse{}, fmt.Errorf("cloud status snapshot: cloud registry: %w", err)
	}
	resp := domain.CloudStatusSnapshotPublishResponse{Failed: []string{}}
	for _, slug := range catalog.SortedSlugs() {
		resp.Clouds++
		if err := s.PublishCloud(ctx, slug, heartbeat); err != nil {
			// One cloud's failure must not cost the others their snapshot;
			// the failure is logged here and, when it was the publish,
			// recorded by the publisher.
			slog.ErrorContext(ctx, "cloud status: snapshot not published", "cloud", slug, "heartbeat", heartbeat, "err", err)
			resp.Failed = append(resp.Failed, slug)
			continue
		}
		resp.Published++
	}
	sort.Strings(resp.Failed)
	return resp, nil
}

// cloudStatusSnapshots is the CloudStatusService decorator that publishes a
// snapshot of every cloud an outage touches once the outage's transition
// has been handled, so a status page learns of a change by its state and
// not only by its name.
type cloudStatusSnapshots struct {
	CloudStatusService
	snapshots CloudStatusSnapshotService
	affected  func(ctx context.Context, outageID string) ([]string, error)
	catalog   func(ctx context.Context) (domain.CloudCatalog, error)
}

// WithCloudStatusSnapshots wraps svc so HandleOutages also publishes a
// snapshot for every cloud the named outages affect. affected returns an
// outage's cloud offering keys (CloudStatusRepository.AffectedClouds,
// bound to the in-scope services); catalog maps them to slugs. The
// decision in svc runs first and its error is returned; the snapshots are
// published either way, since the outage was written whether or not a
// transition was owed, and an incident update is a change the page shows.
func WithCloudStatusSnapshots(svc CloudStatusService, snapshots CloudStatusSnapshotService,
	affected func(ctx context.Context, outageID string) ([]string, error),
	catalog func(ctx context.Context) (domain.CloudCatalog, error)) CloudStatusService {
	if snapshots == nil {
		return svc
	}
	return &cloudStatusSnapshots{CloudStatusService: svc, snapshots: snapshots, affected: affected, catalog: catalog}
}

func (s *cloudStatusSnapshots) HandleOutages(ctx context.Context, outageIDs []string) error {
	handleErr := s.CloudStatusService.HandleOutages(ctx, outageIDs)
	cat, err := s.catalog(ctx)
	if err != nil {
		slog.ErrorContext(ctx, "cloud status: cloud registry unavailable; no snapshot after outage write", "err", err)
		return handleErr
	}
	slugs := map[string]bool{}
	for _, id := range outageIDs {
		offerings, err := s.affected(ctx, id)
		if err != nil {
			slog.ErrorContext(ctx, "cloud status: affected clouds unavailable; no snapshot for this outage", "outageId", id, "err", err)
			continue
		}
		for _, offering := range offerings {
			if slug := cat.SlugForOffering(offering); slug != "" {
				slugs[slug] = true
			}
		}
	}
	ordered := make([]string, 0, len(slugs))
	for slug := range slugs {
		ordered = append(ordered, slug)
	}
	sort.Strings(ordered)
	for _, slug := range ordered {
		if err := s.snapshots.PublishCloud(ctx, slug, false); err != nil {
			slog.ErrorContext(ctx, "cloud status: snapshot after outage write not published; the heartbeat will carry the state", "cloud", slug, "err", err)
		}
	}
	return handleErr
}

// CloudStatusSnapshotHeartbeat publishes every cloud's snapshot on a fixed
// interval: the backstop that makes a lost change snapshot a delay rather
// than a wrong page, and the clock a status page measures staleness by.
// Every replica runs one; the receiver keeps the newest per cloud, so two
// heartbeats a minute apart are one more than needed, never a conflict.
type CloudStatusSnapshotHeartbeat struct {
	Snapshots CloudStatusSnapshotService
	Interval  time.Duration
}

// Run publishes on every tick until ctx ends. The first tick is one
// interval after start, not at start: a fresh replica should not send a
// snapshot before the pool and registry have settled.
func (h *CloudStatusSnapshotHeartbeat) Run(ctx context.Context) {
	if h.Interval <= 0 {
		return
	}
	slog.InfoContext(ctx, "cloud status: snapshot heartbeat started", "interval", h.Interval.String())
	ticker := time.NewTicker(h.Interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			slog.InfoContext(ctx, "cloud status: snapshot heartbeat stopped")
			return
		case <-ticker.C:
			h.tick(ctx)
		}
	}
}

func (h *CloudStatusSnapshotHeartbeat) tick(ctx context.Context) {
	tickCtx, cancel := context.WithTimeout(ctx, h.Interval)
	defer cancel()
	resp, err := h.Snapshots.PublishAll(tickCtx, true)
	if err != nil {
		slog.ErrorContext(ctx, "cloud status: heartbeat failed", "err", err)
		return
	}
	if len(resp.Failed) > 0 {
		slog.WarnContext(ctx, "cloud status: heartbeat published with failures",
			"clouds", resp.Clouds, "published", resp.Published, "failed", resp.Failed)
	}
}
