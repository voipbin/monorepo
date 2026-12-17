# VOIP-1807 웹챗 SMS 인증번호 액션

> The length of the code is no longer fixed at 6 digits: see `VOIP-1807-sms-code-length-design.md` (option `code_length`, 4 to 8). Statements in this document that say 6 digits are the default.

기준: origin/main `25b27ff8e`. 공개 저장소 문서이므로 내부 주소, 비밀값, 인스턴스 수, 내부 절차는 쓰지 않는다.
문서는 세 단계로 쓴다. 1장 이슈 확인/분석, 2장 디자인(무엇을 어디에 둘지), 3장 설계(구체 구조와 수치).

## 1. 이슈 확인/분석

### 1.1 전제 검토: 부분 유효

코드로 확인한 사실:

| 주장 | 확인한 코드 |
|---|---|
| 웹챗 메시지마다 새 activeflow, 같은 conversation 참조 | conversation-manager `conversationhandler/execute_mode.go:140-149`(웹챗)가 `message.go:48` `executeActiveflow` 를 부르고, 그 안의 `:61` 이 `FlowV1ActiveflowCreate(..., ReferenceTypeConversation, m.ConversationID, ...)` 뒤 `setVariables`, `FlowV1ActiveflowExecute` 를 한다. 웹챗 세션 시작 트리거는 `create_and_execute_flow.go:92` 에서 같은 `FlowV1ActiveflowCreate` 를 부른다. 즉 ReferenceTypeConversation 으로 activeflow 를 만드는 경로는 이 둘이다(`message.go:61` 은 `execute_mode.go:95`, `:108`, `:124`, `:149` 에서 LINE, SMS, WhatsApp, 웹챗 모두를 위해 호출되며 이 기능은 웹챗만 대상으로 한다) |
| 같은 conversation 의 메시지가 병렬, 무순서 | `subscribehandler/main.go:127`(prefetch 10), `:137`(`go h.processEvent(m)`) |
| 웹챗 conversation 은 Self=위젯, Peer=세션 | `execute_mode.go:130-143`(Self.Target 은 위젯 UUID), `messagehandler/send.go:174-199`(Peer.Target 은 세션 UUID) |
| 상담원 소유 conversation 은 Flow 미실행 | `event_webchat.go:135-141` 의 `ExecuteModeAgent` 분기 |
| 발신번호 오류 코드 | `message-manager/pkg/messagehandler/source.go`: SOURCE_INVALID(:40), SOURCE_NOT_OWNED(:95), SOURCE_LOOKUP_FAILED(:105, :144), SOURCE_REQUIRED(:108), DEFAULT_SOURCE_INVALID(:124) |
| 번호 정규화와 검증 | `bin-common-handler/models/address/normalize.go:42`, `normalizeTel :78-98`(앞의 + 와 ASCII 숫자만 남기고 나머지는 버림), `validate.go:13` telRegex `^\+[0-9]{7,15}$` |
| flow-manager 에 난수 생성 없음 | 비테스트 코드에 `math/rand`, `crypto/rand` 사용 없음(grep) |
| 액션 옵션은 실행 직전 변수 치환 | `activeflowhandler/db.go:317-323` |
| message_send 는 reference type 과 무관 | 핸들러 `actionhandle.go:892-918` 는 reference 를 보지 않는다. media type 은 `action.go:379` 의 `MediaTypeNone` |

추가로 확인한 항목:

1. 공급자 미설정(no_provider)에 대응하는 오류 코드는 **없다**. `send.go` 는 접수와 메시지 레코드 생성 뒤 `go h.dispatchSMS/dispatchMMS`(`send.go:125-127`)로 비동기 전송한다. 동기 구간에서 나오는 거부는 cerrors 의 SOURCE_*, DESTINATION_REQUIRED, TEXT_TOO_LONG 과, SMS 경로에서는 cerrors 가 아닌 일반 오류(고객 신원 확인 미완료 `send.go:49`, 잔액 부족 `send.go:100-106`)다. MMS 경로의 잔액 부족만 typed(`send_mms.go:98`)다. 따라서 공급자 부재는 접수 시점에 알 수 없고 접수 뒤 비동기로 실패한다.
2. 방문자 IP 나 boot 토큰 식별자는 flow-manager 에서 얻을 수 없다. 액션이 받는 것은 activeflow(CustomerID, ReferenceType, ReferenceID=conversation id, `models/activeflow/activeflow.go`)와 변수이고, conversation-manager 가 넣는 변수는 `voipbin.conversation.*`, `voipbin.conversation_message.*`(`variable.go:15-72`)뿐이다. 상류(api-manager, webchat-manager)가 방문자 단위 제한을 하는지는 이 분석에서 확인하지 못했다.
3. 셀프호스팅에서 SMS 공급자가 없으면 1과 같다. 접수는 되고 전달은 비동기로 실패한다.

바로잡을 것:

- 신규 액션이 `actionHandleMessageSend` 를 재사용하면, 그 핸들러는 오류를 반환하고 `execute.go:272-277` 이 `return nil, errHandle` 하여 activeflow 가 중단된다. 반면 `case_create`, `conversation_send`, `email_send` 는 오류를 로그만 남기고 `ActionNext` 를 반환한다(`execute.go:243-260`). 신규 액션은 후자를 따라 `MessageV1MessageSend` 를 직접 호출하고 모든 오류를 결과 변수로 바꾼다.
- 인증 상태를 conversation Metadata 에 두는 안은 `ConversationV1ConversationUpdateMetadata` 가 전체 덮어쓰기이고 원자적 compare-and-set 이 없어 시도 차감이 경쟁이 된다. 저장은 flow-manager 의 Redis 로 한다(2장).
- conversation-manager 의 `setVariables` 를 바꾸지 않고, flow-manager 의 `variableCreate`(`variable.go:27`) 에서 conversation 참조일 때 저장소를 읽어 주입하는 방식으로 같은 효과를 낸다. 위 두 생성 경로 모두 flow-manager 의 `Create` 를 거치므로 일관되게 적용된다.

### 1.2 요구와 구현 한계

- 방문자가 입력한 E.164 번호로 SMS 6자리 코드를 보내고, 코드 확인에 성공하면 그 conversation 이 그 번호를 가졌음을 Flow 변수로 알린다. 신규 Flow 액션 2개와 conversation 단위 상태, 다음 메시지의 activeflow 에 상태 변수 주입.
- 요구 대비 한계: (가) 공급자 미설정을 발급 실패로 분기하라는 요구는 동기적으로 구현할 수 없다(1.1-1). 발급은 접수 성공(`sent`)이고 전달 실패는 알 수 없다. 예제 Flow 와 문서에서 "코드가 오지 않으면 다시 요청" 경로를 둔다. (나) 방문자 단위(IP/boot 토큰) 제한은 flow-manager 에서 구현할 수 없다. 대체 근사로 세션 단위(conversation 단위) 제한을 쓰지만 새 세션은 무제한 생성되므로 방어력은 번호당(고객 전체) 제한과 위젯 일일 상한에 있다. 상한은 소진되면 정상 방문자도 막는 서비스 거부 표면이며, 이는 위험으로 문서화한다.

### 1.3 영향 범위와 호출처

신규 액션 타입이 들어오면 갱신해야 하는 곳(전수 확인):

- bin-flow-manager `models/action`: `action.go` 의 Type 상수, `TypeListAll`, `MapRequiredMediasByType`(없으면 `verifyActionType` 이 false 를 반환해 액션이 조용히 건너뛰어진다, `execute.go:370-374`; 값은 `MediaTypeNonRealTimeCommunication`, `activeflow.go:120` 의 conversation 값과 맞춘다), `option.go`, `option_registry.go`, `meta.go` 의 `MetaByType`(Exposure, Flow). 깨지는 테스트: `Test_MetaCoversAllTypes`(meta_test.go), `Test_MetaGolden`(meta_golden_test.go), `Test_OptionStructByType_CoversTypeListAll`(option_registry_test.go), `Test_BuilderExcludedTypesAreInTypeListAll`.
- bin-flow-manager `pkg/activeflowhandler`: `execute.go` 의 switch, 신규 핸들러, `variable.go` 주입, `main.go` 의 `actionDispatchTarget`(`main.go:240`, `execute.go:155` 의 dispatch 지표 라벨로 쓰이므로 누락하면 그 지표만 집계되지 않는다. 동작에는 영향 없음).
- bin-flow-manager `pkg/cachehandler`: 인터페이스에 상태 연산 추가, mock 재생성. `activeflowHandler` 는 현재 `dbhandler`, `variableHandler` 등을 쓰고 cachehandler 를 직접 갖지 않는다(`main.go` 구조체). 주입 지점과 의존 추가가 필요하며 설계에서 정한다.
- bin-ai-manager `pkg/actioncatalog`: `TestActionCatalogMatchesTypeListAll`(main_test.go:16), `TestActionCatalogFieldsMatchOptionStructs`(:51) 가 깨지므로 카탈로그 항목을 추가한다.
- bin-openapi-manager `openapi/openapi.yaml`(액션 타입 enum 과 옵션 스키마)와 `gens/models/gen.go`, bin-api-manager `gens/openapi_server/gen.go`, `gens/openapi_redoc/openapi.json` 재생성. bin-api-manager docsdev RST(`flow_struct_action.rst`, `flow_overview.rst` 의 표)와 `docsdev/build` 재빌드(`git add -f`). flow-manager `docs/domain.md`, `docs/architecture.md`, `docs/operations.md`.

### 1.4 숨은 가정과 위험

1. 이 액션은 웹챗 conversation 에서만 의미가 있다. 액션 시점에 `ConversationV1ConversationGet` 의 Type 이 webchat 이 아니면 `not_supported` 로 결과를 낸다. media type 을 NonRealTimeCommunication 으로 하면 call 참조 flow 는 `verifyActionType` 에서 걸러지지만 이 값은 AI, API, Campaign 등 다른 비실시간 참조도 통과시키므로(`activeflow.go:114-123`) 방어는 액션 안의 참조 검사다.
2. 번호 파싱: `normalizeTel` 이 숫자가 아닌 문자를 전부 버리므로 "+82 10 1234 5678 맞아요 3" 같은 자유 텍스트의 숫자가 이어붙어 검증을 통과한 번호로 SMS 가 나갈 수 있다. 정규화 전에 입력 원문의 형식(공백과 하이픈 정도의 구분자만 허용)을 먼저 검사한다.
3. 인증번호 잔존 경로: SMS 본문(코드 포함)은 message-manager 가 메시지 레코드와 `message_created` 이벤트(웹훅 소비자 포함)로 저장하고 발행한다(`send.go` 의 create 이후). activeflow 는 치환이 끝난 액션 옵션을 `executed_actions` 로 DB 에 저장하고(`activeflowhandler/db.go:148-149`, `:222`), 이 필드는 `WebhookMessage`(`models/activeflow/webhook.go:33`, `:61`)로 고객 API 와 웹훅에 그대로 나간다. 따라서 발급한 코드는 옵션, 변수, 로그에 두지 않고 저장소에만 둔다. 확인 액션의 `code` 옵션은 방문자가 입력한 값의 치환 결과이므로 `executed_actions` 로 고객(웹챗 운영자)에게 노출된다. 방문자의 입력 메시지 자체가 이미 같은 고객에게 conversation 이력과 웹훅으로 전달되므로 새 노출 대상은 생기지 않으며, 코드는 일회성이라 확인 뒤에는 쓸 수 없다. 이 판단은 수용으로 하고 설계 3.9 에서 마스킹 여부를 확정한다.
4. `verify.*` 변수 위조: 예약 접두사 `voipbin.` 는 외부 주입 sanitizer 에서만 강제된다. `variablehandler.SetVariable`(`pkg/variablehandler/variable.go:69-90`)은 키를 검사하지 않고, 이를 쓰는 `variable_set` 액션(`actionhandle.go:982-1010`), 내부 RPC(`listenhandler/v1_variables.go:78`), AI 도구 `set_variables`(bin-ai-manager `aicallhandler/tool.go:130`, `:966-990`, 허용 목록 `toolhandler/whitelist.go:16`)는 모두 임의 키를 쓴다. 방문자 입력에 유도된 AI 가 `verify.state=verified` 를 쓸 수 있다. 완화: 인증 여부의 판단 근거는 변수가 아니라 액션이 저장소에서 읽어 낸 `verify.result`/상태이며, 변수 주입은 activeflow 생성 시점에만 하고, 고위험 업무는 확인 액션 직후 같은 activeflow 안에서 분기하도록 예제와 문서에 쓴다.
5. Redis 는 영속 저장소가 아니다. 소실되면 상태는 `none` 이다(재발급). 인증 상태 수명이 짧은 일시 데이터이므로 DB 스키마 변경과 새 서비스는 필요 없다. flow-manager 는 여러 인스턴스로 운영되므로(배포 정의) 프로세스 메모리 잠금은 쓸 수 없고 Redis 원자 연산이 필요하다. 선례: bin-ai-manager `pkg/cachehandler/builder.go:33` 의 `Cache.Eval`(Lua).
6. 성공 기준은 message-manager 접수 성공이며 단말 전달은 판정하지 않는다.
7. 번호당 제한은 고객 전체 기준이어야 하므로 conversation 과 무관한 키(customer, 번호 해시)가 필요하다. 번호 원문을 키와 로그에 두지 않는다.

### 1.5 차단 조건 점검

공용 메시지 소비자 변경 없음, 고객 단위 새 설정 없음(상한은 상수), 데이터 모델 변경 없음, 새 서비스 없음, 실제 SMS 발송 없음(전부 mock). 단 1.2 의 (가), (나) 는 요구 대비 한계다.

### 1.6 검증 기준(코딩 단계에서 테스트로 옮김)

발급, 확인, 만료, 3회 잠금, 재발급 시 이전 번호 무효, 일회성, 발송 제한, invalid_number(자유 텍스트 숫자 이어붙임 포함), SOURCE_* 와 일반 오류 매핑, 동시 발급 2건, 동시 확인, SMS 본문 고정, 로그 마스킹, 비웹챗 conversation, 소비자(ai-manager, openapi, api-manager) 빌드와 테스트.

## 2. 디자인

무엇을 어디에 두고 어떤 동작을 하는지를 정한다. 구체 구조(키 레이아웃, 스크립트, 함수 시그니처, 테스트 목록)는 3장에서 정한다.

### 2.1 결정 요약

| # | 결정 | 근거와 대안 |
|---|---|---|
| D1 | 액션 2개를 신설한다. 발급 `sms_code_issue`, 확인 `sms_code_verify`. | 한 액션에 두 동작을 두면 옵션이 모드로 갈라져 불명확하다. 두 개로 나누면 Flow 가 분기 의미를 그대로 드러낸다. |
| D2 | 인증 상태는 flow-manager 가 쓰는 Redis 에 conversation 단위로 둔다. DB 스키마, conversation Metadata, 다른 서비스는 바꾸지 않는다. | 대안 A: conversation Metadata. 전체 덮어쓰기 API 라 원자적 시도 차감이 불가능하고 시도마다 DB 쓰기가 생긴다. 대안 B: 새 DB 테이블. 일시 데이터(최대 30분)에 과하다. 대안 C: activeflow 변수. 메시지마다 새 activeflow 라 공유되지 않는다. Redis 는 이미 flow-manager 가 쓰고 Lua 선례가 있다. |
| D3 | 다음 메시지의 activeflow 가 상태를 받는 경로는 flow-manager `variableCreate` 에서 ReferenceTypeConversation 일 때 저장소를 읽어 변수를 주입하는 것이다. conversation-manager 는 바꾸지 않는다. 읽기 전용 상태 조회 액션은 만들지 않는다. | 요구는 "이후 메시지의 activeflow 가 변수로 받는 경로"다. 대안 1: conversation-manager 의 `setVariables` 변경은 RPC 왕복과 두 서비스 배포 순서가 생긴다. 대안 2: `sms_code_status` 같은 조회 액션은 핫패스 변경이 없지만 Flow 마다 첫 액션으로 호출해야 하고 요구의 변수 경로를 충족하지 못한다. 현재 안의 비용은 conversation 참조 activeflow 생성마다 Redis 읽기 1회(실패 시 무시)이며 LINE, SMS, WhatsApp 에도 `verify.state=none` 이 추가된다. 재확인은 확인 액션이 verified 일 때 `already_verified` 를 돌려주는 것으로 해결한다(2.4). 두 생성 경로 모두 flow-manager `Create` 를 거친다(1.1). |
| D4 | 시도 차감, 중복 발급 방지, 일회성 소진, 발송 제한은 Redis Lua 스크립트로 원자적으로 한다. 액션은 변수 스냅샷을 믿지 않고 저장소를 다시 읽는다. | 여러 인스턴스와 병렬 처리(1.1)에서 프로세스 잠금은 불가하다. 확인은 conversation 의 상태 해시 한 키만 다루는 스크립트다. 발급 예약은 상태 해시와 제한 카운터 키 여러 개를 다루는 한 스크립트이며, 모든 검사를 먼저 하고 전부 통과해야만 쓰는 전부-아니면-전무 구조다(Redis 단일 노드, 스크립트는 원자적. 이 서비스의 Redis 클라이언트는 단일 노드 `redis.NewClient`, `pkg/cachehandler/main.go:52`). |
| D5 | 발급은 예약(Lua) 뒤 SMS 발송, 발송 거절이면 취소(Lua)로 한다. | 발송 뒤에 제한을 세면 폭탄을 막지 못하고, 예약 없이 발송하면 동시 발급 2건이 둘 다 발송된다. |
| D6 | 신규 액션은 오류로 activeflow 를 중단하지 않는다. 모든 결과는 변수로 알린다. | 1.1: message_send 는 오류가 activeflow 를 중단한다. 인증 실패는 정상 분기여야 한다. |
| D7 | Exposure: 발급은 `sensitive`, 확인은 `core`. | meta.go 의 정의상 sensitive 는 "비용을 쓰거나 외부로 데이터를 보내는" 액션이며 발급은 SMS 를 보내 message_send 와 같다. 확인은 비용과 외부 효과가 없고 저장소 상태만 읽고 바꾼다(그 상태는 이 기능의 SMS 로만 만들어지며 임의 값으로 위조할 수 없다). 둘 다 Flow Builder 가 한 쌍으로 쓸 수 있어야 하므로 internal 로 두지 않는다. 확인이 인증 상태를 바꾸는 점은 core 의 "비용과 외부 효과 없음"과 충돌하지 않으나, 발급 없이 확인만 놓인 flow 는 항상 `none` 이 되어 무해하다. |
| D8 | 두 액션 모두 media type 은 `MediaTypeNonRealTimeCommunication` 이다. | call 참조 flow 에서 실행되지 않게 한다(`verifyActionType`). 비실시간 참조 중 conversation 만 허용하는 검사는 액션 안에서 한다(두 액션 모두 `not_supported`, 발급은 추가로 conversation 이 webchat 이고 고객 id 가 같은지, 2.3). |
| D9 | 상태 저장 코드의 위치: `pkg/cachehandler` 에 Redis 연산(Lua)을 두고 `pkg/dbhandler` 가 그 연산을 감싸 노출한다. `activeflowHandler` 는 기존대로 `db` 만 쓰므로 `NewActiveflowHandler` 시그니처와 호출처는 바뀌지 않는다. | `dbhandler.handler` 는 이미 `cache` 를 가진다(`dbhandler/main.go:50`). 새 의존을 `activeflowHandler` 에 추가하면 두 `main` 과 mock 이 바뀐다. |

### 2.2 동작

상태 `verify.state`:

| 상태 | 뜻 | 저장소 |
|---|---|---|
| none | 발급 기록 없음, 만료, 잠김, 키 소실 | 상태 해시 없음(제한 카운터는 별도 키로 남는다) |
| pending | 코드 발급, 확인 대기(5분) | 해시: 번호, 코드, 남은 시도, 발급 시각, 만료 시각 |
| verified | 코드 확인 성공 | 해시: 번호, 인증 시각, 만료 시각(30분) |

전이:

- none → pending: 발급 성공.
- pending → pending: 새 발급(E.164 번호 재입력). 이전 코드는 즉시 무효. 남은 시도는 3으로 초기화, 발송 제한은 새로 적용.
- pending → verified: 코드 일치(코드 소진).
- pending → none: 3번째 불일치(locked), 만료 확인 시(expired).
- verified → verified: 다른 번호든 같은 번호든 발급은 `already_verified` 로 거부하고 상태를 바꾸지 않는다. 번호 변경은 새 웹챗 세션(새 conversation)에서 다시 인증한다.
- verified → none: 30분 경과(키 만료).
- 세션 종료: 웹챗은 새 세션에 새 conversation 을 만들므로(`event_webchat.go` 의 `GetOrCreateBySelfAndPeer` Peer=세션) 새 세션은 항상 none 이다. 별도 정리 로직이 필요 없다.

### 2.3 발급 액션 (`sms_code_issue`)

옵션: `phone_number`(필수, 방문자 입력 치환), `source`(선택, tel 주소. 없으면 고객 기본 발신번호), `brand`(선택, 고정 문구에 들어갈 회사 표시명).

순서:

1. conversation 확인: 참조가 conversation 이 아니거나 웹챗이 아니거나 고객 id 가 다르면 `not_supported`.
2. 번호 형식: 입력 원문이 `+` 로 시작하고 숫자와 공백, 하이픈만 있는지 확인한 뒤(자유 텍스트 숫자 이어붙임 차단, 1.4-2) NormalizeTarget(TypeTel) 다음 ValidateTarget. 실패하면 `invalid_number`(저장소를 건드리지 않는다). country 옵션과 국내 형식 변환은 없다.
3. 예약(Lua, 한 번 호출로 원자적): 상태가 verified 면 `already_verified`, 재발급 최소 간격 미달이면 `rate_limited`, 번호당(고객 전체) 시간 창과 conversation 당 횟수는 `rate_limited`, 위젯 일일 상한은 `daily_cap` 으로 모든 검사를 먼저 하고, 전부 통과했을 때만 카운터를 올리고 새 코드와 pending 상태(발급 id 포함)를 쓴다. 제한 카운터는 상태 해시와 분리한 별도 키와 별도 TTL 을 쓴다. 그래서 잠김, 만료, 취소로 상태 해시가 사라져도 conversation 당 횟수, 재발급 간격, 번호당 제한은 초기화되지 않는다(키 목록과 TTL 은 3장).
4. SMS 발송: 고정 문구(코드, 만료 안내, 요청한 적이 없으면 무시하라는 안내, 선택한 brand)만 사용한다. 방문자 입력은 본문에 들어가지 않는다.

> 후속 변경(VOIP-1809): 고정 문구와 brand 규칙은 무효이다. 방문자 입력은 고객이 message 에 방문자 입력 변수를 넣은 경우에만 본문에 들어간다. 새 내용은 `VOIP-1809-sms-code-issue-message-template-design.md` 를 따른다.
5. 발송이 실패하면(어떤 오류든) 취소(Lua): 상태가 pending 이고 발급 id 가 같을 때만 pending 을 제거한다(그 사이 다른 발급이 상태를 바꿨거나 방문자가 먼저 확인에 성공해 verified 가 되었다면 건드리지 않는다. verified 해시에는 발급 id 를 두지 않는다). 발송 결과를 알 수 없는 오류(타임아웃, 일반 오류)에서도 발송됐을 수 있지만 pending 을 취소한다(발송됐다면 방문자가 재요청해야 하는 드문 불편을 안전을 위해 수용한다). 카운터 환원은 허용 목록의 오류에만 한다: SOURCE_REQUIRED, SOURCE_NOT_OWNED, SOURCE_INVALID, DEFAULT_SOURCE_INVALID(고객 설정 오류이며 메시지가 만들어지지 않고 목적지와 무관). 그 밖의 거절(수신 국가 제한, 잔액, 신원 확인, 일반 오류, 전송 오류)은 환원하지 않는다. 그래서 거절되는 목적지로 반복해도 제한을 소모한다. 환원은 발급 id 가 일치할 때 한 번만 하며 0 아래로 내려가지 않는다. 고정 창 키가 예약과 환원 사이에 만료되어 다른 발급이 새 창을 만든 경우 환원이 새 창의 카운터를 1 깎는 경계가 있다. 3장에서 예약 때 쓴 시각으로 같은 창 키를 다시 계산해 환원하는 방식으로 막는다(영향은 환원 1회당 최대 1이며 환원 대상이 고객 설정 오류뿐이라 악용 여지는 작다).
6. 변수: `verify.state`, `verify.expire_at`, `verify.issue_result`(sent 또는 failed), `verify.issue_reason`, `verify.sender_note`. 코드는 변수에 두지 않는다.

실패 사유 → 변수: `invalid_number`(DESTINATION_INVALID, DESTINATION_TYPE_INVALID 포함), `destination_not_allowed`(DESTINATION_NOT_WHITELISTED), `rate_limited`, `daily_cap`, `already_verified`, `not_supported`, `source_required`(SOURCE_REQUIRED), `source_not_owned`(SOURCE_NOT_OWNED), `source_invalid`(SOURCE_INVALID, DEFAULT_SOURCE_INVALID), `send_rejected`(그 밖의 typed 거절, 잔액, 신원 확인 등 구분 불가한 일반 오류 포함), `internal`(SOURCE_LOOKUP_FAILED, DESTINATION_LOOKUP_FAILED, 전송 오류, 저장소 오류). 수신 국가 제한은 VOIP-1806 이 SMS 전체에 적용했고(머지됨) 그 거절 코드는 origin/main 의 `bin-message-manager/pkg/messagehandler/destination.go` 의 `DESTINATION_NOT_WHITELISTED`(403, 목록 없음, 빈 목록, 국가 불일치, 국가 판정 불가), `DESTINATION_INVALID`(400, E.164 아님), `DESTINATION_TYPE_INVALID`(400), `DESTINATION_LOOKUP_FAILED`(500, fail closed)이다. 공급자 미설정은 접수 뒤 비동기로 실패하므로 구분하지 않는다(1.1).

`verify.sender_note`: 목적지 국가번호별 고정 안내 문구. 이 작업에서는 근거가 있는 `+82`(발신번호에 국제 식별번호가 붙어 보일 수 있음)만 정의하고, 나머지는 빈 문자열이다.

### 2.4 확인 액션 (`sms_code_verify`)

옵션: `code`(필수, 방문자 입력 치환). 저장소의 현재 상태에 대해 Lua 로 원자적으로 판정한다. 판정 순서: (1) 참조 검사(`not_supported`), (2) 저장소 상태(verified 면 `already_verified`, 상태 없음이면 `none`, pending 이 만료됐으면 `expired`), (3) pending 이고 만료 전일 때만 입력 형식(`invalid_format`)과 비교(`success`, `mismatch`, `locked`). 따라서 verified 인 conversation 은 입력이 비어 있거나 숫자가 아니어도 `already_verified` 와 번호를 돌려준다.

| `verify.result` | 조건 | 상태 변화 |
|---|---|---|
| success | pending, 만료 전, 코드 일치 | verified 로 전이, 코드 소진 |
| mismatch | pending, 만료 전, 6자리 숫자이나 불일치, 남은 시도 > 0 | 남은 시도 1 감소 |
| locked | 위 불일치로 남은 시도가 0 이 됨 | none 으로 전이(코드 삭제) |
| expired | pending 이나 만료 시각 경과 | none 으로 전이 |
| already_verified | verified 상태 | 변화 없음. `verify.phone_number` 에 저장소의 번호를 돌려준다(저장소를 다시 읽는 재확인 수단) |
| none | 상태 없음(발급 전, 만료로 사라짐, 잠김 이후) | 변화 없음 |
| not_supported | 참조가 conversation 이 아님 | 변화 없음 |
| error | 저장소 오류(결과를 알 수 없음) | 알 수 없음 |
| invalid_format | 입력이 6자리 숫자가 아님 | 변화 없음(시도 소진 안 함) |

`verify.remaining_attempts`(0~3), 성공 시 `verify.phone_number`(E.164 전체), `verify.state`, `verify.expire_at` 도 쓴다. 

### 2.5 제한(초기값, 코드 상수 한 곳)

실측 근거가 없는 초기값이며 모두 거부 방향으로 보수적이다. 필요해지는 트리거는 운영 지표가 쌓인 뒤 조정한다.

| 제한 | 값 | 근거 |
|---|---|---|
| 코드 만료 | 5분 | 일반적인 SMS 코드 수명, 요구 사항 |
| 확인 실패 허용 | 3회 | 요구 사항. 발급 1회당 추측 성공 확률 3/1,000,000, conversation 당 발급 5회면 15/1,000,000, 번호당 24시간 10회면 30/1,000,000 이 누적 상한이다. 고정 창 경계에서는 번호당 한도가 최대 2배(24시간 20회)까지 허용되므로(3.2) 누적 상한은 약 60/1,000,000 이다 |
| 같은 conversation 재발급 최소 간격 | 30초 | 동시 발급 2건과 연타 방지(중복 발급 방지의 구현). 발송 실패로 취소된 발급도 간격과 conversation 횟수를 소비하므로(환원 대상 오류 제외) 결과를 알 수 없는 오류 뒤에는 방문자가 30초를 기다려야 한다 |
| conversation 당 발급 | 5회 | 한 세션에서 번호 오타를 몇 번 고칠 수 있는 정도 |
| 번호당(고객 전체) | 10분에 3회, 24시간에 10회 | 익명 세션을 여러 개 만들어도 같은 번호에 대한 폭탄을 막는 핵심 제한 |
| 위젯당 일일 상한 | 300회(UTC 일 단위) | 정상 사용 규모의 상한 추정 없이 정한 안전 상한. 도달하면 정상 방문자도 막히므로 알림이 필요하다 |

코드는 `crypto/rand` 의 `rand.Int(rand.Reader, 1000000)` 로 균등하게 뽑아 앞자리를 0 으로 채워 6자리로 만든다(편향 없음, 선행 0 보존). 코드 비교는 Lua 의 문자열 비교이며 시도 횟수 제한이 있으므로 상수 시간 비교는 두지 않는다. 입력 길이 상한과 brand 문자 집합은 3장에서 정한다.

방문자 단위(IP, boot 토큰) 제한은 flow-manager 가 식별자를 받지 못해 만들지 않는다(1.1). conversation 단위 제한은 새 세션을 만들면 우회되므로 실질 방어는 번호당과 위젯 상한이다. 위젯 상한은 공격자가 소진하면 정상 방문자가 막히는 서비스 거부 표면이며, 위젯별로 한정되어 다른 위젯과 고객에는 영향이 없다.

### 2.6 위젯 일일 상한 도달 알림

상한에 처음 도달할 때(위젯별 하루 한 번, UTC 일 종료까지 TTL 인 `SET NX` 로 판정) 경고 로그와 Prometheus 카운터를 남긴다. 운영자는 이 카운터로 경보를 건다(경보 규칙은 모니터링 저장소의 일이며 이 작업 범위가 아니다). 새 이벤트 타입, 고객 웹훅, OpenAPI, RST 변경은 만들지 않는다. 내부 이벤트(`notifyhandler.PublishEvent`)를 택하지 않는 이유: 새 이벤트 타입과 `SubscriptionIdentifier` 를 구현한 페이로드 정의가 필요한데 소비자가 없다(webhook-manager 는 flow-manager 이벤트 중 activeflow 생성, 갱신, 삭제만 처리하고 나머지는 무시한다, `bin-webhook-manager/pkg/subscribehandler/main.go:165-179`). 고객에게 알리려면 별도 경로인 `PublishWebhook` 과 `WebhookMessage`, OpenAPI, RST 가 필요하다. 이는 요구(운영자 알림, 이벤트 또는 웹훅) 대비 한계이며 로그와 카운터만 둔다. 고객 웹훅 알림은 필요해질 때의 후속 항목으로 완료 보고에 적는다.

### 2.7 잔존과 마스킹 판단

| 경로 | 판단 |
|---|---|
| 발급 코드가 로그, 변수, 옵션, activeflow 에 남음 | 만들지 않는다. 코드는 Redis 와 SMS 본문에만 있다. 로그에는 코드를 쓰지 않는다. |
| 전화번호 | 로그에서는 마스킹(`+82******78` 형태: 앞 3자, 뒤 2자만). Redis 키에는 번호당 제한 키에서 `customer id` 와 번호를 합친 SHA-256 앞 16바이트(hex)만 쓴다(고객 간 키가 겹치지 않는다. 번호 공간이 작아 해시는 역산이 쉬우므로 키 목록 노출을 막는 정도의 효과이며 비밀 키 기반 HMAC 은 새 비밀 설정이 필요해 쓰지 않는다). 상태 해시에는 확인 성공 시 돌려줄 E.164 원문이 필요하므로 둔다(TTL 30분). |
| SMS 본문이 message-manager 의 메시지 레코드와 `message_created` 이벤트, 고객 웹훅에 남음 | 수용한다. 메시지 본문은 고객 자신의 과금 대상 발송 기록이고 마스킹은 message-manager 공용 코드 변경이 필요해 이 작업 범위가 아니다. |
| 방문자가 입력한 코드가 conversation 이력, 웹훅, 상담원 화면에 남음 | 수용한다. 일회성이며 5분 만료, 3회 제한이라 확인 뒤에는 쓸 수 없다. 마스킹은 conversation-manager 와 webchat-manager 변경이 필요해 범위 밖이다. 완료 보고에 제안으로 적는다. |
| 확인 액션의 `code` 옵션이 `executed_actions` 로 고객 API 와 웹훅에 노출 | 수용한다. 위와 같은 이유이며 노출 대상은 이미 같은 입력 메시지를 받는 고객이다. |
| 기존 공용 Debug 로그(치환된 옵션과 변수 전체) | 수용하지 않는다. 서비스 로그 수준은 `internal/config/main.go` 의 `initLog` 가 무조건 Debug 로 두므로 "운영 로그 수준이 Debug 가 아니면 남지 않는다" 는 전제는 틀렸다. 로그 수준과 공용 경로의 로그 호출은 바꾸지 않고, flow-manager 의 logrus hook(`pkg/logredact`)이 이 기능의 값을 출력 직전에 가린다(3.11). |
| 상담원 전환 후 | 상담원 소유 conversation 은 Flow 가 실행되지 않으므로 발급과 확인이 동작하지 않는다. 저장된 상태는 TTL 로 사라진다. 상담원 화면 표시는 하지 않는다. |

### 2.8 위협과 완화

| 위협 | 완화 |
|---|---|
| 무작위 대입 | 6자리, 3회 실패 무효, 5분 만료, 일회성, 같은 conversation 한정 |
| SMS 비용 남용, 문자 폭탄 | 2.5 의 제한, 예약-발송-취소 구조 |
| 사칭 문구 | 본문은 고정 문구와 코드, 검증된 brand 뿐. brand 는 길이와 문자 집합을 제한한다. |
| `verify.*` 변수 위조(`variable_set`, AI 도구) | 인증 판단은 액션이 낸 `verify.result` 와 활성 분기에서만 한다. 변수 주입은 activeflow 생성 시점의 읽기 전용 스냅샷이며 저장소가 진실이다. 문서와 예제 Flow 에 고위험 업무는 확인 액션 직후에 분기하도록 권고한다. 위조된 변수가 저장소 상태를 바꾸지는 못한다. |
| 타인 번호로 발급해 코드를 요구하는 사회공학 | 고정 문구의 "요청한 적이 없다면 무시" 안내. 인증된 번호로 허용할 업무 범위는 Flow 작성자가 정하며 고위험 업무에 이 인증만 쓰지 말도록 문서에 권고한다. |
| 특정 번호에 대한 서비스 거부(공격자가 타인 번호의 번호당 제한을 소진) | 수용한다. 영향은 해당 고객의 해당 번호에 대해 10분(또는 24시간) 동안 새 발급이 막히는 것이며 다른 번호, 다른 고객에는 없다. 번호당 제한은 문자 폭탄 방지의 핵심이라 완화하지 않는다. |
| Redis 소실 | none 으로 안전하게 떨어진다(재발급). |

> 후속 변경(VOIP-1809): 위협 표의 "사칭 문구" 행(고정 문구와 검증된 brand)은 무효이다. 고정 문구 통제는 해제되었고 남은 완화책은 새 설계 문서의 위협 표에 있다. 새 내용은 `VOIP-1809-sms-code-issue-message-template-design.md` 를 따른다.

### 2.9 변수 주입 (D3)

주입과 `verify.*` 제거는 `variableCreate` 가 변수 맵을 확정하는 모든 지점에 적용한다. 병합 후 크기 상한 초과 시 상속만으로 맵을 다시 만드는 폴백 경로(`variable.go:56-79` 근방)도 포함한다.

ReferenceTypeConversation 인 activeflow 를 만들 때 `verify.state`, `verify.expire_at`, `verify.phone_number`(verified 일 때만)를 변수에 넣는다. 저장소 읽기 실패 시 생성을 실패시키지 않고 변수를 넣지 않는다(빈 값으로 치환되며 "none 이 아님"으로 해석되지 않는다. verified 와 비교하는 분기는 닫힌 쪽으로 떨어진다). 웹챗이 아닌 conversation 참조에도 같은 주입이 일어나며 `none` 이다. 주입은 상속과 외부 주입 변수를 병합한 뒤에 적용해, 같은 키의 외부 주입 값을 덮어쓴다(activeflow 생성 요청으로 `verify.*` 를 위조할 수 없다). 읽기에 실패해 변수를 넣지 못한 경우에도 외부 주입, 상속된 `verify.*` 키(`variableSetFromReferenceActiveflow` 의 상속 포함)는 제거한다. 이 처리는 ReferenceTypeConversation 에만 적용한다. 다른 참조의 activeflow 에서 외부 주입과 상속으로 들어온 `verify.*` 는 고객 본인이 넣은 값이며 인증 근거로 쓰이지 않는다는 점을 문서에 적는다.

### 2.10 하지 않는 것

country 옵션과 국내 형식 변환, 방문자 IP 제한, 고객 웹훅 알림, conversation-manager 와 message-manager 와 webchat-manager 변경, DB 마이그레이션, 전역 on/off 플래그, 공급자 미설정 감지, flow-manager 자체의 수신 국가 검사(message-manager 의 거절 코드 매핑만 한다).

### 2.11 verify 항목(설계 단계 산출)

3장에서 테스트 목록으로 구체화한다: 2.2 의 모든 전이, 2.3 의 사유별 분기, 2.4 의 모든 결과, 2.5 의 각 제한 경계, 동시 발급 2건과 동시 확인, 취소 동작, SMS 본문 고정, 로그 마스킹, 변수 주입의 읽기 실패 경로.

## 3. 설계

2장의 결정(D1~D9)을 구현 수준으로 구체화한다. 3장에서 넘겨받은 항목: 카운터 키와 TTL, 입력 길이, brand 문자 집합, 환원 대상 키 식별, 위젯 id 출처, 주입 값 크기.

### 3.1 변경 파일

bin-flow-manager:

- `models/verification/verification.go`(신규): 상태, 결과, 사유 문자열 상수, 제한 상수, 변수 이름 상수, `Reserve`/`Verify` 인자와 결과 구조체.
- `models/action/action.go`: `TypeSMSCodeIssue = "sms_code_issue"`, `TypeSMSCodeVerify = "sms_code_verify"`, `TypeListAll`, `MapRequiredMediasByType`(둘 다 `MediaTypeNonRealTimeCommunication`).
- `models/action/option.go`: `OptionSMSCodeIssue{PhoneNumber string `json:"phone_number,omitempty"`; Source *commonaddress.Address `json:"source,omitempty" ref:"address"`; Brand string `json:"brand,omitempty"`}`(`Source` 의 `ref:"address"` 태그가 없으면 `ref_test.go:26-58` 의 `Test_EveryUUIDFieldIsTagged` 가 실패한다. 기준 필드는 `option.go:367`), `OptionSMSCodeVerify{Code string}`.
- `models/action/option_registry.go`, `models/action/meta.go`(`sms_code_issue`: sensitive/continue, `sms_code_verify`: core/continue), `meta_golden_test.go`(골든 항목 2행 추가).
- `pkg/cachehandler/verification.go`(신규): Lua 스크립트와 4개 연산. `main.go` 인터페이스 확장, mock 재생성.
- `pkg/dbhandler/verification.go`(신규): 같은 시그니처로 cache 를 감싸는 4개 메서드. 인터페이스 확장, mock 재생성.
- `pkg/activeflowhandler/actionhandle_sms_code.go`(신규): 두 액션 핸들러와 보조 함수. `execute.go` switch 에 두 case 추가. `main.go` 의 `actionDispatchTarget` 에 `message-manager`(발급), `flow-manager`(확인)를 추가한다. `variable.go`: 주입.
- 테스트: 위 각 파일의 `_test.go`.
- `docs/domain.md`, `docs/operations.md`(키, 제한, 지표), 이 문서.

다른 서비스: bin-ai-manager `pkg/actioncatalog/main.go`(카탈로그 2항목), bin-openapi-manager `openapi/openapi.yaml`(액션 타입 enum 2개, 옵션 스키마 2개, 옵션 `oneOf` 연결)과 `gens/models/gen.go`, bin-api-manager `gens/openapi_server/gen.go`, `gens/openapi_redoc/openapi.json`, docsdev RST 와 `docsdev/build`. `go.mod`/`go.sum` 변경은 새 의존이 없으므로 없다(miniredis 는 이미 flow-manager go.mod 에 있다).

### 3.2 Redis 키와 TTL

모든 키는 flow-manager 가 쓰는 같은 Redis 의 `verify:` 접두사다(기존 `flow:`, `activeflow:`, `variable:` 과 충돌하지 않는다).

| 키 | 타입 | TTL | 용도 |
|---|---|---|---|
| `verify:state:<conversation_id>` | hash | pending: 코드 만료 + 60초, verified: 30분 | 필드 `state`, `phone`, `code`(pending 만), `attempts`(pending 만), `issue_id`(pending 만), `issued_ms`, `expire_ms` |
| `verify:cooldown:<conversation_id>` | string | 30초(PX) | 재발급 최소 간격 |
| `verify:conv:<conversation_id>` | counter | 24시간 | conversation 당 발급 횟수 |
| `verify:num10m:<customer_id>:<sha256(customer_id\|번호) 앞 16바이트 hex>:<bucket>` | counter | 20분 | 번호당 10분 창, bucket = unix 초 / 600 |
| `verify:num24h:<customer_id>:<해시>:<bucket>` | counter | 48시간 | 번호당 24시간 창, bucket = unix 초 / 86400 |
| `verify:widget:<widget_id>:<bucket>` | counter | 48시간 | 위젯 일일, bucket = unix 초 / 86400(UTC) |
| `verify:widgetcap:<widget_id>:<bucket>` | string | 48시간 | 일일 상한 알림을 하루 한 번만 내는 NX 표식 |

고정 창(bucket)이라 창 경계에서 최대 2배 발송이 가능하다. 이를 받아들이는 이유: 슬라이딩 창은 키 구조가 커지고, 번호당 상한(10분 3회, 24시간 10회)이 이미 보수적이며 경계 2배는 20분 6회와 48시간 20회까지로 한정된다. 창 키를 환원 때 같은 이름으로 다시 계산해 만료와 다른 창의 혼동이 없다. 위젯 id 와 고객 id 는 UUID 이다.

`pending` 의 키 TTL 이 코드 만료보다 60초 길어 만료 직후 확인 시도가 `expired` 로 구분된다. 60초 뒤에는 키가 사라져 `none` 이다.

위젯 id 는 conversation 의 `Self.Target`(UUID, `event_webchat.go:88` 에서 Self 가 `TypeWebchat` 이고 Target 이 위젯 id)이다.

### 3.3 Lua 스크립트 (cachehandler)

시각은 호출자가 `now_ms` 로 넘긴다(여러 인스턴스 간 시계 차이는 30초 이상의 간격 판단에 무시 가능하며, 테스트가 시각을 주입할 수 있다). 스크립트는 문자열 배열을 돌려준다.

`reserve` (KEYS: state, cooldown, conv, num10m, num24h, widget, widgetcap). ARGV 는 Go 쪽에서 같은 순서의 상수로 조립한다: 1 issue_id, 2 phone, 3 code, 4 cooldown_ms, 5 conversation_max, 6 number10m_max, 7 number24h_max, 8 widget_max, 9 widgetcap_ttl_s, 10 conv_ttl_s, 11 num10m_ttl_s, 12 num24h_ttl_s, 13 widget_ttl_s, 14 attempts, 15 issued_ms, 16 expire_ms(Go 에서 계산), 17 state_pexpire_ms.

```lua
local st = redis.call('HGET', KEYS[1], 'state')
if st == 'verified' then return {'already_verified'} end
if redis.call('EXISTS', KEYS[2]) == 1 then return {'rate_limited', 'cooldown'} end
if tonumber(redis.call('GET', KEYS[3]) or '0') >= tonumber(ARGV[5]) then return {'rate_limited', 'conversation'} end
if tonumber(redis.call('GET', KEYS[4]) or '0') >= tonumber(ARGV[6]) then return {'rate_limited', 'number_10m'} end
if tonumber(redis.call('GET', KEYS[5]) or '0') >= tonumber(ARGV[7]) then return {'rate_limited', 'number_24h'} end
if tonumber(redis.call('GET', KEYS[6]) or '0') >= tonumber(ARGV[8]) then
  local first = redis.call('SET', KEYS[7], '1', 'NX', 'EX', ARGV[9])
  if first then return {'daily_cap', 'first'} end
  return {'daily_cap', 'again'}
end
-- 모든 검사를 통과한 때만 쓴다
local function incr(key, ttl)
  local v = redis.call('INCR', key)
  if v == 1 then redis.call('EXPIRE', key, ttl) end
end
incr(KEYS[3], ARGV[10]); incr(KEYS[4], ARGV[11]); incr(KEYS[5], ARGV[12]); incr(KEYS[6], ARGV[13])
redis.call('SET', KEYS[2], '1', 'PX', ARGV[4])
redis.call('DEL', KEYS[1])
redis.call('HSET', KEYS[1], 'state', 'pending', 'phone', ARGV[2], 'code', ARGV[3], 'attempts', ARGV[14], 'issue_id', ARGV[1], 'issued_ms', ARGV[15], 'expire_ms', ARGV[16])
redis.call('PEXPIRE', KEYS[1], ARGV[17])
return {'ok'}
```

`cancel` (KEYS: state, cooldown, conv, num10m, num24h, widget; ARGV: issue_id, refund 0/1):

```lua
if redis.call('HGET', KEYS[1], 'state') ~= 'pending' or redis.call('HGET', KEYS[1], 'issue_id') ~= ARGV[1] then return 0 end
redis.call('DEL', KEYS[1])
if ARGV[2] == '1' then
  redis.call('DEL', KEYS[2])
  for i = 3, 6 do
    local v = tonumber(redis.call('GET', KEYS[i]) or '0')
    if v > 0 then redis.call('DECR', KEYS[i]) end
  end
end
return 1
```

`verify` (KEYS: state; ARGV: 1 now_ms, 2 code, 3 format_ok '1'/'0', 4 verified_ttl_ms, 5 verified_expire_ms(Go 에서 now + verified_ttl 로 계산)):

```lua
local st = redis.call('HGET', KEYS[1], 'state')
if not st then return {'none', '0'} end
if st == 'verified' then return {'already_verified', redis.call('HGET', KEYS[1], 'phone'), redis.call('HGET', KEYS[1], 'expire_ms'), '0'} end
if tonumber(ARGV[1]) >= tonumber(redis.call('HGET', KEYS[1], 'expire_ms')) then redis.call('DEL', KEYS[1]); return {'expired', '0'} end
local left = redis.call('HGET', KEYS[1], 'attempts')
if ARGV[3] ~= '1' then return {'invalid_format', left} end
if redis.call('HGET', KEYS[1], 'code') == ARGV[2] then
  local phone = redis.call('HGET', KEYS[1], 'phone')
  local exp = ARGV[5]
  redis.call('DEL', KEYS[1])
  redis.call('HSET', KEYS[1], 'state', 'verified', 'phone', phone, 'issued_ms', ARGV[1], 'expire_ms', exp)
  redis.call('PEXPIRE', KEYS[1], ARGV[4])
  return {'success', phone, exp, left}
end
left = redis.call('HINCRBY', KEYS[1], 'attempts', -1)
if left <= 0 then redis.call('DEL', KEYS[1]); return {'locked', '0'} end
return {'mismatch', tostring(left)}
```

`state get`: Go 쪽 `HMGET state phone expire_ms`, pending 이고 `expire_ms` 가 지났으면 `none`. 이 읽기는 원자적이지 않아도 된다(주입은 스냅샷이며 액션이 저장소를 다시 읽는다).

원자성 근거: 위 세 스크립트는 단일 Redis 노드에서 스크립트 단위로 직렬 실행된다. 동시 발급 2건은 한쪽만 `ok`, 다른 쪽은 쿨다운으로 `rate_limited`. 동시 확인 N건은 `attempts` 를 한 번에 하나씩 차감하며 3번째 불일치 이후는 `none`. 정답 코드 동시 N건은 한 건만 `success`, 나머지는 `already_verified`(일회성 소진).

### 3.4 Go 인터페이스

```go
// models/verification
type ReserveParams struct { ConversationID, CustomerID, WidgetID uuid.UUID; Phone, Code, IssueID string; Now time.Time }
type Reserved struct { Result ReserveResult; Detail string } // Result: ok|already_verified|rate_limited|daily_cap
type Verified struct { Result VerifyResult; PhoneNumber string; ExpireAt time.Time; RemainingAttempts int }
type Status struct { State State; PhoneNumber string; ExpireAt time.Time }

// cachehandler, dbhandler 공통
VerificationReserve(ctx, p *ReserveParams) (*Reserved, error)
VerificationCancel(ctx, p *ReserveParams, refund bool) (bool, error)
VerificationVerify(ctx, conversationID uuid.UUID, code string, formatOK bool, now time.Time) (*Verified, error)
VerificationStatusGet(ctx, conversationID uuid.UUID, now time.Time) (*Status, error)
```

`VerificationCancel` 은 예약 때 쓴 `ReserveParams`(같은 `Now` 포함)를 그대로 받아 카운터 키를 같은 이름으로 다시 계산한다. `time.Now()` 로 다시 계산하지 않는다(버킷 경계에서 다른 키를 건드리지 않기 위함). 스크립트 반환 배열의 길이는 결과별로 다르므로(`none`, `expired`, `locked`, `mismatch`, `invalid_format` 은 2개, `already_verified` 와 `success` 는 4개) Go 파서는 첫 원소로 분기한다. Redis 오류는 error 로 돌려주고 액션 핸들러가 `internal` 로 바꾼다. 스크립트는 `redis.NewScript` 로 만들어 `Run`(EVALSHA 후 필요하면 EVAL)으로 호출한다.

### 3.5 발급 액션 핸들러 순서

`actionHandleSMSCodeIssue` 는 어떤 경우에도 `nil` 오류를 반환한다(activeflow 중단 없음). 단계:

1. 옵션 파싱 실패, 필수값 누락: `invalid_number`(phone 누락/형식) 또는 `internal`.
2. `af.ReferenceType != conversation`: `not_supported`(`ReferenceTypeWebchat` 참조 포함).
3. `ConversationV1ConversationGet(af.ReferenceID)`: 실패 `internal`. `cv.CustomerID != af.CustomerID` 또는 `cv.Type != TypeWebchat`: `not_supported`. 위젯 id = `cv.Self.Target`(UUID 파싱 실패 `internal`).
4. 번호 형식: 입력을 trim 해 `^\+[0-9][0-9 -]{5,30}$` 에 맞는지 확인, NormalizeTarget(TypeTel) 후 ValidateTarget. 실패 `invalid_number`.
5. 코드 생성(`crypto/rand`, 3.7), issue id(`uuid.Must(NewV4)`).
6. `VerificationReserve`. `already_verified`, `rate_limited`, `daily_cap` 은 변수를 쓰고 종료(`daily_cap` 의 `first` 이면 경고 로그와 카운터). 오류는 `internal`.
7. SMS 본문 조립(3.6)과 `MessageV1MessageSend(ctx, uuid.Nil, af.CustomerID, source, []Address{{TypeTel, e164}}, body)`. 실패하면 `VerificationCancel(refund=환원 허용 오류)`, 사유 매핑(3.8). cancel 호출 자체가 실패해도 사유를 낸다(로그).
8. 변수 쓰기. 성공: `verify.state=pending`, `verify.expire_at`(RFC3339), `verify.issue_result=sent`, `verify.issue_reason=""`, `verify.sender_note`. 저장소를 호출하기 전에 끝난 실패(`not_supported`, `invalid_number`, 옵션 오류)는 `verify.issue_result=failed`, `verify.issue_reason`, `verify.sender_note=""` 만 쓰고 `verify.state` 와 `verify.expire_at` 은 쓰지 않는다(주입된 값 유지). 저장소를 호출한 뒤의 실패는 같은 변수에 더해 `verify.state` 와 `verify.expire_at` 을 저장소 기준(`VerificationStatusGet`)으로 쓴다(그 읽기가 실패하면 쓰지 않는다).
9. 계약: 핸들러는 `error` 를 돌려주지 않고 `SetVariable` 실패는 로그만 남긴다(SMS 가 이미 나갔을 수 있다). `execute.go` 의 두 case 는 핸들러 결과를 무시하고 `&action.ActionNext, nil` 을 돌려준다(`webhook_send` case, `execute.go:341-345` 와 같은 패턴). 일반 case 의 `return nil, errHandle` 패턴은 쓰지 않는다(D6).

모든 변수 쓰기는 `h.variableHandler.SetVariable`. 코드는 변수와 로그에 쓰지 않는다.

### 3.6 SMS 본문

`[<brand>] Your verification code is <code>. It expires in 5 minutes. If you did not request it, ignore this message.`(brand 가 없으면 `[...] ` 접두 없이 시작). brand 는 `^[A-Za-z0-9 .,&'-]{1,30}$` 일 때만 쓰고 맞지 않으면 무시한다. 본문은 ASCII 이며 GSM-7 한 세그먼트(길이 160 이하)라 MMS 로 승격되지 않는다. 입력은 `code`(서버 생성)와 `brand` 뿐이며 방문자 입력인 phone, code 옵션은 본문에 들어가지 않는다. 테스트가 본문 전체를 정확히 고정한다.

> 후속 변경(VOIP-1809): 고정 문구, brand, ASCII 한 세그먼트 보장은 무효이다(본문은 고객의 message 이며 `${verify.code}` 가 코드로 치환된다). 새 내용은 `VOIP-1809-sms-code-issue-message-template-design.md` 를 따른다.

`verify.sender_note`: 정규화된 번호가 `+82` 로 시작하면 상수 문구 `The sender number may appear with an international prefix such as 006.`, 그 밖에는 빈 문자열이다(`models/verification` 상수, 영어).

### 3.7 코드 생성

```go
var randReader io.Reader = rand.Reader // crypto/rand, 테스트에서 교체
n, err := rand.Int(randReader, big.NewInt(1000000)) // 균등
code := fmt.Sprintf("%06d", n)
```

오류 시 `internal`(발송하지 않는다).

### 3.8 오류 매핑

`errors.As(err, &ve *cerrors.VoipbinError)` 로 `ve.Reason` 과 상태를 본다. message-manager 의 listenhandler 는 typed 가 아닌 오류를 400 으로 돌려주고(`bin-message-manager/pkg/listenhandler/main.go:217-225`) 클라이언트는 이를 `requesthandler.ErrBadRequest` 센티널로 받는다(`bin-common-handler/pkg/requesthandler/common.go:65-66`, `:113`). 신원 확인 미완료(`send.go:46-49`)와 잔액 부족(`send.go:99-106`)이 여기에 해당한다. 타임아웃과 전송 오류는 이 센티널이 아니다.

| 조건 | 사유 | 환원 |
|---|---|---|
| SOURCE_REQUIRED | `source_required` | 예 |
| SOURCE_NOT_OWNED | `source_not_owned` | 예 |
| SOURCE_INVALID, DEFAULT_SOURCE_INVALID | `source_invalid` | 예 |
| SOURCE_LOOKUP_FAILED, DESTINATION_LOOKUP_FAILED | `internal` | 아니오 |
| DESTINATION_NOT_WHITELISTED | `destination_not_allowed` | 아니오(수신 국가에 따라 달라지므로 환원하면 방문자가 허용 국가를 탐색할 수 있다) |
| DESTINATION_INVALID, DESTINATION_TYPE_INVALID | `invalid_number` | 아니오(핸들러가 이미 E.164 로 정규화하므로 정상 경로에서는 나오지 않는다) |
| 그 밖의 typed 중 Internal, Unavailable 이 아닌 것 | `send_rejected` | 아니오 |
| typed Internal, Unavailable | `internal` | 아니오 |
| typed 가 아니고 `errors.Is(err, requesthandler.ErrBadRequest)` | `send_rejected`(신원 확인 미완료, 잔액 부족 등) | 아니오 |
| 그 밖의 비 typed(타임아웃, 전송 오류 등) | `internal` | 아니오 |

모든 실패에서 pending 은 취소하고, 환원은 표의 "예" 에만 한다. 2.3 의 사유 정의와 같다.

### 3.9 확인 액션 핸들러

1. 옵션 파싱. `af.ReferenceType != conversation` 이면 `not_supported`(저장소 호출 없음).
2. `ConversationV1ConversationGet` 은 호출하지 않는다(키는 `af.ReferenceID`, 이 상태는 발급 액션이 만든 것뿐이며 `cv.CustomerID` 일치는 발급이 이미 보장했다. 고객 간 위조는 키가 conversation UUID 라 불가능하다).
3. `format_ok = (^[0-9]{6}$ 에 맞는지, trim 후)`. `VerificationVerify`. 저장소 오류는 `verify.result=error`(결과를 알 수 없음)로 쓴다. 결과 어휘: success, mismatch, locked, expired, already_verified, none, invalid_format, not_supported, error.
4. 변수: `verify.result`, `verify.remaining_attempts`, `verify.state`(success/already_verified 는 `verified`, mismatch/invalid_format 은 `pending`, 나머지는 `none`), `verify.expire_at`, 그리고 success/already_verified 에서 `verify.phone_number`(그 밖의 결과에서는 이전 값이 남지 않도록 빈 값으로 쓴다).

로그: 결과 문자열과 conversation id, 마스킹한 번호만 쓴다. 입력 코드와 저장된 코드는 쓰지 않는다. `maskPhone`: `+`, 앞 두 자리, `*`, 뒤 두 자리(7자리 미만이면 전부 `*`).

로그 잔존은 3.11 의 hook 으로 막는다. 확인 액션의 `code` 옵션이 `executed_actions`(고객 API 와 웹훅)로 노출되는 것은 2.7 대로 수용하며 PR 설명과 RST 에 적는다.

### 3.10 변수 주입

`variableCreate` 에서 맵이 확정되는 두 지점(병합 직후, 상한 초과 폴백 직후)이 같은 헬퍼 `h.applyVerificationVariables(ctx, af, variables)` 를 부른다.

- `af.ReferenceType != conversation` 이면 아무것도 하지 않는다.
- 그 밖에는 먼저 맵에서 `verify.` 로 시작하는 모든 키를 지운다(외부 주입, 상속). 그다음 `VerificationStatusGet(af.ReferenceID, now)` 를 호출한다(실패하면 로그만 남기고 키를 넣지 않는다).
  - 상태 없음: `verify.state=none`.
  - pending: `verify.state=pending`, `verify.expire_at`.
  - verified: `verify.state=verified`, `verify.expire_at`, `verify.phone_number`.
- 값은 짧은 고정 크기(상태, RFC3339, 번호)라 상한 초과를 만들지 않는다(최대 약 100바이트).
- 키 이름은 `verify.state`, `verify.expire_at`, `verify.phone_number`, `verify.result`, `verify.remaining_attempts`, `verify.issue_result`, `verify.issue_reason`, `verify.sender_note`.

### 3.11 지표와 로그

- Counter `flow_manager_verification_issue_total{result}`(result: sent 또는 사유 문자열), `flow_manager_verification_verify_total{result}`, `flow_manager_verification_widget_cap_total`(위젯 id 라벨 없음, 고카디널리티 방지; 위젯 id 는 경고 로그에만).
- 새 핸들러가 직접 쓰는 로그에는 코드와 전체 번호가 없다. 전화번호는 `maskPhone`, 키 해시는 로그에 쓰지 않는다.
- 공용 Debug 로그(`pkg/activeflowhandler/db.go:121`, `:322-327`, `actionhandle*.go` 의 `log.WithField("action", ...)`, `pkg/variablehandler/variable.go:74`, `execute.go:63`, `:118` 등)는 치환된 액션 옵션과 변수 전체를 남기고, 서비스는 로그 수준을 무조건 Debug 로 둔다(`internal/config/main.go` `initLog`). 이 값(전체 번호, 발급 코드, 방문자 입력 코드)이 어떤 로그 경로로도 남지 않도록 `pkg/logredact` 의 logrus hook 을 `initLog` 에서 등록한다. 로그 수준, 전역 플래그, 공용 로그 호출 코드, 공용 메시지 소비자는 바꾸지 않는다.
  - 가림 규칙: (a) 변수 맵의 `verify.phone_number` 값. (b) `sms_code_issue` 의 `phone_number` 와 `sms_code_verify` 의 `code` 옵션 값(`${...}` 템플릿은 비밀이 아니므로 그대로 둔다). (c) 변수 `voipbin.conversation_message.text` 의 값이 전화번호 모양(숫자 7자리 이상, `+`, 공백, `-`, `(`, `)`, `.` 만 사용, 국내 형식 포함)이거나 6자리 숫자일 때만(방문자가 이 액션에 넣는 모양). 옵션의 `phone_number` 와 `code` 는 문자열이든 숫자든 가린다. 그 밖의 문구와 다른 모든 변수의 로그는 그대로다. (d) 핸들러가 처리 중인 값(옵션의 번호, 정규화한 번호, 발급 코드, 방문자 코드, 확인된 번호, 확인된 상태로 새 activeflow 에 들어가는 번호)을 `logredact.Register` 로 등록하면 이후 2시간 동안 어떤 로그 항목의 메시지, 필드, 오류 문구에서도 단어 경계를 지켜 `[REDACTED]` 로 바꾼다(`verify.phone_number` 를 치환해 넣은 다른 액션의 옵션 포함). 6자 미만 값은 등록하지 않는다.
  - hook 은 logrus 가 로그 호출마다 만든 항목 사본만 고치므로 호출자의 변수 맵과 액션 객체는 바뀌지 않는다. 필드 값은 JSON 으로 바꿔 검사하며, 가릴 것이 없으면 원래 값을 그대로 둔다.
  - 등록 대상: 방문자 원문은 정규화에 성공한 전화번호 모양일 때만 등록한다(임의 텍스트를 등록하면 그 단어가 모든 로그에서 가려진다). 스냅샷은 등록 직후 첫 로그에서 한 번 다시 만들어지며 그 비용은 등록 값 수에 비례하고(최대 4096개) 레지스트리 락 아래에서 일어난다.
  - 비용: 등록 값은 앞 6바이트로 색인해 한 번만 훑으므로 등록 값 수에 비례하지 않는다. 가릴 것이 없는 일반 액션 항목은 약 3 마이크로초, 할당 14회이며 등록 값이 4096개여도 같은 수준이다(`Benchmark_Fire_plainAction`, `Benchmark_Fire_plainAction_fullRegistry`). 등록 값은 최대 4096개, 길이는 6자 이상 64자 이하만 등록하고 가득 차면 만료가 이른 값부터 4분의 1을 버린다. 확인 액션의 코드는 6자리 숫자일 때만 등록한다.
  - 경계 규칙: 숫자만으로 된 값(코드)은 글자, 숫자, 소수점 숫자에 붙어 있으면 다른 값(id, 숫자)의 일부로 보고 가리지 않는다. `+` 나 구분자가 있는 값(전화번호)은 숫자가 붙어 있을 때만 제외하고 글자가 붙어 있어도(`tel:+...x`, 조사) 가린다.
  - 과가림(수용): 규칙 (c) 때문에 어떤 conversation 이든 방문자 메시지가 전화번호 모양(숫자 7자리 이상)이거나 정확히 6자리 숫자이면 그 변수 값이 로그에서 `[REDACTED]` 가 된다(예: 방문자가 숫자만 쓴 주문번호를 보낸 경우). 액션이 소비하는 모양만 가리려는 최소 범위이며, 다른 문구와 다른 변수에는 영향이 없다.
  - 한계(수용): 방문자 입력이 이 기능의 변수가 아닌 다른 변수에 담겨 로그에 나가는 경우, 전화번호나 코드가 문장 안에 섞인 방문자 문구가 `voipbin.conversation_message.text` 로 로그에 나가는 경우(이 액션들은 문장 안의 번호를 받지 않으므로 소비되지 않고 등록도 되지 않는다), 필드가 JSON 으로 표현되지 않는 타입(변환 오류), 같은 입력을 받는 다른 서비스(conversation-manager, message-manager 등)의 로그는 이 작업 범위가 아니다. 등록 값 레지스트리는 프로세스 메모리이며 레플리카 사이에 공유되지 않는다(같은 activeflow 는 한 레플리카에서 실행된다).

### 3.12 제한 상수

`models/verification` 의 상수 한 곳: `CodeTTL=5m`, `StateGrace=60s`, `MaxAttempts=3`, `VerifiedTTL=30m`, `Cooldown=30s`, `ConversationMax=5`(TTL 24h), `Number10mMax=3`, `Number24hMax=10`, `WidgetDailyMax=300`. 설정 플래그나 환경 변수를 두지 않는다.

### 3.13 예제 Flow 와 문서

- 예제는 RST 에 JSON 으로 싣고 같은 JSON 을 `bin-flow-manager/docs/examples/sms-code-verification-flow.json` 로 둔다. 구조: (1) `condition_variable`(`verify.state` == `verified`) → 업무 단계, (2) `verify.state` == `pending` → 확인 액션, 결과 변수별 응답(success, mismatch/locked/expired/invalid_format), (3) 그 밖(none) → 번호 입력 안내 후 발급 액션, 사유별 응답(`invalid_number`, `destination_not_allowed`, `rate_limited`, `daily_cap`, `source_*`, `already_verified`, 그 밖). 응답은 `conversation_send`. pending 일 때는 먼저 확인 액션을 부르고 결과가 `invalid_format`(시도를 소진하지 않음)이면 발급 액션으로 보낸다(`condition_variable` 에는 접두 검사가 없다, `common.go:17-22`). 방문자 입력은 `voipbin.conversation_message.text` 변수를 쓴다. 발송 성공 응답에는 `verify.sender_note` 를 넣고 "코드가 오지 않으면 다시 요청" 안내를 넣는다. 고위험 업무는 이 인증만으로 허용하지 말라는 주의를 쓴다.
- RST: `flow_struct_action.rst` 의 액션 타입 목록과 두 액션 절(옵션, 변수, 사유, 한계), `flow_overview.rst` 의 표, 튜토리얼 절 하나. 문서는 SMS 가 접수 성공이며 단말 전달과 공급자 미설정은 판정하지 않는다는 점, 방문자 단위 제한이 없다는 점, `verify.*` 변수를 신뢰 근거로 쓰지 말고 확인 액션의 결과를 쓰라는 점, 코드가 conversation 이력과 웹훅에 남는다는 점을 적는다.
- OpenAPI: 액션 타입 enum 에 두 값, 옵션 스키마 `FlowManagerActionOptionSmsCodeIssue`(`phone_number` 필수 문자열, `source` 선택 `CommonAddress`, `brand` 선택 문자열 maxLength 30), `FlowManagerActionOptionSmsCodeVerify`(`code` 필수), 현재 옵션 `oneOf` 목록에 연결. 각 필드는 현실적인 예시를 쓴다.

### 3.14 테스트 목록

단위(miniredis, 시각과 난수 주입):

1. 발급: ok → 상태 pending, 키 TTL, 카운터 증가. 모든 사유(`already_verified`, 쿨다운, conversation 5회, 번호 10m 3회, 번호 24h 10회, 위젯 300회와 알림 first/again).
2. 재발급: 이전 코드로 확인하면 mismatch(이전 코드 무효), 새 코드는 성공, 시도 3 으로 초기화.
3. 확인: success, mismatch 감소, locked(3번째), locked 이후 none, expired(만료 직후 60초 이내), 60초 뒤 none, invalid_format 이 시도를 소진하지 않음, already_verified 가 번호를 돌려줌, 일회성(success 후 같은 코드는 already_verified).
4. 취소: 같은 id 에서만 동작, 다른 id(대체됨)와 verified 에서는 no-op, 환원 시 카운터와 쿨다운 복구, 0 아래로 내려가지 않음, 멱등.
5. 동시성: 같은 conversation 에서 동시 발급 2건과 N건(정확히 한 건 ok), 동시 오답 10건(정확히 mismatch 2, locked 1, none 7 이하 순서 무관 합계), 동시 정답 5건(정확히 한 건 success), 발급과 확인 동시, 번호 제한 동시 경계(3회 상한을 넘지 않음).
6. 핸들러(gomock, `MessageV1MessageSend` mock, 실제 SMS 없음): 성공 경로의 변수, invalid_number 이 저장소와 발송을 건드리지 않음, 자유 텍스트 숫자 이어붙임 거절, 각 오류 매핑과 환원 여부(SOURCE_REQUIRED 등), 비웹챗, 고객 불일치, ReferenceType 불일치, 본문 정확히 고정과 방문자 입력 미포함, brand 검증, 코드 생성 오류, 모든 경로에서 핸들러가 오류를 반환하지 않음.
7. 변수 주입: none/pending/verified, 읽기 오류, 외부 주입과 상속된 `verify.*` 제거, 폴백 경로, 비 conversation 참조에서는 변경 없음.
8. 로그 마스킹: Debug 수준(서비스 실제 수준)에서 발급, 확인 성공, 확인 실패 경로와 공용 Debug 로그(치환 옵션, 변수 맵, 새 activeflow 변수)를 실제 variablehandler 와 hook 으로 실행하고 출력에 전체 번호와 코드가 없고 다른 변수는 그대로 있음을 확인(`Test_smsCode_debugLogsHaveNoSecrets`). hook 단위 테스트(`pkg/logredact`)와 `initLog` 등록 테스트. `maskPhone` 의 7자리 미만 경계.
9. 레지스트리: 메타 골든, 옵션 레지스트리, 액션 카탈로그, `MapRequiredMediasByType`, dispatch 대상, `Test_EveryUUIDFieldIsTagged`(Source 태그).
10. 추가: 버킷 경계 환원(같은 `Now` 로 같은 키), 만료된 pending 의 `VerificationStatusGet` 은 `none`, 확인의 저장소 오류 `error` 결과, 본문 길이가 brand 30자에서도 160 이하(`[`, `]` 는 GSM 확장 문자라 2자로 센다), 입력 형식 필터(brand, phone 길이), 주입에서 외부 `verify.*` 키가 덮어써지는 순서. 동시성 테스트는 miniredis 가 Lua 를 직렬 실행하므로 스크립트 논리를 증명하며, 원자성 자체의 근거는 단일 노드 Redis 의 스크립트 직렬 실행이다(테스트 주석에 적는다).

> 후속 변경(VOIP-1809): 이 항목의 brand 와 본문 길이 160 이하 검사는 무효이다(본문은 고객의 message 이며 길이 상한은 300). 새 내용은 `VOIP-1809-sms-code-issue-message-template-design.md` 를 따른다.

### 3.15 롤아웃과 롤백

새 액션 타입만 추가하고 기존 Flow 는 `verify.*` 변수가 추가되는 것 외에 달라지지 않는다. 롤백은 이전 이미지 배포이며 Redis 의 `verify:` 키는 TTL 로 사라진다. 이전 이미지는 두 액션 타입이 `MapRequiredMediasByType` 에 없어 `verifyActionType` 이 false 를 반환하고(`execute.go:370-374`) 실행은 액션을 오류 없이 건너뛰어 `ActionNext` 로 진행한다(`execute.go:141-144`). 즉 롤링 배포 중이나 롤백 뒤에 새 타입을 쓰는 Flow 는 오류로 중단되지 않고 두 액션을 조용히 건너뛰며 `verify.*` 변수도 주입되지 않는다(Flow 는 `verify.state` 가 비어 있으므로 인증 전으로 분기한다). 배포 뒤 확인은 `flow_manager_verification_*` 지표가 증가하는지 본다. 롤백 뒤 이전 이미지의 `ValidateActions`(`pkg/actionhandler/action.go:21-35`)는 두 타입을 `INVALID_ACTION_TYPE` 으로 거부하므로 새 타입을 쓰는 Flow 를 생성하거나 수정하는 일은 실패한다(이미 저장된 Flow 의 실행은 위처럼 건너뛴다). `SetVariable` 은 값에 변수 치환을 적용하므로(`variable.go`) 방문자 입력 값을 변수에 쓰지 않는다(지금 쓰는 값은 상태, RFC3339, E.164, 고정 문구라 안전하며 테스트에서 고정한다). 기능을 고객에게 공개하는 시점은 수신 국가 제한 작업이 배포된 뒤여야 한다(코드로 강제하지 않는다).
