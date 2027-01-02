-- SPDX-License-Identifier: MIT
-- Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub
-- 1.4.0: 웹 서버(pgmonhub-server) 용 스키마
--   로그인 정보는 pgmon 스키마가 아니라 pgmon_app 에 둔다.
--   pgmon 스키마는 새 테이블까지 pgmon_reader 가 읽을 수 있어서 (init.sql 의 ALTER DEFAULT PRIVILEGES)
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'pgmon_server') THEN
    -- 로그인 비밀번호는 pgmonhub_ctl.sh server-setup 이 정함
    CREATE ROLE pgmon_server NOLOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE;
  END IF;
END $$;

CREATE SCHEMA pgmon_app;
REVOKE ALL ON SCHEMA pgmon_app FROM PUBLIC;

CREATE TABLE pgmon_app.cluster (
    cluster_id  integer GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name        varchar(64) NOT NULL UNIQUE,
    grp         varchar(64) NOT NULL DEFAULT '',
    created_at  timestamptz NOT NULL DEFAULT now()
);
-- DB 노드 하나는 클러스터 하나에만
CREATE TABLE pgmon_app.cluster_member (
    db_id       integer PRIMARY KEY REFERENCES pgmon.registered_db(db_id) ON DELETE CASCADE,
    cluster_id  integer NOT NULL REFERENCES pgmon_app.cluster(cluster_id) ON DELETE CASCADE
);
CREATE INDEX ON pgmon_app.cluster_member (cluster_id);

CREATE TABLE pgmon_app.app_user (
    user_id       integer GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    login         varchar(64) NOT NULL,
    pw_hash       text NOT NULL,
    is_admin      boolean NOT NULL DEFAULT false,
    active        boolean NOT NULL DEFAULT true,
    must_change   boolean NOT NULL DEFAULT true,
    failed_count  integer NOT NULL DEFAULT 0,
    locked_until  timestamptz,
    last_login_at timestamptz,
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX app_user_login_key ON pgmon_app.app_user (lower(login));

CREATE TABLE pgmon_app.user_cluster_role (
    user_id     integer NOT NULL REFERENCES pgmon_app.app_user(user_id) ON DELETE CASCADE,
    cluster_id  integer NOT NULL REFERENCES pgmon_app.cluster(cluster_id) ON DELETE CASCADE,
    role        varchar(16) NOT NULL CHECK (role IN ('operator', 'viewer')),
    PRIMARY KEY (user_id, cluster_id)
);
-- 쿠키 값은 저장하지 않고 sha256 만
CREATE TABLE pgmon_app.app_session (
    token_hash  bytea PRIMARY KEY,
    user_id     integer NOT NULL REFERENCES pgmon_app.app_user(user_id) ON DELETE CASCADE,
    csrf        text NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    expires_at  timestamptz NOT NULL
);
CREATE INDEX ON pgmon_app.app_session (user_id);

CREATE TABLE pgmon_app.audit_log (
    audit_id    bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    at          timestamptz NOT NULL DEFAULT now(),
    login       varchar(64) NOT NULL,
    ip          varchar(64) NOT NULL DEFAULT '',
    action      varchar(64) NOT NULL,
    detail      text NOT NULL DEFAULT ''
);
CREATE INDEX ON pgmon_app.audit_log (at DESC);

GRANT USAGE ON SCHEMA pgmon, pgmon_app TO pgmon_server;
GRANT SELECT ON ALL TABLES IN SCHEMA pgmon TO pgmon_server;
GRANT UPDATE (interval_sec, enabled, updated_at) ON pgmon.collection_config TO pgmon_server;
GRANT INSERT, UPDATE, DELETE ON pgmon.alert_config TO pgmon_server;
GRANT USAGE ON ALL SEQUENCES IN SCHEMA pgmon TO pgmon_server;
GRANT UPDATE (resolved_at) ON pgmon.alert_history TO pgmon_server;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA pgmon_app TO pgmon_server;
-- 감사 기록은 추가만
REVOKE UPDATE, DELETE ON pgmon_app.audit_log FROM pgmon_server;
