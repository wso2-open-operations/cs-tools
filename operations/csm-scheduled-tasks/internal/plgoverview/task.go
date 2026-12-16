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
	"context"
	"fmt"
	"log/slog"
	"net/mail"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/notify"
)

// TaskName is the registry (and SUB_CRON_SCHEDULES / SUB_CRON_RECIPIENTS) name of the task.
const TaskName = "plg_overview_report"

// DefaultSchedule is every Monday at 03:30 UTC, which is 09:00 in Colombo (UTC+5:30), after the
// activation task's 03:00 run so the week's activations are in. Cron schedules here are read
// in the container's own time zone, so this is 09:00 Colombo only with TZ=UTC.
const DefaultSchedule = "30 3 * * 1"

// Defaults: the report covers the last week and its table shows at most 200 registrations.
const (
	DefaultDays    = 7
	DefaultMaxRows = 200
)

const none = "—" // an em dash, for a value the registration has not got

// Source is the subset of *Client the task reads.
type Source interface {
	Dashboard(ctx context.Context, from string) (*Dashboard, error)
	EligibleRegistrations(ctx context.Context, from string, limit int) (*Eligible, error)
}

// Directory turns an owner's Cloud user id into an email, from the Cloud of the organisation's
// signup region. *plgvalidation.RegionalDirectory is one.
type Directory interface {
	UserEmail(ctx context.Context, region, userID string) (string, error)
}

// EmailSender is the subset of *notify.Client the task sends through.
type EmailSender interface {
	SendEmail(ctx context.Context, to, cc []string, subject, htmlBody string) error
}

// Options are the task's settings beyond its clients and audience.
type Options struct {
	// EmailsEnabled is cmd/server/main.go's ALERTS_ENABLED. When false the handler succeeds
	// without contacting entity-service.
	EmailsEnabled bool
	// Days is how many days back the report covers (<= 0: DefaultDays).
	Days int
	// MaxRows caps the table (<= 0: DefaultMaxRows).
	MaxRows int
}

// SendReport returns a registry.Task.Handler that mails the report to to (with cc). With no to
// it succeeds with a log line and sends nothing, unless the sender redirects (debug mail mode or
// a run-now override), which is how a report is tried without its real recipients. Unlike a report
// that only exists to prompt an action, it is sent even when the table is empty: the charts are
// the report.
//
// directory may be nil: the table is then sent without the owners' emails, and says so. A lookup
// that fails leaves that one row's email as a dash and does not fail the run; the address is
// never logged, only counts.
func SendReport(src Source, directory Directory, email EmailSender, to, cc []string, opts Options, now func() time.Time) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		if !opts.EmailsEnabled {
			slog.Info("PLG overview report: emails are disabled (ALERTS_ENABLED); not sent")
			return nil
		}
		if len(to) == 0 && !notify.Redirects(email) {
			slog.Info("PLG overview report has no recipients (set its SUB_CRON_RECIPIENTS entry); skipping")
			return nil
		}
		days, maxRows := opts.Days, opts.MaxRows
		if days <= 0 {
			days = DefaultDays
		}
		if maxRows <= 0 {
			maxRows = DefaultMaxRows
		}
		today := now().UTC()
		from := today.AddDate(0, 0, -days).Format("2006-01-02")

		dash, err := src.Dashboard(ctx, from)
		if err != nil {
			return fmt.Errorf("plgoverview: read the dashboard: %w", err)
		}
		eligible, err := src.EligibleRegistrations(ctx, from, maxRows)
		if err != nil {
			return fmt.Errorf("plgoverview: read the eligible registrations: %w", err)
		}

		report := buildReport(dash, from, today.Format("2006-01-02"))
		report.TotalRows = eligible.Total
		unresolved := 0
		for _, r := range eligible.Registrations {
			row := notify.PlgOverviewRow{
				CompanyID: orNone(r.MoesifCompanyID), OwnerUserID: orNone(r.OwnerUserID), Region: orNone(r.Region),
				Email: none, Registered: r.RegisteredOn.UTC().Format("2006-01-02"), EntryProduct: r.EntryProduct,
				Campaign: orNone(r.UTMCampaign), Tier: none,
			}
			if r.SubscriptionTier != nil && *r.SubscriptionTier != "" {
				row.Tier = humanize(*r.SubscriptionTier)
			}
			if directory != nil && r.OwnerUserID != nil && *r.OwnerUserID != "" {
				region := ""
				if r.Region != nil {
					region = *r.Region
				}
				if address, err := directory.UserEmail(ctx, region, *r.OwnerUserID); err != nil {
					unresolved++
				} else if masked := MaskEmail(address); masked != "" {
					row.Email = masked
				} else {
					unresolved++
				}
			}
			report.Rows = append(report.Rows, row)
		}
		switch {
		case directory == nil && len(report.Rows) > 0:
			report.EmailNote = "The owners' emails are not shown: no Cloud Directory is configured for this report."
		case unresolved > 0:
			if unresolved == 1 {
				report.EmailNote = "The email of 1 owner could not be looked up and shows a dash."
			} else {
				report.EmailNote = fmt.Sprintf("The emails of %d owners could not be looked up and show a dash.", unresolved)
			}
		}

		slog.InfoContext(ctx, "sending the PLG overview report", "from", from, "rows", len(report.Rows),
			"totalRows", report.TotalRows, "emailsUnresolved", unresolved, "to", len(to), "cc", len(cc))
		subject := fmt.Sprintf("PLG Overview: weekly report (%s to %s)", report.From, report.To)
		if err := email.SendEmail(ctx, to, cc, subject, notify.RenderPlgOverviewReport(report)); err != nil {
			return fmt.Errorf("plgoverview: send report: %w", err)
		}
		return nil
	}
}

// MaskEmail shows only the domain of an address, "***@example.com", which is how the report
// names the company without naming the person. Anything that is not a single plain address
// gives "", never part of what it was given.
func MaskEmail(address string) string {
	a, err := mail.ParseAddress(strings.TrimSpace(address))
	if err != nil || a.Address != strings.TrimSpace(address) {
		return ""
	}
	at := strings.LastIndex(a.Address, "@")
	if at <= 0 || at == len(a.Address)-1 {
		return ""
	}
	domain := strings.ToLower(a.Address[at+1:])
	if strings.ContainsAny(domain, " \t\r\n\"'<>,;") {
		return ""
	}
	return "***@" + domain
}

func orNone(s *string) string {
	if s == nil || strings.TrimSpace(*s) == "" {
		return none
	}
	return *s
}

// humanize turns an upper-case code into words: TRIAL_EXTENDED becomes "Trial extended".
func humanize(code string) string {
	s := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(code), "_", " "))
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// readable words a chart label the way the Overview does: a value no visit carried, and the
// remainder of a capped chart, read as words; a real value as itself.
func readable(label string) string {
	switch label {
	case "NOT_RECORDED":
		return "Not recorded"
	case "OTHER":
		return "Other"
	}
	return label
}

func bars(rows []CountByLabel, word func(string) string) []notify.PlgOverviewBar {
	out := make([]notify.PlgOverviewBar, 0, len(rows))
	for _, r := range rows {
		out = append(out, notify.PlgOverviewBar{Label: word(r.Label), Count: r.Count})
	}
	return out
}

// emailClasses lists the four classes of email, zeros included and "unknown" left out, as the
// Overview does.
func emailClasses(rows []CountByLabel) []notify.PlgOverviewBar {
	counts := map[string]int{}
	for _, r := range rows {
		counts[r.Label] = r.Count
	}
	out := []notify.PlgOverviewBar{}
	for _, class := range []string{"CORPORATE", "PERSONAL", "DISPOSABLE", "INTERNAL"} {
		out = append(out, notify.PlgOverviewBar{Label: humanize(class), Count: counts[class]})
	}
	return out
}

func buildReport(d *Dashboard, from, to string) notify.PlgOverviewReport {
	r := notify.PlgOverviewReport{From: from, To: to}
	if len(d.RegistrationsOverTime.Series) > 0 {
		total := d.RegistrationsOverTime.Series[0]
		for i, bucket := range d.RegistrationsOverTime.Buckets {
			if i < len(total.Counts) {
				r.Trend = append(r.Trend, notify.PlgOverviewBar{Label: bucket, Count: total.Counts[i]})
			}
		}
	}
	r.Regions = bars(d.RegistrationsByRegion, readable)
	r.EntryProducts = bars(d.RegistrationsByEntryProduct, readable)
	r.Activations = bars(d.ActivationsByProduct, readable)
	r.Campaigns = bars(d.UTMCampaigns, readable)
	r.EmailClasses = emailClasses(d.EmailClassification)
	r.Qualification = bars(d.QualificationOverview, humanize)
	for _, q := range d.QualifiedByCampaign {
		r.QualifiedByCampaign = append(r.QualifiedByCampaign, notify.PlgOverviewStack{
			Label: readable(q.Label), Eligible: q.Eligible, Monitor: q.Monitor, Excluded: q.Excluded, NotAssessed: q.NotAssessed,
		})
	}
	return r
}
