// SPDX-License-Identifier: MIT
// Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub

package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
)

type SetupOptions struct {
	ConfPath, Host, SuperUser, SuperPass, SSLMode, SSLRootCert string
	Port                                                       int
	Admin, AdminPass, Listen                                   string
}

const needSchema = 3 // sql/migrations/002_web_server.sql

// Setup: 저장소 계정 비밀번호, 설정 파일, HTTPS 인증서, 최초 관리자. 여러 번 실행해도 됨 (있는 인증서와 관리자는 그대로)
func Setup(ctx context.Context, o SetupOptions) error {
	c, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	db, err := pgx.Connect(c, dsn("host", o.Host, "port", strconv.Itoa(o.Port), "user", o.SuperUser, "password", o.SuperPass,
		"dbname", "pgmon", "sslmode", o.SSLMode, "sslrootcert", o.SSLRootCert, "connect_timeout", "5"))
	if err != nil {
		return fmt.Errorf("저장소 DB 에 superuser 로 접속할 수 없습니다: %w", err)
	}
	defer db.Close(context.WithoutCancel(ctx))
	var ok bool
	if err := db.QueryRow(ctx, `SELECT to_regclass('pgmon_app.app_user') IS NOT NULL`).Scan(&ok); err != nil {
		return err
	} else if !ok {
		return errors.New("저장소 스키마가 오래됐습니다. 먼저 pgmonhub_ctl.sh upgrade 를 실행하세요")
	}

	var admins int
	if err := db.QueryRow(ctx, `SELECT count(*) FROM pgmon_app.app_user WHERE is_admin AND active`).Scan(&admins); err != nil {
		return err
	}
	if admins == 0 {
		if err := validPassword(o.Admin, o.AdminPass); err != nil {
			return fmt.Errorf("관리자 %w", err)
		}
	}

	dir := filepath.Dir(o.ConfPath)
	certs := filepath.Join(dir, "certs")
	if err := os.MkdirAll(certs, 0o700); err != nil {
		return err
	}
	cert, key := filepath.Join(certs, "web.crt"), filepath.Join(certs, "web.key")
	if _, err := os.Stat(cert); errors.Is(err, os.ErrNotExist) {
		if err := selfSigned(filepath.Join(certs, "ca.crt"), filepath.Join(certs, "ca.key"), cert, key); err != nil {
			return err
		}
		fmt.Println("✔ HTTPS 인증서 (자체 서명):", cert)
	}

	if _, err := os.Stat(o.ConfPath); err == nil {
		fmt.Println("  설정 파일은 이미 있어 그대로 둡니다:", o.ConfPath)
	} else {
		pw := randToken()
		// 비밀번호가 서버 로그에 남지 않게 (log_statement = ddl 이어도)
		var q string
		if err := db.QueryRow(ctx, `SELECT format('ALTER ROLE pgmon_server LOGIN PASSWORD %L', $1::text)`, pw).Scan(&q); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `SET log_statement = 'none'`); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, `SET log_min_duration_statement = -1`); err != nil {
			return err
		}
		if _, err := db.Exec(ctx, q); err != nil {
			return err
		}
		txt := fmt.Sprintf(`# pgmonhub-server 설정 (비밀번호가 있으므로 권한 600 유지)
listen           = %s
# 같은 서버의 nginx 등 프록시 뒤에 둘 때만. 127.0.0.1 만 가능
#listen_http     = 127.0.0.1:8080
# 고객사 인증서로 바꾸려면 파일만 교체하면 됨 (재시작 불필요)
tls_cert         = certs/web.crt
tls_key          = certs/web.key
session_hours    = 12

repo_host        = %s
repo_port        = %d
repo_user        = pgmon_server
repo_password    = %s
# prefer / require / verify-ca / verify-full / disable
repo_sslmode     = %s
repo_sslrootcert = %s
#repo_sslcert    =
#repo_sslkey     =
`, o.Listen, o.Host, o.Port, pw, o.SSLMode, o.SSLRootCert)
		if err := os.WriteFile(o.ConfPath, []byte(txt), 0o600); err != nil {
			return err
		}
		fmt.Println("✔ 설정 파일:", o.ConfPath)
	}

	if admins > 0 {
		fmt.Println("  관리자가 이미 있어 새로 만들지 않습니다")
		return nil
	}
	_, err = db.Exec(ctx, `INSERT INTO pgmon_app.app_user (login, pw_hash, is_admin, must_change) VALUES ($1, $2, true, false)`, o.Admin, hashPassword(o.AdminPass))
	if err == nil {
		fmt.Println("✔ 관리자:", o.Admin)
	}
	return err
}

// ResetAdmin: 관리자 비밀번호를 잊었을 때. 서버 설정 파일을 읽을 수 있는 계정만 실행 가능
func ResetAdmin(ctx context.Context, cfg *Config, login, pw string) error {
	if err := validPassword(login, pw); err != nil {
		return err
	}
	p, err := cfg.poolConfig()
	if err != nil {
		return err
	}
	db, err := pgx.ConnectConfig(ctx, p.ConnConfig)
	if err != nil {
		return err
	}
	defer db.Close(context.WithoutCancel(ctx))
	t, err := db.Exec(ctx, `UPDATE pgmon_app.app_user SET pw_hash = $2, active = true, must_change = false, failed_count = 0, locked_until = NULL
		WHERE lower(login) = lower($1) AND is_admin`, login, hashPassword(pw))
	if err != nil {
		return err
	}
	if t.RowsAffected() == 0 {
		return fmt.Errorf("관리자 계정이 없습니다: %s", login)
	}
	if _, err = db.Exec(ctx, `DELETE FROM pgmon_app.app_session WHERE user_id = (SELECT user_id FROM pgmon_app.app_user WHERE lower(login) = lower($1))`, login); err == nil {
		_, err = db.Exec(ctx, `INSERT INTO pgmon_app.audit_log (login, action, detail) VALUES ($1, 'reset_admin', 'from server console')`, login)
		fmt.Println("✔ 비밀번호를 바꾸고 기존 로그인을 모두 끊었습니다:", login)
	}
	return err
}
