// SPDX-License-Identifier: MIT
// Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub

// pgmonhub-server: 웹 화면과 로그인. 실행은 pgmonhub_ctl.sh server-* 명령으로 한다.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/naturalTuna/pgmonhub/internal/server"
)

var version = "dev" // 빌드할 때 manifest.json 의 version 을 넣음

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "✘", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("사용법: pgmonhub-server serve|setup|reset-admin|version [옵션]")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	fs := flag.NewFlagSet(args[0], flag.ContinueOnError)
	conf := fs.String("conf", "conf/server.conf", "설정 파일")
	switch args[0] {
	case "version":
		fmt.Println("pgmonhub-server", version)
		return nil
	case "serve":
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		cfg, err := server.LoadConfig(*conf)
		if err != nil {
			return err
		}
		return server.Serve(ctx, cfg, version)
	case "setup":
		o := server.SetupOptions{SuperPass: os.Getenv("PGMONHUB_SUPER_PASS"), AdminPass: os.Getenv("PGMONHUB_ADMIN_PASS")}
		fs.StringVar(&o.Host, "repo-host", "127.0.0.1", "저장소 DB 호스트")
		fs.IntVar(&o.Port, "repo-port", 5432, "저장소 DB 포트")
		fs.StringVar(&o.SuperUser, "superuser", "postgres", "저장소 DB superuser")
		fs.StringVar(&o.SSLMode, "sslmode", "prefer", "저장소 DB 접속 sslmode")
		fs.StringVar(&o.SSLRootCert, "sslrootcert", "", "저장소 DB 인증서를 확인할 CA")
		fs.StringVar(&o.Admin, "admin", "admin", "최초 관리자 로그인 이름")
		fs.StringVar(&o.Listen, "listen", ":8443", "웹 주소")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		var err error
		if o.ConfPath, err = filepath.Abs(*conf); err != nil {
			return err
		}
		return server.Setup(ctx, o)
	case "reset-admin":
		login := fs.String("admin", "admin", "관리자 로그인 이름")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		cfg, err := server.LoadConfig(*conf)
		if err != nil {
			return err
		}
		return server.ResetAdmin(ctx, cfg, *login, os.Getenv("PGMONHUB_ADMIN_PASS"))
	}
	return fmt.Errorf("알 수 없는 명령: %s", args[0])
}
