# VOIP-1747 통역 세션 시작 간헐 타임아웃 수정 설계

대상: bin-call-manager `externalmediahandler` 의 `call_join` 외부 미디어 시작 경로. 마이그레이션 없음.

## 1. 이슈 분석

### 1.1 티켓 검토 (부분 유효)

- 유효: call_join 시작이 2초 이상 걸려 호출자 3초 데드라인(`requestTimeoutDefault`, bin-common-handler)에 걸린다. 같은 로그에서 STT 용 일반 snoop(`startReferenceTypeCall`) 은 0.15초이다.
- 가장 유력한 원인(메커니즘은 재현으로 확인, 운영 크기와 단계별 비중은 미확인): `startReferenceTypeCallJoin` 은 `channelHandler.List(type=join, bridge_id, deleted=false, 크기 2, tm_create DESC)` 로 join 채널을 찾는다(`start.go:285-301`). 통화당 join 채널은 정확히 1개이므로 `LIMIT 2` 가 끝내 차지 않는다. 이 쿼리는 `asterisk_id` 조건이 없어 `(asterisk_id, type, tm_create)` 인덱스를 못 쓰고 `tm_create` 인덱스를 역방향으로 끝까지 읽는다(baseline 에 `bridge_id` 인덱스 없음).
  - 재현: scratch MariaDB 12.3, 운영과 같은 baseline 테이블 정의, 147,002행(컬럼이 몇 개뿐인 좁은 행, 일치 행은 가장 최근 행), 일치 1건: `ANALYZE FORMAT=JSON` 의 `r_rows` 147,002 로 전체를 읽고 145 ms. 같은 조건 `LIMIT 1` 은 일치 행이 최신이라 0.23 ms(데이터 배치에 의존하는 대비이며 실제 join 채널도 최근 행이다). 실행 계획은 운영 EXPLAIN 과 같은 `range idx_call_channels_create`.
  - 운영 2.1~2.4초는 실검증 카드의 일치 0건 조회 측정(`db_readonly_query.txt`)이며, 일치 1건 `LIMIT 2` 의 운영 실측은 없다. scratch 145 ms 와 운영 2.1초의 차이(약 15배)는 행 폭, 캐시, IO 때문일 수 있으나 이번에 검증하지 않았다. 성공 2.02~2.68초와 실패 3.11~3.40초(call get, 조회, bridge 생성, snoop 생성의 합) 중 조회가 차지하는 비중은 단계별 로그가 없어 단정하지 않는다.
- 관측과 가설의 차이: 실패는 모두 통화당 첫 세션에서만 났고 같은 통화의 두번째 세션은 실패하지 않았다(`final_comment.md`). 전체 스캔 가설에서는 첫 스캔이 버퍼 캐시를 데워 두번째가 빨라질 수 있으나(미확인), 첫 연결 비용 같은 다른 원인일 수도 있다. 이 PR 의 단계별 로그가 이를 가린다.
- 지연 후보로 남는 것(미확인): join 채널을 대상으로 한 `StartSnoop` ARI 호출(STT 용 snoop 의 0.15초는 일반 call 채널 대상이라 join 채널에는 근거가 되지 못한다), interpret 에서 tts, tts 의 `createWithID` 와 `websocketConnect`(바깥 3초 타임아웃에 합산). 이 PR 은 조회를 고치고 단계별 소요 로그를 넣어 운영에서 나머지를 가린다. 조회 수정 뒤에도 실패가 남으면 로그로 단계를 특정해 후속으로 올린다.
- 호출처: `channelHandler.List` 는 이 한 곳에서만 쓰인다(`grep ChannelList`). call_join 의 호출처는 tts 스트리밍 한 곳이다(interpret 경로).
- 부작용 확인: `sock.Request` 에 만료 정보가 없고(`message.go:6-19`) call-manager 외부 미디어 POST 핸들러가 받는 `ctx` 에 데드라인을 거는 코드를 찾지 못했다(리스너 전체는 읽지 않았음). 호출자가 포기해도 call-manager 는 끝까지 진행해 snoop 과 외부 미디어를 만들 수 있다.

### 1.2 범위 밖

지연(발화 뒤 통역 음성까지) 개선, 타임아웃 값 변경, join bridge Bad Request 의 일반 원인(conf-in connect 경로, interpret 와 무관).

## 2. 디자인 (고른 방식과 버린 방식)

| 안 | 판단 |
|---|---|
| A. `call_channels` 에 (bridge_id, type) 인덱스 추가 | 버림. 인덱스가 있으면 일치 행만 읽으므로 기술적으로는 해결된다. 버린 이유는 서비스 소유 migration 의 영향도 분석, 베이스라인 비교, 운영 DDL 적용 부담과 이 호출 하나를 위한 쓰기 비용이다. |
| B. 이미 아는 bridge 로 조회: `bridgeHandler.Get(c.BridgeID).ChannelIDs` 를 `channelHandler.Get` 으로 읽어 type=join, 미삭제만 고름 | 채택. 모두 PK 조회이고 call 의 bridge 는 이미 알고 있다. 마이그레이션 없음. |
| C. `LIMIT 1` 로 변경 | 버림. 모호한 상태(join 2개)를 못 잡고, 일치 0건이면 여전히 전체를 읽는다. |
| D. 타임아웃 증가 | 원인을 없애지 못하므로 단독 해결로 쓰지 않는다(요구 4). 채택하지 않는다. |

B 의 동등성 근거: `EventHandlerChannelEnteredBridge`(ari_channel.go:111-134)가 한 이벤트에서 `channelHandler.UpdateBridgeID` 다음 `bridgeHandler.AddChannelID` 를 호출하고, LeftBridge(141-160)도 `UpdateBridgeID("")` 다음 `RemoveChannelID` 이다. 채널 생성 시 bridge_id 는 빈 값이고 갱신은 이 이벤트뿐이다. 두 호출은 비원자적이고 `UpdateBridgeID` 는 성공했는데 `AddChannelID` 가 실패하면 채널 행에만 bridge_id 가 남지만 그 경우 핸들러가 채널을 hangup 한다(ari_channel.go:122-126). ms 단위 구간에서는 현행 조회와 결과가 다를 수 있으나, 이 시작은 call 이 progressing 이고 join 이 오래전에 bridge 에 들어간 뒤에만 가능하다. bridge.channel_ids 에 오래 남은 ID 가 있어도 채널을 읽어 `TMDelete`, `Type`, `BridgeID` 를 다시 확인한다.

## 3. 설계

### 3.1 join 채널 조회 (`start.go`)

- `joinChannelListSize` 와 `channelHandler.List` 호출을 제거하고 `findJoinChannel(ctx, c)` 로 대체한다.
  1. `bridgeHandler.Get(ctx, c.BridgeID)`.
  2. `br.ChannelIDs` 의 ID 를 중복 제거(`BridgeAddChannelID` 는 JSON append 라 dedupe 가 없고 이벤트가 중복 처리되면 같은 ID 가 두 번 들어간다, `dbhandler/bridge.go:204-211`)한 뒤 각각 `channelHandler.Get`. 한 채널의 Get 실패는 건너뛰지 않고 오류로 반환한다(상태를 모른 채 진행하지 않음).
  3. `Type == TypeJoin && TMDelete == nil && BridgeID == c.BridgeID` 인 것만 모은다. 0개는 "no join channel", 2개 이상은 "more than one join channel" 오류(현재 문구와 같음).
- 정상 경로: call bridge 의 채널 수(보통 2~4)만큼의 PK 조회. `bridgeHandler.Get` 과 `channelHandler.Get` 은 대상이 없으면 최대 3초까지 150 ms 간격으로 재시도한다(`getWithTimeout`). 채널 행은 soft delete 라 bridge 에 남은 ID 의 행은 존재하므로 정상과 stale ID 경로에서 이 재시도는 일어나지 않고, 행 자체가 없는 비정상 상태에서만 3초를 쓴다. 이는 이 서비스가 채널을 읽는 모든 경로(`startReferenceTypeCall` 의 `channelHandler.Get` 포함)와 같은 동작이며 이 PR 에서 바꾸지 않는다(범위 확대 금지).

### 3.2 데드라인을 넘긴 늦은 시작 정리

- 상수 `callJoinStartBudget = 2800 * time.Millisecond`. 호출자 요청 타임아웃 3초(`requestTimeoutDefault`, bin-common-handler 의 비공개 상수를 call-manager 가 복제하므로 어긋날 수 있다는 점을 코드 주석에 적는다)에서 전송과 응답 여유 0.2초를 뺀 값이며 타임아웃 증가가 아니다. 예산은 `startReferenceTypeCallJoin` 진입 시점부터 센다(요청이 호출자를 떠난 시점보다 늦다). 호출자에 도착할 수 있는 성공과 없는 성공이 이 방식으로 정확히 구분되지는 않으므로(2.8초 안팎의 경계) 예산을 3초보다 약간 작게 두고 이 한계를 코드 주석에 적는다.
- 핸들러 필드 `callJoinBudget`. 0 은 기본값(`callJoinStartBudget`)을 뜻한다. 기존 테스트의 `&externalMediaHandler{...}` 리터럴을 바꾸지 않기 위함이다. 테스트는 `time.Nanosecond` 를 넣어 초과 경로를 결정적으로 만든다(경과는 `time.Since`).
- 검사 지점은 한 곳이다: `startExternalMedia` 가 성공해 결과가 나온 직후. 경과가 예산을 넘었으면 호출자가 이미 포기했으므로 만든 것을 모두 정리하고 "exceeded the budget" 오류로 끝낸다. 진행 중인 RPC 는 취소하지 않으며(취소하면 Asterisk 에는 만들어졌는데 DB 에는 없는 채널이 생긴다), 한 단계 도중에 걸리는 한계는 코드 주석에 적는다. 그 이전 단계가 실패하는 경로는 기존 정리 그대로이다.
- 정리는 서로 독립으로 모두 시도하고 각 오류는 로그만 남긴다(앞 단계 실패가 뒤 단계를 막지 않음). 순서: (1) 외부 미디어 채널 `HangingUpWithAsteriskID(em.AsteriskID, em.ChannelID)`, (2) `db.ExternalMediaDelete(em.ID)`, (3) snoop 채널 `HangingUpWithAsteriskID(joinCh.AsteriskID, tmp.ID)`(`tmp` 는 `StartSnoop` 결과, 코드 변수명), (4) `bridgeHandler.Destroy(br.ID)`. (1)과 (2)는 `startExternalMedia` 의 `cleanupOnError`, (4)는 기존 실패 경로(`start.go:350`)와 같고 (3)은 기존의 `HangingUp`(내부 Get 과 3초 재시도 포함) 대신 DB 조회가 없는 `HangingUpWithAsteriskID` 를 쓴다. 새 정리 메커니즘이 아니라 기존 호출의 조합이다. 외부 미디어 채널이 bridge 를 떠나면 channel-left-bridge 이벤트 경로(`callhandler/bridge.go`)도 snoop 과 bridge 를 정리하므로 겹칠 수 있다. `HangingUpWithAsteriskID` 는 404 를 성공으로 처리하고 `Destroy` 는 실패를 로그만 남겨 무해하나 Error 로그가 하나 더 남을 수 있다. `Stop` 은 쓰지 않는다(첫 실패에서 반환해 DB 삭제를 건너뛸 수 있음). call_join 외부 미디어는 call.ExternalMediaIDs 에 추가되지 않으므로 부모 ID 제거는 없다(기존 `Test_Stop_callJoin` 주석, `start.go` 에 `CallAddExternalMediaID` 호출 없음).
- 외부 미디어 ID 는 tts 가 speaking 시작마다 새로 만들므로(`streaminghandler/streaming.go:28`, `UUIDCreate`) 호출자 재시도가 같은 ID 를 쓰지 않고, 늦은 정리의 `ExternalMediaDelete(em.ID)` 가 재시도의 기록을 지우지 않는다.
- 정리 ctx 는 `context.WithoutCancel(ctx)` 를 바탕으로 단계마다 따로 3초 타임아웃을 건다(요청 ctx 가 이미 끝났을 수 있고, 한 단계의 지연이 뒤 단계를 굶기지 않게 함). `bridgeHandler.Destroy` 는 내부에서 Get 을 하므로 대상이 없으면 최대 3초 걸릴 수 있어 마지막 순서에 둔다.

### 3.3 단계별 소요 로그

- 단계: `call_get`, `join_lookup`, `bridge_start`, `snoop_start`, `external_media_start`, 합계. 각 단계 끝에 경과 ms 를 기록하고, 종료 시(성공과 모든 실패 경로) 한 줄 `Infof("The call_join start finished. result: ..., total_ms: ...")` 를 defer 로 남긴다(result 를 읽을 수 있게 이름 있는 반환값이나 클로저 변수를 쓴다). 단계별 ms 는 최종 한 줄에 함께 담는다(단계에 못 간 값은 0). result 는 고정 문자열(`ok`, `rejected`(방향, 상태, bridge, confbridge 검증 실패), `failed_<단계>`, `budget_exceeded`)이며 오류 전문이나 객체를 넣지 않는다. 값은 시간과 결과 문자열뿐이라 개인정보와 비밀값이 없다. 기존 로그 필드는 바꾸지 않는다.

## 4. 검증 기준

1. 단위(`start_calljoin_test.go` 수정과 추가): 기존 `lookupErrors`, `success`, `failureCleanup` 은 `List` 기대를 `bridge.Get` 1회와 `channel.Get` ID 수만큼으로 바꾼다. 정상(`bridge.Get`, 채널 Get, snoop, 외부 미디어), join 0개, join 2개, 삭제된 join 무시, 다른 type 무시, 다른 bridge 의 채널 무시, bridge Get 실패, 채널 Get 실패, bridge.channel_ids 의 중복 ID(join 1개로 처리), 예산 초과 시 정리 호출(4개 호출과 순서는 `gomock.InOrder`, 한 단계 실패해도 다음 단계 시도). 예산 초과 테스트는 `callJoinBudget = time.Nanosecond`. 정리 ctx 는 파생 ctx 라 정리 호출 기대의 ctx 는 `gomock.Any()` 를 쓴다. 기존 join 채널 fixture 에는 `Type`, `BridgeID` 를 넣고 `bridge.ChannelIDs` 를 채운다.
2. RED: 신규 테스트가 현행 코드에서 실패함을 scratch 복사본에서 확인한다. 현행 코드는 `channelHandler.List` 를 호출하는데 새 테스트는 `List` 를 기대하지 않고 `bridge.Get` 을 기대하므로 gomock 이 예기치 않은 호출로 실패한다(조회 테스트). 예산 초과 테스트는 `callJoinBudget` 필드가 없어 현행 코드에서는 컴파일 실패로 RED 가 되며, 필드만 추가한 상태의 현행 로직에서도 정리 호출이 없어 실패함을 확인한다.
3. 실행 증거: scratch DB 의 `r_rows` 재현(1.1)을 PR 본문에 첨부하고, 새 경로가 PK 조회뿐임은 코드 경로로 보인다. 운영 실측 감소는 재검증 카드가 새 로그로 확인한다.
4. 전체 검증 워크플로(`go mod tidy`, `vendor`, `generate`, `test`, `golangci-lint`)와 `scripts/check-*.sh`. 서비스 docs 에 해당 서술이 있으면 갱신.

## 5. 영향과 롤백

- DB 스키마 변경 없음(하드룰 17 해당 없음). `channelHandler.List` 인터페이스는 유지한다(이번에 삭제하지 않음).
- 롤백: 되돌림 커밋. 외부에서 보이는 변화는 join 채널을 찾는 방법과 늦은 시작 정리, 로그 한 줄이다.
- 확인하지 못한 것: 운영 실측 지연 감소와 단계별 비중. 재검증 카드가 새 단계 로그로 확인한다.
