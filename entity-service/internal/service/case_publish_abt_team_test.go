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
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// creTeamLookup is an AccountCRETeam answer, counting its calls and keeping
// the case view's team it was given.
type creTeamLookup struct {
	name     string
	known    bool
	err      error
	calls    int
	viewTeam string
}

func (l *creTeamLookup) resolve(_ context.Context, projectID, viewTeam string) (string, bool, error) {
	l.calls++
	l.viewTeam = viewTeam
	if projectID != "p1" {
		return "", false, errors.New("unexpected project " + projectID)
	}
	return l.name, l.known, l.err
}

// abtCaseWithoutTeam is abtCase as the ServiceNow case view often returns it:
// the account without its creTeam.
func abtCaseWithoutTeam() domain.CaseView {
	cv := abtCase()
	cv.AccountDetails = &domain.AccountRef{}
	return cv
}

// abtTeamCases are the four ways a case's ABT is resolved. wantTeam is
// abtTeam, wantNoABT noAbt and wantLookups how often Postgres is asked.
var abtTeamCases = []struct {
	name        string
	cv          func() domain.CaseView
	lookup      creTeamLookup
	wantTeam    string
	wantNoABT   bool
	wantLookups int
}{
	{"view's team is an ABT", abtCase, creTeamLookup{name: "Draco", known: true}, "Draco", false, 1},
	{"view's team is not an ABT", abtCase, creTeamLookup{known: true}, "", true, 1},
	{"view's team unknown to Postgres", abtCase, creTeamLookup{}, "Draco", false, 1},
	{"view's team, lookup fails", abtCase, creTeamLookup{err: errors.New("connection refused")}, "Draco", false, 1},
	{"view lacks it, Postgres has it", abtCaseWithoutTeam, creTeamLookup{name: "Draco", known: true}, "Draco", false, 1},
	{"account has no CRE team, or not an ABT", abtCaseWithoutTeam, creTeamLookup{known: true}, "", true, 1},
	{"lookup fails", abtCaseWithoutTeam, creTeamLookup{err: errors.New("connection refused")}, "", false, 1},
	{"project not in Postgres", abtCaseWithoutTeam, creTeamLookup{}, "", false, 1},
}

func TestCaseABTTeam(t *testing.T) {
	withABTFields(t)
	for _, tc := range abtTeamCases {
		t.Run(tc.name, func(t *testing.T) {
			lookup := tc.lookup
			team, noABT := caseABTTeam(context.Background(), lookup.resolve, tc.cv(), "test")
			if team != tc.wantTeam || noABT != tc.wantNoABT || lookup.calls != tc.wantLookups {
				t.Errorf("got %q, noAbt %v after %d lookups; want %q, %v after %d",
					team, noABT, lookup.calls, tc.wantTeam, tc.wantNoABT, tc.wantLookups)
			}
			// The case view's team is what Postgres is asked to classify.
			if want := caseTeamName(tc.cv()); lookup.viewTeam != want {
				t.Errorf("lookup was given view team %q, want %q", lookup.viewTeam, want)
			}
		})
	}
	// No resolver (a ServiceNow data source without Postgres) is unknown, not "no ABT".
	if team, noABT := caseABTTeam(context.Background(), nil, abtCaseWithoutTeam(), "test"); team != "" || noABT {
		t.Errorf("without a resolver: %q, noAbt %v; want unknown", team, noABT)
	}
}

// abtTeamPublishers publish each of the four events for cv and return its raw payload.
var abtTeamPublishers = map[string]func(t *testing.T, pub *mockEventPublisher, cv domain.CaseView, resolve accountCRETeamResolver) []byte{
	"case.created": func(t *testing.T, pub *mockEventPublisher, cv domain.CaseView, resolve accountCRETeamResolver) []byte {
		get := func(context.Context, string) (domain.CaseView, error) { return cv, nil }
		publishCaseCreatedEvent(context.Background(), pub, get, nil, nil, nil, resolve, domain.CreateCaseRequest{Type: "case"}, cv.ID)
		return onlyPayload(t, pub, events.TypeCaseCreated)
	},
	"case.status_changed": func(t *testing.T, pub *mockEventPublisher, cv domain.CaseView, resolve accountCRETeamResolver) []byte {
		publishStatusChangedEvent(context.Background(), pub, nil, resolve, cv.ID, "Waiting on WSO2", cv)
		return onlyPayload(t, pub, events.TypeStatusChanged)
	},
	"case.severity_changed": func(t *testing.T, pub *mockEventPublisher, cv domain.CaseView, resolve accountCRETeamResolver) []byte {
		publishSeverityChangedEvent(context.Background(), pub, nil, nil, resolve, cv.ID, "high", "critical", cv)
		return onlyPayload(t, pub, events.TypeSeverityChanged)
	},
	"case.escalated": func(t *testing.T, pub *mockEventPublisher, cv domain.CaseView, resolve accountCRETeamResolver) []byte {
		cv.ID = escalationTestCaseID
		caseRepo := &stubCaseRepo{
			getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) { return cv, nil },
			accountCRETeam: func(ctx context.Context, projectID, viewTeam string) (string, bool, error) {
				if resolve == nil {
					return "", false, nil
				}
				return resolve(ctx, projectID, viewTeam)
			},
		}
		userRepo := &fakeUserRepoForEscalationService{
			knownEmail: "engineer@example.com",
			user:       domain.User{ID: "user-engineer", Email: "engineer@example.com"},
		}
		svc := WithEscalationNotices(
			NewEscalationService(escalationWithRecipients(), userRepo, caseRepo, alwaysUnrestrictedAccess{}), pub)
		reason := "production down"
		if _, err := svc.CreateEscalation(contextWithUserIDToken(fakeJWTWithEmail(t, "engineer@example.com")),
			domain.CreateEscalationRequest{CaseID: escalationTestCaseID, Reason: &reason}); err != nil {
			t.Fatalf("CreateEscalation: %v", err)
		}
		return onlyPayload(t, pub, events.TypeCaseEscalated)
	},
}

func onlyPayload(t *testing.T, pub *mockEventPublisher, eventType events.Type) []byte {
	t.Helper()
	if len(pub.calls) != 1 || pub.calls[0].eventType != eventType {
		t.Fatalf("published %v, want one %s", publishedTypes(pub.calls), eventType)
	}
	return pub.calls[0].payload
}

// Every publisher of the four events sets abtTeam and noAbt the same way, and
// leaves team as the case view has it.
func TestABTTeamOnCaseEvents(t *testing.T) {
	withABTFields(t)
	for event, publish := range abtTeamPublishers {
		for _, tc := range abtTeamCases {
			t.Run(event+"/"+tc.name, func(t *testing.T) {
				lookup := tc.lookup
				cv := tc.cv()
				var raw map[string]any
				if err := json.Unmarshal(publish(t, &mockEventPublisher{}, cv, lookup.resolve), &raw); err != nil {
					t.Fatalf("decode: %v", err)
				}
				gotTeam, _ := raw["abtTeam"].(string)
				gotNoABT, _ := raw["noAbt"].(bool)
				if gotTeam != tc.wantTeam || gotNoABT != tc.wantNoABT || lookup.calls != tc.wantLookups {
					t.Errorf("abtTeam %q, noAbt %v after %d lookups; want %q, %v after %d",
						gotTeam, gotNoABT, lookup.calls, tc.wantTeam, tc.wantNoABT, tc.wantLookups)
				}
				if _, ok := raw["noAbt"]; ok != tc.wantNoABT {
					t.Errorf("noAbt present = %v, want it only when true", ok)
				}
				// team is unchanged: the view's value, never the Postgres fallback.
				wantView := caseTeamName(cv)
				if gotView, _ := raw["team"].(string); gotView != wantView {
					t.Errorf("team = %q, want the view's %q", gotView, wantView)
				}
			})
		}
	}
}

// With the ABT fields off (the default), no event carries abtTeam or noAbt,
// and Postgres is not asked.
func TestABTTeamOnCaseEvents_FlagOffStripsBoth(t *testing.T) {
	events.SetABTFields(false)
	for event, publish := range abtTeamPublishers {
		for _, cv := range []domain.CaseView{abtCase(), abtCaseWithoutTeam()} {
			lookup := creTeamLookup{known: true}
			var raw map[string]any
			if err := json.Unmarshal(publish(t, &mockEventPublisher{}, cv, lookup.resolve), &raw); err != nil {
				t.Fatalf("%s: decode: %v", event, err)
			}
			for _, field := range []string{"abtTeam", "noAbt"} {
				if v, ok := raw[field]; ok {
					t.Errorf("%s: %s = %v with the ABT fields off", event, field, v)
				}
			}
			if lookup.calls != 0 {
				t.Errorf("%s: looked the CRE team up %d times with the ABT fields off", event, lookup.calls)
			}
		}
	}
}

// A Postgres that does not answer costs ABT routing only: the lookup gives up
// after its own abtTeamLookupTimeout, the ABT is unknown, and each of the four
// events is still published with its whole publish budget left.
func TestABTTeamOnCaseEvents_SlowLookupLeavesThePublishBudget(t *testing.T) {
	withABTFields(t)
	saved := abtTeamLookupTimeout
	abtTeamLookupTimeout = 300 * time.Millisecond
	t.Cleanup(func() { abtTeamLookupTimeout = saved })
	budgets := map[string]time.Duration{
		"case.created":          publishCaseCreatedTimeout,
		"case.status_changed":   publishStatusChangedTimeout,
		"case.severity_changed": publishSeverityChangedTimeout,
		"case.escalated":        publishCaseEscalatedTimeout,
	}
	for event, publish := range abtTeamPublishers {
		t.Run(event, func(t *testing.T) {
			var lookupBudget time.Duration
			hang := func(ctx context.Context, _, _ string) (string, bool, error) {
				if deadline, ok := ctx.Deadline(); ok {
					lookupBudget = time.Until(deadline)
				}
				select {
				case <-ctx.Done():
					return "", false, ctx.Err()
				case <-time.After(3 * time.Second):
					return "", false, errors.New("lookup ran past its own timeout")
				}
			}
			pub := &mockEventPublisher{onPublish: func(ctx context.Context) {
				if err := ctx.Err(); err != nil {
					t.Errorf("published on a done context: %v", err)
				}
				deadline, ok := ctx.Deadline()
				if left := time.Until(deadline); !ok || left < budgets[event]-time.Second {
					t.Errorf("publish had %v of its %v budget left, want the lookup not to use it", left, budgets[event])
				}
			}}
			var raw map[string]any
			if err := json.Unmarshal(publish(t, pub, abtCaseWithoutTeam(), hang), &raw); err != nil {
				t.Fatalf("decode: %v", err)
			}
			if lookupBudget <= 0 || lookupBudget > abtTeamLookupTimeout {
				t.Errorf("lookup ran with %v, want its own %v", lookupBudget, abtTeamLookupTimeout)
			}
			if _, ok := raw["abtTeam"]; ok {
				t.Errorf("abtTeam = %v after a timed-out lookup, want unknown", raw["abtTeam"])
			}
			if _, ok := raw["noAbt"]; ok {
				t.Errorf("noAbt sent after a timed-out lookup, want unknown")
			}
		})
	}
}

// The escalation is committed before case.escalated is published, so a request
// cancelled by then (the client went away) still gets its ABT resolved, as the
// publish itself is made on a context the request cannot cancel.
func TestABTTeamOnCaseEscalated_CancelledRequestStillResolves(t *testing.T) {
	withABTFields(t)
	cv := abtCaseWithoutTeam()
	cv.ID = escalationTestCaseID
	lookups := 0
	caseRepo := &stubCaseRepo{
		getCaseByID: func(context.Context, string, repository.SearchScope) (domain.CaseView, error) { return cv, nil },
		accountCRETeam: func(ctx context.Context, _, _ string) (string, bool, error) {
			lookups++
			if err := ctx.Err(); err != nil {
				return "", false, err
			}
			return "Draco", true, nil
		},
	}
	userRepo := &fakeUserRepoForEscalationService{
		knownEmail: "engineer@example.com",
		user:       domain.User{ID: "user-engineer", Email: "engineer@example.com"},
	}
	pub := &mockEventPublisher{}
	svc := WithEscalationNotices(NewEscalationService(escalationWithRecipients(), userRepo, caseRepo, alwaysUnrestrictedAccess{}), pub)
	ctx, cancel := context.WithCancel(contextWithUserIDToken(fakeJWTWithEmail(t, "engineer@example.com")))
	cancel()
	reason := "production down"
	if _, err := svc.CreateEscalation(ctx, domain.CreateEscalationRequest{CaseID: escalationTestCaseID, Reason: &reason}); err != nil {
		t.Fatalf("CreateEscalation: %v", err)
	}
	var raw map[string]any
	if err := json.Unmarshal(onlyPayload(t, pub, events.TypeCaseEscalated), &raw); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if got, _ := raw["abtTeam"].(string); got != "Draco" || lookups != 1 {
		t.Errorf("abtTeam %q after %d lookups, want Draco after 1", got, lookups)
	}
}

// A status or severity change that is not published (no watchers to email, no
// project) does not ask Postgres for the ABT.
func TestABTTeamOnCaseEvents_NoLookupWhenNotPublished(t *testing.T) {
	withABTFields(t)
	noWatchers := abtCaseWithoutTeam()
	noWatchers.WatchList = nil
	noProject := abtCaseWithoutTeam()
	noProject.ProjectDetails = nil
	for name, publish := range map[string]func(resolve accountCRETeamResolver, pub *mockEventPublisher){
		"status, no watchers": func(resolve accountCRETeamResolver, pub *mockEventPublisher) {
			publishStatusChangedEvent(context.Background(), pub, nil, resolve, noWatchers.ID, "Waiting on WSO2", noWatchers)
		},
		"status, no project": func(resolve accountCRETeamResolver, pub *mockEventPublisher) {
			publishStatusChangedEvent(context.Background(), pub, nil, resolve, noProject.ID, "Waiting on WSO2", noProject)
		},
		"severity, no watchers": func(resolve accountCRETeamResolver, pub *mockEventPublisher) {
			publishSeverityChangedEvent(context.Background(), pub, nil, nil, resolve, noWatchers.ID, "high", "critical", noWatchers)
		},
	} {
		t.Run(name, func(t *testing.T) {
			lookup := creTeamLookup{name: "Draco", known: true}
			pub := &mockEventPublisher{}
			publish(lookup.resolve, pub)
			if len(pub.calls) != 0 || lookup.calls != 0 {
				t.Errorf("published %v after %d lookups, want nothing and no lookup", publishedTypes(pub.calls), lookup.calls)
			}
		})
	}
}
