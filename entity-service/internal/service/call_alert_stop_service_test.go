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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

type stubStopRepo struct {
	rows      []repository.CallAlertStopRow
	published map[string]time.Time
	name      string
	err       error
}

func (s *stubStopRepo) Create(_ context.Context, row repository.CallAlertStopRow) (domain.CallAlertStop, string, error) {
	if s.err != nil {
		return domain.CallAlertStop{}, "", s.err
	}
	s.rows = append(s.rows, row)
	return domain.CallAlertStop{ID: "stop-1", TargetType: row.TargetType, TargetID: row.TargetID,
		Reason: row.Reason, RequestedOn: row.RequestedOn}, s.name, nil
}

func (s *stubStopRepo) MarkPublished(_ context.Context, id string, at time.Time) error {
	if s.published == nil {
		s.published = map[string]time.Time{}
	}
	s.published[id] = at
	return nil
}

const stopCaseID = "7a0c3a52-3a8e-4b0e-9b52-2d4f5f1c6a10"

func stopFixture(pub EventPublisherService) (*callAlertStopService, *stubStopRepo) {
	repo := pagingFixture()
	member := func(team, role string) repository.PagingCaller {
		return repository.PagingCaller{Memberships: []repository.PagingCallerMembership{{TeamKey: team, Role: role}}}
	}
	repo.callers["sreadmin@wso2.com"] = repository.PagingCaller{GlobalRoles: []string{"sre_rota_admin"}}
	repo.callers["smeadmin@wso2.com"] = repository.PagingCaller{GlobalRoles: []string{"sme_rota_admin"}}
	repo.callers["vegalead@wso2.com"] = member("vega", "lead")
	repo.callers["vegasub@wso2.com"] = member("vega", "sub_lead")
	repo.callers["amhead@wso2.com"] = member("americas", "americas_team_lead")
	repo.callers["vegaeng@wso2.com"] = member("vega", "engineer")
	repo.callers["apollolead@wso2.com"] = member("apollo", "lead")
	stops := &stubStopRepo{name: "Ana Perera"}
	svc := NewCallAlertStopService(repo, stops, alwaysUnrestrictedAccess{}, pub, []string{"cs_admin"}).(*callAlertStopService)
	svc.now = func() time.Time { return time.Date(2026, 12, 8, 7, 5, 0, 0, time.UTC) }
	return svc, stops
}

// Who may stop call alerts, per target. A case's (CRE) calls: the portal
// admin, a CRE rota admin, the Americas Team Lead, the CRE head and the CS
// head. An incident's (SRE) calls: the portal admin, an SRE rota admin and the
// two heads. A Git issue's or an alert email's calls: any rota admin or head.
// No target at all ("may stop anything?"): any of them. No other team lead,
// of any family, and no engineer, ever.
func TestCallAlertStop_PermissionTable(t *testing.T) {
	never := []string{"vegalead@wso2.com", "vegasub@wso2.com",
		"vegaeng@wso2.com", "apollolead@wso2.com", "nobody@wso2.com"}
	for target, allowed := range map[string][]string{
		"case":       {"admin@wso2.com", "rota@wso2.com", "amhead@wso2.com", "crehead@wso2.com", "cshead@wso2.com"},
		"incident":   {"admin@wso2.com", "sreadmin@wso2.com", "crehead@wso2.com", "cshead@wso2.com"},
		"git_issue":  {"admin@wso2.com", "rota@wso2.com", "sreadmin@wso2.com", "smeadmin@wso2.com", "crehead@wso2.com", "cshead@wso2.com"},
		"mail_alert": {"admin@wso2.com", "rota@wso2.com", "sreadmin@wso2.com", "smeadmin@wso2.com", "crehead@wso2.com", "cshead@wso2.com"},
		"":           {"admin@wso2.com", "rota@wso2.com", "sreadmin@wso2.com", "smeadmin@wso2.com", "amhead@wso2.com", "crehead@wso2.com", "cshead@wso2.com"},
	} {
		want := map[string]bool{}
		for _, c := range allowed {
			want[c] = true
		}
		for _, c := range append([]string{"admin@wso2.com", "rota@wso2.com", "sreadmin@wso2.com", "smeadmin@wso2.com",
			"amhead@wso2.com", "crehead@wso2.com", "cshead@wso2.com"}, never...) {
			svc, _ := stopFixture(&mockEventPublisher{})
			got, err := svc.Permission(pagingCaller(c), target)
			if err != nil || got.CanStop != want[c] {
				t.Errorf("%q / %s: canStop=%v err=%v, want %v", target, c, got.CanStop, err, want[c])
			}
		}
	}
	svc, _ := stopFixture(&mockEventPublisher{})
	var bad *apierror.ValidationError
	if _, err := svc.Permission(pagingCaller("admin@wso2.com"), "problem"); !errors.As(err, &bad) {
		t.Errorf("unknown target type: %v, want 400", err)
	}
}

// A rota admin of the other family is refused before anything is recorded:
// an SRE rota admin cannot stop a case's calls, a CRE rota admin an incident's.
func TestCallAlertStop_OtherFamilyIsRefused(t *testing.T) {
	var forbidden *apierror.ForbiddenError
	for _, c := range []struct{ caller, target string }{
		{"sreadmin@wso2.com", "case"}, {"smeadmin@wso2.com", "case"},
		{"rota@wso2.com", "incident"}, {"smeadmin@wso2.com", "incident"},
		{"amhead@wso2.com", "incident"},
	} {
		pub := &mockEventPublisher{}
		svc, stops := stopFixture(pub)
		_, err := svc.Stop(pagingCaller(c.caller), domain.CallAlertStopRequest{TargetType: c.target, TargetID: stopCaseID, Reason: "False alarm"})
		if !errors.As(err, &forbidden) || len(stops.rows) != 0 || len(pub.calls) != 0 {
			t.Errorf("%s on a %s: %v, want 403 with nothing recorded", c.caller, c.target, err)
		}
	}
	for _, c := range []struct{ caller, target string }{{"rota@wso2.com", "case"}, {"amhead@wso2.com", "case"}, {"sreadmin@wso2.com", "incident"}, {"cshead@wso2.com", "incident"}} {
		svc, _ := stopFixture(&mockEventPublisher{})
		if _, err := svc.Stop(pagingCaller(c.caller), domain.CallAlertStopRequest{TargetType: c.target, TargetID: stopCaseID, Reason: "False alarm"}); err != nil {
			t.Errorf("%s on a %s: %v, want allowed", c.caller, c.target, err)
		}
	}
}

// A portal admin whose admin status comes only from an AUTH_ADMIN_ROLES token
// role (no stored admin role) may stop calls, as on the rota access tab; the
// match is exact, so another casing is not admin.
func TestCallAlertStop_TokenOnlyAdmin(t *testing.T) {
	tokenCaller := func(roles ...string) context.Context {
		return auth.WithIdentity(context.Background(), auth.Identity{Validated: true, UserEmail: "tokenadmin@wso2.com", Roles: roles})
	}
	svc, _ := stopFixture(&mockEventPublisher{})
	if got, err := svc.Permission(tokenCaller("cs_admin"), ""); err != nil || !got.CanStop {
		t.Fatalf("token admin: canStop=%v err=%v, want true", got.CanStop, err)
	}
	if _, err := svc.Stop(tokenCaller("cs_admin"), domain.CallAlertStopRequest{TargetType: "case", TargetID: stopCaseID, Reason: "paged by mistake"}); err != nil {
		t.Fatalf("token admin stop: %v", err)
	}
	if got, err := svc.Permission(tokenCaller("CS_ADMIN"), ""); err != nil || got.CanStop {
		t.Fatalf("other casing: canStop=%v err=%v, want false", got.CanStop, err)
	}
}

// The stop time keeps its fraction of a second: the notification service
// compares it with when a chain or page started, and a whole-second time
// would make a page raised earlier in that second look newer than the stop.
func TestCallAlertStop_RequestedAtKeepsSubSeconds(t *testing.T) {
	pub := &mockEventPublisher{}
	svc, _ := stopFixture(pub)
	svc.now = func() time.Time { return time.Date(2026, 12, 8, 7, 5, 0, 900_000_000, time.UTC) }
	if _, err := svc.Stop(pagingCaller("admin@wso2.com"), domain.CallAlertStopRequest{TargetType: "incident", TargetID: stopCaseID, Reason: "paged by mistake"}); err != nil {
		t.Fatal(err)
	}
	var p events.PagingStopRequestedPayload
	_ = json.Unmarshal(pub.calls[0].payload, &p)
	if p.RequestedAt != "2026-12-08T07:05:00.9Z" {
		t.Errorf("requestedAt = %q, want 2026-12-08T07:05:00.9Z", p.RequestedAt)
	}
}

func TestCallAlertStop_StopsAndPublishes(t *testing.T) {
	pub := &mockEventPublisher{}
	svc, stops := stopFixture(pub)
	got, err := svc.Stop(pagingCaller("crehead@wso2.com"), domain.CallAlertStopRequest{
		TargetType: "case", TargetID: " " + strings.ToUpper(stopCaseID) + " ", Reason: "  Converted case;\nalready answered  "})
	if err != nil || got.Status != domain.CallAlertStopSent || got.TargetID != stopCaseID {
		t.Fatalf("stop: %+v %v", got, err)
	}
	if len(stops.rows) != 1 || stops.rows[0].RequestedBy != "crehead@wso2.com" || stops.rows[0].Reason != "Converted case; already answered" {
		t.Fatalf("recorded %+v", stops.rows)
	}
	if _, ok := stops.published["stop-1"]; !ok {
		t.Error("the audit row was not marked published")
	}
	call, ok := findPublishCall(pub.calls, events.TypePagingStopRequested)
	if !ok || call.entityID != stopCaseID {
		t.Fatalf("published %+v", pub.calls)
	}
	dec := json.NewDecoder(bytes.NewReader(call.payload))
	dec.DisallowUnknownFields()
	var p events.PagingStopRequestedPayload
	if err := dec.Decode(&p); err != nil {
		t.Fatal(err)
	}
	want := events.PagingStopRequestedPayload{TargetType: "case", TargetID: stopCaseID,
		Reason: "Converted case; already answered", RequestedBy: "Ana Perera", RequestedAt: "2026-12-08T07:05:00Z"}
	if p != want {
		t.Errorf("payload\n got %+v\nwant %+v", p, want)
	}
}

// The name goes on a Chat card and a case note, so an email never does.
func TestCallAlertStop_NeverPublishesAnEmailAsTheName(t *testing.T) {
	for _, name := range []string{"", "ana@wso2.com"} {
		pub := &mockEventPublisher{}
		svc, stops := stopFixture(pub)
		stops.name = name
		if _, err := svc.Stop(pagingCaller("sreadmin@wso2.com"), domain.CallAlertStopRequest{TargetType: "incident", TargetID: stopCaseID, Reason: "test incident"}); err != nil {
			t.Fatal(err)
		}
		var p events.PagingStopRequestedPayload
		_ = json.Unmarshal(pub.calls[0].payload, &p)
		if p.RequestedBy != "someone" {
			t.Errorf("name %q published as %q", name, p.RequestedBy)
		}
	}
}

func TestCallAlertStop_Targets(t *testing.T) {
	for _, tc := range []struct {
		typ, id, want string
		ok            bool
	}{
		{"git_issue", "WSO2/Product-APIM#1234", "wso2/product-apim#1234", true},
		{"git_issue", "wso2/product-apim", "", false},
		{"git_issue", "wso2/product-apim#0", "", false},
		// call_alert_stop.target_id is VARCHAR(300): a longer id is a 400, not a 500.
		{"git_issue", strings.Repeat("a", 296) + "/b#1", strings.Repeat("a", 296) + "/b#1", true},
		{"git_issue", strings.Repeat("a", 297) + "/b#1", "", false},
		{"mail_alert", " Prod DB down ", "Prod DB down", true},
		{"mail_alert", "", "", false},
		{"mail_alert", "rule\x00x", "", false},
		{"case", "not-a-uuid", "", false},
		{"incident", stopCaseID, stopCaseID, true},
		{"sme", stopCaseID, "", false},
	} {
		pub := &mockEventPublisher{}
		svc, _ := stopFixture(pub)
		got, err := svc.Stop(pagingCaller("admin@wso2.com"), domain.CallAlertStopRequest{TargetType: tc.typ, TargetID: tc.id, Reason: "wrong team paged"})
		var bad *apierror.ValidationError
		switch {
		case tc.ok && (err != nil || got.TargetID != tc.want || pub.calls[0].entityID != tc.want):
			t.Errorf("%s %q: %+v %v", tc.typ, tc.id, got, err)
		case !tc.ok && (!errors.As(err, &bad) || len(pub.calls) != 0):
			t.Errorf("%s %q: %v, want 400 and nothing published", tc.typ, tc.id, err)
		}
	}
}

func TestCallAlertStop_Refusals(t *testing.T) {
	req := domain.CallAlertStopRequest{TargetType: "case", TargetID: stopCaseID, Reason: "paged by mistake"}
	var bad *apierror.ValidationError
	var forbidden *apierror.ForbiddenError
	var unavailable *apierror.ServiceUnavailableError

	for _, reason := range []string{"", "  ", "ok", strings.Repeat("x", 501)} {
		svc, stops := stopFixture(&mockEventPublisher{})
		r := req
		r.Reason = reason
		if _, err := svc.Stop(pagingCaller("admin@wso2.com"), r); !errors.As(err, &bad) || len(stops.rows) != 0 {
			t.Errorf("reason %q: %v", reason, err)
		}
	}
	for _, ctx := range []context.Context{pagingCaller("vegaeng@wso2.com"), pagingCaller("vegalead@wso2.com"), pagingCaller("apollolead@wso2.com"),
		auth.WithIdentity(context.Background(), auth.Identity{Validated: true})} {
		pub := &mockEventPublisher{}
		svc, stops := stopFixture(pub)
		if _, err := svc.Stop(ctx, req); !errors.As(err, &forbidden) || len(stops.rows) != 0 || len(pub.calls) != 0 {
			t.Errorf("%v: %v, want 403 with nothing recorded", auth.IdentityFromContext(ctx).UserEmail, err)
		}
	}
	// No event bus: nothing could stop the calls, so nothing is recorded.
	svc, stops := stopFixture(nil)
	svc.publisher = nil
	if _, err := svc.Stop(pagingCaller("admin@wso2.com"), req); !errors.As(err, &unavailable) || len(stops.rows) != 0 {
		t.Errorf("no publisher: %v", err)
	}
	// A failed publish: 503, the request stays recorded, never marked sent.
	svc, stops = stopFixture(&mockEventPublisher{err: errors.New("event hub down")})
	if _, err := svc.Stop(pagingCaller("admin@wso2.com"), req); !errors.As(err, &unavailable) || len(stops.rows) != 1 || len(stops.published) != 0 {
		t.Errorf("publish failed: %v, rows %d, published %v", err, len(stops.rows), stops.published)
	}
}

// A case or incident target that is not a UUID is refused with a fixed
// message: the value can be anything typed (an email), and the message is
// logged.
func TestCallAlertStop_BadTargetIsNotEchoed(t *testing.T) {
	pub := &mockEventPublisher{}
	svc, _ := stopFixture(pub)
	_, err := svc.Stop(pagingCaller("admin@wso2.com"), domain.CallAlertStopRequest{TargetType: "case", TargetID: "person@example.test", Reason: "wrong team paged"})
	var bad *apierror.ValidationError
	if !errors.As(err, &bad) || bad.Msg != "targetId must be a UUID" || strings.Contains(err.Error(), "person@") {
		t.Fatalf("err = %v, want the fixed message without the value", err)
	}
}
