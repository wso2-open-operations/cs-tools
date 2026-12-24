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

package salesentity

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/wso2-open-operations/cs-tools/entity-service/internal/apierror"
)

// orgTestClient serves the token endpoint and one handler at path.
func orgTestClient(t *testing.T, path string, h http.HandlerFunc) *Client {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/oauth2/token", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "test-token", "expires_in": 3600})
	})
	mux.HandleFunc(path, h)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return New(srv.URL, ClientCredentialsConfig{TokenURL: srv.URL + "/oauth2/token", ClientID: "id", ClientSecret: "secret"})
}

// decodeBody reads a request body in a test server's handler. It runs on the server's goroutine, where t.Fatalf
// must not be called, so a body it cannot read is reported with t.Errorf and answered with a 400; ok is false then
// and the handler returns.
func decodeBody(t *testing.T, w http.ResponseWriter, r *http.Request) (m map[string]any, ok bool) {
	t.Helper()
	raw, err := io.ReadAll(r.Body)
	if err == nil {
		err = json.Unmarshal(raw, &m)
	}
	if err != nil {
		t.Errorf("read body: %v", err)
		http.Error(w, "unreadable body", http.StatusBadRequest)
		return nil, false
	}
	return m, true
}

func TestFindOrganization(t *testing.T) {
	const orgID = "6b1f0c2e-8f6b-4f0a-9d5c-5b1f2a3c4d5e"
	t.Run("found, searched by the lower-case UUID", func(t *testing.T) {
		c := orgTestClient(t, "/organizations/search", func(w http.ResponseWriter, r *http.Request) {
			body, ok := decodeBody(t, w, r)
			if !ok {
				return
			}
			if body["organizationId"] != orgID {
				t.Errorf("organizationId = %v, want %s", body["organizationId"], orgID)
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "a0X1", "organizationId": orgID, "handle": "acme", "customerId": "001A"}})
		})
		got, ok, err := c.FindOrganization(context.Background(), "6B1F0C2E-8F6B-4F0A-9D5C-5B1F2A3C4D5E")
		if err != nil || !ok || got.ID != "a0X1" || deref(got.CustomerID) != "001A" {
			t.Fatalf("got %+v, %v, %v", got, ok, err)
		}
	})
	t.Run("none", func(t *testing.T) {
		c := orgTestClient(t, "/organizations/search", func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte("[]"))
		})
		_, ok, err := c.FindOrganization(context.Background(), orgID)
		if err != nil || ok {
			t.Fatalf("got %v, %v; want not found", ok, err)
		}
	})
}

func TestFindCustomer_EmptyIsNotFoundNotARetry(t *testing.T) {
	c := orgTestClient(t, "/customer-search", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("[]"))
	})
	_, ok, err := c.FindCustomer(context.Background(), "001000000000001AAA")
	if err != nil || ok {
		t.Fatalf("got %v, %v; want not found and no error", ok, err)
	}
}

func TestActiveOpportunities_AsksForActiveOnly(t *testing.T) {
	c := orgTestClient(t, "/opportunities/search", func(w http.ResponseWriter, r *http.Request) {
		body, ok := decodeBody(t, w, r)
		if !ok {
			return
		}
		if body["customerId"] != "001A" || body["isOnlyActiveOpportunities"] != true || body["limit"] != float64(10) {
			t.Errorf("body = %v", body)
		}
		_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "006A", "customerId": "001A"}})
	})
	got, err := c.ActiveOpportunities(context.Background(), "001A", 10)
	if err != nil || len(got) != 1 || got[0].ID != "006A" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestActiveOpportunities_RefusesAnAnswerThatIsNotAListOfRecords(t *testing.T) {
	for _, tc := range []struct{ name, body string }{
		{"null", `null`},
		{"a null record", `[null]`},
		{"a record with no id", `[{"customerId":"001A"}]`},
		{"a record of another account", `[{"id":"006A","customerId":"001B"}]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := orgTestClient(t, "/opportunities/search", func(w http.ResponseWriter, _ *http.Request) {
				_, _ = w.Write([]byte(tc.body))
			})
			if got, err := c.ActiveOpportunities(context.Background(), "001A", 10); err == nil {
				t.Fatalf("got %+v, want an error", got)
			}
		})
	}
	t.Run("an empty list is an answer", func(t *testing.T) {
		c := orgTestClient(t, "/opportunities/search", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(`[]`)) })
		got, err := c.ActiveOpportunities(context.Background(), "001A", 10)
		if err != nil || len(got) != 0 {
			t.Fatalf("got %+v, %v; want no records and no error", got, err)
		}
	})
}

func TestLinkOrganization(t *testing.T) {
	in := LinkOrganizationInput{OrganizationID: "O1", Handle: "acme", Region: "eu", CustomerID: "001A"}
	t.Run("sends the body and the correlation id", func(t *testing.T) {
		c := orgTestClient(t, "/organizations/o1/link", func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPut {
				t.Errorf("method = %s", r.Method)
			}
			if got := r.Header.Get("correlationId"); got != "WCR0000007" {
				t.Errorf("correlationId = %q", got)
			}
			body, ok := decodeBody(t, w, r)
			if !ok {
				return
			}
			if body["handle"] != "acme" || body["region"] != "eu" || body["customerId"] != "001A" {
				t.Errorf("body = %v", body)
			}
			if _, ok := body["organizationId"]; ok {
				t.Errorf("organizationId belongs in the path, not the body")
			}
			if _, ok := body["allowMove"]; ok {
				t.Errorf("allowMove is not sent unless asked for")
			}
			if _, ok := body["projectId"]; ok {
				t.Errorf("no project was named, so none is sent")
			}
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "a0X1", "organizationId": "o1"})
		})
		got, err := c.LinkOrganization(context.Background(), in, "WCR0000007")
		if err != nil || got.ID != "a0X1" {
			t.Fatalf("got %+v, %v", got, err)
		}
	})
	t.Run("a success with no record is an error, so the link stays retryable", func(t *testing.T) {
		for _, body := range []string{`null`, `{}`} {
			c := orgTestClient(t, "/organizations/o1/link", func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) })
			if got, err := c.LinkOrganization(context.Background(), in, ""); err == nil {
				t.Fatalf("body %s: got %+v, want an error", body, got)
			}
		}
	})
	t.Run("a 401 refreshes the token even when its body is cut short", func(t *testing.T) {
		calls := 0
		c := orgTestClient(t, "/organizations/o1/link", func(w http.ResponseWriter, _ *http.Request) {
			calls++
			if calls == 1 {
				w.Header().Set("Content-Length", "100")
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte("short"))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "a0X1"})
		})
		if got, err := c.LinkOrganization(context.Background(), in, ""); err != nil || got.ID != "a0X1" || calls != 2 {
			t.Fatalf("got %+v, %v after %d calls; want a retry that succeeds", got, err, calls)
		}
	})
	t.Run("a refusal carries its code", func(t *testing.T) {
		c := orgTestClient(t, "/organizations/o1/link", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"message":"under another account","code":"ORG_OTHER_ACCOUNT"}`))
		})
		_, err := c.LinkOrganization(context.Background(), in, "")
		var refused *LinkRefusedError
		if !errors.As(err, &refused) || refused.Status != http.StatusConflict || refused.Code != "ORG_OTHER_ACCOUNT" {
			t.Fatalf("got %v, want a LinkRefusedError with ORG_OTHER_ACCOUNT", err)
		}
	})
	t.Run("a code not shaped like one is dropped, so the body's text is never logged or kept", func(t *testing.T) {
		c := orgTestClient(t, "/organizations/o1/link", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"code":"jane.doe@acme.com is not allowed"}`))
		})
		_, err := c.LinkOrganization(context.Background(), in, "")
		var refused *LinkRefusedError
		if !errors.As(err, &refused) || refused.Code != "" || strings.Contains(err.Error(), "jane") {
			t.Fatalf("got %v, want a LinkRefusedError with no code", err)
		}
	})
	t.Run("a 5xx is unavailable", func(t *testing.T) {
		c := orgTestClient(t, "/organizations/o1/link", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		})
		_, err := c.LinkOrganization(context.Background(), in, "")
		var unavailable *apierror.ServiceUnavailableError
		if !errors.As(err, &unavailable) {
			t.Fatalf("got %v, want a ServiceUnavailableError", err)
		}
	})
}

func TestLinkOrganization_SendsTheProject(t *testing.T) {
	in := LinkOrganizationInput{OrganizationID: "o1", Handle: "acme", Region: "eu", CustomerID: "001A", ProjectID: "a0P1"}
	c := orgTestClient(t, "/organizations/o1/link", func(w http.ResponseWriter, r *http.Request) {
		body, ok := decodeBody(t, w, r)
		if !ok {
			return
		}
		if body["projectId"] != "a0P1" {
			t.Errorf("body = %v", body)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "a0X1"})
	})
	if _, err := c.LinkOrganization(context.Background(), in, ""); err != nil {
		t.Fatal(err)
	}
}

func TestLinkOrganization_AllowMoveWithItsCorrelationID(t *testing.T) {
	in := LinkOrganizationInput{OrganizationID: "o1", Handle: "acme", Region: "eu", CustomerID: "001A", AllowMove: true}
	c := orgTestClient(t, "/organizations/o1/link", func(w http.ResponseWriter, r *http.Request) {
		body, ok := decodeBody(t, w, r)
		if !ok {
			return
		}
		if body["allowMove"] != true || r.Header.Get("correlationId") != "WCR0000007" {
			t.Errorf("body = %v, correlationId = %q", body, r.Header.Get("correlationId"))
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "a0X1"})
	})
	if _, err := c.LinkOrganization(context.Background(), in, "WCR0000007"); err != nil {
		t.Fatal(err)
	}
}

func TestAccountProjectsAndOrganizations(t *testing.T) {
	t.Run("projects of the account only", func(t *testing.T) {
		c := orgTestClient(t, "/projects/search", func(w http.ResponseWriter, r *http.Request) {
			body, ok := decodeBody(t, w, r)
			if !ok {
				return
			}
			if body["customerId"] != "001000000000001AAA" || body["limit"] != float64(100) {
				t.Errorf("body = %v", body)
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{
				{"id": "a0P1", "name": "Acme Cloud", "customerId": "001000000000001AAA"},
				{"id": "a0P2", "name": "Other", "customerId": "001000000000002AAA"},
				{"id": "a0P3", "name": "No account"},
			})
		})
		got, err := c.AccountProjects(context.Background(), "001000000000001AAA", 100)
		if err != nil || len(got) != 1 || got[0].ID != "a0P1" {
			t.Fatalf("got %+v, %v", got, err)
		}
	})
	t.Run("org records under the account", func(t *testing.T) {
		c := orgTestClient(t, "/organizations/search", func(w http.ResponseWriter, r *http.Request) {
			body, ok := decodeBody(t, w, r)
			if !ok {
				return
			}
			if body["customerId"] != "001A" {
				t.Errorf("body = %v", body)
			}
			_ = json.NewEncoder(w).Encode([]map[string]any{{"id": "a0X1", "organizationId": "o1", "projectId": "a0P1"}})
		})
		got, err := c.AccountOrganizations(context.Background(), "001A", 100)
		if err != nil || len(got) != 1 || *got[0].ProjectID != "a0P1" {
			t.Fatalf("got %+v, %v", got, err)
		}
	})
}
