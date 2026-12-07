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
# KIND, either express or implied.  See the License for the
# specific language governing permissions and limitations
# under the License.
#
# The SRE alert pipeline (v2) end to end: the automated suite that shows the whole flow working, through its three
# diagrams (Alert Edge -> queue -> CSM consumer -> alert processor -> incident), and fails if any step does not.
#
# POSTs real (scrubbed) sample alerts of every source to the Alert Edge (locally a stand-in), which queues them on AWS
# SQS and Azure Service Bus, lets entity-service store and decide them, and checks every step in the database and the
# queues, narrating each one: the gateway that took it, the raw body as sent, the incident each alert raised or joined,
# a work note per repeat, one request sent twice stored once, unreadable messages dead-lettered, a database outage
# survived, the edge's failover, retries and Chat fallback, hybrid raising nothing. The scenarios (S1-S15) are in
# entity-service/internal/server/alert_e2e_*_test.go and entity-service/docs/specs/sre-alerts-v2-e2e.md.
#
# Usage:
#   alert-e2e.sh            local: up, run, then down (ALERT_E2E_KEEP=1 keeps everything for a look afterwards)
#   alert-e2e.sh ci         the same on a bare machine (GitHub Actions): starts postgres itself and builds the database
#                           from every migration instead of copying the local csm_platform
#   alert-e2e.sh dev        against the dev environment's edge, queues and database; no containers. Needs the ALERT_E2E_*
#                           settings below and ALERT_E2E_DEV_CONFIRM=yes: it raises real incidents there
#   alert-e2e.sh observe    sends nothing: traces the real alerts an environment received (ALERT_E2E_DATABASE_URL, read
#                           access), each through gateway, tier, stored and incident. ALERT_E2E_OBSERVE_SINCE (default
#                           30m), ALERT_E2E_OBSERVE_FOLLOW=10m keeps watching while you fire a test alert at a source
#   alert-e2e.sh up | run | down   the local steps one at a time
#
# Local needs the base stack's postgres (docker compose up -d postgres); with its kafka running too, incident.created
# is published as in a real deployment. The Service Bus emulator and SQL Edge start with ACCEPT_EULA=Y: running this
# accepts Microsoft's license terms for them, for local use.
#
# dev settings: ALERT_E2E_DATABASE_URL (read access is enough), ALERT_E2E_EDGE_URL (the real edge, with {source} and
# {tier}; optional ALERT_E2E_EDGE_HEADER "Name: value"), and SQS (ALERT_E2E_SQS_PRIORITY_URL,
# ALERT_E2E_SQS_STANDARD_URL, optional ALERT_E2E_SQS_ACCESS_KEY_ID / _SECRET_ACCESS_KEY / _REGION) or Service Bus
# (ALERT_E2E_SERVICEBUS with Send rights, ALERT_E2E_SB_PRIORITY, ALERT_E2E_SB_STANDARD), or both. Dev runs v2 only
# (hybrid's S12 is local and CI only); ALERT_E2E_SOURCES picks the sources (default prometheus).
set -euo pipefail

cd "$(dirname "$0")/../.."
ROOT=$PWD
COMPOSE=(docker compose -f docker-compose.yml -f scripts/csm-compose/alert-e2e.compose.yml)
DB=csm_alert_e2e
WORK="${ALERT_E2E_WORK:-${TMPDIR:-/tmp}/alert-e2e}"
export ALERT_E2E_BIN_DIR="$WORK/bin"
export ALERT_E2E_RELATED_WINDOW="${ALERT_E2E_RELATED_WINDOW:-60s}"
SB_LOCAL="Endpoint=sb://127.0.0.1;SharedAccessKeyName=RootManageSharedAccessKey;SharedAccessKey=SAS_KEY_VALUE;UseDevelopmentEmulator=true;"

psql_db() { "${COMPOSE[@]}" exec -T postgres psql -v ON_ERROR_STOP=1 -U postgres -q "$@"; }
log() { printf '\n== %s\n' "$*"; }

require_base() {
  if ! "${COMPOSE[@]}" ps --status running --services | grep -qx postgres; then
    echo "the base stack's postgres is not running: docker compose up -d postgres" >&2
    exit 1
  fi
  # incident.created is published only when the base stack's Kafka is there; nothing in the alert flow needs it.
  if "${COMPOSE[@]}" ps --status running --services | grep -qx kafka; then
    export ALERT_E2E_EVENT_PUBLISHING=true
  else
    export ALERT_E2E_EVENT_PUBLISHING=false
  fi
}

# fresh_db builds the database from every migration, in the order make migrate applies them, and seeds the one user and
# service incidents need: a bare machine (CI) has no csm_platform to copy.
fresh_db() {
  log "building $DB from every migration"
  psql_db -d postgres -c "DROP DATABASE IF EXISTS $DB" -c "CREATE DATABASE $DB"
  psql_db -d postgres -c "DO \$\$ BEGIN IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'csm_app') THEN
    CREATE ROLE csm_app LOGIN PASSWORD 'devpassword'; END IF; END \$\$"
  # Some migrations backfill data an empty database does not have (seeded project types and the like) and fail here, as
  # they do in the pre-commit check's apply from empty. They are listed and skipped; any that the alert flow needs
  # (the alert, incident, work item and comment migrations) failing stops the run.
  local f n=0 failed=""
  for f in $(cd entity-service/migrations && { ls [0-9][0-9][0-9][0-9]_*.sql | sort; ls 1[0-9][0-9][0-9][0-9][0-9]_*.sql | sort;
             ls 0[0-9][0-9][0-9][0-9][0-9]_*.up.sql 2>/dev/null | sort || true; }); do
    if psql_db -d "$DB" < "entity-service/migrations/$f" >/dev/null 2>"$WORK/migrate.err"; then
      n=$((n + 1))
      continue
    fi
    failed="$failed $f"
    case "$f" in
      *alert*|*incident*|*work_item*|*comment*|*_user*|*service_table*|*group_table*)
        echo "migration $f failed, and the alert flow needs it:" >&2
        cat "$WORK/migrate.err" >&2
        exit 1 ;;
    esac
  done
  echo "$n migrations applied"
  [ -z "$failed" ] || echo "skipped (data backfills an empty database cannot take):$failed"
  psql_db -d "$DB" <<'SQL'
INSERT INTO "user" (id, created_on, updated_on, user_name, email, is_active)
VALUES ('00000000-0000-4000-8000-00000000e2e1', now(), now(), 'alert-e2e-caller', 'alert-e2e-caller@example.com', true)
ON CONFLICT DO NOTHING;
INSERT INTO service (id, created_on, updated_on, created_by, updated_by, name, number)
VALUES ('00000000-0000-4000-8000-00000000e2e2', now(), now(), 'alert-e2e', 'alert-e2e', 'Alert e2e service', 'SVC-E2E-1')
ON CONFLICT DO NOTHING;
SQL
}

# copy_db copies the local csm_platform (its users and services) and applies the alert migrations on top.
copy_db() {
  log "copying csm_platform to $DB and applying the alert migrations"
  psql_db -d postgres -c "DROP DATABASE IF EXISTS $DB" -c "CREATE DATABASE $DB"
  "${COMPOSE[@]}" exec -T postgres sh -c "pg_dump -U postgres --no-owner --no-privileges csm_platform | psql -q -U postgres -d $DB" >/dev/null 2>&1
  psql_db -d "$DB" -c "DROP TABLE IF EXISTS sre_alert CASCADE" -c "DROP SEQUENCE IF EXISTS sre_alert_seq" \
    -c "DROP TABLE IF EXISTS alert CASCADE" -c "DROP SEQUENCE IF EXISTS alert_seq"
  for f in 0306_alert.sql 0308_alert_columns.sql 0309_alert_drop_unused_columns.sql 0309_incident_open_alert_correlation_idx.sql \
    0310_incident_resolved_alert_correlation_idx.sql 0315_alert_pipeline.sql 0316_alert_trim_pipeline_columns.sql 0317_alert_rename_columns.sql 100029_alert_rls.sql; do
    psql_db -d "$DB" < "entity-service/migrations/$f" 2>&1 | grep -v 'NOTICE' || true
  done
}

wait_for() { # seconds description command...
  local secs=$1 what=$2; shift 2
  for _ in $(seq 1 "$secs"); do
    if "$@" >/dev/null 2>&1; then return 0; fi
    sleep 1
  done
  echo "timed out after ${secs}s waiting for $what" >&2
  return 1
}

start_service() { # mode
  export ALERT_E2E_MODE=$1
  local replacing=""
  if "${COMPOSE[@]}" ps --status running --services | grep -qx alert-entity-service; then replacing=1; fi
  "${COMPOSE[@]}" up -d --force-recreate --no-deps alert-entity-service >/dev/null
  if ! wait_for 60 "entity-service ($1)" sh -c "${COMPOSE[*]} logs alert-entity-service 2>&1 | grep -q 'alert pipeline running'"; then
    "${COMPOSE[@]}" logs --tail 40 alert-entity-service >&2
    exit 1
  fi
  if [ -n "$replacing" ]; then
    # The stopped container's last queue long poll (up to 20 s) can still take a message, which then waits out its
    # visibility timeout or lock before the new one gets it. Let it lapse, so timings measure the pipeline.
    sleep 25
  fi
  echo "entity-service running in $1"
}

up() {
  require_base
  mkdir -p "$ALERT_E2E_BIN_DIR"
  export ALERT_E2E_RUN="${ALERT_E2E_RUN:-$(date +%s)}"

  log "building entity-service for $(docker version --format '{{.Server.Arch}}')"
  (cd entity-service && GOOS=linux GOARCH="$(docker version --format '{{.Server.Arch}}')" CGO_ENABLED=0 \
    go build -o "$ALERT_E2E_BIN_DIR/entity-service" ./cmd/api)

  if [ "${ALERT_E2E_FRESH_DB:-}" = 1 ]; then fresh_db; else copy_db; fi
  psql_db -d "$DB" -c "GRANT USAGE ON SCHEMA public TO csm_app" -c "GRANT ALL ON ALL TABLES IN SCHEMA public TO csm_app" \
    -c "GRANT ALL ON ALL SEQUENCES IN SCHEMA public TO csm_app" -c "GRANT EXECUTE ON ALL FUNCTIONS IN SCHEMA public TO csm_app"
  ALERT_E2E_SERVICE_ID=$(psql_db -d "$DB" -Atc "SELECT id FROM service ORDER BY support_group_id IS NULL, created_on LIMIT 1")
  ALERT_E2E_CALLER_ID=$(psql_db -d "$DB" -Atc "SELECT id FROM \"user\" WHERE is_active ORDER BY created_on LIMIT 1")
  if [ -z "$ALERT_E2E_SERVICE_ID" ] || [ -z "$ALERT_E2E_CALLER_ID" ]; then
    echo "csm_platform has no service or no active user to raise incidents with; seed the base stack first" >&2
    exit 1
  fi
  printf 'ALERT_E2E_RUN=%s\nALERT_E2E_SERVICE_ID=%s\nALERT_E2E_CALLER_ID=%s\n' "$ALERT_E2E_RUN" "$ALERT_E2E_SERVICE_ID" "$ALERT_E2E_CALLER_ID" > "$WORK/ids.env"

  log "starting mock-oidc, LocalStack SQS and the Service Bus emulator"
  # The service under test loads mock-oidc's JWKS at start and is started with --no-deps, so start it here.
  "${COMPOSE[@]}" up -d mock-oidc alert-localstack alert-sqledge alert-servicebus >/dev/null
  wait_for 60 "mock-oidc" sh -c "[ \"\$(docker inspect -f '{{.State.Health.Status}}' \$(${COMPOSE[*]} ps -q mock-oidc))\" = healthy ]"
  wait_for 90 "LocalStack" curl -sf http://127.0.0.1:4566/_localstack/health
  local q
  "${COMPOSE[@]}" exec -T alert-localstack awslocal sqs create-queue --queue-name alert-dlq-e2e >/dev/null
  for q in alert-priority-e2e alert-standard-e2e; do
    "${COMPOSE[@]}" exec -T alert-localstack awslocal sqs create-queue --queue-name "$q" --attributes \
      '{"VisibilityTimeout":"30","RedrivePolicy":"{\"deadLetterTargetArn\":\"arn:aws:sqs:us-east-1:000000000000:alert-dlq-e2e\",\"maxReceiveCount\":\"10\"}"}' >/dev/null
  done
  if ! wait_for 240 "the Service Bus emulator" sh -c "${COMPOSE[*]} logs alert-servicebus 2>&1 | grep -q 'Emulator Service is Successfully Up'"; then
    "${COMPOSE[@]}" logs --tail 40 alert-servicebus >&2
    exit 1
  fi

  export ALERT_E2E_SERVICE_ID ALERT_E2E_CALLER_ID
  start_service v2
}

run_mode() { # mode
  # shellcheck disable=SC1091
  set -a; . "$WORK/ids.env"; set +a
  start_service "$1"
  log "harness: $1"
  local rc=0
  local pg
  pg=$("${COMPOSE[@]}" ps -q postgres)
  (cd entity-service && ALERT_E2E=1 ALERT_E2E_MODE="$1" ALERT_E2E_TARGET=local ALERT_E2E_POSTGRES_CONTAINER="$pg" \
    ALERT_E2E_DATABASE_URL="postgres://postgres:devpassword@127.0.0.1:5433/$DB?sslmode=disable" \
    AWS_ENDPOINT_URL=http://127.0.0.1:4566 AWS_REGION=us-east-1 \
    ALERT_E2E_SQS_PRIORITY_URL=http://sqs.us-east-1.localhost.localstack.cloud:4566/000000000000/alert-priority-e2e \
    ALERT_E2E_SQS_STANDARD_URL=http://sqs.us-east-1.localhost.localstack.cloud:4566/000000000000/alert-standard-e2e \
    ALERT_E2E_SQS_DLQ_URL=http://sqs.us-east-1.localhost.localstack.cloud:4566/000000000000/alert-dlq-e2e \
    ALERT_E2E_SERVICEBUS="$SB_LOCAL" ALERT_E2E_SB_PRIORITY=alert-priority-e2e ALERT_E2E_SB_STANDARD=alert-standard-e2e \
    go test ./internal/server/ -run 'TestServeAlertE2EHarness' -count=1 -v -timeout 25m) || rc=$?
  if [ "$rc" -eq 0 ] && [ "$1" = hybrid ]; then
    # Hybrid keeps nothing in the database of what it would have done; its shadow decisions are only logged.
    if ! "${COMPOSE[@]}" logs alert-entity-service 2>&1 | grep 'alert shadowed' | grep -q 'WOULD_'; then
      echo "hybrid logged no shadow decision" >&2
      rc=1
    fi
  fi
  if [ "$rc" -ne 0 ]; then
    echo "--- entity-service log (last 60 lines)" >&2
    "${COMPOSE[@]}" logs --tail 60 alert-entity-service >&2
    return "$rc"
  fi
}

run() {
  require_base
  run_mode v2
  run_mode hybrid
  log "all scenarios passed"
}

dev() {
  : "${ALERT_E2E_DATABASE_URL:?set ALERT_E2E_DATABASE_URL to the dev database; read access is enough}"
  if [ "${ALERT_E2E_DEV_CONFIRM:-}" != yes ]; then
    echo "The dev target sends real alerts to the dev queues and raises real incidents there (services named e2e-...)," >&2
    echo "which may page whoever the dev environment pages. Set ALERT_E2E_DEV_CONFIRM=yes to run it." >&2
    exit 2
  fi
  if [ "${ALERT_E2E_MODE:-v2}" != v2 ]; then
    echo "The dev target runs v2 only: hybrid's scenario (S12) runs locally and in CI only. Unset ALERT_E2E_MODE." >&2
    exit 2
  fi
  export ALERT_E2E_RUN="${ALERT_E2E_RUN:-dev$(date +%s)}"
  log "harness against the dev environment (v2)"
  (cd entity-service && ALERT_E2E=1 ALERT_E2E_TARGET=dev ALERT_E2E_MODE=v2 \
    go test ./internal/server/ -run 'TestServeAlertE2EHarness' -count=1 -v -timeout 15m)
}

observe() {
  : "${ALERT_E2E_DATABASE_URL:?set ALERT_E2E_DATABASE_URL to the database to read the alerts from; read access is enough}"
  log "real alerts received (read only, nothing is sent)"
  (cd entity-service && ALERT_E2E_OBSERVE=1 go test ./internal/server/ -run 'TestServeAlertObserve' -count=1 -v -timeout 2h)
}

ci() {
  export ALERT_E2E_FRESH_DB=1
  log "starting postgres"
  "${COMPOSE[@]}" up -d postgres >/dev/null
  wait_for 90 "postgres" sh -c "${COMPOSE[*]} exec -T postgres pg_isready -U postgres"
  trap down EXIT
  up
  run
}

down() {
  "${COMPOSE[@]}" rm -sfv alert-entity-service alert-servicebus alert-sqledge alert-localstack >/dev/null 2>&1 || true
  psql_db -d postgres -c "DROP DATABASE IF EXISTS $DB" >/dev/null 2>&1 || true
  rm -rf "$WORK"
  echo "alert e2e removed"
}

case "${1:-all}" in
  up) up ;;
  run) run ;;
  down) down ;;
  dev) dev ;;
  observe) observe ;;
  ci) ci ;;
  all)
    if [ "${ALERT_E2E_KEEP:-}" != 1 ]; then trap down EXIT; fi
    up
    run
    ;;
  *) sed -n '18,47p' "$0"; exit 2 ;;
esac
