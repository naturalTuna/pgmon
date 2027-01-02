// SPDX-License-Identifier: MIT
// Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub

package server

import (
	"bufio"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Config 는 conf/server.conf (이름 = 값). 비밀번호가 있으므로 권한은 600
type Config struct {
	Listen        string // 웹 (HTTPS)
	ListenHTTP    string // 같은 서버의 프록시 뒤에 둘 때만. 127.0.0.1 만 허용
	TLSCert       string
	TLSKey        string
	RepoHost      string
	RepoPort      int
	RepoUser      string
	RepoPass      string
	SSLMode       string
	SSLRootCert   string
	SSLCert       string
	SSLKey        string
	SessionHours  int
	dir           string
	schemaVersion int
}

func LoadConfig(path string) (*Config, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("설정 파일을 읽을 수 없습니다: %w (처음이면 pgmonhub_ctl.sh server-setup)", err)
	}
	if st.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("%s 를 다른 계정이 읽을 수 있습니다. chmod 600 %s", path, path)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	c := &Config{Listen: ":8443", RepoHost: "127.0.0.1", RepoPort: 5432, RepoUser: "pgmon_server", SSLMode: "prefer", SessionHours: 12, dir: filepath.Dir(path)}
	sc := bufio.NewScanner(f)
	for n := 1; sc.Scan(); n++ {
		l := strings.TrimSpace(sc.Text())
		if l == "" || l[0] == '#' {
			continue
		}
		k, v, ok := strings.Cut(l, "=")
		if !ok {
			return nil, fmt.Errorf("%s %d번째 줄: '이름 = 값' 형식이 아닙니다", path, n)
		}
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		num := func(p *int) error {
			x, err := strconv.Atoi(v)
			if err != nil || x < 1 {
				return fmt.Errorf("%s %d번째 줄: %s 는 1 이상의 숫자여야 합니다", path, n, k)
			}
			*p = x
			return nil
		}
		err = nil
		switch k {
		case "listen":
			c.Listen = v
		case "listen_http":
			c.ListenHTTP = v
		case "tls_cert":
			c.TLSCert = v
		case "tls_key":
			c.TLSKey = v
		case "repo_host":
			c.RepoHost = v
		case "repo_port":
			err = num(&c.RepoPort)
		case "repo_user":
			c.RepoUser = v
		case "repo_password":
			c.RepoPass = v
		case "repo_sslmode":
			c.SSLMode = v
		case "repo_sslrootcert":
			c.SSLRootCert = v
		case "repo_sslcert":
			c.SSLCert = v
		case "repo_sslkey":
			c.SSLKey = v
		case "session_hours":
			err = num(&c.SessionHours)
		default:
			err = fmt.Errorf("%s %d번째 줄: 모르는 설정 %s", path, n, k)
		}
		if err != nil {
			return nil, err
		}
	}
	if c.ListenHTTP != "" {
		h, _, err := net.SplitHostPort(c.ListenHTTP)
		if ip := net.ParseIP(h); err != nil || ip == nil || !ip.IsLoopback() {
			return nil, fmt.Errorf("listen_http 는 같은 서버의 프록시용이라 127.0.0.1:포트 만 쓸 수 있습니다: %s", c.ListenHTTP)
		}
	}
	return c, sc.Err()
}

func (c *Config) path(p string) string {
	if p == "" || filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(c.dir, p)
}

// dsn 은 libpq 키워드 형식. 값의 \ 와 ' 만 이스케이프하면 된다
func dsn(kv ...string) string {
	var b strings.Builder
	for i := 0; i < len(kv); i += 2 {
		if kv[i+1] != "" {
			fmt.Fprintf(&b, "%s='%s' ", kv[i], strings.NewReplacer(`\`, `\\`, `'`, `\'`).Replace(kv[i+1]))
		}
	}
	return b.String()
}

func (c *Config) poolConfig() (*pgxpool.Config, error) {
	p, err := pgxpool.ParseConfig(dsn("host", c.RepoHost, "port", strconv.Itoa(c.RepoPort), "user", c.RepoUser, "password", c.RepoPass,
		"dbname", "pgmon", "sslmode", c.SSLMode, "sslrootcert", c.path(c.SSLRootCert), "sslcert", c.path(c.SSLCert), "sslkey", c.path(c.SSLKey),
		"application_name", "pgmonhub-server", "connect_timeout", "5"))
	if err != nil {
		return nil, fmt.Errorf("저장소 DB 접속 설정 오류: %w", err)
	}
	p.MaxConns = 8
	p.MaxConnIdleTime = 5 * time.Minute
	p.ConnConfig.RuntimeParams["statement_timeout"] = "20s"
	p.ConnConfig.RuntimeParams["search_path"] = "pg_catalog"
	return p, nil
}
