#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub
# =============================================================
# lib/upgrade.sh – 버전 올리기 (pgmonhub_ctl.sh upgrade)
# =============================================================
#  설정(conf/)과 수집 데이터는 그대로 두고 저장소 스키마와 프로그램만 바꾼다
#    upgrade --from <옛 폴더>   새 폴더에 풀어 둔 프로그램으로 옮겨 감. 옛 폴더는 지우지 않음
#    upgrade                    같은 폴더에 덮어쓴 경우
#
#  순서: 확인(아무것도 안 바꿈) → 수집 중지 → 설정 → 저장소 SQL → 수집 시작 → crontab
#  저장소 SQL 까지에서 실패하면 설정을 되돌리고 옛 수집기를 다시 띄운다
# =============================================================

_up_die() { echo "✘ $*" >&2; exit 1; }

# crontab 에서 이 폴더들의 항목 제거 (새 이름 + 옛 이름). 나머지 항목은 그대로 출력
up_cron_without() {
    local d cur; cur=$(crontab -l 2>/dev/null || true)
    for d in "$@"; do cur=$(grep -vF -e "${d}/pgmonhub_ctl.sh" -e "${d}/pgmon_ctl.sh" <<< "$cur" || true); done
    printf '%s' "$cur"
}
up_cron_has() { crontab -l 2>/dev/null | grep -qF -e "$1/pgmonhub_ctl.sh watchdog" -e "$1/pgmon_ctl.sh watchdog"; }

# 폴더 $1 의 수집기를 $2(start|stop) — 그 폴더의 코드로 실행
_up_collectors() {
    local home=$1 act=$2 n; shift 2
    local ctl="$home/pgmonhub_ctl.sh"; [[ -f "$ctl" ]] || ctl="$home/pgmon_ctl.sh"
    for n in "$@"; do env -u PGMONHUB_HOME -u PGMON_HOME bash "$ctl" "$act" "$n" || return 1; done
}

cmd_upgrade() {
    local from="$PGMONHUB_HOME" su=postgres yes=false
    while [[ $# -gt 0 ]]; do
        case "$1" in
            --from)      from="${2:?--from 뒤에 옛 폴더 경로 필요}"; shift ;;
            --superuser) su="${2:?--superuser 뒤에 계정 이름 필요}"; shift ;;
            -y|--yes)    yes=true ;;
            *) _up_die "알 수 없는 옵션: $1" ;;
        esac
        shift
    done

    # ── 1. 확인 (여기서는 아무것도 바꾸지 않음) ──────────────
    from="$(cd "$from" 2>/dev/null && pwd)" || _up_die "폴더가 없습니다"
    local oldconf move=false; oldconf=$(hub_conf_file "$from")
    [[ "$from" != "$PGMONHUB_HOME" ]] && move=true
    [[ -f "$oldconf" ]] || _up_die "설정이 없습니다: ${from}/conf (옛 폴더는 --from <경로> 로 지정)"
    if $move && [[ -f "$(hub_conf_file)" ]]; then
        _up_die "새 폴더에 이미 설정이 있습니다: $(hub_conf_file) — 옮겨 온 적이 있으면 --from 없이 실행하세요"
    fi
    # shellcheck source=/dev/null
    source "$oldconf"
    [[ "$REPO_DBNAME" == pgmon ]] || _up_die "저장소 DB 이름이 pgmon 이 아닙니다 (${REPO_DBNAME}) — 자동으로 올릴 수 없습니다"

    local supw="${PGMONHUB_SUPER_PASS:-}" cur need
    if [[ -z "$supw" && -t 0 ]]; then
        printf "저장소 DB superuser(%s) 패스워드: " "$su"; IFS= read -rs supw; printf "\n"
    fi
    [[ "$(PGPASSWORD="$supw" PGCONNECT_TIMEOUT=5 psql -h "$REPO_HOST" -p "$REPO_PORT" -U "$su" -d pgmon -XAtqc \
          "SELECT rolsuper FROM pg_roles WHERE rolname = current_user" 2>/dev/null)" == t ]] \
        || _up_die "저장소 DB 에 superuser(${su})로 접속할 수 없습니다: ${REPO_HOST}:${REPO_PORT} (다른 계정은 --superuser)"
    cur=$(mig_current "$su" "$supw") && [[ "$cur" =~ ^[0-9]+$ ]] || _up_die "저장소 스키마 버전을 읽지 못했습니다"
    need=$(mig_latest); need=${need:-0}
    (( cur <= need )) || _up_die "저장소 스키마(${cur})가 이 프로그램(${need})보다 새것입니다 — 더 새 버전의 프로그램을 쓰세요"

    local i nick; local -a run=()
    for i in $(seq 1 "${TARGET_COUNT:-0}"); do
        nick=$(_cc_nick "$i")
        # 실행 중이거나 watchdog 대상이던 것만 나중에 다시 시작
        if [[ -f "$from/conf/run/collector_${nick}.want" ]] || ( CC_RUN_DIR="$from/conf/run"; cc_is_running "$nick" ); then run+=("$nick"); fi
    done
    local had_srv=false; [[ -f "$from/conf/run/server.want" ]] && had_srv=true
    local had_cron=false; up_cron_has "$from" && had_cron=true

    echo "버전 올리기"
    $move && echo "  옛 폴더      ${from} (지우지 않음)"
    echo "  프로그램     ${PGMONHUB_HOME}"
    echo "  저장소       ${REPO_HOST}:${REPO_PORT}/pgmon  스키마 버전 ${cur} → ${need}"
    echo "  수집기       ${#run[@]}개 중지 후 다시 시작: ${run[*]:-없음}"
    $had_srv && echo "  웹 서버      중지 후 다시 시작"
    echo "  crontab      $($had_cron && echo "새 폴더로 바꿈" || echo "등록 안 돼 있음 (그대로)")"
    echo "먼저 백업하세요:  pg_dump -h ${REPO_HOST} -p ${REPO_PORT} -U ${su} -Fc pgmon > pgmon_db.dump"
    if ! $yes; then
        local a=""; read -r -p "백업했고 진행합니다 (y/N): " a || true
        [[ "${a,,}" == y ]] || { echo "취소했습니다. 바뀐 것은 없습니다."; exit 1; }
    fi

    # ── 2. 수집 중지 ─────────────────────────────────────────
    (( ${#run[@]} )) && { _up_collectors "$from" stop "${run[@]}" || _up_die "수집기를 멈추지 못했습니다. 설정과 저장소는 바뀌지 않았습니다"; }

    # 1.2.0 까지의 수집기는 중지한 뒤에도 자식(sleep 최대 5초, psql 최대 30초)이 중복 실행 방지 잠금을 쥐고 있을 수 있음
    #   → 풀릴 때까지 기다림. 안 기다리면 다시 시작한 수집기가 "이미 실행 중" 으로 알고 바로 꺼짐
    for nick in "${run[@]}"; do
        flock -w 40 "$from/conf/run/collector_${nick}.lock" true || echo "⚠ ${nick}: 옛 수집기의 잠금이 풀리지 않았습니다" >&2
    done

    $had_srv && ( SRV_PID="$from/conf/run/server.pid" SRV_WANT="$from/conf/run/server.want"; srv_stop )

    # ── 3. 설정 ──────────────────────────────────────────────
    local newconf="${PGMONHUB_HOME}/conf/pgmonhub.conf" added="" f b
    if $move; then
        added=$(mktemp)      # 되돌릴 때 이번에 복사한 것만 지움
        for f in "$from"/conf/* ; do
            b=$(basename "$f")
            [[ "$b" == run || "$b" == *.sample || -e "${PGMONHUB_HOME}/conf/$b" ]] && continue
            [[ "$f" == "$oldconf" ]] && b=pgmonhub.conf
            cp -a "$f" "${PGMONHUB_HOME}/conf/$b" && echo "$b" >> "$added"
        done
    elif [[ "$oldconf" != "$newconf" ]]; then
        mv "$oldconf" "$newconf"
    fi
    chmod 600 "$newconf"

    # ── 4. 저장소 SQL ────────────────────────────────────────
    local out ok=true
    out=$(PGPASSWORD="$supw" psql -h "$REPO_HOST" -p "$REPO_PORT" -U "$su" -d postgres -Xq -v ON_ERROR_STOP=1 \
              -f "${PGMONHUB_HOME}/sql/init.sql" 2>&1) || { ok=false; echo "✘ init.sql 실패"; echo "$out" | grep -v NOTICE | sed 's/^/    /'; }
    $ok && { mig_apply "$su" "$supw" || ok=false; }
    if ! $ok; then
        if $move; then while read -r b; do rm -rf "${PGMONHUB_HOME}/conf/${b:?}"; done < "$added"; rm -f "$added"
        elif [[ "$oldconf" != "$newconf" ]]; then mv "$newconf" "$oldconf"; fi
        (( ${#run[@]} )) && _up_collectors "$from" start "${run[@]}"
        $had_srv && env -u PGMONHUB_HOME bash "$from/pgmonhub_ctl.sh" server-start
        _up_die "저장소 변경에 실패해 설정을 되돌리고 수집기를 다시 시작했습니다. 수집 데이터는 그대로입니다"
    fi
    [[ -n "$added" ]] && rm -f "$added"

    # ── 5. 수집 시작 / crontab ───────────────────────────────
    (( ${#run[@]} )) && _up_collectors "$PGMONHUB_HOME" start "${run[@]}"
    $had_srv && cmd_server_start
    if $had_cron; then
        up_cron_without "$from" "$PGMONHUB_HOME" | { cat; echo; } | sed '/^$/d' | crontab -
        cmd_cron_install
    fi
    local bad=""
    for nick in "${run[@]}"; do cc_is_running "$nick" || bad+=" $nick"; done
    [[ -z "$bad" ]] || _up_die "저장소와 설정은 새 버전으로 바뀌었지만 수집기가 시작되지 않았습니다:${bad} — bash ${PGMONHUB_HOME}/pgmonhub_ctl.sh log <닉네임>"
    echo "✔ 완료 (스키마 버전 $(mig_current "$su" "$supw")). 확인: bash ${PGMONHUB_HOME}/pgmonhub_check.sh"
    $move && echo "  이상 없으면 옛 폴더를 지우세요 (비밀번호가 들어 있음): ${from}"
    return 0
}
