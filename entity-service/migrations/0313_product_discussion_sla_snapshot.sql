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

-- Daily SLA snapshot of the open product discussions: the history behind the
-- product-lead dashboard's trend and sparklines. One row per open discussion per
-- Asia/Kolkata calendar day, written by POST /product-work-items/sla-snapshots and
-- pruned by the same route (400 days). The product is not stored: it is resolved at
-- read time from the discussion's current link. status is the effective state (the
-- normalised board status, with a GitHub reopen applied). priority is the stored priority;
-- whether it is a tier is decided at read time. The bucket names are the dashboard's
-- (violated, atRisk, onTrack, paused, finished, none).
--
-- The primary key starts with snapshot_date, so it also serves the date-range reads.
CREATE TABLE IF NOT EXISTS product_discussion_sla_snapshot (
    snapshot_date          date        NOT NULL,
    work_item_id           uuid        NOT NULL REFERENCES work_item(id) ON DELETE CASCADE,
    priority               text,
    status                 text,
    waits_on               text        NOT NULL DEFAULT '',
    acknowledgement_bucket text        NOT NULL,
    resolution_bucket      text        NOT NULL,
    on_product_side        boolean     NOT NULL,
    created_on             timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (snapshot_date, work_item_id)
);

-- Not audited: the rows are a derived daily record, rewritten by every snapshot run and
-- pruned by age; the facts they summarise are audited on their own tables.
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM audit_config
                    WHERE schema_name = current_schema() AND table_name = 'product_discussion_sla_snapshot') THEN
        PERFORM exclude_from_audit(current_schema(), 'product_discussion_sla_snapshot',
            'derived daily record rewritten by every snapshot run and pruned by age; the underlying facts are audited on their own tables');
    END IF;
END $$;
