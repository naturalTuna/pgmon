-- SPDX-License-Identifier: MIT
-- Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub
-- 1.6.0: DB 접속 실패 알림, 웹에서 세션 종료 요청
INSERT INTO pgmon.alert_config (db_id, metric_name, warn_threshold, crit_threshold)
SELECT NULL, 'db_down_sec', 30, 30
 WHERE NOT EXISTS (SELECT 1 FROM pgmon.alert_config WHERE db_id IS NULL AND metric_name = 'db_down_sec');

-- 웹에서 세션을 끊을 수 있는지. 관리자가 DB 마다 켠다 (기본 꺼짐)
ALTER TABLE pgmon.registered_db ADD COLUMN allow_session_kill boolean NOT NULL DEFAULT false;

-- 웹 서버는 대상 DB 에 접속하지 않으므로 요청만 남기고, 수집기가 같은 세션인지 확인한 뒤 실행한다
CREATE TABLE pgmon.session_action (
    action_id     bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    db_id         integer NOT NULL REFERENCES pgmon.registered_db(db_id) ON DELETE CASCADE,
    requested_at  timestamptz NOT NULL DEFAULT now(),
    requested_by  varchar(64) NOT NULL,
    kind          varchar(16) NOT NULL CHECK (kind IN ('cancel', 'terminate')),
    pid           integer NOT NULL,
    usename       varchar(64),
    query         text,
    query_age_sec numeric,                -- seen_at 때 그 쿼리가 시작된 지 몇 초였는지 (같은 세션인지 확인용)
    seen_at       timestamptz NOT NULL,
    status        varchar(16) NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'running', 'done', 'gone', 'failed', 'expired')),
    result        text NOT NULL DEFAULT '',
    done_at       timestamptz
);
CREATE INDEX ON pgmon.session_action (db_id, requested_at DESC);

REVOKE ALL ON pgmon.session_action FROM PUBLIC, pgmon_writer;
GRANT SELECT, DELETE, UPDATE (status, result, done_at) ON pgmon.session_action TO pgmon_writer;
GRANT SELECT, INSERT ON pgmon.session_action TO pgmon_server;
GRANT UPDATE (allow_session_kill) ON pgmon.registered_db TO pgmon_server;
