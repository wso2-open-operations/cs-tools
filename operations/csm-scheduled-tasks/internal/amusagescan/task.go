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

// Package amusagescan is the monthly per-account-manager EOL and deprecated
// product usage email: on the first Monday of each month, after the two full
// reports (internal/eolusagescan, internal/deprecatedusagescan), it fetches
// the same two entity-service reports, regroups them by account manager
// (internal/amusagereport) and mails each manager only their own customer
// accounts, in an EOL section and a Deprecated section. The accounts with no
// usable account manager go in one more email to the task's configured "to",
// so no listed account is dropped.
package amusagescan

import (
	"context"
	"fmt"
	"html"
	"log/slog"
	"net/mail"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/amusagereport"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/deprecatedusagereport"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/eolusagereport"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/notify"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/schedule"
)

// TaskName is the registry (and SUB_CRON_SCHEDULES / SUB_CRON_RECIPIENTS)
// name of the task.
const TaskName = "account_manager_product_usage_report"

// DefaultSchedule is every Monday at 05:00 UTC (10:30 India Standard Time),
// half an hour after the two full reports. As for them, the task wakes every
// Monday and sends only when the date is the 1st to the 7th.
const DefaultSchedule = "0 5 * * 1"

// Timezone is the zone the run date is taken in, as for the full reports.
const Timezone = "Asia/Colombo"

// Month is the report month as the subjects and headings show it.
func Month(date time.Time) string { return date.Format("January 2006") }

// ManagerSubjectFor is an account manager's mail subject for a report dated
// date, e.g. "EOL and Deprecated Product Usage - Your Accounts - December
// 2026".
func ManagerSubjectFor(date time.Time) string {
	return "EOL and Deprecated Product Usage - Your Accounts - " + Month(date)
}

// UnassignedSubjectFor is the subject of the email listing the accounts
// without an account manager.
func UnassignedSubjectFor(date time.Time) string {
	return notify.UnassignedUsageReportTitle(Month(date))
}

// EOLReports is the subset of *eolusagereport.Client this package uses.
type EOLReports interface {
	Report(ctx context.Context, asOf string) (eolusagereport.Report, error)
}

// DeprecatedReports is the subset of *deprecatedusagereport.Client this
// package uses.
type DeprecatedReports interface {
	Report(ctx context.Context, asOf string) (deprecatedusagereport.Report, error)
}

// EmailSender is the subset of *notify.Client this package depends on.
type EmailSender interface {
	SendEmail(ctx context.Context, to, cc []string, subject, htmlBody string) error
}

// Options are the task's settings beyond its clients and audience. They mean
// what eolusagescan.Options' fields of the same names mean.
type Options struct {
	// PortalBaseURL links account and project names to the CSM portal.
	PortalBaseURL string
	// EmailsEnabled is ALERTS_ENABLED; false succeeds without any call.
	EmailsEnabled bool
	// AllowedRecipientDomains, when set, limits the account managers mailed
	// to these domains. A manager outside them, or whose address is not one
	// plain address, is not mailed: their accounts go in the unassigned
	// email instead, so nothing is dropped.
	AllowedRecipientDomains []string
	// AnyDay sends whatever the date (a manual run-now).
	AnyDay bool
	// OnlyManagers, when set (a manual run-now with --managers), sends only
	// the emails of these account managers (matched ignoring case): no
	// unassigned email, no partial-failure notice, and any failure fails the
	// run, since an operator is watching it. The domain check still applies.
	OnlyManagers []string
	// Now is the clock; nil is time.Now.
	Now func() time.Time
	// Anchor is the scheduled firing time outside the engine (a tryout).
	Anchor func() time.Time
}

// Recipients is who gets what.
type Recipients struct {
	// NoAccountManager is the To of the email listing the accounts without a
	// usable account manager (ACCOUNT_MANAGER_USAGE_REPORT_NO_AM_RECIPIENTS),
	// and the switch: empty, with a sender that does not redirect, the task
	// succeeds without contacting entity-service. It also gets the
	// partial-failure notice. Nobody else is on that email.
	NoAccountManager []string
	// To (the task's SUB_CRON_RECIPIENTS "to") is added to the To of every
	// account manager's email, beside the manager. Optional.
	To []string
	// Cc (its "cc") is copied on every account manager's email. Optional.
	Cc []string
}

// SendReport returns a registry.Task.Handler that mails one email per
// account manager (To the manager plus r.To, Cc r.Cc) and one email listing
// the accounts without one (To r.NoAccountManager only).
//
// Dates and the first-Monday rule are the EOL report's: the run's claimed
// Monday in Timezone, both reports fetched as of it. Nothing listed sends
// nothing. Each email is sent on its own; one that fails does not stop the
// rest. The run fails only when every email failed, since a retry re-sends
// every email; when only some failed, the run succeeds and a short notice
// naming the failed managers goes to r.NoAccountManager, to be sent on by
// hand.
func SendReport(eol EOLReports, dep DeprecatedReports, email EmailSender, r Recipients, opts Options) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		if !opts.EmailsEnabled {
			slog.Info("account manager product usage report: emails are disabled (ALERTS_ENABLED); not sent")
			return nil
		}
		if len(r.NoAccountManager) == 0 && !notify.Redirects(email) {
			slog.Info("account manager product usage report: ACCOUNT_MANAGER_USAGE_REPORT_NO_AM_RECIPIENTS is not set; skipping")
			return nil
		}

		clock := opts.Now
		if p, ok := schedule.PeriodFromContext(ctx); ok {
			clock = func() time.Time { return p }
		} else if opts.Anchor != nil {
			clock = opts.Anchor
		}
		asOf := runDate(clock)
		if !opts.AnyDay && (asOf.Weekday() != time.Monday || asOf.Day() > 7) {
			slog.Info("account manager product usage report: not the first Monday of the month; not sent", "date", asOf.Format("2006-01-02"))
			return nil
		}
		date := asOf.Format("2006-01-02")

		eolReport, err := eol.Report(ctx, date)
		if err != nil {
			return fmt.Errorf("amusagescan: fetch EOL report as of %s: %w", date, err)
		}
		depReport, err := dep.Report(ctx, date)
		if err != nil {
			return fmt.Errorf("amusagescan: fetch deprecated report as of %s: %w", date, err)
		}

		res := amusagereport.Group(eolReport, depReport, date, func(addr string) bool {
			return allowedRecipient(addr, opts.AllowedRecipientDomains)
		})
		if res.UnusableManagerAccounts > 0 {
			slog.Warn("account manager product usage report: accounts whose manager's address is malformed or outside the allowed domains are in the unassigned email",
				"accounts", res.UnusableManagerAccounts)
		}
		if len(opts.OnlyManagers) > 0 {
			return sendOnly(ctx, email, res, r, opts, asOf)
		}
		if len(res.Managers) == 0 && res.Unassigned.Empty() {
			slog.Info("account manager product usage report: no customers on EOL or deprecated versions; nothing sent", "asOf", date)
			return nil
		}

		month := Month(asOf)
		managerSubject := ManagerSubjectFor(asOf)
		sent := 0
		var failed []string
		for _, d := range res.Managers {
			// A cancelled context (Choreo's time limit, a redeploy) would fail
			// every remaining send; stop and fail the run instead. Counts only:
			// the engine logs and stores this text.
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("amusagescan: stopped after %d of %d account manager emails (%d failed): %w",
					sent, len(res.Managers), len(failed), err)
			}
			body := notify.RenderAccountManagerUsageReport(d, month, opts.PortalBaseURL)
			if err := sendManager(ctx, email, d, r, managerSubject, body); err != nil {
				slog.Error("account manager product usage report: send failed", "err", err)
				failed = append(failed, d.Manager.Email)
				continue
			}
			sent++
		}
		unassignedFailed := false
		if !res.Unassigned.Empty() {
			body := notify.RenderAccountManagerUsageReport(res.Unassigned, month, opts.PortalBaseURL)
			if err := email.SendEmail(ctx, r.NoAccountManager, nil, UnassignedSubjectFor(asOf), body); err != nil {
				slog.Error("account manager product usage report: unassigned email send failed", "err", err)
				unassignedFailed = true
			} else {
				sent++
			}
		}
		slog.Info("sent the account manager product usage report",
			"asOf", date, "managers", len(res.Managers), "unassignedAccounts", res.Unassigned.AccountCount(),
			"sent", sent, "failed", len(failed)+boolInt(unassignedFailed))

		if sent == 0 {
			return fmt.Errorf("amusagescan: every email failed (%d account managers, unassigned %t)", len(failed), unassignedFailed)
		}
		if len(failed) > 0 || unassignedFailed {
			// A fresh, short context: the notice must go out even when the
			// run's own context is about to end.
			nctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), noticeTimeout)
			defer cancel()
			notice := partialFailureNotice(month, sent, failed, unassignedFailed)
			if err := email.SendEmail(nctx, r.NoAccountManager, nil, "[PARTLY FAILED] "+managerSubject, notice); err != nil {
				// Nobody would learn which managers were missed, so fail the
				// run: the engine alerts ALERT_RECIPIENTS. Its retry re-sends
				// every email, accepted for this double failure. Counts only:
				// the engine logs and stores this text.
				return fmt.Errorf("amusagescan: %d of %d account manager emails failed (no-AM email failed: %t) and the partial-failure notice could not be sent: %w",
					len(failed), len(res.Managers), unassignedFailed, err)
			}
		}
		return nil
	}
}

// noticeTimeout bounds the partial-failure notice's own send.
const noticeTimeout = 30 * time.Second

// sendManager sends one account manager's email: To the manager plus r.To,
// Cc r.Cc, each address once.
func sendManager(ctx context.Context, email EmailSender, d amusagereport.Digest, r Recipients, subject, body string) error {
	to := Cc(nil, append([]string{d.Manager.Email}, r.To...))
	return email.SendEmail(ctx, to, Cc(to, r.Cc), subject, body)
}

// sendOnly is a --managers run: only the listed managers' emails, each sent
// for real, and any failure (or a listed manager with nothing to send) fails
// the run so the operator sees it.
func sendOnly(ctx context.Context, email EmailSender, res amusagereport.Result, r Recipients, opts Options, asOf time.Time) error {
	want := map[string]bool{}
	for _, m := range opts.OnlyManagers {
		want[strings.ToLower(strings.TrimSpace(m))] = true
	}
	month, subject := Month(asOf), ManagerSubjectFor(asOf)
	sent, failed := 0, 0
	for _, d := range res.Managers {
		key := strings.ToLower(d.Manager.Email)
		if !want[key] {
			continue
		}
		delete(want, key)
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("amusagescan: --managers run stopped after %d emails: %w", sent, err)
		}
		body := notify.RenderAccountManagerUsageReport(d, month, opts.PortalBaseURL)
		if err := sendManager(ctx, email, d, r, subject, body); err != nil {
			slog.Error("account manager product usage report: send failed", "err", err)
			failed++
			continue
		}
		sent++
	}
	slog.Info("sent the account manager product usage report to the listed managers only",
		"asOf", asOf.Format("2006-01-02"), "sent", sent, "failed", failed, "notFound", len(want))
	if failed > 0 || len(want) > 0 {
		return fmt.Errorf("amusagescan: --managers run sent %d, failed %d, and %d listed managers had nothing to send (not in the report, or their address is not allowed)",
			sent, failed, len(want))
	}
	return nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// partialFailureNotice is the short internal notice listing what was not
// sent, with the command that sends exactly those emails again. The run is
// not retried for it (a retry would re-send every email).
func partialFailureNotice(month string, sent int, failed []string, unassignedFailed bool) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<p>Some of the EOL and deprecated product usage emails for %s could not be sent. %d went out. The run will not retry, because a retry would send every email again.</p>",
		html.EscapeString(month), sent)
	if len(failed) > 0 {
		b.WriteString("<p>Account managers not reached:</p><ul>")
		for _, a := range failed {
			fmt.Fprintf(&b, "<li>%s</li>", html.EscapeString(a))
		}
		b.WriteString("</ul>")
		fmt.Fprintf(&b, `<p>To send their emails again, to them only, run:</p><pre style="white-space:pre-wrap;">--run-now=%s --managers=%s</pre>`,
			TaskName, html.EscapeString(strings.Join(failed, ",")))
	}
	if unassignedFailed {
		fmt.Fprintf(&b, `<p>The email for the customer accounts without a usable account manager was not sent either. To get a copy of every email of the run in your own inbox, run:</p><pre style="white-space:pre-wrap;">--run-now=%s --recipients=&lt;your address&gt;</pre>`, TaskName)
	}
	return b.String()
}

// runDate is now()'s date, midnight, in Timezone.
func runDate(now func() time.Time) time.Time {
	if now == nil {
		now = time.Now
	}
	loc, err := time.LoadLocation(Timezone)
	if err != nil {
		loc = time.UTC
	}
	t := now().In(loc)
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, loc)
}

// allowedRecipient reports whether addr is a single plain address and, when
// domains is non-empty, its domain is one of them (the full reports' rule).
func allowedRecipient(addr string, domains []string) bool {
	addr = strings.TrimSpace(addr)
	parsed, err := mail.ParseAddress(addr)
	if err != nil || parsed.Name != "" || !strings.EqualFold(parsed.Address, addr) {
		return false
	}
	// A quoted local part ("a@x"@example.com) is legal but never a real
	// staff address, and makes the domain harder to read at a glance.
	if strings.ContainsAny(parsed.Address, "\"\\") {
		return false
	}
	at := strings.LastIndex(parsed.Address, "@")
	if at < 1 || at == len(parsed.Address)-1 {
		return false
	}
	if len(domains) == 0 {
		return true
	}
	domain := parsed.Address[at+1:]
	for _, d := range domains {
		if strings.EqualFold(strings.TrimSpace(d), domain) {
			return true
		}
	}
	return false
}

// Cc is cc without the addresses already in to (compared ignoring case),
// each address once; Cc(nil, list) de-duplicates a list.
func Cc(to, cc []string) []string {
	inTo := map[string]bool{}
	for _, a := range to {
		inTo[strings.ToLower(strings.TrimSpace(a))] = true
	}
	var out []string
	for _, a := range cc {
		key := strings.ToLower(strings.TrimSpace(a))
		if key == "" || inTo[key] {
			continue
		}
		inTo[key] = true
		out = append(out, strings.TrimSpace(a))
	}
	return out
}
