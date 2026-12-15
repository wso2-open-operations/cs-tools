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
# ABT case alerts, end to end, on the running local stack.
#
# Spaces are saved through the CSM Portal gateway, case events go onto the
# local Kafka topic, and the SLA clock is a real sla row plus the SLA engine's
# Redis clock. Test webhooks name Chat spaces that do not exist, so Google
# refuses each card; a card counts as posted when the service logs it for that
# space's audience (a webhook fingerprint, never the URL). Set ABT_E2E_WEBHOOK
# to a real test space's webhook to see the new-case space's cards land.
#
# Checks:
#   access      the Draco and Americas leads may see and change spaces; an
#               engineer may not
#   validation  refusals: no team, a non-Chat webhook, four SLA levels, a level
#               off the 5% steps
#   events      case events reach exactly the spaces whose ABT, alert and
#               severity match; a case with no ABT reaches only the no-ABT
#               space; engagements and service requests reach none
#   sla         a 1-hour response clock at ~92%: the engine's 75% tier and the
#               custom 90% post, 30% is skipped (too late), 95% waits, and 90%,
#               refused by Chat, is given back and tried again each tick. With
#               no account on a CRE ABT (a fresh seed), one is lent an ABT for
#               the run and given back on exit
#
# Safety: test events also reach whatever a real event would (Incident Monitor,
# Draco's team space, the SLA breach card and emails, the CRE call chain).
# 'run' refuses while one of those points anywhere (GOOGLE_CHAT_SPACES,
# CRE_CHAT_WEBHOOK_URL, a CRE team's webhook, EMAIL_SENDING_ENABLED not false,
# EMAIL_BASE_URL set without EMAIL_DEBUG_MODE and EMAIL_DEBUG_RECIPIENTS, or
# TWILIO_ACCOUNT_SID set without CALL_SENDING_ENABLED=false, or Case Alerts rooms
# saved while PAGING_CONFIG_SOURCE is not off) or other ABT spaces are
# saved; ABT_E2E_ALLOW_REAL_CHANNELS=1 / ABT_E2E_ALLOW_OTHER_SPACES=1 override.
# Everything it creates is tagged abt-e2e and removed on exit, also on Ctrl-C.
#
# Usage:
#   abt-e2e.sh up      the notification service on short timings (abt-e2e.compose.yml)
#   abt-e2e.sh run     run every check; exits non-zero when one fails
#   abt-e2e.sh down    the notification service back on its default timings
#
# Needs the local stack up (docker compose up), curl and python3.
set -euo pipefail

cd "$(dirname "$0")/../.."
BASE=(docker compose -f docker-compose.yml)
[[ -f docker-compose.override.yml ]] && BASE+=(-f docker-compose.override.yml)
COMPOSE=("${BASE[@]}" -f scripts/csm-compose/abt-e2e.compose.yml)
GATEWAY="${ABT_E2E_GATEWAY:-http://localhost:8082}"
OIDC="${ABT_E2E_OIDC:-http://localhost:9100}"
LEAD="${ABT_E2E_LEAD:-draco.01@example.com}"
AMERICAS_LEAD="${ABT_E2E_AMERICAS_LEAD:-americas.01@example.com}"
ENGINEER="${ABT_E2E_ENGINEER:-americas.02@example.com}"
RUN="$(date +%H%M%S)$RANDOM"
TAG="abt-e2e"

PASS=0
FAIL=0
FAILED=()
pass() { PASS=$((PASS + 1)); printf '  \033[32mPASS\033[0m %s\n' "$1"; }
fail() {
  FAIL=$((FAIL + 1))
  FAILED+=("$1")
  printf '  \033[31mFAIL\033[0m %s\n' "$1"
  [[ -n "${2:-}" ]] && printf '       %s\n' "$2"
  return 0
}
step() { printf '\n\033[1m%s\033[0m\n' "$1"; }

# Every exec reads from /dev/null unless it is fed on purpose.
psql_q() { "${BASE[@]}" exec -T postgres psql -U postgres -d csm_platform -v ON_ERROR_STOP=1 -qtA "$@"; }
redis() { "${BASE[@]}" exec -T redis redis-cli "$@" </dev/null; }
notification_logs() { "${BASE[@]}" logs --no-log-prefix --since "$1" csm-notification-service 2>/dev/null; }
entity_logs() { "${BASE[@]}" logs --no-log-prefix --since "$1" entity-service 2>/dev/null; }

# A token from the local mock OIDC, as CSM Portal gets one.
token() {
  local loc code
  loc=$(curl -s -i -X POST "$OIDC/oauth2/authorize" --data-urlencode "email=$1" \
    --data-urlencode "client_id=csm-portal-webapp" --data-urlencode "groups=cs_engineer" \
    --data-urlencode "redirect_uri=http://localhost/cb" --data-urlencode "state=s" \
    --data-urlencode "scope=openid" | grep -i '^location:' || true)
  code=$(sed -E 's/.*[?&]code=([^&]*).*/\1/' <<<"$loc" | tr -d '\r')
  curl -s -X POST "$OIDC/oauth2/token" --data-urlencode grant_type=authorization_code \
    --data-urlencode "code=$code" --data-urlencode "client_id=csm-portal-webapp" \
    --data-urlencode "redirect_uri=http://localhost/cb" |
    python3 -c 'import sys,json; d=json.load(sys.stdin); print(d.get("id_token") or d.get("access_token"))'
}

# api <token> <method> <path> [body] -> body, then the status on the last line.
api() {
  local args=(-s -w '\n%{http_code}' -X "$2" -H "Authorization: Bearer $1" -H 'Content-Type: application/json')
  [[ -n "${4:-}" ]] && args+=(--data "$4")
  curl "${args[@]}" "$GATEWAY$3"
}
status_of() { tail -n1 <<<"$1"; }
body_of() { sed '$d' <<<"$1"; }

# The audience the service gives a webhook's space (abtalerts.AudienceFor).
audience() {
  python3 - "$1" <<'PY'
import hashlib, sys, urllib.parse
u = urllib.parse.urlsplit(sys.argv[1].strip())
key = u.netloc.lower() + (u.path or "") if u.netloc else sys.argv[1].strip()
print("abt-alert/" + hashlib.sha256(key.encode()).hexdigest()[:12])
PY
}

webhook() { echo "https://chat.googleapis.com/v1/spaces/ABTE2E${RUN}${1}/messages?key=${TAG}&token=${TAG}"; }

SPACE_IDS=()
SPACE_NAMES=()
# aud <name>: the audience of a test space (bash 3.2 has no associative arrays).
aud() { local v="AUD_$1"; echo "${!v:-}"; }
# create_space <name> <teamKey|-noabt> <options json> [webhook]: -noabt saves
# a space for cases with no ABT.
create_space() {
  local url="${4:-$(webhook "$1")}" r scope
  scope="\"teamKey\":\"$2\""
  [[ "$2" == -noabt ]] && scope="\"noAbt\":true"
  # The URL is JSON-encoded: ABT_E2E_WEBHOOK may hold any character. Saved
  # by the Americas lead, who manages every space (an ABT's lead only theirs).
  r=$(api "$MANAGER_TOKEN" POST /team-schedule/abt-alerts/rules \
    "{$scope,\"options\":$3,\"webhookUrl\":$(python3 -c 'import json,sys; print(json.dumps(sys.argv[1]))' "$url")}")
  if [[ "$(status_of "$r")" != 201 ]]; then
    fail "create space $1" "$(status_of "$r") $(body_of "$r")"
    return 1
  fi
  SPACE_IDS+=("$(body_of "$r" | python3 -c 'import sys,json; print(json.load(sys.stdin)["id"])')")
  printf -v "AUD_$1" '%s' "$(audience "$url")"
  SPACE_NAMES+=("$1")
}

SLA_ID=""
SLA_CASE=""
SLA_WI=""
SLA_TEAM_KEY=""
SLA_TEAM_NAME=""
# An account this run put on an ABT because none was (cleanup gives it back).
BORROWED_ACCOUNT=""
# Space ids saved before this run: a custom ABT_E2E_WEBHOOK space this run
# saved but never heard back about is found by its URL and not in this list.
BEFORE_IDS=""
RUN_START=""
cleanup() {
  set +e
  trap '' INT TERM
  if [[ ${#SPACE_IDS[@]} -gt 0 && -n "${MANAGER_TOKEN:-}" ]]; then
    for id in "${SPACE_IDS[@]}"; do api "$MANAGER_TOKEN" DELETE "/team-schedule/abt-alerts/rules/$id" >/dev/null; done
  fi
  # And any this run saved but never heard back about (a create whose reply
  # was lost, an interrupted run): its webhook names this run's spaces.
  psql_q -c "SELECT set_config('app.audit_actor','$TAG',false);
             DELETE FROM abt_alert_rule WHERE id IN (SELECT rule_id FROM abt_alert_rule_webhook
               WHERE webhook_url LIKE '%/spaces/ABTE2E${RUN}%');" </dev/null >/dev/null
  # A space saved with ABT_E2E_WEBHOOK whose reply was lost cannot be told
  # apart from one somebody else saved with the same URL meanwhile, so it is
  # reported, not deleted. Only once the baseline is taken.
  if [[ -n "${ABT_E2E_WEBHOOK:-}" && -n "$BEFORE_IDS" && -n "$RUN_START" ]]; then
    local own=${ABT_E2E_WEBHOOK//\'/\'\'} left
    left=$(psql_q -c "SELECT string_agg(r.id::text, ' ') FROM abt_alert_rule r
                        JOIN abt_alert_rule_webhook w ON w.rule_id = r.id
                       WHERE w.webhook_url = '$own' AND r.id::text NOT IN ($BEFORE_IDS)
                         AND r.created_on >= '$RUN_START'::timestamptz" </dev/null)
    if [[ -n "$left" ]]; then
      echo "Spaces with ABT_E2E_WEBHOOK saved during this run were left in place; remove them if they are this run's: $left" >&2
    fi
  fi
  # By this run's marker, so a row whose returned id was lost is removed too.
  psql_q -c "SELECT set_config('app.audit_actor','$TAG',false);
             DELETE FROM sla WHERE created_by = '$TAG-$RUN';" </dev/null >/dev/null
  if [[ -n "$BORROWED_ACCOUNT" ]]; then
    psql_q -c "SELECT set_config('app.audit_actor','$TAG',false);
               UPDATE account SET cre_team_id = NULL WHERE id = '$BORROWED_ACCOUNT';" </dev/null >/dev/null
  fi
  if [[ -n "$SLA_CASE" ]]; then
    redis DEL "sla:clock:$SLA_CASE|response" >/dev/null
    for t in 50 75 100; do redis ZREM sla:wake "$SLA_CASE|response|$t" >/dev/null; done
    for pattern in "sla:tier-claimed:$SLA_CASE|*" "sla:abt-level-claimed:$SLA_CASE|*"; do
      redis --scan --pattern "$pattern" | while read -r k; do [[ -n "$k" ]] && redis DEL "$k" >/dev/null; done
    done
  fi
}

# posted <since> <caseId> -> the audiences that got (or were sent) a card for the case.
# has <grep args>: like grep -q, but reads all its input, so under pipefail
# the writer never dies of SIGPIPE when the match comes early.
has() { grep -c "$@" >/dev/null; }

posted() {
  local re='msg="(dispatch: abt (card sent|card not delivered|space rejected the card)|slaengine: '
  re+='(abt sla card sent|failed to send sla breach alert to an abt alert rule space|'
  re+='abt custom sla level card sent|failed to send abt custom sla level card))'
  notification_logs "$1" |
    grep -E "$re" |
    grep -F "caseId=$2 " | grep -oE 'chatSpace=abt-alert/[0-9a-f]+' | cut -d= -f2 | sort -u || true
}

# ours: keeps only the audiences of this run's spaces, read from stdin.
ours() {
  local a k
  while read -r a; do
    for k in "${SPACE_NAMES[@]}"; do
      if [[ "$(aud "$k")" == "$a" ]]; then echo "$a"; fi
    done
  done
  return 0
}

# expect_spaces <label> <since> <caseId> <space names...>: exactly these spaces.
expect_spaces() {
  local label=$1 since=$2 case=$3
  shift 3
  local want_sorted="" got n i
  for n in "$@"; do want_sorted+="$(aud "$n")"$'\n'; done
  want_sorted=$(printf '%s' "$want_sorted" | sed '/^$/d' | sort -u)
  # Wait for the wanted cards, then out the longest post (15 s) so a stray
  # one still posting in the background shows.
  for i in $(seq 1 30); do
    got=$(posted "$since" "$case" | ours)
    if [[ -n "$want_sorted" && "$got" == "$want_sorted" ]]; then break; fi
    if [[ -z "$want_sorted" && $i -ge 6 ]]; then break; fi
    sleep 1
  done
  sleep 16
  got=$(posted "$since" "$case" | ours)
  local names="" a k
  for a in $got; do
    for k in "${SPACE_NAMES[@]}"; do
      if [[ "$(aud "$k")" == "$a" ]]; then names+="$k "; fi
    done
  done
  if [[ "$got" == "$want_sorted" ]]; then
    pass "$label -> ${*:-no space}"
  else
    fail "$label" "want: ${*:-no space}; got: ${names:-none}"
  fi
}

# expect_no_card <label> <since> <caseId>: the event for caseId, already
# sent, reached none of this run's spaces. A probe (a new S1 Draco case) is
# sent after it on the same partition; once the probe's card is in (plus
# 16 s, the longest a post queued before it can run), the event before it was surely
# handled, so "no card" is not just "not handled yet".
expect_no_card() {
  local label=$1 since=$2 case=$3 i got
  case_created "$case-probe" CASE CRITICAL Draco
  for i in $(seq 1 30); do
    if posted "$since" "$case-probe" | has "$(aud DracoCases)"; then break; fi
    sleep 1
  done
  if ! posted "$since" "$case-probe" | has "$(aud DracoCases)"; then
    fail "$label" "the probe sent after it got no card in 30s: the event may not have been handled"
    return 0
  fi
  # Cards post in the background (a queue per space), so a card queued before
  # the probe's can be logged after it: wait out the longest post (15 s).
  sleep 16
  got=$(posted "$since" "$case" | ours)
  if [[ -z "$got" ]]; then
    pass "$label -> no space (handled: the probe after it got its card)"
  else
    fail "$label" "want no space; got $got"
  fi
}

# produce <json>: one record on case-events, as entity-service publishes it.
# Every record of a run has the same key, so they share a partition and are
# handled in the order sent: a card for a later event proves an earlier one
# was handled (expect_no_card).
produce() {
  "${BASE[@]}" exec -T kafka /opt/kafka/bin/kafka-console-producer.sh \
    --bootstrap-server kafka:9092 --topic case-events \
    --property parse.key=true --property key.separator=@@ <<<"abt-e2e-$RUN@@$1" >/dev/null
}

# A team of -noabt sends no team with noAbt true (entity-service confirmed the
# account has no ABT); an empty team alone is "unknown".
abt_scope() { if [[ "$1" == -noabt ]]; then echo '"team":"","noAbt":true'; else echo "\"team\":\"$1\""; fi; }
case_created() { # <caseId> <caseType> <priority> <team|-noabt>
  local p="{\"type\":\"case.created\",\"entityId\":\"$1\",\"payload\":{"
  p+="\"reporterName\":\"ABT e2e\",\"projectName\":\"ABT e2e\",\"projectId\":\"$1-project\","
  p+="\"caseId\":\"$1\",\"caseNumber\":\"$1\",\"wso2CaseId\":\"$1\",\"caseTitle\":\"ABT e2e $1\","
  p+="\"caseType\":\"$2\",\"priority\":\"$3\",\"product\":\"API Manager\",$(abt_scope "$4"),"
  p+="\"createdAt\":\"$(date -u +%Y-%m-%dT%H:%M:%SZ)\",\"description\":\"abt-e2e\","
  p+="\"recipients\":[\"abt-e2e@example.com\"]}}"
  produce "$p"
}
status_changed() { # <caseId> <newStatus> <team|-noabt> <severity> <caseType>
  local p="{\"type\":\"case.status_changed\",\"entityId\":\"$1\",\"payload\":{"
  p+="\"projectId\":\"$1-project\",\"caseId\":\"$1\",\"caseNumber\":\"$1\",\"wso2CaseId\":\"$1\","
  p+="\"caseTitle\":\"ABT e2e $1\",\"newStatus\":\"$2\",\"previousStatus\":\"Work In Progress\","
  p+="\"recipients\":[\"abt-e2e@example.com\"],$(abt_scope "$3"),\"severity\":\"$4\",\"caseType\":\"$5\","
  p+="\"product\":\"API Manager\",\"projectName\":\"ABT e2e\"}}"
  produce "$p"
}
severity_changed() { # <caseId> <old> <new> <team>
  local p="{\"type\":\"case.severity_changed\",\"entityId\":\"$1\",\"payload\":{"
  p+="\"projectId\":\"$1-project\",\"caseId\":\"$1\",\"caseNumber\":\"$1\",\"wso2CaseId\":\"$1\","
  p+="\"caseTitle\":\"ABT e2e $1\",\"oldSeverity\":\"$2\",\"newSeverity\":\"$3\","
  p+="\"product\":\"API Manager\",\"team\":\"$4\",\"recipients\":[\"abt-e2e@example.com\"],"
  p+="\"projectName\":\"ABT e2e\",\"caseType\":\"CASE\"}}"
  produce "$p"
}
escalated() { # <caseId> <team>
  local p="{\"type\":\"case.escalated\",\"entityId\":\"$1\",\"payload\":{"
  p+="\"caseId\":\"$1\",\"caseNumber\":\"$1\",\"caseTitle\":\"ABT e2e $1\",\"severity\":\"HIGH\","
  p+="\"product\":\"WSO2 API Manager 4.3.0\",\"escalationId\":\"$1-esc\",\"previousLevel\":1,\"currentLevel\":2,"
  p+="\"actorEmail\":\"abt-e2e@example.com\",\"escalatedOn\":\"$(date -u +%Y-%m-%dT%H:%M:%SZ)\","
  p+="\"recipients\":[\"abt-e2e@example.com\"],\"team\":\"$2\",\"projectName\":\"ABT e2e\","
  p+="\"wso2CaseId\":\"$1\",\"productName\":\"API Manager\",\"caseType\":\"CASE\"}}"
  produce "$p"
}

check_access() {
  step "access"
  local r
  r=$(api "$LEAD_TOKEN" GET /team-schedule/abt-alerts/rules)
  if [[ "$(status_of "$r")" == 200 ]] && body_of "$r" | python3 -c '
import sys, json
d = json.load(sys.stdin)
keys = [t["key"] for t in d["abtTeams"]]
mine = all(x["canEdit"] == ((x.get("team") or {}).get("key") in keys) for x in d["rules"])
sys.exit(0 if not d["canManageEveryAbt"] and keys == ["draco"] and mine else 1)'; then
    pass "an ABT lead ($LEAD) sees every space and may edit only Draco's"
  else
    fail "an ABT lead ($LEAD) sees every space and may edit only Draco's" "$(status_of "$r") $(body_of "$r" | head -c 200)"
  fi
  r=$(api "$LEAD_TOKEN" POST /team-schedule/abt-alerts/rules \
    "{\"teamKey\":\"\",\"options\":[{\"kind\":\"case_new\"}],\"webhookUrl\":\"$(webhook LeadAll)\"}")
  [[ "$(status_of "$r")" == 403 ]] && pass "an ABT lead ($LEAD) may not add an every-ABT space" ||
    fail "an ABT lead ($LEAD) may not add an every-ABT space" "got $(status_of "$r")"
  r=$(api "$LEAD_TOKEN" POST /team-schedule/abt-alerts/rules \
    "{\"teamKey\":\"draco\",\"options\":[{\"kind\":\"case_new\"}],\"webhookUrl\":\"$(webhook LeadOwn)\"}")
  if [[ "$(status_of "$r")" == 201 ]]; then
    local own
    own=$(body_of "$r" | python3 -c 'import sys,json; print(json.load(sys.stdin)["id"])')
    SPACE_IDS+=("$own")
    r=$(api "$LEAD_TOKEN" DELETE "/team-schedule/abt-alerts/rules/$own")
    [[ "$(status_of "$r")" == 204 ]] && pass "an ABT lead ($LEAD) adds and removes a Draco space" ||
      fail "an ABT lead ($LEAD) removes a Draco space" "got $(status_of "$r")"
  else
    fail "an ABT lead ($LEAD) adds a Draco space" "$(status_of "$r") $(body_of "$r")"
  fi
  # Somebody who may not manage the spaces sees none (200, canView false: no
  # refusal logged for a page view) and may not change one (403).
  local engineer
  engineer=$(token "$ENGINEER")
  r=$(api "$engineer" GET /team-schedule/abt-alerts/rules)
  if [[ "$(status_of "$r")" == 200 ]] && body_of "$r" | python3 -c '
import sys, json
d = json.load(sys.stdin)
sys.exit(0 if d.get("canView") is False and not d["rules"] else 1)'; then
    pass "an engineer ($ENGINEER) sees no spaces (canView false)"
  else
    fail "an engineer ($ENGINEER) sees no spaces (canView false)" "$(status_of "$r") $(body_of "$r" | head -c 200)"
  fi
  r=$(api "$engineer" POST /team-schedule/abt-alerts/rules \
    "{\"teamKey\":\"draco\",\"options\":[{\"kind\":\"case_new\"}],\"webhookUrl\":\"$(webhook Eng)\"}")
  [[ "$(status_of "$r")" == 403 ]] && pass "an engineer ($ENGINEER) may not add a space" ||
    fail "an engineer ($ENGINEER) may not add a space" "got $(status_of "$r")"
  local americas id
  americas=$(token "$AMERICAS_LEAD")
  r=$(api "$americas" POST /team-schedule/abt-alerts/rules \
    "{\"teamKey\":\"\",\"options\":[{\"kind\":\"escalation\"}],\"webhookUrl\":\"$(webhook Americas)\"}")
  if [[ "$(status_of "$r")" == 201 ]]; then
    id=$(body_of "$r" | python3 -c 'import sys,json; print(json.load(sys.stdin)["id"])')
    SPACE_IDS+=("$id")
    r=$(api "$americas" DELETE "/team-schedule/abt-alerts/rules/$id")
    [[ "$(status_of "$r")" == 204 ]] && pass "the Americas lead adds and removes an every-ABT space" ||
      fail "the Americas lead removes an every-ABT space" "got $(status_of "$r")"
  else
    fail "the Americas lead adds an every-ABT space" "$(status_of "$r") $(body_of "$r")"
  fi
}

check_validation() {
  step "validation"
  # Each refusal names the service whose check it proves: the backend's shape
  # check stops a missing team and over three levels before entity-service
  # sees them (entity-service's own checks for those are unit-tested).
  local label body want r
  while IFS='|' read -r label want body; do
    r=$(api "$LEAD_TOKEN" POST /team-schedule/abt-alerts/rules "$body")
    if [[ "$(status_of "$r")" == 400 ]] && grep -qF "$want" <<<"$(body_of "$r")"; then
      pass "refused: $label"
    else
      fail "refused: $label" "got $(status_of "$r") $(body_of "$r"), want 400 with: $want"
    fi
  done <<CASES
no team, not even every ABT (csm-portal-backend)|A new space needs an ABT|{"options":[{"kind":"case_new"}],"webhookUrl":"$(webhook V1)"}
four SLA checkpoints (csm-portal-backend)|Send only a space's ABT|{"teamKey":"draco","options":[{"kind":"case_sla","slaLevels":[25,50,75,100]}],"webhookUrl":"$(webhook V2)"}
a webhook that is not Google Chat (entity-service)|the webhook URL|{"teamKey":"draco","options":[{"kind":"case_new"}],"webhookUrl":"https://example.com/v1/spaces/X/messages"}
an SLA checkpoint off the 5% steps (entity-service)|SLA levels may only be multiples of 5|{"teamKey":"draco","options":[{"kind":"case_sla","slaLevels":[62]}],"webhookUrl":"$(webhook V3)"}
CASES
}

# Refuses to run while other ABT spaces are saved: they match the same test
# events and would get real cards. ABT_E2E_ALLOW_OTHER_SPACES=1 runs anyway.
check_no_other_spaces() {
  local others
  others=$(psql_q -c "SELECT coalesce(team_key, '(every ABT)') || '  ' || coalesce(webhook_hint, '')
                          || '  by ' || created_by
                        FROM abt_alert_rule ORDER BY created_on" </dev/null)
  [[ -z "$others" ]] && return 0
  if [[ "${ABT_E2E_ALLOW_OTHER_SPACES:-}" == 1 ]]; then
    echo "WARNING: other ABT spaces are saved and will get this run's test cards:" >&2
    sed 's/^/  /' <<<"$others" >&2
    return 0
  fi
  echo "Other ABT spaces are saved on this stack; this run's test events would post real cards to them:" >&2
  sed 's/^/  /' <<<"$others" >&2
  echo "Remove them first, or set ABT_E2E_ALLOW_OTHER_SPACES=1 to post to them anyway." >&2
  exit 1
}

# Refuses to run while the test events would reach a real channel besides
# the ABT spaces (see the header). ABT_E2E_ALLOW_REAL_CHANNELS=1 runs anyway.
check_no_real_channels() {
  local env v real=() teams
  env=$("${BASE[@]}" exec -T csm-notification-service env </dev/null)
  for v in GOOGLE_CHAT_SPACES CRE_CHAT_WEBHOOK_URL; do
    if grep -qE "^$v=.+" <<<"$env"; then real+=("$v is set"); fi
  done
  if ! grep -qE '^EMAIL_SENDING_ENABLED=false$' <<<"$env"; then
    real+=("EMAIL_SENDING_ENABLED is not false (case emails)")
  fi
  # The SLA engine's breach emails ignore EMAIL_SENDING_ENABLED: they go out
  # whenever an email service is configured, unless debug mode redirects them.
  if grep -qE '^EMAIL_BASE_URL=.+' <<<"$env" &&
    ! { grep -qE '^EMAIL_DEBUG_MODE=true$' <<<"$env" && grep -qE '^EMAIL_DEBUG_RECIPIENTS=.+' <<<"$env"; }; then
    real+=("EMAIL_BASE_URL is set without EMAIL_DEBUG_MODE=true and EMAIL_DEBUG_RECIPIENTS (SLA breach emails)")
  fi
  # The S1 test cases also reach the CRE call chain, which places real calls
  # when calls are on and Twilio is configured.
  if grep -qE '^TWILIO_ACCOUNT_SID=.+' <<<"$env" && ! grep -qE '^CALL_SENDING_ENABLED=false$' <<<"$env"; then
    real+=("TWILIO_ACCOUNT_SID is set without CALL_SENDING_ENABLED=false (on-call phone calls)")
  fi
  # Case Alerts settings saved in the database (rooms, channel) replace the
  # file's when the service reads them (PAGING_CONFIG_SOURCE not off).
  local rooms
  if ! grep -qiE '^PAGING_CONFIG_SOURCE=off$' <<<"$env"; then
    rooms=$(psql_q -c "SELECT count(*) FROM paging_chat_room WHERE enabled" </dev/null)
    if [[ "${rooms:-0}" != 0 ]]; then
      real+=("$rooms Case Alerts room(s) saved and PAGING_CONFIG_SOURCE is not off (the CRE call chain's Chat cards)")
    fi
  fi
  # By name or id too: a team with no key still routes by its name.
  teams=$(psql_q -c "SELECT string_agg(coalesce(key, name, id::text), ', ') FROM team
                       WHERE lower(coalesce(type,'')) IN ('cre','cre-abt') AND coalesce(chat_webhook_url,'') <> ''" </dev/null)
  if [[ -n "$teams" ]]; then real+=("CRE teams with a chat webhook: $teams"); fi
  [[ ${#real[@]} -eq 0 ]] && return 0
  if [[ "${ABT_E2E_ALLOW_REAL_CHANNELS:-}" == 1 ]]; then
    printf 'WARNING: test events will also reach: %s\n' "${real[@]}" >&2
    return 0
  fi
  echo "The test events would also reach real channels on this stack:" >&2
  printf '  %s\n' "${real[@]}" >&2
  echo "Clear them, or set ABT_E2E_ALLOW_REAL_CHANNELS=1 to send to them anyway." >&2
  exit 1
}

# Waits until csm-notification-service has read the spaces saved after since.
wait_for_rules() {
  local since=$1
  local i
  for i in $(seq 1 40); do
    if entity_logs "$since" | has 'GET /team-schedule/abt-alerts/runtime .*status=200'; then
      sleep 2
      pass "csm-notification-service loaded the spaces"
      return 0
    fi
    sleep 1
  done
  fail "csm-notification-service loaded the spaces" "no runtime read in 40s: is it on abt-e2e timings? run '$0 up'"
  return 1
}

# warm_up: one probe, its card awaited, before any check, so a service just
# restarted (consumers still joining their groups) cannot fail the first one.
warm_up() {
  local since i
  since=$(date -u +%Y-%m-%dT%H:%M:%SZ)
  case_created "abte2e-$RUN-warmup" CASE CRITICAL Draco
  for i in $(seq 1 90); do
    if posted "$since" "abte2e-$RUN-warmup" | has "$(aud DracoCases)"; then
      pass "csm-notification-service is consuming case events"
      return 0
    fi
    sleep 1
  done
  fail "csm-notification-service is consuming case events" "the warm-up event got no card in 90s"
  return 1
}

check_events() {
  step "case events"
  local since c
  since=$(date -u +%Y-%m-%dT%H:%M:%SZ)
  c="abte2e-$RUN"
  case_created "$c-1" CASE CRITICAL Draco
  expect_spaces "new S1 case on Draco" "$since" "$c-1" DracoCases
  case_created "$c-2" CASE LOW Draco
  expect_no_card "new S4 case on Draco (space takes S0-S2)" "$since" "$c-2"
  case_created "$c-3" SECURITY_REPORT_ANALYSIS "" Vega
  expect_spaces "new security report on Vega" "$since" "$c-3" EveryABT
  case_created "$c-4" ENGAGEMENT CRITICAL Draco
  expect_no_card "new engagement on Draco" "$since" "$c-4"
  status_changed "$c-5" "Waiting on WSO2" Draco HIGH CASE
  expect_spaces "Draco case enters WoW" "$since" "$c-5" DracoCases
  case_created "$c-11" CASE CRITICAL -noabt
  expect_spaces "new S1 case with no ABT" "$since" "$c-11" NoABT
  case_created "$c-13" CASE CRITICAL ""
  expect_no_card "new S1 case whose ABT is unknown" "$since" "$c-13"
  status_changed "$c-12" "Waiting on WSO2" -noabt HIGH CASE
  expect_spaces "case with no ABT enters WoW" "$since" "$c-12" NoABT
  status_changed "$c-6" "Waiting on WSO2" Draco HIGH SERVICE_REQUEST
  expect_no_card "Draco service request enters WoW" "$since" "$c-6"
  severity_changed "$c-7" HIGH CRITICAL Vega
  expect_spaces "Vega case raised S2 -> S1 (space takes S1)" "$since" "$c-7" VegaSeverity
  severity_changed "$c-8" MEDIUM LOW Vega
  expect_no_card "Vega case lowered S3 -> S4" "$since" "$c-8"
  escalated "$c-9" Sirius
  expect_spaces "Sirius case escalated" "$since" "$c-9" EveryABT
}

check_sla() {
  step "SLA checkpoints"
  local since row started_ns
  since=$(date -u +%Y-%m-%dT%H:%M:%SZ)
  # A real 1-hour response clock, started 55 minutes ago (~92%), on a case with no SLA of its own.
  row=$(psql_q <<SQL
SELECT set_config('app.audit_actor', '$TAG', false);
WITH wi AS (SELECT wi.id FROM work_item wi WHERE wi.id = '$SLA_WI'
              AND NOT EXISTS (SELECT 1 FROM sla s WHERE s.work_item_id = wi.id)),
     sp AS (SELECT id FROM sla_policy WHERE target = 'RESPONSE' AND duration = '01:00:00'
              AND coalesce(schedule, '') = '' AND applies_to IS NULL ORDER BY name LIMIT 1)
INSERT INTO sla (created_on, updated_on, created_by, updated_by, work_item_id, sla_policy_id,
                 is_active, stage, has_breached, start_on)
SELECT now(), now(), '$TAG-$RUN', '$TAG-$RUN', wi.id, sp.id, true, 'IN_PROGRESS', false,
       date_trunc('milliseconds', now() - interval '55 minutes')
  FROM wi, sp
RETURNING id || '|' || work_item_id || '|' || (extract(epoch FROM start_on) * 1000)::bigint;
SQL
)
  row=$(tail -n1 <<<"$row")
  if [[ "$row" != *"|"*"|"* ]]; then
    fail "seed a test SLA clock" "no case without an SLA, or no 1-hour response policy: $row"
    return
  fi
  IFS='|' read -r SLA_ID SLA_CASE started_ns <<<"$row"
  started_ns="${started_ns}000000"
  # The clock as the SLA engine keeps it (Store.SetClock), on the case's ABT at S1.
  redis HSET "sla:clock:$SLA_CASE|response" \
    caseNumber "ABTE2E-$RUN" wso2CaseId "ABTE2E-$RUN" caseTitle "ABT e2e SLA clock" \
    caseType CASE product "API Manager" team "$SLA_TEAM_NAME" priority CRITICAL \
    startedAt "$started_ns" schedule "" engagementType "" \
    slaId "$SLA_ID" state "" paused 0 alertedTier 0 shiftedPauseSeconds 0 >/dev/null
  redis EXPIRE "sla:clock:$SLA_CASE|response" 3600 >/dev/null
  # Only the 75% tier is due: the engine's own path.
  redis ZADD sla:wake "$(date +%s)" "$SLA_CASE|response|75" >/dev/null
  pass "seeded a 1-hour response clock at ~92% on case $SLA_CASE"

  # One tick posts the engine's 75% and the custom 90%, passes 30% and waits on 95%.
  local got="" i
  for i in $(seq 1 45); do
    got=$(posted "$since" "$SLA_CASE" | ours)
    if grep -q "$(aud Sla75)" <<<"$got" && grep -q "$(aud Sla90)" <<<"$got"; then break; fi
    sleep 1
  done
  sleep 2
  expect_spaces "SLA engine 75% and custom 90%" "$since" "$SLA_CASE" Sla75 Sla90
  if notification_logs "$since" | grep -F "caseId=$SLA_CASE " |
    grep -q 'passed too long ago, not posting.*level=30'; then
    pass "30% passed long ago: claimed without a card"
  else
    fail "30% passed long ago: claimed without a card" "no 'passed too long ago' line for level 30"
  fi
  [[ "$(redis --scan --pattern "sla:abt-level-claimed:$SLA_CASE|response|95|*" | wc -l | tr -d ' ')" == 0 ]] &&
    pass "95% not reached: not claimed" || fail "95% not reached: not claimed"
  # The test webhooks name Chat spaces that do not exist, so Google refuses
  # the 90% card. A card that reached no space is given back and tried again
  # on the next tick while 90% is within its slack; a card a space did get is
  # never sent twice (TestABTLevelChecker_PostOutcomes covers that half, as a
  # card cannot land here without a real Chat space).
  sleep 32
  local sent failed retried line
  line="caseId=$SLA_CASE .*level=90( |$)"
  sent=$(notification_logs "$since" | grep -F "chatSpace=$(aud Sla90) " |
    grep -cE "msg=\"slaengine: abt custom sla level card sent\".*$line" || true)
  failed=$(notification_logs "$since" | grep -F "chatSpace=$(aud Sla90) " |
    grep -cE "msg=\"slaengine: failed to send abt custom sla level card\".*$line" || true)
  retried=$(notification_logs "$since" |
    grep -cE "msg=\"slaengine: abt custom sla level card reached no space, trying again next run\".*$line" || true)
  if [[ "$sent" == 0 && "$failed" -ge 2 && "$retried" -ge 2 ]]; then
    pass "90% refused by Chat: given back and tried again each tick ($failed tries)"
  else
    fail "90% refused by Chat: given back and tried again each tick" "sent $sent, failed $failed, given back $retried"
  fi
  # A tick holds the claim for the moment its post takes: look a few times.
  local held i
  for i in 1 2 3; do
    held=$(redis --scan --pattern "sla:abt-level-claimed:$SLA_CASE|response|90|*" | wc -l | tr -d ' ')
    [[ "$held" == 0 ]] && break
    sleep 1
  done
  [[ "$held" == 0 ]] && pass "90% is not held in Redis while no space has the card" ||
    fail "90% is not held in Redis while no space has the card"
}

up() {
  "${COMPOSE[@]}" up -d --build --no-deps csm-notification-service
  echo "csm-notification-service: ABT spaces every 10s, SLA tick every 15s. '$0 down' restores the defaults."
}

down() {
  "${BASE[@]}" up -d --no-deps --force-recreate csm-notification-service
  echo "csm-notification-service back on its default timings."
}

run() {
  trap cleanup EXIT
  trap 'exit 130' INT TERM
  echo "ABT case alerts e2e, run $RUN, gateway $GATEWAY"
  LEAD_TOKEN=$(token "$LEAD")
  [[ -n "$LEAD_TOKEN" && "$LEAD_TOKEN" != None ]] || { echo "no token from $OIDC: is the local stack up?" >&2; exit 1; }
  MANAGER_TOKEN=$(token "$AMERICAS_LEAD")
  if ! "${BASE[@]}" exec -T csm-notification-service env </dev/null | has '^SLA_TICK_INTERVAL=15s'; then
    echo "csm-notification-service is on its default timings; run '$0 up' first" >&2
    exit 1
  fi

  check_no_other_spaces
  check_no_real_channels
  RUN_START=$(psql_q -c "SELECT now()" </dev/null)
  BEFORE_IDS=$(psql_q -c "SELECT coalesce(string_agg(quote_literal(id::text), ','), quote_literal(''))
                           FROM abt_alert_rule" </dev/null)
  check_access
  check_validation

  step "spaces"
  # The SLA clock goes on a real case with no SLA whose account is on a CRE
  # ABT: entity-service's clock lookup reports that ABT, which the SLA cards
  # follow, so the SLA spaces are saved for it.
  local pick
  pick=$(psql_q -c "SELECT wi.id || '|' || t.key || '|' || t.name FROM work_item wi
                      JOIN account a ON a.id = wi.account_id JOIN team t ON t.id = a.cre_team_id
                     WHERE wi.type = 'CASE' AND lower(coalesce(t.type,'')) = 'cre-abt'
                       AND NOT EXISTS (SELECT 1 FROM sla s WHERE s.work_item_id = wi.id)
                     ORDER BY wi.created_on DESC LIMIT 1" </dev/null)
  IFS='|' read -r SLA_WI SLA_TEAM_KEY SLA_TEAM_NAME <<<"$pick"
  if [[ -z "$SLA_WI" ]]; then
    # A freshly seeded stack has no account on a CRE ABT: lend one such
    # account the first ABT for this run (cleanup gives it back).
    BORROWED_ACCOUNT=$(psql_q <<SQL | tail -n1
SELECT set_config('app.audit_actor', '$TAG', false);
UPDATE account SET cre_team_id = (SELECT id FROM team WHERE lower(coalesce(type,'')) = 'cre-abt' ORDER BY key LIMIT 1)
 WHERE id = (SELECT wi.account_id FROM work_item wi JOIN account a ON a.id = wi.account_id
              WHERE wi.type = 'CASE' AND a.cre_team_id IS NULL
                AND NOT EXISTS (SELECT 1 FROM sla s WHERE s.work_item_id = wi.id)
              ORDER BY wi.created_on DESC LIMIT 1)
   AND EXISTS (SELECT 1 FROM team WHERE lower(coalesce(type,'')) = 'cre-abt')
RETURNING id;
SQL
)
    [[ "$BORROWED_ACCOUNT" == *-*-* ]] || BORROWED_ACCOUNT=""
    if [[ -n "$BORROWED_ACCOUNT" ]]; then
      pick=$(psql_q -c "SELECT wi.id || '|' || t.key || '|' || t.name FROM work_item wi
                          JOIN account a ON a.id = wi.account_id JOIN team t ON t.id = a.cre_team_id
                         WHERE wi.type = 'CASE' AND a.id = '$BORROWED_ACCOUNT'
                           AND NOT EXISTS (SELECT 1 FROM sla s WHERE s.work_item_id = wi.id)
                         ORDER BY wi.created_on DESC LIMIT 1" </dev/null)
      IFS='|' read -r SLA_WI SLA_TEAM_KEY SLA_TEAM_NAME <<<"$pick"
      [[ -n "$SLA_WI" ]] && pass "lent account $BORROWED_ACCOUNT the $SLA_TEAM_NAME ABT for this run"
    fi
  fi
  if [[ -z "$SLA_WI" ]]; then
    fail "find a case for the SLA clock" "no case without an SLA on an account whose CRE team is an ABT"
    exit 1
  fi
  local since
  create_space DracoCases draco '[{"kind":"case_new","severities":["S0","S1","S2"]},{"kind":"case_wow"}]' \
      "${ABT_E2E_WEBHOOK:-}" &&
    create_space EveryABT "" '[{"kind":"security_report_new"},{"kind":"escalation"}]' &&
    create_space VegaSeverity vega '[{"kind":"case_severity_changed","severities":["S1"]}]' &&
    create_space Sla75 "$SLA_TEAM_KEY" '[{"kind":"case_sla","slaLevels":[75]}]' &&
    create_space Sla90 "$SLA_TEAM_KEY" '[{"kind":"case_sla","slaLevels":[90]}]' &&
    create_space Sla30 "$SLA_TEAM_KEY" '[{"kind":"case_sla","slaLevels":[30]}]' &&
    create_space Sla95 "$SLA_TEAM_KEY" '[{"kind":"case_sla","slaLevels":[95]}]' &&
    create_space NoABT -noabt '[{"kind":"case_new"},{"kind":"case_wow"}]' &&
    pass "saved 8 test spaces through the gateway" || exit 1
  # A runtime read that starts after the last save has all eight (the log is
  # to the second, so wait for the next one).
  sleep 1
  since=$(date -u +%Y-%m-%dT%H:%M:%SZ)
  wait_for_rules "$since" || exit 1
  warm_up || exit 1

  check_events
  check_sla

  printf '\n%d passed, %d failed\n' "$PASS" "$FAIL"
  if [[ $FAIL -gt 0 ]]; then
    printf '  failed: %s\n' "${FAILED[@]}"
    exit 1
  fi
}

case "${1:-}" in
  up) up ;;
  run) run ;;
  down) down ;;
  *) sed -n '/^# Usage:/,/^# Needs/p' "$0" | sed 's/^# \{0,1\}//'; exit 2 ;;
esac
