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

-- Row-level security on the SRE alert table, sre_alert (migration 0308): internal only. The alert consumer, sweep and processor
-- run under the system identity; nobody else reads or writes alert rows. Safe to run again.
-- Acts only where sre_alert still exists: 0314 renames it to alerts, which on a database built from scratch happens
-- before this track runs, and 100030 protects alerts. A database that applied this file before 0314 is unchanged by
-- this guard (an applied file never runs again).
SET lock_timeout = '5s';
DO $$
BEGIN
    IF to_regclass('public.sre_alert') IS NULL THEN
        RETURN;
    END IF;
    ALTER TABLE sre_alert ENABLE ROW LEVEL SECURITY;
    ALTER TABLE sre_alert FORCE ROW LEVEL SECURITY;
    DROP POLICY IF EXISTS sre_alert_internal_only ON sre_alert;
    CREATE POLICY sre_alert_internal_only ON sre_alert FOR ALL
      USING ((SELECT current_setting('app.is_internal', true) = 'true'))
      WITH CHECK ((SELECT current_setting('app.is_internal', true) = 'true'));
END $$;
