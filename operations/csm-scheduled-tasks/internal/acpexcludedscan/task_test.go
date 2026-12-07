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

package acpexcludedscan

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

type fakeSearch struct {
	calls    int
	projects []map[string]any
}

func (f *fakeSearch) SearchProjects(_ context.Context, _ []byte) ([]byte, error) {
	f.calls++
	return json.Marshal(map[string]any{"projects": f.projects, "total": len(f.projects), "hasMore": false})
}

type sent struct {
	to, cc        []string
	subject, body string
}

type fakeEmail struct{ got []sent }

func (f *fakeEmail) SendEmail(_ context.Context, to, cc []string, subject, body string) error {
	f.got = append(f.got, sent{to, cc, subject, body})
	return nil
}

func flagged(key, name string) map[string]any {
	return map[string]any{"id": "00000000-0000-0000-0000-000000000001", "key": key, "name": name,
		"closureState": "Open", "suspensionProcessOverridden": true}
}

func TestSendReportMailsTheStandingRecipients(t *testing.T) {
	s := &fakeSearch{projects: []map[string]any{flagged("PRJ-EXAMPLE-1", "Example One")}}
	e := &fakeEmail{}
	to := []string{"jane.doe@example.com"}
	if err := SendReport(s, e, to, nil, Options{PortalBaseURL: "https://csm.example.com", EmailsEnabled: true})(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(e.got) != 1 {
		t.Fatalf("sent %d mails, want 1", len(e.got))
	}
	m := e.got[0]
	if m.subject != Subject || len(m.to) != 1 || m.to[0] != "jane.doe@example.com" {
		t.Errorf("mail = %+v", m)
	}
	if !strings.Contains(m.body, "PRJ-EXAMPLE-1") || !strings.Contains(m.body, "/customers/projects/00000000-0000-0000-0000-000000000001") {
		t.Error("body must list the project with its link")
	}
}

func TestSendReportWithEmptyStandingListSendsNothing(t *testing.T) {
	s := &fakeSearch{projects: []map[string]any{flagged("PRJ-EXAMPLE-1", "Example One")}}
	e := &fakeEmail{}
	if err := SendReport(s, e, nil, nil, Options{EmailsEnabled: true})(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(e.got) != 0 || s.calls != 0 {
		t.Errorf("mails=%d searches=%d, want none: nobody to send to", len(e.got), s.calls)
	}
}

func TestSendReportWithNoFlaggedProjectSendsNothing(t *testing.T) {
	// Only an unflagged project comes back (an older entity-service): the
	// guard leaves nothing, so nothing is sent.
	s := &fakeSearch{projects: []map[string]any{{"id": "x", "key": "PRJ-EXAMPLE-9", "name": "Unflagged", "suspensionProcessOverridden": false}}}
	e := &fakeEmail{}
	if err := SendReport(s, e, []string{"jane.doe@example.com"}, nil, Options{EmailsEnabled: true})(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(e.got) != 0 {
		t.Errorf("sent %d mails, want none", len(e.got))
	}
}

func TestSendReportDisabledEmailsDoNothing(t *testing.T) {
	s := &fakeSearch{projects: []map[string]any{flagged("PRJ-EXAMPLE-1", "Example One")}}
	e := &fakeEmail{}
	if err := SendReport(s, e, []string{"jane.doe@example.com"}, nil, Options{EmailsEnabled: false})(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(e.got) != 0 || s.calls != 0 {
		t.Errorf("mails=%d searches=%d, want none", len(e.got), s.calls)
	}
}
