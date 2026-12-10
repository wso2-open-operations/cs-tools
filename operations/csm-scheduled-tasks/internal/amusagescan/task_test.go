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

package amusagescan_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/amusagescan"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/deprecatedusagereport"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/eolusagereport"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/notify"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/schedule"
)

type fakeEOL struct {
	report  eolusagereport.Report
	err     error
	calls   int
	gotAsOf string
}

func (f *fakeEOL) Report(_ context.Context, asOf string) (eolusagereport.Report, error) {
	f.calls++
	f.gotAsOf = asOf
	return f.report, f.err
}

type fakeDep struct {
	report  deprecatedusagereport.Report
	err     error
	calls   int
	gotAsOf string
}

func (f *fakeDep) Report(_ context.Context, asOf string) (deprecatedusagereport.Report, error) {
	f.calls++
	f.gotAsOf = asOf
	return f.report, f.err
}

type sentMail struct {
	to, cc        []string
	subject, body string
}

type fakeEmail struct {
	sent []sentMail
	// failTo makes a send fail when its first To is in it.
	failTo map[string]bool
	// cancelAfter, when set, cancels the run's context after that many sends.
	cancelAfter int
	cancel      context.CancelFunc
	// ctxErrs records whether each send's context was already done.
	ctxDone []bool
}

func (f *fakeEmail) SendEmail(ctx context.Context, to, cc []string, subject, body string) error {
	f.ctxDone = append(f.ctxDone, ctx.Err() != nil)
	if len(to) > 0 && f.failTo[to[0]] {
		return errors.New("rejected")
	}
	if f.cancel != nil && len(f.sent)+1 == f.cancelAfter {
		defer f.cancel()
	}
	f.sent = append(f.sent, sentMail{to, cc, subject, body})
	return nil
}

func status(s string) *string { return &s }

// at is 05:00 UTC (10:30 in Colombo) on the date.
func at(y int, m time.Month, d int) func() time.Time {
	return func() time.Time { return time.Date(y, m, d, 5, 0, 0, 0, time.UTC) }
}

// Fictional data: two managers, one account without a manager, one manager
// whose address is not usable, and a deprecated version past its EOL date
// listed in both reports.
func sample() (*fakeEOL, *fakeDep) {
	alex := &eolusagereport.Person{Name: "Alex Example", Email: "alex@example.com"}
	eol := &fakeEOL{report: eolusagereport.Report{AsOf: "2026-12-07", Regions: []eolusagereport.Region{
		{Region: "EU", Accounts: []eolusagereport.Account{
			{AccountID: "a2", AccountName: "Sample Telco", AccountManager: alex,
				TechnicalOwner: &eolusagereport.Person{Email: "owner.two@example.com"},
				Projects: []eolusagereport.Project{{ProjectID: "p2", ProjectName: "Telco Core", ProjectKey: "TELCO",
					Versions: []eolusagereport.Version{{ProductName: "Product A", Version: "1.1.0", SupportStatus: status("DEPRECATED"), EOLDate: "2026-03-18"}}}}},
			{AccountID: "a4", AccountName: "Bad Address Co", AccountManager: &eolusagereport.Person{Name: "Bad", Email: "Bad <bad@example.com>"},
				Projects: []eolusagereport.Project{{ProjectID: "p4", ProjectName: "Bad", Versions: []eolusagereport.Version{{ProductName: "Product B", Version: "2.0", EOLDate: "2025-01-01"}}}}},
		}},
		{Region: "APAC", Accounts: []eolusagereport.Account{
			{AccountID: "a1", AccountName: "Example Bank", AccountManager: &eolusagereport.Person{Name: "Alex Example", Email: "ALEX@example.com"},
				TechnicalOwner: &eolusagereport.Person{Email: "owner.one@example.com"},
				Projects: []eolusagereport.Project{{ProjectID: "p1", ProjectName: "Bank Prod", ProjectKey: "BANK",
					Versions: []eolusagereport.Version{
						{ProductName: "Product C", Version: "3.2.0", SupportStatus: status("EXTENDED"), EOLDate: "2025-03-31"},
						{ProductName: "Product D", Version: "5.10.0", SupportStatus: status("EXTENDED"), EOLDate: "2025-06-30"},
					}}}},
			{AccountID: "a3", AccountName: "No Manager Ltd",
				Projects: []eolusagereport.Project{{ProjectID: "p3", ProjectName: "Claims", ProjectKey: "CLAIMS",
					Versions: []eolusagereport.Version{{ProductName: "Product D", Version: "5.11.0", SupportStatus: status("EXTENDED"), EOLDate: "2026-07-31"}}}}},
		}},
	}}}
	dep := &fakeDep{report: deprecatedusagereport.Report{AsOf: "2026-12-07", Regions: []deprecatedusagereport.Region{
		{Region: "EU", Accounts: []deprecatedusagereport.Account{
			{AccountID: "a2", AccountName: "Sample Telco", AccountManager: &deprecatedusagereport.Person{Name: "Alex Example", Email: "alex@example.com"},
				Projects: []deprecatedusagereport.Project{{ProjectID: "p2", ProjectName: "Telco Core", ProjectKey: "TELCO",
					Versions: []deprecatedusagereport.Version{{ProductName: "Product A", Version: "1.1.0", SupportStatus: status("DEPRECATED"), EOLDate: "2026-03-18"}}}}},
			{AccountID: "a5", AccountName: "Demo Retail", AccountManager: &deprecatedusagereport.Person{Name: "Sam Sample", Email: "sam@example.com"},
				Projects: []deprecatedusagereport.Project{{ProjectID: "p5", ProjectName: "Retail Online <&>",
					Versions: []deprecatedusagereport.Version{{ProductName: "Product E", Version: "4.1.0", SupportStatus: status("DEPRECATED")}}}}},
		}},
	}}}
	return eol, dep
}

func TestSendReport_OneEmailPerManagerPlusUnassigned(t *testing.T) {
	eol, dep := sample()
	email := &fakeEmail{}
	err := amusagescan.SendReport(eol, dep, email, amusagescan.Recipients{NoAccountManager: []string{"maintainer@example.com"},
		To: []string{"group@example.com", "ALEX@example.com"}, Cc: []string{"lead@example.com", "SAM@example.com", "group@example.com"}},
		amusagescan.Options{EmailsEnabled: true, Now: at(2026, time.December, 7)})(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if eol.gotAsOf != "2026-12-07" || dep.gotAsOf != "2026-12-07" {
		t.Fatalf("asOf = %q / %q", eol.gotAsOf, dep.gotAsOf)
	}
	if len(email.sent) != 3 {
		t.Fatalf("sent %d emails, want 3 (alex, sam, unassigned)", len(email.sent))
	}
	alex, sam, un := email.sent[0], email.sent[1], email.sent[2]

	// To is the manager plus the common "to" (each address once); Cc the
	// common "cc" minus anyone in To.
	if !reflect.DeepEqual(alex.to, []string{"alex@example.com", "group@example.com"}) || !reflect.DeepEqual(alex.cc, []string{"lead@example.com", "SAM@example.com"}) {
		t.Errorf("alex to/cc = %v / %v", alex.to, alex.cc)
	}
	if alex.subject != "EOL and Deprecated Product Usage - Your Accounts - December 2026" {
		t.Errorf("subject = %q", alex.subject)
	}
	for _, want := range []string{
		"EOL and Deprecated Product Usage - December 2026", "Hi Alex,",
		"<strong>As of 2026-12-07</strong>: 2 customer accounts, with 3 EOL product versions and 1 deprecated product version in Primary Production deployments. A deprecated version past its EOL date is in both sections.",
		"EOL product versions <span", "(2 accounts, 3 product versions)", "Deprecated product versions <span", "(1 account, 1 product version)",
		"Past the support EOL date. <strong>Extended</strong>: support continues only at the customer&#39;s request, at extra cost under Extended Life Support (ELS), with limited support and a commitment to migrate.",
		"<strong>Deprecated</strong>: the same level of support continues, but no new subscriptions are offered during this grace period.",
		"This monthly summary lists your customer accounts",
		"Example Bank", "Sample Telco", `rowspan="2"`, "owner.one@example.com", "Technical Owner",
	} {
		if !strings.Contains(alex.body, want) {
			t.Errorf("alex body lacks %q", want)
		}
	}
	if strings.Contains(alex.body, "CS ABT") || strings.Contains(alex.body, "Account Manager<") {
		t.Error("alex body has a CS ABT or Account Manager column")
	}
	// Accounts in name order, not the reports' region order.
	if strings.Index(alex.body, "Example Bank") > strings.Index(alex.body, "Sample Telco") {
		t.Error("accounts not in name order")
	}

	// sam is also in cc: not copied on their own email.
	if !reflect.DeepEqual(sam.to, []string{"sam@example.com", "group@example.com", "ALEX@example.com"}) || !reflect.DeepEqual(sam.cc, []string{"lead@example.com"}) {
		t.Errorf("sam to/cc = %v / %v", sam.to, sam.cc)
	}
	for _, want := range []string{"Hi Sam,", "with 1 deprecated product version in", "Not set", "Retail Online &lt;&amp;&gt;"} {
		if !strings.Contains(sam.body, want) {
			t.Errorf("sam body lacks %q", want)
		}
	}
	if strings.Contains(sam.body, "EOL product versions <span") || strings.Contains(sam.body, "in both sections") {
		t.Error("sam body has an empty EOL section or the both-sections sentence")
	}

	// The unassigned email goes to its own list only: the common cc is not on it.
	if !reflect.DeepEqual(un.to, []string{"maintainer@example.com"}) || un.cc != nil {
		t.Errorf("unassigned to/cc = %v / %v", un.to, un.cc)
	}
	if un.subject != "EOL and Deprecated Product Usage - Customer Accounts Without an Account Manager - December 2026" {
		t.Errorf("unassigned subject = %q", un.subject)
	}
	for _, want := range []string{"Hi,", "they have no usable account manager in CSM: none is set, or the account manager&#39;s email address is not allowed for these emails.",
		"No Manager Ltd", "Bad Address Co", "No account manager set", "Account manager address not allowed",
		"2 customer accounts without a usable account manager, with 2 EOL product versions in"} {
		if !strings.Contains(un.body, want) {
			t.Errorf("unassigned body lacks %q", want)
		}
	}
}

func TestSendReport_AllowedDomainsMoveManagerToUnassigned(t *testing.T) {
	eol, dep := sample()
	email := &fakeEmail{}
	err := amusagescan.SendReport(eol, dep, email, amusagescan.Recipients{NoAccountManager: []string{"maintainer@example.com"}},
		amusagescan.Options{EmailsEnabled: true, Now: at(2026, time.December, 7), AllowedRecipientDomains: []string{"other.example"}})(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(email.sent) != 1 || !strings.Contains(email.sent[0].body, "Example Bank") || !strings.Contains(email.sent[0].body, "Demo Retail") {
		t.Fatalf("want only the unassigned email with every account, got %d", len(email.sent))
	}
}

// A manager address outside the allowed domains (an external address set by
// mistake) is never mailed: the other managers are, and that manager's
// accounts go to the no-AM list instead.
func TestSendReport_ExternalManagerNotMailed(t *testing.T) {
	eol, dep := sample()
	dep.report.Regions[0].Accounts[1].AccountManager.Email = "sam@outside.test"
	email := &fakeEmail{}
	err := amusagescan.SendReport(eol, dep, email, amusagescan.Recipients{NoAccountManager: []string{"maintainer@example.com"}},
		amusagescan.Options{EmailsEnabled: true, Now: at(2026, time.December, 7), AllowedRecipientDomains: []string{"EXAMPLE.com"}})(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range email.sent {
		for _, a := range append(append([]string{}, m.to...), m.cc...) {
			if strings.HasSuffix(a, "@outside.test") {
				t.Fatalf("external address mailed: %v", m.to)
			}
		}
	}
	if len(email.sent) != 2 || !reflect.DeepEqual(email.sent[0].to, []string{"alex@example.com"}) {
		t.Fatalf("want alex's email and the no-AM email, got %d", len(email.sent))
	}
	if un := email.sent[1]; !reflect.DeepEqual(un.to, []string{"maintainer@example.com"}) || !strings.Contains(un.body, "Demo Retail") {
		t.Fatalf("Demo Retail not in the no-AM email: %v", un.to)
	}
}

func TestSendReport_Skips(t *testing.T) {
	cases := []struct {
		name string
		to   []string
		opts amusagescan.Options
	}{
		{"emails disabled", []string{"m@example.com"}, amusagescan.Options{Now: at(2026, time.December, 7)}},
		{"no no-AM recipients", nil, amusagescan.Options{EmailsEnabled: true, Now: at(2026, time.December, 7)}},
		{"second Monday", []string{"m@example.com"}, amusagescan.Options{EmailsEnabled: true, Now: at(2026, time.December, 14)}},
		{"not a Monday", []string{"m@example.com"}, amusagescan.Options{EmailsEnabled: true, Now: at(2026, time.December, 3)}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			eol, dep := sample()
			email := &fakeEmail{}
			if err := amusagescan.SendReport(eol, dep, email, amusagescan.Recipients{NoAccountManager: c.to}, c.opts)(context.Background()); err != nil {
				t.Fatal(err)
			}
			if eol.calls+dep.calls != 0 || len(email.sent) != 0 {
				t.Fatalf("fetched %d, sent %d; want none", eol.calls+dep.calls, len(email.sent))
			}
		})
	}
}

func TestSendReport_RunNowAnyDayAndDebugWithoutTo(t *testing.T) {
	eol, dep := sample()
	inner := &fakeEmail{}
	email := notify.ForReport(inner, []string{"debug@example.com"})
	err := amusagescan.SendReport(eol, dep, email, amusagescan.Recipients{},
		amusagescan.Options{EmailsEnabled: true, AnyDay: true, Now: at(2026, time.December, 9)})(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(inner.sent) != 3 {
		t.Fatalf("sent %d, want 3", len(inner.sent))
	}
	for _, m := range inner.sent {
		if !reflect.DeepEqual(m.to, []string{"debug@example.com"}) || !strings.HasPrefix(m.subject, "[Test copy] ") {
			t.Errorf("not redirected: %v %q", m.to, m.subject)
		}
	}
}

func TestSendReport_RetryUsesClaimedPeriod(t *testing.T) {
	eol, dep := sample()
	email := &fakeEmail{}
	ctx := schedule.WithPeriod(context.Background(), time.Date(2026, time.December, 7, 5, 0, 0, 0, time.UTC))
	err := amusagescan.SendReport(eol, dep, email, amusagescan.Recipients{NoAccountManager: []string{"m@example.com"}},
		amusagescan.Options{EmailsEnabled: true, Now: at(2026, time.December, 10)})(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if eol.gotAsOf != "2026-12-07" || len(email.sent) == 0 {
		t.Fatalf("asOf %q, sent %d", eol.gotAsOf, len(email.sent))
	}
	// No common group configured: the manager alone, no Cc.
	if m := email.sent[0]; !reflect.DeepEqual(m.to, []string{"alex@example.com"}) || m.cc != nil {
		t.Errorf("manager to/cc = %v / %v", m.to, m.cc)
	}
}

func TestSendReport_NothingListedSendsNothing(t *testing.T) {
	email := &fakeEmail{}
	err := amusagescan.SendReport(&fakeEOL{}, &fakeDep{}, email, amusagescan.Recipients{NoAccountManager: []string{"m@example.com"}},
		amusagescan.Options{EmailsEnabled: true, Now: at(2026, time.December, 7)})(context.Background())
	if err != nil || len(email.sent) != 0 {
		t.Fatalf("err %v, sent %d", err, len(email.sent))
	}
}

func TestSendReport_FetchErrorFails(t *testing.T) {
	eol, dep := sample()
	dep.err = errors.New("boom")
	err := amusagescan.SendReport(eol, dep, &fakeEmail{}, amusagescan.Recipients{NoAccountManager: []string{"m@example.com"}},
		amusagescan.Options{EmailsEnabled: true, Now: at(2026, time.December, 7)})(context.Background())
	if err == nil {
		t.Fatal("want error")
	}
}

func TestSendReport_PartialFailureSucceedsWithNotice(t *testing.T) {
	eol, dep := sample()
	email := &fakeEmail{failTo: map[string]bool{"sam@example.com": true}}
	err := amusagescan.SendReport(eol, dep, email, amusagescan.Recipients{NoAccountManager: []string{"maintainer@example.com"}, Cc: []string{"group@example.com"}},
		amusagescan.Options{EmailsEnabled: true, Now: at(2026, time.December, 7)})(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	last := email.sent[len(email.sent)-1]
	if last.cc != nil {
		t.Errorf("notice cc = %v, want none", last.cc)
	}
	if !strings.HasPrefix(last.subject, "[PARTLY FAILED] ") || !strings.Contains(last.body, "sam@example.com") ||
		!reflect.DeepEqual(last.to, []string{"maintainer@example.com"}) {
		t.Fatalf("notice = %v %q", last.to, last.subject)
	}
}

func TestSendReport_AllFailedFails(t *testing.T) {
	eol, dep := sample()
	email := &fakeEmail{failTo: map[string]bool{"alex@example.com": true, "sam@example.com": true, "maintainer@example.com": true}}
	err := amusagescan.SendReport(eol, dep, email, amusagescan.Recipients{NoAccountManager: []string{"maintainer@example.com"}},
		amusagescan.Options{EmailsEnabled: true, Now: at(2026, time.December, 7)})(context.Background())
	if err == nil {
		t.Fatal("want error when every email failed")
	}
}

func TestSendReport_CancelledContextStopsAndFails(t *testing.T) {
	eol, dep := sample()
	ctx, cancel := context.WithCancel(context.Background())
	email := &fakeEmail{cancelAfter: 1, cancel: cancel}
	err := amusagescan.SendReport(eol, dep, email, amusagescan.Recipients{NoAccountManager: []string{"maintainer@example.com"}},
		amusagescan.Options{EmailsEnabled: true, Now: at(2026, time.December, 7)})(ctx)
	if err == nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("want a cancellation error, got %v", err)
	}
	if len(email.sent) != 1 {
		t.Fatalf("sent %d after cancellation, want 1", len(email.sent))
	}
	if strings.Contains(err.Error(), "@") {
		t.Errorf("error carries an address: %v", err)
	}
}

func TestSendReport_NoticeUsesFreshContextAndCommand(t *testing.T) {
	eol, dep := sample()
	// The run's context ends right after the no-AM email (the second email
	// that goes out); the notice after it must still be sent.
	ctx, cancel := context.WithCancel(context.Background())
	email := &fakeEmail{failTo: map[string]bool{"sam@example.com": true}, cancelAfter: 2, cancel: cancel}
	err := amusagescan.SendReport(eol, dep, email, amusagescan.Recipients{NoAccountManager: []string{"maintainer@example.com"}},
		amusagescan.Options{EmailsEnabled: true, Now: at(2026, time.December, 7)})(ctx)
	if err != nil {
		t.Fatal(err)
	}
	notice := email.sent[len(email.sent)-1]
	if !strings.HasPrefix(notice.subject, "[PARTLY FAILED] ") || email.ctxDone[len(email.ctxDone)-1] {
		t.Fatalf("notice not sent on a live context: %q", notice.subject)
	}
	if !strings.Contains(notice.body, "--run-now=account_manager_product_usage_report --managers=sam@example.com") {
		t.Errorf("notice lacks the --managers command: %s", notice.body)
	}
	if strings.Contains(notice.body, "--recipients and") {
		t.Error("notice still points at --recipients for resending")
	}
}

func TestSendReport_NoticeFailureFailsRunWithCountsOnly(t *testing.T) {
	eol, dep := sample()
	email := &fakeEmail{failTo: map[string]bool{"sam@example.com": true, "maintainer@example.com": true}}
	err := amusagescan.SendReport(eol, dep, email, amusagescan.Recipients{NoAccountManager: []string{"maintainer@example.com"}},
		amusagescan.Options{EmailsEnabled: true, Now: at(2026, time.December, 7)})(context.Background())
	if err == nil || !strings.Contains(err.Error(), "1 of 2 account manager emails failed") {
		t.Fatalf("want a counts-only error, got %v", err)
	}
	if strings.Contains(err.Error(), "@") {
		t.Errorf("error carries an address: %v", err)
	}
}

func TestSendReport_OnlyManagers(t *testing.T) {
	eol, dep := sample()
	email := &fakeEmail{}
	err := amusagescan.SendReport(eol, dep, email, amusagescan.Recipients{NoAccountManager: []string{"maintainer@example.com"}, To: []string{"group@example.com"}},
		amusagescan.Options{EmailsEnabled: true, AnyDay: true, Now: at(2026, time.December, 9), OnlyManagers: []string{"SAM@example.com"}})(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(email.sent) != 1 || !reflect.DeepEqual(email.sent[0].to, []string{"sam@example.com", "group@example.com"}) {
		t.Fatalf("want only sam's real email, got %d: %v", len(email.sent), email.sent)
	}
}

func TestSendReport_OnlyManagersUnknownFails(t *testing.T) {
	eol, dep := sample()
	email := &fakeEmail{}
	err := amusagescan.SendReport(eol, dep, email, amusagescan.Recipients{NoAccountManager: []string{"maintainer@example.com"}},
		amusagescan.Options{EmailsEnabled: true, AnyDay: true, Now: at(2026, time.December, 9),
			OnlyManagers: []string{"alex@example.com", "nobody@example.com"}})(context.Background())
	if err == nil || len(email.sent) != 1 {
		t.Fatalf("want alex sent and an error for the unknown manager, got %v, sent %d", err, len(email.sent))
	}
}
