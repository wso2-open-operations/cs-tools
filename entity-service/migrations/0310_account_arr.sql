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

-- Account ARR (Salesforce Account.ARR_Now__c, Sales Entity customer key arrNow), in the currency Salesforce sends it in (not yet confirmed; shown unlabelled). arr_synced_at is when the Account ingest last wrote it. Safe to run again.
ALTER TABLE account ADD COLUMN IF NOT EXISTS arr NUMERIC(18, 2);
ALTER TABLE account ADD COLUMN IF NOT EXISTS arr_synced_at TIMESTAMPTZ;
