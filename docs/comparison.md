# pgmonhub 와 다른 모니터링 도구 비교

2027-01-02 에 각 도구의 공식 README 를 보고 정리했습니다. 직접 돌려 비교하지는 않았습니다. 고르기 전에 최신 문서를 확인하세요.

## 어떤 상황에 무엇을 쓰나

| 상황 | 맞는 도구 |
|---|---|
| 폐쇄망이고 설치할 수 있는 것이 거의 없음. 기록과 알림도 필요 | **pgmonhub** |
| 지금 이 순간의 세션만 빠르게 보기 | pg_activity, pgCenter |
| DB 서버 안에서 프로세스별 CPU / I/O, 대기 이벤트까지 | pgCenter |
| 여러 대를 웹 화면과 그래프로, 오래 쌓아 보기 | pgwatch (Grafana) |
| 개발팀이 웹에서 느린 쿼리와 인덱스를 보기 | PgHero |

## 기능 비교

O 있음 / △ 일부 / `-` 없거나 문서에서 확인하지 못함

| | pgmonhub | [pg_activity](https://github.com/dalibo/pg_activity) | [pgCenter](https://github.com/lesovsky/pgcenter) | [pgwatch](https://github.com/cybertec-postgresql/pgwatch) | [PgHero](https://github.com/ankane/pghero) |
|---|---|---|---|---|---|
| 화면 | 터미널 | 터미널 | 터미널 | 웹 (Grafana) | 웹 |
| 필요한 것 | bash, psql, bc, 저장소용 PostgreSQL | Python + psycopg | 실행 파일 하나 (Go) | Docker 구성 권장, 저장소 DB, Grafana | Docker 또는 Rails |
| 대상 서버에 설치 | 없음 | 없음 | 없음 (원격 OS 지표는 함수 설치) | 없음 | 없음 |
| 실시간 세션 / 잠금 | O | O | O | △ (수집 주기) | O |
| 기록을 쌓고 기간별로 보기 | O | - (CSV 저장) | O (파일로 record / report) | O | △ |
| 여러 DB | O | 한 번에 하나 | 한 번에 하나 | O | O |
| 임계값 알림 | O (로그 / 명령 / webhook) | - | - | △ (Grafana 기능) | - |
| 복제 지연 / 슬롯 | O | △ | O | O | △ |
| 쿼리 튜닝 연결 | O (pgplanwise) | - | - | - | △ (인덱스 제안) |
| CSV 내보내기 | O | O | - | - | - |
| 그래프 | △ (문자) | - | - | O | O |

## pgmonhub 가 못하는 것

- 웹 화면과 그래프. 자체 웹 화면과 전용 agent 는 계획 단계이며 **아직 없습니다**
- DB 로그 분석, HA(Patroni) 로그 감지
- 15초보다 짧은 간격의 기록
- 수백 대 규모. DB 마다 프로세스를 하나씩 띄우는 구조입니다 (대수별 부하는 재 보지 않음)
