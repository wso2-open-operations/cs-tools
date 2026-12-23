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

-- PLG: when an organisation first opened a product's console, per pairing. Set by the
-- activation task from Moesif console events, only inside the organisation's trial, and
-- only ever moved earlier. NULL means no console event has been seen. The Overview's
-- "Organisations by Activated Product" chart counts it. Existing organisations stay NULL
-- until the activation task's backfill (PLG_MOESIF_SYNC_ACTIVATION_BACKFILL_FROM) is run once.
BEGIN;

ALTER TABLE plg_org_platform ADD COLUMN IF NOT EXISTS activated_on TIMESTAMPTZ;

COMMENT ON COLUMN plg_org_platform.activated_on IS
    'First console event for this product, within the trial; NULL until one is seen.';

CREATE INDEX IF NOT EXISTS idx_plg_org_platform_activated_on
    ON plg_org_platform (activated_on) WHERE activated_on IS NOT NULL;

COMMIT;
