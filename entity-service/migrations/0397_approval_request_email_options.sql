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


-- approval_request.cc_recipients: the people the requester added to the request
-- email beyond the approvers. The approvers are in recipients (the To list); this
-- is the Cc list, and a request opened again for the same banner or announcement
-- starts its "Also notify" field from it. Never holds the requester.
-- approval_request.request_message: an optional note from the requester, HTML
-- from the rich text editor, shown in the request email and on the approval page.
-- Both stay empty when the requester chose not to send the email.

BEGIN;
SET LOCAL lock_timeout = '5s';

ALTER TABLE approval_request ADD COLUMN IF NOT EXISTS cc_recipients TEXT[] NOT NULL DEFAULT '{}';
ALTER TABLE approval_request ADD COLUMN IF NOT EXISTS request_message TEXT;

COMMIT;
