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
	"testing"
)

// smeDelivery is an issues or issue_comment delivery from a fictional SME
// team repository.
func smeDelivery(event string) Delivery {
	var d Delivery
	if event == "issue_comment" {
		d = commentDelivery("hello", "a-human")
	} else {
		d = crDelivery()
	}
	d.Payload.Repository.Owner.Login = "Example-Org"
	d.Payload.Repository.Name = "SME-Repo"
	return d
}

// smeSkipSvc wires the sync the way production does (a repository config file
// reader in front of the table) so a stray lookup shows on the reader.
func smeSkipSvc(r *fakeGhRepo, files *fakeFileReader, c *fakeGhClient) GithubSyncService {
	return WithGithubRepoConfig(writingSvc(r, &fakeGhMutations{}, c), files, "")
}

func assertNoSyncWork(t *testing.T, r *fakeGhRepo, files *fakeFileReader, c *fakeGhClient) {
	t.Helper()
	if files.reads != 0 {
		t.Errorf("the repository's config file was read %d times, want 0", files.reads)
	}
	if r.mappingCalls != 0 {
		t.Errorf("the account mapping was read %d times, want 0", r.mappingCalls)
	}
	if n := len(c.comments) + len(c.states) + len(c.labels) + len(c.added) + len(c.removed); n != 0 {
		t.Errorf("the GitHub client was called %d times, want 0", n)
	}
}

func TestHandleWebhook_SMETeamRepositoryIsSkippedBeforeAnyLookup(t *testing.T) {
	for _, event := range []string{"issues", "issue_comment"} {
		t.Run(event, func(t *testing.T) {
			// The lookup is case-insensitive: the stored repository's case
			// differs from the delivery's.
			r := &fakeGhRepo{mapping: mapped(), smeRepos: map[string]bool{"example-org/sme-repo": true}}
			files := &fakeFileReader{err: errors.New("no token configured")}
			c := &fakeGhClient{}

			out, err := smeSkipSvc(r, files, c).HandleWebhook(context.Background(), smeDelivery(event))
			if err != nil {
				t.Fatalf("want a skip, got error: %v", err)
			}
			if out.Skipped != SkipReasonSMETeamRepository || out.Action != "" {
				t.Errorf("want skip %q, got %+v", SkipReasonSMETeamRepository, out)
			}
			assertNoSyncWork(t, r, files, c)
			if len(r.claimed) != 0 {
				t.Errorf("a skipped delivery must not hold a claim, got %v", r.claimed)
			}
		})
	}
}

func TestHandleWebhook_NonSMERepositoryStillResolvesItsMapping(t *testing.T) {
	r := &fakeGhRepo{mapping: mapped(), smeRepos: map[string]bool{"example-org/sme-repo": true}}
	files := &fakeFileReader{}
	svc := smeSkipSvc(r, files, &fakeGhClient{})

	out, err := svc.HandleWebhook(context.Background(), crDelivery())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if out.Skipped == SkipReasonSMETeamRepository {
		t.Fatalf("a repository outside sme_git_issue_team was skipped as an SME one: %+v", out)
	}
	if r.smeCalls != 1 || files.reads == 0 || r.mappingCalls == 0 {
		t.Errorf("want the SME check then the normal lookup, got sme=%d reads=%d mapping=%d",
			r.smeCalls, files.reads, r.mappingCalls)
	}
	if out.Action != "created" {
		t.Errorf("want the normal sync result, got %+v", out)
	}
}

// A non-SME repository with no token still fails as before: the skip must not
// swallow ErrNoToken.
func TestHandleWebhook_NonSMERepositoryKeepsTheMissingTokenError(t *testing.T) {
	r := &fakeGhRepo{mapping: mapped()}
	files := &fakeFileReader{err: errors.New("no token configured")}

	_, err := smeSkipSvc(r, files, &fakeGhClient{}).HandleWebhook(context.Background(), crDelivery())
	if err == nil {
		t.Fatal("want the config read failure to surface for a non-SME repository")
	}
	if len(r.claimed) != 0 {
		t.Errorf("the claim must be released on that failure, got %v", r.claimed)
	}
}

// The recorder in front has already stored the delivery's state by the time
// the sync runs, so a failed lookup leaves the delivery retryable by a manual
// redelivery: the error is returned (the handler answers 500), and no claim is
// left behind.
func TestHandleWebhook_SMELookupFailureIsReturnedAndHoldsNoClaim(t *testing.T) {
	r := &fakeGhRepo{mapping: mapped(), smeErr: errors.New("db down")}
	files := &fakeFileReader{}
	c := &fakeGhClient{}

	_, err := smeSkipSvc(r, files, c).HandleWebhook(context.Background(), smeDelivery("issues"))
	if err == nil {
		t.Fatal("want the lookup error returned")
	}
	if len(r.claimed) != 0 {
		t.Errorf("no claim may survive a failed lookup, got %v", r.claimed)
	}
	assertNoSyncWork(t, r, files, c)
}
