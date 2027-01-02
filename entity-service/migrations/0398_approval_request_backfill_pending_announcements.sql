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


-- Announcements already pending approval when approval requests were introduced
-- have no approval_request row, so they would not appear in Approvals and nobody
-- could ask for changes on them. Open one pending request for each, with the
-- stored submitter as the requester. Safe to re-run: an announcement that
-- already has a pending request is skipped.

BEGIN;
SET LOCAL lock_timeout = '5s';

INSERT INTO approval_request (entity_type, entity_id, title, summary, requested_by, requested_on, created_by, updated_by)
SELECT 'announcement', a.id, COALESCE(NULLIF(LEFT(BTRIM(a.subject), 200), ''), 'Announcement'),
       NULLIF(LEFT(BTRIM(a.description), 2000), ''),
       COALESCE(NULLIF(a.submitted_by_email, ''), NULLIF(a.submitted_by, ''), a.created_by),
       COALESCE(a.submitted_on, NOW()),
       COALESCE(NULLIF(a.submitted_by_email, ''), NULLIF(a.submitted_by, ''), a.created_by),
       COALESCE(NULLIF(a.submitted_by_email, ''), NULLIF(a.submitted_by, ''), a.created_by)
FROM announcement_requests a
WHERE a.state = 'pending_approval'
  AND NOT EXISTS (
      SELECT 1 FROM approval_request r
      WHERE r.entity_type = 'announcement' AND r.entity_id = a.id AND r.status = 'pending');

COMMIT;
