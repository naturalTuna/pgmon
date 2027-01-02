#!/bin/bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub
# =============================================================
# 버전 올리기 테스트: pgmon 1.2.0 설치본에 데이터를 쌓고 pgmonhub 로 올림
#   1. 실패하는 경우: 비밀번호 틀림 / 변경 SQL 오류 → 설정과 데이터가 그대로이고 옛 수집기가 다시 돎
#   2. 다른 폴더로 (--from): 데이터 / 설정 / 알림 설정 / crontab 유지, 새 수집기가 이어서 수집
#   3. 다시 실행해도 안전, 더 새 스키마는 거부
#   4. 같은 폴더에 덮어쓰기: 옛 이름 명령과 옛 conf 도 동작
#   5. 옛 이름 환경변수(PGMON_HOME, PGMON_*)로 부르는 알림
#   6. 신규 설치도 최신 스키마 버전으로 시작
#  ⚠ 테스트용 PG 에서만 실행 (pgmon / tgt DB, pgmon_* / mon 역할을 만들고 지움). crontab 은 가짜로 바꿔서 실제 것은 안 건드림
#  사용: PGPASSWORD=<superuser 비번> bash tests/test_upgrade.sh
# =============================================================
set -uo pipefail
SRC="$(cd "$(dirname "$0")/.." && pwd)"
H=${PGHOST:-127.0.0.1}; export PGHOST=$H PGPORT=${PGPORT:-5432}
: "${PGPASSWORD:?superuser 비밀번호를 PGPASSWORD 로 지정}"
SUPW="$PGPASSWORD"; SUN="${PGSUPER:-postgres}"
pass=0; fail=0; ok(){ echo "  [PASS] $1"; pass=$((pass+1)); }; bad(){ echo "  [FAIL] $1"; fail=$((fail+1)); }
chk(){ if [[ "$2" == "$3" ]]; then ok "$1"; else bad "$1: '$2' ≠ '$3'"; fi; }
sq(){ PGPASSWORD="$SUPW" psql -XAtq -U "$SUN" -h "$H" -d "$1" -c "$2" 2>&1; }
if [[ "$(sq postgres "select count(*) from pg_database where datname='pgmon'")" != 0 && "${PGMONHUB_TEST_FORCE:-0}" != 1 ]]; then
    echo "pgmon DB 가 이미 있습니다. 운영 저장소일 수 있어 중단합니다 (테스트 서버면 PGMONHUB_TEST_FORCE=1)"; exit 2
fi
W=$(mktemp -d)
cleanup(){ local p
    for p in "$W"/*/conf/run/collector_*.pid; do [[ -f "$p" ]] && kill "$(cat "$p")" 2>/dev/null; done; sleep 1
    sq postgres "drop database if exists pgmon with (force)" >/dev/null; sq postgres "drop database if exists tgt with (force)" >/dev/null
    for p in pgmon_owner pgmon_writer pgmon_reader pgmon_server mon; do sq postgres "drop role if exists $p" >/dev/null; done; }
trap 'cleanup; rm -rf "$W"' EXIT
# 가짜 crontab (실제 crontab 을 건드리지 않음)
mkdir "$W/bin"; export CRONF="$W/cron"; echo "0 1 * * * /home/me/backup.sh" > "$CRONF"
cat > "$W/bin/crontab" <<'C'
#!/bin/bash
case "$1" in -l) cat "$CRONF" ;; -) cat > "$CRONF.new" && mv "$CRONF.new" "$CRONF" ;; esac
C
chmod +x "$W/bin/crontab"; export PATH="$W/bin:$PATH"; unset PGMON_HOME PGMONHUB_HOME

newprog(){ mkdir -p "$1"; ( cd "$SRC" && tar -cf - pgmon*.sh collector lib sql manifest.json conf/*.sample ) | tar -xf - -C "$1"; }
install_old(){   # 1.2.0 설치 + 대상 1개 + 수집
    mkdir -p "$1"; tar -xzf "$SRC/tests/fixtures/pgmon-1.2.0.tar.gz" -C "$1"
    { echo "\\set writer_pass 'old''pw'"; cat "$1/sql/init.sql"; } | PGPASSWORD="$SUPW" psql -Xq -U "$SUN" -h "$H" -d postgres >/dev/null 2>&1
    cat > "$1/conf/pgmon.conf" <<C
REPO_HOST=$H
REPO_PORT=$PGPORT
REPO_DBNAME=pgmon
REPO_USER=pgmon_writer
REPO_PASS=old\'pw
TARGET_COUNT=1
TARGET_1_NICKNAME=db1
TARGET_1_HOST=$H
TARGET_1_PORT=$PGPORT
TARGET_1_DBNAME=tgt
TARGET_1_USER=mon
TARGET_1_PASS=monpw
TARGET_1_RETENTION=40
C
    chmod 600 "$1/conf/pgmon.conf"
    ( export PGMON_HOME=$1; source "$1/conf/pgmon.conf"; source "$1/lib/init.sh" 2>/dev/null; _sync_targets_to_repo )
    sq pgmon "update pgmon.collection_config set interval_sec=5 where metric_name in ('dashboard','session');
              insert into pgmon.alert_config(db_id,metric_name,warn_threshold,crit_threshold) values (1,'cpu_usage_pct',11,22);
              insert into pgmon.snap_statement(db_id,queryid,query,calls) values (1,-123,'select ''옛 데이터''',7);
              insert into pgmon.alert_history(db_id,metric_name,severity,message) values (1,'manual_test','WARN','old alert')" >/dev/null
    bash "$1/pgmon_ctl.sh" start all >/dev/null
    for _ in $(seq 30); do [[ "$(sq pgmon "select count(*) > 0 from pgmon.snap_server_info")" == t ]] && break; sleep 1; done; }
# $1 시각까지의 모든 데이터 지문 (버전을 올리며 새로 생기는 것은 제외: schema_version, 003 의 allow_session_kill 컬럼과 db_down_sec 임계값)
fp(){ local t c out=""
    for t in registered_db collection_config alert_config alert_history snap_server_info snap_session snap_statement snap_vacuum snap_lock snap_table snap_index snap_replication snap_repl_slot; do
        c=true; [[ $t == snap_* ]] && c="collected_at <= '$1'"; [[ $t == alert_history ]] && c="fired_at <= '$1' and message='old alert'"; [[ $t == alert_config ]] && c="metric_name <> 'db_down_sec'"
        out+="$t=$(sq pgmon "select count(*)||':'||coalesce(md5(string_agg((to_jsonb(x) - 'allow_session_kill')::text, '|' order by (to_jsonb(x) - 'allow_session_kill')::text)),'-') from pgmon.$t x where $c") "
    done; echo "$out"; }
running(){ [[ -f "$1/conf/run/collector_db1.pid" ]] && kill -0 "$(cat "$1/conf/run/collector_db1.pid")" 2>/dev/null; }
grows(){ local a; a=$(sq pgmon "select now()"); for _ in $(seq 25); do sleep 1; [[ "$(sq pgmon "select count(*)>0 from pgmon.snap_server_info where collected_at > '$a'")" == t ]] && return 0; done; return 1; }

# 수집기의 5초 대기가 막 시작된 순간까지 기다림
at_sleep(){ local p s0 s1; p=$(cat "$1/conf/run/collector_db1.pid"); s0=$(pgrep -P "$p" -fx "sleep 5")
    for _ in $(seq 200); do s1=$(pgrep -P "$p" -fx "sleep 5"); [[ -n "$s1" && "$s1" != "$s0" ]] && return 0; sleep 0.05; done; }

cleanup; sq postgres "create database tgt" >/dev/null; sq postgres "create role mon login superuser password 'monpw'" >/dev/null
OLD="$W/pgmon"; NEW="$W/pgmonhub"
install_old "$OLD"
echo 'NOTIFY_MIN_SEVERITY="CRIT"' > "$OLD/conf/notify.conf"; echo "old log" > "$OLD/conf/alerts.log"
bash "$OLD/pgmon_ctl.sh" cron-install >/dev/null
running "$OLD" && ok "준비: 1.2.0 수집 중 ($(sq pgmon "select count(*) from pgmon.snap_server_info")행)" || bad "준비: 1.2.0 수집기가 안 돎"
newprog "$NEW"; T0=$(sq pgmon "select now()"); F0=$(fp "$T0"); cronold=$(cat "$CRONF")

echo "== 1. 실패하는 경우 =="
PGMONHUB_SUPER_PASS=wrong bash "$NEW/pgmonhub_ctl.sh" upgrade --from "$OLD" -y </dev/null >"$W/o" 2>&1; chk "비밀번호가 틀리면 거부" "$?" 1
running "$OLD" && [[ ! -e "$NEW/conf/pgmonhub.conf" ]] && ok "아무것도 안 바뀜 (옛 수집기 그대로)" || bad "거부했는데 바뀐 것이 있음"
echo n | PGMONHUB_SUPER_PASS="$SUPW" bash "$NEW/pgmonhub_ctl.sh" upgrade --from "$OLD" >"$W/o" 2>&1
running "$OLD" && [[ ! -e "$NEW/conf/pgmonhub.conf" ]] && ok "확인에서 n 이면 취소" || bad "취소했는데 바뀜"
printf 'create table pgmon.half_done(a int);\nselect 1/0;\n' > "$NEW/sql/migrations/999_broken.sql"
at_sleep "$OLD"
PGMONHUB_SUPER_PASS="$SUPW" bash "$NEW/pgmonhub_ctl.sh" upgrade --from "$OLD" -y >"$W/o" 2>&1; chk "변경 SQL 이 실패하면 실패로 끝남" "$?" 1
chk "실패한 변경은 통째로 취소" "$(sq pgmon "select to_regclass('pgmon.half_done') is null and not exists (select 1 from pgmon.schema_version where version=999)")" t
[[ ! -e "$NEW/conf/pgmonhub.conf" && ! -e "$NEW/conf/notify.conf" && -f "$OLD/conf/pgmon.conf" ]] && ok "설정 되돌림" || bad "설정이 남음: $(ls "$NEW/conf")"
running "$OLD" && grows && ok "옛 수집기가 다시 수집" || { bad "옛 수집기가 안 돎"; cat "$W/o"; }
chk "crontab 그대로" "$(cat "$CRONF")" "$cronold"; chk "데이터 그대로" "$(fp "$T0")" "$F0"
rm "$NEW/sql/migrations/999_broken.sql"

echo "== 2. 다른 폴더로 올리기 (--from) =="
PGMONHUB_SUPER_PASS="$SUPW" bash "$NEW/pgmonhub_ctl.sh" upgrade --from "$OLD" -y >"$W/o" 2>&1; rc=$?
chk "upgrade 성공" "$rc" 0; [[ $rc == 0 ]] || cat "$W/o"
need=$(ls "$SRC"/sql/migrations/*.sql | tail -1 | xargs basename | cut -c1-3)
chk "스키마 버전" "$(sq pgmon "select max(version) from pgmon.schema_version")" "$((10#$need))"
chk "올리기 전 데이터와 설정이 전부 그대로" "$(fp "$T0")" "$F0"
cmp -s "$OLD/conf/pgmon.conf" "$NEW/conf/pgmonhub.conf" && ok "접속 설정 그대로" || bad "접속 설정이 다름"
chk "설정 파일 권한" "$(stat -c %a "$NEW/conf/pgmonhub.conf")" 600
[[ "$(cat "$NEW/conf/notify.conf")" == 'NOTIFY_MIN_SEVERITY="CRIT"' && -f "$NEW/conf/alerts.log" ]] && ok "알림 설정 / 기록 유지" || bad "알림 설정"
! running "$OLD" && running "$NEW" && grows && ok "새 수집기가 이어서 수집" || { bad "새 수집기"; cat "$NEW"/conf/collector_*.log; }
chk "crontab: 옛 항목 제거" "$(grep -cF "$OLD/" "$CRONF")" 0; chk "crontab: 새 항목 2줄" "$(grep -cF "$NEW/pgmonhub_ctl.sh" "$CRONF")" 2
chk "crontab: 다른 항목 유지" "$(grep -c backup.sh "$CRONF")" 1
chk "수집기 계정은 스키마 버전을 못 고침" "$(sq pgmon "select has_table_privilege('pgmon_writer','pgmon.schema_version','INSERT,UPDATE,DELETE')||'/'||has_table_privilege('pgmon_writer','pgmon.schema_version','SELECT')")" "false/true"
grep -q "스키마 버전" "$NEW"/conf/collector_db1.log && bad "수집기 로그에 스키마 경고" || ok "스키마 경고 없음"

echo "== 3. 다시 실행 / 더 새 스키마 =="
n=$(sq pgmon "select count(*) from pgmon.schema_version")
PGMONHUB_SUPER_PASS="$SUPW" bash "$NEW/pgmonhub_ctl.sh" upgrade -y >"$W/o" 2>&1; chk "다시 실행해도 성공" "$?" 0
chk "변경을 두 번 적용하지 않음" "$(sq pgmon "select count(*) from pgmon.schema_version")" "$n"
running "$NEW" && ok "수집기 재시작" || bad "수집기 재시작"; chk "crontab 중복 없음" "$(grep -cF "$NEW/" "$CRONF")" 2
PGMONHUB_SUPER_PASS="$SUPW" bash "$NEW/pgmonhub_ctl.sh" upgrade --from "$OLD" -y >"$W/o" 2>&1; chk "이미 설정이 있는 폴더로는 거부" "$?" 1
sq pgmon "insert into pgmon.schema_version values (999,'future',repeat('0',64),'9.9.9')" >/dev/null
PGMONHUB_SUPER_PASS="$SUPW" bash "$NEW/pgmonhub_ctl.sh" upgrade -y >"$W/o" 2>&1; chk "더 새 스키마는 거부" "$?" 1
bash "$NEW/pgmonhub_ctl.sh" cron-remove >/dev/null; chk "cron-remove 는 다른 항목을 남김" "$(cat "$CRONF")" "0 1 * * * /home/me/backup.sh"

echo "== 4. 같은 폴더에 덮어쓰기 / 옛 이름 =="
cleanup; sq postgres "create database tgt" >/dev/null; sq postgres "create role mon login superuser password 'monpw'" >/dev/null
IN="$W/inplace"; install_old "$IN"; T0=$(sq pgmon "select now()"); F0=$(fp "$T0"); newprog "$IN"
[[ "$(bash "$IN/pgmon_ctl.sh" status 2>&1)" == *db1*실행중* ]] && ok "upgrade 전에도 옛 명령 + 옛 conf 동작" || bad "옛 명령"
bash "$IN/pgmon_ctl.sh" restart all >/dev/null; sleep 3
grep -q "스키마 버전 0" "$IN/conf/collector_db1.log" && running "$IN" && ok "upgrade 전: 로그에 안내하고 수집은 계속" || { bad "스키마 안내"; tail -3 "$IN/conf/collector_db1.log"; }
PGMONHUB_SUPER_PASS="$SUPW" bash "$IN/pgmon_ctl.sh" upgrade -y >"$W/o" 2>&1; rc=$?; chk "옛 이름 명령으로 upgrade" "$rc" 0; [[ $rc == 0 ]] || cat "$W/o"
[[ -f "$IN/conf/pgmonhub.conf" && ! -e "$IN/conf/pgmon.conf" ]] && ok "conf 이름 변경" || bad "conf 이름"
chk "데이터 그대로" "$(fp "$T0")" "$F0"; running "$IN" && grows && ok "수집 계속" || bad "수집 안 됨"
bash "$IN/pgmon_check.sh" --wait 8 > "$W/o" 2>&1; grep -q "PASS.*C1 스키마 버전" "$W/o" && grep -q "PASS.*C5" "$W/o" && ok "점검 리포트 (옛 이름으로 실행)" || { bad "점검"; grep -E "FAIL|C1|C5" "$W/o"; }

# 중지할 때 수집기의 자식(sleep / psql)이 중복 실행 방지 잠금을 쥔 채 남으면 새 수집기가 바로 꺼졌음 (1.2.0 까지)
#   5초 대기가 막 시작됐을 때 중지해야 재현됨 (중지는 4초 기다린 뒤 강제 종료) → 그 순간에 맞춰 restart
n=0
for i in 1 2 3; do
    at_sleep "$IN"
    bash "$IN/pgmonhub_ctl.sh" restart all >/dev/null; sleep 2; running "$IN" && n=$((n+1))
    bash "$IN/pgmonhub_ctl.sh" start all >/dev/null; sleep 2
done
chk "대기 중에 restart 해도 수집기가 살아 있음" "$n" 3

echo "== 5. 옛 이름 환경변수로 알림 =="
( unset PGMONHUB_HOME; export PGMON_HOME="$IN"; source "$IN/lib/notify.sh"; NOTIFY_CHANNELS="log,command"
  NOTIFY_COMMAND="echo \"\$PGMON_MESSAGE/\$PGMONHUB_MESSAGE\" > $W/cmd"; notify_alert FIRED c1 CRIT vip_state DOWN OK "옛호출" )
chk "PGMON_* 와 PGMONHUB_* 둘 다 전달" "$(cat "$W/cmd" 2>/dev/null)" "옛호출/옛호출"; grep -q 옛호출 "$IN/conf/alerts.log" && ok "옛 PGMON_HOME 으로 기록" || bad "알림 기록"
echo "== 6. 신규 설치 (초기화 메뉴의 함수) =="
cleanup; FR="$W/fresh"; newprog "$FR"
fresh(){ ( export PGMONHUB_HOME=$FR; source "$FR/lib/init.sh" 2>/dev/null; REPO_HOST=$H REPO_PORT=$PGPORT REPO_USER=pgmon_writer REPO_PASS=newpw; init_repo_db "$SUN" "$SUPW" ) >"$W/o" 2>&1; }
fresh; chk "초기화 성공" "$?" 0; chk "처음부터 최신 스키마 버전" "$(sq pgmon "select max(version) from pgmon.schema_version")" "$((10#$need))"
echo "select 1/0;" > "$FR/sql/migrations/999_broken.sql"; fresh; rc=$?
[[ $rc != 0 ]] && grep -q "division by zero" "$W/o" && ok "변경 SQL 실패를 초기화 실패로 알림" || { bad "초기화 실패 처리 (rc=$rc)"; cat "$W/o"; }
echo; echo "결과: PASS $pass / FAIL $fail"; [[ $fail -eq 0 ]]
