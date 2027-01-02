// SPDX-License-Identifier: MIT
// Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub

package server

import (
	"bytes"
	"context"
	"crypto/subtle"
	"crypto/tls"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type Server struct {
	cfg     *Config
	db      *pgxpool.Pool
	log     *slog.Logger
	tpl     *template.Template
	cert    *certStore
	version string
}

// level 은 주소마다 필요한 권한. 모든 주소는 routes() 표에 있고 검사는 handle() 한 곳에서만 한다
type level int

const (
	public level = iota
	loggedIn
	clusterView    // 배정된 클러스터 (조회 이상)
	clusterOperate // 배정된 클러스터의 운영자
	adminOnly
)

type route struct {
	method, path string
	level        level
	h            func(*Server, *req) error
}

// req 는 권한 검사를 통과한 요청
type req struct {
	w       http.ResponseWriter
	r       *http.Request
	ctx     context.Context
	user    *User
	cluster *Cluster
	node    *Node // 주소에 {db} 가 있을 때. 반드시 cluster 에 속함
	operate bool  // 이 클러스터에서 변경 가능
}

type httpError struct {
	code int
	msg  string
}

func (e *httpError) Error() string { return e.msg }

func fail(code int, msg string) error { return &httpError{code, msg} }

var errNotFound = fail(404, "페이지가 없거나 볼 권한이 없습니다.")

func clientIP(r *http.Request) string {
	h, _, _ := net.SplitHostPort(r.RemoteAddr)
	// 프록시(listen_http)는 같은 서버만 가능하므로 그때만 X-Forwarded-For 의 마지막 값을 믿음
	if r.TLS == nil {
		if f := strings.Split(r.Header.Get("X-Forwarded-For"), ","); net.ParseIP(strings.TrimSpace(f[len(f)-1])) != nil {
			return strings.TrimSpace(f[len(f)-1])
		}
	}
	return h
}

func (s *Server) handle(rt route) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := &req{w: w, r: r, ctx: r.Context()}
		err := s.authorize(q, rt)
		if err == nil {
			err = rt.h(s, q)
		}
		if err != nil {
			s.renderError(q, err)
		}
	}
}

func (s *Server) authorize(q *req, rt route) (err error) {
	if q.user, err = s.currentUser(q.r); err != nil {
		return err
	}
	if rt.level == public {
		return nil
	}
	if q.user == nil {
		return fail(401, "로그인이 필요합니다.")
	}
	if rt.method == "POST" {
		q.r.Body = http.MaxBytesReader(q.w, q.r.Body, 64<<10)
		if subtle.ConstantTimeCompare([]byte(q.r.PostFormValue("csrf")), []byte(q.user.CSRF)) != 1 {
			return fail(403, "화면이 오래됐습니다. 새로 고친 뒤 다시 시도하세요.")
		}
	}
	// 받은 임시 비밀번호는 바꾸기 전에는 다른 화면을 못 씀
	if q.user.MustChange && rt.path != "/password" && rt.path != "/logout" {
		return fail(303, "/password")
	}
	switch rt.level {
	case loggedIn:
		return nil
	case adminOnly:
		if !q.user.Admin {
			return errNotFound
		}
		return nil
	}
	cid, err := strconv.Atoi(q.r.PathValue("cid"))
	if err != nil {
		return errNotFound
	}
	if q.cluster, q.operate, err = s.cluster(q.ctx, q.user, cid); err != nil {
		return err
	}
	if v := q.r.PathValue("db"); v != "" {
		id, _ := strconv.Atoi(v)
		for _, n := range q.cluster.Nodes {
			if n.ID == id {
				q.node = n
			}
		}
		if q.node == nil {
			return errNotFound
		}
	}
	if rt.level == clusterOperate && !q.operate {
		return fail(403, "이 클러스터의 운영자만 바꿀 수 있습니다.")
	}
	return nil
}

func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()
	for _, rt := range routes() {
		mux.HandleFunc(rt.method+" "+rt.path, s.handle(rt))
	}
	mux.Handle("GET /static/", staticHandler())
	mux.HandleFunc("/", s.handle(route{"", "", public, func(*Server, *req) error { return errNotFound }}))
	csrf := http.NewCrossOriginProtection() // 다른 사이트에서 보낸 변경 요청을 막음 (csrf 값 검사와 별개로 한 번 더)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'")
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Strict-Transport-Security", "max-age=31536000")
		if !strings.HasPrefix(r.URL.Path, "/static/") {
			h.Set("Cache-Control", "no-store")
		}
		defer func() {
			if p := recover(); p != nil {
				s.log.Error("panic", "path", r.URL.Path, "err", p)
				http.Error(w, "내부 오류", 500)
			}
		}()
		csrf.Handler(mux).ServeHTTP(w, r)
	})
}

func (s *Server) renderError(q *req, err error) {
	var he *httpError
	if !errors.As(err, &he) {
		if q.r.Context().Err() != nil { // 다 그리기 전에 다른 화면으로 옮긴 것. 오류가 아님
			return
		}
		s.log.Error("request failed", "path", q.r.URL.Path, "err", err)
		he = &httpError{500, "저장소 DB 를 조회하지 못했습니다. 잠시 뒤 다시 시도하고, 계속되면 서버 로그를 확인하세요."}
	}
	live := q.r.Header.Get("X-Live") != ""
	switch {
	case he.code == 303 && !live:
		http.Redirect(q.w, q.r, he.msg, 303)
	case he.code == 401 && !live && q.r.Method == "GET":
		http.Redirect(q.w, q.r, "/login", 303)
	default:
		if he.code == 303 {
			he = &httpError{401, "로그인이 필요합니다."}
		}
		s.render(q, he.code, "error", "오류", map[string]any{"Msg": he.msg, "Code": he.code})
	}
}

func (s *Server) render(q *req, code int, page, title string, data map[string]any) error {
	if data == nil {
		data = map[string]any{}
	}
	data["User"], data["Cluster"], data["Node"], data["Operate"] = q.user, q.cluster, q.node, q.operate
	data["Page"], data["Title"], data["Path"], data["Query"] = page, title, q.r.URL.Path, q.r.URL.Query()
	_, off := time.Now().Zone()
	data["TZ"], data["Keep"] = off, ""
	if k := keepRange(q.r.URL.Query()); len(k) > 0 {
		data["Keep"] = template.URL("?" + k.Encode())
	}
	if q.user != nil && q.user.Admin && s.cert != nil {
		data["CertNotice"] = s.cert.notice()
	}
	var body, out bytes.Buffer
	if err := s.tpl.ExecuteTemplate(&body, page, data); err != nil {
		return err
	}
	data["Body"] = template.HTML(body.String())
	if err := s.tpl.ExecuteTemplate(&out, "layout", data); err != nil {
		return err
	}
	q.w.Header().Set("Content-Type", "text/html; charset=utf-8")
	q.w.WriteHeader(code)
	_, err := out.WriteTo(q.w)
	if err != nil {
		s.log.Debug("write", "err", err)
	}
	return nil
}

func (q *req) redirect(path string) error {
	http.Redirect(q.w, q.r, path, 303)
	return nil
}

func newServer(ctx context.Context, cfg *Config, version string) (*Server, error) {
	s := &Server{cfg: cfg, version: version, log: slog.New(slog.NewTextHandler(os.Stderr, nil)), tpl: parseTemplates()}
	p, err := cfg.poolConfig()
	if err != nil {
		return nil, err
	}
	if s.db, err = pgxpool.NewWithConfig(ctx, p); err != nil {
		return nil, err
	}
	var v int
	if err := s.db.QueryRow(ctx, `SELECT coalesce(max(version), 0) FROM pgmon.schema_version`).Scan(&v); err != nil {
		s.db.Close()
		return nil, fmt.Errorf("저장소 DB 접속 실패: %w", err)
	}
	if v < needSchema {
		s.db.Close()
		return nil, fmt.Errorf("저장소 스키마 버전 %d < 필요 %d. pgmonhub_ctl.sh upgrade 를 실행하세요", v, needSchema)
	}
	return s, nil
}

func Serve(ctx context.Context, cfg *Config, version string) error {
	s, err := newServer(ctx, cfg, version)
	if err != nil {
		return err
	}
	defer s.db.Close()
	if s.cert, err = newCertStore(cfg.path(cfg.TLSCert), cfg.path(cfg.TLSKey), s.log); err != nil {
		return err
	}
	mk := func(addr string) *http.Server {
		return &http.Server{Addr: addr, Handler: s.handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 60 * time.Second,
			IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 32 << 10, ErrorLog: slog.NewLogLogger(s.log.Handler(), slog.LevelDebug)}
	}
	web := mk(cfg.Listen)
	web.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: s.cert.get}
	all := []*http.Server{web}
	errc := make(chan error, 2)
	go func() { errc <- web.ListenAndServeTLS("", "") }()
	if cfg.ListenHTTP != "" {
		px := mk(cfg.ListenHTTP)
		all = append(all, px)
		go func() { errc <- px.ListenAndServe() }()
	}
	s.log.Info("pgmonhub-server started", "version", version, "listen", cfg.Listen, "listen_http", cfg.ListenHTTP)
	select {
	case err = <-errc:
		err = fmt.Errorf("웹 서버를 열 수 없습니다: %w", err)
	case <-ctx.Done():
		err = nil
	}
	sd, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, h := range all {
		h.Shutdown(sd)
	}
	s.log.Info("pgmonhub-server stopped")
	return err
}
