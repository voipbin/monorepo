# Poppy 대화 타입, 상태, 이벤트 저장 (VOIP-1818)

Personal Agent Protocol(Poppy 1.0) 대화(사양 8절)를 bin-conversation-manager 가 저장하고 서비스 간 RPC 로 노출하도록 하는 변경이다. 공개 HTTP, Session 검증, wait 대기, SSE 는 이 변경에 없다(bin-api-manager 가 이 RPC 를 호출한다). 이 문서는 1부 디자인(결정, 구조, 근거)과 2부 설계(상세, 별도 절)로 이루어진다.

## 1부. 디자인

### 1.1 목표와 비목표

목표:
- Conversation.Type `poppy` 를 추가하고 Poppy 대화를 기존 대화와 같은 방식으로 Flow 에 연결한다(Flow 가 보낸 응답이 Poppy 이벤트로 남는다).
- 대화 상태 4필드(working, handoff, responder, closed), 소유권(poppies 설정 id, client_id, User ID), Direct Conversation 관계, 순서 있는 이벤트 로그를 저장한다.
- 대화 생성(첫 메시지 포함), 메시지 추가, 이벤트 읽기(cursor), close, handoff, handoff 취소를 RPC 로 제공한다. 요청 id 멱등과 request_id_conflict 를 이 서비스가 보장한다.
- 기존 채널(message, line, whatsapp, email, webchat, kakaotalk)의 동작은 바꾸지 않는다.

비목표(후속 작업의 몫):
- 공개 HTTP 경로, Session JWT 검증, wait 대기, SSE, 에러 코드의 HTTP 상태 매핑.
- 사람 상담원 배정(handoff 의 실제 처리). 이 변경의 handoff 는 사람이 없는 경우의 사양 준수 응답만 낸다(사양 8.9).
- openapi enum 과 RST 의 `poppy` 값 추가, poppies 설정 리소스(다른 서비스가 소유).
- user_requested, authorization 이벤트를 만드는 주체(저장과 읽기, 검증 경로만 둔다).
- 이벤트 로그 정리 작업과 보존 기간 만료(필요해지는 트리거는 1.8절).

### 1.2 결정 요약

| # | 결정 | 이유 |
|---|---|---|
| D1 | 이벤트 로그의 message 이벤트는 사양의 메시지 객체(id, role, author, as_of_request, as_of_cursor, text, data, context, extensions)를 JSON 으로 그대로 저장한다. conversation_messages 행에는 text 만 두고, transaction_id 에는 요청 id 를 컬럼 길이(255자)에 맞춰 넣는다(전체 요청 id 는 요청 기록과 이벤트에 있다). data 나 extensions 만 있는 메시지는 이벤트로 기록되고 Flow 를 트리거하지만 메시지 행에는 text 만 있어 Flow 는 text 만 본다. context 병합(누락은 이전 값 유지, null 은 삭제)은 하지 않는다(회사는 context 를 무시해도 된다, 사양 8.4). 대화의 기본 행은 기존 `conversation_conversations`(Type=poppy). Poppy 고유 데이터는 새 테이블 3개: 대화 상태와 소유권(`conversation_poppy_conversations`), 이벤트 로그(`conversation_poppy_events`), 요청 기록(`conversation_poppy_requests`) | 기존 Get, 표준 이벤트, ReferenceTypeConversation, Flow 변수 설정이 그대로 동작한다. Conversation 구조체를 바꾸면 모든 채널의 JSON, 캐시, 웹훅이 바뀌므로 기존 채널 무변경을 증명하기 어렵다. |
| D2 | 새 주소 타입 `poppy`(bin-common-handler 의 Go 상수, NormalizeTarget 은 항등, ValidateTarget 은 비어 있지 않음만 검사). Self.Target = poppies 설정 id, Peer.Target = User ID(표시용 사본). 소유 판정의 원천은 상태 테이블의 client_id 와 user_id 이다 | 기존 타입 재사용은 의미가 거짓이 되고(webchat 과 web_session 이 아님) TypeNone 은 "알 수 없음" 과 구분되지 않는다. 변경은 additive 이다. 길이와 문자 검증은 poppyhandler 가 한다(client_id 1024바이트, user_id 256바이트 이하). openapi enum 은 이 변경에서 바꾸지 않는다(서버는 응답 enum 을 검증하지 않고 webchat 이 이미 빠져 있음) |
| D3 | CRM 비대상: Poppy peer(에이전트가 정한 가명)는 CRM(Case, contact)의 대상이 아니다. flow-manager 와 ai-manager 의 거부 목록에 TypePoppy 를 추가한다. contact-manager 는 허용 목록(tel, email, web_session)이라 코드 변경 없이 poppy 주소가 연락처 주소로 쓰이지 않음을 고정하는 테스트만 추가한다 | User ID 는 에이전트가 정한 가명이라 재식별 가능한 외부 연락처가 아니다. 인증된 전화번호 기반 이력은 별도 메커니즘이 맡는다 |
| D4 | Flow 는 요청이 전달한 flow id 로 실행한다. 대화에 flow id 를 저장하지 않는다. 신뢰 경계: flow id 가 해당 customer 의 것인지와 poppies 설정이 활성인지는 호출자(api-manager)가 요청마다 확인한다. 이 서비스는 내부 RPC 입력을 신뢰한다(다른 채널의 내부 RPC 와 같음) | poppies 설정은 다른 서비스가 소유하고 호출자가 요청마다 설정을 조회하므로 flow id 를 이미 안다. 이 서비스가 다른 서비스의 미배포 RPC 에 의존하지 않는다 |
| D5 | Poppy 는 항상 Flow 로 처리한다. 디스패치는 기존 getExecuteMode 를 한 번 거쳐 Agent 소유일 때만 Flow 를 건너뛴다(Owner 를 정하는 경로는 이 변경에 없으므로 현재는 항상 Flow 이며, 사람 배정 작업이 Owner 를 정하면 그대로 동작한다) | 다른 채널과 같은 기준을 쓰고 후속 작업의 변경을 줄인다 |
| D6 | 이벤트 id 는 불투명 문자열 `evt_` + 32자리 hex(무작위 uuid). 순서는 대화별 증가 카운터 `event_seq` 이며, 카운터 증가(행 잠금), 상태 변경, 이벤트 삽입을 한 트랜잭션에서 한다 | 사양 8.2 의 id 규칙(URL-safe base64 알파벳 1~256자), 8.5 의 "cursor 는 불투명" 과 "id 는 cursor". 대화 상태 행 UPDATE 가 행 잠금을 잡고 같은 트랜잭션에서 삽입하므로 같은 대화의 이벤트 seq 순서와 커밋 순서가 같다. 읽기는 seq 순으로 하므로 누락이 없다 |
| D7 | 요청 id 멱등: 요청 기록 테이블(키: 소유자 해시, 요청 id)에 이벤트와 같은 트랜잭션으로 삽입한다. 한 요청의 DB 쓰기(기본 행, 메시지 행, 상태, 이벤트, 요청 기록)는 dbhandler 의 단위 함수 하나가 트랜잭션 하나로 수행하고, 캐시 갱신과 표준 이벤트 발행은 커밋 뒤에 poppyhandler 가 한다. 처리 순서: (1) 요청 id 형식 검증(URL-safe base64 알파벳 1~256자, 위반은 invalid_request), (2) 요청 기록 조회(있으면 request_hash 가 같을 때 원래 응답을 그대로 돌려주고 다르면 POPPY_REQUEST_ID_CONFLICT. 이 단계는 closed, direct open 판정보다 먼저이므로 닫힌 뒤의 재시도도 원래 응답을 받는다), (3) 소유권과 상태 판정, (4) 트랜잭션 쓰기. 쓰기 트랜잭션 안의 순서는 요청 기록 삽입, 부모 상태 행, 자기 상태 행, 이벤트와 메시지 삽입이다. 요청 기록의 유니크 충돌이면 트랜잭션을 롤백하고 새 트랜잭션에서 다시 읽어 (2)를 되풀이한다(InnoDB 의 스냅샷 때문에 충돌한 같은 트랜잭션에서는 읽지 않는다). 소유자 해시는 poppy_id, client_id, user_id 를 길이 접두 인코딩("<길이>:<값>")으로 이어 붙인 sha256 hex 이다. request_hash 는 호출자가 경로와 본문을 정규화해 계산해 전달하며 이 서비스는 문자열 동치만 비교한다. 요청 기록은 대화와 같은 수명이다 | 사양 8.3 은 대화를 보관하는 동안 검사를 유지하라고 한다. 요청 기록과 이벤트가 한 트랜잭션이라 "기록만 있고 이벤트 없음" 이 생기지 않는다 |
| D8 | working 은 미처리 요청 수 `pending_requests` 와 마지막 수락 시각 `tm_pending` 으로 저장한다. Flow 를 트리거하는 메시지(text, data, extensions 중 하나가 있는 것. context 만 있는 메시지는 이벤트로만 기록하고 트리거하지 않음)를 수락하는 같은 트랜잭션에서 +1 하되, tm_pending 이 안전 상한(상수 5분)을 넘었으면 먼저 0 으로 정규화한 뒤 +1 한다. 감소는 Flow 응답 경로(messageHandler.Send 의 sendPoppy)로 회사 메시지가 기록될 때만 -1(0 아래로 내리지 않음)이고, 이 서비스가 직접 쓰는 시스템 메시지(handoff 설명)는 감소시키지 않는다. close 에서 0 으로 한다. 읽을 때 `pending_requests > 0` 이고 마지막 수락이 상한 이내이면 working=true | 사양 8.7 은 "받았으나 아직 처리하지 않은 요청" 동안 true 라고 한다. 수락 즉시 true 가 된다. 응답과 요청을 짝짓는 정보가 없어 응답 1개가 요청 1개를 처리했다고 근사하며, 응답이 없는 Flow 는 상한 뒤 false 가 된다. 시간 만료로 인한 false 전환에는 신호가 없어 대기(wait)는 호출자의 폴링으로 구현된다 |
| D9 | Direct 관계는 부모 상태 행의 `open_direct_id` 와 조건부 UPDATE 로 강제한다. 락 순서는 항상 부모 행, 그다음 자식 행이다. Direct 자신의 close 도 변하지 않는 `parent_conversation_id` 를 먼저 읽고 부모를 잠근 뒤 자식을 잠그며, 자식을 잠근 뒤 부모를 잠그는 경로는 없다 | "한 번에 열린 Direct 하나" 를 DB 수준에서 원자적으로 지키고 부모의 메시지, handoff 거부와 같은 조건 하나로 처리한다 |
| D10 | 일반 대화 생성 RPC 3개(`POST /v1/conversations`, get_or_create_by_self_and_peer, create_and_execute_flow)는 Type=poppy 를 거부한다. Update 의 owner_type, owner_id 변경은 poppy 대화에서 거부한다 | 반쪽 Poppy 대화와 상태 불변식 위반을 막는다. 사람 배정은 후속 전용 경로가 맡는다 |
| D11 | Poppy 도 표준 `conversation_created`, `conversation_message_created` 이벤트와 웹훅을 발행한다. 비메시지 이벤트(state 등)는 이벤트 로그에만 둔다. 발행은 트랜잭션 커밋 뒤에만 한다. 고객 웹훅으로 사용자 메시지 텍스트가 나가는 것은 다른 채널과 같은 의도된 가시성이다 | 기존 소비처(timeline, ai, push)는 Owner 와 listen 필터로 거르므로 영향이 없다 |
| D12 | 이벤트 보존 기간은 대화와 같다(정리 작업 없음). 존재하지 않거나 다른 대화의 cursor 는 invalid_cursor 이다. cursor_expired 는 정리 작업이 생길 때 쓴다 | 선제적 확장 방지. 사양 8.5 는 보존 기간을 회사가 정한다 |
| D13 | 처리 순서: 같은 대화의 요청은 수락 순서대로 이벤트(seq)에 기록된다. Flow 실행은 다른 채널과 같이 메시지마다 독립 activeflow 로 시작하며 대화별 직렬화는 하지 않는다. 그래서 (a) 두 메시지에 대한 회사 응답의 순서, (b) 앞선 메시지의 Flow 가 도는 중에 동기 처리되는 handoff, handoff 취소, close 와 그 설명 메시지의 상대 순서는 보장하지 않는다. close 뒤에 도착하는 Flow 응답은 sendPoppy 가 POPPY_CONVERSATION_CLOSED 로 거부하고 Flow 액션은 오류로 끝난다(저장되지 않음) | SMS, webchat 도 같은 방식이다. 직렬화에는 대화별 큐와 완료 신호가 필요하다. 사양 8.3 의 "수락 순서로 처리" 는 이벤트 순서로 만족한다 |
| D14 | 트랜잭션 규칙: 트랜잭션 안에서는 같은 트랜잭션 핸들로 DB 쓰기만 하고(`h.db` 를 쓰지 않는다. 테스트의 sqlite 는 연결이 1개라 교착한다), Redis 캐시 갱신, RPC, 이벤트 발행은 커밋 뒤에 한다. 기존 ConversationCreate 와 MessageCreate 는 트랜잭션에 참여할 수 없으므로 Poppy 경로는 같은 컬럼 매핑(PrepareFields)으로 트랜잭션 안에서 직접 삽입하는 단위 함수를 새로 둔다. Flow 응답 경로(sendPoppy)도 같은 단위 함수를 쓴다 | 긴 잠금과 부분 실패 방지 |
| D15 | handoff(사람 배정 없음): closed 이면 POPPY_CONVERSATION_CLOSED, 열린 Direct 가 있으면 POPPY_DIRECT_CONVERSATION_OPEN, handoff 가 이미 pending 이거나 responder 가 human 이면 변경 없이 수락(요청 기록만 남김). 그 밖에는 같은 트랜잭션에서 state(handoff=pending), state(handoff=none), 회사 메시지(author.type=agent, 고정 문구로 사람을 연결할 수 없음을 설명) 이벤트 3개를 기록한다. handoff 취소는 pending 일 때만 state(handoff=none)을 기록하고 아니면 변경 없이 수락한다. close 는 pending 을 none 으로 하고 state 이벤트 하나에 closed=true 를 담는다 | 사양 8.9 의 "사람이 없으면 none 으로 되돌리고 이유를 메시지로" 를 만족하고 실제 배정은 후속 작업으로 둔다 |
| D16 | 열린 Direct 가 있는 부모에 대한 메시지, handoff, handoff 취소는 POPPY_DIRECT_CONVERSATION_OPEN(열린 Direct 의 id 를 상세에 포함). 부모 close 는 열린 Direct 를 먼저 닫는다(Direct 의 state 이벤트와 부모의 direct_closed 이벤트 포함). 메시지 없는 Direct 시작은 user_requested 이벤트를 만드는 주체가 없어 이 변경에서 지원하지 않는다(Direct 시작 요청에는 message 가 필수이고, user_requested_event_id 가 있으면 그 부모의 user_requested 이벤트인지만 검증한다. 같은 부모와 이벤트의 재요청이 같은 Direct 를 돌려주는 연결 저장은 해당 주체가 생길 때 설계한다) | 사양 8.10. 도달할 수 없는 경로를 추측해 만들지 않는다 |
| D17 | 닫힌 대화에는 회사 메시지(sendPoppy)도 기록하지 않는다(POPPY_CONVERSATION_CLOSED). 열린 Direct 가 있는 부모에는 회사 메시지를 기록할 수 있다 | 사양 8.12 "Company adds no more message events" |
| D18 | 상태 판정은 쓰기 트랜잭션 안에서 상태 행을 잠그고 다시 검증한다. 메시지, handoff, handoff 취소, 부모 쪽 Direct 생성은 `UPDATE ... WHERE closed = 0 AND open_direct_id = <없음>`, sendPoppy 와 close 이후 판정은 `WHERE closed = 0`, handoff 의 분기(이미 pending, human, 변경 없음)는 잠근 행을 읽은 값으로 한다. 영향 행이 0 이면 롤백하고 새 트랜잭션에서 다시 읽어 조건에 맞는 오류(POPPY_CONVERSATION_CLOSED 또는 POPPY_DIRECT_CONVERSATION_OPEN, 행이 없으면 NOT_FOUND)를 반환한다. D7 의 (3) 단계 판정은 빠른 거절과 오류 선택을 위한 사전 검사일 뿐 정합성의 근거가 아니다. 판정 우선순위는 소유권(NOT_FOUND), closed, 열린 Direct, 그다음 no-op 분기 순이다(handoff 취소와 handoff 의 "pending 이 아니면 변경 없이 수락" 은 closed 와 열린 Direct 거부보다 뒤다). 예외: close 는 이미 closed 인 대화에서도 오류 없이 수락하고 요청 기록만 남기며 이벤트는 쓰지 않는다(사양 8.12, 요청 id 가 새것이어도 같다). 열린 Direct 가 있는 부모의 close 는 허용이며 Direct 를 먼저 닫는다. Direct 자신의 close 도 같은 규칙이다 | 판정과 쓰기 사이에 close 나 Direct 열림이 커밋되어도 closed 이후 message 이벤트가 쓰이지 않고(사양 8.12), 열린 Direct 가 있는 부모에 쓰기가 들어가지 않는다(사양 8.10) |

### 1.3 구조

```
api-manager(후속)
   | RabbitMQ RPC  /v1/poppy_conversations ...
   v
conversation-manager
  listenhandler  -- 요청 파싱만(transport DTO 는 여기에서만)
  poppyhandler   -- 소유권, 멱등, 상태 전이, 이벤트 기록, 디스패치
     |  \-- conversationhandler(executeActiveflow, getExecuteMode, 표준 이벤트 발행)
     |  \-- messagehandler(메시지 행, 표준 이벤트)
     v
  dbhandler(poppy.go)  -- 상태, 이벤트, 요청 테이블, 트랜잭션
```

Flow 의 응답: Flow 의 conversation_message_send 액션이 ConversationV1MessageSend 로 messageHandler.Send 를 부르면 Type=poppy 분기(sendPoppy)가 메시지 행을 만들고 회사 메시지 이벤트를 기록한다.

### 1.4 소유권과 오류 계약

- 대화는 (poppy_id, client_id, user_id) 가 모두 일치할 때만 이어진다(사양 8.2). 불일치, 미존재, 삭제된 대화는 같은 오류 `POPPY_CONVERSATION_NOT_FOUND`(NotFound)로 응답해 존재 여부를 노출하지 않는다.
- 오류 사유(VoipbinError reason)와 사양 코드의 대응: POPPY_CONVERSATION_NOT_FOUND = conversation_not_found, POPPY_CONVERSATION_CLOSED = conversation_closed, POPPY_DIRECT_CONVERSATION_OPEN = direct_conversation_open, POPPY_REQUEST_ID_CONFLICT = request_id_conflict, POPPY_INVALID_CURSOR = invalid_cursor, POPPY_INVALID_REQUEST = invalid_request. direct_conversation_open 은 열린 Direct 의 id 를 오류 상세 문구가 아니라 구조화된 필드로 돌려줘야 하므로 상세 설계에서 전달 방식을 정한다.
- 계정(account) 수준 소유권(사양 8.2 표의 account A/B)은 인가 판정과 함께 오는 후속 작업의 몫이며 이 변경에는 없다.

### 1.5 기존 코드 변경 범위

변경: models/conversation(Type), models/message(ReferenceType), internal/convtitle(channelLabel), pkg/messagehandler(send, sendPoppy), pkg/conversationhandler(db.go 와 create_and_execute_flow.go 의 일반 생성과 Update 의 Poppy 거부, main.go 인터페이스와 execute_mode.go 의 ExecuteFlow), pkg/dbhandler(poppy.go), pkg/listenhandler(라우트), models/poppy(신설), pkg/poppyhandler(신설), migrations(000002~000004), 테스트 스키마, docs; bin-common-handler(address 상수, requesthandler 메서드와 mock); cmd/conversation-manager/main.go(poppyhandler 생성과 주입); bin-flow-manager, bin-ai-manager(거부 목록 한 줄과 낡은 주석 정정); bin-contact-manager(테스트만 추가).

변경하지 않음(확인함): subscribehandler 와 Event() switch(외부 매니저 이벤트용), humanReadableTarget(기본 불투명), contact-manager 의 코드, activeflow ReferenceType, sms_code 액션의 webchat 제한, timeline, ai 의 listen, push 의 Owner 필터.

### 1.6 변경 항목과 대응

| 항목 | 대응 |
|---|---|
| 공통 코드(address) 변경이 전 서비스에 영향 | 상수와 case 추가만, 기존 동작 무변경 테스트, common-handler 와 consumer 빌드 확인 |
| 트랜잭션과 행 잠금 | 상태 행 UPDATE 가 InnoDB 행 배타 잠금을 잡고 같은 트랜잭션에서 삽입한다. 단위 테스트(sqlite, 연결 1개)는 순차 시나리오(seq 단조, 롤백 시 seq 비소모, 조건부 UPDATE 거부)를 확인하고, 마이그레이션은 두 엔진(MariaDB, MySQL)에서 확인한다 |
| Flow 트리거 실패, 커밋 뒤 프로세스 중단 | 이벤트는 이미 기록되었으므로 요청은 성공으로 응답하고 오류를 로그로 남긴다. 재시도는 요청 기록 때문에 Flow 를 다시 실행하지 않는다. 그 요청의 미처리 카운트는 안전 상한 뒤 working 이 꺼지는 것으로 정리된다 |
| 이벤트 테이블 증가 | 정리 작업은 만들지 않는다. 트리거: 테이블 크기나 행 수 경보, 고객 삭제 요구 |

### 1.7 호환성과 롤백

- 구 코드가 신 스키마에서: 새 테이블 3개만 추가되고 기존 테이블은 바뀌지 않으므로 영향 없음.
- 신 코드가 구 스키마에서: 기동 시 마이그레이션이 리스닝 전에 적용되므로 없는 구간이 없다.
- 000002~000004 의 down 은 새 테이블만 삭제하고 기존 테이블과 데이터는 건드리지 않는다(down 은 개발 전용이며 이 테이블들의 데이터를 복원하지 못하므로 DOWN-LOSSY 로 표시한다).
- 롤백은 이전 이미지를 배포한다. 새 테이블은 남고 이전 이미지는 쓰지 않는다.

### 1.8 후속 트리거

- 이벤트 정리와 cursor_expired: 부속 테이블 크기 경보가 발생할 때.
- account 소유권, authorization, user_requested 생성과 메시지 없는 Direct 시작: 인가 판정 작업.
- 사람 배정: handoff 전용 작업. 대화별 Flow 직렬화와 정확한 working: Flow 완료 신호를 소비할 때.

## 2부. 설계

### 2.1 스키마(마이그레이션 000002~000004, 파일당 DDL 한 문장, 새 테이블만 추가)

`000002_conversation_poppy_conversations_create_table`:

```sql
CREATE TABLE IF NOT EXISTS conversation_poppy_conversations (
  conversation_id binary(16) NOT NULL,
  customer_id binary(16) NOT NULL,
  poppy_id binary(16) NOT NULL,
  client_id varchar(1024) NOT NULL,
  user_id varchar(256) NOT NULL,
  parent_conversation_id binary(16) NOT NULL,   -- 일반 대화는 0 uuid, Direct 는 부모 id
  open_direct_id binary(16) NOT NULL,           -- 열린 Direct 가 없으면 0 uuid
  handoff varchar(16) NOT NULL,                 -- none | pending
  responder varchar(16) NOT NULL,               -- agent | human
  closed tinyint(1) NOT NULL,
  pending_requests int NOT NULL,
  tm_pending datetime(6) DEFAULT NULL,
  event_seq bigint NOT NULL,
  tm_create datetime(6) DEFAULT NULL,
  tm_update datetime(6) DEFAULT NULL,
  PRIMARY KEY (conversation_id)
)
```

`000003_conversation_poppy_events_create_table`:

```sql
CREATE TABLE IF NOT EXISTS conversation_poppy_events (
  conversation_id binary(16) NOT NULL,
  seq bigint NOT NULL,
  id varbinary(64) NOT NULL,
  type varchar(32) NOT NULL,
  body json NOT NULL,                           -- 사양 모양의 이벤트 JSON 전체
  tm_create datetime(6) NOT NULL,
  PRIMARY KEY (conversation_id, seq),
  UNIQUE KEY uq_conversation_poppy_events_id (id)
)
```

`000004_conversation_poppy_requests_create_table`:

```sql
CREATE TABLE IF NOT EXISTS conversation_poppy_requests (
  owner_hash varbinary(64) NOT NULL,
  request_id varbinary(256) NOT NULL,
  request_hash varbinary(128) NOT NULL,
  conversation_id binary(16) NOT NULL,
  tm_create datetime(6) NOT NULL,
  PRIMARY KEY (owner_hash, request_id)
)
```

각 up 은 다른 서비스 선례처럼 `CREATE TABLE IF NOT EXISTS` 이다(DDL 은 트랜잭션이 아니라 dirty 상태에서 force 한 뒤 재실행해도 실패하지 않게 한다). 각 down 은 `-- DOWN-LOSSY: drops the table and its rows` 로 시작하고 `DROP TABLE` 한 문장이다. `request_id`, `request_hash`, `owner_hash`, 이벤트 `id` 는 대소문자를 구분하는 값이라 DB 기본 collation(대소문자 무시)에 영향받지 않도록 `varbinary` 로 둔다(컬럼 단위 COLLATE 는 migrationcheck 가 허용하지 않는다). `client_id` 와 `user_id` 는 SQL 로 비교하지 않고 PK 로 읽은 행에서 Go 의 바이트 비교로 소유권을 판정한다. 키 길이: 가장 긴 키는 요청 기록 PK(64 + 256 바이트)로 InnoDB 한도 안이다. 상태 테이블은 PK 로만 접근하므로 보조 인덱스를 두지 않는다(트리거: poppy_id 로 목록을 읽는 기능이 생길 때). 새 테이블의 NOT NULL 과 기본값 없음은 기존 데이터에 대한 파괴적 연산이 아니다(모든 컬럼을 코드가 항상 채운다). `conversation_id` 에는 외래 키를 두지 않는다(서비스의 기존 테이블에 외래 키가 없다). sqlite 테스트 스키마 3개는 `scripts/database_scripts_test/` 에 손으로 추가한다.

영향도 분석: 파괴적 연산 없음(CREATE TABLE 3개, 새 테이블의 NOT NULL 과 PRIMARY KEY 는 기존 데이터가 없어 파괴적이지 않다). 구 코드와 신 스키마: 새 테이블을 읽지 않으므로 무영향. 신 코드와 구 스키마: 기동 시 마이그레이션이 리스닝 전에 적용되어 없는 구간이 없다. 락과 소요: 새 테이블 생성이라 기존 테이블에 락이 없다. 롤백: 이전 이미지 배포(새 테이블은 남음). 데이터 손실: 없음(새 테이블).

### 2.2 모델(`models/poppy`)

- `State`(상태 테이블 한 행, db 태그로 PrepareFields 와 ScanRow 를 쓴다): ConversationID, CustomerID, PoppyID, ClientID, UserID, ParentConversationID, OpenDirectID, Handoff, Responder, Closed, PendingRequests, TMPending, EventSeq, TMCreate, TMUpdate. 상수: HandoffNone, HandoffPending, ResponderAgent, ResponderHuman.
- `Message`(사양 8.4 모양, JSON 태그가 곧 와이어): ID, Role, Author{Type, ID, Name, Image}, AsOfRequest, AsOfCursor, Text, Data, Context, Extensions(`json.RawMessage`, 객체만 허용). `Validate()` 는 먼저 JSON null 인 data, context, extensions 를 없는 필드로 취급하고, text, data, context, extensions 중 하나도 없으면 invalid_request, author.type 이 agent 나 human 이 아니면 agent 로 정규화한다(사양 8.4). 길이 한도: 요청 id 256바이트, text 60,000바이트(conversation_messages.text 컬럼 한도 안), 메시지 JSON 전체 64KiB. 한도 초과는 invalid_request. 회사 메시지 id 는 `msg_` + 메시지 행 uuid 32자리 hex, 사용자 메시지 id 는 요청 id(이벤트 message.id 와 request_id 가 같다). `as_of_request` 는 기록하지 않는다(선택 힌트, 사양 8.4).
- `Event`(와이어): ID, Type(message, state, authorization, user_requested, direct_opened, direct_closed), CreatedAt(RFC3339 UTC), Message, Handoff, Responder, Closed(포인터), Error, Scope, Reason, ConversationID. `Event` 의 비해당 필드는 omitempty 이지만 state 이벤트는 handoff, responder, closed 를 모두 내보낸다(`Closed` 는 false 도 보존하는 포인터). `EventList` 에는 omitempty 를 쓰지 않으며 `events` 는 비어도 `[]`(nil 이 아닌 슬라이스)이고 `has_more`, `working`, `closed` 는 false 여도 항상 포함한다.
- `EventList`(와이어, 사양 8.5 의 필수 8필드): ConversationID, Events, Cursor, HasMore, Working, Handoff, Responder, Closed.
- `Accepted`(와이어): ConversationID. 요청 id 재생과 새 요청이 같은 모양이다(사양 8.3, 응답은 conversation_id 만).
- `Owner`(요청 입력): CustomerID, PoppyID, ClientID, UserID. `Validate()` 는 길이(client_id 1024바이트 이하, user_id 256바이트 이하)와 비어 있지 않음을 검사하고, `ValidateRequest(requestID, requestHash)` 가 요청 id 형식과 request_hash 길이(128바이트 이하)를 검사한다. `Hash()` 는 poppy_id, client_id, user_id 를 `<길이>:<값>` 으로 이어 붙인 sha256 hex.
- 상수: 안전 상한 `WorkingTimeout = 5 * time.Minute`, 이벤트 읽기 `EventListSizeDefault = 100`, `EventListSizeMax = 100`. 고정 문구(handoff 설명): "No person is available to join this conversation right now."

### 2.3 dbhandler(poppy.go)

인터페이스 추가(모두 mock 재생성):
- `PoppyStateGet(ctx, conversationID)`: 상태 행 조회, 없으면 ErrNotFound.
- `PoppyEventGetByID(ctx, eventID)`: 이벤트 id 로 (conversation_id, seq, 이벤트) 조회.
- `PoppyEventList(ctx, conversationID, afterSeq, limit)`: seq 오름차순, limit 개.
- `PoppyRequestGet(ctx, ownerHash, requestID)`.
- `PoppyWrite(ctx, w *poppy.Write) error`: 트랜잭션 하나로 다음을 이 순서로 수행한다. (1) `Request` 삽입(유니크 충돌은 `ErrDuplicateRequest`), (2) `Parent` 가 있으면 부모 상태 행을 조건부 UPDATE(열기: `open_direct_id = 0 AND closed = 0` 이면 열린 Direct 를 설정, 닫기: `open_direct_id = <자식>` 이면 0 으로) 하고 부모 이벤트를 부모 seq 로 삽입, (3) `NewConversation`(기본 행)과 `NewState` 가 있으면 삽입, (4) `Self` 가 있으면 자기 상태 행을 조건부 UPDATE 하고 이벤트와 메시지 행을 삽입, (5) `Child` 가 있으면 자식 상태 행을 조건부 UPDATE 하고 자식 이벤트를 삽입한다(부모 close 의 부모 쪽 `direct_closed` 는 `Self` 의 이벤트 목록에 포함되어 (4)에서 함께 쓴다, 아래 공통 쓰기 규칙). 락 순서는 항상 부모, 자식이다. 조건이 맞지 않으면 롤백하고 `ErrConditionFailed` 를 반환한다. 오류 판별: 요청 기록 삽입은 트랜잭션의 첫 문장이므로 그 문장에서 난 중복 키(MySQL 계열 `*mysql.MySQLError` Number 1062)만 `ErrDuplicateRequest` 로 변환하고(sqlite 는 UNIQUE 제약 오류 문자열), 이후 문장의 1062 는 내부 오류로 반환한다(엔진별 키 이름 표기에 의존하지 않는다). 교착 재시도 대상은 Number 1213 과 1205 뿐이며(각각 한 번) sqlite 에는 없다. 커밋 뒤 대화 캐시를 갱신한다(기본 행이 새로 생겼을 때).

`Self` 쓰기의 UPDATE 는 항상 `event_seq = event_seq + <이벤트 수>` 와 `tm_update` 를 설정하므로 값이 항상 바뀌어 MySQL 의 영향 행 수가 조건 불일치만을 뜻한다. 추가 SET: handoff, responder, closed, pending 연산(증가는 `pending_requests = CASE WHEN tm_pending IS NULL OR tm_pending < ? THEN 1 ELSE pending_requests + 1 END, tm_pending = ?`, 감소는 `CASE WHEN pending_requests > 0 THEN pending_requests - 1 ELSE 0 END`, 초기화는 `0`). 조건(WHERE): closed = 0, open_direct_id = 0, handoff = ?, responder = ? 중 호출이 지정한 것. 영향 행이 1 이 아니면 `ErrConditionFailed`. 이벤트 seq 는 UPDATE 뒤 같은 트랜잭션에서 `SELECT event_seq` 로 읽어 `새 값 - 이벤트 수 + 1` 부터 매긴다. 교착 감지(MySQL 1213)와 락 대기 타임아웃(1205)은 각각 한 번 재시도한다(트랜잭션 전체). 시각은 앱 시계(UTC)로 채우고 DB 시계를 쓰지 않는다(sqlite 의 문자열 비교가 시간대에 영향받지 않게 UTC 로 고정). SET 절은 왼쪽에서 오른쪽으로 평가되는 MySQL 과 MariaDB 의 동작에 의존하므로 `pending_requests` 를 `tm_pending` 보다 앞에 둔다(sqlite 는 갱신 전 값을 쓰므로 결과가 같다. 만료 정규화 시나리오를 테스트한다).

공통 쓰기 규칙(`Parent`, `Self`, `Child` 모두 적용):
- 각 상태 행 UPDATE 는 `event_seq = event_seq + <그 행에 쓸 이벤트 수>` 와 `tm_update` 를 설정하고, 같은 트랜잭션에서 `SELECT event_seq` 로 새 값을 읽어 `새 값 - 수 + 1` 부터 번호를 매긴다. 한 행에 쓸 이벤트는 UPDATE 한 번으로 번호를 선점한다. 부모 close 에서 부모에 쓸 이벤트는 (Direct 가 열려 있을 때) state 와 `direct_closed` 2개이므로 `Self` 의 UPDATE 가 +2 를 하고 state, `direct_closed` 순으로 번호를 매긴다. 따라서 이 경우 `Self` 의 이벤트 목록에 `direct_closed` 를 포함한다.
- `Parent` 열기(Direct 시작): `open_direct_id` 를 새 Direct 의 conversation id(= `NewState` 의 conversation id)로 설정, 이벤트 `direct_opened` 1개. `Parent` 닫기(Direct 자신의 close): `open_direct_id = 0`, 이벤트 `direct_closed` 1개. 부모 close 에서는 `Parent` 를 쓰지 않고 `Self` 가 `open_direct_id = 0` 을 함께 설정한다.
- 락 순서: 부모 행이 항상 먼저 UPDATE(잠금)되고 그 다음에 자식 행이 UPDATE 된다.
- no-op 수락: `Request` 만 있고 `Self`, `Parent`, `Child`, `NewState` 가 모두 nil 인 `PoppyWrite` 는 유효한 입력이다(요청 기록만 삽입). `Request.ConversationID` 는 대상 대화 id 이며 재생 응답의 `Accepted.conversation_id` 는 요청 기록의 이 값이다.
- 기본 행 삽입(`NewConversation`)은 `ConversationCreate` 와 같은 값을 채운다(`TMCreate = 앱 시계 UTC`, `TMUpdate = nil`, `TMDelete = nil`). 캐시 갱신은 dbhandler 안에서만 커밋 뒤에 하고(비공개 `conversationUpdateToCache`), 기존 `ConversationCreate` 처럼 갱신 실패는 무시한다. poppyhandler 는 캐시를 직접 갱신하지 않는다.
- 쓰기 시점에 기본 행의 `tm_delete` 는 확인하지 않는다. 현재 대화 삭제 경로가 없으므로(conversation-manager 에 삭제 라우트도 tm_delete 를 쓰는 갱신도 없다) 사전 검사의 확인으로 충분하며, 삭제 경로가 생기면 상태 행 UPDATE 조건에 반영한다.

### 2.4 poppyhandler 연산

연산 시그니처는 풀어 쓴 인자를 쓴다. 예: `MessageCreate(ctx, owner poppy.Owner, conversationID uuid.UUID, requestID, requestHash string, flowID uuid.UUID, msg *poppy.Message)`, `EventList(ctx, owner, conversationID, cursor string, size int)`. 전송 요청 DTO(`request.*`)는 listenhandler 에서만 쓰며 2.7 의 import 검사로 확인한다. 호출자가 보낸 사용자 메시지의 `id` 와 `role` 은 무시하고 서버가 `request_id` 와 `user` 로 덮어쓴다. EventList 의 `size` 는 0 이하이면 기본값 100, 100 초과이면 100 으로 맞춘다(오류가 아니다).

공통: 캐시 갱신의 주체는 dbhandler 이며(D7 의 "캐시 갱신은 poppyhandler" 서술을 이 문장이 대체한다) poppyhandler 는 커밋 뒤에 표준 이벤트 발행과 Flow 트리거만 한다. 모든 연산은 `Owner.Validate()` 와 요청 id 형식 검증(`^[A-Za-z0-9_-]{1,256}$`, 위반은 INVALID_REQUEST)으로 시작하고, POST 계열은 이어서 요청 기록을 조회한다(있으면 해시가 같을 때 `Accepted` 재생, 다르면 REQUEST_ID_CONFLICT). 상태 조회는 소유권(customer_id, poppy_id, client_id, user_id 일치, 기본 행의 tm_delete 없음)을 확인하고 어긋나면 NOT_FOUND. `ErrDuplicateRequest` 는 위의 요청 기록 조회 단계로 돌아간다(한 번). 커밋 뒤 단계(표준 이벤트 발행, Flow 트리거)는 오류를 로그로 남기고 요청은 성공으로 응답한다.

1. **Create**(`PoppyConversationCreate`): 입력 검증(message 필수, parent 가 있으면 Direct). 일반 대화: 새 conversation id 를 만들어 기본 행(Type=poppy, Self={poppy, poppy_id}, Peer={poppy, user_id}, 이름은 convtitle 이 만든 값을 255자로 맞춘 것, Owner None)과 상태 행(handoff none, responder agent, closed 0, pending 1, event_seq 0), 요청 기록, 첫 메시지(사용자) 이벤트와 메시지 행을 `PoppyWrite` 한 번으로 쓴다. Direct: 부모 상태를 읽어 NOT_FOUND, 부모가 Direct 면 INVALID_REQUEST, closed 면 CLOSED, 열린 Direct 가 있으면 DIRECT_OPEN(상세에 `[{"conversation_id": <열린 Direct>}]`), user_requested_event_id 가 있으면 그 이벤트가 같은 부모의 user_requested 인지 확인(아니면 INVALID_REQUEST)한 뒤 `Parent`(열기, direct_opened 이벤트)를 포함해 쓴다. 조건 불일치는 부모를 다시 읽어 같은 오류를 고른다. 커밋 뒤: `conversation_created` 와 메시지 `conversation_message_created` 발행(기본 행 캐시는 dbhandler 가 이미 갱신), Flow 트리거. 첫 메시지(Direct 포함)는 text, data, extensions 중 하나가 있어야 하며(context 만 있으면 INVALID_REQUEST) 항상 트리거 메시지이므로 상태 행은 `pending_requests = 1`, `tm_pending = 지금` 으로 만들어지고 메시지 행과 Flow 트리거가 항상 있다.
2. **MessageCreate**: 요청 기록 조회, 소유권, 사전 검사(closed, 열린 Direct), `Self`(closed=0, open_direct_id=0, 이벤트 message(role user), 트리거 메시지면 pending 증가)와 메시지 행 쓰기. 조건 불일치는 상태를 다시 읽어 오류 선택. 커밋 뒤 표준 이벤트와 Flow 트리거. context 만 있는 메시지는 트리거와 메시지 행을 만들지 않는다.
3. **EventList**: 소유권 확인 후 cursor 가 있으면 `PoppyEventGetByID` 로 찾아 같은 대화가 아니면 INVALID_CURSOR(없는 id 도 같음, D12), 그 seq 이후 `size + 1` 개를 읽어 `has_more` 를 계산하고 `size` 개까지 돌려준다. cursor 는 마지막 이벤트 id 이며 이벤트가 없으면 요청의 cursor(없으면 빈 문자열)다. 상태 4필드는 읽은 상태 행으로 채운다(`working = !closed && pending > 0 && now - tm_pending <= WorkingTimeout`). 읽기는 쓰기 잠금을 잡지 않는다.
4. **Handoff**: 사전 검사 순서(소유권, closed, 열린 Direct). `Self`(closed=0, open_direct_id=0, handoff=none, responder=agent)로 state(pending), state(none), 설명 회사 메시지(role company, author.type agent) 이벤트 3개를 쓰고 메시지 행은 만들지 않는다(시스템 메시지, pending 감소 없음). 조건 불일치가 closed 나 열린 Direct 때문이 아니면(이미 pending 이거나 human) 요청 기록만 쓰고 수락한다.
5. **HandoffCancel**: 사전 검사 순서는 같다. `Self`(closed=0, open_direct_id=0, handoff=pending, set handoff=none)와 state 이벤트. 조건 불일치가 closed 나 열린 Direct 때문이 아니면 요청 기록만 쓰고 수락한다.
6. **Close**: 소유권 후 이미 closed 이면 요청 기록만 쓰고 수락(오류 없음). 그렇지 않으면 `PoppyWrite` 한 번(요청 기록 포함, 한 트랜잭션)에 모두 쓴다. 일반 대화: 읽은 `open_direct_id` 를 기대값으로 `Self`(closed=0 AND open_direct_id=<기대값>, closed=1, open_direct_id=0, handoff none, pending 0, state 이벤트 하나)를 쓰고, 기대값이 0 이 아니면 같은 트랜잭션에서 그 Direct 의 상태 행을 이어서 닫는다(`Child`: closed=0 조건, closed=1, handoff none, pending 0, Direct 의 state 이벤트). 부모의 direct_closed 이벤트는 부모 state 이벤트와 함께 `Self` 의 이벤트 목록(state, direct_closed 순)에 담긴다(락 순서 부모, 자식). 조건 불일치(그 사이 Direct 가 열리거나 닫힘)이면 롤백하고 상태를 다시 읽어 최대 3회 반복하며 3회째도 실패하면 INTERNAL 로 응답한다. Direct 자신의 close: 읽은 `parent_conversation_id` 로 `Parent`(닫기: open_direct_id=<자식> 이면 0, 부모 direct_closed 이벤트)를 먼저 쓰고 자기 `Self`(closed=1, state 이벤트)를 쓴다. `Parent` 조건이 맞지 않으면(부모 close 와의 경합) 롤백하고 자기 상태를 다시 읽어 이미 closed 이면 요청 기록만 쓰고 오류 없이 수락한다. 따라서 부모의 closed 와 열린 Direct 의 closed 는 항상 같은 트랜잭션에서 커밋되어 부모만 열린 채 남지 않는다.
7. **sendPoppy**(messageHandler.Send 의 Type=poppy 분기): 상태 행을 읽어 responder 를 얻고(author.type = responder), `Self`(closed=0, 이벤트 message(role company), pending 감소)와 메시지 행(outgoing, done, ReferenceTypePoppy)을 쓴다. closed 이면 CLOSED(사양 8.12). 상태 행이 없으면(Poppy 아닌 경로로 만들어진 행) 오류. 커밋 뒤 표준 이벤트 발행. medias 는 무시한다(기존 비 SMS 채널과 같음).
8. **Flow 트리거**(Create 와 MessageCreate 공통, 커밋 뒤): `conversationHandler.ExecuteFlow(cv, 메시지 행, flow_id)`(2.6)를 부른다. `flow_id` 가 nil 이면 부르지 않는다. 실패는 로그만 남긴다. Agent 소유면 ExecuteFlow 가 건너뛴다.

### 2.5 RPC(listenhandler, 모두 `/v1/poppy_conversations` 아래)

| 메서드와 URI | 요청 본문(JSON) | 응답 |
|---|---|---|
| POST `/v1/poppy_conversations` | owner(customer_id, poppy_id, client_id, user_id), request_id, request_hash, flow_id, message, parent_conversation_id(선택), user_requested_event_id(선택) | 200 `{"conversation_id": "..."}` |
| POST `/v1/poppy_conversations/<id>/messages` | owner, request_id, request_hash, flow_id, message | 200 `Accepted` |
| GET `/v1/poppy_conversations/<id>/events` | owner, cursor, size | 200 `EventList` |
| POST `.../handoff`, `.../handoff/cancel`, `.../close` | owner, request_id, request_hash | 200 `Accepted` |

HTTP 상태(201, 202)는 호출자가 정한다. 오류는 VoipbinError(Status 와 Reason 은 1.4절)로 돌려주며 DIRECT_OPEN 은 `Details` 에 한 원소짜리 배열 `[{"conversation_id": "<열린 Direct>"}]`(타입 `[]map[string]any`)를 싣는다. 요청 DTO 는 `pkg/listenhandler/models/request` 에 두고 poppyhandler 는 풀어 쓴 인자(owner, 요청 id, 해시, flow id, message)와 도메인 타입(`poppy.Message`)만 받는다. 응답은 도메인 타입(`poppy.Accepted`, `poppy.EventList`)을 그대로 직렬화한다(스타일 A). requesthandler 에는 `ConversationV1PoppyConversationCreate`, `...MessageCreate`, `...EventList`, `...Handoff`, `...HandoffCancel`, `...Close` 를 추가한다.

### 2.6 기존 코드 변경(줄 단위)

- `models/conversation/conversation.go`: `TypePoppy Type = "poppy"`. `models/message/message.go`: `ReferenceTypePoppy ReferenceType = "poppy"`. `internal/convtitle/build.go` channelLabel: `case TypePoppy: return "Poppy"`.
- `pkg/messagehandler/send.go`: `case conversation.TypePoppy: return h.sendPoppy(...)`(새 파일 send_poppy.go).
- `pkg/conversationhandler/db.go`(`Create`, `GetOrCreateBySelfAndPeer`)와 `create_and_execute_flow.go`(`CreateAndExecuteFlow`): Type=poppy 를 `POPPY_CREATE_PATH_ONLY`(InvalidArgument)로 거부. `Update` 가 poppy 대화의 owner_type, owner_id 변경을 `POPPY_OWNER_CHANGE_UNSUPPORTED`(FailedPrecondition)로 거부.
- `pkg/conversationhandler/execute_mode.go`: runExecuteModeFlow 는 변경하지 않고(default 로그 유지) 파일 끝에 공개 메서드 ExecuteFlow 를 추가한다. Flow 출처가 요청이라 type switch 를 쓰지 않고 ExecuteFlow 가 getExecuteMode 와 executeActiveflow 를 직접 부른다.
- `bin-common-handler/models/address/main.go`: `TypePoppy Type = "poppy"`. `normalize.go`: 항등 case 에 추가. `validate.go`: 비어 있지 않음. 테스트 4개 파일(`external_test.go`, `main_test.go`, `normalize_test.go`, `validate_test.go`)에 케이스 추가.
- `bin-flow-manager/pkg/activeflowhandler/actionhandle.go` 와 `bin-ai-manager/pkg/aicallhandler/tool.go`: 거부 목록에 `commonaddress.TypePoppy` 추가, 낡은 주석(contact-manager 원본 언급) 정정, 테스트 케이스.
- `pkg/conversationhandler/main.go`: 인터페이스에 `ExecuteFlow(ctx, cv, m, flowID) error` 추가(구현은 execute_mode.go. getExecuteMode 를 한 번 거쳐 Flow 모드일 때만 executeActiveflow 를 호출, Agent 소유면 건너뜀). 인터페이스와 mock 재생성. `pkg/listenhandler/main.go`: 라우트 정규식 6개와 NewListenHandler 에 poppyhandler 인자 추가. dbhandler, conversationhandler, poppyhandler, messagehandler 의 mock 재생성. `bin-common-handler/pkg/requesthandler`: 인터페이스와 mock 재생성, 클라이언트는 응답의 VoipbinError(Details 포함)를 보존해 돌려주며 DIRECT_OPEN 의 conversation_id 전달을 단위 테스트한다. `/v1/messages/create` 의 ReferenceType=poppy 는 기존 동작 그대로이며(검증 없이 행 생성) 이 변경은 건드리지 않는다. `cmd/conversation-manager/main.go`: poppyhandler 생성(dbhandler, conversationhandler, messagehandler, notifyhandler, utilhandler 주입)과 listenhandler 주입. 문서: docs/architecture.md(라우팅 표), docs/domain.md, CLAUDE.md 의 key concepts, README 변경 없음.

### 2.7 테스트 계획과 검증

- migrations: `go test ./migrations/`(구조), `scripts/check-service-migrations.sh bin-conversation-manager`, `scripts/verify-service-migrations.sh bin-conversation-manager`(MariaDB 와 MySQL 컨테이너에서 up, down, up).
- dbhandler(sqlite, 연결 1개): PoppyWrite 의 순차 시나리오(seq 단조와 연속, 롤백 시 seq 비소모, 조건 불일치 시 ErrConditionFailed 와 아무것도 쓰이지 않음, 요청 중복 시 ErrDuplicateRequest 와 롤백, Direct 열기와 닫기의 부모 갱신, pending 증가와 감소와 만료 정규화), EventList 의 페이지와 cursor.
- poppyhandler(gomock): 연산별 성공과 오류 선택(NOT_FOUND, CLOSED, DIRECT_OPEN, 요청 id 재생과 충돌, 형식 오류), 판정 우선순위, close 의 이미 closed 수락과 Direct 전파, handoff 의 이벤트 3개, Flow 트리거 호출 여부(context 만 있는 메시지는 호출 없음, 트리거 실패는 성공 응답).
- 기존 채널 무변경: 기존 테스트 전부, `convtitle` 의 `Test_channelLabel` 과 messagehandler 의 Send 디스패치 테스트에 poppy 케이스, 일반 생성과 Update 의 거부 경로, 그리고 Poppy 가 아닌 대화에서 새 코드가 호출되지 않는 단정.
- 서비스별 5단계 검증 워크플로우(go mod tidy, vendor, generate, test, lint)를 conversation-manager, bin-common-handler, flow-manager, ai-manager 에서 실행하고 `go test -race` 를 conversation-manager 에서 실행한다.

인수 조건과 테스트 대응(실제 이름): 사양 8.3 재생과 충돌은 `poppyhandler` 의 `Test_Create_replay` 와 `Test_MessageCreate`(재생, 쓰기 중복 재생), `Test_PoppyWrite_RequestRecord`(dbhandler); 8.5 cursor 는 `Test_EventList` 와 `Test_EventList_readsStateFirst`(상태를 이벤트보다 먼저 읽음); 8.7 working 은 `models/poppy` 의 `Test_State_Working` 과 dbhandler 의 `Test_PoppyWrite_Pending`, `Test_PoppyWrite_CloseResetsPending`; 8.9 handoff 는 `Test_Handoff`, `Test_HandoffCancel`; 8.10 Direct 는 `Test_Create_direct`, dbhandler 의 `Test_PoppyWrite_Direct`, `Test_Close`(부모 close 전파와 Direct 경합 재판정); 8.12 close 는 `Test_Close`(이미 closed 수락, closed 후 거부); 일반 생성과 Update 거부는 `conversationhandler` 의 `Test_Create_PoppyRejected`, `Test_Update_PoppyOwnerRejected`; 응답 저장은 `messagehandler` 의 `Test_sendPoppy`; 요청 기록만 쓰는 no-op 수락은 handoff 와 close 의 `Test_Handoff`, `Test_Close` 케이스(`w.Self == nil`); 와이어 JSON(빈 `events: []`, false 필드 포함, state 이벤트의 세 필드, Details 배열)은 `listenhandler` 의 `Test_processRequest_poppyConversations*` 와 requesthandler 의 `Test_ConversationV1PoppyConversation*`; 기존 채널 무변경은 기존 테스트 전체. 계층 검사: `request.*` 와 `response.*` 가 `pkg/listenhandler` 밖에서 import 되지 않음을 `git grep` 으로 확인한다(예외는 requesthandler 클라이언트).

### 2.8 문서 영향

`docs/architecture.md` 라우팅 표와 `docs/domain.md` 에 Poppy 절을 추가하고, `docs/workflows/service-owned-migrations.md` 의 서비스 표와 Table ownership 표에 새 테이블 3개를 추가하고, `migrations/migrations_test.go` 의 테이블 수 주석을 정정하고, `CLAUDE.md` key concepts 의 Conversation type 목록에 `poppy` 를 더한다. bin-api-manager 의 RST 는 공개 API 가 없으므로 이 변경에서 바꾸지 않는다(openapi enum 과 RST 는 공개 경로를 만드는 후속 변경이 갱신).
