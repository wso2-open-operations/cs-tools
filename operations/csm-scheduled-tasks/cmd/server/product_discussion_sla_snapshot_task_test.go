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

package main

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"time"

	"github.com/adhocore/gronx"

	acpentity "github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/entity"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/productdiscussions"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/schedule"
)

// slaSnapshotHandler runs the real handler against httptest servers standing in for the
// token endpoint and entity-service, returning the run's error and the requests the
// snapshot route received.
func slaSnapshotRun(t *testing.T, status int, body string) (error, []*http.Request) {
	return slaSnapshotRunCtx(t, context.Background(), status, body)
}

func slaSnapshotRunCtx(t *testing.T, ctx context.Context, status int, body string) (error, []*http.Request) {
	t.Helper()
	token := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"tok","token_type":"Bearer","expires_in":3600}`))
	}))
	t.Cleanup(token.Close)
	var got []*http.Request
	api := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = append(got, r.Clone(context.Background()))
		if r.ContentLength > 0 {
			t.Errorf("snapshot call sent a body of %d bytes", r.ContentLength)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(api.Close)
	c, err := acpentity.NewClient(acpentity.Config{BaseURL: api.URL, TokenURL: token.URL, ClientID: "id", ClientSecret: "s", Scopes: []string{"scope"}})
	if err != nil {
		t.Fatal(err)
	}
	return productdiscussions.RunSLASnapshot(c, "https://gateway.example", productdiscussions.SLASnapshotCallTimeout)(ctx), got
}

func captureSlog(t *testing.T) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	prev := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return &buf
}

func TestProductDiscussionSLASnapshotRun_Success(t *testing.T) {
	buf := captureSlog(t)
	err, got := slaSnapshotRun(t, 200, `{"snapshotDate":"2026-11-29","written":12,"deleted":3}`)
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if len(got) != 1 {
		t.Fatalf("requests = %d, want 1", len(got))
	}
	if got[0].URL.Query().Get("date") == "" {
		t.Error("request carries no date parameter")
	}
	if got[0].Method != http.MethodPost || got[0].URL.Path != "/product-work-items/sla-snapshots" {
		t.Errorf("request = %s %s", got[0].Method, got[0].URL.Path)
	}
	if auth := got[0].Header.Get("Authorization"); auth != "Bearer tok" {
		t.Errorf("Authorization header missing or wrong (len %d)", len(auth))
	}
	log := buf.String()
	for _, want := range []string{"snapshotDate=2026-11-29", "written=12", "deleted=3"} {
		if !strings.Contains(log, want) {
			t.Errorf("log %q lacks %q", log, want)
		}
	}
	if strings.Contains(log, "tok") && strings.Contains(log, "Bearer") {
		t.Errorf("log carries the token: %q", log)
	}
}

func TestProductDiscussionSLASnapshotRun_Non2xxFails(t *testing.T) {
	for _, status := range []int{400, 403, 409, 500, 503} {
		if err, _ := slaSnapshotRun(t, status, `{"message":"boom"}`); err == nil {
			t.Errorf("status %d: err = nil, want a failure", status)
		}
	}
}

func TestProductDiscussionSLASnapshotRun_NotFoundLogsAndSucceeds(t *testing.T) {
	buf := captureSlog(t)
	err, got := slaSnapshotRun(t, 404, `{"message":"not found"}`)
	if err != nil {
		t.Fatalf("err = %v, want nil on 404", err)
	}
	if len(got) != 1 {
		t.Errorf("requests = %d, want 1", len(got))
	}
	log := buf.String()
	if !strings.Contains(log, "level=WARN") || !strings.Contains(log, "404") || !strings.Contains(log, "/product-work-items/sla-snapshots") {
		t.Errorf("log = %q, want a 404 warning naming the path", log)
	}
}

func TestProductDiscussionSLASnapshotRun_UnreadableAnswerFails(t *testing.T) {
	if err, _ := slaSnapshotRun(t, 200, `not json`); err == nil {
		t.Error("err = nil, want a failure on an unreadable answer")
	}
}

func TestProductDiscussionSLASnapshotOffByDefault(t *testing.T) {
	for _, c := range []struct {
		val  string
		want bool
	}{{"", false}, {"true", true}, {"1", true}, {"false", false}, {"0", false}, {"garbage", false}} {
		t.Setenv("PRODUCT_DISCUSSION_SLA_SNAPSHOT_ENABLED", c.val)
		if got := productDiscussionSLASnapshotEnabled(); got != c.want {
			t.Errorf("PRODUCT_DISCUSSION_SLA_SNAPSHOT_ENABLED=%q: enabled = %v, want %v", c.val, got, c.want)
		}
	}
}

func TestProductDiscussionSLASnapshotTask(t *testing.T) {
	build := func(overrides map[string]string) registryTask {
		return productDiscussionSLASnapshotTask("https://entity.example.test", "https://auth.example.test/token", "client", "secret",
			[]string{"scope"}, overrides, nil)
	}
	task := build(nil)
	// 23:55 Asia/Kolkata is 18:25 UTC, and schedules here are read in the process's UTC.
	if task.Name != "product_discussion_sla_snapshot" || task.Schedule != "25 18 * * *" || task.MaxAttempts != 1 || task.RetryBackoff != 0 || task.Handler == nil {
		t.Errorf("task = %q %q %d %v", task.Name, task.Schedule, task.MaxAttempts, task.RetryBackoff)
	}
	if !gronx.IsValid(task.Schedule) {
		t.Errorf("default schedule %q is not a valid cron expression", task.Schedule)
	}
	if got := build(map[string]string{"product_discussion_sla_snapshot": "5 1 * * *"}).Schedule; got != "5 1 * * *" {
		t.Errorf("overridden schedule = %q", got)
	}
}

func TestProductDiscussionSLASnapshotRun_DateIsTheIST_DayOfThePeriod(t *testing.T) {
	for _, c := range []struct{ period, want string }{
		// The 23:55 IST firing, executed at the next hourly tick after IST midnight: the scheduled day.
		{"2026-11-28T18:25:00Z", "2026-11-28"},
		// A period that is already the next IST day (UTC evening of the 28th is IST the 29th at 00:00 or later).
		{"2026-11-28T18:30:00Z", "2026-11-29"},
		{"2026-11-29T05:00:00Z", "2026-11-29"},
	} {
		p, err := time.Parse(time.RFC3339, c.period)
		if err != nil {
			t.Fatal(err)
		}
		ctx := schedule.WithPeriod(context.Background(), p)
		err, got := slaSnapshotRunCtx(t, ctx, 200, `{"snapshotDate":"x","written":0,"deleted":0}`)
		if err != nil || len(got) != 1 {
			t.Fatalf("period %s: err = %v, requests = %d", c.period, err, len(got))
		}
		if d := got[0].URL.Query().Get("date"); d != c.want {
			t.Errorf("period %s: date = %q, want %q", c.period, d, c.want)
		}
	}
}

func TestProductDiscussionSLASnapshotRun_NoPeriodUsesNow(t *testing.T) {
	loc, err := time.LoadLocation("Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now().In(loc).Format("2006-01-02")
	err, got := slaSnapshotRun(t, 200, `{"snapshotDate":"x","written":0,"deleted":0}`)
	after := time.Now().In(loc).Format("2006-01-02")
	if err != nil || len(got) != 1 {
		t.Fatalf("err = %v, requests = %d", err, len(got))
	}
	if d := got[0].URL.Query().Get("date"); d != before && d != after {
		t.Errorf("date = %q, want today in Asia/Kolkata (%s)", d, before)
	}
}

func TestProductDiscussionSLASnapshotRun_BadRequestFails(t *testing.T) {
	if err, _ := slaSnapshotRun(t, 400, `{"message":"date too old"}`); err == nil {
		t.Error("err = nil, want a failure on 400")
	}
}
