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
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/entity"
	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/middleware"
)

type createIssueCall struct {
	orgName, owner, repo, title, body string
	labels                            []string
	// ctxErr and hasDeadline are the state of the context CreateGitIssue received, read
	// at the time of the call.
	ctxErr      error
	hasDeadline bool
}

type mockEngineeringClient struct {
	calls []createIssueCall
	issue entity.GitHubIssue
	err   error
}

func (m *mockEngineeringClient) CreateGitIssue(ctx context.Context, orgName, owner, repoName, title, body string, labels []string) (entity.GitHubIssue, error) {
	_, hasDeadline := ctx.Deadline()
	m.calls = append(m.calls, createIssueCall{orgName, owner, repoName, title, body, labels, ctx.Err(), hasDeadline})
	return m.issue, m.err
}

// infoBlock is the footer as the earlier Git issues carry it: all seven lines, in this order,
// a value that is not known written as "undefined", the word the earlier issues carry there.
func infoBlock(product, updateLevel, caseID, caseNumber, publicIssue, team, openedBy string) string {
	dash := func(v string) string {
		if v == "" {
			return "undefined"
		}
		return v
	}
	return "Product : " + dash(product) +
		"\nUpdate level : " + dash(updateLevel) +
		"\nWSO2 case id : " + dash(caseID) +
		"\nCase number : " + dash(caseNumber) +
		"\nPublic Git Issue : " + dash(publicIssue) +
		"\nABT Team : " + dash(team) +
		"\nOpened by : " + dash(openedBy)
}

// TestCreateCaseGithubIssue_ViaEngineering covers filing through the engineering service:
// the repository comes from the product mapping, and the body and labels are built from the
// request (the optional sections, then the fixed footer). It also covers the request checks
// and how upstream failures are mapped.
func TestCreateCaseGithubIssue_ViaEngineering(t *testing.T) {
	const caseID = "11111111-1111-1111-1111-111111111111"

	post := func(t *testing.T, h *CaseHandler, body string) *httptest.ResponseRecorder {
		t.Helper()
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+caseID+"/github-issues", strings.NewReader(body)))
		r.SetPathValue("id", caseID)
		w := httptest.NewRecorder()
		h.CreateCaseGithubIssue(w, r)
		return w
	}
	newHandler := func(eng *mockEngineeringClient, entityClient *mockEntityCaseClient) *CaseHandler {
		if entityClient.getCaseFn == nil {
			entityClient.getCaseFn = func(context.Context, string) ([]byte, error) {
				return []byte(`{"deployedProduct":{"product":{"name":"Alpha"}}}`), nil
			}
		}
		if entityClient.getProductRepoMappingFn == nil {
			entityClient.getProductRepoMappingFn = func(context.Context, string) ([]byte, error) {
				return []byte(`{"productName":"Alpha","owner":"example-org","repository":"alpha-repo","githubLabel":"Alpha"}`), nil
			}
		}
		return NewCaseHandler(entityClient).WithEngineeringClient(eng)
	}
	const base = `"title":"Crash on startup","description":"It fails.","repoOverride":{"owner":"example-org","repo":"alpha-repo"}`

	t.Run("creates the issue through the engineering service, not the entity service", func(t *testing.T) {
		eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 42}}
		entityCalled := false
		entityClient := &mockEntityCaseClient{
			createCaseGithubIssueFn: func(context.Context, string, []byte) ([]byte, error) {
				entityCalled = true
				return nil, nil
			},
		}
		w := post(t, newHandler(eng, entityClient), "{"+base+"}")

		assertStatus(t, w, http.StatusCreated)
		if entityCalled {
			t.Error("the entity service's CreateCaseGithubIssue was called; it must be bypassed")
		}
		if len(eng.calls) != 1 {
			t.Fatalf("CreateGitIssue calls = %d, want 1", len(eng.calls))
		}
		c := eng.calls[0]
		wantBody := "It fails.\n\n" + infoBlock("Alpha", "", "", "", "", "", testUser.Email)
		if c.orgName != "example-org" || c.owner != "example-org" || c.repo != "alpha-repo" || c.title != "Crash on startup" || c.body != wantBody {
			t.Errorf("call = %+v", c)
		}
		if !slices.Equal(c.labels, []string{"Origin/CS", "Alpha"}) {
			t.Errorf("labels = %v, want Origin/CS and the repo option's own label", c.labels)
		}
		type resp struct {
			Message string `json:"message"`
			Issue   struct {
				URL    string `json:"url"`
				Number int    `json:"number"`
				Repo   string `json:"repo"`
			} `json:"issue"`
		}
		got := decodeJSON[resp](t, w)
		if got.Issue.Number != 42 || got.Issue.Repo != "example-org/alpha-repo" || got.Issue.URL != "https://github.com/example-org/alpha-repo/issues/42" {
			t.Errorf("response = %+v", got)
		}
	})

	t.Run("writes the issue URL back onto the case", func(t *testing.T) {
		eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 42}}
		var note []byte
		entityClient := &mockEntityCaseClient{
			createCaseCommentFn: func(_ context.Context, id string, body []byte) ([]byte, error) {
				if id != caseID {
					t.Errorf("work note case = %s, want %s", id, caseID)
				}
				note = body
				return []byte(`{}`), nil
			},
		}
		w := post(t, newHandler(eng, entityClient), "{"+base+"}")
		assertStatus(t, w, http.StatusCreated)
		if !strings.Contains(string(note), `"type":"work_note"`) || !strings.Contains(string(note), "https://github.com/example-org/alpha-repo/issues/42") {
			t.Errorf("work note = %s", note)
		}
	})

	t.Run("files in the mapped repository and ignores repoOverride", func(t *testing.T) {
		eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 1}}
		w := post(t, newHandler(eng, &mockEntityCaseClient{}), `{"title":"t","description":"d","repoOverride":{"owner":"someone-else","repo":"not-the-mapped-repo"}}`)
		assertStatus(t, w, http.StatusCreated)
		if len(eng.calls) != 1 || eng.calls[0].owner != "example-org" || eng.calls[0].repo != "alpha-repo" {
			t.Errorf("calls = %+v, want the mapping, not the request body", eng.calls)
		}
	})

	t.Run("builds the body and labels from the optional fields", func(t *testing.T) {
		eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 1}}
		w := post(t, newHandler(eng, &mockEntityCaseClient{}), "{"+base+`,"updateLevel":"U12","publicIssueUrl":"https://example.com/i/1","hotFixRequired":true,"regression":true,"reason":"migration","onboardingInProgress":true,"issueTypeLabel":"Type/Discussion","priorityLevel":"Priority/High"}`)
		assertStatus(t, w, http.StatusCreated)
		c := eng.calls[0]
		wantBody := "It fails.\n\nHotfix Required : Yes\n\n" + infoBlock("Alpha", "U12", "", "", "https://example.com/i/1", "", testUser.Email)
		if c.body != wantBody {
			t.Errorf("body = %q, want %q", c.body, wantBody)
		}
		if want := []string{"Origin/CS", "Alpha", "Type/Incident", "Priority/High(P1)", "Require/Hotfix", "regression", "Affected/Migration", "Affected/Onboarding"}; !slices.Equal(c.labels, want) {
			t.Errorf("labels = %v, want %v", c.labels, want)
		}
	})

	t.Run("writes the new optional fields between the description and the footer, and adds no label for them", func(t *testing.T) {
		eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 1}}
		w := post(t, newHandler(eng, &mockEntityCaseClient{}), "{"+base+`,"issueTypeLabel":"Type/Discussion","priorityLevel":"Priority/Immediate(P0)","priorityJustification":"  Go-live on Friday\nis blocked  ","reproducingSteps":"1. Log in\n2. Request a token","hotFixRequired":true,"hotFixReason":"Customer-Requested Hotfix","relatedInternalIssues":"example/internal#12\nexample/internal#13"}`)
		assertStatus(t, w, http.StatusCreated)
		c := eng.calls[0]
		wantBody := "It fails." +
			"\n\nReproducing Steps :\n1. Log in\n2. Request a token" +
			"\n\nPriority Justification : Go-live on Friday is blocked" +
			"\n\nHotfix Required : Yes\nHotfix Reason : Customer-Requested Hotfix" +
			"\n\nRelated Internal Issue(s) :\nexample/internal#12\nexample/internal#13" +
			"\n\n" + infoBlock("Alpha", "", "", "", "", "", testUser.Email)
		if c.body != wantBody {
			t.Errorf("body = %q, want %q", c.body, wantBody)
		}
		if want := []string{"Origin/CS", "Alpha", "Type/Incident", "Priority/Immediate(P0)", "Require/Hotfix"}; !slices.Equal(c.labels, want) {
			t.Errorf("labels = %v, want %v", c.labels, want)
		}
	})

	t.Run("files a Patch with its own fields and labels, and no priority", func(t *testing.T) {
		eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 1}}
		w := post(t, newHandler(eng, &mockEntityCaseClient{}), "{"+base+`,"issueTypeLabel":"Type/Patch","updateLevel":"U12","publicIssueUrl":"https://example.com/i/1","reproducingSteps":"1. Log in","hotFixRequired":true,"hotFixReason":"Customer-Requested Hotfix","regression":true,"reason":"migration","priorityLevel":"Priority/High(P1)","priorityJustification":"Urgent","relatedInternalIssues":"example/internal#12"}`)
		assertStatus(t, w, http.StatusCreated)
		c := eng.calls[0]
		wantBody := "It fails." +
			"\n\nReproducing Steps :\n1. Log in" +
			"\n\nHotfix Required : Yes\nHotfix Reason : Customer-Requested Hotfix" +
			"\n\n" + infoBlock("Alpha", "U12", "", "", "https://example.com/i/1", "", testUser.Email)
		if c.body != wantBody {
			t.Errorf("body = %q, want %q", c.body, wantBody)
		}
		if want := []string{"Origin/CS", "Alpha", "Type/Patch", "Require/Hotfix", "regression", "Affected/Migration"}; !slices.Equal(c.labels, want) {
			t.Errorf("labels = %v, want %v", c.labels, want)
		}
	})

	t.Run("footer-like lines in the free-text sections are kept as typed, and the real footer is still last", func(t *testing.T) {
		eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 1}}
		entityClient := &mockEntityCaseClient{
			getCaseFn: func(context.Context, string) ([]byte, error) {
				return []byte(`{"number":"CS0000001","deployedProduct":{"product":{"name":"Alpha"}}}`), nil
			},
		}
		const forgedSteps = "Opened by : someone.else@example.com\nABT Team : Not The Team"
		const forgedIssues = "Case number : CS9999999\nWSO2 case id : FORGED-1"
		w := post(t, newHandler(eng, entityClient), "{"+base+`,"reproducingSteps":"`+strings.ReplaceAll(forgedSteps, "\n", `\n`)+`","relatedInternalIssues":"`+strings.ReplaceAll(forgedIssues, "\n", `\n`)+`"}`)
		assertStatus(t, w, http.StatusCreated)
		got := eng.calls[0].body
		footer := infoBlock("Alpha", "", "", "CS0000001", "", "", testUser.Email)
		if !strings.HasSuffix(got, "\n\n"+footer) {
			t.Errorf("body = %q, want it to end with the info block %q", got, footer)
		}
		for _, forged := range []string{forgedSteps, forgedIssues} {
			i := strings.Index(got, forged)
			if i < 0 {
				t.Errorf("body = %q, want the free text %q kept as typed", got, forged)
				continue
			}
			if i > strings.LastIndex(got, footer) {
				t.Errorf("body = %q: %q comes after the real footer", got, forged)
			}
		}
		// For every label the forged text repeats, the last line carrying it is the footer's own.
		footerStart := len(got) - len(footer)
		for _, label := range []string{"Opened by :", "ABT Team :", "Case number :", "WSO2 case id :"} {
			if i := strings.LastIndex(got, label); i < footerStart {
				t.Errorf("body = %q: the last %q is at %d, before the footer at %d", got, label, i, footerStart)
			}
		}
	})

	t.Run("a P2 carries its justification", func(t *testing.T) {
		eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 1}}
		w := post(t, newHandler(eng, &mockEntityCaseClient{}), "{"+base+`,"issueTypeLabel":"Type/Discussion","priorityLevel":"Priority/Medium(P2)","priorityJustification":"Blocks a customer upgrade"}`)
		assertStatus(t, w, http.StatusCreated)
		if want := "It fails.\n\nPriority Justification : Blocks a customer upgrade"; !strings.HasPrefix(eng.calls[0].body, want) {
			t.Errorf("body = %q, want it to start with %q", eng.calls[0].body, want)
		}
	})

	t.Run("a justification sent with a P3, or a hotfix reason without a hotfix, is not written", func(t *testing.T) {
		for _, priority := range []string{"Priority/Low(P3)"} {
			eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 1}}
			w := post(t, newHandler(eng, &mockEntityCaseClient{}), "{"+base+`,"issueTypeLabel":"Type/Discussion","priorityLevel":"`+priority+`","priorityJustification":"anything","hotFixReason":"anything"}`)
			assertStatus(t, w, http.StatusCreated)
			if want := "It fails.\n\n" + infoBlock("Alpha", "", "", "", "", "", testUser.Email); eng.calls[0].body != want {
				t.Errorf("%s: body = %q, want %q", priority, eng.calls[0].body, want)
			}
		}
	})

	t.Run("refuses a hotfix reason that is not one of the options", func(t *testing.T) {
		eng := &mockEngineeringClient{}
		w := post(t, newHandler(eng, &mockEntityCaseClient{}), "{"+base+`,"hotFixRequired":true,"hotFixReason":"Because"}`)
		assertStatus(t, w, http.StatusBadRequest)
		if len(eng.calls) != 0 {
			t.Errorf("CreateGitIssue was called %d times, want none", len(eng.calls))
		}
	})

	t.Run("patch adds its labels and discussion is what carries priority", func(t *testing.T) {
		eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 1}}
		post(t, newHandler(eng, &mockEntityCaseClient{}), "{"+base+`,"issueTypeLabel":"Type/Patch","priorityLevel":"Priority/High","regression":true}`)
		post(t, newHandler(eng, &mockEntityCaseClient{}), "{"+base+`,"issueTypeLabel":"Type/Discussion","priorityLevel":"Priority/Immediate"}`)
		post(t, newHandler(eng, &mockEntityCaseClient{}), "{"+base+`,"issueTypeLabel":"Type/Discussion","priorityLevel":"Priority/Low(P3)"}`)
		if want := []string{"Origin/CS", "Alpha", "Type/Patch", "regression"}; !slices.Equal(eng.calls[0].labels, want) {
			t.Errorf("labels = %v, want %v", eng.calls[0].labels, want)
		}
		if want := []string{"Origin/CS", "Alpha", "Type/Incident", "Priority/Immediate(P0)"}; !slices.Equal(eng.calls[1].labels, want) {
			t.Errorf("labels = %v, want %v", eng.calls[1].labels, want)
		}
		if want := []string{"Origin/CS", "Alpha", "Type/Incident", "Priority/Low(P3)"}; !slices.Equal(eng.calls[2].labels, want) {
			t.Errorf("labels = %v, want %v", eng.calls[2].labels, want)
		}
	})

	t.Run("a priority label from an older webapp is filed as sent, without its justification", func(t *testing.T) {
		eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 1}}
		w := post(t, newHandler(eng, &mockEntityCaseClient{}), "{"+base+`,"issueTypeLabel":"Type/Discussion","priorityLevel":"Priority/Critical(P1)","priorityJustification":"Go-Live / Deployment Blocker"}`)
		assertStatus(t, w, http.StatusCreated)
		if want := []string{"Origin/CS", "Alpha", "Type/Incident", "Priority/Critical(P1)"}; !slices.Equal(eng.calls[0].labels, want) {
			t.Errorf("labels = %v, want %v", eng.calls[0].labels, want)
		}
		if want := "It fails.\n\n" + infoBlock("Alpha", "", "", "", "", "", testUser.Email); eng.calls[0].body != want {
			t.Errorf("body = %q, want %q", eng.calls[0].body, want)
		}
	})

	t.Run("the fixed info block carries the case's own fields, undefined for what the form left blank", func(t *testing.T) {
		eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 1}}
		entityClient := &mockEntityCaseClient{
			getCaseFn: func(context.Context, string) ([]byte, error) {
				return []byte(`{
					"number":"CS0000001",
					"internalId":"ACME-1",
					"assignedTeam":{"id":"t9","name":"Support Group"},
					"account":{"id":"a1","name":"Acme","creTeam":{"id":"t1","name":"Falcon"},"sreTeam":{"id":"t2","name":"Osprey"}},
					"createdBy":{"email":"customer@customer.example","name":"Test Customer"},
					"deployedProduct":{"displayName":"Alpha 1.2.3","product":{"name":"Alpha"}}
				}`), nil
			},
		}
		post(t, newHandler(eng, entityClient), "{"+base+`,"updateLevel":"86"}`)
		// Opened By is the engineer filing the issue (the signed-in user), never the
		// case's createdBy, which is the customer who raised it. ABT Team is the
		// account's CRE team, not the case's assignedTeam or the SRE team, and Product
		// is the deployed product's own label, which carries the version.
		wantBody := "It fails.\n\n" + infoBlock("Alpha 1.2.3", "86", "ACME-1", "CS0000001", "", "Falcon", testUser.Email)
		if got := eng.calls[0].body; got != wantBody {
			t.Errorf("body = %q, want %q", got, wantBody)
		}
		for _, leaked := range []string{"customer@customer.example", "Support Group", "Osprey"} {
			if strings.Contains(eng.calls[0].body, leaked) {
				t.Errorf("body = %q, must not carry %q", eng.calls[0].body, leaked)
			}
		}
		want := []string{"Origin/CS", "Alpha"}
		if !slices.Equal(eng.calls[0].labels, want) {
			t.Errorf("labels = %v, want %v -- the update level must never appear as a label", eng.calls[0].labels, want)
		}
	})

	// A case as the portal reads it for the Git issue form: a deployed product whose label
	// carries the version, on a deployment, under an account with a CRE team.
	const isCase = `{
		"number":"CS0378654",
		"internalId":"MPASUB-231",
		"account":{"id":"a1","name":"Acme","creTeam":{"id":"t1","name":"Sirius"}},
		"deployment":{"id":"d1111111-1111-1111-1111-111111111111","name":"Production"},
		"deployedProduct":{"id":"dd111111-1111-1111-1111-111111111111","displayName":"WSO2 Identity Server 6.1.0","product":{"name":"WSO2 Identity Server"}}
	}`
	isMapping := func(context.Context, string) ([]byte, error) {
		return []byte(`{"productName":"WSO2 Identity Server","owner":"example-org","repository":"is-repo","githubLabel":"product/is"}`), nil
	}
	// deployed-product search results: other products on the deployment, then the case's own
	const isProducts = `{"deployedProducts":[
		{"id":"ee111111-1111-1111-1111-111111111111","product":{"abbreviation":"wso2am"},"version":{"name":"4.1.0"}},
		{"id":"DD111111111111111111111111111111","product":{"abbreviation":"wso2is"},"version":{"name":"6.1.0"}}
	],"hasMore":false}`
	fileIsCase := func(t *testing.T, search func(context.Context, []byte) ([]byte, error)) (*mockEngineeringClient, *httptest.ResponseRecorder) {
		t.Helper()
		eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 1}}
		entityClient := &mockEntityCaseClient{
			getCaseFn:                func(context.Context, string) ([]byte, error) { return []byte(isCase), nil },
			getProductRepoMappingFn:  isMapping,
			searchDeployedProductsFn: search,
		}
		return eng, post(t, newHandler(eng, entityClient), "{"+base+`,"updateLevel":"295"}`)
	}
	fallbackBody := "It fails.\n\n" + infoBlock("WSO2 Identity Server 6.1.0", "295", "MPASUB-231", "CS0378654", "", "Sirius", testUser.Email)

	t.Run("a case's product is its abbreviation and version, with the CRE team, while the repository label stays a label", func(t *testing.T) {
		var searched []byte
		eng, w := fileIsCase(t, func(_ context.Context, body []byte) ([]byte, error) {
			searched = body
			return []byte(isProducts), nil
		})
		assertStatus(t, w, http.StatusCreated)
		wantBody := "It fails.\n\n" + infoBlock("wso2is-6.1.0", "295", "MPASUB-231", "CS0378654", "", "Sirius", testUser.Email)
		if got := eng.calls[0].body; got != wantBody {
			t.Errorf("body = %q, want %q", got, wantBody)
		}
		if want := []string{"Origin/CS", "product/is"}; !slices.Equal(eng.calls[0].labels, want) {
			t.Errorf("labels = %v, want %v -- the repository's GitHub label still goes on as a label", eng.calls[0].labels, want)
		}
		if !strings.Contains(string(searched), `"deploymentIds":["d1111111-1111-1111-1111-111111111111"]`) {
			t.Errorf("search body = %s, want the case's deployment", searched)
		}
	})

	t.Run("a failed product lookup keeps the deployed product's label and still files the issue", func(t *testing.T) {
		eng, w := fileIsCase(t, func(context.Context, []byte) ([]byte, error) { return nil, errors.New("entity down") })
		assertStatus(t, w, http.StatusCreated)
		if got := eng.calls[0].body; got != fallbackBody {
			t.Errorf("body = %q, want %q", got, fallbackBody)
		}
	})

	t.Run("a product lookup that hangs cannot hold the filing back", func(t *testing.T) {
		old := deployedProductLookupTimeout
		deployedProductLookupTimeout = 50 * time.Millisecond
		t.Cleanup(func() { deployedProductLookupTimeout = old })
		started := time.Now()
		eng, w := fileIsCase(t, func(ctx context.Context, _ []byte) ([]byte, error) {
			<-ctx.Done()
			return nil, ctx.Err()
		})
		assertStatus(t, w, http.StatusCreated)
		if took := time.Since(started); took > 2*time.Second {
			t.Errorf("filing took %v, want it bounded by the lookup timeout", took)
		}
		// The filing call must get the request's own context, not the lookup's timed-out one.
		if c := eng.calls[0]; c.ctxErr != nil || c.hasDeadline {
			t.Errorf("CreateGitIssue context: err=%v deadline=%v, want a live context with no deadline", c.ctxErr, c.hasDeadline)
		}
		if got := eng.calls[0].body; got != fallbackBody {
			t.Errorf("body = %q, want %q", got, fallbackBody)
		}
	})

	t.Run("a deployed product missing its abbreviation or version, or not on the deployment, keeps the label", func(t *testing.T) {
		for name, products := range map[string]string{
			"no abbreviation": `{"deployedProducts":[{"id":"dd111111-1111-1111-1111-111111111111","product":{},"version":{"name":"6.1.0"}}],"hasMore":false}`,
			"blank version":   `{"deployedProducts":[{"id":"dd111111-1111-1111-1111-111111111111","product":{"abbreviation":"wso2is"},"version":{"name":" "}}],"hasMore":false}`,
			"no version":      `{"deployedProducts":[{"id":"dd111111-1111-1111-1111-111111111111","product":{"abbreviation":"wso2is"}}],"hasMore":false}`,
			"not listed":      `{"deployedProducts":[{"id":"ee111111-1111-1111-1111-111111111111","product":{"abbreviation":"wso2am"},"version":{"name":"4.1.0"}}],"hasMore":false}`,
			"not json":        `<html>`,
		} {
			eng, w := fileIsCase(t, func(context.Context, []byte) ([]byte, error) { return []byte(products), nil })
			assertStatus(t, w, http.StatusCreated)
			if got := eng.calls[0].body; got != fallbackBody {
				t.Errorf("%s: body = %q, want %q", name, got, fallbackBody)
			}
		}
	})

	t.Run("the case's deployed product is found on a later page of the deployment's products", func(t *testing.T) {
		var offsets []string
		eng, w := fileIsCase(t, func(_ context.Context, body []byte) ([]byte, error) {
			offsets = append(offsets, string(body))
			if strings.Contains(string(body), `"offset":0`) {
				return []byte(`{"deployedProducts":[{"id":"ee111111-1111-1111-1111-111111111111","product":{"abbreviation":"wso2am"},"version":{"name":"4.1.0"}}],"hasMore":true}`), nil
			}
			return []byte(isProducts), nil
		})
		assertStatus(t, w, http.StatusCreated)
		if !strings.Contains(eng.calls[0].body, "Product : wso2is-6.1.0\n") {
			t.Errorf("body = %q, want the abbreviation and version from the second page", eng.calls[0].body)
		}
		if len(offsets) != 2 {
			t.Errorf("searches = %d, want 2 (one per page)", len(offsets))
		} else if !strings.Contains(offsets[1], `"offset":50`) || !strings.Contains(offsets[1], `"limit":50`) {
			t.Errorf("second search = %s, want offset 50 and limit 50", offsets[1])
		}
	})

	t.Run("the walk stops after the page limit when the entity service always says there is more", func(t *testing.T) {
		searches := 0
		eng, w := fileIsCase(t, func(context.Context, []byte) ([]byte, error) {
			searches++
			return []byte(`{"deployedProducts":[{"id":"ee111111-1111-1111-1111-111111111111","product":{"abbreviation":"wso2am"},"version":{"name":"4.1.0"}}],"hasMore":true}`), nil
		})
		assertStatus(t, w, http.StatusCreated)
		if searches != deployedProductLookupMaxPages {
			t.Errorf("searches = %d, want %d (the page limit)", searches, deployedProductLookupMaxPages)
		}
		if got := eng.calls[0].body; got != fallbackBody {
			t.Errorf("body = %q, want %q", got, fallbackBody)
		}
	})

	t.Run("an empty page ends the walk even when it says there is more", func(t *testing.T) {
		searches := 0
		eng, w := fileIsCase(t, func(context.Context, []byte) ([]byte, error) {
			searches++
			return []byte(`{"deployedProducts":[],"hasMore":true}`), nil
		})
		assertStatus(t, w, http.StatusCreated)
		if searches != 1 {
			t.Errorf("searches = %d, want 1", searches)
		}
		if got := eng.calls[0].body; got != fallbackBody {
			t.Errorf("body = %q, want %q", got, fallbackBody)
		}
	})

	t.Run("a case naming only one of its deployment and deployed product makes no lookup", func(t *testing.T) {
		for name, caseJSON := range map[string]string{
			"deployment but no deployed product id": `{"deployment":{"id":"d1111111-1111-1111-1111-111111111111"},"deployedProduct":{"id":null,"displayName":"Alpha 1.2.3","product":{"name":"Alpha"}}}`,
			"deployed product id but no deployment": `{"deployedProduct":{"id":"dd111111-1111-1111-1111-111111111111","displayName":"Alpha 1.2.3","product":{"name":"Alpha"}}}`,
			"blank deployment id":                   `{"deployment":{"id":"  "},"deployedProduct":{"id":"dd111111-1111-1111-1111-111111111111","displayName":"Alpha 1.2.3","product":{"name":"Alpha"}}}`,
		} {
			eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 1}}
			entityClient := &mockEntityCaseClient{
				getCaseFn: func(context.Context, string) ([]byte, error) { return []byte(caseJSON), nil },
				searchDeployedProductsFn: func(context.Context, []byte) ([]byte, error) {
					t.Errorf("%s: the deployed product lookup ran", name)
					return nil, nil
				},
			}
			assertStatus(t, post(t, newHandler(eng, entityClient), "{"+base+"}"), http.StatusCreated)
			if got := eng.calls[0].body; !strings.Contains(got, "Product : Alpha 1.2.3") {
				t.Errorf("%s: body = %q, want the display name", name, got)
			}
		}
	})

	t.Run("with no display name the Product is the catalogue name, not the repository label", func(t *testing.T) {
		eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 1}}
		entityClient := &mockEntityCaseClient{
			getCaseFn: func(context.Context, string) ([]byte, error) {
				return []byte(`{"deployedProduct":{"product":{"name":"Gamma Server"}}}`), nil
			},
			getProductRepoMappingFn: func(context.Context, string) ([]byte, error) {
				return []byte(`{"productName":"Gamma Server","owner":"example-org","repository":"g-repo","githubLabel":"product/g"}`), nil
			},
		}
		assertStatus(t, post(t, newHandler(eng, entityClient), "{"+base+"}"), http.StatusCreated)
		if want := "It fails.\n\n" + infoBlock("Gamma Server", "", "", "", "", "", testUser.Email); eng.calls[0].body != want {
			t.Errorf("body = %q, want %q", eng.calls[0].body, want)
		}
		if want := []string{"Origin/CS", "product/g"}; !slices.Equal(eng.calls[0].labels, want) {
			t.Errorf("labels = %v, want %v", eng.calls[0].labels, want)
		}
	})

	t.Run("a value holding a newline stays on its own footer line", func(t *testing.T) {
		eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 1}}
		entityClient := &mockEntityCaseClient{
			getCaseFn: func(context.Context, string) ([]byte, error) {
				return []byte(`{
					"internalId":"ACME-1",
					"account":{"creTeam":{"name":"Falcon\nOpened By : evil@example.com"}},
					"deployedProduct":{"displayName":"Alpha\n1.2.3","product":{"name":"Alpha"}}
				}`), nil
			},
		}
		post(t, newHandler(eng, entityClient), "{"+base+`,"updateLevel":"86\r\nABT Team : evil"}`)
		for _, l := range strings.Split(eng.calls[0].body, "\n") {
			if strings.HasPrefix(l, "Opened by : evil") || strings.HasPrefix(l, "ABT Team : evil") {
				t.Errorf("body = %q: a value started a footer line of its own: %q", eng.calls[0].body, l)
			}
		}
		if !strings.HasSuffix(eng.calls[0].body, "Opened by : "+testUser.Email) {
			t.Errorf("body = %q, want it to end with the real Opened by line", eng.calls[0].body)
		}
		// Nothing but the seven footer lines: the description is only "It fails.", then a blank line.
		if got := strings.Count(eng.calls[0].body, "\n"); got != 1+7 {
			t.Errorf("body = %q has %d line breaks, want 8 (description, blank line, seven footer lines)", eng.calls[0].body, got)
		}
	})

	t.Run("a case with no deployment or deployed product makes no lookup", func(t *testing.T) {
		eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 1}}
		entityClient := &mockEntityCaseClient{
			getCaseFn: func(context.Context, string) ([]byte, error) {
				return []byte(`{"deployedProduct":{"product":{"name":"Alpha"}}}`), nil
			},
			searchDeployedProductsFn: func(context.Context, []byte) ([]byte, error) {
				t.Error("the deployed product lookup ran for a case that names no deployment")
				return nil, nil
			},
		}
		w := post(t, newHandler(eng, entityClient), "{"+base+"}")
		assertStatus(t, w, http.StatusCreated)
	})

	t.Run("an account with no CRE team keeps the case's assigned team as the ABT Team, never the SRE team", func(t *testing.T) {
		eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 1}}
		entityClient := &mockEntityCaseClient{
			getCaseFn: func(context.Context, string) ([]byte, error) {
				return []byte(`{
					"assignedTeam":{"id":"t9","name":"Support Group"},
					"account":{"id":"a1","name":"Acme","sreTeam":{"id":"t2","name":"Osprey"}},
					"deployedProduct":{"product":{"name":"Alpha"}}
				}`), nil
			},
		}
		post(t, newHandler(eng, entityClient), "{"+base+"}")
		got := eng.calls[0].body
		if !strings.Contains(got, "ABT Team : Support Group") || strings.Contains(got, "Osprey") {
			t.Errorf("body = %q, want the assigned team as ABT Team (what the line carried before) and no SRE team", got)
		}
	})

	t.Run("a case with neither a CRE team nor an assigned team has undefined for the ABT Team", func(t *testing.T) {
		eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 1}}
		entityClient := &mockEntityCaseClient{
			getCaseFn: func(context.Context, string) ([]byte, error) {
				return []byte(`{"account":{"id":"a1","creTeam":null},"deployedProduct":{"product":{"name":"Alpha"}}}`), nil
			},
		}
		post(t, newHandler(eng, entityClient), "{"+base+"}")
		if got := eng.calls[0].body; !strings.Contains(got, "\nABT Team : undefined\n") {
			t.Errorf("body = %q, want the ABT Team line kept, with undefined", got)
		}
	})

	t.Run("an account of an unexpected shape costs only the team line, not the case number or id", func(t *testing.T) {
		eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 1}}
		entityClient := &mockEntityCaseClient{
			getCaseFn: func(context.Context, string) ([]byte, error) {
				return []byte(`{"number":"CS0000009","internalId":"ACME-9","account":"not-an-object","deployedProduct":{"product":{"name":"Alpha"}}}`), nil
			},
		}
		w := post(t, newHandler(eng, entityClient), "{"+base+"}")
		assertStatus(t, w, http.StatusCreated)
		want := "It fails.\n\n" + infoBlock("Alpha", "", "ACME-9", "CS0000009", "", "", testUser.Email)
		if got := eng.calls[0].body; got != want {
			t.Errorf("body = %q, want %q", got, want)
		}
	})

	t.Run("the info block is the footer, after the description and the hotfix line, even when the description quotes its own Opened by", func(t *testing.T) {
		eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 1}}
		entityClient := &mockEntityCaseClient{
			getCaseFn: func(context.Context, string) ([]byte, error) {
				return []byte(`{"number":"CS0000001","deployedProduct":{"product":{"name":"Alpha"}}}`), nil
			},
		}
		const quoted = "Opened by : someone.else@example.com"
		post(t, newHandler(eng, entityClient), `{"title":"t","description":"`+quoted+`","hotFixRequired":true,"publicIssueUrl":"https://example.com/i/1"}`)
		got := eng.calls[0].body
		footer := infoBlock("Alpha", "", "", "CS0000001", "https://example.com/i/1", "", testUser.Email)
		if !strings.HasSuffix(got, "\n\n"+footer) {
			t.Errorf("body = %q, want it to end with the info block %q", got, footer)
		}
		if i, j := strings.Index(got, "Hotfix Required : Yes"), strings.Index(got, footer); i < 0 || i > j {
			t.Errorf("body = %q, want the hotfix line before the info block", got)
		}
		if !strings.HasPrefix(got, quoted) {
			t.Errorf("body = %q, want it to open with the description", got)
		}
		if strings.LastIndex(got, "Opened") < strings.LastIndex(got, quoted) {
			t.Errorf("body = %q: the quoted line comes after the info block's own Opened By", got)
		}
	})

	t.Run("a case missing its team writes undefined for that line instead of dropping it or leaving it empty", func(t *testing.T) {
		eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 1}}
		entityClient := &mockEntityCaseClient{
			getCaseFn: func(context.Context, string) ([]byte, error) {
				return []byte(`{"number":"CS0000001","deployedProduct":{"product":{"name":"Alpha"}}}`), nil
			},
		}
		post(t, newHandler(eng, entityClient), "{"+base+"}")
		wantBody := "It fails.\n\n" + infoBlock("Alpha", "", "", "CS0000001", "", "", testUser.Email)
		if got := eng.calls[0].body; got != wantBody {
			t.Errorf("body = %q, want %q", got, wantBody)
		}
	})

	t.Run("a token with no email writes undefined for Opened by rather than falling back to the case creator", func(t *testing.T) {
		eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 1}}
		entityClient := &mockEntityCaseClient{
			getCaseFn: func(context.Context, string) ([]byte, error) {
				return []byte(`{
					"number":"CS0000001",
					"createdBy":{"email":"customer@customer.example"},
					"deployedProduct":{"product":{"name":"Alpha"}}
				}`), nil
			},
		}
		h := newHandler(eng, entityClient)
		noEmail := *testUser
		noEmail.Email = "  "
		r := httptest.NewRequest(http.MethodPost, "/cases/"+caseID+"/github-issues", strings.NewReader("{"+base+"}"))
		r = r.WithContext(middleware.WithUserInfo(r.Context(), &noEmail))
		r.SetPathValue("id", caseID)
		w := httptest.NewRecorder()
		h.CreateCaseGithubIssue(w, r)

		assertStatus(t, w, http.StatusCreated)
		wantBody := "It fails.\n\n" + infoBlock("Alpha", "", "", "CS0000001", "", "", "")
		if got := eng.calls[0].body; got != wantBody {
			t.Errorf("body = %q, want %q", got, wantBody)
		}
	})

	t.Run("an empty mapping label falls back to the case's own product name for the Product line", func(t *testing.T) {
		eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 1}}
		entityClient := &mockEntityCaseClient{
			getCaseFn: func(context.Context, string) ([]byte, error) {
				return []byte(`{"deployedProduct":{"product":{"name":"Beta"}}}`), nil
			},
			getProductRepoMappingFn: func(context.Context, string) ([]byte, error) {
				return []byte(`{"productName":"Beta","owner":"example-org","repository":"alpha-repo","githubLabel":""}`), nil
			},
		}
		post(t, newHandler(eng, entityClient), "{"+base+"}")
		wantBody := "It fails.\n\n" + infoBlock("Beta", "", "", "", "", "", testUser.Email)
		if got := eng.calls[0].body; got != wantBody {
			t.Errorf("body = %q, want %q", got, wantBody)
		}
		// The empty label must not become a GitHub label either -- buildGitHubIssueLabels
		// is unaffected by this fallback, which is body-only.
		if want := []string{"Origin/CS"}; !slices.Equal(eng.calls[0].labels, want) {
			t.Errorf("labels = %v, want %v", eng.calls[0].labels, want)
		}
	})

	t.Run("a priority string in the update level is not applied as a label", func(t *testing.T) {
		eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 1}}
		post(t, newHandler(eng, &mockEntityCaseClient{}), "{"+base+`,"issueTypeLabel":"Type/Patch","updateLevel":"Priority/Critical"}`)
		if want := []string{"Origin/CS", "Alpha", "Type/Patch"}; !slices.Equal(eng.calls[0].labels, want) {
			t.Errorf("labels = %v, want %v", eng.calls[0].labels, want)
		}
	})

	t.Run("rejects a bad request before touching any service", func(t *testing.T) {
		tests := []struct {
			name, body, wantMsg string
		}{
			{"malformed shape", `{"title":42}`, ErrMsgBadRequest},
			{"missing title", `{"description":"d","repoOverride":{"owner":"example-org","repo":"alpha-repo"}}`, errMsgGitHubTitleInvalid},
			{"blank title", `{"title":"   ","repoOverride":{"owner":"example-org","repo":"alpha-repo"}}`, errMsgGitHubTitleInvalid},
			{"title too long", `{"title":"` + strings.Repeat("x", 257) + `","repoOverride":{"owner":"example-org","repo":"alpha-repo"}}`, errMsgGitHubTitleInvalid},
			{"description too long", `{"title":"t","description":"` + strings.Repeat("x", 65537) + `","repoOverride":{"owner":"example-org","repo":"alpha-repo"}}`, errMsgGitHubBodyTooLong},
		}
		for _, tc := range tests {
			t.Run(tc.name, func(t *testing.T) {
				eng := &mockEngineeringClient{}
				getCaseCalled := false
				entityClient := &mockEntityCaseClient{getCaseFn: func(context.Context, string) ([]byte, error) {
					getCaseCalled = true
					return []byte(`{}`), nil
				}}
				w := post(t, newHandler(eng, entityClient), tc.body)
				assertStatus(t, w, http.StatusBadRequest)
				assertErrorMessage(t, w, tc.wantMsg)
				if len(eng.calls) != 0 || getCaseCalled {
					t.Errorf("engineering calls = %d, GetCase called = %v, want neither", len(eng.calls), getCaseCalled)
				}
			})
		}
	})

	t.Run("a product with no mapping is not filed", func(t *testing.T) {
		eng := &mockEngineeringClient{}
		entityClient := &mockEntityCaseClient{
			getProductRepoMappingFn: func(context.Context, string) ([]byte, error) {
				return nil, &apierror.Error{StatusCode: http.StatusNotFound}
			},
		}
		w := post(t, newHandler(eng, entityClient), "{"+base+"}")
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, errMsgGitHubRepoNotMapped)
		if len(eng.calls) != 0 {
			t.Errorf("CreateGitIssue calls = %d, want 0", len(eng.calls))
		}
	})

	t.Run("a case with no product is not filed", func(t *testing.T) {
		eng := &mockEngineeringClient{}
		entityClient := &mockEntityCaseClient{
			getCaseFn: func(context.Context, string) ([]byte, error) {
				return []byte(`{}`), nil
			},
		}
		w := post(t, newHandler(eng, entityClient), "{"+base+"}")
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, errMsgGitHubRepoNotMapped)
		if len(eng.calls) != 0 {
			t.Errorf("CreateGitIssue calls = %d, want 0", len(eng.calls))
		}
	})

	t.Run("a case the caller cannot see is not filed against", func(t *testing.T) {
		eng := &mockEngineeringClient{}
		entityClient := &mockEntityCaseClient{getCaseFn: func(context.Context, string) ([]byte, error) {
			return nil, &apierror.Error{StatusCode: http.StatusNotFound}
		}}
		w := post(t, newHandler(eng, entityClient), "{"+base+"}")
		assertStatus(t, w, http.StatusNotFound)
		if len(eng.calls) != 0 {
			t.Errorf("CreateGitIssue calls = %d, want 0", len(eng.calls))
		}
	})

	t.Run("upstream engineering failures are mapped without leaking detail", func(t *testing.T) {
		for _, tc := range upstreamErrorsGeneric("Failed to create GitHub issue.") {
			t.Run(tc.name, func(t *testing.T) {
				eng := &mockEngineeringClient{err: tc.err}
				w := post(t, newHandler(eng, &mockEntityCaseClient{}), "{"+base+"}")
				assertStatus(t, w, tc.wantCode)
				assertErrorMessage(t, w, tc.wantMsg)
			})
		}
		eng := &mockEngineeringClient{err: errors.New("dial tcp: refused")}
		w := post(t, newHandler(eng, &mockEntityCaseClient{}), "{"+base+"}")
		assertStatus(t, w, http.StatusInternalServerError)
	})

	t.Run("without an engineering client the request goes to the entity service as before", func(t *testing.T) {
		entityCalled := false
		entityClient := &mockEntityCaseClient{createCaseGithubIssueFn: func(_ context.Context, id string, _ []byte) ([]byte, error) {
			entityCalled = true
			return []byte(`{"issue":{}}`), nil
		}}
		w := post(t, NewCaseHandler(entityClient), "{"+base+"}")
		assertStatus(t, w, http.StatusCreated)
		if !entityCalled {
			t.Error("the entity service was not called")
		}
	})

	t.Run("without an engineering client a request with none of the new fields is forwarded byte for byte", func(t *testing.T) {
		var forwarded []byte
		entityClient := &mockEntityCaseClient{createCaseGithubIssueFn: func(_ context.Context, _ string, body []byte) ([]byte, error) {
			forwarded = body
			return []byte(`{"issue":{}}`), nil
		}}
		sent := "{" + base + `,"priorityLevel":"Priority/Low(P3)","hotFixRequired":true}`
		w := post(t, NewCaseHandler(entityClient), sent)
		assertStatus(t, w, http.StatusCreated)
		if string(forwarded) != sent {
			t.Errorf("forwarded %s, want %s", forwarded, sent)
		}
	})

	t.Run("without an engineering client the new fields are written into the description, not forwarded", func(t *testing.T) {
		var forwarded map[string]any
		entityClient := &mockEntityCaseClient{createCaseGithubIssueFn: func(_ context.Context, _ string, body []byte) ([]byte, error) {
			if err := json.Unmarshal(body, &forwarded); err != nil {
				t.Fatalf("forwarded body is not JSON: %v", err)
			}
			return []byte(`{"issue":{}}`), nil
		}}
		// The entity service matches keys whatever their case, so another spelling is removed too.
		w := post(t, NewCaseHandler(entityClient), "{"+base+`,"priorityLevel":"Priority/High(P1)","PriorityJustification":"  Go-live\nis blocked ",`+
			`"reproducingSteps":"1. Log in","hotFixRequired":true,"hotFixReason":"Customer-Requested Hotfix","relatedInternalIssues":"example/internal#12"}`)
		assertStatus(t, w, http.StatusCreated)

		for key := range forwarded {
			for _, f := range gitHubIssueBodyOnlyFields {
				if strings.EqualFold(key, f) {
					t.Errorf("forwarded %q, which the entity service refuses", key)
				}
			}
		}
		wantDescription := "It fails.\n\nReproducing Steps :\n1. Log in\n\nPriority Justification : Go-live is blocked" +
			"\n\nHotfix Required : Yes\nHotfix Reason : Customer-Requested Hotfix\n\nRelated Internal Issue(s) :\nexample/internal#12"
		if got := forwarded["description"]; got != wantDescription {
			t.Errorf("description = %q, want %q", got, wantDescription)
		}
		if forwarded["priorityLevel"] != "Priority/High(P1)" || forwarded["hotFixRequired"] != true || forwarded["title"] != "Crash on startup" {
			t.Errorf("the entity service's own fields were not kept: %v", forwarded)
		}
	})

	t.Run("without an engineering client an unknown hotfix reason is refused before the entity service", func(t *testing.T) {
		entityCalled := false
		entityClient := &mockEntityCaseClient{createCaseGithubIssueFn: func(context.Context, string, []byte) ([]byte, error) {
			entityCalled = true
			return nil, nil
		}}
		w := post(t, NewCaseHandler(entityClient), "{"+base+`,"hotFixRequired":true,"hotFixReason":"Because"}`)
		assertStatus(t, w, http.StatusBadRequest)
		assertErrorMessage(t, w, errMsgGitHubHotfixReasonInvalid)
		if entityCalled {
			t.Error("the entity service was called for a refused request")
		}
	})
}

// With no product label on the case itself, the Product line falls back to the repository
// mapping's label rather than going missing.
func TestBuildGitHubIssueBody_ProductFallsBackToTheMappingLabel(t *testing.T) {
	got := buildGitHubIssueBody(caseGitHubIssueRequest{Description: "d"}, "product/is", caseGitHubIssueContext{})
	if want := "d\n\n" + infoBlock("product/is", "", "", "", "", "", ""); got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
	got = buildGitHubIssueBody(caseGitHubIssueRequest{Description: "d"}, "product/is", caseGitHubIssueContext{Product: "IS 6.1.0"})
	if want := "d\n\n" + infoBlock("IS 6.1.0", "", "", "", "", "", ""); got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
}

// The footer is read by things outside this repo: the ABT Team Notifications workflow of the
// internal repositories finds its lines with a case-sensitive fixed-string match on
// "WSO2 case id :", "Case number :", "ABT Team :" and "Opened by :", and the Git Internals
// dashboard reads "ABT Team" and "Opened by". So the block is pinned here as literal text, not
// built from the same constants as the code: its spelling, order and seven lines must not
// change, and no line may ever be dropped, whatever is known about the case.
func TestBuildGitHubIssueBody_FooterIsTheFixedSevenLines(t *testing.T) {
	const blank = "Product : undefined\nUpdate level : undefined\nWSO2 case id : undefined\nCase number : undefined\nPublic Git Issue : undefined\nABT Team : undefined\nOpened by : undefined"
	if got := buildGitHubIssueBody(caseGitHubIssueRequest{}, "", caseGitHubIssueContext{}); got != blank {
		t.Errorf("an empty request and case: body = %q, want %q", got, blank)
	}
	const full = "Product : wso2am-4.4.0\nUpdate level : 70\nWSO2 case id : ACME-1\nCase number : CS0000001\nPublic Git Issue : https://example.com/i/1\nABT Team : Sirius\nOpened by : engineer@wso2.com"
	got := buildGitHubIssueBody(
		caseGitHubIssueRequest{Description: "d", UpdateLevel: "70", PublicIssueURL: "https://example.com/i/1"},
		"product/apim",
		caseGitHubIssueContext{Product: "wso2am-4.4.0", InternalID: "ACME-1", Number: "CS0000001", Team: "Sirius", OpenedBy: "engineer@wso2.com"},
	)
	if want := "d\n\n" + full; got != want {
		t.Errorf("a known case: body = %q, want %q", got, want)
	}
	// Blank or whitespace-only values are blanks too.
	got = buildGitHubIssueBody(caseGitHubIssueRequest{UpdateLevel: "  ", PublicIssueURL: "\t"}, "", caseGitHubIssueContext{Team: " \n "})
	if got != blank {
		t.Errorf("whitespace values: body = %q, want %q", got, blank)
	}
}

// githubIssueOptionsFile is the webapp's list of the dialog's hotfix-reason
// options, relative to this package's directory.
const githubIssueOptionsFile = "../../../webapp/src/features/csm-cases/utils/githubIssueOptions.json"

// TestGitHubIssueChoiceListsMatchTheWebapp keeps the hotfix reasons this handler
// accepts identical to the ones the dialog offers. The dialog reads the JSON
// file, so a change there alone would make a valid choice a 400, and a change
// here alone would accept a value the dialog never offers.
func TestGitHubIssueChoiceListsMatchTheWebapp(t *testing.T) {
	raw, err := os.ReadFile(githubIssueOptionsFile)
	if err != nil {
		t.Fatalf("read the webapp's Git issue options (%s): %v", githubIssueOptionsFile, err)
	}
	var options struct {
		HotfixReasons []string `json:"hotfixReasons"`
	}
	if err := json.Unmarshal(raw, &options); err != nil {
		t.Fatalf("decode %s: %v", githubIssueOptionsFile, err)
	}
	if !slices.Equal(options.HotfixReasons, gitHubHotfixReasons) {
		t.Errorf("hotfix reasons: webapp = %q, backend = %q", options.HotfixReasons, gitHubHotfixReasons)
	}
}

func TestBuildGitHubIssueLabels_FeatureRequest(t *testing.T) {
	got := buildGitHubIssueLabels("product/is", caseGitHubIssueRequest{IssueTypeLabel: "Type/Feature", PriorityLevel: "Priority/High"})
	want := []string{"Origin/CS", "product/is", "Type/Feature"}
	if !slices.Equal(got, want) {
		t.Errorf("labels = %v, want %v", got, want)
	}
	for _, l := range got {
		if strings.HasPrefix(l, "Priority/") || l == "Type/Incident" {
			t.Errorf("unexpected label %q on a Feature Request", l)
		}
	}
	got = buildGitHubIssueLabels("product/is", caseGitHubIssueRequest{IssueTypeLabel: "Type/Feature", Reason: "migration"})
	want = []string{"Origin/CS", "product/is", "Type/Feature", "Affected/Migration"}
	if !slices.Equal(got, want) {
		t.Errorf("migration labels = %v, want %v", got, want)
	}
}

func TestBuildGitHubIssueBody_FeatureRequestSections(t *testing.T) {
	got := buildGitHubIssueBody(
		caseGitHubIssueRequest{Description: "d", BusinessUseCase: " Needs X\nfor Y ", RelatedGitIssues: "org/repo#1"},
		"product/is", caseGitHubIssueContext{})
	want := "d\n\nBusiness Use Case :\nNeeds X\nfor Y\n\nRelated Git Issue(s) :\norg/repo#1\n\n" + infoBlock("product/is", "", "", "", "", "", "")
	if got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
}

func TestEntityGitHubIssueRequest_FeatureRequestFields(t *testing.T) {
	body := `{"title":"t","description":"d","issueTypeLabel":"Type/Feature","businessUseCase":"use","BusinessUseCase":"use2","relatedGitIssues":"org/repo#1"}`
	forward, msg := entityGitHubIssueRequest([]byte(body))
	if msg != "" {
		t.Fatalf("unexpected refusal: %q", msg)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(forward, &fields); err != nil {
		t.Fatal(err)
	}
	for key := range fields {
		if strings.EqualFold(key, "businessUseCase") || strings.EqualFold(key, "relatedGitIssues") {
			t.Errorf("field %q was forwarded", key)
		}
	}
	var label, description string
	_ = json.Unmarshal(fields["issueTypeLabel"], &label)
	_ = json.Unmarshal(fields["description"], &description)
	if label != "Type/Feature" {
		t.Errorf("issueTypeLabel = %q, want Type/Feature", label)
	}
	if !strings.Contains(description, "Business Use Case :\n") || !strings.Contains(description, "Related Git Issue(s) :\norg/repo#1") {
		t.Errorf("description = %q, want both sections", description)
	}
}

// Without the engineering service a Patch is forwarded to the entity service
// with its type label and switches as sent, its reproducing steps and hotfix
// reason written into the description, and no priority justification.
func TestEntityGitHubIssueRequest_PatchFields(t *testing.T) {
	body := `{"title":"t","description":"d","issueTypeLabel":"Type/Patch","reproducingSteps":"1. Log in","hotFixRequired":true,"hotFixReason":"Customer-Requested Hotfix","regression":true,"priorityJustification":"Urgent","relatedInternalIssues":"example/internal#12"}`
	forward, msg := entityGitHubIssueRequest([]byte(body))
	if msg != "" {
		t.Fatalf("unexpected refusal: %q", msg)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(forward, &fields); err != nil {
		t.Fatal(err)
	}
	var label, description string
	var hotfix, regression bool
	_ = json.Unmarshal(fields["issueTypeLabel"], &label)
	_ = json.Unmarshal(fields["description"], &description)
	_ = json.Unmarshal(fields["hotFixRequired"], &hotfix)
	_ = json.Unmarshal(fields["regression"], &regression)
	if label != "Type/Patch" || !hotfix || !regression {
		t.Errorf("issueTypeLabel = %q, hotFixRequired = %v, regression = %v; want Type/Patch, true, true", label, hotfix, regression)
	}
	if want := "d\n\nReproducing Steps :\n1. Log in\n\nHotfix Required : Yes\nHotfix Reason : Customer-Requested Hotfix"; description != want {
		t.Errorf("description = %q, want %q", description, want)
	}
}

// On the entity-service path the label fields a type clears are removed, in
// any spelling, so the entity service files the same labels as the other
// paths; a request with nothing to clear or strip is forwarded byte for byte.
func TestEntityGitHubIssueRequest_ScopesLabelFields(t *testing.T) {
	t.Run("a Feature Request loses priority, hotfix and regression", func(t *testing.T) {
		body := `{"title":"t","issueTypeLabel":"Type/Feature","PriorityLevel":"Priority/High(P1)","hotFixRequired":true,"REGRESSION":true}`
		forward, msg := entityGitHubIssueRequest([]byte(body))
		if msg != "" {
			t.Fatalf("unexpected refusal: %q", msg)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(forward, &fields); err != nil {
			t.Fatal(err)
		}
		for key := range fields {
			for _, f := range []string{"priorityLevel", "hotFixRequired", "regression"} {
				if strings.EqualFold(key, f) {
					t.Errorf("field %q was forwarded: %s", key, forward)
				}
			}
		}
		if string(fields["issueTypeLabel"]) != `"Type/Feature"` || string(fields["title"]) != `"t"` {
			t.Errorf("forwarded = %s", forward)
		}
	})
	t.Run("a Patch loses its priority but keeps hotfix and regression", func(t *testing.T) {
		body := `{"title":"t","issueTypeLabel":"Type/Patch","priorityLevel":"Priority/Low(P3)","hotFixRequired":true,"regression":true}`
		forward, msg := entityGitHubIssueRequest([]byte(body))
		if msg != "" {
			t.Fatalf("unexpected refusal: %q", msg)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(forward, &fields); err != nil {
			t.Fatal(err)
		}
		if _, ok := fields["priorityLevel"]; ok {
			t.Errorf("priorityLevel was forwarded: %s", forward)
		}
		if string(fields["hotFixRequired"]) != "true" || string(fields["regression"]) != "true" {
			t.Errorf("forwarded = %s", forward)
		}
	})
	t.Run("a Discussion with nothing to strip is forwarded byte for byte", func(t *testing.T) {
		body := `{"title":"t", "issueTypeLabel":"Type/Discussion","priorityLevel":"Priority/High(P1)","hotFixRequired":true}`
		forward, msg := entityGitHubIssueRequest([]byte(body))
		if msg != "" || string(forward) != body {
			t.Errorf("forward = %s, msg = %q", forward, msg)
		}
	})
}

// A priority that is not a known label is refused on every path, before any
// upstream call; the policy labels, their bare forms and an older webapp's
// labels are accepted.
func TestValidateGitHubIssueChoices_Priority(t *testing.T) {
	for _, p := range []string{"", "Priority/Immediate(P0)", "Priority/High(P1)", "Priority/Medium(P2)", "Priority/Low(P3)",
		"Priority/Immediate", " Priority/Low ", "Priority/Critical(P1)", "Priority/High(P2)", "Priority/Medium(P3)", "Priority/Critical"} {
		if msg := validateGitHubIssueChoices(caseGitHubIssueRequest{IssueTypeLabel: "Type/Discussion", PriorityLevel: p}); msg != "" {
			t.Errorf("priority %q refused: %q", p, msg)
		}
	}
	for _, p := range []string{"Anything", "Priority/Urgent", "priority/high(p1)", "good first issue"} {
		if msg := validateGitHubIssueChoices(caseGitHubIssueRequest{IssueTypeLabel: "Type/Discussion", PriorityLevel: p}); msg != errMsgGitHubPriorityInvalid {
			t.Errorf("priority %q: msg = %q, want %q", p, msg, errMsgGitHubPriorityInvalid)
		}
	}
	// A Feature Request's priority is cleared before the check, so it never refuses one.
	if msg := validateGitHubIssueChoices(caseGitHubIssueRequest{IssueTypeLabel: "Type/Feature", PriorityLevel: "Anything"}.scopedToIssueType()); msg != "" {
		t.Errorf("feature priority refused: %q", msg)
	}
	if _, msg := entityGitHubIssueRequest([]byte(`{"title":"t","issueTypeLabel":"Type/Discussion","priorityLevel":"Anything"}`)); msg != errMsgGitHubPriorityInvalid {
		t.Errorf("entity path msg = %q", msg)
	}
	eng := &mockEngineeringClient{issue: entity.GitHubIssue{Number: 1}}
	r := withUser(httptest.NewRequest(http.MethodPost, "/cases/c/github-issues", strings.NewReader(`{"title":"t","description":"d","issueTypeLabel":"Type/Discussion","priorityLevel":"Anything"}`)))
	r.SetPathValue("id", "11111111-1111-1111-1111-111111111111")
	w := httptest.NewRecorder()
	NewCaseHandler(&mockEntityCaseClient{}).WithEngineeringClient(eng).CreateCaseGithubIssue(w, r)
	assertStatus(t, w, http.StatusBadRequest)
	if len(eng.calls) != 0 {
		t.Errorf("engineering called: %v", eng.calls)
	}
}

// A field of the other issue type reaches neither the body nor the labels.
func TestCaseGitHubIssueRequest_ScopedToIssueType(t *testing.T) {
	all := caseGitHubIssueRequest{
		Description:           "What it is.",
		PriorityLevel:         "Priority/High(P1)",
		PriorityJustification: "Production is down.",
		ReproducingSteps:      "1. Log in",
		HotFixRequired:        true,
		HotFixReason:          "Customer-Requested Hotfix",
		Regression:            true,
		RelatedInternalIssues: "example/internal#12",
		BusinessUseCase:       "Needed for onboarding.",
		RelatedGitIssues:      "example/public#7",
		Reason:                "migration",
	}

	feature := all
	feature.IssueTypeLabel = "Type/Feature"
	feature = feature.scopedToIssueType()
	if got, want := buildGitHubIssueLabels("product/is", feature), []string{"Origin/CS", "product/is", "Type/Feature", "Affected/Migration"}; !slices.Equal(got, want) {
		t.Errorf("feature labels = %v, want %v", got, want)
	}
	if got, want := gitHubIssueSections(feature), []string{"Business Use Case :\nNeeded for onboarding.", "Related Git Issue(s) :\nexample/public#7"}; !slices.Equal(got, want) {
		t.Errorf("feature sections = %q, want %q", got, want)
	}

	discussion := all
	discussion.IssueTypeLabel = "Type/Discussion"
	discussion = discussion.scopedToIssueType()
	for _, s := range gitHubIssueSections(discussion) {
		if strings.HasPrefix(s, "Business Use Case") || strings.HasPrefix(s, "Related Git Issue(s)") {
			t.Errorf("unexpected section on a Discussion: %q", s)
		}
	}
	if len(gitHubIssueSections(discussion)) != 4 {
		t.Errorf("discussion sections = %q, want its own four", gitHubIssueSections(discussion))
	}

	patch := all
	patch.IssueTypeLabel = "Type/Patch"
	patch = patch.scopedToIssueType()
	if got, want := buildGitHubIssueLabels("product/is", patch), []string{"Origin/CS", "product/is", "Type/Patch", "Require/Hotfix", "regression", "Affected/Migration"}; !slices.Equal(got, want) {
		t.Errorf("patch labels = %v, want %v", got, want)
	}
	if got, want := gitHubIssueSections(patch), []string{"Reproducing Steps :\n1. Log in", "Hotfix Required : Yes\nHotfix Reason : Customer-Requested Hotfix"}; !slices.Equal(got, want) {
		t.Errorf("patch sections = %q, want %q", got, want)
	}

	// A request with no type is left as sent.
	if got := all.scopedToIssueType(); got != all {
		t.Errorf("untyped request changed: %+v", got)
	}
}

// TestCreateCaseGithubIssue_RecordScenarios: the remaining record scenarios --
// each priority level reaches the entity service as its label, nothing is
// recorded when GitHub refused the issue, and a client without the record
// call still files the issue.
func TestCreateCaseGithubIssue_RecordScenarios(t *testing.T) {
	const caseID = "11111111-1111-1111-1111-111111111111"
	setup := func(c *mockEntityCaseClient) {
		c.getCaseFn = func(context.Context, string) ([]byte, error) {
			return []byte(`{"deployedProduct":{"product":{"name":"Alpha"}}}`), nil
		}
		c.getProductRepoMappingFn = func(context.Context, string) ([]byte, error) {
			return []byte(`{"productName":"Alpha","owner":"example-org","repository":"alpha-repo","githubLabel":"Alpha"}`), nil
		}
	}
	post := func(h *CaseHandler, body string) *httptest.ResponseRecorder {
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+caseID+"/github-issues", strings.NewReader(body)))
		r.SetPathValue("id", caseID)
		w := httptest.NewRecorder()
		h.CreateCaseGithubIssue(w, r)
		return w
	}

	for level, want := range map[string]string{
		"Priority/Immediate": "Priority/Immediate(P0)", "Priority/High": "Priority/High(P1)",
		"Priority/Medium": "Priority/Medium(P2)", "Priority/Low": "Priority/Low(P3)",
	} {
		t.Run("level "+level, func(t *testing.T) {
			c := &recordingEntityClient{mockEntityCaseClient: &mockEntityCaseClient{}}
			setup(c.mockEntityCaseClient)
			h := NewCaseHandler(c).WithEngineeringClient(&mockEngineeringClient{issue: entity.GitHubIssue{Number: 7}})
			assertStatus(t, post(h, `{"title":"Down","description":"d","issueTypeLabel":"Type/Bug","priorityLevel":"`+level+`"}`), http.StatusCreated)
			var got gitIssueRecord
			if err := json.Unmarshal(c.recorded, &got); err != nil || got.Priority != want {
				t.Fatalf("priority = %q (%v), want %q", got.Priority, err, want)
			}
		})
	}

	t.Run("GitHub refused the issue: nothing recorded", func(t *testing.T) {
		c := &recordingEntityClient{mockEntityCaseClient: &mockEntityCaseClient{}}
		setup(c.mockEntityCaseClient)
		h := NewCaseHandler(c).WithEngineeringClient(&mockEngineeringClient{err: errors.New("github down")})
		if w := post(h, `{"title":"Down","description":"d","priorityLevel":"Priority/Immediate"}`); w.Code < 400 {
			t.Fatalf("status = %d, want an error", w.Code)
		}
		if c.recorded != nil {
			t.Fatalf("recorded an issue GitHub never created: %s", c.recorded)
		}
	})

	t.Run("a client without the record call still files the issue", func(t *testing.T) {
		c := &mockEntityCaseClient{}
		setup(c)
		h := NewCaseHandler(c).WithEngineeringClient(&mockEngineeringClient{issue: entity.GitHubIssue{Number: 7}})
		assertStatus(t, post(h, `{"title":"Down","description":"d","priorityLevel":"Priority/Immediate"}`), http.StatusCreated)
	})
}

// TestCreateCaseGithubIssue_RecordsTheIssue: once filed, the issue is
// recorded in the entity service (which publishes it for the SME call); a
// failed record never fails the create.
func TestCreateCaseGithubIssue_RecordsTheIssue(t *testing.T) {
	const caseID = "11111111-1111-1111-1111-111111111111"
	run := func(t *testing.T, client *recordingEntityClient, body string) *httptest.ResponseRecorder {
		t.Helper()
		client.getCaseFn = func(context.Context, string) ([]byte, error) {
			return []byte(`{"deployedProduct":{"product":{"name":"Alpha"}}}`), nil
		}
		client.getProductRepoMappingFn = func(context.Context, string) ([]byte, error) {
			return []byte(`{"productName":"Alpha","owner":"example-org","repository":"alpha-repo","githubLabel":"Alpha"}`), nil
		}
		h := NewCaseHandler(client).WithEngineeringClient(&mockEngineeringClient{issue: entity.GitHubIssue{Number: 7}})
		r := withUser(httptest.NewRequest(http.MethodPost, "/cases/"+caseID+"/github-issues", strings.NewReader(body)))
		r.SetPathValue("id", caseID)
		w := httptest.NewRecorder()
		h.CreateCaseGithubIssue(w, r)
		return w
	}

	t.Run("a P0 incident issue is recorded with its priority", func(t *testing.T) {
		c := &recordingEntityClient{mockEntityCaseClient: &mockEntityCaseClient{}}
		w := run(t, c, `{"title":"Down","description":"d","issueTypeLabel":"Type/Discussion","priorityLevel":"Priority/Immediate"}`)
		assertStatus(t, w, http.StatusCreated)
		var got gitIssueRecord
		if err := json.Unmarshal(c.recorded, &got); err != nil || c.recordedCase != caseID {
			t.Fatalf("recorded %q for case %q: %v", c.recorded, c.recordedCase, err)
		}
		want := gitIssueRecord{Repository: "example-org/alpha-repo", IssueNumber: 7,
			IssueURL: "https://github.com/example-org/alpha-repo/issues/7", IssueType: "Type/Discussion",
			Priority: "Priority/Immediate(P0)", ProductName: "Alpha"}
		if got != want {
			t.Fatalf("record = %+v, want %+v", got, want)
		}
	})

	t.Run("a feature request is recorded without a priority", func(t *testing.T) {
		c := &recordingEntityClient{mockEntityCaseClient: &mockEntityCaseClient{}}
		w := run(t, c, `{"title":"Add","description":"d","issueTypeLabel":"Type/Feature","priorityLevel":"Priority/Immediate","updateLevel":"-"}`)
		assertStatus(t, w, http.StatusCreated)
		if strings.Contains(string(c.recorded), "priority") {
			t.Fatalf("record carries a priority: %s", c.recorded)
		}
	})

	t.Run("a failed record does not fail the create", func(t *testing.T) {
		c := &recordingEntityClient{mockEntityCaseClient: &mockEntityCaseClient{}, err: errors.New("down")}
		w := run(t, c, `{"title":"Down","description":"d"}`)
		assertStatus(t, w, http.StatusCreated)
	})
}

// recordingEntityClient is the case client plus the Git issue record call.
type recordingEntityClient struct {
	*mockEntityCaseClient
	recordedCase string
	recorded     []byte
	err          error
}

func (c *recordingEntityClient) RecordCaseGitIssue(_ context.Context, caseID string, body []byte) ([]byte, error) {
	c.recordedCase, c.recorded = caseID, body
	return []byte(`{"created":true}`), c.err
}

