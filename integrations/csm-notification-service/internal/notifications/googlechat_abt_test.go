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
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/integrations/csm-notification-service/internal/abtalerts"
)

const testRuleAudience = abtalerts.AudiencePrefix + "rule-1"

func captureCard(t *testing.T) (*httptest.Server, *chatCardMessage, *string) {
	t.Helper()
	var body chatCardMessage
	var rawQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawQuery = r.URL.RawQuery
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	return srv, &body, &rawQuery
}

// TestSendABTCaseAlert_SendsExpectedCard checks the heading leads, then the
// ABT team, severity, product and project; the case reference links to the
// case; dynamic text is escaped; and there is no thread (an alert must stand
// out as its own message).
func TestSendABTCaseAlert_SendsExpectedCard(t *testing.T) {
	srv, body, rawQuery := captureCard(t)
	c := NewGoogleChatClient(GoogleChatConfig{})
	c.SetABTAlertSpaces(map[string][]string{testRuleAudience: {srv.URL}})

	err := c.SendABTCaseAlert(context.Background(), testRuleAudience, ABTCaseAlert{
		Heading: "WoW", Detail: "was Awaiting <Info>", Team: "Draco",
		SeverityLabel: "High (P2)", SeverityColor: "#F97316",
		ProductName: "API Manager", ProjectName: "Tom & Jerry",
		CaseNumber: "CS0001001", WSO2CaseID: "WSO2-1000", CaseTitle: "Gateway <down>",
		CaseLink: "https://csm.example.com/cases/CASE-1",
	})
	if err != nil {
		t.Fatalf("SendABTCaseAlert: %v", err)
	}
	if body.Thread != nil {
		t.Errorf("Thread = %+v, want nil", body.Thread)
	}
	if strings.Contains(*rawQuery, "messageReplyOption") {
		t.Errorf("query %q asks for a thread reply", *rawQuery)
	}
	if got := body.CardsV2[0].CardID; got != "abt-case-alert" {
		t.Errorf("CardID = %q, want abt-case-alert", got)
	}
	top, ref, label := cardParts(t, body.CardsV2[0].Card)
	wantTop := `<b>WoW</b> · was Awaiting &lt;Info&gt;<br>` +
		`<font color="#5F6368"><b>Draco</b></font><br>` +
		`<font color="#F97316"><b>High (P2)</b></font><br>` +
		`<b>API Manager</b> · Tom &amp; Jerry`
	if top != wantTop {
		t.Errorf("top text = %q, want %q", top, wantTop)
	}
	if want := `<a href="https://csm.example.com/cases/CASE-1">CS0001001 · WSO2-1000</a>`; ref != want {
		t.Errorf("case reference = %q, want %q", ref, want)
	}
	if label != "Gateway <down>" {
		t.Errorf("label = %q, want the subject verbatim", label)
	}
}

// ABTSLAAlert names the clock and tier in the SLA card's colours, and a
// security report in its heading; a case with no severity has no severity line.
func TestABTSLAAlert(t *testing.T) {
	a := ABTSLAAlert("response", "75", false, "HIGH", "Draco", "API Manager 4.3.0", "CS1", "WSO2-1", "Down",
		"https://csm.example/cases/1")
	if a.Heading != "Response SLA at Risk" || a.HeadingColor != "#EA580C" || a.Detail != "75%" ||
		a.SeverityLabel != "High (P2)" || a.Team != "Draco" || a.ProductName != "API Manager 4.3.0" ||
		a.CaseNumber != "CS1" || a.WSO2CaseID != "WSO2-1" {
		t.Errorf("75%% card = %+v", a)
	}
	a = ABTSLAAlert("resolution", "100", true, "", "Draco", "", "CS2", "", "", "")
	if a.Heading != "Security Report · Resolution SLA Violated" || a.HeadingColor != "#DC2626" || a.Detail != "100%" ||
		a.SeverityLabel != "" {
		t.Errorf("100%% security report card = %+v", a)
	}
}

func TestSendABTCaseAlert_SeverityChangeShowsOldAndNew(t *testing.T) {
	srv, body, _ := captureCard(t)
	c := NewGoogleChatClient(GoogleChatConfig{})
	c.SetABTAlertSpaces(map[string][]string{testRuleAudience: {srv.URL}})

	err := c.SendABTCaseAlert(context.Background(), testRuleAudience, ABTCaseAlert{
		Heading: "Severity Raised", Team: "Vega",
		OldSeverityLabel: "Medium (P3)", OldSeverityColor: "#7C3AED",
		SeverityLabel: "Critical (P1)", SeverityColor: "#DC2626",
		CaseNumber: "CS0001002",
	})
	if err != nil {
		t.Fatalf("SendABTCaseAlert: %v", err)
	}
	top, _, _ := cardParts(t, body.CardsV2[0].Card)
	want := `<b>Severity Raised</b><br><font color="#5F6368"><b>Vega</b></font><br>` +
		`<font color="#7C3AED"><b>Medium (P3)</b></font> → <font color="#DC2626"><b>Critical (P1)</b></font>`
	if top != want {
		t.Errorf("top text = %q, want %q", top, want)
	}
}

func TestSendABTCaseAlert_RequiresCaseNumberAndHeading(t *testing.T) {
	c := NewGoogleChatClient(GoogleChatConfig{})
	if err := c.SendABTCaseAlert(context.Background(), testRuleAudience, ABTCaseAlert{Heading: "New case"}); err == nil {
		t.Error("want an error without a case number")
	}
	if err := c.SendABTCaseAlert(context.Background(), testRuleAudience, ABTCaseAlert{CaseNumber: "CS1"}); err == nil {
		t.Error("want an error without a heading")
	}
}

// TestABTAlertSpaces_OnlyUnderTheirPrefix checks a rule audience resolves
// only from the rule spaces (never a static or team space of the same text),
// and SetABTAlertSpaces keeps nothing outside the prefix.
func TestABTAlertSpaces_OnlyUnderTheirPrefix(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)

	c := NewGoogleChatClient(GoogleChatConfig{
		AudienceSpaces: []GoogleChatAudienceSpace{{Audience: testRuleAudience, WebhookURL: srv.URL}},
	})
	c.SetTeamAudienceSpaces(map[string]string{testRuleAudience: srv.URL})
	if c.HasAudienceSpace(testRuleAudience) {
		t.Fatal("a rule audience resolved from a static or team space")
	}

	c.SetABTAlertSpaces(map[string][]string{
		"Draco": {srv.URL}, testRuleAudience: {srv.URL}, abtalerts.AudiencePrefix + "blank": {" "},
	})
	if c.HasAudienceSpace("Draco") {
		t.Error("SetABTAlertSpaces kept an audience outside its prefix")
	}
	if c.HasAudienceSpace(abtalerts.AudiencePrefix + "blank") {
		t.Error("SetABTAlertSpaces kept a blank URL")
	}
	if !c.HasAudienceSpace(testRuleAudience) {
		t.Fatal("rule audience not resolved after SetABTAlertSpaces")
	}

	c.SetABTAlertSpaces(nil)
	// Nothing is posted, and callers are told so (they log it as skipped,
	// never as sent).
	if err := c.SendABTCaseAlert(context.Background(), testRuleAudience,
		ABTCaseAlert{Heading: "New case", CaseNumber: "CS1"}); !errors.Is(err, ErrNoABTSpace) {
		t.Fatalf("an unconfigured audience = %v, want ErrNoABTSpace", err)
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("posted %d times after the rule spaces were cleared, want 0", n)
	}
}

// A relative case link (CSM_PORTAL_WEB_BASE_URL unset) made Google Chat take
// the card and draw it blank: an ABT card shows the reference in bold
// instead. Only the ABT cards check this; the shared caseRefWidget is as
// before.
func TestSendABTCaseAlert_RelativeLinkIsNotALink(t *testing.T) {
	for link, want := range map[string]string{
		"/cases/CASE-1":                        `<b>CS0001001</b>`,
		"":                                     `<b>CS0001001</b>`,
		"javascript:alert(1)":                  `<b>CS0001001</b>`,
		"https://csm.example.com/cases/CASE-1": `<a href="https://csm.example.com/cases/CASE-1">CS0001001</a>`,
	} {
		srv, body, _ := captureCard(t)
		c := NewGoogleChatClient(GoogleChatConfig{})
		c.SetABTAlertSpaces(map[string][]string{testRuleAudience: {srv.URL}})
		if err := c.SendABTCaseAlert(context.Background(), testRuleAudience,
			ABTCaseAlert{Heading: "WoW", CaseNumber: "CS0001001", CaseLink: link}); err != nil {
			t.Fatalf("link %q: SendABTCaseAlert: %v", link, err)
		}
		_, ref, _ := cardParts(t, body.CardsV2[0].Card)
		if ref != want {
			t.Errorf("link %q: reference = %q, want %q", link, ref, want)
		}
	}
}

// statusServer answers every post with status and counts them.
func statusServer(t *testing.T, status int) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n.Add(1)
		w.WriteHeader(status)
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

// A space with two webhooks posts through the first, and through the second
// only when the first is revoked (a permanent 4xx). A timeout or 5xx is
// returned for a retry instead, since the card may have landed.
func TestSendABTCaseAlert_FallsBackToTheSpacesNextWebhook(t *testing.T) {
	card := ABTCaseAlert{Heading: "WoW", CaseNumber: "CS1"}
	tests := []struct {
		name          string
		first         int
		wantErr       bool
		wantSecondHit int32
	}{
		{"first works", http.StatusOK, false, 0},
		{"first revoked", http.StatusNotFound, false, 1},
		{"first forbidden", http.StatusForbidden, false, 1},
		{"first down", http.StatusServiceUnavailable, true, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			first, firstHits := statusServer(t, tt.first)
			second, secondHits := statusServer(t, http.StatusOK)
			c := NewGoogleChatClient(GoogleChatConfig{})
			c.SetABTAlertSpaces(map[string][]string{testRuleAudience: {first.URL, second.URL}})
			err := c.SendABTCaseAlert(context.Background(), testRuleAudience, card)
			if (err != nil) != tt.wantErr {
				t.Errorf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if firstHits.Load() != 1 || secondHits.Load() != tt.wantSecondHit {
				t.Errorf("posts = %d then %d, want 1 then %d", firstHits.Load(), secondHits.Load(), tt.wantSecondHit)
			}
		})
	}
	t.Run("every webhook revoked", func(t *testing.T) {
		first, _ := statusServer(t, http.StatusNotFound)
		second, _ := statusServer(t, http.StatusNotFound)
		c := NewGoogleChatClient(GoogleChatConfig{})
		c.SetABTAlertSpaces(map[string][]string{testRuleAudience: {first.URL, second.URL}})
		if err := c.SendABTCaseAlert(context.Background(), testRuleAudience, card); err == nil {
			t.Error("err = nil, want the last rejection")
		}
	})
}

// An ABT space's webhook is typed by a person, so a redirect it answers with
// is not followed: the card never reaches where it points.
func TestSendABTCaseAlert_FollowsNoRedirect(t *testing.T) {
	var elsewhere atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		elsewhere.Add(1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()
	space := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	defer space.Close()
	c := NewGoogleChatClient(GoogleChatConfig{})
	c.SetABTAlertSpaces(map[string][]string{testRuleAudience: {space.URL}})
	err := c.SendABTCaseAlert(context.Background(), testRuleAudience, ABTCaseAlert{Heading: "New Case", CaseNumber: "CS1"})
	if err == nil {
		t.Error("a redirect was taken as delivered")
	}
	if n := elsewhere.Load(); n != 0 {
		t.Errorf("the card followed the redirect %d times, want 0", n)
	}
}

// A case with no team, which only a "No ABT assigned" space takes, names that
// scope where the team goes.
func TestSendABTCaseAlert_NoTeamReadsNoABTAssigned(t *testing.T) {
	srv, body, _ := captureCard(t)
	c := NewGoogleChatClient(GoogleChatConfig{})
	c.SetABTAlertSpaces(map[string][]string{testRuleAudience: {srv.URL}})
	if err := c.SendABTCaseAlert(context.Background(), testRuleAudience,
		ABTSLAAlert("response", "75", false, "", " ", "API Manager", "CS0001", "", "Down", "")); err != nil {
		t.Fatalf("SendABTCaseAlert: %v", err)
	}
	top, _, _ := cardParts(t, body.CardsV2[0].Card)
	want := `<font color="#EA580C"><b>Response SLA at Risk</b></font> · 75%<br>` +
		`<font color="#5F6368"><b>No ABT assigned</b></font><br><b>API Manager</b>`
	if top != want {
		t.Errorf("top text = %q, want %q", top, want)
	}
}

// rateLimitServer answers the first limited posts with a 429 carrying
// retryAfter, then 200, and counts every post.
func rateLimitServer(t *testing.T, limited int32, retryAfter string) (*httptest.Server, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if n.Add(1) <= limited {
			if retryAfter != "" {
				w.Header().Set("Retry-After", retryAfter)
			}
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(srv.Close)
	return srv, &n
}

// A 429 is tried once more on the same webhook after Retry-After, within the
// caller's deadline; never a third time, never past the cap or the deadline,
// and a 429 never falls back to the space's next webhook.
func TestSendABTCaseAlert_RetriesARateLimitOnce(t *testing.T) {
	card := ABTCaseAlert{Heading: "WoW", CaseNumber: "CS1"}
	tests := []struct {
		name       string
		limited    int32
		retryAfter string
		timeout    time.Duration
		wantErr    bool
		wantHits   int32
	}{
		{"limited once", 1, "1", 0, false, 2},
		{"limited twice", 2, "1", 0, true, 2},
		{"Retry-After past the cap", 1, "60", 0, true, 1},
		{"no room before the deadline", 1, "1", 1500 * time.Millisecond, true, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			first, hits := rateLimitServer(t, tt.limited, tt.retryAfter)
			second, secondHits := statusServer(t, http.StatusOK)
			c := NewGoogleChatClient(GoogleChatConfig{})
			c.SetABTAlertSpaces(map[string][]string{testRuleAudience: {first.URL, second.URL}})
			ctx := context.Background()
			if tt.timeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, tt.timeout)
				defer cancel()
			}
			err := c.SendABTCaseAlert(ctx, testRuleAudience, card)
			if (err != nil) != tt.wantErr {
				t.Errorf("err = %v, wantErr %v", err, tt.wantErr)
			}
			if hits.Load() != tt.wantHits || secondHits.Load() != 0 {
				t.Errorf("posts = %d then %d, want %d then 0", hits.Load(), secondHits.Load(), tt.wantHits)
			}
		})
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	for v, want := range map[string]time.Duration{
		"":                              0,
		"0":                             0,
		"-3":                            0,
		"soon":                          0,
		"2":                             2 * time.Second,
		"99999999999":                   time.Hour,
		"Tue, 01 Dec 2026 10:00:03 GMT": 3 * time.Second,
		"Tue, 01 Dec 2026 09:59:00 GMT": 0,
	} {
		if got := parseRetryAfter(v, now); got != want {
			t.Errorf("parseRetryAfter(%q) = %v, want %v", v, got, want)
		}
	}
}
