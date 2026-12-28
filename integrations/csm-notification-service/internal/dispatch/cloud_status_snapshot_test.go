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

package dispatch

import (
	"context"
	"errors"
	"testing"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/eventbus"
	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/statuspage"
)

func snapshotRecord(heartbeat bool) eventbus.Record {
	hb := "false"
	if heartbeat {
		hb = "true"
	}
	return eventbus.Record{Value: []byte(`{"type":"cloud_status.snapshot","entityId":"choreo","payload":{` +
		`"cloud":"choreo","generatedAt":"2026-12-23T10:00:00.000Z","heartbeat":` + hb + `,` +
		`"monitors":{"cp - us":[]},"incidents":{"2026-12":{"incidents":[]}},"availabilities":{"cp - us":[]}}}`)}
}

type fakeSnapshotPage struct {
	err   error
	posts []statuspage.Snapshot
}

func (f *fakeSnapshotPage) PostSnapshot(_ context.Context, s statuspage.Snapshot) error {
	f.posts = append(f.posts, s)
	return f.err
}

func TestDispatcher_Handle_CloudStatusSnapshot_PostsTheState(t *testing.T) {
	page := &fakeSnapshotPage{}
	d := newTestDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, &mockCallSender{}).WithSnapshotStatusPage(page)
	if err := d.Handle(context.Background(), snapshotRecord(true)); err != nil {
		t.Fatalf("Handle() error = %v", err)
	}
	if len(page.posts) != 1 {
		t.Fatalf("posts = %d, want 1", len(page.posts))
	}
	got := page.posts[0]
	if got.Cloud != "choreo" || got.GeneratedAt != "2026-12-23T10:00:00.000Z" || !got.Heartbeat {
		t.Errorf("posted %+v", got)
	}
	if string(got.Monitors) != `{"cp - us":[]}` || string(got.Incidents) != `{"2026-12":{"incidents":[]}}` {
		t.Errorf("documents must pass through verbatim: %s / %s", got.Monitors, got.Incidents)
	}
}

func TestDispatcher_Handle_CloudStatusSnapshot_FailureIsNotRetried(t *testing.T) {
	page := &fakeSnapshotPage{err: errors.New("dashboard for choreo returned 503")}
	d := newTestDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, &mockCallSender{}).WithSnapshotStatusPage(page)
	if err := d.Handle(context.Background(), snapshotRecord(false)); err != nil {
		t.Fatalf("a failed post must be acknowledged, not retried; Handle() error = %v", err)
	}
	if len(page.posts) != 1 {
		t.Errorf("posts = %d, want exactly one attempt", len(page.posts))
	}
}

func TestDispatcher_Handle_CloudStatusSnapshot_UnconfiguredIsDropped(t *testing.T) {
	d := newTestDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, &mockCallSender{})
	if err := d.Handle(context.Background(), snapshotRecord(true)); err != nil {
		t.Fatalf("without a snapshot page the record is consumed; Handle() error = %v", err)
	}
}

// The existing status page is not involved: a snapshot never reaches the
// outage.status_page_due poster or its delivery reports.
func TestDispatcher_Handle_CloudStatusSnapshot_LeavesTheOtherPageAlone(t *testing.T) {
	page, reports := &fakeStatusPage{}, &fakeDeliveryReports{}
	snap := &fakeSnapshotPage{}
	d := newTestDispatcher(&mockEmailSender{}, &mockGoogleChatSender{}, &mockCallSender{}).WithStatusPage(page, reports).WithSnapshotStatusPage(snap)
	if err := d.Handle(context.Background(), snapshotRecord(false)); err != nil {
		t.Fatal(err)
	}
	if len(page.posts) != 0 || len(reports.claims) != 0 || len(reports.reports) != 0 {
		t.Errorf("the outage.status_page_due path was touched: posts=%v claims=%v reports=%v", page.posts, reports.claims, reports.reports)
	}
	if len(snap.posts) != 1 {
		t.Errorf("snapshot posts = %d", len(snap.posts))
	}
}
