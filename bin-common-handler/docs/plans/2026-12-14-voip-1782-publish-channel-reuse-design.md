# VOIP-1782 asterisk-proxy 이벤트 발행의 발행 전용 장수 채널 재사용

## 1. 티켓 검토 (이슈 분석)

- 판정: 유효 (부분 유효: 원인 가설은 미검증). origin/main 6ec213f7f 에서 다시 확인했고 origin/main 은 그 뒤로 앞서 있지 않다.
- 확인한 사실(코드 기준).
  - `voip-asterisk-proxy/pkg/eventhandler/ari_handler.go:69-79` `eventARIReceive` 는 웹소켓 수신 goroutine 에서 `PublishEventRaw` 를 동기 호출하고 반환값이 없다. 발행이 끝나야 다음 `ReadMessage` 를 한다.
  - `bin-common-handler/pkg/notifyhandler/publish.go:65-76` `PublishEventRaw` -> `publishEvent`(`:140-183`). proxy 의 notifyHandler 는 topic 옵션 없이 생성되므로(`voip-asterisk-proxy/cmd/asterisk-proxy/main.go:109`) `default` 분기의 `publishDirectEvent`(`:281-289`) -> `sockHandler.EventPublish` -> `rabbit.EventPublish` -> `publishExchange` 로 간다.
  - `bin-common-handler/pkg/rabbitmqhandler/publish.go:14-44` `publishExchange` 는 호출마다 `r.connection.Channel()`(open-ok 왕복)로 채널을 열고 `defer channel.Close()`(close-ok 왕복)로 닫는다. 발행은 confirm 모드가 아니다. `Close()` 의 오류는 버려진다.
  - `publishExchange` 의 호출자는 `EventPublish`(`publish.go:133`), `RequestPublishWithDelay`(`:147`), `EventPublishWithDelay`(`:161`)와 소비 실패의 지연 재발행(`consume.go:169`, `amqp.Persistent`)이다. 위 래퍼의 호출자는 `EventPublish`: `notifyhandler/publish.go:211,273,284`, `requesthandler/publish_event.go:31`. `EventPublishWithDelay`: `notifyhandler/publish.go:296`. `RequestPublishWithDelay`: `requesthandler/send_request.go:88`. 이 경로들은 38개 의존 모듈(`bin-common-handler` 를 replace 하는 go.mod 39개 중 자신 제외)이 동시 goroutine 에서 쓴다.
  - `PublishEventRaw` 의 프로덕션 호출자는 proxy 하나다(`git grep PublishEventRaw`: 정의, mock, 테스트, proxy 1곳).
  - amqp091-go 는 main 에서 모든 모듈이 v1.14.0 이다(`bin-common-handler/go.mod:81`, 나머지는 indirect). v1.10.0 을 쓰는 배포본이 있을 수 있으나 이 저장소의 go.mod 로는 확인되지 않는다. v1.10.0 과 v1.14.0 은 모듈 캐시 diff 로 비교했다. `Channel.send` 는 두 버전이 같고(닫힌 채널은 `ErrClosed`), 복구(`Config.Recovery`)를 쓰지 않는 한 `IsClosed` 와 `Publish` 의 외부 동작은 같다(`PublishWithContext` 는 v1.14.0 만 이미 취소된 ctx 에서 `ctx.Err()` 를 즉시 돌려주며, 이 코드는 `context.Background()` 를 쓰므로 영향이 없다. 새 코드도 같다). 이 코드는 `amqp.Dial` 로 연결하므로 `Recovery` 가 nil 이다(`rabbitmqhandler/main.go:98` 의 `amqpDial` 선언, 호출 `:262`). 차이가 있는 곳은 NotifyClose 이다. v1.10.0 `channel.go:100-118` 의 `shutdown` 은 `ch.m` 과 `ch.notifyM` 을 쥔 채 `c <- e` 로 오류를 무기한 블로킹 전송하므로 수신 채널을 소비하지 않으면 채널 종료 처리가 영구 정지한다. v1.14.0 `channel.go:249-318` 는 먼저 non-blocking 으로 보내고 가득 차 있으면 별도 goroutine 에서 5초 제한으로 보낸다. 또한 v1.14.0 `Close()` 는 `closeRecovery()` 등 복구 관련 단계를 추가했다(복구가 꺼져 있으면 실질 차이 없음). 따라서 설계는 두 버전 모두에서 안전하도록 NotifyClose 수신 채널을 항상 소비한다.
  - 서버 쪽 채널 오류(예: exchange 부재 404)는 채널을 닫고 `NotifyClose` 로 오류를 알린다. 정상 종료는 오류 없이 notify 채널만 닫는다. 연결이 끊기면 그 연결의 모든 채널이 닫힌다.
  - 재연결: `reconnector()`(`main.go:237-253`)가 연결 오류 시 `connect()`(`:255-286`, `r.connection` 쓰기는 `r.mu.Lock` 하에 `:274-277`)로 새 연결을 만들고 `redeclareAll()` 을 부른다. `redeclareAll` 은 큐, exchange, 바인딩, 소비자만 복구하며 발행 채널은 복구 대상이 아니다. `healthChecker()`(`:319-333`)는 30초마다 채널 하나를 열고 닫아 점검하고 실패하면 `r.connection.Close()`(`:330`)로 연결을 강제로 끊어 재연결을 유발한다. 따라서 장수 발행 채널은 재연결과 강제 끊김 모두에서 낡아지며 복구 경로가 필요하다. `r.connection` 은 `publishExchange` 를 포함한 대부분의 경로가 잠금 없이 읽고, `QueueBind`/`QueueUnbind` 만 `connectionGet()`(`main.go:297-300`)으로 잠금을 걸어 읽는다(`queue.go:202,242`). 새 코드는 `connectionGet()` 을 쓴다.
- 반증하지 못한 주장: proxy 가 이벤트마다 동기 왕복 2회(open, close)를 직렬 루프에서 수행한다. 채널을 재사용하면 그 2회가 사라진다. `PublishEventRaw` 호출자가 proxy 하나다. proxy 는 build-approval 뒤 build 만 하는 workflow 이며(`.circleci/config_work.yml:986-995`, build 는 `:latest` 이미지를 푸시하고 승인이 곧 운영 릴리스) 자동 배포 서비스가 아니다(`.circleci/auto-deploy-services.txt:6-7` 에 명시적으로 금지).
- 틀리거나 정정한 주장: (1) "배포 이미지의 amqp091 는 v1.10.0" 은 이 저장소로 확인되지 않는다(코드 기준 모든 모듈 v1.14.0). 설계는 두 버전 모두에서 같은 API 의미만 쓴다. (2) "공용 변경이 30개 서비스에 영향" 은 정확히는 38개 의존 모듈이며 이 중 `.circleci/auto-deploy-services.txt` 의 35개가 main 머지로 자동 배포 대상이다(proxy 3종은 아님). 설계는 이 서비스들의 동작이 변하지 않는 방식(신규 메서드를 추가하고 기존 경로는 유지)을 택한다.
- 확인하지 못한 것: 이 변경으로 발행 병목이 실제로 사라지는지(직접 측정 없음, 가설이며 배포 뒤 default 의 재현 부하가 판가름). 병목이 브로커나 call-manager 소비 쪽으로 옮겨 가는지. 브로커의 비동기 채널 오류 비율.
- 범위 밖 발견(한 줄 제안만): `Observe(float64(elapsed.Milliseconds()))` 절삭, `ariSock` defer 누적, `publishExchange` 등의 `r.connection` 무잠금 읽기(일부 경로만 `connectionGet()` 사용), RPC 응답 큐 재사용(개선안 B).

## 2. 설계

범위는 `bin-common-handler` 의 발행 전용 채널 지원과 계측, 그 테스트, 이 문서다. proxy 소스(`ari_handler.go`, `main.go`)는 이 문서의 대상이 아니며 뒤이은 카드가 호출 방식에 맞춰 바꾼다. 목표는 proxy 의 ARI 이벤트 발행에서 이벤트당 채널 open, close 왕복 2회를 없애는 것이다.

### 2.1 선택: 신규 메서드 추가 (공용 `publishExchange` 전체 변경 기각)

- 채택: `rabbit` 구현체에 `EventPublishOnPublisherChannel(topic string, key string, evt *sock.Event) error` 메서드를 추가한다. 구현은 연결당 하나의 발행 전용 채널을 지연 생성해 재사용한다. `Rabbit`, `SockHandler` 인터페이스는 확장하지 않는다. 대신 `sockhandler` 패키지의 새 파일(`publisher_channel.go`, `main.go` 가 아니므로 `go:generate` mock 대상이 아님)에 선택 능력 인터페이스 `PublisherChannelPublisher`(위 메서드 하나)를 정의하고, `notifyhandler` 가 `h.sockHandler.(sockhandler.PublisherChannelPublisher)` 타입 단언이 성공하면 새 메서드를, 실패하면 기존 `EventPublish` 를 쓴다(대체 경로는 동작이 기존과 같다). `NewSockHandler` 가 돌려주는 값의 동적 타입은 `*rabbit` 이라 운영에서는 항상 단언이 성공한다(proxy 는 `NewSockHandler` 결과를 래퍼 없이 `NewNotifyHandler` 에 넘긴다: `voip-asterisk-proxy/cmd/asterisk-proxy/main.go:75,108-109`). 누군가 `SockHandler` 를 래핑해 대체 경로로 조용히 돌아가는 것을 막기 위해 (1) `sockhandler` 의 테스트가 기본 factory 로 만든 `NewSockHandler(sock.TypeRabbitMQ, "")` 결과의 단언 성공을 검사하고, (2) 대체 경로가 쓰이면 프로세스당 1회 Info 로그를 남긴다. `notifyhandler.PublishEventRaw` 의 fanout 분기만 이 경로를 쓴다(`PublishEventRaw` 의 프로덕션 호출자는 proxy 하나). 기존 `EventPublish`, `EventPublishWithDelay`, `RequestPublishWithDelay`, `consume.go:169` 의 지연 재발행, `PublishEvent`, `PublishEventWithRoutingKey` 등은 바뀌지 않는다.
- 기각 0, `Rabbit` 과 `SockHandler` 인터페이스에 메서드를 추가: 이 인터페이스를 전부 손으로 구현한 테스트 대역이 `bin-rag-manager/pkg/listenhandler/main_test.go:23` 의 `mockSockHandler` 에 있다. 메서드를 추가하면 그 모듈의 테스트가 컴파일되지 않아 `bin-rag-manager` 를 고쳐야 하고(그 모듈은 자동 배포 서비스이며 path-filter 로 workflow 가 실행된다), 두 gomock 파일도 재생성된다. 선택 능력 인터페이스는 이 파급이 없다. 단점은 타입 단언이 컴파일 시점 보증이 아니라는 점이며 위 테스트로 보완한다.
- 기각 1, `publishExchange` 자체를 장수 채널로 변경: 38개 모듈이 동시 goroutine 에서 쓰는 모든 발행의 의미가 바뀐다. 호출마다 close-ok 왕복이 배리어였으므로 반환 시점이 "브로커가 그 발행을 처리한 뒤" 에서 "소켓 쓰기 직후" 로 달라지고, 채널 하나의 서버 오류가 같은 채널의 다른 호출자에게 번진다. 호출자별 영향을 모두 검증할 수 없고 되돌림 범위가 넓다. 이득은 proxy 외 서비스의 속도 개선이지만 이 티켓의 대상이 아니다.
- 기각 2, 호출자가 채널을 직접 받는 새 공개 타입: `sockhandler` 뒤에 `rabbitmqhandler` 를 숨기는 규칙(consumer 가 rabbitmqhandler 를 import 하지 않음)을 깨고 proxy 에 연결 수명주기를 떠넘긴다.
- 기각 3, `PublishEventRaw` 만의 별도 연결: 연결 하나 더, 재연결 코드 중복. 채널 하나로 충분하다.
- `SockHandler`, `Rabbit` 인터페이스와 `mock_sockhandler.go` 는 바뀌지 않는다(`mock_rabbitmqhandler.go` 는 비공개 `amqpChannel` 확장 때문에 재생성되며 모듈 밖 영향 없음). 따라서 다른 모듈의 테스트 대역(`bin-rag-manager` 의 수제 `mockSockHandler`, `bin-outdial-manager` 의 `fakeSock` 등)은 영향이 없다.

### 2.2 호출 경로와 proxy 가 쓰는 인터페이스

`PublishEventRaw` -> `publishEventWith(h.publishDirectEventRaw, ...)`(`publishEvent` 는 `publishEventWith(h.publishDirectEvent, ...)` 로 같은 본문을 쓴다) -> 타입 단언 성공 시 `rabbit.EventPublishOnPublisherChannel`, 실패 시 `sockHandler.EventPublish`.

- `PublishEventRaw(ctx, eventType, dataType, data)` 시그니처와 proxy 의 호출 코드는 그대로다. 즉 proxy 호출 코드는 바꾸지 않아도 되며 새 공용 코드로 다시 빌드한 이미지에서 채널 재사용이 적용된다. 단 CI 의 path-filter(`.circleci/config.yml:23,59`)는 `bin-common-handler/` 변경에 대해 `bin-common-handler` workflow 만 실행하고 `voip-asterisk-proxy` workflow 는 `voip-asterisk-proxy/` 아래 변경이 있어야 실행된다. 따라서 이 PR 이 proxy 이미지를 만들려면 proxy 디렉터리의 변경이 같은 PR 에 있어야 한다. 뒤이은 voip 카드가 2.7 의 proxy 계측과 `docs/operations.md` 갱신으로 그 변경을 담고, 그 변경 없이 공용 변경만 머지하면 proxy 는 새 코드로 빌드되지 않는다는 의존을 PR 본문에 적는다.
- `publishEventWith(direct, ...)` 의 세 분기 중 `default`(fanout) 분기의 `direct` 함수만 `publishDirectEventRaw` 로 바뀐다. 지연(`delay > 0`)과 topic 분기는 기존 경로를 쓴다. topic 분기는 proxy 가 아닌 topic 활성 핸들러에서만 켜지고 `PublishEventRaw` 의 프로덕션 호출자는 topic 비활성인 proxy 뿐이다.
- 기존 `promNotifyProcessTime`(ms 절삭 histogram, 라벨 이벤트 타입)과 `promNotifyTotal` 은 새 경로에서도 같은 이름과 라벨로 유지해 기존 대시보드가 끊기지 않게 한다. 절삭 문제는 범위 밖이다.

### 2.3 발행 전용 채널의 수명주기 (rabbitmqhandler)

상태: `publisher { mu sync.Mutex; conn amqpConnection; ch amqpChannel }` 하나를 `rabbit` 이 가진다(제로 값 사용 가능, `NewRabbit` 시그니처 불변). 모든 단계는 `mu` 아래에서 한다.

1. 채널 획득: `conn := r.connectionGet()`(잠금 읽기). `conn` 이 nil 이면 오류. 보유 채널이 있고 `p.conn == conn` 이며 `!ch.IsClosed()` 이면 그대로 쓴다. 이유 판정은 연결 교체(`p.conn != conn`)를 먼저, 그다음 `IsClosed()` 를 본다. 연결 포인터 비교를 먼저 하므로 연결이 교체되었으면 `IsClosed()` 와 무관하게 이유는 항상 `connection_changed` 다(채널 닫힘이 함께여도 마찬가지). 폐기 뒤 다음 open 이 실패하면 대기 중인 이유를 `publisher` 에 보관하고 open 이 성공했을 때 그 이유로 `opened_total`, `open_duration` 을 기록한다.
2. 보유 채널이 닫혔거나 연결이 바뀌었으면 버리고 새로 연다. 폐기 시 `Close()` 는 잠금 안에서 부르지 않는다. 이미 닫힌 채널(`IsClosed()` 참)과 연결이 바뀐 채널(이전 연결이 닫혀 있음)은 `Close()` 를 부르지 않는다. 열려 있는 채널을 발행 오류로 버릴 때만 별도 goroutine 에서 `Close()` 를 부른다(close-ok 왕복이 반쯤 끊긴 연결에서 길어질 수 있으므로 호출자와 `mu` 를 붙잡지 않는다. v1.10.0, v1.14.0 모두 이미 닫힌 채널의 `Close()` 는 `nil` 을 돌려주고, 닫힌 채널에 대한 `Publish` 가 `ErrClosed` 를 돌려준다). 이유는 `closed`(서버 또는 로컬이 닫음), `connection_changed`(재연결로 `r.connection` 이 교체됨, `healthChecker` 의 강제 끊김 포함), `publish_error` 로 계측한다. 첫 생성은 `initial`.
3. 새 채널: `conn.Channel()` 후 `NotifyClose(make(chan *amqp.Error, 1))` 를 등록하고, 그 채널을 항상 소비하는 감시 goroutine 을 띄운다(수신 채널이 닫히면 종료, 따라서 채널당 goroutine 하나, 누수 없음). 소비는 amqp091 v1.10.0 에서 `shutdown` 의 무기한 블로킹 전송을 막고 v1.14.0 에서 알림 지연을 막기 위해 필수다. 감시 goroutine 은 오류가 동반된 닫힘 알림(예: 404 exchange 부재, 연결 종료로 인한 닫힘 포함)을 받으면 `channel_error_total{code}` 를 올리고 로그를 남긴다. exchange 가 영구히 없으면 이벤트마다 채널이 열리고 닫히므로 Warn 은 `rabbit` 인스턴스당 초당 1회로 제한하고(`publisher` 의 마지막 Warn 시각을 atomic 으로 비교하며 시계는 `now func() time.Time` 필드로 주입해 테스트가 시간에 의존하지 않게 한다) 나머지는 Debug 로 낮춘다. 카운터는 제한 없이 올린다. 이미 닫힌 채널에 `NotifyClose` 를 등록하면 수신 채널이 즉시 닫히고 감시 goroutine 도 즉시 끝나며, 이 경우는 다음 발행의 `IsClosed()` 검사가 처리한다. `Channel()` 반환 직후 `NotifyClose` 등록 전에 서버가 채널을 닫으면 오류 코드 알림을 놓쳐 `channel_error_total` 이 오르지 않고 다음 발행의 `IsClosed()` 가 재오픈만 처리한다(의도된 한계, 테스트 항목에 포함). 연결 비교(`p.conn == conn`)는 인터페이스 값 비교이므로 테스트 대역은 포인터 타입이어야 한다(비교 불가능한 값 타입은 panic). 이 채널에는 `Publish` 만 호출한다. `QueueBind`, `Consume`, `Qos`, `QueueDeclare` 등 RPC 는 절대 섞지 않는다(VOIP-1431).
4. 발행: `PublishWithContext(context.Background(), ...)`, 속성은 `publishExchange` 와 같다(`ContentType text/plain`, `DeliveryMode Transient`, 헤더 없음). `context.Background()` 를 쓰는 이유도 기존과 같다.
5. 발행 오류(`ErrClosed` 등): 보유 채널을 버리고(2 와 같은 정리) 오류를 호출자에게 돌려준다. 같은 호출에서 재시도하지 않는다.

이 구현은 `amqpChannel` 인터페이스(비공개)에 `IsClosed() bool` 과 `NotifyClose(chan *amqp.Error) chan *amqp.Error` 를 추가한다. `*amqp.Channel` 이 이미 만족하므로 `realConnection` 은 그대로이고, `go generate` 가 `MockamqpChannel`(`mock_rabbitmqhandler.go`)을 재생성하며 `main_test.go` 의 `mockChannel`, `mockChannelWithConsumeCounter`, `closedCaptureMockChannel` 세 대역에 두 메서드를 추가한다(모듈 밖 영향 없음).

잠금 순서 불변식: `publisher.mu` -> `rabbit.mu`(`connectionGet` 의 RLock) 한 방향뿐이다. `connect()` 는 `rabbit.mu` 만 잡고 `publisher.mu` 를 잡지 않으며, 감시 goroutine 은 두 잠금 모두 잡지 않는다. 따라서 교착이 없다.

`Rabbit.Close()` 는 연결을 닫으므로 발행 채널도 함께 닫힌다. 별도 정리는 하지 않고, 닫은 뒤의 발행은 채널 획득 실패 오류로 끝난다.

### 2.4 (b) 스레드 안전성과 (d) 이벤트 순서

- amqp091 의 `Channel` 은 여러 goroutine 이 RPC 를 섞어 쓰는 것을 지원하지 않는다고 문서화되어 있다. 이 채널은 `Publish` 만 쓰지만 보수적으로 획득부터 발행 반환까지 `mu` 하나로 직렬화한다. proxy 는 Asterisk 당 수신 goroutine 하나이므로 경합이 없고 잠금 비용은 무시할 만하다. 다른 호출자가 생기면 같은 잠금으로 순서대로 처리된다.
- 순서: 한 채널의 발행은 브로커에서 발행 순서대로 exchange 에 들어간다. proxy 의 수신 루프가 단일 goroutine 이고 발행이 동기이므로 ARI 웹소켓 수신 순서와 큐 투입 순서가 같다. 기존에도 이벤트 사이에 채널이 달랐을 뿐 직렬이었으므로 `ChannelCreated`, `StasisStart` 의 상대 순서는 바뀌지 않는다. 오히려 채널 재사용은 서로 다른 채널의 투입 순서 경합이 없다는 점에서 약하게 안전하다.
- `mu` 를 쥔 채 채널 open 과 발행 쓰기를 수행하므로 브로커가 막히면 다른 발행자도 기다린다. 기존에도 호출자는 같은 왕복을 기다렸고(proxy 는 단일 goroutine), 새 경로에 다른 호출자는 없다. 무한 블로킹 방지: `Channel()` 는 연결이 닫혀 있으면 즉시 오류다. 연결이 살아 있는 것처럼 보이지만 브로커가 응답하지 않는 경우의 대기는 기존 `Channel()`, `Close()` 호출과 같은 한계이며, 상한은 amqp091 의 하트비트가 정한다(`amqp.Dial` 은 `Config.Heartbeat` 가 0 이면 기본 10초를 쓰고, 죽은 연결의 감지 한계는 읽기 deadline 3 x interval, 즉 대략 30초다: v1.14.0 `connection.go:29,298,1028`. 하트비트로 죽은 연결이 감지되면 연결 종료가 대기 중인 호출을 오류로 깨운다). `healthChecker` 는 같은 `Channel()` 호출을 하므로 이를 끊는 수단이 아니다. `Channel()` 자체에는 timeout 이 없으므로 `mu` 를 쥔 채 호출하는 새 경로도 같은 한계를 가진다(기존 경로와 같은 위험이며 회귀가 아니다). 새 폐기 경로는 위처럼 `Close()` 를 잠금 밖으로 빼므로 새 대기 지점을 만들지 않는다.

### 2.5 (c) 오류와 재연결, 실패 정책

- 정책은 현재와 같다(현행 유지): 발행 실패는 `PublishEventRaw` 가 `Errorf` 로 로그를 남기고 이벤트를 버린다. 같은 호출에서 재시도하지 않는다. 새 정책을 정하지 않으므로 이 카드에서 block 하지 않는다. 다만 선택지로 "`ErrClosed` 를 받으면 같은 호출에서 새 채널로 한 번 재시도" 가 있고, 이는 중복이나 순서 역전 판단이 필요한 새 정책이라 이 변경에 넣지 않으며 필요하면 default 가 결정할 사항이다(권고: 배포 뒤 `channel_error_total` 과 `publish_error_total` 이 실제로 올라가는지 본 다음에 결정).
- 채널이 서버 오류로 닫히면 다음 발행이 `IsClosed()` 로 이를 감지해 채널을 새로 연다. 오류를 일으킨 발행 한 건은 비동기라 브로커에서 거부되어도 호출자에게 보이지 않는다(confirm 모드 아님, 기존 `Close()` 오류 무시와 같은 정보 수준). 달라진 점은 오류 코드가 Warn 로그와 `rabbitmqhandler_publisher_channel_error_total` 로 남는다는 것이다(기존에는 `_ = channel.Close()` 로 버려져 조용히 사라짐). 채널이 닫힌 사실이 reader 에서 반영되기 전의 짧은 구간에 발행된 이벤트는 브로커가 닫는 중인 채널에서 버려질 수 있다. PR 본문에는 로컬 실측 수치를 넣고 default 가 수용 여부를 확인한 뒤에만 머지한다(게이트). 이 구간은 새로 생기는 손실 경로다: 이전에는 이벤트마다 새 채널이라 오류가 해당 이벤트 하나에만 영향을 주었지만, 재사용 채널에서는 서버가 `channel.close` 를 보낸 뒤 reader 가 처리하기 전까지(대개 브로커 왕복 시간 이내)에 발행된 이벤트가 브로커에서 버려질 수 있고 `Publish` 호출은 성공을 반환한다. 영향 건수는 대략 그 시간 x 발행률이다. 그 시간("대개 브로커 왕복 시간 이내")은 가정이며 verify 2 에서 로컬 브로커로 실측한다. `rabbitmqhandler_publisher_publish_duration_seconds_count` 의 증가율과 `channel_error_total` 로 상한을 가늠할 수 있다. 영구 설정 오류(exchange 부재)에서는 기존에도 매 이벤트가 사라졌으므로 회귀가 아니다. 감시 goroutine 은 닫힘 알림을 받을 때 "그 채널로 발행한 누적 건수"(채널별 atomic 카운터, 이벤트당 비용 수 ns)를 로그 필드로 남겨 운영자가 손실 창의 규모를 가늠할 수 있게 한다. 이 소실 창은 브리프 4절이 이미 지적한 의미 변화(브로커가 처리했음을 호출이 보장하지 않음)의 직접 결과이며 대표님이 결정한 채널 재사용 자체에 내재한다. 따라서 새 정책을 정하는 것은 아니지만 PR 본문과 완료 요약에 명시해 default 가 수용 여부를 확인할 수 있게 한다. confirm 모드나 `mandatory` 로 이 구간을 없애는 방안은 발행당 왕복을 되살려 이 변경의 목적과 충돌하므로 채택하지 않는다.
- 재연결: `reconnector` 가 `r.connection` 을 교체하면 다음 발행이 `p.conn != connectionGet()` 을 감지해 새 연결에 새 채널을 연다. 재연결 중(`connect()` 의 dial 재시도 루프)에는 이전 `r.connection` 이 닫힌 상태이므로 `Channel()` 이 즉시 `ErrClosed` 를 돌려주어 발행은 실패 로그로 끝나며 블로킹하지 않는다. 이 동작은 기존 `publishExchange` 와 같다. `redeclareAll` 과의 상호작용: 발행 채널은 선언을 하지 않는다. exchange 는 proxy 시작 시 `NewNotifyHandler` 가 `TopicCreate` 로 선언하고(`notifyhandler/main.go:205`) 재연결 때 `redeclareAll` 이 자기 채널로 다시 선언한다. 브로커가 exchange 를 잃은 재시작 직후 `redeclareAll` 이 끝나기 전의 발행은 404 로 채널이 닫히지만, 다음 발행이 채널을 다시 열므로 기존 동작(매번 새 채널이 404 로 닫힘)과 같은 손실 구간이며 더 길어지지 않는다.
- 이 경로는 `r.connection` 을 `connectionGet()` 으로 읽는다. 기존 경로의 무잠금 읽기는 바꾸지 않는다(범위 밖).

### 2.6 호출자별 의미 변화 확인 (e) 롤아웃, 되돌림

| 변화 | 영향을 받는 호출자 |
|---|---|
| close-ok 배리어 소멸, 반환 시점이 소켓 쓰기 직후 | `EventPublishOnPublisherChannel` 호출자만. 현재 `PublishEventRaw` 의 호출자 proxy 하나이고 proxy 는 반환 후 아무것도 보장받지 않는다(반환값 없음, 다음 `ReadMessage` 로 진행). |
| 채널 오류가 다른 발행과 공유 | 같은 이유로 proxy 뿐. 같은 exchange(`asterisk.all.event`) 하나에만 발행한다. |
| 기존 호출자(`EventPublish` 등 38개 모듈) | 없음. 코드 경로가 바뀌지 않는다. `notifyhandler` 의 `PublishEventRaw` 단위 테스트(`publish_test.go`)는 mock 이 선택 능력 인터페이스를 구현하지 않아 대체 경로(`EventPublish`)를 타므로 기대가 바뀌지 않는다. |

- 롤아웃: 호출 측 wire 형식(exchange, 라우팅 키, 본문, 속성)이 같으므로 구버전 proxy 와 신버전 proxy 가 같은 exchange 에 동시에 발행해도 소비자는 구별하지 못한다. Asterisk 인스턴스마다 proxy 가 하나이므로 인스턴스별 순차 전환이 가능하다.
- 되돌림: 이전 proxy 이미지로 재배포(공용 코드 되돌림 불필요). `docker-build` 는 빌드마다 `:$CIRCLE_SHA1` 태그를 푸시하고 main 에서만 `:latest` 를 덧붙이므로(`.circleci/config_work.yml:3197-3203`) 이전 커밋 SHA 태그로 돌릴 수 있다. 공용 변경만 되돌려야 하면 신규 메서드와 `PublishEventRaw` 의 연결 한 줄을 revert 하면 되고 다른 서비스에 영향이 없다. 새 전역 플래그는 만들지 않는다.
- 병목 이동 예고: 발행이 빨라지면 병목이 브로커나 call-manager 소비 쪽으로 옮겨 큐 ready 적체로 나타날 수 있다. 예상된 결과이며 이 변경은 소비 쪽을 바꾸지 않는다.

### 2.7 (f) 계측

`rabbitmqhandler/metrics.go` 에 기존 init 등록 방식으로 추가한다. 모두 vec 이므로 관측값이 없으면 시리즈가 나오지 않아 이 경로를 쓰지 않는 서비스의 `/metrics` 출력은 변하지 않는다.

| 이름 | 종류 | label | 의미 |
|---|---|---|---|
| `rabbitmqhandler_publisher_publish_duration_seconds` | histogram | `result`(ok, error) | 잠금 대기, 채널 획득, 발행 쓰기를 포함한 소요(초). 버킷: 25us, 50us, 100us, 250us, 500us, 1ms, 2.5ms, 5ms, 10ms, 50ms, 250ms, 1s |
| `rabbitmqhandler_publisher_channel_open_duration_seconds` | histogram | `reason`(initial, closed, connection_changed, publish_error) | 채널 open 왕복 소요(초). 버킷: 500us, 1ms, 2.5ms, 5ms, 10ms, 50ms, 250ms, 1s, 5s |
| `rabbitmqhandler_publisher_channel_opened_total` | counter | `reason`(같음) | 채널 open 횟수. 정상 상태에서 거의 0 증가 |
| `rabbitmqhandler_publisher_channel_error_total` | counter | `code`(amqp 오류 코드 숫자 문자열) | 오류가 동반된 채널 닫힘 알림 횟수. 404, 403, 406 같은 채널 예외와, 재연결이나 `healthChecker` 의 강제 `Close()` 에 따른 연결 종료(320, 504 등)를 모두 포함하므로 설정 오류만 보려면 `code` 로 거른다 |
| `rabbitmqhandler_publisher_publish_error_total` | counter | `stage`(open, publish) | 발행 실패 횟수 |

- 해석 주의: `publish_duration` 은 채널 open 시간을 포함하므로 정상 상태 분포는 `channel_opened_total` 증가가 없는 구간으로 본다. 기존 `promNotifyProcessTime` 은 ms 절삭이라 재사용 뒤 대부분 0 버킷에 몰려 단계 하락처럼 보이므로 PR 본문에 사전 고지한다.
- 이벤트당 비용(계측 부분, 가정): `time.Now` 2회, `WithLabelValues` 1회, histogram `Observe` 1회로 합쳐 수백 ns 이하. 구현 단계에서 벤치마크로 실측해 문서 3절에 적는다.
- 이 histogram 은 `result` 라벨 값이 2개(ok, error)뿐이고 `Seconds()` 를 float 로 그대로 관측한다(ms 절삭 없음).
- proxy 루프 점유율은 proxy 소스에서 측정해야 하므로 이 카드 범위가 아니다. 뒤이은 proxy 카드가 구현할 수 있도록 제안만 적는다: proxy 패키지 안의 counter `asterisk_proxy_ari_loop_busy_seconds_total`(`ReadMessage` 반환 직후부터 `PublishEventRaw` 반환까지), `asterisk_proxy_ari_loop_read_wait_seconds_total`(직전 발행 완료부터 `ReadMessage` 반환까지). 점유율 = busy / (busy + read_wait). 이벤트당 비용은 `time.Now` 2회와 counter 2회로 수백 ns 이하.

### 2.8 (g) 공용 코드 변경의 파급

- `bin-common-handler` 를 replace 하는 모듈은 38개(+ 자신)이며 모두 다음 빌드에서 이 변경을 컴파일에 포함한다. CI 의 path-filter(`.circleci/config.yml`)는 변경된 디렉터리의 workflow 만 실행하므로 공용 변경 자체는 `bin-common-handler`(verify 전용, 자동 실행) workflow 만 실행한다. proxy workflow 는 proxy 디렉터리 변경(2.2)이 같은 PR 에 있을 때만 실행된다. 다른 서비스는 자신의 다음 빌드에서 변경을 포함하며 이 PR 이 그 빌드를 트리거하지 않는다. 그 때문에 이 PR 의 CI 가 다른 모듈의 컴파일을 확인해 주지 못하므로 구현 단계에서 영향 모듈 전체의 테스트 컴파일을 로컬에서 확인한다(3절).
- 변경이 없는 서비스에 동작 변화가 없는 근거: (1) 기존 함수의 본문을 바꾸지 않는다(`publishExchange`, `EventPublish` 등 불변). `notifyhandler.publishEvent` 의 본문은 `publishEventWith(direct, ...)` 로 옮겨지고 `publishEvent` 는 `publishEventWith(h.publishDirectEvent, ...)` 한 줄이 된다. 이 리팩터링은 동작 불변이며 근거는 기존 `publish_test.go` 의 `publishEvent` 호출 테스트(`:618,673,1087`)가 수정 없이 통과하는 것이다. (2) 신규 메서드는 `PublishEventRaw` 외에 호출되지 않고 인터페이스는 바뀌지 않는다. (3) 신규 메트릭은 vec 이므로 관측 전에는 시리즈가 없다. 이름이 기존 등록과 겹치지 않음은 `git grep rabbitmqhandler_publisher_` 로 확인한다. (4) 신규 goroutine 은 발행 전용 채널을 연 경우에만 생긴다.
- `SockHandler`, `Rabbit` 인터페이스와 `mock_sockhandler.go` 는 바뀌지 않는다. `amqpChannel` 확장으로 `mock_rabbitmqhandler.go` 의 `MockamqpChannel` 만 재생성되며 비공개 타입이라 모듈 밖에 영향이 없다.

## 3. verify 항목

1. 단위 테스트(mock 연결과 채널, 네트워크 없음. mock 채널은 `IsClosed` 를 임의 시점에 참으로 바꾸고 `NotifyClose` 수신 채널에 오류를 주입할 수 있어야 한다): 정상 발행에서 채널 open 1회 후 N회 재사용, 서버 닫힘(`IsClosed`) 뒤 재오픈과 `closed` 이유, 연결 교체(`connection_changed`) 뒤 재오픈, 발행 오류 뒤 채널 폐기와 다음 발행의 재오픈, 채널 open 실패 시 오류와 `publish_error_total{stage=open}`, 동시 호출 직렬화(`-race`, 동시 N goroutine 에서 채널 open 1회, 발행 N회, 겹침 없음), 순서 유지, 감시 goroutine 의 소비와 종료(누수 없음. 감시 함수를 직접 호출해 수신 채널을 닫으면 함수가 반환함을 신호 채널로 관측하는 것을 기본으로 하고, `runtime.NumGoroutine` 비교는 보조로 쓴다. 이 저장소에는 goleak 의존이 없다), 발행 전용 채널에 RPC 를 섞지 않음(mock 채널이 `PublishWithContext`, `IsClosed`, `NotifyClose`, `Close` 외의 메서드 호출(`QueueBind`, `Consume`, `Qos`, `QueueDeclare` 등)이 오면 실패하고, 그런 호출을 넣는 변이를 잡는다), Warn 로그 초당 1회 제한(주입한 시계로 영구 오류에서 같은 초의 N 건 발행 시 Warn 1건, 카운터는 N), 닫힘 알림 로그의 채널별 누적 발행 건수, 폐기 뒤 open 실패 후 성공 시 이유 이월, 연결 교체와 `IsClosed` 참이 함께일 때 `connection_changed`, 이미 닫힌 채널에 `NotifyClose` 를 등록한 경우, 폐기 `Close()` 가 블로킹해도 호출자와 `mu` 가 멈추지 않음, `code` 라벨이 숫자 문자열 한정임, 메트릭 증가. `sockhandler` 테스트는 `rabbitmqhandler.NewRabbit("")` 가 `PublisherChannelPublisher` 단언을 만족함을 검사하고, `notifyhandler` 테스트는 단언 성공 경로(새 메서드 호출)와 실패 경로(`EventPublish`) 둘 다를 검사한다.
2. 실제 amqp091 확인(로컬 RabbitMQ 컨테이너, 외부 호출 없음, 비용 없음): 채널 재사용(브로커 채널 수 증가 없음, 메시지 수신 순서), 존재하지 않는 exchange 로 발행해 채널이 서버에 의해 닫힌 뒤 다음 발행의 재오픈과 오류 코드 기록, 브로커 컨테이너 재시작 뒤 `reconnector` 를 거쳐 재개되는 발행. 이 테스트는 환경 변수로 브로커 주소가 주어질 때만 실행하고 없으면 `t.Skip` 과 사유 로그를 남긴다. 로컬 검증에서는 일회용 컨테이너를 띄워 실행하고 결과를 카드 코멘트에 남긴다. 존재하지 않는 exchange 로 연속 발행했을 때 채널 닫힘이 관측되기까지 호출은 성공하지만 브로커에서 버려진 건수(수신 건수와 발행 건수의 차)도 실측해 코멘트에 남긴다(2.5 의 소실 창 가정의 근거)(CI 에는 브로커 컨테이너가 없으므로 CI 에서는 skip 이며, 그래서 mock 기반 단위 테스트가 CI 의 게이트다).
3. 변이 확인(scratch 복사본): 채널 재사용 분기 제거, `IsClosed` 검사 제거, 연결 교체 검사 제거(`IsClosed` 검사와 서로 다른 테스트가 잡아야 한다), 발행 오류 시 채널 폐기 제거, 잠금 제거, NotifyClose 소비 제거, `result` 라벨 뒤바뀜, 폐기 `Close()` 를 잠금 안으로 되돌림, 발행 채널에 RPC 호출을 끼워 넣음, Warn 제한 제거, 타입 단언 성공과 실패 분기 뒤바뀜 각각이 신규 테스트를 실패시킨다.
4. `go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m` 를 `bin-common-handler` 에서 통과한다. 영향 모듈(`bin-common-handler` 를 replace 하는 38개 모듈)은 `go build` 만으로는 `_test.go` 가 컴파일되지 않으므로 각 모듈에서 `go vet ./...`(테스트 포함 컴파일)를 실행해 결과를 summary 에 적는다. `voip-asterisk-proxy` 는 전체 5단계를 실행한다. `docs/architecture.md` 를 같은 변경에서 고친다: 메트릭 절(`:122` 의 "공용 코드는 자기 namespace 로 메트릭을 등록하지 않는다" 서술은 `rabbitmqhandler_event_*` 선례와 신규 `rabbitmqhandler_publisher_*` 가 고정 이름의 전역 등록이라는 사실과 어긋나므로 정정하고, 소비자 서비스가 같은 이름을 등록하면 `MustRegister` 가 panic 한다는 경고를 추가), 소비 모듈 수(`:118` 의 37개를 38개로)와 발행 전용 채널 절 추가.
5. 범위 밖(한 줄 제안): `Milliseconds()` 절삭 일괄 수정, `ariSock` defer 누적, 기존 경로의 `r.connection` 무잠금 읽기, RPC 응답 큐 재사용, call-manager 소비 쪽 계측.
