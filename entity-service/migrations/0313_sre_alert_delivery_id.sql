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

-- sre_alert.delivery_id: the gateway's id for the request each alert arrived in, read from the queue message's
-- delivery_id property (azure-apim:<request id> from the Azure gateway). One request's alerts share it, and the queue's
-- redeliveries and the gateway's retried sends keep it, so it traces an alert back to the request that brought it.
-- alert.created carries it as the payload's delivery_id. NULL for a message whose gateway set none and for rows stored
-- before this file. Safe to run again.
-- A nullable column without a default changes only the catalog: no rewrite and no scan, so the exclusive lock is brief;
-- lock_timeout keeps it from queueing behind a long transaction and blocking the consumer meanwhile.
SET lock_timeout = '5s';

ALTER TABLE sre_alert ADD COLUMN IF NOT EXISTS delivery_id TEXT;

COMMENT ON COLUMN sre_alert.delivery_id IS
    'The gateway''s id for the request the alert arrived in (the queue message''s delivery_id property, e.g. '
    'azure-apim:<request id>); shared by the request''s alerts and kept across redeliveries. NULL when the gateway set none.';
