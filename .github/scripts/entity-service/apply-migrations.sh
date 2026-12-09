#!/usr/bin/env bash
# Copyright (c) 2026 WSO2 LLC. (https://www.wso2.com).
#
# WSO2 LLC. licenses this file to you under the Apache License,
# Version 2.0 (the "License"); you may not use this file except
# in compliance with the License.
# You may obtain a copy of the License at
#
# http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing,
# software distributed under the License is distributed on an
# "AS IS" BASIS, WITHOUT WARRANTIES OR CONDITIONS OF ANY
# KIND, either express or implied. See the License for the
# specific language governing permissions and limitations
#
# Applies every migration to one database in the canonical order, one file at a
# time, and keeps going when a file fails. Writes a report of every file.
#
#   ENTITY_DIR=<path to entity-service> apply-migrations.sh <database-url> <report.tsv>
#
# ENTITY_DIR (default: ./entity-service) is the module under test; this script
# lives in the suite checkout and only reads ENTITY_DIR/migrations.
#
# Order and tracking mirror `make migrate` in entity-service/Makefile:
#   1. migrations/NNNN_*.sql (4 digits), ascending
#   2. migrations/1NNNNN_*.sql (RLS track), ascending
#   3. migrations/0NNNNN_*.up.sql (6 digits with leading zero), ascending
# A file is recorded in csm_migration_applied_migration only when it succeeds.
# If the SQL succeeds but that record cannot be written, the file is reported
# FAIL (its SQL stays applied).
#
# Unlike `make migrate` this does NOT stop at the first failure: a failing
# file is reported and the loop moves on, so one broken migration cannot hide
# the state of the other four hundred. Each file runs with ON_ERROR_STOP and
# without a wrapping transaction (same as `make migrate`), so a failing file
# can leave its earlier statements applied.
#
# Report columns (tab separated): status (ok|FAIL), filename, first error line.
# Exit code is 0 even when files fail; it is non-zero only when the script
# itself cannot run (bad arguments, database unreachable).
set -uo pipefail

url=${1:?usage: apply-migrations.sh <database-url> <report.tsv>}
report=${2:?usage: apply-migrations.sh <database-url> <report.tsv>}
case "$report" in /*) ;; *) report="$PWD/$report" ;; esac
cd "${ENTITY_DIR:-entity-service}" || exit 2

psql "$url" -v ON_ERROR_STOP=1 -qc "CREATE TABLE IF NOT EXISTS csm_migration_applied_migration (filename TEXT PRIMARY KEY, applied_at TIMESTAMPTZ NOT NULL DEFAULT now());" || exit 2
: > "$report"

files=$( { ls migrations/[0-9][0-9][0-9][0-9]_*.sql 2>/dev/null | sort
           ls migrations/1[0-9][0-9][0-9][0-9][0-9]_*.sql 2>/dev/null | sort
           ls migrations/0[0-9][0-9][0-9][0-9][0-9]_*.up.sql 2>/dev/null | sort; } )

errfile=$(mktemp)
trap 'rm -f "$errfile"' EXIT
ok=0; fail=0
for f in $files; do
  name=$(basename "$f")
  if psql "$url" -v ON_ERROR_STOP=1 -q -f "$f" >/dev/null 2>"$errfile"; then
    # The file's SQL has already been applied and is kept. If recording it fails
    # the file is still reported as FAIL (a bookkeeping failure), so the
    # migration-health summary and anything reading the tracking table agree.
    if psql "$url" -v ON_ERROR_STOP=1 -qc "INSERT INTO csm_migration_applied_migration (filename) VALUES ('${name//\'/\'\'}');" >/dev/null 2>"$errfile"; then
      printf 'ok\t%s\t\n' "$name" >> "$report"
      ok=$((ok + 1))
    else
      msg=$(grep -m1 -E 'ERROR|FATAL' "$errfile" | sed -E 's/^psql:[^ ]* ?//' | tr '\t' ' ')
      printf 'FAIL\t%s\tmigration applied but tracking insert failed: %s\n' "$name" "${msg:-unknown error}" >> "$report"
      fail=$((fail + 1))
    fi
  else
    msg=$(grep -m1 -E 'ERROR|FATAL' "$errfile" | sed -E 's/^psql:[^ ]* ?//' | tr '\t' ' ')
    printf 'FAIL\t%s\t%s\n' "$name" "${msg:-unknown error}" >> "$report"
    fail=$((fail + 1))
  fi
done
echo "migrations applied: $ok, failed: $fail (report: $report)" >&2
