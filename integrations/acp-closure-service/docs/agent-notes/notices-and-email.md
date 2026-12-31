# Notices and email sending

Read when changing who receives a notice, notice content, record links in internal notices, or real email sending.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

## Notice audience matrix and content (redesigned at the business owner's request)

Confirmed audience rule, unchanged: 90/60/30-day windows are internal-only;
15/7/0-day windows are both internal and customer (`needsCustomerAudience`
in `sweep.go`). Notice *shape* went through two redesigns superseding the
original `Kind` internal/customer/am_nudge model — the second one, current
as of this writing, is a materially different design from the first (a
single consolidated `Notice` per window), because it turned out the
internal and customer copies have genuinely different subject/body content,
not just different recipients. Recorded here in detail so the reasoning
isn't lost or re-litigated:

- **Internal and customer notices are always two separate `Send` calls**
  for a customer-audience window (15/7/0) — never one `Notice` bundling
  both. The internal notice fires unconditionally for every window
  (90/60/30/15/7/0); a second notice (customer, or the no-business-contact
  nudge) fires only for 15/7/0.
- **`Subject`** has no single template — four distinct ones
  (`internalNoticeSubject`/`customerNoticeSubject` in `sweep.go`), confirmed
  against multiple real examples from the business owner:
  - Internal, day-count (90/60/30/15/7): `"[ACP] {N} Days Reminder of
    Project for {ProjectName} of {AccountName}"`. The `[ACP]` prefix marks
    "this is the internal-audience copy" and applies to **every** window,
    including 15/7 — not just 90/60/30. (An earlier version of this logic
    had that backwards; confirmed wrong directly against real examples
    where a 15-day internal subject still carried `[ACP]`.)
  - Internal, day-0: `"[ACP] Project Suspension Notice of {ProjectName} of
    {AccountName}"` — no "days remaining" left to report once suspended.
  - Customer, 15/7: `"Upcoming Project Suspension Notice - {ProjectName}"`
    — never `[ACP]`-prefixed, never names the account.
  - Customer, day-0: `"Project Suspension Notice - {ProjectName}"` — past
    tense, no "Upcoming".
  - No-business-contact (see below): `"[Urgent] [ACP] No Business Contacts
    Specified for Project {ProjectName}"`.
  `ProjectName` itself often already contains the word "Subscription"
  (e.g. `"EXAMPLETIX - Subscription"`), which is why a literal internal
  subject can visually resemble "...Subscription of ExampleTix" without
  "Subscription of" being separate template wording.
- **Every notice has a real `Body` now** — not just the no-business-contact
  one. Internal bodies (`internalNoticeBody`) open with a greeting that
  **always names the Account Manager** (`"Dear {AccountManagerName}"`),
  regardless of which of the three internal recipients is actually reading
  their own copy — confirmed explicitly, not personalized per recipient —
  and list `Project Name`/`Project Key`/`Account Owner`/`Start Date`/`End
  Date` in `2006-01-02` date format. Customer bodies (`customerNoticeBody`)
  have **no greeting at all** and use `01/02/2006` (US-style) dates embedded
  in prose instead. Day-0 bodies (both internal and customer) use distinct
  past-tense/"already suspended" wording instead of the day-count
  reminder's future-tense "needs renewal" wording — see the four body
  template constants in `sweep.go` for the exact confirmed text.
- **The no-business-contact case** (three-tier customer-contact fallback
  lands on `NeedsAMNudge`: no business contact, no primary contact) sends a
  **second, separate** `Notice` alongside the internal notice — not instead
  of it, and with no suppression logic collapsing the two. Recipients are
  **all three** internal recipients (Account Owner, Renewal Manager,
  Technical Owner) — confirmed explicitly; an earlier version sent this to
  the Account Owner alone. Sending both notices (internal + nudge) is a
  deliberate simplification the user confirmed rather than inventing a
  suppression rule for this shape — revisit if it proves too noisy in
  practice. (The original design's `shouldSuppressInternalNotice`, which
  collapsed a same-recipient internal+nudge pair into one send, no longer
  applies — there's no shared-recipient collision to worry about now that
  internal and nudge always target the same three internal recipients by
  design.)
- **`DryRunProjectUpdater` intentionally logs nothing** (`dryrun.go`) — per
  explicit user direction, the only log line that should exist for a dry
  run is `notify.LoggingNotifier`'s `"notice"` line (which notice would
  go out, and to how many recipients). A separate `"dry-run: would update
  project"` line describing the raw PATCH body used to exist here and was
  removed deliberately — it's noise once every window produces a real
  notice log, and stays noise once real email sending (the email service team, still
  pending) replaces `LoggingNotifier` as the thing this component
  ultimately integrates with. Don't re-add logging to this type without
  confirming that direction has changed.
- **No log line carries personal data, in any mode.** The email service team asked on PR
  #2134 whether emails or other PII are logged on success or failure. The
  answer now is no:
  - The `"notice"` line (log-only mode) logs project details, the subject,
    and `toCount`/`ccCount`/`customerCount`. No addresses, no names (staff
    or customer) and no body. It used to log masked addresses
    (`maskEmail`), customer initials (`maskName`), staff names in full and
    the whole body, which names the Account Manager; masking was an
    earlier fix after staging logs showed full addresses, and was replaced
    by dropping the fields entirely.
  - `EmailNotifier` logs only recipient counts, as before.
  - The startup line logs `standingRecipientsCount`, not the addresses.
  - `apierror.Error()` is `upstream returned <status>` only. The upstream
    body excerpt stays in `Error.Body` for code, but isn't in the message,
    because the message is what `"project failed"` logs, and an upstream
    body can echo a recipient address.

  The subject and project name are still logged: they name the project and
  the customer company, not a person. `TestLoggingNotifier_Send_LogsNoPersonalData`
  checks every attribute of the notice line, so a new attribute can't bring
  personal data back unnoticed. Don't add a name, address or body to any log
  line.

## The customer notice goes to every customer contact

`ResolveCustomerContacts` returns all business contacts on the project, or,
when there are none, all Primary Contacts on the account. It doesn't return
just the first. `notify.Recipients.Customers` is a list, and
`EmailNotifier` puts every entry in `to` on one email (internal people stay
in `cc`). Each address appears once, compared case-insensitively; contacts
with no email are skipped, as before.

Until 2026-09-29 it stopped at the first match, so a project with several
business contacts told only one of them, chosen by API order. The rule came
from our own design, not legacy: legacy picks recipients inside the
ServiceNow Flow Designer subflow `acp_send_project_suspension_email_20`
(called from `ACPActionModules.js`), which isn't in
`docs/legacy-servicenow-reference/`. The user confirmed from real legacy
emails that the ServiceNow system sends to several customer addresses. Real
accounts can also have more than one Primary Contact (the staging ACP Test
Partner Account has two).

**Both contact searches are paged.** `/projects/{id}/contacts/search` and
`/accounts/{id}/contacts/search` return 20 rows unless a limit is sent, 50 at
most (51 is a 400), and report `total` but no `hasMore`, all confirmed
against staging. `fetchContacts` used to send `{}` and read only the first
page, which mattered little while one contact was picked but would drop
recipients now. `pageContacts` sends `pagination` and stops on an empty page
or once `offset` reaches `total`.

## Project Name links to Salesforce (internal notices only)

Confirmed via a real reference email
(`local-docs/actual_0_days_invoice_email.html`): every internal notice's
"Project Name" field value is a hyperlink to
`https://wso2.my.salesforce.com/{sfId}` — Salesforce's generic
record-redirect URL, which resolves to the record regardless of object
type. This was missing entirely from the initial port (the field just
rendered as plain bold text) until caught against the real reference.

- `project.SfID` (`types.go`, tagged `json:"sfId"`) carries the project's
  Salesforce ID from the wire, confirmed present on `GetProject`.
- `notify.Notice.ProjectSfID` carries it from `sweep.baseNotice` through to
  `EmailNotifier.Send`.
- `notify.projectNameFieldRowHTML` (`email_notifier.go`) is the one field
  row that ever gets linked — every other field (Project Key, Invoice Id,
  Opportunity, Due Date, ...) always stays `fieldRowHTML`'s plain bolded
  text, matching the real reference (only Project Name links there).
  Falls back to `fieldRowHTML`'s plain rendering when `ProjectSfID` is
  empty — a project genuinely without a Salesforce ID on file.
- **Customer-facing notices never get this link** — confirmed absent from
  the real customer-facing reference email (customers have no Salesforce
  access). Structurally guaranteed here too: customer notices render via
  `renderEmailHTML`/`plainTextToHTML`, which never touches `fieldRowHTML`
  or `projectNameFieldRowHTML` at all — there's no shared code path that
  could accidentally leak the link onto a customer copy.

**Project `sfId` in the broad sweep:** `/projects/search` items now carry
an `sfId` key, but as of 2026-09-26 it is `null` for every project in
staging, even where `GET /projects/{id}` returns a real value. So the
Project Name link only appears in `TEST_PROJECT_ID`-scoped runs until the
API populates it. No change is needed here when it does: `project.SfID`
already reads the field from both endpoints.

**"Invoice Id" shows the invoice number, not a record ID.** The internal
invoice notice's "Invoice Id:" field shows the invoice's `name` (a legacy
column name, e.g. `US00000001`), which is what the real legacy email shows. The
API's `id` is an internal record ID (a UUID) that nobody recognises. The
invoice's Salesforce ID (a legacy column, the API's `sfId`) is used only
for the "Open in Salesforce" link, as in the reference email. Confirmed by
comparing a real staging invoice in the legacy system: name `2166`, Salesforce
ID `a0I000000000001AAA`. `invoiceNumber` (`invoice_resolve.go`) falls back to
the record ID only when an invoice has no name. The field showed the UUID
until 2026-09-28.

**The internal invoice notice lists every due invoice.** Legacy
`fetchDueInvoicesByProject` returns all eligible due invoices ordered by
due date; `decideActionBasedOnDueInvoices` takes timing from the first
(`dueInvoiceList[0]`) but passes the whole list on, and the real legacy
email shows one box per invoice, each with its own Salesforce link
(`local-docs/actual_invoice_email.png`). `resolveDueInvoices`
(`invoice_resolve.go`) returns that list, earliest due first, each invoice
once even when reached through two links to the same opportunity. The
cascade's timing still comes from the first; `dueInvoice.Listed` carries
all of them to `internalInvoiceNoticeBody`, which writes one Invoice Id /
Opportunity / Due Date group per invoice. `Notice.InvoiceSfIDs` holds their
Salesforce IDs in the same order. On the notify side, `isInvoiceBodyShape`
recognises 12 + 3k paragraphs and `renderInternalInvoiceEmailHTML` renders
one `invoiceBoxHTML` per group. Customer-facing invoice notices list no
invoices, in legacy or here; they only mention the first invoice's date.

**"Open in Salesforce" (invoice notices, internal only):** the real
reference email also has a separate "Open in Salesforce" link inside the
invoice box, pointing at the *invoice's own* Salesforce record (an `a0I…`
ID, not the project's `a0d…`). `invoiceDTO.SfID` (`sfId`, confirmed on both
`GET /invoices/{id}` and `/invoices/search`) flows through
`resolvedInvoice` → `dueInvoice` → `notifyForWindow`'s `invoiceSfID`, which
sets `Notice.InvoiceSfID` on the **internal notice only**.
`openInSalesforceLinkHTML` renders it at the start of the invoice box's
right half (the box is split into two equal halves, as in the reference),
using table cells rather than the reference's `display:flex`, which email
clients don't all support. There's no link when the invoice has no `sfId`, and
never on customer or nudge notices. The reference's small external-link
icon is deliberately left out, as for the Project Name link.

## Real email sending

_Superseded: `main` now exits unless `DRY_RUN=true` and `IS_EMAIL_SEND_ENABLED=false`, so real writes and real email sending are disabled and neither can be tested through `main`. See the notice at the top of [`CLAUDE.md`](../../CLAUDE.md)._

`notify.EmailNotifier` calls WSO2's internal email notification service
(owned by the email service team) via `internal/emailservice.Client`, replacing
`LoggingNotifier` when `IS_EMAIL_SEND_ENABLED=true`. Confirmed directly with
the email service team, this superseded an earlier plan (referenced in older commit
history) to publish an event/message onto a queue instead — "I don't think
you need to publish an event to send an email for this use case, you could
use our email service directly." No queue exists or is needed; this is a
plain authenticated HTTP call.

- **Wire contract confirmed against real code, not a spec document**:
  `integrations/csm-notification-service/internal/notifications/email.go`
  on the `dev-app-csm-portal` branch of this same repo is the email service team's own
  client for this service — `POST /send-email`, OAuth2 client-credentials
  auth, `{to, cc, from, subject, template}` request body. `emailservice`'s
  `sendEmailRequest` mirrors this exactly, including typing `Template` as
  `[]byte` (not `string`) specifically so `encoding/json` base64-encodes it
  the same way the real service expects — sending it as a plain string
  would not match what the server decodes. `bcc`/`replyTo`/`attachments`
  exist on the real API but have no ACP use case, so they're left out of
  this component's client entirely rather than plumbed through unused.
- **No OAuth2 scope is required** for this token endpoint — confirmed
  explicitly with the email service team, unlike `csm-integration-service`'s
  `CSM_INTEGRATION_SCOPES`. Don't add a scopes config value here without
  re-confirming that's changed.
- **`FromAddress` is fixed at config level**, not a per-`Notice` value —
  `no-reply@wso2.com`.
- **`EmailNotifier` maps `Recipients` onto to/cc**: when `Customers` is
  non-empty, every customer is in `to` and the three internal people are
  `cc`'d; otherwise (internal-only notices, and the no-business-contact
  notice) all populated internal recipients go in `to`. This is a design
  decision made in this codebase, not something the email service's API dictates —
  reconsider if it turns out wrong in practice.
- **`StandingRecipients` (`STANDING_CC_RECIPIENTS`) adds a fixed address
  list to every notice**, subscription and invoice cascades alike, in
  `Send` right after `recipientsToToCC` and before filtering. Where the
  addresses go matches the ServiceNow system, as the user confirmed from
  real legacy emails on 2026-09-29:

  | Notice | `to` | `cc` |
  |---|---|---|
  | Internal, and the no-business-contact nudge | internal people + standing list | none |
  | Customer-facing | customers + standing list | internal people + standing list |

  Until then the list went in `cc` on every notice. The env var keeps its
  original `_CC_` name because it is already in the deployment notes and
  security documents. This was a real gap in the initial port, caught late:
  every real legacy reference email carries
  `customer-lifecycle-notification@wso2.com` and `billing@wso2.com`, and
  this component never sent to either until this field existed. Deliberately
  env-configurable rather than a hardcoded constant like `wso2LogoURL` —
  these are real production distribution lists, and staging/dev must leave
  this empty for the same reason `EMAIL_SERVICE_ALLOW_NON_WSO2_RECIPIENTS`
  defaults false: real people/teams must not receive test traffic. Entries
  still pass through `filterRecipients` like any other recipient — this is
  not a bypass of the WSO2-only staging safeguard.
- **The WSO2-only staging safeguard is a hard requirement from the email
  service team**, not a suggestion: "make sure emails aren't being sent in staging
  environment for any non-wso2 emails." `EMAIL_SERVICE_ALLOW_NON_WSO2_RECIPIENTS`
  defaults to `false`, filtering any recipient not ending in `@wso2.com`
  before every send. If filtering leaves zero `to` recipients, `Send` skips
  cleanly (logs, returns `nil`) rather than forcing a call the real API
  would reject anyway (it requires at least one `to`) — a project with
  nobody left to notify after filtering is treated the same as any other
  legitimate-absence case already established throughout this codebase,
  not an error.
- **Notice bodies are plain text; the real API expects HTML** (its own
  doc comment calls `SendEmail`'s content "an HTML email", and the Go
  parameter is named `htmlBody`). `notify.plainTextToHTML` escapes special
  characters first (so a project/account name containing `&`, `<`, etc.
  can never break the resulting markup), then converts every newline to
  `<br>`. Every notice — internal and customer-facing alike — additionally
  gets wrapped in `emailHTMLTemplate` (`renderEmailHTML`), unconditionally:
  a real branded shell (WSO2 logo, orange accent border, footer
  disclaimer), confirmed against real received examples of both kinds
  (e.g. a real internal day-0 notice, "Dear Nora Example..."). An earlier
  version of this code kept the internal notice on the bare
  `plainTextToHTML` fragment alone (based on a different, less complete
  reference) — that was wrong, corrected once a fuller real example
  surfaced it. Sending that bare, unwrapped fragment (no real block-level
  container) was also the likely cause of a real symptom seen in a live
  test: the trailing "WSO2 Team" signature line visually missing from the
  received email. The logo is a hosted URL (`wso2LogoURL`, WSO2's own
  public CDN), not an embedded `data:` URI — confirmed via a real send
  that Gmail blocks inline `data:` images in received mail.
- **`notifier.Send` reports delivery per call, not per notifier.** The
  interface is `Send(ctx, notice) (delivered bool, err error)` — no
  separate `Delivers()` method. `LoggingNotifier.Send` always returns
  `(false, nil)`; `EmailNotifier.Send` returns `(true, nil)` only when the
  notice actually reached the real API, and `(false, nil)` when every
  recipient got filtered out (e.g. the WSO2-only staging safeguard leaving
  zero `to` addresses) — not an error, but not delivered either. This
  replaced an earlier, blanket per-notifier `Delivers()` signal that had a
  real bug (per CodeRabbit): a customer notice silently filtered out
  in staging was still recorded as `"SUCCESSFUL"` in
  `suspensionProcessState`, since the blanket signal only reflected "is
  this notifier type capable of real delivery," not "did this specific
  notice actually go out." `sweep.notifyForWindow` now ANDs the delivered
  result across every `Send` call it makes for a window (internal +
  customer, or internal + nudge) before handing that combined result to
  `recordNoticeSent` — a window is only recorded `"SUCCESSFUL"` if every
  notice sent for it actually delivered.
