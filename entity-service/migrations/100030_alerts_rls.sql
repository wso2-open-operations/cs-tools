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

-- Row-level security on the SRE alert table under its name alerts (0314 renamed sre_alert): internal only, as 100029
-- made it on sre_alert. The alert consumer, sweep and processor run under the system identity; nobody else reads or
-- writes alert rows. A renamed table keeps 100029's policy as sre_alert_internal_only; it is replaced here by
-- alerts_internal_only in the same transaction, so there is no moment with row-level security forced and no policy,
-- which would refuse the consumer's writes. Needs alerts, which every 4-digit file has made by the time this track runs
-- (0308, renamed by 0314). Safe to run again.
SET lock_timeout = '5s';
BEGIN;
ALTER TABLE alerts ENABLE ROW LEVEL SECURITY;
ALTER TABLE alerts FORCE ROW LEVEL SECURITY;
DROP POLICY IF EXISTS sre_alert_internal_only ON alerts;
DROP POLICY IF EXISTS alerts_internal_only ON alerts;
CREATE POLICY alerts_internal_only ON alerts FOR ALL
  USING ((SELECT current_setting('app.is_internal', true) = 'true'))
  WITH CHECK ((SELECT current_setting('app.is_internal', true) = 'true'));
COMMIT;
