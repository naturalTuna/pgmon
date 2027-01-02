#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub
# =============================================================
# lib/notify.sh – Alert 발송 (틀)
# =============================================================
#  collector 가 Alert 를 새로 기록하거나 해소할 때 notify_alert 를 부른다.
#  설정: conf/notify.conf  (없으면 log 채널만 사용)  — conf/notify.conf.sample 참고
#
#  채널
#    log      conf/alerts.log 에 한 줄씩 기록                (기본 ON)
#    command  NOTIFY_COMMAND 를 실행, 내용은 환경변수로 전달  (메일 / 사내 메신저 연동용)
#    webhook  NOTIFY_WEBHOOK_URL 로 JSON POST (curl)          (Slack / Teams / 사내 API)
#
#  새 채널을 추가하려면: _notify_<이름>() 함수를 만들고 NOTIFY_CHANNELS 에 이름 추가
# =============================================================

# 다른 스크립트(pg_project 의 VIP / 노드 감시 등)는 옛 이름 PGMON_HOME 으로 부를 수 있음
PGMONHUB_HOME="${PGMONHUB_HOME:-${PGMON_HOME:-}}"
NOTIFY_CONF="${PGMONHUB_HOME}/conf/notify.conf"
NOTIFY_CHANNELS="log"
NOTIFY_MIN_SEVERITY="WARN"        # WARN | CRIT
NOTIFY_ON_RESOLVE="true"
NOTIFY_COMMAND=""
NOTIFY_WEBHOOK_URL=""
NOTIFY_TIMEOUT=5
# shellcheck source=/dev/null
[[ -f "$NOTIFY_CONF" ]] && source "$NOTIFY_CONF"

_notify_log() {
    echo "[$(date '+%Y-%m-%d %H:%M:%S')] [${N_EVENT}] [${N_SEVERITY}] ${N_DB} ${N_METRIC}=${N_VALUE} (임계값 ${N_THRESHOLD}) ${N_MESSAGE}" \
        >> "${PGMONHUB_HOME}/conf/alerts.log"
}

_notify_command() {
    [[ -z "$NOTIFY_COMMAND" ]] && return 0
    PGMONHUB_EVENT="$N_EVENT" PGMONHUB_SEVERITY="$N_SEVERITY" PGMONHUB_DB="$N_DB" \
    PGMONHUB_METRIC="$N_METRIC" PGMONHUB_VALUE="$N_VALUE" PGMONHUB_THRESHOLD="$N_THRESHOLD" \
    PGMONHUB_MESSAGE="$N_MESSAGE" PGMONHUB_HOST="$(hostname)" \
    PGMON_EVENT="$N_EVENT" PGMON_SEVERITY="$N_SEVERITY" PGMON_DB="$N_DB" \
    PGMON_METRIC="$N_METRIC" PGMON_VALUE="$N_VALUE" PGMON_THRESHOLD="$N_THRESHOLD" \
    PGMON_MESSAGE="$N_MESSAGE" PGMON_HOST="$(hostname)" \
        timeout "$NOTIFY_TIMEOUT" bash -c "$NOTIFY_COMMAND" >/dev/null 2>&1
}

_notify_webhook() {
    [[ -z "$NOTIFY_WEBHOOK_URL" ]] && return 0
    command -v curl &>/dev/null || return 1
    local text="[pgmonhub] ${N_EVENT} ${N_SEVERITY} ${N_DB} ${N_METRIC}=${N_VALUE} (임계값 ${N_THRESHOLD}) ${N_MESSAGE}"
    # JSON 문자열 이스케이프: \ " 그리고 개행/탭/기타 제어문자 (메시지에 개행이 있으면 JSON 이 깨져 알림 누락되던 문제)
    text="${text//\\/\\\\}"; text="${text//\"/\\\"}"
    text="${text//$'\n'/\\n}"; text="${text//$'\r'/\\r}"; text="${text//$'\t'/\\t}"
    text=$(printf '%s' "$text" | tr -d '\000-\010\013\014\016-\037')
    # Slack / Teams 형식 {"text": ...}. 다른 시스템으로 보내려면 이 payload 를 바꾼다
    curl -fsS -m "$NOTIFY_TIMEOUT" -H 'Content-Type: application/json' \
        -d "{\"text\":\"${text}\"}" "$NOTIFY_WEBHOOK_URL" >/dev/null 2>&1
}

# notify_alert <FIRED|RESOLVED> <db닉네임> <severity> <metric> <value> <threshold> <message>
notify_alert() {
    N_EVENT=$1 N_DB=$2 N_SEVERITY=$3 N_METRIC=$4 N_VALUE=$5 N_THRESHOLD=$6 N_MESSAGE=${7:-}
    [[ "$N_EVENT" == "RESOLVED" && "$NOTIFY_ON_RESOLVE" != "true" ]] && return 0
    [[ "$N_EVENT" == "FIRED" && "$NOTIFY_MIN_SEVERITY" == "CRIT" && "$N_SEVERITY" != "CRIT" ]] && return 0
    local ch
    for ch in ${NOTIFY_CHANNELS//,/ }; do
        if declare -F "_notify_${ch}" >/dev/null; then
            "_notify_${ch}" || echo "[notify] ${ch} 발송 실패" >&2
        else
            echo "[notify] 알 수 없는 채널: ${ch}" >&2
        fi
    done
    return 0
}
