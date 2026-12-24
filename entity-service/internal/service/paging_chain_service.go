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
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/auth"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/repository"
)

// PagingChainService backs the Team Schedule's Case Paging tab: who is on
// each tier of a team's paging chain, and changing them.
//
// Who may change what (agreed with the CRE rota owners, 2026-10-04; the CRE
// and CS heads given the whole chain, 2026-10-14):
//
//	1st-3rd responders of a team   that team's Team lead -- or, where the team
//	                               has an America lead, the America lead --
//	                               the CRE head, the CS head, and a CRE rota
//	                               admin
//	a team's Team leads            where the team has an America lead, the
//	                               America lead; the CRE head, the CS head
//	                               and a CRE rota admin for every team
//	the America lead, the CRE      the CRE head, the CS head, a CRE rota admin
//	head and the CS head           or a portal admin
//
// The SRE side is read-only for now: the SRE paging chain takes its tiers
// from the rota itself, so there is nothing on this tab for an SRE edit to
// change. Every rule is checked here, on the write; what the tab locks is
// only a reflection of it.
type PagingChainService interface {
	GetPagingChain(ctx context.Context, family string) (domain.PagingChainResponse, error)
	UpdatePagingMember(ctx context.Context, req domain.UpdatePagingMemberRequest) (domain.PagingChainMember, error)
	// GetPagingReadiness answers whether each chain would reach someone over
	// the next days (days: 1-14, empty for 7). See paging_readiness.go.
	GetPagingReadiness(ctx context.Context, days string) (domain.PagingReadinessResponse, error)

	// Paging-only phone numbers; see paging_phone.go.
	SetPagingPhone(ctx context.Context, req domain.SetPagingPhoneRequest) (domain.PagingPhone, error)
	DeletePagingPhone(ctx context.Context, userID string) error
	RequestTestCall(ctx context.Context, userID string) (domain.PagingTestCallResponse, error)
	ListPagingContacts(ctx context.Context, emails []string) (domain.PagingContactsResponse, error)
	RecordTestResult(ctx context.Context, req domain.PagingTestResultRequest) error
}

type pagingChainService struct {
	repo     repository.PagingChainRepository
	contacts repository.PagingContactRepository
	access   AccessService
	// publisher is the main shared topic's, which test calls go out on;
	// nil turns test calls off.
	publisher EventPublisherService
	// handoff is the specialist handoff routing, read by the readiness check
	// for which SME team each handoff dialog team pages. Nil reads as no
	// dialog teams.
	handoff *SpecialistHandoffConfig
	now     func() time.Time
}

// NewPagingChainService constructs the Case Paging service. contacts and
// publisher may be nil: no paging numbers, and no test calls, respectively.
func NewPagingChainService(repo repository.PagingChainRepository, contacts repository.PagingContactRepository, access AccessService, handoff *SpecialistHandoffConfig, publisher EventPublisherService) PagingChainService {
	return &pagingChainService{repo: repo, contacts: contacts, access: access, handoff: handoff, publisher: publisher, now: time.Now}
}

// Role names this service decides on. The two global roles are the ones
// RotaAdminTeamsFor and the user search already treat as these people.
const (
	roleNameCRERotaAdmin = "cre_rota_admin"
	roleNamePortalAdmin  = "admin"

	memberRoleEngineer = "engineer"
	memberRoleSubLead  = "sub_lead"
	memberRoleLead     = "lead"
	memberRoleAmerica  = "americas_team_lead"
	memberRoleCREHead  = "cre_head"
	memberRoleCSHead   = "cs_head"

	familyCRE = "CRE"
	familySRE = "SRE"
	familySME = "SME"
)

// pagingAuthority is a caller's standing for Case Paging edits.
type pagingAuthority struct {
	portalAdmin  bool
	creRotaAdmin bool
	sreRotaAdmin bool
	smeRotaAdmin bool
	head         bool            // holds cre_head or cs_head somewhere
	americasLead bool            // holds americas_team_lead somewhere
	csHead       bool            // holds cs_head somewhere: above CRE, SRE and SME
	leadOf       map[string]bool // a Team lead or the America lead of the team
	headOf       map[string]bool // the America lead of the team
}

func authorityOf(c repository.PagingCaller) pagingAuthority {
	a := pagingAuthority{leadOf: map[string]bool{}, headOf: map[string]bool{}}
	for _, r := range c.GlobalRoles {
		switch strings.ToLower(r) {
		case roleNameCRERotaAdmin:
			a.creRotaAdmin = true
		case roleNameSRERotaAdmin:
			a.sreRotaAdmin = true
		case roleNameSMERotaAdmin:
			a.smeRotaAdmin = true
		case roleNamePortalAdmin:
			a.portalAdmin = true
		}
	}
	for _, m := range c.Memberships {
		key := strings.ToLower(m.TeamKey)
		switch m.Role {
		case memberRoleLead:
			a.leadOf[key] = true
		case memberRoleAmerica:
			a.leadOf[key] = true
			a.headOf[key] = true
			a.americasLead = true
		case memberRoleCREHead:
			a.head = true
		case memberRoleCSHead:
			a.head = true
			a.csHead = true
		}
	}
	return a
}

// teamFacts is what the rules need to know about the team being changed.
type teamFacts struct {
	key     string
	family  string
	hasHead bool
}

// runsCRE is whether the caller runs the whole CRE chain: a CRE rota admin,
// or the CRE head or the CS head, who sit above every CRE team and may change
// anything on its chain -- responders, Team leads, and who holds the America
// lead, CRE head and CS head positions.
func (a pagingAuthority) runsCRE() bool {
	return a.creRotaAdmin || a.head
}

func (a pagingAuthority) canSetResponders(t teamFacts) bool {
	if t.family != familyCRE {
		return false
	}
	if a.runsCRE() {
		return true
	}
	if t.hasHead {
		return a.headOf[t.key]
	}
	return a.leadOf[t.key]
}

func (a pagingAuthority) canSetTeamLeads(t teamFacts) bool {
	if t.family != familyCRE {
		return false
	}
	if a.runsCRE() {
		return true
	}
	return t.hasHead && a.headOf[t.key]
}

func (a pagingAuthority) canSetHeads(family string) bool {
	return family == familyCRE && (a.runsCRE() || a.portalAdmin)
}

func (s *pagingChainService) GetPagingChain(ctx context.Context, family string) (domain.PagingChainResponse, error) {
	if err := RequireInternalCaller(ctx, s.access, "the alert chain is only available to internal staff"); err != nil {
		return domain.PagingChainResponse{}, err
	}
	family = strings.ToUpper(strings.TrimSpace(family))
	if family == "" {
		family = familyCRE
	}
	if family != familyCRE && family != familySRE {
		return domain.PagingChainResponse{}, &apierror.ValidationError{Msg: "family must be CRE or SRE"}
	}
	members, err := s.repo.ListMembers(ctx, family)
	if err != nil {
		return domain.PagingChainResponse{}, err
	}

	resp := domain.PagingChainResponse{
		Family:  family,
		Members: members,
		Count:   len(members),
		CanEdit: domain.PagingChainPermissions{ResponderTeams: []string{}, TeamLeadTeams: []string{}},
	}
	// A machine caller reads the chain but edits nothing: edits are a
	// person's, and attributed to them.
	email := auth.IdentityFromContext(ctx).UserEmail
	if email == "" {
		if err := s.withPhones(ctx, nil, resp.Members); err != nil {
			return domain.PagingChainResponse{}, err
		}
		return resp, nil
	}
	caller, err := s.repo.CallerAuthority(ctx, email)
	if err != nil {
		return domain.PagingChainResponse{}, err
	}
	a := authorityOf(caller)
	if err := s.withPhones(ctx, &a, resp.Members); err != nil {
		return domain.PagingChainResponse{}, err
	}

	teams := map[string]*teamFacts{}
	for _, m := range members {
		key := strings.ToLower(m.TeamKey)
		t, ok := teams[key]
		if !ok {
			t = &teamFacts{key: key, family: m.Family}
			teams[key] = t
		}
		if m.Role == memberRoleAmerica {
			t.hasHead = true
		}
	}
	for _, t := range teams {
		if a.canSetResponders(*t) {
			resp.CanEdit.ResponderTeams = append(resp.CanEdit.ResponderTeams, t.key)
		}
		if a.canSetTeamLeads(*t) {
			resp.CanEdit.TeamLeadTeams = append(resp.CanEdit.TeamLeadTeams, t.key)
		}
	}
	sort.Strings(resp.CanEdit.ResponderTeams)
	sort.Strings(resp.CanEdit.TeamLeadTeams)
	resp.CanEdit.AmericasTeamLead = a.canSetHeads(family)
	resp.CanEdit.Heads = a.canSetHeads(family)
	return resp, nil
}

func (s *pagingChainService) UpdatePagingMember(ctx context.Context, req domain.UpdatePagingMemberRequest) (domain.PagingChainMember, error) {
	if err := RequireInternalCaller(ctx, s.access, "the alert chain is only available to internal staff"); err != nil {
		return domain.PagingChainMember{}, err
	}
	email := auth.IdentityFromContext(ctx).UserEmail
	if email == "" {
		return domain.PagingChainMember{}, &apierror.ForbiddenError{Msg: "changing the alert chain needs a user token, not a service credential"}
	}
	if err := validateUUIDs("membershipId", []string{req.MembershipID}); err != nil {
		return domain.PagingChainMember{}, err
	}
	set := 0
	for _, present := range []bool{req.ResponderRank != nil, req.Role != nil} {
		if present {
			set++
		}
	}
	if set != 1 {
		return domain.PagingChainMember{}, &apierror.ValidationError{Msg: "send exactly one of responderRank or role"}
	}
	if req.TeamKey != nil && req.ResponderRank == nil {
		return domain.PagingChainMember{}, &apierror.ValidationError{Msg: "teamKey goes with responderRank only"}
	}

	target, err := s.repo.GetMember(ctx, req.MembershipID)
	if err != nil {
		return domain.PagingChainMember{}, err
	}
	caller, err := s.repo.CallerAuthority(ctx, email)
	if err != nil {
		return domain.PagingChainMember{}, err
	}
	a := authorityOf(caller)
	if req.TeamKey != nil {
		if key := strings.TrimSpace(*req.TeamKey); !strings.EqualFold(key, target.TeamKey) {
			return s.lendResponderRank(ctx, a, target, email, key, *req.ResponderRank)
		}
	}
	team := teamFacts{
		key:     strings.ToLower(target.TeamKey),
		family:  target.Family,
		hasHead: target.TeamHasHead || target.Role == memberRoleAmerica,
	}
	if team.family != familyCRE {
		return domain.PagingChainMember{}, &apierror.ForbiddenError{Msg: "the SRE alert chain comes from the rota and is not changed here"}
	}

	if req.ResponderRank != nil {
		err = s.setResponderRank(ctx, a, team, target, email, *req.ResponderRank)
	} else {
		err = s.setRole(ctx, a, team, target, email, strings.ToLower(strings.TrimSpace(*req.Role)))
	}
	if err != nil {
		return domain.PagingChainMember{}, err
	}
	updated, err := s.repo.GetMember(ctx, req.MembershipID)
	if err != nil {
		return domain.PagingChainMember{}, err
	}
	out := []domain.PagingChainMember{updated.PagingChainMember}
	if err := s.withPhones(ctx, &a, out); err != nil {
		return domain.PagingChainMember{}, err
	}
	return out[0], nil
}

func (s *pagingChainService) setResponderRank(ctx context.Context, a pagingAuthority, team teamFacts, t repository.PagingChainTarget, actor string, rank int) error {
	if rank < 0 || rank > 3 {
		return &apierror.ValidationError{Msg: "responderRank must be 1, 2 or 3, or 0 to clear"}
	}
	if !a.canSetResponders(team) {
		return &apierror.ForbiddenError{Msg: "only this team's lead, the CRE head, the CS head or a CRE rota admin can pick its responders"}
	}
	if rank > 0 && t.Role != memberRoleEngineer && t.Role != memberRoleSubLead {
		return &apierror.ValidationError{Msg: "a Team lead or head cannot also be a responder"}
	}
	if rank > 0 && t.LentTeamKey != "" {
		return &apierror.ConflictError{Msg: fmt.Sprintf(
			"%s is a responder for %s on a rotation; clear that first", personName(t), t.LentTeamName)}
	}
	return s.repo.SetResponderRank(ctx, actor, t.MembershipID, rank, "")
}

// lendResponderRank picks (or clears) a person as a responder of a team a
// rotation moves them onto, the Brazil rotation onto Americas: they are not
// its member, so the slot is held on their own membership and names the team
// (migration 0391). Who may do it is that team's rule, as for its own members.
// A person holds one slot: their own team's or this one's, never both.
func (s *pagingChainService) lendResponderRank(ctx context.Context, a pagingAuthority, t repository.PagingChainTarget, actor, teamKey string, rank int) (domain.PagingChainMember, error) {
	if rank < 0 || rank > 3 {
		return domain.PagingChainMember{}, &apierror.ValidationError{Msg: "responderRank must be 1, 2 or 3, or 0 to clear"}
	}
	lt, err := s.repo.LendTarget(ctx, t.MembershipID, teamKey)
	if err != nil {
		return domain.PagingChainMember{}, err
	}
	if lt.Family != familyCRE || !lt.OnChain {
		return domain.PagingChainMember{}, &apierror.ValidationError{Msg: lt.TeamName + " is not a team on the CRE alert chain"}
	}
	if !a.canSetResponders(teamFacts{key: strings.ToLower(lt.TeamKey), family: lt.Family, hasHead: lt.HasHead}) {
		return domain.PagingChainMember{}, &apierror.ForbiddenError{Msg: "only this team's lead, the CRE head, the CS head or a CRE rota admin can pick its responders"}
	}
	holds := strings.EqualFold(t.LentTeamKey, lt.TeamKey) && t.LentRank > 0
	if rank == 0 {
		if holds {
			if err := s.repo.SetResponderRank(ctx, actor, t.MembershipID, 0, lt.TeamID); err != nil {
				return domain.PagingChainMember{}, err
			}
		}
		return s.lentRow(ctx, a, t.MembershipID, lt)
	}
	switch {
	case t.Role != memberRoleEngineer && t.Role != memberRoleSubLead:
		return domain.PagingChainMember{}, &apierror.ValidationError{Msg: "a Team lead or head cannot also be a responder"}
	case !strings.EqualFold(t.TeamType, "cre-abt") && !strings.EqualFold(t.TeamType, "cre"):
		// The same home teams the tab lists a rotation person from (rotationMembers).
		return domain.PagingChainMember{}, &apierror.ValidationError{Msg: fmt.Sprintf(
			"%s is not a member of a CRE team, so cannot be picked as a responder for %s", personName(t), lt.TeamName)}
	case lt.IsMember:
		return domain.PagingChainMember{}, &apierror.ValidationError{Msg: fmt.Sprintf(
			"%s is a member of %s: pick them from its own members", personName(t), lt.TeamName)}
	case !lt.OnRotation && !holds:
		return domain.PagingChainMember{}, &apierror.ValidationError{Msg: fmt.Sprintf(
			"%s has no current or coming rotation onto %s", personName(t), lt.TeamName)}
	case t.ResponderRank > 0:
		return domain.PagingChainMember{}, &apierror.ConflictError{Msg: fmt.Sprintf(
			"%s is a responder of their own team %s; clear that first", personName(t), t.TeamName)}
	case t.LentTeamKey != "" && !strings.EqualFold(t.LentTeamKey, lt.TeamKey):
		return domain.PagingChainMember{}, &apierror.ConflictError{Msg: fmt.Sprintf(
			"%s is already a responder for %s; clear that first", personName(t), t.LentTeamName)}
	}
	if err := s.repo.SetResponderRank(ctx, actor, t.MembershipID, rank, lt.TeamID); err != nil {
		return domain.PagingChainMember{}, err
	}
	return s.lentRow(ctx, a, t.MembershipID, lt)
}

// lentRow is the membership as the tab lists it under the team it was picked
// for: that team's key and name, its own team as the home team, and the rank
// of the slot it holds for the team.
func (s *pagingChainService) lentRow(ctx context.Context, a pagingAuthority, membershipID string, lt repository.PagingLendTarget) (domain.PagingChainMember, error) {
	updated, err := s.repo.GetMember(ctx, membershipID)
	if err != nil {
		return domain.PagingChainMember{}, err
	}
	m := updated.PagingChainMember
	m.HomeTeamKey, m.HomeTeamName = m.TeamKey, m.TeamName
	m.TeamKey, m.TeamName, m.TeamType, m.Family = lt.TeamKey, lt.TeamName, lt.TeamType, lt.Family
	m.ResponderRank = 0
	if strings.EqualFold(updated.LentTeamKey, lt.TeamKey) {
		m.ResponderRank = updated.LentRank
	}
	out := []domain.PagingChainMember{m}
	if err := s.withPhones(ctx, &a, out); err != nil {
		return domain.PagingChainMember{}, err
	}
	return out[0], nil
}

func personName(t repository.PagingChainTarget) string {
	if n := strings.TrimSpace(t.Name); n != "" {
		return n
	}
	return "This person"
}

func (s *pagingChainService) setRole(ctx context.Context, a pagingAuthority, team teamFacts, t repository.PagingChainTarget, actor, role string) error {
	isTop := func(r string) bool {
		return r == memberRoleCREHead || r == memberRoleCSHead || r == memberRoleAmerica
	}
	switch {
	case isTop(role):
		// Making someone the America lead, CRE head or CS head.
		if !a.canSetHeads(team.family) {
			return &apierror.ForbiddenError{Msg: "only a CRE rota admin, the CRE head, the CS head or a portal admin can set the America lead, CRE head and CS head"}
		}
	case role == memberRoleLead || role == memberRoleEngineer:
		// Stepping one of those three down is theirs to decide too; anything
		// else about a team's leads is a Team lead decision.
		if isTop(t.Role) {
			if !a.canSetHeads(team.family) {
				return &apierror.ForbiddenError{Msg: "only a CRE rota admin, the CRE head, the CS head or a portal admin can change the America lead, CRE head and CS head"}
			}
			break
		}
		if !a.canSetTeamLeads(team) {
			return &apierror.ForbiddenError{Msg: "you cannot change this team's Team leads"}
		}
	default:
		return &apierror.ValidationError{Msg: "role must be lead, engineer, americas_team_lead, cre_head or cs_head"}
	}
	if role == t.Role {
		return nil
	}
	return s.repo.SetRole(ctx, actor, t.MembershipID, role)
}
