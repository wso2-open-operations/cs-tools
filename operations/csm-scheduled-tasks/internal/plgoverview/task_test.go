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

package plgoverview

import (
	"bytes"
	"context"
	"errors"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/notify"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/schedule"
)

var runAt = time.Date(2026, 12, 21, 3, 30, 0, 0, time.UTC) // a Monday

func str(s string) *string { return &s }

type fakeSource struct {
	dash        *Dashboard
	eligible    *Eligible
	dashErr     error
	eligibleErr error
	froms       []string
	tos         []string
	limit       int
}

func (f *fakeSource) Dashboard(_ context.Context, from, to string) (*Dashboard, error) {
	f.froms, f.tos = append(f.froms, from), append(f.tos, to)
	return f.dash, f.dashErr
}

func (f *fakeSource) EligibleRegistrations(_ context.Context, from, to string, limit int) (*Eligible, error) {
	f.froms, f.tos = append(f.froms, from), append(f.tos, to)
	f.limit = limit
	return f.eligible, f.eligibleErr
}

type fakeDirectory struct {
	emails map[string]string
	calls  []string
}

func (f *fakeDirectory) UserEmail(_ context.Context, region, userID string) (string, error) {
	f.calls = append(f.calls, region+"/"+userID)
	if e, ok := f.emails[userID]; ok {
		return e, nil
	}
	return "", errors.New("not found")
}

type sent struct {
	to, cc        []string
	subject, body string
	images        []notify.Attachment
}

type fakeEmail struct{ got []sent }

func (f *fakeEmail) SendEmail(_ context.Context, to, cc []string, subject, body string) error {
	f.got = append(f.got, sent{to: to, cc: cc, subject: subject, body: body})
	return nil
}

func (f *fakeEmail) SendEmailWithAttachments(_ context.Context, to, cc []string, subject, body string, a []notify.Attachment) error {
	f.got = append(f.got, sent{to, cc, subject, body, a})
	return nil
}

func sample() *fakeSource {
	s := sampleSource()
	s.dash.Summary.TotalRegistrations = 15 // more than the trend's 13: registrations with no region are in it
	return s
}

func sampleSource() *fakeSource {
	return &fakeSource{
		dash: &Dashboard{
			RegistrationsOverTime: TimeSeries{
				Buckets: []string{"2026-12-19", "2026-12-20"},
				Series: []Series{
					{Label: "Choreo Cloud Registrations", Counts: []int{4, 9}},
					{Label: "sri lanka", Counts: []int{1, 2}},
				},
			},
			RegistrationsByRegion:       []CountByLabel{{"us", 8}, {"OTHER", 2}},
			RegistrationsByEntryProduct: []CountByLabel{{"API Platform", 5}},
			ActivationsByProduct:        []CountByLabel{{"Identity Platform", 3}},
			UTMCampaigns:                []CountByLabel{{"launch", 6}, {"NOT_RECORDED", 4}},
			EmailClassification:         []CountByLabel{{"CORPORATE", 7}, {"UNKNOWN", 2}},
			QualificationOverview:       []CountByLabel{{"NOT_ASSESSED", 1}, {"ELIGIBLE", 3}},
			QualifiedByCampaign:         []CampaignQualification{{Label: "launch", Eligible: 2, NotAssessed: 1}},
		},
		eligible: &Eligible{Total: 2, Registrations: []Row{
			{MoesifCompanyID: str("co-1"), OwnerUserID: str("u-1"), Region: str("us"), RegisteredOn: runAt.Add(-24 * time.Hour),
				EntryProduct: "API Platform", UTMCampaign: str("launch"), SubscriptionTier: str("TRIAL_EXTENDED")},
			{MoesifCompanyID: str("co-2"), OwnerUserID: str("u-2"), RegisteredOn: runAt.Add(-48 * time.Hour), EntryProduct: "Identity Platform"},
		}},
	}
}

func send(t *testing.T, src Source, dir Directory, to []string, opts Options) []sent {
	t.Helper()
	e := &fakeEmail{}
	opts.EmailsEnabled = true
	if err := SendReport(src, dir, e, to, []string{"cc@example.com"}, opts, func() time.Time { return runAt })(context.Background()); err != nil {
		t.Fatalf("send: %v", err)
	}
	return e.got
}

func TestTheReportShowsTheChartsAndTheTableWithMaskedEmails(t *testing.T) {
	src := sample()
	dir := &fakeDirectory{emails: map[string]string{"u-1": "Jane.Doe@Example.COM", "u-2": "ops@acme.example"}}
	got := send(t, src, dir, []string{"lead@example.com"}, Options{})
	if len(got) != 1 {
		t.Fatalf("sent %d mails, want 1", len(got))
	}
	m := got[0]
	if m.subject != "PLG Overview: weekly report (2026-12-14 to 2026-12-21)" || m.to[0] != "lead@example.com" || m.cc[0] != "cc@example.com" {
		t.Errorf("mail = %q to %v cc %v", m.subject, m.to, m.cc)
	}
	// The period: the week up to the run, asked of both reads from the same day.
	if len(src.froms) != 2 || src.froms[0] != "2026-12-14" || src.froms[1] != "2026-12-14" || src.limit != DefaultMaxRows {
		t.Errorf("reads = %v limit %d, want both from 2026-12-14 and %d rows", src.froms, src.limit, DefaultMaxRows)
	}
	// Every chart is a real PNG carried inline, and the email refers to each by its Content-ID.
	if len(m.images) != 8 {
		t.Fatalf("%d images, want the eight charts", len(m.images))
	}
	for _, a := range m.images {
		if _, err := png.Decode(bytes.NewReader(a.Content)); err != nil || !a.Inline || a.ContentType != "image/png" {
			t.Errorf("%s is not an inline PNG (%v)", a.ContentName, err)
		}
		if !strings.Contains(m.body, `src="cid:`+a.ContentID+`"`) {
			t.Errorf("the email does not refer to %s", a.ContentID)
		}
	}
	// The words a client shows when it blocks images carry the figures.
	for _, want := range []string{
		"Registration trends: 2026-12-19 4, 2026-12-20 9", "Registrations by region: us 8, Other 2",
		"Organisations by activated product (created by tracking console access events): Identity Platform 3", "UTM campaigns of the registrations: launch 6, Not recorded 4",
		"Email classification: Corporate 7, Personal 0, Disposable 0, Internal 0",
		"Qualification overview: Not assessed 1, Eligible 3", "Qualified registrations with UTM campaign: launch 3",
	} {
		if !strings.Contains(m.body, want) {
			t.Errorf("the alt text does not contain %q", want)
		}
	}
	// The headline figures: the period's registrations (the summary's total, not the trend's 4 + 9) and the eligible corporate table's total.
	// There is no activations total: the chart shows each product's own.
	for _, want := range []string{"Registrations", ">15<", "Corporate Registrations", ">2<"} {
		if !strings.Contains(m.body, want) {
			t.Errorf("the headline tiles do not contain %q", want)
		}
	}
	if strings.Contains(m.body, "Organisations activated<") || strings.Contains(m.body, "opened a console") {
		t.Error("the headline tiles carry an activations total")
	}
	for _, want := range []string{
		"console access events", "Corporate Registrations", "Organisation id",
		"co-1", "launch", "2026-12-20", // the first row registered a day before the run
		"***@example.com", "***@acme.example",
	} {
		if !strings.Contains(m.body, strings.TrimSpace(want)) {
			t.Errorf("the mail does not contain %q", want)
		}
	}
	// The owner's id and the tier are used (to look the email up) or kept, but not shown.
	for _, hidden := range []string{"u-1", "u-2", "Trial extended", "Owner user id", ">Tier<"} {
		if strings.Contains(m.body, hidden) {
			t.Errorf("the table shows %q", hidden)
		}
	}
	// Never the address, only its masked form; "unknown" is not a class of email.
	for _, leak := range []string{"jane.doe", "Jane.Doe", "ops@acme", "UNKNOWN", "Unknown"} {
		if strings.Contains(m.body, leak) {
			t.Errorf("the mail contains %q", leak)
		}
	}
	if len(dir.calls) != 2 || dir.calls[0] != "us/u-1" || dir.calls[1] != "/u-2" {
		t.Errorf("directory lookups = %v, want one per owner, by the organisation's region", dir.calls)
	}
}

func TestAnOwnerWhoCannotBeLookedUpShowsADashAndDoesNotFailTheRun(t *testing.T) {
	dir := &fakeDirectory{emails: map[string]string{"u-1": "jane@example.com"}} // u-2 is not found
	got := send(t, sample(), dir, []string{"lead@example.com"}, Options{})
	if len(got) != 1 || !strings.Contains(got[0].body, "The email of 1 owner could not be looked up") {
		t.Fatalf("mail = %+v, want one that says one email could not be looked up", got)
	}
	if !strings.Contains(got[0].body, "***@example.com") {
		t.Errorf("the owner who was found is not masked in the table")
	}
}

func TestWithNoDirectoryTheTableSaysWhyItHasNoEmails(t *testing.T) {
	got := send(t, sample(), nil, []string{"lead@example.com"}, Options{})
	if len(got) != 1 || !strings.Contains(got[0].body, "no Cloud Directory is configured") || strings.Contains(got[0].body, "***@") {
		t.Errorf("mail = %+v, want the note and no masked address", got)
	}
}

func TestAnEmptyTableIsStillSentWithTheCharts(t *testing.T) {
	src := sample()
	src.eligible = &Eligible{}
	got := send(t, src, &fakeDirectory{}, []string{"lead@example.com"}, Options{})
	if len(got) != 1 || !strings.Contains(got[0].body, "is both corporate and eligible") || len(got[0].images) != 8 {
		t.Errorf("mail = %+v, want the charts and the note that no registration qualifies", got)
	}
}

func TestMoreRowsThanTheCapSaysSo(t *testing.T) {
	src := sample()
	src.eligible.Total = 250
	got := send(t, src, &fakeDirectory{}, []string{"lead@example.com"}, Options{MaxRows: 2})
	if len(got) != 1 || !strings.Contains(got[0].body, "Showing the newest 2 of 250") || src.limit != 2 {
		t.Errorf("mail = %+v limit %d, want the cap in the note and asked of entity-service", got, src.limit)
	}
}

func TestNothingIsSentWithoutAnAudienceOrWithEmailsOff(t *testing.T) {
	src := sample()
	e := &fakeEmail{}
	if err := SendReport(src, nil, e, nil, nil, Options{EmailsEnabled: true}, func() time.Time { return runAt })(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := SendReport(src, nil, e, []string{"lead@example.com"}, nil, Options{}, func() time.Time { return runAt })(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(e.got) != 0 || len(src.froms) != 0 {
		t.Errorf("mails %d, reads %d; want none of either", len(e.got), len(src.froms))
	}
}

func TestAReadFailureFailsTheRun(t *testing.T) {
	for name, src := range map[string]*fakeSource{
		"the dashboard": {dashErr: errors.New("down")},
		"the table":     func() *fakeSource { s := sample(); s.eligibleErr = errors.New("down"); return s }(),
	} {
		e := &fakeEmail{}
		err := SendReport(src, nil, e, []string{"lead@example.com"}, nil, Options{EmailsEnabled: true}, func() time.Time { return runAt })(context.Background())
		if err == nil || len(e.got) != 0 {
			t.Errorf("%s failing: err %v, mails %d; want an error and no mail", name, err, len(e.got))
		}
	}
}

func TestMaskEmailShowsOnlyTheDomain(t *testing.T) {
	for in, want := range map[string]string{
		"jane@example.com":        "***@example.com",
		" Jane.Doe@Example.COM ":  "***@example.com",
		"a+b@sub.example.co.uk":   "***@sub.example.co.uk",
		"":                        "",
		"not an email":            "",
		"@example.com":            "",
		"jane@":                   "",
		"Jane <jane@example.com>": "",
		"a@b.com, c@d.com":        "",
		"jane@exa mple.com":       "",
		`"jane@x"@example.com`:    "", // a quoted local part is refused, as the other reports refuse it
	} {
		if got := MaskEmail(in); got != want {
			t.Errorf("MaskEmail(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestTheWindowFollowsTheClaimedPeriodNotTheClock(t *testing.T) {
	src := sample()
	e := &fakeEmail{}
	period := runAt.AddDate(0, 0, -3) // the run was due on Friday and succeeds on Monday
	ctx := schedule.WithPeriod(context.Background(), period)
	if err := SendReport(src, nil, e, []string{"lead@example.com"}, nil, Options{EmailsEnabled: true}, func() time.Time { return runAt })(ctx); err != nil {
		t.Fatal(err)
	}
	if want := period.AddDate(0, 0, -DefaultDays).Format("2006-01-02"); src.froms[0] != want {
		t.Errorf("from = %s, want %s (the period's, not the clock's)", src.froms[0], want)
	}
	// Both reads stop at the end of the period's own day, not at now.
	if want := period.AddDate(0, 0, 1).Format("2006-01-02"); len(src.tos) != 2 || src.tos[0] != want || src.tos[1] != want {
		t.Errorf("to = %v, want %s on both reads", src.tos, want)
	}
}

func TestACancelledRunStopsLookingUpOwners(t *testing.T) {
	dir := &fakeDirectory{emails: map[string]string{"u-1": "jane@example.com"}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	e := &fakeEmail{}
	err := SendReport(sample(), dir, e, []string{"lead@example.com"}, nil, Options{EmailsEnabled: true}, func() time.Time { return runAt })(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if len(dir.calls) != 0 || len(e.got) != 0 {
		t.Errorf("lookups %v, mails %d; want none after cancellation", dir.calls, len(e.got))
	}
}

func TestEmptyCampaignCardsLeaveRoomForTheirMessage(t *testing.T) {
	d := sampleSource().dash
	d.UTMCampaigns, d.QualifiedByCampaign = nil, nil
	_, images, err := buildReport(d, "2026-12-14", "2026-12-21", 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range images {
		if a.ContentName != "campaign.png" && a.ContentName != "qualified.png" {
			continue
		}
		cfg, err := png.DecodeConfig(bytes.NewReader(a.Content))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Height < emptyCardHeight*chartScale {
			t.Errorf("%s is %dpx tall, want at least %d", a.ContentName, cfg.Height, emptyCardHeight*chartScale)
		}
	}
}

func TestTheTrendEndsOnTheReportsLastDay(t *testing.T) {
	d := sampleSource().dash
	d.RegistrationsOverTime = TimeSeries{
		Buckets: []string{"2026-12-19", "2026-12-20", "2026-12-21"},
		Series:  []Series{{Label: "Choreo Cloud Registrations", Counts: []int{4, 9, 7}}},
	}
	// The report ends on the 20th; the read, sent `to` the 21st, also returned that day's bucket.
	report, _, err := buildReport(d, "2026-12-13", "2026-12-20", 0)
	if err != nil {
		t.Fatal(err)
	}
	if want := "Registration trends: 2026-12-19 4, 2026-12-20 9"; !strings.Contains(report.Trend.Alt, want) || strings.Contains(report.Trend.Alt, "2026-12-21") {
		t.Errorf("trend alt = %q, want it to end on the 20th (%q)", report.Trend.Alt, want)
	}
}

func TestTheWindowNoteCountsDaysBetweenTheDates(t *testing.T) {
	if got := windowDays("2026-12-14", "2026-12-21"); got != 7 {
		t.Fatalf("windowDays = %d, want 7", got)
	}
	if got := windowDays("bad", "2026-12-21"); got != 0 {
		t.Fatalf("windowDays on a bad date = %d, want 0", got)
	}
}
