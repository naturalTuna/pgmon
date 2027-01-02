// SPDX-License-Identifier: MIT
// Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub

package server

// 저장소 PG 가 필요한 테스트. tests/test_server.sh 가 저장소를 만들고 PGMONHUB_TEST_CONF / PGMONHUB_TEST_SUPER 를 넘긴다

import (
	"context"
	"crypto/tls"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
)

const pw = "Correct-horse-9"

type env struct {
	t   *testing.T
	s   *Server
	srv *httptest.Server
	su  *pgx.Conn
}

func setup(t *testing.T) *env {
	conf := os.Getenv("PGMONHUB_TEST_CONF")
	if conf == "" {
		t.Skip("PGMONHUB_TEST_CONF 없음 (tests/test_server.sh 로 실행)")
	}
	ctx := context.Background()
	cfg, err := LoadConfig(conf)
	if err != nil {
		t.Fatal(err)
	}
	s, err := newServer(ctx, cfg, "test")
	if err != nil {
		t.Fatal(err)
	}
	s.log = slog.New(slog.NewTextHandler(io.Discard, nil))
	e := &env{t: t, s: s, srv: httptest.NewTLSServer(s.handler())}
	if e.su, err = pgx.Connect(ctx, os.Getenv("PGMONHUB_TEST_SUPER")); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { e.srv.Close(); s.db.Close(); e.su.Close(ctx) })
	h := hashPassword(pw)
	e.sql(`TRUNCATE pgmon_app.app_user, pgmon_app.cluster, pgmon_app.app_session, pgmon_app.user_cluster_role, pgmon_app.cluster_member, pgmon_app.audit_log RESTART IDENTITY`)
	e.sql(`TRUNCATE pgmon.registered_db RESTART IDENTITY CASCADE`)
	e.sql(`INSERT INTO pgmon.alert_config (metric_name, warn_threshold, crit_threshold) VALUES ('cpu_usage_pct', 70, 90)`) // CASCADE 로 같이 비워짐
	e.sql(`INSERT INTO pgmon.registered_db (nickname, host, dbname, username) VALUES ('a1','h1','d','u'), ('a2','h2','d','u'), ('b1','h3','d','u')`)
	e.sql(`INSERT INTO pgmon.collection_config (db_id, metric_name, interval_sec) SELECT d, m, 60 FROM generate_series(1,3) d, unnest(ARRAY['dashboard','session','statement','vacuum','object','lock','replication']) m`)
	e.sql(`INSERT INTO pgmon_app.cluster (name, grp) VALUES ('클러스터A', '운영'), ('비밀클러스터B', '개발')`)
	e.sql(`INSERT INTO pgmon_app.cluster_member VALUES (1,1), (2,1), (3,2)`)
	for _, u := range []string{"root", "oper", "view", "none"} {
		e.sql(`INSERT INTO pgmon_app.app_user (login, pw_hash, is_admin, must_change) VALUES ($1::text, $2, $1::text = 'root', false)`, u, h)
	}
	// oper 는 A 의 운영자이면서 B 는 조회, view 는 A 조회
	e.sql(`INSERT INTO pgmon_app.user_cluster_role VALUES (2,1,'operator'), (2,2,'viewer'), (3,1,'viewer')`)
	e.sql(`INSERT INTO pgmon.alert_history (db_id, metric_name, severity, message) VALUES (1,'lock_count','WARN','알림A'), (3,'lock_count','CRIT','비밀알림B')`)
	return e
}

func (e *env) sql(q string, a ...any) {
	e.t.Helper()
	if _, err := e.su.Exec(context.Background(), q, a...); err != nil {
		e.t.Fatalf("%s: %v", q, err)
	}
}
func (e *env) one(q string, a ...any) (v string) {
	e.t.Helper()
	if err := e.su.QueryRow(context.Background(), q, a...).Scan(&v); err != nil {
		e.t.Fatalf("%s: %v", q, err)
	}
	return
}

type browser struct {
	e    *env
	c    *http.Client
	csrf string
}

func (e *env) open() *browser {
	jar, _ := cookiejar.New(nil)
	c := e.srv.Client()
	return &browser{e: e, c: &http.Client{Transport: c.Transport, Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (b *browser) do(method, path string, f url.Values) (int, string, http.Header) {
	b.e.t.Helper()
	var body io.Reader
	if f != nil {
		if !f.Has("csrf") {
			f.Set("csrf", b.csrf)
		}
		body = strings.NewReader(f.Encode())
	}
	r, _ := http.NewRequest(method, b.e.srv.URL+path, body)
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	res, err := b.c.Do(r)
	if err != nil {
		b.e.t.Fatal(err)
	}
	defer res.Body.Close()
	x, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(x), res.Header
}

var csrfRe = regexp.MustCompile(`name="csrf" value="([^"]+)"`)

func (e *env) login(u, p string) *browser {
	e.t.Helper()
	b := e.open()
	if c, _, h := b.do("POST", "/login", url.Values{"login": {u}, "password": {p}}); c != 303 {
		e.t.Fatalf("로그인 %s: %d %v", u, c, h)
	}
	_, body, _ := b.do("GET", "/password", nil)
	m := csrfRe.FindStringSubmatch(body)
	if m == nil {
		e.t.Fatal("csrf 값 없음")
	}
	b.csrf = m[1]
	return b
}

func fill(path, cid, db string) string {
	return strings.NewReplacer("{cid}", cid, "{db}", db, "{qid}", "1", "{key}", "tables", "{$}", "").Replace(path)
}

// 모든 주소 x 모든 역할. routes() 에 주소를 추가하면 자동으로 같이 검사됨
func TestEveryRouteIsGuarded(t *testing.T) {
	e := setup(t)
	anon, view, oper, none, root := e.open(), e.login("view", pw), e.login("oper", pw), e.login("none", pw), e.login("root", pw)
	form := func(m string) url.Values {
		if m == "POST" {
			return url.Values{}
		}
		return nil
	}
	n := 0
	for _, rt := range routes() {
		if rt.level == public {
			continue
		}
		n++
		name := rt.method + " " + rt.path
		a, b := fill(rt.path, "1", "1"), fill(rt.path, "2", "3")
		if c, _, h := anon.do(rt.method, a, form(rt.method)); c != 401 && !(c == 303 && h.Get("Location") == "/login") {
			t.Errorf("%s: 로그인 없이 %d", name, c)
		}
		switch rt.level {
		case adminOnly:
			for _, u := range []*browser{view, oper, none} {
				if c, _, _ := u.do(rt.method, a, form(rt.method)); c != 404 {
					t.Errorf("%s: 관리자가 아닌데 %d", name, c)
				}
			}
			if c, _, _ := root.do(rt.method, a, form(rt.method)); c == 404 || c == 403 || c == 500 {
				t.Errorf("%s: 관리자인데 %d", name, c)
			}
		case clusterView, clusterOperate:
			for who, u := range map[string]*browser{"none": none, "view": view} {
				if c, body, _ := u.do(rt.method, b, form(rt.method)); c != 404 || strings.Contains(body, "비밀") {
					t.Errorf("%s: %s 가 권한 없는 클러스터에서 %d", name, who, c)
				}
			}
			// 내 클러스터 주소에 남의 DB 번호
			if strings.Contains(rt.path, "{db}") {
				for _, u := range []*browser{view, oper, root} {
					if c, _, _ := u.do(rt.method, fill(rt.path, "1", "3"), form(rt.method)); c != 404 {
						t.Errorf("%s: 다른 클러스터의 DB 번호로 %d", name, c)
					}
				}
			}
			if rt.level == clusterOperate {
				if c, _, _ := view.do(rt.method, a, form(rt.method)); c != 403 {
					t.Errorf("%s: 조회 역할이 변경 %d", name, c)
				}
				if c, _, _ := oper.do(rt.method, b, form(rt.method)); c != 403 {
					t.Errorf("%s: 조회만 있는 클러스터에서 변경 %d", name, c)
				}
			} else if c, body, _ := view.do(rt.method, a, nil); c != 200 && !strings.Contains(rt.path, "{qid}") {
				t.Errorf("%s: 조회 역할인데 %d %s", name, c, body)
			}
		}
	}
	if n < 15 {
		t.Fatalf("검사한 주소가 %d개뿐", n)
	}
	for _, v := range views { // 표 화면 전부 실제로 열리는지, CSV 도
		for _, q := range []string{"?range=24h", "?range=1h&csv=1"} {
			if c, body, _ := view.do("GET", "/c/1/db/1/view/"+v.Key+q, nil); c != 200 {
				t.Errorf("view %s%s: %d %s", v.Key, q, c, body)
			}
		}
	}
	for _, x := range []string{"/c/0", "/c/-1", "/c/99", "/c/abc", "/c/1/db/x/sessions", "/c/1/db/1/view/nope", "/c/1/db/1/statements/x", "/c/1%2F../c/2", "/nope"} {
		if c, _, _ := view.do("GET", x, nil); c != 404 && c != 301 && c != 307 {
			t.Errorf("%s: %d", x, c)
		}
	}
}

func TestOverviewShowsOnlyMine(t *testing.T) {
	e := setup(t)
	_, body, _ := e.login("view", pw).do("GET", "/", nil)
	body = csrfRe.ReplaceAllString(body, "") // 무작위 값에 우연히 "b1" 이 들어가면 실패했음
	if !strings.Contains(body, "클러스터A") || strings.Contains(body, "비밀") || strings.Contains(body, "b1") {
		t.Error("권한 없는 클러스터나 그 알림이 보임")
	}
	if !strings.Contains(body, "<b>1</b>클러스터") {
		t.Error("개수에 권한 없는 클러스터가 들어감")
	}
	if _, body, _ = e.login("none", pw).do("GET", "/", nil); strings.Contains(body, "클러스터A") {
		t.Error("배정이 없는 유저에게 클러스터가 보임")
	}
	// 권한을 빼면 로그인한 상태에서도 바로 안 보여야 함
	v := e.login("view", pw)
	e.sql(`DELETE FROM pgmon_app.user_cluster_role WHERE user_id = 3`)
	if c, _, _ := v.do("GET", "/c/1", nil); c != 404 {
		t.Error("권한을 뺀 뒤에도 보임", c)
	}
}

func TestLoginLockoutAndSessions(t *testing.T) {
	e := setup(t)
	b := e.open()
	bad := func(u, p string) string {
		c, body, _ := b.do("POST", "/login", url.Values{"login": {u}, "password": {p}})
		if c != 401 {
			t.Fatalf("%s/%s: %d", u, p, c)
		}
		return regexp.MustCompile(`class="err"[^>]*>([^<]+)`).FindStringSubmatch(body)[1]
	}
	unknown := bad("nobody", "whatever-123")
	for range maxFailed {
		if bad("view", "wrong-pass-1") != unknown {
			t.Error("없는 계정과 틀린 비밀번호의 문구가 다름")
		}
	}
	if bad("view", pw) != unknown {
		t.Error("잠긴 계정의 문구가 다름")
	}
	if e.one(`SELECT count(*)::text FROM pgmon_app.audit_log WHERE detail LIKE '%whatever%' OR login = 'nobody'`) != "0" {
		t.Error("잘못 입력한 값이 감사 기록에 남음")
	}
	e.sql(`UPDATE pgmon_app.app_user SET locked_until = now() - interval '1 second' WHERE login = 'view'`)
	v := e.login("VIEW", pw)
	// 쿠키 속성과 저장 방식
	_, _, h := e.open().do("POST", "/login", url.Values{"login": {"oper"}, "password": {pw}})
	ck := h.Get("Set-Cookie")
	for _, want := range []string{"__Host-pgmonhub=", "HttpOnly", "Secure", "SameSite=Strict", "Path=/"} {
		if !strings.Contains(ck, want) {
			t.Errorf("쿠키에 %s 없음: %s", want, ck)
		}
	}
	if e.one(`SELECT count(*)::text FROM pgmon_app.app_session WHERE encode(token_hash, 'escape') = $1`, strings.Split(strings.TrimPrefix(ck, "__Host-pgmonhub="), ";")[0]) != "0" {
		t.Error("쿠키 값이 그대로 저장됨")
	}
	// 만료, 사용 중지, 로그아웃
	v2 := e.login("view", pw)
	if c, _, _ := v2.do("POST", "/logout", url.Values{}); c != 303 {
		t.Error("로그아웃", c)
	}
	if c, _, _ := v2.do("GET", "/", nil); c != 303 {
		t.Error("로그아웃 뒤에도 열림")
	}
	if c, _, _ := v.do("GET", "/", nil); c != 200 {
		t.Error("다른 로그인까지 끊김")
	}
	e.sql(`UPDATE pgmon_app.app_user SET active = false WHERE login = 'view'`)
	if c, _, _ := v.do("GET", "/", nil); c != 303 {
		t.Error("사용 중지된 유저가 계속 봄")
	}
	o := e.login("oper", pw)
	e.sql(`UPDATE pgmon_app.app_session SET expires_at = now() - interval '1 second'`)
	if c, _, _ := o.do("GET", "/", nil); c != 303 {
		t.Error("만료된 로그인이 열림")
	}
}

func TestCSRFAndHeaders(t *testing.T) {
	e := setup(t)
	r := e.login("root", pw)
	for _, tok := range []string{"", "x"} {
		if c, _, _ := r.do("POST", "/admin/clusters", url.Values{"csrf": {tok}, "do": {"create"}, "name": {"공격"}}); c != 403 {
			t.Error("csrf 없이 변경", c)
		}
	}
	q, _ := http.NewRequest("POST", e.srv.URL+"/admin/clusters", strings.NewReader(url.Values{"csrf": {r.csrf}, "do": {"create"}, "name": {"공격"}}.Encode()))
	q.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	q.Header.Set("Sec-Fetch-Site", "cross-site")
	if res, err := r.c.Do(q); err != nil || res.StatusCode != 403 {
		t.Error("다른 사이트의 요청이 통과", err)
	}
	if e.one(`SELECT count(*)::text FROM pgmon_app.cluster WHERE name = '공격'`) != "0" {
		t.Error("클러스터가 만들어짐")
	}
	_, _, h := r.do("GET", "/", nil)
	if !strings.Contains(h.Get("Content-Security-Policy"), "default-src 'none'") || h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" {
		t.Error("보안 헤더", h)
	}
	// 대상 DB 에서 온 값이 HTML 로 해석되지 않음
	e.sql(`INSERT INTO pgmon.snap_session (db_id, pid, usename, state, query) VALUES (1, 9, '<img src=x onerror=alert(1)>', 'active', '</td><script>alert(2)</script>')`)
	_, body, _ := r.do("GET", "/c/1/db/1/sessions", nil)
	if strings.Contains(body, "<img src=x") || strings.Contains(body, "<script>alert") || !strings.Contains(body, "&lt;script&gt;alert(2)") {
		t.Error("쿼리 글자가 이스케이프되지 않음")
	}
}

func TestPasswordRules(t *testing.T) {
	e := setup(t)
	r := e.login("root", pw)
	post := func(b *browser, path string, kv ...string) int {
		f := url.Values{}
		for i := 0; i < len(kv); i += 2 {
			f.Set(kv[i], kv[i+1])
		}
		c, _, _ := b.do("POST", path, f)
		return c
	}
	for _, p := range []string{"short", "newuser-123456"} {
		if c := post(r, "/admin/users", "do", "create", "login", "newuser", "password", p); c != 400 {
			t.Errorf("약한 비밀번호 %s: %d", p, c)
		}
	}
	if c := post(r, "/admin/users", "do", "create", "login", "newuser", "password", "Temp-pass-001"); c != 303 {
		t.Fatal("유저 만들기", c)
	}
	if c := post(r, "/admin/users", "do", "create", "login", "NEWUSER", "password", "Temp-pass-001"); c != 409 {
		t.Error("대소문자만 다른 같은 이름", c)
	}
	e.sql(`INSERT INTO pgmon_app.user_cluster_role SELECT user_id, 1, 'viewer' FROM pgmon_app.app_user WHERE login = 'newuser'`)
	n, other := e.login("newuser", "Temp-pass-001"), e.login("newuser", "Temp-pass-001")
	if c, _, h := n.do("GET", "/c/1", nil); c != 303 || h.Get("Location") != "/password" {
		t.Error("임시 비밀번호로 화면이 열림", c)
	}
	if c := post(n, "/password", "current", "Temp-pass-001", "new", "Temp-pass-001", "again", "Temp-pass-001"); c != 400 {
		t.Error("같은 비밀번호로 변경", c)
	}
	if c := post(n, "/password", "current", "틀림", "new", "My-own-pass-77", "again", "My-own-pass-77"); c != 400 {
		t.Error("지금 비밀번호가 틀려도 변경", c)
	}
	if c := post(n, "/password", "current", "Temp-pass-001", "new", "My-own-pass-77", "again", "My-own-pass-77"); c != 303 {
		t.Error("비밀번호 변경", c)
	}
	if c, _, _ := n.do("GET", "/c/1", nil); c != 200 {
		t.Error("변경 뒤에도 안 열림", c)
	}
	if c, _, h := other.do("GET", "/", nil); c != 303 || h.Get("Location") != "/login" {
		t.Error("비밀번호를 바꿔도 다른 로그인이 살아 있음", c)
	}
	// 마지막 관리자 보호
	for _, kv := range [][]string{{"do", "admin", "on", ""}, {"do", "active", "on", ""}, {"do", "delete"}} {
		if c := post(r, "/admin/users", append(kv, "id", "1")...); c != 409 {
			t.Errorf("마지막 관리자 %v: %d", kv, c)
		}
	}
	if c, _, _ := r.do("GET", "/admin/users", nil); c != 200 {
		t.Error("실패했는데 관리자가 바뀜", c)
	}
	if e.one(`SELECT count(*)::text FROM pgmon_app.app_user WHERE pw_hash NOT LIKE '$argon2id$%'`) != "0" {
		t.Error("해시가 아닌 비밀번호")
	}
}

func TestOperatorActions(t *testing.T) {
	e := setup(t)
	o := e.login("oper", pw)
	f := func(kv ...string) url.Values {
		v := url.Values{}
		for i := 0; i < len(kv); i += 2 {
			v.Set(kv[i], kv[i+1])
		}
		return v
	}
	o.do("POST", "/c/1/db/1/alerts/resolve", f("id", "2")) // 남의 알림 번호
	if e.one(`SELECT (resolved_at IS NULL)::text FROM pgmon.alert_history WHERE alert_hist_id = 2`) != "true" {
		t.Error("다른 클러스터의 알림을 해소함")
	}
	o.do("POST", "/c/1/db/1/alerts/resolve", f("id", "1"))
	if e.one(`SELECT (resolved_at IS NOT NULL)::text FROM pgmon.alert_history WHERE alert_hist_id = 1`) != "true" {
		t.Error("내 알림이 해소되지 않음")
	}
	for _, x := range [][2]string{{"90", "70"}, {"-1", "5"}, {"NaN", "5"}, {"1", "Inf"}, {"a", "b"}} {
		if c, _, _ := o.do("POST", "/c/1/db/1/alerts/threshold", f("metric", "cpu_usage_pct", "warn", x[0], "crit", x[1])); c != 400 {
			t.Errorf("임계값 %v: %d", x, c)
		}
	}
	for range 2 {
		o.do("POST", "/c/1/db/1/alerts/threshold", f("metric", "cpu_usage_pct", "warn", "11", "crit", "22", "enabled", "1"))
	}
	if g := e.one(`SELECT string_agg(coalesce(db_id::text,'공통')||':'||warn_threshold||'/'||crit_threshold, ' ' ORDER BY db_id NULLS FIRST) FROM pgmon.alert_config WHERE metric_name = 'cpu_usage_pct'`); g != "공통:70/90 1:11/22" {
		t.Error("임계값 저장:", g)
	}
	o.do("POST", "/c/1/db/1/alerts/threshold", f("metric", "cpu_usage_pct", "reset", "1"))
	if e.one(`SELECT count(*)::text FROM pgmon.alert_config WHERE metric_name = 'cpu_usage_pct'`) != "1" {
		t.Error("공통값으로 되돌리기")
	}
	if c, _, _ := o.do("POST", "/c/1/db/1/settings", f("metric", "session", "sec", "1", "enabled", "1")); c != 400 {
		t.Error("너무 짧은 주기", c)
	}
	o.do("POST", "/c/1/db/1/settings", f("metric", "session", "sec", "30"))
	if g := e.one(`SELECT interval_sec||'/'||enabled FROM pgmon.collection_config WHERE db_id = 1 AND metric_name = 'session'`); g != "30/false" {
		t.Error("주기 저장:", g)
	}
	if e.one(`SELECT count(*)::text FROM pgmon_app.audit_log WHERE login = 'oper' AND action IN ('alert_resolve','threshold','threshold_reset','collect_interval')`) != "5" {
		t.Error("감사 기록 수")
	}
}

// 누적값 → 증가량, 통계 초기화, 목록에서 빠졌다 들어온 경우
func TestStatementDelta(t *testing.T) {
	e := setup(t)
	ins := `INSERT INTO pgmon.snap_statement (db_id, collected_at, queryid, usename, dbname, calls, total_exec_ms, max_exec_ms, rows, shared_blks_hit, shared_blks_read, query) VALUES (1, now() - $1::interval, $2, 'u', 'd', $3, $4, 9, $3, $3, 0, 'q')`
	const big = int64(-8123456789012345678) // 자바스크립트 숫자로는 끝자리가 바뀌는 값
	for _, x := range []struct {
		ago string
		c   int64
		ms  float64
	}{{"50 min", 1000, 5000}, {"40 min", 1100, 5200}, {"30 min", 30, 60}, {"10 min", 50, 100}} {
		e.sql(ins, x.ago, big, x.c, x.ms)
	}
	e.sql(ins, "20 min", int64(7), int64(99999), 99999.0) // 한 번만 보임 → 증가량을 알 수 없으므로 빼야 함
	q := &req{ctx: context.Background()}
	rows, err := e.s.stmtRows(q, 1, lastRange("1h"), "total", 10, "")
	if err != nil {
		t.Fatal(err)
	}
	// 100 + (초기화 뒤) 30 + 20 = 150회, 200 + 60 + 40 = 300ms
	if len(rows) != 1 || rows[0].Calls != 150 || rows[0].Total != 300 || rows[0].Mean != 2 || rows[0].QID != "-8123456789012345678" {
		t.Errorf("증가량: %+v", rows)
	}
	for _, o := range stmtSorts {
		if _, err := e.s.stmtRows(q, 1, lastRange("1h"), o[0], 10, ""); err != nil {
			t.Errorf("정렬 %s: %v", o[0], err)
		}
	}
	if c, body, _ := e.login("view", pw).do("GET", "/c/1/db/1/statements/-8123456789012345678", nil); c != 200 || !strings.Contains(body, "150") {
		t.Error("쿼리 상세", c)
	}
}

func TestNodeState(t *testing.T) {
	now := time.Now()
	at := func(d time.Duration) *time.Time { x := now.Add(-d); return &x }
	for _, c := range []struct {
		n    Node
		want string
	}{
		{Node{}, "none"},
		{Node{At: at(10 * time.Second), Interval: 30, Version: "PostgreSQL 18"}, "ok"},
		{Node{At: at(5 * time.Minute), Interval: 30, Version: "PostgreSQL 18"}, "stale"},
		{Node{At: at(5 * time.Minute), Interval: 300, Version: "PostgreSQL 18"}, "ok"},
		{Node{At: at(10 * time.Second), Interval: 30, Role: "primary"}, "crit"}, // 대상 DB 접속 실패
		{Node{At: at(10 * time.Second), Interval: 30, Version: "x", Warn: 1}, "warn"},
	} {
		n := c.n
		if n.judge(now); n.State != c.want {
			t.Errorf("%+v: %s ≠ %s", c.n, n.State, c.want)
		}
	}
	mk := func(roles ...string) *Cluster {
		c := &Cluster{}
		for _, r := range roles {
			c.Nodes = append(c.Nodes, &Node{Name: r, Role: r, State: "ok", Version: "x"})
		}
		c.judge()
		return c
	}
	if s := mk("standby", "primary"); s.State != "ok" || !s.Nodes[0].Primary() {
		t.Error("정상 이중화", s.State)
	}
	if mk("standby", "standby").State != "crit" || mk("primary", "primary").State != "crit" || mk("standby").State != "ok" {
		t.Error("primary 없음 / 2개 판단")
	}
}

// pgmon_reader 가 로그인 정보를 못 읽고, 웹 서버 계정도 필요한 것만 바꿀 수 있음
func TestDatabasePrivileges(t *testing.T) {
	e := setup(t)
	for _, q := range []struct{ name, sql, want string }{
		{"reader → pgmon_app", `SELECT has_schema_privilege('pgmon_reader', 'pgmon_app', 'USAGE')::text`, "false"},
		{"writer → pgmon_app", `SELECT has_schema_privilege('pgmon_writer', 'pgmon_app', 'USAGE')::text`, "false"},
		{"reader 가 읽는 pgmon_app 테이블", `SELECT count(*)::text FROM pg_class c WHERE relnamespace = 'pgmon_app'::regnamespace AND relkind = 'r' AND has_table_privilege('pgmon_reader', oid, 'SELECT')`, "0"},
		{"server 가 지울 수 있는 수집 데이터", `SELECT count(*)::text FROM pg_class WHERE relnamespace = 'pgmon'::regnamespace AND relname LIKE 'snap_%' AND relkind IN ('r', 'p') AND has_table_privilege('pgmon_server', oid, 'DELETE,UPDATE,TRUNCATE')`, "0"},
		{"server 가 감사 기록 변경", `SELECT has_table_privilege('pgmon_server', 'pgmon_app.audit_log', 'UPDATE,DELETE,TRUNCATE')::text`, "false"},
		{"server 는 superuser 아님", `SELECT rolsuper::text FROM pg_roles WHERE rolname = 'pgmon_server'`, "false"},
	} {
		if g := e.one(q.sql); g != q.want {
			t.Errorf("%s: %s", q.name, g)
		}
	}
}

func TestCertReload(t *testing.T) {
	d := t.TempDir()
	p := func(n string) string { return filepath.Join(d, n) }
	gen := func(x string) {
		if err := selfSigned(p(x+"ca"), p(x+"cak"), p(x+"c"), p(x+"k")); err != nil {
			t.Fatal(err)
		}
	}
	gen("1")
	gen("2")
	cp := func(a, b string) {
		x, _ := os.ReadFile(p(a))
		os.WriteFile(p(b), x, 0o600)
	}
	cp("1c", "web.crt")
	cp("1k", "web.key")
	s, err := newCertStore(p("web.crt"), p("web.key"), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	serial := func() string {
		s.checked = time.Time{}
		c, _ := s.get(&tls.ClientHelloInfo{})
		return c.Leaf.SerialNumber.String()
	}
	first := serial()
	cp("2c", "web.crt") // 개인키 짝이 안 맞음
	if serial() != first || s.notice() == "" {
		t.Error("잘못된 인증서를 받아들였거나 경고가 없음")
	}
	cp("2k", "web.key")
	if serial() == first || s.notice() != "" {
		t.Error("새 인증서가 적용되지 않음:", s.notice())
	}
	os.WriteFile(p("web.crt"), []byte("깨진 파일"), 0o600)
	if serial() == first {
		t.Error("예전 인증서로 돌아감")
	}
	if st, _ := os.Stat(p("1cak")); st.Mode().Perm() != 0o600 {
		t.Error("CA 개인키 권한", st.Mode())
	}
}

func TestConfig(t *testing.T) {
	f := filepath.Join(t.TempDir(), "s.conf")
	w := func(txt string, mode os.FileMode) error {
		os.Remove(f)
		os.WriteFile(f, []byte(txt), mode)
		os.Chmod(f, mode)
		_, err := LoadConfig(f)
		return err
	}
	if w("repo_password = a=b'c\\d\n", 0o600) != nil {
		t.Error("정상 설정 거부")
	}
	for txt, mode := range map[string]os.FileMode{"repo_port = 5432": 0o644, "listen_http = 0.0.0.0:80": 0o600, "listen_http = :8080": 0o600, "repo_port = x": 0o600, "typo = 1": 0o600, "그냥 글자": 0o600} {
		if w(txt, mode) == nil {
			t.Errorf("%q (%o) 를 받아들임", txt, mode)
		}
	}
	c := Config{RepoHost: "h", RepoPort: 1, RepoUser: "u", RepoPass: `a'b\c d`, SSLMode: "disable"}
	p, err := c.poolConfig()
	if err != nil || p.ConnConfig.Password != c.RepoPass {
		t.Error("비밀번호 이스케이프", err)
	}
	if csvCell("=cmd|' /C calc'!A0") != "'=cmd|' /C calc'!A0" || csvCell(-5.5) != "-5.5" {
		t.Error("CSV 수식 막기")
	}
}
