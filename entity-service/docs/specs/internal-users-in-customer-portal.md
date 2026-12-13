# Internal users in the Customer Portal — proposal

**Status:** phase 1 is built (entity-service, Customer Portal backend and web app), behind
`CUSTOMER_PORTAL_VIEW_MODES_ENABLED` (off by default). Phase 2 is being built: entity-service resolves the
`owned` view (scope, visibility and the read-only guard), the Customer Portal backend (`portalViews`, forwarding)
and the web app tab (labelled "All projects") (write actions hidden while it is open) are built. Every "today" statement below was checked
against the code (`access_service.go`, `scoped.go`, `rls.go`, migrations 100001–100028, `case_state_transitions.go`).

**Audience:** entity-service, customer-portal and CSM-portal engineers; the product owner for the open
questions in section 9.

## 1. The problem

An internal person (CS engineer, admin, AM) can also be a customer: a project contact on some project.
Today the entity-service decides "who is this person" once, from the `user` row, and everything follows from it:

| Today | Result |
|---|---|
| Only INTERNAL rows | `AccessScope{Unrestricted, HasInternalAccess}` → `app.is_internal = true` → every RLS policy is bypassed. Same in the customer portal and the CSM portal. |
| Also an EXTERNAL row (mixed) | "External wins": contact projects only, but still `HasInternalAccess` (so staff-only rules such as resolution fields still apply). |

So in the Customer Portal an internal person who is a contact on project A is **not** treated as a customer:
they see every project, and a case they raise is closed through the internal state table with the internal
resolution rules. Visibility and behaviour are tied together, and both come from "who you are", not from
"where you are acting".

## 2. Target behaviour

The CSM portal is for internal process; the Customer Portal is for customer behaviour. What a person can
see and do depends on the **portal and the tab**, not only on their row type.

| Person | Customer Portal tabs | In "My projects" | In the second tab | CSM Portal |
|---|---|---|---|---|
| Customer / partner | (single list) | Customer | — | no access |
| Internal, not CS/admin/AM | My projects | Customer, only projects where they are a contact | — | as today |
| CS engineer, admin | My projects, **All projects** | Customer, contact projects only | Everything, with the privileges staff have in the Customer Portal today | as today |
| AM (technical owner or secondary technical owner of an account) | My projects, **All projects** (read only; the view is still named `owned`) | Customer, contact projects only | Every project of those accounts, **read only**, customer-visible data | as today |

An internal person with exactly one project (and no second tab) is sent straight to it, as customers are.

### How each person is identified

| Check | Source of truth | Decided by | Result |
|---|---|---|---|
| `user` row is EXTERNAL | entity-service `user` table | entity-service | Customer, contact projects only. Unchanged. |
| INTERNAL and CS engineer or admin | the person's Asgardeo group/role on their token (the existing `AUTH_INTERNAL_WRITE_GROUPS` check in the Customer Portal backend) | Customer Portal backend, which sends `view=all` only for them | "All projects" tab, STAFF mode |
| INTERNAL and owns an account | `account.technical_owner_id` / `secondary_technical_owner_id` = the person's `user.id` | entity-service, from the database | "All projects" tab (view `owned`), READ_ONLY mode |
| INTERNAL, anyone else | none | none | "My projects" only, treated as a customer |

Rules that follow:

- **"My projects" is the same for every internal person**: CUSTOMER mode on the projects where they are in `project_contact`. Project-level contact roles apply exactly as they do for customers today.
- **No contact record means no customer rights.** A CS engineer who is not a contact on a project cannot, for example, close a case there; they keep only today's Customer Portal staff privileges, on "All projects".
- **Account owner**: sees all projects of the accounts they own, read only. If they are also a contact on a project, they can write on it from "My projects", not from "All projects".
- **CS engineer or admin who also owns accounts**: "All projects" already covers them, so no second tab.
- **"My projects" only appears for someone who is a contact on a project.** `GET /users/me` drops `my` from `portalViews` when the contact-project list is empty and another view exists; the web app then opens on that other view. A failed lookup keeps the tab.
- **No project and no role** (for example sales): the same empty-state message customers see.
- **Out of scope**: giving a set of internal users a chosen set of projects in the Customer Portal (every internal person already has read access through the CSM Portal); and, later, limiting case closure to the CS engineer who raised it.

**CSM Portal is unchanged.** It always resolves to staff behaviour (`Unrestricted`, internal state table,
assign + resolution to close). The CS engineer who raised a case as a contact on project A can close it in
the Customer Portal as a customer, and in the CSM Portal only the staff way. No work is needed there beyond
a regression test.

## 3. Design in one paragraph

Split the one flag into two independent facts and make the second one a per-request **mode**:

1. **Visibility** — which projects' rows a request can read. Still done by RLS, still by the cached
   `app.viewer_project_ids` array (migration 100013). Nothing new in the policies.
2. **Behaviour** — customer, staff, or read-only. Phase 1 adds no field for it: customer mode is the scope an
   external user gets (`Unrestricted` and `HasInternalAccess` false), staff mode is today's. Those two flags
   already decide `app.is_internal`, which state-transition table applies and what is visible. A `Mode`
   (`CUSTOMER | STAFF | READ_ONLY`) is added with the read-only mode in phase 2, where it also decides whether
   writes are allowed.

The customer portal backend states the tab (`my`, `all`, `owned`) on each request; entity-service **validates
it against what the person is entitled to** and resolves the mode. The database never trusts the header: it
only sees the GUCs entity-service sets.

## 4. Mode resolution (entity-service, customer-portal client id only)

`ResolveScope` already has a branch for the customer portal backend. It gains a `view` input (from the
backend, header `x-portal-view`, read only while the flag is on). Resolution, in order:

```
view missing, "my" or unknown -> CUSTOMER (default is the LOWEST privilege, also for staff)
view == "all"               -> STAFF (exactly today's internal scope). The backend sends it only for
                               entitled people; entity-service does not re-check (see below)
view == "owned"             -> allowed only if the person owns an account, else 403
                               -> READ_ONLY
```

**CUSTOMER** — the existing external path, applied to anyone: `is_internal = false`, `HasInternalAccess = false`,
`ProjectIDs = RegisteredProjectIDs(email)` (the same query as `setViewerProjectIDsSQL`). The row type of the
person is ignored in this mode. All current customer rules (external state table, `comment_visibility`,
`change_request` customer view, work notes hidden) apply with no change, because they all key on
`is_internal` / `HasInternalAccess`, which are now false.

**STAFF** — `Unrestricted`, `HasInternalAccess`: today's scope, unchanged.

**READ_ONLY** — `is_internal = false`, `HasInternalAccess = false`, `viewer_project_ids` = projects whose
account has `technical_owner_id` or `secondary_technical_owner_id` = the person (section 5), plus the
read-only transaction in section 6. The data is what a customer of those projects sees, never work notes.

Entitlement for `all` (CS engineer, admin): decided by the Customer Portal backend, which already reads the
person's token `groups` claim for `AUTH_INTERNAL_WRITE_GROUPS` and marks everyone outside those groups
`isReadOnly`. Reuse that exact check: the backend sends `view=all` only for a person who passes it, and
entity-service accepts `view=all` only from the Customer Portal backend's client id (already verified), never from
a browser. Not the `user_role` table (it only holds `admin`/`internal`). Hardening, optional: entity-service can
re-check the same groups itself, since it already verifies the user token. Its `Identity.Roles` reads the `roles`
claim, so it would also need to read `groups`, because the Customer Portal token carries `groups` (see the
backend's `CLAUDE.md` on why).
Entitlement for `owned` is derived from data (the person's `user.id` is a technical owner of an account), so an
AM needs no role and it cannot drift.

The person must still be an active INTERNAL or EXTERNAL user; the existing refusal for unknown or inactive
users stays.

## 5. RLS: what changes (almost nothing)

The read policies already say `is_internal OR is_project_member(project_id)`, and `is_project_member` is a
literal-array check on `app.viewer_project_ids`. So:

- **CUSTOMER and READ_ONLY** need no new policy. They are an external caller whose array is filled differently.
- **STAFF** is `is_internal`, as now.
- No new column, table or migration is required for RLS.

The only change is in `queueIdentity` / `setCallerIdentity` (`scoped.go`, `rls.go`): the third statement
chooses the array query by mode.
Built: the owned project ids are resolved once into `ProjectIDs` (one query, `OwnedProjectIDs`, with the owner
columns from `CUSTOMER_PORTAL_OWNER_COLUMNS`) and that list is what `app.viewer_project_ids` is set to, instead of a
second `user.id` query.

```sql
-- CUSTOMER: unchanged (setViewerProjectIDsSQL)
-- READ_ONLY:
SELECT set_config('app.viewer_project_ids', COALESCE((
  SELECT array_agg(p.id)::text
  FROM account a
  JOIN project p ON p.account_id = a.id AND p.is_active IS DISTINCT FROM FALSE
  WHERE a.deleted_on IS NULL
    AND (a.technical_owner_id = $1 OR a.secondary_technical_owner_id = $1)   -- $1 = "user".id
), '{}'), true)
```

Cost: still one statement in the same batch round trip as today. It is served by `idx_account_technical_owner`,
`idx_account_secondary_technical_owner` and `idx_project_account_id` (all exist). Staff mode computes nothing
(`'{}'`, as now). The array is per request, so a person's two tabs never mix: an AM who is also a contact on
project X is a customer on X in "My projects" and read-only on X in the owner's "All projects" tab.

Why not new policies with a mode column: every SELECT policy in 100001–100028 would need editing and
re-testing, and `is_project_member` is also used by write policies, so widening it would widen writes.
Why not Go-side filtering: that is the design this repo already rejected (see 100013's note); RLS stays the
one place visibility is decided.

## 6. Read-only without touching write policies

A READ_ONLY request must not write anywhere. Two layers:

1. **Database, hard guarantee.** In `queueIdentity`, for READ_ONLY add
   `SELECT set_config('transaction_read_only', 'on', true)` to the identity batch. Every write in that
   transaction then fails with SQLSTATE `25006`, whatever the policies say. It costs no extra round trip,
   needs no policy change, and covers any write path someone adds later. Map `25006` to 403 in the same place
   `IsRLSPolicyViolation` is mapped.
2. **Service, early and clear.** A handler middleware refuses any mutating method for a READ_ONLY scope
   with 403 before work starts, with a short allow-list of POST routes that only read (`/search`,
   `/cases/search`, …). The error is friendlier than a database failure, and it stops side effects that are
   not database writes (events, ServiceNow calls, emails).

Built: layer 1 is `transaction_read_only` set in the same statement as the owned project list, mapped from SQLSTATE
`25006` to 403; layer 2 is in `callerIdentityMiddleware`, which allows GET/HEAD/OPTIONS and POSTs ending in
`/search`, `/search-all`, `/aggregate` or `/volume-trend`, and refuses the rest (a new write route is refused by
default). `GET /users/me` returns `ownsAccounts` (internal callers, view modes on) so the Customer Portal backend
can offer the `owned` view only to real owners. It is false for an email that also has an active EXTERNAL row,
because `scopeForUser` scopes such an email as a customer and the `owned` view would not apply to it. A scan of the Get/Search/List/Aggregate service methods found no read that also writes.

Known edge: some read endpoints also write (a "last viewed" mark, audit rows, rate-limit counters). Under
layer 1 these fail for an AM. Not yet audited: which read endpoints write (the audit log is written by database triggers inside the
statement's own transaction, so a read-only transaction would not break a read that only reads). List the
read-with-write endpoints during implementation and move each under `WithSystemIdentity` deliberately;
`WithSystemIdentity` must never be reachable from a mutating handler for a READ_ONLY scope (layer 2 covers this).

## 7. Where behaviour changes besides RLS

Today `internal := scope.Unrestricted || scope.HasInternalAccess` is used for the case state tables,
resolution-field requirement and similar. With CUSTOMER mode both flags are false, so these paths already do
the right thing. Implementation checklist:

- `HasInternalAccess` is false in customer mode on the customer-portal path (built; no `Mode` field yet, see section 3).
- `ViaCustomerPortal` stays (STAFF in the customer portal still uses customer-style counts).
- Audit: the person is named by email in every mode. `AuditActor` is set for CUSTOMER too, so internal people
  acting as a customer are identifiable (built and checked). The mode itself is not recorded on the audit line yet.
- `GET /users/me` (customer portal) returns `portalViews: ["my","all"|"owned"]` so the web app builds tabs from
  one source instead of guessing from roles. Add `capabilities` (e.g. `canWrite`) per mode for the UI to hide actions.
- `GET /users/me` (customer portal backend-v2) returns `portalViews` (`["my"]` or `["my","all"]`) when
  `CUSTOMER_PORTAL_VIEW_MODES_ENABLED` is on, and `isReadOnly` is then false. `contactProjectIds` stays for every
  internal user (the webapp lets staff close a case only there). The project-key allow-list
  (`AUTH_INTERNAL_WRITE_PROJECT_KEYS`, `writableProjectIds`) is removed: "My projects" is enforced server-side
  as CUSTOMER mode, so a non-CS internal contact gets customer rights in every contact project.
- Customer portal backend-v2 (built): forwards `x-portal-view` (`my`/`all`) from the tab on every entity call (lists, search, by-id, cases,
  comments, attachments). The webapp (built) keeps the picked tab in `sessionStorage` (per browser tab,
  survives a refresh) and the shared fetch client adds the header, because a `?view=` on the hub URL would not
  reach project pages. Switching tabs refetches all cached data; with two views the single-project redirect is
  skipped so the tabs stay reachable.
- The membership/invite flow must be able to create a `project_contact` for an internal email without making
  an EXTERNAL `user` row that changes their staff type (USR-012 says internal wins). **To verify** in
  `project_membership_write_service.go`; if it creates a row, CUSTOMER mode still works (it ignores row type)
  but the CSM side's "mixed identity" logic must not regress.

## 8. Rollout and tests

Phases: **1)** "My projects" + "All projects" (CUSTOMER and STAFF modes, group check). **2)** "Owned accounts"
(READ_ONLY mode, the read-only transaction, the configurable owner columns). Phase 2 can follow once phase 1 is live.

1. Entity-service first, behind a flag (`CUSTOMER_PORTAL_VIEW_MODES_ENABLED`). With the flag off, behaviour is
   exactly today's. Customer portal backend ships sending `view`; unknown headers are ignored while off.
2. Flag on: **default flips to CUSTOMER for internal people in the customer portal**. The webapp must ship
   the tabs first or staff would lose their all-projects list.
3. Integration tests (needs a non-bypass role, like the existing `*_rls_integration_test.go`):
   - internal + contact on A, `my`: sees A only; closes own case via the customer table; no resolution required.
   - same person, `all` (with role): sees everything; staff table.
   - same person without the role, `all`: 403.
   - AM, `owned`: reads owned projects' cases, no work notes; every mutating call 403 (layer 2) and a direct
     write through `Scoped` fails with `25006` (layer 1); a project of an account they do not own is 404.
   - AM who is also contact on X: `my` can write on X, `owned` cannot.
   - CSM backend path unchanged: staff closure still needs assign + resolution.
   - No `view` header: CUSTOMER.
4. Measure the READ_ONLY array query on production-sized data (accounts × projects); expected sub-millisecond.
   Cap or rethink only if one AM owns thousands of projects (the array rides in a GUC, like contacts do today).

## 9. Open questions for the product owner

1. **Which account columns make someone an AM?** Proposed as configuration, `CUSTOMER_PORTAL_OWNER_COLUMNS`,
   default `technical_owner_id,secondary_technical_owner_id`. Allowed names: `customer_success_manager_id`,
   `technical_owner_id`, `secondary_technical_owner_id`, `account_manager_id`, `renewal_account_manager_id` (all
   indexed in 0012). Each name maps to a fixed SQL fragment in code; the setting text is never put into SQL.
   Confirm the default.
2. **AM sees customer view only** (no work notes, change-request customer outcome). Proposed because it is the
   safest and needs no policy work. If AMs must see internal notes read-only, READ_ONLY needs `is_internal`-style
   read access plus the transaction guard, and that changes the policies' data exposure.
3. **Does "All projects" for CS/admin keep today's full staff privileges in the customer portal** (including
   operations that are staff-only), or only what the portal UI exposes? This proposal keeps STAFF = today's scope
   and lets the UI decide what to show.
4. **Are admins in the Customer Portal write group?** "All projects" reuses that group check. Confirm admins are in it, and that `AUTH_INTERNAL_WRITE_GROUPS` is set in every environment. **If it is unset, the gate is off and every internal caller counts as write-allowed**, so CS engineers could not be told apart from other internal staff.
5. **Does the Customer Portal token carry the Asgardeo group?** The CSM Portal reads cs_engineer/admin from its own token; the Customer Portal backend reads `groups`. Confirm the CS engineer and admin groups appear in the Customer Portal token (they must, for today's read-only gate to work).

Blockers to confirm before building:

- The Customer Portal token carries the CS engineer and admin groups (the `app-csm-<role>` groups the CSM Portal already uses).
- `AUTH_INTERNAL_WRITE_GROUPS` is set in every environment; if empty, the gate is off.
- Some Customer Portal write routes have no permission check (known gap in backend-v2 `CLAUDE.md`); phase 2 relies on the database read-only guard for that reason.
- The webapp tabs ship before the flag is turned on.
- Inviting an internal email as a contact must not change their staff status (section 7).

### Spike findings (from the code; environment values still to confirm)

- **Groups in the token.** The Customer Portal backend reads the `groups` claim of the caller's own token (`AUTH_INTERNAL_WRITE_GROUPS`). The repo cannot show what Asgardeo puts in that claim for this app: confirm with a decoded Customer Portal token. The CSM Portal uses `app-csm-<role>` group names; the admin group name is in the CSM backend's role mapping.
- **`AUTH_INTERNAL_WRITE_GROUPS` per environment.** `.env.example` leaves it empty, and the repo holds no deployed values. An empty value turns the gate off, so check each environment's configuration.
- **Inviting an internal email as a contact keeps `user_type` INTERNAL.** `user_type` is derived from roles (migration 0011) and `admin` / `internal` win over the external roles. The invite adds `external` and `customer` (or the admin pair) to `user_role` and revokes nothing, and no invite code rejects internal emails.
- **But the roles change.** After such an invite `GET /users/me` returns `internal` plus `external` and `customer`. The web app maps `external` to a customer, so `isExternalUser` becomes true for that person everywhere, and a project admin role adds `customer_admin`. The tabs and view mode (not the roles) must decide customer behaviour, so tickets 4 and 5 must not rely on `isExternalUser` for internal people.
- **No config change is needed for `AUTH_INTERNAL_WRITE_PROJECT_KEYS`:** it is set nowhere.

Decided: internal people with no project and no special role see the same empty-state message customers see today.

## 10. Alternatives rejected

| Option | Why not |
|---|---|
| Separate Postgres roles per mode | One shared pool by design (see `scoped.go` on `PrepareConn`); would need a connection-budget redesign. |
| New `is_project_readable()` in every SELECT policy | ~25 policies to edit and re-test, and it invites mistakes on the write side. |
| Resolve visible projects in Go and pass them down | Previously rejected here; RLS must stay the one authority. |
| Per-project automatic mode (contact → customer, else staff) | Cannot serve list/search endpoints, and removes the staff's ability to use the all-projects view on a project where they are also a contact. |
| Make the client send the mode and trust it | A staff privilege must come from verified roles/data, never from a header. |
