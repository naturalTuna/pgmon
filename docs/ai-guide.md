# pgmonhub AI 안내서

> **사람에게**: 이 파일 하나를 ChatGPT, Claude, Gemini 등에 첨부하고 질문하세요. 이 파일만으로 답할 수 있게 적었습니다. 화면별 설명까지 필요하면 `docs/pgmonhub_가이드.txt` 도 같이 첨부하세요.
> 로그나 설정을 붙여 넣을 때는 **비밀번호, 서버 주소, 고객사 이름, 쿼리의 실제 값을 지우고** 넣으세요. `conf/pgmonhub.conf` 는 통째로 붙여 넣지 마세요. 비밀번호가 평문으로 들어 있습니다.
>
> 질문 예: "CPU 가 수집 불가로 나오는데 어떻게 해?" / "Slack 으로 알림 보내는 설정을 써 줘" / "버전을 올리는 순서를 알려줘"

여기부터는 AI 를 위한 내용입니다.

## 1. 답하는 규칙

1. 이 문서에 없는 명령, 키, 설정을 만들어 내지 않는다. 없으면 "이 문서에는 없다" 고 말한다.
2. pgmonhub 는 **터미널 화면과 웹 화면**이 있다. 웹 화면은 수집된 값을 보여 주고, 세션 종료는 관리자가 DB 마다 켰을 때만 웹에서 된다 (기본 꺼짐). Grafana 는 쓰지 않는다. 전용 agent 는 아직 없다 (계획만 있음).
3. 이름이 비슷한 다른 도구(pg_monitor 역할, pgwatch 등)와 섞지 않는다.
4. 운영 DB 에는 조회를 먼저 제시한다. 세션 종료(`k`), 통계 초기화(`r`), 수동 VACUUM(`m`) 은 DB 에 영향을 주는 키라고 알려 준다.
5. 대상 DB 계정은 superuser 가 아니라 `pg_monitor` 를 준 전용 계정을 권한다.
6. 사용자가 비밀번호를 붙여 넣으면 지우고 바꾸라고 알려 준다.

## 2. 사실

| 항목 | 값 |
|---|---|
| 이 문서의 버전 | pgmonhub 1.6.0 |
| 무엇 | `bash` 와 `psql` 로 동작하는 PostgreSQL 터미널 모니터링. 화면 + 수집 데몬 + 알림 |
| 대상 DB | PostgreSQL 13 ~ 19. 서버에 설치할 것 없음 |
| 저장소 DB | PostgreSQL 11 이상. DB 이름은 `pgmon` 고정 |
| 모니터링 서버 | bash 4.0 이상, `psql`, `bc`. webhook 은 `curl`, SSH 방식 OS 지표는 `ssh` |
| root | 필요 없음 |
| 수집 | DB 마다 collector 프로세스 1개. 화면을 꺼도 계속 |
| 기본 주기(초) | dashboard 30, session 15, statement 60, vacuum 120, object 300, lock 15, replication 15 |
| 보관 | 기본 15일. 하루 단위 파티션을 통째로 삭제 |
| 설정 | `conf/pgmonhub.conf` (권한 600, 비밀번호 평문), `conf/notify.conf` |
| 대상 DB 부하 제한 | 수집 쿼리는 잠금 3초 / 실행 30초 (`PGMONHUB_LOCK_TIMEOUT`, `PGMONHUB_STMT_TIMEOUT`) |
| 옛 이름 | pgmon (1.2.0 까지). 저장소 DB / 스키마 / 역할 이름은 지금도 `pgmon`, `pgmon_*`. 옛 명령(`pgmon.sh` 등), `conf/pgmon.conf`, `PGMON_*` 환경변수도 동작 |
| 라이선스 | MIT, https://github.com/naturalTuna/pgmonhub |

## 3. 명령

| 명령 | 하는 일 |
|---|---|
| `bash pgmonhub.sh` | 화면. 처음 실행하면 저장소 초기화와 대상 DB 등록 |
| `bash pgmonhub_ctl.sh status` | collector 상태 |
| `bash pgmonhub_ctl.sh start [닉네임\|all]` | 시작 |
| `bash pgmonhub_ctl.sh stop [닉네임\|all]` | 중지. watchdog 도 다시 띄우지 않음 |
| `bash pgmonhub_ctl.sh restart [닉네임\|all]` | 재시작. 알림 설정을 바꾼 뒤 필요 |
| `bash pgmonhub_ctl.sh watchdog` | 죽은 collector 재기동 (cron 이 부름) |
| `bash pgmonhub_ctl.sh cron-install` | 재부팅 자동 시작 + 5분마다 watchdog |
| `bash pgmonhub_ctl.sh cron-remove` | 위 등록 제거 |
| `bash pgmonhub_ctl.sh log <닉네임> [줄수]` | collector 로그 |
| `bash pgmonhub_ctl.sh upgrade [--from <옛 폴더>] [--superuser <계정>] [-y]` | 버전 올리기. 설정과 수집 데이터 유지 |
| `bash pgmonhub_check.sh [--alert-test] [--wait 초]` | 설치 / 수집 점검 리포트 (C1 ~ C7) |

화면 메뉴: 1 대시보드, 2 세션, 3 Statement, 4 Vacuum, 5 Object, 6 Alert, 7 설정, 8 Report, 9 복제. `q` 뒤로, `ESC` DB 선택.

화면별 키

| 화면 | 키 |
|---|---|
| 대시보드 | `r` 갱신 |
| 세션 | `f` 필터, `s` 정렬, `k` 세션 종료 |
| Statement | `s` 정렬, `d` 상세, `t` pgplanwise 로 튜닝, `r` pg_stat_statements **초기화** |
| Vacuum | `v` 뷰 전환, `m` 수동 VACUUM ANALYZE |
| Object | `t` 테이블, `i` 인덱스, `u` 미사용 인덱스, `b` bloat, `s` 정렬 |
| Alert | `a` 활성, `h` 이력, `c` 임계값, `r` 해소 처리, `e` 수정, `n` DB 전용 임계값 |
| 설정 | `e` 주기, `r` 보관일, `t` collector 시작 / 중지 |
| Report | `p` 기간, `v` 뷰, `x` CSV |

웹 화면 (선택). 주소는 `https://<모니터링 서버>:8443`

| 명령 | 하는 일 |
|---|---|
| `bash pgmonhub_ctl.sh server-setup [-listen :8443] [-admin 이름]` | 처음 설정. 저장소 superuser 비밀번호와 웹 관리자 비밀번호를 물음 |
| `bash pgmonhub_ctl.sh server-start` / `bash pgmonhub_ctl.sh server-stop` / `bash pgmonhub_ctl.sh server-restart` | 시작, 중지, 재시작 |
| `bash pgmonhub_ctl.sh server-status` | 상태 |
| `bash pgmonhub_ctl.sh server-reset-admin [관리자]` | 관리자 비밀번호를 잊었을 때 |

웹 역할은 관리자(전체), 운영자(배정된 클러스터에서 임계값 / 수집 주기 / 알림 해소 / 허용된 DB 의 세션 종료), 조회(보기만). 유저는 클러스터 단위로 배정한다. 5번 틀리면 10분 잠긴다. 인증서를 바꾸려면 `conf/certs/web.crt` 와 `web.key` 를 덮어쓴다 (재시작 불필요). 설정은 `conf/server.conf`, 로그는 `conf/server.log`.

## 4. 설치와 준비

```bash
sha256sum -c pgmonhub-X.Y.Z.tar.gz.sha256
tar -xzf pgmonhub-X.Y.Z.tar.gz && mv pgmonhub-X.Y.Z pgmonhub && cd pgmonhub
bash pgmonhub.sh                      # 저장소 DB 와 대상 DB 등록
bash pgmonhub_ctl.sh cron-install
bash pgmonhub_check.sh
```

대상 DB 에서

```sql
CREATE ROLE pgmon_monitor LOGIN PASSWORD '...';
GRANT pg_monitor TO pgmon_monitor;
CREATE EXTENSION IF NOT EXISTS pg_stat_statements;      -- shared_preload_libraries 등록과 재시작 필요
-- OS 지표를 DB 접속으로 읽을 때
GRANT pg_read_server_files TO pgmon_monitor;
GRANT EXECUTE ON FUNCTION pg_read_file(text) TO pgmon_monitor;
```

pg_hba.conf 에 모니터링 서버 주소를 허용하고 reload. `pg_read_server_files` 를 줄 수 없으면 모니터링 서버에서 대상 서버로 SSH 키를 교환하면 그 방식을 쓴다.

## 5. 알림

`cp conf/notify.conf.sample conf/notify.conf` 후 수정하고 `bash pgmonhub_ctl.sh restart`.

| 설정 | 내용 |
|---|---|
| `NOTIFY_CHANNELS` | `log`, `command`, `webhook` 쉼표로 여러 개 |
| `NOTIFY_MIN_SEVERITY` | `WARN` 또는 `CRIT` |
| `NOTIFY_ON_RESOLVE` | `true` 면 해소도 알림 |
| `NOTIFY_COMMAND` | 실행할 명령. 내용은 환경변수 `PGMONHUB_EVENT` `PGMONHUB_SEVERITY` `PGMONHUB_DB` `PGMONHUB_METRIC` `PGMONHUB_VALUE` `PGMONHUB_THRESHOLD` `PGMONHUB_MESSAGE` `PGMONHUB_HOST` |
| `NOTIFY_WEBHOOK_URL` | `{"text": "..."}` 를 POST (Slack / Teams 형식) |
| `NOTIFY_TIMEOUT` | 초 |

기본 임계값 (WARN / CRIT): `cpu_usage_pct` 70/90, `mem_usage_pct` 75/90, `swap_usage_pct` 50/80, `lock_count` 5/20, `idle_in_tx_sessions` 5/15, `long_sessions` 3/10, `dead_ratio_pct` 20/50, `replication_lag_sec` 30/120, `repl_slot_retained_mb` 1024/10240, `db_down_sec` 30/30 (DB 접속이 안 된 시간, 초).

## 6. 버전 올리기

저장소 DB 백업(`pg_dump -Fc pgmon`) → 새 폴더에 압축 해제 → `bash 새폴더/pgmonhub_ctl.sh upgrade --from 옛폴더` → `pgmonhub_check.sh` → 이상 없으면 옛 폴더 삭제. 옛 이름 pgmon 에서 올릴 때도 같다.

upgrade 는 저장소 superuser 비밀번호를 한 번 묻고, 수집 중지, conf 복사, 저장소 변경 SQL, 수집 시작, crontab 교체까지 한다. 저장소 변경에 실패하면 설정을 되돌리고 옛 수집기를 다시 시작한다. 같은 폴더에 덮어썼으면 `--from` 없이 실행한다. 적용한 변경은 `pgmon.schema_version` 테이블에 기록된다.

## 7. 자주 묻는 문제

| 증상 | 원인과 조치 |
|---|---|
| 필수 명령이 없습니다: psql bc | 패키지 설치, `PATH` (pg_project 로 설치했으면 `source ~/.postgresrc`) |
| 저장소 DB 초기화 실패 | superuser 계정, pg_hba.conf 의 127.0.0.1 |
| 연결 실패 / 연결 불가 | 대상 DB 의 pg_hba.conf, 방화벽, 계정 |
| Statement 가 안 나옴 | pg_stat_statements preload + 재시작 + `CREATE EXTENSION` |
| CPU / MEM 이 수집 불가 | `pg_read_server_files` 와 `pg_read_file(text)` 권한, 또는 SSH 키 |
| 화면이 깨짐 | 터미널 UTF-8, 너비 80 이상(120 권장), `TERM=xterm-256color` |
| Report 에 데이터가 없음 | collector 실행 여부. 등록 직후면 주기만큼 기다림 |
| collector 가 중지됨 | `pgmonhub_ctl.sh log <닉네임>` 확인 후 `start`. 계속 죽으면 저장소 비밀번호 변경 여부 |
| pgplanwise 를 찾을 수 없습니다 | `PGPLANWISE_CMD="python3 /경로/pgplanwise.py"` |
| 복제 항목이 비어 있음 | 예전 설치본이면 `pgmonhub_ctl.sh upgrade` 를 한 번 실행 |
