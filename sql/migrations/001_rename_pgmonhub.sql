-- SPDX-License-Identifier: MIT
-- Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub
-- 1.3.0: 프로그램 이름이 pgmon 에서 pgmonhub 로 바뀜
--   DB(pgmon) / 스키마(pgmon) / 역할(pgmon_*) 이름은 그대로. 데이터도 건드리지 않음
COMMENT ON DATABASE pgmon IS 'pgmonhub repository (formerly pgmon)';
COMMENT ON SCHEMA pgmon IS 'pgmonhub repository schema (formerly pgmon)';
