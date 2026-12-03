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

-- Requests raised from the WSO2 Cloud tab in the CSM portal. A request is an
-- organization upgrade or delete, or a user lock, unlock, disable, enable or
-- delete, and someone other than the requester approves or rejects it.
-- Replaces the AAP_REQUEST and AAP_APPROVER tables of the Asgardeo Operations
-- Portal.
--
-- This service only stores the requests. The CSM backend does the permission
-- checks and calls the WSO2 Cloud API. When a request is approved, the backend
-- makes the change in WSO2 Cloud first and then marks the row approved.
--
-- An upgrade follows WSO2 Cloud's billing admin API: it moves one
-- subscription (one product of the organization) to an Enterprise plan billed
-- by wire transfer. The billing account is created in WSO2 Cloud only when the
-- request is approved; billing_account_id records it then, so an approval that
-- is retried after a failure reuses it instead of creating a second one.
--
-- type and status use the same lowercase values as the API.
--
-- target_label and previous_plan_code are copied in when the request is
-- created, because WSO2 Cloud won't have them later (a deleted org has no name
-- any more, and an approved upgrade replaces the old plan).
--
-- Not synced from ServiceNow. No RLS, since all the routes are internal.
--
-- Uses IF NOT EXISTS / ON CONFLICT throughout (the checks are dropped and added
-- again), so it can be re-run.

CREATE SEQUENCE IF NOT EXISTS wcr_number_seq START 1;

INSERT INTO number_series (series, digits, sequence_name) VALUES
    ('WCR', 7, 'wcr_number_seq')
ON CONFLICT (series) DO NOTHING;

CREATE TABLE IF NOT EXISTS wso2_cloud_request (
    id                 UUID         PRIMARY KEY DEFAULT gen_random_uuid(),
    -- Shown to users, e.g. WCR0000001. Cancelled requests are deleted, but their
    -- numbers are not reused. Expect gaps: an insert rejected by the one-pending
    -- index below still uses up a number from the sequence.
    number             TEXT         NOT NULL DEFAULT next_series_number('WCR'),
    type               VARCHAR(30)  NOT NULL CHECK (type IN (
                                        'upgrade_organization', 'delete_organization',
                                        'lock_user', 'unlock_user', 'disable_user',
                                        'enable_user', 'delete_user')),
    -- WSO2 Cloud org UUID or user SCIM id.
    target_id          VARCHAR(255) NOT NULL CHECK (btrim(target_id) <> ''),
    -- Org handle or user email at the time the request was made.
    target_label       VARCHAR(320) NOT NULL CHECK (btrim(target_label) <> ''),
    -- Needed for lock_user and disable_user (the service checks this);
    -- optional for the rest.
    reason             TEXT         CHECK (reason IS NULL OR char_length(reason) <= 2000),
    -- Subject of the customer's consent email, for deletions. Optional.
    customer_consent   TEXT         CHECK (customer_consent IS NULL OR char_length(customer_consent) <= 1000),
    -- Only set for upgrade_organization: the product and subscription being
    -- upgraded, the Enterprise plan asked for and the plan it had.
    product            VARCHAR(100),
    subscription_id    VARCHAR(255),
    plan_code          VARCHAR(100),
    previous_plan_code VARCHAR(100),
    -- The wire billing account created in WSO2 Cloud while approving. Set at
    -- most once.
    billing_account_id VARCHAR(255),
    status             VARCHAR(20)  NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected')),
    -- From the caller's token, not the request body.
    requested_by       VARCHAR(255) NOT NULL,
    requested_on       TIMESTAMPTZ  NOT NULL DEFAULT NOW(),
    resolved_by        VARCHAR(255),
    resolved_on        TIMESTAMPTZ,
    -- Approver's comment. Needed when rejecting (the service checks this).
    remark             TEXT         CHECK (remark IS NULL OR char_length(remark) <= 2000),
    CONSTRAINT wso2_cloud_request_billing_account_on_upgrade
        CHECK (billing_account_id IS NULL OR type = 'upgrade_organization')
);

-- While an approval is being applied in WSO2 Cloud the CSM backend claims the
-- request (POST /wso2-cloud-requests/{id}/claim), so it cannot be rejected or
-- cancelled half-way. A claim lasts until apply_claimed_until (a few minutes)
-- or until the approval is recorded or the claim released, whichever is first.
ALTER TABLE wso2_cloud_request
    ADD COLUMN IF NOT EXISTS apply_claimed_by    VARCHAR(255),
    ADD COLUMN IF NOT EXISTS apply_claimed_until TIMESTAMPTZ;

-- These checks were first written inline above with "=", which a row with only
-- one of the two fields set passes. Dropped and added again, so a re-run puts
-- the current rule on a table an earlier run made.
ALTER TABLE wso2_cloud_request DROP CONSTRAINT IF EXISTS wso2_cloud_request_upgrade_has_plan;
ALTER TABLE wso2_cloud_request DROP CONSTRAINT IF EXISTS wso2_cloud_request_resolution_matches_status;
ALTER TABLE wso2_cloud_request DROP CONSTRAINT IF EXISTS wso2_cloud_request_claim_while_pending;
-- An upgrade used to carry a billing period and a "tell the customer" flag. The
-- CSM backend sets the billing period itself, and customers are not emailed from
-- here, so a table an earlier run made loses both.
ALTER TABLE wso2_cloud_request
    DROP COLUMN IF EXISTS billing_period,
    DROP COLUMN IF EXISTS notify_customer;
-- An upgrade names a subscription and a plan; no other type carries any upgrade field.
ALTER TABLE wso2_cloud_request ADD CONSTRAINT wso2_cloud_request_upgrade_has_plan
    CHECK (CASE WHEN type = 'upgrade_organization'
                THEN subscription_id IS NOT NULL AND plan_code IS NOT NULL
                ELSE subscription_id IS NULL AND plan_code IS NULL AND product IS NULL
                     AND previous_plan_code IS NULL END);
-- resolved_by and resolved_on are both set once the request is no longer pending, and neither before.
ALTER TABLE wso2_cloud_request ADD CONSTRAINT wso2_cloud_request_resolution_matches_status
    CHECK (CASE WHEN status = 'pending'
                THEN resolved_by IS NULL AND resolved_on IS NULL
                ELSE resolved_by IS NOT NULL AND resolved_on IS NOT NULL END);
-- A claim names who and until when, and only a pending request has one.
ALTER TABLE wso2_cloud_request ADD CONSTRAINT wso2_cloud_request_claim_while_pending
    CHECK (CASE WHEN apply_claimed_by IS NULL THEN apply_claimed_until IS NULL
                ELSE apply_claimed_until IS NOT NULL AND status = 'pending' END);

CREATE UNIQUE INDEX IF NOT EXISTS wso2_cloud_request_number_key
    ON wso2_cloud_request (number);

-- Only one pending request per type and target, so a second "lock this user"
-- can't be raised while the first one is still waiting.
CREATE UNIQUE INDEX IF NOT EXISTS wso2_cloud_request_one_pending_key
    ON wso2_cloud_request (type, target_id) WHERE status = 'pending';

CREATE INDEX IF NOT EXISTS idx_wso2_cloud_request_status_requested_on
    ON wso2_cloud_request (status, requested_on DESC);

CREATE INDEX IF NOT EXISTS idx_wso2_cloud_request_target_id
    ON wso2_cloud_request (target_id);

COMMENT ON TABLE wso2_cloud_request IS
    'Requests from the WSO2 Cloud tab in the CSM portal. Someone other than the requester approves or rejects each one.';
