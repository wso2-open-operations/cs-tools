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

// More call alert stop service scenarios: the caller checks, the order of
// validation and authorisation, the repository failures, the bounds.

// moreErrAccess is an AccessService whose scope read fails.
type moreErrAccess struct{ err error }

func (a moreErrAccess) ResolveScope(context.Context) (AccessScope, error) {
	return AccessScope{}, a.err
}

// moreRefusingAccess resolves every caller to a restricted (not internal) scope.
var moreRefusingAccess = stubAccessServiceWithScope{scope: AccessScope{Unrestricted: false}}

// morePagingErr is a paging repository whose caller-authority read fails.
type morePagingErr struct {
	*stubPagingRepo
	err error
}

func (p morePagingErr) CallerAuthority(context.Context, string) (repository.PagingCaller, error) {
	return repository.PagingCaller{}, p.err
}

// moreStopRepo is a stop repository whose MarkPublished fails.
type moreStopRepo struct {
	*stubStopRepo
	markErr   error
	markCalls int
}

func (s *moreStopRepo) MarkPublished(ctx context.Context, id string, at time.Time) error {
	s.markCalls++
	if s.markErr != nil {
		return s.markErr
	}
	return s.stubStopRepo.MarkPublished(ctx, id, at)
}

func moreStopReq() domain.CallAlertStopRequest {
	return domain.CallAlertStopRequest{TargetType: "case", TargetID: stopCaseID, Reason: "paged by mistake"}
}

// 1. A caller who is not internal is refused on the permission read and on Stop.
func TestCallAlertStopMore_NotInternalIsRefused(t *testing.T) {
	pub := &mockEventPublisher{}
	stops := &stubStopRepo{name: "Ana Perera"}
	svc := NewCallAlertStopService(pagingFixture(), stops, moreRefusingAccess, pub, []string{"cs_admin"})
	var forbidden *apierror.ForbiddenError
	if _, err := svc.Permission(pagingCaller("admin@wso2.com"), "case"); !errors.As(err, &forbidden) {
		t.Errorf("Permission: %v, want 403", err)
	}
	if _, err := svc.Stop(pagingCaller("admin@wso2.com"), moreStopReq()); !errors.As(err, &forbidden) || len(stops.rows) != 0 || len(pub.calls) != 0 {
		t.Errorf("Stop: %v, want 403 with nothing recorded or published", err)
	}
}

// 2. A failed scope read or caller-authority read is returned as it is.
func TestCallAlertStopMore_RepositoryErrorsAreReturned(t *testing.T) {
	boom := errors.New("lookup failed")
	t.Run("ResolveScope", func(t *testing.T) {
		svc := NewCallAlertStopService(pagingFixture(), &stubStopRepo{}, moreErrAccess{err: boom}, &mockEventPublisher{}, nil)
		if _, err := svc.Permission(pagingCaller("admin@wso2.com"), ""); !errors.Is(err, boom) {
			t.Errorf("Permission: %v, want the scope error", err)
		}
		if _, err := svc.Stop(pagingCaller("admin@wso2.com"), moreStopReq()); !errors.Is(err, boom) {
			t.Errorf("Stop: %v, want the scope error", err)
		}
	})
	t.Run("CallerAuthority", func(t *testing.T) {
		pub := &mockEventPublisher{}
		stops := &stubStopRepo{}
		svc := NewCallAlertStopService(morePagingErr{pagingFixture(), boom}, stops, alwaysUnrestrictedAccess{}, pub, nil)
		if _, err := svc.Permission(pagingCaller("admin@wso2.com"), ""); !errors.Is(err, boom) {
			t.Errorf("Permission: %v, want the authority error", err)
		}
		if _, err := svc.Stop(pagingCaller("admin@wso2.com"), moreStopReq()); !errors.Is(err, boom) || len(stops.rows) != 0 || len(pub.calls) != 0 {
			t.Errorf("Stop: %v, want the authority error and nothing recorded", err)
		}
	})
}

// 3. A service credential (no email) is refused on the permission read.
func TestCallAlertStopMore_PermissionNeedsAnEmail(t *testing.T) {
	svc, _ := stopFixture(&mockEventPublisher{})
	var forbidden *apierror.ForbiddenError
	ctx := auth.WithIdentity(context.Background(), auth.Identity{Validated: true})
	if _, err := svc.Permission(ctx, "case"); !errors.As(err, &forbidden) {
		t.Errorf("err = %v, want 403", err)
	}
}

// 4. A failed save is returned and nothing is published.
func TestCallAlertStopMore_CreateFailureStopsBeforePublishing(t *testing.T) {
	pub := &mockEventPublisher{}
	svc, stops := stopFixture(pub)
	stops.err = errors.New("insert failed")
	if _, err := svc.Stop(pagingCaller("admin@wso2.com"), moreStopReq()); !errors.Is(err, stops.err) {
		t.Fatalf("err = %v, want the save error", err)
	}
	if len(pub.calls) != 0 {
		t.Errorf("published %d events after a failed save", len(pub.calls))
	}
}

// 5. The stop went out; a failed audit-row mark only logs.
func TestCallAlertStopMore_MarkPublishedFailureStillSent(t *testing.T) {
	pub := &mockEventPublisher{}
	svc, stops := stopFixture(pub)
	marking := &moreStopRepo{stubStopRepo: stops, markErr: errors.New("update failed")}
	svc.stops = marking
	got, err := svc.Stop(pagingCaller("admin@wso2.com"), moreStopReq())
	if err != nil || got.Status != domain.CallAlertStopSent {
		t.Fatalf("stop: %+v %v, want sent", got, err)
	}
	if marking.markCalls != 1 || len(pub.calls) != 1 {
		t.Errorf("mark calls %d, published %d, want 1 and 1", marking.markCalls, len(pub.calls))
	}
}

// 6. A bad target or reason is a 400 even for a caller who may not stop:
// validation runs before authorisation.
func TestCallAlertStopMore_ValidationBeforeAuthorisation(t *testing.T) {
	var bad *apierror.ValidationError
	for name, req := range map[string]domain.CallAlertStopRequest{
		"bad target": {TargetType: "case", TargetID: "not-a-uuid", Reason: "paged by mistake"},
		"bad type":   {TargetType: "sme", TargetID: stopCaseID, Reason: "paged by mistake"},
		"bad reason": {TargetType: "case", TargetID: stopCaseID, Reason: "no"},
	} {
		t.Run(name, func(t *testing.T) {
			pub := &mockEventPublisher{}
			svc, stops := stopFixture(pub)
			for _, caller := range []context.Context{pagingCaller("vegaeng@wso2.com"), pagingCaller("nobody@wso2.com")} {
				if _, err := svc.Stop(caller, req); !errors.As(err, &bad) || len(stops.rows) != 0 || len(pub.calls) != 0 {
					t.Errorf("%s: %v, want 400 with nothing recorded", auth.IdentityFromContext(caller).UserEmail, err)
				}
			}
		})
	}
}

// 7. The reason and mail rule bounds.
func TestCallAlertStopMore_Bounds(t *testing.T) {
	stop := func(typ, id, reason string) error {
		svc, _ := stopFixture(&mockEventPublisher{})
		_, err := svc.Stop(pagingCaller("admin@wso2.com"), domain.CallAlertStopRequest{TargetType: typ, TargetID: id, Reason: reason})
		return err
	}
	var bad *apierror.ValidationError
	for _, tc := range []struct {
		name   string
		reason string
		ok     bool
	}{
		{"3 characters", "abc", true},
		{"2 characters", "ab", false},
		{"500 characters", strings.Repeat("x", 500), true},
		{"500 multi-byte characters", strings.Repeat("é", 500), true},
		{"501 characters", strings.Repeat("x", 501), false},
		{"only control characters", "\x00\x01\n\t\x7f", false},
		{"control characters collapse to one space", "a\x00\x01b", true},
	} {
		t.Run("reason "+tc.name, func(t *testing.T) {
			err := stop("case", stopCaseID, tc.reason)
			switch {
			case tc.ok && err != nil:
				t.Errorf("err = %v, want accepted", err)
			case !tc.ok && !errors.As(err, &bad):
				t.Errorf("err = %v, want 400", err)
			}
		})
	}
	for _, tc := range []struct {
		name string
		id   string
		ok   bool
	}{
		{"200 characters", strings.Repeat("r", 200), true},
		{"200 multi-byte characters", strings.Repeat("é", 200), true},
		{"201 characters", strings.Repeat("r", 201), false},
	} {
		t.Run("mail_alert "+tc.name, func(t *testing.T) {
			err := stop("mail_alert", tc.id, "wrong team paged")
			switch {
			case tc.ok && err != nil:
				t.Errorf("err = %v, want accepted", err)
			case !tc.ok && !errors.As(err, &bad):
				t.Errorf("err = %v, want 400", err)
			}
		})
	}
}

// 8. The stop is published as paging.stop_requested, keyed by the target.
// The service sees only the EventPublisherService it was given (routes.go
// wires the main topic's one), so the event type and key are what can be
// asserted here, not a topic name.
func TestCallAlertStopMore_PublishesPagingStopRequestedKeyedByTarget(t *testing.T) {
	pub := &mockEventPublisher{}
	svc, _ := stopFixture(pub)
	if _, err := svc.Stop(pagingCaller("admin@wso2.com"), domain.CallAlertStopRequest{
		TargetType: "mail_alert", TargetID: "Prod DB down", Reason: "maintenance window"}); err != nil {
		t.Fatal(err)
	}
	if len(pub.calls) != 1 || pub.calls[0].eventType != events.TypePagingStopRequested || pub.calls[0].entityID != "Prod DB down" {
		t.Errorf("published %+v, want one paging.stop_requested keyed by the rule name", pub.calls)
	}
}

// 9. The refusal names who may stop; git_issue and mail_alert take the default text.
func TestCallAlertStopMore_RefusalText(t *testing.T) {
	const want = "only a portal admin, a CRE, SRE or SME rota admin, or the CRE or CS head can stop call alerts"
	for _, tc := range []struct{ typ, id, msg string }{
		{"git_issue", "wso2/product-apim#12", want},
		{"mail_alert", "Prod DB down", want},
		{"case", stopCaseID, "only a portal admin, a CRE rota admin, the Americas Team Lead, or the CRE or CS head can stop a case's call alerts"},
		{"incident", stopCaseID, "only a portal admin, an SRE rota admin, or the CRE or CS head can stop an incident's call alerts"},
	} {
		t.Run(tc.typ, func(t *testing.T) {
			svc, _ := stopFixture(&mockEventPublisher{})
			_, err := svc.Stop(pagingCaller("vegalead@wso2.com"), domain.CallAlertStopRequest{TargetType: tc.typ, TargetID: tc.id, Reason: "wrong team paged"})
			var forbidden *apierror.ForbiddenError
			if !errors.As(err, &forbidden) || forbidden.Msg != tc.msg {
				t.Errorf("err = %v, want 403 %q", err, tc.msg)
			}
		})
	}
}
