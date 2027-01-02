#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub
# =============================================================
# lib/compat.sh – 옛 이름(pgmon, 1.2.0 까지)의 환경변수 / 설정 파일 호환
# =============================================================
#  새 이름이 우선. 저장소 DB 이름(pgmon), 스키마(pgmon), 역할(pgmon_*)은 데이터 호환을 위해 바꾸지 않았음
# =============================================================
export PGMON_HOME="${PGMONHUB_HOME}"          # 사용자 스크립트(NOTIFY_COMMAND 등)가 옛 변수를 쓸 수 있음
PGMONHUB_LOCK_TIMEOUT="${PGMONHUB_LOCK_TIMEOUT:-${PGMON_LOCK_TIMEOUT:-3s}}"
PGMONHUB_STMT_TIMEOUT="${PGMONHUB_STMT_TIMEOUT:-${PGMON_STMT_TIMEOUT:-30s}}"

# 설정 파일 경로: conf/pgmonhub.conf. 없고 옛 이름 파일만 있으면 그 파일을 그대로 사용 (upgrade 가 이름을 바꿈)
hub_conf_file() {
    local d="${1:-$PGMONHUB_HOME}/conf"
    if [[ ! -f "$d/pgmonhub.conf" && -f "$d/pgmon.conf" ]]; then echo "$d/pgmon.conf"; else echo "$d/pgmonhub.conf"; fi
}
