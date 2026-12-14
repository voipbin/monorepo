# VOIP-1783 공용 RPC 와 발행 경로의 AMQP 채널 재사용, 호출별 응답 큐 제거

## 1. 티켓 검토 (이슈 분석)

판정: **유효**. 기준은 origin/main `012476868`(VOIP-1782 squash 포함)이다. 아래 주장을 모두 틀렸다고 가정하고 코드로 반증을 시도했다.

### 1.1 반증하지 못한 주장

| # | 주장 | 확인한 코드 (`bin-common-handler/pkg/rabbitmqhandler`) |
|---|---|---|
| 1 | `RequestPublish` 는 RPC 1건마다 채널 open, 이름 없는 exclusive 자동 삭제 응답 큐 declare, consume, 발행, close 를 한다 | `publish.go:55`(`Channel()`), `:59-61`(deferred `Close`), `:64-71`(`QueueDeclare("", false, true, true, ...)`), `:77-85`(`Consume`, autoAck true), `:94-105`(발행) |
| 2 | 채널 open, declare, consume, close 에는 시간 상한이 없고 응답 대기만 ctx 로 제한된다 | `publish.go:110-119`(`select` 가 `ctx.Done()` 와 응답 채널만 본다). 발행은 `context.Background()`(`:95`) |
| 3 | `publishExchange` 는 발행마다 채널을 열고 닫는다 | `publish.go:16`, `:20-22`. 직접 호출자: `EventPublish`(`:133`), `RequestPublishWithDelay`(`:147`), `EventPublishWithDelay`(`:161`), 재시도 재발행(`consume.go:169`, `amqp.Persistent`). `EventPublish` 의 호출자: `notifyhandler/publish.go:221, :283, :294`(`publishDirectEvent` 포함)와 `requesthandler/publish_event.go:31`, 지연 이벤트는 `notifyhandler/publish.go:329`. 즉 `publishExchange` 의 본문을 바꾸면 영향은 `RequestPublish` 보다 넓어 모든 서비스의 이벤트 발행이 된다 |
| 4 | 서버 응답 두 경로가 응답마다 채널을 연다 | `consume.go:311-317`(정상 응답), `:362-369`(`publishRPCErrorResponse`). 둘 다 기본 exchange 에 `message.ReplyTo` 로 발행 |
| 5 | `RequestPublish` 는 `CorrelationId` 를 설정하지 않고 서버는 되돌려 준다 | 요청 `publish.go:100-104`(필드 없음). 응답 `consume.go:335`, `:379`(`CorrelationId: message.CorrelationId`). 브리프의 333, 377행은 현재 335, 379행이다(줄 이동, 내용 동일) |
| 6 | VOIP-1782 발행 전용 장수 채널 API 가 있고 asterisk-proxy 이벤트에만 적용되었다 | `publisher_channel.go:73`(`EventPublishOnPublisherChannel`). 호출자는 `notifyhandler/publish.go:317`(`publishDirectEventRaw`) 하나이고 그 호출자는 `PublishEventRaw`, 프로덕션 호출자는 `voip-asterisk-proxy/pkg/eventhandler/ari_handler.go:85` 하나다 |
| 7 | amqp091 버전 | `bin-common-handler/go.mod:81` `v1.14.0` |
| 8 | `RequestPublish` 의 프로덕션 호출자는 `requesthandler` 하나다 | `requesthandler/send_request.go:76`(`sendDirectRequest`). 지연 요청은 `:88` |
| 9 | `replace => ../bin-common-handler` 모듈 39개, 자동 배포 서비스 35개 | `grep -l` 로 39개 확인, `.circleci/auto-deploy-services.txt` 의 비주석 줄 35개(call-manager 포함). 그 파일의 헤더 주석(`:5-8`)이 자동 배포 금지로 명시한 서비스는 4개이며(`bin-trigger-sender`, `voip-asterisk-proxy`, `voip-rtpengine-proxy`, `voip-kamailio-proxy`) 승인 클릭 배포라 서버 쪽(`ConsumeRPC`) 변경의 반영 시점이 다른 서비스는 이 4곳이다. 39 와 35 의 차이 4와 같다 |
| 10 | 서비스 이미지는 빌드 때 소스에서 공용 코드를 가져온다 | `bin-call-manager/Dockerfile:9` 의 `go mod vendor`. 따라서 공용 함수 본문 변경은 replace 모듈의 다음 배포에 잠재 적용된다 |

### 1.2 틀리거나 보정이 필요한 주장

- 브리프 1절 12항은 "`publisher_channel.go` 는 Publish 전용" 이라고 하며 맞다(`publisher_channel.go:104` 외 RPC 호출 없음). 단 이 채널은 `publisherState` 하나가 `rabbit.publisher` 필드에 고정되어 있어(`main.go:135`) 용도별로 둘 이상 만들 수 없다. 설계에서 다룬다.
- 서버 응답 경로의 `consume.go:311-344` 와 `:350-384` 에는 채널 재사용 장치가 없다. 맞다.
- 현재 서버 응답 의미(변경 시 보존할 기준): `res == nil` 이면 `ReplyTo` 가 있어도 응답하지 않고 nil 을 반환한다(`consume.go:300-303`). 핸들러 오류이면 `publishRPCErrorResponse` 로 500 을 보낸다(`:296-298`). 채널을 연 뒤 `json.Marshal` 이 실패하면 응답 없이 반환하고(`:311-325`) 호출자는 ctx 만료까지 기다린다. 존재하지 않는 큐로 발행하면 `mandatory=false` 라 조용히 버려지고 호출자는 ctx 만료까지 기다린다.
- 현재 호출자 의미: `RequestPublish` 는 응답의 `CorrelationId` 를 검사하지 않는다(exclusive 큐라 필요가 없었다. 고정 큐나 direct reply-to 에서 처음 필요해진다). 연결이 끊겨 응답 채널(`chanRes`)이 닫히면 `<-chanRes`(`publish.go:113`)가 빈 값으로 풀려 빈 본문의 `json.Unmarshal` 오류로 끝나며 연결 끊김과 구별되지 않는다. 이 오류 모양은 새 방식에서 명시적인 오류로 바뀌므로 설계 (a), (c) 에서 다룬다.
- `amqpChannel` 인터페이스(`main.go:43-61`)는 mock 용 추상화이므로 새 메서드를 쓰면 이 인터페이스와 `mock_rabbitmqhandler.go` 를 함께 넓혀야 한다(모듈 밖 영향 없음, 비공개 타입).
- 이미 해결된 것은 없다. `gh pr list --state all --search VOIP-1783` 결과 0건, `rabbitmq OR amqp OR channel` 제목의 열린 PR 0건. `git log` 로 최근 변경된 `rabbitmqhandler` 는 VOIP-1782(발행 전용 채널)가 마지막이고 RPC 와 서버 응답 경로는 건드리지 않았다.

### 1.3 영향 범위와 숨은 가정

- 호출자 `RequestPublish` 의 서버는 `ConsumeRPC` 를 쓰는 모든 서비스(`bin-common-handler` 밖의 `ConsumeRPC` 호출 37곳)이며 모두 응답을 기본 exchange 에 `ReplyTo` 를 라우팅 키로 발행하는 같은 구현이다. RPC 서버가 다른 구현인 곳은 없다(저장소 안 `ReplyTo` 사용처 확인: `rabbitmqhandler` 와 `bin-trigger-sender` 의 자체 클라이언트(별도, 이 변경 대상 아님), 나머지는 AI 메시지 도메인의 무관한 필드).
- amqp091 v1.14.0 의 `Channel.call`(`channel.go:339-391`)은 요청 송신과 응답 수신 사이를 잠그지 않아 같은 채널에서 동기 메서드(`QueueDeclare`, `Consume`, `QueueBind` 등)를 동시에 부르면 응답이 뒤섞일 수 있다. `bin-api-manager/pkg/websockhandler/scoperefcount.go:39-48` 의 주석(v1.10.0 기준)과 `queue.go` 의 전용 채널 우회(VOIP-1431)가 같은 사실이다. `Publish`(`channel.go:1886-1960`)는 `call` 을 쓰지 않는 비동기 송신이라 공유해도 이 문제가 없다. 따라서 재사용하는 채널에는 동기 메서드를 채널을 공유하기 전 한 번만 부르고 이후에는 `Publish` 만 부른다는 것이 설계 제약이다(설계 2.3).
- 브리프의 "호출자만 바꾸면 서버 호환" 은 `CorrelationId` 를 서버가 되돌려 주는 것(위 5)에 의존한다. 서버 두 경로 모두 되돌려 준다.
- direct reply-to 가 "현재 RabbitMQ 버전과 서버 응답 방식에서 동작하는가" 는 브리프가 확인하지 못했다고 적은 항목이다. 이 카드에서 일회용 로컬 컨테이너로 확인했다(2.2 의 확인 결과 표). 운영 브로커의 버전은 확인할 수 없고(운영 접근 금지) 확인하지 못한 것으로 남긴다.
- 브리프 1절의 churn 수치(채널 open/close 초당 약 5,000회, 임시 큐 declare/delete 초당 약 1,000회)는 추정이며 이 문서는 인용하지 않는다. 확인하지 못한 것: 브로커의 실제 churn, 이 변경으로 RPC 지연과 구독 큐 적체가 줄어드는지(배포 뒤 재현 부하로 확인).

## 2. 설계

(설계 단계에서 이어서 작성한다.)
