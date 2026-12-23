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
	"errors"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// A person a rotation (the Brazil rotation) moves onto the Americas team stays
// a member of their own ABT, so their responder slot for Americas is held on
// that home row and named for Americas (alert_tier_team_id). These tests are
// the service's half of that: who may lend the slot, and to whom.

const americasTeamID = "10000000-0000-0000-0000-000000000001"

func lendFixture() *stubPagingRepo {
	r := pagingFixture()
	// The rotation's people are engineers and sub-leads of a CRE ABT.
	for _, id := range []string{idVegaEng, idVegaLead} {
		m := r.members[id]
		m.TeamType = "cre-abt"
		r.members[id] = m
	}
	r.lends = map[string]repository.PagingLendTarget{
		"americas": {TeamID: americasTeamID, TeamKey: "americas", TeamName: "Americas", Family: "CRE", OnChain: true, HasHead: true, OnRotation: true},
	}
	return r
}

func lendReq(id, team string, rank int) domain.UpdatePagingMemberRequest {
	return domain.UpdatePagingMemberRequest{MembershipID: id, ResponderRank: intp(rank), TeamKey: &team}
}

func TestUpdatePagingMember_AmericasHeadPicksARotationPerson(t *testing.T) {
	repo := lendFixture()
	svc := NewPagingChainService(repo, nil, alwaysUnrestrictedAccess{}, nil, nil)
	got, err := svc.UpdatePagingMember(pagingCaller("amhead@wso2.com"), lendReq(idVegaEng, "americas", 1))
	if err != nil {
		t.Fatalf("UpdatePagingMember: %v", err)
	}
	if repo.wrote != "rank" || repo.lendTeam != americasTeamID {
		t.Fatalf("want the slot written for Americas, got wrote=%q team=%q", repo.wrote, repo.lendTeam)
	}
	if got.TeamKey != "americas" || got.HomeTeamKey != "vega" || got.ResponderRank != 1 || got.MembershipID != idVegaEng {
		t.Fatalf("want the row shaped under Americas with home vega and rank 1, got %+v", got)
	}
}

func TestUpdatePagingMember_TeamKeyOfOwnTeamIsTheOwnSlot(t *testing.T) {
	repo := lendFixture()
	svc := NewPagingChainService(repo, nil, alwaysUnrestrictedAccess{}, nil, nil)
	if _, err := svc.UpdatePagingMember(pagingCaller("vegalead@example.com"), lendReq(idVegaEng, "VEGA", 2)); err != nil {
		t.Fatalf("UpdatePagingMember: %v", err)
	}
	if repo.wrote != "rank" || repo.lendTeam != "" {
		t.Fatalf("want the own slot written, got wrote=%q team=%q", repo.wrote, repo.lendTeam)
	}
}

func TestUpdatePagingMember_LendRefusals(t *testing.T) {
	for _, tc := range []struct {
		name   string
		caller string
		req    domain.UpdatePagingMemberRequest
		setup  func(*stubPagingRepo)
		want   any
	}{
		{"the home team's lead does not run Americas", "vegalead@example.com", lendReq(idVegaEng, "americas", 1), nil, &apierror.ForbiddenError{}},
		{"an Americas Team lead under a head does not either", "amlead@example.com", lendReq(idVegaEng, "americas", 1), nil, &apierror.ForbiddenError{}},
		{"not on a rotation to Americas", "amhead@wso2.com", lendReq(idVegaEng, "americas", 1), func(r *stubPagingRepo) {
			lt := r.lends["americas"]
			lt.OnRotation = false
			r.lends["americas"] = lt
		}, &apierror.ValidationError{}},
		{"already an Americas member", "amhead@wso2.com", lendReq(idVegaEng, "americas", 1), func(r *stubPagingRepo) {
			lt := r.lends["americas"]
			lt.IsMember = true
			r.lends["americas"] = lt
		}, &apierror.ValidationError{}},
		{"the home team is not a CRE team", "amhead@wso2.com", lendReq(idVegaEng, "americas", 1), func(r *stubPagingRepo) {
			m := r.members[idVegaEng]
			m.TeamType = "sre"
			r.members[idVegaEng] = m
		}, &apierror.ValidationError{}},
		{"a Team lead cannot respond", "amhead@wso2.com", lendReq(idVegaLead, "americas", 1), nil, &apierror.ValidationError{}},
		{"holds a slot on their own team", "amhead@wso2.com", lendReq(idVegaEng, "americas", 1), func(r *stubPagingRepo) {
			m := r.members[idVegaEng]
			m.ResponderRank = 2
			r.members[idVegaEng] = m
		}, &apierror.ConflictError{}},
		{"not a team on the CRE chain", "rota@wso2.com", lendReq(idVegaEng, "migration", 1), func(r *stubPagingRepo) {
			r.lends["migration"] = repository.PagingLendTarget{TeamID: "x", TeamKey: "migration", Family: "CRE", OnRotation: true}
		}, &apierror.ValidationError{}},
		{"an unknown team", "rota@wso2.com", lendReq(idVegaEng, "nowhere", 1), nil, &apierror.NotFoundError{}},
		{"teamKey goes with responderRank only", "rota@wso2.com", domain.UpdatePagingMemberRequest{MembershipID: idVegaEng, Role: strp("sub_lead"), TeamKey: strp("americas")}, nil, &apierror.ValidationError{}},
		{"rank out of range", "amhead@wso2.com", lendReq(idVegaEng, "americas", 4), nil, &apierror.ValidationError{}},
		{"own slot while lent to Americas", "vegalead@example.com", domain.UpdatePagingMemberRequest{MembershipID: idVegaEng, ResponderRank: intp(1)}, func(r *stubPagingRepo) {
			m := r.members[idVegaEng]
			m.LentTeamKey, m.LentTeamName, m.LentRank = "americas", "Americas", 1
			r.members[idVegaEng] = m
		}, &apierror.ConflictError{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := lendFixture()
			if tc.setup != nil {
				tc.setup(repo)
			}
			svc := NewPagingChainService(repo, nil, alwaysUnrestrictedAccess{}, nil, nil)
			_, err := svc.UpdatePagingMember(pagingCaller(tc.caller), tc.req)
			if err == nil {
				t.Fatalf("want %T, got nil", tc.want)
			}
			var ok bool
			switch tc.want.(type) {
			case *apierror.ForbiddenError:
				var e *apierror.ForbiddenError
				ok = errors.As(err, &e)
			case *apierror.ValidationError:
				var e *apierror.ValidationError
				ok = errors.As(err, &e)
			case *apierror.ConflictError:
				var e *apierror.ConflictError
				ok = errors.As(err, &e)
			case *apierror.NotFoundError:
				var e *apierror.NotFoundError
				ok = errors.As(err, &e)
			}
			if !ok {
				t.Fatalf("want %T, got %T: %v", tc.want, err, err)
			}
			if repo.wrote != "" {
				t.Fatalf("refused, but %q was written", repo.wrote)
			}
		})
	}
}

func TestUpdatePagingMember_ClearingALentSlot(t *testing.T) {
	repo := lendFixture()
	m := repo.members[idVegaEng]
	m.LentTeamKey, m.LentTeamName, m.LentRank = "americas", "Americas", 1
	repo.members[idVegaEng] = m
	svc := NewPagingChainService(repo, nil, alwaysUnrestrictedAccess{}, nil, nil)
	got, err := svc.UpdatePagingMember(pagingCaller("amhead@wso2.com"), lendReq(idVegaEng, "americas", 0))
	if err != nil {
		t.Fatalf("UpdatePagingMember: %v", err)
	}
	if repo.wrote != "rank" || repo.lendTeam != americasTeamID {
		t.Fatalf("want the Americas slot cleared, got wrote=%q team=%q", repo.wrote, repo.lendTeam)
	}
	if got.TeamKey != "americas" || got.ResponderRank != 0 {
		t.Fatalf("want the row under Americas with no rank, got %+v", got)
	}
}

func TestUpdatePagingMember_ClearingASlotNotHeldWritesNothing(t *testing.T) {
	repo := lendFixture()
	svc := NewPagingChainService(repo, nil, alwaysUnrestrictedAccess{}, nil, nil)
	if _, err := svc.UpdatePagingMember(pagingCaller("amhead@wso2.com"), lendReq(idVegaEng, "americas", 0)); err != nil {
		t.Fatalf("UpdatePagingMember: %v", err)
	}
	if repo.wrote != "" {
		t.Fatalf("nothing to clear, but %q was written", repo.wrote)
	}
}
