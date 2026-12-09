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

package entity

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/wso2-open-operations/cs-tools/apps/csm-portal/backend/internal/apierror"
)

type seenCall struct {
	method, path, rawQuery, body string
}

// callAlertTestClient serves every call-alert path with status and body, and
// records the last request it saw.
func callAlertTestClient(t *testing.T, status int, respBody string) (*CustomerEntityClient, *seenCall) {
	t.Helper()
	seen := &seenCall{}
	mux := http.NewServeMux()
	mux.HandleFunc("/token", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"test-token","token_type":"Bearer","expires_in":3600}`))
	})
	handle := func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		*seen = seenCall{r.Method, r.URL.Path, r.URL.RawQuery, string(b)}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(respBody))
	}
	for _, p := range []string{"/call-alert-stops", "/call-alert-stops/permission", "/call-alert-chains"} {
		mux.HandleFunc(p, handle)
	}
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return NewCustomerEntityClient(CustomerEntityConfig{
		BaseURL: srv.URL, TokenURL: srv.URL + "/token", ClientID: "test-client", ClientSecret: "test-secret",
	}), seen
}

func TestCallAlertClient_StopPermission(t *testing.T) {
	for name, tc := range map[string]struct{ targetType, wantQuery string }{
		"with target type": {"mail_alert", "targetType=mail_alert"},
		"empty":            {"", ""},
		"escaped":          {"a&b=c", "targetType=a%26b%3Dc"},
	} {
		t.Run(name, func(t *testing.T) {
			c, seen := callAlertTestClient(t, http.StatusOK, `{"canStop":true}`)
			raw, err := c.GetCallAlertStopPermission(context.Background(), tc.targetType)
			if err != nil {
				t.Fatalf("GetCallAlertStopPermission: %v", err)
			}
			if seen.method != http.MethodGet || seen.path != "/call-alert-stops/permission" || seen.rawQuery != tc.wantQuery {
				t.Errorf("sent %s %s?%s, want GET /call-alert-stops/permission?%s", seen.method, seen.path, seen.rawQuery, tc.wantQuery)
			}
			if string(raw) != `{"canStop":true}` {
				t.Errorf("body = %s", raw)
			}
		})
	}
}

func TestCallAlertClient_Stop(t *testing.T) {
	const body = `{"targetType":"case","targetId":"3f1c2b3a-1111-4c2d-9e8f-000000000001","reason":"opened by mistake"}`
	c, seen := callAlertTestClient(t, http.StatusAccepted, `{"id":"s1","status":"sent"}`)
	raw, err := c.StopCallAlerts(context.Background(), []byte(body))
	if err != nil {
		t.Fatalf("StopCallAlerts: %v", err)
	}
	if seen.method != http.MethodPost || seen.path != "/call-alert-stops" || seen.body != body {
		t.Errorf("sent %s %s body %q", seen.method, seen.path, seen.body)
	}
	if string(raw) != `{"id":"s1","status":"sent"}` {
		t.Errorf("body = %s", raw)
	}
}

func TestCallAlertClient_Chains(t *testing.T) {
	c, seen := callAlertTestClient(t, http.StatusOK, `{"chains":[]}`)
	raw, err := c.ListCallAlertChains(context.Background(), "incident", "id with&odd=chars")
	if err != nil {
		t.Fatalf("ListCallAlertChains: %v", err)
	}
	if seen.method != http.MethodGet || seen.path != "/call-alert-chains" {
		t.Errorf("sent %s %s", seen.method, seen.path)
	}
	// Encoded, so the value cannot add a parameter.
	if want := "targetId=id+with%26odd%3Dchars&targetType=incident"; seen.rawQuery != want {
		t.Errorf("query = %q, want %q", seen.rawQuery, want)
	}
	if string(raw) != `{"chains":[]}` {
		t.Errorf("body = %s", raw)
	}
}

func TestCallAlertClient_NonSuccessCarriesStatus(t *testing.T) {
	calls := map[string]func(c *CustomerEntityClient) error{
		"permission": func(c *CustomerEntityClient) error {
			_, err := c.GetCallAlertStopPermission(context.Background(), "case")
			return err
		},
		"stop": func(c *CustomerEntityClient) error {
			_, err := c.StopCallAlerts(context.Background(), []byte(`{}`))
			return err
		},
		"chains": func(c *CustomerEntityClient) error {
			_, err := c.ListCallAlertChains(context.Background(), "case", "x")
			return err
		},
	}
	for name, call := range calls {
		for _, status := range []int{http.StatusForbidden, http.StatusNotFound, http.StatusInternalServerError} {
			t.Run(name+"/"+http.StatusText(status), func(t *testing.T) {
				c, _ := callAlertTestClient(t, status, `{"message":"nope"}`)
				var apiErr *apierror.Error
				if err := call(c); !errors.As(err, &apiErr) || apiErr.StatusCode != status {
					t.Fatalf("err = %v, want *apierror.Error with status %d", err, status)
				}
			})
		}
	}
}
