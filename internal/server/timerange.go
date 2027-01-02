// SPDX-License-Identifier: MIT
// Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub

package server

import (
	"context"
	"net/url"
	"strconv"
	"time"
)

// ranged 는 화면에서 보는 기간. 최근 N(range=1h) 이거나 시각을 정한 기간(from=, to=)
type ranged struct {
	Key, Label string
	D          time.Duration
	From, To   time.Time // To 는 포함하지 않음
	Fixed      bool      // 시각을 정한 기간
	Live       bool      // 끝이 지금이라 계속 새로 고침
	Step       int       // 사용자가 고른 그래프 간격(초). 0 은 자동
	NoStep     string    // 고른 간격이 이 기간에 안 맞아 자동으로 바꿨으면 그 이름
}

var ranges = []ranged{{Key: "10m", Label: "10분", D: 10 * time.Minute}, {Key: "30m", Label: "30분", D: 30 * time.Minute}, {Key: "1h", Label: "1시간", D: time.Hour}, {Key: "6h", Label: "6시간", D: 6 * time.Hour},
	{Key: "24h", Label: "24시간", D: 24 * time.Hour}, {Key: "7d", Label: "7일", D: 7 * 24 * time.Hour}, {Key: "30d", Label: "30일", D: 30 * 24 * time.Hour}}

type step struct {
	Sec   int
	Label string
}

var steps = []step{{0, "자동"}, {60, "1분"}, {600, "10분"}, {1800, "30분"}, {3600, "1시간"}, {86400, "1일"}}

const (
	minSpan   = 2 * time.Minute
	maxSpan   = 400 * 24 * time.Hour
	maxPoints = 2000
	dayLayout = "2006-01-02T15:04"
)

func lastRange(key string) ranged {
	for _, r := range ranges {
		if r.Key == key {
			now := time.Now()
			r.From, r.To, r.Live = now.Add(-r.D), now, true
			return r
		}
	}
	return lastRange("1h")
}

// 그래프에서 끈 구간은 유닉스 초, 달력에서 고른 값은 서버 시간대의 "2026-12-13T09:00"
func parseAt(v string) (time.Time, bool) {
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		return time.Unix(n, 0), n > 0 && n < 1<<33
	}
	t, err := time.ParseInLocation(dayLayout, v, time.Local)
	return t, err == nil && t.Unix() > 0
}

// 23:59 까지라고 고르면 그날 끝까지 (마지막 1분이 빠지지 않게)
func endOfDay(t time.Time) time.Time {
	if t.Hour() == 23 && t.Minute() == 59 && t.Second() == 0 {
		return t.Add(time.Minute)
	}
	return t
}

func (q *req) rng(def string) ranged { return parseRange(q.r.URL.Query(), def, time.Now()) }

func parseRange(v url.Values, def string, now time.Time) ranged {
	r := lastRange(def)
	if k := v.Get("range"); k != "" {
		if x := lastRange(k); x.Key == k {
			r = x
		}
	}
	if from, ok := parseAt(v.Get("from")); ok {
		to, ok := parseAt(v.Get("to"))
		if !ok { // 끝을 비우면 지금까지
			to = now
		}
		if to.Before(from) {
			from, to = to, from
		}
		to = endOfDay(to)
		r = ranged{Key: "", Fixed: true}
		if !to.Before(now) {
			to, r.Live = now, true
		}
		if from.After(to.Add(-minSpan)) {
			from = to.Add(-minSpan)
		}
		if to.Sub(from) > maxSpan {
			from = to.Add(-maxSpan)
		}
		r.From, r.To, r.D = from, to, to.Sub(from)
	}
	if n, err := strconv.Atoi(v.Get("step")); err == nil {
		for _, s := range steps {
			if s.Sec != n || n == 0 {
				continue
			}
			if k := int(r.D.Seconds()) / n; k >= 2 && k <= maxPoints { // 점이 하나뿐이거나 너무 많으면 자동
				r.Step = n
			} else {
				r.NoStep = s.Label
			}
		}
	}
	return r
}

// 그래프 한 줄에 점이 너무 많지 않게 묶는 간격(초)
func (r ranged) bucket(points int) int {
	if r.Step > 0 {
		return r.Step
	}
	sec := int(r.D.Seconds()) / points
	for _, b := range []int{30, 60, 120, 300, 600, 1800, 3600, 7200, 21600, 86400} {
		if b >= sec {
			return b
		}
	}
	return 86400
}

// 화면에 보이는 끝 시각. 자정이면 전날 23:59 로 (고른 날짜와 같게 보이도록)
func (r ranged) shownTo() time.Time {
	t := r.To.Local()
	if t.Hour() == 0 && t.Minute() == 0 && t.Second() == 0 {
		return t.Add(-time.Minute)
	}
	return t
}

func (r ranged) Text() string {
	from, to := r.From.Local(), r.shownTo()
	if r.Live {
		return from.Format("2006-01-02 15:04") + " ~ 지금"
	}
	f := "2006-01-02 15:04"
	if from.Format("20060102") == to.Format("20060102") {
		f = "15:04"
	}
	return from.Format("2006-01-02 15:04") + " ~ " + to.Format(f)
}
func (r ranged) FromInput() string { return r.From.Local().Format(dayLayout) }
func (r ranged) ToInput() string {
	if r.Live {
		return ""
	}
	return r.shownTo().Format(dayLayout)
}
func (r ranged) FileKey() string {
	if !r.Fixed {
		return r.Key
	}
	return r.From.Local().Format("20060102-1504") + "_" + r.shownTo().Format("20060102-1504")
}

// 기간만 남긴 주소 뒷부분. 다른 화면으로 옮겨도 보던 기간이 이어지게
func keepRange(v url.Values) url.Values {
	n := url.Values{}
	for _, k := range []string{"range", "from", "to", "step", "cmp"} {
		if x := v.Get(k); x != "" {
			n.Set(k, x)
		}
	}
	return n
}

func withRange(v url.Values, from, to time.Time, live bool) string {
	n := url.Values{}
	for a, b := range v {
		n[a] = b
	}
	n.Del("range")
	n.Set("from", strconv.FormatInt(from.Unix(), 10))
	n.Del("to")
	if !live {
		n.Set("to", strconv.FormatInt(to.Unix(), 10))
	}
	return "?" + n.Encode()
}

type jump struct{ Label, Href string }

// picker 는 기간 선택 줄에 필요한 값
type picker struct {
	ranged
	Query            url.Values
	Ranges           []ranged
	Steps            []step
	Prev, Next, Wide string
	Jumps            []jump
	Hidden           [][2]string
	First            int64 // 수집한 값이 있는 첫 시각
	Days             int
	Short            bool // 고른 기간의 앞부분에 데이터가 없음
}

func (s *Server) picker(ctx context.Context, q *req, r ranged) (*picker, error) {
	now, v := time.Now(), q.r.URL.Query()
	v.Del("csv")
	v.Del("at")
	v.Del("span")
	p := &picker{ranged: r, Query: v, Ranges: ranges, Steps: steps}
	p.Prev = withRange(v, r.From.Add(-r.D), r.From, false)
	if !r.Live {
		to := r.To.Add(r.D)
		p.Next = withRange(v, r.To, to, !to.Before(now))
	}
	if r.D < maxSpan/2 {
		to := r.To.Add(r.D / 2)
		p.Wide = withRange(v, r.From.Add(-r.D/2), to, !to.Before(now))
		if r.Live {
			p.Wide = withRange(v, r.From.Add(-r.D), now, true)
		}
	}
	t := now.Local()
	day := func(n int) time.Time { return time.Date(t.Year(), t.Month(), t.Day()+n, 0, 0, 0, 0, time.Local) }
	mon := -(int(t.Weekday()) + 6) % 7 // 월요일 시작
	p.Jumps = []jump{{"오늘", withRange(v, day(0), now, true)}, {"어제", withRange(v, day(-1), day(0), false)}, {"이번 주", withRange(v, day(mon), now, true)}, {"지난주", withRange(v, day(mon-7), day(mon), false)}}
	for k := range v {
		if k != "range" && k != "from" && k != "to" && k != "step" {
			p.Hidden = append(p.Hidden, [2]string{k, v.Get(k)})
		}
	}
	ids := []int32{}
	if q.node != nil {
		ids = append(ids, int32(q.node.ID))
	} else if q.cluster != nil {
		for _, n := range q.cluster.Nodes {
			ids = append(ids, int32(n.ID))
		}
	}
	// 노드마다 인덱스로 첫 값만 찾음 (한꺼번에 min 을 구하면 전체를 읽음)
	var first *time.Time
	err := s.db.QueryRow(ctx, `SELECT min(f.at), coalesce(max(r.retention_days), 0) FROM pgmon.registered_db r
		LEFT JOIN LATERAL (SELECT collected_at AS at FROM pgmon.snap_server_info WHERE db_id = r.db_id ORDER BY collected_at LIMIT 1) f ON true WHERE r.db_id = ANY($1)`, ids).Scan(&first, &p.Days)
	if first != nil {
		p.First = first.Unix()
		p.Short = r.From.Before(first.Add(-10*time.Minute)) && (r.Fixed || r.D > 24*time.Hour)
	}
	return p, err
}
