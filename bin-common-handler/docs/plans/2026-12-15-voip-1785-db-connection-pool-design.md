# VOIP-1785 공용 databasehandler 의 DB 커넥션 풀 설정

## 1. 전제 검토 (이슈 분석)

판정: **부분 유효**. 기준은 origin/main `4920cbe44`. 풀 설정이 없다는 사실은 코드로 확인했고, 그것이 임시 포트 고갈의 원인이라는 가설은 부하 측정 로그 한 줄과 산술로만 지지되며 확인되지 않았다.

### 1.1 반증하지 못한 주장

| # | 주장 | 확인한 코드 |
|---|---|---|
| 1 | `Connect` 는 `sql.Open("mysql", dsn)` 과 `PingContext` 만 하고 풀 설정이 없다 | `bin-common-handler/pkg/databasehandler/main.go` 의 `defaultConnect` |
| 2 | 비시험 코드 어디에도 `SetMaxOpenConns`, `SetMaxIdleConns`, `SetConnMaxLifetime`, `SetConnMaxIdleTime` 호출이 없다 | `git grep` 결과는 시험 코드의 `SetMaxOpenConns(1)`(sqlite 용)뿐 |
| 3 | `database/sql` 기본값은 유휴 2개, 열린 연결 무제한, 수명 무제한이다 | 표준 라이브러리 `defaultMaxIdleConns = 2` |
| 4 | `Connect` 의 비시험 호출 파일은 62개이며 서비스 main 33개와 `*-control` CLI 29개이다. 별칭(`commondb` 등)을 쓰는 파일이 있어 `databasehandler.Connect(` 부분 일치 grep 은 61개, 별칭을 포함하는 패턴은 62개이다. 한 main 이 `Connect` 를 두 번 부르는 서비스(registrar-manager: bin 과 asterisk 두 DB)가 있어 풀은 인스턴스당 둘 이상일 수 있다. timeline-manager 는 DSN 이 있을 때만 연결한다 | `git grep -lE '\b[A-Za-z]*(database\|db)[A-Za-z]*\.Connect\('` (62개) |
| 5 | 33개 호출 서비스는 모두 자동 배포 목록에 있으며 모두 `replace => ../bin-common-handler` 모듈이다 | `.circleci/auto-deploy-services.txt`, 각 `go.mod` |
| 6 | `bin-common-handler/.*` 변경은 공용 모듈의 test workflow 만 켠다(배포 없음) | `.circleci/config.yml` 의 경로 매핑 확인 |
| 7 | 드라이버는 `go-sql-driver/mysql v1.9.3` 이다 | `bin-common-handler/go.mod` |

### 1.2 틀리거나 보정이 필요한 주장, 새로 확인한 사실

- 풀 기본값이 임시 포트 고갈의 원인이라는 가설은 **미검증**이다. 근거는 (가) 부하 측정에서 DB 연결 시 `cannot assign requested address` 가 단계 말미 로그에 나온 것과 (나) 아래 산술뿐이다. 서버와 컨테이너의 TIME_WAIT 시계열은 부하 시점에 관측하지 못했다.
- 산술은 가설의 타당성만 보며 가설을 증명하지 못한다. `database/sql` 은 유휴 상한(2)을 넘는 연결을 반납할 때 닫는다. 연결을 먼저 닫는 쪽이 TIME_WAIT 을 60초 갖는다. 드라이버는 종료 명령을 보낸 뒤 소켓을 닫으므로 클라이언트가 갖는 것이 보통이지만 **부하 시의 주체는 확인하지 못했다.** 부하가 없을 때의 점검에서 call-manager 컨테이너에는 DB 대상 TIME_WAIT 가 일부 있었으므로(클라이언트가 먼저 닫는 연결이 있다는 뜻) 가정이 완전히 근거 없지는 않지만, 서버가 먼저 닫는 연결은 클라이언트 포트를 고갈시키지 않는다. 컨테이너 임시 포트 범위는 약 2만 8천 개이므로 같은 목적지에 대한 지속 신규 연결률의 이론 상한은 약 470건/초이다(TIME_WAIT 재사용은 브리지 연결에 적용되지 않는다는 커널 문서 기준이며 실측하지 않았다). 80 CPS 에서 StasisStart 한 이벤트만 DB 왕복 약 21회이고(이전 코드 분석), 통화당 구독 worker 의 DB 왕복 합계는 그보다 크다(이전 사전 분석의 추정으로 수십 회, RPC 핸들러 몫은 제외). call-manager 두 인스턴스가 부하를 균등하게 나눈다고 가정하면 이 수치로 인스턴스당 쿼리율은 약 840/초(80 CPS ÷ 2 × 21) 이상이며, 새 연결이 필요한 쿼리 비율이 약 56% 를 넘으면 상한을 넘는다. 70 CPS 는 인스턴스당 약 735/초이므로 임계 비율은 약 64% 이다. 70 CPS 단계가 통과하고 80 CPS 단계가 실패한 두 관측이 같은 가정에서 양립하려면 새 연결 비율이 좁은 구간(이 한 이벤트 값만 쓰면 약 56~64%, 통화당 합계를 더 크게 잡으면 그보다 낮은 구간)에 있어야 한다. 또 모델은 정상 상태 상한이라 단계 길이(70 CPS 45초, 80 CPS 60초)와 70 CPS 단계 종료 약 40초 뒤에 80 CPS 가 시작된 점(이전 단계의 TIME_WAIT 잔여)이 큰 교란이다. 따라서 이 산술은 가설을 지지하지도 기각하지도 못한다. 실패가 단계 시작 약 53초 뒤부터였다는 점(누적에 시간이 걸림)은 모순되지 않으나 CPS 와 지속 시간은 분리되지 않았다. 유휴 상한을 worker 동시성 이상으로 올리면 연결을 닫고 여는 빈도 자체가 줄어 닫는 쪽이 어디든 같은 방향이지만, 효과의 크기는 배포 뒤 재측정으로만 안다.
- 서버 한도는 원인이 아니다. 서버가 한도로 연결을 거절한 기록이 없고 평상시 사용은 한도의 절반 아래이고 과거 최대는 한도의 상당 부분이었다(풀 상한이 없는 구조에서 나온 관측치이므로 설계 입력이 아니라 참고치이다).
- 서비스 인스턴스는 DB 사용 서비스 33개 x 2개이며(풀이 둘인 서비스가 있어 연결 상한 합계는 인스턴스 수보다 클 수 있다) 모두 DB 에 직접 접속한다(프록시 없음). 평상시 연결 총합을 인스턴스 수로 나누면 인스턴스당 평균 1.3개 안팎이다.
- 드라이버 `v1.9.3` 은 기본으로 유휴 연결 재사용 전에 연결 생존 확인(`checkConnLiveness`)을 하고 `database/sql` 이 끊긴 연결은 재시도한다. 서비스별 DSN 의 시간 제한 파라미터는 확인하지 못했다.
- 이미 해결된 것은 없다. `bin-common-handler/pkg/databasehandler` 의 최근 변경은 `SetConnectFunc` 도입이며 풀 설정은 없다. `origin/main` 이력 기준으로 확인했다. 병합되지 않은 이전 작업으로 `database/sql` 풀 지표(`DBStats` 수집기)를 서비스에 등록하는 변경이 있다. `origin/main` 에는 풀 지표 수집이 없다(`git grep DBStats` 0건). 풀 지표는 이번 범위가 아니며 배포 뒤 재측정에서 풀 상태를 직접 보려면 필요하다(같은 파일 `databasehandler/main.go` 를 건드리므로 둘 다 진행하면 충돌을 정리해야 한다).

### 1.3 호출자와 DB 사용 방식

- 호출자: 서비스 main 33개와 control CLI 29개. CLI 는 수시 실행 후 종료하므로 풀 설정의 영향이 없다.
- ctx: DB 호출은 `QueryContext`, `ExecContext`, `BeginTx` 계열(비시험 약 600곳, 합계 `git grep -E '\.(QueryContext|ExecContext|QueryRowContext|BeginTx)\('`)을 쓴다. call-manager 의 RPC 와 구독 처리의 최상위 ctx 는 `context.Background()` 이다(`listenhandler/main.go:272`, `subscribehandler/main.go:197`). 즉 풀 포화 시 대기에 시간 상한이 없다. 처리 worker 는 RPC 10개와 구독 20개(`listenhandler/main.go:253`, `subscribehandler/main.go:169`)이지만, DB 를 쓰는 고루틴이 worker 밖에도 있다(`go func` 가 DB 호출에 걸린 곳: `channelhandler/db.go:217` 등, `callhandler/hangup.go`, `groupcallhandler`, `pushringhandler`). 따라서 DB 동시 사용자는 worker 수 30 으로 묶이지 않고, 포화 때 대기 고루틴이 쌓일 수 있다. 호출자(RPC 요청자)가 포기해도 worker 는 대기를 계속하며 이 변경은 대기에 시간 상한을 추가하지 않는다.
- 트랜잭션: `*sql.DB.BeginTx` 정의 호출은 비시험, mock 제외 23곳(래퍼 호출 1곳 별도)이며 서비스는 agent, ai, billing, call, contact, interpret, schedule, talk 의 MariaDB 8개와 PostgreSQL 인 rag(이 변경과 무관)이다. 대부분 함수 안에서 시작하고 끝내며 트랜잭션을 연 채 같은 풀을 다시 쓰는 곳은 점검(함수 본문의 `h.db`, `h.<메서드>(ctx` 재호출 탐색, `for rows.Next()` 안의 추가 쿼리 탐색, `Query` 결과의 `Close` 누락 탐색)으로 찾지 못했다(문자열 탐색이라 완전한 증명은 아니다). contact-manager 의 `kase.go:38` 은 `casehandler/lifecycle.go:174` 가 쓰는 트랜잭션 시작 래퍼이며 호출자가 `tx` 만 쓰는 것을 확인했다. 예외는 call-manager 의 `CallTXStart`(`pkg/dbhandler/call.go:561`)로 트랜잭션을 열어 호출자에게 넘긴다. 호출자 `ChainedCallIDAdd`(`pkg/callhandler/chained_call.go:14`)와 `ChainedCallIDRemove`(같은 파일 `:72`)는 트랜잭션이 연결 하나를 잡은 채 `CallTXAddChainedCallID`, `CallTXRemoveChainedCallID` 안에서 `callUpdateToCache` 로 풀의 다른 연결(`callGetFromDB`)을 쓰고 이어 `CallSetMasterCallID` 도 풀의 다른 연결을 쓴다. 즉 **트랜잭션 보유자는 두 번째 연결을 기다린다.** `MaxOpenConns` 가 보유자 수 이하이면 보유자끼리 서로 기다려 교착한다(대기에 시간 상한이 없음). 호출자는 RPC 핸들러(`listenhandler/v1_calls.go:427` Add, `:463` Remove)와 발신 처리(`callhandler/outgoing_call.go:397` Add)이다. 이 지점이 call-manager `MaxOpenConns` 의 하한 제약이다(설계 2.2). 발신 처리는 상위 통화(master call)가 지정될 때만 `ChainedCallIDAdd` 를 부른다. 상위 통화를 넘기는 시작점은 flow-manager 의 connect 와 chained 옵션 호출(`actionhandle.go:558`, `:968`)과 queue-manager 의 큐에서 에이전트로 거는 발신(`queuecallhandler/execute.go:68`)이며, call-manager 의 groupcallhandler 가 이를 중계한다. 따라서 큐 통화가 많은 환경에서는 이 경로가 흔할 수 있고 빈도는 확인하지 못했다. call-manager 안의 groupcallhandler 도 상위 통화를 넘겨 같은 경로로 들어온다(`groupcallhandler/start.go:153`, `:230`, `:355`, `dial.go:131` 이 RPC 로 `CallV1CallCreateWithID` 를 보낸다). `CreateCallOutgoing` 으로 들어오는 경로는 두 갈래이며 모두 RPC 핸들러에서 시작한다: (a) `POST /v1/calls` → `listenhandler/v1_calls.go:141`(`processV1CallsPost`) → `CreateCallsOutgoing` → `outgoing_call.go:81` → `CreateCallOutgoing`, (b) `POST /v1/calls/<id>` → `v1_calls.go:197`(`processV1CallsIDPost`) → `CreateCallOutgoing`. groupcall 고루틴은 (b) 로 돌아오므로 call-manager 내부의 중계도 RPC worker 를 거친다. 따라서 트랜잭션 보유자는 RPC worker 10을 넘지 못한다.
- 연결을 오래 잡는 쿼리: 장시간 쿼리나 스트리밍 조회는 찾지 못했다. 단 `rows` 를 닫지 않으면 연결이 반납되지 않으므로(누수) 상한이 있을 때 누수가 포화로 이어진다. 이 PR 은 점검 항목으로 남기고 구현하지 않는다.
- `bin-timeline-manager` 의 `h.conn.Query` 는 ClickHouse 연결이며 이 변경과 무관하다. `bin-rag-manager` 의 PostgreSQL 도 무관하다.
- 마이그레이션(`migrationhandler`)은 `sql.OpenDB` 로 전용 연결을 따로 만들며 `Connect` 를 쓰지 않으므로 이 변경의 영향이 없다.

### 1.4 (f) DB 실패 시 Asterisk 채널이 정리되지 않는 문제와의 관계 (판단 근거, 구현하지 않음)

같은 원인이 아니라 같은 **유발 조건**이다. 이번 변경은 DB 연결 실패가 나는 빈도를 줄일 뿐 채널 정리 경로를 고치지 않는다. `arieventhandler/ari_stasis.go` 의 StasisStart 처리는 이후 단계 실패 때 `channelHandler.HangingUp(ctx, cn.ID, ...)` 를 부르는데 이 함수는 먼저 `Get` 으로 채널을 읽는다(`channelhandler/hangup.go:28`). `Get` 은 Redis 캐시를 먼저 보므로(`dbhandler/channel.go:130`) 캐시에 있으면 DB 없이 정리되지만, 캐시에 없으면 DB 조회가 필요하고 그것이 실패하는 순간에는 정리도 실패한다. 이때 `ARIStasisStart` 오류 반환 경로는 정리를 하지 않는다. 또 `channelhandler/db.go` 의 `getWithTimeout` 은 최대 3초 재시도하는 고루틴이라 DB 장애 중에는 worker 를 오래 잡고 풀에 쿼리를 더 만든다. 이는 풀 상한을 도입할 때 대기를 늘리는 요인이다. 파일도 다르다(arieventhandler, channelhandler, callhandler 와 이 변경의 databasehandler 및 서비스 main). 따라서 별도 일감으로 다루는 것이 맞고 이 PR 에 합치면 범위가 커진다.

## 2. 설계

### 2.1 선택 요약

| 항목 | 선택 | 기각한 대안 |
|---|---|---|
| 공용 API | 새 `PoolConfig` 구조체와 `ConnectWithPool(dsn, pool)` 추가. `Connect(dsn)` 의 동작은 바꾸지 않는다 | `Connect` 에 기본값 도입(실측이 없는 32개 서비스의 동작이 다음 배포 때 바뀜), `Connect` 시그니처 변경(호출 파일 62개 영향), 환경변수와 플래그로 값 전달(새 설정 키를 만들지 않는다) |
| 1차 적용 | `bin-call-manager/cmd/call-manager/main.go` 가 `ConnectWithPool` 을 호출. 값은 코드 상수 | flow-manager 동시 적용(임시 포트 고갈의 관측은 call-manager 뿐이고 flow-manager 의 TIME_WAIT 은 0 이었음. 실측 신호가 없어 보류) |
| 공용화 여부 | 공용 `ConnectWithPool`(검증과 단위 시험을 한 곳에 둠) | call-manager `main.go` 가 `Connect` 뒤에 `sqlDB.SetMaxOpenConns` 등을 직접 호출. 변경이 가장 작고 공용 코드가 필요 없다. 풀 값 검증(음수 등)과 시험이 call-manager 안에 남고, 다음 서비스가 필요해질 때 다시 복제된다. 요청이 "공용 databasehandler 의 풀 설정" 이라 공용 API 로 두되 사람 확인에서 이 대안을 선택지로 올린다 |

값은 설정 키가 아니라 코드 상수이다. 되돌리기는 커밋 되돌림 한 번이다(2.6). 공용 기본값은 도입하지 않으므로 이 변경으로 동작이 바뀌는 서비스는 call-manager 하나이다.

### 2.2 call-manager 값과 근거

| 값 | 선택 | 수치 근거 | 기각 대안 |
|---|---|---|---|
| `MaxIdleConns` | 32 | 구독 worker 20 + RPC worker 10 = 30 이 동시에 쿼리할 수 있고, 트랜잭션 보유자(최대 RPC worker 10 중 일부)가 두 번째 연결을 쓰므로 최악 동시 사용은 약 40 이다. 유휴 상한이 정상 부하의 동시성을 대부분 덮어야 연결을 닫고 다시 여는 빈도가 크게 준다. 30 에 여유 2 로 잡았고 최악 40 은 덮지 않는다(그 초과분만 열고 닫는다) | 2(현행, 가설상의 원인), 10(worker 30 보다 작아 초과분이 여전히 열고 닫음), 40(최악까지 유휴로 유지하면 부하 뒤 서버 연결 점유가 커짐) |
| `MaxOpenConns` | 48 | 하한: 트랜잭션 교착 방지. `ChainedCallIDAdd` 와 `ChainedCallIDRemove` 가 트랜잭션 연결 1개를 잡고 두 번째 연결 1개를 기다리므로 교착이 생기려면 트랜잭션 보유자 수가 상한 이상이어야 한다. 호출자는 모두 RPC 핸들러 경로에서 시작하므로(1.3) 보유자는 RPC worker 10 을 넘지 못하고 상한 48 이면 교착하지 않는다. 이 결론은 호출 경로를 정적으로 읽은 것이며 잔여 위험은 교착 시 해당 worker 가 영구 대기하는 것이다. 이 PR 은 트랜잭션 안의 중첩 사용 자체를 없애지 않는다. 최악 동시 사용(약 40)에 여유 8 을 둔 값이다. 상한(설계 2.4): 인스턴스당 48 의 합이 서버 한도 쪽 위험이 된다 | 0(무제한 유지: 서버 보호 없음), 32(최악 동시 사용 약 40 보다 작아 정상 부하에서 대기 발생), 64(두 인스턴스 합이 커져 다른 서비스 여유를 줄임) |
| `ConnMaxLifetime` | 30분 | 서버 `wait_timeout` 이 수 시간이므로 30분은 그 몇 분의 일로 충분히 짧다. 수명 만료는 모든 연결이 같은 시각에 열렸다면 함께 만료될 수 있으나(지터 없음) 최대 48개가 동시에 다시 연결하는 것은 임시 포트 이론 상한(초당 수백 건)보다 훨씬 작아 영향이 무시할 만하다. 목적은 서버나 네트워크 장비가 오래된 연결을 끊는 것의 예방과 장애 복구 뒤 연결 재분산이다 | 1분(재연결 증가), 무제한(현행) |
| `ConnMaxIdleTime` | 10분 | 부하가 끝난 뒤 유휴 32개를 반납해 서버 연결 점유를 줄인다. 부하 중에는 유휴 연결이 계속 쓰이므로 영향이 없다 | 1분(부하 사이 틈에 닫고 다시 열어 TIME_WAIT 압력 증가), 무제한 |

### 2.3 포화 시 대기 동작 ((d))

- `MaxOpenConns` 에 닿으면 `database/sql` 은 대기 요청 큐에 넣고 호출자 ctx 가 끝날 때까지 기다린다(표준 라이브러리 `conn()` 소스 확인). 에러가 아니며 시간 상한은 ctx 가 정한다. call-manager 의 최상위 ctx 는 `Background` 라 상한이 없다.
- 영향의 연쇄: 대기하는 worker 는 응답도 ack 도 하지 못하고, RabbitMQ prefetch 는 worker 수로 잡혀 있어(`consume.go` 의 `Qos(numWorkers)`) 대기가 worker 수만큼 쌓이면 소비가 멈춘다. 그러면 호출하는 서비스의 RPC 가 자체 타임아웃으로 실패하고 구독 이벤트 처리가 지연된다. 즉 포화는 현행의 즉시 오류보다 반드시 완만하다고 말할 수 없고, 같은 시각에 호출자 쪽 오류(타임아웃)로 드러난다. 정량 추정은 하지 못했다.
- 상한 48 은 worker 만으로는 닿지 않는다(최악 동시 사용 약 40). 닿으려면 worker 밖 DB 고루틴(1.3)이 함께 많아야 하며, 그때 위의 연쇄가 시작된다. 이것이 상한 도입의 실제 위험이다.
- 통화 경로 지연 영향: 정상 부하에서는 대기가 없고 유휴 32가 새 연결 생성 비용(핸드셰이크 왕복)을 없애므로 지연은 줄거나 같다. 부하 시점의 실제 영향은 배포 뒤 재측정으로만 확인된다(미확인).
- 이 PR 은 호출부 ctx 에 타임아웃을 추가하지 않는다. 호출부 전반의 ctx 전달 개선은 범위 밖이다.
- 포화와 교착을 알아채는 수단: 새 지표를 추가하지 않는다. 배포 뒤 확인은 이미 있는 관측으로 한다. 서버 쪽에서 call-manager 인스턴스의 연결 수(상한 48 을 지속적으로 채우면 포화), 구독 큐의 적체와 호출자의 RPC 타임아웃 오류 증가(대기가 쌓이는 신호). 풀 상태를 직접 보려면 `database/sql` 의 `DBStats` 를 지표로 노출하는 별도 작업이 필요하다(실측 신호가 생기면 설계).

### 2.4 서버 한도와의 합계 ((a))

- 서비스 인스턴스는 모두 합쳐 약 60여 개이며 모든 인스턴스에 call-manager 수준의 상한을 줄 수 있는 서버 한도가 아니다. 모든 인스턴스에 균등 상한을 두면 인스턴스당 몇 개 수준이라 call-manager 에 작다. 그래서 상한은 call-manager 에만 두고 나머지는 현행(상한 없음, 유휴 2)을 유지한다.
- 서버 한도를 100% 로 두고 일반화한 비교(서버 점검 결과의 비율이며 원자료 수치는 옮기지 않았다):

| 항목 | 한도 대비 |
|---|---|
| 현재 평상시 사용(call-manager 의 평균 약 2개 포함) | 약 40% |
| 관측된 과거 최대 사용(풀 상한이 없던 때) | 약 75% |
| call-manager worker 기준 사용 상한 추정(인스턴스당 약 40, 두 인스턴스) | 약 36% |
| call-manager 상한 합(48 x 2) | 약 44% |
| call-manager 유휴 보유분(32 x 2, 부하 뒤 10분 동안만) | 약 29% |

  부하 중 추정: 평상시에서 call-manager 몫(약 2%)을 뺀 나머지 약 38% 에 call-manager 피크 약 36% 를 더하면 약 74% 로 한도 안이다. 최악: 과거 최대(call-manager 몫을 모르므로 그대로)에 상한 합 44% 를 더하면 한도를 넘을 수 있다. 부하 뒤 10분 동안의 유휴 보유분은 부하 전의 call-manager 몫(약 2%)에서 약 29% 로 늘었다가 되돌아오며, 이 기간에도 평상시 나머지와의 합은 한도 안이다. 풀 상한이 없던 때에도 같은 부하에서 call-manager 가 비슷한 수의 연결을 열었을 것이므로(상한이 없었으므로 더 많았을 수 있다) 상한 도입이 총량을 늘리는 방향은 아니다. 다만 부하 중 서버가 연결을 거절하면 `Too many connections` 로 실패하므로 이를 되돌림 신호에 포함한다(2.6). 상한을 더 낮추면 2.3 의 포화 대기와 2.2 의 교착 여유가 줄어드는 상충이므로 값을 낮추지 않는다.
- 이 한계의 해소는 서버 한도 상향 또는 서비스 전용 계정과 계정별 연결 상한 분리이며 DB 서버 쪽 일이라 이 PR 범위 밖이다(제안만 한다).

### 2.5 적용 방식과 배포 범위 ((c))

- 이 PR 의 변경: `bin-common-handler`(`databasehandler` 와 시험 코드, 이 문서), `bin-call-manager/cmd/call-manager/main.go` 의 호출 한 줄과 상수.
- **이 PR 로 자동 배포되는 서비스: bin-call-manager 하나**(`bin-call-manager/.*` 변경이 그 서비스의 test, build, deploy workflow 를 켠다). 풀 상한은 이 서비스에만 적용된다.
- **잠재 적용 서비스: 없음.** `Connect` 의 동작을 바꾸지 않으므로 `databasehandler.Connect` 를 쓰는 나머지 32개 서비스와 control CLI 는 다음 배포에도 동작이 같다. 필요해진 서비스가 `ConnectWithPool` 로 opt-in 한다.
- 빌드 확인: `replace => ../bin-common-handler` 모듈 39개는 최소 `go build ./...` 로 확인한다(공용 코드에 함수가 추가될 뿐 기존 시그니처는 같다). `SetConnectFunc` 를 쓰는 서비스의 시험도 실행한다(3절).
- control CLI 와 `migrationhandler` 는 영향이 없다.

### 2.6 되돌림 ((e))

- call-manager 만 되돌리기: `main.go` 의 `ConnectWithPool` 호출을 `Connect` 로 되돌리는 커밋을 배포한다(자동 배포). 공용 코드는 그대로 두어도 영향이 없다.
- 전체 되돌리기: 이 PR 의 squash 커밋을 되돌린다. 데이터와 스키마 변경이 없으므로 부작용이 없다.
- 되돌림 신호(배포 뒤 재측정 중): 서버가 연결 수 한도로 연결을 거절함(`Too many connections` 오류 또는 서버의 해당 오류 카운터 증가), call-manager 인스턴스의 서버 연결 수가 상한을 지속적으로 채움, 구독 큐 적체, 호출자 RPC 타임아웃 증가, 같은 부하에서 이전보다 처리량 저하. 어느 하나라도 보이면 call-manager 를 되돌린다.

### 2.7 공용 코드 설계

```go
// PoolConfig is the connection pool setting of the sql.DB that ConnectWithPool opens.
// A field with zero value is not applied and keeps the database/sql default.
type PoolConfig struct {
    MaxOpenConns    int
    MaxIdleConns    int
    ConnMaxLifetime time.Duration
    ConnMaxIdleTime time.Duration
}

func Connect(dsn string) (*sql.DB, error)                       // unchanged
func ConnectWithPool(dsn string, pool PoolConfig) (*sql.DB, error)
```

- `connectFunc` 의 저장 타입을 `func(dsn string, pool PoolConfig)` 로 바꾸고 `Connect(dsn)` 는 빈 `PoolConfig` 로 같은 함수를 부른다(풀 설정 없음, 현행 동작). `SetConnectFunc(f func(dsn string) (*sql.DB, error))` 의 공개 시그니처는 유지하고, 시험이 주입한 함수는 `pool` 을 무시한다. 따라서 sqlite 메모리 DB 를 주입하는 기존 시험에는 풀 설정(특히 상한과 `ConnMaxLifetime`)이 적용되지 않는다. 메모리 DB 는 연결마다 별개 DB 이므로 상한을 올리면 시험이 깨질 수 있어 이 격리가 필요하다.
- 시험 가능성을 위해 `defaultConnect` 의 본문을 비공개 함수 `connectWith(open func() (*sql.DB, error), pool PoolConfig)` 로 분리한다. `defaultConnect(dsn, pool)` 은 `open` 으로 `sql.Open("mysql", dsn)` 을 넘기고, 시험은 같은 패키지에서 `sql.OpenDB(fakeConnector)` 를 반환하는 `open` 을 넘긴다(`mysql` 드라이버 이름은 이미 등록되어 있어 fake 를 같은 이름으로 등록할 수 없고, 실제 서버 없이는 Ping 이 실패한다). `connectWith` 는 `open` 호출 전에 `PoolConfig` 의 값을 검증하고(음수는 오류), `open` 뒤 Ping 전에 풀을 적용한다(Ping 연결도 상한을 따른다). 음수를 거절하는 이유: `SetMaxOpenConns` 의 음수는 무제한, `SetMaxIdleConns` 의 음수는 유휴 없음, 시간 값의 음수는 0 으로 바뀌어 의도와 다른 의미가 되기 때문이다. Ping 실패 시 이미 열린 `*sql.DB` 를 닫는다(현재 `defaultConnect` 는 닫지 않으므로 이 함수를 고치는 김에 같이 닫는다).
- `PoolConfig` 의 0 값은 적용하지 않음이다. `SetMaxIdleConns(0)` 는 유휴 연결을 두지 않는 의미라 위험하므로 0 을 그대로 넘기지 않는다. `MaxIdleConns` 가 `MaxOpenConns` 보다 크면 `database/sql` 이 유휴를 상한으로 줄이므로 별도 검사는 하지 않는다.
- 새 설정 키, 전역 플래그, 지표는 추가하지 않는다.

## 3. 검증 계획 (verify)

설계 단계에서는 시험 코드를 쓰지 않는다. 코딩 단계의 기준:

1. 시험용 fake `driver.Connector` 를 만들어 `connectWith` 에 `sql.OpenDB` 결과를 반환하는 `open` 으로 넘기고 Open 과 Close 횟수를 센다. `connectWith` 결과의 `db.Stats().MaxOpenConnections` 가 설정값이다. 동시에 N개를 열고 모두 반납했을 때 `Stats().Idle` 이 `MaxIdleConns` 와 같다. `ConnMaxIdleTime` 과 `ConnMaxLifetime` 은 짧은 값을 주고 `Stats().MaxIdleTimeClosed` 와 `MaxLifetimeClosed` 카운터가 증가하는지로 확인한다(시각 의존을 피한다).
2. `Connect` 는 풀 설정을 적용하지 않는다(상한 0, 기본 유휴, 수명 무제한).
3. 음수 값은 `sql.Open` 전에 오류를 돌려주고 연결을 열지 않는다. 0 값은 기본값을 유지한다. Ping 실패 시 연결이 닫힌다.
4. `SetConnectFunc` 로 주입한 함수는 풀 설정을 받지 않고 기존 동작을 유지한다. `ConnectWithPool` 로 호출해도 주입 함수는 `pool` 을 받지 않고, 주입한 sqlite 메모리 DB 의 상한이 바뀌지 않는다(기존 시험 통과). 이 시험은 `SetConnectFunc` 를 쓰는 서비스(예: email, message, hook, registrar, transfer, storage, route)의 `go test` 로도 확인한다.
5. 변이 확인(각각 시험이 실패해야 함): `SetMaxOpenConns`, `SetMaxIdleConns`, `SetConnMaxLifetime`, `SetConnMaxIdleTime` 호출을 각각 지움, 0 값 가드를 제거해 0 을 그대로 전달, 음수 거절 제거(또는 검증을 `open` 뒤로 이동), `Connect` 가 빈 구조체 대신 값을 넘기게 변경, Ping 실패 때 닫기를 지움.
6. call-manager 는 `main.go` 에 풀 값을 한 곳의 상수(비공개 `PoolConfig` 변수)로 두고 `runCommand` 가 그것을 `ConnectWithPool` 에 넘긴다. 단위 시험은 그 변수의 값(상한 48, 유휴 32, 수명 30분, 유휴 시간 10분)을 확인한다. `runCommand` 가 실제로 그 변수를 넘기는지는 현재 `runCommand` 를 거치는 시험이 없고(`cmd/call-manager/main_test.go` 에는 `runCommand` 의 연결 단계를 거치는 시험이 없음) 이 PR 이 그 시험을 만들려면 연결 주입 seam 이 더 필요하므로, 코드 리뷰와 빌드로만 확인하며 한계로 기록한다.

## 4. 확인하지 못한 것

- 가설(풀 기본값이 임시 포트 고갈의 원인)과 그 크기. 배포 뒤 같은 부하 재측정으로만 확인한다(이 PR 범위 밖).
- 부하 시점의 서버 연결 수와 컨테이너 TIME_WAIT 시계열.
- 서비스별 DSN 의 시간 제한 파라미터.
- control CLI 와 일부 보조 프로세스(localstt 등)의 DB 사용 여부.
- 풀 상한 도입 뒤 통화 경로 지연의 실측 영향.
- 서버 한도 상향이나 서비스 전용 계정 분리의 필요 여부(DB 서버 쪽 일, 제안만).
