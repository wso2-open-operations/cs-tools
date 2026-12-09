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

-- Drops what the retired ServiceNow dual-write left behind. entity-service
-- runs on PostgreSQL only and nothing reads or writes these any more:
--   * sn_writeback_failures: the failure log of the removed writeback dispatcher.
--   * customer_call.sn_sys_id and time_card.sn_sys_id: the ServiceNow ids the
--     removed mirror stored so it could update or delete the remote record.
-- work_item_tag.sn_sys_id stays: migrated tag rows still carry a value there.
-- Both statements are safe to re-run. Dropping is not reversible, so export
-- sn_writeback_failures first if its rows may be wanted.
DROP TABLE IF EXISTS sn_writeback_failures;
ALTER TABLE customer_call DROP COLUMN IF EXISTS sn_sys_id;
ALTER TABLE time_card DROP COLUMN IF EXISTS sn_sys_id;
