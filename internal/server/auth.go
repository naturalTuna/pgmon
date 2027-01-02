// SPDX-License-Identifier: MIT
// Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub

package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"golang.org/x/crypto/argon2"
)

const (
	argonTime, argonMem, argonPar = 2, 19 * 1024, 1 // OWASP 권장 최소값 (19 MiB, 2회)
	minPassword                   = 10
	maxFailed                     = 5
	lockMinutes                   = 10
	cookieName                    = "__Host-pgmonhub"
)

var errLogin = errors.New("로그인 이름이나 비밀번호가 맞지 않습니다. 여러 번 틀리면 잠시 잠깁니다.")

// 로그인 시도가 몰려도 메모리를 다 쓰지 않게 동시에 계산하는 수를 제한
var hashSlots = make(chan struct{}, 4)

func argonKey(pw string, salt []byte, t, m uint32, p uint8) []byte {
	hashSlots <- struct{}{}
	defer func() { <-hashSlots }()
	return argon2.IDKey([]byte(pw), salt, t, m, p, 32)
}

func hashPassword(pw string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	b := base64.RawStdEncoding.EncodeToString
	return fmt.Sprintf("$argon2id$v=19$m=%d,t=%d,p=%d$%s$%s", argonMem, argonTime, argonPar, b(salt), b(argonKey(pw, salt, argonTime, argonMem, argonPar)))
}

func checkPassword(hash, pw string) bool {
	var m, t uint32
	var p uint8
	f := strings.Split(hash, "$")
	if len(f) != 6 || f[1] != "argon2id" {
		return false
	}
	if _, err := fmt.Sscanf(f[3], "m=%d,t=%d,p=%d", &m, &t, &p); err != nil {
		return false
	}
	salt, e1 := base64.RawStdEncoding.DecodeString(f[4])
	want, e2 := base64.RawStdEncoding.DecodeString(f[5])
	return e1 == nil && e2 == nil && subtle.ConstantTimeCompare(argonKey(pw, salt, t, m, p), want) == 1
}

var dummyHash = hashPassword("없는 계정도 같은 시간이 걸리게")

func validPassword(login, pw string) error {
	switch {
	case utf8.RuneCountInString(pw) < minPassword:
		return fmt.Errorf("비밀번호는 %d자 이상이어야 합니다", minPassword)
	case len(pw) > 256:
		return errors.New("비밀번호가 너무 깁니다")
	case strings.Contains(strings.ToLower(pw), strings.ToLower(login)):
		return errors.New("비밀번호에 로그인 이름을 넣을 수 없습니다")
	}
	return nil
}

type User struct {
	ID         int
	Login      string
	Admin      bool
	MustChange bool
	CSRF       string
	tokenHash  []byte
}

func randToken() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func (s *Server) login(ctx context.Context, login, pw, ip string) (token string, err error) {
	var id, failed int
	var hash string
	var active, locked bool
	err = s.db.QueryRow(ctx, `SELECT user_id, pw_hash, active, coalesce(locked_until > now(), false), failed_count
		FROM pgmon_app.app_user WHERE lower(login) = lower($1)`, login).Scan(&id, &hash, &active, &locked, &failed)
	if errors.Is(err, pgx.ErrNoRows) {
		checkPassword(dummyHash, pw)
		s.audit(ctx, "-", ip, "login_failed", "unknown user") // 이름 칸에 비밀번호를 잘못 친 경우가 있어 입력값은 남기지 않음
		return "", errLogin
	} else if err != nil {
		return "", err
	}
	// 잠긴 계정도 같은 계산을 하고 같은 문구를 보여 준다 (계정이 있는지 알 수 없게)
	good := checkPassword(hash, pw)
	if !good || !active || locked {
		if !locked && !good {
			_, err = s.db.Exec(ctx, `UPDATE pgmon_app.app_user SET
				failed_count = CASE WHEN failed_count + 1 >= $2 THEN 0 ELSE failed_count + 1 END,
				locked_until = CASE WHEN failed_count + 1 >= $2 THEN now() + make_interval(mins => $3) ELSE locked_until END
				WHERE user_id = $1`, id, maxFailed, lockMinutes)
			if err != nil {
				return "", err
			}
		}
		s.audit(ctx, login, ip, "login_failed", fmt.Sprintf("locked=%v active=%v", locked, active))
		return "", errLogin
	}
	token = randToken()
	h := sha256.Sum256([]byte(token))
	err = pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `UPDATE pgmon_app.app_user SET failed_count = 0, locked_until = NULL, last_login_at = now() WHERE user_id = $1`, id); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `DELETE FROM pgmon_app.app_session WHERE expires_at < now()`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO pgmon_app.app_session (token_hash, user_id, csrf, expires_at) VALUES ($1, $2, $3, now() + make_interval(hours => $4))`,
			h[:], id, randToken(), s.cfg.SessionHours)
		return err
	})
	if err == nil {
		s.audit(ctx, login, ip, "login", "")
	}
	return token, err
}

// currentUser 는 로그인하지 않았으면 nil
func (s *Server) currentUser(r *http.Request) (*User, error) {
	c, err := r.Cookie(cookieName)
	if err != nil || c.Value == "" {
		return nil, nil
	}
	h := sha256.Sum256([]byte(c.Value))
	u := &User{tokenHash: h[:]}
	err = s.db.QueryRow(r.Context(), `SELECT u.user_id, u.login, u.is_admin, u.must_change, s.csrf
		FROM pgmon_app.app_session s JOIN pgmon_app.app_user u USING (user_id)
		WHERE s.token_hash = $1 AND s.expires_at > now() AND u.active`, h[:]).Scan(&u.ID, &u.Login, &u.Admin, &u.MustChange, &u.CSRF)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return u, err
}

func (s *Server) setCookie(w http.ResponseWriter, v string) {
	c := &http.Cookie{Name: cookieName, Value: v, Path: "/", Secure: true, HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: s.cfg.SessionHours * 3600}
	if v == "" {
		c.MaxAge = -1
	}
	http.SetCookie(w, c)
}

// 감사 기록. 실패해도 하던 일은 막지 않고 서버 로그에 남김
func (s *Server) audit(ctx context.Context, login, ip, action, detail string) {
	cut := func(v string, n int) string {
		v = strings.ToValidUTF8(strings.ReplaceAll(v, "\x00", ""), "?")
		if r := []rune(v); len(r) > n {
			return string(r[:n])
		}
		return v
	}
	c, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	if _, err := s.db.Exec(c, `INSERT INTO pgmon_app.audit_log (login, ip, action, detail) VALUES ($1, $2, $3, $4)`, cut(login, 64), ip, action, cut(detail, 2000)); err != nil {
		s.log.Error("audit write failed", "action", action, "err", err)
	}
}
