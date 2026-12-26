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
// KIND, either express or implied. See the License for the
// specific language governing permissions and limitations
// under the License.

package service

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/salesentity"
)

const (
	otherProjectID = "11111111-1111-4111-8111-111111111111"
	secondRowID    = "6c4e8d6a-3b4c-4d5e-8f90-123456789abc"
	// The second row's own Salesforce ids: a second account's copy of the same person.
	secondMembershipSfID = "a0e000000000010AAA"
	secondContactSfID    = "003000000000010AAA"
)

// byIDOp is one of the three writes, in its by-address and by-row-id forms.
type byIDOp struct {
	name   string
	byMail func(h *writeHarness) error
	byID   func(h *writeHarness, id string) error
}

var byIDOps = []byIDOp{
	{
		name: "update roles",
		byMail: func(h *writeHarness) error {
			_, err := h.svc.UpdateRoles(context.Background(), writeProjectID, writeEmail, domain.UpdateProjectMembershipRolesRequest{Roles: []string{"Portal user"}})
			return err
		},
		byID: func(h *writeHarness, id string) error {
			_, err := h.svc.UpdateRolesByID(context.Background(), writeProjectID, id, domain.UpdateProjectMembershipRolesRequest{Roles: []string{"Portal user"}})
			return err
		},
	},
	{
		name:   "deactivate",
		byMail: func(h *writeHarness) error { return h.svc.Deactivate(context.Background(), writeProjectID, writeEmail) },
		byID: func(h *writeHarness, id string) error {
			return h.svc.DeactivateByID(context.Background(), writeProjectID, id)
		},
	},
	{
		name: "resend invitation",
		byMail: func(h *writeHarness) error {
			return h.svc.ResendInvitation(context.Background(), writeProjectID, writeEmail)
		},
		byID: func(h *writeHarness, id string) error {
			return h.svc.ResendInvitationByID(context.Background(), writeProjectID, id)
		},
	},
}

// byIDRow is the membership the by-id tests target, with the row id the fake
// repository finds it by.
func byIDRow(state string) domain.ProjectMembershipRow {
	row := *invitedMembershipRow()
	row.ProjectContactID = writeProjectContactID
	row.UserID = "9a2e8d6a-3b4c-4d5e-8f90-123456789abc"
	row.State = state
	return row
}

// byIDHarness holds row in the project, found by id and (for the by-address
// form) by address.
func byIDHarness(t *testing.T, row domain.ProjectMembershipRow) *writeHarness {
	t.Helper()
	h := newInternalWriteHarness(t)
	h.repo.rows = []fakeMembershipRow{{projectID: writeProjectID, row: row}}
	h.repo.existing = &row
	h.se.contact = existingSalesforceContact()
	h.se.membership = &salesentity.ProjectContact{ID: writeMembershipID, Roles: []string{"Portal user", "Admin"}}
	return h
}

// The id-keyed form must do exactly what the address-keyed form does: same
// Salesforce calls, same row write, same events. The two share one body, and
// this pins that they keep sharing it.
func TestMembershipWriteByID_BehavesLikeTheAddressForm(t *testing.T) {
	for _, op := range byIDOps {
		t.Run(op.name, func(t *testing.T) {
			byMail := byIDHarness(t, byIDRow(domain.MembershipStateInvited))
			byID := byIDHarness(t, byIDRow(domain.MembershipStateInvited))

			if err := op.byMail(byMail); err != nil {
				t.Fatalf("by address: %v", err)
			}
			if err := op.byID(byID, writeProjectContactID); err != nil {
				t.Fatalf("by id: %v", err)
			}
			if byID.repo.byIDCalls == 0 {
				t.Error("the id form must resolve the row by id")
			}
			if !reflect.DeepEqual(byMail.se.updates, byID.se.updates) {
				t.Errorf("Salesforce updates differ: address=%+v id=%+v", byMail.se.updates, byID.se.updates)
			}
			if !reflect.DeepEqual(byMail.repo.upserts, byID.repo.upserts) {
				t.Errorf("row writes differ: address=%+v id=%+v", byMail.repo.upserts, byID.repo.upserts)
			}
			if !reflect.DeepEqual(byMail.pub.published, byID.pub.published) {
				t.Errorf("published events differ: address=%+v id=%+v", byMail.pub.published, byID.pub.published)
			}
			if !reflect.DeepEqual(byMail.cache.invalidated, byID.cache.invalidated) {
				t.Errorf("cache invalidation differs: address=%v id=%v", byMail.cache.invalidated, byID.cache.invalidated)
			}
		})
	}
}

func TestMembershipWriteByID_UpdateRolesResponseCarriesTheRow(t *testing.T) {
	h := byIDHarness(t, byIDRow(domain.MembershipStateRegistered))
	got, err := h.svc.UpdateRolesByID(context.Background(), writeProjectID, writeProjectContactID,
		domain.UpdateProjectMembershipRolesRequest{Roles: []string{"Portal user"}})
	if err != nil {
		t.Fatal(err)
	}
	// The address in the response is the one stored on the targeted row.
	if got.Email != writeEmail || got.ProjectContactID == "" || got.State != domain.MembershipStateRegistered {
		t.Errorf("response = %+v", got)
	}
}

// A membership id of another project is no membership of this one: 404, and
// neither Salesforce nor the rows are touched.
func TestMembershipWriteByID_IDOfAnotherProjectIsNotFound(t *testing.T) {
	for _, op := range byIDOps {
		t.Run(op.name, func(t *testing.T) {
			h := byIDHarness(t, byIDRow(domain.MembershipStateInvited))
			h.repo.rows = []fakeMembershipRow{{projectID: otherProjectID, row: byIDRow(domain.MembershipStateInvited)}}

			err := op.byID(h, writeProjectContactID)
			var nf *apierror.NotFoundError
			if !errors.As(err, &nf) {
				t.Fatalf("err = %v, want NotFoundError", err)
			}
			assertByIDNothingWritten(t, h)
		})
	}
}

func TestMembershipWriteByID_UnknownIDIsNotFound(t *testing.T) {
	for _, op := range byIDOps {
		t.Run(op.name, func(t *testing.T) {
			h := byIDHarness(t, byIDRow(domain.MembershipStateInvited))
			err := op.byID(h, "99999999-9999-4999-8999-999999999999")
			var nf *apierror.NotFoundError
			if !errors.As(err, &nf) {
				t.Fatalf("err = %v, want NotFoundError", err)
			}
			assertByIDNothingWritten(t, h)
		})
	}
}

// Anything that is not a UUID is a 400 before the repository is asked, and an
// address in the id position is exactly that case.
func TestMembershipWriteByID_MalformedIDIsAValidationError(t *testing.T) {
	for _, bad := range []string{"", " ", "not-a-uuid", "jane.doe@example.com", writeProjectContactID + "x", "5b3e8d6a-3b4c-4d5e-8f90-123456789ab", "5b3e8d6a3b4c4d5e8f90123456789abc"} {
		for _, op := range byIDOps {
			t.Run(op.name+"/"+bad, func(t *testing.T) {
				h := byIDHarness(t, byIDRow(domain.MembershipStateInvited))
				err := op.byID(h, bad)
				var ve *apierror.ValidationError
				if !errors.As(err, &ve) {
					t.Fatalf("err = %v, want ValidationError", err)
				}
				if h.repo.byIDCalls != 0 {
					t.Error("a malformed id must not reach the repository")
				}
				assertByIDNothingWritten(t, h)
			})
		}
	}
}

// An upper-case UUID is the same id.
func TestMembershipWriteByID_UpperCaseUUIDIsAccepted(t *testing.T) {
	h := byIDHarness(t, byIDRow(domain.MembershipStateInvited))
	if err := h.svc.DeactivateByID(context.Background(), writeProjectID, strings.ToUpper(writeProjectContactID)); err != nil {
		t.Fatalf("err = %v, want nil", err)
	}
}

// The id form follows the address form for a row that is already DEACTIVATED:
// a deactivation is repeatable (it writes the same state again), and a resend
// is refused because a deactivated person must not get a sign-up link.
func TestMembershipWriteByID_AlreadyDeactivatedRow(t *testing.T) {
	t.Run("deactivate again succeeds as it does by address", func(t *testing.T) {
		byMail := byIDHarness(t, byIDRow(domain.MembershipStateDeactivated))
		byID := byIDHarness(t, byIDRow(domain.MembershipStateDeactivated))
		mailErr := byIDOps[1].byMail(byMail)
		idErr := byIDOps[1].byID(byID, writeProjectContactID)
		if (mailErr == nil) != (idErr == nil) {
			t.Fatalf("by address err = %v, by id err = %v: they must agree", mailErr, idErr)
		}
		if idErr != nil {
			t.Fatalf("err = %v", idErr)
		}
		if !reflect.DeepEqual(byMail.repo.upserts, byID.repo.upserts) {
			t.Errorf("row writes differ: %+v vs %+v", byMail.repo.upserts, byID.repo.upserts)
		}
	})
	t.Run("resend is a conflict as it is by address", func(t *testing.T) {
		h := byIDHarness(t, byIDRow(domain.MembershipStateDeactivated))
		err := h.svc.ResendInvitationByID(context.Background(), writeProjectID, writeProjectContactID)
		var ce *apierror.ConflictError
		if !errors.As(err, &ce) {
			t.Fatalf("err = %v, want ConflictError", err)
		}
		if len(h.pub.published) != 0 {
			t.Error("nothing may be published for a deactivated membership")
		}
	})
}

// A membership whose address has no linked user (no "user" row yet) is
// reachable by id like any other.
func TestMembershipWriteByID_RowWithNoLinkedUser(t *testing.T) {
	row := byIDRow(domain.MembershipStateInvited)
	row.UserID = ""
	for _, op := range byIDOps {
		t.Run(op.name, func(t *testing.T) {
			h := byIDHarness(t, row)
			if err := op.byID(h, writeProjectContactID); err != nil {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

// The case the address form cannot get right: the same person holds two rows
// in one project, under two accounts. The address form resolves "the" row of
// that address (the repository's pick); the id form must hit exactly the row
// it names, with that row's own Salesforce ids.
func TestMembershipWriteByID_HitsExactlyTheTargetedRowAmongDuplicates(t *testing.T) {
	first := byIDRow(domain.MembershipStateRegistered)
	second := byIDRow(domain.MembershipStateRegistered)
	second.ProjectContactID = secondRowID
	second.MembershipSfID = secondMembershipSfID
	second.ContactSfID = secondContactSfID

	h := newInternalWriteHarness(t)
	h.repo.rows = []fakeMembershipRow{{projectID: writeProjectID, row: first}, {projectID: writeProjectID, row: second}}
	h.repo.existing = &first // what the address form would pick
	contact := existingSalesforceContact()
	contact.ID = sampleStr(secondContactSfID)
	h.se.contactByID = contact
	h.se.membership = &salesentity.ProjectContact{ID: secondMembershipSfID, Roles: []string{"Portal user"}}

	if err := h.svc.DeactivateByID(context.Background(), writeProjectID, secondRowID); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(h.se.contactGets, []string{secondContactSfID}) {
		t.Errorf("GetContact = %v, want the targeted row's contact %s", h.se.contactGets, secondContactSfID)
	}
	if len(h.se.updates) != 1 || h.se.updates[0].id != secondMembershipSfID {
		t.Errorf("Salesforce updates = %+v, want a PATCH of membership %s", h.se.updates, secondMembershipSfID)
	}
	if len(h.repo.upserts) != 1 || h.repo.upserts[0].MembershipSfID != secondMembershipSfID || h.repo.upserts[0].ContactSfID != secondContactSfID {
		t.Errorf("row write = %+v, want the targeted row's ids", h.repo.upserts)
	}
}

// duplicateRowsHarness holds the same person twice in one project, under two
// accounts, each row with its own Salesforce ids. It targets the second row.
func duplicateRowsHarness(t *testing.T) (h *writeHarness, second domain.ProjectMembershipRow) {
	t.Helper()
	first := byIDRow(domain.MembershipStateRegistered)
	second = byIDRow(domain.MembershipStateRegistered)
	second.ProjectContactID = secondRowID
	second.MembershipSfID = secondMembershipSfID
	second.ContactSfID = secondContactSfID

	h = newInternalWriteHarness(t)
	h.repo.rows = []fakeMembershipRow{{projectID: writeProjectID, row: first}, {projectID: writeProjectID, row: second}}
	h.repo.existing = &first
	contact := existingSalesforceContact()
	contact.ID = sampleStr(secondContactSfID)
	h.se.contactByID = contact
	h.se.membership = &salesentity.ProjectContact{ID: secondMembershipSfID, Roles: []string{"Portal user"}}
	return h, second
}

// Same, for a role change: the Salesforce reads and the PATCH are all keyed by
// the targeted row's own ids, never by the shared address.
func TestMembershipWriteByID_UpdateRolesHitsExactlyTheTargetedRow(t *testing.T) {
	h, _ := duplicateRowsHarness(t)
	if _, err := h.svc.UpdateRolesByID(context.Background(), writeProjectID, secondRowID,
		domain.UpdateProjectMembershipRolesRequest{Roles: []string{"Portal user"}}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(h.se.contactGets, []string{secondContactSfID}) {
		t.Errorf("GetContact = %v, want only %s", h.se.contactGets, secondContactSfID)
	}
	if len(h.se.contactSearchs) != 0 {
		t.Errorf("an id-keyed write must not search contacts by address: %v", h.se.contactSearchs)
	}
	if !reflect.DeepEqual(h.se.pcSearches, [][2]string{{writeProjectSfID, secondContactSfID}}) {
		t.Errorf("membership search = %v, want the targeted row's contact", h.se.pcSearches)
	}
	if len(h.se.updates) != 1 || h.se.updates[0].id != secondMembershipSfID {
		t.Errorf("Salesforce updates = %+v, want one PATCH of %s", h.se.updates, secondMembershipSfID)
	}
	if len(h.repo.upserts) != 1 || h.repo.upserts[0].MembershipSfID != secondMembershipSfID || h.repo.upserts[0].ContactSfID != secondContactSfID {
		t.Errorf("row write = %+v, want the targeted row's ids", h.repo.upserts)
	}
}

// The membership Salesforce hands back is another row's (the address-keyed
// lookups of the shared person landed on the first account's record): the
// write is refused before anything is PATCHed or written.
func TestMembershipWriteByID_MembershipOfAnotherRowRollsBack(t *testing.T) {
	for _, op := range byIDOps[:2] {
		t.Run(op.name, func(t *testing.T) {
			h, _ := duplicateRowsHarness(t)
			h.se.membership = &salesentity.ProjectContact{ID: writeMembershipID, Roles: []string{"Portal user"}}

			err := op.byID(h, secondRowID)
			var ce *apierror.ConflictError
			if !errors.As(err, &ce) {
				t.Fatalf("err = %v, want ConflictError", err)
			}
			assertNothingPatchedOrWritten(t, h)
		})
	}
}

// Salesforce may answer the 15-character form of a stored 18-character Id (or
// the reverse): the same record, so the write goes ahead.
func TestMembershipWriteByID_AcceptsAnEquivalentSalesforceIDForm(t *testing.T) {
	for _, op := range byIDOps[:2] {
		t.Run(op.name, func(t *testing.T) {
			h, _ := duplicateRowsHarness(t)
			contact := existingSalesforceContact()
			contact.ID = sampleStr(secondContactSfID[:15])
			h.se.contactByID = contact
			h.se.membership = &salesentity.ProjectContact{ID: secondMembershipSfID[:15], Roles: []string{"Portal user"}}

			if err := op.byID(h, secondRowID); err != nil {
				t.Fatalf("err = %v, want the write to go ahead", err)
			}
			if len(h.se.updates) != 1 || h.se.updates[0].id != secondMembershipSfID {
				t.Errorf("Salesforce updates = %+v, want one PATCH of the stored id %s", h.se.updates, secondMembershipSfID)
			}
			if len(h.repo.upserts) != 1 || h.repo.upserts[0].MembershipSfID != secondMembershipSfID {
				t.Errorf("row write = %+v, want the stored membership id %s", h.repo.upserts, secondMembershipSfID)
			}
		})
	}
}

// A membership Salesforce does not have is never created for an id-keyed
// write: that would be a second record beside the real one.
func TestMembershipWriteByID_MissingSalesforceMembershipIsNotCreated(t *testing.T) {
	for _, op := range byIDOps[:2] {
		t.Run(op.name, func(t *testing.T) {
			h, _ := duplicateRowsHarness(t)
			h.se.membership = nil

			err := op.byID(h, secondRowID)
			var ce *apierror.ConflictError
			if !errors.As(err, &ce) {
				t.Fatalf("err = %v, want ConflictError", err)
			}
			if len(h.se.createdPC) != 0 {
				t.Errorf("a membership was created: %+v", h.se.createdPC)
			}
			assertNothingPatchedOrWritten(t, h)
		})
	}
}

// The row's linked Contact cannot be read: an address-keyed write falls back to
// the address search (see the address-form test below), an id-keyed one fails closed
// instead of resolving "the" contact of the address.
func TestMembershipWriteByID_UnreadableLinkedContactFailsClosed(t *testing.T) {
	for _, op := range byIDOps[:2] {
		t.Run(op.name, func(t *testing.T) {
			h, _ := duplicateRowsHarness(t)
			h.se.getContactErr = &apierror.ServiceUnavailableError{Msg: "salesentity: contact not found"}
			// What an address search would have found: another account's contact.
			h.se.contact = existingSalesforceContact()

			if err := op.byID(h, secondRowID); err == nil {
				t.Fatal("err = nil, want the linked-contact failure")
			}
			if len(h.se.contactSearchs) != 0 || len(h.se.createdContact) != 0 {
				t.Errorf("fell back to an address-based write: searches=%v created=%v", h.se.contactSearchs, h.se.createdContact)
			}
			assertNothingPatchedOrWritten(t, h)
		})
	}
}

// A row with no Salesforce ids of its own cannot be written by id at all.
func TestMembershipWriteByID_RowWithoutOwnSalesforceIDsIsRefused(t *testing.T) {
	for _, op := range byIDOps[:2] {
		t.Run(op.name, func(t *testing.T) {
			row := byIDRow(domain.MembershipStateRegistered)
			row.ContactSfID = ""
			h := byIDHarness(t, row)

			if err := op.byID(h, writeProjectContactID); err == nil {
				t.Fatal("err = nil, want a refusal")
			}
			if len(h.se.contactSearchs) != 0 || len(h.se.createdContact) != 0 {
				t.Errorf("fell back to an address-based write: searches=%v created=%v", h.se.contactSearchs, h.se.createdContact)
			}
			assertNothingPatchedOrWritten(t, h)
		})
	}
}

// The address form keeps its self-healing fallback: this is what the id form
// deliberately gives up.
func TestMembershipWriteByAddress_UnreadableLinkedContactStillFallsBack(t *testing.T) {
	h := byIDHarness(t, byIDRow(domain.MembershipStateRegistered))
	h.se.getContactErr = &apierror.ServiceUnavailableError{Msg: "salesentity: contact not found"}
	if err := h.svc.Deactivate(context.Background(), writeProjectID, writeEmail); err != nil {
		t.Fatalf("err = %v", err)
	}
	if len(h.se.contactSearchs) != 1 {
		t.Errorf("address search = %v, want the fallback to run", h.se.contactSearchs)
	}
}

func assertNothingPatchedOrWritten(t *testing.T, h *writeHarness) {
	t.Helper()
	if len(h.se.updates) != 0 || len(h.se.createdContact) != 0 || len(h.se.createdPC) != 0 {
		t.Errorf("Salesforce was written: updates=%+v contacts=%+v memberships=%+v", h.se.updates, h.se.createdContact, h.se.createdPC)
	}
	if len(h.repo.upserts) != 0 || len(h.pub.published) != 0 {
		t.Errorf("rows were written or events published: upserts=%d events=%d", len(h.repo.upserts), len(h.pub.published))
	}
}

// The resend event describes the targeted row, not another row of the address.
func TestMembershipWriteByID_ResendDescribesTheTargetedRow(t *testing.T) {
	first := byIDRow(domain.MembershipStateRegistered)
	second := byIDRow(domain.MembershipStateInvited)
	second.ProjectContactID = secondRowID
	second.MembershipSfID = secondMembershipSfID
	second.ContactSfID = secondContactSfID

	h := newInternalWriteHarness(t)
	h.repo.rows = []fakeMembershipRow{{projectID: writeProjectID, row: first}, {projectID: writeProjectID, row: second}}
	h.repo.existing = &first

	if err := h.svc.ResendInvitationByID(context.Background(), writeProjectID, secondRowID); err != nil {
		t.Fatal(err)
	}
	if len(h.pub.published) != 1 {
		t.Fatalf("published = %d, want 1", len(h.pub.published))
	}
	var payload events.ProjectContactInvitedPayload
	if err := json.Unmarshal(h.pub.published[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if payload.MembershipSfID != secondMembershipSfID || payload.ContactSfID != secondContactSfID || !payload.Resend {
		t.Errorf("payload = %+v, want the targeted row's ids with the resend marker", payload)
	}
}

func assertByIDNothingWritten(t *testing.T, h *writeHarness) {
	t.Helper()
	if len(h.repo.upserts) != 0 || len(h.pub.published) != 0 {
		t.Error("nothing may be written or published")
	}
	if len(h.se.contactSearchs)+len(h.se.createdContact)+len(h.se.createdPC)+len(h.se.updates)+len(h.se.contactGets) != 0 {
		t.Error("Salesforce must not be touched")
	}
}

// On an internal project the id form changes exactly the named row through the
// repository's own id-keyed methods (never by converting the id to an address,
// which is ambiguous when a project holds the address twice), and an id of
// another project still 404s.
func TestMembershipWriteByID_InternalProject(t *testing.T) {
	newSvc := func(t *testing.T, members *fakeInternalMembers) (*writeHarness, ProjectMembershipWriteService) {
		h := byIDHarness(t, byIDRow(domain.MembershipStateRegistered))
		return h, NewProjectMembershipWriteService(MembershipWriteDeps{
			Memberships: h.repo, SalesEntity: h.se, Publisher: h.pub, Access: alwaysUnrestrictedAccess{},
			UserCache: h.cache, InternalMembers: members,
		})
	}
	ctx := context.Background()
	rows := func() map[string]fakeInternalRow {
		return map[string]fakeInternalRow{writeProjectContactID: {projectID: writeProjectID, email: writeEmail}}
	}

	t.Run("update roles", func(t *testing.T) {
		members := &fakeInternalMembers{internal: true, rows: rows()}
		h, svc := newSvc(t, members)
		if _, err := svc.UpdateRolesByID(ctx, writeProjectID, writeProjectContactID, domain.UpdateProjectMembershipRolesRequest{Roles: []string{"portal user"}}); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(members.regroupedByID, []string{writeProjectContactID}) || len(members.regrouped) != 0 || len(h.se.updates) != 0 || len(h.repo.upserts) != 0 {
			t.Errorf("regrouped by id %v, by address %v; Salesforce or the shared upsert used", members.regroupedByID, members.regrouped)
		}
	})
	t.Run("deactivate", func(t *testing.T) {
		members := &fakeInternalMembers{internal: true, rows: rows()}
		_, svc := newSvc(t, members)
		if err := svc.DeactivateByID(ctx, writeProjectID, writeProjectContactID); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(members.deactivatedByID, []string{writeProjectContactID}) || len(members.deactivated) != 0 {
			t.Errorf("deactivated by id %v, by address %v", members.deactivatedByID, members.deactivated)
		}
	})
	t.Run("id of another project is a 404", func(t *testing.T) {
		members := &fakeInternalMembers{internal: true, rows: map[string]fakeInternalRow{writeProjectContactID: {projectID: otherProjectID, email: writeEmail}}}
		_, svc := newSvc(t, members)
		var nf *apierror.NotFoundError
		if err := svc.DeactivateByID(ctx, writeProjectID, writeProjectContactID); !errors.As(err, &nf) {
			t.Fatalf("err = %v, want NotFoundError", err)
		}
		if len(members.deactivated)+len(members.deactivatedByID) != 0 {
			t.Error("nothing may be deactivated")
		}
	})
}
