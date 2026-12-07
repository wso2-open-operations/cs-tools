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

// The SME calls' Chat cards: one per round and one when the calls end, all in
// one thread per issue in the SME team's own space.

const smeThreadKey = "sme-git-issue-example-org/integration-repo-42"

func TestSendSMEGitIssueRoundAlert_SaysWhoIsCalledAndHowToStop(t *testing.T) {
	c, got := captureSRCard(t)
	err := c.SendSMEGitIssueRoundAlert(context.Background(), "MS/PC SRE Group", SMEGitIssueRoundAlert{
		Repository: "Example-Org/integration-repo", IssueNumber: 42,
		IssueURL: "https://github.com/example-org/integration-repo/issues/42", Priority: "P0",
		Team: "Integration <SME>", CaseNumber: "CS0001", CaseLink: "https://csm.example/cases/case-1",
		Round: 1, Rounds: 3, Level: "L1", Called: []string{"Jane <Doe>", "Joe"},
	})
	if err != nil {
		t.Fatalf("SendSMEGitIssueRoundAlert: %v", err)
	}
	msg, _, replyOption := got()
	if msg.Thread == nil || msg.Thread.ThreadKey != smeThreadKey || replyOption != chatThreadReplyOption {
		t.Fatalf("thread = %+v, reply option %q: every card of one issue goes in one thread", msg.Thread, replyOption)
	}
	if len(msg.CardsV2) != 1 || msg.CardsV2[0].CardID != "sme-git-issue-round-alert" {
		t.Fatalf("cards = %+v", msg.CardsV2)
	}
	card := msg.CardsV2[0].Card
	if card.Header == nil || card.Header.Title != "P0 GitHub issue: SME calls" ||
		card.Header.Subtitle != "Example-Org/integration-repo#42 · Integration <SME>" {
		t.Fatalf("header = %+v", card.Header)
	}
	if len(card.Sections) != 3 {
		t.Fatalf("sections = %+v, want 3", card.Sections)
	}
	if got := sectionText(card.Sections[0]); got != "<b>Round 1 of 3 · L1</b><br>Calling Jane &lt;Doe&gt;, Joe" {
		t.Errorf("round = %q", got)
	}
	if got := sectionText(card.Sections[1]); got != "To stop the calls, assign the issue to yourself and set it to In Progress on its project board." {
		t.Errorf("stop rule = %q", got)
	}
	if got := sectionText(card.Sections[2]); got != `<a href="https://github.com/example-org/integration-repo/issues/42">View issue</a> · <a href="https://csm.example/cases/case-1">Case CS0001</a>` {
		t.Errorf("links = %q", got)
	}
}

func TestSendSMEGitIssueRoundAlert_SaysWhyNobodyIsCalled(t *testing.T) {
	c, got := captureSRCard(t)
	if err := c.SendSMEGitIssueRoundAlert(context.Background(), "MS/PC SRE Group", SMEGitIssueRoundAlert{
		Repository: "example-org/integration-repo", IssueNumber: 42,
		IssueURL: "https://github.com/example-org/integration-repo/issues/42", Priority: "P2", Team: "Integration",
		Round: 2, Rounds: 3, Level: "L2", Skipped: "nobody holds L2; skipped",
	}); err != nil {
		t.Fatalf("SendSMEGitIssueRoundAlert: %v", err)
	}
	msg, _, _ := got()
	card := msg.CardsV2[0].Card
	if card.Header.Title != "P2 GitHub issue: SME calls" {
		t.Errorf("title = %q", card.Header.Title)
	}
	if got := sectionText(card.Sections[0]); got != "<b>Round 2 of 3 · L2</b><br>Nobody called: nobody holds L2; skipped" {
		t.Errorf("round = %q", got)
	}
	// No case: the issue link alone.
	if got := sectionText(card.Sections[2]); got != `<a href="https://github.com/example-org/integration-repo/issues/42">View issue</a>` {
		t.Errorf("links = %q", got)
	}
}

// The pager's reason was written for the case note and can end in "nobody
// called"; the card already says "Nobody called:", so it is not said twice.
func TestSendSMEGitIssueRoundAlert_DoesNotSayNobodyCalledTwice(t *testing.T) {
	c, got := captureSRCard(t)
	if err := c.SendSMEGitIssueRoundAlert(context.Background(), "MS/PC SRE Group", SMEGitIssueRoundAlert{
		Repository: "example-org/integration-repo", IssueNumber: 42, Priority: "P0", Team: "Integration",
		Round: 1, Rounds: 3, Level: "L1", Skipped: "nobody is rostered and the team has no SME lead; nobody called",
	}); err != nil {
		t.Fatalf("SendSMEGitIssueRoundAlert: %v", err)
	}
	msg, _, _ := got()
	if got := sectionText(msg.CardsV2[0].Card.Sections[0]); got != "<b>Round 1 of 3 · L1</b><br>Nobody called: nobody is rostered and the team has no SME lead" {
		t.Errorf("round = %q", got)
	}
}

func TestSendSMEGitIssueEndedAlert_SaysWhyTheCallsEnded(t *testing.T) {
	c, got := captureSRCard(t)
	if err := c.SendSMEGitIssueEndedAlert(context.Background(), "MS/PC SRE Group", SMEGitIssueEndedAlert{
		Repository: "example-org/integration-repo", IssueNumber: 42,
		IssueURL: "https://github.com/example-org/integration-repo/issues/42", Priority: "P0", Team: "Integration",
		CaseNumber: "CS0001", CaseLink: "https://csm.example/cases/case-1",
		Reason: "the issue was taken on GitHub (assigned to sme-1 & In Progress)",
	}); err != nil {
		t.Fatalf("SendSMEGitIssueEndedAlert: %v", err)
	}
	msg, _, _ := got()
	if msg.Thread == nil || msg.Thread.ThreadKey != smeThreadKey {
		t.Fatalf("thread = %+v", msg.Thread)
	}
	card := msg.CardsV2[0].Card
	if msg.CardsV2[0].CardID != "sme-git-issue-ended-alert" || card.Header.Title != "P0 GitHub issue: SME calls ended" {
		t.Fatalf("card = %+v", msg.CardsV2[0])
	}
	if got := sectionText(card.Sections[0]); got != "Calls ended: the issue was taken on GitHub (assigned to sme-1 &amp; In Progress)." {
		t.Errorf("reason = %q", got)
	}
	if !strings.Contains(sectionText(card.Sections[1]), "Case CS0001") {
		t.Errorf("links = %q", sectionText(card.Sections[1]))
	}
}

func TestSendSMEGitIssueRoundAlert_NeedsAnIssue(t *testing.T) {
	c, _ := captureSRCard(t)
	if err := c.SendSMEGitIssueRoundAlert(context.Background(), "MS/PC SRE Group", SMEGitIssueRoundAlert{Team: "Integration"}); err == nil {
		t.Fatal("a card with no repository or issue number was accepted")
	}
}
