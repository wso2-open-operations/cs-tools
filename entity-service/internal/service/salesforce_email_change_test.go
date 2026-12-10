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
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/domain"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/events"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/salesentity"
)

const previousTestEmail = "jane.previous@acme.com"

func emailChangeHarness(withPublisher bool) *ingestHarness {
	c := sampleWriterContact()
	c.Memberships = []salesentity.ContactMembership{}
	h := newIngestHarness(sampleProjectContact("REGISTERED", "Portal user"), c, withPublisher)
	h.contacts.emailChanged = true
	h.contacts.previousEmail = previousTestEmail
	h.repo.latest = &domain.ProjectMembershipRow{
		MembershipSfID: testMembershipID, ProjectKey: "ACMEPROD", ProjectName: "Acme Prod",
		ProjectGroups: []string{projectGroupGeneralAccess}, Type: domain.MembershipTypeOwnContact,
	}
	return h
}

// The cache is cleared under the user id and BOTH addresses.
func TestEmailChange_CacheInvalidatedForOldAndNewAddress(t *testing.T) {
	h := emailChangeHarness(false)
	if err := h.svc.HandleEvent(context.Background(), contactEvent("UPDATED")); err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, u := range h.cache.invalidated {
		if u.ID != "user-1" {
			t.Errorf("invalidated user id %q", u.ID)
		}
		seen[u.Email] = true
	}
	if !seen["jane@acme.com"] || !seen[previousTestEmail] {
		t.Errorf("invalidated addresses = %v, want the new and the previous one", seen)
	}
}

// project_contact.invited is published once, with the new address, a fresh
// eventModifiedOn and no resend flag.
func TestEmailChange_PublishesInvitedOnce(t *testing.T) {
	h := emailChangeHarness(true)
	start := time.Now().UTC().Add(-time.Second)
	if err := h.svc.HandleEvent(context.Background(), contactEvent("UPDATED")); err != nil {
		t.Fatal(err)
	}
	if len(h.pub.published) != 1 || h.pub.published[0].Type != events.TypeProjectContactInvited {
		t.Fatalf("published = %+v", h.pub.published)
	}
	var p events.ProjectContactInvitedPayload
	if err := json.Unmarshal(h.pub.published[0].Payload, &p); err != nil {
		t.Fatal(err)
	}
	on, err := time.Parse(time.RFC3339Nano, p.EventModifiedOn)
	if err != nil || on.Before(start) {
		t.Errorf("eventModifiedOn = %q (%v), want a fresh timestamp", p.EventModifiedOn, err)
	}
	if p.Email != "jane@acme.com" || p.Resend || p.MembershipSfID != testMembershipID || p.ContactSfID != testContactID || p.IsIntegrationUser ||
		p.ProjectKey != "ACMEPROD" || len(p.Roles) == 0 {
		t.Errorf("payload = %+v", p)
	}
	if strings.Contains(string(h.pub.published[0].Payload), previousTestEmail) {
		t.Error("the previous address must not be in the event")
	}
}

func TestEmailChange_NoInvitedForIntegrationUserOrWithoutMembership(t *testing.T) {
	h := emailChangeHarness(true)
	c := sampleWriterContact()
	c.Memberships = nil
	c.IsCsIntegrationUser = boolPtr(true)
	h.se.contacts[testContactID] = c
	if err := h.svc.HandleEvent(context.Background(), contactEvent("UPDATED")); err != nil {
		t.Fatal(err)
	}
	if len(h.pub.published) != 0 {
		t.Errorf("integration user: published %d", len(h.pub.published))
	}

	h = emailChangeHarness(true)
	h.repo.latest = nil
	if err := h.svc.HandleEvent(context.Background(), contactEvent("UPDATED")); err != nil {
		t.Fatal(err)
	}
	if len(h.pub.published) != 0 {
		t.Errorf("no membership: published %d", len(h.pub.published))
	}
}

func TestEmailChange_NoEventWhenTheAddressDidNotChange(t *testing.T) {
	h := emailChangeHarness(true)
	h.contacts.emailChanged = false
	if err := h.svc.HandleEvent(context.Background(), contactEvent("UPDATED")); err != nil {
		t.Fatal(err)
	}
	if len(h.pub.published) != 0 {
		t.Errorf("published = %d", len(h.pub.published))
	}
}

// A membership still carrying the old address after the fan-out fails the
// event and records FAILED, so it is retried.
func TestEmailChange_LeftoverOldAddressFailsTheEvent(t *testing.T) {
	h := emailChangeHarness(false)
	h.contacts.leftWithEmail = 1
	err := h.svc.HandleEvent(context.Background(), contactEvent("UPDATED"))
	if err == nil {
		t.Fatal("want an error")
	}
	if strings.Contains(err.Error(), "@") {
		t.Errorf("the error must not carry an address: %v", err)
	}
	if len(h.contacts.countCalls) != 1 || h.contacts.countCalls[0] != "jane@acme.com" {
		t.Errorf("the check must compare against the contact's current address, asked %v", h.contacts.countCalls)
	}
	if n := len(h.states.upserts); n == 0 || h.states.upserts[n-1].Status != domain.SalesforceIngestFailed {
		t.Errorf("ledger = %+v, want a FAILED row", h.states.upserts)
	}
}

// The check runs on a redelivery too, when the contact write is skipped as already
// ingested and no address change is reported any more.
func TestLeftoverAddressIsCheckedOnRedelivery(t *testing.T) {
	h := emailChangeHarness(false)
	h.contacts.emailChanged = false
	h.contacts.leftWithEmail = 1
	recorded := ingestStateRow(domain.SalesforceIngestSucceeded, "UPDATED", testLastModified)
	recorded.Entity, recorded.SfID = domain.SalesforceIngestEntityContact, testContactID
	h.states.rows = map[string]domain.SalesforceIngestState{domain.SalesforceIngestEntityContact + "/" + testContactID: recorded}
	if err := h.svc.HandleEvent(context.Background(), contactEvent("UPDATED")); err == nil {
		t.Fatal("want the leftover address to fail the redelivery")
	}
	if len(h.contacts.upserts) != 0 {
		t.Error("the duplicate contact version must not be written again")
	}
	if n := len(h.states.upserts); n == 0 || h.states.upserts[n-1].Status != domain.SalesforceIngestFailed || h.states.upserts[n-1].SfID != testContactID {
		t.Errorf("ledger = %+v, want a FAILED row for the contact", h.states.upserts)
	}
}

// The invitation is built from the changed contact's own membership.
func TestEmailChange_InviteUsesTheChangedContactOnly(t *testing.T) {
	h := emailChangeHarness(true)
	if err := h.svc.HandleEvent(context.Background(), contactEvent("UPDATED")); err != nil {
		t.Fatal(err)
	}
	if len(h.repo.latestCalls) != 1 || h.repo.latestCalls[0] != "user-1|"+testContactID {
		t.Errorf("membership lookup = %v, want the user and the changed contact", h.repo.latestCalls)
	}
}

func TestNormalizeContactEmail(t *testing.T) {
	for in, want := range map[string]string{" Jane@Acme.com ": "jane@acme.com", "": ""} {
		if got, err := normalizeContactEmail(in); err != nil || got != want {
			t.Errorf("%q -> %q, %v", in, got, err)
		}
	}
	// A Kelvin sign (U+212A) lower-cases to ASCII "k"; an accented local part is
	// plain non-ASCII. Neither is accepted, and the error carries no address.
	for _, bad := range []string{"jane.doe\u212a@acme.com", "ren\u00e9e@acme.com", "jane@acme\u00e9.com"} {
		_, err := normalizeContactEmail(bad)
		if err == nil || strings.Contains(err.Error(), "acme") || !strings.Contains(err.Error(), "non-ASCII") {
			t.Errorf("%q: err = %v, want a non-ASCII refusal with no address", bad, err)
		}
	}
	for _, bad := range []string{"not-an-address", "Jane <jane@acme.com>", "a@b.com, c@d.com", "jane@"} {
		if _, err := normalizeContactEmail(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
