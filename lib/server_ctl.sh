#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub
# =============================================================
# lib/server_ctl.sh – 웹 서버(pgmonhub-server) 설정 / 시작 / 중지 (root, systemd 불필요)
# =============================================================
#  실행 파일 bin/pgmonhub-server-<amd64|arm64>, 설정 conf/server.conf, 로그 conf/server.log
#  conf/run/server.want 가 있으면 "계속 돌아야 함" → watchdog 이 죽어 있으면 다시 띄움
# =============================================================
SRV_CONF="${PGMONHUB_HOME}/conf/server.conf"
SRV_LOG="${PGMONHUB_HOME}/conf/server.log"
SRV_PID="${PGMONHUB_HOME}/conf/run/server.pid"
SRV_WANT="${PGMONHUB_HOME}/conf/run/server.want"

srv_bin() {
    local a; case "$(uname -m)" in x86_64) a=amd64 ;; aarch64) a=arm64 ;; *) a=$(uname -m) ;; esac
    echo "${PGMONHUB_HOME}/bin/pgmonhub-server-${a}"
}
srv_pid() {
    local p; p=$(cat "$SRV_PID" 2>/dev/null) || return 1
    [[ "$p" =~ ^[0-9]+$ ]] && kill -0 "$p" 2>/dev/null && tr '\0' ' ' < "/proc/$p/cmdline" 2>/dev/null | grep -q "pgmonhub-server" && { echo "$p"; return 0; }
    return 1
}

srv_start() {
    local b i; b=$(srv_bin)
    [[ -x "$b" ]] || { echo "✘ 실행 파일이 없습니다: $b" >&2; return 1; }
    [[ -f "$SRV_CONF" ]] || { echo "✘ 웹 서버 설정이 없습니다. 먼저: bash pgmonhub_ctl.sh server-setup" >&2; return 1; }
    mkdir -p "${PGMONHUB_HOME}/conf/run"; touch "$SRV_WANT"
    srv_pid >/dev/null && return 0
    [[ $(stat -c %s "$SRV_LOG" 2>/dev/null || echo 0) -gt $(( 10 * 1024 * 1024 )) ]] && mv "$SRV_LOG" "${SRV_LOG}.1"
    setsid nohup "$b" serve -conf "$SRV_CONF" >> "$SRV_LOG" 2>&1 < /dev/null &
    echo $! > "$SRV_PID"
    # 접속 / 인증서 / 포트 오류면 바로 끝나므로 잠깐 지켜봄
    for i in 1 2 3 4 5 6 7 8; do sleep 0.25; srv_pid >/dev/null || { rm -f "$SRV_PID"; tail -n 1 "$SRV_LOG" >&2; return 1; }; done
}
srv_stop() {
    local p i; rm -f "$SRV_WANT"
    p=$(srv_pid) || { rm -f "$SRV_PID"; return 0; }
    kill "$p" 2>/dev/null
    for i in $(seq 40); do kill -0 "$p" 2>/dev/null || break; sleep 0.2; done
    kill -9 "$p" 2>/dev/null; rm -f "$SRV_PID"; return 0
}

srv_secret() {  # $1=변수 이름 $2=안내. 이미 환경변수로 받았으면 묻지 않음
    local v="${!1:-}"
    if [[ -z "$v" && -t 0 ]]; then printf "%s: " "$2"; IFS= read -rs v; printf "\n"; fi
    printf -v "$1" '%s' "$v"; export "${1?}"
}
cmd_server_setup() {   # [-admin 이름] [-listen :8443] [-superuser 계정] [-sslmode ...] 을 그대로 넘김
    local b admin=admin i; b=$(srv_bin)
    [[ -x "$b" ]] || { echo "✘ 실행 파일이 없습니다: $b" >&2; return 1; }
    for ((i=1; i<$#; i++)); do [[ "${!i}" == -admin || "${!i}" == --admin ]] && { i=$((i+1)); admin="${!i}"; }; done
    srv_secret PGMONHUB_SUPER_PASS "저장소 DB superuser 비밀번호"
    srv_secret PGMONHUB_ADMIN_PASS "웹 관리자(${admin}) 새 비밀번호 (10자 이상, 로그인 이름 포함 불가)"
    "$b" setup -conf "$SRV_CONF" -repo-host "$REPO_HOST" -repo-port "$REPO_PORT" "$@" || return 1
    echo "다음: bash ${PGMONHUB_HOME}/pgmonhub_ctl.sh server-start"
}
cmd_server_start() {
    srv_start || { echo "✘ 웹 서버 시작 실패 — 로그: ${SRV_LOG}"; return 1; }
    echo "✔ 웹 서버 시작 (PID $(srv_pid))  https://$(hostname)$(sed -nE 's/^listen *= *//p' "$SRV_CONF")"
}
cmd_server_status() {
    if srv_pid >/dev/null; then echo "웹 서버: 실행중 (PID $(srv_pid), 로그 ${SRV_LOG})"
    elif [[ -f "$SRV_CONF" ]]; then echo "웹 서버: 중지 — bash pgmonhub_ctl.sh server-start"
    else echo "웹 서버: 설정 안 함 — bash pgmonhub_ctl.sh server-setup"; fi
}
cmd_server_reset_admin() {
    srv_secret PGMONHUB_ADMIN_PASS "새 비밀번호 (10자 이상)"
    "$(srv_bin)" reset-admin -conf "$SRV_CONF" -admin "${1:-admin}"
}
