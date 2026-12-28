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

-- Index for every join and lookup by account_contact.user_id (0339). The reads
-- that used LOWER(user_name) now go "user".id = account_contact.user_id, and the
-- foreign key added next (0342) needs it for its own checks when a user row is
-- changed or deleted.
--
-- CREATE INDEX CONCURRENTLY cannot run inside a transaction block, so this file
-- (like 0226) is the only statement in it and runs without BEGIN/COMMIT. If a
-- concurrent build is interrupted PostgreSQL leaves an INVALID index behind and
-- IF NOT EXISTS would then skip it: drop idx_account_contact_user_id and run the
-- file again.
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_account_contact_user_id
    ON account_contact (user_id);
