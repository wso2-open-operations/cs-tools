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

package paging

import (
	"context"
	"strings"
	"testing"
	"time"
)

// deliverFirstRungVia delivers a trigger's first rung through a chatNotifier
// with the given links, in the notifier's own space.
func deliverFirstRungVia(t *testing.T, chat *fakeChat, links incidentLinker, trigger Trigger) {
	t.Helper()
	at := time.Date(2026, 10, 14, 10, 0, 0, 0, time.UTC)
	trigger.At = at
	plan := Plan{Trigger: trigger, Calls: []PlannedCall{{Level: Level0, Ordinal: 1, At: at, Recipient: Recipient{Name: "Jane Doe"}}}}
	n := chatNotifier{chat: chat, links: links, audience: "Special Ops"}
	if _, err := n.Deliver(context.Background(), plan, plan.Calls[0]); err != nil {
		t.Fatalf("Deliver: %v", err)
	}
}

// Scenario: the stop link goes on the rung card, and on the "Incident
// Escalated" card an SME ladder's own space gets, when a portal base URL is
// set; with none, no card carries one.
func TestManualStop_LinkOnRungAndIncidentCards(t *testing.T) {
	withURL := PortalLinks{CSMBaseURL: "https://csm.example"}
	noURL := PortalLinks{}

	t.Run("rung card of a case", func(t *testing.T) {
		tr := Trigger{IncidentID: "case-1", Record: RecordCase, Team: "Atlas"}
		chat := &fakeChat{}
		deliverFirstRungVia(t, chat, withURL, tr)
		if len(chat.posted) != 1 || chat.posted[0].StopURL != "https://csm.example/operations/call-alerts/stop?id=case-1&type=case" {
			t.Fatalf("rung card = %+v; want the case stop link", chat.posted)
		}
		chat = &fakeChat{}
		deliverFirstRungVia(t, chat, noURL, tr)
		if len(chat.posted) != 1 || chat.posted[0].StopURL != "" {
			t.Fatalf("rung card with no base URL = %+v; want no stop link", chat.posted)
		}
	})

	t.Run("rung card of an incident", func(t *testing.T) {
		tr := Trigger{IncidentID: "inc-1", Record: RecordIncident, Team: "Atlas"}
		chat := &fakeChat{}
		deliverFirstRungVia(t, chat, withURL, tr)
		if len(chat.posted) != 1 || chat.posted[0].StopURL != "https://csm.example/operations/call-alerts/stop?id=inc-1&type=incident" {
			t.Fatalf("rung card = %+v; want the incident stop link", chat.posted)
		}
	})

	t.Run("SME incident card from the first rung", func(t *testing.T) {
		tr := Trigger{IncidentID: "inc-1", Record: RecordIncident, Team: "Atlas", Routing: RoutingContext{Ladder: LadderSME, SMETeam: "asgardeo"}}
		chat := &fakeChat{}
		deliverFirstRungVia(t, chat, withURL, tr)
		if len(chat.smeIncidents) != 1 || chat.smeIncidents[0].StopLink != "https://csm.example/operations/call-alerts/stop?id=inc-1&type=incident" {
			t.Fatalf("SME incident cards = %+v; want the incident stop link", chat.smeIncidents)
		}
		chat = &fakeChat{}
		deliverFirstRungVia(t, chat, noURL, tr)
		if len(chat.smeIncidents) != 1 || chat.smeIncidents[0].StopLink != "" {
			t.Fatalf("SME incident card with no base URL = %+v; want no stop link", chat.smeIncidents)
		}
	})

	t.Run("SME incident card posted when the escalation is handled", func(t *testing.T) {
		for name, tc := range map[string]struct {
			links incidentLinker
			want  string
		}{
			"base URL set": {withURL, "https://csm.example/operations/call-alerts/stop?id=" + testIncidentID + "&type=incident"},
			"no base URL":  {noURL, ""},
		} {
			t.Run(name, func(t *testing.T) {
				smeChat := &fakeChat{}
				e := smeEngine(smeTieredReader(), newMemStore(), &fakeNotes{}, &fakeChat{}, smeChat, smeOn)
				e.smeNotifiers = []notifier{chatNotifier{chat: smeChat, links: tc.links, audience: "Special Ops"}}
				raise(t, e, handoff("Apollo", "asgardeo", "asgardeo", testClock))
				if len(smeChat.smeIncidents) != 1 {
					t.Fatalf("SME incident cards = %d, want 1", len(smeChat.smeIncidents))
				}
				if got := smeChat.smeIncidents[0].StopLink; got != tc.want {
					t.Errorf("stop link = %q, want %q", got, tc.want)
				}
				// The rung replies under the card carry the same link.
				for _, r := range smeChat.posted {
					if r.StopURL != tc.want {
						t.Errorf("rung %s stop link = %q, want %q", r.Rung, r.StopURL, tc.want)
					}
				}
			})
		}
	})
}

// Scenario: no link for a chain with nothing to name.
func TestManualStop_LinkNeedsATargetAndAnID(t *testing.T) {
	l := PortalLinks{CSMBaseURL: "https://csm.example"}
	for name, got := range map[string]string{
		"empty target type": l.StopLink("", "c1"),
		"empty id":          l.StopLink("case", ""),
		"both empty":        l.StopLink("", ""),
		"empty incident id": stopLinkFor(l, Trigger{Record: RecordIncident}),
		"empty case id":     stopLinkFor(l, Trigger{Record: RecordCase}),
	} {
		if got != "" {
			t.Errorf("%s: link = %q, want none", name, got)
		}
	}
	if got := l.StopLink("case", "c1"); !strings.Contains(got, "id=c1") {
		t.Errorf("a full target gave %q", got)
	}
}
