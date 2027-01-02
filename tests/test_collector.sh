#!/bin/bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub
# =============================================================
# 수집기 테스트: DB 접속 실패 알림 / 복구, 웹에서 요청한 세션 종료
#  ⚠ 테스트용 PG 에서만 실행 (pgmon DB, 역할 pgmon_* / hubt_*, DB hubt_tgt 를 만들고 지움)
#  사용: PGPASSWORD=<superuser 비번> bash tests/test_collector.sh
# =============================================================
set -uo pipefail
SRC="$(cd "$(dirname "$0")/.." && pwd)"; cd "$SRC" || exit 1
H=${PGHOST:-127.0.0.1}; P=${PGPORT:-5432}; SUN="${PGSUPER:-postgres}"; : "${PGPASSWORD:?superuser 비밀번호를 PGPASSWORD 로 지정}"; SUPW="$PGPASSWORD"
pass=0; fail=0; ok(){ echo "  [PASS] $1"; pass=$((pass+1)); }; bad(){ echo "  [FAIL] $1"; fail=$((fail+1)); }
chk(){ if [[ "$2" == "$3" ]]; then ok "$1"; else bad "$1: '$2' ≠ '$3'"; fi; }
sq(){ PGPASSWORD="$SUPW" psql -XAtq -U "$SUN" -h "$H" -p "$P" -d "$1" -c "$2" 2>&1; }
r(){ sq pgmon "$1"; }
waitfor(){ local i; for ((i=0; i<$1; i++)); do [[ "$(r "$2")" == "$3" ]] && return 0; sleep 1; done; return 1; }
if [[ "$(sq postgres "select count(*) from pg_database where datname='pgmon'")" != 0 && "${PGMONHUB_TEST_FORCE:-0}" != 1 ]]; then echo "pgmon DB 가 이미 있습니다. 중단합니다"; exit 2; fi
W=$(mktemp -d); HUB="$W/hub"; CPID=""
cleanup(){ [[ -n "$CPID" ]] && kill "$CPID" 2>/dev/null; sleep 0.5
    sq postgres "drop database if exists pgmon with (force)" >/dev/null; sq postgres "drop database if exists hubt_tgt with (force)" >/dev/null
    for x in pgmon_owner pgmon_writer pgmon_reader pgmon_server hubt_mon hubt_app; do sq postgres "drop role if exists $x" >/dev/null; done; }
trap 'cleanup; rm -rf "$W"' EXIT; cleanup
mkdir -p "$HUB/conf"; cp -r pgmon*.sh lib sql collector manifest.json "$HUB/"
sq postgres "create role hubt_mon login password 'm'; grant pg_monitor, pg_signal_backend to hubt_mon; create role hubt_app login password 'a'" >/dev/null
sq postgres "create database hubt_tgt" >/dev/null
printf 'REPO_HOST=%s\nREPO_PORT=%s\nREPO_DBNAME=pgmon\nREPO_USER=pgmon_writer\nREPO_PASS=w\nTARGET_COUNT=1\nTARGET_1_NICKNAME=t1\nTARGET_1_HOST=%s\nTARGET_1_PORT=%s\nTARGET_1_DBNAME=hubt_tgt\nTARGET_1_USER=hubt_mon\nTARGET_1_PASS=m\n' "$H" "$P" "$H" "$P" > "$HUB/conf/pgmonhub.conf"
( export PGMONHUB_HOME=$HUB; source "$HUB/conf/pgmonhub.conf"; source "$HUB/lib/init.sh" 2>/dev/null; init_repo_db "$SUN" "$SUPW" ) >"$W/o" 2>&1 || { cat "$W/o"; exit 1; }
r "insert into pgmon.registered_db (nickname,host,port,dbname,username) values ('t1','$H',$P,'hubt_tgt','hubt_mon');
   insert into pgmon.collection_config (db_id,metric_name,interval_sec) select 1, m, 5 from unnest(array['dashboard','session']) m;
   insert into pgmon.collection_config (db_id,metric_name,interval_sec,enabled) select 1, m, 5, false from unnest(array['statement','vacuum','object','lock','replication']) m;
   update pgmon.alert_config set warn_threshold=10, crit_threshold=10 where metric_name='db_down_sec';
   update pgmon.alert_config set warn_threshold=1, crit_threshold=99 where metric_name='idle_in_tx_sessions'"
app(){ PGAPPNAME="$1" PGPASSWORD=a psql -Xq -U hubt_app -h "$H" -p "$P" -d hubt_tgt -c "$2" >"$W/$1.out" 2>&1 & }
pidof(){ sq postgres "select pid from pg_stat_activity where application_name='$1'"; }
start(){ INTERVAL_CACHE_SEC=5 PGMONHUB_HOME="$HUB" bash "$HUB/collector/collect.sh" 1 >>"$W/c.log" 2>&1 & CPID=$!; }

echo "== 1. 접속 실패 알림 =="
( echo "begin; select 1;"; sleep 90 ) | PGAPPNAME=itx PGPASSWORD=a psql -Xq -U hubt_app -h "$H" -p "$P" -d hubt_tgt >/dev/null 2>&1 &
start
waitfor 45 "select count(*) from pgmon.alert_history where metric_name='idle_in_tx_sessions' and resolved_at is null" 1 && ok "평소 알림 발생" || bad "idle in tx 알림"
chk "OS 지표를 못 읽으면 0 이 아니라 빈 값" "$(r "select count(*) from pgmon.snap_server_info where pg_version<>'' and (cpu_usage_pct is not null or mem_total_mb is not null)")" 0
chk "정상일 때 접속 실패 알림 없음" "$(r "select count(*) from pgmon.alert_history where metric_name='db_down_sec'")" 0
sq postgres "alter role hubt_mon nologin" >/dev/null
waitfor 60 "select severity from pgmon.alert_history where metric_name='db_down_sec' and resolved_at is null" CRIT && ok "접속이 안 되면 심각 알림" || bad "접속 실패 알림 없음"
[[ "$(r "select message from pgmon.alert_history where metric_name='db_down_sec'")" == *"접속 실패"*"not permitted to log in"* ]] && ok "알림에 이유가 들어감" || bad "이유 없음: $(r "select message from pgmon.alert_history where metric_name='db_down_sec'")"
grep -q "FIRED.*t1 db_down_sec" "$HUB/conf/alerts.log" && ok "알림 채널로 보냄" || bad "alerts.log 에 없음"
sleep 12
chk "끊긴 동안 다른 알림을 해소하지 않음" "$(r "select count(*) from pgmon.alert_history where metric_name='idle_in_tx_sessions' and resolved_at is null")" 1
chk "같은 알림을 되풀이하지 않음" "$(r "select count(*) from pgmon.alert_history where metric_name='db_down_sec'")" 1
chk "끊긴 동안 값을 0 으로 쌓지 않음" "$(r "select count(*) from pgmon.snap_server_info where pg_version='' and total_sessions is not null")" 0
sq postgres "alter role hubt_mon login" >/dev/null
waitfor 30 "select count(*) from pgmon.alert_history where metric_name='db_down_sec' and resolved_at is not null" 1 && ok "복구하면 해소" || bad "해소 안 됨"
grep -q "RESOLVED.*t1 db_down_sec" "$HUB/conf/alerts.log" && ok "복구도 알림" || bad "복구 알림 없음"

echo "== 2. 세션 종료 요청 =="
app q1 "select pg_sleep(300)"; app q2 "select pg_sleep(301), 'it''s | 한글'"; app q3 "select pg_sleep(302)"
PGAPPNAME=sup PGPASSWORD="$SUPW" psql -Xq -U "$SUN" -h "$H" -p "$P" -d hubt_tgt -c "select pg_sleep(303)" >/dev/null 2>&1 &
waitfor 30 "select count(distinct appname) from pgmon.snap_session where appname in ('q1','q2','q3','sup')" 4 || bad "세션이 수집되지 않음"
# 웹 서버가 넣는 것과 같은 INSERT
ask(){ r "insert into pgmon.session_action (db_id,requested_by,kind,pid,usename,query,query_age_sec,seen_at${4:+,requested_at}) select 1,'tester','$2',pid,usename,query,duration_sec$3,collected_at${4:+,$4} from pgmon.snap_session where appname='$1' order by collected_at desc limit 1 returning action_id" | head -1; }
done_(){ waitfor 20 "select status from pgmon.session_action where action_id=$1" "$2" && ok "$3" || bad "$3: $(r "select status||' '||result from pgmon.session_action where action_id=$1")"; }
a=$(ask q1 cancel ""); sleep 11
chk "꺼져 있으면 실행하지 않음" "$(r "select status from pgmon.session_action where action_id=$a")/$([[ -n "$(pidof q1)" ]] && echo 살아있음)" pending/살아있음
r "delete from pgmon.session_action; update pgmon.registered_db set allow_session_kill=true"
done_ "$(ask q1 cancel "")" done "쿼리 취소"; sleep 1; grep -q "canceling statement due to user request" "$W/q1.out" && ok "대상 쿼리가 취소됨" || bad "취소 안 됨: $(cat "$W/q1.out")"
done_ "$(ask q2 terminate "")" done "세션 끊기 (따옴표, |, 한글이 든 쿼리)"; sleep 1; chk "세션이 사라짐" "$(pidof q2)" ""
done_ "$(ask q2 terminate "")" gone "이미 끝난 세션"
done_ "$(ask q3 terminate "+60")" gone "같은 PID 라도 쿼리 시작 시각이 다르면 안 끊음"
done_ "$(r "insert into pgmon.session_action (db_id,requested_by,kind,pid,usename,query,query_age_sec,seen_at) select 1,'t','terminate',pid,'other',query,duration_sec,collected_at from pgmon.snap_session where appname='q3' order by collected_at desc limit 1 returning action_id" | head -1)" gone "유저가 다르면 안 끊음"
done_ "$(ask q3 terminate "" "now() - interval '2 minutes'")" expired "밀린 요청은 실행하지 않음"
[[ -n "$(pidof q3)" ]] && ok "q3 는 그대로 살아 있음" || bad "q3 가 끊김"
done_ "$(ask sup terminate "")" failed "superuser 세션은 권한 부족으로 실패"
[[ "$(r "select result from pgmon.session_action where status='failed'")" == *ermission* || "$(r "select result from pgmon.session_action where status='failed'")" == *superuser* ]] && ok "실패 이유 기록" || bad "이유: $(r "select result from pgmon.session_action where status='failed'")"
chk "수집기 계정은 요청을 만들 수 없음" "$(r "select has_table_privilege('pgmon_writer','pgmon.session_action','INSERT')::text||has_column_privilege('pgmon_writer','pgmon.session_action','pid','UPDATE')::text")" falsefalse
chk "웹 계정은 허용 여부 말고는 등록 정보를 못 바꿈" "$(r "select has_column_privilege('pgmon_server','pgmon.registered_db','allow_session_kill','UPDATE')::text||has_column_privilege('pgmon_server','pgmon.registered_db','host','UPDATE')::text||has_column_privilege('pgmon_server','pgmon.session_action','status','UPDATE')::text")" truefalsefalse
sq postgres "select pg_terminate_backend(pid) from pg_stat_activity where application_name in ('q3','sup','itx')" >/dev/null
[[ $fail -eq 0 ]] || tail -20 "$W/c.log"
echo; echo "결과: PASS $pass / FAIL $fail"; [[ $fail -eq 0 ]]
