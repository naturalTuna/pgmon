// SPDX-License-Identifier: MIT
// Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub

package server

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func maxBody(q *req) io.ReadCloser { return http.MaxBytesReader(q.w, q.r.Body, 64<<10) }

func unique(err error) bool {
	var p *pgconn.PgError
	return errors.As(err, &p) && p.Code == "23505"
}

type clusterRow struct {
	ID        int
	Name, Grp string
}

func (s *Server) clusterNames(q *req) (out []clusterRow, err error) {
	rows, err := s.db.Query(q.ctx, `SELECT cluster_id, name, grp FROM pgmon_app.cluster ORDER BY name`)
	if err != nil {
		return nil, err
	}
	var c clusterRow
	_, err = pgx.ForEachRow(rows, []any{&c.ID, &c.Name, &c.Grp}, func() error { out = append(out, c); return nil })
	return
}

func (s *Server) adminClusters(q *req) error {
	cs, err := s.clusterNames(q)
	if err != nil {
		return err
	}
	type db struct {
		ID         int
		Name, Addr string
		Cluster    int
		Kill       bool
	}
	var dbs []db
	var d db
	rows, err := s.db.Query(q.ctx, `SELECT r.db_id, r.nickname, r.host || ':' || r.port || '/' || r.dbname, coalesce(m.cluster_id, 0), r.allow_session_kill
		FROM pgmon.registered_db r LEFT JOIN pgmon_app.cluster_member m USING (db_id) WHERE r.active ORDER BY m.cluster_id NULLS FIRST, r.nickname`)
	if err != nil {
		return err
	}
	if _, err = pgx.ForEachRow(rows, []any{&d.ID, &d.Name, &d.Addr, &d.Cluster, &d.Kill}, func() error { dbs = append(dbs, d); return nil }); err != nil {
		return err
	}
	return s.render(q, 200, "admin-clusters", "클러스터 관리", m{"Clusters": cs, "DBs": dbs})
}

func label(v string) (string, error) {
	v = strings.TrimSpace(v)
	if v == "" || utf8.RuneCountInString(v) > 64 || strings.ContainsFunc(v, func(r rune) bool { return r < 32 }) {
		return "", fail(400, "이름은 1자에서 64자까지 쓸 수 있습니다.")
	}
	return v, nil
}

func (s *Server) adminClustersPost(q *req) error {
	f := q.r.PostFormValue
	id, _ := strconv.Atoi(f("id"))
	grp := strings.TrimSpace(f("grp"))
	if utf8.RuneCountInString(grp) > 64 {
		return fail(400, "그룹 이름은 64자까지 쓸 수 있습니다.")
	}
	var err error
	var detail string
	switch f("do") {
	case "create", "update":
		name, e := label(f("name"))
		if e != nil {
			return e
		}
		if f("do") == "create" {
			_, err = s.db.Exec(q.ctx, `INSERT INTO pgmon_app.cluster (name, grp) VALUES ($1, $2)`, name, grp)
		} else {
			_, err = s.db.Exec(q.ctx, `UPDATE pgmon_app.cluster SET name = $2, grp = $3 WHERE cluster_id = $1`, id, name, grp)
		}
		if unique(err) {
			return fail(409, "같은 이름의 클러스터가 있습니다.")
		}
		detail = fmt.Sprintf("id=%d name=%s grp=%s", id, name, grp)
	case "delete": // 배정과 권한만 지워지고 DB 등록과 수집 데이터는 남음
		_, err = s.db.Exec(q.ctx, `DELETE FROM pgmon_app.cluster WHERE cluster_id = $1`, id)
		detail = fmt.Sprintf("id=%d", id)
	case "assign":
		db, _ := strconv.Atoi(f("db"))
		if id == 0 {
			_, err = s.db.Exec(q.ctx, `DELETE FROM pgmon_app.cluster_member WHERE db_id = $1`, db)
		} else {
			_, err = s.db.Exec(q.ctx, `INSERT INTO pgmon_app.cluster_member (db_id, cluster_id) VALUES ($1, $2) ON CONFLICT (db_id) DO UPDATE SET cluster_id = EXCLUDED.cluster_id`, db, id)
		}
		detail = fmt.Sprintf("db=%d cluster=%d", db, id)
	case "kill":
		db, _ := strconv.Atoi(f("db"))
		_, err = s.db.Exec(q.ctx, `UPDATE pgmon.registered_db SET allow_session_kill = $2 WHERE db_id = $1`, db, f("on") != "")
		detail = fmt.Sprintf("db=%d on=%v", db, f("on") != "")
	default:
		return fail(400, "모르는 동작입니다.")
	}
	if err != nil {
		return err
	}
	s.note(q, "cluster_"+f("do"), "%s", detail)
	return q.redirect("/admin/clusters")
}

type userRow struct {
	ID                  int
	Login               string
	Admin, Active, Must bool
	Locked              bool
	Last                *time.Time
	Roles               map[int]string
}

func (s *Server) adminUsers(q *req) error {
	cs, err := s.clusterNames(q)
	if err != nil {
		return err
	}
	var us []*userRow
	by := map[int]*userRow{}
	rows, err := s.db.Query(q.ctx, `SELECT user_id, login, is_admin, active, must_change, coalesce(locked_until > now(), false), last_login_at FROM pgmon_app.app_user ORDER BY active DESC, login`)
	if err != nil {
		return err
	}
	var u userRow
	if _, err = pgx.ForEachRow(rows, []any{&u.ID, &u.Login, &u.Admin, &u.Active, &u.Must, &u.Locked, &u.Last}, func() error {
		x := u
		x.Roles = map[int]string{}
		us, by[x.ID] = append(us, &x), &x
		return nil
	}); err != nil {
		return err
	}
	rows, err = s.db.Query(q.ctx, `SELECT user_id, cluster_id, role FROM pgmon_app.user_cluster_role`)
	if err != nil {
		return err
	}
	var uid, cid int
	var role string
	if _, err = pgx.ForEachRow(rows, []any{&uid, &cid, &role}, func() error { by[uid].Roles[cid] = role; return nil }); err != nil {
		return err
	}
	return s.render(q, 200, "admin-users", "유저와 권한", m{"Users": us, "Clusters": cs})
}

var loginRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._@-]{1,63}$`)

func (s *Server) adminUsersPost(q *req) error {
	f := q.r.PostFormValue
	id, _ := strconv.Atoi(f("id"))
	if f("do") == "create" {
		login := strings.TrimSpace(f("login"))
		if !loginRe.MatchString(login) {
			return fail(400, "로그인 이름은 영문, 숫자, . _ @ - 로 2자에서 64자까지 쓸 수 있습니다.")
		}
		if err := validPassword(login, f("password")); err != nil {
			return fail(400, err.Error()+".")
		}
		_, err := s.db.Exec(q.ctx, `INSERT INTO pgmon_app.app_user (login, pw_hash, is_admin) VALUES ($1, $2, $3)`, login, hashPassword(f("password")), f("admin") != "")
		if unique(err) {
			return fail(409, "같은 로그인 이름이 있습니다.")
		} else if err != nil {
			return err
		}
		s.note(q, "user_create", "login=%s admin=%v", login, f("admin") != "")
		return q.redirect("/admin/users")
	}
	var login string
	err := pgx.BeginFunc(q.ctx, s.db, func(tx pgx.Tx) error {
		// 관리자 수를 세는 동안 다른 요청이 바꾸지 못하게 관리자 행을 잠금
		if _, err := tx.Exec(q.ctx, `SELECT 1 FROM pgmon_app.app_user WHERE is_admin ORDER BY user_id FOR UPDATE`); err != nil {
			return err
		}
		if err := tx.QueryRow(q.ctx, `SELECT login FROM pgmon_app.app_user WHERE user_id = $1`, id).Scan(&login); errors.Is(err, pgx.ErrNoRows) {
			return fail(400, "없는 유저입니다.")
		} else if err != nil {
			return err
		}
		exec := func(sql string, a ...any) error { _, err := tx.Exec(q.ctx, sql, a...); return err }
		dropSessions := func() error { return exec(`DELETE FROM pgmon_app.app_session WHERE user_id = $1`, id) }
		var err error
		switch f("do") {
		case "password": // 관리자가 정한 임시 비밀번호. 다음 로그인 때 바꿔야 함
			if e := validPassword(login, f("password")); e != nil {
				return fail(400, e.Error()+".")
			}
			err = exec(`UPDATE pgmon_app.app_user SET pw_hash = $2, must_change = true, failed_count = 0, locked_until = NULL WHERE user_id = $1`, id, hashPassword(f("password")))
			err = errors.Join(err, dropSessions())
		case "active":
			err = exec(`UPDATE pgmon_app.app_user SET active = $2, failed_count = 0, locked_until = NULL WHERE user_id = $1`, id, f("on") != "")
			err = errors.Join(err, dropSessions())
		case "admin":
			err = exec(`UPDATE pgmon_app.app_user SET is_admin = $2 WHERE user_id = $1`, id, f("on") != "")
		case "delete":
			err = exec(`DELETE FROM pgmon_app.app_user WHERE user_id = $1`, id)
		case "role":
			cid, _ := strconv.Atoi(f("cluster"))
			switch f("role") {
			case "":
				err = exec(`DELETE FROM pgmon_app.user_cluster_role WHERE user_id = $1 AND cluster_id = $2`, id, cid)
			case "viewer", "operator":
				err = exec(`INSERT INTO pgmon_app.user_cluster_role (user_id, cluster_id, role) VALUES ($1, $2, $3) ON CONFLICT (user_id, cluster_id) DO UPDATE SET role = EXCLUDED.role`, id, cid, f("role"))
			default:
				return fail(400, "모르는 역할입니다.")
			}
		default:
			return fail(400, "모르는 동작입니다.")
		}
		if err != nil {
			return err
		}
		var admins int
		if err := tx.QueryRow(q.ctx, `SELECT count(*) FROM pgmon_app.app_user WHERE is_admin AND active`).Scan(&admins); err != nil {
			return err
		}
		if admins == 0 {
			return fail(409, "마지막 관리자는 삭제하거나 끄거나 강등할 수 없습니다.")
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.note(q, "user_"+f("do"), "login=%s on=%s cluster=%s role=%s", login, f("on"), f("cluster"), f("role"))
	return q.redirect("/admin/users")
}

func (s *Server) adminAudit(q *req) error {
	type row struct {
		At                        time.Time
		Login, IP, Action, Detail string
	}
	var out []row
	var x row
	rows, err := s.db.Query(q.ctx, `SELECT at, login, ip, action, detail FROM pgmon_app.audit_log ORDER BY at DESC LIMIT 300`)
	if err != nil {
		return err
	}
	if _, err = pgx.ForEachRow(rows, []any{&x.At, &x.Login, &x.IP, &x.Action, &x.Detail}, func() error { out = append(out, x); return nil }); err != nil {
		return err
	}
	return s.render(q, 200, "admin-audit", "감사 기록", m{"Rows": out})
}
