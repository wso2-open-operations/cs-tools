# Entity service agent notes

Topic notes for coding agents working in `entity-service`. They were split out of `entity-service/CLAUDE.md`, which now holds only the rules that apply to every change plus an index. Nothing here is loaded automatically: open the file the task needs.

A code comment or another document that cites a section of `entity-service/CLAUDE.md` by its title refers to the section listed here under the same title.

## Where each section lives

### [CLAUDE.md](../../CLAUDE.md)

- Architecture
- Running locally
- Adding a new entity
- Adding a new endpoint to an existing entity
- Handler conventions
- Service conventions
- Repository conventions
- Domain types
- Error types (`internal/apierror`)
- OpenAPI spec
- Pagination response conventions
- Security
- Environment variables (a pointer only: the table is in configuration-and-operations.md)
- Database migrations (the short rules and the conventions enforced at the database level: the full section is in migrations-and-schema.md)

### [team-schedule-and-alerts.md](team-schedule-and-alerts.md)

- A responder slot can be another team's (`team_member.alert_tier_team_id`, 0391)
- SME leads for CRE case Git issues (`/team-schedule/sme-git-issue-alerts`)
- Team Schedule public holidays
- Stopping call alerts by hand (`POST /call-alert-stops`, migration 0325)
- Call alert chains (`/call-alert-chains`, migration 0326)
- Case Alerts group routes reference the assignment group (migration 0243)

### [notifications-events-and-announcements.md](notifications-events-and-announcements.md)

- Case emails say who is a project contact (`customerRecipients`)
- Announcements never name their author
- Event Hub publishing
- Service request events (`sr.*`)
- Allocation events (`POST /customer-engagements/allocation-events`)
- Portal banners: admin-gated on the caller's client id, not `AUTH_ADMIN_ROLES`
- Announcement requests
- POST /announcements/registry/rows: the grouped registry, paged in SQL

### [audit-log.md](audit-log.md)

- Audit log maintenance
  - What is logged
  - Tables that are audited
  - The weekly upkeep
  - The admin screen (CSM portal)
  - Retention: 18 months, set in configuration
  - Operating it
  - Rules for new code
  - Tests

### [configuration-and-operations.md](configuration-and-operations.md)

- Environment variables
- Health probes
- User cache (Redis)
- Scheduled task runs
- Connection pool settings

### [incidents-problems-and-outages.md](incidents-problems-and-outages.md)

- Cases and incidents are different entities
- An open outage only exists under an open incident
- Problem service: the problem's own, else its incident's
- Incident assignment group on create
- Incident, Problem, IncidentTask, and Conversation (migrations 000057-000060, 000066)
- Work state and resolution code on non-case types (migration 0184)
- Incident report flows (migration 0181)
  - [WSO2 Cloud Ops] Post resolution tasks (migration 0188)

### [reports-and-dashboards.md](reports-and-dashboards.md)

- POST /cases/volume-trend: opened/closed counts for a dashboard chart
- GET /reports/mttr: mean time to resolution by severity band
- EOL product usage report (`GET /reports/eol-product-usage`)
- Deprecated product usage report (`GET /reports/deprecated-product-usage`)
- Saved custom dashboards: sharing by link, and dashboards whose owner is deleted

### [accounts-and-projects.md](accounts-and-projects.md)

- Account AI tool setting (`account.ai_tool_use_enabled`)
- Internal accounts and projects (no Salesforce record)
- GET /projects/{id} and POST /projects/search were missing most of a project's own fields
- PATCH /projects/{id}: closureState is a direct admin override
- GetProjectByID 404'd on any project with no linked account
- SearchProjects crashed on any page containing a NULL start_date/end_date/account_id
- SearchProjects silently dropped GoLiveDate -- only GetProjectByID selected it
- project.number, the three sf_id columns, and project's secret fields have no Go code yet, deliberately
- Project list counts on `POST /search`
- Cards count what their lists show
- SearchProjects crashed on any page containing a NULL project.sf_id

### [salesforce-ingest.md](salesforce-ingest.md)

- Salesforce Account ingest
  - One row per sf_id
- Salesforce membership ingest and onboarding steps
  - The Contact writer
- Salesforce ingest ledger and the delayed-retry job
- Salesforce Opportunity ingest
- Salesforce Project ingest
  - Invoice__c (same flag)
  - Standalone OpportunityLineItem (same flag)
- Salesforce partner relationships

### [membership-registration.md](membership-registration.md)

- Membership registration (`POST /users/me/memberships/register`)
- Also in this file, with no heading of their own: the time card billability recompute and the case and incident event publishers that continue "Event Hub publishing"

### [membership-writes.md](membership-writes.md)

- Portal-driven membership writes
  - The write ordering, and why the database commits last
  - The four endpoints
  - Deferred Salesforce writes (`project_membership_deferred_write.go`)
  - The Sales Entity write client (`internal/salesentity/membership_writes.go`)
  - Admin is a project role now, and the account-level role is derived
  - Account roles on the contacts search

### [attachments.md](attachments.md)

- Attachment files held by the portal backends (Azure Blob Storage)

### [sla-status.md](sla-status.md)

- SLA status
  - `GET /sla-duration-policy` — now computed from `sla_policy`, not a static table
- Service offerings and task SLAs

### [sla-clock-engine.md](sla-clock-engine.md)

- Real, condition-driven SLA clock engine

### [sla-clock-engine-historical.md](sla-clock-engine-historical.md)

  - CSM-native SLA clock engine (historical — the resolution mechanism below no longer exists)

### [case-closure-and-reopen.md](case-closure-and-reopen.md)

- ACP reopen (back to Open state)
- Auto-closure hold (`autocloseHoldUntil`)
- Case auto-closure (reminders and automatic closure)

### [case-updates-and-states.md](case-updates-and-states.md)

- Who may de-escalate a case: team leads and the `case_deescalator` role
- Customer-reply state transition
  - A relayed GitHub comment moves an Awaiting Info case
- Case state-transition legality (`case_state_transitions.go`)
- PATCH /cases/{id}: assignee, acknowledge, parent, and the combinable field bundle
- Case type transfer (`PATCH /cases/{id}` with `type`)
- case_escalation/case_escalation_notification_list back EscalationService's SearchEscalations
- Component Log Request log collection (`POST` / `DELETE /cases/{id}/log-collection`)

### [case-creation-and-detail.md](case-creation-and-detail.md)

- Linking a case to its originating conversation, and the activity feed's work-note count
- Fixing case enum-casing/mapping bugs and GetCaseByID's false 404s
- A freshly created case silently omitted escalationLevel/isEscalated entirely
- CreateCase and case numbers
- GetCaseByID's CloseNotes was silently swapped with ResolutionNotes
- CaseView.ProjectDetails / SearchCaseView.Project are now optional
- Case-like work_item types, GetMe roles/groups, and groups
- CaseView/SearchCaseView/Case.InternalID stays a required string (fixed the panic without changing the wire type)
- Case feedback silently 404'd instead of a documented 503
- GET/POST /cases/{id}/feedback and GET /metadata's feedbackEmojies
- closed_by_user_id was never written or read
- CreateCase enforces a project type's product-category allow-list for case/SR

### [case-search.md](case-search.md)

- case search accountId filter: accepted by the parser, silently never applied by the repository
- Case search `stateEntered` / `stateEnteredOn`: cases that entered a state in a window
- Case search `countOnly`, and the projectOnboardingStatus `in` filter's exclusion-list rewrite
- Case search filters
  - The state filter is a targeted id lookup, not the five-table COALESCE, for `in`/`notIn`
- Case search and aggregate: products, versions and projects (AI dashboards)
- Case search `excludeFields`

### [comments-vulnerabilities-and-time-cards.md](comments-vulnerabilities-and-time-cards.md)

- Comment, product vulnerability, and time-card Postgres support
- POST /time-cards/aggregate: time card counts and summed minutes for dashboard charts
- time_card.state/issue_complexity became real enums; case_id now targets work_item

### [tags-watchers-contacts.md](tags-watchers-contacts.md)

- Case tags, case watch list, account/project contacts, and user roles

### [change-requests-overview.md](change-requests-overview.md)

- Change requests
  - Tags
  - The approval tables are the sync layer's (state, not status)
  - Customer project, deployments and deployment products
  - Assignment group on create
- change_request.change_model and work_item_activity (migrations 0056/0055)

### [change-requests-approval-flow.md](change-requests-approval-flow.md)

  - Approval flow by change type (current behaviour)
  - Emergency: one CAB stage, no customer step
  - "Local seed personas" (a list item inside "Approval flow by change type", cited by title from the end-to-end test documents)

### [change-requests-approval-stages.md](change-requests-approval-stages.md)

  - Approval stages mirrored from the previous system (no `checkpoint_label`), and "nobody is eligible"
  - Opening an approval stage's assignment group (`GET /groups/{id}`)
  - Customer Approval / Customer Review checkboxes
  - Customer Group: approving / rejecting Customer Approval and Customer Review

### [change-requests-customer-lock-and-visibility.md](change-requests-customer-lock-and-visibility.md)

  - Customer requirements lock (what can still be edited once approval is requested)
  - An approved change request is read-only (only work notes are added)
  - Customer visibility and the cutover

### [change-requests-proposed-time.md](change-requests-proposed-time.md)

  - A customer's proposed time (a mechanism the previous system already had)

### [change-requests-customer-answers-part-1.md](change-requests-customer-answers-part-1.md)

  - Customer answers through PATCH (customer portal)

### [change-requests-customer-answers-part-2.md](change-requests-customer-answers-part-2.md)


### [migrations-and-schema.md](migrations-and-schema.md)

- Fixing the plural/singular table-name mismatch
- Staging schema drift
- Database migrations

### [deployments-and-products.md](deployments-and-products.md)

- POST /deployments/{id}/products/search dropped product.abbreviation on Postgres
- SearchDeployedProducts 500'd on a row whose update_level_info isn't a JSON array
- SearchDeployments's permanent active-only filter missed real EOL product history
- Creating a deployed product on PostgreSQL (`POST /deployed-products`)
- Air-gapped deployments (`deployment.air_gapped`)
- SearchDeployments crashed on any page containing a NULL deployment.type
- Product catalogue (products API)

### [usage-tracking.md](usage-tracking.md)

- Instances and usage tracking (deployment_node, hourly_usage_summary, daily_usage_summary, deployment_information)
  - Telemetry ingestion (the write side, for product-consumption-tracking)

### [services-catalog-and-reference-data.md](services-catalog-and-reference-data.md)

- IT services (CMDB services)
  - Searching services: ranked, not newest-first (the "Choreo" incident)
- GET /metadata and GET /projects/{id}/metadata
- Call requests and the service-request catalog (migrations 000067-000072)
  - Call requests (`customer_call`) -- `call_request_repo.go`/`call_request_service.go`
  - Service-request catalog -- `catalog_repo.go`/`catalog_service.go`
- Skills (`/skills`)

### [users.md](users.md)

- Fixing user_repo.go's NULL-scan crash and user_type-casing bug
- POST /users/search sortBy
- POST /users/search active filter
- POST /users/search userIds/groupIds/groupNames filters
- POST /users/search roleIds silently matched nothing for a namespaced role name
- POST /users/search returns each user's roles
- POST /users/by-ids failed the whole batch on one non-UUID id
- GET /users/{id}
- GET/PATCH /users/me and the timezone column
- POST /users creates a new "user" row
- Flipping an existing user to INTERNAL (`PATCH /users/{id}`'s `makeInternal` field)
- POST /users/search matches a pasted user id, and `searchQueryEmails`
- Activating / deactivating a user (`PATCH /users/{id}`'s `active` field)

### [auth-and-access.md](auth-and-access.md)

- Token validation and caller-scoped access
  - Where this is actually enforced

### [knowledge-base.md](knowledge-base.md)

- SearchKBArticles failed on any page containing a row with a NULL body/state/author_id
  - `knowledge_article_history` has its own migration (0203) and creates the table only if it is missing
- Knowledge bases have a public flag the public Knowledge Portal filters on

### [plg.md](plg.md)

- PLG (`/plg/*`, Product-Led Growth)

### [error-codes.md](error-codes.md)

- Error types (`internal/apierror`): the `errorCode` table only

### [approval-requests.md](approval-requests.md)

- Approval requests (banners and announcements)
