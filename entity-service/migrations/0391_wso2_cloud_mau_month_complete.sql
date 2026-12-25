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

-- Mark a WSO2 Cloud MAU month computed only when the job's last batch arrives (wso2_cloud_mau_month, migration 0323).
--
-- The wso2_cloud_mau job posts a month in batches of 500 orgs. Before this, the first batch recorded the month as
-- computed, so when a later batch failed, the orgs it carried read 0 (no activity) instead of unknown until the next
-- day's run. Now a month is read only once complete, and only the batch marked final sets that. complete is never set
-- back to false, so a month already read keeps being read while a later run is part way through.
--
-- Months recorded before this column existed are complete (the default while the column is added), and every month
-- recorded after starts incomplete. Re-runnable: the column is added once, and setting the default again is a no-op.
ALTER TABLE wso2_cloud_mau_month ADD COLUMN IF NOT EXISTS complete BOOLEAN NOT NULL DEFAULT true;
ALTER TABLE wso2_cloud_mau_month ALTER COLUMN complete SET DEFAULT false;
