#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub
# =============================================================
# lib/migrate.sh – 저장소 스키마 버전 확인 / 변경 SQL 적용
# =============================================================
#  sql/init.sql              : 기본 구조 (여러 번 실행해도 안전)
#  sql/migrations/NNN_*.sql  : 그 뒤의 변경. 번호 순서로, 아직 안 한 것만 한 번씩
#  적용 기록                 : pgmon.schema_version (번호, 이름, sha256, 적용 시각)
#
#  규칙: 이미 릴리스한 파일은 고치지 않고 새 번호를 추가한다.
#        파일 하나 = 트랜잭션 하나 (CREATE INDEX CONCURRENTLY, VACUUM 등은 쓸 수 없음)
#  쓰는 쪽이 REPO_HOST / REPO_PORT 를 채우고, 적용은 superuser 로 한다
# =============================================================
MIG_DIR="${PGMONHUB_HOME}/sql/migrations"

# "번호 파일경로" 목록 (번호 순)
mig_files() {
    local f b
    for f in "$MIG_DIR"/[0-9][0-9][0-9]_*.sql; do
        [[ -f "$f" ]] || continue
        b=$(basename "$f"); echo "$((10#${b%%_*})) $f"
    done
}
# 이 프로그램이 필요로 하는 버전
mig_latest() { mig_files | tail -1 | cut -d' ' -f1; }

# 저장소에 적용된 버전. $1=유저 $2=비번. 기록 테이블이 없으면(1.2.0 까지) 0, 접속 실패면 빈 값 + 1 반환
mig_current() {
    local v
    v=$(PGPASSWORD="$2" PGCONNECT_TIMEOUT=5 psql -h "$REPO_HOST" -p "$REPO_PORT" -U "$1" -d pgmon -XAtq \
        -c "SELECT to_regclass('pgmon.schema_version') IS NOT NULL" 2>/dev/null) || return 1
    [[ "$v" == t ]] || { echo 0; return 0; }
    PGPASSWORD="$2" psql -h "$REPO_HOST" -p "$REPO_PORT" -U "$1" -d pgmon -XAtq \
        -c "SELECT coalesce(max(version), 0) FROM pgmon.schema_version" 2>/dev/null
}

# 안 한 것만 순서대로 적용. $1=superuser $2=비번. 하나라도 실패하면 거기서 멈추고 1 반환 (그 파일은 전부 취소됨)
mig_apply() {
    local su=$1 pw=$2 cur n f name sha app out
    cur=$(mig_current "$su" "$pw") && [[ "$cur" =~ ^[0-9]+$ ]] || { echo "저장소 스키마 버전을 읽지 못했습니다" >&2; return 1; }
    app=$(sed -nE 's/^ *"version": "([^"]+)".*/\1/p' "${PGMONHUB_HOME}/manifest.json" 2>/dev/null)
    while read -r n f; do
        [[ -n "$n" && "$n" -gt "$cur" ]] || continue
        name=$(basename "$f" .sql); sha=$(sha256sum "$f" | cut -d' ' -f1)
        # advisory lock: 두 곳에서 동시에 돌려도 하나씩. 늦은 쪽은 PK 중복으로 취소됨
        if out=$({ echo "SELECT pg_advisory_xact_lock(hashtext('pgmon.schema_version')) \\g /dev/null"
                   echo "INSERT INTO pgmon.schema_version (version, name, sha256, app_version) VALUES ($n, :'name', :'sha', nullif(:'app', ''));"
                   cat "$f"; } \
                 | PGPASSWORD="$pw" psql -h "$REPO_HOST" -p "$REPO_PORT" -U "$su" -d pgmon -Xq -1 -f - \
                       -v ON_ERROR_STOP=1 -v name="$name" -v sha="$sha" -v app="$app" 2>&1); then
            echo "  ✔ ${name}"
        else
            echo "  ✘ ${name} 적용 실패 (이 변경은 취소됨)"; echo "$out" | sed 's/^/    /'
            return 1
        fi
    done < <(mig_files)
}
