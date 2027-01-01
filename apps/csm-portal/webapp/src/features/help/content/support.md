# Support

Support (`/cases`) is the cases list and case detail view, where most engineers spend most
of their day. This topic covers finding cases, saving filter combinations you use often, and
working a case once you're on its detail page.

## Finding cases

The search box at the top of the list matches on case number, subject, or internal ID only —
use the **Assignee**, **Project**, or **CRE Team** filters below it to narrow by assignee,
project, or CRE team instead. Next to the search box, **Filters** expands a grid of additional
controls, with a **Simple** / **Advanced** toggle above it:

- **Simple** (the default) is a fixed grid: **Severity**, **State**, **CRE Team**, **Case
  type**, **Assignee** (search the engineer directory, or pick "Me"), **Product**, **Onboarding
  status**, and **Project**.
  - **Severity**: S0 (Catastrophic) through S4 (Low / Query). S0 is reserved for Managed Cloud
    projects.
  - **State**: Open, Work in progress, Solution proposed, Awaiting info, Waiting on WSO2,
    Closed. Click a state once to require it, again to exclude it instead, a third time to
    clear it — the chip's color tells you whose move it is: blue for active states on us
    (Open, Work in progress), amber for an elevated on-us state (Waiting on WSO2), grey for
    waiting on the customer (Solution proposed, Awaiting info), green for Closed.
- **Advanced** replaces the grid with a list of field/operator/value rows — every field Simple
  mode covers, plus more (**Tags** — include or exclude a tag by picking the "includes" or
  "excludes" operator on its row — SRE team, project type, escalation, SLA business-elapsed
  percent, created/updated/closed date ranges, created-by, and a few opaque IDs). Click **Add
  filter** for a new row, pick its field, operator, and value, and the trash icon to remove it.
  Below the rows, **OR groups** lets you combine several conditions with OR instead of the
  default AND (e.g. "Severity is S1 OR Type is Engagement").
- The bar switches to Advanced automatically if the filters it's showing (from a saved view, a
  shared link, or a dashboard click-through) include anything Simple mode can't express — Tags
  is the most common reason. **Simple** is greyed out (with a tooltip explaining why) whenever
  the current filters can't be shown there; clear the Advanced-only ones to switch back.

When a case list arrives already filtered, for example after clicking into a dashboard
widget, an Advanced-only filter (an SLA-percent bound, an escalation filter, and so on)
switches the bar into Advanced mode automatically, where the filter row or OR group it landed
in is itself the way you see and remove it — Advanced mode doesn't show a separate chip for
it. The one exception is the work-state sub-filter (Ongoing/Paused, a narrow slice of State
that stays Simple-representable and has no dedicated control of its own): if one arrives, say
from a dashboard click-through, while you're in Simple mode, it shows up as a removable chip
above the grid instead.

Once any filter is active, the **Filters** button turns into **Clear filters (N)**, showing
how many are active and clearing all of them in one click.

## Saved filter views

The **Saved views** button next to search lets you save the filters you currently have set as
a named view, and reapply it later without rebuilding it by hand, useful for something you
check every day, like "my open S1/S2."

A few things worth knowing:

- **Saved views live in your browser only.** They're stored in this browser's local storage,
  not on the server; they don't sync across devices, and a teammate can't see or share your
  saved views. Switching browsers or clearing site data loses them.
- You can save up to 50 views. Saving with a name that matches an existing view (case-
  insensitively) overwrites it rather than creating a duplicate.
- Whichever view's filters exactly match what's currently applied is checked in the menu.
- Delete a saved view with the trash icon next to it in the menu.
- Reorder your saved views with the up/down arrows next to each one in the menu; a freshly
  saved view still jumps to the top of the list.

## Creating a case

**New case** (from the Cases list, or the **Create** menu on a project's page) opens the create
form. Pick the project first: it loads that project's deployments, and the deployment you pick
loads its deployed products. Severity, issue type, subject and description are required;
attachments are optional.

The **Watch list** section sits below the description. As soon as a project is selected it is
pre-filled with that project's registered contacts (invited or deactivated contacts, and contacts
who are only security contacts, are left out). Remove anyone with the **x** next to their name, and
use **Add a watcher** to add another of the project's contacts or an internal user. Nobody outside
the project's contacts and WSO2 staff is offered. You are not added automatically, so add yourself
if you want case updates. Changing the project resets the list to the new project's contacts.
Leave the list empty to create the case with no watchers. If a watcher is rejected, the case is not
created and the error banner appears; review the list and retry. The Create case button waits
until the project's contacts have loaded so the pre-filled list isn't dropped.

## Case detail

Opening a case shows its full detail: overview fields, the comment/activity timeline,
attachments, and any linked service requests.

If a customer submits Case Feedback (a CSAT survey, typically sent once a case closes), it
appears in the activity timeline alongside comments and status changes, in its correct
chronological position — showing the submitter, star rating, and any free-text comment they
left.

**Linked service requests** appear in their own widget on the case, listing each linked
request's number, name, state, and current assignee. Clicking a row navigates to that
request's own case page (with a "back" link that returns you here). You can start a new
linked request either from that widget or from the case's **More** menu ("Create service
request…") — both open the same pre-filled form. If a case is closed, the **Create service
request** action is disabled in both places: closed cases are read-only.

Service requests aren't available on every project. If the selected project isn't eligible,
the create form shows a warning and blocks submission.

If the case's project has an onboarding engagement currently in progress, an **Onboarding**
chip appears alongside the case's severity and state chips at the top of the page. Hover it
to see the onboarding owner (or "Unassigned" if none is set yet); it's just a pointer back to
the project's own **Onboarding Owner** field (see Customers → Projects) and disappears once
onboarding moves past "in progress."

Two banners can also appear just below that header, and they stay on screen for as long as
the condition holds (they can't be dismissed). A **Managed Cloud** banner shows when the
case's project is a Managed Cloud project: it reminds you not to ask the customer for logs,
configuration files, deployment artefacts or other deployment-related information, to check
with the WSO2 MS team instead, and not to move the case to Awaiting info while you wait on
them. A **Customer onboarding in progress** banner shows when the project's onboarding is in
progress: it asks you to confirm you have the account context, to check first with the
onboarding owner (or "Unassigned" if none is set) and, if they aren't available, to review
the customer's solution context before responding. A project can trigger both at once.
Neither banner shows on announcements.

**Escalation** shows the case's current level (EL0 "not escalated" through EL5 "CEO") as a
badge, with a read-only history of every past escalate/de-escalate step below it — who made
each change, when, and their stated reason. **Escalate** and **De-escalate** buttons sit next
to the badge (whichever apply at the current level: neither shows past EL5, only "Escalate"
shows at EL0). Either opens a short confirm dialog asking for a reason — required when
escalating, optional when de-escalating — and posts a case work note recording the change
automatically. Escalating needs an escalation-capable role (admin, CS engineer or escalator). De-escalating is
restricted to the case's ABT team lead (the lead of the account's CRE team), and needs no
special role: the **De-escalate** button shows for you if you're one of them, and only then
(holding an escalation role doesn't substitute). It always returns the case to EL0. The Cases list
also has an optional **Escalation** column
(via **Customise columns**) that shows the level badge for escalated cases only, left blank for
everything else.

## Call requests

The **Call requests** tab on a case tracks calls with the customer. The list shows open calls by
default; use **Filter by state** to see finished ones.

**Create call request** raises one on the customer's behalf. Give a duration (15 to 240 minutes),
a reason, and one to three preferred times in your own timezone. Each time needs some notice,
depending on severity: 15 minutes for S0, 30 for S1, 1 hour for S2, 90 minutes for S3, 2 hours
for S4, and 5 hours if the severity isn't set.

A call can be created, scheduled or rescheduled only while the case is Work in progress,
Awaiting info, Waiting on WSO2, Solution proposed or Reopened. What you can do with a call
depends on its state:

- **Pending on WSO2**: **schedule** it (pick a preferred time or enter another, set the duration
  and optionally an assignee) or **reject** it, with an optional reason.
- **Pending on customer**: you can only **cancel** it.
- **Scheduled**: **reschedule** it, mark it completed, or cancel it. Cancelling needs a reason.
- **Notes pending**: **send call notes** (notes are required; action items, plan, attendees and
  actual duration are optional) or mark it completed without notes. Either one concludes the
  call.

Rejected, canceled and concluded calls have no further actions, and on a closed case the list is
read-only.

## Internal Git issues

**Raise internal Git issue…**, in the case's **More** menu, files an internal issue from the case.
It is available only while the case is Open, Work in progress, Waiting on WSO2 or Reopened, so it
is disabled on closed cases and also while a case is Awaiting info or has a solution proposed.

## Watchers

**Watchers** is a tab, or a card at the end of the **Details** tab where product discussions
are enabled. It lists everyone notified on updates
to the case, and lets you add or remove people (a case must always keep at least one watcher,
so the last one can't be removed).

If you're not on the list, a **Follow case updates** button adds you with one click. If
you're already watching, it becomes **Unfollow case updates** to take yourself off the list —
unless you were added automatically as the case's assigned engineer, in which case Unfollow is
disabled with a tooltip explaining why.

**Provide workaround** / **Recall workaround**, in the case's **More** menu, marks (or
un-marks) that a workaround has been given to the customer — this pauses the case's Workaround
SLA clock while marked, and resumes it on recall. The menu item's label and icon switch
depending on whether a workaround has already been provided, and it's shown for every case
regardless of who's assigned to it, disabled only once the case is closed.

## Comments

The comment composer at the bottom of the timeline sends either a public reply visible to the
customer, or an **internal note**:

- Toggle **Internal note** (the lock icon) to write a note only WSO2 engineers can see. The
  composer's background tints and gets a left accent bar while this is on, and existing
  internal notes are shown the same way in the timeline with an "Internal note" chip, so
  customer-visible and internal content are never visually ambiguous.
- If public replies are currently locked for the case (for example, work is paused), the
  composer forces you into internal-note mode and shows why, with a one-click "Resume work"
  action when that's the reason, so you don't have to leave the composer to unblock a public
  reply.
- The **HTML source** toggle switches the editor to raw HTML for fixing paste formatting or
  inserting a table; whatever you type there is sent as-is.
- Attach files from the editor's toolbar before sending; drag-and-drop onto the composer works
  too.

Comments in the timeline are color/role-tagged (Customer, WSO2, System, AI Agent) so you can
scan who said what at a glance, and each has a permalink (click the timestamp) for referencing
a specific comment.

A comment's own author, or an admin, can **edit** or **delete** it from the **⋮** menu on that
comment. Editing shows an "(edited)" marker afterward; deleting is a soft, audited removal, not
a hard delete — the customer never sees a deleted comment at all, and it's shown to other
internal users as removed. Only an admin can still read a deleted comment's original text.

Moving a case to **Awaiting info** or **Solution proposed** while it has no public comment yet
(only internal notes, or none at all) shows a confirm dialog first — the customer would
otherwise see the case pause on them, or a solution appear, with no explanation of why or
what's proposed. **Add a comment first** closes the dialog with no change to the case;
**Proceed anyway** goes ahead with the transition regardless. No other state transition is
gated this way.

**Request update…**, in the case's **More** menu, posts a customer-visible comment nudging the
customer for a response — pick a first, second, or final reminder (each shown as a read-only
preview of the exact wording that will be posted) or write a custom message instead. It's only
offered while the case is **Awaiting info** or has a **Solution proposed**, since those are the
states where a reply from the customer is actually expected.

**Hold auto-closure…**, also in the case's **More** menu, exempts a case from the automated
auto-closure sequence until the date you pick. Setting or extending the hold automatically
posts an internal note in the timeline recording the hold and its date, so anyone on the case
can see when a hold was set or moved — resending the same date (e.g. an accidental re-submit)
doesn't post a duplicate note.

## Attachments

Click an image or PDF attachment to preview it: images open inline in a dialog; PDFs open in a
new browser tab (this is a browser limitation, not a portal choice: Chrome won't render a PDF
inside the sandboxed preview). Other file types don't have an inline preview; download them
instead.
