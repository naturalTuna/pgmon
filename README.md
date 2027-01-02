# pgmonhub

폐쇄망용 PostgreSQL 모니터링 툴입니다. `psql` 과 `bash` 로 수집하고 터미널이나 웹 화면으로 봅니다. 폐쇄망 서버에 파일만 옮겨서 쓸 수 있습니다.

- **화면**: 대시보드 · 세션 · Statement · Vacuum · Object · Alert · Report(CSV) · 복제
- **웹 화면** (선택): 전체 클러스터 현황, 클러스터 상세, 세션 / statement / 리포트. 클러스터별 유저 권한, HTTPS. 실행 파일 하나, 외부 통신 없음
- **수집**: DB 별 collector 프로세스가 상주하며 저장소 DB 에 기록 (root 불필요, 화면을 꺼도 계속 수집)
- **알림**: 로그 / 명령 실행 / webhook
- **대상 서버에 설치할 것 없음**: 접속 계정과 권한만 있으면 됩니다

## 문서

| 문서 | 내용 |
|---|---|
| [docs/pgmonhub_가이드.txt](docs/pgmonhub_가이드.txt) ([PDF](docs/pgmonhub_가이드.pdf)) | 구조, 준비, 설치, 버전 올리기, 화면별 사용법, 문제 해결, 보안 |
| [docs/comparison.md](docs/comparison.md) | pg_activity, pgCenter, pgwatch, PgHero 와 비교 |
| [docs/ai-guide.md](docs/ai-guide.md) | **생성형 AI 에 첨부하는 안내서**. 이 파일을 주고 사용법을 물어보세요 |
| [CHANGELOG.md](CHANGELOG.md) | 변경 이력 |

## 호환 범위

| 구분 | 버전 | 비고 |
|---|---|---|
| 대상 DB (모니터링할 서버) | PostgreSQL 13 ~ 19 | Statement 화면은 `pg_stat_statements` 필요. 12 이하는 Statement 를 수집하지 못함 |
| 저장소 DB (`pgmonhub`) | PostgreSQL 11 이상 (11 ~ 18 확인) | 11 부터 `snap_*` 일 단위 파티션 사용 |
| 모니터링 서버 | bash 4.0 이상, `psql`, `bc` | webhook 알림은 `curl`, OS 지표 SSH 방식은 `ssh` |

수집기와 `sql/init.sql` 을 위 버전에서 실행해 확인한 범위입니다. 개발 / 테스트 기준은 PostgreSQL 18 입니다.

## 설치

[Releases](https://github.com/naturalTuna/pgmonhub/releases) 에서 `pgmonhub-X.Y.Z.tar.gz` 와 `.sha256` 을 받아 서버로 옮깁니다.

```bash
sha256sum -c pgmonhub-X.Y.Z.tar.gz.sha256
tar -xzf pgmonhub-X.Y.Z.tar.gz && mv pgmonhub-X.Y.Z pgmonhub && cd pgmonhub
bash pgmonhub.sh                  # 최초 실행: 저장소 DB 초기화 + 대상 DB 등록
bash pgmonhub_ctl.sh cron-install # 재부팅 자동 시작 + watchdog
bash pgmonhub_check.sh            # 설치 / 수집 정상 여부 리포트
```

웹 화면을 쓰려면 이어서 실행하고 `https://<서버>:8443` 으로 접속합니다 → [가이드 5-13](docs/pgmonhub_가이드.txt)

```bash
bash pgmonhub_ctl.sh server-setup    # 관리자 비밀번호, HTTPS 인증서
bash pgmonhub_ctl.sh server-start
```

PostgreSQL 설치부터 필요하면 [pg_project](https://github.com/naturalTuna/pg_project) 번들을 쓰세요. pgmonhub 가 `monitoring/pgmon/` 에 들어 있습니다.

버전을 올릴 때는 새 폴더에 풀고 옛 폴더를 지정합니다. 수집한 데이터와 설정은 그대로입니다 → [가이드 3장](docs/pgmonhub_가이드.txt)

```bash
bash pgmonhub/pgmonhub_ctl.sh upgrade --from /경로/옛폴더
```

> **이름 변경 (1.3.0)**: `pgmon` 에서 `pgmonhub` 로 바뀌었습니다. 옛 명령, 설정 파일, 환경변수도 계속 동작합니다. 저장소 DB / 스키마 / 역할 이름(`pgmon`, `pgmon_*`)은 쌓인 데이터를 위해 바꾸지 않았습니다.

`conf/pgmonhub.conf` 에는 DB 비밀번호가 평문으로 들어갑니다 (권한 600). git 에 올라가지 않도록 `.gitignore` 에 넣어 두었습니다.

## 구조

```
pgmonhub.sh          화면            pgmonhub_ctl.sh    collector 시작 / 중지 / cron 등록
pgmonhub_check.sh    점검 리포트     manifest.json   버전, 필요한 rpm
cmd/ internal/    웹 서버 소스 (Go)  bin/            웹 서버 실행 파일 (릴리스 파일에만)
collector/        수집 데몬       lib/            화면별 함수, 알림(notify.sh)
sql/init.sql      저장소 스키마   sql/migrations/ 버전별 변경 SQL
conf/             설정 / 로그 (실행 중 생성)
tests/            테스트          docs/           가이드, 비교, AI 안내서
```

## 다른 도구와의 연결

**알림 함수** — `lib/notify.sh` 는 다른 스크립트에서 불러 쓸 수 있습니다. pg_project 의 VIP / 노드 감시가 이 방식으로 pgmonhub 알림 채널을 씁니다.
아래 파일 위치와 인자 순서는 호환 규약이므로, 바꾸면 메이저 버전을 올립니다.

```bash
export PGMONHUB_HOME=/경로/pgmonhub      # 옛 이름 PGMON_HOME 도 됨
source "$PGMONHUB_HOME/lib/notify.sh"
notify_alert <FIRED|RESOLVED> <DB 닉네임> <WARN|CRIT> <메트릭> <값> <임계값> <메시지>
```

**쿼리 튜닝** — Statement 화면의 `t` 는 [pgplanwise](https://github.com/naturalTuna/pgplanwise) 를 실행합니다. 없으면 안내만 나오고 나머지 기능은 그대로 동작합니다.
단독 설치라면 `PGPLANWISE_CMD="python3 /경로/pgplanwise.py"` 로 위치를 지정하세요.

## 테스트

테스트용 PostgreSQL 에서만 실행하세요. `pgmon` / `tgt` DB 와 role 을 만들고 지웁니다.

```bash
export PGHOST=127.0.0.1 PGPORT=5432 PGUSER=postgres PGPASSWORD=...
bash tests/test_inputs.sh      # 입력값 / webhook
bash tests/test_collector.sh   # 접속 실패 알림, 세션 종료 요청
bash tests/test_server.sh      # 웹 서버: 권한, 로그인, 인증서 (Go 필요)
bash tests/test_upgrade.sh     # 1.2.0 설치본을 새 버전으로 올리기
bash tests/test_security.sh    # 신규 설치, 수집기 SQL 삽입, 파티션, 업그레이드
```

PR 과 main 은 GitHub Actions 가 PG 18 과 13 ~ 17, 19 에서 같은 테스트를 돌립니다.

## 저장소 구조를 바꿀 때

`sql/migrations/NNN_이름.sql` 을 새 번호로 추가합니다. 이미 릴리스한 파일은 고치지 않습니다. 파일 하나가 트랜잭션 하나이고, 신규 설치와 `upgrade` 둘 다 번호 순서로 한 번씩 적용합니다.

## 릴리스

1. `manifest.json` 의 `version` 과 `CHANGELOG.md` 의 `## [X.Y.Z] - 날짜` 를 맞춰 PR 로 머지
2. main 에서 태그 push: `git tag vX.Y.Z && git push origin vX.Y.Z`
3. `release` 워크플로가 테스트 후 tarball 과 sha256 을 Release 에 올림

로컬에서 만들어 보려면 `bash scripts/make_release.sh` 를 실행하세요 (Go 필요). 같은 환경과 같은 Go 버전(`go.mod` 의 toolchain)이면 sha256 이 같습니다. 배포본의 기준은 릴리스에 올라간 `.sha256` 입니다.

릴리스 파일에 든 오픈소스의 라이선스는 `THIRD_PARTY_LICENSES.txt` 에 있습니다.

## 라이선스

[MIT](LICENSE) · Copyright (c) 2026 naturalTuna
