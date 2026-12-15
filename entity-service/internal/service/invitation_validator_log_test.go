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
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/entity-service/internal/salesentity"
)

// captureHandler records every slog record at any level.
type captureHandler struct {
	mu   sync.Mutex
	recs []slog.Record
}

func (h *captureHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *captureHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.recs = append(h.recs, r.Clone())
	return nil
}
func (h *captureHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *captureHandler) WithGroup(string) slog.Handler      { return h }

// captureLogRecords swaps the default logger for the test and restores it after.
func captureLogRecords(t *testing.T) *captureHandler {
	t.Helper()
	h := &captureHandler{}
	prev := slog.Default()
	slog.SetDefault(slog.New(h))
	t.Cleanup(func() { slog.SetDefault(prev) })
	return h
}

func recordAttrs(r slog.Record) map[string]string {
	out := map[string]string{}
	r.Attrs(func(a slog.Attr) bool {
		out[a.Key] = fmt.Sprint(a.Value.Any())
		return true
	})
	return out
}

func TestInvitationValidator_RejectionLogsReason(t *testing.T) {
	const invitee = "jane.doe@"
	tests := []struct {
		name       string
		email      string
		inviter    string
		setup      func(*fakeInvitationSales, *invitationValidator)
		wantErr    any
		wantMsg    string
		wantReason string
		wantAttrs  map[string]string
	}{
		{name: "public domain", email: "jane.doe@gmail.com", wantErr: &apierror.ForbiddenError{},
			wantMsg:    "We're sorry, but we cannot accept public email domains like gmail.com.",
			wantReason: "public_domain", wantAttrs: map[string]string{"domain": "gmail.com"}},
		{name: "duplicate invitee", email: "jane.doe@acme.com", wantErr: &apierror.ConflictError{}, wantMsg: msgDuplicateContact,
			setup: func(s *fakeInvitationSales, _ *invitationValidator) {
				s.contacts["jane.doe@acme.com"] = []salesentity.Contact{
					ivContact("jane.doe@acme.com", ivCustomerSfID), ivContact("jane.doe@acme.com", ivCustomerSfID)}
			},
			wantReason: "duplicate_invitee"},
		{name: "inviter without account", email: "jane.doe@acme.com", inviter: "ghost@acme.com",
			wantErr: &apierror.ForbiddenError{}, wantMsg: msgInviterNoAccount, wantReason: "inviter_no_account"},
		{name: "inviter without permission", email: "jane.doe@acme.com", inviter: "x@unrelated.org",
			wantErr: &apierror.ForbiddenError{}, wantMsg: msgNoPermission, wantReason: "inviter_no_permission",
			wantAttrs: map[string]string{"inviterAccountSfId": ivOtherSfID, "projectAccountSfId": ivCustomerSfID, "partnerCount": "1"}},
		{name: "contact elsewhere", email: "jane.doe@partner.io", inviter: ivCustomerAdmin,
			wantErr: &apierror.ValidationError{}, wantMsg: msgDuplicateContact,
			setup: func(s *fakeInvitationSales, _ *invitationValidator) {
				s.contacts["jane.doe@partner.io"] = []salesentity.Contact{ivContact("jane.doe@partner.io", ivPartnerSfID,
					salesentity.ContactMembership{SubscriptionID: sampleStr(ivProjectSfID), State: sampleStr("INVITED")})}
			},
			wantReason: "contact_elsewhere", wantAttrs: map[string]string{"contactAccountSfId": ivPartnerSfID}},
		{name: "no domain list, null, project account", email: "jane.doe@acme.com", wantErr: &apierror.ValidationError{}, wantMsg: msgNoDomainList,
			setup: func(s *fakeInvitationSales, _ *invitationValidator) {
				s.customers[ivCustomerSfID] = salesentity.Customer{ID: ivCustomerSfID}
			},
			wantReason: "no_domain_list",
			wantAttrs:  map[string]string{"listOwner": "base_customer", "baseAccountSfId": ivCustomerSfID, "listState": "null"}},
		{name: "no domain list, blank, partner inviter", email: "jane.doe@partner.io", inviter: ivPartnerAdmin,
			wantErr: &apierror.ValidationError{}, wantMsg: msgNoDomainList,
			setup: func(s *fakeInvitationSales, _ *invitationValidator) {
				s.customers[ivPartnerSfID] = salesentity.Customer{ID: ivPartnerSfID, DomainList: sampleStr(" , ")}
			},
			wantReason: "no_domain_list",
			wantAttrs:  map[string]string{"listOwner": "base_partner", "baseAccountSfId": ivPartnerSfID, "listState": "blank"}},
		{name: "domain not allowed, project account", email: "jane.doe@" + "elsewhere.example", wantErr: &apierror.ForbiddenError{}, wantMsg: msgDomainNotAllowed,
			wantReason: "domain_not_allowed",
			wantAttrs: map[string]string{"listOwner": "base_customer", "domain": "elsewhere.example", "baseAccountSfId": ivCustomerSfID,
				"baseListSize": "2", "partnersChecked": "1", "partnerAccountSfIds": "[" + ivPartnerSfID + "]"}},
		{name: "domain not allowed, partner inviter", email: "jane.doe@acme.com", inviter: ivPartnerAdmin,
			wantErr: &apierror.ForbiddenError{}, wantMsg: msgDomainNotAllowed, wantReason: "domain_not_allowed",
			wantAttrs: map[string]string{"listOwner": "base_partner", "domain": "acme.com", "baseAccountSfId": ivPartnerSfID,
				"baseListSize": "1", "partnersChecked": "1"}},
		{name: "foreign contact", email: "jane.doe@acme.com", wantErr: &apierror.ForbiddenError{}, wantMsg: msgContactNotAllowed,
			setup: func(s *fakeInvitationSales, _ *invitationValidator) {
				s.contacts["jane.doe@acme.com"] = []salesentity.Contact{ivContact("jane.doe@acme.com", ivOtherSfID)}
			},
			wantReason: "foreign_contact", wantAttrs: map[string]string{"contactAccountSfId": ivOtherSfID}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := captureLogRecords(t)
			sales, v := newIV()
			if tt.setup != nil {
				tt.setup(sales, v)
			}
			err := v.Validate(context.Background(), ivTarget, tt.email, tt.inviter)
			wantErrKind(t, err, tt.wantErr)
			if err.Error() != tt.wantMsg {
				t.Fatalf("error message changed: got %q, want %q", err.Error(), tt.wantMsg)
			}
			var rejected []map[string]string
			for _, r := range h.recs {
				if r.Message == "invitation rejected" {
					rejected = append(rejected, recordAttrs(r))
				}
				if strings.Contains(r.Message, invitee) {
					t.Fatalf("message carries the address: %q", r.Message)
				}
				for k, val := range recordAttrs(r) {
					if strings.Contains(val, "jane.doe") || strings.Contains(val, tt.email) {
						t.Fatalf("attr %s carries the address: %q", k, val)
					}
				}
			}
			if len(rejected) != 1 {
				t.Fatalf("got %d rejection lines, want 1", len(rejected))
			}
			got := rejected[0]
			if got["reason"] != tt.wantReason {
				t.Fatalf("reason = %q, want %q", got["reason"], tt.wantReason)
			}
			for k, want := range tt.wantAttrs {
				if got[k] != want {
					t.Errorf("attr %s = %q, want %q", k, got[k], want)
				}
			}
			if _, has := got["listOwner"]; !has && tt.wantAttrs["listOwner"] != "" {
				t.Errorf("listOwner missing")
			}
			if tt.wantReason == "domain_not_allowed" || tt.wantReason == "no_domain_list" {
				// Domain list entries must never be logged.
				for _, r := range h.recs {
					for _, val := range recordAttrs(r) {
						for _, entry := range []string{"acme.io", "unrelated.org"} {
							if strings.Contains(val, entry) {
								t.Errorf("log carries a domain list entry %q", entry)
							}
						}
					}
				}
			}
		})
	}
}

func TestInvitationValidator_AllowLogsMatchedList(t *testing.T) {
	tests := []struct {
		name, email, inviter, matched, owner string
	}{
		{"base list", "jane.doe@acme.com", "", "base", "base_customer"},
		{"partner list", "jane.doe@partner.io", "", "partner:" + ivPartnerSfID, "base_customer"},
		{"partner inviter's own list", "jane.doe@partner.io", ivPartnerAdmin, "base", "base_partner"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := captureLogRecords(t)
			_, v := newIV()
			if err := v.Validate(context.Background(), ivTarget, tt.email, tt.inviter); err != nil {
				t.Fatalf("err = %v", err)
			}
			var found bool
			for _, r := range h.recs {
				if r.Message == "invitation rejected" {
					t.Fatalf("an allowed invitation logged a rejection")
				}
				if r.Message != "invitation allowed" {
					continue
				}
				found = true
				if r.Level != slog.LevelDebug {
					t.Errorf("level = %v, want debug", r.Level)
				}
				a := recordAttrs(r)
				if a["matchedList"] != tt.matched || a["listOwner"] != tt.owner {
					t.Errorf("attrs = %v, want matchedList=%s listOwner=%s", a, tt.matched, tt.owner)
				}
			}
			if !found {
				t.Fatal("no allow line logged")
			}
		})
	}
}
