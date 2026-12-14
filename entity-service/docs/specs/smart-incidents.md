# Smart incident flows

The AI flows over SRE alerts and incidents. Each flow has one name, used the same way in every component, so its
code can be found by name. They need the alert pipeline (`sre-alerts-v2.md`).

| Flow | Status | Spec |
|---|---|---|
| Incident creator | done | `smart-incident-creator.md` |
| Incident resolver | planned | `smart-incident-resolver.md` (to be written) |
| Problem agent | planned | `smart-problem-agent.md` (to be written) |

The deployment panel (`GET /incidents/{id}/deployment-alerts`) is part of the alert pipeline, not a flow:
`sre-alerts-v2.md`, "Smart incidents, slice 1".

## Naming convention

| | Creator | Resolver | Problem agent | Shared by the flows |
|---|---|---|---|---|
| Go files | `smart_incident_creator*.go` | `smart_incident_resolver*.go` | `smart_problem_agent*.go` | `smart_incident*.go` with no flow word |
| Go types | `SmartIncidentCreator*` | `SmartIncidentResolver*` | `SmartProblemAgent*` | `SmartIncident*` |
| AI service | `smartincidents/creator.go`, `handler/smartincidents_creator.go` | `smartincidents/resolver.go`, `handler/smartincidents_resolver.go` | its own feature package | |
| Webapp | `SmartIncidentCreator*` | `SmartIncidentResolver*` | `SmartProblemAgent*` | `SmartIncident*`, `useSmartIncidents.ts` |
| Spec | `smart-incident-creator.md` | `smart-incident-resolver.md` | `smart-problem-agent.md` | this file |

- A file holds one flow, or only shared code. A file named with no flow word holds no flow-only code.
- The layer comes after the flow: `smart_incident_creator.go` (service), `smart_incident_creator_repo.go`
  (repository), `smartincident/creator_client.go` (client).
- Never renamed to follow this: settings (`ALERT_SMART_INCIDENT_*`, `SMART_INCIDENT_*`), routes, tables, migrations
  and event payloads. Renaming them breaks deployed settings, callers or applied migrations. A setting renamed for
  another reason says so in its own docs (`ALERT_SMART_INCIDENT_BY_CALL` replaced `ALERT_SMART_INCIDENT_PAGE`; the old
  name is not read, so a deployment that set it must set the new one).
- Not part of these flows: the ServiceNow "smart alerts" (`smart_alert_handler.go`, `sn_smart_alert_service.go`,
  `SmartAlertDetailModal.tsx`), a different feature.
- Each flow's spec ends with a "Files" table covering every component, kept up to date in the same change.
