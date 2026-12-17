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

-- The smart incident tables are internal only, like alert: the worker writes them as the system identity, and no
-- customer may read them.
DO $$
DECLARE t TEXT;
BEGIN
    FOREACH t IN ARRAY ARRAY['smart_incident_window', 'smart_incident_window_alert', 'smart_incident',
                             'smart_incident_root_cause', 'smart_incident_member'] LOOP
        EXECUTE format('ALTER TABLE %I ENABLE ROW LEVEL SECURITY', t);
        EXECUTE format('ALTER TABLE %I FORCE ROW LEVEL SECURITY', t);
        EXECUTE format('DROP POLICY IF EXISTS %I ON %I', t || '_internal_only', t);
        EXECUTE format('CREATE POLICY %I ON %I FOR ALL USING (current_setting(''app.is_internal'', true) = ''true'') '
                       'WITH CHECK (current_setting(''app.is_internal'', true) = ''true'')', t || '_internal_only', t);
    END LOOP;
END $$;
