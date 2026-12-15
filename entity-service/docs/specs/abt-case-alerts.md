# ABT case alerts

Issue: wso2-open-operations/cs-tools#3724 · Status: In progress · Last updated: 2026-12-11

## Problem
CRE teams want each ABT's case alerts in that ABT's own Google Chat space. The platform posts case alerts only to
Incident Monitor and a team's single space, with no per-ABT choice of alerts, severities or SLA checkpoints.

## Users and stories
- As a CRE lead, I want to choose which of my ABT's case alerts go to which Google Chat space, so that each space gets
  only the alerts it acts on.
  - Given a space saved for Draco with new cases at S0-S2, when a new S1 Draco case is created, then the space gets a
    "New Case" card; when an S4 Draco case is created, it gets none.
- As a CRE lead, I want an SLA checkpoint of my own (for example 90%), so that the team acts before a breach.
  - Given a space with a 90% response checkpoint, when a clock reaches 90%, then the space gets one card for it, best
    effort: the check runs once per run with a lookup cap, so a card can arrive late or not at all.
- As an ABT engineer, I want my ABT's new, WoW, escalated and at-risk cases in my team's space, so that I see them
  without watching the portal.
  - Given a space saved for Draco with the escalation alert on, when a Draco case is escalated, then the space gets a
    card for it; when a Vega case is escalated, it gets none.

## Behavior
- **API** (entity-service, [openapi.yaml](../../openapi.yaml)). All New; no existing endpoint holds per-ABT Chat spaces.
  Case Alerts' settings are per ladder and room, not per ABT with alert filters.

  | Method and path | Caller and scope |
  |---|---|
  | `GET /team-schedule/abt-alerts/rules` | CSM Portal user; empty list with `canView: false` for non-managers |
  | `POST /team-schedule/abt-alerts/rules` | Space managers (below) |
  | `PATCH /team-schedule/abt-alerts/rules/{ruleId}` | Space managers |
  | `DELETE /team-schedule/abt-alerts/rules/{ruleId}` | Space managers |
  | `POST /team-schedule/abt-alerts/rules/{ruleId}/test` | Space managers; one test per space, and per webhook URL, every two minutes |
  | `GET /team-schedule/abt-alerts/runtime` | csm-notification-service only, named in `CASE_ALERTS_RUNTIME_CLIENT_IDS` |

  CSM Portal backend proxies the first five ([openapi.yaml](../../../apps/csm-portal/backend/openapi.yaml)); reads need
  view permission and changes write permission. Space managers: CRE alert-settings managers (admins, CRE rota admins,
  CRE and CS heads), the America lead (that role on the Americas team only) and the Americas team's Team leads manage
  every space; a CRE ABT's Team lead manages only the spaces of the ABTs they lead (not every-ABT or No ABT spaces,
  and no move to another scope), and sees the others read-only.

  A space's scope is one ABT (`teamKey`), every ABT (`teamKey` "") or no ABT (`noAbt` true, for cases whose account
  has no ABT; every-ABT spaces do not get them). `noAbt` true with a non-empty `teamKey` is a 400, as is `noAbt` false
  alone on PATCH. A PATCH may send `expectedUpdatedOn` (the space's `updatedOn` as the editor opened it); if the
  space was saved since, it is a 409 and nothing is written. DELETE takes no `expectedUpdatedOn`. Spaces and the
  runtime read carry `noAbt`; a no-ABT space's runtime `teams` is empty, and its test card names it "No ABT assigned".

  **Changed (additive):** `case.status_changed` gains `team`, `severity`, `caseType`, `product` and `projectName`;
  `case.severity_changed` gains `projectName` and `caseType`; `case.escalated` gains `team`, `projectName`,
  `wso2CaseId`, `productName` and `caseType`. Those three and `case.created` gain `abtTeam` (the case's CRE team, from
  Postgres when ServiceNow's case view omits it; `team` is unchanged) and `noAbt` (true only when the account is known
  to have no ABT: no CRE team, or a CRE team that is not a CRE ABT, team type other than `cre-abt`; a failed lookup is
  unknown, so no space gets the case). csm-notification-service is the only strict
  consumer (activity-stream services decode leniently), so the fields are sent only with
  `CASE_EVENTS_ABT_FIELDS_ENABLED=true`. **Changed (additive):** `GET /sla-status/clock-state` returns `abtTeam` and
  `noAbt` too, for SLA cards; it is also the custom SLA checkpoint check.
- **UI:** Team Schedule → Alert Settings → CRE, an "ABT case alerts" section: the spaces with their alerts, webhook
  hint and last test; a dialog for the ABT (or all ABTs, or "No ABT assigned" for cases whose account has no ABT), a
  switch per alert with S0-S4 filters on Cases alerts only (security reports and escalations go out at every
  severity), 1-3 SLA checkpoints (multiples of 5 from 10 to 100) and the webhook URL. Changes are saved with the
  tab's Submit; Send test is immediate.
  ABT and Americas Team leads, who have no CRE Settings view, get the section on the CRE tab with its own Submit.
- **Data:** migration `0390_abt_alert_rules.sql` adds `abt_alert_rule` (one ABT, or every ABT when `team_key` is
  NULL and `no_abt` false), `abt_alert_rule_option` (one row per alert, with severities and SLA levels) and
  `abt_alert_rule_webhook` (the URL, excluded from the audit log). `0391_abt_alert_rule_custom_sla_levels.sql` widens
  the SLA level constraint. `0392_abt_alert_rule_webhook_audit_settings.sql` records `webhook_url` as an excluded
  column, so turning the table's audit on later still leaves the URL out.
  `0393_abt_alert_rule_no_abt.sql` adds `no_abt` (a space for cases with no ABT; a CHECK keeps it teamless; audited
  with the rest of the space). `0394_abt_alert_rule_webhook_audit_guard.sql` adds a trigger on `audit_config` that
  keeps `webhook_url` excluded whatever an approved audit request sends (refusing a turn-on without it), and fixes a
  row an admin already turned on. The audit admin screen refuses such a request when it is filed (400), and at
  approval (409, with the guard's refusal mapped to the same plain message). `0395_abt_alert_test_cooldown.sql` adds
  `abt_alert_test_cooldown`, the test card's two-minute wait per webhook URL, keyed by the URL's SHA-256, never the
  URL (not audited: it holds no setting). All are safe to re-run: each audit step
  runs only while its table's audit settings are as the migration left them, so a re-run keeps auditing an admin
  turned on.
  Roll back by setting `ABT_CASE_ALERTS_ENABLED=false` on csm-notification-service and restarting it; spaces stay
  saved. Do not remove its client id from `CASE_ALERTS_RUNTIME_CLIENT_IDS` to roll back: the same list limits the
  existing Case Alerts settings read, so that would cut its paging and room settings too. Dropping the tables is a
  last resort: it loses every space and webhook, and re-applying needs the 0390–0395 rows removed from
  `csm_migration_applied_migration`.
- **Integrations:** csm-notification-service reloads the runtime list on its own loop, every
  `TEAM_CHAT_SPACES_REFRESH_INTERVAL` (5 minutes), and posts cards to Google Chat incoming webhooks. SLA checkpoint
  cards (50/75/100 and custom) also need `SLA_EMAIL_SENDING_ENABLED` left on and Redis: without either, the SLA
  engine and the checkpoint checker post nothing. Redis keys `sla:abt-level-claimed:*` and `sla:abt-level-notes` hold
  the custom checkpoint claims and schedule.

## Non-functional notes
- **Access:** as in the API table; every route checks the caller. The management API never returns the webhook URL
  (a hint instead), and it is never logged or audited; only the restricted runtime read returns it, to the client
  named in `CASE_ALERTS_RUNTIME_CLIENT_IDS`. A space whose team is no longer a CRE ABT stays listed for a manager to
  fix but is left out of the runtime read, which comes from one read-only snapshot.
- **Failure:** ABT cards are posted in the background after the event's email and other chat alerts, so a slow or
  unreachable space never delays the Kafka record or the events behind it. A card that fails is logged and dropped; so
  is one queued behind 256 waiting events or while the service stops. A
  space that rejects a card (403/404) is not retried. A test card is sent only while the space still has the URL it
  read (otherwise 409, nothing sent, no two-minute wait); its result is saved only while that URL is still saved and no
  later test was sent (otherwise 409 and no result, and the wait applies). The wait is per webhook URL too, so
  several spaces saved with one URL, or a space removed and added again, cannot send that Chat space more test
  cards (429). A new or changed team is checked against
  the CRE ABTs in the write's own transaction, holding the team row, so a sync reclassifying it meanwhile gives 400.
- **Limits:** up to 8 alerts, 5 severities and 3 SLA checkpoints per space; a card's spaces post together (8 at a
  time, 15 s overall); the checkpoint check makes at most `ABT_SLA_CUSTOM_LEVELS_MAX_LOOKUPS` (300) lookups per run.
- **Switches:** entity-service `CASE_EVENTS_ABT_FIELDS_ENABLED` (off by default) gates the fields WoW, severity-change
  and escalation cards route on (their team, case type, …) and `abtTeam`/`noAbt` on all four events, `case.created`
  included. Off, new-case cards still route on `case.created`'s existing `team` (no no-ABT spaces, no Postgres
  fallback), and SLA cards are unaffected: they use `GET /sla-status/clock-state`, which is not gated. The ABT lookup
  runs only for an event that is sent, with its own 2 s timeout outside the event's publish timeout; on timeout the
  ABT is unknown. csm-notification-service `ABT_CASE_ALERTS_ENABLED` and `ABT_SLA_CUSTOM_LEVELS_ENABLED` (on, idle
  with no space saved).
- **Rollback of csm-notification-service:** set `CASE_EVENTS_ABT_FIELDS_ENABLED=false`, restart entity-service, let
  the new csm-notification-service drain the main topic and DLQ (queued events keep the new fields, which an older
  build rejects), then roll it back.

## Decisions
| Decision | Why | Alternatives rejected |
|---|---|---|
| Custom SLA checkpoints come from a separate checker using entity-service's live percentage | Leaves the shared SLA engine, and every case's 50/75/100 alerts, unchanged | Adding levels to the engine's wake index |
| Failed ABT cards are logged and dropped | An ABT space must never hold up other notifications | Retrying with the Kafka record |
| An ABT's Team lead manages only their ABT's spaces; CRE managers, the America lead and the Americas Team leads manage every space | A lead of one ABT must not repoint another ABT's space (its case titles and projects) to a Chat space they control; the America lead and the Americas Team leads still set up the every-ABT spaces (PR review) | Every space manager managing every space (the first version), relying on the audit log |
| The runtime read refuses every client unless named | It returns every space's webhook URL | Allowing any internal client, as Case Alerts does |
| New event fields are off until enabled | Any deploy order is safe, and csm-notification-service can be rolled back alone | A fixed deploy order |
| Webhooks must be https on `chat.googleapis.com`; no redirects | A person types the URL | Accepting any URL |

## Out of scope
- Threads and @mentions in ABT cards.
- Time windows (cards post at all hours).
- Cases with no email recipients: entity-service publishes these events only when a case has recipients (an
  internal service request with no WSO2 watchers has none; service requests get no ABT card anyway).
- SRE, SME and incident alerts.

## Open questions
| Question | Owner | Needed by |
|---|---|---|
| csm-notification-service's client id per environment, for `CASE_ALERTS_RUNTIME_CLIENT_IDS` (it also limits the existing Case Alerts settings read, so a wrong id cuts that too) | Platform | Turning the feature on |
