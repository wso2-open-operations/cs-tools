-- Copyright (c) 2027 WSO2 LLC. (https://www.wso2.com).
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

-- The policies of time_card, change_request and their child tables must read
-- app.is_internal as (SELECT current_setting('app.is_internal', true) = 'true').
-- As a scalar subquery it is evaluated once per statement; bare, it is evaluated
-- for every row.
--
-- 100015 already rewrote every policy that existed when it ran, and the later
-- files create theirs in this form, so on a database that has run them all this
-- changes nothing and takes no table lock. It is for a database where 100001 to
-- 100014 were applied by hand, or run again, after 100015: that puts the bare
-- form back with nothing recording it.
--
-- Each policy is rewritten from its current definition, not from a copy here, so
-- an older version of a policy can never be restored. Only the wrapper is added;
-- who can read and write what stays the same.
BEGIN;

SET LOCAL lock_timeout = '5s';

DO $$
DECLARE
  bare CONSTANT TEXT := $e$(current_setting('app.is_internal'::text, true) = 'true'::text)$e$;
  wrapped CONSTANT TEXT := '( SELECT ' || bare || ')';
  new_qual TEXT;
  new_check TEXT;
  p RECORD;
BEGIN
  FOR p IN
    SELECT tablename, policyname, qual, with_check
    FROM pg_policies
    WHERE schemaname = current_schema()
      AND tablename IN ('time_card', 'time_card_approver',
                        'change_request', 'approval_stage', 'approval_stage_approver')
  LOOP
    -- Unwrap first, so an expression that is already wrapped is not wrapped twice.
    new_qual := replace(replace(p.qual, wrapped, bare), bare, wrapped);
    new_check := replace(replace(p.with_check, wrapped, bare), bare, wrapped);
    CONTINUE WHEN new_qual IS NOT DISTINCT FROM p.qual
              AND new_check IS NOT DISTINCT FROM p.with_check;
    EXECUTE format('ALTER POLICY %I ON %I', p.policyname, p.tablename)
      || COALESCE(' USING (' || new_qual || ')', '')
      || COALESCE(' WITH CHECK (' || new_check || ')', '');
  END LOOP;
END
$$;

COMMIT;
