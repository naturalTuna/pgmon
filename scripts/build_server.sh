#!/bin/bash
# SPDX-License-Identifier: MIT
# Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub
# 웹 서버 빌드: bash scripts/build_server.sh <출력 폴더> [amd64 arm64 ...]
#   C 라이브러리를 쓰지 않는 파일 하나 → EL8 / EL9 에서 같은 파일. 같은 소스와 Go 버전이면 결과도 같음
set -euo pipefail
cd "$(dirname "$0")/.."
OUT="${1:?출력 폴더}"; shift; [[ $# -gt 0 ]] || set -- amd64 arm64
VER=$(sed -nE 's/^ *"version": "([^"]+)".*/\1/p' manifest.json)
for a in "$@"; do
    CGO_ENABLED=0 GOOS=linux GOARCH=$a go build -trimpath -buildvcs=false -ldflags "-s -w -X main.version=$VER" -o "$OUT/pgmonhub-server-$a" ./cmd/server
done
