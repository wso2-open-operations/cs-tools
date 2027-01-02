# Monthly and weekly reports

Read when changing the deprecated, regression, EOL or account manager product usage reports, the weekly excluded-projects report, or the monthly time card report.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

## Monthly deprecated product usage report

`internal/deprecatedusagescan.SendReport`, registered as **`deprecated_product_usage_report`**, is the port of
the previous system's *Deprecated Product Version Usage Monthly Report*: the customers running a product version whose support
status is Deprecated in an active Primary Production deployment, mailed to the people who should act on it.
entity-service builds the list (`GET /reports/deprecated-product-usage?asOf=YYYY-MM-DD`, client in
`internal/deprecatedusagereport`; the joins and the Deprecated rule live there) and this task mails it through its own
template (`internal/notify/templates/deprecated_product_usage_report.html`,
`notify.RenderDeprecatedProductUsageReport`): the previous mail's opening sentence and a call to action, then one
table per region, each account's cells (account, CS ABT, account manager, technical owner) spanning its rows and each
project's cell spanning its versions; there is no Region column, as each region has its own heading. A version with
no EOL date yet shows "Not set". It has the same structure and behaviour as the EOL product usage report; only the
version rule differs. A deprecated version whose EOL date has passed is in both reports, on purpose.

- **When.** Default schedule `30 4 * * 1`: every Monday at 10:00 India Standard Time, in UTC (same `TZ=UTC` caveat
  as "Housekeeping"). Cron cannot say "the first Monday", so the handler takes its run's date in Asia/Colombo and
  sends only when it is a Monday from the 1st to the 7th; any other date succeeds without fetching anything. That Monday is the
  run's claimed period (`schedule.PeriodFromContext`; `Options.Anchor` only outside the engine), not the clock: the engine retries a
  failed run on every tick until the next Monday, and a retry on the 8th or later must still send the month's report.
  A month is lost only when every retry fails for the whole week; each failure alerts `ALERT_RECIPIENTS`, and the
  report can then be sent by hand with `--run-now=deprecated_product_usage_report`. A `--run-now` sends whatever the
  date (`Options.AnyDay`) and takes `--recipients`/`--cc` like every report task (`reportTaskNames`). A
  `TRYOUT_TASK` runs the scheduled handler, so it sends only in the first week; use `--run-now` with `--recipients`
  to test on another day.
- **Report date.** The day the run actually happens, in Asia/Colombo: the list is the versions' current Deprecated
  status, so a first-Monday run retried on Thursday shows Thursday's catalogue and is dated Thursday. Only the "is it
  the first Monday" check uses the period key. (The EOL report differs on purpose: its date drives its query.)
- **One report for everyone.** Every recipient gets the whole report, all regions, not only their own accounts: the
  audience agreed with CS. It is internal only.
- **Subject.** `deprecatedusagescan.SubjectFor`: the report name and the month it runs, e.g. "Deprecated Product Version
  Usage Monthly Report - December 2026" (the report is dated the day it runs), on the report and on the "no usage" note,
  so each month's mail is its own thread. A run-now or debug copy keeps its "[Test copy]" prefix.
- **Audience.** To is the task's own `SUB_CRON_RECIPIENTS` "to" (the CS leadership group) plus every listed
  account's manager and technical owner, each address once (ignoring case); Cc is its "cc", minus anyone already in
  To. With no "to" the task skips its query and succeeds, as the regression reports do. Its `registry.Task` leaves
  `To`/`Cc` nil for the same reason as theirs: failures go to `ALERT_RECIPIENTS` alone, never to every account
  manager on each retry. Because of that, `main.go` checks its own audience against `EMAIL_BASE_URL` at startup.
- **No deprecated usage.** An empty report **is sent**: a short "no customers are using deprecated product
  versions" note to the configured to/cc only, so the leadership group knows the report ran.
- `DEPRECATED_USAGE_REPORT_PORTAL_BASE_URL` optionally links account and project names to their CSM portal pages;
  unset, the report uses `CSM_PORTAL_WEB_BASE_URL` (the portal URL the other reports link to), and with neither set
  names stay plain text. A non-https value refuses to start.
- **An empty `to` only switches the report off for a plain sender.** With a debug list (debug mail mode) or a run-now
  recipient override, `notify.Redirects` is true and both monthly reports still build and send, to the redirect only;
  configuring a debug list without a `to` is how a report is tried without its real recipients.
- **Same checks as the EOL report.** A scheduled run sends only when its date is a Monday from the 1st to the 7th, and
  `Audience` adds an account manager or technical owner only when it is a single plain address (`net/mail`) and, when
  `DEPRECATED_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS` is set, in one of those domains; the rest are dropped and counted
  in a warning. Keep the two tasks' rules the same when changing either.

## Monthly product regression reports

`internal/regressionscan.SendReport`, registered three times -- `"product_regression_report_apim"`,
`"product_regression_report_iam"` and `"product_regression_report_integration"` -- is the port of
ServiceNow's three *Monthly Product Regression Report* scheduled reports. Each one was a plain list
report on cases filtered by the regression tag, "Fix ETA shared on last month", and that business
unit's product list, mailed as a PDF on the 1st at 09:00 India Standard Time to a fixed address
list. Here entity-service builds the list (`GET /reports/product-regressions?products=...`, client in
`internal/regressionreport`; the tag and the month window live there) and this task mails it as an
inline table grouped by product, with the introduction the ServiceNow mail carried, through its own
template (`internal/notify/templates/product_regression_report.html`,
`notify.RenderProductRegressionReport`).

The three reports are one handler constructor over a `regressionscan.Variant` (key, label, product
list): `regressionscan.DefaultVariants` holds the three product lists ServiceNow filtered on, and
`PRODUCT_REGRESSION_REPORT_PRODUCTS` (a JSON object of key to names) replaces any of them without a
code change -- an unknown key or an empty list refuses to start rather than mailing an empty report
every month. Three registry entries rather than one task sending three mails so that each report
keeps its own `SUB_CRON_SCHEDULES` and `SUB_CRON_RECIPIENTS` entry by exact task name, the way
every other task here is configured. Default schedule `30 3 1 * *`: 09:00 IST on the 1st, the hour
the reports have always arrived, in UTC (same `TZ=UTC` caveat as "Housekeeping" above). The month
reported is decided by entity-service in Asia/Colombo (the same +05:30), so a retry later in the
month still reports the same month.

A month with no regression cases is **still mailed**, as a short good-news note (subject
`<report subject> - No Regressions`, no table or action items; the template's `IF_NONE` region):
the ServiceNow reports omitted themselves when empty, which readers could not tell from a task that
had not run. The audience is **only** the task's own `SUB_CRON_RECIPIENTS` entry, reproduced from
ServiceNow, where the address lists were fixed per report. With no `to`, the task skips its query and succeeds, like the stale and open case reports.
Each `registry.Task` leaves `To`/`Cc` nil, as `migration_case_report` does: the audience is business
unit mail groups, and a failed period is retried on every tick, so failure alerts go to
`ALERT_RECIPIENTS` only.
`PRODUCT_REGRESSION_REPORT_LINK_BASE_URL` optionally turns each case id into a link
(`<prefix>/<case number>`); unset keeps the plain text the PDF had.

## Monthly EOL product usage report

`internal/eolusagescan.SendReport`, registered as **`eol_product_usage_report`**, is the port of the previous system's *EOL
Product Version Usage Monthly Report*: the customers still running a product version past its EOL date in an active
Primary Production deployment, mailed to the people who should act on it. entity-service builds the list (`GET
/reports/eol-product-usage?asOf=YYYY-MM-DD`, client in `internal/eolusagereport`; the joins and the EOL rule live
there) and this task mails it through its own template (`internal/notify/templates/eol_product_usage_report.html`,
`notify.RenderEolProductUsageReport`): the introduction the previous mail carried, then one table per region, each
account's cells (account, CS ABT, account manager, technical owner) spanning its rows; there is no Region column, as each region has its own heading and table and each project's cell
spanning its versions.

- **When.** Default schedule `30 4 * * 1`: every Monday at 10:00 India Standard Time, in UTC (same `TZ=UTC` caveat
  as "Housekeeping"). Cron cannot say "the first Monday", so the handler takes its run's Monday in Asia/Colombo and
  sends only when it is the 1st to the 7th; a later Monday succeeds without fetching anything. That Monday is the
  run's claimed period (`schedule.PeriodFromContext`; `Options.Anchor` only outside the engine), not the clock: the engine retries a
  failed run on every tick until the next Monday, and a retry on the 8th or later must still send the month's report.
  A month is lost only when every retry fails for the whole week; each failure alerts `ALERT_RECIPIENTS`, and the
  report can then be sent by hand with `--run-now=eol_product_usage_report`. A `--run-now` sends whatever
  the date (`Options.AnyDay`). A `TRYOUT_TASK` runs the scheduled handler, so it sends only in the first week; use
  `--run-now` with `--recipients` to test on another day.
- **Report date.** The report is fetched as of the run's Monday in Asia/Colombo, so a retry later in the week lists
  the same versions.
- **One report for everyone.** Every recipient gets the whole report, all regions, not only their own accounts: the
  audience agreed with CS (account managers, technical owners and leadership see the same list). It is internal
  only.
- **Audience.** To is the task's own `SUB_CRON_RECIPIENTS` "to" (the CS leadership group) plus every listed
  account's manager and technical owner, each address once (ignoring case); Cc is its "cc", minus anyone already in
  To. With no "to" the task skips its query and succeeds, as the regression reports do. Its `registry.Task` leaves
  `To`/`Cc` nil for the same reason as theirs: failures go to `ALERT_RECIPIENTS` alone, never to every account
  manager on each retry; `eolUsageTaskWithRecipients` carries its audience to the startup `EMAIL_BASE_URL` check.
- **No EOL usage.** Unlike the regression reports, an empty report **is sent**: a short "no customers are using EOL
  product versions" note to the configured to/cc only, so the leadership group knows the report ran.
- `EOL_USAGE_REPORT_PORTAL_BASE_URL` optionally links account and project names to their CSM portal pages; unset
  keeps plain text, and a non-https value refuses to start.

## Monthly EOL product usage report

`internal/eolusagescan.SendReport`, registered as **`eol_product_usage_report`**, is the port of the previous system's *EOL
Product Version Usage Monthly Report*: the customers still running a product version past its EOL date in an active
Primary Production deployment, mailed to the people who should act on it. entity-service builds the list (`GET
/reports/eol-product-usage?asOf=YYYY-MM-DD`, client in `internal/eolusagereport`; the joins and the EOL rule live
there) and this task mails it through its own template (`internal/notify/templates/eol_product_usage_report.html`,
`notify.RenderEolProductUsageReport`): the introduction the previous mail carried, then one table per region, each
account's cells (account, CS ABT, account manager, technical owner) spanning its rows; there is no Region column, as each region has its own heading and table and each project's cell
spanning its versions.

- **When.** Default schedule `30 4 * * 1`: every Monday at 10:00 India Standard Time, in UTC (same `TZ=UTC` caveat
  as "Housekeeping"). Cron cannot say "the first Monday", so the handler takes its run's date in Asia/Colombo and
  sends only when it is a Monday from the 1st to the 7th; any other date succeeds without fetching anything. That Monday is the
  run's claimed period (`schedule.PeriodFromContext`; `Options.Anchor` only outside the engine), not the clock: the engine retries a
  failed run on every tick until the next Monday, and a retry on the 8th or later must still send the month's report.
  A month is lost only when every retry fails for the whole week; each failure alerts `ALERT_RECIPIENTS`, and the
  report can then be sent by hand with `--run-now=eol_product_usage_report`. A `--run-now` sends whatever
  the date (`Options.AnyDay`). A `TRYOUT_TASK` runs the scheduled handler, so it sends only in the first week; use
  `--run-now` with `--recipients` to test on another day.
- **Report date.** The report is fetched as of the run's Monday in Asia/Colombo, so a retry later in the week lists
  the same versions.
- **One report for everyone.** Every recipient gets the whole report, all regions, not only their own accounts: the
  audience agreed with CS (account managers, technical owners and leadership see the same list). It is internal
  only.
- **Subject.** `eolusagescan.SubjectFor`: the report name and the report date's month (the run's first Monday), e.g.
  "EOL Product Version Usage Monthly Report - December 2026", on the report and on the "no usage" note, so each month's
  mail is its own thread; a retry later in the week keeps the month. A run-now or debug copy keeps its "[Test copy]"
  prefix.
- **Audience.** To is the task's own `SUB_CRON_RECIPIENTS` "to" (the CS leadership group) plus every listed
  account's manager and technical owner, each address once (ignoring case); Cc is its "cc", minus anyone already in
  To. With no "to" the task skips its query and succeeds, as the regression reports do. Its `registry.Task` leaves
  `To`/`Cc` nil for the same reason as theirs: failures go to `ALERT_RECIPIENTS` alone, never to every account
  manager on each retry; `eolUsageTaskWithRecipients` carries its audience to the startup `EMAIL_BASE_URL` check.
- **No EOL usage.** Unlike the regression reports, an empty report **is sent**: a short "no customers are using EOL
  product versions" note to the configured to/cc only, so the leadership group knows the report ran.
- `EOL_USAGE_REPORT_PORTAL_BASE_URL` optionally links account and project names to their CSM portal pages; unset,
  the report uses `CSM_PORTAL_WEB_BASE_URL` (the portal URL the other reports link to), and with neither set names
  stay plain text. A non-https value refuses to start.
- **Account contacts are checked before they are mailed.** The report names customers, projects and versions, and the
  manager and owner addresses come from user rows. `Audience` adds one only when it is a single plain address
  (`net/mail`) and, when `EOL_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS` is set, in one of those domains; the rest are
  dropped and counted in a warning. The configured to/cc are taken as given.
- **First Monday, checked on the run's own date.** A scheduled run sends only when its date (the claimed period, so a
  retry later in the week still counts) is a Monday from the 1st to the 7th, so a schedule overridden to fire daily
  does not mail the report seven times.

## Monthly account manager product usage emails

`internal/amusagescan.SendReport`, registered as **`account_manager_product_usage_report`**, sends each account
manager only their own customer accounts from the two full reports above: entity-service's EOL and deprecated usage
reports (the same two endpoints and clients, so the same Customer-only rule and filters; no entity-service change),
regrouped by `internal/amusagereport.Group` and rendered by `notify.RenderAccountManagerUsageReport`
(`templates/account_manager_product_usage_report.html`): an EOL section and a Deprecated section (a section with
nothing is left out), columns Account, Project, Product Version, Support Status, EOL Date, Technical Owner (no CS
ABT, no Account Manager, no region split). A deprecated version past its EOL date is in both sections, as in the
full reports. The wording (intro, call to action, section notes) is the text agreed with CS; change it there first.

- **When.** Default `0 5 * * 1` (10:30 IST), half an hour after the full reports, with their rules: first Monday
  only, dated from the claimed period, both reports fetched as of that Monday, `--run-now` sends any day.
- **Audience.** A run sends many emails: one per account manager in the reports (matched by email ignoring case),
  subject "EOL and Deprecated Product Usage - Your Accounts - <Month YYYY>", To the manager plus the task's optional
  `SUB_CRON_RECIPIENTS` "to", Cc its optional "cc". The accounts with no account manager, or one whose address is
  malformed or outside `ACCOUNT_MANAGER_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS` (the guardrail against mailing a
  customer list to an outside party; unset, the EOL report's `EOL_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS` applies),
  go in one more email, "... - Customer Accounts Without an Account Manager - <Month YYYY>", each with a reason under
  its name ("No account manager set" / "Account manager address not allowed"),
  to `ACCOUNT_MANAGER_USAGE_REPORT_NO_AM_RECIPIENTS` only (no "to", no "cc"). That variable is also the switch:
  unset, and no redirect, no run. Links use the EOL report's portal base.
  `registry.Task.To`/`Cc` stay nil: failures alert `ALERT_RECIPIENTS` only.
- **Fails closed.** With the task on and no domain list (neither variable), startup refuses: an outside address on a
  CSM user row would otherwise receive customer data. A quoted local part (`"a@x"@domain`) is rejected too.
- **Only this task checks addresses.** `notify.Client` passes To/Cc to the email service as given, and nothing
  here relies on the email service to refuse an outside address. The configured lists (no-AM recipients, "to",
  "cc") are not filtered: whoever deploys the task sets them.
- **Nothing listed sends nothing.** Unlike the full reports there is no "no usage" note; the full reports already
  say so to leadership.
- **Failures.** A fetch failure fails the run. Each email is sent on its own, and a retry would re-send all of them,
  so the run fails only when every email failed; when only some did, it succeeds and sends a `[PARTLY FAILED]`
  notice to `ACCOUNT_MANAGER_USAGE_REPORT_NO_AM_RECIPIENTS` naming the managers not reached, with the exact
  `--run-now=account_manager_product_usage_report --managers=...` command that re-sends theirs. The notice has its own
  30-second context, so it goes out even when the run's context is ending. If the notice itself fails, the run fails
  (alert, and a retry that re-sends every email, accepted for that double failure). A cancelled context stops the
  loop and fails the run. Errors carry counts only: the engine logs them and stores them in the ledger.
- **`--managers=a@x,b@y`** (run-now only, this task only, at most 100) sends just those managers' emails, for real,
  dated today: no no-AM email, no notice, and any failure or a listed manager with nothing to send fails the run.
  Combined with `--recipients`, those emails go to the override as test copies instead.
- **Testing.** A `debug` list or `--recipients` redirects every email of the run (one per manager) there, each
  `[Test copy]`-prefixed with its real To named in the body.

## Weekly excluded-projects report

`internal/acpexcludedscan.SendReport`, registered as **`acp_excluded_projects_report`**, mails the ACP standing recipients
a table of every project whose automatic-closure exclusion flag (`suspensionProcessOverridden`, the portal's "Exclude
this project from automatic closure") is set, asking them to review and turn the exclusion off when it is ready. The
data side is `internal/acpexcludedreport` (paging, the guard, the reason derivation); the mail is
`notify.RenderAcpExcludedProjectsReport` over `internal/notify/templates/acp_excluded_projects_report.html`.

- **Off unless `ACP_EXCLUDED_PROJECTS_REPORT_ENABLED=true`.** Independent of `ACP_ENABLED`. Deploy entity-service's
  `suspensionProcessOverridden` project-search filter first. An older build ignores the unknown body field and returns
  every project; `acpexcludedreport.Fetch` drops any project whose flag is not true (and logs a warning), so the
  report never lists an unflagged project, at the price of paging through all of them.
- **When.** Default schedule `0 5 * * 1`: Monday 05:00 UTC (10:30 in Colombo), after that day's reopen check and
  `acp_closure`. Override with `SUB_CRON_SCHEDULES`.
- **Selection.** The flag alone, no closure-state condition: an open flagged project is never suspended and a reopened
  one is never suspended again, so all flagged projects need review. `POST /projects/search`, limit 50 (the maximum; a
  larger limit is a validation error), offset increasing until `hasMore` is false, capped at 200 pages.
- **Columns.** Project key, Project name, Suspended reason. Key and name both link to
  `<portal base>/customers/projects/<path-escaped id>` (`ACP_EXCLUDED_PROJECTS_REPORT_PORTAL_BASE_URL`, else
  `CSM_PORTAL_WEB_BASE_URL`; neither leaves plain text). Everything is HTML-escaped.
- **Suspended reason** is derived (`acpexcludedreport.Reason`; the mapping is in its doc comment), never stored, and
  is the LAST suspension in the closure process record whatever the project's state now (an Open project reopened
  after a suspension still shows it; `closureState` is not read). A track (subscription end date, unpaid invoice,
  compliance) is suspended when its `suspensionProcessState` section has `event_type` `suspend` or
  `actionSuspendProject` `SUCCESSFUL`, or its per-track closure state is Suspended or Closed. The text is
  "Suspended: " plus the suspended tracks in that order; among tracks with a `suspended_on` date only the latest
  is kept (undated ones stay). No suspended track: "Never suspended" when the record is a non-empty JSON object,
  "Reason not recorded" when it is empty, `{}`, null or unparseable.
- **Audience.** To is `ACP_STANDING_CC_RECIPIENTS`, kept to `@wso2.com` unless `ACP_ALLOW_NON_WSO2_RECIPIENTS=true`
  (the ACP safeguard; `acpExcludedRecipients`). A `SUB_CRON_RECIPIENTS` `to` for the task replaces it, its `cc` is the
  Cc, its `debug` list redirects the mail. `registry.Task.To`/`Cc` stay nil: failures alert `ALERT_RECIPIENTS` alone.
  An empty audience succeeds with a log line and does not call entity-service.
- **Nothing flagged sends nothing** (a log line), unlike the usage reports' "no usage" note: there is nothing to
  review, so a weekly all-clear mail would only be ignored.
- **Run now.** Takes `--recipients` and `--cc` like every report (`--run-now=acp_excluded_projects_report`), and is a
  required report task at startup only while the task is enabled.

## Monthly time card report

`internal/timecardreport.SendReports`, registered as `"time_card_report"`, emails each project's contacts the
previous calendar month's approved effort, per case. It is **customer-facing**: the recipients are the project's
own contacts, not an internal list. Layering is the usual one: `internal/timecards` (entity-service client and wire
types), `internal/timecardreport` (the task), `internal/notify` (`RenderTimeCardReport`, `TimeCardReportSubject`,
`FormatMinutes`, template `templates/time_card_report.html`: table layout, inline styles, no vendor name or logo).

- **Projects.** `TIME_CARD_REPORT_PROJECT_KEYS`, comma-separated keys. Empty or unset is a logged no-op, never an
  error. Each key is resolved to a project id with `POST /projects/search` (a substring match on name, key and
  subscription type), keeping only the result whose `key` equals the configured one ignoring case; none, or more than
  one, fails that project.
- **Window.** The calendar month before the **period key's** month, in UTC (`PreviousMonth`): the first through the
  last day, so January reaches back to December of the previous year and February is 28 or 29 days. It derives
  from the period key (the cron firing), never the clock, so every retry of a period asks for the same window.
  Default schedule `30 5 2 * *` (05:30 UTC on the 2nd), overridable in `SUB_CRON_SCHEDULES`. Consequence for
  `--run-now`: it uses the period the schedule is in *now*, so run on the 1st before the 05:30 firing of the 2nd and
  it reports the month before last. The run-now log line has the exact from and to.
- **Report data.** `GET /projects/{id}/time-cards/report?from=&to=` (approved cards only, durations in whole minutes).
  A month with no approved time is **still sent**, with a "No time card data found for the selected period." card in
  place of the summary cards and table. Durations are formatted once, from integer minutes, as `<h>h <m>m`
  (`FormatMinutes`: 119 is `1h 59m`, 60 is `1h 0m`, never `60m`). Case type is humanised (`service_request` is
  `Service request`). Subject: `Time Card Report - <project name> - <Month YYYY>` (the key stands in for a missing name).
- **Recipients.** `POST /projects/{id}/contacts/search` (all pages): every contact with a non-empty email,
  de-duplicated ignoring case. One filter beyond legacy's none: integration users (`isCsIntegrationUser`, machine
  accounts that never read mail) are left out. Deactivated memberships are already excluded by entity-service.
  Invited-but-unregistered contacts ARE included, as legacy did. A project with no recipients is skipped with a
  WARN (project key and counts, never addresses) and does not fail the run.
- **Privacy.** The mail client has no Bcc, so a derived audience gets **one mail per address**: no customer ever sees
  another's address. Any Cc (manual runs only) is on every one of those mails.
- **Failures and retries.** Projects are independent: one failing never stops the rest, and the handler returns a
  single error naming every failed project key (`N of M projects failed (PRJ-2, PRJ-4)`), with each project's reason
  (status codes only, never addresses). A project whose mails partly failed counts as failed. **The handler has no
  memory of what it sent**, so when any project fails the engine retries the whole run on a later tick and the
  projects that already succeeded are mailed again. The only brake is `MaxAttempts: 2` on the task (one retry; the
  failure alert says no retry is coming), the same device `acp_closure` uses; there is no per-project ledger.
  To re-send one project after that, use `--run-now=time_card_report --project-key=KEY`.
- **Failure alerts.** `SUB_CRON_RECIPIENTS` `to`/`cc` for this task are the failure-alert audience, as for every
  task (the customers' addresses are never configured anywhere). A `debug` list redirects every mail to it (so one
  copy per would-be recipient), with `[Test copy]` in the subject.
- **`ALERTS_ENABLED=false`** silences it like every report.

**On-demand run (`--run-now=time_card_report`).** The one task whose run-now flags can **widen** a run, which is why
it is the deliberate exception to the "narrowing only" rule of `registry.Task.RunNowNarrow`: an operator has to be
able to send one customer's report (a missed month, a retry) or send a test to themselves, and neither is a subset of
the configured projects and contacts.

| Flags | Projects | Mailed to |
|---|---|---|
| none | `TIME_CARD_REPORT_PROJECT_KEYS` | each project's derived contacts (as scheduled) |
| `--project-key=KEY` | only `KEY`, whether configured or not | its derived contacts |
| `--project-key=KEY --to=a@x,b@y` | only `KEY` | the list, one mail, all in To |
| `--to=a@x,b@y` | every configured project | the list, one mail per project |
| any of the above plus `--cc=c@x` | unchanged | unchanged, plus Cc on every mail |

`--to` goes out with the **raw mail client**: no `[Test copy]` rewrite and it wins over a `debug` list (the operator
chose the audience, and may be re-sending to a customer on purpose). Without `--to` the task's normal sender
(debug mode included) is used. Each address is validated with `net/mail` (bare address, no display name, any invalid
one is refused, at most 50 per list); contacts are not fetched when `--to` is given. Like every run-now it writes **no
ledger row**, so it can mail a period the schedule already sent, and the start-of-run WARN says so. The window,
project count and recipient counts are logged (counts only, never addresses). The other tasks refuse `--to` and
`--project-key` as `not supported by task <name>`.
