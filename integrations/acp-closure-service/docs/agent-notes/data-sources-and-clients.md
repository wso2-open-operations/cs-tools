# Data sources, writes and HTTP clients

Read when changing what is read from or written to each source, where business contacts come from, or the shared transport guards of the HTTP clients.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

## Two sources: CSM for ACP's own records, Salesforce for the rest

Agreed in review: Salesforce data is read live from sales-entity-service
instead of CSM's copy; ACP's own records stay on CSM; ACP writes to both
itself (see "Writes" below). Nothing syncs CSM to Salesforce.

| Read | From | How |
|---|---|---|
| Open-project list (CSM id, `sfId`, key, name) | CSM | `POST /projects/search` via csm-integration-service |
| Closure states, `suspensionProcessState` | CSM | same call. Salesforce has neither ACP's sub-states nor the notices-sent record |
| Start / end date, account (`customerId`) | Salesforce | `/projects/search {id: sfId}` |
| Account manager, technical owner, renewal manager, classification, primary partner | Salesforce | `/customer-search {ids, isRealTime: true}` |
| Project contacts / account contacts | Salesforce | `/project-contacts/search {projectId, fetchAll}`, `/contacts/search {accountId}` |
| Linked opportunities, opportunities, invoices | Salesforce | `/linked-opportunities/search`, `/opportunities/search {ids}`, `/invoices/search` |

`Run` takes a `DetailSource`. `NewSalesforceDetails` (`sweep/salesforce_details.go`)
reads the Salesforce project by the CSM project's `sfId`, then answers the
sweep's per-project reads (`entityReader`) from Salesforce in the shapes the CSM
reads return, so the decision code did not change. The project keeps its CSM id,
key, name and closure records (every write goes to CSM by that id); its dates and
account are Salesforce's. A project with no `sfId`, or one Salesforce does not
have, is a failure of that project; the run goes on. `CSMDetails` (CSM for
everything) exists for tests.

Mapping rules, each pinned by a test:
- **Partner** is `accountClassification == "Partner"`. sales-entity-service's
  `isPartner` is Salesforce's Partner Portal checkbox; never read it.
- **`hasPrimaryPartner`** is `primaryPartnerAccountId` non-blank (legacy's
  `u_primary_partner_account_id` rule).
- **Business Contact**: the Salesforce role label "Business Contact" maps to
  `recipients.BusinessContactRole`. A `DEACTIVATED` membership is skipped, as
  CSM's contact list does. A membership's email is the contact's, else the
  invited address.
- **Technical owner**: Salesforce gives an email only; it is also used as the name.
- **EULA decimal**: entity-service's `deriveEulaVersion` rule (first `x.y` of
  the text, `3.4` when the version is empty), since Salesforce has the text only.
- **Customer search** always uses `isRealTime: true`: the other path reads a
  database copy that can be stale and has no renewal manager.

`internal/salesentity` is built like the other two clients (`httpsec`: https
only, no redirects on the token or API client, success bodies capped at
10 MiB). Its searches page 200 rows at a time up to 10 pages (inside
sales-entity-service's 1,000-row and 2,000-offset caps); more is an error.

Each open project costs a project, a customer and a linked-opportunities call,
plus one opportunities call per linked opportunity and one invoices call per
Closed Won one; contacts are read only when a notice goes out
(`notifyForWindow`). Each is a live Salesforce API call. The customer is read
for every project because the invoice gate needs the classification; reading it
only when a project has a due invoice would save one call per project, at the
cost of changing the sweep's decision code.

### Writes

| Write | To | How |
|---|---|---|
| Notice sent (`suspensionProcessState`) | CSM | `PATCH /projects/{csmId}` |
| Suspension (`endDateClosureState: Closed` / `invoiceDueDateClosureState: Suspended`) | CSM | `PATCH /projects/{csmId}` |
| `State__c = Suspended`, after the CSM suspension succeeded | Salesforce | sales-entity-service `PATCH /projects/{sfId}` `{"status":"Suspended"}` (digiops-sales #1725) |

`suspend` and `suspendInvoice` call `suspendInSalesforce` after their CSM write;
the suspend guard that skips the CSM write skips this too. `sweep.Writer`
(`writer.go`) is the real `projectUpdater`: CSM writes to `*entity.Client`,
`SuspendInSalesforce` to `*salesentity.Client`. If the CSM write fails,
Salesforce is not written. If the Salesforce write fails, CSM stays suspended
and the project is a failure of the run; the next run will not retry it (the
project is no longer Open in CSM), so `State__c` must be set by hand.

ACP never reopens, so it never writes `Open`. Whoever reopens a project (by
hand today, the back-to-Open workflow later) sets both: CSM
`PATCH /projects/{csmId}` and sales-entity-service `PATCH /projects/{sfId}`
`{"status":"Open"}`.

## Business Contacts come only from the CSM database (v1.1)

`businessContactRole` is `"BUSINESS_CONTACT"`, the upper-case label
csm-integration-service **v1.1** returns in a project contact's `roles`
(confirmed against a live response on 2026-10-01; other values there are
`PORTAL_USER`, `SECURITY_CONTACT`, `LEAD_USER`, `ADMIN`). Project roles live
in the CSM Postgres database, copied from Salesforce. ServiceNow has no
project-role field at all, so **v1.0 (ServiceNow) never returns them**: its
`roles` only holds ServiceNow access roles such as
`sn_customerservice.customer`, which every contact has and which must never
be read as "business contact". On v1.0, then, no contact matches and the
customer notice goes to the Primary Contacts. This was checked live, not
assumed: a contact added as Business Contact in Salesforce shows up in v1.0
with `roles: []`, then `["sn_customerservice.customer"]` once synced.

v1.1 is planned to be merged into v1.0 (v1.0 will then read from Postgres),
and ACP stays on v1.0 until then. As of 2026-10-01, v1.1 isn't ready for
ACP: `PATCH /projects/{id}` accepts `suspensionProcessState` but doesn't save
it (ACP would resend the same notice daily), and the data migration from
ServiceNow isn't complete (closure states, `isPartner`, contacts). Retest
everything against the merged version before relying on it.

`fetchContacts` skips the account-contacts search when
`recipients.HasBusinessContacts` is true: account contacts only feed the
Primary Contact fallback, so fetching every page of them anyway would let a
failure there block a notice that never needed them (CodeRabbit, PR #2134).
The decision stays in `recipients`, the fetching in `sweep`.

## Both HTTP clients share one set of transport guards

`internal/entity` and `internal/emailservice` both build their OAuth2
client through `internal/httpsec`, and must keep doing so:

- `httpsec.RequireHTTPS` makes `NewClient` refuse a non-https `TokenURL` or
  `BaseURL`, and one with no host (a bare `https://` parses cleanly and
  would otherwise only fail on the first request; CodeRabbit, PR #2008).
  Loopback is exempt, since `httptest` servers bind there. The
  token request carries the real client secret, and every API call carries
  the bearer token and real customer data.
- `httpsec.RefuseRedirects` goes on **both** the token client (the one in
  `tokenCtx`, which POSTs the secret) **and** the API client (where
  `oauth2.Transport` would re-attach the bearer token to a followed
  redirect). Guarding only the API client leaves the secret exposed; this
  exact mistake happened once in the email client.

- `httpsec.ReadBounded` caps how much of a **successful** response either
  client reads into memory: 10 MiB for csm-integration-service (a 50-item
  page is a few hundred KB) and 1 MiB for the email service (a small JSON
  acknowledgement). A larger body is an error, not buffered. Error bodies
  were already capped at 256 bytes; success bodies weren't, which the
  2026-10-08 security assessment flagged (CWE-400). The project-opportunity
  link and invoice paging loops also stop once `total` rows are read, like
  `Run`'s project paging, so an upstream that keeps answering `hasMore: true`
  can't hold the run until the job timeout. Because the `total` bound only
  applies when `total` > 0, every loop also has a hard page cap that trusts
  nothing from the upstream (`maxProjectPages` = 1,000, `maxSearchPages` =
  200 in `run.go`); reaching it is an error, so skipped data is visible
  (CodeRabbit, PR #2545). Contacts paging needs no cap: it stops once offset
  reaches `total`, which with `total` = 0 is after the first page.

These checks were first added to the email client alone (CodeRabbit, PR
#1657). The entity client went without them until they were moved into the
shared package, which is why they live in one place now. If you add a third
HTTP client, build it the same way. `TestTokenFetchRejectsRedirects` in each
client package was confirmed to fail with the token-client guard removed.
