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

-- Project board events held until their issue is known (0315). GitHub does
-- not deliver in order, so a projects_v2_item delivery can arrive before the
-- first issues delivery for its issue. Such an event used to be dropped, and
-- an issue moved to "In Progress" in that window never stopped its calls.
-- Now it is held here, one row per delivery, and applied in arrival order
-- (each still ordered by its own updated_at) when the issue is first
-- recorded, then deleted. The organization webhook sends every board, so
-- most rows are other issues: they are only held, never applied, and a row
-- older than GitHub's redelivery window (3 days) is deleted on the next
-- insert.
--
-- Written only by the webhooks (a cache of GitHub, not CSM data), so not
-- audited. Re-runnable: everything is created only when missing. One
-- transaction with a short lock timeout.
BEGIN;
SET LOCAL lock_timeout = '5s';

CREATE TABLE IF NOT EXISTS sme_git_issue_board_pending (
    id                   BIGSERIAL    PRIMARY KEY,
    issue_node_id        VARCHAR(255) NOT NULL,
    item_node_id         VARCHAR(255) NOT NULL,
    project_node_id      VARCHAR(255) NOT NULL DEFAULT '',
    -- NULL when the delivery did not say whether the item was removed.
    removed              BOOLEAN,
    -- NULL when the delivery changed no single-select field.
    field_node_id        VARCHAR(255),
    field_name           VARCHAR(255) NOT NULL DEFAULT '',
    value                TEXT         NOT NULL DEFAULT '',
    observed_updated_at  TIMESTAMPTZ,
    created_on           TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    created_by           VARCHAR(255) NOT NULL DEFAULT 'sme-git-issue-webhook'
);

CREATE INDEX IF NOT EXISTS idx_sme_git_issue_board_pending_issue
    ON sme_git_issue_board_pending (issue_node_id);

CREATE INDEX IF NOT EXISTS idx_sme_git_issue_board_pending_created_on
    ON sme_git_issue_board_pending (created_on);

COMMIT;
