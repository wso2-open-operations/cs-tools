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


-- approval_request.recipients: everyone emailed when the request was opened
-- (the approvers as they were then, plus any people the requester added). The
-- decision email goes to the same people, and a request opened again for the
-- same banner or announcement starts from this list, so a change to the
-- approver role in between does not leave anyone out of the conversation.
-- Never holds the requester, who is kept in requested_by.

BEGIN;
SET LOCAL lock_timeout = '5s';

ALTER TABLE approval_request ADD COLUMN IF NOT EXISTS recipients TEXT[] NOT NULL DEFAULT '{}';

COMMIT;
