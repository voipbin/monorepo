# VOIP-1790 flow-manager RPC 요청 소비 워커 수 상향

기준: origin/main `ac25f880e`. 이 문서는 공개 저장소 문서이다. 측정 절대값과 서버 연결 한도의 실제 값(그 역산이 가능한 비율 포함)은 쓰지 않는다. 코드 상수에서 나오는 값(워커 수와 그 증가분)은 쓴다.

## 1. 전제 검토 (이슈 분석)

판정: **부분 유효**. 코드 사실은 모두 확인했으나 "flow-manager RPC 대기가 call-manager 구독 핸들러 RPC 왕복(I2) 증가의 일부" 라는 가설은 확인되지 않았다. 이 변경은 여유분 확보와 중첩 경로 고갈 하한 상향이 목적이며 효과를 단정하지 않고 현재 측정 조건의 처리 한계 개선을 주장하지 않는다.

### 1.1 반증하지 못한 주장 (코드 확인)

| # | 주장 | 확인한 코드 |
|---|---|---|
| 1 | RPC 소비 워커 10, 구독 소비 워커 10 | `pkg/listenhandler/main.go` 의 `ConsumeRPC(..., 10, h.processRequest)`, `pkg/subscribehandler/main.go` 의 `ConsumeMessage(..., 10, h.processEventRun)`. 두 파일의 최근 커밋은 lint 와 시험뿐, 열린 PR 없음(확인 시점 `git fetch origin main` 직후 기준) |
| 2 | prefetch 가 워커 수를 따른다 | `bin-common-handler/pkg/rabbitmqhandler/consume.go` 의 `startConsumers`: `Qos(reg.numWorkers, 0, false)`. 같은 `messages` 채널을 워커 수만큼의 고루틴이 경쟁 소비 |
| 3 | RPC 는 처리 전에 ack | `consumeRPCWorker`: `message.Ack(false)` 후 `executeConsumeRPC`. 따라서 큐의 unacked 는 처리 중 수가 아니라 받아 두고 아직 워커가 집지 않은 수(최대 N)이다. 처리 중은 최대 N, 받아 둔 대기는 최대 N |
| 4 | 구독 워커 수는 동시성 조절 수단이 아니다 | `subscribehandler.processEventRun` 은 `go h.processEvent(m)` 후 즉시 nil 을 반환한다. 처리 이벤트는 customer_deleted 하나 |
| 5 | DB 는 풀 설정 없이 열린다 | `cmd/flow-manager/main.go` 의 `commondatabasehandler.Connect`. `database/sql` 기본값(열린 연결 무제한, 유휴 2) |
| 6 | 트랜잭션이 없다 | `pkg/dbhandler` 에 `BeginTx`, `Begin(` 없음. 비시험 `QueryContext` 4곳(`activeflow.go:79,206`, `flows.go:137,204`)은 모두 `Close` 가 짝을 이루고, `flows.go:47` 의 `QueryRowContext(...).Scan` 은 Scan 이 닫는다 |
| 7 | `/next` 는 RPC 워커 안에서 동기 실행된다 | `listenhandler/v1_activeflows.go` 의 `ExecuteNextAction` 호출은 goroutine 이 아니다. 반면 Execute, Continue RPC(`v1_activeflows.go:254`, `:432`)와 `start.go:38`, `db.go:193`, `actionhandle.go:1040,1080` 는 goroutine |
| 8 | `ExecuteNextAction` 은 최대 `maxNextActionLoopCount`(1000) 번 반복한다 | `activeflowhandler/execute.go` 의 `for range maxNextActionLoopCount`. 반복마다 `updateNextAction` 후 `executeAction` |
| 9 | 자기 RPC(fm→fm)가 워커 안에서 동기로 나간다 | `activeflowhandler/db.go` `Create` 의 `FlowV1FlowGet`, Stop 과 `/next` 종료 경로의 `startOnCompleteFlow` → `Create`(`stop.go:46`, `start.go:12-38`, `execute.go:92,101,109,124`), `action.go` 의 `actionGetsFromFlow`, `actionhandle.go` 의 `FlowV1FlowCreate`(connect)와 `FlowV1VariableGet`, `FlowV1VariableSetVariable`(case_create), 변수 해석의 `FlowV1ActiveflowGet`(`substitute.go:140`, `/next` 락 구간과 `variables/substitute` RPC 둘 다). 요청 큐는 flow-manager 자신의 큐이고 기본 대기는 `requestTimeoutDefault`(3초). 전수 표는 3.3 |
| 10 | call-manager RPC 워커는 인스턴스당 10 | `bin-call-manager/pkg/listenhandler/main.go` 의 `ConsumerWorkers` |
| 11 | `rabbitmqhandler_rpc_duration_seconds` 는 대상 라벨이 없어 I2 는 모든 대상의 합이다 | `bin-common-handler/pkg/rabbitmqhandler/metrics.go`. 대상별 비교는 `call_manager_request_process_time{target,resource,method}`(정수 ms 하한) |

### 1.2 보정과 새로 확인한 사실

- **redsync 락은 `executeAction` 을 감싸지 않지만 락 안에서 RPC 가 나갈 수 있다.** `updateNextAction`(`activeflowhandler/db.go:280` 락 획득, `:284-286` `defer ReleaseLock`)의 락 구간은 `GetWithLock`, 변수 조회(`variableHandler.Get`, DB), `SubstituteOption`(`db.go:323`), `updateCurrentAction`(DB 쓰기)이며 `executeAction` 은 락 해제 뒤에 실행된다. 그러나 `SubstituteOption` 은 액션 옵션에 변수 `voipbin.flow.reference_data`(`variablehandler/main.go:17`)가 있으면 `substituteParseDynamic`(`variablehandler/substitute.go:140`)에서 RPC 를 보낸다: `FlowV1ActiveflowGet`(자기 큐, fm→fm), 이어 reference_type 에 따라 `CallV1CallGet`(call-manager) 또는 `ConversationV1ConversationGet`. 옵션에 그 변수가 있는 액션이면 반복마다 락을 쥔 채 RPC 를 기다린다(`FlowV1ActiveflowGet`, `CallV1CallGet` 각각 `requestTimeoutDefault`=3초 한도). 응답 쪽의 `FlowV1ActiveflowGet` 은 락을 쓰지 않는 `Get`(`activeflowhandler/db.go:397`, `dbhandler` 의 `ActiveflowGet`)으로 처리되므로 같은 activeflow 락에 대한 자기 교착은 아니다. 락은 `cachehandler/main.go:60` 의 `redsync.New` 기본값(만료 8초, 재시도 32회, 지연은 난수)을 쓰므로(redsync v4.15.0 `redsync.go`) RPC 대기가 8초를 넘기면(옵션 변수 여러 개와 다중 RPC 의 합) 락이 먼저 만료될 수 있다. 이는 기존 동작이며 이 변경이 바꾸지 않는다. 락 대기는 Redis 대기이며 락 대기 중에는 DB 연결을 잡지 않는다. 락 대기 시간과 락 안 RPC 대기는 같은 activeflow 의 다른 `/next` 가 워커를 점유한 채 기다리는 시간으로 들어간다.
- **락 앞의 DB 읽기.** `dbhandler/activeflow.go:157-175` 의 `ActiveflowGetWithLock` 은 캐시 읽기가 성공하면(`err == nil`) 먼저 `activeflowUpdateToCache`(DB `SELECT` 후 캐시 덮어쓰기)를 실행하고 그 뒤 `cache.ActiveflowGetWithLock` 으로 락을 얻는다. 따라서 `/next` 한 반복은 락 앞의 DB 읽기 1회(캐시 적중 시), 변수 조회 DB 읽기, `updateCurrentAction` 쓰기를 포함한다. 한 워커가 한 시점에 연결 1개라는 결론은 같다(문장 단위, 락 대기 중에는 연결 없음). 범위 밖 관찰: 이 조건(적중 시 DB 재조회)이 의도와 반대로 보인다. 캐시 미스 시에는 `cache.ActiveflowGetWithLock`(`cachehandler/handler.go:109-127`)이 락을 잡은 뒤 `getSerialize` 실패로 락을 풀고 오류를 반환하므로 `/next` 가 오류로 끝난다. 이 카드에서 고치지 않는다.
- **워커 수가 DB 동시성의 상한이 아니다.** Execute, Continue, on-complete(`start.go:38`), `db.go:193` 등 상한 없는 goroutine 이 같은 풀을 쓴다.
- 이미 해결된 것은 없다. 이 주제의 열린 PR 은 없다(`gh pr list --state all` 로 VOIP-1788 이 call-manager 구독 워커를 올린 PR 만 확인).

### 1.3 가설의 상태

별도 읽기 전용 점검 결과: 부하 시험의 통과 구간에서 flow-manager 요청 큐는 포화하지 않았다(대기 거의 없음, 워커 사용률 낮음 추정). 즉 "RPC 대기가 I2 증가의 일부" 가설은 이 측정에서 지지되지 않았다. 시험 flow 는 응답과 종료 액션뿐이라 connect 류 경로(fm→cm→fm 중첩)의 부하는 측정되지 않았다. 따라서 이 변경의 근거는 측정된 포화가 아니라 (가) 여유분 확보와 (나) 중첩 경로의 고갈 하한 상향(3.3)이다. 이 변경이 현재 측정 조건의 처리 한계를 개선한다고 주장하지 않는다.


I2 의 대상별 분포, 측정 중 flow-manager 요청 큐 포화 여부, RPC 처리 시간 구성(DB, call-manager 역호출, CPU)은 확인하지 못했다. flow-manager 컨테이너 CPU 가 낮다는 관측은 CPU 병목이 아니라는 뜻일 뿐 워커 점유 여부를 가르지 못한다. 시험 flow 의 액션 구성은 확인하지 못했다(connect 류 액션이 0건일 수 있다).

## 2. 순서와 의미 변화 확인

- RPC 요청 간 순서 보장은 현재도 없다(`N` 개 워커가 한 채널을 경쟁 소비하고 인스턴스가 둘이다). 같은 activeflow 의 `/next` 호출은 `updateNextAction` 의 락 구간에서만 직렬화되고(`executeAction` 은 락 밖), 순서 어긋남은 `validateCurrentActionID`(현재 액션 id 검증)가 막는다. 이 변경은 두 보호를 바꾸지 않는다.
- R 상향은 같은 activeflow 에 대한 `/next` 가 동시에 더 많이 워커에 올라와 락을 기다릴 수 있는 수를 늘릴 수 있다(워커가 락 대기로 점유됨, 락 안 RPC 대기 포함). 같은 activeflow 에 `/next` 가 겹치는 빈도는 호출자(call-manager 구독 핸들러, 그 밖에 ai-manager 등의 `Continue`, `AddActions`, `ServiceStop`)의 동작에 달렸고 이 변경이 호출 빈도를 올리지는 않는다. 겹침이 얼마나 자주 생기는지는 미확인이다.
- 통화 경로 동작(요청과 응답의 형태, 오류 응답, 호출하는 RPC)은 바뀌지 않고 같은 요청이 동시에 처리되는 수만 늘어난다. 멈춤 조건 "통화 경로 동작이 바뀜" 에 해당하지 않는다고 판단한다.

## 3. 디자인 (결정과 근거)

기호: R = 인스턴스당 RPC 워커, I = 인스턴스 수(2), MaxIdle = `database/sql` 유휴 상한.

### 3.1 선택 요약

| 항목 | 선택 | 기각한 대안 |
|---|---|---|
| RPC 워커 R | 10 에서 **20** 으로. 이름 있는 상수 `listenhandler.ConsumerWorkers`. `rabbitmqhandler` 는 바꾸지 않으므로 prefetch 도 같이 20 | 10 유지(여유분과 고갈 하한 상향 없음), 30 이상(근거 없는 큰 도약. 되돌림 신호를 보고 다음 단계로) |
| 구독 워커 | **10 유지** (조정 불필요, 1.1 의 #4) | 상향(핸들러가 즉시 반환하므로 효과 없음) |
| DB 풀 | **변경 없음**(무제한, 유휴 2 유지). 판단은 3.2 | 풀 상한 도입, 유휴 상한 상향 |
| 설정 키, 환경변수, 전역 플래그 | 추가하지 않음(코드 상수) | 환경변수 |

R=20 은 "측정으로 도출한 값"이 아니며 포화 관측에 근거하지도 않는다(1.3). 근거는 (가) 여유분 확보(능력 상한이 `I x R / s` 에 비례, s = 워커당 처리 시간), (나) DB 풀이 상한 없는 구조여서 상향이 DB 풀 기준의 새 대기 지점을 만들지 않으며(Redis 풀은 3.4), (다) 값 하나의 되돌림으로 원복된다는 점, (라) 3.3 의 중첩 경로 고갈 하한이 R 에 비례해 올라간다는 점이다. 20 이 아니라 더 큰 값이어야 하는지는 측정 뒤에 정한다.

### 3.2 DB 연결 영향 산정 (인수 조건 2)

**워커 한 개의 풀 사용.** RPC 워커는 한 시점에 연결을 최대 1개 잡는다(트랜잭션 없음, 문장 단위, rows 는 `Close` 와 짝). 락 대기와 RPC 대기 중에는 연결을 잡지 않는다.

**인스턴스당 동시 연결 상한 추정.** `R + G` 이다. G 는 워커 밖 goroutine 중 그 시점에 DB 문장을 실행 중인 수(Execute, Continue, on-complete, `db.go:193`, `actionhandle.go:1040,1080`)로 상한이 없고 요청 도착률에 비례한다. 워커 몫은 R 이다. 이 변경은 최악 워커 몫을 `I x 10` 에서 `I x 20` 으로 올린다(+`I x 10`). `/next` 반복 안의 DB 문장(`updateCurrentAction` 쓰기와 캐시 미스 읽기)과 락 대기는 한 워커가 한 시점에 최대 1개 연결이라는 위 사실에 포함되며, 락 대기는 연결을 점유하지 않는다. 풀이 무제한이므로 상향은 새 풀 대기를 만들지 않는다.

**서버 한도에 주는 영향.** 이 변경의 최악 증가분은 인스턴스 수 x 10(두 인스턴스 합 20 연결)이다. 모든 워커가 같은 순간 DB 문장을 실행한다는 최악 가정이며 실제는 문장 시간이 짧아 훨씬 작다. 풀에 상한이 없으므로 증가분은 새 풀 대기를 만들지 않고 서버 쪽 연결 수로만 나타난다. 서버 한도의 실제 값과 이 증가분을 더한 뒤의 여유는 확인하지 못했고 이 문서에 쓰지 않는다. 이 변경은 서버 한도 상향을 필요로 하지 않는다고 판단하나(최악 증가분이 작다는 판단이며 한도 여유는 배포 전 별도 확인), 한도 대비 여유는 배포 전 별도로 확인할 사항이다(4.5). 서버가 연결을 거절하면(`Too many connections`) 3.5 의 되돌림 신호이다.

**풀 상한을 둘지 판단: 두지 않는다.** 이유: (1) 상한을 두면 풀 대기에 시간 상한이 없다(`processRequest` 의 ctx 는 `Background`). 대기는 워커 지연으로 번지고 워커는 응답 전이라 prefetch 가 막혀 호출자 RPC 가 시간 초과로 실패한다(1785 설계 2.3 과 같은 연쇄). (2) 상한이 막을 위험이 이 서비스에서 확인되지 않았다(서버 연결 거절 여부는 확인하지 못했다. 한도 여유는 배포 전 별도 확인). (3) 트랜잭션이 없으므로 call-manager 의 `CallTXStart` 같은 "보유자가 두 번째 연결을 기다리는" 교착 구조는 없다. 따라서 상한을 두어도 교착은 생기지 않으나(연결 보유자는 DB 서버 응답 외의 것을 기다리지 않는다) 이득이 없고 대기 연쇄 위험만 더한다.

**유휴 상한(MaxIdle)을 올릴지 판단: 올리지 않는다(트리거만 정의).** 유휴 2 는 문장 동시성이 2 를 넘을 때마다 연결 생성과 종료를 일으킨다. R 상향은 이 빈도를 올릴 수 있으나 call-manager 에서 관측된 임시 포트 고갈 가설(1785 1.2)은 flow-manager 에서 신호가 없었다(1785 설계: flow-manager 의 TIME_WAIT 은 0). 실측 신호 없는 선제적 확장이므로 이 변경에 넣지 않는다. 트리거: 배포 뒤 flow-manager 컨테이너의 DB 대상 TIME_WAIT 증가, 로그의 `cannot assign requested address`, 서버 측 flow-manager 연결 수의 급한 진동. 발동 시 `ConnectWithPool` 로 `MaxIdleConns = R + 2`(22)와 `ConnMaxIdleTime` 만 설정하는 별도 변경(상한 `MaxOpenConns` 는 계속 두지 않음)을 설계한다.

### 3.3 중첩 RPC 영향 산정 (인수 조건 3)

**용어.** 외부 점유 = 한 요청이 워커 1개를 잡은 채 다른 RPC 응답을 기다리는 것. "단" = 한 요청 체인이 동시에 잡는 워커 수.

**워커 안 동기 RPC 표.** `reqHandler` 를 쓰는 패키지는 `activeflowhandler`, `flowhandler`, `variablehandler` 셋이며(grep), 이 셋의 호출을 처리 경로별로 나눈 것이다. 줄 번호는 조사 시점의 값이며 표는 판단 근거용 대표 목록이다(대상 서비스 쪽의 동기성과 한도는 조사하지 못한 항목이 있다).

| 경로(워커 안에서 동기) | 나가는 RPC 대상 | 한도 | flow-manager 로 재진입 |
|---|---|---|---|
| `ActiveflowCreate`(`db.go` Create) | fm 자기 `FlowGet`(`db.go:57`) | 3초 | 자기 큐 |
| Stop RPC 와 `DELETE /v1/activeflows/{id}`(`v1_activeflows.go:152` → `Delete` `db.go:340` → 종료 전이면 `Stop`), `stop.go:46` → `start.go:12-38` `startOnCompleteFlow` → `Create`, `/next` 안의 `stopWithoutReturn`(`execute.go:92,101,109,124`) | on_complete 흐름이 있으면 fm 자기 `FlowGet`. 실행은 goroutine 이라 점유 밖 | 3초 | 자기 큐 |
| `/next` 락 구간 `SubstituteOption`(변수 `voipbin.flow.reference_data`, `substitute.go:140`) | fm 자기 `ActiveflowGet`, 이어 call-manager `CallGet` 또는 conversation-manager `ConversationGet`. **락 보유 중** | 3초 | 자기 큐(락 없는 `Get`) |
| `variables/substitute` RPC(`listenhandler/v1_variables.go:146` → `substituteParseDynamic`) | 위와 같은 RPC. 락 없음. 호출자는 ai-manager | 3초 | 자기 큐 |
| `/next` 의 `executeAction`(`actionhandle*.go`) | call-manager(`CallV1`, 쓰기와 읽기 혼재: CallsCreate `:558,968`, ConfbridgeCreate `:499`, PushRing `actionhandle_connect_pushring.go:45,84`, Call 읽기 `:162,216,694,1357`), ai-manager(`:1121` AIcall Start **30초**, `:1211`, `:1269`), queue-manager(`:798,815`), conference-manager(`:462`), transcribe-manager(`:701,754`), message-manager(`:916,918`), email-manager(`:1179`), contact-manager(`:1419,1428,1432`), interpret-manager(`actionhandle_interpret.go:131,163,186,208`), conversation-manager(`ConversationV1MessageSend` `:1072`, `opt.Sync` 일 때만 동기이고 아니면 `:1080` goroutine, `ConversationV1ConversationGet` `:1366`), webhook-manager(`:1035`, `opt.Sync` 일 때만 동기이고 아니면 `:1040` goroutine), 자기 `FlowCreate`, `FlowV1Variable*`(`:532,953,1392,1428`), 자기 `FlowGet`(`action.go:16` `actionGetsFromFlow`, 호출 `actionhandle.go:126`) | 기본 3초, AIcall Start 30초(호출 인자), 그 밖은 각 호출의 한도(미조사 항목은 미확인) | ai-manager(`ActiveflowGet`, `VariableGet`, `FlowCreate`, `AddActions`, `Continue`, `ServiceStop` 등), queue-manager(`FlowCreate`, `UpdateForwardActionID`, `ServiceStop`), transcribe-manager(`ActiveflowCreate`, `Execute`), call-manager(CallsCreate 경로의 `ActiveflowCreate`) |
| `flowhandler` 의 `Create`, `Delete`, `DirectHashRegenerate`(`db.go:113,155,267`, `direct_hash.go:32,41`) | direct-manager | 기본 | 없음 |

워커 안에서 외부 RPC 가 없는 것(코드로 확인): `SetForwardActionID`(락 안에서 DB 만, `CallV1CallActionNext` 는 goroutine `db.go:197-198`), `PushActions`, `AddActions`, `ServiceStop`, activeflow 의 `Get`과 `List`와 count, flows 의 `Get`, `Update`, `UpdateActions`, `ActionGet`, `List`, variables 의 `Get`, `Set`, `Delete`.

**(a) fm→fm 자기 RPC 의 중첩과 고갈.** 자기 RPC 를 보내는 체인은 위 표의 자기 큐 항목 전부다. 모두 외부 점유 1단 + 자기 RPC 1단(2단)이며 반복에서 누적되지 않는다(한 번에 한 자기 RPC 를 순차로 보냄). `/next` 한 건의 점유 시간은 반복 수 x (락 구간 + 액션 실행 시간)이고 액션 실행 시간은 위 표의 대상 서비스 응답 시간과 한도(최대 30초)에 달렸다. 반복 수의 분포는 `flow_manager_activeflow_execute_iterations` 로 보며 미측정이다(상한 1000).

고갈 하한(인스턴스 단위): 한 인스턴스의 워커 R 개가 모두 외부 점유로 자기 RPC 응답을 기다리고, 그 응답을 처리할 요청이 같은 인스턴스의 받아 둔 버퍼에 있으면 그 요청은 워커가 비기 전까지 시작되지 못한다(처리 전 ack 이므로 다른 인스턴스로 재배분되지 않음). 이때 호출은 한도(자기 RPC 는 기본 3초)로 끝난다(영구 교착이 아니라 시간 초과 실패). 필요한 동시 외부 점유 수의 하한은 인스턴스당 R 이다. R 을 올리면 같은 부하에서 이 고갈의 하한이 10 에서 20 으로 올라 확률이 낮아진다(단조 감소, 새 구조 없음). 다만 prefetch 도 R 로 같이 커지므로 포화한 인스턴스에서 받아 두고 대기하는 요청 수와 고갈 시 영향받는 요청 수도 R 에 비례해 늘어난다. 정량 확률은 외부 점유 도착률과 점유 시간 분포(미측정)에 달려 계산하지 못했다.

**(b) 다른 서비스로 나갔다가 flow-manager 로 재진입하는 순환.** 순환은 fm 워커(`/next` 안의 액션) → 대상 서비스 워커 → fm 워커(재진입 호출, 필요하면 → 자기 RPC) 형태이며 대상은 call-manager(CallsCreate 의 `outgoing_call.go:275` `ActiveflowCreate`), ai-manager, queue-manager, transcribe-manager 이다(위 표의 마지막 열. 대상 쪽 호출은 `bin-ai-manager/pkg/aicallhandler`, `bin-queue-manager/pkg/queuecallhandler`, `bin-transcribe-manager/pkg/transcribehandler` 의 `FlowV1` 호출로 확인, 이 서비스들의 워커 수와 호출 시점의 동기성은 조사하지 못했다). 시험 flow 의 액션 구성은 확인하지 못했다. 이들 액션이 없으면 순환 경로는 0건이다(미확인).

- 양쪽 고갈 조건: fm 의 외부 점유가 `I x R` 개 워커를 모두 채우고, 대상 서비스의 워커가 모두 fm 응답을 기다릴 때 서로 한도까지 멈춘다. fm 의 `I x R` 을 올리면 이 상태가 되려면 필요한 동시 체인 수가 `I x 10` 에서 `I x 20` 으로 늘어 fm 쪽 필요 조건이 어려워진다. 반대로 대상 서비스의 워커 수는 이 변경이 바꾸지 않는다(call-manager 는 `I x 10`).
- **새로 드러나는 위험:** (1) fm 상향으로 대상 서비스로 가는 동시 요청이 늘어 대상 서비스의 워커(고정)가 포화하면 응답이 늦어져 fm 워커 점유 시간이 길어질 수 있다. 이때 지연이 대상 서비스의 RPC 큐로 옮겨 가고 상향의 효과는 줄어든다. (2) 점유 시간의 큰 몫이 AIcall Start 의 30초 한도 같은 느린 대상 호출인지는 알 수 없으며 상향의 효과의 크기와 방향은 측정 대상이다. 둘 중 무엇인지는 대상별 응답 시간(`call_manager_request_process_time` 은 call-manager 가 보낸 요청 기준이다. flow-manager 가 보낸 요청의 대상별 시간은 같은 요청 처리 지표를 flow-manager 쪽에서 본다. 지표의 네임스페이스는 `NewRequestHandler` 에 넘기는 서비스 이름(`requesthandler/main.go` 의 `NewRequestHandler` 가 `GetMetricNameSpace(publisher)` 로 만든 값을 `initPrometheus` 에 넘김)이므로 flow-manager 는 `flow_manager_request_process_time{target,resource,method}` 로 추정하며 배포 전에 지표 이름을 확인한다)과 큐 지표로만 알 수 있다. "대상 서비스의 워커 조정 없이는 안전하지 않거나 효과가 없다" 는 판단의 정적 근거는 없으므로 멈춤 조건으로 보지 않고 확인하지 못한 것으로 두고 측정 지표로 넘긴다.
- 권고(구현하지 않음, 범위 확대): (1) 자기 RPC(`FlowV1FlowGet`, `FlowV1ActiveflowGet` 등)를 프로세스 안 호출로 바꾸면 fm→fm 단이 없어진다. (2) 대상 서비스의 RPC 워커 조정은 별도 일감.

### 3.4 그 밖의 자원

- Redis 클라이언트 풀(`pkg/cachehandler` 의 풀 크기는 기본값)은 워커와 goroutine 이 공유한다. R 상향으로 풀 대기가 생길 수 있다(미확인, 측정으로).
- RabbitMQ: 요청 큐 prefetch 가 R 로 같이 오른다. 응답은 replier 채널로 나가고 채널 수는 늘지 않는다.
- 재시작과 롤링 배포: RPC 는 처리 전 ack 이므로 종료 시 처리 중이던 최대 R 건과 받아 둔 최대 R 건의 응답이 호출자 시간 초과로 끝난다. R 에 비례해 커진다(기존 위험의 크기만 변함).

### 3.5 되돌림과 트리거

- 되돌림: `listenhandler.ConsumerWorkers` 를 10 으로 되돌리는 커밋을 배포한다(자동 배포). 데이터와 스키마 변경 없음.
- 되돌림 신호: RPC 시간 초과 수와 호출자 오류 증가, DB 서버 연결 거절, flow-manager 컨테이너 TIME_WAIT 이나 `cannot assign requested address` 증가, call-manager RPC 큐 적체 증가.
- 다음 단계 트리거: (가) 3.2 의 유휴 상한 트리거, (나) call-manager RPC 큐 적체가 보이면 call-manager RPC 워커 조정을 별도 일감으로, (다) 자기 RPC 시간 초과가 보이면 3.3 의 권고 (1) 을 별도 일감으로.

## 4. 설계 (구현 계획과 검증)

### 4.1 변경 파일

| 파일 | 변경 |
|---|---|
| `pkg/listenhandler/main.go` | `const ConsumerWorkers = 20`(타입 없는 상수, 주석에 prefetch 가 같은 값이 되는 점과 되돌림 신호 참조를 적음). `ConsumeRPC(..., 10, ...)` 의 리터럴을 이 상수로 교체 |
| `pkg/listenhandler/coverage90_test.go` | `ConsumeRPC` 모의 기대값의 10 을 `ConsumerWorkers` 로 교체 |
| `pkg/listenhandler/consumer_workers_test.go` | 새 시험(4.2) |
| `docs/architecture.md` | RPC 소비 서술에 워커 수 상수와 prefetch 연동 한 문장 추가(`pkg/listenhandler/main.go` 변경에 대응) |
| `docs/plans/2026-12-16-voip-1790-rpc-worker-count-design.md` | 이 문서 |

바꾸지 않는 것: `bin-common-handler`, 구독 워커 10, DB 풀, 설정 키와 환경변수. RST 문서, 스키마, API 는 변경 없음.

### 4.2 시험 계획

- `Test_ConsumerWorkers`: 상수 값이 리터럴 20 임을 고정(변경 의도 고정).
- 기존 `ConsumeRPC` 모의 기대값(`coverage90_test.go`)이 상수를 쓰므로 호출 인자가 상수가 아닌 값이면 gomock 이 실패한다. `Run` 이 상수를 `ConsumeRPC` 의 워커 수 인자로 넘긴다는 것을 이 시험이 고정한다.
- 변이 확인(scratch 복사본): (a) 상수를 26 으로 → `Test_ConsumerWorkers` 실패, (b) `ConsumeRPC` 호출 인자를 리터럴 10 으로 되돌림 → `coverage90_test.go` 의 해당 시험이 실패(`ConsumeRPC` 가 고루틴 안에서 불려 gomock 실패가 그 고루틴에서 끝나므로 로그 대기 5초 시간 초과로 실패하며 즉시 실패가 아니다).
- RED 확인: 상수가 없으면 컴파일 오류로 실패.
- 한계: 리터럴이 값과 같아도 "상수를 참조하는지"는 값 고정으로만 보장된다. 호출 인자 일치는 모의 기대값이 보장한다. 이 변경은 버그 수정이 아니라 상수 상향이므로 수정 전 실패 재현은 값 고정 시험의 RED(컴파일 오류, 값 불일치)로 대체한다.

### 4.3 검증 절차

`bin-flow-manager` 에서 루트 CLAUDE.md 순서: `go mod tidy`, `go mod vendor`, `go generate ./...`, `go test ./...`, `golangci-lint run -v --timeout 5m`. 추가로 `go test -race ./...`. `git diff go.mod go.sum` 가 비어야 한다. `vendor/` 는 커밋하지 않는다. `git fetch origin main` 뒤 충돌을 확인한다.

### 4.4 배포 뒤 측정 지표 (이 변경 밖, 별도 측정)

- flow-manager 요청 큐 ready 와 unacked(unacked 는 대기 수, 새 상한은 인스턴스당 `ConsumerWorkers`), call-manager 구독 큐 ready, call-manager 구독 핸들러 처리 시간 I1 과 RPC 왕복 I2.
- `call_manager_request_process_time` 와 `flow_manager_request_process_time`(추정 이름, 위) 의 target 별 `_sum/_count`(정수 ms 하한, 대상 간 상대 비교용), `rabbitmqhandler_rpc_duration_seconds`(대상 라벨 없음, 모든 대상의 합).
- `flow_manager_receive_request_process_time`(콜백 시간만, 정수 ms 라 `_sum/_count` 와 큐 지표를 함께 봄), `flow_manager_action_exeucte_duration`(코드의 철자 그대로), `flow_manager_activeflow_execute_iterations`.
- RPC 시간 초과 수, DB 연결 수(서버 측 flow-manager 연결 수와 컨테이너 TIME_WAIT), call-manager RPC 큐 ready 와 unacked, Redis 풀 대기.
- 판정은 같은 부하의 이전 측정과 상대 비교로 한다(절대 임계는 측정 뒤).

### 4.5 한계와 확인하지 못한 것

- 이 변경의 효과 여부(미확인이며 개선을 주장하지 않는다). connect 류 경로의 부하는 측정되지 않았다.
- 시험 flow 의 액션 구성(connect 류 유무), `/next` 반복 수의 분포, 자기 RPC 고갈의 실제 발생률.
- 서버 연결 한도의 실제 값과 상향 뒤 여유(이 변경은 서버 설정을 바꾸지 않는다. 배포 전 별도 확인 사항).
- `Run` 이 상수를 넘기는지는 시험으로 고정하나 실제 RabbitMQ 소비 동작은 시험하지 못한다(운영 부하 필요).
