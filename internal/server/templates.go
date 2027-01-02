// SPDX-License-Identifier: MIT
// Copyright (c) 2026 naturalTuna — https://github.com/naturalTuna/pgmonhub

package server

import (
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

//go:embed web
var webFS embed.FS

func staticHandler() http.Handler {
	sub, _ := fs.Sub(webFS, "web")
	h := http.FileServerFS(sub)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-cache")
		h.ServeHTTP(w, r)
	})
}

func toF(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case *float64:
		if x == nil {
			return 0, false
		}
		return *x, true
	case int:
		return float64(x), true
	case int16:
		return float64(x), true
	case int32:
		return float64(x), true
	case int64:
		return float64(x), true
	}
	return 0, false
}

func comma(v any) string {
	f, ok := toF(v)
	if !ok {
		return ""
	}
	s := strconv.FormatInt(int64(math.Abs(math.Round(f))), 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	if f <= -0.5 {
		s = "-" + s
	}
	return s
}

func dec(v any) string {
	f, ok := toF(v)
	if !ok {
		return ""
	}
	if a := math.Abs(f); a >= 100 || f == math.Trunc(f) {
		return comma(f)
	} else if a < 1 {
		return strconv.FormatFloat(f, 'f', 2, 64)
	}
	return strconv.FormatFloat(f, 'f', 1, 64)
}

func size(v any) string {
	f, ok := toF(v)
	if !ok {
		return ""
	}
	u := []string{"B", "kB", "MB", "GB", "TB", "PB"}
	i := 0
	for math.Abs(f) >= 1024 && i < len(u)-1 {
		f, i = f/1024, i+1
	}
	if i == 0 {
		return comma(f) + " B"
	}
	return strconv.FormatFloat(f, 'f', 1, 64) + " " + u[i]
}

func millis(v any) string {
	f, ok := toF(v)
	switch {
	case !ok:
		return ""
	case f >= 60000:
		return secs(f / 1000)
	case f >= 1000:
		return strconv.FormatFloat(f/1000, 'f', 2, 64) + "초"
	case f >= 10:
		return strconv.FormatFloat(f, 'f', 0, 64) + "ms"
	}
	return strconv.FormatFloat(f, 'f', 2, 64) + "ms"
}

func secs(v any) string {
	f, ok := toF(v)
	if !ok {
		return ""
	}
	n := int64(f)
	switch {
	case f < 10 && f != math.Trunc(f):
		return strconv.FormatFloat(f, 'f', 1, 64) + "초"
	case n < 60:
		return fmt.Sprintf("%d초", n)
	case n < 3600:
		return fmt.Sprintf("%d분 %d초", n/60, n%60)
	case n < 86400:
		return fmt.Sprintf("%d시간 %d분", n/3600, n%3600/60)
	}
	return fmt.Sprintf("%d일 %d시간", n/86400, n%86400/3600)
}

func when(v any) string {
	switch t := v.(type) {
	case time.Time:
		return t.Local().Format("01-02 15:04:05")
	case *time.Time:
		if t != nil {
			return t.Local().Format("01-02 15:04:05")
		}
	}
	return ""
}

func ago(v any) string {
	t, ok := v.(*time.Time)
	if !ok || t == nil {
		return "없음"
	}
	return secs(math.Max(0, math.Trunc(time.Since(*t).Seconds()))) + " 전"
}

// 사용률 단계. 색만으로 구분하지 않도록 화면에는 숫자가 항상 같이 나옴
func grade(v any, warn, crit float64) string {
	f, _ := toF(v)
	if f >= crit {
		return "crit"
	} else if f >= warn {
		return "warn"
	}
	return "ok"
}

type cell struct{ Text, Class, Title string }

func cellOf(k kind, v any) cell {
	if v == nil {
		return cell{"–", "nil", ""}
	}
	switch k {
	case kNum:
		return cell{comma(v), "n", ""}
	case kDec:
		return cell{dec(v), "n", ""}
	case kBytes:
		return cell{size(v), "n", ""}
	case kPct:
		return cell{dec(v) + "%", "n", ""}
	case kHit:
		f, _ := toF(v)
		c := "n"
		if f < 70 {
			c = "n t-crit"
		} else if f < 90 {
			c = "n t-warn"
		}
		return cell{dec(v) + "%", c, ""}
	case kMs:
		return cell{millis(v), "n", ""}
	case kSec:
		return cell{secs(v), "n", ""}
	case kTime:
		return cell{when(v), "time", ""}
	case kBool:
		if v == true {
			return cell{"예", "", ""}
		}
		return cell{"–", "nil", ""}
	case kSev:
		if v == "CRIT" {
			return cell{"심각", "sev crit", ""}
		}
		return cell{"주의", "sev warn", ""}
	case kQuery:
		return cell{fmt.Sprint(v), "query", fmt.Sprint(v)}
	}
	return cell{fmt.Sprint(v), "", ""}
}

// 작은 그래프의 좌표 (100 x 24)
func sparkPoints(v []float64) string {
	hi := 1.0
	for _, x := range v {
		hi = math.Max(hi, x)
	}
	var b strings.Builder
	for i, x := range v {
		fmt.Fprintf(&b, "%.1f,%.1f ", float64(i)*100/float64(len(v)-1), 22-x/hi*20)
	}
	return b.String()
}

var stateNames = map[string]string{"crit": "심각", "warn": "주의", "stale": "연락 없음", "none": "수집 전", "ok": "정상", "empty": "비어 있음"}

func parseTemplates() *template.Template {
	return template.Must(template.New("").Funcs(template.FuncMap{
		"comma": comma, "dec": dec, "size": size, "ms": millis, "secs": secs, "when": when, "ago": ago, "grade": grade, "cell": cellOf, "spark": sparkPoints,
		"stateName": func(s string) string { return stateNames[s] },
		"isLabel":   func(r string) string { return map[string]string{"operator": "운영자", "viewer": "조회"}[r] },
		"meter":     func(v float64) float64 { return math.Round(math.Min(100, math.Max(0, v))*10) / 10 },
		"dict": func(kv ...any) map[string]any {
			out := map[string]any{}
			for i := 0; i+1 < len(kv); i += 2 {
				out[kv[i].(string)] = kv[i+1]
			}
			return out
		},
		// 지금 주소의 쿼리에서 값 하나만 바꾼 링크
		"link": func(q url.Values, k, v string) string {
			n := url.Values{}
			for a, b := range q {
				n[a] = b
			}
			if v == "" {
				n.Del(k)
			} else {
				n.Set(k, v)
			}
			if k == "range" {
				n.Del("from")
				n.Del("to")
			}
			return "?" + n.Encode()
		},
		"full": func(t time.Time) string { return t.Local().Format("2006-01-02 15:04:05") },
		// 지난 시각의 세션을 보다가 노드를 바꾸면 같은 시각을 이어서
		"atQuery": func(v any) template.URL {
			if o, _ := v.(*moment); o != nil {
				return template.URL(fmt.Sprintf("?at=%d", o.At.Unix()))
			}
			return ""
		},
		"day": func(t int64) string { return time.Unix(t, 0).Format("2006-01-02 15:04") },
		"numeric": func(k kind) bool {
			return k == kNum || k == kDec || k == kBytes || k == kPct || k == kHit || k == kMs || k == kSec
		},
		"lagClass": func(f float64) string { return grade(f, 30, 120) },
	}).ParseFS(webFS, "web/*.html"))
}
