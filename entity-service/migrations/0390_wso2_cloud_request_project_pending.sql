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

-- At most one pending customer upgrade per Salesforce project (wso2_cloud_request, migration 0311).
--
-- A customer upgrade links its org to one of the account's projects, and a project takes one org. Two pending
-- upgrades of different orgs naming the same free project would both pass the check when raised (nothing is linked
-- yet), both be applied in WSO2 Cloud, and the second link would then fail for good. The service also refuses a
-- project named by another org's approved upgrade that is not linked yet, and re-checks Salesforce when a request is
-- claimed; this index closes the race between two requests raised at the same moment.
--
-- Pending only: an approved upgrade's project is the org's from then on, and the same org may later upgrade another
-- product into the same project, which an index over approved rows would refuse.
--
-- Re-runnable (IF NOT EXISTS).
CREATE UNIQUE INDEX IF NOT EXISTS wso2_cloud_request_project_pending_key
    ON wso2_cloud_request (sf_project_id)
    WHERE upgrade_kind = 'customer' AND status = 'pending';
