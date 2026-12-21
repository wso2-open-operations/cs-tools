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

-- Monthly active users (MAU) of each WSO2 Cloud organization: how many
-- different people used the WSO2 Cloud console for that org in a calendar month
-- (UTC). csm-scheduled-tasks' wso2_cloud_mau job counts them from Moesif once a
-- day, for the current month so far and the previous month, and posts the
-- counts here. Only counts are stored: no user id, name or email.
--
-- org_id is Moesif's company id, which is the WSO2 Cloud organization's id,
-- stored lower-cased. month is the first day of the month.
--
-- wso2_cloud_mau_month records every month the job has computed, so a month in
-- which an org had no activity reads as 0 rather than unknown.
--
-- Not synced from an external system. No RLS: the routes are internal (reads) and
-- service-only (writes). Re-runnable.

-- Not audited: the rows are counts the nightly job recomputes and overwrites, not
-- anyone's edits. Excluded before the tables are created, so the audit log's
-- new-table warning (which fires as each CREATE TABLE ends) has nothing to report;
-- exclude_from_audit only records the decision and accepts a table not created yet.
-- Skipped where the audit log is not installed.
DO $$
BEGIN
    IF to_regprocedure('exclude_from_audit(text, text, text)') IS NOT NULL THEN
        PERFORM exclude_from_audit(current_schema(), 'wso2_cloud_org_mau',
            'derived counts recomputed and overwritten by the nightly wso2_cloud_mau job; no user edits');
        PERFORM exclude_from_audit(current_schema(), 'wso2_cloud_mau_month',
            'record of the months the nightly wso2_cloud_mau job has computed; no user edits');
    END IF;
END $$;

CREATE TABLE IF NOT EXISTS wso2_cloud_org_mau (
    org_id       VARCHAR(100) NOT NULL,
    month        DATE         NOT NULL,
    active_users INTEGER      NOT NULL,
    computed_at  TIMESTAMPTZ  NOT NULL,
    PRIMARY KEY (org_id, month),
    CONSTRAINT ck_wso2_cloud_org_mau_month CHECK (EXTRACT(DAY FROM month) = 1),
    CONSTRAINT ck_wso2_cloud_org_mau_users CHECK (active_users >= 0),
    CONSTRAINT ck_wso2_cloud_org_mau_org CHECK (org_id <> '' AND org_id = LOWER(org_id))
);

CREATE TABLE IF NOT EXISTS wso2_cloud_mau_month (
    month       DATE        PRIMARY KEY,
    computed_at TIMESTAMPTZ NOT NULL,
    CONSTRAINT ck_wso2_cloud_mau_month_month CHECK (EXTRACT(DAY FROM month) = 1)
);
