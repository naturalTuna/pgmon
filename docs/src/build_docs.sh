#!/bin/bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub
# docs/pgmonhub_가이드.txt → PDF 재생성
#   필요: python3 + playwright (pip install playwright && playwright install chromium)
#         폰트 Noto Sans CJK KR / Noto Sans Mono CJK KR
set -e
cd "$(dirname "$0")/.."
d=pgmonhub_가이드
t=$(head -5 "$d.txt" | grep -m1 -v '^=*$' | sed 's/^ *//')
python3 src/txt2pdf.py "$d.txt" "$d.pdf" "$t" && echo "pdf → docs/$d.pdf"
