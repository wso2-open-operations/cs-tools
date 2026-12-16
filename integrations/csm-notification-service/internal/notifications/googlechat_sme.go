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
	"fmt"
	"strings"
)

// The SME calls' Chat cards (internal/smegitissue, channel "both"): one per
// round and one when the calls end, posted to the product SME team's own
// space (the team's name as the audience: its team.chat_webhook_url). Every
// card of one issue shares smeGitIssueThreadKey, so the rounds read as one
// thread. Names only: never an email or a phone number.

// SMEGitIssueRoundAlert is SendSMEGitIssueRoundAlert's card content.
type SMEGitIssueRoundAlert struct {
	Repository  string
	IssueNumber int
	IssueURL    string
	Priority    string
	Team        string
	// CaseNumber and CaseLink name the issue's case; empty for an issue seen
	// on GitHub with no case.
	CaseNumber string
	CaseLink   string
	Round      int
	Rounds     int
	// Level is how the round is named: "L1", or "L3, nobody holds L3: the
	// leads" when the leads stand in.
	Level string
	// Called are the names of the people the round calls.
	Called []string
	// Skipped, when set, is why the round called nobody.
	Skipped string
	// StopLink opens the portal's "Stop call alerts" page for the issue.
	// Empty shows no link.
	StopLink string
}

// SMEGitIssueEndedAlert is SendSMEGitIssueEndedAlert's card content.
type SMEGitIssueEndedAlert struct {
	Repository  string
	IssueNumber int
	IssueURL    string
	Priority    string
	Team        string
	CaseNumber  string
	CaseLink    string
	// Reason is why the calls ended.
	Reason string
}

// smeGitIssueThreadKey keys one issue's thread: its repository (lower case)
// and number.
func smeGitIssueThreadKey(repository string, number int) string {
	return fmt.Sprintf("sme-git-issue-%s-%d", strings.ToLower(repository), number)
}

func smeGitIssueHeader(priority, title, repository string, number int, team string) *chatCardHeader {
	subtitle := fmt.Sprintf("%s#%d", repository, number)
	if team != "" {
		subtitle += " · " + team
	}
	return &chatCardHeader{Title: priority + " GitHub issue: " + title, Subtitle: subtitle}
}

func smeGitIssueLinks(issueURL, caseNumber, caseLink, stopLink string) chatCardSection {
	text := caseAlertLine(`<a href="%s">View issue</a>`, issueURL)
	if caseNumber != "" && caseLink != "" {
		text += caseAlertLine(` · <a href="%s">Case %s</a>`, caseLink, caseNumber)
	}
	if stopLink != "" {
		text += caseAlertLine(` · <a href="%s">Stop calls</a>`, stopLink)
	}
	return chatCardSection{Widgets: []chatCardWidget{{TextParagraph: &chatTextParagraph{Text: text}}}}
}

// SendSMEGitIssueRoundAlert posts one round of the SME calls: who it calls
// (or why it calls nobody), how to stop the calls, and links to the issue
// and its case.
func (c *GoogleChatClient) SendSMEGitIssueRoundAlert(ctx context.Context, audience string, a SMEGitIssueRoundAlert) error {
	if a.Repository == "" || a.IssueNumber <= 0 {
		return fmt.Errorf("notifications: repository and issue number are required")
	}
	round := caseAlertLine(`<b>Round %s of %s · %s</b><br>`, fmt.Sprint(a.Round), fmt.Sprint(a.Rounds), a.Level)
	if a.Skipped != "" {
		// The reason is written for the case note and may end in "nobody called".
		round += caseAlertLine(`Nobody called: %s`, strings.TrimSuffix(a.Skipped, "; nobody called"))
	} else {
		round += caseAlertLine(`Calling %s`, strings.Join(a.Called, ", "))
	}
	msg := chatCardMessage{
		CardsV2: []chatCardWrapper{{CardID: "sme-git-issue-round-alert", Card: chatCard{
			Header: smeGitIssueHeader(a.Priority, "SME calls", a.Repository, a.IssueNumber, a.Team),
			Sections: []chatCardSection{
				{Widgets: []chatCardWidget{{TextParagraph: &chatTextParagraph{Text: round}}}},
				{Widgets: []chatCardWidget{{TextParagraph: &chatTextParagraph{Text: "To stop the calls, assign the issue to yourself and set it to In Progress on its project board."}}}},
				smeGitIssueLinks(a.IssueURL, a.CaseNumber, a.CaseLink, a.StopLink),
			},
		}}},
		Thread: &chatThread{ThreadKey: smeGitIssueThreadKey(a.Repository, a.IssueNumber)},
	}
	return c.sendCardToAudience(ctx, audience, fmt.Sprintf("%s#%d", a.Repository, a.IssueNumber), a.CaseNumber, msg)
}

// SendSMEGitIssueEndedAlert posts the end of the SME calls, with the reason,
// in the issue's thread.
func (c *GoogleChatClient) SendSMEGitIssueEndedAlert(ctx context.Context, audience string, a SMEGitIssueEndedAlert) error {
	if a.Repository == "" || a.IssueNumber <= 0 {
		return fmt.Errorf("notifications: repository and issue number are required")
	}
	msg := chatCardMessage{
		CardsV2: []chatCardWrapper{{CardID: "sme-git-issue-ended-alert", Card: chatCard{
			Header: smeGitIssueHeader(a.Priority, "SME calls ended", a.Repository, a.IssueNumber, a.Team),
			Sections: []chatCardSection{
				{Widgets: []chatCardWidget{{TextParagraph: &chatTextParagraph{Text: caseAlertLine(`Calls ended: %s.`, a.Reason)}}}},
				smeGitIssueLinks(a.IssueURL, a.CaseNumber, a.CaseLink, ""),
			},
		}}},
		Thread: &chatThread{ThreadKey: smeGitIssueThreadKey(a.Repository, a.IssueNumber)},
	}
	return c.sendCardToAudience(ctx, audience, fmt.Sprintf("%s#%d", a.Repository, a.IssueNumber), a.CaseNumber, msg)
}
