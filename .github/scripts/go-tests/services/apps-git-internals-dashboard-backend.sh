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
# under the License.

# Prepares the throwaway Postgres 18 container for apps/git-internals-dashboard/backend
# and prints the environment variable its tests read, for $GITHUB_ENV.
# Needs ADMIN_URL (superuser DSN on the "postgres" database, set by the workflow).
# The migrations are applied with psql (no migrate CLI needed); the database
# name must end in _test (internal/testdb refuses anything else).
set -euo pipefail
cd "${MODULE_DIR:?}"
db=gid_test
psql "$ADMIN_URL" -v ON_ERROR_STOP=1 -qc "CREATE DATABASE $db" >&2
test_url=$(printf %s "$ADMIN_URL" | sed "s#/postgres?#/$db?#")
for f in $(ls migrations/*.up.sql | sort); do
  psql "$test_url" -v ON_ERROR_STOP=1 -q -f "$f" >&2
done
echo "TEST_DATABASE_URL=$test_url"
