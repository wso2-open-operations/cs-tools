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


-- The cases an approved follow-up has already been posted to, one row per case,
-- written as each comment goes out. A second person posting the same follow-up
-- (after a partial failure, or with the dialog reopened) skips these, so no case
-- gets the comment twice, and the follow-up can be marked posted only once every
-- case of its announcement has a row. case_id has no foreign key, for the same
-- reason announcement_requests.published_case_ids has none.

BEGIN;
SET LOCAL lock_timeout = '5s';

CREATE TABLE IF NOT EXISTS announcement_request_update_deliveries (
    update_id  UUID        NOT NULL REFERENCES announcement_request_updates(id) ON DELETE CASCADE,
    case_id    TEXT        NOT NULL CHECK (char_length(case_id) BETWEEN 1 AND 100),
    created_on TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (update_id, case_id)
);

COMMIT;
