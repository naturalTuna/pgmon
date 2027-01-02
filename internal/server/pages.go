// SPDX-License-Identifier: MIT
// Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub

package server

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

func routes() []route {
	const c, d = "/c/{cid}", "/c/{cid}/db/{db}"
	return []route{
		{"GET", "/login", public, (*Server).loginPage},
		{"POST", "/login", public, (*Server).loginPost},
		{"POST", "/logout", loggedIn, (*Server).logout},
		{"GET", "/password", loggedIn, (*Server).passwordPage},
		{"POST", "/password", loggedIn, (*Server).passwordPost},
		{"GET", "/{$}", loggedIn, (*Server).overview},

		{"GET", c, clusterView, (*Server).clusterPage},
		{"GET", c + "/series", clusterView, (*Server).seriesJSON},
		{"GET", c + "/load", clusterView, (*Server).loadJSON},
		{"GET", d + "/load", clusterView, (*Server).loadPage},
		{"GET", d + "/sessions", clusterView, (*Server).sessions},
		{"POST", d + "/sessions/kill", clusterOperate, (*Server).sessionKill},
		{"GET", d + "/statements", clusterView, (*Server).statements},
		{"GET", d + "/statements/{qid}", clusterView, (*Server).statement},
		{"GET", d + "/view/{key}", clusterView, (*Server).viewPage},
		{"GET", d + "/alerts", clusterView, (*Server).alerts},
		{"POST", d + "/alerts/resolve", clusterOperate, (*Server).alertResolve},
		{"POST", d + "/alerts/threshold", clusterOperate, (*Server).threshold},
		{"GET", d + "/settings", clusterView, (*Server).settings},
		{"POST", d + "/settings", clusterOperate, (*Server).settingsPost},

		{"GET", "/admin/clusters", adminOnly, (*Server).adminClusters},
		{"POST", "/admin/clusters", adminOnly, (*Server).adminClustersPost},
		{"GET", "/admin/users", adminOnly, (*Server).adminUsers},
		{"POST", "/admin/users", adminOnly, (*Server).adminUsersPost},
		{"GET", "/admin/audit", adminOnly, (*Server).adminAudit},
	}
}

type m = map[string]any

// ── 로그인 ──────────────────────────────────────────────────

func (s *Server) loginPage(q *req) error {
	if q.user != nil {
		return q.redirect("/")
	}
	return s.render(q, 200, "login", "로그인", nil)
}

func (s *Server) loginPost(q *req) error {
	q.r.Body = maxBody(q)
	login := strings.TrimSpace(q.r.PostFormValue("login"))
	pw := q.r.PostFormValue("password")
	if login == "" || pw == "" || len(pw) > 256 || len(login) > 64 || strings.ContainsRune(login, 0) {
		return s.render(q, 401, "login", "로그인", m{"Err": errLogin.Error(), "Login": ""})
	}
	token, err := s.login(q.ctx, login, pw, clientIP(q.r))
	if err == errLogin {
		return s.render(q, 401, "login", "로그인", m{"Err": err.Error(), "Login": login})
	} else if err != nil {
		return err
	}
	s.setCookie(q.w, token)
	return q.redirect("/")
}

func (s *Server) logout(q *req) error {
	if _, err := s.db.Exec(q.ctx, `DELETE FROM pgmon_app.app_session WHERE token_hash = $1`, q.user.tokenHash); err != nil {
		return err
	}
	s.setCookie(q.w, "")
	return q.redirect("/login")
}

func (s *Server) passwordPage(q *req) error {
	return s.render(q, 200, "password", "비밀번호 변경", nil)
}

func (s *Server) passwordPost(q *req) error {
	bad := func(e string) error { return s.render(q, 400, "password", "비밀번호 변경", m{"Err": e}) }
	cur, pw := q.r.PostFormValue("current"), q.r.PostFormValue("new")
	var hash string
	if err := s.db.QueryRow(q.ctx, `SELECT pw_hash FROM pgmon_app.app_user WHERE user_id = $1`, q.user.ID).Scan(&hash); err != nil {
		return err
	}
	if len(cur) > 256 || !checkPassword(hash, cur) {
		return bad("지금 비밀번호가 맞지 않습니다.")
	}
	if pw != q.r.PostFormValue("again") {
		return bad("새 비밀번호 두 칸이 서로 다릅니다.")
	}
	if pw == cur {
		return bad("지금과 다른 비밀번호를 쓰세요.")
	}
	if err := validPassword(q.user.Login, pw); err != nil {
		return bad(err.Error() + ".")
	}
	// 다른 곳의 로그인은 모두 끊음
	err := pgx.BeginFunc(q.ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(q.ctx, `UPDATE pgmon_app.app_user SET pw_hash = $2, must_change = false WHERE user_id = $1`, q.user.ID, hashPassword(pw)); err != nil {
			return err
		}
		_, err := tx.Exec(q.ctx, `DELETE FROM pgmon_app.app_session WHERE user_id = $1 AND token_hash <> $2`, q.user.ID, q.user.tokenHash)
		return err
	})
	if err != nil {
		return err
	}
	s.audit(q.ctx, q.user.Login, clientIP(q.r), "password_change", "")
	return q.redirect("/")
}

// ── 대시보드 ────────────────────────────────────────────────

func (s *Server) overview(q *req) error {
	cs, err := s.clusters(q.ctx, q.user, 0)
	if err != nil {
		return err
	}
	ids := []int32{}
	count := map[string]int{}
	groups := map[string]bool{}
	byNode := map[int]*Cluster{}
	for _, c := range cs {
		count[c.State]++
		if c.Group != "" {
			groups[c.Group] = true
		}
		for _, n := range c.Nodes {
			ids, byNode[n.ID] = append(ids, int32(n.ID)), c
		}
	}
	// 카드의 작은 그래프: 최근 1시간 활성 세션 (클러스터 합계, 2분 간격)
	now := time.Now().Unix() / 120
	rows, err := s.db.Query(q.ctx, `SELECT db_id, floor(extract(epoch FROM collected_at) / 120)::bigint, avg(active_sessions)::float8
		FROM pgmon.snap_server_info WHERE db_id = ANY($1) AND collected_at > now() - interval '1 hour' GROUP BY 1, 2`, ids)
	if err != nil {
		return err
	}
	var id int
	var t int64
	var v *float64
	_, err = pgx.ForEachRow(rows, []any{&id, &t, &v}, func() error {
		c := byNode[id]
		if c.Spark == nil {
			c.Spark = make([]float64, 31)
		}
		if i := 30 - (now - t); i >= 0 && i <= 30 && v != nil {
			c.Spark[i] += *v
		}
		return nil
	})
	if err != nil {
		return err
	}
	type al struct {
		Cluster   *Cluster
		NodeID    int
		Node      string
		At        time.Time
		Sev, Text string
	}
	var alerts []al
	rows, err = s.db.Query(q.ctx, `SELECT h.db_id, r.nickname, h.fired_at, h.severity, h.message FROM pgmon.alert_history h JOIN pgmon.registered_db r USING (db_id)
		WHERE h.db_id = ANY($1) AND h.resolved_at IS NULL ORDER BY h.severity, h.fired_at DESC LIMIT 50`, ids)
	if err != nil {
		return err
	}
	var a al
	if _, err = pgx.ForEachRow(rows, []any{&a.NodeID, &a.Node, &a.At, &a.Sev, &a.Text}, func() error {
		a.Cluster = byNode[a.NodeID]
		alerts = append(alerts, a)
		return nil
	}); err != nil {
		return err
	}
	unassigned := 0
	if q.user.Admin {
		if err := s.db.QueryRow(q.ctx, `SELECT count(*) FROM pgmon.registered_db r WHERE active AND NOT EXISTS (SELECT 1 FROM pgmon_app.cluster_member m WHERE m.db_id = r.db_id)`).Scan(&unassigned); err != nil {
			return err
		}
	}
	gs := make([]string, 0, len(groups))
	for g := range groups {
		gs = append(gs, g)
	}
	sort.Strings(gs)
	total := len(cs)
	grp, st, text := q.r.URL.Query().Get("grp"), q.r.URL.Query().Get("state"), strings.ToLower(strings.TrimSpace(q.r.URL.Query().Get("q")))
	shown := cs[:0]
	for _, c := range cs {
		hit := text == "" || strings.Contains(strings.ToLower(c.Name), text)
		for _, n := range c.Nodes {
			hit = hit || strings.Contains(strings.ToLower(n.Name+" "+n.Host), text)
		}
		if hit && (grp == "" || c.Group == grp) && (st == "" || c.State == st || st == "stale" && c.State == "none") {
			shown = append(shown, c)
		}
	}
	sort.SliceStable(shown, func(i, j int) bool {
		if rank[shown[i].State] != rank[shown[j].State] {
			return rank[shown[i].State] < rank[shown[j].State]
		}
		return shown[i].Name < shown[j].Name
	})
	count["stale"] += count["none"]
	return s.render(q, 200, "overview", "전체 현황", m{"Clusters": shown, "Total": total, "Count": count, "Groups": gs, "Grp": grp, "St": st, "Q": q.r.URL.Query().Get("q"),
		"Alerts": alerts, "Unassigned": unassigned, "Now": time.Now()})
}

// Self 는 수집기가 세션을 읽는 쿼리 자신
func (x session) Self() bool { return strings.Contains(x.Query, "replace(application_name") }

type session struct {
	Snap                   int64
	PID                    int
	User, App, Addr, State string
	Wait, Query            string
	Dur                    float64
	BlockedBy              string
	Blocks                 int
	Root                   int // 맨 처음 막은 세션이면 밀려 있는 세션 수
}

// loadSessions 는 마지막 수집분. ok=false 면 수집이 꺼졌거나 멈춘 것
func (s *Server) loadSessions(q *req, db int, when *time.Time) (out []session, at *time.Time, ok bool, err error) {
	var iv int
	err = s.db.QueryRow(q.ctx, `SELECT (SELECT max(collected_at) FROM pgmon.snap_session WHERE db_id = $1),
		coalesce((SELECT CASE WHEN enabled THEN interval_sec ELSE 0 END FROM pgmon.collection_config WHERE db_id = $1 AND metric_name = 'session'), 60)`, db).Scan(&at, &iv)
	if err != nil || at == nil {
		return nil, nil, false, err
	}
	if when != nil {
		at = when
	} else if time.Since(*at) > time.Duration(max(3*iv+15, 60))*time.Second {
		return nil, at, false, nil
	}
	rows, err := s.db.Query(q.ctx, `SELECT snap_id, pid, coalesce(usename, ''), coalesce(appname, ''), coalesce(client_addr, ''), coalesce(state, ''),
		concat_ws(' / ', nullif(wait_event_type, ''), nullif(wait_event, '')), coalesce(query, ''), coalesce(duration_sec, 0)::float8
		FROM pgmon.snap_session WHERE db_id = $1 AND collected_at = $2`, db, *at)
	if err != nil {
		return nil, at, false, err
	}
	var x session
	if _, err = pgx.ForEachRow(rows, []any{&x.Snap, &x.PID, &x.User, &x.App, &x.Addr, &x.State, &x.Wait, &x.Query, &x.Dur}, func() error { out = append(out, x); return nil }); err != nil {
		return nil, at, false, err
	}
	// 잠금은 따로 수집되므로 세션 수집 시각과 가까운 것만 붙임
	rows, err = s.db.Query(q.ctx, `SELECT DISTINCT blocking_pid, blocked_pid FROM pgmon.snap_lock WHERE db_id = $1
		AND collected_at = (SELECT collected_at FROM pgmon.snap_lock WHERE db_id = $1 AND collected_at BETWEEN $2::timestamptz - interval '20 seconds' AND $2::timestamptz + interval '20 seconds'
			ORDER BY abs(extract(epoch FROM collected_at - $2::timestamptz)) LIMIT 1)`, db, *at)
	if err != nil {
		return nil, at, false, err
	}
	var b, w int
	var edges [][2]int
	_, err = pgx.ForEachRow(rows, []any{&b, &w}, func() error {
		edges = append(edges, [2]int{b, w})
		for i := range out {
			if out[i].PID == w {
				out[i].BlockedBy = strings.TrimPrefix(out[i].BlockedBy+", "+strconv.Itoa(b), ", ")
			}
			if out[i].PID == b {
				out[i].Blocks++
			}
		}
		return nil
	})
	markRoots(out, edges)
	return out, at, true, err
}

var clusterCharts = [][3]string{{"cpu", "CPU 사용률", "%"}, {"mem", "메모리 사용률", "%"}, {"active", "활성 세션", ""}, {"total", "전체 세션", ""}, {"lock", "잠금 대기 세션 (최대)", ""},
	{"lag", "복제 지연 (최대)", "초"}, {"wal", "WAL 디렉터리 크기", "B"}, {"dr", "디스크 읽기", "KB/s"}, {"dw", "디스크 쓰기", "KB/s"}}

func (s *Server) clusterPage(q *req) error {
	r := q.rng("1h")
	// 자동 갱신은 지금 상태(live)와 statement(top)를 따로 가져감. 긴 기간의 집계를 10초마다 하지 않게
	part := q.r.Header.Get("X-Live")
	var err error
	type slow struct {
		Node *Node
		Kill bool
		session
	}
	var long []slow
	type stmt struct {
		Node *Node
		stmtRow
	}
	var top []stmt
	for _, n := range q.cluster.Nodes {
		var ss []session
		kill, err := s.canKill(q, n.ID)
		if err != nil {
			return err
		}
		if part != "top" {
			if ss, _, _, err = s.loadSessions(q, n.ID, nil); err != nil {
				return err
			}
		}
		for _, x := range ss {
			if x.State != "idle" && x.State != "" && (x.Dur >= 1 || x.BlockedBy != "") {
				long = append(long, slow{n, kill, x})
			}
		}
		if part == "live" {
			continue
		}
		rows, err := s.stmtRows(q, n.ID, r, "total", 5, "")
		if err != nil {
			return err
		}
		for _, x := range rows {
			top = append(top, stmt{n, x})
		}
	}
	sort.SliceStable(long, func(i, j int) bool { return long[i].Dur > long[j].Dur })
	sort.SliceStable(top, func(i, j int) bool { return top[i].Total > top[j].Total })
	p, err := s.picker(q.ctx, q, r)
	if err != nil {
		return err
	}
	return s.render(q, 200, "cluster", q.cluster.Name, m{"Range": p, "Charts": clusterCharts, "Long": long[:min(5, len(long))], "Top": top[:min(5, len(top))]})
}

// 수집 주기의 3배까지는 수집 간격 때문에 빈 칸, 더 길면 수집이 멈춘 구간으로 본다
func gapSeconds(c *Cluster) int {
	g := 90
	for _, n := range c.Nodes {
		g = max(g, 3*n.Interval+5)
	}
	return g
}

func (s *Server) seriesJSON(q *req) error {
	r := q.rng("1h")
	ts, nodes, err := s.series(q.ctx, q.cluster, r)
	if err != nil {
		return err
	}
	var old []*seriesNode
	past, cmp := r.past(q.r.URL.Query().Get("cmp"))
	if cmp {
		if _, old, err = s.series(q.ctx, q.cluster, past); err != nil {
			return err
		}
	}
	type ev struct {
		T    int64  `json:"t"`
		Sev  string `json:"sev"`
		Text string `json:"text"`
	}
	evs := []ev{}
	ids := []int32{}
	for _, n := range q.cluster.Nodes {
		ids = append(ids, int32(n.ID))
	}
	rows, err := s.db.Query(q.ctx, `SELECT extract(epoch FROM h.fired_at)::bigint, h.severity, r.nickname || ': ' || h.message FROM pgmon.alert_history h JOIN pgmon.registered_db r USING (db_id)
		WHERE h.db_id = ANY($1) AND h.fired_at >= $2 AND h.fired_at < $3 ORDER BY h.fired_at DESC LIMIT 100`, ids, r.From, r.To)
	if err != nil {
		return err
	}
	var e ev
	if _, err = pgx.ForEachRow(rows, []any{&e.T, &e.Sev, &e.Text}, func() error { evs = append(evs, e); return nil }); err != nil {
		return err
	}
	for _, n := range append(nodes[:len(nodes):len(nodes)], old...) { // 소수 둘째 자리까지면 충분
		for _, v := range n.V {
			for _, p := range v {
				if p != nil {
					*p = math.Round(*p*100) / 100
				}
			}
		}
	}
	q.w.Header().Set("Content-Type", "application/json")
	return json.NewEncoder(q.w).Encode(m{"gap": max(gapSeconds(q.cluster), 2*r.bucket(240)), "t": ts, "nodes": nodes, "past": old, "events": evs})
}

// ── 세션 / statement ────────────────────────────────────────

var sessionFilters = [][2]string{{"", "전체"}, {"active", "활성"}, {"idle", "Idle"}, {"idle_tx", "Idle in transaction"}, {"long", "5분 초과"}, {"blocked", "잠금 대기"}}
var sessionSorts = [][2]string{{"dur", "실행 시간"}, {"pid", "PID"}, {"user", "유저"}, {"state", "상태"}}

func pick(opts [][2]string, v string) string {
	for _, o := range opts {
		if o[0] == v {
			return v
		}
	}
	return opts[0][0]
}

func (s *Server) sessions(q *req) error {
	mo, err := s.moment(q)
	if err != nil {
		return err
	}
	var when *time.Time
	if mo != nil {
		when = &mo.At
	}
	all, at, ok, err := s.loadSessions(q, q.node.ID, when)
	if err != nil {
		return err
	}
	kill, err := s.canKill(q, q.node.ID)
	if err != nil {
		return err
	}
	acts, err := s.recentActions(q)
	if err != nil {
		return err
	}
	f, so := pick(sessionFilters, q.r.URL.Query().Get("filter")), pick(sessionSorts, q.r.URL.Query().Get("sort"))
	match := func(x session, f string) bool {
		switch f {
		case "active", "idle":
			return x.State == f
		case "idle_tx":
			return strings.HasPrefix(x.State, "idle in transaction")
		case "long":
			return x.State == "active" && x.Dur > 300
		case "blocked":
			return x.BlockedBy != "" || strings.HasPrefix(x.Wait, "Lock")
		}
		return true
	}
	cnt := map[string]int{}
	rows := []session{}
	for _, x := range all {
		for _, o := range sessionFilters {
			if match(x, o[0]) {
				cnt[o[0]]++
			}
		}
		if match(x, f) {
			rows = append(rows, x)
		}
	}
	sort.SliceStable(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		switch so {
		case "pid":
			return a.PID < b.PID
		case "user":
			return a.User < b.User
		case "state":
			return a.State < b.State
		}
		return a.Dur > b.Dur
	})
	return s.render(q, 200, "sessions", "세션", m{"Moment": mo, "Kill": kill && mo == nil, "Acts": acts, "Rows": rows[:min(len(rows), 500)], "All": len(rows), "At": at, "OK": ok, "Cnt": cnt, "Filters": sessionFilters, "Filter": f, "Sorts": sessionSorts, "Sort": so})
}

type stmtRow struct {
	QID, User, DB, Query        string
	Calls                       int64
	Total, Mean, Max, Rows, Hit float64
	Share                       float64
	Was, Ratio                  float64 // 비교한 기간의 평균, 몇 배가 됐는지
	WasCalls                    int64
	New, Few                    bool // 비교한 기간에 없음 / 호출이 적어 비교가 부정확
}

var stmtSorts = [][2]string{{"total", "총 시간"}, {"mean", "평균"}, {"calls", "호출 수"}, {"rows", "행 수"}, {"hit", "캐시 적중 낮은 순"}}
var slowerSort = [2]string{"slower", "많이 느려진 순"}

// 저장된 값은 누적값이므로 직전 수집과의 차이를 더한다. 값이 줄었으면 통계가 초기화된 것 → 그 값 자체가 증가분
const stmtDelta = `WITH x AS (
	SELECT queryid, usename, dbname, query, collected_at, max_exec_ms, calls, total_exec_ms, rows, shared_blks_hit AS hit, shared_blks_read AS rd,
	       lag(calls) OVER w AS pc, lag(total_exec_ms) OVER w AS pt, lag(rows) OVER w AS pr, lag(shared_blks_hit) OVER w AS ph, lag(shared_blks_read) OVER w AS pd
	  FROM pgmon.snap_statement WHERE db_id = $1 AND collected_at >= $2 AND collected_at < $4 AND ($3 = '' OR queryid::text = $3)
	WINDOW w AS (PARTITION BY queryid, usename, dbname ORDER BY collected_at)
), d AS (
	SELECT queryid, usename, dbname, query, collected_at, max_exec_ms,
	       CASE WHEN calls < pc THEN calls ELSE calls - pc END AS calls, CASE WHEN calls < pc THEN total_exec_ms ELSE total_exec_ms - pt END AS ms,
	       CASE WHEN calls < pc THEN rows ELSE rows - pr END AS rows, CASE WHEN calls < pc THEN hit ELSE hit - ph END AS hit, CASE WHEN calls < pc THEN rd ELSE rd - pd END AS rd
	  FROM x WHERE pc IS NOT NULL
) `

// 값이 누적이라 증가량은 처음과 끝만 있어도 맞다. 긴 기간은 수집분을 1000개 안팎만 골라 읽음 (30일이면 43분에 하나)
const stmtSampleOver = 48 * time.Hour
const stmtSample = ` AND collected_at = ANY(ARRAY(SELECT p.at FROM generate_series(0, 1000) i, LATERAL (SELECT collected_at AS at FROM pgmon.snap_statement
	WHERE db_id = $1 AND collected_at >= $2 + ($4 - $2) / 1000 * i AND collected_at < least($4, $2 + ($4 - $2) / 1000 * (i + 1)) ORDER BY collected_at LIMIT 1) p
	UNION SELECT max(collected_at) FROM pgmon.snap_statement WHERE db_id = $1 AND collected_at >= $2 AND collected_at < $4))`

func (s *Server) stmtRows(q *req, db int, r ranged, order string, limit int, qid string) ([]stmtRow, error) {
	// 정렬은 숫자 자리(ORDER BY 식)에 컬럼 번호를 쓸 수 없으므로 바깥에서 이름으로
	ord := map[string]string{"total": "ms DESC", "mean": "ms / calls DESC", "calls": "calls DESC", "rows": "rows DESC", "hit": "hit / nullif(hit + rd, 0) NULLS LAST"}[order]
	base := stmtDelta
	if qid == "" && r.D > stmtSampleOver {
		base = strings.Replace(base, "AND ($3 = ''", stmtSample+" AND ($3 = ''", 1)
	}
	rows, err := s.db.Query(q.ctx, base+`, g AS (
		SELECT queryid, (array_agg(usename ORDER BY collected_at DESC))[1] AS usename, (array_agg(dbname ORDER BY collected_at DESC))[1] AS dbname,
		       (array_agg(query ORDER BY collected_at DESC))[1] AS query, sum(calls)::float8 AS calls, sum(ms)::float8 AS ms, max(max_exec_ms)::float8 AS mx,
		       sum(rows)::float8 AS rows, sum(hit)::float8 AS hit, sum(rd)::float8 AS rd
		  FROM d GROUP BY queryid HAVING sum(calls) > 0)
		SELECT queryid::text, coalesce(usename, ''), coalesce(dbname, ''), coalesce(query, ''), calls::bigint, ms, ms / calls, coalesce(mx, 0), coalesce(rows, 0),
		       coalesce(100 * hit / nullif(hit + rd, 0), 100), coalesce(100 * ms / nullif(sum(ms) OVER (), 0), 0)
		  FROM g ORDER BY `+ord+` LIMIT $5`, db, r.From, qid, r.To, limit)
	if err != nil {
		return nil, err
	}
	var out []stmtRow
	var x stmtRow
	_, err = pgx.ForEachRow(rows, []any{&x.QID, &x.User, &x.DB, &x.Query, &x.Calls, &x.Total, &x.Mean, &x.Max, &x.Rows, &x.Hit, &x.Share}, func() error { out = append(out, x); return nil })
	return out, err
}

func (s *Server) statements(q *req) error {
	r, sorts := q.rng("1h"), stmtSorts
	past, cmp := r.past(q.r.URL.Query().Get("cmp"))
	if cmp {
		sorts = append(sorts[:len(sorts):len(sorts)], slowerSort)
	}
	so, limit := pick(sorts, q.r.URL.Query().Get("sort")), 50
	order := so
	if cmp && so == slowerSort[0] {
		order, limit = "total", 100000
	}
	rows, err := s.stmtRows(q, q.node.ID, r, order, limit, "")
	if err != nil {
		return err
	}
	var note string
	if cmp {
		if rows, note, err = s.compareStmts(q, rows, past, so == slowerSort[0], 50); err != nil {
			return err
		}
	}
	p, err := s.picker(q.ctx, q, r)
	if err != nil {
		return err
	}
	return s.render(q, 200, "statements", "statement", m{"Rows": rows, "Range": p, "Sorts": sorts, "Sort": so, "Cmp": cmp, "CmpNote": note})
}

func (s *Server) statement(q *req) error {
	qid := q.r.PathValue("qid")
	if _, err := strconv.ParseInt(qid, 10, 64); err != nil {
		return errNotFound
	}
	r := q.rng("6h")
	rows, err := s.stmtRows(q, q.node.ID, r, "total", 1, qid)
	if err != nil {
		return err
	}
	var text string
	if err := s.db.QueryRow(q.ctx, `SELECT coalesce((SELECT query FROM pgmon.snap_statement WHERE db_id = $1 AND queryid = $2::bigint ORDER BY collected_at DESC LIMIT 1), '')`, q.node.ID, qid).Scan(&text); err != nil {
		return err
	}
	if text == "" {
		return errNotFound
	}
	b := int64(r.bucket(120))
	res, err := s.db.Query(q.ctx, stmtDelta+`SELECT (floor(extract(epoch FROM collected_at) / $5) * $5)::bigint, (sum(ms) / nullif(sum(calls), 0))::float8, sum(calls)::float8 FROM d GROUP BY 1 ORDER BY 1`,
		q.node.ID, r.From, qid, r.To, b)
	if err != nil {
		return err
	}
	ch := newChart(r.From, r.To, b, "평균 시간", "호출 수")
	var t int64
	var ms, calls *float64
	if _, err := pgx.ForEachRow(res, []any{&t, &ms, &calls}, func() error { ch.put(t, ms, calls); return nil }); err != nil {
		return err
	}
	p, err := s.picker(q.ctx, q, r)
	if err != nil {
		return err
	}
	d := m{"QID": qid, "Text": text, "Range": p, "Mean": ch.only(0), "Calls": ch.only(1)}
	if len(rows) > 0 {
		d["Row"] = rows[0]
	}
	return s.render(q, 200, "statement", "쿼리 상세", d)
}

// chart 는 화면에 넣어 보내는 그래프 데이터
type chart struct {
	T    []int64       `json:"t"`
	S    []chartSeries `json:"s"`
	Gap  int64         `json:"gap"` // 이보다 짧게 빈 곳은 선을 잇는다 (수집 간격 때문에 빈 칸)
	step int64
}
type chartSeries struct {
	Name string     `json:"name"`
	V    []*float64 `json:"v"`
}

func newChart(from, to time.Time, step int64, names ...string) *chart {
	c := &chart{step: step, Gap: max(3*step, 200)}
	for t := from.Unix() / step * step; t < to.Unix(); t += step {
		c.T = append(c.T, t)
	}
	for _, n := range names {
		c.S = append(c.S, chartSeries{n, make([]*float64, len(c.T))})
	}
	return c
}
func (c *chart) put(t int64, v ...*float64) {
	if i := (t - c.T[0]) / c.step; i >= 0 && i < int64(len(c.T)) {
		for k := range v {
			if v[k] != nil {
				x := *v[k]
				c.S[k].V[i] = &x
			}
		}
	}
}
func (c *chart) only(i int) string { return (&chart{T: c.T, S: c.S[i : i+1], Gap: c.Gap}).JSON() }
func (c *chart) JSON() string      { b, _ := json.Marshal(c); return string(b) }

// ── 표 화면 ─────────────────────────────────────────────────

// 같은 메뉴 안의 탭
var tabs = map[string][]string{
	"vacuum": {"vacuum"}, "objects": {"tables", "indexes", "unused"}, "repl": {"repl", "slots"}, "alerts": {"history"},
	"report": {"r-summary", "r-cpu", "r-session", "r-lock", "r-vacuum", "r-repl", "r-growth", "r-statement", "r-alert"},
}

func (s *Server) viewPage(q *req) error {
	v := findView(q.r.PathValue("key"))
	if v == nil {
		return errNotFound
	}
	r := q.rng("24h")
	t, err := s.runView(q.ctx, v, q.node.ID, r)
	if err != nil {
		return err
	}
	if q.r.URL.Query().Get("csv") != "" {
		s.audit(q.ctx, q.user.Login, clientIP(q.r), "csv_export", fmt.Sprintf("db=%s view=%s range=%s", q.node.Name, v.Key, r.FileKey()))
		return s.writeCSV(q, t, strings.TrimPrefix(v.Key, "r-")+"_"+r.FileKey())
	}
	p, err := s.picker(q.ctx, q, r)
	if err != nil {
		return err
	}
	d := m{"T": t, "V": v, "Range": p}
	for menu, keys := range tabs {
		for _, k := range keys {
			if k == v.Key {
				var vs []*view
				for _, k := range keys {
					vs = append(vs, findView(k))
				}
				d["Menu"], d["Tabs"] = menu, vs
			}
		}
	}
	if v.Chart != "" && len(t.Rows) > 0 {
		var names []string
		var cols []int
		for _, c := range strings.Split(v.Chart, ",") {
			i, _ := strconv.Atoi(c)
			cols, names = append(cols, i), append(names, v.Cols[i].Head)
		}
		ch := newChart(r.From, r.To, int64(r.bucket(60)), names...)
		for _, row := range t.Rows {
			vals := make([]*float64, len(cols))
			for k, i := range cols {
				if f, ok := row[i].(float64); ok {
					vals[k] = &f
				}
			}
			ch.put(row[0].(time.Time).Unix(), vals...)
		}
		d["Chart"] = ch.JSON()
	}
	return s.render(q, 200, "view", v.Title, d)
}

// ── 알림 / 설정 ─────────────────────────────────────────────

var metricNames = map[string]string{"db_down_sec": "DB 접속 실패 (초)", "cpu_usage_pct": "CPU 사용률 (%)", "mem_usage_pct": "메모리 사용률 (%)", "swap_usage_pct": "Swap 사용률 (%)", "lock_count": "잠금 대기 세션",
	"idle_in_tx_sessions": "Idle in transaction 세션", "long_sessions": "5분 넘게 실행 중인 세션", "dead_ratio_pct": "테이블 dead 비율 (%)", "replication_lag_sec": "복제 지연 (초)", "repl_slot_retained_mb": "슬롯이 붙잡은 WAL (MB)"}

func (s *Server) alerts(q *req) error {
	type row struct {
		ID          int64
		At          time.Time
		Sev, Metric string
		Val, Thr    *float64
		Text        string
	}
	var act []row
	var x row
	rows, err := s.db.Query(q.ctx, `SELECT alert_hist_id, fired_at, severity, metric_name, current_value::float8, threshold::float8, message FROM pgmon.alert_history
		WHERE db_id = $1 AND resolved_at IS NULL ORDER BY severity, fired_at DESC LIMIT 200`, q.node.ID)
	if err != nil {
		return err
	}
	if _, err = pgx.ForEachRow(rows, []any{&x.ID, &x.At, &x.Sev, &x.Metric, &x.Val, &x.Thr, &x.Text}, func() error { act = append(act, x); return nil }); err != nil {
		return err
	}
	type thr struct {
		Metric, Name string
		Warn, Crit   *float64
		Own, Enabled bool
	}
	var ths []thr
	var t thr
	rows, err = s.db.Query(q.ctx, `SELECT DISTINCT ON (metric_name) metric_name, warn_threshold::float8, crit_threshold::float8, db_id IS NOT NULL, enabled FROM pgmon.alert_config
		WHERE db_id IS NULL OR db_id = $1 ORDER BY metric_name, db_id NULLS LAST, alert_id DESC`, q.node.ID)
	if err != nil {
		return err
	}
	if _, err = pgx.ForEachRow(rows, []any{&t.Metric, &t.Warn, &t.Crit, &t.Own, &t.Enabled}, func() error {
		if t.Name = metricNames[t.Metric]; t.Name == "" {
			t.Name = t.Metric
		}
		ths = append(ths, t)
		return nil
	}); err != nil {
		return err
	}
	return s.render(q, 200, "alerts", "알림", m{"Active": act, "Thr": ths})
}

func (q *req) back(page string) error {
	return q.redirect(fmt.Sprintf("/c/%d/db/%d/%s", q.cluster.ID, q.node.ID, page))
}

func (s *Server) note(q *req, action, format string, a ...any) {
	s.audit(q.ctx, q.user.Login, clientIP(q.r), action, fmt.Sprintf(format, a...))
}

func (s *Server) alertResolve(q *req) error {
	id, err := strconv.ParseInt(q.r.PostFormValue("id"), 10, 64)
	if err != nil {
		return fail(400, "알림 번호가 없습니다.")
	}
	// db_id 조건: 다른 클러스터의 알림 번호를 넣어도 바뀌지 않게
	t, err := s.db.Exec(q.ctx, `UPDATE pgmon.alert_history SET resolved_at = now() WHERE alert_hist_id = $1 AND db_id = $2 AND resolved_at IS NULL`, id, q.node.ID)
	if err != nil {
		return err
	}
	if t.RowsAffected() > 0 {
		s.note(q, "alert_resolve", "db=%s alert=%d", q.node.Name, id)
	}
	return q.back("alerts")
}

func (s *Server) threshold(q *req) error {
	me := q.r.PostFormValue("metric")
	if metricNames[me] == "" {
		return fail(400, "모르는 항목입니다.")
	}
	reset := q.r.PostFormValue("reset") != ""
	w, e1 := strconv.ParseFloat(q.r.PostFormValue("warn"), 64)
	c, e2 := strconv.ParseFloat(q.r.PostFormValue("crit"), 64)
	if !reset && (e1 != nil || e2 != nil || !(w >= 0 && w <= c && c <= 1e12)) {
		return fail(400, "임계값은 0 이상이고 주의가 심각보다 크면 안 됩니다.")
	}
	on := q.r.PostFormValue("enabled") != ""
	err := pgx.BeginFunc(q.ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(q.ctx, `DELETE FROM pgmon.alert_config WHERE db_id = $1 AND metric_name = $2`, q.node.ID, me); err != nil || reset {
			return err
		}
		_, err := tx.Exec(q.ctx, `INSERT INTO pgmon.alert_config (db_id, metric_name, warn_threshold, crit_threshold, enabled) VALUES ($1, $2, $3, $4, $5)`, q.node.ID, me, w, c, on)
		return err
	})
	if err != nil {
		return err
	}
	if reset {
		s.note(q, "threshold_reset", "db=%s metric=%s", q.node.Name, me)
	} else {
		s.note(q, "threshold", "db=%s metric=%s warn=%g crit=%g enabled=%v", q.node.Name, me, w, c, on)
	}
	return q.back("alerts")
}

var collectNames = map[string]string{"dashboard": "서버 상태, OS 지표", "session": "세션", "statement": "statement", "vacuum": "vacuum", "object": "테이블, 인덱스", "lock": "잠금", "replication": "복제"}

func (s *Server) settings(q *req) error {
	type row struct {
		Metric, Name string
		Sec          int
		On           bool
		Last         *time.Time
	}
	var out []row
	var x row
	rows, err := s.db.Query(q.ctx, `SELECT metric_name, interval_sec, enabled, CASE metric_name
		WHEN 'dashboard' THEN (SELECT max(collected_at) FROM pgmon.snap_server_info WHERE db_id = $1) WHEN 'session' THEN (SELECT max(collected_at) FROM pgmon.snap_session WHERE db_id = $1)
		WHEN 'statement' THEN (SELECT max(collected_at) FROM pgmon.snap_statement WHERE db_id = $1) WHEN 'vacuum' THEN (SELECT max(collected_at) FROM pgmon.snap_vacuum WHERE db_id = $1)
		WHEN 'object' THEN (SELECT max(collected_at) FROM pgmon.snap_table WHERE db_id = $1) WHEN 'lock' THEN (SELECT max(collected_at) FROM pgmon.snap_lock WHERE db_id = $1)
		WHEN 'replication' THEN (SELECT max(collected_at) FROM pgmon.snap_replication WHERE db_id = $1) END
		FROM pgmon.collection_config WHERE db_id = $1 ORDER BY config_id`, q.node.ID)
	if err != nil {
		return err
	}
	if _, err = pgx.ForEachRow(rows, []any{&x.Metric, &x.Sec, &x.On, &x.Last}, func() error {
		if x.Name = collectNames[x.Metric]; x.Name == "" {
			x.Name = x.Metric
		}
		out = append(out, x)
		return nil
	}); err != nil {
		return err
	}
	var days int
	if err := s.db.QueryRow(q.ctx, `SELECT retention_days FROM pgmon.registered_db WHERE db_id = $1`, q.node.ID).Scan(&days); err != nil {
		return err
	}
	return s.render(q, 200, "settings", "수집 설정", m{"Rows": out, "Days": days})
}

func (s *Server) settingsPost(q *req) error {
	me := q.r.PostFormValue("metric")
	sec, err := strconv.Atoi(q.r.PostFormValue("sec"))
	if collectNames[me] == "" || err != nil || sec < 5 || sec > 86400 {
		return fail(400, "수집 주기는 5초에서 86400초 사이여야 합니다.")
	}
	on := q.r.PostFormValue("enabled") != ""
	if _, err := s.db.Exec(q.ctx, `UPDATE pgmon.collection_config SET interval_sec = $3, enabled = $4, updated_at = now() WHERE db_id = $1 AND metric_name = $2`, q.node.ID, me, sec, on); err != nil {
		return err
	}
	s.note(q, "collect_interval", "db=%s metric=%s sec=%d enabled=%v", q.node.Name, me, sec, on)
	return q.back("settings")
}
