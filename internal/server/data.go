// SPDX-License-Identifier: MIT
// Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub

package server

import (
	"context"
	"errors"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
)

type Cluster struct {
	ID    int
	Name  string
	Group string
	Role  string // admin / operator / viewer
	Nodes []*Node

	State  string // crit / warn / stale / ok / empty
	Reason string
	Errors int
	Spark  []float64
}

// Node 는 DB 하나와 그 마지막 수집값
type Node struct {
	ID       int
	Name     string
	Host     string
	Port     int
	DBName   string
	Interval int // dashboard 수집 주기(초)

	At                                *time.Time
	Version, Hostname, Role           string
	CPU, Mem, Swap, DiskR, DiskW      float64
	MemTotal, WAL, Dead               int64
	Total, Active, Idle, IdleTx, Long int
	LongSQL, Locks, Vacuums           int
	Lag                               float64
	HasOS                             bool
	Warn, Crit                        int
	State, Reason                     string // crit / warn / stale / ok / none
}

func (n *Node) Primary() bool { return n.Role == "primary" }

const nodeSQL = `
SELECT c.cluster_id, c.name, c.grp,
       r.db_id, r.nickname, r.host, r.port, r.dbname,
       coalesce((SELECT CASE WHEN g.enabled THEN g.interval_sec ELSE 0 END FROM pgmon.collection_config g WHERE g.db_id = r.db_id AND g.metric_name = 'dashboard'), 30),
       s.collected_at, coalesce(s.pg_version, ''), coalesce(s.hostname, ''), coalesce(s.ha_role, ''),
       coalesce(s.cpu_usage_pct, 0)::float8, coalesce(s.mem_usage_pct, 0)::float8, coalesce(s.swap_usage_pct, 0)::float8,
       coalesce(s.disk_read_kbs, 0)::float8, coalesce(s.disk_write_kbs, 0)::float8,
       coalesce(s.mem_total_mb, 0), coalesce(s.wal_size_bytes, 0), coalesce(s.dead_tuples_total, 0),
       coalesce(s.total_sessions, 0), coalesce(s.active_sessions, 0), coalesce(s.idle_sessions, 0), coalesce(s.idle_in_tx_sessions, 0),
       coalesce(s.long_sessions, 0), coalesce(s.long_sql_count, 0), coalesce(s.lock_count, 0), coalesce(s.vacuum_running, 0),
       coalesce(p.lag, 0)::float8, coalesce(a.warn, 0), coalesce(a.crit, 0)
  FROM pgmon_app.cluster c
  LEFT JOIN (pgmon_app.cluster_member m JOIN pgmon.registered_db r ON r.db_id = m.db_id AND r.active) ON m.cluster_id = c.cluster_id
  LEFT JOIN LATERAL (SELECT * FROM pgmon.snap_server_info s WHERE s.db_id = r.db_id ORDER BY s.collected_at DESC LIMIT 1) s ON true
  LEFT JOIN LATERAL (SELECT s2.replay_lag_sec AS lag FROM pgmon.snap_replication s2
        WHERE s2.db_id = r.db_id AND s2.node_role = 'standby' AND s2.collected_at > now() - interval '10 minutes'
        ORDER BY s2.collected_at DESC LIMIT 1) p ON true
  LEFT JOIN LATERAL (SELECT count(*) FILTER (WHERE h.severity = 'WARN') AS warn, count(*) FILTER (WHERE h.severity = 'CRIT') AS crit
        FROM pgmon.alert_history h WHERE h.db_id = r.db_id AND h.resolved_at IS NULL) a ON true
 WHERE ($1 OR EXISTS (SELECT 1 FROM pgmon_app.user_cluster_role u WHERE u.user_id = $2 AND u.cluster_id = c.cluster_id))
   AND ($3 = 0 OR c.cluster_id = $3)
 ORDER BY c.cluster_id, r.db_id`

// clusters 는 이 유저가 볼 수 있는 것만 돌려준다. 권한 조건은 여기(SQL) 한 곳에만 있다. only=0 이면 전부
func (s *Server) clusters(ctx context.Context, u *User, only int) ([]*Cluster, error) {
	rows, err := s.db.Query(ctx, nodeSQL, u.Admin, u.ID, only)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Cluster
	for rows.Next() {
		c := &Cluster{}
		n := &Node{}
		var id, port *int
		var name, host, db *string
		if err := rows.Scan(&c.ID, &c.Name, &c.Group, &id, &name, &host, &port, &db, &n.Interval, &n.At, &n.Version, &n.Hostname, &n.Role,
			&n.CPU, &n.Mem, &n.Swap, &n.DiskR, &n.DiskW, &n.MemTotal, &n.WAL, &n.Dead, &n.Total, &n.Active, &n.Idle, &n.IdleTx,
			&n.Long, &n.LongSQL, &n.Locks, &n.Vacuums, &n.Lag, &n.Warn, &n.Crit); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].ID != c.ID {
			out = append(out, c)
		}
		c = out[len(out)-1]
		if id != nil {
			n.ID, n.Name, n.Host, n.Port, n.DBName = *id, *name, *host, *port, *db
			n.judge(time.Now())
			c.Nodes = append(c.Nodes, n)
		}
	}
	for _, c := range out {
		c.judge()
	}
	return out, rows.Err()
}

func (n *Node) judge(now time.Time) {
	n.HasOS = n.MemTotal > 0
	switch {
	case n.At == nil:
		n.State, n.Reason = "none", "아직 수집한 값이 없습니다"
	case n.Interval > 0 && now.Sub(*n.At) > time.Duration(max(3*n.Interval+30, 90))*time.Second:
		n.State, n.Reason = "stale", "수집이 멈췄습니다"
	case n.Version == "": // 수집기는 도는데 대상 DB 조회가 실패한 경우 빈 값이 들어옴
		n.State, n.Reason, n.Role = "crit", "DB 에 접속할 수 없습니다", ""
	case n.Crit > 0:
		n.State, n.Reason = "crit", "심각 알림"
	case n.Warn > 0:
		n.State, n.Reason = "warn", "주의 알림"
	default:
		n.State = "ok"
	}
}

var rank = map[string]int{"crit": 0, "stale": 1, "warn": 2, "none": 3, "ok": 4, "empty": 5}

func (c *Cluster) judge() {
	sort.SliceStable(c.Nodes, func(i, j int) bool { return c.Nodes[i].Primary() && !c.Nodes[j].Primary() })
	c.State = "ok"
	if len(c.Nodes) == 0 {
		c.State, c.Reason = "empty", "배정된 DB 가 없습니다"
		return
	}
	primaries := 0
	for _, n := range c.Nodes {
		if rank[n.State] < rank[c.State] {
			c.State, c.Reason = n.State, n.Name+": "+n.Reason
		}
		if n.Primary() && (n.State != "stale" && n.State != "none") {
			primaries++
		}
	}
	if len(c.Nodes) > 1 && rank[c.State] > rank["crit"] {
		if primaries == 0 {
			c.State, c.Reason = "crit", "primary 가 없습니다"
		} else if primaries > 1 {
			c.State, c.Reason = "crit", "primary 가 2개 이상입니다"
		}
	}
}

// HasPrimary 가 false 면 복제 선을 끊어진 것으로 그린다
func (c *Cluster) HasPrimary() bool {
	return len(c.Nodes) > 0 && c.Nodes[0].Primary() && c.Nodes[0].State != "stale"
}

// 클러스터 안에서 가장 높은 값과 그 노드
func (c *Cluster) top(f func(*Node) float64) (best *Node) {
	for _, n := range c.Nodes {
		if n.State != "none" && n.State != "stale" && n.Version != "" && (best == nil || f(n) > f(best)) {
			best = n
		}
	}
	return best
}
func (c *Cluster) TopCPU() *Node { return c.top(func(n *Node) float64 { return n.CPU }) }
func (c *Cluster) TopMem() *Node { return c.top(func(n *Node) float64 { return n.Mem }) }
func (c *Cluster) sum(f func(*Node) int) (t int) {
	for _, n := range c.Nodes {
		t += f(n)
	}
	return
}
func (c *Cluster) ActiveSum() int { return c.sum(func(n *Node) int { return n.Active }) }
func (c *Cluster) TotalSum() int  { return c.sum(func(n *Node) int { return n.Total }) }
func (c *Cluster) LockSum() int   { return c.sum(func(n *Node) int { return n.Locks }) }
func (c *Cluster) AlertSum() int  { return c.sum(func(n *Node) int { return n.Warn + n.Crit }) }

// cluster 는 권한이 없거나 없는 클러스터면 똑같이 404 (있는지 알 수 없게)
func (s *Server) cluster(ctx context.Context, u *User, id int) (*Cluster, bool, error) {
	if id <= 0 {
		return nil, false, errNotFound
	}
	cs, err := s.clusters(ctx, u, id)
	if err != nil {
		return nil, false, err
	}
	if len(cs) != 1 {
		return nil, false, errNotFound
	}
	if u.Admin {
		return cs[0], true, nil
	}
	var role string
	err = s.db.QueryRow(ctx, `SELECT role FROM pgmon_app.user_cluster_role WHERE user_id = $1 AND cluster_id = $2`, u.ID, id).Scan(&role)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, errNotFound
	}
	return cs[0], role == "operator", err
}

type ranged struct {
	Key, Label string
	D          time.Duration
}

var ranges = []ranged{{"1h", "1시간", time.Hour}, {"6h", "6시간", 6 * time.Hour}, {"24h", "24시간", 24 * time.Hour}, {"7d", "7일", 7 * 24 * time.Hour}, {"30d", "30일", 30 * 24 * time.Hour}}

func (q *req) rng(def string, maxKeys int) ranged {
	v := q.r.URL.Query().Get("range")
	d := ranges[0]
	for i, r := range ranges {
		if i >= maxKeys {
			break
		}
		if r.Key == def {
			d = r
		}
	}
	for i, r := range ranges {
		if i < maxKeys && r.Key == v {
			d = r
		}
	}
	return d
}

// 그래프 한 줄에 점이 너무 많지 않게 묶는 간격(초)
func (r ranged) bucket(points int) int {
	sec := int(r.D.Seconds()) / points
	for _, b := range []int{30, 60, 120, 300, 600, 1800, 3600, 7200, 21600, 86400} {
		if b >= sec {
			return b
		}
	}
	return 86400
}

type seriesNode struct {
	ID   int                   `json:"id"`
	Name string                `json:"name"`
	V    map[string][]*float64 `json:"v"`
}

// series 는 클러스터의 노드별 시계열. 값이 없는 구간은 null (선이 끊겨 보이게)
func (s *Server) series(ctx context.Context, c *Cluster, r ranged) (ts []int64, nodes []*seriesNode, err error) {
	b := int64(r.bucket(240))
	end := time.Now().Unix()/b*b + b
	start := end - int64(r.D.Seconds())/b*b
	for t := start; t < end; t += b {
		ts = append(ts, t)
	}
	ids := make([]int32, 0, len(c.Nodes))
	idx := map[int]*seriesNode{}
	keys := []string{"cpu", "mem", "active", "total", "lock", "wal", "dr", "dw", "lag"}
	// 색이 노드를 따라가도록 역할이 아니라 등록 순서로 고정 (failover 돼도 색이 안 바뀜)
	sorted := append([]*Node(nil), c.Nodes...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].ID < sorted[j].ID })
	for _, n := range sorted {
		sn := &seriesNode{ID: n.ID, Name: n.Name, V: map[string][]*float64{}}
		for _, k := range keys {
			sn.V[k] = make([]*float64, len(ts))
		}
		nodes, idx[n.ID] = append(nodes, sn), sn
		ids = append(ids, int32(n.ID))
	}
	add := func(sql string, keys ...string) error {
		rows, err := s.db.Query(ctx, sql, ids, time.Unix(start, 0), b)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var id int
			var t int64
			v := make([]*float64, len(keys))
			dst := []any{&id, &t}
			for i := range v {
				dst = append(dst, &v[i])
			}
			if err := rows.Scan(dst...); err != nil {
				return err
			}
			if i := (t - start) / b; i >= 0 && i < int64(len(ts)) {
				for k := range keys {
					idx[id].V[keys[k]][i] = v[k]
				}
			}
		}
		return rows.Err()
	}
	// 접속 실패로 비어 있는 행(pg_version = '')은 0 으로 그리지 않고 뺌. 잠금은 순간값이라 평균이 아니라 최댓값
	err = add(`SELECT db_id, floor(extract(epoch FROM collected_at) / $3)::bigint * $3, avg(nullif(cpu_usage_pct, 0) )::float8,
		avg(nullif(mem_usage_pct, 0))::float8, avg(active_sessions)::float8, avg(total_sessions)::float8, max(lock_count)::float8,
		avg(wal_size_bytes)::float8, avg(disk_read_kbs)::float8, avg(disk_write_kbs)::float8
		FROM pgmon.snap_server_info WHERE db_id = ANY($1) AND collected_at >= $2 AND pg_version <> '' GROUP BY 1, 2`,
		"cpu", "mem", "active", "total", "lock", "wal", "dr", "dw")
	if err == nil {
		err = add(`SELECT db_id, floor(extract(epoch FROM collected_at) / $3)::bigint * $3, max(replay_lag_sec)::float8
			FROM pgmon.snap_replication WHERE db_id = ANY($1) AND collected_at >= $2 AND node_role = 'standby' GROUP BY 1, 2`, "lag")
	}
	return
}
