#!/usr/bin/env bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub
# 옛 이름으로 실행하는 경우를 위한 연결 (1.3.0 에서 pgmonhub 로 이름 변경)
exec bash "$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/pgmonhub_check.sh" "$@"
