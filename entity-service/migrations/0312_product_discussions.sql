-- Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
--
-- WSO2 LLC. licenses this file to you under the Apache License,
-- Version 2.0 (the "License"); you may not use this file except
-- in compliance with the License.
-- You may obtain a copy of the License at
--
-- http://www.apache.org/licenses/LICENSE-2.0
--
-- Unless required by applicable law or agreed to in writing,
-- software distributed under the License is distributed on an
-- "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
-- KIND, either express or implied.  See the License for the
-- specific language governing permissions and limitations
-- under the License.

-- Product Discussions: internal work items, each backed by one GitHub issue in a
-- product team's repository, linked to the support case(s) they were raised from,
-- and mirrored from GitHub. The mirror is thin: CSM stores the issue's state, board
-- column and timings, not the bodies of its GitHub comments.
--
--   product_discussion           Extension of work_item (shared primary key, like
--                                change_request). The work item carries number
--                                (PD...), subject, project_id and the activity.
--   github_issue_link            The GitHub issue behind a work item, and the
--                                state last read from it. Deliberately NOT
--                                work_item.github_issue_number / github_owner /
--                                github_repository: setting those arms
--                                trg_github_outbound_comment (0206), which would
--                                forward every comment to that repository.
--   work_item_link               A typed edge between two work items. Only
--                                'AFFECTS' for now; extend the CHECK to add a kind.
--   work_item_status_event       One row per status change, for the history and
--                                for who-is-waiting-on-whom timings. dedupe_key
--                                makes a replayed webhook or reconcile a no-op.
--   board_status_map             One global map from a project board column to
--                                the normalised status.
--   work_item_creation_request   Idempotency for the create endpoint.
--   case_tag_automation          The case tags the system added by itself.
--   github_command               The outbound command queue (write-back to GitHub).
--   product_discussion_sync_state  Markers of what the sync already reported.
--
-- It also adds the PRODUCT_DISCUSSION number series, the
-- sla_policy.applies_to tag with the default product discussion SLA policies,
-- columns on product_repo_mapping, and the audit registrations. Row-level
-- security is in 100030_product_discussions_rls.sql.
--
-- Vocabularies are CHECK constraints, not Postgres enums, so adding a value is an
-- ordinary migration. Additive and idempotent: safe to re-run. The work item type
-- itself is added by 0311_work_item_type_add_product_discussion.sql.

-- The seeds below write to tables that are under row-level security once the RLS
-- file has run, so a re-run must act as an internal session (as 0254 and 0292 do).
SELECT set_config('app.is_internal', 'true', false);

-- Number series. next_work_item_number('PRODUCT_DISCUSSION') -> 'PD0000001'.
CREATE SEQUENCE IF NOT EXISTS pd_number_seq START 1;

INSERT INTO number_series (series, digits, sequence_name) VALUES
    ('PD', 7, 'pd_number_seq')
ON CONFLICT (series) DO NOTHING;

-- Redefined from 0180 (the latest definition) with one added line; every other
-- type maps to the series it did before.
CREATE OR REPLACE FUNCTION work_item_number_series(p_type work_item_type_enum)
RETURNS TEXT AS $$
    SELECT CASE p_type
        WHEN 'CASE'                     THEN 'CS'
        WHEN 'SERVICE_REQUEST'          THEN 'CS'
        WHEN 'SECURITY_REPORT_ANALYSIS' THEN 'CS'
        WHEN 'ANNOUNCEMENT'             THEN 'CS'
        WHEN 'ENGAGEMENT'               THEN 'CS'
        WHEN 'INCIDENT'                 THEN 'INC'
        WHEN 'PROBLEM'                  THEN 'PRB'
        WHEN 'CHANGE_REQUEST'           THEN 'CHG'
        WHEN 'INCIDENT_TASK'            THEN 'TASK'
        WHEN 'CHANGE_TASK'              THEN 'CTASK'
        WHEN 'PROBLEM_TASK'             THEN 'PTASK'
        WHEN 'INCIDENT_ALERT_TASK'      THEN 'ICT'
        WHEN 'CONVERSATION'             THEN 'CHAT'
        WHEN 'PRODUCT_DISCUSSION'       THEN 'PD'
    END;
$$ LANGUAGE sql IMMUTABLE PARALLEL SAFE;

CREATE TABLE IF NOT EXISTS product_discussion (
    id                UUID         PRIMARY KEY REFERENCES work_item(id) ON DELETE CASCADE,
    priority          VARCHAR(50),
    category          VARCHAR(100),
    opened_by_user_id UUID         REFERENCES "user"(id) ON DELETE SET NULL,
    opened_by_email   VARCHAR(255),
    abt_team          VARCHAR(255),
    public_issue_url  TEXT
);

CREATE TABLE IF NOT EXISTS github_issue_link (
    work_item_id         UUID         PRIMARY KEY REFERENCES work_item(id) ON DELETE CASCADE,
    owner                VARCHAR(255) NOT NULL,
    repository           VARCHAR(255) NOT NULL,
    issue_number         INTEGER      NOT NULL CHECK (issue_number > 0),
    node_id              TEXT,
    html_url             TEXT,
    github_state         VARCHAR(10)  NOT NULL DEFAULT 'OPEN' CHECK (github_state IN ('OPEN', 'CLOSED')),
    state_reason         VARCHAR(50),
    -- The project board column as GitHub spells it, and the normalised status
    -- it maps to (board_status_map). NULL: the issue is not on the board.
    board_status_raw     TEXT,
    board_status         VARCHAR(30)  CHECK (board_status IN
        ('OPEN', 'IN_PROGRESS', 'WAITING_ON_PRODUCT_TEAM', 'WAITING_ON_CS', 'REOPENED', 'RESOLVED', 'CLOSED', 'OTHER')),
    board_item_id        TEXT,
    board_project_number INTEGER,
    labels               JSONB        NOT NULL DEFAULT '[]'::jsonb CHECK (jsonb_typeof(labels) = 'array'),
    github_created_on    TIMESTAMPTZ,
    github_updated_on    TIMESTAMPTZ,
    github_closed_on     TIMESTAMPTZ,
    last_synced_on       TIMESTAMPTZ,
    -- ACTIVE: readable. INACCESSIBLE: the app can no longer read it (deleted,
    -- transferred out, permission lost). Extend the CHECK to add a state.
    link_state           VARCHAR(20)  NOT NULL DEFAULT 'ACTIVE'
                         CHECK (link_state IN ('ACTIVE', 'INACCESSIBLE', 'DELETED', 'TRANSFERRED')),
    -- Timings read from GitHub: the first response by someone other than the
    -- portal's own accounts, when the issue's content last changed, and when its
    -- status history was last checked. NULL = not yet seen / never checked.
    first_response_on    TIMESTAMPTZ  NULL,
    first_response_by    TEXT         NULL,
    content_changed_on   TIMESTAMPTZ  NULL,
    status_history_checked_on TIMESTAMPTZ NULL,
    first_response_checked_on TIMESTAMPTZ NULL,
    created_on           TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_on           TIMESTAMPTZ  NOT NULL DEFAULT NOW()
);

-- One work item per GitHub issue; GitHub treats owner and repository names as
-- case-insensitive.
CREATE UNIQUE INDEX IF NOT EXISTS github_issue_link_issue_key
    ON github_issue_link (lower(owner), lower(repository), issue_number);
CREATE UNIQUE INDEX IF NOT EXISTS github_issue_link_node_id_key
    ON github_issue_link (node_id);

CREATE TABLE IF NOT EXISTS work_item_link (
    id         UUID        PRIMARY KEY DEFAULT uuidv7(),
    from_id    UUID        NOT NULL REFERENCES work_item(id) ON DELETE CASCADE,
    to_id      UUID        NOT NULL REFERENCES work_item(id) ON DELETE CASCADE,
    kind       VARCHAR(30) NOT NULL CHECK (kind IN ('AFFECTS')),
    source     VARCHAR(30) NOT NULL CHECK (source IN ('CREATION', 'MANUAL', 'BACKFILL')),
    is_active  BOOLEAN     NOT NULL DEFAULT true,
    created_on TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    created_by TEXT        NOT NULL,
    updated_on TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_by TEXT        NOT NULL,
    CONSTRAINT work_item_link_not_self CHECK (from_id <> to_id)
);

-- A product discussion can affect many cases (one GitHub issue reported by several
-- customers): at most one live AFFECTS link per (from, to) pair. Replacing a link
-- deactivates the old row (history stays) and adds a new one.
CREATE UNIQUE INDEX IF NOT EXISTS work_item_link_one_active_affects_per_case_key
    ON work_item_link (from_id, to_id) WHERE kind = 'AFFECTS' AND is_active;
CREATE INDEX IF NOT EXISTS idx_work_item_link_to_id ON work_item_link (to_id);

CREATE TABLE IF NOT EXISTS work_item_status_event (
    id           UUID         PRIMARY KEY DEFAULT uuidv7(),
    work_item_id UUID         NOT NULL REFERENCES work_item(id) ON DELETE CASCADE,
    from_status  VARCHAR(30)  CHECK (from_status IN
        ('OPEN', 'IN_PROGRESS', 'WAITING_ON_PRODUCT_TEAM', 'WAITING_ON_CS', 'REOPENED', 'RESOLVED', 'CLOSED', 'OTHER')),
    to_status    VARCHAR(30)  NOT NULL CHECK (to_status IN
        ('OPEN', 'IN_PROGRESS', 'WAITING_ON_PRODUCT_TEAM', 'WAITING_ON_CS', 'REOPENED', 'RESOLVED', 'CLOSED', 'OTHER')),
    waits_on     VARCHAR(20)  NOT NULL CHECK (waits_on IN ('CS', 'PRODUCT_TEAM', 'CUSTOMER', 'NOBODY')),
    occurred_on  TIMESTAMPTZ  NOT NULL,
    actor        TEXT,
    source       VARCHAR(20)  NOT NULL CHECK (source IN ('WEBHOOK', 'RECONCILE', 'BACKFILL', 'PORTAL')),
    -- Same key, same event: a replayed delivery or a reconcile pass inserts nothing.
    dedupe_key   TEXT         NOT NULL,
    raw_status   TEXT,
    created_on   TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    CONSTRAINT work_item_status_event_dedupe_key UNIQUE (dedupe_key)
);

CREATE INDEX IF NOT EXISTS idx_work_item_status_event_work_item_occurred
    ON work_item_status_event (work_item_id, occurred_on);

CREATE TABLE IF NOT EXISTS board_status_map (
    id                UUID        PRIMARY KEY DEFAULT uuidv7(),
    raw_status        TEXT        NOT NULL CHECK (btrim(raw_status) <> ''),
    normalized_status VARCHAR(30) NOT NULL CHECK (normalized_status IN
        ('OPEN', 'IN_PROGRESS', 'WAITING_ON_PRODUCT_TEAM', 'WAITING_ON_CS', 'REOPENED', 'RESOLVED', 'CLOSED', 'OTHER')),
    waits_on          VARCHAR(20) NOT NULL CHECK (waits_on IN ('CS', 'PRODUCT_TEAM', 'CUSTOMER', 'NOBODY')),
    -- false: the clock stops while the issue sits in this column.
    accrues_sla       BOOLEAN     NOT NULL,
    is_terminal       BOOLEAN     NOT NULL DEFAULT false,
    created_on        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_on        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Looked up by lower(btrim(raw_status)); a column name unknown to the map is
-- OTHER, and accrues, in code.
CREATE UNIQUE INDEX IF NOT EXISTS board_status_map_raw_status_key
    ON board_status_map (lower(btrim(raw_status)));

INSERT INTO board_status_map (raw_status, normalized_status, waits_on, accrues_sla, is_terminal) VALUES
    ('Open',        'OPEN',                    'PRODUCT_TEAM', true,  false),
    ('In Progress', 'IN_PROGRESS',             'PRODUCT_TEAM', true,  false),
    ('WOW',         'WAITING_ON_PRODUCT_TEAM', 'PRODUCT_TEAM', true,  false),
    ('WOC',         'WAITING_ON_CS',           'CS',           false, false),
    ('Resolved',    'RESOLVED',                'NOBODY',       false, true),
    ('Reopened',    'REOPENED',                'PRODUCT_TEAM', true,  false)
ON CONFLICT (lower(btrim(raw_status))) DO NOTHING;

-- Idempotency for creating a product discussion. A repeated request with the same
-- (case_id, idempotency_key) returns the first result; if GitHub succeeded but
-- the database write did not, the retry finishes registration from the
-- github_* columns instead of creating a second issue. kind UNTRACKED_PATCH is
-- the option that opens a GitHub issue and creates no work item.
CREATE TABLE IF NOT EXISTS work_item_creation_request (
    id                 UUID         PRIMARY KEY DEFAULT uuidv7(),
    idempotency_key    TEXT         NOT NULL CHECK (btrim(idempotency_key) <> ''),
    case_id            UUID         NOT NULL REFERENCES work_item(id),
    request_hash       TEXT         NOT NULL,
    kind               VARCHAR(30)  NOT NULL CHECK (kind IN ('PRODUCT_DISCUSSION', 'UNTRACKED_PATCH')),
    status             VARCHAR(20)  NOT NULL DEFAULT 'PENDING'
                       CHECK (status IN ('PENDING', 'GITHUB_CREATED', 'COMPLETED', 'FAILED')),
    github_owner       VARCHAR(255),
    github_repository  VARCHAR(255),
    github_issue_number INTEGER,
    github_node_id     TEXT,
    github_html_url    TEXT,
    work_item_id       UUID         REFERENCES work_item(id) ON DELETE SET NULL,
    response           JSONB,
    error              TEXT,
    created_on         TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    created_by         TEXT         NOT NULL,
    updated_on         TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_by         TEXT         NOT NULL,
    CONSTRAINT work_item_creation_request_case_key UNIQUE (case_id, idempotency_key)
);

-- product_repo_mapping (0119): which project board an issue for the product is
-- tracked on, whether the repository is internal (private to WSO2), and the
-- people who lead the product team and receive the product discussion report for
-- that product. lead_emails is set by SQL at deployment (there is no write API);
-- never returned by GET /products/github-repo (that route has no access check),
-- read only by the internal-only report routes.
ALTER TABLE product_repo_mapping ADD COLUMN IF NOT EXISTS board_project_number INTEGER;
ALTER TABLE product_repo_mapping ADD COLUMN IF NOT EXISTS is_internal BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE product_repo_mapping ADD COLUMN IF NOT EXISTS lead_emails TEXT[] NOT NULL DEFAULT '{}';

-- case_tag_automation: the case tags the system added by itself, so the system
-- never removes a tag a person added. One row per (case, tag label). The
-- s_dip rule (internal/service/product_discussion_case_tags.go) inserts a row when it
-- adds s_dip and deletes it when it removes the tag; a tag already on the case
-- when the rule wants it is left unrecorded and stays manual. The row is only
-- the system's claim: the rule also reads the case's current tags, so a row
-- left behind by a person removing the tag is harmless.
CREATE TABLE IF NOT EXISTS case_tag_automation (
    case_id   UUID        NOT NULL REFERENCES work_item(id) ON DELETE CASCADE,
    tag_label TEXT        NOT NULL CHECK (btrim(tag_label) <> ''),
    added_on  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (case_id, tag_label)
);

-- github_command: the outbound command queue (write-back).
--
--   One portal action on a product discussion that must reach GitHub through the
--   engineering entity: a comment, a board move (WOC -> WOW) or closing the issue.
--   The portal writes the row; a worker delivers it and records the outcome here.
--   The stored github_issue_link state is never changed by a command: it moves
--   only when GitHub confirms through the webhook / reconciliation.
--
-- Not registered for audit (the table churns on every delivery attempt). Like every
-- table here the migration grants nothing: the deployment grants the application role.
CREATE TABLE IF NOT EXISTS github_command (
    id               UUID        PRIMARY KEY DEFAULT uuidv7(),
    work_item_id     UUID        NOT NULL REFERENCES work_item(id) ON DELETE CASCADE,
    kind             TEXT        NOT NULL CHECK (kind IN ('ADD_COMMENT', 'SET_BOARD_STATUS', 'SET_STATE')),
    -- ADD_COMMENT {"body": "<exact text sent to GitHub>", "text": "<the user's text>",
    --   "bodySha256": "<hash of body>"}; body and text are removed on delivery;
    -- SET_BOARD_STATUS {"status": "WAITING_ON_PRODUCT_TEAM", "rawStatus": "WOW"};
    -- SET_STATE {"state": "closed", "stateReason": "completed"}.
    payload          JSONB       NOT NULL,
    status           TEXT        NOT NULL DEFAULT 'PENDING'
                     CHECK (status IN ('PENDING', 'DELIVERED', 'FAILED', 'CANCELLED')),
    attempts         INTEGER     NOT NULL DEFAULT 0,
    -- Set by the worker before its first call to the engineering entity and never
    -- reset (not by the retry route): from then on the action may already have
    -- happened on GitHub, so a comment is looked up before it is posted again.
    delivery_attempted BOOLEAN   NOT NULL DEFAULT FALSE,
    next_attempt_on  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- A classification of the failure, never a GitHub response body.
    last_error       TEXT        CHECK (char_length(last_error) <= 300),
    -- Last X-GitHub-Status, else the engineering entity's own status.
    github_status    INTEGER,
    idempotency_key  TEXT,
    -- The caller's email, as the other audit columns.
    requested_by     TEXT        NOT NULL,
    created_on       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_on       TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    delivered_on     TIMESTAMPTZ,
    -- Start of the 24 h retry window; the retry route resets it.
    window_started_on TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- ADD_COMMENT only: the id of the GitHub comment once posted.
    github_comment_id BIGINT     NULL,
    -- What the command expects to find on GitHub (checked before delivery);
    -- NULL = no expectation.
    expected         JSONB       NULL,
    -- Set while a worker holds the command (the claim's lease); NULL otherwise.
    leased_until     TIMESTAMPTZ NULL
);

-- One open move / close per issue; comments may queue up freely.
CREATE UNIQUE INDEX IF NOT EXISTS github_command_one_pending_per_kind_key
    ON github_command (work_item_id, kind)
    WHERE status = 'PENDING' AND kind <> 'ADD_COMMENT';

-- The same Idempotency-Key on the same item is the same command.
CREATE UNIQUE INDEX IF NOT EXISTS github_command_idempotency_key
    ON github_command (work_item_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL;

-- What the worker polls.
CREATE INDEX IF NOT EXISTS idx_github_command_due
    ON github_command (next_attempt_on)
    WHERE status = 'PENDING';

-- The detail view lists an item's commands.
CREATE INDEX IF NOT EXISTS idx_github_command_work_item
    ON github_command (work_item_id, created_on DESC);

-- An item's pending commands, in queue order.
CREATE INDEX IF NOT EXISTS idx_github_command_work_item_pending
    ON github_command (work_item_id, id)
    WHERE status = 'PENDING';

-- sla_policy.applies_to names the policy family a row belongs to. NULL (every
-- other row) keeps the existing behaviour: the case and incident resolvers
-- classify the row by its condition markers. A row tagged 'PRODUCT_DISCUSSION' is
-- selected by that tag alone, and case and incident resolution never see it.
ALTER TABLE sla_policy ADD COLUMN IF NOT EXISTS applies_to TEXT NULL;

ALTER TABLE sla_policy DROP CONSTRAINT IF EXISTS sla_policy_applies_to_check;
ALTER TABLE sla_policy ADD CONSTRAINT sla_policy_applies_to_check
    CHECK (applies_to IS NULL OR applies_to = 'PRODUCT_DISCUSSION');

-- The default SLA policies for product discussions: two clocks per priority, an
-- Acknowledgement (RESPONSE) clock and a Resolution (RESOLUTION) clock.
--
--   Priority  RESPONSE (duration, calendar)              RESOLUTION
--   P0        "Product Discussion P0 Response"  1h  24x7        none
--   P1        "... P1 Acknowledgement"          8h  24x7        "... P1 Resolution"  24h 24x7
--   P2        "... P2 Acknowledgement"          12h 12x5 IST    "... P2 Resolution"  24h 12x5 IST
--   P3        "... P3 Acknowledgement"          12h 12x5 IST    "... P3 Resolution"  60h 12x5 IST
--
-- "CS 24x7" is the wall clock, computed in Go so it can be updated at an event's own
-- time; "CS 12x5 IST" is Monday-Friday 09:00-21:00 Asia/Kolkata.
-- "Acknowledged" is a fact of internal/slacondition (field `acknowledged`): the first
-- comment written on GitHub by a login that is not one of the portal's own accounts.
-- The RESPONSE clock completes at that comment's time, or when the issue is resolved or
-- closed first. The start condition carries `acknowledgedISEMPTY` on purpose:
-- registration is blocked only by an OPEN clock of the same policy, so without it every
-- later recalculation would register a fresh back-dated response clock after the
-- completed one. Both clocks pause while the issue waits on CS (waits_on = CS); every
-- other open status accrues, and a resolved or closed issue stops the clock.
-- A Feature Request has no priority and gets no clock. No priority, or one that is not
-- P0-P3, matches none of them. Conditions are in the neutral predicate grammar of
-- internal/slacondition (source CSM is parsed as written). The policies are tagged
-- applies_to = 'PRODUCT_DISCUSSION', so case and incident resolution never lists them.
--
-- Safe to run again: a policy is inserted only when no row with its name and
-- applies_to exists, and existing rows are never changed.
INSERT INTO sla_policy (
    id, created_on, updated_on, created_by, updated_by, name, is_active, target, duration,
    schedule, retroactive, when_to_cancel, when_to_resume, start_condition, stop_condition,
    pause_condition, source, applies_to)
SELECT gen_random_uuid(), NOW(), NOW(), 'migration-0312', 'migration-0312',
       v.name, TRUE, v.target::sla_policy_target_enum, v.duration::interval,
       v.schedule, TRUE, 'NEVER'::sla_policy_when_to_cancel_enum,
       'PAUSE_CONDITIONS_ARE_NOT_MET'::sla_policy_when_to_resume_enum,
       v.start_condition, v.stop_condition, 'waits_on=CS',
       'CSM'::sla_source_enum, 'PRODUCT_DISCUSSION'
FROM (VALUES
    ('Product Discussion P0 Response',       'RESPONSE',   '1 hours',  'CS 24x7',     'priority=P0^stateNOT INRESOLVED,CLOSED^acknowledgedISEMPTY', 'acknowledgedISNOTEMPTY^ORstateINRESOLVED,CLOSED'),
    ('Product Discussion P1 Acknowledgement', 'RESPONSE',   '8 hours',  'CS 24x7',     'priority=P1^stateNOT INRESOLVED,CLOSED^acknowledgedISEMPTY', 'acknowledgedISNOTEMPTY^ORstateINRESOLVED,CLOSED'),
    ('Product Discussion P2 Acknowledgement', 'RESPONSE',   '12 hours', 'CS 12x5 IST', 'priority=P2^stateNOT INRESOLVED,CLOSED^acknowledgedISEMPTY', 'acknowledgedISNOTEMPTY^ORstateINRESOLVED,CLOSED'),
    ('Product Discussion P3 Acknowledgement', 'RESPONSE',   '12 hours', 'CS 12x5 IST', 'priority=P3^stateNOT INRESOLVED,CLOSED^acknowledgedISEMPTY', 'acknowledgedISNOTEMPTY^ORstateINRESOLVED,CLOSED'),
    ('Product Discussion P1 Resolution',      'RESOLUTION', '24 hours', 'CS 24x7',     'priority=P1^stateNOT INRESOLVED,CLOSED', 'stateINRESOLVED,CLOSED'),
    ('Product Discussion P2 Resolution',      'RESOLUTION', '24 hours', 'CS 12x5 IST', 'priority=P2^stateNOT INRESOLVED,CLOSED', 'stateINRESOLVED,CLOSED'),
    ('Product Discussion P3 Resolution',      'RESOLUTION', '60 hours', 'CS 12x5 IST', 'priority=P3^stateNOT INRESOLVED,CLOSED', 'stateINRESOLVED,CLOSED')
) AS v(name, target, duration, schedule, start_condition, stop_condition)
WHERE NOT EXISTS (
    SELECT 1 FROM sla_policy sp WHERE sp.name = v.name AND sp.applies_to = 'PRODUCT_DISCUSSION'
);

-- Audit (see 0295, 0297): product_discussion as the other work item type tables, and
-- work_item_link, every column recorded. The sync tables (github_issue_link,
-- work_item_status_event, work_item_creation_request, board_status_map) are
-- rewritten by every GitHub sync pass and are not audited.
--
-- A table is registered only when it has no audit_config row yet, so a
-- registration made by hand, or a table an admin turned off with
-- unregister_audit, is left as it is. The sync tables are recorded as excluded,
-- so the new-table warning (0295) does not name them.
DO $$
DECLARE
    t TEXT;
BEGIN
    FOREACH t IN ARRAY ARRAY['product_discussion', 'work_item_link'] LOOP
        IF to_regclass(format('%I.%I', current_schema(), t)) IS NULL THEN
            RAISE NOTICE 'audit: % does not exist in schema %, not registered', t, current_schema();
        ELSIF NOT EXISTS (SELECT 1 FROM audit_config
                           WHERE schema_name = current_schema() AND table_name = t) THEN
            PERFORM register_audit(current_schema(), t, NULL, '{}', '{}');
        END IF;
    END LOOP;
END $$;

-- Small durable markers of the GitHub sync, one row per key: up to when failed and
-- stuck commands were reported ('command_alerts'), and when the links needing
-- attention were last reported ('link_attention'). They make each alert fire once
-- even when a scheduled run is late, repeated or cut short.
CREATE TABLE IF NOT EXISTS product_discussion_sync_state (
    key         TEXT        PRIMARY KEY,
    reported_on TIMESTAMPTZ NOT NULL,
    updated_on  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

DO $$
DECLARE
    t TEXT;
BEGIN
    FOREACH t IN ARRAY ARRAY[
        'github_issue_link', 'work_item_status_event',
        'work_item_creation_request', 'board_status_map',
        'product_discussion_sync_state', 'github_command'
    ] LOOP
        IF to_regclass(format('%I.%I', current_schema(), t)) IS NOT NULL
           AND NOT EXISTS (SELECT 1 FROM audit_config
                            WHERE schema_name = current_schema() AND table_name = t) THEN
            PERFORM exclude_from_audit(current_schema(), t,
                'rewritten by every GitHub sync pass or request retry; product discussion changes are audited on product_discussion and work_item_link');
        END IF;
    END LOOP;
END $$;

-- case_tag_automation is not audited: the row is the rule's bookkeeping; the tag
-- change itself is on work_item_tag and the rule writes a work note for each one.
-- Recorded as excluded so the new-table warning (0295) does not name it.
DO $$
BEGIN
    IF to_regclass(format('%I.%I', current_schema(), 'case_tag_automation')) IS NOT NULL
       AND NOT EXISTS (SELECT 1 FROM audit_config
                        WHERE schema_name = current_schema() AND table_name = 'case_tag_automation') THEN
        PERFORM exclude_from_audit(current_schema(), 'case_tag_automation',
            'the s_dip rule''s record of its own tag adds; tag changes are on work_item_tag and in a work note');
    END IF;
END $$;

-- One GitHub comment belongs to one command: two commands with the same text must
-- never both claim the comment one of them posted.
CREATE UNIQUE INDEX IF NOT EXISTS uq_github_command_github_comment_id
    ON github_command (github_comment_id)
    WHERE github_comment_id IS NOT NULL;

SELECT set_config('app.is_internal', '', false);
