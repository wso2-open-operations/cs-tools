# Permissions: who may answer a change request

Read when changing who may approve, reject or review a change request, `customerCanAnswer`, change request creation, validation of planned times (create, PATCH and a customer's proposed time), or which change requests a customer sees in search, filters and stats.

Moved verbatim from this component's `CLAUDE.md`. Words such as "above" and "below" refer to the original single-file order; use the index in [`CLAUDE.md`](../../CLAUDE.md) to find a section that now lives in another file.

## Permissions: who may answer a change request

Route access comes from one matrix, `permissionMatrix` in `internal/middleware/rbac.go`
(module x action -> canonical roles), enforced per route by `RequirePermission`. Change requests
are the one module with a fifth action, **`decide`**: the customer's own answer on a change request
that is waiting on them (approve / reject a Customer Approval, confirm / fail a Customer Review,
propose a new implementation time) -- and nothing that edits one.

| Action | Roles |
|---|---|
| `create`, `update` | admin, agent, internal |
| `delete` | admin |
| `read` | the above + customer_admin, customer_user, partner_admin, partner_user |
| `decide` | admin, agent, internal + customer_admin, customer_user, partner_admin, partner_user |

A role with no entry (the old "stakeholder", an unrecognised wire role) holds nothing. Customers
answer in the customer portal -- the CSM portal is for WSO2 staff -- so customer-side roles
need `decide` on exactly two routes:

- `POST /change-requests/{id}/approvals/decision` -> `RequirePermission(..., ActionDecide)`.
- `PATCH /change-requests/{id}` -> `RequirePermissionOneOf(..., ActionUpdate, ActionDecide)`, which
  records the level that let the request in (`middleware.GrantedActionFromContext`). At `update` the
  handler honours `dto.ChangeRequestUpdateRequest` as before (keys outside it, `state` and
  `assignedTeamId` among them, are dropped by the decode) with one exception: a body that carries
  `expectedPlannedStartOn` / `expectedPlannedEndOn` is a **400** (`errMsgStaffPatchExpected`), nothing
  sent, because the window goes with a customer's answer, which staff cannot give -- dropping it would
  silently lose a check the caller asked for (`TestPatchChangeRequest_StaffCannotCarryTheExpectedWindow`;
  `null` reads as absent). `isCustomerApproved` / `isCustomerReviewed` from staff are forwarded and
  entity-service refuses them (400) on its PostgreSQL data source; at anything else -- including a
  request that never passed through the middleware, so the restriction cannot be lost by not
  wiring it -- it decodes the body into `dto.ChangeRequestCustomerUpdateRequest` (exactly
  `isCustomerApproved`, `isCustomerReviewed`, `plannedStartOn`, `plannedEndOn`, and the answer's
  `expectedPlannedStartOn` / `expectedPlannedEndOn`, the window the customer was shown) with **unknown
  fields refused (403)**, refuses an answer combined with a proposed time, both outcomes, or the expected
  window without an answer (400), and builds the entity-service request from those six fields alone. Sending `title`, `state`,
  `requestApproval`... with an answer cannot get them through: they are not fields of the struct.

**Error body and the machine-readable `errorCode`.** The body of an error is `{"message": "..."}`, plus `"errorCode": "<snake_case name>"` for the few refusals the webapp has to tell apart (`errorBody.ErrorCode`, `writeErrorCode`; omitted when there is none). The message is wording for people (it can change, no client branches on it); the code is the contract. It comes from entity-service's error body (`apierror.Error.Code`, parsed by `apierror.NewUpstreamError` and kept only when it is a plain lower-case snake_case name of at most 64 characters: nothing else reaches a client through it) and `mapUpstreamError` puts it on the **400, 403, 409 and 422** it belongs to -- the 403 included, whose message stays the fixed `ErrMsgForbidden` -- and on no other status (never a 401, 404 or a failure of the upstream). This layer raises one itself: the 403 for a field a customer may not set carries `change_request_forbidden`. For PATCH `/change-requests/{id}` the codes are `change_request_on_hold` (409), `change_request_schedule_changed` (409), `change_request_approval_not_pending` (409), `change_request_not_proposable` (409), `change_request_proposal_not_now` (409: another approval is being asked too), `change_request_no_planned_window` (409: no planned window to move), `change_request_not_asked` (403) and `change_request_forbidden` (403); the full table, with what each means, is in entity-service's CLAUDE.md ("Error types"). An older entity-service names none and the body is as it always was; the webapp then says "something went wrong, refresh" for a 409, never "already answered". Pinned by `TestMapUpstreamError_PassesTheMachineReadableCodeThrough`, `TestPatchChangeRequest_EntityRefusalCodesReachTheCustomer` (the real entity client against a stand-in answering as entity-service does) and `TestNewUpstreamError_*`.

`decide` is granted to every role that can read a change request on purpose: **this matrix is a
coarse gate, entity-service decides who may answer which change request.** It resolves the caller
from the forwarded `x-user-id-token` and accepts an answer only from a REGISTERED `PORTAL_USER`
contact of that change request's own project (a customer of another project is refused, whatever
role they hold here), only in the state the answer belongs to (409 otherwise, e.g. a second contact
answering after the first), and only on the caller's own pending approval. entity-service also keeps
its own whitelist for external callers, so a request that bypassed this layer still could not edit a
change request. Route wiring is `registerChangeRequestRoutes` in `cmd/server/main.go`, covered by
`TestChangeRequestRouteGating`.

**A proposed time waits for WSO2: `customerProposal` on the detail.** The customer's `PATCH {plannedStartOn,
plannedEndOn?}` ("propose new implementation time") is a proposal of a START: the change keeps its planned length,
the portal sends the start plus the end that keeps it (start + planned length) and entity-service refuses any other
end (400), a start alone is accepted, an end alone is a 400; this API forwards the window it validated
(`ValidatePlannedWindow`, still-to-come, order) and nothing else. The change request STAYS in Customer Approval --
a proposal writes one column, the proposed start (`customer_updated_on`) -- so the detail carries
`customerProposal {startDate, endDate?, answer, proposerRecorded?, proposedByViewer?}`
(`dto.ChangeRequestCustomerProposal`, mapped from `entity.ChangeRequestCustomerProposal`): `answer` is `pending`
(waits for WSO2; the change's own `startDate` / `endDate` are still WSO2's plan and a colleague's Approve approves
that plan), `agreed` (WSO2 accepted: the change is Scheduled for the proposal), `disagreed` (WSO2 asked for another
time: the window is its new one and the customer is asked again) or `unanswered` (history). Only the customer's part
of it is decoded: the proposer's name and email, `proposedOn`, `canAccept` and `acceptBlockedReason` are staff facts
the entity type has no field for, so they cannot reach the portal whatever entity-service sends
(`TestMapChangeRequestDetails_NeverPassesOnWhoProposedOrWSO2sOwnFacts`, `TestGetChangeRequest_CarriesTheCustomerProposal`);
`proposerRecorded` is true whenever it is present for a customer: entity-service tells a customer a time is
`pending` (waiting for WSO2) only when a registered contact is recorded as having proposed it, and reads a stored time
nobody is recorded as having proposed (a WSO2 user's date, an old one) as `unanswered` (history), with neither field --
so no page says WSO2 is deciding on a time the customer never proposed, and none can claim a colleague proposed it. A proposal is never mirrored to the previous system while the dual-write runs (it has no field for
it): proposals and WSO2's answers are PostgreSQL-only until the sync stops, and the sync can rewrite the columns.

**`customerCanAnswer` on the change-request detail.** `GET /change-requests/{id}` (`dto.ChangeRequestDetails`)
passes through entity-service's per-caller `customerCanAnswer` (`entity.ChangeRequest.CustomerCanAnswer`, a
`*bool`, `omitempty`): whether the signed-in customer may answer the change request right now -- approve or
reject in Customer Approval, confirm or fail the review in Customer Review, and in Customer Approval propose a
new implementation time unless the change is on hold (a held change refuses a proposal, so the detail also carries the boolean `isOnHold`, never the reason, and the webapp turns Propose off when it is true). It is the
portal's source for showing those buttons: `hasCustomerApproved` / `hasCustomerReviewed` are the recorded
OUTCOME and are false for as long as the change waits for the customer, so they cannot say "waiting for me".
Contract: **present true/false** when entity-service computed it for this customer (PostgreSQL data source);
**absent** when it did not (ServiceNow data source, a non-customer caller, a failed check) -- *absent is not
false*, a client falls back to what it did before. The BFF adds nothing, drops nothing and recomputes nothing
(`TestMapChangeRequestDetails_PassesCustomerCanAnswerThrough`, `TestGetChangeRequest_CarriesCustomerCanAnswer`),
and the customer's detail still exposes none of the approvals or WSO2 approvers' identities: the detail's whole
key set is pinned by `TestMapChangeRequestDetails_ExposesOnlyTheCustomerFields`, so a field added to the DTO has
to be added there on purpose. The PATCH response is unchanged (id / updatedOn / updatedBy); the webapp re-reads
the detail after an answer.

**`customerApprovalRequired` / `customerReviewRequired` on the change-request detail.** The two requirement
boxes (does the change need the customer's approval before it is scheduled / the customer's review before it is
closed), decoded from entity-service's detail as `*bool` (`entity.ChangeRequest`) and passed on **only with a
read entity-service computed for a customer on the PostgreSQL data source**, which is the read that carries
`customerCanAnswer` (`dto.MapChangeRequestDetails`). They are the REQUIREMENT, never the outcome
(`hasCustomerApproved` / `hasCustomerReviewed`), and the webapp's workflow reads them for one thing: a customer
step the change passed with no approval on record says "Not required" when its box is false, "No approval
recorded" when it is true or unknown. Absent means *unknown*, never "not required": on the previous system's data
source entity-service does not compute the boxes and sends them as `false`, so a plain pass-through would call a
change "not required" on no evidence
(`TestMapChangeRequestDetails_PassesTheRequirementBoxesOnlyWithACustomerRead`,
`TestGetChangeRequest_CarriesTheRequirementBoxesOnlyWithACustomerRead`). The webapp reads the approvals
(`GET /change-requests/{id}/approvals`, unchanged: internal stages as label + status only) for the rest of its
evidence; see the customer webapp's README, "Change request workflow: evidence, not position".

**Which change requests a customer sees is entity-service's decision, never this API's.** A customer sees a
change request once it was *designated* to them (it reached Customer Approval and/or Customer Review and they
were one of the contacts asked), in every later state (Scheduled,
Implement, Review, Closed, Rollback, Canceled), and nothing else: no change request before it first reached a
customer stage, none that never needs the customer, none designated only to other contacts, none of another
project. entity-service enforces that on every read and write (search, totals, stats, detail, approvals,
decision, PATCH, comments): a change request that is not visible to the caller is a `404` there, so this API
forwards the caller's own token and decides nothing. `POST /projects/{id}/change-requests/search` therefore
sends **only the states the caller named** (`dto.BuildEntitySearchChangeRequestsRequest`; none named means no
state filter, i.e. every change request the customer may see, in every state). It used to narrow every search to
the states other than New / Assess / Authorize (`restrictToCustomerVisibleStates`); that was a stand-in for the
rule above, hid a designated change request sitting in Authorize and showed a non-designated one in Customer
Approval, and is gone. The state vocabulary a response may carry has `authorize` (`-3`, "Authorize") in it for the
same reason; New and Assess have no response id or label (nothing visible is ever in them), and
`GET /projects/{id}/filters` and the change-request stats leave them out (`isRestrictedChangeRequestState`), but a
search that NAMES them (`-5`, `-4`, `crStateFilterOnlyIDs`) is forwarded as asked and answers "none" instead of
silently becoming "no filter".

**Authorize is Postgres-only here.** That paragraph is the Postgres data source's rule (designation). On the
ServiceNow data source nothing is designated: a customer sees every state except New, Assess and **Authorize**, and
ServiceNow's own search does not enforce that. entity-service applies it (a customer's search is narrowed to the
visible states, and the project's metadata leaves the three out: `entity-service/CLAUDE.md`, "The ServiceNow data
source"), and this API keeps the three ServiceNow ids (`-5`, `-4`, `-3`) out of the filter options and the stat counts
as the second line, because the webapp builds every state it asks for from those options: offering `-3` there made
the webapp ask ServiceNow for Authorize. The id is what tells the data sources apart (a Postgres id is a raw label),
so Authorize survives under `AUTHORIZE` and not under `-3`. This API cannot tell the data sources apart on a search,
so it does not narrow one.

**A planned time is checked here first and again upstream.** `dto.ValidatePlannedWindow` (`planned_window.go`)
refuses, with a readable 400 and before anything is sent, a `plannedStartOn` / `plannedEndOn` (PATCH) or
`plannedStartDate` / `plannedEndDate` (create) that is not RFC 3339 or `YYYY-MM-DD HH:MM:SS` (UTC) in the years
2000 to 2100 -- so `tomorrow`, `now`, `infinity`, a bare date and a zone name never leave the API. Both
layouts work on every data source behind entity-service (its ServiceNow service converts an RFC 3339 value to
the zoneless UTC layout before forwarding it). A customer's
proposal (the `PATCH` the customer level serves) is held to two more rules, the ones entity-service applies to
it: a bound must be still to come (`h.now`, a field so a test can fix the clock) and, with both bounds, the start
must be before the end. A staff edit and a create are checked for form and range only. The messages are
entity-service's own, so the webapp's mapping of a 400 reads either layer's answer. This is never the only layer:
entity-service parses the window with the same two layouts and the same bounds, against the stored value too (an
end-only proposal after the stored start has passed is refused there), and is the authority. The values the
customer was SHOWN (`expectedPlannedStartOn` / `expectedPlannedEndOn`) are not proposed times and are not
validated here.

**When you add a field a customer may set, add it to `ChangeRequestCustomerUpdateRequest` and say
why here; a field in `ChangeRequestUpdateRequest` is staff-only.**
