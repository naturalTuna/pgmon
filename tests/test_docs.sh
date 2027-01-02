#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub
# 문서가 프로그램과 맞는지: 버전, pgmonhub_ctl 명령, 임계값, 수집 주기, 알림 설정 (DB 필요 없음)
set -uo pipefail
cd "$(dirname "$0")/.."
bad=0; G="docs/pgmonhub_가이드.txt"; A="docs/ai-guide.md"
need() { grep -qE -- "$2" "$1" || { echo "  ✘ $1 에 없음: $2"; bad=1; }; }
V=$(sed -nE 's/^ *"version": "([^"]+)".*/\1/p' manifest.json)
need "$A" "pgmonhub $V"; need "$G" "v$V"
while read -r c; do need "$A" "pgmonhub_ctl.sh $c"; need "$G" "pgmonhub_ctl.sh ($c|help)|$c"; done < <(sed -nE '/^case "\$\{1:-status\}"/,/^esac/s/^ +([a-z-]+)\).*/\1/p' pgmonhub_ctl.sh)
while read -r m w c; do need "$A" "\`$m\` $w/$c"; need "$G" "^  $m +$w +$c"; done \
  < <(sed -n '/INSERT INTO alert_config/,/;/p' sql/init.sql | sed -nE "s/^ +\('([a-z_]+)', *([0-9]+), *([0-9]+)\).*/\1 \2 \3/p")
while read -r m s; do need "$A" "$m $s"; need "$G" "^  $m +$s"; done \
  < <(sed -n '/INSERT INTO pgmon.collection_config/,/;/p' lib/init.sh | sed -nE "s/^ +\('([a-z]+)', *([0-9]+)\).*/\1 \2/p")
while read -r k; do need "$A" "\`$k\`"; done < <(sed -nE 's/^(NOTIFY_[A-Z_]+)=.*/\1/p' conf/notify.conf.sample)
while read -r f; do need "$G" "$f"; done < <(ls lib | sort)
[ $bad = 0 ] && echo "✔ 문서와 프로그램이 일치"
exit $bad
