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
	"reflect"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
)

type fakeInternalMembers struct {
	internal bool
	addErr   error
	added    []string
	groups   []string
}

func (f *fakeInternalMembers) IsInternalProject(context.Context, string) (bool, error) {
	return f.internal, nil
}

func (f *fakeInternalMembers) AddInternalMember(_ context.Context, projectID, email string, groups []string, _ string) (domain.InternalMember, error) {
	if f.addErr != nil {
		return domain.InternalMember{}, f.addErr
	}
	f.added = append(f.added, email)
	f.groups = groups
	return domain.InternalMember{ProjectID: projectID, ProjectContactID: "pc-1", UserID: "u-1"}, nil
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

	t.Run("skips Salesforce and the invitation email", func(t *testing.T) {
		members := &fakeInternalMembers{internal: true}
		h, svc := newSvc(members)
		got, err := svc.Invite(context.Background(), writeProjectID, inviteReq("portal user"))
		if err != nil {
			t.Fatalf("Invite: %v", err)
		}
		if got.State != domain.MembershipStateRegistered || got.ProjectContactID != "pc-1" {
			t.Errorf("membership = %+v", got)
		}
		if !reflect.DeepEqual(members.added, []string{writeEmail}) || !reflect.DeepEqual(members.groups, []string{projectGroupGeneralAccess}) {
			t.Errorf("added %v with groups %v", members.added, members.groups)
		}
		if len(h.se.createdContact) != 0 || len(h.se.createdPC) != 0 || len(h.repo.upserts) != 0 {
			t.Errorf("Salesforce or the shared upsert was used: %+v %+v", h.se, h.repo.upserts)
		}
		if len(h.pub.published) != 0 {
			t.Errorf("an invitation was published: %+v", h.pub.published)
		}
	})

	t.Run("refuses someone who is not an internal user", func(t *testing.T) {
		members := &fakeInternalMembers{internal: true, addErr: &apierror.ValidationError{Msg: "only internal users can be added to an internal project"}}
		_, svc := newSvc(members)
		_, err := svc.Invite(context.Background(), writeProjectID, inviteReq("portal user"))
		var ve *apierror.ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("err = %v, want ValidationError", err)
		}
	})

	t.Run("needs a role", func(t *testing.T) {
		_, svc := newSvc(&fakeInternalMembers{internal: true})
		_, err := svc.Invite(context.Background(), writeProjectID, inviteReq())
		var ve *apierror.ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("err = %v, want ValidationError", err)
		}
	})

	t.Run("a Salesforce project takes the usual path", func(t *testing.T) {
		members := &fakeInternalMembers{internal: false}
		h, svc := newSvc(members)
		h.se.contact = existingSalesforceContact()
		if _, err := svc.Invite(context.Background(), writeProjectID, inviteReq("portal user")); err != nil {
			t.Fatalf("Invite: %v", err)
		}
		if len(members.added) != 0 {
			t.Errorf("internal path used for a Salesforce project: %v", members.added)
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
