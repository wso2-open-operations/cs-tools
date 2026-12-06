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

-- ABT case alert spaces: Google Chat spaces that get one CRE ABT's cases, or
-- every ABT's, set in Alert Settings, CRE. csm-notification-service reads them
-- (GET /team-schedule/abt-alerts/runtime) and posts one card per matching
-- space. An ABT may have any number of spaces.
--
--   abt_alert_rule          the space; audited (0295).
--   abt_alert_rule_option   one row per alert the space takes, with its own
--                           severities (cases only) and SLA levels; audited.
--   abt_alert_rule_webhook  the URL, stored as saved like paging_chat_secret
--                           since 0237; never audited, never returned to a
--                           browser.
-- The ABT is referenced by key, as paging_chat_room does: team rows are written
-- by the ServiceNow sync, and a key is what stays put. NULL is every ABT,
-- resolved when the alert service reads the spaces, so a new ABT is included.
-- An ABT that goes takes its spaces with it.

BEGIN;
SET LOCAL lock_timeout = '5s';

CREATE TABLE IF NOT EXISTS abt_alert_rule (
    id               UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    created_on       TIMESTAMPTZ  NOT NULL DEFAULT now(),
    updated_on       TIMESTAMPTZ  NOT NULL DEFAULT now(),
    created_by       VARCHAR(255) NOT NULL DEFAULT audit_actor(),
    updated_by       VARCHAR(255) NOT NULL,
    -- NULL is every CRE ABT.
    team_key         VARCHAR(64)  NULL REFERENCES team(key) ON UPDATE CASCADE ON DELETE CASCADE,
    webhook_hint     VARCHAR(64)  NULL,
    webhook_set_at   TIMESTAMPTZ  NULL,
    webhook_set_by   VARCHAR(255) NULL,
    last_test_at     TIMESTAMPTZ  NULL,
    last_test_status VARCHAR(20)  NULL,
    CONSTRAINT abt_alert_rule_last_test_status_check CHECK (
        last_test_status IS NULL OR last_test_status IN ('delivered', 'failed'))
);
COMMENT ON TABLE abt_alert_rule IS
    'ABT case alert spaces, set in the Team Schedule''s Alert Settings (CRE); read by csm-notification-service.';

-- Who added or last changed an option is the row's own columns (the audit log
-- records no inserts, 0304): created_* by default, updated_* by csm_stamp_update.
CREATE TABLE IF NOT EXISTS abt_alert_rule_option (
    rule_id     UUID  NOT NULL REFERENCES abt_alert_rule(id) ON DELETE CASCADE,
    kind        TEXT  NOT NULL,
    created_on  TIMESTAMPTZ  NOT NULL DEFAULT now(),
    created_by  VARCHAR(255) NOT NULL DEFAULT audit_actor(),
    updated_on  TIMESTAMPTZ  NULL,
    updated_by  VARCHAR(255) NULL,
    -- Empty means every severity. Only case alerts have severities.
    severities  TEXT[] NOT NULL DEFAULT '{}',
    -- The SLA checkpoints (percent of a clock) an SLA alert posts at.
    sla_levels  INT[]  NOT NULL DEFAULT '{}',
    PRIMARY KEY (rule_id, kind),
    CONSTRAINT abt_alert_rule_option_kind_check CHECK (kind IN (
        'case_new', 'case_wow', 'case_severity_changed', 'case_sla',
        'security_report_new', 'security_report_wow', 'security_report_sla',
        'escalation')),
    CONSTRAINT abt_alert_rule_option_severities_check CHECK (
        severities <@ ARRAY['S0', 'S1', 'S2', 'S3', 'S4']::TEXT[]
        AND (kind LIKE 'case\_%' OR cardinality(severities) = 0)),
    CONSTRAINT abt_alert_rule_option_sla_levels_check CHECK (
        sla_levels <@ ARRAY[50, 75, 100]
        AND (kind LIKE '%\_sla') = (cardinality(sla_levels) > 0))
);
COMMENT ON TABLE abt_alert_rule_option IS
    'The alerts an abt_alert_rule space takes, each with its severities and SLA levels.';

DROP TRIGGER IF EXISTS csm_stamp_update ON abt_alert_rule_option;
CREATE TRIGGER csm_stamp_update BEFORE UPDATE ON abt_alert_rule_option
    FOR EACH ROW EXECUTE FUNCTION audit_stamp_update();

CREATE TABLE IF NOT EXISTS abt_alert_rule_webhook (
    rule_id      UUID         PRIMARY KEY REFERENCES abt_alert_rule(id) ON DELETE CASCADE,
    webhook_url  TEXT         NOT NULL,
    set_at       TIMESTAMPTZ  NOT NULL DEFAULT now(),
    set_by       VARCHAR(255) NOT NULL,
    CONSTRAINT abt_alert_rule_webhook_url_check CHECK (length(webhook_url) BETWEEN 1 AND 2048)
);
COMMENT ON TABLE abt_alert_rule_webhook IS
    'Webhook URL of an abt_alert_rule. Never audited, never returned to a browser.';

-- Audit the space and its options, never the webhook table. Each only while
-- the table has no audit_config row, so a re-run keeps what an admin chose
-- since (a table turned off, or the webhook table turned on with its URL
-- excluded, 0345). Skipped where the audit functions (0295) are absent, as
-- 0345's step is.
DO $$
DECLARE
    t TEXT;
BEGIN
    IF to_regprocedure('register_audit(text, text, text[], text[], text[])') IS NULL
       OR to_regprocedure('exclude_from_audit(text, text, text)') IS NULL THEN
        RETURN;
    END IF;
    FOREACH t IN ARRAY ARRAY['abt_alert_rule', 'abt_alert_rule_option'] LOOP
        IF NOT EXISTS (SELECT 1 FROM audit_config
                        WHERE schema_name = current_schema() AND table_name = t) THEN
            PERFORM register_audit(current_schema(), t, NULL, '{}', '{}');
        END IF;
    END LOOP;
    IF NOT EXISTS (SELECT 1 FROM audit_config
                    WHERE schema_name = current_schema() AND table_name = 'abt_alert_rule_webhook') THEN
        PERFORM exclude_from_audit(current_schema(), 'abt_alert_rule_webhook',
            'holds a Google Chat webhook URL, a credential; webhook_set_at/by on abt_alert_rule record each change');
    END IF;
END $$;

COMMIT;
