#!/bin/bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub
# =============================================================
# 웹 서버 테스트: 저장소를 만들고 internal/server 의 Go 테스트 + 설정 / 시작 / 중지 명령 확인
#  ⚠ 테스트용 PG 에서만 실행 (pgmon DB 와 pgmon_* 역할을 만들고 지움). go 가 없으면 건너뜀 (릴리스 파일에는 소스가 없음)
#  사용: PGPASSWORD=<superuser 비번> bash tests/test_server.sh
# =============================================================
set -uo pipefail
SRC="$(cd "$(dirname "$0")/.." && pwd)"; cd "$SRC" || exit 1
[[ -d internal/server ]] && command -v go >/dev/null || { echo "go 또는 소스가 없어 건너뜀"; exit 0; }
H=${PGHOST:-127.0.0.1}; P=${PGPORT:-5432}; SUN="${PGSUPER:-postgres}"; : "${PGPASSWORD:?superuser 비밀번호를 PGPASSWORD 로 지정}"; SUPW="$PGPASSWORD"
pass=0; fail=0; ok(){ echo "  [PASS] $1"; pass=$((pass+1)); }; bad(){ echo "  [FAIL] $1"; fail=$((fail+1)); }
chk(){ if [[ "$2" == "$3" ]]; then ok "$1"; else bad "$1: '$2' ≠ '$3'"; fi; }
sq(){ PGPASSWORD="$SUPW" psql -XAtq -U "$SUN" -h "$H" -p "$P" -d "$1" -c "$2" 2>&1; }
if [[ "$(sq postgres "select count(*) from pg_database where datname='pgmon'")" != 0 && "${PGMONHUB_TEST_FORCE:-0}" != 1 ]]; then echo "pgmon DB 가 이미 있습니다. 중단합니다"; exit 2; fi
W=$(mktemp -d); HUB="$W/hub"; PORT=18443
cleanup(){ [[ -f "$HUB/conf/run/server.pid" ]] && kill "$(cat "$HUB/conf/run/server.pid")" 2>/dev/null; sleep 0.5; sq postgres "drop database if exists pgmon with (force)" >/dev/null
    for r in pgmon_owner pgmon_writer pgmon_reader pgmon_server; do sq postgres "drop role if exists $r" >/dev/null; done; }
trap 'cleanup; rm -rf "$W"' EXIT; cleanup
mkdir -p "$HUB/bin" "$HUB/conf"; cp -r pgmon*.sh lib sql collector manifest.json "$HUB/"
bash scripts/build_server.sh "$HUB/bin" "$(go env GOARCH)" || { echo "빌드 실패"; exit 1; }
printf 'REPO_HOST=%s\nREPO_PORT=%s\nREPO_DBNAME=pgmon\nREPO_USER=pgmon_writer\nREPO_PASS=w\nTARGET_COUNT=0\n' "$H" "$P" > "$HUB/conf/pgmonhub.conf"
( export PGMONHUB_HOME=$HUB; source "$HUB/conf/pgmonhub.conf"; source "$HUB/lib/init.sh" 2>/dev/null; init_repo_db "$SUN" "$SUPW" ) >"$W/o" 2>&1 || { cat "$W/o"; exit 1; }

echo "== 1. 설정 / 시작 / 중지 =="
C="$HUB/pgmonhub_ctl.sh"; export PGMONHUB_SUPER_PASS="$SUPW"
bash "$C" server-start >"$W/o" 2>&1 </dev/null; chk "설정 전에는 시작 안 함" "$?" 1
PGMONHUB_ADMIN_PASS=short bash "$C" server-setup -listen ":$PORT" >"$W/o" 2>&1 </dev/null; chk "짧은 관리자 비밀번호 거부" "$?" 1
[[ ! -e "$HUB/conf/server.conf" ]] && ok "거부했을 때 설정 파일을 만들지 않음" || bad "설정 파일이 남음"
PGMONHUB_ADMIN_PASS='First-pass-001' bash "$C" server-setup -listen ":$PORT" >"$W/o" 2>&1 </dev/null; chk "server-setup" "$?" 0
chk "설정 파일 권한" "$(stat -c %a "$HUB/conf/server.conf")" 600
grep -qF "$SUPW" "$HUB/conf/server.conf" && bad "superuser 비밀번호가 설정 파일에 있음" || ok "superuser 비밀번호를 저장하지 않음"
bash "$C" server-start >"$W/o" 2>&1 </dev/null; chk "server-start" "$?" 0; cat "$W/o"
CA="--cacert $HUB/conf/certs/ca.crt"; U="https://localhost:$PORT"
chk "HTTPS (내부 CA 로 확인)" "$(curl -s $CA -o /dev/null -w '%{http_code}' "$U/login")" 200
curl -s $CA --tls-max 1.1 "$U/login" >/dev/null 2>&1; [[ $? != 0 ]] && ok "TLS 1.1 거부" || bad "TLS 1.1 허용"
[[ "$(curl -s -m 3 "http://localhost:$PORT/login" | head -c 200)" != *login* ]] && ok "HTTP 로는 안 열림" || bad "HTTP 로 열림"
lg(){ curl -s $CA -o /dev/null -w '%{http_code}' --data-urlencode "login=admin" --data-urlencode "password=$1" "$U/login"; }
chk "관리자 로그인" "$(lg First-pass-001)" 303; chk "틀린 비밀번호" "$(lg nope-nope-nope)" 401
PGMONHUB_ADMIN_PASS='Other-pass-002' bash "$C" server-setup >"$W/o" 2>&1 </dev/null; chk "server-setup 다시 실행" "$?" 0
chk "다시 실행해도 관리자 비밀번호 유지" "$(lg First-pass-001)" 303
PGMONHUB_ADMIN_PASS='Third-pass-003' bash "$C" server-reset-admin >"$W/o" 2>&1 </dev/null; chk "관리자 비밀번호 재설정" "$?/$(lg Third-pass-003)/$(lg First-pass-001)" 0/303/401
kill -9 "$(cat "$HUB/conf/run/server.pid")"; sleep 0.3; bash "$C" watchdog; chk "죽으면 watchdog 이 살림" "$(curl -s $CA -o /dev/null -w '%{http_code}' "$U/login")" 200
bash "$C" server-stop >/dev/null; bash "$C" watchdog; curl -s $CA "$U/login" >/dev/null && bad "중지 안 됨" || ok "server-stop 뒤에는 watchdog 도 안 살림"

echo "== 2. 권한 / 로그인 / 증가량 (Go) =="
PGMONHUB_TEST_CONF="$HUB/conf/server.conf" PGMONHUB_TEST_SUPER="host=$H port=$P user=$SUN password=$SUPW dbname=pgmon" go test -count=1 ./... 2>&1 | tail -60
[[ ${PIPESTATUS[0]} == 0 ]] && ok "go test" || bad "go test"
echo; echo "결과: PASS $pass / FAIL $fail"; [[ $fail -eq 0 ]]
