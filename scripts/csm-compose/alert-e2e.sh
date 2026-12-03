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
# The SRE alert pipeline (v2) end to end, on the local stack, before staging.
#
# Sends real (scrubbed) sample alerts of every source to AWS SQS (LocalStack) and Azure Service Bus (the emulator),
# lets the entity-service build under test store, publish and decide them through the local Kafka, and checks every
# step in the database and the queues: the raw body as sent, the canonical alert, the incident each alert is linked
# to, a work note per repeat, unreadable messages dead-lettered, the queues left empty; in hybrid, the logged shadow
# decisions. The scenarios are in entity-service/internal/server/alert_e2e_harness_test.go.
#
# Needs the base stack's postgres and kafka running and migrated (docker compose up -d postgres kafka; the base
# database is only copied, never changed). The Service Bus emulator and SQL Edge start with ACCEPT_EULA=Y: running
# this accepts Microsoft's license terms for them, for local use.
#
# Usage:
#   alert-e2e.sh            up, run, then down (ALERT_E2E_KEEP=1 keeps everything for a look afterwards)
#   alert-e2e.sh up         build entity-service, copy the database, start the queues and the service
#   alert-e2e.sh run        run the harness: v2 (E1-E5), then hybrid (E11)
#   alert-e2e.sh down       remove the containers, the database and the topic
set -euo pipefail

cd "$(dirname "$0")/../.."
ROOT=$PWD
COMPOSE=(docker compose -f docker-compose.yml -f scripts/csm-compose/alert-e2e.compose.yml)
DB=csm_alert_e2e
TOPIC=alert-events-e2e
WORK="${ALERT_E2E_WORK:-${TMPDIR:-/tmp}/alert-e2e}"
export ALERT_E2E_BIN_DIR="$WORK/bin"
export ALERT_E2E_RELATED_WINDOW="${ALERT_E2E_RELATED_WINDOW:-60s}"
SB_LOCAL="Endpoint=sb://127.0.0.1;SharedAccessKeyName=RootManageSharedAccessKey;SharedAccessKey=SAS_KEY_VALUE;UseDevelopmentEmulator=true;"

psql_db() { "${COMPOSE[@]}" exec -T postgres psql -v ON_ERROR_STOP=1 -U postgres -q "$@"; }
log() { printf '\n== %s\n' "$*"; }

require_base() {
  for s in postgres kafka; do
    if ! "${COMPOSE[@]}" ps --status running --services | grep -qx "$s"; then
      echo "the base stack's $s is not running: docker compose up -d postgres kafka" >&2
      exit 1
    fi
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
  if ! wait_for 60 "entity-service ($1)" sh -c "${COMPOSE[*]} logs alert-entity-service 2>&1 | grep -q 'alert processor running'"; then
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

  log "copying csm_platform to $DB and applying the alert migrations"
  psql_db -d postgres -c "DROP DATABASE IF EXISTS $DB" -c "CREATE DATABASE $DB"
  "${COMPOSE[@]}" exec -T postgres sh -c "pg_dump -U postgres --no-owner --no-privileges csm_platform | psql -q -U postgres -d $DB" >/dev/null 2>&1
  psql_db -d "$DB" -c "DROP TABLE IF EXISTS sre_alert CASCADE" -c "DROP SEQUENCE IF EXISTS sre_alert_seq" \
    -c "DROP TABLE IF EXISTS alert CASCADE" -c "DROP SEQUENCE IF EXISTS alert_seq"
  for f in 0306_alert.sql 0308_alert_columns.sql 0309_alert_drop_unused_columns.sql 0309_incident_open_alert_correlation_idx.sql \
    0310_incident_resolved_alert_correlation_idx.sql 0315_alert_pipeline.sql 0316_alert_trim_pipeline_columns.sql 100029_alert_rls.sql; do
    psql_db -d "$DB" < "entity-service/migrations/$f" 2>&1 | grep -v 'NOTICE' || true
  done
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

  log "creating the Kafka topic $TOPIC"
  "${COMPOSE[@]}" exec -T kafka /opt/kafka/bin/kafka-topics.sh --bootstrap-server localhost:9092 \
    --create --if-not-exists --topic "$TOPIC" --partitions 4 --replication-factor 1 >/dev/null

  export ALERT_E2E_SERVICE_ID ALERT_E2E_CALLER_ID
  start_service v2
}

run_mode() { # mode
  # shellcheck disable=SC1091
  set -a; . "$WORK/ids.env"; set +a
  start_service "$1"
  log "harness: $1"
  local rc=0 kafka
  kafka=$("${COMPOSE[@]}" ps -q kafka)
  (cd entity-service && ALERT_E2E=1 ALERT_E2E_MODE="$1" \
    ALERT_E2E_DATABASE_URL="postgres://postgres:devpassword@127.0.0.1:5433/$DB?sslmode=disable" \
    AWS_ENDPOINT_URL=http://127.0.0.1:4566 AWS_REGION=us-east-1 \
    ALERT_E2E_SQS_PRIORITY_URL=http://sqs.us-east-1.localhost.localstack.cloud:4566/000000000000/alert-priority-e2e \
    ALERT_E2E_SQS_STANDARD_URL=http://sqs.us-east-1.localhost.localstack.cloud:4566/000000000000/alert-standard-e2e \
    ALERT_E2E_SQS_DLQ_URL=http://sqs.us-east-1.localhost.localstack.cloud:4566/000000000000/alert-dlq-e2e \
    ALERT_E2E_SERVICEBUS="$SB_LOCAL" ALERT_E2E_SB_PRIORITY=alert-priority-e2e ALERT_E2E_SB_STANDARD=alert-standard-e2e \
    ALERT_E2E_KAFKA_CONTAINER="$kafka" \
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

down() {
  # A failure scenario may have left Kafka paused.
  docker unpause "$("${COMPOSE[@]}" ps -aq kafka)" >/dev/null 2>&1 || true
  "${COMPOSE[@]}" rm -sfv alert-entity-service alert-servicebus alert-sqledge alert-localstack >/dev/null 2>&1 || true
  psql_db -d postgres -c "DROP DATABASE IF EXISTS $DB" >/dev/null 2>&1 || true
  "${COMPOSE[@]}" exec -T kafka /opt/kafka/bin/kafka-topics.sh --bootstrap-server localhost:9092 --delete --topic "$TOPIC" >/dev/null 2>&1 || true
  rm -rf "$WORK"
  echo "alert e2e removed"
}

case "${1:-all}" in
  up) up ;;
  run) run ;;
  down) down ;;
  all)
    if [ "${ALERT_E2E_KEEP:-}" != 1 ]; then trap down EXIT; fi
    up
    run
    ;;
  *) sed -n '18,36p' "$0"; exit 2 ;;
esac
