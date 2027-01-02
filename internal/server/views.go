// SPDX-License-Identifier: MIT
// Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub

package server

import (
	"context"
	"encoding/csv"
	"fmt"
	"strconv"
	"time"
)

// kind 는 값을 어떻게 보여 줄지
type kind int

const (
	kText kind = iota
	kNum
	kDec
	kBytes
	kPct // 높을수록 나쁨
	kHit // 낮을수록 나쁨 (캐시 적중률)
	kMs
	kSec
	kTime
	kQuery
	kState
	kSev
	kBool
)

type col struct {
	Head string
	Kind kind
}

// view 는 표 화면 하나. SQL 인자: $1 db_id, $2 시작 시각, $3 묶는 간격(초), 기간이 있으면 $4 끝 시각
type view struct {
	Key, Title, Note, Empty string
	Cols                    []col
	SQL                     string
	Ranged                  bool   // 기간 선택이 있음 (리포트)
	Chart                   string // 첫 열(시각)과 이 열 번호들로 그래프. 예: "1,2"
	Unit                    string
}

// 마지막 수집분만. 그 메트릭이 꺼졌거나 오래됐으면 비어 보이게 (옛 값을 지금 값처럼 보이지 않게)
func latest(table, metric string) string {
	return fmt.Sprintf(`x.db_id = $1 AND x.collected_at = (SELECT max(collected_at) FROM pgmon.%s WHERE db_id = $1)
	AND x.collected_at > now() - make_interval(secs => greatest(3 * coalesce((SELECT interval_sec FROM pgmon.collection_config WHERE db_id = $1 AND metric_name = '%s'), 60), 90))
	AND $2::timestamptz IS NOT NULL AND $3::bigint > 0`, table, metric)
}

const inRange = `x.db_id = $1 AND x.collected_at >= $2 AND x.collected_at < $4`
const bucketT = `to_timestamp(floor(extract(epoch FROM x.collected_at) / $3) * $3)`

// 메뉴 순서는 CLI 와 같음 (docs 의 화면 표)
var views = []view{
	{Key: "vacuum", Title: "테이블별 vacuum", Note: "dead 비율이 높은 순서, 상위 100개", Empty: "수집한 vacuum 정보가 없습니다.",
		Cols: []col{{"테이블", kText}, {"dead 비율", kPct}, {"dead 행", kNum}, {"live 행", kNum}, {"마지막 autovacuum", kTime}, {"마지막 vacuum", kTime}, {"마지막 analyze", kTime}, {"auto 횟수", kNum}, {"실행 중", kBool}},
		SQL: `SELECT schemaname || '.' || tablename, dead_ratio_pct::float8, n_dead_tup, n_live_tup, last_autovacuum, last_vacuum, last_analyze, autovacuum_count, is_running
			FROM pgmon.snap_vacuum x WHERE ` + latest("snap_vacuum", "vacuum") + ` ORDER BY is_running DESC, dead_ratio_pct DESC NULLS LAST, n_dead_tup DESC`},
	{Key: "tables", Title: "테이블", Note: "전체 크기가 큰 순서, 상위 100개", Empty: "수집한 테이블 정보가 없습니다. 수집 주기(기본 5분)를 기다려 주세요.",
		Cols: []col{{"테이블", kText}, {"전체", kBytes}, {"테이블", kBytes}, {"인덱스", kBytes}, {"Seq scan", kNum}, {"Index scan", kNum}, {"live 행", kNum}, {"dead 행", kNum}},
		SQL: `SELECT schemaname || '.' || tablename, total_size_bytes, table_size_bytes, index_size_bytes, seq_scan, idx_scan, n_live_tup, n_dead_tup
			FROM pgmon.snap_table x WHERE ` + latest("snap_table", "object") + ` ORDER BY total_size_bytes DESC NULLS LAST`},
	{Key: "indexes", Title: "인덱스", Note: "크기가 큰 순서, 상위 200개", Empty: "수집한 인덱스 정보가 없습니다. 수집 주기(기본 5분)를 기다려 주세요.",
		Cols: []col{{"인덱스", kText}, {"테이블", kText}, {"크기", kBytes}, {"Scan", kNum}, {"읽은 행", kNum}, {"Unique", kBool}, {"Primary", kBool}},
		SQL: `SELECT indexname, schemaname || '.' || tablename, index_size_bytes, idx_scan, idx_tup_read, is_unique, is_primary
			FROM pgmon.snap_index x WHERE ` + latest("snap_index", "object") + ` ORDER BY index_size_bytes DESC NULLS LAST`},
	{Key: "unused", Title: "미사용 인덱스", Note: "통계를 초기화한 뒤 한 번도 안 쓰인 1MB 이상 인덱스 (Primary, Unique 제외). 지우기 전에 standby 에서도 안 쓰는지 확인하세요", Empty: "미사용 인덱스가 없습니다.",
		Cols: []col{{"인덱스", kText}, {"테이블", kText}, {"크기", kBytes}},
		SQL: `SELECT indexname, schemaname || '.' || tablename, index_size_bytes FROM pgmon.snap_index x WHERE ` + latest("snap_index", "object") + `
			AND idx_scan = 0 AND NOT is_unique AND NOT is_primary AND index_size_bytes > 1048576 ORDER BY index_size_bytes DESC`},
	{Key: "repl", Title: "복제 연결", Empty: "복제 연결이 없습니다.",
		Cols: []col{{"기준", kText}, {"상대", kText}, {"이름", kText}, {"상태", kState}, {"동기", kText}, {"지연", kSec}, {"밀린 WAL", kBytes}, {"Replay LSN", kText}},
		SQL: `SELECT node_role, coalesce(client_addr, ''), coalesce(application_name, ''), coalesce(state, ''), coalesce(sync_state, ''), replay_lag_sec::float8, lag_bytes, coalesce(replay_lsn, '')
			FROM pgmon.snap_replication x WHERE ` + latest("snap_replication", "replication") + ` ORDER BY application_name`},
	{Key: "slots", Title: "복제 슬롯", Note: "inactive 슬롯은 WAL 을 계속 붙잡아 디스크가 찰 수 있습니다", Empty: "복제 슬롯이 없습니다.",
		Cols: []col{{"슬롯", kText}, {"종류", kText}, {"Active", kBool}, {"붙잡은 WAL", kBytes}, {"wal_status", kText}},
		SQL:  `SELECT slot_name, slot_type, active, retained_bytes, coalesce(wal_status, '') FROM pgmon.snap_repl_slot x WHERE ` + latest("snap_repl_slot", "replication") + ` ORDER BY retained_bytes DESC NULLS LAST`},
	{Key: "history", Title: "알림 이력", Note: "최근 200건", Empty: "알림 이력이 없습니다.",
		Cols: []col{{"발생", kTime}, {"해소", kTime}, {"등급", kSev}, {"항목", kText}, {"값", kDec}, {"임계값", kDec}, {"내용", kText}},
		SQL: `SELECT fired_at, resolved_at, severity, metric_name, current_value::float8, threshold::float8, message FROM pgmon.alert_history
			WHERE db_id = $1 AND $2::timestamptz IS NOT NULL AND $3::bigint > 0 ORDER BY fired_at DESC LIMIT 200`},

	// 리포트 9개
	{Key: "r-summary", Title: "요약", Ranged: true, Cols: []col{{"항목", kText}, {"평균", kDec}, {"최대", kDec}, {"최소", kDec}},
		SQL: `SELECT v.name, avg(v.v)::float8, max(v.v)::float8, min(v.v)::float8 FROM pgmon.snap_server_info x,
			LATERAL (VALUES (1, 'CPU (%)', nullif(cpu_usage_pct, 0)), (2, '메모리 (%)', nullif(mem_usage_pct, 0)), (3, 'Swap (%)', swap_usage_pct), (4, '전체 세션', total_sessions), (5, '활성 세션', active_sessions),
			(6, 'Idle in transaction', idle_in_tx_sessions), (7, '5분 넘은 세션', long_sessions), (8, '잠금 대기', lock_count), (9, 'WAL (MB)', round(wal_size_bytes / 1048576.0, 1)), (10, 'Dead 행', dead_tuples_total)) v(o, name, v)
			WHERE ` + inRange + ` AND pg_version <> '' AND $3::bigint > 0 GROUP BY v.o, v.name ORDER BY v.o`},
	{Key: "r-cpu", Title: "CPU / 메모리", Ranged: true, Chart: "1,3", Unit: "%", Cols: []col{{"시각", kTime}, {"CPU 평균", kPct}, {"CPU 최대", kPct}, {"메모리 평균", kPct}, {"메모리 최대", kPct}, {"Swap 최대", kPct}},
		SQL: `SELECT ` + bucketT + `, avg(cpu_usage_pct)::float8, max(cpu_usage_pct)::float8, avg(mem_usage_pct)::float8, max(mem_usage_pct)::float8, max(swap_usage_pct)::float8
			FROM pgmon.snap_server_info x WHERE ` + inRange + ` AND pg_version <> '' GROUP BY 1 ORDER BY 1 DESC`},
	{Key: "r-session", Title: "세션", Ranged: true, Chart: "1,2", Cols: []col{{"시각", kTime}, {"전체 평균", kDec}, {"활성 평균", kDec}, {"활성 최대", kNum}, {"Idle in tx 최대", kNum}, {"5분 초과 최대", kNum}},
		SQL: `SELECT ` + bucketT + `, avg(total_sessions)::float8, avg(active_sessions)::float8, max(active_sessions), max(idle_in_tx_sessions), max(long_sessions)
			FROM pgmon.snap_server_info x WHERE ` + inRange + ` AND pg_version <> '' GROUP BY 1 ORDER BY 1 DESC`},
	{Key: "r-lock", Title: "잠금", Ranged: true, Note: "최근 500건", Cols: []col{{"시각", kTime}, {"막은 PID", kText}, {"막은 유저", kText}, {"막은 쿼리", kQuery}, {"기다린 PID", kText}, {"기다린 유저", kText}, {"기다린 쿼리", kQuery}, {"대기", kSec}},
		SQL: `SELECT collected_at, blocking_pid::text, blocking_user, blocking_query, blocked_pid::text, blocked_user, blocked_query, blocked_duration_sec::float8
			FROM pgmon.snap_lock x WHERE ` + inRange + ` AND $3::bigint > 0 ORDER BY collected_at DESC LIMIT 500`},
	{Key: "r-vacuum", Title: "vacuum", Ranged: true, Cols: []col{{"테이블", kText}, {"dead 비율 최대", kPct}, {"dead 행 최대", kNum}, {"마지막 autovacuum", kTime}, {"마지막 vacuum", kTime}},
		SQL: `SELECT schemaname || '.' || tablename, max(dead_ratio_pct)::float8, max(n_dead_tup), max(last_autovacuum), max(last_vacuum)
			FROM pgmon.snap_vacuum x WHERE ` + inRange + ` AND $3::bigint > 0 GROUP BY 1 ORDER BY 2 DESC NULLS LAST LIMIT 100`},
	{Key: "r-repl", Title: "복제 지연", Ranged: true, Chart: "1", Unit: "초", Cols: []col{{"시각", kTime}, {"지연 최대", kSec}, {"밀린 WAL 최대", kBytes}},
		SQL: `SELECT ` + bucketT + `, max(replay_lag_sec)::float8, max(lag_bytes) FROM pgmon.snap_replication x WHERE ` + inRange + ` GROUP BY 1 ORDER BY 1 DESC`},
	{Key: "r-growth", Title: "크기 증가", Ranged: true, Note: "기간의 첫 수집과 마지막 수집 비교, 많이 늘어난 순서", Cols: []col{{"테이블", kText}, {"늘어난 크기", kBytes}, {"처음", kBytes}, {"마지막", kBytes}, {"늘어난 행", kNum}},
		SQL: `SELECT t, l - f, f, l, lr - fr FROM (SELECT schemaname || '.' || tablename AS t, (array_agg(total_size_bytes ORDER BY collected_at))[1] AS f, (array_agg(total_size_bytes ORDER BY collected_at DESC))[1] AS l,
			(array_agg(n_live_tup ORDER BY collected_at))[1] AS fr, (array_agg(n_live_tup ORDER BY collected_at DESC))[1] AS lr
			FROM pgmon.snap_table x WHERE ` + inRange + ` AND $3::bigint > 0 GROUP BY 1) g ORDER BY l - f DESC NULLS LAST LIMIT 30`},
	{Key: "r-statement", Title: "statement", Ranged: true, Note: "평균 실행 시간이 긴 순서, 상위 20개", Cols: []col{{"평균", kMs}, {"최대", kMs}, {"누적 호출", kNum}, {"캐시 적중", kHit}, {"쿼리", kQuery}},
		SQL: `SELECT avg(mean_exec_ms)::float8, max(max_exec_ms)::float8, max(calls), avg(blk_hit_pct)::float8, max(query)
			FROM pgmon.snap_statement x WHERE ` + inRange + ` AND $3::bigint > 0 GROUP BY queryid ORDER BY 1 DESC NULLS LAST LIMIT 20`},
	{Key: "r-alert", Title: "알림", Ranged: true, Cols: []col{{"시각", kTime}, {"주의", kNum}, {"심각", kNum}},
		SQL: `SELECT to_timestamp(floor(extract(epoch FROM fired_at) / $3) * $3), count(*) FILTER (WHERE severity = 'WARN'), count(*) FILTER (WHERE severity = 'CRIT')
			FROM pgmon.alert_history WHERE db_id = $1 AND fired_at >= $2 AND fired_at < $4 GROUP BY 1 ORDER BY 1 DESC`},
}

func findView(key string) *view {
	for i := range views {
		if views[i].Key == key {
			return &views[i]
		}
	}
	return nil
}

type table struct {
	View *view
	Rows [][]any
}

func (s *Server) runView(ctx context.Context, v *view, db int, r ranged) (*table, error) {
	args := []any{db, r.From, int64(r.bucket(60))}
	if v.Ranged {
		args = append(args, r.To)
	}
	rows, err := s.db.Query(ctx, v.SQL, args...)
	if err != nil {
		return nil, fmt.Errorf("view %s: %w", v.Key, err)
	}
	defer rows.Close()
	t := &table{View: v}
	for rows.Next() {
		x, err := rows.Values()
		if err != nil {
			return nil, err
		}
		t.Rows = append(t.Rows, x)
	}
	return t, rows.Err()
}

func (s *Server) writeCSV(q *req, t *table, name string) error {
	h := q.w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="pgmonhub_%d_%s.csv"`, q.node.ID, name))
	q.w.Write([]byte("\ufeff")) // 엑셀에서 한글이 깨지지 않게
	c := csv.NewWriter(q.w)
	head := make([]string, len(t.View.Cols))
	for i, x := range t.View.Cols {
		head[i] = x.Head
	}
	c.Write(head)
	for _, r := range t.Rows {
		out := make([]string, len(r))
		for i, v := range r {
			out[i] = csvCell(v)
		}
		c.Write(out)
	}
	c.Flush()
	return nil
}

func csvCell(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case time.Time:
		return x.Local().Format("2006-01-02 15:04:05")
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case string:
		// 대상 DB 가 정한 이름이나 쿼리가 엑셀에서 수식으로 실행되지 않게
		if x != "" && (x[0] == '=' || x[0] == '+' || x[0] == '-' || x[0] == '@' || x[0] == '\t' || x[0] == '\r') {
			return "'" + x
		}
		return x
	}
	return fmt.Sprint(v)
}
