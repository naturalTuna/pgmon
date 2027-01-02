// SPDX-License-Identifier: MIT
// Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub

package server

// 원인 찾기: DB 부하, 지난 시각의 세션, 이전 기간과 비교, 세션 종료 요청

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ── 이전 기간과 비교 ────────────────────────────────────────

var compares = [][2]string{{"", "비교 안 함"}, {"prev", "앞 기간"}, {"day", "하루 전"}, {"week", "일주일 전"}}

// past 는 비교할 기간. 겹치는 선택(7일을 하루 전과 비교)은 받지 않음
func (r ranged) past(cmp string) (p ranged, ok bool) {
	var back time.Duration
	switch {
	case cmp == "prev":
		// 그래프 칸이 어긋나지 않게 간격의 배수로
		b := time.Duration(r.bucket(240)) * time.Second
		back = (r.D + b - 1) / b * b
	case cmp == "day" && r.D <= 24*time.Hour:
		back = 24 * time.Hour
	case cmp == "week" && r.D <= 7*24*time.Hour:
		back = 7 * 24 * time.Hour
	default:
		return r, false
	}
	p = r
	p.From, p.To, p.Fixed, p.Live, p.Key = r.From.Add(-back), r.To.Add(-back), true, false, ""
	return p, true
}

func (p *picker) Compares() (out []jump) {
	for _, c := range compares {
		if _, ok := p.past(c[0]); ok || c[0] == "" {
			n := url.Values{}
			for k, v := range p.Query {
				n[k] = v
			}
			n.Del("cmp")
			if c[0] != "" {
				n.Set("cmp", c[0])
			} else if n.Get("sort") == "slower" {
				n.Del("sort")
			}
			out = append(out, jump{c[1], "?" + n.Encode()})
		}
	}
	return
}
func (p *picker) Comparing() string {
	c := p.Query.Get("cmp")
	if _, ok := p.past(c); !ok {
		c = ""
	}
	for _, x := range compares {
		if x[0] == c {
			return x[1]
		}
	}
	return ""
}

const minCalls = 50 // 호출이 이보다 적은 쿼리는 평균이 크게 흔들려 순위에 넣지 않음

// compareStmts 는 지금 기간의 목록에 이전 기간의 평균과 호출 수를 붙인다
func (s *Server) compareStmts(q *req, cur []stmtRow, p ranged, slower bool, limit int) ([]stmtRow, string, error) {
	old, err := s.stmtRows(q, q.node.ID, p, "total", 100000, "")
	if err != nil {
		return nil, "", err
	}
	if len(old) == 0 {
		return cur[:min(limit, len(cur))], "비교할 기간(" + p.Text() + ")에 수집한 statement 가 없습니다.", nil
	}
	by := map[string]stmtRow{}
	for _, o := range old {
		by[o.QID] = o
	}
	out := cur[:0:0]
	for _, c := range cur {
		o, ok := by[c.QID]
		if c.New = !ok; ok {
			c.Was, c.WasCalls = o.Mean, o.Calls
			if o.Mean > 0 {
				c.Ratio = c.Mean / o.Mean
			}
		}
		c.Few = ok && (c.Calls < minCalls || o.Calls < minCalls)
		if !slower || ok && !c.Few && c.Ratio > 1 {
			out = append(out, c)
		}
	}
	if slower {
		sort.SliceStable(out, func(i, j int) bool { return out[i].Ratio > out[j].Ratio })
	}
	note := "비교한 기간: " + p.Text()
	var a, b string
	major := `SELECT coalesce((SELECT split_part(split_part(pg_version, ' ', 2), '.', 1) FROM pgmon.snap_server_info WHERE db_id = $1 AND collected_at < $2 AND pg_version <> '' ORDER BY collected_at DESC LIMIT 1), '')`
	if err := s.db.QueryRow(q.ctx, major, q.node.ID, q.rng("1h").To).Scan(&a); err != nil {
		return nil, "", err
	}
	if err := s.db.QueryRow(q.ctx, major, q.node.ID, p.To).Scan(&b); err != nil {
		return nil, "", err
	}
	if a != b && a != "" && b != "" {
		note += fmt.Sprintf(". PG %s 에서 %s 로 바뀌어 같은 쿼리도 queryid 가 다를 수 있습니다", b, a)
	}
	return out[:min(limit, len(out))], note, nil
}

// ── DB 부하 (평균 활성 세션) ────────────────────────────────

var waitClasses = []string{"CPU", "IO", "Lock", "LWLock", "Client", "기타"}

const waitClass = `CASE WHEN coalesce(wait_event_type, '') = '' THEN 'CPU' WHEN wait_event_type IN ('IO', 'Lock', 'LWLock', 'Client') THEN wait_event_type ELSE '기타' END`

// 수집기가 세션을 읽는 쿼리 자신은 뺌
const notSelf = `state = 'active' AND query NOT LIKE '%replace(application_name%'`

// 긴 기간은 수집 시각을 골라 읽음. 부하는 평균이라 표본이 고르면 값이 비슷함
const sessSampleOver = 24 * time.Hour
const sessSample = ` AND collected_at = ANY(ARRAY(SELECT p.at FROM generate_series(0, 1999) i, LATERAL (SELECT collected_at AS at FROM pgmon.snap_session
	WHERE db_id = $1 AND collected_at >= $2 + ($3 - $2) / 2000 * i AND collected_at < $2 + ($3 - $2) / 2000 * (i + 1) ORDER BY collected_at LIMIT 1) p))`

func sessIn(r ranged) string {
	w := `db_id = $1 AND collected_at >= $2 AND collected_at < $3`
	if r.D > sessSampleOver {
		w += sessSample
	}
	return w
}

func (s *Server) loadChart(ctx context.Context, n *Node, r ranged) (*chart, error) {
	var iv int
	if err := s.db.QueryRow(ctx, `SELECT coalesce((SELECT interval_sec FROM pgmon.collection_config WHERE db_id = $1 AND metric_name = 'session'), 60)`, n.ID).Scan(&iv); err != nil {
		return nil, err
	}
	b := int64(r.bucket(120))
	for _, x := range []int64{60, 120, 300, 600, 1800, 3600} { // 칸마다 수집이 두 번은 들어가게
		if b < int64(2*iv) && x > b {
			b = x
		}
	}
	ch := newChart(r.From, r.To, b, waitClasses...)
	rows, err := s.db.Query(ctx, `WITH x AS MATERIALIZED (SELECT (floor(extract(epoch FROM collected_at) / $4) * $4)::bigint AS b, collected_at, `+waitClass+` AS c, `+notSelf+` AS a FROM pgmon.snap_session WHERE `+sessIn(r)+`),
		n AS (SELECT b, count(DISTINCT collected_at) AS n FROM x GROUP BY b)
		SELECT n.b, coalesce(y.c, 'CPU'), coalesce(y.k, 0)::float8 / n.n FROM n LEFT JOIN (SELECT b, c, count(*) AS k FROM x WHERE a GROUP BY b, c) y USING (b)`, n.ID, r.From, r.To, b)
	if err != nil {
		return nil, err
	}
	var t int64
	var c string
	var v float64
	_, err = pgx.ForEachRow(rows, []any{&t, &c, &v}, func() error {
		i := (t - ch.T[0]) / ch.step
		if i < 0 || i >= int64(len(ch.T)) {
			return nil
		}
		for k, name := range waitClasses {
			if ch.S[k].V[i] == nil {
				ch.S[k].V[i] = new(float64)
			}
			if name == c {
				x := float64(int(v*100+.5)) / 100
				ch.S[k].V[i] = &x
			}
		}
		return nil
	})
	return ch, err
}

func (s *Server) loadJSON(q *req) error {
	out := map[string]*chart{}
	for _, n := range q.cluster.Nodes[:min(8, len(q.cluster.Nodes))] {
		ch, err := s.loadChart(q.ctx, n, q.rng("1h"))
		if err != nil {
			return err
		}
		out[strconv.Itoa(n.ID)] = ch
	}
	q.w.Header().Set("Content-Type", "application/json")
	return json.NewEncoder(q.w).Encode(out)
}

// 세션에는 queryid 가 없으므로 값만 ? 로 바꿔 같은 모양끼리 묶음
const queryShape = `regexp_replace(regexp_replace(coalesce(query, ''), '''[^'']*''', '?', 'g'), '\m\d+(\.\d+)?\M', '?', 'g')`

var loadBy = [][2]string{{"query", "쿼리"}, {"wait", "대기 이벤트"}, {"user", "유저"}, {"app", "앱"}, {"addr", "접속 주소"}}
var loadExpr = map[string]string{"query": queryShape, "wait": `coalesce(nullif(concat_ws(' / ', nullif(wait_event_type, ''), nullif(wait_event, '')), ''), 'CPU')`, "user": `coalesce(usename, '')`, "app": `coalesce(appname, '')`, "addr": `coalesce(client_addr, '')`}

func (s *Server) loadPage(q *req) error {
	r, by := q.rng("1h"), pick(loadBy, q.r.URL.Query().Get("by"))
	ch, err := s.loadChart(q.ctx, q.node, r)
	if err != nil {
		return err
	}
	type row struct {
		Name, Wait string
		Avg, Share float64
	}
	var out []row
	var x row
	rows, err := s.db.Query(q.ctx, `WITH x AS MATERIALIZED (SELECT collected_at, `+loadExpr[by]+` AS g, `+waitClass+` AS c, `+notSelf+` AS a FROM pgmon.snap_session WHERE `+sessIn(r)+`)
		SELECT g, count(*)::float8 / (SELECT count(DISTINCT collected_at) FROM x), 100.0 * count(*) / sum(count(*)) OVER (), mode() WITHIN GROUP (ORDER BY c)
		FROM x WHERE a GROUP BY g ORDER BY 2 DESC LIMIT 30`, q.node.ID, r.From, r.To)
	if err != nil {
		return err
	}
	if _, err = pgx.ForEachRow(rows, []any{&x.Name, &x.Avg, &x.Share, &x.Wait}, func() error { out = append(out, x); return nil }); err != nil {
		return err
	}
	p, err := s.picker(q.ctx, q, r)
	if err != nil {
		return err
	}
	return s.render(q, 200, "load", "부하", m{"Range": p, "Chart": ch.JSON(), "Rows": out, "Bys": loadBy, "By": by, "ByName": map[string]string{"query": "쿼리", "wait": "대기 이벤트", "user": "유저", "app": "앱", "addr": "접속 주소"}[by]})
}

// ── 지난 시각의 세션 ────────────────────────────────────────

type moment struct {
	At               time.Time
	Peak             bool // 구간 안에서 활성 세션이 가장 많던 시각
	Prev, Next, Live string
}

// 그래프에서 누른 칸(at ~ at+span)에서 활성 세션이 가장 많던 수집 시각. span 이 없으면 at 이전의 마지막 수집
func (s *Server) moment(q *req) (*moment, error) {
	v := q.r.URL.Query()
	at, ok := parseAt(v.Get("at"))
	if !ok {
		return nil, nil
	}
	span, _ := strconv.Atoi(v.Get("span"))
	span = min(max(span, 0), 86400)
	o := &moment{Peak: span > 60}
	var t *time.Time
	var err error
	if span > 0 {
		err = s.db.QueryRow(q.ctx, `SELECT (SELECT collected_at FROM pgmon.snap_session WHERE db_id = $1 AND collected_at >= $2 AND collected_at < $3
			GROUP BY collected_at ORDER BY count(*) FILTER (WHERE state = 'active') DESC, collected_at LIMIT 1)`, q.node.ID, at, at.Add(time.Duration(span)*time.Second)).Scan(&t)
	} else {
		err = s.db.QueryRow(q.ctx, `SELECT max(collected_at) FROM pgmon.snap_session WHERE db_id = $1 AND collected_at < $2 AND collected_at > $2 - interval '10 minutes'`, q.node.ID, at.Add(time.Second)).Scan(&t)
	}
	if err != nil {
		return nil, err
	}
	href := func(t *time.Time) string {
		n := url.Values{}
		for k, x := range v {
			n[k] = x
		}
		n.Del("span")
		n.Del("at")
		if t != nil {
			n.Set("at", strconv.FormatInt(t.Unix(), 10))
		}
		return "?" + n.Encode()
	}
	o.Live = href(nil)
	if t == nil {
		o.At = at
		return o, nil
	}
	o.At = *t
	var prev, next *time.Time
	if err := s.db.QueryRow(q.ctx, `SELECT (SELECT max(collected_at) FROM pgmon.snap_session WHERE db_id = $1 AND collected_at < $2), (SELECT min(collected_at) FROM pgmon.snap_session WHERE db_id = $1 AND collected_at > $2)`, q.node.ID, *t).Scan(&prev, &next); err != nil {
		return nil, err
	}
	if prev != nil {
		o.Prev = href(prev)
	}
	if next != nil {
		o.Next = href(next)
	}
	return o, nil
}

// markRoots 는 잠금을 끝까지 따라가 맨 처음 막은 세션에 몇 개가 밀려 있는지 적는다
func markRoots(ss []session, edges [][2]int) {
	blocks := map[int][]int{} // 막은 PID → 기다리는 PID
	waits := map[int]bool{}
	for _, e := range edges {
		blocks[e[0]] = append(blocks[e[0]], e[1])
		waits[e[1]] = true
	}
	for i := range ss {
		p := ss[i].PID
		if waits[p] || len(blocks[p]) == 0 {
			continue
		}
		seen, todo := map[int]bool{p: true}, []int{p}
		for len(todo) > 0 {
			x := todo[0]
			todo = todo[1:]
			for _, y := range blocks[x] {
				if !seen[y] {
					seen[y] = true
					todo = append(todo, y)
				}
			}
		}
		ss[i].Root = len(seen) - 1
	}
}

// ── 세션 종료 요청 ──────────────────────────────────────────

type action struct {
	At                        *time.Time
	By, Kind, User, Query, St string
	PID                       int
	Result                    string
}

func (a action) KindName() string {
	return map[string]string{"cancel": "쿼리 취소", "terminate": "세션 끊기"}[a.Kind]
}
func (a action) Text() string {
	switch a.St {
	case "done":
		return "대상 DB 에 보냈습니다"
	case "gone":
		return "이미 끝났거나 다른 쿼리로 바뀌어 실행하지 않았습니다"
	case "expired":
		return "수집기가 60초 안에 받지 못해 취소됐습니다"
	case "failed":
		if strings.Contains(strings.ToUpper(a.Result), "SUPERUSER") {
			return "superuser 세션이라 수집기 계정으로는 끊을 수 없습니다"
		}
		if strings.Contains(a.Result, "permission denied") {
			return "수집기 계정에 pg_signal_backend 권한이 없습니다"
		}
		return "실패: " + a.Result
	}
	if time.Since(*a.At) > time.Minute {
		return "수집기가 응답하지 않습니다"
	}
	return "수집기가 처리하는 중입니다 (보통 5초 안쪽)"
}

func (s *Server) canKill(q *req, db int) (ok bool, err error) {
	if !q.operate {
		return false, nil
	}
	err = s.db.QueryRow(q.ctx, `SELECT allow_session_kill FROM pgmon.registered_db WHERE db_id = $1`, db).Scan(&ok)
	return
}

func (s *Server) recentActions(q *req) (out []action, err error) {
	rows, err := s.db.Query(q.ctx, `SELECT requested_at, requested_by, kind, coalesce(usename, ''), coalesce(query, ''), status, pid, result FROM pgmon.session_action
		WHERE db_id = $1 AND requested_at > now() - interval '10 minutes' ORDER BY action_id DESC LIMIT 10`, q.node.ID)
	if err != nil {
		return nil, err
	}
	var a action
	_, err = pgx.ForEachRow(rows, []any{&a.At, &a.By, &a.Kind, &a.User, &a.Query, &a.St, &a.PID, &a.Result}, func() error { out = append(out, a); return nil })
	return
}

func (s *Server) sessionKill(q *req) error {
	kind := q.r.PostFormValue("kind")
	snap, err := strconv.ParseInt(q.r.PostFormValue("snap"), 10, 64)
	if err != nil || kind != "cancel" && kind != "terminate" {
		return fail(400, "어느 세션인지 알 수 없습니다.")
	}
	if ok, err := s.canKill(q, q.node.ID); err != nil {
		return err
	} else if !ok {
		return fail(403, "이 DB 는 웹에서 세션을 끊을 수 없게 되어 있습니다. 관리자가 클러스터 메뉴에서 켤 수 있습니다.")
	}
	// PID 는 다시 쓰이므로 화면에서 본 그 수집 행을 그대로 넘긴다. 오래된 화면에서는 받지 않음
	var pid int
	var user string
	err = s.db.QueryRow(q.ctx, `INSERT INTO pgmon.session_action (db_id, requested_by, kind, pid, usename, query, query_age_sec, seen_at)
		SELECT db_id, $3, $4::text, pid, usename, query, duration_sec, collected_at FROM pgmon.snap_session WHERE db_id = $1 AND snap_id = $2 AND collected_at > now() - interval '5 minutes'
		   AND NOT EXISTS (SELECT 1 FROM pgmon.session_action a WHERE a.db_id = $1 AND a.pid = snap_session.pid AND a.kind = $4::text AND a.status IN ('pending', 'running') AND a.requested_at > now() - interval '60 seconds')
		RETURNING pid, coalesce(usename, '')`, q.node.ID, snap, q.user.Login, kind).Scan(&pid, &user)
	if err == pgx.ErrNoRows {
		return fail(409, "이미 요청했거나 화면이 오래됐습니다. 세션 화면에서 다시 확인하세요.")
	} else if err != nil {
		return err
	}
	s.note(q, "session_"+kind, "db=%s pid=%d user=%s", q.node.Name, pid, user)
	return q.back("sessions")
}
