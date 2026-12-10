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

-- Backfills account_contact.user_id (added by 0339) from lower(user_name), the
-- match every reader used before the column existed, but only where EXACTLY ONE
-- user matches. A row whose user_name matches several users is left NULL rather
-- than bound to a guessed one (the same rule as the fill trigger).
--
-- RUN AS A PLAIN AUTOCOMMIT FILE: there is no BEGIN here on purpose. The DO block
-- commits after every 1,000 rows, which PostgreSQL allows only when the DO is not
-- already inside a transaction block (psql -f without --single-transaction, which
-- is how `make migrate` runs it). Each batch is a short transaction, so a large
-- table never holds one long lock or one long transaction, and a run that is
-- interrupted keeps the batches it committed. The audit trigger is NOT bypassed:
-- every changed row is logged, under the actor set below.
--
-- At the end the file asserts that no row is left without a user_id and fails,
-- giving counts only, if any is: how many rows match no user and how many match
-- more than one. A human fixes that data (repair the row or the users) and the
-- file is run again. A row is only ever updated while its
-- user_id is NULL, so re-running is safe and a run after a complete one does
-- nothing. ANALYZE closes it so the index and foreign key that follow plan well.

SELECT set_config('app.audit_actor', 'migration-0340-account-contact-user-id', false);

DO $$
DECLARE
    batch_rows bigint;
    total_rows bigint := 0;
    unmatched  bigint;
    ambiguous  bigint;
BEGIN
    LOOP
        WITH picked AS (
            SELECT ac.id, m.uid
              FROM account_contact ac
              CROSS JOIN LATERAL (
                  SELECT (array_agg(u.id))[1] AS uid
                    FROM "user" u
                   WHERE LOWER(u.user_name) = LOWER(ac.user_name)
                  HAVING count(*) = 1
              ) m
             WHERE ac.user_id IS NULL
             LIMIT 1000
               FOR UPDATE OF ac SKIP LOCKED
        )
        UPDATE account_contact ac
           SET user_id = picked.uid
          FROM picked
         WHERE ac.id = picked.id;

        GET DIAGNOSTICS batch_rows = ROW_COUNT;
        EXIT WHEN batch_rows = 0;
        total_rows := total_rows + batch_rows;
        COMMIT;
    END LOOP;

    SELECT count(*) FILTER (WHERE n = 0), count(*) FILTER (WHERE n > 1) INTO unmatched, ambiguous
      FROM (SELECT (SELECT count(*) FROM "user" u WHERE LOWER(u.user_name) = LOWER(ac.user_name)) AS n
              FROM account_contact ac WHERE ac.user_id IS NULL) x;
    RAISE NOTICE 'account_contact.user_id backfill: % row(s) linked in this run, % match no user, % match more than one', total_rows, unmatched, ambiguous;
    IF unmatched + ambiguous > 0 THEN
        RAISE EXCEPTION 'account_contact.user_id backfill: % row(s) match no user and % match more than one; fix that data and run this file again', unmatched, ambiguous;
    END IF;
END $$;

ANALYZE account_contact;
