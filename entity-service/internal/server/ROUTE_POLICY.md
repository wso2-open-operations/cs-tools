# Route policy registry

Every route this package registers declares, in one place, who may call it.
The declarations live in the `route_policy_*.go` tables, one file per route
family, keyed by the exact mux pattern (`"POST /outages/search"`).

The registry is a declaration that a test checks. Nothing reads it while
serving a request, so an entry never changes what the service does. The guard
in the router and the check in the service remain the enforcement.

## Policies

| Policy | Who may call | What enforces it |
|---|---|---|
| `PolicyService` | A service credential only | `serviceOnly(...)` around the handler |
| `PolicyInternal` | Internal staff, or a service credential | `internalOnly(...)` around the handler |
| `PolicyProjectMember` | A member of the project in the path, or an unrestricted caller | `projectMemberOnly(...)` around the handler |
| `PolicyScoped` | Any authenticated caller | Repositories built on `repository.Scoped`: row-level security limits the rows. The note names the repositories |
| `PolicyServiceChecked` | Whoever the named check admits | A caller check in the service (or handler) that runs before any work. The note names it |
| `PolicyPublic` | Anyone, with no platform token | Nothing, on purpose. The note says what, if anything, authenticates the request |
| `PolicyUnclassified` | Not yet written down | A legacy route nobody has classified. It says nothing about what the route does today |

`guardCaseID` is not a policy. It filters by work item type, and the test
looks through it.

## What the test checks

`TestRoutePolicyRegistry` parses every non-test Go file of this package and
collects each `HandleFunc` / `Handle` registration with the guards around its
handler. It fails when:

- a registered pattern has no entry, or an entry matches no registered pattern;
- a guard and a declaration disagree (`serviceOnly` must be `PolicyService`,
  `internalOnly` must be `PolicyInternal`, `projectMemberOnly` must be
  `PolicyProjectMember`), or a route with no guard is declared as one of those
  three;
- a `PolicyServiceChecked` or `PolicyPublic` entry has no note;
- the number of `PolicyUnclassified` entries differs from
  `maxUnclassifiedRoutes`: above it, a new route was left undeclared; below
  it, the ceiling must be lowered to the new count;
- it meets a registration it cannot read. Write the pattern as a string
  literal or constant at the `HandleFunc` call. A helper that receives the
  pattern as a parameter is read at its call sites (see `plg_routes.go`).

## Adding a route

1. Decide who may call it, and enforce that: wrap the handler in a guard, or
   put a caller check first in the service method.
2. Add the pattern to the table of its family with the matching policy. For
   `PolicyServiceChecked` name the check in the note
   (`"fooService.requireInternalCaller in fooService.Get"`).
3. Run `go test ./internal/server/ -run RoutePolicy`.

A new route is never `PolicyUnclassified`. Do not raise
`maxUnclassifiedRoutes`: classify the route.

## Classifying a legacy route

Read the handler, the service method it calls and the repository behind it,
then pick the first that holds:

1. The service (or handler) rejects callers it does not admit before any
   repository call: `PolicyServiceChecked`, with the check in the note.
2. Every repository the handler reaches holds only a `*repository.Scoped`, and
   the tables it reads or writes have row-level security: `PolicyScoped`, with
   the repositories in the note. A step that runs under the system identity
   after the caller's own read or write admitted the row is named there too.
3. The route is meant to be open: `PolicyPublic`, with the reason in the note.
4. None of these: add the guard or the check the route needs first, then
   declare it. Until then it stays `PolicyUnclassified`.

Lower `maxUnclassifiedRoutes` by the number of routes you classified.

If the router should enforce the policy instead, add the guard in the router
and change the entry in the same change; the test keeps the two in step.
