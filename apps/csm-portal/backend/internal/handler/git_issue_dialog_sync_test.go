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

package handler

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
)

const githubIssueParityFile = "../../../../../entity-service/internal/service/testdata/github_issue_parity.json"

func postGitHubIssue(h *CaseHandler, body string) *httptest.ResponseRecorder {
	r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+pwiCaseID+"/github-issues", strings.NewReader(body)))
	r.SetPathValue("id", pwiCaseID)
	w := httptest.NewRecorder()
	h.CreateCaseGithubIssue(w, r)
	return w
}

func TestCreateCaseGithubIssue_GitInternalsDialogFields(t *testing.T) {
	var gotBody []byte
	calls := 0
	mock := &mockEntityCaseClient{
		createCaseProductWorkItemFn: func(_ context.Context, _ string, body []byte) ([]byte, error) {
			calls++
			gotBody = body
			return []byte(`{}`), nil
		},
	}
	on := NewCaseHandler(mock).WithGitInternals(true)
	forwarded := func(t *testing.T, body string) map[string]any {
		t.Helper()
		calls = 0
		assertStatus(t, postGitHubIssue(on, body), http.StatusCreated)
		if calls != 1 {
			t.Fatalf("entity calls = %d, want 1", calls)
		}
		var got map[string]any
		if err := json.Unmarshal(gotBody, &got); err != nil {
			t.Fatal(err)
		}
		return got
	}

	t.Run("forwards the six fields", func(t *testing.T) {
		got := forwarded(t, `{"title":"t","issueTypeLabel":"Type/Discussion","priorityLevel":"Priority/High","priorityJustification":" why ","reproducingSteps":"a\nb","hotFixRequired":true,"hotFixReason":"Customer-Requested Hotfix","relatedInternalIssues":"WSO2-1","businessUseCase":"ignored","relatedGitIssues":"ignored"}`)
		want := map[string]any{"priorityJustification": "why", "reproducingSteps": "a\nb", "hotFixReason": "Customer-Requested Hotfix", "relatedInternalIssues": "WSO2-1"}
		for k, v := range want {
			if got[k] != v {
				t.Errorf("%s = %v, want %v", k, got[k], v)
			}
		}
		got = forwarded(t, `{"title":"t","issueTypeLabel":"Type/Feature","businessUseCase":"use","relatedGitIssues":"https://github.com/o/r/issues/1"}`)
		if got["businessUseCase"] != "use" || got["relatedGitIssues"] != "https://github.com/o/r/issues/1" {
			t.Errorf("forwarded = %s", gotBody)
		}
	})

	t.Run("scopes a Feature Request", func(t *testing.T) {
		got := forwarded(t, `{"title":"t","issueTypeLabel":"Type/Feature","priorityLevel":"Priority/High","priorityJustification":"j","reproducingSteps":"r","hotFixRequired":true,"hotFixReason":"Customer-Requested Hotfix","regression":true,"relatedInternalIssues":"WSO2-1","businessUseCase":"use"}`)
		for _, k := range []string{"priorityLevel", "priorityJustification", "reproducingSteps", "hotFixRequired", "hotFixReason", "regression", "relatedInternalIssues"} {
			if _, ok := got[k]; ok {
				t.Errorf("%s was forwarded: %s", k, gotBody)
			}
		}
		if got["businessUseCase"] != "use" {
			t.Errorf("businessUseCase lost: %s", gotBody)
		}
	})

	t.Run("scopes a Discussion", func(t *testing.T) {
		got := forwarded(t, `{"title":"t","issueTypeLabel":"Type/Discussion","businessUseCase":"use","relatedGitIssues":"x"}`)
		for _, k := range []string{"businessUseCase", "relatedGitIssues"} {
			if _, ok := got[k]; ok {
				t.Errorf("%s was forwarded: %s", k, gotBody)
			}
		}
	})

	t.Run("refuses an unknown hotfix reason without calling the entity service", func(t *testing.T) {
		calls = 0
		w := postGitHubIssue(on, `{"title":"t","issueTypeLabel":"Type/Discussion","hotFixRequired":true,"hotFixReason":"because"}`)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, errMsgGitHubHotfixReasonInvalid)
		if calls != 0 {
			t.Errorf("entity calls = %d, want 0", calls)
		}
	})
}

func TestCreateCaseGithubIssue_EarlyChoiceValidation(t *testing.T) {
	const bad = `{"title":"t","issueTypeLabel":"Type/Discussion","hotFixRequired":true,"hotFixReason":"because"}`

	t.Run("flag-off entity path", func(t *testing.T) {
		called := false
		mock := &mockEntityCaseClient{createCaseGithubIssueFn: func(context.Context, string, []byte) ([]byte, error) {
			called = true
			return []byte(`{}`), nil
		}}
		w := postGitHubIssue(NewCaseHandler(mock), bad)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, errMsgGitHubHotfixReasonInvalid)
		if called {
			t.Error("entity client called")
		}
	})

	t.Run("engineering path", func(t *testing.T) {
		eng := &mockEngineeringClient{}
		w := postGitHubIssue(NewCaseHandler(&mockEntityCaseClient{}).WithEngineeringClient(eng), bad)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, errMsgGitHubHotfixReasonInvalid)
		if len(eng.calls) != 0 {
			t.Error("engineering client called")
		}
	})

	t.Run("a body that does not decode still reaches the entity client unchanged", func(t *testing.T) {
		const raw = `{"title":"x","regression":"yes"}`
		var got []byte
		mock := &mockEntityCaseClient{createCaseGithubIssueFn: func(_ context.Context, _ string, body []byte) ([]byte, error) {
			got = body
			return []byte(`{}`), nil
		}}
		w := postGitHubIssue(NewCaseHandler(mock), raw)
		assertStatus(t, w, http.StatusCreated)
		if string(got) != raw {
			t.Errorf("forwarded %s, want %s", got, raw)
		}
	})
}

func TestDerivedIdempotencyKey_UnchangedWithoutDialogFields(t *testing.T) {
	body := productWorkItemCreateBody{Title: "t", Description: "d", IssueTypeLabel: "Type/Discussion", PriorityLevel: "Priority/High"}
	canonical, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	const wantCanonical = `{"idempotencyKey":"","title":"t","description":"d","issueTypeLabel":"Type/Discussion","priorityLevel":"Priority/High"}`
	if string(canonical) != wantCanonical {
		t.Errorf("canonical JSON = %s, want %s", canonical, wantCanonical)
	}
	body.ReproducingSteps = "x"
	k1, _ := derivedIdempotencyKey("u", "c", productWorkItemCreateBody{Title: "t"})
	k2, _ := derivedIdempotencyKey("u", "c", body)
	if k1 == k2 {
		t.Error("a new field did not change the key")
	}

	base := productWorkItemCreateBody{Title: "t"}
	kBase, _ := derivedIdempotencyKey("u", "c", base)
	for name, set := range map[string]func(*productWorkItemCreateBody){
		"PriorityJustification": func(b *productWorkItemCreateBody) { b.PriorityJustification = "x" },
		"ReproducingSteps":      func(b *productWorkItemCreateBody) { b.ReproducingSteps = "x" },
		"HotFixReason":          func(b *productWorkItemCreateBody) { b.HotFixReason = "x" },
		"RelatedInternalIssues": func(b *productWorkItemCreateBody) { b.RelatedInternalIssues = "x" },
		"BusinessUseCase":       func(b *productWorkItemCreateBody) { b.BusinessUseCase = "x" },
		"RelatedGitIssues":      func(b *productWorkItemCreateBody) { b.RelatedGitIssues = "x" },
	} {
		b := base
		set(&b)
		if k, _ := derivedIdempotencyKey("u", "c", b); k == kBase {
			t.Errorf("setting %s alone did not change the key", name)
		}
	}
}

func TestGitHubIssueBuilders_MatchSharedParityFixture(t *testing.T) {
	raw, err := os.ReadFile(githubIssueParityFile)
	if errors.Is(err, fs.ErrNotExist) {
		if _, modErr := os.Stat("../../../../../entity-service/go.mod"); modErr == nil {
			t.Fatalf("%s not found, but entity-service is in this checkout", githubIssueParityFile)
		}
		t.Skipf("%s not found and no entity-service in this checkout", githubIssueParityFile)
	}
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Cases []struct {
			Name         string                 `json:"name"`
			Request      caseGitHubIssueRequest `json:"request"`
			ProductLabel string                 `json:"productLabel"`
			Footer       struct {
				Product    string `json:"product"`
				Number     string `json:"number"`
				InternalID string `json:"internalId"`
				Team       string `json:"team"`
				OpenedBy   string `json:"openedBy"`
			} `json:"footer"`
			WantLabels []string `json:"wantLabels"`
			WantBody   string   `json:"wantBody"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	if len(fixture.Cases) == 0 {
		t.Fatal("no parity cases")
	}
	for _, c := range fixture.Cases {
		t.Run(c.Name, func(t *testing.T) {
			req := c.Request.scopedToIssueType()
			ctx := caseGitHubIssueContext{Product: c.Footer.Product, Number: c.Footer.Number, InternalID: c.Footer.InternalID, Team: c.Footer.Team, OpenedBy: c.Footer.OpenedBy}
			if got := buildGitHubIssueLabels(c.ProductLabel, req); !slices.Equal(got, c.WantLabels) {
				t.Errorf("labels = %q, want %q", got, c.WantLabels)
			}
			if got := buildGitHubIssueBody(req, c.ProductLabel, ctx); got != c.WantBody {
				t.Errorf("body = %q, want %q", got, c.WantBody)
			}
		})
	}
}
