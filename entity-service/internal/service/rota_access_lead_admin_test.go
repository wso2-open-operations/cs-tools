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
	"slices"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

// A portal admin (the global admin role in the database, with no admin role on
// the token) runs the Rota Access tab like a CSM admin: every family's
// markers, and the rota admin grants.
func TestRotaAccess_PortalAdminManagesEverything(t *testing.T) {
	repo := &fakeRotaAccessRepo{internal: true, portalAdmin: true, teamFamily: map[string]string{"apollo": "SRE"}}
	svc, _ := newRotaAccess(repo)
	ctx := callerWithRoles("portal.admin@example.com", "cs_engineer")

	got, err := svc.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !got.CanManage.RotaAdmins || !slices.Equal(got.CanManage.MarkerFamilies, []string{"CRE", "SRE", "SME"}) {
		t.Fatalf("a portal admin got %+v, want rota admins and every family", got.CanManage)
	}
	if err := svc.GrantRotaAdmin(ctx, "sre", someoneID); err != nil {
		t.Fatalf("a portal admin was refused a rota admin grant: %v", err)
	}
	if err := svc.GrantRotaMarker(ctx, "apollo", someoneID); err != nil {
		t.Fatalf("a portal admin was refused a marker: %v", err)
	}
}

// A team's lead sees the tab and changes their own team's markers, and no
// other team's; they still cannot grant rota admin.
func TestRotaAccess_LeadManagesOwnTeamsMarkers(t *testing.T) {
	repo := &fakeRotaAccessRepo{internal: true, teamFamily: map[string]string{"vega": "CRE", "castor": "CRE", "apollo": "SRE"}}
	svc, sched := newRotaAccess(repo)
	sched.led = []string{"vega"}
	ctx := callerWithRoles("vega.lead@example.com", "cs_engineer")

	got, err := svc.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.CanManage.RotaAdmins || len(got.CanManage.MarkerFamilies) != 0 || !slices.Equal(got.CanManage.MarkerTeams, []string{"vega"}) {
		t.Fatalf("a lead got %+v, want only markerTeams [vega]", got.CanManage)
	}
	if !repo.listed || !slices.Equal(repo.listedTeams, []string{"vega"}) {
		t.Fatalf("the lead's markers were not listed for their team: listed=%v teams=%v", repo.listed, repo.listedTeams)
	}

	if err := svc.GrantRotaMarker(ctx, "vega", someoneID); err != nil {
		t.Fatalf("a lead was refused a marker on their own team: %v", err)
	}
	if err := svc.RevokeRotaMarker(ctx, "vega", someoneID); err != nil {
		t.Fatalf("a lead was refused removing a marker on their own team: %v", err)
	}
	wantForbidden(t, svc.GrantRotaMarker(ctx, "castor", someoneID), "a lead naming another team's marker")
	wantForbidden(t, svc.GrantRotaMarker(ctx, "apollo", someoneID), "a lead naming another family's marker")
	wantForbidden(t, svc.GrantRotaAdmin(ctx, "cre", someoneID), "a lead granting rota admin")
	if len(got.CanManage.MemberFamilies) != 0 {
		t.Fatalf("a lead got memberFamilies %v, want none", got.CanManage.MemberFamilies)
	}
	wantForbidden(t, svc.AddTeamMember(ctx, "vega", someoneID), "a lead adding a member to their own team")
	wantForbidden(t, svc.RemoveTeamMember(ctx, "vega", someoneID), "a lead removing a member from their own team")
	if len(got.CanManage.MemberTeams) != 0 {
		t.Fatalf("a CRE lead got memberTeams %v, want none", got.CanManage.MemberTeams)
	}
}

// An SME team's lead adds and removes the members of their own team, and of no
// other team: not a team they do not lead, not a CRE or SRE team. Removing a
// lead or a Case Alerts responder stays refused, as for a rota admin.
func TestRotaAccess_SMELeadChangesTheirOwnTeamsMembers(t *testing.T) {
	repo := &fakeRotaAccessRepo{
		internal:   true,
		teamFamily: map[string]string{"nova": "SME", "pulsar": "SME", "vega": "CRE", "apollo": "SRE"},
		removal:    domain.TeamMemberRemoval{Member: true, Role: "engineer"},
	}
	svc, sched := newRotaAccess(repo)
	sched.led = []string{"nova", "vega"}
	ctx := callerWithRoles("nova.lead@example.com", "cs_engineer")

	got, err := svc.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.CanManage.MemberFamilies) != 0 || !slices.Equal(got.CanManage.MemberTeams, []string{"nova"}) {
		t.Fatalf("an SME lead got memberFamilies %v, memberTeams %v, want only memberTeams [nova]",
			got.CanManage.MemberFamilies, got.CanManage.MemberTeams)
	}

	if err := svc.AddTeamMember(ctx, "nova", someoneID); err != nil || repo.wrote != "add-member:nova" {
		t.Fatalf("an SME lead adding to their own team: err %v, wrote %q", err, repo.wrote)
	}
	if repo.actor != "nova.lead@example.com" {
		t.Fatalf("actor %q", repo.actor)
	}
	if err := svc.RemoveTeamMember(ctx, "nova", someoneID); err != nil || repo.wrote != "remove-member:nova" {
		t.Fatalf("an SME lead removing from their own team: err %v, wrote %q", err, repo.wrote)
	}
	if repo.allowedLead {
		t.Fatal("an SME lead was allowed to remove a lead")
	}

	repo.wrote = ""
	wantForbidden(t, svc.AddTeamMember(ctx, "pulsar", someoneID), "adding to another SME team")
	wantForbidden(t, svc.RemoveTeamMember(ctx, "pulsar", someoneID), "removing from another SME team")
	wantForbidden(t, svc.AddTeamMember(ctx, "vega", someoneID), "adding to a CRE team they lead")
	wantForbidden(t, svc.RemoveTeamMember(ctx, "vega", someoneID), "removing from a CRE team they lead")
	wantForbidden(t, svc.AddTeamMember(ctx, "apollo", someoneID), "adding to an SRE team")
	if repo.wrote != "" {
		t.Fatalf("a refused change wrote %q", repo.wrote)
	}

	// The lead of their own team is not removable by another lead, and a
	// responder tier keeps its holder on the team.
	repo.removal = domain.TeamMemberRemoval{Member: true, Role: "lead"}
	wantForbidden(t, svc.RemoveTeamMember(ctx, "nova", someoneID), "an SME lead removing a lead")
	repo.removal = domain.TeamMemberRemoval{Member: true, Role: "engineer", AlertTier: "T1"}
	wantConflict(t, svc.RemoveTeamMember(ctx, "nova", someoneID), "a responder tier", "T1 responder")
	if repo.wrote != "" {
		t.Fatalf("a refused removal wrote %q", repo.wrote)
	}

	// They still change nothing about the roles, tiers or team of a member.
	wantForbidden(t, svc.GrantRotaAdmin(ctx, "sme", someoneID), "an SME lead granting rota admin")
}

// A SME rota admin who also leads an SME team is covered by their family, so
// the lead right adds nothing to memberTeams.
func TestRotaAccess_SMERotaAdminLeadHasNoExtraMemberTeams(t *testing.T) {
	repo := &fakeRotaAccessRepo{internal: true, teamFamily: map[string]string{"nova": "SME"}}
	svc, sched := newRotaAccess(repo, "SME")
	sched.led = []string{"nova"}
	got, err := svc.Get(callerWithRoles("sme.admin@example.com", "cs_engineer"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.CanManage.MemberFamilies, []string{"SME"}) || len(got.CanManage.MemberTeams) != 0 {
		t.Fatalf("got memberFamilies %v, memberTeams %v, want [SME] and none",
			got.CanManage.MemberFamilies, got.CanManage.MemberTeams)
	}
}

// Somebody who leads nothing and holds no role still sees an empty tab.
func TestRotaAccess_NobodyStillGetsAnEmptyTab(t *testing.T) {
	repo := &fakeRotaAccessRepo{internal: true}
	svc, _ := newRotaAccess(repo)
	got, err := svc.Get(callerWithRoles("engineer@example.com", "cs_engineer"))
	if err != nil {
		t.Fatal(err)
	}
	if got.CanManage.RotaAdmins || len(got.CanManage.MarkerFamilies) != 0 || len(got.CanManage.MarkerTeams) != 0 || repo.listed {
		t.Fatalf("an engineer got %+v (listed=%v), want an empty tab", got.CanManage, repo.listed)
	}
	if got.CanManage.MarkerTeams == nil {
		t.Fatal("markerTeams must be [] on the wire, not null")
	}
}

// A Rota Manager (marker) of an SME team, who leads nothing and runs no family,
// gets that team's members to change and nothing else: not another SME team,
// not a CRE or SRE team they also mark, no marker grants and no rota admin.
func TestRotaAccess_ProductSMEMarkerIsNotOfferedMemberEditing(t *testing.T) {
	repo := &fakeRotaAccessRepo{
		internal:     true,
		teamFamily:   map[string]string{"nova": "SME", "sme-iam": "SME"},
		productTeams: map[string]bool{"sme-iam": true},
	}
	svc, sched := newRotaAccess(repo)
	sched.marked = []string{"nova", "sme-iam"}
	got, err := svc.Get(callerWithRoles("m@example.com", "cs_engineer"))
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.CanManage.MemberTeams, []string{"nova"}) {
		t.Fatalf("memberTeams = %v, want only the Cloud SME team", got.CanManage.MemberTeams)
	}
}

func TestRotaAccess_SMERotaManagerChangesTheirOwnTeamsMembers(t *testing.T) {
	repo := &fakeRotaAccessRepo{
		internal:   true,
		teamFamily: map[string]string{"nova": "SME", "pulsar": "SME", "vega": "CRE"},
		removal:    domain.TeamMemberRemoval{Member: true, Role: "engineer"},
	}
	svc, sched := newRotaAccess(repo)
	sched.marked = []string{"nova", "vega"}
	ctx := callerWithRoles("nova.manager@example.com", "cs_engineer")

	got, err := svc.Get(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.CanManage.RotaAdmins || len(got.CanManage.MarkerFamilies) != 0 || len(got.CanManage.MarkerTeams) != 0 ||
		len(got.CanManage.MemberFamilies) != 0 || !slices.Equal(got.CanManage.MemberTeams, []string{"nova"}) {
		t.Fatalf("a Rota Manager got %+v, want only memberTeams [nova]", got.CanManage)
	}
	if repo.listed {
		t.Fatal("a Rota Manager was shown the marker grants")
	}

	if err := svc.AddTeamMember(ctx, "nova", someoneID); err != nil || repo.wrote != "add-member:nova" {
		t.Fatalf("a Rota Manager adding to their SME team: err %v, wrote %q", err, repo.wrote)
	}
	if err := svc.RemoveTeamMember(ctx, "nova", someoneID); err != nil || repo.wrote != "remove-member:nova" {
		t.Fatalf("a Rota Manager removing from their SME team: err %v, wrote %q", err, repo.wrote)
	}
	if repo.allowedLead {
		t.Fatal("a Rota Manager was allowed to remove a lead")
	}

	repo.wrote = ""
	wantForbidden(t, svc.AddTeamMember(ctx, "pulsar", someoneID), "adding to an SME team they do not mark")
	wantForbidden(t, svc.AddTeamMember(ctx, "vega", someoneID), "adding to a CRE team they mark")
	wantForbidden(t, svc.GrantRotaMarker(ctx, "nova", someoneID), "granting a marker on their SME team")
	wantForbidden(t, svc.GrantRotaAdmin(ctx, "sme", someoneID), "granting rota admin")
	if repo.wrote != "" {
		t.Fatalf("a refused change wrote %q", repo.wrote)
	}
}
