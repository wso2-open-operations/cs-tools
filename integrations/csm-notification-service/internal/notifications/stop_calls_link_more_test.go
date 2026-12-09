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

package notifications

import (
	"context"
	"strings"
	"testing"
)

// Scenario: a rung reply with no stop link shows none.
func TestStopCalls_RungReplyWithoutAStopURLHasNoLink(t *testing.T) {
	a := EscalationAlert{Audience: "Room", Rung: "L1", RungRole: "SRE on call", IncidentRef: "INC1", Reply: true,
		RecipientName: "Jane Doe"}
	text := cardText(buildEscalationReply(a))
	if strings.Contains(text, "Stop calls") || strings.Contains(text, "call-alerts") {
		t.Fatalf("reply text %q carries a stop link", text)
	}
	if !strings.Contains(text, "Jane Doe") {
		t.Fatalf("reply text %q lost its own content", text)
	}
}

// Scenario: a rung card with no portal link puts the stop link on its own
// line (after a <br>), not after a " · " separator.
func TestStopCalls_RungCardWithoutAPortalLinkPutsTheStopLinkOnItsOwnLine(t *testing.T) {
	a := EscalationAlert{Audience: "Room", Rung: "L1", RungRole: "ABT team leads", IncidentRef: "CS0001", StopURL: stopURL}
	text := cardText(buildEscalationCard(a))
	want := `<br><a href="https://csm.example/operations/call-alerts/stop?id=c1&amp;type=case">Stop calls</a>`
	if !strings.Contains(text, want) {
		t.Fatalf("card text %q lacks the stop link on its own line %q", text, want)
	}
	if strings.Contains(text, "· <a href") {
		t.Fatalf("card text %q joins the stop link to a portal link that is not there", text)
	}
}

// Scenario: an "Incident Escalated" card with no stop link has no stop
// button, and keeps its other buttons.
func TestStopCalls_SMEIncidentCardWithoutAStopLinkHasNoButton(t *testing.T) {
	msg := buildSMEIncidentEscalatedCard(SMEIncidentEscalatedAlert{IncidentID: "i1", Number: "INC1", Priority: "1",
		IncidentLink: "https://csm.example/operations/incidents/i1"})
	text := cardText(msg)
	if strings.Contains(text, "Stop calls") {
		t.Fatalf("buttons = %q, want no stop button", text)
	}
	if !strings.Contains(text, "[View Incident|https://csm.example/operations/incidents/i1]") {
		t.Fatalf("buttons = %q, want the incident button kept", text)
	}
}

// Scenario: a Git issue round card with no stop link has none, and keeps its
// issue link.
func TestStopCalls_SMEGitIssueRoundCardWithoutAStopLinkHasNone(t *testing.T) {
	c, got := captureSRCard(t)
	if err := c.SendSMEGitIssueRoundAlert(context.Background(), "MS/PC SRE Group", SMEGitIssueRoundAlert{
		Repository: "example-org/repo", IssueNumber: 42, IssueURL: "https://github.com/example-org/repo/issues/42",
		Priority: "P0", Round: 1, Rounds: 3, Level: "L1", Called: []string{"Jane"},
	}); err != nil {
		t.Fatal(err)
	}
	msg, _, _ := got()
	text := cardText(msg)
	if strings.Contains(text, "Stop calls") {
		t.Fatalf("card text %q has a stop link", text)
	}
	if !strings.Contains(text, "View issue") {
		t.Fatalf("card text %q lost the issue link", text)
	}
}

// Scenario: the stopped card of a manual stop has the stop title (the stop
// mark), not the acknowledged or restart one. The detail wording is not
// asserted beyond carrying what it was given.
func TestStopCalls_ManualStopCardTitleStartsWithTheStopMark(t *testing.T) {
	msg := buildEscalationStoppedCard(EscalationStopped{
		Audience: "Room", Chain: "CRE", IncidentRef: "CS0001",
		Outcome: "Stopped manually", Detail: "Stopped manually by someone: duplicate-marker.",
	})
	if len(msg.CardsV2) != 1 || msg.CardsV2[0].Card.Header == nil {
		t.Fatalf("card = %+v", msg)
	}
	title := msg.CardsV2[0].Card.Header.Title
	if !strings.HasPrefix(title, "⏹ Stopped manually") || !strings.Contains(title, "CRE paging stopped") {
		t.Errorf("title = %q, want the stop mark, the outcome and %q", title, "CRE paging stopped")
	}
	if strings.HasPrefix(title, "✅") || strings.Contains(title, "restarts") {
		t.Errorf("title = %q reads as an acknowledgement or a restart", title)
	}
	if !strings.Contains(cardText(msg), "duplicate-marker") {
		t.Errorf("card text %q lacks the detail", cardText(msg))
	}
}
