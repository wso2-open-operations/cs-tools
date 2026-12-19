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

-- A request to raise an organization's monthly allowance of console agent AI
-- credits (WSO2 Cloud billing metric console_agent_ai_credits). Like an
-- internal upgrade, someone other than the requester approves it; the CSM
-- backend then creates a "replace" entitlement override in WSO2 Cloud's
-- billing for that org, with the new allowance and an end date.
--
-- credit_limit is the full new allowance (not an amount to add), and
-- credit_limit_expires_on the last day it applies. previous_credit_limit and
-- credit_plan_code are what the requester saw (the allowance then and the
-- org's plan), kept for the approver. The request names the WSO2 Cloud region:
-- billing runs per region.
--
-- Uses IF NOT EXISTS and drops checks before adding them again, so it can be
-- re-run.

ALTER TABLE wso2_cloud_request
    ADD COLUMN IF NOT EXISTS credit_limit            BIGINT,
    ADD COLUMN IF NOT EXISTS credit_limit_expires_on DATE,
    ADD COLUMN IF NOT EXISTS previous_credit_limit   BIGINT,
    ADD COLUMN IF NOT EXISTS credit_plan_code        VARCHAR(100);

-- The type list (0311's inline check) gains the new type.
ALTER TABLE wso2_cloud_request DROP CONSTRAINT IF EXISTS wso2_cloud_request_type_check;
ALTER TABLE wso2_cloud_request ADD CONSTRAINT wso2_cloud_request_type_check
    CHECK (type IN ('upgrade_organization', 'delete_organization',
                    'lock_user', 'unlock_user', 'disable_user',
                    'enable_user', 'delete_user', 'raise_ai_credit_limit'));

-- 0312's check allowed a region on upgrades only; a credit limit request names
-- one too, and never a Salesforce account.
ALTER TABLE wso2_cloud_request DROP CONSTRAINT IF EXISTS wso2_cloud_request_upgrade_salesforce_fields;
ALTER TABLE wso2_cloud_request ADD CONSTRAINT wso2_cloud_request_upgrade_salesforce_fields
    CHECK (CASE WHEN upgrade_kind = 'customer' THEN sf_account_id IS NOT NULL AND region IS NOT NULL
                WHEN upgrade_kind = 'internal' THEN sf_account_id IS NULL
                WHEN type = 'raise_ai_credit_limit' THEN sf_account_id IS NULL AND region IS NOT NULL
                ELSE sf_account_id IS NULL AND region IS NULL END);

-- The credit fields belong to a credit limit request, which always has the
-- new allowance and its end date.
ALTER TABLE wso2_cloud_request DROP CONSTRAINT IF EXISTS wso2_cloud_request_credit_limit_fields;
ALTER TABLE wso2_cloud_request ADD CONSTRAINT wso2_cloud_request_credit_limit_fields
    CHECK (CASE WHEN type = 'raise_ai_credit_limit'
                THEN credit_limit IS NOT NULL AND credit_limit BETWEEN 1 AND 100000000
                     AND credit_limit_expires_on IS NOT NULL
                     AND (previous_credit_limit IS NULL OR previous_credit_limit >= 0)
                ELSE credit_limit IS NULL AND credit_limit_expires_on IS NULL
                     AND previous_credit_limit IS NULL AND credit_plan_code IS NULL END);
