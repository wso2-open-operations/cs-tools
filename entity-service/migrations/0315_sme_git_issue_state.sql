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

-- What GitHub's webhooks have told us about each issue in an SME team's
-- repository (0311) and its project board items, so csm-notification-service
-- can stop the P0 Git issue calls without a GitHub token of its own: it asks
-- GET /sme-git-issues/status. The issue is taken when it has an assignee and
-- an item of it on a board has its Status set to "In Progress".
--
-- sme_git_issue_state is the issue as the latest issues / issue_comment
-- delivery saw it: its node id, open or closed, its author and its assignees.
-- A delivery is applied only when the issue's updated_at is not older than
-- the stored one, so a late delivery never puts back an old state.
--
-- sme_git_issue_board_item and sme_git_issue_board_value are what the
-- organization webhook's projects_v2_item deliveries said about the issue's
-- items on project boards (a board item names its issue by node id): whether
-- the item is still on its board, and each single-select field's option
-- name. Only items of an issue in sme_git_issue_state are kept, so the rest
-- of the organization's boards write nothing. Each is ordered by the item's
-- updated_at; a deleted or archived item keeps its row, marked removed, so an
-- edit that arrives after the deletion does not bring it back.
--
-- Written only by the webhooks (a cache of GitHub, not CSM data), so no
-- table is audited. Re-runnable: everything is created only when missing.
-- One transaction with a short lock timeout.
BEGIN;
SET LOCAL lock_timeout = '5s';

CREATE TABLE IF NOT EXISTS sme_git_issue_state (
    repository        VARCHAR(255) NOT NULL,
    issue_number      INTEGER      NOT NULL,
    node_id           VARCHAR(255),
    author_login      VARCHAR(255) NOT NULL DEFAULT '',
    state             VARCHAR(16)  NOT NULL,
    assignees         TEXT[]       NOT NULL DEFAULT '{}',
    issue_updated_at  TIMESTAMPTZ,
    created_on        TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    created_by        VARCHAR(255) NOT NULL DEFAULT 'sme-git-issue-webhook',
    updated_on        TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_by        VARCHAR(255) NOT NULL DEFAULT 'sme-git-issue-webhook',
    PRIMARY KEY (repository, issue_number),
    CONSTRAINT sme_git_issue_state_repository_lower CHECK (repository = lower(repository)),
    CONSTRAINT sme_git_issue_state_state CHECK (state IN ('open', 'closed'))
);

-- Not unique: an issue transferred to another SME repository keeps its node
-- id under a new (repository, number).
CREATE INDEX IF NOT EXISTS idx_sme_git_issue_state_node_id
    ON sme_git_issue_state (node_id);

CREATE TABLE IF NOT EXISTS sme_git_issue_board_item (
    item_node_id        VARCHAR(255) PRIMARY KEY,
    issue_node_id       VARCHAR(255) NOT NULL,
    project_node_id     VARCHAR(255) NOT NULL DEFAULT '',
    removed             BOOLEAN      NOT NULL DEFAULT FALSE,
    removed_updated_at  TIMESTAMPTZ,
    created_on          TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    created_by          VARCHAR(255) NOT NULL DEFAULT 'sme-git-issue-webhook',
    updated_on          TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_by          VARCHAR(255) NOT NULL DEFAULT 'sme-git-issue-webhook'
);

CREATE INDEX IF NOT EXISTS idx_sme_git_issue_board_item_issue
    ON sme_git_issue_board_item (issue_node_id);

CREATE TABLE IF NOT EXISTS sme_git_issue_board_value (
    item_node_id      VARCHAR(255) NOT NULL REFERENCES sme_git_issue_board_item (item_node_id) ON DELETE CASCADE,
    field_node_id     VARCHAR(255) NOT NULL,
    field_name        VARCHAR(255) NOT NULL DEFAULT '',
    value             TEXT         NOT NULL DEFAULT '',
    value_updated_at  TIMESTAMPTZ,
    created_on        TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    created_by        VARCHAR(255) NOT NULL DEFAULT 'sme-git-issue-webhook',
    updated_on        TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    updated_by        VARCHAR(255) NOT NULL DEFAULT 'sme-git-issue-webhook',
    PRIMARY KEY (item_node_id, field_node_id)
);

COMMIT;
