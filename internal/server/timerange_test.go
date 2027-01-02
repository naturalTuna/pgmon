// SPDX-License-Identifier: MIT
// Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub

package server

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestParseRange(t *testing.T) {
	now := time.Date(2027, 1, 2, 17, 30, 0, 0, time.Local)
	p := func(q string) ranged { v, _ := url.ParseQuery(q); return parseRange(v, "1h", now) }
	for q, want := range map[string]string{
		"from=2026-12-13T00:00&to=2026-12-23T23:59": "2026-12-13 00:00 ~ 2026-12-23 23:59",
		"from=2026-12-23T23:59&to=2026-12-13T00:00": "2026-12-13 00:00 ~ 2026-12-23 23:59", // 거꾸로 골라도 됨
		"from=2026-12-20T14:00&to=2026-12-20T15:00": "2026-12-20 14:00 ~ 15:00",
		"from=2027-01-02T09:00":                     "2027-01-02 09:00 ~ 지금",
		"from=2027-01-02T09:00&to=2027-02-01T00:00": "2027-01-02 09:00 ~ 지금",    // 앞으로의 시각은 지금까지로
		"from=2026-12-20T14:00&to=2026-12-20T14:00": "2026-12-20 13:58 ~ 14:00", // 최소 2분
	} {
		if g := p(q); g.Text() != want || !g.Fixed || g.Live != strings.HasSuffix(want, "지금") {
			t.Errorf("%s: %q live=%v", q, g.Text(), g.Live)
		}
	}
	if g := p("from=2026-12-13T00:00&to=2026-12-23T23:59"); g.D != 11*24*time.Hour || g.ToInput() != "2026-12-23T23:59" {
		t.Error("끝 날짜의 마지막 1분이 빠짐", g.D, g.ToInput())
	}
	for _, q := range []string{"", "range=99y", "from=abc&to=2026-12-13T00:00", "from=-5", "from=99999999999999999999"} {
		if g := p(q); g.Key != "1h" || g.Fixed {
			t.Errorf("%q: %+v", q, g)
		}
	}
	if g := p("from=1&to=2026-12-13T00:00"); g.D > maxSpan {
		t.Error("최대 기간", g.D)
	}
	for q, want := range map[string]int{"range=24h&step=600": 600, "range=24h&step=7": 0, "range=30d&step=60": 0, "range=10m&step=86400": 0, "range=1h&step=-1": 0} {
		if g := p(q); g.Step != want {
			t.Errorf("%s: %d", q, g.Step)
		}
	}
}

// 기간의 끝이 모든 조회에 걸리는지, 기간이 다른 화면으로 이어지는지
func TestFixedRange(t *testing.T) {
	e := setup(t)
	e.sql(`UPDATE pgmon.registered_db SET retention_days = 20`)
	at := func(d int, hm string) string { return time.Now().AddDate(0, 0, -d).Format("2006-01-02") + "T" + hm }
	ts := func(d int, hm string) time.Time {
		x, _ := time.ParseInLocation(dayLayout, at(d, hm), time.Local)
		return x
	}
	add := func(d int, hm string, cpu int) {
		e.sql(`INSERT INTO pgmon.snap_server_info (db_id, collected_at, pg_version, ha_role, cpu_usage_pct, active_sessions) VALUES (1, $1, 'PostgreSQL 18', 'primary', $2, 1)`, ts(d, hm), cpu)
	}
	add(6, "12:00", 11)
	add(4, "12:00", 22)
	add(3, "23:59", 33)
	add(2, "12:00", 44)
	for i, d := range []int{6, 4, 3, 2} { // 누적 호출 100, 300, 600, 1000
		e.sql(`INSERT INTO pgmon.snap_statement (db_id, collected_at, queryid, usename, dbname, calls, total_exec_ms, max_exec_ms, rows, shared_blks_hit, shared_blks_read, query) VALUES (1, $1, 5, 'u', 'd', $2::bigint, $2::bigint, 9, 0, 0, 0, 'q5')`,
			ts(d, "12:00"), []int{100, 300, 600, 1000}[i])
	}
	b := e.login("view", pw)
	rg := "from=" + url.QueryEscape(at(5, "00:00")) + "&to=" + url.QueryEscape(at(3, "23:59"))
	_, body, _ := b.do("GET", "/c/1/series?"+rg, nil)
	var d struct {
		T     []int64
		Nodes []struct{ V map[string][]*float64 }
	}
	if err := json.Unmarshal([]byte(body), &d); err != nil {
		t.Fatal(err, body)
	}
	var got []float64
	for _, v := range d.Nodes[0].V["cpu"] {
		if v != nil {
			got = append(got, *v)
		}
	}
	if len(got) != 2 || got[0] != 22 || got[1] != 33 {
		t.Error("기간 밖의 값이 섞이거나 마지막 1분이 빠짐:", got)
	}
	// 3일 기간이라 골라 읽는 쪽. 300 → 600 만 기간 안
	_, body, _ = b.do("GET", "/c/1/db/1/statements?sort=calls&"+rg, nil)
	if !strings.Contains(body, `<td class="n">300</td>`) || strings.Contains(body, `<td class="n">900</td>`) {
		t.Error("statement 기간")
	}
	if !strings.Contains(body, `name="sort" value="calls"`) || !strings.Contains(body, "/view/r-summary?from=") || !strings.Contains(body, "/statements/5?from=") {
		t.Error("정렬이나 기간이 이어지지 않음")
	}
	_, body, _ = b.do("GET", "/c/1/db/1/view/r-summary?csv=1&"+rg, nil)
	if !strings.Contains(body, "CPU (%),27.5,33,22") {
		t.Error("리포트 기간:", body)
	}
	if _, body, _ = b.do("GET", "/c/1?from="+url.QueryEscape(at(20, "00:00"))+"&to="+url.QueryEscape(at(10, "23:59")), nil); !strings.Contains(body, "앞부분은 데이터가 없습니다") || !strings.Contains(body, "20일") {
		t.Error("보관 기간 안내 없음")
	}
	for _, v := range views {
		if c, _, _ := b.do("GET", "/c/1/db/1/view/"+v.Key+"?"+rg, nil); c != 200 {
			t.Error(v.Key, c)
		}
	}
	if _, body, _ = b.do("GET", `/c/1?from="><script>alert(1)</script>&step="><script>`, nil); strings.Contains(body, "<script>alert") {
		t.Error("기간 값이 그대로 나옴")
	}
}
