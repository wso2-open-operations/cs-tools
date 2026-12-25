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

// Package holidayreminder emails CRE team leads and rota managers ahead of a
// public holiday, so they mark who works that day.
//
// On a public holiday of their country a CRE member is off: the Team
// Schedule places a "Public holiday" tag on them (the day leaves their
// timesheet and they leave the rota). A lead makes somebody available by
// removing the tag; nothing has to be confirmed. Each team gets one notice
// per holiday, from 14 days before it (a holiday added later gets it on the
// next run), copied to the CRE rota admins.
//
// Which notices are due, and to whom, is entity-service's decision
// (POST /team-schedule/holiday-availability/reminders/due); this task sends
// them and records each one, so a notice goes once.
package holidayreminder

import (
	"context"
	"fmt"
	"html"
	"log/slog"
	"strings"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/teamschedule"
)

// Client is the subset of *teamschedule.Client this task uses.
type Client interface {
	DueHolidayReminders(ctx context.Context, today string) ([]teamschedule.DueHolidayReminder, error)
	RecordHolidayReminder(ctx context.Context, teamKey, date, stage string) error
	RotaAdmins(ctx context.Context, family string) ([]teamschedule.RotaAdmin, error)
}

// EmailSender is the subset of *notify.Client this task uses.
type EmailSender interface {
	SendEmail(ctx context.Context, to, cc []string, subject, htmlBody string) error
}

// Config is the task's configuration, set in cmd/server/main.go.
type Config struct {
	// ScheduleURL, when set, is the Team Schedule link in every email.
	ScheduleURL string
	// RedirectTo, when set, receives every email instead of its recipients,
	// who are named in the body (ROTA_REMINDER_REDIRECT_TO).
	RedirectTo []string
	// EmailsEnabled is ALERTS_ENABLED.
	EmailsEnabled bool
	// Zone is the rota's calendar (Asia/Colombo): "today" is today there.
	Zone *time.Location
	// Anchor returns the run's scheduled firing time, so a retry still sends
	// that morning's reminders. Nil means time.Now.
	Anchor func() time.Time
	// Tryout is a TRYOUT_TASK run: it sends (to RedirectTo, its debug list)
	// but records no stage, so the real audience still gets that reminder
	// when it is next due.
	Tryout bool
}

// Run returns the task's handler.
func Run(client Client, email EmailSender, cfg Config) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		if !cfg.EmailsEnabled {
			return nil
		}
		zone := cfg.Zone
		if zone == nil {
			zone = time.UTC
		}
		at := time.Now()
		if cfg.Anchor != nil {
			at = cfg.Anchor()
		}
		today := at.In(zone).Format(time.DateOnly)
		due, err := client.DueHolidayReminders(ctx, today)
		if err != nil {
			return fmt.Errorf("holiday availability: read the reminders due: %w", err)
		}
		// The CRE rota admins are copied on every notice, and are the
		// recipients of a team with no lead or rota manager. Read once per run;
		// a failed read is tried again for the next notice, never taken as
		// "no admins".
		var admins []string
		adminsRead := false
		readAdmins := func() error {
			if adminsRead {
				return nil
			}
			list, err := client.RotaAdmins(ctx, "CRE")
			if err != nil {
				slog.WarnContext(ctx, "holiday availability: rota admins unreadable", "err", err)
				return err
			}
			admins = nil
			for _, a := range list {
				if e := strings.TrimSpace(a.Email); e != "" {
					admins = append(admins, e)
				}
			}
			adminsRead = true
			return nil
		}
		var failed []string
		sent := 0
		for _, r := range due {
			to := emailsOf(r.Recipients)
			greeting := namesOf(r.Recipients)
			adminsErr := readAdmins()
			var cc []string
			if len(to) == 0 {
				// A team with no lead or rota manager: its CRE rota admins.
				to = uniqueFold(admins, nil)
				greeting = "CRE rota admins"
			} else {
				// A failed read sends the notice without the copy, as the
				// weekday rota reminders do.
				cc = uniqueFold(admins, to)
			}
			label := r.Availability.TeamName + " " + r.Availability.Date
			if len(to) == 0 {
				slog.WarnContext(ctx, "holiday availability: nobody to remind", "team", r.Availability.TeamKey, "date", r.Availability.Date)
				if adminsErr != nil {
					failed = append(failed, label+" (CRE rota admins unreadable: "+adminsErr.Error()+")")
				} else {
					failed = append(failed, label+" (nobody to send to)")
				}
				continue
			}
			subject := Subject(r)
			body := Render(r, greeting, cfg.ScheduleURL)
			if len(cfg.RedirectTo) > 0 {
				intended := strings.Join(to, ", ")
				if len(cc) > 0 {
					intended += " (Cc: " + strings.Join(cc, ", ") + ")"
				}
				body = "<p><i>[Redirected] Would have been sent to: " + html.EscapeString(intended) + "</i></p>" + body
				to, cc = cfg.RedirectTo, nil
			}
			if err := email.SendEmail(ctx, to, cc, subject, body); err != nil {
				slog.ErrorContext(ctx, "holiday availability: email failed", "team", r.Availability.TeamKey, "date", r.Availability.Date, "stage", r.Stage, "err", err)
				failed = append(failed, label+" ("+r.Stage+")")
				continue
			}
			if cfg.Tryout {
				sent++
				continue
			}
			if err := client.RecordHolidayReminder(ctx, r.Availability.TeamKey, r.Availability.Date, r.Stage); err != nil {
				// Sent but not recorded: the retry sends it once more.
				slog.ErrorContext(ctx, "holiday availability: sent but not recorded", "team", r.Availability.TeamKey, "date", r.Availability.Date, "stage", r.Stage, "err", err)
				failed = append(failed, label+" ("+r.Stage+", sent but not recorded)")
				continue
			}
			sent++
		}
		slog.InfoContext(ctx, "holiday availability: reminders", "due", len(due), "sent", sent, "failed", len(failed))
		if len(failed) > 0 {
			return fmt.Errorf("holiday availability: %d of %d reminders not sent: %s", len(failed), len(due), strings.Join(failed, "; "))
		}
		return nil
	}
}

// emailsOf returns the recipients' email addresses, trimmed, leaving out blank ones.
func emailsOf(rs []teamschedule.HolidayRecipient) []string {
	var out []string
	for _, r := range rs {
		if e := strings.TrimSpace(r.Email); e != "" {
			out = append(out, e)
		}
	}
	return out
}

// uniqueFold returns addrs without the ones already in skip and without
// repeats, compared ignoring case, keeping the first spelling and the order.
func uniqueFold(addrs, skip []string) []string {
	seen := make(map[string]bool, len(addrs)+len(skip))
	for _, a := range skip {
		seen[strings.ToLower(a)] = true
	}
	var out []string
	for _, a := range addrs {
		k := strings.ToLower(a)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, a)
	}
	return out
}

// namesOf returns the greeting for the recipients: the one name when there is one,
// "all" when there are several, and "team leads" when none has a name.
func namesOf(rs []teamschedule.HolidayRecipient) string {
	var names []string
	for _, r := range rs {
		if n := strings.TrimSpace(r.Name); n != "" {
			names = append(names, n)
		}
	}
	switch len(names) {
	case 0:
		return "team leads"
	case 1:
		return names[0]
	}
	return "all"
}

// holidayDay formats a YYYY-MM-DD date as "Monday, 2 January 2006", or returns it unchanged when it does not parse.
func holidayDay(date string) string {
	d, err := time.Parse(time.DateOnly, date)
	if err != nil {
		return date
	}
	return d.Format("Monday, 2 January 2006")
}

// stageLine says how far off the holiday is. Every stage reads as the one
// notice: an older entity-service may still return a follow-up stage, and its
// "not marked yet" wording would ask for a confirmation that no longer exists.
func stageLine(r teamschedule.DueHolidayReminder) string {
	if r.DaysBefore == 1 {
		return "The holiday is tomorrow."
	}
	return fmt.Sprintf("The holiday is in %d days.", r.DaysBefore)
}

// Subject is the email's subject.
func Subject(r teamschedule.DueHolidayReminder) string {
	return fmt.Sprintf("[CRE] Public holiday on %s: mark who works (%s)", holidayDay(r.Availability.Date), r.Availability.TeamName)
}

// memberStatus is the wording for a member's status in the email's table.
func memberStatus(m teamschedule.HolidayMember) string {
	switch m.Status {
	case "TAGGED":
		return "Off (Public holiday)"
	case "AVAILABLE":
		return "Working"
	case "AWAY":
		if m.AwayKind != "" {
			return "Away (" + m.AwayKind + ")"
		}
		return "Away"
	}
	return m.Status
}

// Render is the email's HTML body: a plain, formal message, like the rota
// reminders.
func Render(r teamschedule.DueHolidayReminder, greeting, scheduleURL string) string {
	a := r.Availability
	e := html.EscapeString
	var b strings.Builder
	fmt.Fprintf(&b, "<p>Dear %s,</p>", e(greeting))
	fmt.Fprintf(&b, "<p><b>%s</b> (%s) is on <b>%s</b>. %s</p>",
		e(strings.Join(a.Titles, " / ")), e(strings.Join(a.Countries, ", ")), e(holidayDay(a.Date)), e(stageLine(r)))
	fmt.Fprintf(&b, "<p>The members of %s below are tagged &quot;Public holiday&quot; for that day: "+
		"the day is left out of their timesheet, and they are off the rota, so Case Alerts does not call them.</p>", e(a.TeamName))
	b.WriteString(`<table cellpadding="6" cellspacing="0" border="1" style="border-collapse:collapse;font-size:13px">`)
	b.WriteString("<tr><th align=\"left\">Name</th><th align=\"left\">That day</th></tr>")
	for _, m := range a.Members {
		fmt.Fprintf(&b, "<tr><td>%s</td><td>%s</td></tr>", e(m.Name), e(memberStatus(m)))
	}
	b.WriteString("</table>")
	if len(a.Uncovered) > 0 {
		b.WriteString("<p>These rota turns have nobody available that day:</p><ul>")
		for _, t := range a.Uncovered {
			fmt.Fprintf(&b, "<li>%s (%s)</li>", e(t.ShiftLabel), e(t.Name))
		}
		b.WriteString("</ul>")
	}
	b.WriteString("<p><b>What to do:</b> in the Team Schedule, remove the Public holiday tag from each member who works that day, " +
		"and make sure every rota turn has somebody available (or move the turn). No confirmation is needed, and this is the only notice for this holiday.</p>")
	if scheduleURL != "" {
		fmt.Fprintf(&b, "<p>Team Schedule: <a href=\"%s\">%s</a></p>", e(scheduleURL), e(scheduleURL))
	}
	b.WriteString("<p>Regards,<br>CSM Team Schedule</p>")
	return b.String()
}
