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
	"reflect"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
)

type fakeInternalMembers struct {
	internal                bool
	projectAdmin            bool
	domains                 []string
	addErr                  error
	invites                 []domain.InternalInvite
	regrouped, deactivated  []string
	changeErr               error
	storedFirst, storedLast string // the existing user's own name, returned on an invite
	// rows are the contact rows known by id (project, address), for the
	// id-keyed changes; regroupedByID/deactivatedByID record the ids changed.
	rows                           map[string]fakeInternalRow
	regroupedByID, deactivatedByID []string
}

type fakeInternalRow struct{ projectID, email string }

// row mirrors the repository: an id of another project is no row at all.
func (f *fakeInternalMembers) row(projectID, id string) (fakeInternalRow, error) {
	r, ok := f.rows[id]
	if !ok || r.projectID != projectID {
		return fakeInternalRow{}, &apierror.NotFoundError{Msg: "contact not found on this project"}
	}
	return r, nil
}

func (f *fakeInternalMembers) SetInternalMemberGroupsByID(_ context.Context, projectID, id string, _ []string, _ string) (domain.InternalMember, error) {
	r, err := f.row(projectID, id)
	if err != nil {
		return domain.InternalMember{}, err
	}
	f.regroupedByID = append(f.regroupedByID, id)
	return domain.InternalMember{ProjectID: projectID, ProjectContactID: id, UserID: "u-1", Email: r.email, State: domain.MembershipStateRegistered}, nil
}

func (f *fakeInternalMembers) DeactivateInternalMemberByID(_ context.Context, projectID, id, _ string) (domain.InternalMember, error) {
	r, err := f.row(projectID, id)
	if err != nil {
		return domain.InternalMember{}, err
	}
	f.deactivatedByID = append(f.deactivatedByID, id)
	return domain.InternalMember{ProjectID: projectID, ProjectContactID: id, UserID: "u-1", Email: r.email, State: domain.MembershipStateDeactivated}, nil
}

func (f *fakeInternalMembers) IsInternalProject(context.Context, string) (bool, error) {
	return f.internal, nil
}

func (f *fakeInternalMembers) IsProjectAdmin(context.Context, string, string) (bool, error) {
	return f.projectAdmin, nil
}

func (f *fakeInternalMembers) AllowedInvitationDomains(context.Context) ([]string, error) {
	return f.domains, nil
}

func (f *fakeInternalMembers) InviteInternalMember(_ context.Context, in domain.InternalInvite) (domain.InternalMember, error) {
	if f.addErr != nil {
		return domain.InternalMember{}, f.addErr
	}
	f.invites = append(f.invites, in)
	return domain.InternalMember{ProjectID: in.ProjectID, ProjectContactID: "pc-1", UserID: "u-1",
		State: domain.MembershipStateInvited, ProjectName: "Platform", ProjectKey: "TST",
		FirstName: f.storedFirst, LastName: f.storedLast}, nil
}

func (f *fakeInternalMembers) SetInternalMemberGroups(_ context.Context, _, email string, _ []string, _ string) (domain.InternalMember, error) {
	if f.changeErr != nil {
		return domain.InternalMember{}, f.changeErr
	}
	f.regrouped = append(f.regrouped, email)
	return domain.InternalMember{ProjectID: writeProjectID, ProjectContactID: "pc-1", UserID: "u-1", State: domain.MembershipStateRegistered}, nil
}

func (f *fakeInternalMembers) DeactivateInternalMember(_ context.Context, _, email, _ string) (domain.InternalMember, error) {
	if f.changeErr != nil {
		return domain.InternalMember{}, f.changeErr
	}
	f.deactivated = append(f.deactivated, email)
	return domain.InternalMember{ProjectID: writeProjectID, ProjectContactID: "pc-1", UserID: "u-1", State: domain.MembershipStateDeactivated}, nil
}

func TestEmailInDomains(t *testing.T) {
	domains := []string{"wso2.com", "choreolabs.com"}
	for email, want := range map[string]bool{
		"a@wso2.com": true, "a@WSO2.com": true, "a@choreolabs.com": true,
		"a@notwso2.com": false, "a@sub.wso2.com": false, "wso2.com": false, "": false,
	} {
		if got := emailInDomains(email, domains); got != want {
			t.Errorf("emailInDomains(%q) = %v, want %v", email, got, want)
		}
	}
	if emailInDomains("a@wso2.com", nil) {
		t.Error("no allowed domains must admit nobody")
	}
}

func TestMembershipWrite_InviteToAnInternalProject(t *testing.T) {
	newSvc := func(members *fakeInternalMembers) (*writeHarness, ProjectMembershipWriteService) {
		h := newInternalWriteHarness(t)
		return h, NewProjectMembershipWriteService(MembershipWriteDeps{
			Memberships:     h.repo,
			SalesEntity:     h.se,
			Publisher:       h.pub,
			Access:          alwaysUnrestrictedAccess{},
			UserCache:       h.cache,
			InternalMembers: members,
		})
	}
	allowed := []string{"example.org"}

	t.Run("stores INVITED, mails the invitation and skips Salesforce", func(t *testing.T) {
		members := &fakeInternalMembers{internal: true, domains: allowed}
		h, svc := newSvc(members)
		req := inviteReq("portal user")
		req.Email = "new.person@example.org"
		got, err := svc.Invite(context.Background(), writeProjectID, req)
		if err != nil {
			t.Fatalf("Invite: %v", err)
		}
		if got.State != domain.MembershipStateInvited || got.ProjectContactID != "pc-1" {
			t.Errorf("membership = %+v", got)
		}
		if len(members.invites) != 1 || !reflect.DeepEqual(members.invites[0].Groups, []string{projectGroupGeneralAccess}) {
			t.Errorf("invites = %+v", members.invites)
		}
		if len(h.se.createdContact) != 0 || len(h.se.createdPC) != 0 || len(h.repo.upserts) != 0 {
			t.Errorf("Salesforce or the shared upsert was used: %+v %+v", h.se, h.repo.upserts)
		}
		if len(h.pub.published) != 1 {
			t.Fatalf("published %d events, want the one invitation", len(h.pub.published))
		}
		if want := domain.InternalMembershipKey("pc-1"); h.pub.published[0].EntityID != want {
			t.Errorf("event keyed %q, want %q", h.pub.published[0].EntityID, want)
		}
		// The consumer only needs a membership id; an internal person has no Salesforce contact.
		var p events.ProjectContactInvitedPayload
		if err := json.Unmarshal(h.pub.published[0].Payload, &p); err != nil {
			t.Fatalf("payload: %v", err)
		}
		if p.MembershipSfID != domain.InternalMembershipKey("pc-1") || p.ContactSfID != "" || p.Email != "new.person@example.org" || p.IsIntegrationUser {
			t.Errorf("payload = %+v", p)
		}
	})

	t.Run("the email greets an existing user by their stored name, not the typed one", func(t *testing.T) {
		members := &fakeInternalMembers{internal: true, domains: allowed, storedFirst: "Alex", storedLast: "Perera"}
		h, svc := newSvc(members)
		req := inviteReq("portal user")
		req.Email = "alex@example.org"
		if _, err := svc.Invite(context.Background(), writeProjectID, req); err != nil {
			t.Fatalf("Invite: %v", err)
		}
		var p events.ProjectContactInvitedPayload
		if err := json.Unmarshal(h.pub.published[0].Payload, &p); err != nil {
			t.Fatalf("payload: %v", err)
		}
		if p.GivenName != "Alex" || p.FamilyName != "Perera" {
			t.Errorf("name = %q %q, want the stored name", p.GivenName, p.FamilyName)
		}
	})

	t.Run("the email falls back to the typed name when the user has no stored name", func(t *testing.T) {
		members := &fakeInternalMembers{internal: true, domains: allowed}
		h, svc := newSvc(members)
		req := inviteReq("portal user")
		req.Email = "alex@example.org"
		if _, err := svc.Invite(context.Background(), writeProjectID, req); err != nil {
			t.Fatalf("Invite: %v", err)
		}
		var p events.ProjectContactInvitedPayload
		if err := json.Unmarshal(h.pub.published[0].Payload, &p); err != nil {
			t.Fatalf("payload: %v", err)
		}
		if p.GivenName != req.FirstName || p.FamilyName != req.LastName {
			t.Errorf("name = %q %q, want the typed %q %q", p.GivenName, p.FamilyName, req.FirstName, req.LastName)
		}
	})

	t.Run("refuses an address outside the allowed domains", func(t *testing.T) {
		members := &fakeInternalMembers{internal: true, domains: allowed}
		h, svc := newSvc(members)
		_, err := svc.Invite(context.Background(), writeProjectID, inviteReq("portal user"))
		var ve *apierror.ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("err = %v, want ValidationError", err)
		}
		if len(members.invites) != 0 || len(h.pub.published) != 0 {
			t.Errorf("something was stored or published: %+v %+v", members.invites, h.pub.published)
		}
	})

	t.Run("needs a role", func(t *testing.T) {
		_, svc := newSvc(&fakeInternalMembers{internal: true, domains: allowed})
		_, err := svc.Invite(context.Background(), writeProjectID, inviteReq())
		var ve *apierror.ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("err = %v, want ValidationError", err)
		}
	})

	t.Run("a Salesforce project takes the usual path", func(t *testing.T) {
		members := &fakeInternalMembers{internal: false, domains: allowed}
		h, svc := newSvc(members)
		h.se.contact = existingSalesforceContact()
		if _, err := svc.Invite(context.Background(), writeProjectID, inviteReq("portal user")); err != nil {
			t.Fatalf("Invite: %v", err)
		}
		if len(members.invites) != 0 {
			t.Errorf("internal path used for a Salesforce project: %v", members.invites)
		}
	})

	t.Run("refuses the integration-user flag", func(t *testing.T) {
		_, svc := newSvc(&fakeInternalMembers{internal: true})
		req := inviteReq("portal user")
		req.IsCsIntegrationUser = true
		_, err := svc.Invite(context.Background(), writeProjectID, req)
		var ve *apierror.ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("err = %v, want ValidationError", err)
		}
	})

	t.Run("a dry run is refused locally, without Salesforce", func(t *testing.T) {
		h, svc := newSvc(&fakeInternalMembers{internal: true})
		got, err := svc.ValidateInvitation(context.Background(), writeProjectID, domain.ValidateProjectMembershipRequest{Email: writeEmail})
		if err != nil || got.Valid || got.Reason != domain.MembershipValidationInvalid {
			t.Fatalf("got %+v, err %v", got, err)
		}
		if len(h.se.createdContact) != 0 {
			t.Errorf("Salesforce was used: %+v", h.se)
		}
	})
}

func TestMembershipWrite_ResendToAnInternalProject(t *testing.T) {
	h := newInternalWriteHarness(t)
	svc := NewProjectMembershipWriteService(MembershipWriteDeps{
		Memberships:     h.repo,
		SalesEntity:     h.se,
		Publisher:       h.pub,
		Steps:           h.steps,
		Access:          alwaysUnrestrictedAccess{},
		UserCache:       h.cache,
		InternalMembers: &fakeInternalMembers{internal: true},
	})
	row := invitedMembershipRow()
	row.MembershipSfID, row.ContactSfID = "", "" // no Salesforce ids, as on such a project
	h.repo.existing = row

	if err := svc.ResendInvitation(context.Background(), writeProjectID, writeEmail); err != nil {
		t.Fatalf("ResendInvitation: %v", err)
	}
	want := domain.InternalMembershipKey("pc-1")
	if len(h.pub.published) != 1 || h.pub.published[0].EntityID != want {
		t.Fatalf("published = %+v, want one event keyed %q", h.pub.published, want)
	}
	var payload events.ProjectContactInvitedPayload
	if err := json.Unmarshal(h.pub.published[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if !payload.Resend || payload.MembershipSfID != want {
		t.Errorf("payload = %+v", payload)
	}
}

func TestMembershipWrite_ChangeAnInternalProjectContact(t *testing.T) {
	newSvc := func(members *fakeInternalMembers) (*writeHarness, ProjectMembershipWriteService) {
		h := newInternalWriteHarness(t)
		return h, NewProjectMembershipWriteService(MembershipWriteDeps{
			Memberships: h.repo, SalesEntity: h.se, Publisher: h.pub, Access: alwaysUnrestrictedAccess{},
			UserCache: h.cache, InternalMembers: members,
		})
	}

	t.Run("update roles stays in this database", func(t *testing.T) {
		members := &fakeInternalMembers{internal: true}
		h, svc := newSvc(members)
		got, err := svc.UpdateRoles(context.Background(), writeProjectID, writeEmail,
			domain.UpdateProjectMembershipRolesRequest{Roles: []string{"portal user", "admin"}})
		if err != nil {
			t.Fatalf("UpdateRoles: %v", err)
		}
		if got.State != domain.MembershipStateRegistered || !reflect.DeepEqual(members.regrouped, []string{writeEmail}) {
			t.Errorf("membership = %+v, regrouped %v", got, members.regrouped)
		}
		if len(h.se.updates) != 0 || len(h.repo.upserts) != 0 {
			t.Errorf("Salesforce or the shared upsert was used")
		}
	})

	t.Run("deactivate stays in this database", func(t *testing.T) {
		members := &fakeInternalMembers{internal: true}
		h, svc := newSvc(members)
		if err := svc.Deactivate(context.Background(), writeProjectID, writeEmail); err != nil {
			t.Fatalf("Deactivate: %v", err)
		}
		if !reflect.DeepEqual(members.deactivated, []string{writeEmail}) || len(h.se.updates) != 0 || len(h.repo.upserts) != 0 {
			t.Errorf("deactivated %v; Salesforce or the shared upsert used", members.deactivated)
		}
	})

	t.Run("an unknown contact is a 404", func(t *testing.T) {
		_, svc := newSvc(&fakeInternalMembers{internal: true, changeErr: &apierror.NotFoundError{Msg: "contact not found on this project"}})
		var nf *apierror.NotFoundError
		if err := svc.Deactivate(context.Background(), writeProjectID, writeEmail); !errors.As(err, &nf) {
			t.Errorf("err = %v, want NotFoundError", err)
		}
	})
}

func TestMembershipWrite_ValidateAnInternalInvitation(t *testing.T) {
	h := newInternalWriteHarness(t)
	svc := NewProjectMembershipWriteService(MembershipWriteDeps{
		Memberships: h.repo, SalesEntity: h.se, Publisher: h.pub, Access: alwaysUnrestrictedAccess{},
		UserCache: h.cache, InternalMembers: &fakeInternalMembers{internal: true, domains: []string{"example.org"}},
	})
	validate := func(email string) domain.ProjectMembershipValidation {
		t.Helper()
		got, err := svc.ValidateInvitation(context.Background(), writeProjectID, domain.ValidateProjectMembershipRequest{Email: email})
		if err != nil {
			t.Fatalf("ValidateInvitation: %v", err)
		}
		return got
	}

	if got := validate("new@example.org"); !got.Valid {
		t.Errorf("an allowed address = %+v, want valid", got)
	}
	if got := validate("new@example.com"); got.Valid || got.Reason != domain.MembershipValidationInvalid {
		t.Errorf("a domain that is not allowed = %+v, want INVALID", got)
	}
	h.repo.existing = invitedMembershipRow()
	if got := validate("new@example.org"); got.Valid || got.Reason != domain.MembershipValidationConflict {
		t.Errorf("an existing contact = %+v, want CONFLICT", got)
	}
	if len(h.se.createdContact) != 0 {
		t.Error("a dry run must write nothing")
	}
}

// TestInternalMemberService works with no Salesforce connection, adds and
// removes people on an internal project, and refuses any other project.
func TestInternalMemberService(t *testing.T) {
	newSvc := func(members *fakeInternalMembers) (*writeHarness, InternalMemberService) {
		h := newInternalWriteHarness(t)
		return h, NewInternalMemberService(MembershipWriteDeps{
			Publisher:       h.pub,
			Access:          alwaysUnrestrictedAccess{},
			UserCache:       h.cache,
			InternalMembers: members,
		})
	}
	req := inviteReq("portal user")
	req.Email = "new.person@example.org"

	t.Run("adds a person without Salesforce and publishes the invite", func(t *testing.T) {
		members := &fakeInternalMembers{internal: true, domains: []string{"example.org"}}
		h, svc := newSvc(members)
		if _, err := svc.AddInternalMember(context.Background(), writeProjectID, req); err != nil {
			t.Fatalf("AddInternalMember: %v", err)
		}
		if len(members.invites) != 1 || len(h.pub.published) != 1 {
			t.Errorf("invites = %d, published = %d, want 1 each", len(members.invites), len(h.pub.published))
		}
	})

	t.Run("refuses a project that has a Salesforce record", func(t *testing.T) {
		members := &fakeInternalMembers{internal: false, domains: []string{"example.org"}}
		_, svc := newSvc(members)
		var vErr *apierror.ValidationError
		if _, err := svc.AddInternalMember(context.Background(), writeProjectID, req); !errors.As(err, &vErr) {
			t.Errorf("add err = %v, want a ValidationError", err)
		}
		if err := svc.RemoveInternalMember(context.Background(), writeProjectID, "a@example.org"); !errors.As(err, &vErr) {
			t.Errorf("remove err = %v, want a ValidationError", err)
		}
		if len(members.invites) != 0 || len(members.deactivated) != 0 {
			t.Errorf("a customer project was changed: %+v", members)
		}
	})

	t.Run("changes a person's roles and refuses an empty list or a customer project", func(t *testing.T) {
		members := &fakeInternalMembers{internal: true}
		_, svc := newSvc(members)
		got, err := svc.UpdateInternalMemberRoles(context.Background(), writeProjectID,
			domain.UpdateInternalMembershipRolesRequest{Email: "Jane@Example.org", Roles: []string{"portal user", "admin"}})
		if err != nil {
			t.Fatalf("UpdateInternalMemberRoles: %v", err)
		}
		if !reflect.DeepEqual(members.regrouped, []string{"jane@example.org"}) || !reflect.DeepEqual(got.Roles, []string{"Portal user", "Admin"}) {
			t.Errorf("regrouped = %v, roles = %v", members.regrouped, got.Roles)
		}
		var vErr *apierror.ValidationError
		if _, err := svc.UpdateInternalMemberRoles(context.Background(), writeProjectID,
			domain.UpdateInternalMembershipRolesRequest{Email: "a@example.org"}); !errors.As(err, &vErr) {
			t.Errorf("empty roles err = %v, want a ValidationError", err)
		}
		customer := &fakeInternalMembers{internal: false}
		_, svc = newSvc(customer)
		if _, err := svc.UpdateInternalMemberRoles(context.Background(), writeProjectID,
			domain.UpdateInternalMembershipRolesRequest{Email: "a@example.org", Roles: []string{"Admin"}}); !errors.As(err, &vErr) {
			t.Errorf("customer project err = %v, want a ValidationError", err)
		}
		if len(customer.regrouped) != 0 {
			t.Errorf("a customer project was changed: %v", customer.regrouped)
		}
	})

	t.Run("offers only Portal user and Admin on an internal project", func(t *testing.T) {
		members := &fakeInternalMembers{internal: true, domains: []string{"example.org"}}
		_, svc := newSvc(members)
		var vErr *apierror.ValidationError
		bad := inviteReq("portal user", "security contact")
		bad.Email = "new.person@example.org"
		if _, err := svc.AddInternalMember(context.Background(), writeProjectID, bad); !errors.As(err, &vErr) {
			t.Errorf("add err = %v, want a ValidationError", err)
		}
		if _, err := svc.UpdateInternalMemberRoles(context.Background(), writeProjectID,
			domain.UpdateInternalMembershipRolesRequest{Email: "a@example.org", Roles: []string{"Portal user", "Lead"}}); !errors.As(err, &vErr) {
			t.Errorf("update err = %v, want a ValidationError", err)
		}
		if len(members.invites) != 0 || len(members.regrouped) != 0 {
			t.Errorf("a refused role was written: %+v", members)
		}
	})

	t.Run("removes a person", func(t *testing.T) {
		members := &fakeInternalMembers{internal: true}
		_, svc := newSvc(members)
		if err := svc.RemoveInternalMember(context.Background(), writeProjectID, "Jane@Example.org"); err != nil {
			t.Fatalf("RemoveInternalMember: %v", err)
		}
		if !reflect.DeepEqual(members.deactivated, []string{"jane@example.org"}) {
			t.Errorf("deactivated = %v", members.deactivated)
		}
	})
}
