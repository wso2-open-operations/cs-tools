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

package service

import (
	"context"
	"testing"
)

func twoLoginSvc(r *fakeGhRepo, m *fakeGhMutations) GithubSyncService {
	return NewGithubSyncServiceWriting(r, m, &fakeGhClient{}, []string{"old-bot-login", "Git-Repo-Creation-App"}, DefaultGithubLabels())
}

// Every configured login is ours, whatever its case: an event any of them
// sent is dropped, and one from another account is not.
func TestHandleWebhook_AnyConfiguredLoginSenderIsDropped(t *testing.T) {
	for _, sender := range []string{"old-bot-login", "OLD-BOT-LOGIN", "git-repo-creation-app", "github-actions[bot]"} {
		r := &fakeGhRepo{mapping: mapped(), caseID: "case-1"}
		m := &fakeGhMutations{}
		d := commentDelivery("something a person wrote", "x")
		d.Payload.Sender.Login = sender
		out, err := twoLoginSvc(r, m).HandleWebhook(context.Background(), d)
		if err != nil {
			t.Fatalf("%s: HandleWebhook: %v", sender, err)
		}
		if out.Skipped == "" || m.lastComment != "" {
			t.Errorf("%s: relayed our own echo onto the case: %+v", sender, out)
		}
	}
	r := &fakeGhRepo{mapping: mapped(), caseID: "case-1"}
	m := &fakeGhMutations{}
	d := commentDelivery("something a person wrote", "x")
	d.Payload.Sender.Login = "jane-doe-bot"
	if _, err := twoLoginSvc(r, m).HandleWebhook(context.Background(), d); err != nil {
		t.Fatalf("HandleWebhook: %v", err)
	}
	if m.lastComment == "" {
		t.Error("an account outside the list was treated as ours")
	}
}

// An issue authored by either configured login (any case) is one we raised
// from a case and must not become a new request; another author's still does.
func TestHandleWebhook_IssueAuthoredByAnyConfiguredLoginIsNotARequest(t *testing.T) {
	for _, author := range []string{"old-bot-login", "git-repo-creation-app", "GIT-REPO-CREATION-APP"} {
		d := crDelivery()
		d.Payload.Issue.User.Login = author
		r := &fakeGhRepo{mapping: mapped()}
		m := &fakeGhMutations{}
		out, err := twoLoginSvc(r, m).HandleWebhook(context.Background(), d)
		if err != nil {
			t.Fatalf("%s: HandleWebhook: %v", author, err)
		}
		if out.Skipped == "" || m.created != 0 {
			t.Errorf("%s: acted on an issue we raised ourselves: %+v", author, out)
		}
	}
	d := crDelivery()
	d.Payload.Issue.User.Login = "jane-doe-bot"
	m := &fakeGhMutations{}
	if _, err := twoLoginSvc(&fakeGhRepo{mapping: mapped()}, m).HandleWebhook(context.Background(), d); err != nil {
		t.Fatalf("HandleWebhook: %v", err)
	}
	if m.created == 0 {
		t.Error("an issue by an account outside the list was not turned into a request")
	}
}

func TestIntegrationLoginSet_AlwaysHasActionsBot(t *testing.T) {
	got := integrationLoginSet([]string{" old-bot-login ", "", "name[bot]"})
	want := []string{"github-actions[bot]", "old-bot-login", "name[bot]"}
	if len(got) != len(want) {
		t.Fatalf("integrationLoginSet = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("integrationLoginSet[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}
