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

-- Audit the WSO2 Cloud tab's requests (wso2_cloud_request, migrations 0311 to 0314).
--
-- They are approval records for changes to customers' WSO2 Cloud plans and AI credit allowances, and the row keeps
-- only its latest state: a cancelled request is deleted (DELETE ... WHERE status = 'pending'), and the Salesforce
-- link status, its error and the billing account are overwritten. The audit log keeps each change with the person
-- who made it (the CSM backend forwards the user, and the repository sets app.audit_actor), and a deletion as one row
-- holding the whole old request.
--
-- Left out: apply_claimed_by and apply_claimed_until, which only guard against a double approval and are set and
-- cleared on every approval attempt. Key: the primary key (id).
--
-- Masked (logged as changed, by whom and when, the value shown as [hidden]): reason, remark and customer_consent, the
-- free-text note, the approver's comment and the consent text recorded with a deletion request, and sf_link_error,
-- the reason a Salesforce link failed (it can quote what Salesforce answered). Free text can hold personal data (the upgrade form once suggested a customer's email),
-- and the audit log cannot be corrected or erased row by row, only dropped month by month after the retention
-- period, so personal data must not be copied into it (a consent text can name the customer's email). Little is lost:
-- reason and customer_consent are written once and reach the log only when a request is cancelled; remark is set once
-- on a decision and decided requests are never deleted, so it stays on the row.
--
-- Kept unmasked: requested_by and resolved_by, staff emails. Who asked for a change to a customer's plan and who
-- approved it is what this log is for; they are WSO2 staff, not customers.
--
-- Skipped where the audit log is not installed, with a NOTICE saying so (and a WARNING when the audit log's table
-- is there but register_audit is not, for example when it lives in another schema), so a skip is never silent.
-- Re-runnable: register_audit replaces its own registration and trigger.
DO $$
BEGIN
    IF to_regprocedure('register_audit(text, text, text[], text[], text[])') IS NOT NULL THEN
        PERFORM register_audit(current_schema(), 'wso2_cloud_request', NULL,
            ARRAY['apply_claimed_by', 'apply_claimed_until'], ARRAY['reason', 'remark', 'customer_consent', 'sf_link_error']);
    ELSIF to_regclass('audit_config') IS NOT NULL THEN
        RAISE WARNING 'wso2_cloud_request is NOT audited: audit_config exists but register_audit(text, text, text[], text[], text[]) is not on the search path (schema %)', current_schema();
    ELSE
        RAISE NOTICE 'wso2_cloud_request is not audited: the audit log is not installed in this database';
    END IF;
END $$;
