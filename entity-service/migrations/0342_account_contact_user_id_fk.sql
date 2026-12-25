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

-- Foreign key from account_contact.user_id to "user"(id), the last expand step
-- for the column added in 0339 (filled by 0340, indexed by 0341).
--
-- ON DELETE RESTRICT: a user that still has a contact row cannot be deleted out
-- from under it. Deactivate the user instead (nothing in this service deletes
-- users).
--
-- The key is added NOT VALID, so there is no scan and the lock it needs (SHARE
-- ROW EXCLUSIVE on both tables) is taken for a moment only, then validated in a
-- transaction of its own, which needs only SHARE UPDATE EXCLUSIVE and blocks
-- neither reads nor writes (same shape as 0210). A row pointing at no user is
-- reported, not fatal, and the key stays NOT VALID (still enforced for new rows);
-- the next run of this file tries again. The lock_timeout makes the file give up
-- (rerun it) instead of queueing writers behind itself.
--
-- Idempotent: the key is added only when it is missing.

SET lock_timeout = '5s';

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
          FROM pg_constraint
         WHERE conrelid = to_regclass('account_contact')
           AND conname = 'account_contact_user_id_fkey'
    ) THEN
        ALTER TABLE account_contact
            ADD CONSTRAINT account_contact_user_id_fkey
            FOREIGN KEY (user_id) REFERENCES "user"(id) ON DELETE RESTRICT NOT VALID;
    END IF;
END $$;

DO $$
BEGIN
    IF EXISTS (
        SELECT 1 FROM pg_constraint
         WHERE conrelid = to_regclass('account_contact')
           AND conname = 'account_contact_user_id_fkey'
           AND NOT convalidated
    ) THEN
        BEGIN
            ALTER TABLE account_contact VALIDATE CONSTRAINT account_contact_user_id_fkey;
        EXCEPTION WHEN foreign_key_violation THEN
            RAISE NOTICE 'account_contact has rows whose user_id is not a user; the key is in place for new rows but left NOT VALID until they are fixed';
        END;
    END IF;
END $$;

RESET lock_timeout;
