# ACP closure and ACP reopen check

Read when changing the `acp_closure` sub-cron or the ACP reopen check (see also `docs/acp-closure.md`).

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

## ACP closure

`internal/acp.Run`, registered as **`acp_closure`** (default `0 4 * * 1-5`, 09:30 Colombo on
weekdays; TZ=UTC caveat as above), is the Account Closure Process, moved here from
`integrations/acp-closure-service` (still in the repo until this task runs in production; it now
refuses to start unless it is a log-only dry run, so the two can never both run for real, and its
rules are frozen: change them here). **Off
unless `ACP_ENABLED=true`**: it emails customers and suspends their projects, so it is never on by
accident, and while it is off no `ACP_*` setting is read, so a deployment without them still starts.
When it is on, a missing `ACP_SALES_ENTITY_*` setting stops startup.

The rules came over unchanged in `internal/acp/...` (`closure`, `sweep`, `suspensionstate`,
`recipients`, `notify` for the notice templates, `entity`, `salesentity`, and ACP's own `httpsec`
and `apierror`, which differ in shape from this component's). The service's own `CLAUDE.md` and
`README.md` describe the windows, recipients and invoice rules. entity-service's automatic reopen
keeps a copy of the invoice rules (`internal/service/acp_reopen_rules.go`); a rule change goes in
both places.

- **Reads and writes.** CSM (entity-service, `CUSTOMER_ENTITY_SERVICE_BASE_URL` with the shared
  `OAUTH2_*` client) gives the open-project list, closure states and notices sent, and takes the
  notice and suspension writes (`PATCH /projects/{id}`): **this component's client id must be in
  entity-service's `M2M_CLIENT_IDS`**. Salesforce, through sales-entity-service
  (`ACP_SALES_ENTITY_*`, its own credentials), gives the dates, people, opportunities and invoices,
  and takes `State__c=Suspended`. The standalone service reached the same entity-service endpoints
  through csm-integration-service, which forwards them unchanged.
- **Reopening is not here.** Until entity-service's ACP reopen (PR #3124) is deployed with
  `CSM_ACP_REOPEN_ENABLED=true`, a renewed or paid project stays suspended until someone reopens
  it by hand. Once it is, entity-service reopens an ACP-suspended project when a Salesforce
  event shows it renewed or paid, and once a day over every ACP-suspended project (the
  `acp_reopen_check` task below drives that); csm-notification-service sends the "Back to Open
  state" email (each one's CLAUDE.md, "ACP reopen"). entity-service keeps a copy of the invoice and
  date rules; `closure/rules_parity_test.go` and `sweep/rules_parity_test.go` run ACP's rules over
  the cases in `entity-service/internal/service/testdata/acp_rules_parity.json`, which entity-service
  runs over its copy too (skipped when that file is absent; `ACP_RULES_PARITY_FILE` points at
  another path). A rule changed here and not there makes ACP suspend a project every day and the
  reopen check reopen it, so change both and the file together.
- **Salesforce first, then one CSM update.** A suspension sets Salesforce `State__c` to Suspended
  (`suspendInSalesforce`), then writes the closure state **and** the suspension's record
  (`"event_type": "suspend"` with `"suspended_on": "YYYY-MM-DD"`, Colombo date) to CSM in one
  `PATCH` (`writeSuspension`). The day-0 notice before it is recorded as `"suspend_notice"`, which
  reads as window 0, so a retry sends no second notice and only retries the suspension.
  `"suspend"` is never written on its own: an Open project with a `"suspend"` record is what
  entity-service's reopen reads as "a person set it back to Open", and it would set Salesforce Open
  and email "Back to Open" for a project that was never suspended (PR #3124/#3126 review). So a
  Salesforce failure leaves the project Open in CSM with `"suspend_notice"` only, and the next run
  tries again (CSM first used to leave it for someone to fix by hand); and a reopen running between
  the two writes, after an event or the Salesforce echo of ACP's own write, finds nothing to reopen
  or finish. `suspended_on` is what entity-service checks before emailing for a project set back to
  Open by hand (only for a suspension in the last 7 days).
- **Dry run by default** (`ACP_DRY_RUN`, unset or malformed is true): decide and log, write
  nothing to CSM or Salesforce. Notices are only logged unless `ACP_EMAIL_SEND_ENABLED=true`
  (which needs `EMAIL_BASE_URL` and `EMAIL_FROM_ADDRESS`). Addresses outside `@wso2.com` are
  dropped unless `ACP_ALLOW_NON_WSO2_RECIPIENTS=true` (production only).
  `ACP_STANDING_CC_RECIPIENTS` adds the distribution lists to every notice; leave it empty
  outside production.
- **Startup refuses the unsafe combinations** (`acpConfig`, `cmd/server/acp_config.go`, table
  tests beside it), because each one either suspends customers who were never told or sends
  them the same notice on every run (PR #3126 review):
  - `ACP_DRY_RUN=false` without `ACP_EMAIL_SEND_ENABLED=true`. A real run records each notice and
    suspends on day 0 whatever the notifier did, so with emails off it would record notices nobody
    received and suspend customers who never got one. `acp.Run` refuses it again as a last guard.
  - `ACP_DRY_RUN=true` with `ACP_EMAIL_SEND_ENABLED=true` and no `debug` list. A dry run records
    nothing and windows are thresholds, so every run would send every due notice again (a project
    90 days out would get the 90-day notice on about 30 weekdays). With a debug list the
    repetition reaches only testers, which is the point.
  - A `debug` list with `ACP_DRY_RUN=false` and no `ACP_TEST_PROJECT_ID`. Notices would reach only
    the debug list while every project is recorded as notified and suspended on day 0.

  **`ALERTS_ENABLED=false` (this component's switch for all email) turns `acp_closure` into a dry
  run without emails** (logged at startup) instead of refusing: refusing would stop every other
  task too, and a real run with emails silenced is the first case above. Nothing is written, so no
  notice is recorded as sent; once alerts are back, the next real run sends the notice due then.
  **Notices are not caught up**: only the narrowest window reached is sent (`closure.dueWindow`),
  so after a pause longer than a window a project that crossed the 15- and 7-day windows meanwhile
  gets neither, and one whose end date passed gets the overdue warning (see "Overdue warning") and is
  suspended a grace period later. Keep a pause short, or check which projects crossed a window during it.
- **Overdue warning.** ACP never suspends a project on the end-date track without a notice before it
  (`sweep.gateOverdueSuspension`, all project types, whatever `ACP_EXCLUDED_PROJECT_TYPES` says). When the
  decision is to suspend (the day after the end date) and no notice of window 7 or narrower is recorded:
  - **Case A (first sight, past the end date).** The run sends an internal-only warning (Account Owner,
    Renewal Manager, Technical Owner; never the customer, subject `[ACP] Overdue Project Warning of ...`,
    saying the project is past its end date and will be suspended on or after a date) and records it in
    `based_on_subscription_end_date` as `7_days_notice` plus `overdue_warned_on` (YYYY-MM-DD in the
    operations zone). It does not suspend and does not email the customer. **The warning is recorded only if
    it was delivered**: when it reached nobody (no usable internal recipient, or a notifier that only
    logs: email sending off, a dry run) nothing is written, the next run tries again, and
    `Result.ProjectsOverdueWarningUndelivered` counts it. So a project with no deliverable internal
    recipient, or with email sending disabled, is **never suspended by ACP, by design**: it is never
    suspended unless a warning was really delivered. `Result.ProjectsOverdueWarned` counts the delivered
    ones; the "acp: finished" line carries both. `ProjectsActed` counts a warning only when it was
    delivered, and does not count a project already closed.
  - **Case B (a notice is recorded).** A `7_days_notice` carrying `overdue_warned_on` suspends only once
    that date is at least `ACP_OVERDUE_GRACE_DAYS` calendar days ago; before that the run does nothing
    (no repeat email). Then the existing day-0 path runs: the customer and internal suspension notices,
    then the suspension. **Undated events are not made to wait**: a `7_days_notice` recorded on schedule
    (before the end date, no `overdue_warned_on`) and a `suspend_notice` (a suspension being retried) behave
    as before. The date field is what tells an overdue warning from a notice sent on schedule.
  - `ACP_OVERDUE_GRACE_DAYS`: non-negative integer, unset or empty is 7, anything else refuses to start.
    `0` means warn in one run and suspend in the next (a run never warns and suspends together).
  - **Old projects are not emailed.** A project more than `ACP_SUSPENSION_CUSTOMER_EMAIL_MAX_OVERDUE_DAYS`
    calendar days past its end date (overdue days = `-DaysRemaining`, the value the decision used; strictly
    more than the limit) is still suspended, with the internal suspension notice, but gets no customer notice
    and no no-business-contact nudge (`applyCustomerEmailAgeLimit`). Unset or empty is 30, `0` is no limit,
    a negative or non-numeric value refuses to start. The overdue warning (internal only) and the grace wait
    come first as for any project. The notice record gains `actionSendCustomerNotification: "SKIPPED_OLD"`
    (an optional string field readers ignore; the suspension record carries it over).
    `Result.ProjectsCustomerEmailSkippedOld` counts these, on the "acp: finished" line; the limit is on the
    "acp: starting" line. End-date track only.
  - A project the other track already closed gets no warning. A renewal clears the warning only when the end
    date moves out so far that more days remain than the recorded window (more than 7 days for a
    `7_days_notice`, `movedOut`): the track is then reset to `open`. An end date moved to 7 days away or
    less keeps the warning, and the project is suspended once the grace has passed and the date is overdue. A dry run records nothing, so it logs the
    warning again every run. The invoice track is not changed: its notices and partner grace rules differ
    and it still suspends from its own record.
- **Testing.** A `debug` list for `acp_closure` in `SUB_CRON_RECIPIENTS` sends every notice there
  instead (`notify.ForReport`, `[Test copy]` subject), as for a report task. `ACP_TEST_PROJECT_ID`
  scopes a run to one CSM project. A `TRYOUT_TASK=acp_closure` is forced to a dry run unless
  `ACP_TEST_PROJECT_ID` is set, since a tryout talks to the real CSM and Salesforce, and it runs
  on weekends too (it emails only its debug list). A `--run-now=acp_closure` is a real run with
  the configured settings, the same as a scheduled one, unless narrowed with `--dry-run` or
  `--limit=N` (below).
- **Daily limit (`ACP_DAILY_LIMIT`).** A plain integer, default `0` = no cap; malformed or negative stops
  startup (`parseACPDailyLimit`). It caps the projects one run **acts on**: at least one notice sent or
  recorded, or a suspension attempted (decided from the cascades before they run, so a project whose
  action then fails still counts; a reset to open and a skipped project do not). Projects are walked
  most overdue first (the list is sorted by end date ascending), so the cap takes those; once it is
  reached the rest are not evaluated, one INFO line logs the counts (never names or addresses), and
  the run is **not** a failure. A dry run counts the same way, so a dry run with the limit shows what a
  capped real run would do. Projects excluded or filtered out do not consume it. The `acp: finished`
  line carries `projectsActed` and `projectsNotEvaluatedByLimit`. Unlike `AUTOCLOSURE_DAILY_LIMIT`
  there is no per-day ledger: the cap is per run, so a retry the same day acts on up to the cap again
  (the projects already handled are no longer due, so it takes the next ones).
- **Run-now narrowing.** `--run-now=acp_closure` takes `--dry-run`, `--limit=N` and `--full-sweep` (`RunNowFlags`
  `--dry-run`, `--limit`, `--full-sweep`; `--states` and the report flags are refused). They only tighten: `--dry-run`
  forces a dry run and cannot turn a configured one off; because a dry run records nothing, forcing it
  also turns emails off unless a `debug` list is set (otherwise the next run would send the same notices
  again, the combination startup refuses); `--limit=N` needs `N` > 0 and at most `ACP_DAILY_LIMIT` when
  that is non-zero (refused otherwise), else it sets the cap for the run. Suggested first real run:
  `--run-now=acp_closure --dry-run --limit=20`, read the log, then `--limit=20` for real.
- **Only an Open track acts.** A project is listed because its overall state is Open, but each track
  (end date, invoice) has its own closure state, and a person's reopen can leave one at "Pending
  Suspended", "Pending Closed", "Notified" and so on. A track whose own state is not Open does nothing:
  no read, no probe, no notice, no record, no suspension, no reset to open (`buildSubscriptionCascade`,
  `buildInvoiceCascade`, and `actSubscription` / `actInvoice` as a second guard). Before this, ACP sent the
  day-0 notice ("your project has been suspended") and recorded `suspend_notice` while `suspend` then
  skipped the track, so a customer was told of a suspension that never happened. The skipped track also
  does not mark the project closed for the other one, so an Open invoice track still notifies before it
  suspends.
- **A completed suspension is not repeated.** The legacy process re-ran an event only when its type
  changed or an action failed, so a project suspended and then reopened by a person was left alone until
  its date or invoice moved the event. An Open track whose saved `event_type` is `suspend` (and whose
  `actionSuspendProject`, if present, is `SUCCESSFUL`) does nothing when the decision is to suspend: no notice,
  no suspension, no record, and it does not mark the project closed for the other track
  (`suspensionstate.SuspensionCompleted`, `SuspensionCompletedForInvoices`). A date that has moved out past the
  recorded window (`movedOut`: more days remain than the recorded window's day count, 0 for a recorded
  suspend) resets the event to `open`, which clears this; the reset applies to any distance, not only
  beyond 90 days (a date extended from +7 to +45 starts the next term's reminders over).
- **Hybrid evaluation (screening, `ACP_SCREENING`, default ON).** Today every open project costs about six
  sequential Salesforce-backed calls, so a run takes tens of minutes. With screening on, a run first decides
  from **CSM's own copy** of the Salesforce data (entity-service's `/invoices/search` and
  `/project-opportunity-links/search`, Postgres `sf_invoice` / `sf_opportunity_link`, kept fresh by Salesforce
  events; M2M callers are internal callers there, `access_service.go` `M2MClientIDs` is `Unrestricted`) which
  projects the live path could act on, and skips the rest **before** the re-read and every live call
  (`Result.ProjectsScreenedOut`, one INFO with counts: listed, screened out, candidates by reason). The copy
  only decides **who to look at**; every notice, probe, record and suspension still runs on the live read,
  unchanged, so a lagging copy can delay an action but never cause a wrong one. **Because the default is on,
  the first run after deploy screens from the CSM copy; the weekly full sweep is the safety net.**
  - *Superset rule.* A project is a candidate if any of: (date) its CSM end date is missing or on or before
    today + 91 days (the widest window plus a day of margin; past dates included); (state) its
    `suspensionProcessState` records anything but "open" for either track, or cannot be parsed
    (`suspensionstate.HasRecordedEvent`; the reset still runs for a project whose date moved out past its recorded window);
    (invoice) it owns, through a link, an unpaid invoice with a due date on or before today + 91 days. The
    invoice test is safe because the suspend date is the due date, or invoice date + 60 days when the grace
    period applies and the credit period is at most 60 days, which is never earlier than the due date: a
    suspend date within the horizon implies a due date within it. The opportunity's stage and EULA version
    and the invoice's classification are not tested in the screen (the live path does that), so the two copies
    of the rules cannot drift. An invoice with no opportunity is ignored: the live path reaches invoices only
    through project, link and opportunity.
  - *How it reads.* The routes have no unpaid or due-date filter and a page is at most 50 rows, so all
    invoices are listed once (at most 1,000 pages, 50,000 invoices) and filtered in memory, then the links of
    the opportunities that own a relevant invoice are read by opportunity.
  - *Fail open.* Any read error, a page cap reached, a listing with fewer distinct invoices than it reported
    (offset paging over a changing table can skip a row), or an invoice whose due date does not parse sends
    **every** project through the live path for that run, with one WARN (candidates by reason `failOpen`).
    It never fails closed.
  - *Full sweep.* On `ACP_SCREENING_FULL_SWEEP_WEEKDAY` (Mon to Sun, Colombo time, default Mon) a run
    evaluates every project live, exactly as with screening off; this bounds a missed event to about a week.
    `--run-now=acp_closure --full-sweep` does the same for one run (it only widens the live scope; it
    leaves `--dry-run` and `--limit` alone). A run scoped to `ACP_TEST_PROJECT_ID` is always live.
  - *What a miss costs.* A late action by up to a week at worst (an event that never reached the copy, or a
    CSM end date that lags Salesforce's), never a wrong one. Known limit: the screen cannot see an invoice
    that never reached the CSM copy, nor a Salesforce end date that is earlier than CSM's; the full sweep
    catches both. `ACP_SCREENING=off` restores evaluating every project live on every run. Screened-out
    projects are not evaluated and never count against `ACP_DAILY_LIMIT`.
- **Repairing the CSM copy (`ACP_REPAIR`, default ON; `ACP_REPAIR_MAX_EVENTS`, default 200, 0 = off).** In the
  pass ACP already makes over Salesforce for a project (a candidate, or every project on a full-sweep day),
  it compares what it read with the CSM copy it has, with **no extra Salesforce call**, and posts one
  synthetic event `{eventType: "UPDATED", entity, referenceId}` per drifted record to entity-service's
  existing `POST /salesforce/events` (`entity.Client.PostSalesforceEvent`), whose ingest re-fetches the
  record and upserts it behind its stale-version guard. Compared: the project's start and end dates
  (`Project__c`, the project's Salesforce id), the account's partner flag (`Account`, the Salesforce account
  id), and each invoice's due, paid and invoice date by Salesforce id, an invoice missing from the copy
  counting as drifted (`Invoice__c`; entity-service ingests its opportunity inline). Anything else is
  ignored. It runs after the decision (the invoice part) and never changes it; a failed post is logged
  once (WARN) and ignored, never a project failure, never against the cap; a dry run posts nothing and only
  counts; a project the filters skip or screening leaves out is never compared; one event per record per
  run, at most `ACP_REPAIR_MAX_EVENTS` a run (over the bound: counted, not posted); one INFO per run with
  counts by entity (`compared`, `drifted`, `posted`, `failed`, `overCap`), no names or ids. The copy of
  invoices is the same one-off listing screening reads (`copySnapshot`), read lazily on a full-sweep day.
  entity-service acts on the events only for the families it has ingest enabled for
  (`CSM_MIGRATION_SALESFORCE_{ACCOUNT,PROJECT,OPPORTUNITY}_INGEST_ENABLED`); otherwise it acknowledges and
  ignores them (204). The route has no per-route check, so an M2M client works (`routes.go`
  `POST /salesforce/events`, `HandleEvent` never calls `ResolveScope`). Not repaired, because the copy
  cannot be matched or read: the opportunity's stage and EULA and link existence (CSM's rows carry no
  Salesforce id), the account's status and primary partner (CSM's account read does not return them).
- **Running without sales-entity-service reads (`ACP_SALES_ENTITY_READS`, `on` default, `off`).** With `off`
  ACP makes **no** sales-entity-service read (project, customer, contacts, linked opportunities, opportunities,
  invoices) and decides only from CSM's copy through entity-service (`sweep.CSMOnlyDetails`, the CSM client's
  existing reads: project dates and account, `GET /accounts/{id}` for the people and `hasPrimaryPartner`,
  project and account contacts, links, opportunities, invoices). The account life cycle is not in any
  account read, so the Customer accounts are listed once per run (`POST /accounts/search`,
  `filters.lifeCycle=Customer`, exact match; `csmOnlyDetails.prepare`): an account outside the list is "not
  Customer" (`ProjectsFilteredStatus`), a project with no account has no status (`ProjectsFilteredNoStatus`),
  and a list that cannot be read in full (error, page cap, fewer distinct accounts than reported) stops the
  run before anything is evaluated, fail closed. Primary-partner presence is entity-service's approximation
  (any partner link in `account_relationship`; no "primary" marker), which can only make a suspend date
  later, never earlier. **There is no live confirmation: the decision is only as good as the CSM copy**, so a
  stale invoice, end date or partner flag can cause a wrong notice or suspension. Screening, the weekly
  full sweep and the repair are off in this mode (nothing live to compare), logged at startup. The filters
  keep working from the CSM data. The `State__c` write of a suspension is a write and stays: the
  `ACP_SALES_ENTITY_*` settings are required for a real run (startup error if missing) and not for a dry
  run, where no sales-entity-service client is built at all. `acp.Clients.SalesEntity` is an interface so a
  test can prove a whole run makes zero reads and exactly one `State__c` write.
- **Selection filter.** The legacy process evaluated only some projects. A project is read and skipped
  (never a failure, never counted against `ACP_DAILY_LIMIT`, one INFO line with the counts, no names) when:
  - its `suspensionProcessOverridden` flag is true (`Result.ProjectsFilteredOverridden`): the legacy
    selection never evaluated such a project. The flag is on the CSM project record (set by the data sync or
    directly in the database) and entity-service returns it on `GET /projects/{id}` and
    `POST /projects/search`, always present, default false. ACP reads it from the fresh re-read, the
    record it decides from. **A response without the flag is skipped too** (fail closed, counted in
    `ProjectsFilteredOverrideUnknown`, with a WARN saying entity-service did not return it), because an
    entity-service that predates the field would otherwise put every exempted project back into the run.
    **Deploy order: entity-service with the field (and its migration) before this task runs**, else every
    project is skipped as unknown: safe, and visible in the count and the WARN;
  - its `subscriptionType` is in the excluded list (`skipIneligible`, `Result.ProjectsFiltered`; decided
    from the project read, before the Salesforce read). The list is `ACP_EXCLUDED_PROJECT_TYPES`, a
    comma-separated list of entity-service `SubscriptionType` values (trimmed, lowercased, blanks and
    duplicates dropped). **Unset** (variable absent) is the default `evaluation_subscription`,
    `cloud_support`, `cloud_evaluation_support`, `internal`. **Set but empty** (or only spaces and commas)
    excludes no type. An entry that is not a known `SubscriptionType` value refuses to start, naming it
    (`sweep.ParseExcludedProjectTypes`; the known list is a copy of the enum, since this is a separate Go
    module). A `ACP_TEST_PROJECT_ID` run uses the same list. The active list is on the "starting" line
    and on the skip-counts line (`excludedProjectTypes`);
  - its account's status is not `Customer`, trimmed and case-insensitive (`Result.ProjectsFilteredStatus`).
    The status is the sales-entity `/customer-search` row's `status` (`salesentity.Customer.Status`; the
    live `isRealTime` query ACP uses selects the account status field), which is what CSM's account life
    cycle mirrors. **A missing or empty status is skipped too** (fail closed, counted separately in
    `ProjectsFilteredNoStatus`), since the legacy selection required Customer; a project with no linked
    account is the same case. Applies only when the details come from Salesforce, as they do in a real run;
  - its account is itself a partner (`accountClassification == "Partner"`, `Result.ProjectsFilteredPartner`):
    both cascades are skipped. This is not `hasPrimaryPartner` (a customer that has a partner), which the
    invoice cascade still handles with its grace-period rule. The invoice cascade's own
    `isPartner && !hasPrimaryPartner` rule is kept and tested but a partner account is now skipped before
    the cascades, so Run no longer reaches it.

  The account filters run after the details are read (`skipByAccount`, in `evaluate`), so they apply to a
  scoped `ACP_TEST_PROJECT_ID` run as well, and an `ACP_TEST_PROJECT_ID` project that is a Prospect or a
  partner is skipped, not tested. The flag and project-type checks run on the re-read project, before the
  Salesforce read. `ACP_EXCLUDED_PROJECT_IDS` stays as the manual per-project exclusion (no flag needed).
  One difference remains: the legacy process evaluated Open and Restricted projects; the list here asks
  for Open only.
- **Parity with the previous process (checked 2026-11, rule tests updated).** The date itself is still the
  7-day window: a project is suspended the day AFTER its end date or invoice due date (`daysRemaining < 0`
  in `closure.decideFromDaysRemaining`, shared by both tracks, which the previous process counted alike).
  A customer contact's email must match `^[a-zA-Z0-9._%+-]+@[a-zA-Z0-9.-]+\.[a-zA-Z]{2,}$` as stored
  (`recipients.validEmail`, both tiers); a malformed one counts as no address, so its tier falls through.
  Checked and already matching, no change: partner accounts are never selected by the previous process either
  (a customer with a primary partner is, and keeps the grace-period rule); the four excluded project types are
  the same set; its internal-account special case never applies, since that account has no `Customer` status
  and is filtered by the status rule above. entity-service's reopen copy still reads "reopen only above 0
  days" (`acpDaysBetween`'s comment): that is safe (a project is never suspended on day 0 now) but is
  conservative by one day for a paid project.
- **Before the first real run**, run once with `ACP_DRY_RUN=false` scoped to the test project
  (`ACP_TEST_PROJECT_ID`, a `debug` list) and read the project back from CSM and Salesforce: its
  `suspensionProcessState` and closure state must have changed. A 200 from the PATCH is not proof
  (this component calls entity-service directly, not through csm-integration-service as the
  standalone service did, so its write path is new).
- **Weekends.** The schedule is weekdays only, and the handler also succeeds without doing anything
  on a Colombo Saturday or Sunday, for a retry that lands there, logging a WARN that says the run
  did nothing. Monday's run catches up: windows and suspension are thresholds. A tryout runs
  anyway.
- **Fresh read.** The open projects are all listed first, then each one is read again from CSM
  (`GetProject`) right before it is decided: by the last project the listing is as old as the
  run, and every record write sends the whole `suspensionProcessState` rebuilt from what was read,
  so deciding from the listing could undo a change made since (entity-service's reopen, say). CSM
  reads its own database, so the re-read sees every committed write. The write itself is not
  conditional: entity-service has no version check on `PATCH /projects/{id}`.
- **Failures.** A failed project never stops the others, with one exception: a CSM write failure
  every project would hit (401/403, 429, 5xx, or no response; `writesFailingError` in
  `sweep/writer.go`) stops the run. Notices go out before they are recorded, so carrying on would
  send every remaining due notice unrecorded and the next run would send them all again. A project
  whose own record is unusable (no Salesforce id, one Salesforce does not have, a date that does
  not parse; `dataError`) is **skipped** with a WARN and does not fail the run: no retry can fix
  it, and failing would retry and alert every weekday until someone fixed the record. Any other
  failure makes the run return an error, so the engine alerts and retries. The error names the
  run id and at most 20 failed project ids, never their errors (they can carry customer data); the
  log has each one. `RetryBackoff` is **4 hours** and **`MaxAttempts` is 2** (one retry a day,
  `registry.Task.MaxAttempts`): a retry repeats nothing already recorded in CSM, except a notice
  whose email went out while its CSM record failed, which is sent again, so the rest waits for the
  next weekday's run.
- **A write is tried before every notice** (`probeRecordWrite`, `CheckRecordWritable`): the project's
  `suspensionProcessState` is written back unchanged (`{}` when it has none). If CSM refuses it for
  the project's own reason (400, 404, 409, 422), nothing is sent and the project is skipped as a
  `dataError`, on every run until its record is fixed. Without it, a project whose record CSM
  refuses would get the same notice every weekday, sent and never recorded (PR #3126 review). A
  refusal every project would get stops the run before the first notice. The cost is one extra CSM
  write per notice.

## Product discussion reports

`productdiscussionscan.Send`, registered as **`product_discussion_weekly_report`** (`30 3 * * 1`, Monday 09:00 IST)
and **`product_discussion_monthly_report`** (`30 3 1 * *`, the 1st 09:00 IST) by `productDiscussionReportTasks`
(cmd/server/product_discussion_reports.go), **only when `PRODUCT_DISCUSSION_REPORTS_ENABLED=true`**. Data comes from
entity-service (`internal/productdiscussionreport`): `GET /reports/product-discussions?period=week|month&date=YYYY-MM-DD&products=a,b`
and `GET /reports/product-discussions/recipients` (`{"leads":[{"email","productNames"}]}`); all metrics are
computed there, this component only renders (`notify.RenderProductDiscussionReport`).

- The period is derived from the engine's period key (`schedule.PeriodFromContext`; `Options.Anchor` is the
  fallback outside the engine), in Asia/Kolkata: weekly sends `date` = the Monday of the week before the
  anchor's week, monthly the 1st of the previous month. A retry passes the same date.
- Audiences: the task's `SUB_CRON_RECIPIENTS` `to`/`cc` get the all-products report (skipped when `to` is
  empty, the leads are still mailed); each lead gets a report filtered to their products, `to` = the lead
  only (a lead who is also in `to` gets both). Everything goes through `notify.ForReport(..., debugFor(task))`
  and `ALERTS_ENABLED`. One audience failing does not stop the others. Every failure (network, timeout, any 4xx or 5xx from
  entity-service or the email service, a failed send, a
  response whose `products` echo is not the requested filter) is joined and returned after all audiences were
  attempted, so the engine retries and alerts `ALERT_RECIPIENTS`; failures are logged without addresses. Known cost:
  a retry re-mails the audiences already sent in the failed run. A lead with no product names, or with a product name
  containing a comma, is a lasting data problem: logged and skipped, not returned, so it does not re-mail everyone on
  every run. Only a 404 from entity-service on the report or
  recipients route (git internals off) is logged and returns nil; an email-service error, a 404 included
  (`sendError`), is never read as "feature off".
- `MaxAttempts` is 2, and a retry re-sends the audiences that had already succeeded (no memory).
- The `products` filter is comma-separated, so a product name containing a comma is refused for that lead
  (logged and skipped, never a different filter). The recipients are in `regressionTasksWithRecipients` for the
  EMAIL_BASE_URL startup check; `registry.Task.To/Cc` stay empty so failures alert `ALERT_RECIPIENTS` only.
- `PRODUCT_DISCUSSION_REPORT_LINK_BASE_URL` (optional, https): dashboard `{base}/dashboard/product-discussions`, case
  `{base}/cases/{caseId}`; unset means plain text.
- Lead addresses come from entity-service data nothing here reviews, and the mail carries case numbers and subjects, so a
  lead is mailed only at an address in `PRODUCT_DISCUSSION_REPORT_LEAD_DOMAINS` (comma-separated, each starting with `@`,
  matched as a suffix of a single-`@` address; unset = `@wso2.com`; a malformed entry refuses to start). A lead outside
  them is skipped and logged by count only, not returned (a lasting data problem).
- Both tasks are in `reportTaskNames()` (run-now `--recipients`/`--cc`); the startup check expects them only
  when the flag is on (`reportTaskNamesFor`).

## Product discussion reconcile

`productdiscussions.RunReconcile`, registered as **`product_discussion_reconcile`** (default `0 * * * *`, hourly;
override via `SUB_CRON_SCHEDULES`), drives entity-service's reconciliation of the product discussions linked to
GitHub (git internals): `POST /product-work-items/reconcile`, `{cursor, limit: 200}`, call after call from the
start while the answer says `more`, following `nextCursor`. entity-service reads each product's tracking
board, corrects the linked issues' title, labels, state and board status (writing the missed status
changes as events), refreshes the linked issues a board no longer lists, recovers missed board moves and inaccessible links,
and records the first reply; see its CLAUDE.md, "Product discussions". This
task decides nothing itself. **Off unless `PRODUCT_DISCUSSION_RECONCILE_ENABLED=true`** (parsed by
`envBool`; an unparseable value keeps the default, off, so the feature arrives with configuration only), and it needs entity-service with
`GIT_INTERNALS_ENABLED=true` and an engineering entity URL, and this client's id in `M2M_CLIENT_IDS`. When
entity-service has the feature off the route is not registered and the first call answers 404: the run logs
a warning (404 from entity-service, with the request path and the base URL's host, never its credentials) and succeeds, with
no alert. Only a 404 on the first call is treated so; any other status, or a 404 later in a run, fails it.

- **Single-flight by a deadline.** The engine does not stop a new period's run starting beside a still-running
  one, so each run ends before the next slot: its deadline is the schedule's next firing after the run's
  period (`schedule.PeriodFromContext`; a `--run-now` has none and uses the clock, skipping a slot closer than
  a call plus the margin) minus 1 minute. No call and no rate-limit wait is started that could reach past it
  (the 2-minute call timeout counts); a run that gets there fails with the position it reached and alerts.
- **Stale-claim cap.** The ledger treats a claim as orphaned after 2 x `DRIVER_INTERVAL`, so a later tick could
  re-claim the period while the run still goes; the deadline is therefore the earlier of the next slot - 1 minute
  and claim + 2 x `DRIVER_INTERVAL` - 1 minute (`engine.StaleClaimAfter`).
- **Schedule check at startup.** A `SUB_CRON_SCHEDULES` override whose firings are at most a call plus the margin
  (3 minutes) apart refuses to start (`productdiscussions.CheckSchedule`): every run would fail at its first call. A
  wider gap is accepted: a run starts at the first driver tick after its firing, so one can still fail when that tick
  lands within 3 minutes of the next firing (with a fixed trigger phase, every run of that schedule would).
- **No retry.** `MaxAttempts` is 1: a failed or cut-short run is not retried. The next hourly run starts from
  the beginning and does the same work (a retry could also overlap it).
- **Registered last** in the tick (after the short, bounded redelivery task): a run can take most of an hour, and a tick's tasks run one after another,
  so it does not delay the others of the same tick. A run occupies the process until its deadline, so tasks due in
  later ticks of the same hour wait when `DRIVER_INTERVAL` is shorter than 1 hour.
- A call that answers `retryAfterSeconds` (GitHub rate limit through the engineering entity): up to 900 s
  is waited out (the wait respects the run's context) and the run continues from the returned cursor, at
  most 3 waits a run, and only when the wait and the next call fit before the deadline. Otherwise the run
  returns an error naming the board/cursor reached and the items checked. The per-call HTTP timeout is
  2 minutes, above entity-service's default `REQUEST_TIMEOUT` of 60 s.
- entity-service answers 409 `reconcile_in_progress` when another reconcile call is running; that fails the run.
- A run in which boards or issues failed (`failed` summed over the calls) returns an error (entity-service's
  log names each one). A call error, a call that makes no progress (`more` with a cursor that did not move)
  or more than 5,000 calls also fail the run.
- The response may carry `commandsFailed`, `commandsStuck` and `linksNeedingAttention` (running totals of
  write-back commands, absent = 0; decoded tolerantly). They are read from the LAST response of the run, and
  any non-zero value fails the run like `failed > 0` (same alert path); the error names each non-zero count in
  words (portal actions not delivered to GitHub, waiting more than 2 hours, linked issues needing attention).
- The `finished` log line carries `boards`, `itemsChecked`, `linksUpdated`, `statusEventsWritten`,
  `notOnBoard`, `failed`, `commentsChecked`, `firstResponsesSet`, `linksRecovered`,
  `statusHistoriesChecked`, `statusEventsRecovered`, `creationsRecovered`, `creationsAbandoned` (all summed over
  the calls; absent = 0, no alerting), and the three last-response counts above.
- Calls entity-service with the shared `OAUTH2_*` client through `acp/entity`, 2-minute timeout per call
  (entity-service stops short of its own request deadline and answers with a cursor).
- There is no backfill task: the one-off backfill of existing issues is an operator's tool (entity-service
  `POST /product-work-items/backfill`, see its CLAUDE.md).

## Product discussion webhook redelivery

`productdiscussions.RunWebhookRedelivery` (internal/productdiscussions/redelivery.go), registered as
**`product_discussion_webhook_redelivery`** (default `50 * * * *`, override via `SUB_CRON_SCHEDULES`) **only when
`PRODUCT_DISCUSSION_WEBHOOK_REDELIVERY_ENABLED=true`** (default `false`). One call of entity-service
`POST /product-work-items/webhook-redeliveries` (no body, same client as the reconcile; timeout the smaller of 2 minutes and the stale-claim window, 2 x `DRIVER_INTERVAL`, less the reconcile's 1-minute margin) that
redelivers failed GitHub webhook deliveries. Answer `{"checked","redelivered","skipped","failed"}` or
`{"skipped":"not_configured"}` (`skipped` is a string there, so it is decoded raw by its first byte: absent or
`null` = 0, a number = that count, exactly `"not_configured"` = log and succeed, any other string fails the run
quoting it). A 404 (feature off in entity-service; logged as a warning with path and host) and `not_configured`
succeed with no alert; `failed > 0` fails the run naming the counts (engine alert path); any other error fails it. `MaxAttempts` 1: the next hourly run does the work again.
The answer may also carry `givenUp` (events that already had three redelivery attempts and are no longer retried;
absent = 0): it never fails the run on its own, but when it is above 0 and the run otherwise succeeded one WARN line
"N webhook deliveries were given up after three redelivery attempts" is logged. Counts (including `givenUp`) are logged on success.

## Product discussion SLA snapshot

`productdiscussions.RunSLASnapshot` (internal/productdiscussions/slasnapshot.go), registered as
**`product_discussion_sla_snapshot`** (default `25 18 * * *`, 23:55 Asia/Kolkata every day; written in UTC
because schedules are read in the process's own time zone, TZ=UTC caveat as above; override via
`SUB_CRON_SCHEDULES`), **off unless `PRODUCT_DISCUSSION_SLA_SNAPSHOT_ENABLED=true`** (`envBool`). One call of
entity-service `POST /product-work-items/sla-snapshots?date=YYYY-MM-DD` (no body, same client as the reconcile, 2-minute
timeout) that stores the day's SLA snapshot of open product discussions for the product-lead dashboard's
trends. Answer `{"snapshotDate","written","deleted"}`, logged on success. A 404 (feature off in entity-service)
is logged as a warning with path and host and succeeds, as in the reconcile; any other status, a transport
error or an unreadable answer fails the run (engine alert). `MaxAttempts` 1: tomorrow's run takes the next
snapshot. Needs entity-service with `GIT_INTERNALS_ENABLED=true` and this client's id in `M2M_CLIENT_IDS`.

- **Day label.** With the default hourly `DRIVER_INTERVAL` the 18:25 UTC firing is executed at the next tick
  (19:00 UTC, 00:30 IST), after IST midnight. The call therefore sends `date`: the Asia/Kolkata calendar
  date of the run's period (`schedule.PeriodFromContext`, the scheduled firing instant; the current time
  for a `--run-now`, which has none), so that run labels the snapshot with the scheduled day. entity-service
  accepts today or yesterday (Asia/Kolkata); an older date (a run delayed by more than a day) is a 400,
  which fails the run and alerts.
- **Registered before the reconcile** (next to the short redelivery task), so a long reconcile in the same tick cannot delay it.
- **Bulk reads (`ACP_BULK_READS`, `off` default; only with `ACP_SALES_ENTITY_READS=off`).**
  `POST /acp/projects/search` replaces the project listing (`sweep/bulk.go`); pages are sorted back into end
  date order for `ACP_DAILY_LIMIT`. **Deploy entity-service with the route first.** The copy only finds
  projects with nothing to do: the real evaluation runs over it with a writer and notifier that only record
  a call, and anything but a completely quiet result (send, write, error, data warning, a read the copy
  lacks such as contacts) takes the unchanged live path, which re-reads. **Do not restate closure rules in
  `bulk.go`, and do not send or write from the copy.** A new read in the cascades needs no change (the copy
  marks it unanswerable); a new field the cascades decide from must be added to the endpoint and to the
  required keys. Any listing problem logs one WARN and the run takes the normal path. With it on, an idle
  project is not read (a failing read of it no longer fails the run), a project becoming due mid run waits
  for the next run, and a listing cut short with a well formed last page is not detectable.
  Tests: `bulk_equivalence_test.go` compares off and on over generated datasets
  (`ACP_BULK_SEEDS=20000 go test -run BulkReadsMakeNoDifference ./internal/acp/sweep/`).

## ACP reopen check

`acp.RunReopenCheck`, registered as **`acp_reopen_check`** (default `30 3 * * *`, 09:00 Colombo every
day, half an hour before `acp_closure`; TZ=UTC caveat as above), drives entity-service's daily safety
net for ACP suspensions: `POST /acp/reopen-check`, `{cursor, limit: 5}`, page after page while
the answer says `more` (a page short of time stops early, after at least one project, with `more`
set). entity-service checks every project ACP's record still shows suspended,
reopens the ones whose renewal or payment an event missed, and finishes a project a person set back
to Open (Salesforce Open, the "Back to Open state" email). A project an admin set to Open with the
portal's "Edit closure state" dialog (overall state only, the track still suspended) is reopened
once renewed or paid; one set by hand to anything else is left alone. See its CLAUDE.md, "ACP reopen". This task
decides nothing itself. **Off unless `ACP_REOPEN_CHECK_ENABLED=true`**, and it needs entity-service
with `CSM_ACP_REOPEN_ENABLED=true` (the route is not registered otherwise: the run fails with a 404
and alerts). Whether anything is written is entity-service's `CSM_ACP_REOPEN_DRY_RUN`, so after that
is switched off the next run reopens everything that was only logged as "would reopen" during the
dry run. Independent of `ACP_ENABLED`.

**Turn it on together with entity-service's live reopen.** `ACP_REOPEN_CHECK_ENABLED=true` here and
`CSM_ACP_REOPEN_ENABLED=true` with `CSM_ACP_REOPEN_DRY_RUN=false` in entity-service are a pair. With
entity-service's reopen live and this off, a reopen that fails past Service Bus's redeliveries is never
retried, and a project set back to Open by hand is never finished. With this on and entity-service's
reopen off, every run fails with a 404 (or a 403 if this client is not in `M2M_CLIENT_IDS`).

- **Runs before `acp_closure`**: registered first, so a tick that covers both (the driver late, or a
  restart after 04:00 UTC) still reopens a project before `acp_closure` could send it a reminder.
- Calls entity-service with the shared `OAUTH2_*` client (its id in entity-service's
  `M2M_CLIENT_IDS`, as for ACP), with a 2-minute timeout per page.
- A run in which a project failed returns an error naming at most 20 project ids (the errors are in
  entity-service's log); retried after 4 hours, like `acp_closure`, and at most once a day
  (`MaxAttempts` 2), so a failure that lasts (entity-service's reopen not on yet) alerts twice a day,
  not five times; the next day's run catches up. A page error, a page that makes no progress, or more
  than 2,000 pages stops the run with an error.
