# pgmon

`psql` 과 `bash` 만으로 동작하는 PostgreSQL 터미널 모니터링 툴입니다. 폐쇄망 서버에 파일만 옮겨서 쓸 수 있습니다.

- **화면**: 대시보드 · 세션 · Statement · Vacuum · Object · Alert · Report(CSV) · 복제
- **수집**: DB 별 collector 프로세스가 상주하며 저장소 DB 에 기록 (root 불필요, 화면을 꺼도 계속 수집)
- **알림**: 로그 / 명령 실행 / webhook
- **대상 서버에 설치할 것 없음**: 접속 계정과 권한만 있으면 됩니다

## 문서

| 문서 | 내용 |
|---|---|
| [docs/pgmon_가이드.txt](docs/pgmon_가이드.txt) ([PDF](docs/pgmon_가이드.pdf)) | 구조, 준비, 설치, 버전 올리기, 화면별 사용법, 문제 해결, 보안 |
| [docs/comparison.md](docs/comparison.md) | pg_activity, pgCenter, pgwatch, PgHero 와 비교 |
| [docs/ai-guide.md](docs/ai-guide.md) | **생성형 AI 에 첨부하는 안내서**. 이 파일을 주고 사용법을 물어보세요 |
| [CHANGELOG.md](CHANGELOG.md) | 변경 이력 |

## 호환 범위

| 구분 | 버전 | 비고 |
|---|---|---|
| 대상 DB (모니터링할 서버) | PostgreSQL 13 ~ 19 | Statement 화면은 `pg_stat_statements` 필요. 12 이하는 Statement 를 수집하지 못함 |
| 저장소 DB (`pgmon`) | PostgreSQL 11 이상 (11 ~ 18 확인) | 11 부터 `snap_*` 일 단위 파티션 사용 |
| 모니터링 서버 | bash 4.0 이상, `psql`, `bc` | webhook 알림은 `curl`, OS 지표 SSH 방식은 `ssh` |

수집기와 `sql/init.sql` 을 위 버전에서 실행해 확인한 범위입니다. 개발 / 테스트 기준은 PostgreSQL 18 입니다.

## 설치

[Releases](https://github.com/naturalTuna/pgmon/releases) 에서 `pgmon-X.Y.Z.tar.gz` 와 `.sha256` 을 받아 서버로 옮깁니다.

```bash
sha256sum -c pgmon-X.Y.Z.tar.gz.sha256
tar -xzf pgmon-X.Y.Z.tar.gz && mv pgmon-X.Y.Z pgmon && cd pgmon
bash pgmon.sh                  # 최초 실행: 저장소 DB 초기화 + 대상 DB 등록
bash pgmon_ctl.sh cron-install # 재부팅 자동 시작 + watchdog
bash pgmon_check.sh            # 설치 / 수집 정상 여부 리포트
```

PostgreSQL 설치부터 필요하면 [pg_project](https://github.com/naturalTuna/pg_project) 번들을 쓰세요. pgmon 이 `monitoring/pgmon/` 에 들어 있습니다.

버전을 올릴 때는 `conf/` 를 그대로 두고 프로그램을 바꾼 뒤 `sql/init.sql` 을 한 번 다시 실행합니다 → [가이드 3장](docs/pgmon_가이드.txt)

`conf/pgmon.conf` 에는 DB 비밀번호가 평문으로 들어갑니다 (권한 600). git 에 올라가지 않도록 `.gitignore` 에 넣어 두었습니다.

## 구조

```
pgmon.sh          화면            pgmon_ctl.sh    collector 시작 / 중지 / cron 등록
pgmon_check.sh    점검 리포트     manifest.json   버전, 필요한 rpm
collector/        수집 데몬       lib/            화면별 함수, 알림(notify.sh)
sql/init.sql      저장소 스키마   conf/           설정 / 로그 (실행 중 생성)
tests/            테스트          docs/           가이드, 비교, AI 안내서
```

## 다른 도구와의 연결

**알림 함수** — `lib/notify.sh` 는 다른 스크립트에서 불러 쓸 수 있습니다. pg_project 의 VIP / 노드 감시가 이 방식으로 pgmon 알림 채널을 씁니다.
아래 파일 위치와 인자 순서는 호환 규약이므로, 바꾸면 메이저 버전을 올립니다.

```bash
export PGMON_HOME=/경로/pgmon
source "$PGMON_HOME/lib/notify.sh"
notify_alert <FIRED|RESOLVED> <DB 닉네임> <WARN|CRIT> <메트릭> <값> <임계값> <메시지>
```

**쿼리 튜닝** — Statement 화면의 `t` 는 [pgtune](https://github.com/naturalTuna/pgtune) 를 실행합니다. 없으면 안내만 나오고 나머지 기능은 그대로 동작합니다.
단독 설치라면 `PGTUNE_CMD="python3 /경로/pgtune.py"` 로 위치를 지정하세요.

## 테스트

테스트용 PostgreSQL 에서만 실행하세요. `pgmon` / `tgt` DB 와 role 을 만들고 지웁니다.

```bash
export PGHOST=127.0.0.1 PGPORT=5432 PGUSER=postgres PGPASSWORD=...
bash tests/test_pgmon_inputs.sh      # 입력값 / webhook
bash tests/test_pgmon_security.sh    # 신규 설치, 수집기 SQL 삽입, 파티션, 업그레이드
```

PR 과 main 은 GitHub Actions 가 PG 18 과 13 ~ 17, 19 에서 같은 테스트를 돌립니다.

## 릴리스

1. `manifest.json` 의 `version` 과 `CHANGELOG.md` 의 `## [X.Y.Z] - 날짜` 를 맞춰 PR 로 머지
2. main 에서 태그 push: `git tag vX.Y.Z && git push origin vX.Y.Z`
3. `release` 워크플로가 테스트 후 tarball 과 sha256 을 Release 에 올림

로컬에서 만들어 보려면 `bash scripts/make_release.sh` 를 실행하세요. 같은 내용이면 sha256 이 항상 같습니다.

## 라이선스

[MIT](LICENSE) · Copyright (c) 2026 naturalTuna
