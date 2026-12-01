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

-- Row-level security for product_discussion_sla_snapshot (migration 0313). Internal
-- only, the same policy as the other product discussion tables (100030). One
-- transaction; the policy is dropped before it is created, so a re-run is safe.
BEGIN;

ALTER TABLE product_discussion_sla_snapshot ENABLE ROW LEVEL SECURITY;
ALTER TABLE product_discussion_sla_snapshot FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS product_discussion_sla_snapshot_internal_only ON product_discussion_sla_snapshot;
CREATE POLICY product_discussion_sla_snapshot_internal_only ON product_discussion_sla_snapshot FOR ALL
    USING (current_setting('app.is_internal', true) = 'true')
    WITH CHECK (current_setting('app.is_internal', true) = 'true');

COMMIT;
