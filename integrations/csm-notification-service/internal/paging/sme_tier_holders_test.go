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

package paging

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Scenario: an SME Git issue team's tier holders are the people on one of
// its SME-family windows at that instant, by the tier each turn holds. A turn
// with no tier counts as L1 (the window's own tier first, when it has one);
// other teams, other families, and the same person twice are left out; the
// read asks for the instant given and never for people on leave.
func TestEntityClient_SMETierHolders(t *testing.T) {
	var gotAt, gotLeave string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/team-schedule/catalogue":
			_, _ = w.Write([]byte(`{"teams":[],"zones":[],"shifts":[
				{"code":"SMEG_A_DAY","family":"SME"},
				{"code":"SMEG_A_NIGHT","family":"SME","tier":"L2"},
				{"code":"SRE_TZ1","family":"SRE"}]}`))
		case "/team-schedule/on-duty":
			gotAt, gotLeave = r.URL.Query().Get("at"), r.URL.Query().Get("includeOnLeave")
			_, _ = w.Write([]byte(`{"assignments":[
				{"engineer":{"name":"One","email":"One@Example.com"},"teamKey":"integration","shiftCode":"SMEG_A_DAY","tier":"L1"},
				{"engineer":{"name":"Untiered","email":"untiered@example.com"},"teamKey":"integration","shiftCode":"SMEG_A_DAY"},
				{"engineer":{"name":"Window tier","email":"window@example.com"},"teamKey":"integration","shiftCode":"SMEG_A_NIGHT"},
				{"engineer":{"name":"Three","email":"three@example.com"},"teamKey":"Integration","shiftCode":"SMEG_A_DAY","tier":"l3"},
				{"engineer":{"name":"Again","email":"three@example.com"},"teamKey":"integration","shiftCode":"SMEG_A_NIGHT","tier":"L3"},
				{"engineer":{"name":"Other team","email":"other@example.com"},"teamKey":"apim","shiftCode":"SMEG_A_DAY","tier":"L1"},
				{"engineer":{"name":"SRE","email":"sre@example.com"},"teamKey":"integration","shiftCode":"SRE_TZ1","tier":"L1"},
				{"engineer":{"name":"No email","email":" "},"teamKey":"integration","shiftCode":"SMEG_A_DAY","tier":"L1"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
	}))
	defer tokenSrv.Close()
	c := NewEntityClient(EntityConfig{BaseURL: srv.URL, TokenURL: tokenSrv.URL, ClientID: "c", ClientSecret: "s"})

	at := time.Date(2026, 12, 1, 10, 10, 0, 0, time.UTC)
	got, err := c.SMETierHolders(context.Background(), at, " Integration ")
	if err != nil {
		t.Fatalf("SMETierHolders: %v", err)
	}
	if gotAt != "2026-12-01T10:10:00Z" || gotLeave != "" {
		t.Fatalf("asked at=%q includeOnLeave=%q", gotAt, gotLeave)
	}
	emails := func(tier string) string {
		var out []string
		for _, h := range got[tier] {
			out = append(out, h.Email)
		}
		return strings.Join(out, ",")
	}
	if e := emails("L1"); e != "one@example.com,untiered@example.com" {
		t.Errorf("L1 = %q", e)
	}
	if e := emails("L2"); e != "window@example.com" {
		t.Errorf("L2 = %q", e)
	}
	if e := emails("L3"); e != "three@example.com" {
		t.Errorf("L3 = %q", e)
	}
	if len(got) != 3 {
		t.Errorf("tiers = %v, want L1, L2 and L3 only", got)
	}
}

// Scenario: a failed read is an error (the pager falls back to the leads), a
// blank team asks nothing and holds nobody.
func TestEntityClient_SMETierHolders_FailureAndBlankTeam(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
	}))
	defer tokenSrv.Close()
	c := NewEntityClient(EntityConfig{BaseURL: srv.URL, TokenURL: tokenSrv.URL, ClientID: "c", ClientSecret: "s"})
	if _, err := c.SMETierHolders(context.Background(), time.Now(), "integration"); err == nil {
		t.Fatal("want an error from a failed read")
	}
	calls = 0
	got, err := c.SMETierHolders(context.Background(), time.Now(), "  ")
	if err != nil || len(got) != 0 || calls != 0 {
		t.Fatalf("blank team: %v %v, %d calls", got, err, calls)
	}
}

// Scenario: someone still rostered but no longer one of the team's members in
// the catalogue (removed, left, or became external) is not a holder, so the
// level falls back to the leads; a team the catalogue sends no members for
// filters nobody.
func TestEntityClient_SMETierHolders_OnlyCurrentMembers(t *testing.T) {
	for name, c := range map[string]struct {
		teams, want string
	}{
		"members listed": {`[{"key":"integration","members":[{"email":"Member@Example.com"}]}]`, "member@example.com"},
		"no members":     {`[{"key":"integration","members":[]}]`, ""},
		"not sent":       {`[{"key":"integration"}]`, "member@example.com,gone@example.com"},
	} {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/team-schedule/catalogue":
					_, _ = w.Write([]byte(`{"teams":` + c.teams + `,"zones":[],"shifts":[{"code":"SMEG_A_DAY","family":"SME"}]}`))
				case "/team-schedule/on-duty":
					_, _ = w.Write([]byte(`{"assignments":[
						{"engineer":{"name":"Member","email":"member@example.com"},"teamKey":"integration","shiftCode":"SMEG_A_DAY","tier":"L1"},
						{"engineer":{"name":"Gone","email":"gone@example.com"},"teamKey":"integration","shiftCode":"SMEG_A_DAY","tier":"L1"}]}`))
				default:
					http.NotFound(w, r)
				}
			}))
			defer srv.Close()
			tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"access_token":"t","token_type":"Bearer","expires_in":3600}`))
			}))
			defer tokenSrv.Close()
			cl := NewEntityClient(EntityConfig{BaseURL: srv.URL, TokenURL: tokenSrv.URL, ClientID: "c", ClientSecret: "s"})
			got, err := cl.SMETierHolders(context.Background(), time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC), "integration")
			if err != nil {
				t.Fatalf("SMETierHolders: %v", err)
			}
			var emails []string
			for _, h := range got["L1"] {
				emails = append(emails, h.Email)
			}
			if e := strings.Join(emails, ","); e != c.want {
				t.Fatalf("L1 = %q, want %q", e, c.want)
			}
		})
	}
}
