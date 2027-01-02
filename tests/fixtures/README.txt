init_574f259.sql
  naturalTuna/pg_project 커밋 574f259 의 pg_mon/sql/init.sql 원본 (수정 금지)
  기본 비밀번호(= 역할명)와 대상 DB 평문 비밀번호 저장이 있던 마지막 버전
  tests/test_pgmon_security.sh 4번 "기존 설치본 위에 새 init.sql 재실행" 에서만 사용
  ⚠ 실제 설치에 쓰지 말 것 — 설치는 sql/init.sql

pgmon-1.2.0.tar.gz
  이름을 바꾸기 전 마지막 릴리스(태그 v1.2.0)의 실행 파일 (수정 금지, docs / tests 제외)
  만든 방법: git archive v1.2.0 pgmon.sh pgmon_ctl.sh pgmon_check.sh collector lib sql conf manifest.json LICENSE | gzip -n9
  tests/test_upgrade.sh 에서 1.2.0 설치본에 데이터를 쌓고 새 버전으로 올려 보는 데만 사용
