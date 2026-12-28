# Data source and scheduled-task runs — requirements

**Status:** describes what the service does today, not what anyone planned. Items marked
**Confirm** are things the code does that a product owner should check are intended; they
are collected in section 5.

**Audience:** product owners, CS leads, QA, operators and engineers new to the service.

Related: [event-publishing.md](event-publishing.md), [salesforce-ingest.md](salesforce-ingest.md),
[platform-and-operations.md](platform-and-operations.md) (the settings).

---

## 1. Purpose

The CSM database (PostgreSQL) is the only data source. The earlier legacy and dual-write modes
were removed; the `DATA_SOURCE`, `SLA_DATA_SOURCE` and `PRODUCT_CONSUMPTION_DATA_READ_MODE`
settings no longer exist, and a value left in the environment is ignored. This document says what
that guarantees. It also describes the **scheduled-task run record**, which lets a separate task
runner claim, retry and clear periodic jobs safely.

## 2. Data source

**INT-300** The CSM database shall be the system of record for every read and write of the
entities the service owns. No legacy case system is called for them. This does not cover external
integrations: the Salesforce ingest still reads from Salesforce (through the sales entity service)
before it writes to the database.

**INT-301** The database settings (user, password and name) are required. If any is missing the
service shall refuse to start, naming it.

**INT-302** Features that exist only in the new platform (team schedules, the event queue,
scheduled-task runs, SLA status, failure records and similar) shall be stored in the database,
like everything else.

**INT-303** SLA reads, including the SLA tab and the SLA filters, shall always use the database.

## 3. Scheduled-task runs

A separate task runner runs periodic jobs (reminders, sweeps, clean-up). Several copies of the
runner, or a retry after a crash, must not run the same job twice for the same period. The
service stores one **run record** per (job name, period) and decides, atomically, whether a job
may run now.

**INT-330** The service shall keep one run record per job name and period, with: the number of
attempts, the last error, when to retry, when it first and last ran, and when it succeeded or was
superseded. Status shall never be stored; it is read from which of those dates is set: succeeded
(done for this period, for good), superseded (abandoned because the next period came due first),
or failed/open (eligible for another try once its retry time has passed).

**INT-331** The runner shall **claim** a job by giving a job name and a period. A job name and a
period are both required. The answer shall say whether it may run now, together with the record
either way.
- A period the job has not seen before: any other still-open record for the same job is marked
  superseded, a new record is created, and the job is allowed.
- A record that has already succeeded or been superseded, or whose retry time is still in the
  future: not allowed, the record is returned unchanged.
- A record that is still open and whose retry time has arrived, or that looks like an orphaned
  claim (the runner crashed): the attempt count goes up and the job is allowed.
*Check:* claim the same job and period twice at once; exactly one is allowed.

**INT-332** Claims for the same job name, even for two different new periods, shall be handled
one at a time, so there is never more than one open record for a job.

**INT-333** A claim with no retry time that has been open longer than a limit shall count as
orphaned and be reclaimable. The limit is chosen by the runner (seconds), defaulting to one hour.

**INT-334** The runner shall report the outcome of an attempt, giving the attempt count it was
handed:
- **succeeded:** the record is marked done and its error and retry time cleared;
- **failed:** needs an error message and a retry time; the record stays open and eligible for
  another try or for being superseded by the next period.
An attempt count below one, a missing error or retry time on a failure, or any other status shall
be refused.

**INT-335** An outcome report shall be accepted only if the record is still open **and** the
reported attempt count still matches. A runner that stalled and was reclaimed by another therefore
cannot overwrite the newer attempt; its report is refused as "not found or no longer active".
This does **not** make a job run exactly once: a runner that is still working when its claim goes
stale can be overtaken by a second attempt, and both may perform the work. Jobs must therefore
tolerate duplicate effects.

**INT-336** The service shall list run records, optionally only failed, succeeded or superseded
ones. Any other filter shall be refused. The list is not paged, and is meant for monitoring, not
for the runner's own decisions.

**INT-337** The service shall delete finished records older than a given time on request (the
time must be a valid RFC 3339 timestamp, else refused). The age is measured from when the record
succeeded or was superseded, not from when it was created. A record that is still open is never
deleted, however old, because it is an unresolved problem. The runner calls this daily.

**INT-338** A job that is removed from the runner while it still has an open failed record leaves
that record behind forever; nothing clears it automatically. (**Confirm**, see 5.1.)

**INT-339** The service does not check which caller uses the run-record actions. (**Confirm**, see 5.2.)

## 4. Work only a service may trigger

**INT-340** The work the runner drives against this service that writes to many records or
sends email shall be available only to a service credential, never to a person's token. A call
with a user token, even an internal user's, is refused. These are the daily project reopen check
(see salesforce-ingest.md), the public-holiday refresh, and the holiday-reminder "what is due"
and "record that it was sent" actions (see team-schedule.md).

## 5. Open questions for the product owner

1. **Retired jobs leave records behind.** Removing a job from the runner needs a manual clean-up.
2. **No caller check on run records.** Any caller that reaches the service can claim, report or
   delete runs. Only the gateway protects them.

## 6. Where this is implemented

| Area | Where (entity-service) |
|---|---|
| Start-up checks | `internal/config/config.go`, `cmd/api/main.go` |
| Scheduled-task runs | `internal/handler/scheduled_task_run_handler.go`, `internal/service/scheduled_task_run_service.go`, `internal/repository/scheduled_task_run_repo.go` |
| Service-only guard | `internal/server/internal_only.go` |
| Routes | `POST /scheduled-tasks/attempts`, `PATCH /scheduled-tasks/attempts/{id}`, `GET /scheduled-tasks/attempts`, `DELETE /scheduled-tasks/attempts` |
| Migrations | scheduled task run table (`0108`) |
| Settings | `DB_*` |
| Tests | `scheduled_task_run_*_test.go`, `config_test.go` |
