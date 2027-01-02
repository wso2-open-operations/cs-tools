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


-- A follow-up on a published announcement goes through approval before it is
-- posted as a comment on every case the announcement created. state says where
-- it is: pending_approval until an approver decides (its approval_request has
-- entity_type 'announcement_update' and entity_id = this row's id), approved
-- once approved, posted once the comments are out, declined when the approver
-- asked for changes or the requester withdrew it. Updates from before approvals
-- existed were posted on creation, so they default to posted.
-- post_claimed_on is the same kind of marker as announcement_requests'
-- publish_claimed_on: set while one person's browser is posting the comments,
-- so a second person cannot post the same follow-up at the same time.

BEGIN;
SET LOCAL lock_timeout = '5s';

ALTER TABLE announcement_request_updates
    ADD COLUMN IF NOT EXISTS state TEXT NOT NULL DEFAULT 'posted'
        CHECK (state IN ('pending_approval', 'approved', 'posted', 'declined')),
    ADD COLUMN IF NOT EXISTS posted_by TEXT NULL,
    ADD COLUMN IF NOT EXISTS posted_on TIMESTAMPTZ NULL,
    ADD COLUMN IF NOT EXISTS post_claimed_on TIMESTAMPTZ NULL;

COMMIT;
