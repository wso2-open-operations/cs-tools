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
#   alert-e2e.sh smart      local: up, then S16-S19 against the real model: the smart incident flow on, csm-ai-integration-service
#                           calling Claude with the key in ALERT_E2E_AI_ENV_FILE (a file outside the repository holding
#                           ANTHROPIC_API_KEY and CLAUDE_BASE_URL; passed to compose, never printed). Billed: normally three
#                           model calls per run (S16 one, S17 and S19 none, S18 two); a retried call (the SDK's one retry, or entity-service retrying a failed
#                           window) is billed again. ALERT_E2E_KEEP=1 keeps everything afterwards
#   alert-e2e.sh demo [n|name]   local: a narrated smart incident demo, picked from a numbered list (Enter = the last
#                           one run; a number or name skips the list): 1 group (S16's alerts, then two more inside their
#                           window, to a smart incident left open; one model call), 2 recover (no model call), 3 continue
#                           (two windows, two smart incidents; two model calls), 4 default-service (no model call),
#                           5 fallback (stops csm-ai-integration-service for the run; no model call), 6 services (three
#                           services, three smart incidents; three model calls), 7 two-causes (one window, two
#                           smart incidents; one model call). The local portal
#                           and csm-notification-service are pointed at it, and its cards go to the Chat space whose
#                           webhook is in ALERT_E2E_DEMO_CHAT_FILE (outside the repository, ALERT_E2E_DEMO_CHAT_WEBHOOK=<url>),
#                           and only there, whatever room the group has. Stays up until 'alert-e2e.sh down'.
#                           Needs the base stack's kafka running (incident.created, so the Chat cards); refuses without it
#   alert-e2e.sh demo-dev [n|name]   the same list against the dev environment (5 excepted), no containers: the same
#                           narration, through dev's alert API (ALERT_E2E_EDGE_URL, e.g.
#                           https://<user>:<password>@<alert API>/{source}; the APIM key is asked for, hidden, unless
#                           ALERT_E2E_EDGE_HEADER is set) and dev's database (ALERT_E2E_DATABASE_URL, read access).
#                           ALERT_E2E_PORTAL_URL prints the dev portal link. Raises real incidents there (left open);
#                           needs ALERT_E2E_DEV_CONFIRM=yes, and says first what the chosen demo raises and costs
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

SELF="$(cd "$(dirname "$0")" && pwd)/$(basename "$0")" # the usage below is printed from it after the cd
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

# DEMOS are the narrated smart incident demos, numbered as the menu shows them: key|title|billed model calls|where it
# runs (both, or local only)|what it raises. In step with demoScenarios in entity-service/internal/server/
# alert_e2e_demo_test.go (TestDemoMenuMatchesTheHarness checks it).
DEMOS=(
  "group|Group related alerts: one window, late alerts join it, AI analysis, smart incident and its notes|1|both|5 alert incidents and 1 smart incident"
  "recover|Every alert type recovers inside its window: no smart incident, no model call|0|both|2 alert incidents, no smart incident"
  "continue|The problem grows after its window closed: the next window continues the smart incident|2|both|5 alert incidents and 2 smart incidents"
  "default-service|Alerts with no service of their own (the Default service) are never grouped|0|both|3 alert incidents, no smart incident"
  "fallback|The AI service is down: every alert still gets its incident and the window falls back|0|local|3 alert incidents, no smart incident"
  "services|Three services fail for different reasons: each gets its own smart incident|3|both|9 alert incidents and 3 smart incidents"
  "two-causes|Two unrelated failures of one service at once: the AI separates them into two smart incidents|1|both|6 alert incidents and 2 smart incidents"
)

# DEMO_STATE keeps the last demo run on each target, outside the repository.
DEMO_STATE="${XDG_STATE_HOME:-$HOME/.local/state}/alert-e2e"

demo_field() { # entry field(1-5)
  local IFS='|' f
  read -ra f <<< "$1"
  printf '%s' "${f[$(($2 - 1))]}"
}

# demo_key prints the key of the demo a choice names (its number or key, any case), for the target; it prints nothing
# and returns 1 for no such demo, 2 for a local-only one on dev.
demo_key() { # target choice
  local choice i=0 e
  choice=$(printf '%s' "$2" | tr '[:upper:]' '[:lower:]' | tr -d '[:space:]')
  for e in "${DEMOS[@]}"; do
    i=$((i + 1))
    if [ "$choice" = "$i" ] || [ "$choice" = "$(demo_field "$e" 1)" ]; then
      if [ "$1" = dev ] && [ "$(demo_field "$e" 4)" = local ]; then return 2; fi
      demo_field "$e" 1
      return 0
    fi
  done
  return 1
}

# demo_choice prints the key of the demo to run on a target (local or dev): the one named (an argument, else
# ALERT_E2E_DEMO), else the one picked from the numbered menu, where Enter takes the last demo run on that target (the
# first before any). Without a terminal (CI), or ALERT_E2E_DEMO_ASK=1, it does not ask: it takes that default. The choice
# is not remembered here: remember_demo does that once the demo starts. The menu goes to stderr, the key to stdout.
demo_choice() { # target [name]
  local target=$1 named=${2:-${ALERT_E2E_DEMO:-}} file last="" key rc i=0 e answer
  file="$DEMO_STATE/last-demo-$target"
  [ -f "$file" ] && last=$(head -1 "$file")
  if [ -n "$named" ]; then
    key=$(demo_key "$target" "$named") && rc=0 || rc=$?
    case $rc in
      1) echo "no demo '$named': pick 1-${#DEMOS[@]} or a name ($(for e in "${DEMOS[@]}"; do printf '%s ' "$(demo_field "$e" 1)"; done))" >&2; return 2 ;;
      2) echo "demo '$named' is local only: it stops a service of the local stack. Run it with 'alert-e2e.sh demo'." >&2; return 2 ;;
    esac
  else
    key=$(demo_key "$target" "$last" 2>/dev/null) || key=$(demo_field "${DEMOS[0]}" 1)
    local def_n=0
    for e in "${DEMOS[@]}"; do i=$((i + 1)); [ "$(demo_field "$e" 1)" = "$key" ] && def_n=$i; done
    if [ -t 0 ] || [ "${ALERT_E2E_DEMO_ASK:-}" = 1 ]; then
      {
        echo
        echo "Smart incident demos ($target):"
        i=0
        for e in "${DEMOS[@]}"; do
          i=$((i + 1))
          local calls note
          calls=$(demo_field "$e" 3)
          case $calls in 0) note="no model call" ;; 1) note="1 billed model call" ;; *) note="$calls billed model calls" ;; esac
          if [ "$target" = dev ] && [ "$(demo_field "$e" 4)" = local ]; then note="local only"; fi
          printf '  %d) %-16s %s\n     %-16s raises %s; %s\n' "$i" "$(demo_field "$e" 1)" "$(demo_field "$e" 2)" "" "$(demo_field "$e" 5)" "$note"
        done
      } >&2
      while :; do
        printf 'Pick a demo [1-%d or its name; Enter = %d %s]: ' "${#DEMOS[@]}" "$def_n" "$key" >&2
        IFS= read -r answer || answer=""
        [ -n "$answer" ] || break
        local picked
        picked=$(demo_key "$target" "$answer") && rc=0 || rc=$?
        case $rc in
          0) key=$picked; break ;;
          1) echo "  no demo '$answer'" >&2 ;;
          2) echo "  '$answer' is local only: it stops a service of the local stack" >&2 ;;
        esac
      done
    else
      local cmd=demo
      [ "$target" = dev ] && cmd=demo-dev
      echo "demo: $key (the last one run on $target; name another with 'alert-e2e.sh $cmd <number|name>')" >&2
    fi
  fi
  printf '%s\n' "$key"
}

# remember_demo makes ALERT_E2E_DEMO the last demo run on a target, the menu's default. Called as the demo starts, so
# one that was only picked, or stopped at a check or the dev confirmation, does not replace it.
remember_demo() { # target
  { mkdir -p "$DEMO_STATE" && printf '%s\n' "$ALERT_E2E_DEMO" > "$DEMO_STATE/last-demo-$1"; } ||
    echo "could not remember the demo in $DEMO_STATE: the menu's default stays as it was" >&2
}

# demo_cleanup stops the Chat follower and starts the AI service again if the fallback demo stopped it. It runs when
# the demo ends and, through demo_traps, on whatever else ends the script. Signals are ignored meanwhile (docker
# compose too), so a second Ctrl-C cannot leave the AI service stopped. It fails when the AI service could not be
# started, and leaves that to do: demo_traps tries once more as the script ends, which then never ends as passed.
DEMO_FOLLOWER=""
DEMO_AI_STOPPED=""
demo_cleanup() {
  trap '' INT TERM
  if [ -n "$DEMO_FOLLOWER" ]; then
    kill -- -"$DEMO_FOLLOWER" 2>/dev/null || true
    wait "$DEMO_FOLLOWER" 2>/dev/null || true # reaped quietly: bash 3.2 would print "Terminated"
    DEMO_FOLLOWER=""
  fi
  if [ -n "$DEMO_AI_STOPPED" ]; then
    log "starting csm-ai-integration-service again"
    if ! "${COMPOSE[@]}" start csm-ai-integration-service; then
      echo "csm-ai-integration-service could not be started again: run 'docker compose start csm-ai-integration-service'" >&2
      return 1
    fi
    DEMO_AI_STOPPED=""
  fi
}

demo_exit() { # the script's exit code: kept, unless it is 0 and the cleanup fails
  local code=$1
  demo_cleanup || [ "$code" -ne 0 ] || code=1
  exit "$code"
}

demo_traps() {
  trap 'demo_exit $?' EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM
}

# compose_files_of prints, one per line, the compose files a running service was started with (its compose label),
# leaving out the alert e2e overlays; docker-compose.yml when none is left. A file that no longer exists is kept: the
# caller decides, so a service is never recreated from fewer files than it was started with.
compose_files_of() { # service
  local id files="" f out=() all=()
  id=$(docker compose -f docker-compose.yml ps -aq "$1" 2>/dev/null | head -1 || true)
  if [ -n "$id" ]; then
    files=$(docker inspect "$id" --format '{{index .Config.Labels "com.docker.compose.project.config_files"}}' 2>/dev/null || true)
  fi
  [ -z "$files" ] || IFS=, read -ra all <<< "$files"
  for f in ${all[@]+"${all[@]}"}; do
    case "$f" in */alert-e2e*.compose.yml) continue ;; esac
    out+=("$f")
  done
  [ "${#out[@]}" -gt 0 ] || out=("$ROOT/docker-compose.yml")
  printf '%s\n' "${out[@]}"
}

# require_kafka stops the demo before anything starts when the base stack's Kafka is down: the run would pass, but
# incident.created would not be published, so no Chat card would be sent.
require_kafka() {
  if ! "${COMPOSE[@]}" ps --status running --services | grep -qx kafka; then
    echo "the demo needs the base stack's kafka: without it incident.created is not published and no Chat card is sent." >&2
    echo "Start it (docker compose up -d kafka) and run the demo again." >&2
    exit 1
  fi
}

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
  for f in $(cd entity-service/migrations && { ls [0-9][0-9][0-9][0-9]_*.sql | sort; ls 1[0-9][0-9][0-9][0-9][0-9]_*.sql | sort; }); do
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
  for f in 0377_alert.sql 0378_alert_columns.sql 0379_alert_drop_unused_columns.sql 0380_incident_open_alert_correlation_idx.sql \
    0381_incident_resolved_alert_correlation_idx.sql 0384_alert_pipeline.sql 0385_alert_trim_pipeline_columns.sql 0386_alert_rename_columns.sql 100036_alert_rls.sql \
    0387_smart_incident_tables.sql 0388_smart_incident_plan_and_retention.sql 100038_smart_incident_rls.sql; do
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

# check_ai_env_file stops unless ALERT_E2E_AI_ENV_FILE is a readable file outside the repository. Both paths are
# resolved first (realpath), so a symlink outside the repository to a file inside it, a symlinked directory into it, or
# the repository reached through a symlink is still refused.
check_ai_env_file() {
  : "${ALERT_E2E_AI_ENV_FILE:?set ALERT_E2E_AI_ENV_FILE to a file outside the repository holding ANTHROPIC_API_KEY and CLAUDE_BASE_URL}"
  if [ ! -f "$ALERT_E2E_AI_ENV_FILE" ] || [ ! -r "$ALERT_E2E_AI_ENV_FILE" ]; then
    echo "ALERT_E2E_AI_ENV_FILE ($ALERT_E2E_AI_ENV_FILE) is not a readable file" >&2
    exit 2
  fi
  local file root
  file="$(realpath "$ALERT_E2E_AI_ENV_FILE")" && root="$(realpath "$ROOT")" || exit 2
  case "$file" in
    "$root"/*) echo "ALERT_E2E_AI_ENV_FILE is inside the repository; keep the model key outside it" >&2; exit 2 ;;
  esac
}

# smart runs S16-S19: the smart incident flow end to end with the real model (group, recover, continue, Default service). The e2e entity-service is restarted with the
# smart overlay (mode on, a short window, the AI service's URL), and csm-ai-integration-service gets the model key from
# ALERT_E2E_AI_ENV_FILE through compose's --env-file, so the key is never on a command line or in a log.
smart_start() {
  check_ai_env_file
  require_base
  # shellcheck disable=SC1091
  set -a; . "$WORK/ids.env"; set +a
  local ai=(docker compose --env-file "$ALERT_E2E_AI_ENV_FILE" -f docker-compose.yml -f scripts/csm-compose/alert-e2e.compose.yml)
  # down stops an AI service this run started, and puts back the stack's own configuration (no model key from the
  # file) on one that was already running, so the run never leaves the test's key and gateway behind.
  if "${COMPOSE[@]}" ps --status running --services | grep -qx csm-ai-integration-service; then
    touch "$WORK/replaced-ai-service"
  else
    touch "$WORK/started-ai-service"
  fi
  log "starting csm-ai-integration-service with the model key from ALERT_E2E_AI_ENV_FILE"
  "${ai[@]}" up -d --build --force-recreate --no-deps csm-ai-integration-service >/dev/null
  wait_for 120 "csm-ai-integration-service" curl -sf http://127.0.0.1:8087/health
  if ! "${COMPOSE[@]}" logs csm-ai-integration-service 2>&1 | grep 'model calls' | tail -1 | grep -q 'enabled=true'; then
    echo "csm-ai-integration-service started without a model key: check ALERT_E2E_AI_ENV_FILE" >&2
    exit 1
  fi

  COMPOSE+=(-f scripts/csm-compose/alert-e2e.smart.compose.yml)
}

smart() {
  smart_start
  start_service v2
  log "harness: smart (S16-S19, real model)"
  local rc=0
  (cd entity-service && ALERT_E2E=1 ALERT_E2E_MODE=smart ALERT_E2E_TARGET=local \
    ALERT_E2E_DATABASE_URL="postgres://postgres:devpassword@127.0.0.1:5433/$DB?sslmode=disable" \
    ALERT_E2E_ENTITY_URL="http://127.0.0.1:${ALERT_E2E_ENTITY_PORT:-8095}" ALERT_E2E_OIDC_URL=http://127.0.0.1:9100 \
    ALERT_E2E_SMART_WINDOW="${ALERT_E2E_SMART_WINDOW:-20s}" \
    AWS_ENDPOINT_URL=http://127.0.0.1:4566 AWS_REGION=us-east-1 \
    ALERT_E2E_SQS_PRIORITY_URL=http://sqs.us-east-1.localhost.localstack.cloud:4566/000000000000/alert-priority-e2e \
    ALERT_E2E_SQS_STANDARD_URL=http://sqs.us-east-1.localhost.localstack.cloud:4566/000000000000/alert-standard-e2e \
    ALERT_E2E_SQS_DLQ_URL=http://sqs.us-east-1.localhost.localstack.cloud:4566/000000000000/alert-dlq-e2e \
    ALERT_E2E_SERVICEBUS="$SB_LOCAL" ALERT_E2E_SB_PRIORITY=alert-priority-e2e ALERT_E2E_SB_STANDARD=alert-standard-e2e \
    go test ./internal/server/ -run 'TestServeAlertE2EHarness' -count=1 -v -timeout 15m) || rc=$?
  log "model calls: token usage and estimated cost (counts only)"
  "${COMPOSE[@]}" logs --no-log-prefix csm-ai-integration-service 2>&1 | grep 'smart incident analyse: token usage' || echo "no model call was made"
  if [ "$rc" -ne 0 ]; then
    echo "--- entity-service log (smart incident lines)" >&2
    "${COMPOSE[@]}" logs alert-entity-service 2>&1 | grep -i 'smart incident' | tail -20 >&2
    echo "--- csm-ai-integration-service log (last 20 lines; counts only, never alert text)" >&2
    "${COMPOSE[@]}" logs --tail 20 csm-ai-integration-service >&2
    return "$rc"
  fi
}

# demo runs the narrated smart incident demo in ALERT_E2E_DEMO (picked by demo_choice), followed step by step; what
# it raises stays open. The local portal and csm-notification-service are pointed at the e2e stack (alert-e2e.demo.compose.yml)
# so the incident opens in the portal and its card reaches the Chat space in ALERT_E2E_DEMO_CHAT_FILE. Everything stays
# up afterwards; `alert-e2e.sh down` removes it and recreates the portal and notification service from the compose files
# they were started with (sre-e2e.compose.yml included).
demo() {
  local spaces="" fanout="" chat_file="${ALERT_E2E_DEMO_CHAT_FILE:-}"
  smart_start
  COMPOSE+=(-f scripts/csm-compose/alert-e2e.demo.compose.yml)
  start_service v2
  local group
  # Bound as a psql variable (stdin, since -c does not expand them), never spliced into the SQL.
  group=$(psql_db -d "$DB" -At -v sid="$ALERT_E2E_SERVICE_ID" <<< "SELECT g.name FROM service s JOIN \"group\" g ON g.id = s.support_group_id WHERE s.id = :'sid'")
  if [ -n "$chat_file" ]; then
    case "$(cd "$(dirname "$chat_file")" && pwd -P)/" in
      "$ROOT"/*) echo "ALERT_E2E_DEMO_CHAT_FILE is inside the repository; keep the webhook outside it" >&2; exit 2 ;;
    esac
    # The file holds ALERT_E2E_DEMO_CHAT_WEBHOOK=<the space's incoming webhook URL>; it is read here and never printed.
    # The webhook is registered under the audience "#alert-e2e-demo" and the group fanned out to it alone
    # (INCIDENT_CHAT_FANOUT wins over the Alert Settings rooms and the default-group fanout; no mapped group starts
    # with "#"), so every card goes to that space whatever the group's own room is.
    if [ -z "$group" ]; then
      echo "the demo service has no support group, so its incidents have no group to route to ALERT_E2E_DEMO_CHAT_FILE's space" >&2
      exit 1
    fi
    spaces=$(ALERT_E2E_DEMO_GROUP="$group" python3 -c '
import json, os, sys
hook = ""
for line in open(sys.argv[1]):
    k, _, v = line.strip().partition("=")
    if k == "ALERT_E2E_DEMO_CHAT_WEBHOOK":
        hook = v.strip().strip("\"")
if not hook.startswith("https://chat.googleapis.com/"):
    sys.exit("ALERT_E2E_DEMO_CHAT_WEBHOOK in ALERT_E2E_DEMO_CHAT_FILE is not a Google Chat webhook URL")
print(json.dumps({"#alert-e2e-demo": hook}))' "$chat_file")
    fanout=$(ALERT_E2E_DEMO_GROUP="$group" python3 -c 'import json, os; print(json.dumps({os.environ["ALERT_E2E_DEMO_GROUP"]: ["#alert-e2e-demo"]}))')
  else
    echo "ALERT_E2E_DEMO_CHAT_FILE is not set: incident cards go where the notification service already routes them" >&2
  fi
  # The base stack may run these two with overlays of its own (sre-e2e.compose.yml puts the notification service
  # behind entity-gateway-shim, which its entity calls and team Chat rooms need). Keep the files each was started
  # with, put them under the demo overlay, and recreate from them on down.
  # A file one was started with that is gone stops the demo here, before anything is rewired: down could not put the
  # service back as it was.
  local svc f
  for svc in csm-portal-backend csm-notification-service; do
    if [ ! -f "$WORK/demo-files-$svc" ]; then
      compose_files_of "$svc" > "$WORK/demo-files-$svc.new"
      while IFS= read -r f; do
        if [ ! -f "$f" ]; then
          rm -f "$WORK/demo-files-$svc.new"
          echo "$svc was started with $f, which no longer exists: restart it from its compose files, then run the demo again" >&2
          exit 1
        fi
      done < "$WORK/demo-files-$svc.new"
      mv "$WORK/demo-files-$svc.new" "$WORK/demo-files-$svc"
    fi
  done
  touch "$WORK/demo-rewired"
  log "pointing the local portal and csm-notification-service at the e2e stack (incident group: ${group:-none})"
  for svc in csm-portal-backend csm-notification-service; do
    local files=() f
    while IFS= read -r f; do [ -z "$f" ] || files+=(-f "$f"); done < "$WORK/demo-files-$svc"
    ALERT_E2E_DEMO_CHAT_SPACES="$spaces" ALERT_E2E_DEMO_CHAT_FANOUT="$fanout" docker compose "${files[@]}" -f scripts/csm-compose/alert-e2e.compose.yml \
      -f scripts/csm-compose/alert-e2e.smart.compose.yml -f scripts/csm-compose/alert-e2e.demo.compose.yml \
      up -d --force-recreate --no-deps "$svc" >/dev/null
  done
  wait_for 90 "csm-notification-service" sh -c "${COMPOSE[*]} logs csm-notification-service 2>&1 | grep -q 'consumer'"

  local entry e
  for e in "${DEMOS[@]}"; do [ "$(demo_field "$e" 1)" = "$ALERT_E2E_DEMO" ] && entry=$e; done
  log "demo $ALERT_E2E_DEMO: $(demo_field "$entry" 2)"
  remember_demo local
  demo_traps # before the AI service is stopped, so whatever ends the script from here on starts it again
  if [ "$ALERT_E2E_DEMO" = fallback ]; then
    log "stopping csm-ai-integration-service: the creator cannot reach the AI during this demo"
    DEMO_AI_STOPPED=1
    "${COMPOSE[@]}" stop csm-ai-integration-service >/dev/null
    export ALERT_E2E_DEMO_AI_DOWN=1
  fi
  # Chat: the notification service logs a smart incident's incident.created ("not calling") and any card it could not
  # post; nothing else, so these lines are shown as they come.
  # The follower is a job of its own (set -m gives it its own process group), so stopping it stops the whole pipeline
  # (docker compose logs, grep, sed), not just its last command; an interrupted run stops it too.
  set -m
  { "${COMPOSE[@]}" logs -f --since 1s --no-log-prefix csm-notification-service 2>/dev/null |
    grep --line-buffered -E 'smart incident|chat (space|alert)|SRE room|did not take the card' |
    sed -u -E -e 's/.*msg="[a-z]+: ([^"]*)".* number=([A-Z]+[0-9]+).*/   [chat] \2: \1/; t' \
      -e 's/.*msg="[a-z]+: ([^"]*)".* incident=([A-Z]+[0-9]+).*/   [chat] \2: \1/; t' \
      -e 's/.*msg="[a-z]+: ([^"]*)".*incidentId=([0-9a-f]{8})[^ ]*.*/   [chat] incident \2...: \1/; t' \
      -e 's/.*msg="[a-z]+: ([^"]*)".*/   [chat] \1/'; } </dev/null &
  DEMO_FOLLOWER=$!
  set +m
  local rc=0
  (cd entity-service && ALERT_E2E=1 ALERT_E2E_MODE=demo ALERT_E2E_TARGET=local ALERT_E2E_DEMO="$ALERT_E2E_DEMO" \
    ALERT_E2E_DATABASE_URL="postgres://postgres:devpassword@127.0.0.1:5433/$DB?sslmode=disable" \
    ALERT_E2E_SMART_WINDOW="${ALERT_E2E_SMART_WINDOW:-20s}" ALERT_E2E_DEMO_RESULT_FILE="$WORK/demo-result" \
    AWS_ENDPOINT_URL=http://127.0.0.1:4566 AWS_REGION=us-east-1 \
    ALERT_E2E_SQS_PRIORITY_URL=http://sqs.us-east-1.localhost.localstack.cloud:4566/000000000000/alert-priority-e2e \
    ALERT_E2E_SQS_STANDARD_URL=http://sqs.us-east-1.localhost.localstack.cloud:4566/000000000000/alert-standard-e2e \
    ALERT_E2E_SQS_DLQ_URL=http://sqs.us-east-1.localhost.localstack.cloud:4566/000000000000/alert-dlq-e2e \
    ALERT_E2E_SERVICEBUS="$SB_LOCAL" ALERT_E2E_SB_PRIORITY=alert-priority-e2e ALERT_E2E_SB_STANDARD=alert-standard-e2e \
    go test ./internal/server/ -run 'TestServeAlertE2EHarness' -count=1 -v -timeout 10m) || rc=$?
  sleep 5 # the card follows the incident by a moment
  local restored=1
  if demo_cleanup; then trap - EXIT INT TERM; else restored=0; demo_traps; fi
  log "model calls: token usage and estimated cost (counts only)"
  local calls
  calls=$(demo_field "$entry" 3)
  if [ "$calls" -gt 0 ]; then
    "${COMPOSE[@]}" logs --no-log-prefix csm-ai-integration-service 2>&1 | grep 'smart incident analyse: token usage' | tail -"$calls" || echo "no model call was made"
  else
    echo "none: this demo makes no model call"
  fi
  if [ "$rc" -ne 0 ]; then
    echo "--- entity-service log (smart incident lines)" >&2
    "${COMPOSE[@]}" logs alert-entity-service 2>&1 | grep -i 'smart incident' | tail -20 >&2
    return "$rc"
  fi
  if [ "$restored" = 0 ]; then
    echo "the demo passed, but csm-ai-integration-service is still stopped" >&2
    return 1
  fi
  log "the stack stays up: sign in at ${ALERT_E2E_PORTAL_URL:-http://localhost:3001}; run 'alert-e2e.sh down' when done"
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
  if [ -f "$WORK/started-ai-service" ]; then
    "${COMPOSE[@]}" rm -sfv csm-ai-integration-service >/dev/null 2>&1 || true
  elif [ -f "$WORK/replaced-ai-service" ]; then
    # Recreated from docker-compose.yml alone: its settings come from the shell and the stack's .env again, not from
    # ALERT_E2E_AI_ENV_FILE.
    docker compose -f docker-compose.yml up -d --force-recreate --no-deps csm-ai-integration-service >/dev/null 2>&1 || true
  fi
  local restore_failed=0
  if [ -f "$WORK/demo-rewired" ]; then
    # Recreated from the compose files each was started with (demo-files-*), without the demo overlay. A service that
    # cannot be recreated (one of its files is gone) is reported, and its record kept so down can be run again.
    local svc err
    for svc in csm-portal-backend csm-notification-service; do
      [ -f "$WORK/demo-files-$svc" ] || continue # restored by an earlier down
      local files=() f
      while IFS= read -r f; do [ -z "$f" ] || files+=(-f "$f"); done < "$WORK/demo-files-$svc"
      [ "${#files[@]}" -gt 0 ] || files=(-f docker-compose.yml)
      if ! err=$(docker compose "${files[@]}" up -d --force-recreate --no-deps "$svc" 2>&1 >/dev/null); then
        echo "could not recreate $svc from its compose files ($(tr '\n' ' ' < "$WORK/demo-files-$svc")): $(printf '%s' "$err" | tail -1)" >&2
        restore_failed=1
      else
        rm -f "$WORK/demo-files-$svc"
      fi
    done
  fi
  psql_db -d postgres -c "DROP DATABASE IF EXISTS $DB" >/dev/null 2>&1 || true
  if [ "$restore_failed" = 1 ]; then
    # Keep what the next down needs: the services still to restore and their files.
    find "$WORK" -mindepth 1 -maxdepth 1 ! -name 'demo-files-*' ! -name demo-rewired -exec rm -rf {} +
    echo "alert e2e removed, but the portal backend or notification service is still pointed at it: fix the error above and run 'alert-e2e.sh down' again" >&2
    return 1
  fi
  rm -rf "$WORK"
  echo "alert e2e removed"
}

# demo_dev runs the demo in ALERT_E2E_DEMO against the dev environment: nothing local starts, and nothing is written to dev's database by the
# harness; the alerts go through dev's alert API like any monitoring source's.
demo_dev() {
  : "${ALERT_E2E_DATABASE_URL:?set ALERT_E2E_DATABASE_URL to the dev database; read access is enough}"
  if [ -z "${ALERT_E2E_EDGE_URL:-}" ]; then
    echo "set ALERT_E2E_EDGE_URL to dev's alert API with {source}, e.g. https://<user>:<password>@<host>/<path>/{source}" >&2
    exit 2
  fi
  if [ "${ALERT_E2E_DEV_CONFIRM:-}" != yes ]; then
    local entry e calls
    for e in "${DEMOS[@]}"; do [ "$(demo_field "$e" 1)" = "$ALERT_E2E_DEMO" ] && entry=$e; done
    calls=$(demo_field "$entry" 3)
    echo "demo-dev $ALERT_E2E_DEMO sends alerts to dev's alert API: it raises $(demo_field "$entry" 5) there, left open" >&2
    echo "(services named e2e-...), which may page whoever dev pages for their group; $calls billed model call(s)." >&2
    echo "Set ALERT_E2E_DEV_CONFIRM=yes to run it." >&2
    exit 2
  fi
  if [ -z "${ALERT_E2E_EDGE_HEADER:-}" ]; then
    local key
    read -r -s -p "APIM subscription key for dev's alert API (input hidden): " key; echo
    [ -n "$key" ] || { echo "No key given." >&2; exit 2; }
    export ALERT_E2E_EDGE_HEADER="Ocp-Apim-Subscription-Key: $key"
  fi
  export ALERT_E2E_RUN="${ALERT_E2E_RUN:-dev$(date +%s)}"
  remember_demo dev
  log "demo $ALERT_E2E_DEMO against the dev environment"
  (cd entity-service && ALERT_E2E=1 ALERT_E2E_TARGET=dev ALERT_E2E_MODE=demo ALERT_E2E_DEMO="$ALERT_E2E_DEMO" \
    go test ./internal/server/ -run 'TestServeAlertE2EHarness' -count=1 -v -timeout 10m)
}

case "${1:-all}" in
  up) up ;;
  run) run ;;
  down) down ;;
  dev) dev ;;
  demo-dev)
    ALERT_E2E_DEMO=$(demo_choice dev "${2:-}")
    export ALERT_E2E_DEMO
    demo_dev
    ;;
  demo-choice) demo_choice "${2:?local or dev}" "${3:-}" ;;
  observe) observe ;;
  ci) ci ;;
  smart)
    check_ai_env_file
    if [ "${ALERT_E2E_KEEP:-}" != 1 ]; then trap down EXIT; fi
    up
    smart
    ;;
  demo)
    ALERT_E2E_DEMO=$(demo_choice local "${2:-}")
    export ALERT_E2E_DEMO
    check_ai_env_file
    require_kafka
    up
    demo
    ;;
  all)
    if [ "${ALERT_E2E_KEEP:-}" != 1 ]; then trap down EXIT; fi
    up
    run
    ;;
  *) sed -n '18,67p' "$SELF"; exit 2 ;;
esac
