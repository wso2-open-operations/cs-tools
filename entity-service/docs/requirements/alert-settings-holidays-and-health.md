# Case alert settings and public holidays — requirements

**Status:** describes what the service does today, not what anyone planned.
Items marked **Confirm** are things the code does that a product owner should check are
intended; they are collected in section 7.

**Audience:** product owners, CS leads, QA, operators, and engineers new to the service.

---

## 1. Purpose

Two small operational features that other teams depend on:

- **Case alert settings** let rota admins and heads keep the chat rooms, routing and timing
  of the paging ladders in the Team Schedule's Alert Settings tab, instead of in a file only
  engineers can change.
- **Public holidays** keep a local copy of each country's public holidays so the Team Schedule
  can show them against the people who observe them.

The detail of the Team Schedule itself is in [../specs/team-schedule.md](../specs/team-schedule.md). The
case alert settings are described there in full ("Case Alerts settings"); this document states
the requirements.

## 2. Who is involved

| Who | What they do |
|---|---|
| CRE rota admin, CRE head | Manage the CRE alert settings. |
| SRE rota admin | Manages the SRE alert settings. |
| SME rota admin | Manages the SME alert settings. |
| CS head | Manages the SRE and SME settings, and the CRE settings as head. |
| CSM admin or portal admin | Manages all three. |
| Team lead | Sees who gets alerts, not the settings. |
| The notification service | Reads the saved settings when it starts, and reports what it loaded. |

## 3. Case alert settings

The paging ladders belong to three families: **CRE**, **SRE** and **SME**. Each family has its
own settings, and one family's settings are never shown to or changed by someone who only
manages another.

**CUS-401** The service shall let an allowed person see the saved settings: **chat rooms**,
**group routes** (which assignment group goes to which team or rota), and **ladder values**
(the timing, teams, heads and triggers of each ladder). A person who may see nothing gets an
empty answer rather than a refusal, so the page can decide whether to show the section.

**CUS-402** Seeing a family's settings and changing them shall go together, and a person shall
only be sent the families they may change. Who may change which family is the table in
section 2.

**CUS-403** Only internal staff, signed in as a person, may use the settings. A service
credential is refused.

**CUS-404** A change by someone who may not change that family shall be refused with a message
naming who may.

**CUS-405** Every room, route and ladder-value change shall be recorded with the person who
made it.

### Chat rooms

**CUS-410** The service shall let an allowed person add or change a chat room. A room has a
label of 1 to 100 characters, belongs to a family, and may be switched on or off. If it is
linked to an assignment group, the label may default to that group's name.

**CUS-411** SRE and SME teams may have a room of their own; CRE has one shared room. An SME
room must name its team and has only its web address; the "teamless" and "channel" options are
for SRE team rooms. The named team must be one of that family's teams in the Team Schedule.

**CUS-412** A team's room may say how that team's alerts go out: chat, call, both, or log only.
It can never do more than the ladder allows: the ladder's own setting is the ceiling.

**CUS-413** A room's **webhook address** is write-only. The service shall accept only an address
for the chat service's own space webhook (secure, the chat service's host, a space path, with its
key and token), refuse anything else with a message saying how to copy it again, and show people
only a hint (the space and the last characters of the token). The address never appears in a
response, a log or the history of changes.

**CUS-414** The service shall let an allowed person delete a room.

**CUS-415** The service shall let an allowed person send a **test card** to a room's saved
address and record whether it was delivered or failed. A room with no saved address cannot be
tested. A room can be tested **once every two minutes**; sooner is refused as "too many
requests", with the seconds to wait.

### Group routes

**CUS-420** The service shall let an allowed person route an assignment group to a team (or, for
SRE, a default group to a rota). A route names its group (up to 255 characters, and the name of
a team the CSM portal knows for that family) and **exactly one** of a team or a rota.

**CUS-421** An SRE route may not take a CRE team's incidents. Only SRE groups can go to a
default rota, and the rota must be an active SRE rota. The team must be one of that family's
teams in the Team Schedule.

**CUS-422** The service shall let an allowed person delete a route.

### Ladder values

**CUS-430** The service shall let an allowed person save ladder values: each is checked against
its own limits (for example, a time interval within a set range), and the set is saved
**together or not at all**, so a refusal changes nothing.

**CUS-431** The service shall let an allowed person delete a saved value, which makes that value
fall back to the one in the notification service's own file.

### What the notification service uses

**CUS-440** The notification service shall be able to read the enabled rooms (with their
addresses opened), the enabled routes and the saved values. Only an internal **service
credential** may read this. A person's token is refused. If a list of allowed clients is
configured, only those clients may read it.

**CUS-441** A room whose saved address cannot be opened shall be left out of that read and
logged, so the ladder keeps using the file's room for it.

**CUS-442** The notification service shall report what it loaded (its mode: off, shadow or
database; the revision; and a summary of at most 32 KB), and the settings page shall show it
as "running" next to what is "saved". A report with an unknown mode or a negative revision is
refused.

### Stopping calls by hand

**CUS-443** The service shall let an allowed person stop a call chain that is ringing now: a
case's, an incident's (with its specialist pages), an SME Git issue's or an alert email rule's.
The portal admin, the CRE head and the CS head may stop any of them. A case's calls (CRE) may
also be stopped by a CRE rota admin or the Americas Team Lead (who covers CRE at night), an
incident's (SRE) by an SRE rota admin, and a Git issue's or an alert email's by any CRE, SRE or
SME rota admin. Anyone else is refused, other team leads included, and so is a rota admin of the
other family.

**CUS-444** A stop shall carry a reason of 3 to 500 characters. The target is checked first (a
case or incident id, `owner/repository#number` for a Git issue, a rule name for an alert email),
so a wrong one is refused before anything is saved.

**CUS-445** Every stop shall be saved (what, why, who, when) before it is sent to the
notification service. A stop that could not be sent stays saved without a sent time, and the
person is told it failed.

**CUS-446** Only the chain running at the time stops. A later event starts a new chain as usual.
The event names the person by name only, never by email.

**CUS-447** The portal shall be able to ask whether the person may stop calls of a given kind
(case, incident, Git issue, alert email, or any), so it shows the Call alerts tab only to them.
A stop starts with the reason "False alarm", which the person may change.

### Seeing the call chain

**CUS-448** The service shall keep the latest state of each case and incident call chain, as the
notification service reports it: the level being called, who each level calls, when, how each
call went, and how the chain ended. Only an internal service may report it; names only, never an
email. A report older than the stored one, or for a chain that already ended, does not change
its status, its end or its snapshot, with one exception: how a call went only moves forward. A
call shown called, posted or failed is never shown scheduled or cancelled again, and a late report
that a call went out is kept even on an ended chain. A new chain for the same record and ladder
marks the running one replaced.

**CUS-449** The portal shall show a record's chains (newest first, at most 10) only to the people
who may stop that record's calls (CUS-443); anyone else is refused. They see every ladder that
called for it: an S0 case's CRE and SRE chains are both shown in full, the older ones folded below.

## 4. Public holidays

**CUS-450** The service shall keep a local copy of public holidays by country and date, and the
Team Schedule shall read only that copy.

**CUS-451** A person's holidays shall be those of their own **country**: the one recorded for them
by the employee service, otherwise their team's country (India for the India team, Sri Lanka for
every other team). Each answer shows which country was used and where it came from.

**CUS-452** The service shall let an internal person ask for the holidays of a list of people over
a window. The list is required, has at most **500** people, and every id must be a valid user id.
The answer lists each person's holidays by date, then person.

**CUS-453** The service shall refresh the copy: it looks up each person's country, then reads the
current and next year's holidays for every country in use (Sri Lanka always, India when an India
team exists, and any country a person has recorded).

**CUS-454** A refresh shall be safe to repeat. If the calendar fails or returns nothing for a
country and year, the days already stored are kept. If a person's country cannot be looked up,
their stored country, or their team's, is kept.

**CUS-455** A refresh requested by route shall start in the background and be acknowledged at
once, saying it started and what the last finished run was. Only one refresh runs at a time;
asking for another while one is running is refused as a conflict. A background run is cut off after
ten minutes.

**CUS-456** A refresh may be requested only by an internal **service credential**, never by a
person.

**CUS-457** When the calendar service or the employee service is configured, the service shall
refresh daily on its own, starting two minutes after it starts. With neither configured, no
refresh runs and the Team Schedule shows only the holidays already stored.

**CUS-458** After a successful refresh, and after each holiday added or removed by hand, CRE
members shall have the **Public holiday** tag placed on every coming weekday holiday of their
country, however far ahead (up to two years), so the roster shows it as soon as it is stored. A
past day is never tagged. The tag takes the day off the timesheet and the member off the rota until
a lead removes it; leave marked over the day replaces it. A tag nobody touched goes away again
when its holiday is no longer the person's (their country changed, or they left CRE), and their
own country's holiday is tagged instead. (A holiday is not leave and moves no shift by itself.)

**CUS-459** A portal admin or a rota admin of any family shall be able to add a holiday by hand
(country, date, name; a day already stored takes the new name) and to remove any stored day. Leads
and Rota Managers may not, because a holiday is shared by every family. The Team Schedule marks each
stored holiday's day on its header, and offers the same add and remove on a day's header in edit
mode, as well as in Rota Settings.

**CUS-460** A stored day shall be either a **public holiday** or the company's **year-end
vacation** (the break of up to two weeks at the end of December). A year-end vacation day is placed,
removed and taken off the timesheet and the rota exactly as a public holiday is, but with the
**Year-end vacation** (YE-VAC) tag instead of PH, and its days get no reminder notice. Each kind
has its own colour (PH orange, YE-VAC teal), the same on the tag, the day header and the dialog. Changing a
day's kind takes away the other kind's tags nobody touched and places the new one; a member a lead
made available stays available. A holiday list added with no kind (Rota Settings) renames a vacation
day and leaves it one. The day header's
dialog marks a year-end vacation over a range of days in one go (at most 31 days from the first to
the last, which the service also refuses past), clears a whole vacation in one go too (the unbroken
days with the same name around the day; a day that has become a public holiday meanwhile is left as it is),
stays open after a clear, suggests the names already stored
for the country, and names who added a day by their name, never their email.

## 5. Health checks (moved)

The liveness and database health checks are an operator requirement and are described once, in
[platform-and-operations.md](platform-and-operations.md) (section 8, PLT-070 to PLT-074).

## 6. What is not covered

There is no feature in this service for muting or suppressing alerts. Alert **mute rules** are
not part of what the service does today.

## 7. Open questions

1. **Case alert settings check roles inside this service.** A CSM admin is recognised by a role
   in the person's token, matched against this service's own list of admin roles, and the other
   managers from stored roles. If that list is unset or differs from the portal's, a genuine
   admin is refused. The portal banners and the de-escalator list instead trust the CSM portal
   backend and the person it forwards. Should the alert settings follow the same rule?
2. **A saved webhook address is stored as plain text** in the database. The notes accept that
   anyone who can read the database can read the addresses. Is that acceptable?
3. **Only two countries have a fallback.** A person with no recorded country and not on the
   India team is treated as Sri Lanka. Confirm that is right for people in other countries.

## 8. Where this is implemented

| Area | Where (entity-service) |
|---|---|
| Alert settings rules, access, validation | `internal/service/case_alert_settings_service.go`, `internal/service/case_alert_ladder_values.go`, `internal/service/case_alert_webhook.go` |
| Alert settings storage | `internal/repository/case_alert_settings_repo.go` |
| Alert settings routes | `GET/PUT/DELETE /team-schedule/case-alerts/settings/...` (rooms, webhook, test, routes, values, runtime, applied) |
| Alert settings tables | migrations `0233`, `0237`, `0238`, `0243`, `0244` |
| Public holidays | `internal/service/public_holiday_service.go`, `internal/holidays/`, `internal/service/holiday_availability_service.go` |
| Holiday routes | `POST /team-schedule/public-holidays/search`, `POST /team-schedule/public-holidays/refresh`, `GET`/`POST /team-schedule/public-holidays`, `DELETE /team-schedule/public-holidays/{country}/{date}` |
| Holiday settings | `HOLIDAY_CALENDAR_*`, `HR_ENTITY_*` (set together or not at all) |
| Existing spec | [../specs/team-schedule.md](../specs/team-schedule.md) |
| Stopping calls by hand | `internal/service/call_alert_stop_service.go`, `internal/repository/call_alert_stop_repo.go`, `GET /call-alert-stops/permission`, `POST /call-alert-stops`, migration `0325` |
| Seeing the call chain | `internal/service/call_alert_chain_service.go`, `internal/repository/call_alert_chain_repo.go`, `PUT /call-alert-chains/{chainId}`, `GET /call-alert-chains`, migration `0326` |
| Tests | `case_alert_*_test.go`, `public_holiday_service_test.go`, `call_alert_stop_service_test.go`, `call_alert_chain_service_test.go` |
