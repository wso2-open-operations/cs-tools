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

-- Two orderings the project board state (0315, 0322) could not keep.
--
-- sme_git_issue_board_field is each board field's name, ordered by the
-- updated_at of the delivery that showed it. GitHub sends no rename event:
-- every projects_v2_item edit carries its field's current name. The name used
-- to be copied onto the stored values with no time, so a delayed older
-- delivery could rename a field back, and a Status edit made before a rename
-- could bring the old name back. Now a name is replaced only by a newer one;
-- two at one second count as Status only when both say Status, so a tie never
-- stops the calls. A field edited before its first stored value keeps its
-- name here too, so the order the two arrive in does not matter.
--
-- sme_git_issue_board_conversion remembers which issue a draft item became.
-- A draft's edit delivered after the conversion used to be held under the
-- draft for ever (nothing adopts it); now it goes to the issue. Kept for
-- GitHub's redelivery window (3 days), after which nothing about the draft
-- can still arrive.
--
-- Written only by the webhooks (a cache of GitHub, not CSM data), so not
-- audited. Re-runnable: everything is created only when missing. One
-- transaction with a short lock timeout.
BEGIN;
SET LOCAL lock_timeout = '5s';

CREATE TABLE IF NOT EXISTS sme_git_issue_board_field (
    field_node_id    VARCHAR(255) PRIMARY KEY,
    field_name       VARCHAR(255) NOT NULL DEFAULT '',
    -- NULL when no delivery that named the field had an updated_at.
    name_updated_at  TIMESTAMPTZ,
    created_on       TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    created_by       VARCHAR(255) NOT NULL DEFAULT 'sme-git-issue-webhook',
    updated_on       TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_by       VARCHAR(255) NOT NULL DEFAULT 'sme-git-issue-webhook'
);

CREATE TABLE IF NOT EXISTS sme_git_issue_board_conversion (
    item_node_id   VARCHAR(255) PRIMARY KEY,
    issue_node_id  VARCHAR(255) NOT NULL,
    created_on     TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    created_by     VARCHAR(255) NOT NULL DEFAULT 'sme-git-issue-webhook'
);

CREATE INDEX IF NOT EXISTS idx_sme_git_issue_board_conversion_created_on
    ON sme_git_issue_board_conversion (created_on);

COMMIT;
