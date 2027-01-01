# PLG tasks: signups, weekly overview, registration validation

Read when changing PLG signup ingestion, the weekly PLG overview report, or PLG registration validation.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

## PLG signups from Moesif

**`plg_moesif_sync`** (default `*/15 * * * *`) lands WSO2 Cloud signups in the PLG portal. Moesif is the
source of truth: a registration event (`metadata.initiating_product`, once per signup) becomes one
registration, by company id, user id and product (the entry product),
posted to entity-service's `POST /plg/registrations/ingest`. entity-service maps the product name to a
portal product. The subscription events a signup also emits (one per product) are not read by default, so
each organisation gets one registration; add `cloud-core.billing.select-subscription-plan` to
`PLG_MOESIF_SYNC_EVENTS` to read them. The Overview's charts (trend, entry product, UTM campaign, email,
qualification, qualified by UTM campaign) count each organisation once, by its earliest registration; the seventh, Organisations by Activated Product, counts the activation time below. The API's
summary total, registrations by product, lifecycle stage and subscription mix count registrations
(pairings), so they also include pairings earlier syncs stored from subscription events until those are cleared. **Off unless `PLG_MOESIF_SYNC_ENABLED=true`**; `MOESIF_API_KEY` is then required.

- **Window, not a cursor.** Each run reads the last `PLG_MOESIF_SYNC_WINDOW_MINUTES` (default 2 ×
  `DRIVER_INTERVAL`, at least 2 hours) of events, ending now. Ingest is idempotent, so the overlap only
  refreshes what is stored, and a failed or superseded period is covered by the next run as long as the
  outage is shorter than the window. The handler reads the wall clock, not the period start. Startup
  refuses a window shorter than the schedule's longest gap between runs plus `DRIVER_INTERVAL`
  (`schedule.LongestGap`), since events in between would never be read, and a schedule limited to
  certain days of the month, months or years, whose gaps an eight-day sample cannot bound.
- **Country.** Read from the event's `request.geo_ip.country_name` (the country's name; the geo object also holds the IP address and coordinates, which are never requested) and sent as `countryName`; entity-service stores it on the organisation, and the first country stored is kept: an event with none leaves it as it is, and a later event (a subscription event, say) never replaces it.
- **Failures.** An event with no company id or product, or one entity-service rejects, is recorded in
  `plg_ingest_failure` under its Moesif event id, by ids only; entity-service keeps one open row per
  event id (a partial unique index, migration 0288), so later runs do not repeat it. Neither fails the
  run, but a failure that cannot be recorded does, after every other failure was attempted. Moesif or entity-service unreachable,
  or a window larger than `PLG_MOESIF_SYNC_MAX_PAGES` pages, fails it (retried and alerted as usual).
- **Visit and UTM metadata.** Each registration also carries the event's `utm_source` / `utm_medium` /
  `utm_campaign` (the landing URL of the visit that led to the signup), `initial_utm_*` (the first visit,
  kept across visits only with Targeting cookie consent), `referring_domain`, `initial_referring_domain`,
  `sign_in_method` and `preferred_language`, read from `metadata.<name>` (`PLG_MOESIF_SYNC_METADATA_PREFIX`,
  `-` for top-level fields) and sent as `metadata`; entity-service stores them per pairing.
- **Personal data.** Only time, action, user id, company id, the product fields and that marketing
  metadata (no names or emails) are requested from Moesif; names and emails are never read. `internal/moesif` never logs or returns a response body.
- **`internal/moesif`** is the shared Management API client (event search with `search_after` paging, sorted on `request.time` then `_id` so same-millisecond events are not skipped at a page edge).
  Later Moesif sub-crons (activity data) reuse it and `MOESIF_API_KEY`; keep their runs bounded, since
  sub-crons run one after another.

## PLG registration validation

**`plg_registration_validation`** (default `20 * * * *`) fills each product's registration playbook from
its Moesif activity. **Off unless `PLG_REGISTRATION_VALIDATION_ENABLED=true`**, and a dry run (derive and
log, write nothing) until `PLG_REGISTRATION_VALIDATION_DRY_RUN=false`. A registration
is the entry product (`WSO2_CLOUD`, `AGENT_PLATFORM`, `IAM`, `API_PLATFORM` or `INTEGRATION_PLATFORM`, all five by
default) and is checked against **every** platform, not only its own, so a Cloud signup, which has no platform of
its own, is validated by its work on any of them. `plgvalidation.Platforms` lists the Moesif `metadata.platform`
values read: `Agent Manager`, `Identity Platform`, `API Platform`, `Integration Platform`. Each product needs an
active registration playbook in entity-service, or it is skipped with a warning. Every
product's action is read from the event's `action_name` (`plgvalidation.ActionField`), the one property
populated in all of them: `amp.console.onboarding.wizard-step-viewed` (Agent Manager),
`identity-platform.organization.overview-view`, `apip.admin.landing-page-open`,
`integration-platform.console.navigation.page-view`.

- **Each run**: `POST /plg/registrations/validation-queue` lists the product's REGISTRATION pairings signed
  up within `WINDOW_HOURS` (12) plus `GRACE_HOURS` (24); Moesif is read for 50 companies per query
  (company id, time and `action_name` only); `internal/plgactivity` counts the user's actions in the first
  `WINDOW_HOURS` after signup; one `PUT /plg/pairings/{id}/registration-validation` per pairing writes the
  summary and values. entity-service attaches the playbook, never overwrites an engineer's value, and
  closes and abandons the pairing when the outcome is EXCLUDED. This client's id must be in
  entity-service's `M2M_CLIENT_IDS`.
- **Rules**: the onboarding tasks are not derived, they are left to the engineer.
  An action is any platform action, deletions and page views included (the dotted names above count; an
  action starting `cloud-core.` is an account event and does not); `registered-gateway` and
  `rotated-gateway-token` are not (the platform emits them minutes after signup), nor are account events
  such as `Select Subscription Plan`. `ELIGIBLE_ACTIONS` (10) or more is ELIGIBLE and HIGH;
  `MODERATE_ACTIONS` (5) or more is MODERATE, fewer LOW, none NONE, all MONITOR. A CORPORATE email is
  ELIGIBLE; INTERNAL or DISPOSABLE is EXCLUDED.
- **Email classification**, when the pairing has none or UNKNOWN: the owner's email is read from the
  Cloud Directory API (`CLOUD_API_*`), kept in memory only, and reduced to its domain and a role-mailbox
  flag (`admin@`, `test+1@`). Only the domain goes to the CSM AI service's
  `POST /ai/email-domains/classify`; a PERSONAL domain with a role mailbox becomes DISPOSABLE. A Directory
  or AI failure leaves it unset for the next run. Off, with a warning at start, unless
  `CSM_AI_SERVICE_BASE_URL` and `CLOUD_API_BASE_URL` are both set. Never log the email or the domain. Each run's "done" line counts the Directory reads it made (`classifyAttempts`).
- **Queue order**: pairings never validated come first, then the least recently validated, so a
  queue over `QueueLimit` (1000) cannot starve the same pairings every run.
- **Stale exclusions**: entity-service abandons only when the classification the run will hold still
  excludes (an engineer may have changed it since the queue was read). Otherwise it writes nothing and
  answers `stale`; the job counts it and the next run decides again. A zero `WINDOW_HOURS` fails the run.
- **Failures**: Moesif or the queue failing fails the run. A failed write is logged and the others go
  on; the run then fails naming at most 10 pairing ids. A product without an active registration
  playbook is skipped with a warning.

## PLG signups from Moesif

**`plg_moesif_sync`** (default `*/15 * * * *`) lands WSO2 Cloud signups in the PLG portal. Moesif is the
source of truth: a registration event (`metadata.initiating_product`, once per signup) becomes one
registration, by company id, user id and product (the entry product),
posted to entity-service's `POST /plg/registrations/ingest`. entity-service maps the product name to a
portal product. The subscription events a signup also emits (one per product) are not read by default, so
each organisation gets one registration; add `cloud-core.billing.select-subscription-plan` to
`PLG_MOESIF_SYNC_EVENTS` to read them. The six Overview charts (trend, entry product, UTM, email,
qualification, qualified by UTM) count each organisation once, by its earliest registration. The API's
summary total, registrations by product, lifecycle stage and subscription mix count registrations
(pairings), so they also include pairings earlier syncs stored from subscription events until those are cleared. **Off unless `PLG_MOESIF_SYNC_ENABLED=true`**; `MOESIF_API_KEY` is then required.

- **Window, not a cursor.** Each run reads the last `PLG_MOESIF_SYNC_WINDOW_MINUTES` (default 2 ×
  `DRIVER_INTERVAL`, at least 2 hours) of events, ending now. Ingest is idempotent, so the overlap only
  refreshes what is stored, and a failed or superseded period is covered by the next run as long as the
  outage is shorter than the window. The handler reads the wall clock, not the period start. Startup
  refuses a window shorter than the schedule's longest gap between runs plus `DRIVER_INTERVAL`
  (`schedule.LongestGap`), since events in between would never be read, and a schedule limited to
  certain days of the month, months or years, whose gaps an eight-day sample cannot bound.
- **Failures.** An event with no company id or product, or one entity-service rejects, is recorded in
  `plg_ingest_failure` under its Moesif event id, by ids only; entity-service keeps one open row per
  event id (a partial unique index, migration 0288), so later runs do not repeat it. Neither fails the
  run, but a failure that cannot be recorded does, after every other failure was attempted. Moesif or entity-service unreachable,
  or a window larger than `PLG_MOESIF_SYNC_MAX_PAGES` pages, fails it (retried and alerted as usual).
- **Activations (`plg_product_activation`; optional, `PLG_MOESIF_SYNC_ACTIVATION_ENABLED=true`, off by default, needs the sync enabled).** Its own
  task, **weekly by default** (`0 3 * * 1`, `plgsignups.DefaultActivationSchedule`; override with `SUB_CRON_SCHEDULES`; `--run-now=plg_product_activation`
  runs it on demand), not part of the 15-minute sync: it reads the whole trial every run, so it needs no more often. It adds a product to an
  organisation the first time its console is opened, and records when (entity-service's `plg_org_platform.activated_on`, which the Overview's activations chart counts). It does **not** read every console event: one Moesif aggregation
  (`moesif.Client.FirstSeen`: the events of `PLG_MOESIF_SYNC_ACTIVATION_EVENTS`, grouped by `metadata.platform` and `company_id`, with the
  minimum `request.time`) returns one row, the earliest event, per organisation and product. The default events are the Agent Manager and
  Integration Platform `*.console.session.start`, the Identity Platform `*.organization.overview-view` under both its `iam-platform` and
  `identity-platform` prefixes, and the API Platform's `apip.admin.landing-page-open` (its admin console's landing page). The product comes from the event's **`metadata.platform`** display name, mapped by
  `PLG_MOESIF_SYNC_PLATFORM_PRODUCTS` (case-insensitive; the defaults cover all four, API Platform included). Setting `PLG_MOESIF_SYNC_ACTIVATION_EVENTS` replaces the default list, so a deployment that sets it must add `apip.admin.landing-page-open` itself. Each row is sent with `existingOrganizationOnly`, with **no user and no
  metadata** (whoever opened a console is not necessarily the owner), and an activation never creates an organisation: entity-service
  answers `skipped` for an unknown company. **A product that already has its pairing** (its entry product, or one an earlier activation added) is not added again: entity-service only records `activated_on` on it (status `updated`), and only ever earlier, so a repeat or an older event changes nothing (`unchanged`) and an activation is done once; a new product adds a pairing in Registration (shown in New Registrations), up to a week after the
  console was opened, with the first event's time as its registration time. **The trial bounds it:** registering gives access to every product
  for `PLG_MOESIF_SYNC_ACTIVATION_TRIAL_DAYS` (30), then access is read-only and nothing can be activated. So the read looks back that many days,
  and each activation carries `activationTrialDays`; entity-service answers `expired` for an event later than the organisation's registration
  plus that (checked on the time it would store, after its clamps), so a read-only visit after the trial never activates anything. There is no cursor, so startup refuses a trial shorter than the
  schedule's longest gap plus `DRIVER_INTERVAL` (a missed run would lose activations; a week is far inside 30 days, so one missed run is covered).
  **Backfill.** The read looks back over the trial, so activations from before the task ran are missed unless one run reads further: set `PLG_MOESIF_SYNC_ACTIVATION_BACKFILL_FROM=YYYY-MM-DD` (the oldest PLG registration; the earliest event Moesif still keeps bounds it) and run `--run-now=plg_product_activation`, then unset it (a malformed date refuses to start; startup warns while it is set). The read still returns each organisation's earliest event, and entity-service still ignores one later than that organisation's own trial, so an organisation that activated in its trial is dated correctly however long ago; nothing is lost by repeating it. Raise `PLG_MOESIF_SYNC_ACTIVATION_MAX_ORGANISATIONS` for it: a product over the cap fails the run after sending what it read. The "done" line counts `activated` (a product added or its time recorded), `alreadyMarked`, `skippedNotRegistered` and `afterTheTrial`; an unmapped platform is warned about by name. A
  product with more organisations in the window than `PLG_MOESIF_SYNC_ACTIVATION_MAX_ORGANISATIONS` (5000), or more than 100 distinct platform names in it, fails the run after sending what it read (Moesif reports the cut-off groups, so a configured product is never silently skipped). A pairing an activation adds is validated like any other (the entity-service queue also reaches recently stored rows).
- **Visit and UTM metadata.** Each registration also carries the event's `utm_source` / `utm_medium` /
  `utm_campaign` (the landing URL of the visit that led to the signup), `initial_utm_*` (the first visit,
  kept across visits only with Targeting cookie consent), `referring_domain`, `initial_referring_domain`,
  `sign_in_method`, `preferred_language` and `region`, read from `metadata.<name>` (`PLG_MOESIF_SYNC_METADATA_PREFIX`,
  `-` for top-level fields) and sent as `metadata`; entity-service stores them per pairing.
- **Personal data.** Only time, action, user id, company id, the product fields and that marketing
  metadata (no names or emails) are requested from Moesif; names and emails are never read. `internal/moesif` never logs or returns a response body.
- **`internal/moesif`** is the shared Management API client (event search with `search_after` paging, sorted on `request.time` then `_id` so same-millisecond events are not skipped at a page edge).
  Later Moesif sub-crons (activity data) reuse it and `MOESIF_API_KEY`; keep their runs bounded, since
  sub-crons run one after another.

## Weekly PLG overview report

`internal/plgoverview.SendReport`, registered as **`plg_overview_report`**, mails the PLG Overview's charts for the
last week and a table of the corporate, eligible registrations in it. **Off unless `PLG_OVERVIEW_REPORT_ENABLED=true`**
(default false); its audience is only its own `SUB_CRON_RECIPIENTS` entry (`{"plg_overview_report": {"to": [...], "cc": [...]}}`),
unrelated to `ALERT_RECIPIENTS`, and with no `to` (or `ALERTS_ENABLED=false`) it sends nothing and succeeds. It needs the shared `OAUTH2_*`
client in entity-service's `M2M_CLIENT_IDS`, and entity-service with `POST /plg/analytics/eligible-corporate-registrations`
(deploy it first: against an older one the run fails with a 404 and alerts).

- **When.** Default `30 3 * * 1`: Monday 09:00 Colombo (03:30 UTC), after the activation task's 03:00 run so the week's
  activations are in. Cron is read in the container's time zone (`TZ=UTC`, as for every task), and the schedule is
  changed by `SUB_CRON_SCHEDULES` (`{"plg_overview_report": "<cron>"}`) without a code change.
- **Period.** The `PLG_OVERVIEW_REPORT_DAYS` (default 7) days before the run's date, up to now, so a Monday run covers the
  week since the last one with a few hours' overlap and never a gap. Both reads take the same `from`. The period's end is the run's claimed period (`schedule.PeriodFromContext`), not the clock, so a late retry still covers the days it was due for; both reads then also send `to` (the day after the period's date, which entity-service reads as that midnight) so nothing registered after the period's day is in it (the trend drops the extra day entity-service buckets for that `to`). The Registrations headline is the dashboard summary's total (the trend leaves out registrations with no region); a cancelled run stops before the next owner lookup.
- **Body: HTML with the charts as inline images, no file attached.** A one-line description of the report (its period), then two headline tiles (registrations and
  Corporate Registrations, the corporate and eligible ones; there is no activations total, the chart shows each product's own), then the Overview's cards drawn in Go as PNGs
  (`plgoverview/charts.go`, on the standard library and `golang.org/x/image`'s vector rasteriser, OpenType reader and the Go
  fonts it ships: pure Go, no cgo, no headless browser, and no dependency outside the Go project). Each is a rounded card on the
  chart surface, drawn at twice its shown size so it stays sharp on a dense screen and reads the same when a client darkens the
  page. The look follows the data-visualisation rules, except that the bars are big, by request: 30px bars (and trend columns that fill their
  slot) with only a 2px gap of surface between neighbours, so a ranking reads as one block, each with a rounded tip and a square base,
  a hairline grid, one colour for the trend line, one colour within a chart, and some charts with a colour of their own (regions orange, entry products aqua, UTM campaigns violet; the trend and activated products stay blue; no pink), a 2px gap (not an outline) between touching marks, ink for text and the data colour only on marks, the validated
  categorical palette (blue, orange, aqua, yellow, magenta, violet) and the status colours for the outcomes. The daily trend (a line: 2px, round joins, a faint wash under it, a dot on every day and that day's count on its dot) and the regions (a column per region with its count on top) are side by side, drawn the same height; the email-class and qualification donuts are side by side, drawn the same height, with the total in the ring and a legend (a donut keeps at most six parts, the rest one "Other", because a
  part-to-whole ring is for a handful); entry and activated products are ranked bars side by side (the activation chart's subtitle
  says it is created by tracking console access events); UTM campaigns are ranked bars, not a ring of eleven parts, beside the outcomes per
  campaign as stacked bars (drawn the same height so the two cards line up). A bar chart lists at most 12 bars (the Overview's ten busiest, "Other" and one more).
  They go as inline attachments (`notify.Attachment` `Inline` + `ContentID`, sent as `inline`/`contentId`, which the email service's
  `POST /send-email` takes; `notify.redirected` passes them through a debug or run-now redirect) and the HTML refers to each as
  `cid:plg-overview-<name>@report`, never a `data:` URI or SVG, which Gmail drops. Each image has alt text carrying its figures, for a
  client that blocks images, and a sender that cannot attach files sends the email without them. Cards in a row are separated by
  spacer cells, so each is exactly as wide as its neighbours, and a row stacks on a narrow screen. Then the Corporate Registrations table:
  organisation id, region, email, registered, entry product and UTM campaign (the owner's user id is used to look the email up but is not
  shown, and neither is the tier). Signed "Best regards, PLG CS Team". The body text is set in Inter (Google Fonts, as the other reports load their font) with Segoe UI, the system font and Arial as the fallback for a client that does not load web fonts; the charts are images, in the Go font. `notify.RenderPlgOverviewReport`, template
  `plg_overview_report.html` (listed in `logoTemplates()`). It is sent even when the table is empty: the charts are the report. The
  eight images are about 0.5 MB together.
- **The email is masked here.** entity-service stores no email: a row carries the owner's Cloud user id, and the task
  looks each one up in the Cloud Directory of the organisation's signup region (`CLOUD_API_*`, the registration
  validation's client, so US by default and EU with its own three settings) and shows only the domain,
  `***@example.com` (`MaskEmail`; anything that is not one plain address shows a dash). The address is never logged or
  put in the mail, and a lookup that fails leaves that row's email a dash and does not fail the run (a note says how many).
  Without `CLOUD_API_BASE_URL` the table goes without emails and says so.
- **Rows.** At most `PLG_OVERVIEW_REPORT_MAX_ROWS` (default 200), newest first, with "Showing the newest N of TOTAL"
  above it when the period holds more (entity-service caps a request at 1000).
- **Not idempotent** (a repeat sends again): `--run-now=plg_overview_report` takes `--recipients`/`--cc` like every report.

## PLG registration validation

**`plg_registration_validation`** (default `20 * * * *`) fills each product's registration playbook from
its Moesif activity. **Off unless `PLG_REGISTRATION_VALIDATION_ENABLED=true`**, and a dry run (derive and
log, write nothing) until `PLG_REGISTRATION_VALIDATION_DRY_RUN=false`. A registration
is the entry product (`WSO2_CLOUD`, `AGENT_PLATFORM`, `IAM`, `API_PLATFORM` or `INTEGRATION_PLATFORM`, all five by
default) and is checked against **every** platform, not only its own, so a Cloud signup, which has no platform of
its own, is validated by its work on any of them. `plgvalidation.Platforms` lists the Moesif `metadata.platform`
values read: `Agent Manager`, `Identity Platform`, `API Platform`, `Integration Platform`. Each product needs an
active registration playbook in entity-service, or it is skipped with a warning. Every
product's action is read from the event's `action_name` (`plgvalidation.ActionField`), the one property
populated in all of them: `amp.console.onboarding.wizard-step-viewed` (Agent Manager),
`identity-platform.organization.overview-view`, `apip.admin.landing-page-open`,
`integration-platform.console.navigation.page-view`.

- **Each run**: `POST /plg/registrations/validation-queue` lists the product's REGISTRATION pairings signed
  up within `WINDOW_HOURS` (12) plus `GRACE_HOURS` (24); Moesif is read for 50 companies per query
  (company id, time and `action_name` only); `internal/plgactivity` counts the user's actions in the first
  `WINDOW_HOURS` after signup; one `PUT /plg/pairings/{id}/registration-validation` per pairing writes the
  summary and values. entity-service attaches the playbook, never overwrites an engineer's value,
  closes and abandons the pairing when the outcome is EXCLUDED, and closes it and moves it to the
  PLG CS Eligible stage when the outcome is ELIGIBLE (`promote`; see "Promotion" below). This client's id must be in
  entity-service's `M2M_CLIENT_IDS`.
- **Rules**: the onboarding tasks are not derived, they are left to the engineer.
  An action is any platform action, deletions and page views included (the dotted names above count; an
  action starting `cloud-core.` is an account event and does not); `registered-gateway` and
  `rotated-gateway-token` are not (the platform emits them minutes after signup), nor are account events
  such as `Select Subscription Plan`. `ELIGIBLE_ACTIONS` (10) or more is ELIGIBLE and HIGH;
  `MODERATE_ACTIONS` (5) or more is MODERATE, fewer LOW, none NONE, all MONITOR. A CORPORATE email is
  ELIGIBLE; INTERNAL or DISPOSABLE is EXCLUDED.
- **Email classification**, when the pairing has none (an UNKNOWN answer is final: the AI service does not cache it, so asking again every run would repeat the model call; an engineer can set it): the owner's email is read from the
  Cloud Directory API (`CLOUD_API_*`), kept in memory only, and reduced to its domain and a role-mailbox
  flag (`admin@`, `test+1@`). Only the domain goes to the CSM AI service's
  `POST /ai/email-domains/classify`; a PERSONAL domain with a role mailbox becomes DISPOSABLE. A Directory
  or AI failure leaves it unset for the next run; the AI reply must be one of CORPORATE, PERSONAL,
  DISPOSABLE, INTERNAL, UNKNOWN (trimmed, upper-cased), anything else is an error and nothing is written.
  A 429 (`ErrThrottled`) stops all classification for the rest of the run: one warning, no retry, the rest
  count as `classifySkipped`. **A dry run does not classify** (no Directory read, no AI call, no cap spent). Off, with a warning at start, unless
  `CSM_AI_SERVICE_BASE_URL` and `CLOUD_API_BASE_URL` are both set. Never log the email or the domain. Each run's "done" line counts the Directory reads it made (`classifyAttempts`) and the pairings left unclassified by the cap (`classifySkipped`).
  **Capped per run**: `PLG_REGISTRATION_VALIDATION_CLASSIFY_MAX_PER_RUN` (default 200, at least 1) limits classification attempts (Directory read plus AI call) across all products in one run; once reached, the remaining pairings are still validated and written without a new classification, are retried next run, and one info line logs the count skipped.
- **Region picks the Cloud.** The queue item carries the organisation's signup region (`us`, `eu`; its
  earliest registration that has one), and the owner's email is read from that region's Directory:
  the `CLOUD_API_*` settings are the **US** Cloud and the default, for an organisation with no region
  or one that is neither us nor eu; the **EU** Cloud has its own `CLOUD_API_EU_BASE_URL`,
  `CLOUD_API_EU_TOKEN_URL` and `CLOUD_API_EU_CLIENT_SECRET` (the client id and scopes are shared). The three EU
  settings come together or not at all (a partial set refuses to start); with none, EU organisations are
  looked up on the US Cloud and a warning says so at start. The classification itself is region-free (only the domain goes to the AI service).
- **Promotion.** An ELIGIBLE outcome sends `promote`; entity-service writes the run's close task and moves the pairing from
  REGISTRATION to PLG_CS_ELIGIBLE with a history row, so it leaves the queue and is no longer re-assessed (a MONITOR one still is).
  Not while the owner's email is still to be classified (a failed or capped lookup, retried next run): an internal or disposable
  owner must still be excluded, and a promoted pairing is never looked at again. An UNKNOWN answer counts as classified (it is final). An
  engineer's own outcome or close, or a classification an engineer has set to an excluding one, keeps it where it is. A dry run logs `promote`
  and writes nothing. `choreolabs.com` counts as internal like `wso2.com` (the AI service's rule).
- **Queue order**: pairings never validated come first, then the least recently validated, so a
  queue over `QueueLimit` (1000) cannot starve the same pairings every run.
- **Stale exclusions**: entity-service abandons only when the classification the run will hold still
  excludes (an engineer may have changed it since the queue was read). Otherwise it writes nothing and
  answers `stale`; the job counts it and the next run decides again. A zero `WINDOW_HOURS` fails the run.
- **Overflow splits, never fails**: a batch of companies whose events exceed `MAX_PAGES` pages is split in
  half by company and each half read (recursively) down to one company. A single company that still
  overflows is logged as a warning with its company id only and its pairings are written from the partial
  read (oldest events first, so a lower bound for actions, events, first event and first session); the done
  line counts them as `partial`. `more` is reported only if a probe after the last allowed page finds
  another event, so exactly pages*size events is not an overflow. Raise `PLG_REGISTRATION_VALIDATION_MAX_PAGES`
  for a complete read.
- **Startup checks** (`validatePLGConfig`, `cmd/server/plg_config.go`): the process refuses to start when
  `WINDOW_HOURS`, `ELIGIBLE_ACTIONS`, `MODERATE_ACTIONS`, `CLASSIFY_MAX_PER_RUN`, `MAX_PAGES`, `PLG_MOESIF_SYNC_MAX_PAGES`
  or `PLG_MOESIF_SYNC_BATCH_SIZE` is set but not a whole number of at least 1, or `GRACE_HOURS` is not a whole
  number of at least 0 (unset keeps the default; no silent fallback), when `MODERATE_ACTIONS` exceeds `ELIGIBLE_ACTIONS`, or when `PRODUCTS` is empty after
  trimming or names an unknown product. Each task's settings are checked only when that task is on.
- **Failures**: Moesif or the queue failing fails the run. A failed write is logged and the others go
  on; the run then fails naming at most 10 pairing ids. A product without an active registration
  playbook is skipped with a warning.

## WSO2 Cloud monthly active users

**`wso2_cloud_mau`** (default `0 2 * * *`, `internal/cloudmau`) counts each WSO2 Cloud org's monthly active users
for the CSM portal's org page: the different Moesif user ids with at least one console action (an event with a
`company_id`, a `user_id` and an `action_name`) in the calendar month (UTC), leaving out the platform's automatic
actions (`WSO2_CLOUD_MAU_EXCLUDED_ACTIONS`, default `registered-gateway,rotated-gateway-token`, as
`internal/plgactivity`). MAU means the org's console users, not end users of their apps. **Off unless
`WSO2_CLOUD_MAU_ENABLED=true`**, and a dry run (count and log totals, store nothing) until
`WSO2_CLOUD_MAU_DRY_RUN=false`.

- **Counts only.** One Moesif aggregation per month (`moesif.Client.AggregateEvents`, `size: 0`): a `filter`
  aggregation (Elasticsearch ignores `post_filter` for aggregations) over `terms` on `company_id.raw` with a
  `cardinality` of `user_id.raw` (`precision_threshold` 40000, near exact below it). No event and no user id comes
  back; logs carry totals only, not org ids.
- **Each run** counts the previous month (late events) and the current month so far, and posts them to
  entity-service's `POST /wso2-cloud/monthly-active-users` in batches of 500 (one empty batch for a month with no
  activity, so the month reads 0 rather than unknown). A month's last batch carries `final: true`, and
  entity-service reads a month only once one has arrived, so a run that fails part way leaves a new month unknown
  rather than 0. Both months are always tried: one failing does not stop the other, and the run's error joins
  both. There is no retry inside a run: a failed run is retried on the engine's next tick (`RetryBackoff`). Org ids are lower-cased; a key that is not an org id is
  skipped and counted in the log. Two keys that differ only in case keep the larger count, which may undercount
  (Moesif returns counts, not users); the log's `caseVariantOrgIds` says how often that happened.
- **Too many orgs.** If Moesif reports orgs left out (`sum_other_doc_count`), the run fails before storing that
  month: raise `WSO2_CLOUD_MAU_PARTITIONS` (the terms `include` partitions) or `WSO2_CLOUD_MAU_MAX_ORGS`.
- **Its own Moesif timeout.** A month's aggregation is far heavier than a PLG page, so the task uses a Moesif client of
  its own with `WSO2_CLOUD_MAU_MOESIF_TIMEOUT` (default `2m`), not `MOESIF_TIMEOUT`. A refused or failed aggregation
  names the status and Elasticsearch's `error.type` (only that name; the body is never logged), so an unsupported
  query can be told from an outage.
- **Excluded actions are matched literally**: `\`, `*` and `?` are escaped before they go into the `wildcard` pattern
  that matches the end of a dotted name.
- **Not yet checked against real Moesif** (needs the Dev key): that it accepts these aggregations and field names.
