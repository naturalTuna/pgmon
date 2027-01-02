# 변경 이력

버전은 `manifest.json` 의 `version`, git 태그 `vX.Y.Z`, 릴리스 파일 `pgmonhub-X.Y.Z.tar.gz` (1.2.0 까지는 `pgmon-X.Y.Z.tar.gz`) 가 모두 같습니다.

## [1.5.0] - 2027-01-02

**웹 화면에서 원하는 기간을 골라 볼 수 있습니다.** 저장소 변경은 없습니다.

- 최근 10분 / 30분 추가, 달력과 시각으로 기간 지정, 오늘 / 어제 / 이번 주 / 지난주
- 그래프를 끌어서 확대, 두 번 눌러 넓히기, 앞뒤 기간으로 옮기기. 그래프 간격 선택
- 클러스터 화면의 statement 목록이 최근 1시간 고정이 아니라 고른 기간을 따라감
- 고른 기간이 다른 화면으로 이어지고 주소에 남음. 데이터가 없는 기간이면 언제부터 있는지 알려 줌
- statement 를 30일까지 조회. 긴 기간은 수집분을 골라 읽어 빠르게 계산
- 화면의 시각을 모니터링 서버 시간대로 통일 (브라우저 시간대가 달라도 표와 그래프가 같음)
- 수정: 화면을 다 그리기 전에 옮기면 서버 로그에 오류로 남던 것

## [1.4.0] - 2027-01-02

**웹 화면 추가 (`pgmonhub-server`)**. 수집기와 터미널 화면은 그대로이고, 켜지 않으면 아무것도 바뀌지 않습니다.

- 전체 클러스터 대시보드, 클러스터 상세 대시보드, DB 별 세션 / statement / vacuum / 오브젝트 / 복제 / 알림 / 리포트(CSV) / 수집 설정
- 로그인과 클러스터별 권한 (관리자 / 운영자 / 조회), 감사 기록
- HTTPS 기본. 자체 서명 인증서로 시작하고 회사 인증서로 재시작 없이 교체
- statement 는 누적값이 아니라 고른 기간에 늘어난 양으로 표시. 통계를 초기화해도 맞게 계산
- `pgmonhub_ctl.sh server-setup / server-start / server-stop / server-restart / server-status / server-reset-admin`. watchdog 이 웹 서버도 살림
- 저장소 변경 `002_web_server`: `pgmon_app` 스키마와 `pgmon_server` 역할. 1.3.0 이전에서는 `upgrade` 를 먼저 실행

## [1.3.0] - 2027-01-02

**이름을 `pgmon` 에서 `pgmonhub` 로 바꿨습니다.** 옛 명령, `conf/pgmon.conf`, `PGMON_*` 환경변수도 계속 동작합니다.
저장소 DB `pgmon`, 스키마 `pgmon`, 역할 `pgmon_*` 은 쌓인 데이터와 접속 설정이 이어지도록 바꾸지 않았습니다.

- `pgmonhub_ctl.sh upgrade [--from <옛 폴더>]` 추가: 설정과 수집 데이터를 유지하고 버전을 올림. 저장소 변경에 실패하면 되돌리고 옛 수집기를 다시 시작
- 저장소에 스키마 버전 기록(`pgmon.schema_version`), 버전별 변경 SQL(`sql/migrations/`). 점검 리포트 C1 과 수집기 로그에서 버전이 낮으면 알림
- Statement 화면의 튜닝: 새 이름 `pgplanwise` 를 먼저 찾고 옛 이름 `pgtune` 은 그다음. `PGPLANWISE_CMD` 추가 (`PGTUNE_CMD` 도 동작)
- 수정: 수집기를 `restart` 하면 가끔 바로 꺼져서 watchdog 이 살릴 때까지(최대 5분) 수집이 비던 문제. 중지도 바로 끝남
- 알림 `command` 채널에 `PGMONHUB_*` 환경변수 추가 (옛 `PGMON_*` 도 같이 전달)
- 문서: 가이드를 지금 코드에 맞게 수정(버전 올리기 / 삭제 추가, 빠진 임계값과 수집 주기, 파일 구성), 다른 도구와 비교, 생성형 AI 에 첨부하는 안내서 추가
- 부르는 곳이 없는 함수 / 변수 삭제 (화면과 수집 동작은 그대로)
- 대시보드가 결과를 쓰지 않으면서 매번 실행하던 `listen_addresses` 조회 제거
- `manifest.json` 의 `module` 을 `pg_mon` 에서 `pgmon` 으로 정리
- 튜닝 도구를 옛 이름 `pg_tune_ai` 위치에서 찾던 것 제거. 그 위치에 둔 경우 `PGTUNE_CMD` 로 지정

## [1.2.0] - 2026-12-31

- PostgreSQL 19 를 테스트 대상에 추가 (코드 변경 없음)
- `manifest.json` 에 지원 PG 범위(13~19)와 필요한 extension 기록 → pg_project 의 `pg_download.sh` 가 읽음
- 튜닝 도구 이름을 `pg_tune_ai` 에서 `pgtune` 으로 변경 (Statement 화면, 안내 문구, 문서). 기존 위치도 계속 찾음
- pgmon 옆에 둔 `../pgtune/` 도 자동으로 찾음

## [1.1.0] - 2026-12-31

[pg_project](https://github.com/naturalTuna/pg_project) 의 `pg_mon/` 에서 분리한 첫 릴리스입니다. 커밋 이력을 그대로 가져왔습니다.
화면과 수집 동작은 분리 직전의 pg_project 와 같습니다.

### 보안 (1.0 이후)
- 수집기: 대상 DB 의 테이블명 / 유저명 등이 저장소 DB 에서 SQL 로 실행되던 문제 수정
- 저장소 role 의 기본 비밀번호(= 역할명) 제거. `pgmon_writer` 만 로그인 가능하고 비밀번호는 최초 실행 때 입력
- 대상 DB 비밀번호를 저장소 DB 에 저장하지 않음 (`conf/pgmon.conf` 권한 600 에만 저장)

### 성능 (1.0 이후)
- `snap_*` 테이블을 일 단위 파티션으로 생성하고 보관기간이 지나면 DROP (신규 설치)
- 수집 주기 캐시, 대상 DB 조회에 잠금 3초 / 실행 30초 제한

### 레포 분리
- 테스트가 git 이력 대신 `tests/fixtures/` 의 고정 파일을 사용
- PG 13~18 CI, 릴리스 tarball + sha256 생성 스크립트 추가

### 1.0 에서 올릴 때
- 저장소 DB 에 새 `sql/init.sql` 을 superuser 로 한 번 다시 실행 (여러 번 실행해도 됨)
- 예전 설치본은 role 비밀번호가 역할명 그대로일 수 있음 → `docs/pgmon_가이드.txt` 9장 ② 확인
