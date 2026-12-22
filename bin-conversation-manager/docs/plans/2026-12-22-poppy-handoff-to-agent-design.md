# Poppy 대화를 상담원에게 연결 (VOIP-1818)

`docs/plans/2026-12-22-poppy-conversation-design.md` 가 만든 Poppy 대화에서, handoff 요청을 실제 상담원에게 잇는 변경이다(Personal Agent Protocol 1.0 8.7, 8.8, 8.9, 8.12). 공개 문서와 openapi 의 `poppy` 타입 보완을 함께 한다. 이 문서는 1부 디자인(결정과 근거)과 2부 설계(상세)로 이루어진다.

## 1부. 디자인

### 1.1 현재 동작

- `poppyhandler.Handoff` 는 요청을 수락하자마자 `handoff` 를 `none` 으로 되돌리고 "사람이 없다" 는 메시지를 남긴다.
- `conversationhandler.Update` 는 Poppy 대화의 owner 변경을 `POPPY_OWNER_CHANGE_UNSUPPORTED` 로 거부한다.
- `sendPoppy` 는 회사 메시지의 `author.type` 에 상태의 `responder` 를 쓴다. 전송 RPC 에는 보낸 주체가 없다.
- handoff 요청은 Poppy 이벤트 로그에만 남아 직원이 알 수 있는 신호가 없다.

### 1.2 목표와 비목표

목표:
- handoff 요청은 `handoff=pending, responder=agent` 로 남고, 상담원이 대화를 맡으면 `handoff=none, responder=human`, 놓으면 `responder=agent` 이다.
- 5분 안에 아무도 맡지 않으면 `handoff=none` 으로 되돌리고 메시지로 알린다.
- 직원 쪽이 handoff 요청과 상태 변화를 이벤트로 받는다.
- 상담원의 답장은 `author.type=human`, 그 밖의 회사 메시지는 `agent` 이다.

비목표:
- 화면 변경, 상담원이 스스로 미배정 대화를 가져가는 API, queue-manager 변경.
- Flow 가 스스로 handoff 를 요청하는 동작, 실행 중인 activeflow 중지.
- 담당 상담원 삭제 등 owner 수명 처리(모든 채널 공통 동작).

### 1.3 결정

| # | 결정 | 이유 |
|---|---|---|
| H1 | 맡는 방법은 기존 owner 지정(`PUT /conversations/{id}`, `/service_agents/conversations/{id}` 의 `owner_id`)과 상담원의 답장이다. 새 배정 API 는 없다 | 기존 권한 모델(admin, manager, accesskey 배정)을 그대로 쓴다. 전송 권한도 그대로이므로 owner 가 없는 대화에 답장해 합류할 수 있는 상담원은 admin, manager 이다 |
| H2 | 상태 전이의 판정 원천은 캐시된 `Conversation.Owner` 가 아니라 상태 테이블의 `responder`, `handoff`, `closed` 이다. owner 컬럼, 상태, state 이벤트는 `PoppyWrite` 트랜잭션 하나로 쓰고, 커밋 뒤 대화 캐시를 갱신한다. owner 가 바뀌면(배정, 해제, 재배정, 자동 배정) 지금처럼 `conversation_updated` 를 발행한다 | owner 와 responder 가 갈라지지 않고, 권한 판정과 websocket, push 가 새 owner 를 본다 |
| H2a | 상태를 바꾸는 모든 쓰기는 판정에 쓴 `responder`, `handoff`, `closed` 를 조건으로 건다. 조건이 맞지 않으면 다시 읽고 다시 판정한다(횟수 상한 3). close 는 자기와 열린 Direct 의 `responder`, `handoff` 를 조건에 더하고, state 이벤트와 발행 판정은 그 조건이 확인한 값을 쓴다. 상담원 답장과 회사 메시지 쓰기는 조건 불일치를 closed 로 단정하지 않는다 | 배정, 요청, 만료, 취소, close 가 겹쳐도 마지막 담당과 이벤트가 커밋된 값과 일치하고 열린 대화의 답장이 거부되지 않는다 |
| H3 | 배정(agent 에서 human): `handoff=none`, `responder=human`, state 이벤트 1건. 해제(human 에서 agent): `responder=agent`, state 이벤트 1건. 사람 간 재배정은 owner 만 바꾸고 이벤트가 없다. 닫힌 대화는 해제만 허용하고(owner 만 비우며 상태 행의 `responder` 는 마지막 담당으로 남고 이벤트가 없다) 배정은 `POPPY_CONVERSATION_CLOSED` 로 거부한다. 현재 owner 를 다시 보내는 요청은 owner 를 쓰지 않고 받는다. `owner_type` 만 보내는 변경은 Poppy 에서 계속 거부한다 | 사양 8.7 은 handoff, responder, closed 가 바뀔 때만 state 이벤트를 남긴다. `owner_type` 은 `owner_id` 에서 파생된다 |
| H4 | 회사 메시지의 `author.type` 은 보낸 주체가 정한다. 대화의 customer 에 속한 상담원의 JWT 발신은 `human`, Flow, AI, accesskey, delegate 와 다른 customer 소속 계정(플랫폼 관리자)의 발신은 `agent` 이다. api-manager 가 Poppy 대화에 소속 상담원이 보낼 때만 상담원 id 를 담은 새 RPC 메서드를 쓰고, conversation-manager 가 상담원의 customer 를 다시 확인한다 | `responder` 를 그대로 쓰면 배정 직후 도착하는 Flow, AI 응답이 사람으로 기록된다. 기존 호출자(flow-manager, ai-manager)와 다른 채널은 바뀌지 않는다 |
| H5 | 상담원 답장이 `handoff=pending` 인 대화에 오면 그 상담원을 배정하고(H3) 같은 트랜잭션에서 메시지를 기록한다(state 이벤트 다음 message 이벤트). pending 이 아니면 메시지만 기록한다 | 사람이 합류했으므로 사양 8.9 의 `human` 이다. 배정과 첫 답장의 순서가 한 번에 정해진다 |
| H6 | handoff 요청은 항상 pending 이다. 상담원 접속 상태는 보지 않는다. 5분(상수) 안에 배정이 없으면 `handoff=none` 으로 되돌리고 기존 안내 문구의 회사 메시지(author agent)를 남긴다. 그동안 새 사용자 메시지에는 Flow 가 계속 응답한다. 만료, 배정, 자동 배정은 부모에 열린 Direct 가 있어도 적용한다 | 접속 상태는 "배정할 수 있는 사람" 을 뜻하지 않는다. 사양 8.9 의 "사람이 없으면 none 으로 되돌리고 이유를 메시지로" 를 지킨다 |
| H7 | 만료는 conversation-manager 의 주기 작업(10초)이 만료 대상을 읽고 대화마다 조건부 UPDATE 로 처리한다. 상태 테이블에 nullable `tm_handoff` 컬럼과 `(handoff, tm_handoff)` 인덱스를 더한다 | 레플리카가 여럿이어도 조건(`handoff=pending`, `tm_handoff <= 기준`)에 맞는 쓰기 하나만 성공한다. 새 서비스나 스케줄러 연동이 필요 없다 |
| H8 | 새 이벤트 `conversation_handoff_updated`(웹훅, websocket)를 handoff 또는 responder 가 바뀐 커밋 뒤에 발행한다. payload 는 Conversation 의 공개 필드에 `handoff`, `responder`, `reason` 을 더한 것이다. `reason` 은 `requested`, `assigned`, `unassigned`, `canceled`, `expired`, `closed` 이다. 다른 이벤트와 조회 응답은 바뀌지 않는다 | 직원 쪽이 요청을 알 수 있어야 연결이 일어난다. 모든 채널의 Conversation 모양은 그대로 둔다. owner 가 없는 동안에는 customer 토픽(고객 웹훅, admin, manager websocket)에 도달한다 |
| H9 | `responder=human` 인 동안 사용자 메시지는 Flow 를 실행하지 않는다. `responder=agent` 면 실행한다. 판정은 상태 행으로 하며 메시지 쓰기는 읽은 `responder` 를 조건으로 건다. `ExecuteFlow` 는 owner 로 다시 판정하므로 Poppy 경로는 상태가 `agent` 일 때 owner 를 비운 대화 사본을 넘긴다. 이미 실행 중인 Flow 가 보내는 메시지는 그대로 전달된다 | 다른 채널의 Agent 소유 동작과 같고, 캐시 상태에 영향받지 않는다 |
| H10 | `working`: 사용자 메시지마다 지금처럼 미처리 수를 올린다. 상담원(human) 메시지는 미처리 수를 0 으로, agent 메시지는 1 감소한다. 만료 안내는 시스템 메시지라 감소시키지 않는다(기존 규칙). 답장이 없으면 기존 5분 상한 뒤 false 이다 | 상담원은 여러 메시지에 한 번 답할 수 있다. true 로 남지 않는다 |
| H11 | 부모를 상담원이 맡은 중의 Direct 대화는 owner 없이 `responder=agent` 로 시작한다(변경 없음) | Direct 는 별도 대화이며 따로 배정한다 |
| H12 | Poppy 회사 메시지는 text 가 비면 `INVALID_ARGUMENT` 로 거부한다. 첨부는 비 SMS 채널과 같이 무시한다 | 빈 message 이벤트를 남기지 않는다 |
| H13 | Case 답장 경로의 peer 타입 매핑에 `poppy` 를 더한다 | 알 수 없는 peer 를 SMS 로 다루는 기본값에 걸리지 않게 한다. Poppy 대화는 생성 경로가 하나라 이 경로에서는 오류로 끝난다 |
| H14 | openapi `CommonAddress.type` enum 에 `poppy`, `webchat`, `whatsapp`, `kakaotalk` 을 더한다 | 응답에 이미 나오는 값이다. 서버는 이 enum 으로 요청을 검증하지 않는다 |

### 1.4 상태 전이

| 현재(handoff, responder) | 사건 | 결과 | state 이벤트 | reason |
|---|---|---|---|---|
| none, agent | handoff 요청 | pending, agent | 1 | requested |
| pending, agent | handoff 재요청 | 변화 없음(수락) | 0 | 없음 |
| none, human | handoff 요청 | 변화 없음(수락) | 0 | 없음 |
| pending, agent | 취소 | none, agent | 1 | canceled |
| none | 취소 | 변화 없음(수락) | 0 | 없음 |
| pending 또는 none, agent | 상담원 배정, pending 중 상담원 답장 | none, human | 1 | assigned |
| none, human | 다른 상담원에게 재배정 | owner 만 변경(`responder=human` 을 조건으로 상태 행을 잠금) | 0 | 없음 |
| none, human | 해제 | none, agent | 1 | unassigned |
| pending, agent | 5분 경과 | none, agent, 안내 메시지 | 1 | expired |
| pending, agent | close | none, closed | 1(closed 포함) | closed |
| 그 밖 | close | closed | 1 | 없음 |

pending 중 accesskey 나 Flow 의 메시지는 상태를 바꾸지 않는다. 열린 Direct 가 있는 부모의 메시지, handoff, 취소 거부와 닫힌 대화의 거부는 기존 그대로이다.

### 1.5 구조

```
api-manager ── 상담원 답장(Poppy): ConversationV1MessageSendByAgent ──┐
api-manager ── owner 변경: ConversationV1ConversationUpdate ──────────┤
                                                                      v
conversation-manager
  conversationhandler  owner 변경의 Poppy 전이, 상담원 답장의 배정 판정
  messagehandler       sendPoppy: author.type, 배정과 메시지를 한 번에 쓰기
  poppyhandler         handoff, 취소, close, 만료, Flow 실행 여부
  dbhandler            PoppyWrite(상태, 이벤트, owner, 메시지), 만료 대상 조회
```

### 1.6 호환성, 배포, 롤백

- 구 코드와 신 스키마: nullable 컬럼과 인덱스만 늘고 구 코드는 컬럼을 지정해 읽고 쓰므로 그대로 동작한다. 신 코드와 구 스키마: 기동 시 마이그레이션이 리스닝 전에 적용된다.
- RPC 는 배포 순서와 무관하게 호환된다. 새 RPC 는 기존 URI 에 선택 필드를 더하므로 구 conversation-manager 는 필드를 무시한다. 상담원 답장의 `human` 표시와 자동 배정은 두 서비스가 모두 새 버전일 때 동작한다.
- 롤백은 이전 이미지 배포이다. 이전 이미지는 Poppy 대화의 owner 를 바꾸지 못하므로, 롤백 전에 owner 가 있는 Poppy 대화를 해제한다(해제 API). pending 인 대화는 사용자의 취소, close 로 벗어난다.

## 2부. 설계

경로의 기준은 `bin-conversation-manager/` 이며 다른 서비스는 앞에 서비스 이름을 쓴다.

### 2.1 스키마

파일당 DDL 한 문장, 모든 ALTER 에 `ALGORITHM=INPLACE, LOCK=NONE` 을 쓴다.

- `000005_conversation_poppy_conversations_add_column_tm_handoff.up.sql`: `ALTER TABLE conversation_poppy_conversations ADD COLUMN tm_handoff datetime(6) DEFAULT NULL, ALGORITHM=INPLACE, LOCK=NONE;`
- `000006_conversation_poppy_conversations_add_index_handoff_tm_handoff.up.sql`: `ALTER TABLE conversation_poppy_conversations ADD INDEX idx_conversation_poppy_conversations_handoff (handoff, tm_handoff), ALGORITHM=INPLACE, LOCK=NONE;`
- down 은 각각 컬럼과 인덱스를 지운다. 컬럼 down 은 `-- DOWN-LOSSY:` 를 첫 줄에 둔다.
- `scripts/database_scripts_test/table_conversation_poppy_conversations.sql` 에 컬럼을 더한다.

영향도 분석:
1. 파괴적 연산: 없음. nullable 컬럼 추가와 보조 인덱스 추가이며 DROP, 타입 변경, 데이터 변경, 기존 컬럼의 제약 추가가 없다(down 의 DROP 은 개발용 롤백이다).
2. 롤링 배포 호환: 이 테이블은 `pkg/dbhandler/poppy.go` 만 쓴다. `poppyStateColumns` 로 컬럼을 지정해 SELECT 와 INSERT 하므로 구 코드는 새 컬럼에 영향받지 않는다(새 행의 값은 NULL). 신 코드는 기동 시 마이그레이션 뒤에 리스닝한다.
3. 락과 소요: InnoDB 의 온라인 DDL(INPLACE, LOCK=NONE)이라 읽기와 쓰기를 막지 않는다. 테이블은 `000002` 로 새로 만든 Poppy 대화 상태 테이블이며 Poppy 대화마다 한 행이다.
4. 롤백: 이전 이미지 배포. 컬럼과 인덱스는 남고 구 코드는 쓰지 않는다. 마이그레이터는 DB 버전이 앞서 있으면 적용을 건너뛰고 기동한다(`bin-common-handler/pkg/migrationhandler`).
5. 데이터 손실: 없음.

### 2.2 모델

`models/conversation`:
- `event.go`: `EventTypeConversationHandoffUpdated = "conversation_handoff_updated"`.
- `handoff.go`(신규): `HandoffReason`(`requested`, `assigned`, `unassigned`, `canceled`, `expired`, `closed`), `HandoffEvent{Conversation; Handoff string; Responder string; Reason HandoffReason}`(json 태그 `handoff`, `responder`, `reason`. 내부 이벤트 payload. `Conversation` 을 값으로 임베드해 `EventSubscriptionID` 를 물려받는다), `HandoffWebhookMessage{WebhookMessage; handoff; responder; reason}`, `HandoffEvent.CreateWebhookEvent()` 가 후자를 직렬화한다. `handoff`, `responder` 값은 문자열이다(`models/poppy` 가 이 패키지를 import 하므로 역방향 import 를 만들지 않는다).

`models/poppy`:
- `StateChange` 에 `SetResponder *Responder`, `SetHandoffTime bool`(tm_handoff 를 지금으로), `ExpectHandoffBefore *time.Time`(tm_handoff <= 값), `LockOnly bool`(이벤트 0건 허용)을 더한다.
- `Write` 에 `ConversationUpdate *ConversationUpdate{ID uuid.UUID; Fields map[conversation.Field]any}` 를 더한다.
- 상수: `HandoffTimeout = 5 * time.Minute`, `HandoffExpireBatch = 100`, `ReasonTextRequired = "POPPY_TEXT_REQUIRED"` 와 `ErrTextRequired()`(InvalidArgument).

### 2.3 dbhandler

- `poppyApplyChange`: 새 SET 과 WHERE 를 반영한다. 이벤트 0건은 `LockOnly` 일 때만 허용하며 이때도 `tm_update` 를 갱신해 행을 잠근다(조건 불일치는 영향 행 0).
- `poppyWriteTx`: 상태 변경 뒤에 `ConversationUpdate` 를 `conversation_conversations` 의 UPDATE(`tm_update` 포함)로 쓴다. 락 순서는 상태 행, 대화 행이다. 커밋 뒤 `conversationUpdateToCache`.
- `PoppyHandoffExpiredList(ctx, before time.Time, limit int) ([]uuid.UUID, error)`: `handoff='pending' AND tm_handoff <= ?` 를 `tm_handoff` 오름차순으로 읽는다. mock 재생성.

### 2.4 conversationhandler

`db.go` `Update`:
- `owner_type` 만 있는 Poppy 변경은 `POPPY_OWNER_CHANGE_UNSUPPORTED` 를 유지한다.
- `owner_id` 가 있으면 기존 상담원 검증(존재, 같은 customer)과 `owner_type` 파생을 그대로 하고, Poppy 대화면 `updatePoppyOwner`(신규 파일 `poppy_owner.go`)로 넘긴다. 다른 채널은 기존 경로이다.

`updatePoppyOwner(ctx, cv, fields)`: 상태 행을 읽어 아래 쓰기를 만들고(상태 행 쓰기에는 모두 읽은 `handoff` 도 `ExpectHandoff` 로 건다) `ErrConditionFailed` 면 다시 읽는다(최대 3회, 그 뒤 Internal).

| 읽은 상태 | owner_id | Self | ConversationUpdate | reason |
|---|---|---|---|---|
| closed | 현재 owner 와 같음 | 없음 | owner 필드를 뺀 fields | 없음 |
| closed | 그 밖의 값 | 거부 `POPPY_CONVERSATION_CLOSED` | 없음 | 없음 |
| closed | nil | 없음 | fields | 없음 |
| responder agent | 있음 | RequireOpen, Expect agent, Set human, handoff none, state(none, human) | fields | assigned |
| responder human | 있음 | RequireOpen, Expect human, LockOnly | fields | 없음 |
| responder human | nil | RequireOpen, Expect human, Set agent, handoff none, state(none, agent) | fields | unassigned |
| responder agent | nil | RequireOpen, Expect agent, LockOnly | fields | 없음 |

커밋 뒤 대화를 다시 읽어 `conversation_updated` 를 발행하고, reason 이 있으면 `conversation_handoff_updated` 도 발행한다.

`message.go` `MessageSendByAgent(ctx, conversationID, text, medias, agentID)`(인터페이스 추가): 대화를 읽어 Poppy 가 아니면 `MessageSend` 와 같다. Poppy 면 `AgentV1AgentGet`(실패는 오류 반환, 부작용 없음). 상담원의 customer 가 대화와 다르면 `messageHandler.Send`(author agent), 같으면 `messageHandler.SendByAgent`.

### 2.5 messagehandler

- 인터페이스에 `SendByAgent(ctx, cv, text, medias, agentID)` 를 더한다. Poppy 는 `sendPoppy(ctx, cv, text, agentID)`, 다른 채널은 `Send` 와 같다. `Send` 의 Poppy 분기는 `sendPoppy(ctx, cv, text, uuid.Nil)`.
- `sendPoppy`: text 가 비면 `ErrTextRequired`. 상태를 읽고(없으면 NOT_FOUND, closed 면 CLOSED) 다음을 쓴다. 조건 불일치는 다시 읽어 판정한다(최대 3회).
  - author: agentID 가 있으면 `human`, 없으면 `agent`. pending: human 은 `PendingReset`, agent 는 `PendingDec`.
  - 배정(agentID 있음, `handoff=pending`, `responder=agent`): `ExpectHandoff pending`, `ExpectResponder agent`, `SetResponder human`, `SetHandoff none`, 이벤트 [state(none, human), message], `ConversationUpdate{owner_type agent, owner_id}`.
  - 그 밖의 상담원 답장(agentID 있음): `RequireOpen` 과 읽은 `ExpectHandoff`, `ExpectResponder`, 이벤트 [message]. 읽은 뒤 handoff 요청이 커밋되면 불일치가 되어 다시 판정하고 배정한다.
  - agentID 없는 발신(Flow, AI, accesskey, delegate): 상태로 판정하는 것이 closed 뿐이라 `RequireOpen` 만, 이벤트 [message].
  - 커밋 뒤 `conversation_message_created`, 배정했으면 대화를 읽어 `conversation_updated` 와 `conversation_handoff_updated`(assigned).

### 2.6 poppyhandler

- `stateOperation`: build 가 `(change, reason)` 을 돌려주고, 쓰기가 성공했고 재생이 아니면 `getOwned` 로 읽은 대화에 커밋된 값(`handoff` 는 SetHandoff, `responder` 는 조건으로 확인한 값)으로 `conversation_handoff_updated` 를 발행한다.
- `Handoff`: pending 이거나 human 이면 변화 없음. 그 밖은 기존 조건(`RequireOpen`, `ExpectOpenDirectID=nil`)을 유지하고 `SetHandoff pending`, `SetHandoffTime`, `ExpectHandoff none`, `ExpectResponder agent`, 이벤트 state(pending, agent), reason requested.
- `HandoffCancel`: 기존에 `ExpectResponder` 를 더한다. reason canceled.
- `Close`: 자기와 열린 Direct 의 `Self`, `Child` 에 읽은 `handoff`, `responder` 를 조건으로 더한다. 조건 불일치는 기존 루프가 다시 읽는다. 커밋 뒤, 재생이 아니면 닫기 전 `handoff` 가 pending 이던 대화(자기, Direct)마다 reason closed 를 발행한다.
- `MessageCreate`: Flow 를 트리거하는 메시지는 `ExpectResponder` 를 읽은 값으로 건다. 커밋 뒤 `responder=human` 이면 `afterMessage` 에 flow id 를 주지 않는다(표준 message 이벤트는 발행). `agent` 면 owner 를 비운 대화 사본과 flow id 를 넘긴다.
- `HandoffExpire(ctx)`(인터페이스 추가): `PoppyHandoffExpiredList(now - HandoffTimeout, HandoffExpireBatch)` 의 대화마다 상태를 읽고 `RequireOpen`, `ExpectHandoff pending`, `ExpectResponder agent`, `ExpectHandoffBefore`, `SetHandoff none`, 이벤트 [state(none, agent), message(company, author agent, `HandoffUnavailableText`)] 를 쓴다. 조건 불일치는 건너뛴다. 대화별 오류는 로그만 남기고 다음 대화를 처리한다. 성공하면 reason expired.
- `cmd/conversation-manager/main.go`: 10초 ticker goroutine 이 `HandoffExpire` 를 호출한다(호출마다 30초 timeout context). 종료는 프로세스 종료와 함께이다.

### 2.7 RPC 와 api-manager

- `bin-common-handler/pkg/requesthandler`: `ConversationV1MessageSendByAgent(ctx, conversationID, agentID, text, medias)`. URI 는 기존 `POST /v1/messages`. `request.V1DataMessagesPost` 에 `AgentID *uuid.UUID json:"agent_id,omitempty"`(포인터라 기존 `ConversationV1MessageSend` 의 요청 바이트가 바뀌지 않는다). 인터페이스와 mock 재생성.
- `listenhandler.processV1MessagesPost`: `AgentID` 가 있고 nil uuid 가 아니면 `MessageSendByAgent`, 아니면 `MessageSend`.
- `bin-api-manager` `conversationMessageSend` 는 대화를 받는다(`ConversationMessageSend`, `ServiceAgentConversationMessageSend`, `CaseMessageSend`). `a.IsAgent()`, 대화 Type poppy, `a.Agent.CustomerID == 대화 customer` 이면 ByAgent, 그 밖은 기존 `ConversationV1MessageSend`.
- `case_message.go` `caseMessagePeerTypeToConversationType`: `TypePoppy` 는 `TypePoppy`.

### 2.8 openapi 와 문서

- `bin-openapi-manager/openapi/openapi.yaml` `CommonAddress.type`: enum 과 x-enum-varnames 에 `poppy`, `webchat`, `whatsapp`, `kakaotalk`. openapi-manager 와 api-manager gens 를 다시 만든다. `bin-api-manager` 의 ReDoc, Swagger 산출물이 저장소에 있으면 함께 만든다.
- RST(`bin-api-manager/docsdev/source`): `conversation_overview.rst`(Supported Channels 표에 poppy, 이벤트 표에 `conversation_handoff_updated`), `conversation_struct_conversation.rst`(Type), `common_struct_address.rst`(Type, self 는 Poppy 설정 ID, peer 는 에이전트가 정한 가명 사용자 ID), `poppy_conversations.rst`(Requests for a person: 요청, 알림, 상담원 합류, 만료, 취소, 해제), `webhook_struct_webhook.rst`(새 이벤트), `websocket_overview.rst` 와 `websocket_struct.rst`(이벤트 목록). HTML 을 새로 빌드해 커밋한다.
- `bin-conversation-manager/docs/architecture.md`(이벤트 목록, 주기 작업), `domain.md`(상태 전이), `docs/workflows/service-owned-migrations.md` 는 테이블 목록에 변화가 없어 바꾸지 않는다.

### 2.9 테스트

각 항목은 구현 전에 실패하는 것을 확인한다.

- migrations: `go test ./migrations/`, `scripts/check-service-migrations.sh bin-conversation-manager`, `scripts/verify-service-migrations.sh bin-conversation-manager`(MariaDB, MySQL), 정규화 덤프 비교.
- dbhandler(sqlite): `SetResponder`, `SetHandoffTime`, `ExpectHandoffBefore` 의 일치와 불일치, `LockOnly`, `ConversationUpdate` 의 원자성(상태 조건 실패 시 대화 행 불변)과 커밋 뒤 캐시 갱신, 만료 목록.
- conversationhandler(gomock): 2.4 표의 모든 행, 조건 불일치 재판정, `owner_type` 단독 거부, 발행 이벤트, `MessageSendByAgent` 의 세 갈래.
- messagehandler: author 와 pending, 배정 쓰기, pending 아님, closed, 빈 text, 조건 불일치 재판정.
- poppyhandler: Handoff(pending 유지, 재요청), 상담원 답장이 읽은 뒤 handoff 요청이 끼어드는 경우의 재판정(messagehandler), Cancel, Close(조건과 reason), MessageCreate(human 이면 Flow 미실행, agent 면 owner 비운 사본), HandoffExpire(성공, 건너뜀, 오류 계속).
- listenhandler 분기, requesthandler 클라이언트, api-manager(상담원, accesskey, delegate, 다른 customer 상담원, 비 Poppy, case 경로의 Poppy peer 가 SMS 가 아님).
- models/conversation: webhook JSON 필드와 routingkey golden 행.
- 서비스별 검증(go mod tidy, vendor, generate, test, lint): conversation-manager, common-handler, api-manager, openapi-manager. `go test -race`(conversation-manager), errorlint 새 줄 검사, `scripts/check-*.sh`.
