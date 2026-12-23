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
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/schedule"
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

// emptyCardHeight keeps a card with nothing to draw tall enough for its legend and its message.
const emptyCardHeight = 140

const none = "—" // an em dash, for a value the registration has not got

// Source is the subset of *Client the task reads.
type Source interface {
	Dashboard(ctx context.Context, from, to string) (*Dashboard, error)
	EligibleRegistrations(ctx context.Context, from, to string, limit int) (*Eligible, error)
}

// Directory turns an owner's Cloud user id into an email, from the Cloud of the organisation's
// signup region. *plgvalidation.RegionalDirectory is one.
type Directory interface {
	UserEmail(ctx context.Context, region, userID string) (string, error)
}

// EmailSender is the subset of *notify.Client the task sends through. A sender that can also
// attach files (as *notify.Client and the redirecting senders can) carries the charts inline;
// one that cannot sends the email without them.
type EmailSender interface {
	SendEmail(ctx context.Context, to, cc []string, subject, htmlBody string) error
}

type attachmentSender interface {
	SendEmailWithAttachments(ctx context.Context, to, cc []string, subject, htmlBody string, attachments []notify.Attachment) error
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
		// A retry runs on a later day than the claimed period; the window follows the period so a
		// report that succeeds late still covers the days it was due for.
		today := now().UTC()
		until := "" // up to now
		if p, ok := schedule.PeriodFromContext(ctx); ok {
			today = p.UTC()
			// entity-service reads a date as its midnight, so the day after the period's keeps the
			// period's own day in and leaves out what registered after it.
			until = today.AddDate(0, 0, 1).Format("2006-01-02")
		}
		from := today.AddDate(0, 0, -days).Format("2006-01-02")

		dash, err := src.Dashboard(ctx, from, until)
		if err != nil {
			return fmt.Errorf("plgoverview: read the dashboard: %w", err)
		}
		eligible, err := src.EligibleRegistrations(ctx, from, until, maxRows)
		if err != nil {
			return fmt.Errorf("plgoverview: read the eligible registrations: %w", err)
		}

		report, images, err := buildReport(dash, from, today.Format("2006-01-02"), eligible.Total)
		if err != nil {
			return err
		}
		report.TotalRows = eligible.Total
		unresolved := 0
		for _, r := range eligible.Registrations {
			// A cancelled run stops here: each lookup can wait on a token request that ignores ctx.
			if err := ctx.Err(); err != nil {
				return fmt.Errorf("plgoverview: stopped while looking up owners: %w", err)
			}
			row := notify.PlgOverviewRow{
				OrganisationID: orNone(r.MoesifCompanyID), Region: orNone(r.Region),
				Email: none, Registered: r.RegisteredOn.UTC().Format("2006-01-02"), EntryProduct: r.EntryProduct,
				Campaign: orNone(r.UTMCampaign),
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
		body := notify.RenderPlgOverviewReport(report)
		var sendErr error
		if as, ok := email.(attachmentSender); ok {
			sendErr = as.SendEmailWithAttachments(ctx, to, cc, subject, body, images)
		} else {
			sendErr = email.SendEmail(ctx, to, cc, subject, body)
		}
		if sendErr != nil {
			return fmt.Errorf("plgoverview: send report: %w", sendErr)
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

func slices(rows []CountByLabel, word func(string) string) []Slice {
	out := make([]Slice, 0, len(rows))
	for _, r := range rows {
		out = append(out, Slice{Label: word(r.Label), Count: r.Count})
	}
	return out
}

// emailClasses lists the four classes of email, zeros included and "unknown" left out, as the
// Overview does.
func emailClasses(rows []CountByLabel) []Slice {
	counts := map[string]int{}
	for _, r := range rows {
		counts[r.Label] = r.Count
	}
	out := []Slice{}
	for _, class := range []string{"CORPORATE", "PERSONAL", "DISPOSABLE", "INTERNAL"} {
		out = append(out, Slice{Label: humanize(class), Count: counts[class]})
	}
	return out
}

// chartID is the Content-ID of a chart's image; every one is unique within the email.
func chartID(name string) string { return "plg-overview-" + name + "@report" }

// windowDays is the number of days from `from` to `to` (both YYYY-MM-DD), so the note does not
// depend on how many trend buckets happened to carry a point.
func windowDays(from, to string) int {
	f, err1 := time.Parse("2006-01-02", from)
	t, err2 := time.Parse("2006-01-02", to)
	if err1 != nil || err2 != nil || t.Before(f) {
		return 0
	}
	return int(t.Sub(f).Hours()/24 + 0.5)
}

// buildReport draws the dashboard's charts as images, returned as the inline attachments that carry
// them, and as the report that refers to them, with the three headline figures above them.
func buildReport(d *Dashboard, from, to string, eligibleTotal int) (notify.PlgOverviewReport, []notify.Attachment, error) {
	r := notify.PlgOverviewReport{From: from, To: to}
	var images []notify.Attachment
	add := func(name, alt string, parts []Slice, draw func() ([]byte, error)) (notify.PlgOverviewImage, error) {
		png, err := draw()
		if err != nil {
			return notify.PlgOverviewImage{}, err
		}
		id := chartID(name)
		images = append(images, notify.Attachment{ContentName: name + ".png", ContentType: "image/png", Content: png, Inline: true, ContentID: id})
		return notify.PlgOverviewImage{ContentID: id, Alt: Alt(alt, parts)}, nil
	}
	region, campaigns := slices(d.RegistrationsByRegion, readable), slices(d.UTMCampaigns, readable)
	entry, activations := slices(d.RegistrationsByEntryProduct, readable), slices(d.ActivationsByProduct, readable)
	classes, outcomes := emailClasses(d.EmailClassification), slices(d.QualificationOverview, humanize)

	// The trend is the first series of the dashboard's daily registrations: the total per day.
	var trend []Slice
	if len(d.RegistrationsOverTime.Series) > 0 {
		all := d.RegistrationsOverTime.Series[0]
		for i, bucket := range d.RegistrationsOverTime.Buckets {
			// entity-service includes the day of the `to` it was sent (the day after a claimed
			// period), so the report's own last day is where the trend ends.
			if bucket > to {
				continue
			}
			if i < len(all.Counts) {
				trend = append(trend, Slice{Label: bucket, Count: all.Counts[i]})
			}
		}
	}
	registrations := total(trend)
	// The headline is every registration of the period. The trend leaves out those with no region.
	headline := d.Summary.TotalRegistrations
	// Two headline figures. Activations have no total here: they say which product's console each organisation
	// used, so the chart shows them per product.
	r.Stats = []notify.PlgOverviewStat{
		{Label: "Registrations", Value: fmt.Sprintf("%d", headline), Note: fmt.Sprintf("over %d days", windowDays(from, to))},
		{Label: "Corporate Registrations", Value: fmt.Sprintf("%d", eligibleTotal), Note: "in the period"},
	}

	// The daily trend and the regions are two column charts side by side, drawn the same height.
	var err error
	rowHeight := 320
	subtitle := fmt.Sprintf("Choreo Cloud registrations per day, %d in total", registrations)
	if r.Trend, err = add("trend", "Registration trends", trend, func() ([]byte, error) {
		return TrendIn("Registration trends", subtitle, trend, rowHeight, ChartWidth, palette[0])
	}); err != nil {
		return r, nil, err
	}
	if r.Regions, err = add("region", "Registrations by region", region, func() ([]byte, error) {
		return ColumnsIn("Registrations by region", "Where each organisation signed up", region, rowHeight, ChartWidth, palette[1])
	}); err != nil {
		return r, nil, err
	}

	// The two composition donuts side by side.
	rowHeight = max(DonutHeight(len(classes)), DonutHeight(len(outcomes)))
	donut := func(name, title string, parts []Slice) (notify.PlgOverviewImage, error) {
		return add(name, title, parts, func() ([]byte, error) { return Donut(title, parts, rowHeight, ChartWidth) })
	}
	if r.EmailClasses, err = donut("email", "Email classification", classes); err != nil {
		return r, nil, err
	}
	if r.Qualification, err = donut("qualification", "Qualification overview", outcomes); err != nil {
		return r, nil, err
	}

	// Entry and activated products side by side, ranked bars of one colour.
	const activationNote = "Created by tracking console access events."
	rowHeight = max(BarsHeight(len(entry), true), BarsHeight(len(activations), true))
	if r.EntryProducts, err = add("entry", "Registrations by entry product", entry, func() ([]byte, error) {
		return BarsIn("Registrations by entry product", "First product each organisation registered on", entry, rowHeight, ChartWidth, palette[2])
	}); err != nil {
		return r, nil, err
	}
	if r.Activations, err = add("activation", "Organisations by activated product (created by tracking console access events)", activations, func() ([]byte, error) {
		return BarsIn("Organisations by activated product", activationNote, activations, rowHeight, ChartWidth, palette[0])
	}); err != nil {
		return r, nil, err
	}

	// The campaigns are a ranking, so ranked bars, not a ring of eleven parts, beside the outcomes per
	// campaign, drawn the same height so the two cards line up.
	rowHeight = max(BarsHeight(len(campaigns), true), StackedHeight(len(d.QualifiedByCampaign)))
	if len(campaigns) == 0 && len(d.QualifiedByCampaign) == 0 {
		rowHeight = max(rowHeight, emptyCardHeight) // room for the legend and the empty-state line
	}
	if r.Campaigns, err = add("campaign", "UTM campaigns of the registrations", campaigns, func() ([]byte, error) {
		return BarsIn("UTM campaigns of the registrations", "Busiest campaigns first", campaigns, rowHeight, ChartWidth, palette[5])
	}); err != nil {
		return r, nil, err
	}

	stack := make([]StackRow, 0, len(d.QualifiedByCampaign))
	stackParts := make([]Slice, 0, len(d.QualifiedByCampaign))
	for _, q := range d.QualifiedByCampaign {
		stack = append(stack, StackRow{Label: readable(q.Label), Parts: [4]int{q.Eligible, q.Monitor, q.Excluded, q.NotAssessed}})
		stackParts = append(stackParts, Slice{Label: readable(q.Label), Count: q.Eligible + q.Monitor + q.Excluded + q.NotAssessed})
	}
	const stackTitle = "Qualified registrations with UTM campaign"
	if r.QualifiedByCampaign, err = add("qualified", stackTitle, stackParts, func() ([]byte, error) { return Stacked(stackTitle, stack, rowHeight, ChartWidth) }); err != nil {
		return r, nil, err
	}
	return r, images, nil
}
