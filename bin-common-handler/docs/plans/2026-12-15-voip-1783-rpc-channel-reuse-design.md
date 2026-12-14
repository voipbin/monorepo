# VOIP-1783 공용 RPC 와 발행 경로의 AMQP 채널 재사용, 호출별 응답 큐 제거

## 1. 전제 검토

판정: **유효**. 기준은 origin/main `012476868`(VOIP-1782 squash 포함)이다. 아래 전제를 코드로 확인했다.

### 1.1 반증하지 못한 주장

| # | 주장 | 확인한 코드 (`bin-common-handler/pkg/rabbitmqhandler`) |
|---|---|---|
| 1 | `RequestPublish` 는 RPC 1건마다 채널 open, 이름 없는 exclusive 자동 삭제 응답 큐 declare, consume, 발행, close 를 한다 | `publish.go:55`(`Channel()`), `:59-61`(deferred `Close`), `:64-71`(`QueueDeclare("", false, true, true, ...)`), `:77-85`(`Consume`, autoAck true), `:94-105`(발행) |
| 2 | 채널 open, declare, consume, close 에는 시간 상한이 없고 응답 대기만 ctx 로 제한된다 | `publish.go:110-119`(`select` 가 `ctx.Done()` 와 응답 채널만 본다). 발행은 `context.Background()`(`:95`) |
| 3 | `publishExchange` 는 발행마다 채널을 열고 닫는다 | `publish.go:16`, `:20-22`. 직접 호출자: `EventPublish`(`:133`), `RequestPublishWithDelay`(`:147`), `EventPublishWithDelay`(`:161`), 재시도 재발행(`consume.go:169`, `amqp.Persistent`). `EventPublish` 의 호출자: `notifyhandler/publish.go:221, :283, :294`(`publishDirectEvent` 포함)와 `requesthandler/publish_event.go:31`, 지연 이벤트는 `notifyhandler/publish.go:329`. 즉 `publishExchange` 의 본문을 바꾸면 영향은 `RequestPublish` 보다 넓어 모든 서비스의 이벤트 발행이 된다 |
| 4 | 서버 응답 두 경로가 응답마다 채널을 연다 | `consume.go:311-317`(정상 응답), `:362-369`(`publishRPCErrorResponse`). 둘 다 기본 exchange 에 `message.ReplyTo` 로 발행 |
| 5 | `RequestPublish` 는 `CorrelationId` 를 설정하지 않고 서버는 되돌려 준다 | 요청 `publish.go:100-104`(필드 없음). 응답 `consume.go:335`, `:379`(`CorrelationId: message.CorrelationId`). |
| 6 | VOIP-1782 발행 전용 장수 채널 API 가 있고 asterisk-proxy 이벤트에만 적용되었다 | `publisher_channel.go:73`(`EventPublishOnPublisherChannel`). 호출자는 `notifyhandler/publish.go:317`(`publishDirectEventRaw`) 하나이고 그 호출자는 `PublishEventRaw`, 프로덕션 호출자는 `voip-asterisk-proxy/pkg/eventhandler/ari_handler.go:85` 하나다 |
| 7 | amqp091 버전 | `bin-common-handler/go.mod:81` `v1.14.0` |
| 8 | `RequestPublish` 의 프로덕션 호출자는 `requesthandler` 하나다 | `requesthandler/send_request.go:76`(`sendDirectRequest`). 지연 요청은 `:88` |
| 9 | `replace => ../bin-common-handler` 모듈 39개, 자동 배포 서비스 35개 | 39개 = 자동 배포 35개 + `voip-asterisk-proxy`, `voip-rtpengine-proxy`, `voip-kamailio-proxy` + `bin-common-handler` 자신(`go.mod:11` 이 자기 자신을 replace). `comm` 으로 두 목록을 대조해 확인했다(자동 배포인데 replace 가 아닌 서비스는 없음). `.circleci/auto-deploy-services.txt:5-8` 헤더가 자동 배포 대상에서 제외한 4곳 중 `bin-trigger-sender` 는 `bin-common-handler` 를 replace 하지 않는 자체 클라이언트라 39 밖이고 이 변경의 대상이 아니다.  세 proxy 는 모두 `pkg/listenhandler` 에서 `ConsumeRPC` 를 쓰므로 서버 쪽 변경의 반영 시점이 다른 서비스는 이 3곳이다 |
| 10 | 서비스 이미지는 빌드 때 소스에서 공용 코드를 가져온다 | `bin-call-manager/Dockerfile:9` 의 `go mod vendor`. 따라서 공용 함수 본문 변경은 replace 모듈의 다음 배포에 잠재 적용된다 |

### 1.2 틀리거나 보정이 필요한 주장

- `publisher_channel.go` 는 Publish 전용이다(`publisher_channel.go:104` 외 RPC 호출 없음). 단 이 채널은 `publisherState` 하나가 `rabbit.publisher` 필드에 고정되어 있어(`main.go:135`) 용도별로 둘 이상 만들 수 없다. 설계에서 다룬다.
- 서버 응답 경로의 `consume.go:311-344` 와 `:350-384` 에는 채널 재사용 장치가 없다. 맞다.
- 현재 서버 응답 의미(변경 시 보존할 기준): `res == nil` 이면 `ReplyTo` 가 있어도 응답하지 않고 nil 을 반환한다(`consume.go:300-303`). 핸들러 오류이면 `publishRPCErrorResponse` 로 500 을 보낸다(`:296-298`). 채널을 연 뒤 `json.Marshal` 이 실패하면 응답 없이 반환하고(`:311-325`) 호출자는 ctx 만료까지 기다린다. 존재하지 않는 큐로 발행하면 `mandatory=false` 라 조용히 버려지고 호출자는 ctx 만료까지 기다린다.
- 현재 호출자 의미: `RequestPublish` 는 응답의 `CorrelationId` 를 검사하지 않는다(exclusive 큐라 필요가 없었다. 고정 큐나 direct reply-to 에서 처음 필요해진다). 연결이 끊겨 응답 채널(`chanRes`)이 닫히면 `<-chanRes`(`publish.go:113`)가 빈 값으로 풀려 빈 본문의 `json.Unmarshal` 오류로 끝나며 연결 끊김과 구별되지 않는다. 이 오류 모양은 새 방식에서 명시적인 오류로 바뀌므로 설계 (a), (c) 에서 다룬다.
- `amqpChannel` 인터페이스(`main.go:43-61`)는 mock 용 추상화이므로 새 메서드를 쓰면 이 인터페이스와 `go generate` 가 만드는 `MockamqpChannel`(`mock_rabbitmqhandler.go`), `main_test.go` 의 손으로 쓴 채널 대역들을 함께 넓혀야 한다(모듈 밖 영향 없음, 비공개 타입).
- `SockHandler` 의 구현체는 `rabbit` 하나이며(`sockhandler/main.go` 의 `defaultRabbitFactory`) 테스트용 주입점은 `SetRabbitFactory` 이다. `MockSockHandler`(`mock_sockhandler.go`)는 대부분의 모듈 테스트가 쓰므로 `SockHandler` 인터페이스의 시그니처를 바꾸면 영향이 전 모듈이다. 그래서 새 능력은 인터페이스를 늘리지 않는 선택 인터페이스로 둔다(VOIP-1782 와 같은 선택, 설계 2.1).
- 재연결과 재등록 경로(채널 캐시가 얽히는 곳): `Close()` 는 큐와 exchange 의 채널만 닫고 연결을 닫는다(`main.go:212-240`). `reconnector` 는 `connect()`, `redeclareAll()` 만 부르고 발행 채널 상태를 건드리지 않는다(`main.go:244-259`). VOIP-1782 의 발행 채널은 사용 시점에 연결 교체를 감지해 지연 폐기한다(`publisher_channel.go:142-160`). `healthChecker` 는 `r.connection.Close()` 로 재연결을 강제한다(`main.go:326-340`). `connect()` 는 `r.mu` 로 `r.connection` 을 쓰지만 `RequestPublish`, `publishExchange`, `executeConsumeRPC` 등은 잠금 없이 읽는다(`main.go:295-308` 의 주석이 기존 경합으로 명시). 새 캐시는 `connectionGet()` 으로 읽는다. `ConsumeRPC`(`consume.go:232-254`)는 `registerConsumer` 로 등록을 큐당 1건 저장하고 `startConsumers` 로 `Qos`, `Consume` 을 부르며, 재연결 때 `reconsumerAll` 이 같은 `startConsumers` 를 최대 3회 재시도한다(`main.go:393-417`). 등록 구조체(`consumerRegistration`)가 재등록 입력이므로 서버 응답 방식 선택은 이 구조체를 거쳐야 재연결 뒤에도 유지된다.
- 이미 해결된 것은 없다. 저장소의 열린 PR 과 머지된 PR 에서 같은 변경을 찾지 못했다. `git log` 로 최근 변경된 `rabbitmqhandler` 는 VOIP-1782(발행 전용 채널)가 마지막이고 RPC 와 서버 응답 경로는 건드리지 않았다.

### 1.3 영향 범위와 숨은 가정

- 호출자 `RequestPublish` 의 서버는 `ConsumeRPC` 를 쓰는 모든 서비스(`bin-common-handler` 밖의 `ConsumeRPC` 호출 37곳)이며 모두 응답을 기본 exchange 에 `ReplyTo` 를 라우팅 키로 발행하는 같은 구현이다. RPC 서버가 다른 구현인 곳은 없다(저장소 안 `ReplyTo` 사용처 확인: `rabbitmqhandler` 와 `bin-trigger-sender` 의 자체 클라이언트(별도, 이 변경 대상 아님), 나머지는 AI 메시지 도메인의 무관한 필드).
- amqp091 v1.14.0 의 `Channel.call`(`channel.go:339-378`)은 요청 송신과 응답 수신 사이를 잠그지 않아 같은 채널에서 동기 메서드(`QueueDeclare`, `Consume`, `QueueBind` 등)를 동시에 부르면 응답이 뒤섞일 수 있다. `bin-api-manager/pkg/websockhandler/scoperefcount.go:39-48` 의 주석(v1.10.0 기준)과 `queue.go` 의 전용 채널 우회(VOIP-1431)가 같은 사실이다. `Publish`(`channel.go:1844`, `PublishWithContext` `:1886`, `PublishWithDeferredConfirm` `:1901-1955` 가 `ch.send` 만 부름)는 `call` 을 쓰지 않는 비동기 송신이라 공유해도 이 문제가 없다. 따라서 재사용하는 채널에는 동기 메서드를 채널을 공유하기 전 한 번만 부르고 이후에는 `Publish` 만 부른다는 것이 설계 제약이다(설계 2.3).
- "호출자만 바꾸면 서버 호환" 은 `CorrelationId` 를 서버가 되돌려 주는 것(위 5)에 의존한다. 서버 두 경로 모두 되돌려 준다.
- direct reply-to 가 "현재 RabbitMQ 버전과 서버 응답 방식에서 동작하는가" 는 일회용 로컬 컨테이너로 확인했다(2.2 의 확인 결과 표). 전제 조건: 브로커가 direct reply-to 를 허용해야 하며, 거부하면 새 방식을 켠 서비스의 RPC 는 모두 실패한다. 특정 배포 환경의 브로커 설정은 이 문서가 확인한 범위 밖이다.
- 브로커의 채널과 큐 churn 은 이 문서에서 수치로 다루지 않는다. 확인하지 못한 것: 이 변경으로 RPC 지연이 실제로 줄어드는지(배포 뒤 측정으로 확인).

## 2. 설계

목표: 호출자 한 프로세스의 RPC 호출, 이벤트 발행, 지연 발행, 서버 응답 발행이 건마다 채널을 열고 닫지 않게 하고, RPC 마다 임시 응답 큐를 만들지 않는다. 이번 PR 에서 새 방식을 켜는 서비스는 `bin-call-manager` 와 `bin-flow-manager`(2.9 의 B 안)이다.

### 2.1 선택 요약

| 항목 | 선택 | 기각한 대안 |
|---|---|---|
| 응답 수신 | RabbitMQ direct reply-to(`amq.rabbitmq.reply-to`). 연결당 장수 RPC 채널 하나, 응답 상관은 `CorrelationId` | (A) 연결당 고정 exclusive 응답 큐. (B) RPC 채널 풀. (C) 현행 유지 |
| 요청 발행 채널 | direct reply-to 의 제약상 응답을 consume 하는 같은 채널(RPC 채널)에서 발행 | 발행만 VOIP-1782 발행 채널에서 하기(기각: direct reply-to 는 같은 채널이어야 함) |
| 이벤트와 지연 발행 | VOIP-1782 발행 전용 채널(`publisher`) 재사용 | `publishExchange` 본문 변경(기각) |
| 서버 응답 발행 | 같은 발행 채널 구현을 쓰는 별도 인스턴스(`replier`) | 이벤트와 같은 채널 공유(기각: 2.5) |
| 적용 방식 | (e) 의 (i) 코드 opt-in. 새 메서드와 선택 인터페이스, `sockhandler.WithChannelReuse` 래퍼를 서비스 `main.go` 에서 한 줄로 씌움 | (ii) 기존 함수 직접 변경(기각: 39개 모듈 잠재 적용) |

direct reply-to 를 고른 근거와 대안 기각 이유:

- 로컬 일회용 브로커로 동작을 확인했다(`probe`, 아래 2.2 의 표). 3.13.7 과 4.4.1 모두에서 (1) 한 채널에서 `Consume("amq.rabbitmq.reply-to", autoAck=true)` 후 같은 채널로 `ReplyTo: "amq.rabbitmq.reply-to"` 요청을 발행하고, (2) 서버가 지금과 같은 방식(기본 exchange, 라우팅 키 = 받은 `ReplyTo`, `CorrelationId` 되돌림)으로 새 채널에서 응답하든 장수 채널에서 응답하든 요청 채널의 consume 로 도착했고, (3) 50 동시 5,000 건 응답이 모두 `CorrelationId` 로 정확히 매칭되었다.
- 큐 객체가 없다. RPC 마다 `QueueDeclare` 와 자동 삭제가 사라지고 프로세스당 큐 선언도 없다. 재연결 때 재선언할 상태도 없다.
- (A) 고정 응답 큐: 동작하지만 연결마다 서버 이름 큐 1개를 선언하고 재연결 때 재선언해야 하며 브로커에 큐 객체가 남는다. 응답을 같은 채널에서 받아야 한다는 제약이 없다는 장점은 이 설계에서 필요 없다. direct reply-to 가 운영 브로커에서 거부되면(2.5 의 트리거) 그 대안으로 쓴다.
- (B) 채널 풀: 단일 채널이 처리량 병목이라는 실측이 없다(2.4). 추측에 의한 확장을 피하기 위해 도입하지 않는다.
- (C) 현행 유지: 이 변경의 목적에 반한다.

### 2.2 로컬 확인 결과 (probe, 코드 변경 없음)

일회용 컨테이너(외부 호출 없음, 확인 뒤 삭제)에서 amqp091 v1.14.0 으로 확인했다. 수치는 호출 지연이 아니라 로컬 단일 호스트의 왕복 처리량이며 운영 성능의 증거가 아니다.

| 브로커 | 서버 응답 채널 | 5,000 RPC, 동시 50 | 오매칭 |
|---|---|---|---|
| 3.13.7 | 응답마다 새 채널(현행 서버) | 약 1.6k/s | 0 |
| 3.13.7 | 장수 채널(바뀐 서버) | 약 30k/s | 0 |
| 4.4.1 | 응답마다 새 채널(현행 서버) | 약 1.8k/s | 0 |
| 4.4.1 | 장수 채널(바뀐 서버) | 약 51k/s | 0 |

- "응답마다 새 채널" 행은 호출자만 바뀌고 서버는 안 바뀐 구성(호환 확인), "장수 채널" 행은 양쪽이 바뀐 구성이다. 서버 응답 채널의 open/close 가 처리량을 지배한다는 점이 서버 쪽 변경의 근거다. 호출자 쪽 효과(큐 declare 와 채널 수명주기 제거)는 이 probe 가 아니라 구현 뒤 벤치마크로 쓴다.
- 4.x 는 비배타 일시 큐 선언을 거부하므로(probe 의 서버 큐를 배타로 바꿔 해결) 이 코드는 해당 없다. 호출자 쪽 임시 큐는 기존에도 배타다.
- 확인하지 못한 것: 특정 배포 환경의 브로커 버전과 설정. 위 전제 조건(direct reply-to 허용)이 그 환경에서 성립해야 한다.

### 2.3 RPC 채널 (`rabbitmqhandler`, 새 파일 `rpc_channel.go`)

새 메서드 `(*rabbit).RequestPublishOnRPCChannel(ctx, queueName, req) (*sock.Response, error)`. 기존 `RequestPublish` 는 바꾸지 않는다.

상태 `rpcState`(제로 값 사용 가능, `rabbit` 의 필드, `NewRabbit` 시그니처 불변):

- `sem chan struct{}`(용량 1): 채널 획득, 응답 대기 항목 등록, 발행을 한 임계구역으로 묶는 잠금. 뮤텍스 대신 채널 세마포어를 써서 대기가 ctx 로 끊긴다(2.4). 잠금 순서는 `sem` -> `rabbit.mu`(`connectionGet`) 한 방향(1782 와 같다).
- `conn amqpConnection`, `rc *rpcChannel`, `pendingReason`.
- `rpcChannel{ ch amqpChannel; pend map[string]chan rpcResult; pendMu sync.Mutex; closed bool }`.

수명주기:

1. 획득(`sem` 구간 안): `conn := r.connectionGet()`. `rc` 가 있고 `conn` 이 같고 `rc` 가 닫히지 않았으면 그대로 쓴다. 아니면 새로 연다. 폐기 이유는 `connection_changed`(연결 교체를 먼저 판정), `closed`, `publish_error`, 첫 open 은 `initial`.
2. 새 채널을 열 때: `conn.Channel()`, `NotifyClose(make(chan *amqp.Error, 1))` 등록과 항상 소비하는 감시 goroutine(1782 의 v1.10.0 과 v1.14.0 주의와 같음), `ch.Consume("amq.rabbitmq.reply-to", "", true, false, false, false, nil)`. **동기 메서드(`Consume`)는 채널을 공유하기 전에 한 번만 부르고 이후에는 `Publish` 만 부른다**(1.3 의 amqp091 `call` 비잠금 제약). 디스패처 goroutine 하나가 deliveries 를 읽는다.
3. 요청: 호출자는 `CorrelationId`(프로세스마다 무작위 접두 + 원자 증가 번호, 로그나 응답에 고객 데이터를 싣지 않음)를 만들고 **한 `sem` 구간 안에서** (a) `rc` 획득(없거나 닫혔거나 연결이 바뀌었으면 연다), (b) 그 `rc` 의 `pend` 에 대기 채널(버퍼 1)을 등록(`pendMu` 아래에서 `closed` 를 확인하고 닫혀 있으면 `rc` 를 폐기하고 같은 구간에서 한 번만 다시 열어 등록), (c) **같은 `rc`** 로 `PublishWithContext(context.Background(), "", queueName, false, false, {ContentType: text/plain, ReplyTo: "amq.rabbitmq.reply-to", CorrelationId, Body})` 한다. 기존과 같이 발행은 ctx 를 쓰지 않고 응답 대기만 ctx 로 제한한다. 발행 오류이면 `pend` 항목을 지우고 채널을 폐기(1782 와 같은 정리: 열린 채널의 `Close()` 는 잠금 밖 goroutine)한 뒤 오류를 돌려준다. 재시도하지 않는다(비멱등 RPC). 획득, 등록, 발행이 한 구간이므로 다른 채널로 발행해 응답이 등록되지 않은 채널로 오는 일이 없다. 디스패처는 `sem` 을 잡지 않고 `pendMu` 만 잡으므로 `sem` 을 쥔 발행과 교착하지 않는다.
4. 응답 매칭: 디스패처가 delivery 의 `CorrelationId` 로 `pend` 를 찾아 항목을 지우고 대기 채널에 보낸다(버퍼 1이라 디스패처가 막히지 않음). 없으면(타임아웃으로 이미 지워졌거나 모르는 id) 버리고 `rpc_unmatched_reply_total` 만 올린다. 본문과 id 는 로그에 쓰지 않는다.
5. 대기: `select { ctx.Done(), result }`. ctx 가 끝나면 `pend` 항목을 지우고 `ctx.Err()` 를 돌려준다(기존과 같은 오류 값). 늦게 도착한 응답은 4 에서 버려진다. 지워진 항목은 메모리에 남지 않는다.
6. 채널 종료: deliveries 가 닫히면(채널 오류, 연결 끊김, `Rabbit.Close()`, 서버의 consumer cancel) 디스패처가 `closed=true` 로 바꾸고 `ch.IsClosed()` 가 아니면 디스패처 goroutine 에서(어느 잠금도 쥐지 않는다) `Close()` 를 부른다(consumer 만 취소되고 채널이 열려 있는 경우의 채널과 감시 goroutine 누수 방지, 발행 오류 폐기와 같은 규칙). 새 채널을 열다 `Consume` 이 실패한 경우에도 방금 연 채널을 같은 방식으로 닫는다. 그리고 남은 모든 `pend` 항목에 `ErrRPCChannelClosed` 를 보낸다. 대기 중인 호출은 ctx 만료까지 기다리지 않고 바로 오류로 끝난다. 등록 시 `closed` 를 확인하므로 닫힌 채널에 새 요청이 등록되지 않는다(3 의 (b)). `closed` 확인과 발행 사이에 채널이 닫히면 이미 등록된 항목은 디스패처 종료 때 `ErrRPCChannelClosed` 로 풀린다. 조용한 소실이 아니다. 이 전제는 `amqp.Dial` 로 연결하며 amqp091 의 자동 복구가 꺼져 있다는 것이다(`main.go:102`). 복구가 켜져 있으면 오류 종료 때 deliveries 가 닫히지 않는다(`channel.go:313`).

정책: 현재와 같은 정책을 유지한다. 오류는 호출자(`requesthandler`)가 그대로 서킷 브레이커에 기록한다. 연결 끊김 때 현재는 빈 본문 Unmarshal 오류(`unexpected end of JSON input`)였고 새 방식은 `ErrRPCChannelClosed` 오류다. 의미는 같은 "오류" 이고 문구만 명시적이 된다.

### 2.4 (b) 동시성과 처리량

- 획득, 등록, 발행은 `sem` 한 구간이다. 이유: 한 채널을 여러 goroutine 이 쓰는 것을 amqp091 은 `Publish` 에 한해 허용하지만, 폐기와 재오픈의 일관성과 등록 채널과 발행 채널의 일치를 위해 한 구간으로 둔다. 구간 안은 맵 등록과 소켓 쓰기 한 번(수 us)이다.
- 잠금 대기의 ctx 제한: `sem` 획득은 `select { sem <- {}, ctx.Done() }` 이므로 발행이 소켓 쓰기에서 막혀도(브로커 차단, TCP 정체) 뒤따르는 호출은 자기 타임아웃에 오류로 끝난다(`result="timeout"`). 구간을 쥔 한 호출이 소켓 쓰기에서 막힌 동안은 다른 호출이 발행하지 못하는데, 연결 하나를 공유하는 현행에서도 발행 쓰기는 연결 단위로 직렬화되어 있어 다른 채널의 발행도 같이 막힌다. 쓰기에서 막힌 호출 자신은 기존과 같이 ctx 로 끊기지 않는다(`context.Background()` 발행, 한계는 같다).
- 새 상한이 생기지 않는 근거: 호출자 프로세스는 이미 연결 하나를 모든 채널이 공유하며 연결의 쓰기는 amqp091 내부에서 직렬화된다. 채널 하나로 합쳐도 쓰기 직렬화 지점은 같다. 로컬 확인에서 한 채널이 동시 50 에서 초당 3만 건 이상을 처리했고 한 서비스 프로세스의 RPC 호출률은 그보다 충분히 낮다고 추정한다(운영 수치는 이 문서에 싣지 않는다). 위 수치는 로컬이며 운영 부하의 증거가 아니다.
- 계측으로 판정한다: `rabbitmqhandler_rpc_publish_lock_wait_seconds`(2.8, `sem` 대기 시간). 풀 설계 검토 트리거: 이 값의 p99 가 지속적으로 1 ms 를 넘을 때(병목이 연결 단위 쓰기 직렬화라면 채널 풀로 풀리지 않으므로 풀을 바로 도입하는 것이 아니라 원인을 가린 뒤 설계한다). 그 전에는 넣지 않는다. 이상 판단의 기준도 같은 값이다.
- 디스패처 goroutine 하나가 응답을 처리한다. 항목 처리는 맵 조회와 채널 송신이라 수 us 이하이며 amqp091 의 consumer 버퍼는 제한이 없어 reader 를 막지 않는다.
- `CorrelationId` 가 없거나 맞지 않는 응답: 4 에서 버리고 카운트한다. 요청이 없는 응답을 특정 요청에 붙이지 않는다.

### 2.5 (c) 오류와 재연결, 발행 채널의 분리

- 채널 오류, 연결 끊김, 브로커 재시작: 2.3 의 6 에서 진행 중 RPC 가 즉시 오류로 끝난다. 다음 호출이 `closed` 또는 `connection_changed` 로 채널을 다시 열고 `reconnector` 와 `healthChecker` 의 `connect()` 교체를 `connectionGet()` 의 연결 비교로 감지한다(재연결 중에는 이전 연결이 닫혀 있어 `Channel()` 이 즉시 `ErrClosed`, 호출은 오류로 끝나고 블로킹하지 않는다).
- 재오픈 실패: 오류를 돌려주고 대기 이유를 보관해 성공한 open 에서 기록한다(1782 와 같음). 등록 때 닫힘을 만나 한 번 다시 연 채널도 닫혀 있으면 오류를 돌려준다(무한 재시도 없음). `conn.Channel()` 과 `Consume` 은 `sem` 구간 안에서 호출자 ctx 로 끊기지 않지만(현행 `RequestPublish` 의 open, declare, consume 이 ctx 로 끊기지 않는 것과 같은 한계, 새 경로에서는 정상 상태에서 거의 일어나지 않음) 기다리는 다른 호출은 `sem` 대기에서 자기 ctx 로 끊긴다.
- 조용한 소실 없음: (1) 발행 오류는 호출자에게 보인다. (2) 발행은 성공했는데 채널이 죽은 경우 대기 중인 요청은 디스패처 종료로 `ErrRPCChannelClosed` 를 받는다. (3) 서버가 처리했는데 응답이 소실된 경우는 현재와 같이 호출자의 타임아웃이다(응답은 기본 exchange 로 보내져 `mandatory=false` 이므로 서버는 알 수 없음, 현행과 같음).
- direct reply-to 가 운영에서 쓸 수 없는 경우(consume 거부 등)에는 채널 open 이 실패(`rpc_error_total{stage="open"}` 증가)해 RPC 가 모두 오류로 끝난다. 숨은 폴백을 두지 않는다. 트리거: 이 오류가 배포 직후 관측되면 되돌리고(2.7) (A) 고정 응답 큐를 새 설계로 검토한다.
- 발행 채널 분리: 서버 응답을 이벤트와 같은 발행 채널에 두면 이벤트 발행의 채널 예외(exchange 부재 404 등)가 같은 채널의 응답 발행을 함께 닫아 호출자의 타임아웃과 서킷 브레이커 기록으로 번질 수 있다. 정상 응답은 기본 exchange 로 가며 채널 예외를 만들지 않는다. 그래서 `publisherState` 를 인스턴스 둘로 쓴다: `publisher`(이벤트, 지연 발행, 1782 그대로)와 `replier`(응답). 코드는 같은 함수를 쓰고 인스턴스만 다르다(새 구조 아님). **1782 의 메트릭은 건드리지 않는다**(label 추가 없음). `replier` 는 같은 정의의 별도 이름 5개(`rabbitmqhandler_replier_publish_duration_seconds` 등, 2.8)를 쓴다. 따라서 1782 지표의 이름과 label 을 쓰는 곳은 영향이 없다.
- `replier` 의 알려진 위험(관측과 한계는 아래): 모양이 깨진 direct reply-to 토큰(`amq.rabbitmq.reply-to.` 뒤가 브로커가 만든 형식이 아닌 값)으로 기본 exchange 에 발행하면 그 채널이 `541 INTERNAL_ERROR` 로 닫힌 관측이 있었고(로컬 3.13 에서 base64 모양이지만 깨진 토큰, 그 뒤 연결도 닫혀 있었다), 이 구현의 통합 테스트에서는 재현되지 않았다(5.2). 토큰의 깨진 모양에 따라 달라지므로 가능성으로 다룬다. 정상 형식의 죽은 토큰(요청 채널이 이미 닫힘, 브로커 재시작)과 접두어만 있는 값, 없는 큐 이름은 채널이 유지된다(4.x 는 죽은 토큰만 확인). 현행에서도 같은 `ReplyTo` 는 응답마다 새 채널을 닫고 연결에 영향을 줄 수 있어 위험이 새로 생기는 것은 아니지만, 새 설계는 `replier` 채널을 모든 worker 가 공유하므로 깨진 `ReplyTo` 한 건이 그 순간 다른 호출자의 응답까지 소실시킬 수 있다(호출자는 타임아웃과 서킷 브레이커 기록). 이 저장소에서 `ReplyTo` 를 만드는 주체는 `RequestPublish`(브로커가 만든 토큰 또는 임시 큐 이름)와 `bin-trigger-sender` 의 자체 클라이언트(임시 큐 이름)뿐이라 정상 운영에서는 일어나지 않고, 수동 발행이나 버그가 트리거다. 관측: `rabbitmqhandler_replier_channel_error_total{code="541"}`(이상 신호 후보). 대안(하지 않음): `ReplyTo` 형식 검증, 해당 건만 임시 채널로 응답. 이 위험은 수용하는 것으로 하고 위 지표로 관측한다.
- 이벤트와 지연 발행을 한 채널(`publisher`)에 두는 근거와 한계: call-manager 의 `publisher` 는 asterisk-proxy 와 달리 여러 `*.event` exchange 와 delay exchange 를 함께 쓴다. exchange 는 시작 때 `TopicCreate` 로 선언되고 재연결 때 `redeclareAll` 이 다시 선언하므로 정상 운영에서 채널 예외(404, 406)는 나지 않는다. 예외가 나면 채널이 닫히고 닫힘 알림이 reader 에서 반영되기 전까지 같은 채널로 발행한 이벤트가 브로커에서 버려질 수 있다(1782 2.5 와 같은 소실 창, 크기는 발행률 x 브로커 왕복 시간). 현행에서도 존재하지 않는 exchange 로의 발행은 `Close()` 오류를 무시하므로 조용히 사라진다(영구 설정 오류는 회귀가 아님). 새로 생기는 것은 같은 채널의 다른 exchange 이벤트가 소실 창에 함께 들어가는 점이다. 관측: `rabbitmqhandler_publisher_channel_error_total` 이 0 이어야 정상이다(이상 판단 기준: 5분 rate 가 0 초과). 이 소실 창은 수용하는 것으로 하고 위 지표와 로그로 관측한다.
- 서버 응답 의미 보존: `res == nil` 이면 응답하지 않음, 핸들러 오류이면 500 응답, 마샬 실패 시 응답 없음은 그대로다. 달라지는 점은 응답 발행이 `replier` 채널에서 소켓 쓰기까지로 끝나고 close-ok 배리어가 없다는 것뿐이며 호출자는 응답 발행의 반환을 쓰지 않는다. 재시도 재발행(`consume.go:169`)은 발행 오류가 `Nack` 폴백의 입력이므로 `publishExchange` 를 그대로 둔다(범위 밖, 한 줄 제안).

### 2.6 (a) 의미 보존 점검 (호출자별)

| 항목 | 현재 | 새 방식 | 같은가 |
|---|---|---|---|
| RPC 타임아웃 | `requesthandler` 의 `context.WithTimeout`, `select` 의 `ctx.Done()`, `ctx.Err()` 반환 | 같음. `sem` 대기도 ctx 로 끊겨 `ctx.Err()` 반환 | 같음(대기 지점이 하나 늘었고 그 지점도 ctx 로 제한됨) |
| 컨텍스트 취소 | 발행은 `context.Background()`, 응답 대기만 ctx | 같음 | 같음 |
| 서킷 브레이커 | `requesthandler` 가 오류를 기록 | 변경 없음(`requesthandler` 는 바뀌지 않음) | 같음 |
| 지연 발행(x-delay) | 헤더 `x-delay`, `Transient`, 라우팅 키 | 같은 wire 형식, 발행 채널에서 | 같음(반환 시점만 소켓 쓰기까지) |
| 오류 반환 | 채널 open, declare, consume, 발행 실패는 오류 | 채널 open, consume, 발행 실패는 오류. 채널 종료는 `ErrRPCChannelClosed` | 문구만 다름 |
| 늦은 응답 | 응답 큐가 채널 close 와 함께 사라져 폐기 | `pend` 에서 지워져 버려짐, 카운트 | 같음 |
| 요청 wire | `ReplyTo` 는 임시 큐 이름, `CorrelationId` 없음 | `ReplyTo` 는 `amq.rabbitmq.reply-to`, `CorrelationId` 설정 | 서버는 둘 다 같은 응답 경로 사용 |

### 2.7 (d), (e) 롤아웃 호환, 적용 방식, 배포 단위, 되돌림

적용 방식은 (i)를 고른다.

- 새 메서드: `rabbit` 에 `RequestPublishOnRPCChannel`, `EventPublishWithDelayOnPublisherChannel`, `RequestPublishWithDelayOnPublisherChannel`(기존 `EventPublishOnPublisherChannel` 은 그대로), `ConsumeRPCReplyOnReplierChannel`. 기존 공개 함수의 본문은 바꾸지 않는다(`RequestPublish`, `publishExchange`, `EventPublish`, `ConsumeRPC`). 서버 응답 경로는 비공개 함수의 시그니처에 응답 방식 인자를 더한다: `startConsumers` 가 `reg` 의 필드(`replyOnReplier`)를 `consumeRPCWorker`, `executeConsumeRPC`, `publishRPCErrorResponse` 에 넘기고(`consume.go:66` 이 지금은 `reg.cbRPC` 만 넘김), 기본값(false)의 동작은 현행 코드 그대로다. 이 함수들을 부르는 기존 테스트 호출은 1곳(`main_test.go:1930` 의 `executeConsumeRPC`)이며 같은 변경에서 갱신하고, 기본 분기가 현행과 같다는 것은 기존 테스트가 수정된 호출만으로 통과하는 것으로 확인한다. `reg` 는 `reconsumerAll` 이 같은 `startConsumers` 로 다시 등록하므로 재연결 뒤에도 방식이 유지된다(`main.go:393-417`).
- `sockhandler` 의 새 선택 인터페이스 `ChannelReuser`(위 메서드들)와 `WithChannelReuse(h SockHandler) SockHandler`. 래퍼는 `SockHandler` 전체와 `PublisherChannelPublisher`(`notifyhandler.publishDirectEventRaw` 의 타입 단언이 래퍼 때문에 실패해 조용히 채널 단위 폴백으로 돌아가는 것을 막는다)를 구현하고 `RequestPublish`, `EventPublish`, `EventPublishWithDelay`, `RequestPublishWithDelay`, `ConsumeRPC` 만 새 메서드로 보내고 나머지는 위임한다. `h` 가 `ChannelReuser` 가 아니면 래퍼를 만들지 않고 `h` 를 그대로 돌려주며 Info 로그를 한 번 남긴다(대체 경로는 현행 동작, 타입 단언의 한계는 1782 와 같이 `sockhandler` 테스트가 기본 factory 결과의 단언 성공을 검사해 보완). `SockHandler` 인터페이스와 `mock_sockhandler.go` 는 바뀌지 않는다.
- 서비스 쪽 변경: `main.go` 에서 `sockHandler := sockhandler.NewSockHandler(...)` 뒤 `sockHandler = sockhandler.WithChannelReuse(sockHandler)` 한 줄. 새 설정 키와 전역 플래그는 없다(코드가 바뀐 서비스만 켜짐).
- 호환(d): 바뀐 호출자 -> 바뀌지 않은 서버는 2.2 로 확인(서버는 `ReplyTo` 로 기본 exchange 에 발행, `CorrelationId` 되돌림, 같은 채널 consume 제약은 호출자 쪽 RPC 채널이 지킴). 바뀌지 않은 호출자 -> 바뀐 서버: 응답을 `replier` 채널에서 기본 exchange 에 같은 키로 발행하므로 같음(임시 큐 이름으로의 발행, 2.2 의 장수 채널 행이 이 구성의 서버 쪽). 두 변경이 서로 독립이라 배포 순서가 필요 없다.
- 이번 PR 로 즉시 새 방식이 켜지는 서비스: B 안 기준 `bin-call-manager`, `bin-flow-manager`(둘 다 자동 배포이고 PR 이 이 디렉터리를 바꾸므로 머지 즉시 배포). 잠재 적용 서비스: 없음. `bin-common-handler` 를 replace 하는 나머지 37개 모듈(자동 배포 33개, proxy 3개, `bin-common-handler` 자신)은 새 코드를 컴파일하지만 호출 지점이 없고 기존 함수 본문이 같다. 변경 없는 서비스의 동작이 같은 근거: (1) 기존 함수 본문 불변(diff 로 확인), (2) 새 메트릭은 모두 vec 이라 관측 전 시리즈 없음, (3) 새 goroutine 은 새 메서드를 부른 서비스에서만 생김, (4) 1782 의 메트릭 이름과 label 은 바뀌지 않음. voip-asterisk-proxy 는 자동 배포 대상이 아니고 이 PR 로 바뀌지 않으며, proxy 가 `ConsumeRPC` 로 받는 서버 응답은 이 PR 에서 현행이다(proxy 서버 쪽 적용은 별도 변경으로 한다).
- 되돌림: 서비스 `main.go` 의 한 줄을 지우는 PR 을 되돌리거나(해당 서비스만) 이전 이미지로 재배포한다. 공용 코드만 되돌릴 필요는 없다. 되돌린 뒤에는 새 프로세스가 시작되므로 `rpc_*` 와 `replier_*` 시리즈가 사라지고(새 메서드를 부르지 않는 프로세스에는 시리즈가 없음) 되돌림 확인은 해당 서비스의 `rpc_channel_opened_total` 시리즈 소멸로 한다.

### 2.8 (f) 계측

`rabbitmqhandler/metrics.go` 에 기존 init 등록 방식으로 추가한다. 모두 vec 이라 쓰지 않는 서비스의 `/metrics` 는 바뀌지 않는다. 고카디널리티 label 은 없다(`result` 4값, `reason` 4값, `stage` 2값).

| 이름 | 종류 | label | 단위, 버킷 | 의미 |
|---|---|---|---|---|
| `rabbitmqhandler_rpc_duration_seconds` | histogram | `result`(ok, timeout, canceled, error) | 초. 100us, 250us, 500us, 1ms, 2.5ms, 5ms, 10ms, 25ms, 50ms, 100ms, 250ms, 500ms, 1s, 3s, 15s, 30s, 60s | 요청 진입부터 응답 반환 또는 오류까지. `timeout` 은 `context.DeadlineExceeded`, `canceled` 는 `context.Canceled`, `error` 는 그 밖의 모든 오류(`ErrRPCChannelClosed`, open, 발행 오류, 응답 역직렬화 오류 포함). 마이크로초 해상도(기존 `request_process_time` 은 ms 절삭). 요청 타임아웃은 호출별로 최대 50 s 까지 있어 60 s 버킷을 둔다 |
| `rabbitmqhandler_rpc_publish_lock_wait_seconds` | histogram | 없음 | 초. 5us, 25us, 100us, 250us, 1ms, 5ms, 25ms, 100ms, 1s | `sem` 대기 시간(채널 병목 판정, 풀 설계 검토 트리거) |
| `rabbitmqhandler_rpc_channel_opened_total` | counter | `reason`(initial, closed, connection_changed, publish_error) | 건 | 정상 상태에서 거의 증가하지 않음 |
| `rabbitmqhandler_rpc_channel_open_duration_seconds` | histogram | `reason` | 초. 500us, 1ms, 2.5ms, 5ms, 10ms, 50ms, 250ms, 1s, 5s | open 과 consume 왕복 |
| `rabbitmqhandler_rpc_unmatched_reply_total` | counter | 없음 | 건 | 매칭 실패 응답. 타임아웃 뒤 늦은 응답(정상)과 모르는 id(이상)를 구분하지 않는다(구분하려면 타임아웃된 id 를 기억해야 해 비용이 생기므로 넣지 않는다). 해석: `rpc_duration_seconds_count{result="timeout"}` 의 증가율을 넘는 증가는 이상 신호 |
| `rabbitmqhandler_rpc_aborted_total` | counter | 없음 | 건 | 채널 종료로 끝난 진행 중 요청. 한 호출의 발행 오류로 채널을 폐기하면 같은 채널의 진행 중 다른 RPC 도 여기에 세어진다(1782 와 같은 부수 효과) |
| `rabbitmqhandler_rpc_channel_error_total` | counter | `code`(amqp 오류 코드) | 건 | RPC 채널이 오류로 닫힌 횟수. 연결 단위 닫힘(재연결)도 포함. 닫힘 로그는 ERROR |
| `rabbitmqhandler_rpc_error_total` | counter | `stage`(open, publish) | 건 | 실패한 open 과 발행 |
| `rabbitmqhandler_replier_publish_duration_seconds`, `_channel_open_duration_seconds`, `_channel_opened_total`, `_channel_error_total`, `_publish_error_total` | histogram 과 counter | 1782 의 `rabbitmqhandler_publisher_*` 5개와 같은 label, 같은 버킷 | 같음 | 서버 응답 발행 채널(`replier`). 1782 의 이름과 label 은 바뀌지 않는다 |
| `rabbitmqhandler_publisher_publish_at_risk_total`, `rabbitmqhandler_replier_publish_at_risk_total` | counter | 없음 | 건 | 채널이 오류로 닫힐 때 직전 1~2초(현재와 직전 1초 구간)의 발행 수의 상한. 브로커가 버렸을 수 있는 발행의 추정이며 증가마다 ERROR 로그가 남는다. 정상값 0 |

기존 `requesthandler` 와 `notifyhandler` 의 지표는 그대로 유지된다. 이벤트당 비용(`time.Now` 2회, `WithLabelValues` 1회, `Observe` 1회)은 구현 뒤 벤치마크로 실측해 이 문서에 적는다.

### 2.9 1차 적용 서비스

| 안 | 대상 | 근거 | 영향 |
|---|---|---|---|
| A | `bin-call-manager` | RPC 와 이벤트 발행을 하는 호출자. 호출자 쪽 효과(큐 declare, 채널 수명주기 제거)는 call-manager 의 RPC 전부와 이벤트와 지연 발행에 적용 | 서버 쪽 응답은 현행(응답마다 채널) |
| **B (선택)** | A + `bin-flow-manager` | call-manager 가 반복해서 부르는 서버이고 그 안의 중첩 호출은 flow-manager 가 호출자다. 서버 응답 효과와 호출자 효과를 둘 다 측정할 수 있다 | 배포 단위 2개 |
| C | B + `bin-billing-manager`, `bin-number-manager`, `bin-customer-manager`, `bin-agent-manager`, `bin-webhook-manager` | call-manager 의 아웃바운드 RPC 대상 전부. 응답 쪽 효과를 한 번에 극대화 | 배포 단위 7개, 되돌림도 각각 |

선택 근거: 실측 신호가 없는 선제적 확장을 피한다. 변경 서비스를 늘릴수록 한 번의 PR 로 자동 배포되는 서비스가 늘어 되돌림과 원인 분리가 어렵다. B 로 호출자 효과와 서버 응답 효과를 분리해 측정할 수 있으며 나머지 서버는 `main.go` 한 줄씩의 후속 변경이다. `voip-asterisk-proxy` 는 자동 배포 대상이 아니며 call-manager 가 자주 부르는 대상이므로 후속 후보로 한 줄 제안한다.

### 2.10 (g) 오버엔지니어링 금지와 트리거

- 하지 않음: 채널 풀, 다중 연결, 새 큐 토폴로지, confirm 모드, 자동 재시도, 폴백 경로, 이벤트 재시도 경로 변경, `publishExchange` 본문 변경.
- 트리거: (1) `rpc_publish_lock_wait_seconds` p99 가 지속적으로 1 ms 초과: 원인(채널 직렬화인지 연결 쓰기인지)을 가린 뒤 풀 설계 검토. (2) direct reply-to open 이 운영에서 실패: 고정 응답 큐(A) 설계. (3) `replier` 채널의 오류 코드가 이벤트 채널과 무관하게 관측: 분리 유지, 아니면 합치기 검토. (4) 배포 뒤 측정에서 서버 응답 효과가 큼: C 로 확대.

## 3. verify 항목

1. 단위 테스트(mock 연결과 채널, CI 에서 실행): 획득, 등록, 발행이 같은 `rc` 를 쓰고 폐기 직후 재오픈 사이에 다른 채널로 발행되지 않음(등록한 채널과 발행한 채널의 일치), `sem` 대기의 ctx 취소, 래퍼가 `PublisherChannelPublisher` 와 `SockHandler` 를 모두 만족하고 `WithChannelReuse(NewSockHandler(...))` 결과에서 두 단언(`ChannelReuser`, `PublisherChannelPublisher`)이 모두 성공(`notifyhandler/publish.go:308` 이 단언 소비자이고 `h` 가 둘 다 만족할 때만 래퍼를 만든다), 서버가 consumer 를 cancel 해 deliveries 만 닫힌 경우 채널 `Close()` 호출과 `Consume` 실패 시 새 채널 `Close()`, RPC 채널 재사용(open 1회 후 N회), 동시 N 호출의 응답 매칭(`-race`), 타임아웃 뒤 `pend` 제거와 늦은 응답 폐기(카운트), 알 수 없는 `CorrelationId` 폐기, 채널 종료 때 진행 중 요청의 `ErrRPCChannelClosed`, `closed` 와 `connection_changed` 이유의 재오픈, 등록과 종료의 경합(한 번 재획득), open 실패와 발행 오류의 오류 반환과 폐기, `NotifyClose` 소비와 goroutine 종료, RPC 채널에 동기 메서드를 `Consume` 외에 부르지 않음(mock 이 그 외 호출을 실패시킴), 응답 발행이 `replier` 인스턴스를 쓰고 `res == nil` 과 오류 500 의미 유지, `consumerRegistration` 필드가 `reconsumerAll` 뒤에도 유지, 지연 발행 헤더와 `Transient`, 래퍼의 위임과 비-`ChannelReuser` 대체, `publisher` 와 `replier` 인스턴스 분리, 1782 메트릭의 이름과 label 이 바뀌지 않음(기존 테스트가 수정 없이 통과).
2. 실제 amqp091 확인(`VOIPBIN_TEST_RABBITMQ_URI` 가 있을 때만, 없으면 `t.Skip` 과 사유 로그. CI 에는 브로커가 없어 skip): 깨진 `ReplyTo` 로 `replier` 채널이 닫힌 뒤 다음 응답의 재오픈과 `replier_channel_error_total{code="541"}` 증가, 응답 매칭, 동시 RPC, 타임아웃 뒤 늦은 응답 폐기, 브로커의 채널 수 증가 없음, 연결 강제 종료(`rabbitmqctl close_connection`)와 컨테이너 재시작 뒤 재개, 바뀐 호출자와 바뀌지 않은 서버, 바뀌지 않은 호출자와 바뀐 서버, 3.13 과 4.x 두 버전. 결과는 5.2 에 적는다.
3. 변이 확인(scratch 복사본, 각각 새 테스트가 실패해야 함): 매칭 제거, `pend` 정리 제거, 채널 종료 시 abort 제거, 연결 교체 검사 제거, 발행 오류 때 폐기 제거, 잠금 제거, `NotifyClose` 소비 제거, `result` label 뒤바뀜, 응답 발행을 `publisher` 로 되돌림, 래퍼의 위임 분기 뒤바뀜, `reg` 필드 재등록 누락.
4. 벤치마크: 단일 RPC 채널의 동시 RPC 처리량과 계측 비용을 로컬 브로커에서 측정해 이 문서에 기록한다. 같은 구성(현행 서버와 바뀐 서버, 3.13 과 4.x)의 처리량은 위 2 의 통합 테스트로 재현한다.
5. `go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m` 를 `bin-common-handler`, `bin-call-manager`, `bin-flow-manager` 에서 통과. `bin-common-handler` 를 replace 하는 나머지 모듈은 `go vet ./...`(테스트 컴파일)로 확인. 같은 변경에서 `bin-common-handler/docs/architecture.md`(메트릭 절 `:80` 근처, 모듈 수)와 `docs/usage.md` 를 갱신하고, call-manager 와 flow-manager 의 `docs/architecture.md`(구성이 바뀐 곳)와 `docs/operations.md`(메트릭)를 갱신한다. 1782 의 `voip-asterisk-proxy/docs/operations.md` 는 이름과 label 이 바뀌지 않으므로 고치지 않는다.
6. 범위 밖(한 줄 제안): 이벤트 재시도 재발행(`consume.go:169`)의 발행 채널 재사용, `voip-asterisk-proxy` 의 서버 쪽 적용, 나머지 서버(C 안) 확대, `Milliseconds()` 절삭 지표의 마이크로초화, call-manager 구독 worker, prefetch, 로그 수준.

## 4. 확인하지 못한 것

- 운영 브로커의 버전과 설정.
- 이 변경이 RPC 지연을 실제로 줄이는지. 배포 뒤 측정으로 확인한다.
- 브로커의 실제 채널과 큐 생성 빈도.

## 5. 구현 결과와 설계 대비 변경

### 5.1 구현 세부와 추가 지표

- 채널 예외의 손실 기록. 발행은 소켓 쓰기이므로 브로커가 채널을 오류로 닫으면 닫힘 알림이 도착하기 전에 쓴 메시지는 호출자에게 오류 없이 버려질 수 있다. 채널마다 1초 구간(현재 구간과 직전 구간)의 발행 수를 세어 두고, 닫힘 알림에 오류가 있을 때 (1) `*_channel_error_total{code}` 를 올리고 (2) 그 수를 `rabbitmqhandler_publisher_publish_at_risk_total` 과 `rabbitmqhandler_replier_publish_at_risk_total`(label 없음)에 더하고 (3) 개수를 담은 ERROR 로그를 속도 제한 없이 남긴다. 최근 발행이 없으면 기록하지 않는다. RPC 채널의 닫힘은 `rabbitmqhandler_rpc_channel_error_total{code}` 로 센다(대기 중인 호출은 오류로 끝나므로 손실 기록 대상이 아니다). 수치는 추정(최근 1~2초의 발행 수의 상한)이며 정확한 소실 수가 아니다. 1782 의 기존 메트릭 이름과 label, 기존 Warn 로그(초당 1회 제한)는 바뀌지 않았고 위 두 항목이 더해졌다. 같은 코드가 asterisk-proxy 의 발행 채널에도 적용되므로 그 서비스의 다음 배포부터 채널 예외 때 같은 ERROR 로그와 카운터가 생긴다(동작 변경 없음).
- VOIP-1782 발행 채널 코드를 인스턴스 공용으로 일반화했다(`publishOnPublisherChannel` 은 `publishOn`, `publisherChannelGetLocked` 는 `channelGetLocked` 로 이름과 인자가 바뀌고 `publisher` 와 `replier` 가 같은 함수를 쓴다). `EventPublishOnPublisherChannel` 의 공개 시그니처와 wire 형식은 같고, 기존 테스트는 수정 없이 통과한다. 2.7 의 "그대로" 는 이 공개 동작을 뜻한다.
- `executeConsumeRPC` 는 `replyOnReplier` 가 true 일 때만 응답을 replier 채널로 발행하는 분기를 응답 발행 직전(`ReplyTo` 확인 뒤)에 가진다. false 일 때의 코드 경로는 변경 전과 같다.
- `ErrRPCChannelClosed` 를 공개 오류 값으로 둔다(호출자가 `errors.Is` 로 구별할 수 있다).
- 서버 응답 경로의 비공개 함수 시그니처에 `replyOnReplier` 를 더했다(2.7 의 서술대로). 기본값 false 분기는 기존 본문 그대로이며 기존 테스트는 인자만 갱신해 통과한다.
- `SockHandler` 구현체 래퍼 `channelReuseHandler` 는 `ChannelReuser`(= `PublisherChannelPublisher` 를 포함)를 구현한다. `h` 가 `ChannelReuser` 가 아니면 `h` 를 그대로 돌려주고 Info 로그를 한 번 남긴다.

### 5.2 로컬 브로커 확인 결과 (3.13.7 과 4.4.1, 일회용 컨테이너)

`VOIPBIN_TEST_RABBITMQ_URI` 가 있을 때만 도는 `Test_rpcBroker_*` 와 `Test_publisherBroker_delayedHeaders`(CI 에서는 skip). 두 버전 모두 통과했다.

| 확인 | 결과 |
|---|---|
| 바뀐/안 바뀐 호출자와 서버 4개 조합, 동시 30, 600건 | 모든 응답이 자기 요청에 매칭, 오매칭 0 |
| 타임아웃 뒤 늦은 응답 | 폐기되고 `rpc_unmatched_reply_total` 1 증가, 다음 요청에 섞이지 않음 |
| replier 채널을 닫은 뒤 | 다음 응답이 새 채널로 나가고 `replier_channel_opened_total{reason="closed"}` 증가, 이후 응답 정상 |
| RPC 500건 뒤 브로커 채널 수 | 증가 없음(호출자 1 + 서버 응답 1 + 구독 1 정도로 고정) |
| 브로커가 연결 전부를 닫음(`close_all_connections`) | 양쪽 재연결, RPC 재개, `connection_changed` 또는 `closed` 재오픈 기록 |
| 브로커 컨테이너 재시작 | 대기 중이던 RPC 는 `ErrRPCChannelClosed` 로 즉시 끝나고 재연결 뒤 RPC 재개 |
| 지연 발행 | `x-delay` 헤더와 Transient 가 브로커까지 전달됨(지연 exchange 플러그인이 없는 컨테이너라 일반 exchange 로 확인) |

깨진 direct reply-to 토큰으로 replier 채널이 닫히는 것(2.5)은 이 구현의 테스트에서 재현되지 않았다(실제 토큰의 끝 4자를 바꾼 값을 3.13.7 과 4.4.1 에 보냈을 때 닫힘 알림 0). 2.5 의 서술은 설계 단계의 관찰에 근거한 것이므로 깨진 형식에 따라 달라질 수 있다고 보고, 채널 닫힘 뒤 복구(위 표)와 손실 기록 테스트(mock)로 대체해 확인했다. 알람 후보 지표는 그대로 유지한다.

같은 구성의 처리량은 저장소 테스트(`Test_rpcBroker_matrix`)의 로컬 단일 호스트 수치로 다시 확인했다(2.2 의 표와 같은 경향): 안 바뀐 호출자와 안 바뀐 서버가 가장 느리고, 양쪽이 바뀐 구성이 가장 빠르며 약 4배 이상 빠르게 관측되었다(3.13.7, 4.4.1 모두). 수치는 로컬 단일 호스트의 처리량이고 운영 성능의 증거가 아니다.

### 5.3 계측 비용 (mock 채널, 브로커 왕복 제외)

`BenchmarkRequestPublishOnRPCChannel`(병렬, 응답 즉시): 1건당 약 2.5 us, 7 할당. 잠금, 등록, 매칭, 메트릭(`WithLabelValues` 2회와 `Observe` 2회) 전부를 포함한 값이다.

### 5.4 변이 확인 (scratch 복사본)

`go test -race` 에서 새 테스트가 실패해야 하는 변이를 15건 적용했다. 매칭 제거, 타임아웃 때 `pend` 정리 제거, 채널 종료 때 abort 제거, 연결 교체 검사 제거, 발행 오류 때 폐기 제거, `NotifyClose` 소비 제거, `result` label 뒤바뀜, 응답 발행을 `publisher` 인스턴스로 되돌림, 재등록 때 `reg` 필드 누락, `CorrelationId` 제거, 잠금 제거(`-race`), 손실 기록 제거, `Consume` 실패 때 채널 닫기 제거, consumer cancel 때 채널 닫기 제거는 모두 실패로 잡혔다(매칭 제거와 `CorrelationId` 제거는 테스트 타임아웃으로 잡힘). 남은 한 건, 재오픈 시 `closed` 검사 제거는 등록 단계의 한 번 재획득 경로가 같은 이유로 같은 결과를 내므로 동등 변이이며 실패하지 않는다(방어가 둘 겹침).
