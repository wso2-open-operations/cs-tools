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

-- account_contact.user_id: the link from a contact row to its "user" row by id.
--
-- Until now the only link was text: account_contact.user_name matched to
-- "user".user_name, case-insensitively, with no foreign key and no index of its
-- own. That made user_name a join key that could never change, and an email
-- change on the contact (user_name is the email, written once) left the two
-- rows pointing at each other only through a stale string.
--
-- This is the expand step of an expand/contract change (the contract, NOT NULL
-- on the column, is a later release):
--   0339 (this file)  the nullable column and a fill trigger
--   0340              backfill from lower(user_name), in batches
--   0341              the index, built CONCURRENTLY
--   0342              the foreign key, added NOT VALID and then validated
-- Run them in that order. 0340 and 0341 must run as plain autocommit files, one
-- psql -f each, as `make migrate` does (no BEGIN around them).
--
-- The column is nullable and deliberately has no UNIQUE constraint: a user can
-- hold several account_contact rows (one per account), and existing data
-- repeats sf_id values on account_contact.
--
-- The fill trigger exists so that anything still inserting an account_contact
-- without user_id (an older build during a rolling deploy, a seed, a test
-- fixture) keeps getting a linked row: it resolves the user from user_name the
-- way the old join did, but only when EXACTLY ONE user matches
-- lower(user_name). With several matches it does not pick (any rule can bind
-- the contact to the wrong person) and leaves user_id NULL, which every reader
-- treats as "no link" and fails closed on. It leaves user_id NULL when no user
-- matches either. It only fires when user_id is NULL, so a writer that sets
-- user_id itself is never second-guessed, and it runs on UPDATE OF user_name too
-- so a user_name change on a row that has no link yet gets one.
--
-- The lock_timeout makes the file give up (rerun it) instead of queueing writers
-- behind its brief ACCESS EXCLUSIVE lock when account_contact is busy. Safe to
-- re-run.

SET lock_timeout = '3s';

ALTER TABLE account_contact ADD COLUMN IF NOT EXISTS user_id uuid;

-- The function pins its search_path to the schema this file runs in (plus
-- pg_temp last, so a caller's temporary table cannot stand in for "user") and
-- names "user" through that schema, the same way the audit functions fill the
-- schema in (see 0295): the file works in public or in a DB_SCHEMA, and no
-- caller's search_path can redirect the lookup.
DO $do$
BEGIN
    EXECUTE format($fn$
        CREATE OR REPLACE FUNCTION account_contact_fill_user_id() RETURNS trigger
        LANGUAGE plpgsql
        SET search_path = %1$I, pg_temp
        AS $body$
        BEGIN
            SELECT (array_agg(u.id))[1] INTO NEW.user_id
              FROM %1$I."user" u
             WHERE LOWER(u.user_name) = LOWER(NEW.user_name)
            HAVING count(*) = 1;
            RETURN NEW;
        END
        $body$
    $fn$, current_schema());
END
$do$;

DROP TRIGGER IF EXISTS account_contact_fill_user_id ON account_contact;
CREATE TRIGGER account_contact_fill_user_id
    BEFORE INSERT OR UPDATE OF user_name ON account_contact
    FOR EACH ROW
    WHEN (NEW.user_id IS NULL)
    EXECUTE FUNCTION account_contact_fill_user_id();

RESET lock_timeout;
