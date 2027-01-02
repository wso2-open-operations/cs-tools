# Environment variables, logo and company name

Read when adding or changing an environment variable, or the logo and company name used in emails.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

## Logo and company name

Every email this component sends — `internal/notify`'s eight report/alert templates and
`internal/acp/notify`'s five ACP closure templates alike — carries a configurable logo and company
name, mirroring `integrations/csm-notification-service`'s own equivalent config.
`EMAIL_LOGO_DARK_URL`/`EMAIL_TEMPLATE_COMPANY_NAME` are the same env var names that service uses,
reusable verbatim across a deployment; `EMAIL_LOGO_LIGHT_URL` is this component's own name for its
equivalent of that service's `EMAIL_LOGO_WHITE_URL`. Unset keeps every built-in default: the company name `Choreo Labs`,
a light logo for `internal/notify` and a navy logo for `internal/acp/notify`.

- **`EMAIL_LOGO_LIGHT_URL`** overrides `internal/notify.SetLogoURL` — all eight of that package's
  templates share one dark navy header, so they all need the same light-colored logo.
  **`EMAIL_LOGO_DARK_URL`** overrides `internal/acp/notify.SetLogoURL` — all five of that package's
  templates share one light background, so they need a dark-colored logo instead. The two are
  deliberately separate env vars, not one shared value, since the two packages' templates need
  opposite logo colors.
- **`EMAIL_TEMPLATE_COMPANY_NAME`** overrides both packages' `SetCompanyName` with the same value —
  it is the same real-world company name regardless of which package sends the email. Replaces the
  default name "Choreo Labs" in: the copyright line and the "Choreo Labs Case Id"/"Choreo Labs Case
  ID"/"Choreo Labs ID"/"Choreo Labs Product" report column headers (`internal/notify`); the footer disclaimer ("sent by Choreo Labs's
  support system") and logo alt text, across all five ACP templates (`internal/acp/notify`); and
  the plain-text ACP suspension/invoice notice bodies' own "Choreo Labs Team" signoffs and "Choreo Labs
  subscription"/"Choreo Labs Account Manager"/"Choreo Labs services" body copy (`internal/acp/sweep`'s
  `sweep.go`/`invoice.go`, which call `notify.CompanyName()` — note this is `internal/acp/notify`'s
  `CompanyName`, not `internal/notify`'s own same-named function; the two packages are independent
  and only share the config value, never package state).
- **Deliberately NOT routed through this config**: `internal/notify.humanizeState`'s own "wso2" ->
  "WSO2" case-state mapping (e.g. "Waiting On WSO2") stays hardcoded — see that function's own doc
  comment for why (an internal-only report audience, no branding reason to vary it).
  `time_card_report.html` (the one genuinely customer-facing email in this component) and the rota
  reminder emails carry no logo or company name at all, by design — see "Monthly time card report"
  and "Rota reminders" above.
- **Gmail dark mode.** Gmail ignores `prefers-color-scheme` and recolours emails itself, which turned the navy
  header and its white title grey. Each template's header band and title cell therefore carry the navy as
  `background-image: linear-gradient(...)` as well as `background-color`, the white title and the worklogs
  figures sit in a span with the white gradient clipped to the text (`-webkit-background-clip: text`, transparent
  fill), and a `.headerBand` rule pins the band in the dark-mode block. The span is wrapped in `[if !mso]`
  comments because Outlook desktop ignores the clip and would show an invisible title; there the cell's own white
  applies. Reuse this for any new white-on-navy text.
- A template baked with `bakeLogo` must also be listed in `logoTemplates()` (internal/notify), or neither
  override reaches it; `TestLogoTemplates_ListsEveryBakedTemplate` fails when one is missing.
- Wired once, unconditionally, in `cmd/server/main.go`, right after `loadDotEnv`/the logger setup —
  before anything else in `main` constructs an email client or renders a template.

## Environment variables

| Variable | Required | Description |
|---|---|---|
| `OAUTH2_CLIENT_ID` / `OAUTH2_CLIENT_SECRET` / `OAUTH2_TOKEN_URL` | Yes | Shared OAuth2 client credentials — used by the entity-service client and the email client below, and by any future service client this component grows. Mirrors `integrations/csm-notification-service`'s own `OAUTH2_*` convention: the real deployments these point at authenticate every caller through the same shared gateway app, scoped per-client via each client's own `*_SCOPES` var, not a separate app per consumer |
| `CUSTOMER_ENTITY_SERVICE_BASE_URL` | Yes | entity-service base URL |
| `CUSTOMER_ENTITY_SERVICE_SCOPES` | No | Comma-separated OAuth2 scopes for the entity-service client, using the shared credentials above |
| `EMAIL_BASE_URL` | No, but required if `ALERTS_ENABLED` is true and `ALERT_RECIPIENTS` or any task's `SUB_CRON_RECIPIENTS` "to" is non-empty (checked at startup) | Internal email notification service base URL (`POST /send-email`) — same service `integrations/csm-notification-service` uses. Authenticates with the same shared `OAUTH2_*` credentials, not its own |
| `EMAIL_SCOPES` | No | Comma-separated OAuth2 scopes for the email client, using the shared credentials above |
| `EMAIL_FROM_ADDRESS` | No | Fixed "From" address for every email this component sends |
| `ALERTS_ENABLED` | No (default `true`) | Global kill switch for every email this component sends — failure alerts and report-style tasks' own success emails alike — see "Alerting" above |
| `ALERT_RECIPIENTS` | No | Comma-separated email addresses alerted on every failed sub-cron attempt, for every task — see "Alerting" above |
| `TRYOUT_TASK` | No | Runs the named task's handler once, now, outside the schedule and the ledger, then exits (`runTryout` in `cmd/server/main.go`). Refuses unless that task has a `debug` list in `SUB_CRON_RECIPIENTS` |
| `DRIVER_INTERVAL` | No (default `1h`) | This component's own expected invocation cadence — must match the cron trigger configured on the Choreo Scheduled Task component itself |
| `SUB_CRON_SCHEDULES` | No | JSON object `{"<task.Name>": "<cron expression>"}` overriding any registered task's schedule by name — see "Adding a sub-cron" above. A task not mentioned keeps its own hardcoded default |
| `SUB_CRON_RECIPIENTS` | No | JSON object `{"<task.Name>": {"to": [...], "cc": [...], "debug": [...]}}` giving a registered task its own extra failure-alert audience, on top of `ALERT_RECIPIENTS` — or, for a report-style task, its report's actual recipients (see "Alerting" above for which tasks work which way). `debug` on a report task is debug mail mode for that report alone (`notify.ForReport`): it goes to that list only, `[Test copy]`-prefixed, with the intended To/Cc named in the body; startup warns naming every such task. A task not mentioned gets no per-task recipients |
| `ROTA_REMINDER_REDIRECT_TO` | No | Comma-separated test inbox(es) that receive every rota reminder instead of the people on the shift |
| `ROTA_REMINDER_SCHEDULE_URL` | No | Link to the CSM portal's Team Schedule page, shown in every reminder |
| `ROTA_REMINDER_COPY_TASK_RECIPIENTS` | No (default `false`) | Also copies each task's `SUB_CRON_RECIPIENTS` on every reminder |
| `ROTA_REMINDER_INVITES_ENABLED` | No (default `true`) | Attaches each window's calendar invitation; off when `EMAIL_FROM_ADDRESS` is unset or holds no address (`Name <address>` is fine) |
| `ROTA_REMINDER_WEEKEND_REQUIRED` | No (default `CRE_WEEKEND=3,CRE_WEEKEND_NIGHT=1`) | `CODE=N` pairs: how many people each weekend shift needs on each day before the weekend is announced |
| `ROTA_REMINDER_WEEKDAY_REQUIRED` | No (default `CRE_EVENING=7`) | `CODE=N` pairs: how many people each weekday shift needs; `rota_weekday_mark_check` tells the rota admins the evening before when one is short |
| `ROTA_REMINDER_FAMILY` / `ROTA_REMINDER_WEEKDAY_SHIFTS` / `ROTA_REMINDER_WEEKEND_SHIFTS` | No (defaults `CRE` and the codes in "Rota reminders") | Which rota, and which shifts each task announces as `CODE=Name` pairs (the name the email shows) |
| `ROTA_REMINDER_WINDOWS` | No (default `CRE_WEEKEND_NIGHT=08:00-18:00 America/Los_Angeles,CRE_WEEKEND_NIGHT_OC=08:00-18:00 America/Los_Angeles`) | A rotation's hours on its own clock, used in the emails and invitations instead of the Team Schedule's (`CODE=HH:MM-HH:MM Zone`, comma-separated). The Americas Weekend and the Americas On-call that covers it are 08:00-18:00 Pacific time, so it moves an hour in UTC and IST when US daylight saving changes; the weekend summary says so when a change is within five weeks. A malformed value stops startup |
| `ROTA_REMINDER_TIME_ZONE` | No (default `Asia/Colombo`) | The calendar "tomorrow" and "the coming weekend" are counted in |
| `ACP_ENABLED` / `ACP_DRY_RUN` / `ACP_EMAIL_SEND_ENABLED` / `ACP_ALLOW_NON_WSO2_RECIPIENTS` | No (defaults `false` / `true` / `false` / `false`) | The `acp_closure` sub-cron and its safety switches — see "ACP closure" above |
| `ACP_SCREENING` / `ACP_SCREENING_FULL_SWEEP_WEEKDAY` | No (defaults `on` / `Mon`) | Hybrid evaluation of `acp_closure` (on unless `off`) and the weekday it evaluates every project live; anything malformed refuses to start — see "ACP closure" above |
| `ACP_SALES_ENTITY_READS` | No (default `on`) | `off` makes `acp_closure` read nothing from sales-entity-service and decide only from CSM's copy (no live confirmation; screening, full sweep and repair off); anything but `on`/`off` refuses to start. `ACP_SALES_ENTITY_*` are then needed only for a real run (the suspension write) — see "ACP closure" above |
| `ACP_REPAIR` / `ACP_REPAIR_MAX_EVENTS` | No (defaults `on` / `200`) | Repair of CSM's copy by synthetic Salesforce events during a live pass; `off` or `0` posts nothing; malformed refuses to start — see "ACP closure" above |
| `ACP_DAILY_LIMIT` | No (default `0` = no cap) | Most projects one `acp_closure` run acts on, most overdue first; malformed or negative refuses to start — see "ACP closure" above |
| `ACP_STANDING_CC_RECIPIENTS` / `ACP_TEST_PROJECT_ID` / `ACP_EXCLUDED_PROJECT_IDS` | No | Distribution lists on every notice; one CSM project to scope a run to; CSM project ids to skip |
| `ACP_SUSPENSION_CUSTOMER_EMAIL_MAX_OVERDUE_DAYS` | No (default `30`) | A project more than this many calendar days past its end date is suspended without the customer notice (internal notice only); `0` is no limit; malformed or negative refuses to start — see "Overdue warning" above |
| `ACP_OVERDUE_GRACE_DAYS` | No (default `7`) | Calendar days between the internal overdue warning (a project found past its end date with no 7-day notice) and its suspension; `0` suspends in the next run; malformed or negative refuses to start — see "Overdue warning" above |
| `ACP_EXCLUDED_PROJECT_TYPES` | No (unset = `evaluation_subscription,cloud_support,cloud_evaluation_support,internal`) | Project (subscription) types a run skips; set but empty excludes none; an unknown value refuses to start — see "Selection filter" above |
| `ACP_SALES_ENTITY_BASE_URL` / `_TOKEN_URL` / `_CLIENT_ID` / `_CLIENT_SECRET` / `_SCOPES` | When `ACP_ENABLED=true` (scopes optional, space-separated) | sales-entity-service (Salesforce) and its own client credentials |
| `ACP_EXCLUDED_PROJECTS_REPORT_ENABLED` | No (default `false`) | Registers `acp_excluded_projects_report`, see "Weekly excluded-projects report" |
| `ACP_EXCLUDED_PROJECTS_REPORT_PORTAL_BASE_URL` | No | The CSM portal's base URL (https), for the project links in the excluded-projects report (`<base>/customers/projects/<id>`). Unset uses `CSM_PORTAL_WEB_BASE_URL`; with neither set, plain text |
| `ACP_REOPEN_CHECK_ENABLED` | No (default `false`) | Registers `acp_reopen_check`, entity-service's daily ACP reopen check — see "ACP reopen check" above |
| `PRODUCT_DISCUSSION_WEBHOOK_REDELIVERY_ENABLED` | No (default `false`) | Registers `product_discussion_webhook_redelivery` (see "Product discussion webhook redelivery") |
| `PRODUCT_DISCUSSION_RECONCILE_ENABLED` | No (default `false`) | Registers `product_discussion_reconcile` when `true`, entity-service's hourly reconciliation of linked product discussions with GitHub; needs entity-service with `GIT_INTERNALS_ENABLED=true` — see "Product discussion reconcile" above |
| `PRODUCT_DISCUSSION_SLA_SNAPSHOT_ENABLED` | No (default `false`) | Registers `product_discussion_sla_snapshot` when `true`, the daily SLA snapshot of open product discussions (`POST /product-work-items/sla-snapshots`); needs entity-service with `GIT_INTERNALS_ENABLED=true` — see "Product discussion SLA snapshot" above |
| `PRODUCT_DISCUSSION_REPORTS_ENABLED` | No (default `false`) | Registers `product_discussion_weekly_report` and `product_discussion_monthly_report`; needs entity-service with `GIT_INTERNALS_ENABLED=true` — see "Product discussion reports" |
| `PRODUCT_DISCUSSION_REPORT_LINK_BASE_URL` | No | https base of the portal; links the dashboard and cases in those reports, plain text when unset |
| `PRODUCT_DISCUSSION_REPORT_LEAD_DOMAINS` | No (default `@wso2.com`) | Domains a product lead may be mailed at; others are skipped — see "Product discussion reports" |
| `DEPRECATED_USAGE_REPORT_PORTAL_BASE_URL` | No | The CSM portal's base URL (https), for the account and project links in the deprecated product usage report (`<base>/customers/accounts/<id>`, `<base>/customers/projects/<id>`). Unset renders plain text |
| `ATTACHMENT_RETENTION_ENABLED` / `ATTACHMENT_RETENTION_DAYS` / `ATTACHMENT_RETENTION_DRY_RUN` / `ATTACHMENT_RETENTION_BATCH_SIZE` | No (defaults `false` / `90` / `true` / `100`) | Registers and tunes the `attachment_retention_expire` sub-cron — see "Housekeeping" above |
| `DEPRECATED_USAGE_REPORT_PORTAL_BASE_URL` | No | The CSM portal's base URL (https), for the account and project links in the deprecated product usage report (`<base>/customers/accounts/<id>`, `<base>/customers/projects/<id>`). Unset uses `CSM_PORTAL_WEB_BASE_URL`; with neither set, plain text |
| `DEPRECATED_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS` | No | Comma-separated email domains (e.g. `wso2.com`); the deprecated product usage report adds an account's manager or technical owner to To only when the address is in one of them. Unset applies no domain check; malformed addresses are always left out |
| `HOUSEKEEPING_RETENTION_DAYS` | No (default `30`) | Plain integer number of days of resolved history the `housekeeping_cleanup` sub-cron keeps — see "Housekeeping" above |
| `AUDIT_LOG_MAINTENANCE_ENABLED` | No (default `false`) | Registers the `audit_log_maintenance` sub-cron — see "Audit log maintenance" above |
| `INCIDENT_AUTOCLOSE_ENABLED` / `INCIDENT_AUTOCLOSE_DAYS` / `INCIDENT_AUTOCLOSE_DRY_RUN` / `INCIDENT_AUTOCLOSE_DAILY_LIMIT` / `INCIDENT_AUTOCLOSE_SCHEDULED` | No (defaults `false` / `14` / `false` / `0` / `true`) | Registers and tunes the `incident_autoclose` sub-cron — see "Incident auto-close" above |
| `USAGE_ROLLUP_ENABLED` | No (default `false`) | Registers the `usage_rollup_daily` and `usage_rollup_monthly` sub-crons — see "Usage rollups" above |
| `USAGE_ROLLUP_DAILY_LOOKBACK_DAYS` | No (default `2`) | Plain integer number of days before today the daily rollup rebuilds each run |
| `PLG_MOESIF_SYNC_ENABLED` / `MOESIF_API_KEY` / `MOESIF_BASE_URL` / `MOESIF_TIMEOUT` / `PLG_MOESIF_SYNC_*` | No (default `false`; the key is required, and a secret, once enabled) | Registers and tunes `plg_moesif_sync` — see "PLG signups from Moesif" above |
| `PLG_REGISTRATION_VALIDATION_ENABLED` / `_DRY_RUN` / `_PRODUCTS` / `_WINDOW_HOURS` / `_GRACE_HOURS` / `_ELIGIBLE_ACTIONS` / `_MODERATE_ACTIONS` / `_MAX_PAGES` / `_CLASSIFY_MAX_PER_RUN` | No (defaults `false` / `true` / `WSO2_CLOUD,AGENT_PLATFORM,IAM,API_PLATFORM,INTEGRATION_PLATFORM` / `12` / `24` / `10` / `5` / `100` / `200`) | Registers and tunes `plg_registration_validation` — see "PLG registration validation" above |
| `WSO2_CLOUD_MAU_ENABLED` / `_DRY_RUN` / `_EXCLUDED_ACTIONS` / `_MAX_ORGS` / `_PARTITIONS` / `_MOESIF_TIMEOUT` | No (defaults `false` / `true` / `registered-gateway,rotated-gateway-token` / `10000` / `1` / `2m`) | Registers and tunes `wso2_cloud_mau` — see "WSO2 Cloud monthly active users" above |
| `CSM_AI_SERVICE_BASE_URL` / `CSM_AI_SERVICE_SCOPES` | No | The CSM AI service, called with the shared `OAUTH2_*` credentials, for the registration validation's email classification |
| `CLOUD_API_BASE_URL` / `_TOKEN_URL` / `_CLIENT_ID` / `_CLIENT_SECRET` / `_SCOPES` / `_USER_EMAIL_PATH` | With `CLOUD_API_BASE_URL` (path default `/users/{userId}/email`) | The US (default) Cloud Directory API (the CSM portal's Directory client) for the owner's email. The secret is a Choreo secret: never commit it |
| `CLOUD_API_EU_BASE_URL` / `_EU_TOKEN_URL` / `_EU_CLIENT_SECRET` | No; all three or none | The EU Cloud Directory API, used for an organisation whose signup region is `eu` (client id, scopes and path are the shared ones above). Without them EU organisations are looked up on the US Cloud. The secret is a Choreo secret |
| `PLG_OVERVIEW_REPORT_ENABLED` / `_DAYS` / `_MAX_ROWS` | No (default `false` / `7` / `200`) | Registers and tunes `plg_overview_report` (its audience is its `SUB_CRON_RECIPIENTS` entry; the owners' emails need `CLOUD_API_*`) — see "Weekly PLG overview report" above |
| `MIGRATION_CASE_REPORT_OLDER_THAN_DAYS` | No (default `180`) | Plain integer number of days a migration must have been open before the `migration_case_report` sub-cron lists it — see "Per-task report emails" below |
| `TIME_CARD_REPORT_PROJECT_KEYS` | No (default empty) | Comma-separated project keys the `time_card_report` sub-cron mails each month (spaces trimmed, empties and duplicates dropped). Empty or unset: the task is registered but does nothing, with a log line, so a deployment sends nothing until it names its projects. Needs `EMAIL_BASE_URL` when set (checked at startup) — see "Monthly time card report" below |
| `MIGRATION_CASE_REPORT_LINK_BASE_URL` | No | The support portal's case page prefix (https), for the links in the migration case scan (`<prefix>/<case UUID>`). Unset renders plain text |
| `EOL_USAGE_REPORT_PORTAL_BASE_URL` | No | The CSM portal's base URL (https), for the account and project links in the EOL product usage report (`<base>/customers/accounts/<id>`, `<base>/customers/projects/<id>`). Unset renders plain text |
| `EOL_USAGE_REPORT_PORTAL_BASE_URL` | No | The CSM portal's base URL (https), for the account and project links in the EOL product usage report and the account manager emails (`<base>/customers/accounts/<id>`, `<base>/customers/projects/<id>`). Unset uses `CSM_PORTAL_WEB_BASE_URL`; with neither set, plain text |
| `EOL_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS` | No | Comma-separated email domains (e.g. `wso2.com`); the EOL product usage report adds an account's manager or technical owner to To only when the address is in one of them. The account manager emails fall back to it when `ACCOUNT_MANAGER_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS` is unset. Unset applies no domain check; malformed addresses are always left out |
| `ACCOUNT_MANAGER_USAGE_REPORT_NO_AM_RECIPIENTS` | To run `account_manager_product_usage_report` | Comma-separated addresses that get the monthly email listing the customer accounts with no usable account manager (and the partial-failure notice); nobody else is on it. Unset, the task does nothing — see "Monthly account manager product usage emails" |
| `ACCOUNT_MANAGER_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS` | When the task is on (or `EOL_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS`) | Comma-separated email domains; an account manager outside them is never mailed and their accounts go in the no-AM email. Unset uses `EOL_USAGE_REPORT_ALLOWED_RECIPIENT_DOMAINS`; with neither, startup refuses (fail closed) |

No app-level execution timeout is configured here — Choreo's own Scheduled Task execution-time
limit already bounds how long one invocation can run. `cmd/server/main.go` instead cancels its
context via `signal.NotifyContext` on `SIGTERM`, so however that signal arrives (Choreo's own
timeout firing, a redeploy, a manual stop), in-flight HTTP calls to entity-service abort promptly
instead of being cut off mid-request with no chance to react.

`.env` is auto-loaded from the working directory at startup if present (silently ignored if
absent), matching `integrations/csm-notification-service`'s own convention.

## Logo sizing (a paragraph that sat at the end of the original "Commands" section)

**Logo size is set by height, not width.** Every logo `<img>` in `internal/notify/templates` has a `height` attribute and `style="height:30px; width:auto"` (30 is the old 120px width divided by the built-in logo's 1277 x 317 ratio), so a configured logo shows at the same height the built-in one has and keeps its own proportions. The built-in logo looks as before. `TestEveryLogoIsSizedByHeight` enforces it for a new template.
