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

package sweep

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/closure"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/notify"
	"github.com/wso2-open-operations/cs-tools/operations/csm-scheduled-tasks/internal/acp/suspensionstate"
)

// DefaultOverdueGraceDays is ACP_OVERDUE_GRACE_DAYS when it is not set.
const DefaultOverdueGraceDays = 7

// DefaultCustomerEmailMaxOverdueDays is ACP_SUSPENSION_CUSTOMER_EMAIL_MAX_OVERDUE_DAYS
// when it is not set.
const DefaultCustomerEmailMaxOverdueDays = 30

// overdueRun is one run's overdue-warning settings and tally. A nil
// *overdueRun is the default grace with no tally, which is what a caller that
// does not care (most tests) passes.
type overdueRun struct {
	// GraceDays is ACP_OVERDUE_GRACE_DAYS: whole calendar days between the
	// overdue warning and the suspension.
	GraceDays int
	// CustomerEmailMaxOverdueDays is ACP_SUSPENSION_CUSTOMER_EMAIL_MAX_OVERDUE_DAYS:
	// a project more than this many calendar days past its end date is
	// suspended without the customer notice; 0 is no limit. The zero value of
	// an overdueRun built without it is no limit, so only RunWith and the nil
	// default set it.
	CustomerEmailMaxOverdueDays int
	// result is the run's Result, whose ProjectsOverdueWarned counts the
	// overdue warnings sent (or logged, in a dry run). nil is no tally.
	result *Result
}

func (o *overdueRun) customerEmailMaxOverdueDays() int {
	if o == nil {
		return DefaultCustomerEmailMaxOverdueDays
	}
	return o.CustomerEmailMaxOverdueDays
}

func (o *overdueRun) graceDays() int {
	if o == nil {
		return DefaultOverdueGraceDays
	}
	return o.GraceDays
}

// gateOverdueSuspension keeps ACP from suspending a project it has not warned
// first. cascade is the subscription end-date cascade (nil when none fires).
// When it decides to suspend:
//
//   - No notice of window 7 or narrower is recorded: the project was past its
//     end date when ACP first saw it, so the 7-day notice was never sent. The
//     cascade becomes an internal-only warning (never the customer) recorded
//     as the 7-day window with the date it was sent, and no suspension this
//     run. The customer is first emailed at the suspension.
//   - A 7-day notice that carries the warning date (written by the case above)
//     is recorded: the suspension waits until the date is GraceDays calendar
//     days past; before that the project is left alone, nothing sent.
//   - Any other recorded notice (a 7-day notice sent on schedule, or the day-0
//     notice of a suspension still to be retried) carries no warning date and
//     is not made to wait: those are written by the normal flow and behave as
//     they always did.
//
// A cascade that does not suspend is returned as it is.
func gateOverdueSuspension(reader entityReader, updater projectUpdater, ntf notifier, proj project, now time.Time, cascade *cascadeDecision, od *overdueRun) (*cascadeDecision, error) {
	if cascade == nil || !cascade.decision.ShouldSuspend {
		return cascade, nil
	}
	lastWindow, err := suspensionstate.LastNoticeWindow(proj.SuspensionProcessState)
	if err != nil {
		return nil, fmt.Errorf("sweep: parse suspensionProcessState for project %s: %w", proj.ID, err)
	}

	if lastWindow == nil || *lastWindow > closure.NoticeWindow7 {
		decision := closure.Decision{
			DaysRemaining: cascade.decision.DaysRemaining,
			Window:        closure.NoticeWindow7,
			Fires:         true,
			ShouldNotify:  true,
		}
		outcome := new(bool)
		return &cascadeDecision{
			decision: decision,
			act: func(ctx context.Context, alreadyClosed bool, history *json.RawMessage) error {
				return actOverdueWarning(ctx, reader, updater, ntf, proj, alreadyClosed, history, now, od, outcome)
			},
			actedOutcome: outcome,
		}, nil
	}

	warnedOn, err := suspensionstate.OverdueWarnedOn(proj.SuspensionProcessState)
	if err != nil {
		return nil, fmt.Errorf("sweep: parse suspensionProcessState for project %s: %w", proj.ID, err)
	}
	if warnedOn == "" {
		return cascade, nil
	}
	warned, err := time.ParseInLocation("2006-01-02", warnedOn, suspensionDateZone)
	if err != nil {
		return nil, &dataError{err: fmt.Errorf("project %s: the overdue warning date %q in its suspensionProcessState is not YYYY-MM-DD, so ACP does not suspend it until that is fixed", proj.ID, warnedOn)}
	}
	if daysSince(warned, now) < od.graceDays() {
		return nil, nil
	}
	return cascade, nil
}

// daysSince is the whole calendar days from the date from (midnight in the
// operations zone) to now's date in the same zone.
func daysSince(from, now time.Time) int {
	today := time.Date(now.In(suspensionDateZone).Year(), now.In(suspensionDateZone).Month(), now.In(suspensionDateZone).Day(), 0, 0, 0, 0, suspensionDateZone)
	return int(today.Sub(from).Round(24*time.Hour).Hours() / 24)
}

// actOverdueWarning sends the internal-only overdue warning and records it as
// the 7-day window with the date, only when it was delivered: an undelivered
// warning (no usable internal recipient, or a notifier that only logs) writes
// nothing and is counted in ProjectsOverdueWarningUndelivered, so the next run
// sends it again and no project is suspended that nobody was warned about. It
// never suspends and never emails the customer. A project already closed (by the other track, this run or an
// earlier one) is left alone: a warning for a suspension that is not coming
// would only confuse.
func actOverdueWarning(ctx context.Context, reader entityReader, updater projectUpdater, ntf notifier, proj project, alreadyClosed bool, history *json.RawMessage, now time.Time, od *overdueRun, acted *bool) error {
	if !dimensionOpen(proj.EndDateClosureState) || alreadyClosed {
		return nil
	}
	if err := probeRecordWrite(ctx, updater, proj.ID, *history); err != nil {
		return err
	}
	*acted = true
	delivered, err := notifyOverdueWarning(ctx, reader, ntf, proj, now, od.graceDays())
	if err != nil {
		return fmt.Errorf("sweep: overdue warning for project %s: %w", proj.ID, err)
	}
	if !delivered {
		// Nobody was told (no usable internal recipient, or the notifier only
		// logs). Nothing is recorded, so the next run tries again and the
		// project cannot be suspended until a warning was really delivered.
		*acted = false
		if od != nil && od.result != nil {
			od.result.ProjectsOverdueWarningUndelivered++
		}
		return nil
	}
	if err := recordNoticeSentWith(ctx, updater, proj.ID, history, closure.NoticeWindow7, true,
		map[string]string{suspensionstate.OverdueWarnedOnField: suspendedOn(now)}); err != nil {
		return fmt.Errorf("sweep: record overdue warning for project %s: %w", proj.ID, err)
	}
	if od != nil && od.result != nil {
		od.result.ProjectsOverdueWarned++
	}
	return nil
}

// notifyOverdueWarning sends the one internal notice (Account Owner, Renewal
// Manager, Technical Owner: the audience of the 90, 60 and 30-day windows) and
// reports whether it was delivered. No customer is addressed and no contact is
// resolved for one.
func notifyOverdueWarning(ctx context.Context, reader entityReader, ntf notifier, proj project, now time.Time, graceDays int) (bool, error) {
	contacts, err := resolveAccountContacts(ctx, reader, proj.accountID())
	if err != nil {
		return false, fmt.Errorf("resolve account contacts: %w", err)
	}
	notice := baseNotice(proj, closure.NoticeWindow7)
	notice.Subject = fmt.Sprintf("[ACP] Overdue Project Warning of %s", projectOfAccount(proj.Name, accountName(proj)))
	notice.Body = overdueWarningBody(proj, contacts.AccountOwner.Name, now, graceDays)
	notice.Recipients = notify.Recipients{
		AccountOwner:   contacts.AccountOwner,
		RenewalManager: contacts.RenewalManager,
		TechnicalOwner: contacts.TechnicalOwner,
	}
	delivered, err := ntf.Send(ctx, notice)
	if err != nil {
		return false, fmt.Errorf("send internal notice: %w", err)
	}
	return delivered, nil
}

// overdueWarningBodyTemplate is the internal warning for a project found past
// its end date: the day-count reminder's layout, saying the end date has
// passed and when the suspension can happen.
const overdueWarningBodyTemplate = `Dear %[1]s

The following project is past its end date and its contract has not been renewed. It will be suspended on or after %[7]s unless the contract is renewed before then. Please find the details below.

Project Name: %[2]s

Project Key: %[3]s

Account Owner: %[1]s

Start Date: %[4]s

End Date: %[5]s

Please take the remedial actions to renew the contract and avoid any disruption of subscription support. The customer is not notified before the suspension. We appreciate your prompt attention to this matter.

Best Regards,
%[6]s Team`

// overdueWarningBody fills overdueWarningBodyTemplate. The suspension date is
// the earliest date the gate allows: graceDays after the warning (the warning
// run itself never suspends, but a later run the same day can with a grace of 0).
func overdueWarningBody(proj project, accountOwnerName string, now time.Time, graceDays int) string {
	earliest := now.In(suspensionDateZone).AddDate(0, 0, graceDays).Format("2006-01-02")
	return fmt.Sprintf(overdueWarningBodyTemplate, accountOwnerName, proj.Name, proj.ProjectKey,
		formatDate(proj.StartDate), formatDate(proj.EndDate), notify.CompanyName(), earliest)
}

// applyCustomerEmailAgeLimit makes the suspension of a project whose end date
// is more than ACP_SUSPENSION_CUSTOMER_EMAIL_MAX_OVERDUE_DAYS calendar days
// back internal-only: the internal suspension notice is sent and the project
// is suspended as usual, but the customer is not emailed (a project that old
// should not hear about it now), and neither is the no-business-contact nudge,
// which exists only to chase contacts for a customer notice. The overdue days
// are -DaysRemaining, the value the decision was made from. It touches only a
// cascade that suspends; the overdue warning (internal only) is unaffected,
// and so is a cascade that does not suspend.
func applyCustomerEmailAgeLimit(reader entityReader, updater projectUpdater, ntf notifier, proj project, now time.Time, cascade *cascadeDecision, od *overdueRun) *cascadeDecision {
	limit := od.customerEmailMaxOverdueDays()
	if cascade == nil || !cascade.decision.ShouldSuspend || limit <= 0 || -cascade.decision.DaysRemaining <= limit {
		return cascade
	}
	decision := cascade.decision
	return &cascadeDecision{
		decision: decision,
		act: func(ctx context.Context, alreadyClosed bool, history *json.RawMessage) error {
			return actSubscription(ctx, reader, updater, ntf, proj, decision, alreadyClosed, history, now, true, od)
		},
	}
}
