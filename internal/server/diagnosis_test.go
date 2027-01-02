// SPDX-License-Identifier: MIT
// Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub

package server

import (
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"strings"
	"testing"
	"time"
)

func (e *env) sess(db int, at time.Time, pid int, user, state, wt, query string, dur any) {
	e.sql(`INSERT INTO pgmon.snap_session (db_id, collected_at, pid, usename, appname, client_addr, state, wait_event_type, wait_event, duration_sec, query, backend_type)
		VALUES ($1, $2, $3, $4, 'app', '10.0.0.1', $5, $6, '', $7, $8, 'client backend')`, db, at, pid, user, state, wt, dur, query)
}

func TestSessionKill(t *testing.T) {
	e := setup(t)
	now := time.Now().Add(-5 * time.Second)
	e.sess(1, now, 501, "app", "active", "", "select slow()", 120)
	e.sess(1, now.Add(-20*time.Minute), 502, "app", "active", "", "select old()", 1)
	e.sess(3, now, 503, "app", "active", "", "select secret()", 1)
	id := func(pid int) string { return e.one(`SELECT snap_id::text FROM pgmon.snap_session WHERE pid = $1`, pid) }
	o, v, root := e.login("oper", pw), e.login("view", pw), e.login("root", pw)
	f := func(kv ...string) url.Values {
		u := url.Values{}
		for i := 0; i < len(kv); i += 2 {
			u.Set(kv[i], kv[i+1])
		}
		return u
	}
	const p = "/c/1/db/1/sessions/kill"
	n := func() string { return e.one(`SELECT count(*)::text FROM pgmon.session_action`) }
	if _, body, _ := o.do("GET", "/c/1/db/1/sessions", nil); strings.Contains(body, "sessions/kill") {
		t.Error("꺼져 있는데 버튼이 보임")
	}
	if c, _, _ := o.do("POST", p, f("kind", "terminate", "snap", id(501))); c != 403 || n() != "0" {
		t.Error("꺼져 있는데 받음", c)
	}
	if c, _, _ := o.do("POST", "/admin/clusters", f("do", "kill", "db", "1", "on", "1")); c != 404 {
		t.Error("운영자가 직접 켬", c)
	}
	root.do("POST", "/admin/clusters", f("do", "kill", "db", "1", "on", "1"))
	if _, body, _ := v.do("GET", "/c/1/db/1/sessions", nil); strings.Contains(body, "sessions/kill") {
		t.Error("조회 역할에 버튼이 보임")
	}
	if c, _, _ := v.do("POST", p, f("kind", "terminate", "snap", id(501))); c != 403 {
		t.Error("조회 역할이 종료", c)
	}
	if _, body, _ := o.do("GET", "/c/1/db/1/sessions", nil); !strings.Contains(body, "sessions/kill") {
		t.Error("켰는데 버튼이 없음")
	}
	// 오래된 화면 / 다른 DB 의 세션 번호 / 모르는 동작
	if c, _, _ := o.do("POST", p, f("kind", "terminate", "snap", id(502))); c != 409 {
		t.Error("20분 전 세션", c)
	}
	if c, _, _ := o.do("POST", p, f("kind", "terminate", "snap", id(503))); c != 409 {
		t.Error("다른 DB 의 세션", c)
	}
	if c, _, _ := o.do("POST", p, f("kind", "drop", "snap", id(501))); c != 400 {
		t.Error("모르는 동작", c)
	}
	if n() != "0" {
		t.Error("거절한 요청이 저장됨")
	}
	if c, _, _ := o.do("POST", p, f("kind", "cancel", "snap", id(501))); c != 303 {
		t.Error("쿼리 취소", c)
	}
	if c, _, _ := o.do("POST", p, f("kind", "cancel", "snap", id(501))); c != 409 {
		t.Error("두 번 눌림", c)
	}
	if g := e.one(`SELECT requested_by||'/'||kind||'/'||pid||'/'||usename||'/'||query_age_sec::int||'/'||status FROM pgmon.session_action`); g != "oper/cancel/501/app/120/pending" {
		t.Error("요청 내용:", g)
	}
	if e.one(`SELECT count(*)::text FROM pgmon_app.audit_log WHERE login = 'oper' AND action = 'session_cancel'`) != "1" {
		t.Error("감사 기록 없음")
	}
	e.sql(`UPDATE pgmon.session_action SET status = 'failed', result = 'ERROR: permission denied to terminate process DETAIL: Only roles with the SUPERUSER attribute'`)
	if _, body, _ := o.do("GET", "/c/1/db/1/sessions", nil); !strings.Contains(body, "superuser 세션이라") {
		t.Error("실패 이유가 안 보임")
	}
}

func TestPastSessions(t *testing.T) {
	e := setup(t)
	base := time.Now().Add(-3 * time.Hour).Truncate(time.Hour)
	e.sess(1, base.Add(1*time.Minute), 11, "quiet", "active", "", "q1", 1)
	for i := 0; i < 3; i++ {
		e.sess(1, base.Add(7*time.Minute), 20+i, "peak", "active", "Lock", "q2", 1)
	}
	e.sess(1, base.Add(9*time.Minute), 31, "after", "active", "", "q3", 1)
	e.sess(1, time.Now(), 41, "nowuser", "active", "", "q4", 1)
	// 20 → 21 → 22
	e.sql(`INSERT INTO pgmon.snap_lock (db_id, collected_at, blocking_pid, blocked_pid) VALUES (1, $1, 20, 21), (1, $1, 21, 22)`, base.Add(7*time.Minute+4*time.Second))
	b := e.login("view", pw)
	_, body, _ := b.do("GET", fmt.Sprintf("/c/1/db/1/sessions?at=%d&span=600", base.Unix()), nil)
	if !strings.Contains(body, "peak") || strings.Contains(body, "quiet") || strings.Contains(body, "nowuser") {
		t.Error("구간에서 가장 바쁜 시각이 아님")
	}
	if !strings.Contains(body, "맨 처음 원인, 2개 밀림") || strings.Count(body, "맨 처음 원인") != 1 {
		t.Error("맨 처음 막은 세션 표시")
	}
	if strings.Contains(body, `id="live" data-every`) {
		t.Error("지난 시각인데 자동 갱신")
	}
	if !strings.Contains(body, fmt.Sprintf("at=%d", base.Add(time.Minute).Unix())) || !strings.Contains(body, fmt.Sprintf("at=%d", base.Add(9*time.Minute).Unix())) {
		t.Error("이전 / 다음 수집")
	}
	if c, body, _ := b.do("GET", "/c/1/db/1/sessions?at=1000", nil); c != 200 || strings.Contains(body, "nowuser") {
		t.Error("수집한 적 없는 시각", c)
	}
}

func TestLoad(t *testing.T) {
	e := setup(t)
	for _, span := range []time.Duration{10 * time.Minute, 3 * 24 * time.Hour} { // 전부 읽는 쪽과 골라 읽는 쪽
		e.sql(`TRUNCATE pgmon.snap_session`)
		end := time.Now().Add(-time.Hour).Truncate(time.Hour)
		for i := 0; i < 4; i++ { // 수집 4번: CPU 2개, Lock 은 두 번만 1개
			at := end.Add(-time.Duration(i)*span/4 - time.Minute)
			e.sess(1, at, 1, "a", "active", "", "select * from t where id = "+fmt.Sprint(i), 1)
			e.sess(1, at, 2, "a", "active", "", "select * from t where id = 9", 1)
			e.sess(1, at, 3, "b", "idle", "Client", "select 1", 1)
			e.sess(1, at, 4, "mon", "active", "", "SELECT pid, usename, replace(application_name,'|','¦')", 0)
			if i < 2 {
				e.sess(1, at, 5, "b", "active", "Lock", "update t set x = 'kim'", 1)
			}
		}
		rg := fmt.Sprintf("from=%d&to=%d", end.Add(-span).Unix(), end.Unix())
		b := e.login("view", pw)
		_, body, _ := b.do("GET", "/c/1/load?"+rg, nil)
		var d map[string]chart
		if err := json.Unmarshal([]byte(body), &d); err != nil {
			t.Fatal(err)
		}
		cpu, lock, n := 0.0, 0.0, 0
		for i := range d["1"].T {
			if v := d["1"].S[0].V[i]; v != nil {
				cpu, lock, n = cpu+*v, lock+*d["1"].S[2].V[i], n+1
			}
		}
		if n == 0 || math.Abs(cpu/float64(n)-2) > .01 || lock == 0 {
			t.Errorf("%v: CPU 평균 %v Lock %v 칸 %d", span, cpu/float64(n), lock, n)
		}
		_, body, _ = b.do("GET", "/c/1/db/1/load?"+rg, nil)
		if !strings.Contains(body, "select * from t where id = ?") || strings.Contains(body, "kim") || strings.Contains(body, "replace(application_name") {
			t.Errorf("%v: 쿼리를 모양으로 묶지 않음", span)
		}
		if !strings.Contains(body, `<td class="n">2</td><td>CPU</td>`) && !strings.Contains(body, `<td class="n">2.0</td><td>CPU</td>`) {
			t.Errorf("%v: 평균 활성 세션이 2 가 아님", span)
		}
		for _, x := range loadBy {
			if c, _, _ := b.do("GET", "/c/1/db/1/load?by="+x[0]+"&"+rg, nil); c != 200 {
				t.Error(x[0], c)
			}
		}
	}
}

func TestCompare(t *testing.T) {
	e := setup(t)
	now := time.Now()
	add := func(qid int, ago time.Duration, calls int, ms float64) {
		e.sql(`INSERT INTO pgmon.snap_statement (db_id, collected_at, queryid, usename, dbname, calls, total_exec_ms, max_exec_ms, rows, shared_blks_hit, shared_blks_read, query) VALUES (1, $1, $2, 'u', 'd', $3, $4, 9, 0, 0, 0, $5)`, now.Add(-ago), qid, calls, ms, fmt.Sprintf("Q%dX", qid))
	}
	two := func(qid int, ago time.Duration, c0, dc int, m0, dm float64) { // 기간 안에서 두 번 수집
		add(qid, ago, c0, m0)
		add(qid, ago-30*time.Minute, c0+dc, m0+dm)
	}
	const d = 24 * time.Hour
	two(1, d+50*time.Minute, 0, 100, 0, 1000) // 10ms → 40ms
	two(1, 50*time.Minute, 500, 100, 9000, 4000)
	two(2, d+50*time.Minute, 0, 100, 0, 1000) // 그대로
	two(2, 50*time.Minute, 500, 100, 9000, 1000)
	two(3, d+50*time.Minute, 0, 3, 0, 3) // 100배지만 호출이 적음
	two(3, 50*time.Minute, 500, 3, 9000, 300)
	two(4, 50*time.Minute, 0, 100, 0, 100) // 전에 없음
	b := e.login("view", pw)
	_, body, _ := b.do("GET", "/c/1/db/1/statements?range=1h&cmp=day&sort=slower", nil)
	if !strings.Contains(body, "Q1X") || strings.Contains(body, "Q2X") || strings.Contains(body, "Q3X") || strings.Contains(body, "Q4X") || !strings.Contains(body, ">4.0배<") && !strings.Contains(body, ">4배<") {
		t.Error("많이 느려진 순")
	}
	_, body, _ = b.do("GET", "/c/1/db/1/statements?range=1h&cmp=day", nil)
	if !strings.Contains(body, "전에 없음") || !strings.Contains(body, "비교한 기간") {
		t.Error("전에 없던 쿼리 표시")
	}
	if _, body, _ = b.do("GET", "/c/1/db/1/statements?range=1h&cmp=week", nil); !strings.Contains(body, "수집한 statement 가 없습니다") {
		t.Error("비교할 데이터가 없을 때 안내")
	}
	if _, body, _ = b.do("GET", "/c/1/db/1/statements?range=7d&cmp=day&sort=slower", nil); strings.Contains(body, "비교한 기간") {
		t.Error("겹치는 기간을 비교함")
	}
	for _, r := range []string{"10m", "1h", "24h", "7d", "30d"} {
		_, body, _ = b.do("GET", "/c/1/series?cmp=prev&range="+r, nil)
		var x struct {
			T           []int64
			Nodes, Past []struct{ V map[string][]*float64 }
		}
		if err := json.Unmarshal([]byte(body), &x); err != nil || len(x.Past) != len(x.Nodes) || len(x.Past[0].V["cpu"]) != len(x.T) {
			t.Error("그래프 칸 수가 다름", r, err)
		}
	}
}
