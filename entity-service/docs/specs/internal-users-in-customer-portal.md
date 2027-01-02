# Internal users in the Customer Portal

**Status:** built. There is no flag and no tab header: the person and the project decide.

## Rule

The CSM Portal is for internal process; the Customer Portal is for customer behaviour. An internal person
(CS engineer, admin, anyone else at WSO2) who is a registered contact of a project is a **customer on that
project**, whatever their role. Anything that needs engineering work is done in the CSM Portal.

| Person | Customer Portal sees | On a project they are a contact of | On any other project |
|---|---|---|---|
| Customer / partner | their contact projects | customer | not visible |
| Internal, in a write group (CS engineer, admin) | every project | customer | today's staff privileges; cannot close a case (403) |
| Internal, not in a write group, owns no account | their contact projects only | customer | not visible |
| Internal, not in a write group, **owns an account** | the projects of the accounts they own, **read only**, plus their contact projects as a **customer** | customer | read only on owned projects, not visible on any other |

An **account owner** is a user named in any of `customer_success_manager_id`, `technical_owner_id`,
`secondary_technical_owner_id`, `account_manager_id` or `renewal_account_manager_id` of an account that is not
deleted (read from the data, no setting). The backend sends `x-view-all-read-only: true` for a non-staff internal
user; entity-service reads the owned projects (every active project of those accounts, `OwnedProjectIDs`) and returns them
with the contact projects as `ProjectIDs` + `ReadOnly` for a read (the transaction is read only); an owner never sees a
project of an account they do not own. A failed read falls back to the contact projects.
A write (`callerIdentityMiddleware`) drops that header and resolves the caller as a customer of their contact projects, so
they can act on a project they are a contact of and get the customer's refusal anywhere else.
`x-scope-to-memberships` wins when both headers arrive, so the My projects filter still narrows. `GET /users/me`
gives `ownsAccounts`, which the backend turns into `isReadOnly: true` and `canViewAllProjects: true`, and
`ownedProjects` (project ids per owner role), which the backend passes on with `isReadOnly` only.

## How it works

- **Who is staff** is decided by the Customer Portal backend from the token's `groups` claim
  (`AUTH_INTERNAL_WRITE_GROUPS`), as before. For anyone outside those groups it sends
  `x-scope-to-memberships: true` to entity-service on every call.
- **Entity-service** (`ResolveScope`, customer portal backend client id only, INTERNAL-only user):
  - header present: `ProjectIDs` = REGISTERED contact projects, `HasInternalAccess` false. A customer on those
    projects, and no other project is visible. Every customer rule applies unchanged.
  - header absent: staff scope (`Unrestricted`) plus `ContactProjectIDs` (the REGISTERED contact projects).
- **Per project:** where a staff scope has `ViaCustomerPortal` and the case's project is in `ContactProjectIDs`,
  `UpdateCase` uses the customer state table and the customer resolution-field rules, and a comment or
  attachment moves the case to Waiting on WSO2 as a customer's would. A contact counts only when REGISTERED.
- **Not per project yet:** the fix-ETA hiding in case search and the change-request customer outcome still
  follow the scope, so staff see them as staff even on a contact project.
- `GET /users/me` returns `contactProjectIds` for an internal user, which the web app uses to decide per
  project what to show.
- The database is unchanged: a staff scope is `is_internal`, a customer scope is `app.viewer_project_ids`.
