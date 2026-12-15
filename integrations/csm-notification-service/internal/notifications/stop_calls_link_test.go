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

// The "Stop calls" link (paging.stop_requested): a link to the portal's stop
// page on every card that is ringing someone, never a button that acts.

const stopURL = "https://csm.example/operations/call-alerts/stop?id=c1&type=case"

func cardText(msg chatCardMessage) string {
	var b strings.Builder
	for _, w := range msg.CardsV2 {
		for _, s := range w.Card.Sections {
			for _, x := range s.Widgets {
				if x.TextParagraph != nil {
					b.WriteString(x.TextParagraph.Text)
				}
				if x.ButtonList != nil {
					for _, btn := range x.ButtonList.Buttons {
						b.WriteString("[" + btn.Text + "|" + btn.OnClick.OpenLink.URL + "]")
					}
				}
			}
		}
	}
	return b.String()
}

func TestStopCalls_RungCardLinksAfterThePortalLink(t *testing.T) {
	a := EscalationAlert{Audience: "Room", Rung: "L1", RungRole: "ABT team leads", IncidentRef: "CS0001",
		PortalURL: "https://csm.example/cases/c1", PortalLabel: "View case", StopURL: stopURL}
	text := cardText(buildEscalationCard(a))
	want := `<a href="https://csm.example/cases/c1">View case</a> · <a href="https://csm.example/operations/call-alerts/stop?id=c1&amp;type=case">Stop calls</a>`
	if !strings.Contains(text, want) {
		t.Fatalf("card text %q lacks %q", text, want)
	}
	a.StopURL = ""
	if strings.Contains(cardText(buildEscalationCard(a)), "Stop calls") {
		t.Fatal("no StopURL, yet the card shows a stop link")
	}
}

func TestStopCalls_RungReplyCarriesTheLink(t *testing.T) {
	a := EscalationAlert{Audience: "Room", Rung: "L1", RungRole: "SRE on call", IncidentRef: "INC1", Reply: true, StopURL: stopURL}
	if !strings.Contains(cardText(buildEscalationReply(a)), ">Stop calls</a>") {
		t.Fatal("the rung reply has no stop link")
	}
}

func TestStopCalls_SMEIncidentCardHasAStopButton(t *testing.T) {
	msg := buildSMEIncidentEscalatedCard(SMEIncidentEscalatedAlert{IncidentID: "i1", Number: "INC1", Priority: "1",
		IncidentLink: "https://csm.example/operations/incidents/i1", StopLink: stopURL})
	text := cardText(msg)
	if !strings.Contains(text, "[View Incident|https://csm.example/operations/incidents/i1]") || !strings.Contains(text, "[Stop calls|"+stopURL+"]") {
		t.Fatalf("buttons = %q", text)
	}
}

func TestStopCalls_SMEGitIssueRoundCardLinks(t *testing.T) {
	c, got := captureSRCard(t)
	link := "https://csm.example/operations/call-alerts/stop?id=example-org%2Frepo%2342&type=git_issue"
	if err := c.SendSMEGitIssueRoundAlert(context.Background(), "MS/PC SRE Group", SMEGitIssueRoundAlert{
		Repository: "example-org/repo", IssueNumber: 42, IssueURL: "https://github.com/example-org/repo/issues/42",
		Priority: "P0", Round: 1, Rounds: 3, Level: "L1", Called: []string{"Jane"}, StopLink: link,
	}); err != nil {
		t.Fatal(err)
	}
	msg, _, _ := got()
	if !strings.Contains(cardText(msg), `· <a href="`+strings.ReplaceAll(link, "&", "&amp;")+`">Stop calls</a>`) {
		t.Fatalf("card text %q has no stop link", cardText(msg))
	}
}
