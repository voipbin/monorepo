# VOIP-1788 call-manager 구독 이벤트 소비 워커 수 상향과 DB 풀 재산정

기준: origin/main `0571868c9` (VOIP-1785 병합 직후). 이 문서의 절대 수치는 코드 상수와 비율만 쓴다(공개 저장소).

## 1. 전제 검토 (이슈 분석)

판정: **유효**. 반증을 시도했으나 무너지는 주장은 없었고, 아래 한 가지는 원래 설명을 보정한다.

### 1.1 반증하지 못한 주장 (코드 확인)

| # | 주장 | 확인한 코드 |
|---|---|---|
| 1 | 구독 소비 워커 수가 하드코딩 20 이다 | `pkg/subscribehandler/main.go` 의 `ConsumeMessage(..., 20, h.processEventRun)` |
| 2 | prefetch 가 워커 수를 따른다 | `bin-common-handler/pkg/rabbitmqhandler/consume.go` 의 `startConsumers`: `queue.channel.Qos(reg.numWorkers, 0, false)` 후 같은 `messages` 채널을 워커 수만큼의 고루틴이 경쟁 소비 |
| 3 | 소비 순서가 이미 보장되지 않는다 | 같은 delivery 채널을 여러 고루틴이 경쟁 소비(`consumeMessageWorker`). 채널 키 단위 잠금이 없다. Redis SETNX claim(`CallRecoveryClaim`, `ConfbridgeParticipantClaim`)은 중복 방지용이다 |
| 4 | `processEventRun` 이 오류를 삼킨다 | `processEventRun` 은 `processEvent` 오류를 로그만 남기고 항상 nil 을 반환한다. 이 변경은 바꾸지 않는다 |
| 5 | DB 풀 값 | `cmd/call-manager/main.go` 의 `databasePool`: MaxOpen 48, MaxIdle 32, 수명 30분, 유휴 시간 10분 |
| 6 | RPC 소비 워커는 10 | `pkg/listenhandler/main.go` 의 `ConsumeRPC(..., 10, ...)` |
| 7 | 구독 워커가 직접 `CallTXStart` 를 열지는 않는다. 간접 경로는 RPC 워커로 상한이 걸린다 | `CallTXStart` 호출자는 `callhandler/chained_call.go` 의 `ChainedCallIDAdd`, `ChainedCallIDRemove` 둘뿐이다. 그 호출자는 `listenhandler/v1_calls.go`(RPC)와 `callhandler/outgoing_call.go` 의 `CreateCallOutgoing` 이고, `CreateCallOutgoing`, `CreateCallsOutgoing` 의 호출자는 `listenhandler/v1_calls.go` 뿐이다(`git grep`). 구독 처리기(`subscribehandler`, `arieventhandler`, 그 아래 handler)가 이 함수들을 프로세스 안에서 직접 부르는 경로는 없다. 다만 구독 처리 중 고루틴이 RPC 를 발행해 간접으로 닿을 수 있다: ChannelDestroyed → `callhandler/hangup.go` 의 `Hangup` 이 `CallV1GroupcallHangupCall` 을 고루틴으로 발행 → groupcall 처리 → `groupcallhandler/dial.go` 의 고루틴이 `CallV1CallCreateWithID` 발행 → `CreateCallOutgoing`(RPC 워커) → `ChainedCallIDAdd`. 이 경로의 트랜잭션 보유자는 RPC 워커이므로 보유자 수는 구독 워커 수 N 과 무관하게 RPC 워커 수 R 이하다 |
| 8 | 트랜잭션 보유자가 두 번째 연결을 기다린다 | `dbhandler/call.go` 의 `CallTXStart`: `BeginTx` 후 `SELECT ... FOR UPDATE`. 호출자는 트랜잭션을 연 채 `CallSetMasterCallID`(풀의 다른 연결)와 `callUpdateToCache` 를 부른다 |
| 9 | 구독 경로의 call 행 쓰기는 대부분 조건 없는 UPDATE 다 | `dbhandler/call.go` 의 `CallUpdate`(`CallSetStatus*`, `CallSetHangup`, `CallSetActionNextHold` 등 대부분이 이를 통함, id 조건만). 조건부 UPDATE 는 `callUpdateWhere` 를 쓰는 `CallSetHangupIfChannel`, `CallSetChannelIDAndBridgeIDIfOwned` 와 별도 문장인 `CallUnsetRecordingIDIfMatch` 와, 구독 경로 밖(RPC)인 `RecordingSetStatusStoppingIfActive` 뿐이다 |

### 1.2 보정과 새로 확인한 사실

- "행 잠금 대기 순환" 위험은 구독 워커가 call 행을 쓰다가 보유자의 `FOR UPDATE` 에 걸릴 때 성립한다. 순환이 생기려면 풀이 가득 차야 하고, 워커에 묶인 연결만으로는 교착 판정 기준으로 `N + R`(R=RPC 워커 수, 보유자는 이때 연결 1개만 잡고 두 번째를 기다림), 동시 사용 최악으로 `N + 2R`(보유자가 두 번째 연결로 문장을 실행 중일 때)를 넘지 못한다(3.2). 즉 워커만으로 순환이 생기려면 풀이 `N + R` 보다 작아야 하고, 그보다 작지 않은 풀에서는 워커 밖 DB 고루틴이 더해질 때만 문제가 된다.
- 구독 워커 자신은 한 시점에 연결을 최대 1개 잡는다(문장 단위 `ExecContext`/`QueryContext`, 워커 경로에 트랜잭션과 미종료 rows 없음: `dbhandler` 의 `QueryContext` 마다 `Close` 가 짝을 이룸). 풀의 동시 사용 상한은 이보다 크다. (가) RPC 의 트랜잭션 보유자는 트랜잭션 연결 1개를 잡은 채 두 번째 연결로 `CallSetMasterCallID`, `callUpdateToCache` 를 실행하므로 보유자당 최대 2개다. (나) 워커 밖 고루틴이 있다(분류는 3.2): `getWithTimeout` 재조회, `SetSIPTransport`, `SetDirection` 후속 조회, `RecoveryStart` 가 푸는 채널당 고루틴(컨테이너 사망 한 건에 `defaultRecoveryChannelLimit`=10000 까지), `groupcallhandler` 의 고루틴, `HealthCheck`, `ActionNext`, `runMediaStreamPush`, `goAsync` 등이다. 이들은 워커와 별개로 풀을 쓰며 3.2 의 여유 계산(B)에 넣는다. 일부는 구독 처리율에 따라 늘어난다(3.2 (가)).
- 이미 해결된 것은 없다. 이 주제의 열린 PR 은 없다. `origin/main` 에 `DBStats` 수집은 없다(`git grep DBStats`).

## 2. 순서 보장 방식 확인

### 2.1 현재 순서 보장

없다. 이벤트는 큐에서 FIFO 로 나오지만 (가) 인스턴스 안에서 N 개 고루틴이 경쟁 소비하고 (나) 복수 인스턴스(I 개)가 같은 큐를 경쟁 소비하며 (다) 채널, 통화 단위 직렬화가 없다. 총 소비 병렬도는 I x N 이다. 즉 이 변경이 만드는 새로운 성질이 아니라 이미 있는 성질이다. 기존 보정은 다음과 같다: `getWithTimeout` 의 최대 3초 재조회(채널, 브리지가 아직 없을 때), `call.IsUpdatableStatus`(읽은 상태 기준 사전 검사), `Hangup` 의 `TMHangup` 검사, 조건부 UPDATE(`CallSetHangupIfChannel`, `CallSetChannelIDAndBridgeIDIfOwned`, `CallUnsetRecordingIDIfMatch`, `BridgeEndIfOpen`, RPC 경로의 `RecordingSetStatusStoppingIfActive`), 채널과 브리지 배열, 맵 쓰기의 JSON 함수, Redis claim(`CallRecoveryClaim`, `ConfbridgeParticipantClaim`, 중복 방지용).

### 2.2 노출이 N 에 의존하는가

같은 객체의 두 이벤트 e1, e2 가 겹쳐 처리되려면 e2 의 시작이 e1 의 종료보다 앞서야 한다. 도착 간격 g, e1 의 처리 시간 D(이벤트마다 다르다: StasisStart 는 길고 대부분은 짧다), 큐 전체 도착률 λ(처리 대상이 아닌 ARI 이벤트 종류도 큐에 들어와 포함된다), 총 병렬도 W = I x N, 워커당 서비스 시간 s, 활용률 ρ = λ·s/W 로 둔다.

| 구간 | e2 의 시작 시각 차 | 겹침 조건 | N 상향의 효과 |
|---|---|---|---|
| 워커 여유(큐가 비어 있음, ρ 가 1 보다 충분히 작음) | g | g < D | 없음. N 이 더 커져도 같다 |
| 지속 과부하(큐가 계속 늘어남, ρ > 1) | ρ·g | g < D/ρ | 과부하에서는 시작 간격이 늘어 겹침이 **줄어 있다**. N 을 올려 과부하를 없애면 겹침은 여유 구간의 값(g < D)으로 **돌아가며 늘어난다** |
| 일시 폭주 뒤 적체 해소(ρ < 1) | 큐 위치 차 x s / W | g < W/λ 로 창의 모양이 넓어진다. 가짜 값 시뮬레이션에서 ρ 가 1 이하인 해소 구간의 겹침 확률은 N 에 따라 달라지지 않았다 | 창의 모양만 바뀐다 |

모델 가정: 단일 FIFO 큐, W 개 워커의 경쟁 소비, 도착은 서로 독립(포아송), 서비스 시간은 이벤트별로 다름. 같은 도착률에서 W 를 1.4배 키운 가짜 값 시뮬레이션에서 지속 과부하의 겹침 확률은 g 가 D 보다 짧은 쌍에서 최대 수십 퍼센트 늘어 여유 구간의 값에 이르고, ρ 가 1 이하이면 같았다. g 가 D 보다 긴 쌍(과부하에서 겹침이 거의 없던 쌍)은 상대 증가가 더 크지만 절대값이 작다.

해석:
1. 이 변경이 만드는 새 겹침 위험 종류는 없다. 겹침 창 g < D 는 부하가 낮을 때(과부하가 아닐 때) 현재 값에서도 항상 있다. 현재가 과부하 구간이라면 겹침은 오히려 적게 일어나고 있고, 상향은 이를 정상 부하의 값으로 되돌린다(현재가 과부하가 아니면 N 상향의 효과는 없다). D 가 N 과 무관하다는 전제에서, 상향 뒤의 겹침 확률은 어느 쌍에서도 여유 구간(정상 부하)의 값을 넘지 않는다(절대값 상한). D 의 N 의존분은 아래 2 에서 별도 가산으로 둔다. 상대 증가율은 쌍과 ρ 에 따라 다르며 일정한 배수로 표현하지 않는다.
2. D 는 N 과 독립이 아니다. N 이 커지면 풀 대기, 행 잠금 대기, CPU 경합이 늘어 D 가 커질 수 있고(미확인) 이는 겹침 창을 넓힌다. 이 항은 정량하지 못했다.
3. 실제 g 의 분포를 측정하지 못했다(미확인). 모델은 경향을 보일 뿐이다.
4. N 에 비례하는 항이 하나 더 있다. 소비는 처리 뒤 ack 이므로 프로세스 종료, 롤링 배포, 연결 끊김이 있으면 미ack 인 최대 N 건(prefetch)이 재전달되어 뒤에 도착한 이벤트보다 늦게 처리될 수 있다. N 상향은 이 배치 크기를 키운다(기존 20 에서도 있는 위험이며 배포마다 한 번 발생한다).

### 2.3 처리 경로별 판정

원자성 열은 "쓰기 문장이 조건부이거나 JSON 함수로 원자적인가". "기존 위험" 은 N=20, 복수 인스턴스의 현재에도 g < D 창에서 발생 가능하다는 뜻이다.

| 이벤트 | 순서 의존 | 기존 보정 | 가드 원자성 | 역전 시 결과 | 판정 |
|---|---|---|---|---|---|
| ChannelCreated 보다 먼저 온 StasisStart (`arieventhandler/ari_stasis.go` `EventHandlerStasisStart`) | 의존 | `channelhandler/db.go` `Get`→`getWithTimeout`(최대 3초, 150ms 간격) | 해당 없음(읽기 재시도) | 3초 안에 생성되면 정상. 초과하면 `HangingUpWithAsteriskID` 로 채널을 끊고 오류 | 기존 보정으로 충분. 대기 중 워커는 별도 고루틴이 조회하므로 연결은 워커당 1개를 넘지 않는다. 큐 앞의 Created 는 이미 디스패치되었거나 다른 인스턴스 prefetch 버퍼에 있어, N 상향의 효과는 방향만 유리하고 크지 않다 |
| ChannelCreated 보다 먼저 온 ChannelDestroyed (`ari_channel.go` `EventHandlerChannelDestroyed`, `channelhandler/db.go` `Delete`) | 의존 | 없음(`db.ChannelGet` 을 직접 부르며 재조회 없음) | 아니오: `ChannelEndAndDelete`→`channelUpdate` 는 0행 갱신을 오류로 보지 않고 이어 `ChannelGet` 이 NotFound | `Delete` 오류로 `ARIChannelDestroyed` 가 실행되지 않아 그 채널에 매인 통화의 `Hangup` 이 누락된다(통화가 끊기지 않은 채 남고 health check 에 의존). 뒤늦은 Created 가 종료 안 된 채널 행을 만든다 | **기존 위험.** 발신 실패처럼 Created 와 Destroyed 가 ms 간격인 경우 정상 부하에서도 발생 가능. 10초 간격 채널 health check 가 가짜 ChannelDestroyed 로 복구하는 경로(`channelhandler/health.go`)가 있어 영구 손상은 아니다 |
| ChannelCreated 보다 먼저 온 ChannelStateChange, ChannelVarset, StasisEnd (`ari_channel.go`, `ari_stasis.go`) | 의존 | 없음 | StateChange 는 `UpdateState`→`ChannelGet`, StasisEnd 는 `UpdateStasisName`→`ChannelGet` 이 NotFound. Varset 은 `buildChannelSetDataItem`(json_set 한 문장, 원자적)이나 0행이라 조용히 소실 | Up 이 소실되면 통화가 progressing 으로 가지 못해 flow 시작이 안 될 수 있다(오류는 `processEventAsteriskProxy` 가 삼켜 재시도 없음). Varset 은 소실 후 뒤늦은 Created 의 INSERT 가 기본값으로 채운다 | 기존 위험, 정상 부하 창 |
| ChannelStateChange Ringing 과 Up (`callhandler/arievent.go` `ARIChannelStateChange`→`status.go` `updateStatusRinging`, `updateStatusProgressing`) | 의존 | `IsUpdatableStatus`(읽은 `c.Status` 기준) | 아니오: `CallSetStatusRinging`, `CallSetStatusProgressing` 은 `CallUpdate`(id 조건만) | 두 이벤트가 겹치면 Up 이 쓴 progressing 을 Ringing 이 덮어쓸 수 있다(상태 역행). `Hangup` 의 `CalculateHangupReason` 이 잘못된 status 로 사유를 계산한다. 채널 `state` 열의 Up, Ringing 역행도 `answerCallBridgePeers` 의 `peer.State == Up` 판정에 영향 | 기존 위험 |
| ChannelStateChange Up 과 ChannelDestroyed (`status.go` 대 `hangup.go` `Hangup`) | 의존 | `Hangup` 의 `TMHangup` 검사, 진행 중 통화의 `CallSetHangupIfChannel` | `Hangup` 쪽은 진행 중 통화에 한해 조건부. `updateStatusProgressing` 쪽은 아니오 | 늦게 처리된 Up 이 hangup 뒤에 progressing 으로 되돌릴 수 있다(`tm_hangup` 은 남음). `ActionNext` 가 끊긴 통화에 실행될 수 있다 | 기존 위험 |
| 동시 `Hangup` (`callhandler/hangup.go` `Hangup`: `TMHangup` 읽기 후 쓰기. 호출처는 `arievent.go` 의 `ARIChannelDestroyed`, `hangup.go` 의 `hangingUpWithCause`(채널이 이미 끝난 경우), `health.go` 의 canceling, terminating 처리 세 곳. 외부 발신 가능 경로: `isRetryable`→`createFailoverChannel`→`CallSetForRouteFailover`(id 조건만 무조건 UPDATE)) | 의존 | `TMHangup` 검사(비원자). `CallSetHangupIfChannel` 의 조건은 channel_id 하나뿐이라 동시 `Hangup` 을 막지 못함 | 아니오 | (가) 실제 ChannelDestroyed 와 channel health check 가 발행한 가짜 ChannelDestroyed(`channelhandler/health.go`, 재시도 한도 초과 뒤라 드묾)가 겹치면 hangup 알림이 중복될 수 있다. (나) 드문 조합이다(`HangingUp` 의 채널 hangup 은 canceling 쓰기 뒤에 나가므로, 그 Destroyed 가 쓰기 앞 읽기와 겹치려면 무관한 실제 hangup 원인이 동시에 있어야 한다). `Hangup` 이 ringing 을 읽은 직후 `HangingUp` 이 canceling 을 쓰면 `isRetryable` 은 이미 통과했으므로 취소된 통화에 failover 채널(외부 발신)이 만들어지고 `CallSetForRouteFailover` 가 channel_id 와 dialroute 를 덮어쓴다 | **기존 위험, 비용이 걸린 경로.** 이 변경이 확률에 더하는 것은 2.2 의 증가분(정상 부하 값 이내)뿐이다. 후속 제안 |
| ActiveflowUpdated(ended)→`HangingUp` (`callhandler/event.go` `EventFMActiveflowUpdated`, `hangup.go` `hangingUpWithCause`) | 의존 | 읽은 상태가 canceling, hangup, terminating 이면 건너뜀 | 아니오: `UpdateStatus` 는 `CallUpdate` | `Hangup` 이 쓴 hangup 위에 terminating 을 덮어쓸 수 있다 | 기존 위험. 다른 발행자(flow-manager)의 이벤트이나 시작 간격 함수는 발행자와 무관하다(2.2). g 의 분포는 미확인 |
| `ActionNext` hold 가드 (`callhandler/action.go` 의 `c.ActionNextHold` 검사 후 `updateActionNextHold`) | 의존 | 읽은 `ActionNextHold` 검사 | 아니오(무조건 UPDATE) | PlaybackFinished(구독), StateChange(구독), DTMF(RPC) 등이 같은 통화에서 겹치면 둘 다 가드를 통과해 액션이 이중 실행되거나 건너뛰어진다 | 기존 위험 |
| ChannelDtmfReceived (`ari_channel.go`, `callhandler/digit.go`) | 의존 | 없음 | 아니오: 자릿수 누적이 flow-manager 의 변수 전체 Get→치환→Set(`variablehandler` 의 `SetVariable`) | 순서가 바뀌거나 자릿수가 유실되고 같은 activeflow 의 다른 변수가 덮어써질 수 있으며 `ActionNext` 가 두 번 나갈 수 있다 | 기존 위험. 입력 간격이 길어 g < D 가 드물다 |
| ChannelEnteredBridge, ChannelLeftBridge (`ari_channel.go`) | 의존 | 없음 | 브리지 `channel_ids` 의 Remove 는 `exprJSONArrayRemoveByValue`(null-safe 아님: 값이 없으면 NULL 이 되어 컬럼이 지워짐, 해당 함수 주석이 명시). Add 는 `json_array_append` | Left 가 Entered 보다 먼저 처리되거나 Left 가 중복되면 `channel_ids` 가 통째로 NULL 이 되고 이후 append 도 NULL 이다. `hangupExternalMembers`, `answerCallBridgePeers` 가 이 목록에 의존한다. 또 `ari_channel.go` 의 오류 경로는 `AstChannelHangup` 으로 살아 있는 채널을 끊는다 | 기존 위험 |
| confbridge Joined 와 Leaved (`confbridgehandler/ari_event.go`, `joined.go`, `leaved.go`) | 의존 | 없음 | 채널-통화 맵은 JSON 함수(`buildConfbridgeAddChannelCallID`, `buildConfbridgeRemoveChannelCallID`)로 원자적. 이후 `len(cb.ChannelCallIDs)` 판정은 원자 쓰기 뒤의 읽기 | 서로 다른 두 채널의 Joined 가 겹치면 "첫 채널이면 ring" 판정이 둘 다 건너뛸 수 있다 | 기존 위험 |
| 캐시 갱신 순서 (`dbhandler/call.go` `CallUpdate`→`callUpdateToCache`, `channel.go` `channelUpdate`→`channelUpdateToCache`) | 의존 | 일부 위치에서 `CallGetFromDB`(캐시 우회) | 아니오: DB 쓰기 뒤 DB 를 다시 읽어 캐시에 쓰므로 두 쓰기가 겹치면 먼저 읽은 쪽이 나중에 캐시를 써 낡은 값이 남을 수 있다 | 다음 쓰기 전까지 캐시가 낡은 값을 돌려주고 읽기 경로가 캐시를 먼저 본다 | 기존 위험 |
| RecordingStarted, RecordingFinished (`ari_recording.go`, `callhandler/db.go` 의 `UnsetRecordingID`) | 의존 | Finished 의 call 쪽 해제는 `CallUnsetRecordingIDIfMatch`(조건부) | 상태 쓰기(`RecordingSetStatus`)는 아니오, call 쪽 해제는 예 | Finished 뒤 Started 가 처리되면 recording 상태가 ended 에서 recording 으로 역행 | 기존 위험(시작과 종료가 ms 안에 오는 경우만) |
| PlaybackStarted, PlaybackFinished (`ari_playback.go`) | 의존 | Finished 는 채널 경로에서 `TMEnd`, 브리지 경로에서 `TMDelete` 검사 | 아니오: 재생 id 쓰기 | Finished 뒤 Started 가 처리되면 `playback_id` 가 남는다 | 기존 위험 |
| BridgeCreated, BridgeDestroyed (`ari_bridge.go`) | 의존 | `bridgehandler.Get` 이 `getWithTimeout` 사용, `End` 는 `BridgeEndIfOpen` 조건부 | 예(`BridgeEndIfOpen` 은 `tm_delete IS NULL` 조건) | Destroyed 가 먼저면 3초 재조회 | 기존 보정으로 충분 |
| confbridge Joined 의 동기 RPC (`confbridgehandler/joined.go` 의 `CallV1CallUpdateConfbridgeID`), 구독 경로의 자기 RPC(`callhandler/db.go` 의 `CallV1CallHealth`, `action.go` 의 `CallV1CallActionNext` 등) | 없음(순서가 아니라 용량) | 해당 없음 | 해당 없음 | 구독 워커가 call-manager 자신의 RPC 큐를 기다린다. 동시 자기 RPC 가 늘면 R 개 RPC 워커가 병목이 될 수 있다 | 3.4 의 하류 RPC 비교에 넣는다 |
| call recovery switch 와 옛 채널의 ChannelDestroyed (`callhandler/arievent.go` 의 `recoverySwitch`, `hangup.go` 의 `Hangup`) | 의존 | 양쪽이 조건부 UPDATE | 예: `CallSetChannelIDAndBridgeIDIfOwned`(status=progressing 과 channel_id 조건), 진행 중 통화의 `CallSetHangupIfChannel` | 순서가 뒤바뀌어도 둘 중 하나만 성공하므로 안전 | 역전에도 안전한 경로(비교 기준) |
| ContactStatusChange (`ari_contact.go`) | 없음 | 해당 없음 | 해당 없음 | RPC 만 호출 | 해당 없음 |
| customer deleted, frozen, activeflow updated, container died (`subscribehandler/*.go`) | 없음 | 해당 없음 | 멱등성은 각 핸들러의 목록 조회 후 처리 | 같은 고객의 이벤트가 겹쳐도 `Delete`, `HangingUp` 이 이미 처리된 상태를 읽어 건너뜀 | 해당 없음. 한 이벤트가 한 번에 최대 1000 통화(`callhandler/event.go` 의 `h.List(ctx, 1000, ...)`)를 순차 처리하는 장시간 핸들러이며, 컨테이너 사망은 `RecoveryStart` 가 채널당 고루틴을 풀어 워커 수와 무관한 DB 부하를 만든다 |

처리 대상 ARI 이벤트 16종(`subscribehandler/asterisk_proxy.go` 의 `mapProcess`)과 토픽 구독 이벤트 4종(`topicPatterns`)은 위 표가 모두 다룬다. `mapProcess` 에 없는 ARI 이벤트(`ChannelHangupRequest`, `PeerStatusChange`, `PlaybackContinuing`, `RecordingFailed` 등)는 `processEventAsteriskProxy` 가 `ari.Parse` 와 `promARIEventTotal` 만 거쳐 반환하며 순서 위험이 없다.

### 2.4 결론과 멈춤 조건 판정

- 이 변경이 만드는 새 순서 위험 종류는 없다. 표의 모든 경로(상태 역행, 끊긴 뒤 되돌림, Destroyed 선행의 hangup 누락, 외부 발신 이중 생성 가능성, 캐시 역전)는 N=20 이고 복수 인스턴스인 현재에도 정상 부하의 창(g < D)에서 같은 형태로 발생 가능하다. 이 변경이 더하는 것은 2.2 의 증가분(과부하에서 정상 부하의 겹침 수준으로 돌아가는 것이며, D 가 N 과 무관하다는 전제에서 정상 부하의 값을 넘지 않음), 배포 때 재전달 배치 크기(N 에 비례), N 증가로 인한 D 증가분(미확인)이다.
- 판정: "워커 상향만으로는 안전하지 않다"로 보지 않고 진행한다. 다만 근거가 모델(2.2)이고 g 분포를 측정하지 못했으므로 확정이 아니다. 배포 뒤 측정에서 상태 역행(통화 상태와 `tm_hangup` 불일치), 외부 발신 이중 생성(failover 채널 수), 배포 직후의 상태 불일치를 확인하는 것을 4.4 에 넣는다.
- 후속 제안(이 변경에는 포함하지 않음): (1) 통화 상태 쓰기를 `WHERE status IN (허용 이전 상태)` 조건부 UPDATE 로 바꿔 가드를 원자적으로 만든다. (2) `channelhandler.Delete` 와 `UpdateState` 에 Created 선행 보정(재조회)을 넣는다. (3) `buildBridgeRemoveChannelID` 를 null-safe 형태(`exprJSONArrayRemoveByValueIfPresent`)로 바꾼다. (4) 동시 `Hangup` 의 failover 이중 생성을 조건부 쓰기로 막는다. 모두 별도 설계가 필요한 범위 밖 일감이다. 채널 키 기반 직렬화는 범위 확대이며 이 변경의 대안이 아니다.

## 3. 디자인 (결정과 근거)

기호: N = 인스턴스당 구독 워커, R = 인스턴스당 RPC 워커(현재 10), I = 인스턴스 수, MaxOpen = 인스턴스당 DB 풀 상한(현재 48), B = 워커 밖에서 DB 를 쓰며 call 행 잠금에 걸릴 수 있는 고루틴 수, s = 워커당 이벤트 서비스 시간, D = e1 의 처리 시간(2.2), I1 = 구독 핸들러 처리 시간(`subscribe_event_process_time`, 2.2 의 s 와 같은 양).

### 3.1 선택 요약

| 항목 | 선택 | 기각한 대안 |
|---|---|---|
| 구독 워커 수 N | 20 에서 **24** 로. 이름 있는 상수 `subscribehandler.ConsumerWorkers`. `rabbitmqhandler` 는 바꾸지 않으므로 prefetch(Qos)도 같이 24 가 된다 | 20 유지(적체 해소 능력 없음), 28(워커만의 풀 대기 없음 조건 `N + 2R <= MaxOpen` 이 여유 0, 3.3), 30 이상(그 조건 위반), 채널 키 기반 직렬화(범위 확대) |
| MaxOpenConns | **48 유지** | 상향(두 인스턴스 합이 서버 한도 쪽 위험, 별도 결정이 필요하므로 이 변경에서 하지 않음) |
| MaxIdleConns | 32 에서 **36** 으로 (`N + R + 2`) | 32 유지(워커 동시성 `N + R = 34` 를 덮지 못해 1785 설계의 '유휴 상한이 워커 동시성을 덮는다' 전제를 철회해야 함), 40 이상(부하 뒤 서버 연결 점유 증가) |
| ConnMaxLifetime, ConnMaxIdleTime | 유지(30분, 10분) | 해당 없음 |
| 풀 지표 | call-manager 의 `cmd/call-manager/main.go` 에서 `ConnectWithPool` 직후 `registerDBStats(prometheus.DefaultRegisterer, sqlDB)` 를 한 번 호출. 이 함수는 `reg.MustRegister(collectors.NewDBStatsCollector(db, "call-manager"))` 를 한다 | 공용 `databasehandler` 에 등록 도우미를 넣는 방식(3개 이상 서비스가 쓰기 전에는 공용에 두지 않는 규칙에 걸리고 여러 서비스에 번지는 변경), 지표 없이 진행 |
| 설정 키, 환경변수 | 추가하지 않음(코드 상수) | 환경변수로 값을 받는 방식 |
| 불변식 강제 | `cmd/call-manager` 시험이 `subscribehandler.ConsumerWorkers + 2 x listenhandler.ConsumerWorkers <= databasePool.MaxOpenConns` 와 `databasePool.MaxIdleConns == ConsumerWorkers + listenhandler.ConsumerWorkers + 2` 를 확인. 이를 위해 `listenhandler` 의 소비 워커 리터럴 10 을 같은 값의 이름 있는 상수로 바꾼다(값 변경 없음, RPC 워커 수 조정이 아니라 이름 부여). 두 패키지의 시험이 각각 `ConsumeMessage`, `ConsumeRPC` 의 워커 수 인자가 그 상수임을 모의 기대값(상수는 타입 없는 정수 상수여야 gomock 의 `int` 인자와 맞는다)으로 고정한다. 상수 값 자체(24, 36)는 `pool_test.go` 의 리터럴 방식처럼 별도 시험이 리터럴로 고정하며, 이 시험이 '24 로 올린다'는 변경 의도를 고정한다(부등식 시험만으로는 N=26 같은 값이 통과한다). 영향받는 기존 시험은 4.2 에 목록으로 둔다 | 시험에 값을 복제(값이 따로 바뀌어도 시험이 모름), 리터럴 유지 |

이 시험은 3.2 의 첫째 기준(`N + 2R <= MaxOpen`)과 유휴 상한만 강제한다. 둘째 기준(순환 불발, 워커 밖 고루틴 수 B)은 코드로 강제할 수 없다.

### 3.2 DB 풀 재산정

**구독 워커의 풀 사용.** 워커는 한 시점에 연결을 최대 1개 잡는다(문장 단위 실행, 트랜잭션 없음, 1.2). 대기 중인 재조회(`getWithTimeout`)는 워커가 `select` 로 기다리는 동안 별도 고루틴이 조회하므로 대기 워커당 연결은 여전히 1개를 넘지 않는다. 3초 재조회가 잡는 시간은 워커의 시간이지 연결을 점유하는 시간이 아니다(조회 문장 동안만 연결 사용, 150ms 간격). 구독 경로는 `CallTXStart` 를 직접 열지 않는다(1.1 #7). 따라서 구독 워커 몫은 N 이다.

**RPC 의 트랜잭션 보유자.** 보유자는 트랜잭션 연결 1개를 잡고, 두 번째 연결로 `callUpdateToCache`(`callGetFromDB`)와 `CallSetMasterCallID` 를 실행한다. 보유자는 RPC 워커 안에서만 생기므로 최대 R 명이다(구독 처리가 만든 RPC 를 거치는 간접 경로도 같다).

**기준 두 개와 값.**

| 기준 | 식 | N=24, R=10 | N=28 | N=20(현재) |
|---|---|---|---|---|
| (1) 워커만으로 풀 대기가 생기지 않는 조건(동시 사용 최악: 구독 N, 보유자 R 명이 모두 두 번째 연결 문장 실행 중) | `N + 2R <= MaxOpen` | 44 <= 48 (여유 4) | 48 <= 48 (여유 0) | 40 <= 48 (여유 8) |
| (2) 행 잠금 대기 순환이 생기지 않는 조건(보유자 R 명이 모두 두 번째 연결을 기다리고, 구독 N 명이 보유자의 행 잠금에 걸리고, 풀을 더 채울 수 있는 워커 밖 B 개가 있어도 빈 연결 1개가 남음) | `B <= MaxOpen - (N + R) - 1` | B <= 13 | B <= 9 | B <= 17 |

(2) 에서 순환이 생길 수 있는 경우는 `B >= MaxOpen - (N + R)` 일 때다(N=24 이면 B >= 14).

해석:
- 안전을 결정하는 기준은 (2)이고 (1)은 대기를 만들지 않는 편의 기준이다(풀 대기는 오류가 아니라 호출 ctx 가 끝날 때까지 기다린다. `processEvent` 의 ctx 는 `Background` 라 상한이 없다). 두 기준의 상한은 서로 다르다((2)만 보면 N <= 37 - B). N 은 MaxOpen 을 올릴 수 없다는 제약에서 여유를 완충으로 남기려고 (1)을 만족하면서 여유가 있는 값으로 골랐다. 즉 24 는 "안전하다고 도출된 가장 큰 값"이 아니라 능력 증가(3.3)와 기준 (1)의 풀 여유를 맞바꾼 값이다.
- 워커만으로는 두 기준 모두 만족한다. 워커만으로 풀이 가득 차 순환이 생길 수는 없다(동시 사용 `N + R = 34 < 48`).
- 순환이 성립하려면 풀의 모든 연결이 영구 대기 상태여야 한다: 보유자 R 명이 두 번째 연결을 기다리고, 구독 N 명이 보유자의 행 잠금에서 기다리고, 워커 밖의 쓰기 고루틴 B 개가 같은 행 잠금에서 기다려 `R + N + B >= MaxOpen` 이 되어야 한다(N=24 이면 B >= 14). 워커 밖에서 DB 를 쓰는 고루틴은 `go func`/`go h.` 지점(`pkg` 아래 비시험 코드 약 30곳)을 읽어 다음으로 분류했다(정적 확인, 미측정, 놓친 고루틴이 있을 수 있어 '미확인'). 1.2 의 열거는 이 분류를 가리킨다.
  - (가) call 행에 쓰는 것(B 의 후보, 개수 상한 없음): `listenhandler/v1_calls.go` 의 `HealthCheck`(쓰기는 재시도 한도를 넘어 `healthHangup` 으로 가는 경로에 한함)와 `ActionNext` 고루틴, `callhandler/media_stream.go` 의 `runMediaStreamPush`(`ActionExecute` 로 시작해 `AddExternalMediaID` 로 call 행에 JSON 쓰기. `ActionNext` 는 구독 워커가 직접 부르는 경로(`arievent.go`, `status.go`)와 RPC 의 `ActionNext` 고루틴 경로 둘 다에서 도달), `pushringhandler` 의 `goAsync` 가 띄우는 `sendIncoming`(`Start` 는 RPC 로 도달, 실패 시 `hangupCall` 이 `callHandler.HangingUp` 으로 call 행을 씀). 이 고루틴의 원천은 RPC 도착 또는 구독 처리 둘 다이며 개수의 상한은 N 이 아니라 요청 또는 이벤트 도착률이다. N 상향은 처리율이 도착률에 이를 때까지만 구독 쪽 원천의 발생률을 올린다.
  - (나) DB 를 쓰나 call 행은 아닌 것(풀 점유와 대기만 늘림, B 에 들지 않음): `groupcallhandler` 의 고루틴(실패 경로에서 `HangupGroupcall`, `HangupCall` 이 groupcall 행을 `DecreaseGroupcallCount`, `DecreaseCallCount` 로 쓰고 일부는 `startWithDestination` 을 직접 부름), `callhandler/recovery.go` 의 `RecoveryStart` 가 푸는 채널당 고루틴(`recoveryRun` 은 통화를 읽고 Redis claim 을 잡고 Homer 를 조회한 뒤 채널을 만든다. call 행의 조건부 UPDATE 는 이후 `recoverySwitch`, 즉 구독 워커에서 일어난다).
  - (다) 읽기만 하는 것: `channelhandler`, `bridgehandler` 의 재조회와 후속 조회 고루틴(채널, 브리지 테이블).
  - (라) RPC 만 발행하고 DB 는 RPC 워커 안에서 쓰는 것: `confbridgehandler/leaved.go`, `callhandler/hangup.go` 의 groupcall hangup 고루틴, `pushringhandler` 의 나머지 `goAsync` 사용처(`close.go`, `gate.go` 의 `sendCancel`)와 `start.go` 의 `sipRegistered` 고루틴(push RPC 와 읽기).
  - (마) DB 접근이 없는 것: `streamrelay`(`pkg/streamrelay` 비시험 코드에 `db`, `dbhandler` 참조 없음), `recordinghandler/db.go` 의 `deleteRecordingFiles`(파일 정리, storage RPC 만).
  같은 마스터 통화 행에 (가)가 14개 이상 동시에 몰리려면 한 통화에 대한 RPC, 미디어 스트림, 푸시 링 이벤트의 폭주가 필요하며 현실적 최악이지만 낮은 확률이다.
- 읽기와 쓰기를 구분한다. InnoDB 의 일반 SELECT 는 행 잠금을 기다리지 않으므로 `getWithTimeout` 같은 읽기 고루틴은 풀을 점유할 뿐 순환의 B 에 들지 않는다. 존재하지 않는 id 에 대한 `CallTXStart` 는 즉시 롤백하며 두 번째 연결을 쓰지 않으므로 순환을 만들지 못한다. 보유자는 `BeginTx` 가 `FOR UPDATE` 보다 먼저 연결을 잡으므로 보유자 연결 1개가 항상 있다(R 항의 근거).
- 이 순환은 '행 잠금 + 풀 대기'다. 서버의 교착 감지는 풀 대기를 보지 못하므로 서버의 행 잠금 대기 제한으로만 풀릴 수 있다. 그 제한값은 확인하지 못했다(미확인). 이때 실패한 UPDATE 는 `processEventRun` 이 오류를 삼켜 이벤트가 소실된다.
- 현재 값 N=20 에서 순환 여유는 B <= 17 이다. 상향 24 는 이를 B <= 13 으로 줄이고 여유(기준 1)를 8 에서 4 로 줄인다. 이것이 상향의 대가이며 3.1 에서 풀 상한을 올리지 않는 선택과 맞바꾼 것이다. 풀 대기 지표(3.5)가 대기를 보이면 값을 되돌린다(3.6).

**서버 연결 한도에 주는 영향.** 풀 상한 MaxOpen 을 올리지 않으므로 인스턴스 합의 연결 상한은 `I x 48` 로 VOIP-1785 설계와 같다. 이 변경이 바꾸는 것은 (가) 부하 뒤 유휴 보유분과 (나) 부하 중 사용 피크 추정이다. 둘 다 서버 한도 대비 비율이 아니라 코드 상수의 식으로만 적는다(서버 한도의 실제 값은 이 문서에 쓰지 않는다).

| 항목 | N=20(VOIP-1785 시점) | N=24(이 변경) |
|---|---|---|
| 부하 뒤 10분 동안의 유휴 보유분 `I x MaxIdle` | `I x 32` | `I x 36` (+12.5 %) |
| 부하 중 피크 추정 `I x (N + 2R)` (보유자 R 명이 모두 두 번째 연결 문장을 실행하는 최악) | `I x 40` | `I x 44` (+10 %) |
| 풀 상한 `I x MaxOpen` | `I x 48` | `I x 48` (변화 없음) |

두 항목의 증가는 인스턴스 수와 무관하게 같은 비율(약 10 %대)이며, 풀 상한이 같으므로 서버가 받는 연결의 절대 상한은 늘지 않는다. 서버 한도 대비 여유는 이 문서에서 평가하지 않았고 확인하지 못했다(배포 전 별도 확인 사항). 피크 추정은 최악 가정(보유자 R 명이 동시에 두 번째 연결 사용)이며 현실의 평균 피크는 이보다 낮을 수 있으나 이 추정은 워커 밖 고루틴 B 가 쓰는 연결을 제외한 값이므로 하한이다. 서버가 한도 때문에 연결을 거절하면(`Too many connections`) 3.6 의 되돌림 신호이다. 서버 한도의 실제 값은 확인하지 못했다.

**MaxIdle 36 근거.** 1785 설계는 유휴 상한을 구독 워커 + RPC 워커 + 여유 2 로 잡아 부하 중 연결을 닫고 다시 여는 빈도를 줄이려 했다(풀 기본값이 임시 포트 고갈의 원인이라는 가설이 근거였고 아직 미검증이다). 이 전제를 유지해 N + R + 2 = 36 으로 올린다. 실제 동시 사용 연결 수는 워커 수보다 작을 수 있으나(연결은 문장 동안만 쓰임) 이를 측정으로 확인하지 못했으므로 기존 전제를 따르는 쪽이 보수적이다. 코드 주석(`main.go` 의 `databasePool`)도 같은 커밋에서 같은 문장으로 유지한다.

**MaxOpen 을 올리는 안과 비교.** MaxOpen 을 64 로 올리면 N 을 더 키울 수 있으나, 풀 상한 합 `I x 64` 가 `I x 48` 의 약 1.33배가 되어 서버 한도에 더 가까워진다. MaxOpen 을 올리는 결론은 서버 한도에 걸리는 별도 결정이므로 이 변경에서 선택하지 않는다. 필요해지면 3.6 의 트리거로 올린다.

### 3.3 워커 수 24 의 근거와 CPU

- 능력은 총 워커 수에 비례한다(`I x N / s`). 20 에서 24 로 1.2배다. 적체의 증가율이 처리율에 비해 작은 부하에서는(활용률 ρ 가 1 을 약간 넘는 상태로 추정, 미확인) 1.2배는 적체 해소 방향에 충분할 수 있다. 측정은 이 변경 밖이다.
- 28 이 아니라 24 를 택한 이유: 28 은 기준 (1)의 여유가 0 이고 (2)의 B 예산이 9 로 줄며, MaxOpen 을 올릴 수 없으므로 여유가 유일한 완충인데 28 이 24 보다 낫다는 측정 증거가 없다. 24 로 모자라면 풀 지표를 보고 다음 단계(3.6)로 간다.
- 처리 시간 D 는 부하에서 늘어난다(I1 이 부하에 따라 증가한 관측). 원인이 CPU 경합이면 워커를 늘려도 총 처리량이 비례하지 않고 D 가 더 늘 수 있다(미확인). 이 경우 적체가 줄지 않으며 DBStats 와 I1, 호스트 CPU 를 함께 보고 판단한다. 이 변경은 CPU 경합의 크기를 측정하지 못했다.
- 값을 크게 잡지 않는 이유: 과도한 값은 DB 풀과 서버 연결 한도를 함께 키우고 순서 위험의 D 증가분(2.2)도 키운다.

### 3.4 하류 RPC 와 자기 RPC 의 용량 비교

- 구독 처리의 동기 호출 대상은 flow-manager(`FlowV1ActiveflowGetNextAction` 등), asterisk-proxy(`Ast*`, 채널과 브리지 제어. 구독 경로에서 가장 자주 부르는 호출), call-manager 자신, 그 밖에 billing, customer, registrar, route, number, agent, storage, tts 등이다. 소비 능력은 대상 서비스의 RPC 워커 수 x 인스턴스 수이며 flow-manager 와 asterisk-proxy 는 인스턴스당 10 이다. 구독 워커 총수 `I x N`(20 → 24)이 이미 이들보다 많았고 상향은 그 비를 키운다(N/R: 2 에서 2.4). 병목이 하류 RPC 워커로 옮겨갈 가능성이 있다. 그 정도는 구독 이벤트 중 해당 RPC 를 부르는 비율과 RPC 처리 시간에 달렸으며 정적으로 알 수 없다(미확인). 하류 RPC 워커 조정은 이 변경 범위 밖이므로 위험으로 기록하고 4.4 의 지표로 넘긴다. 구독 큐의 적체는 RPC 를 부르지 않는 이벤트에서도 생기므로 하류 조정 없이는 효과가 없다고 결론낼 정적 근거는 없다.
- 호출 중 일부는 받는 쪽이 고루틴으로 넘기고 즉시 응답한다(`listenhandler/v1_calls.go` 의 `HealthCheck`, `ActionNext` 처리). 이 호출은 RPC 워커를 짧게 점유한다. 반면 응답을 만들어야 하는 호출(`CallV1CallUpdateConfbridgeID` 등)은 처리 시간만큼 점유한다. 둘을 구분해 본다.
- 하류 처리의 영향: call-manager 가 발행하는 이벤트는 flow-manager 의 구독 소비자(워커 10)와 billing 등이 받는다. 구독 처리 속도가 올라 call-manager 의 발행률이 오르면 그 소비자들에도 부하가 간다(구독 큐 이전 지연이 이동할 수 있다). 이 항도 위험으로 기록하고 4.4 의 지표로 본다.
- DB 풀 밖의 자원도 같이 본다. Redis 클라이언트 풀(`pkg/cachehandler` 의 `PoolSize` 는 지정하지 않아 기본값, 기본값은 CPU 수에 비례하며 확인하지 못했다)은 구독 워커 N 과 RPC 워커 R 이 함께 쓰므로 워커 증가 때 풀 대기가 생길 수 있다(미확인 위험, 측정으로 확인).
- 동시 RPC 가 늘면 `requesthandler` 의 RPC 채널 발행 잠금(`rabbitmqhandler/rpc_channel.go`, 용량 1)에서 대기가 늘 수 있다. 이 대기는 응답 대기 전에 풀리므로 발행 직렬화 지연(`rabbitmqhandler_rpc_publish_lock_wait_seconds`)과 응답 포함 지연(`rabbitmqhandler_rpc_duration_seconds`)을 나눠 본다.

### 3.5 풀 지표 포함 여부

포함한다. 근거: (1) 이 변경은 풀 여유를 줄이는 방향으로 값을 옮기므로 대기와 사용 중 연결을 직접 보는 수단이 있어야 한다. 1785 설계는 이 지표를 "실측 신호가 생기면 설계"로 미뤘고, 이 변경이 그 신호를 만든다. (2) `database/sql` 의 `DBStats` 를 `collectors.NewDBStatsCollector` 로 노출하는 것은 이미 쓰는 `prometheus` 기본 레지스트리(`prometheus.MustRegister`, `initProm` 의 `promhttp.Handler`)와 같은 방식이며 모듈에 `prometheus/client_golang` 이 이미 있다(`collectors` 하위 패키지는 같은 모듈이므로 새 의존성이 없음을 `go mod tidy` 로 확정한다). (3) call-manager 한 서비스만 바꾸므로 공용 코드와 다른 서비스 배포를 건드리지 않는다. 노출 지표는 `client_golang` v1.23.2 의 `dbstats_collector.go` 로 확인했다: `go_sql_max_open_connections`, `go_sql_open_connections`, `go_sql_in_use_connections`, `go_sql_idle_connections`, `go_sql_wait_count_total`, `go_sql_wait_duration_seconds_total`, `go_sql_max_idle_closed_total`, `go_sql_max_idle_time_closed_total`, `go_sql_max_lifetime_closed_total`. 상수 레이블 `db_name` 의 값은 `call-manager` 이다. 등록은 `runCommand` 에서 `ConnectWithPool` 직후 한 번만 하므로 `MustRegister` 중복 등록 panic 은 없다(`run` 함수는 `sqlDB` 만 받고 등록하지 않는다). 서비스 문서 동기화 대상인 `docs/operations.md` 의 지표 설명을 같은 커밋에서 갱신한다. 등록은 작은 함수 `registerDBStats(reg prometheus.Registerer, db *sql.DB)` 로 분리해 시험용 레지스트리로 시험한다(`runCommand` 자체는 DB 연결이 필요해 시험하지 않으며, `runCommand` 가 이 함수를 부르는지는 코드 리뷰와 빌드로만 확인하는 한계를 4절에 기록한다).

### 3.6 되돌림과 트리거

- 되돌림: `subscribehandler.ConsumerWorkers` 를 20 으로, MaxIdleConns 를 32 로 되돌리는 커밋을 배포한다. 지표 등록 한 줄은 유지해도 된다. 데이터와 스키마 변경은 없다.
- 되돌림 신호: 풀 대기 횟수가 지속적으로 증가, 구독 큐 적체가 줄지 않음, 호출자 RPC 타임아웃 증가, I1 증가, 상태 역행과 외부 발신 이중 생성 증가(2.4), `Too many connections` 오류.
- 다음 단계 트리거(이 변경에서 하지 않음): 지표가 풀 대기를 지속적으로 보이면 MaxOpen 상향을 별도 결정으로 올린다. 하류 RPC 적체가 보이면 해당 서비스의 RPC 워커 조정을 별도 일감으로 다룬다. 상태 역행이 측정되면 2.4 의 후속 제안 (1) 을 설계한다. 24 로 적체가 해소되지 않고 풀 여유가 남아 있어도 N 을 더 올리려면 `N + 2R <= MaxOpen`(기준 1) 때문에 MaxOpen 상향(별도 결정)이 함께 필요하다. 지표를 보고 지속적인 풀 대기, 구독 큐 적체 잔존, 호출자 RPC 타임아웃 증가를 각각 정상 구간 대비 상대 증가로 판단한다(절대 임계는 측정 뒤 정한다).

## 4. 설계 (구현 계획과 검증)

### 4.1 변경 파일

| 파일 | 변경 |
|---|---|
| `pkg/subscribehandler/main.go` | `const ConsumerWorkers = 24`(타입 없는 상수, 주석에 풀 불변식 `ConsumerWorkers + 2 x listenhandler.ConsumerWorkers <= MaxOpenConns` 와 prefetch 가 같은 값이 되는 점을 적음). `ConsumeMessage(..., 20, ...)` 의 리터럴을 이 상수로 교체 |
| `pkg/listenhandler/main.go` | `const ConsumerWorkers = 10`(값 변경 없음, RPC 워커 수 조정이 아니라 이름 부여). `ConsumeRPC(..., 10, ...)` 의 리터럴을 이 상수로 교체 |
| `cmd/call-manager/main.go` | `databasePool.MaxIdleConns` 32 → 36 과 주석 갱신(`N + R + 2`), `registerDBStats(reg prometheus.Registerer, db *sql.DB)` 추가, `runCommand` 에서 `ConnectWithPool` 직후 `registerDBStats(prometheus.DefaultRegisterer, sqlDB)` 호출 |
| `docs/operations.md` | 기존 "Shared channel reuse metrics" 절처럼 별도 소절 "DB pool metrics" 를 추가한다. `go_sql_*` 는 `call_manager_` 접두사가 없고('모든 지표는 접두사' 문장과 충돌하지 않도록 소절과 해당 문장에 명시), 상수 레이블 `db_name="call-manager"` 를 갖는다. 풀 값(MaxOpen, MaxIdle)과 구독 워커 수 설명, 워커 점유 설명에 워커 수 상수를 가리키는 문장을 더한다 |
| `docs/architecture.md` | `pkg/listenhandler/main.go` 규칙에 대응해 routing 절의 소비 서술에 RPC 소비 워커 수 상수 `listenhandler.ConsumerWorkers`(값 변경 없음) 한 문장을 추가하고, 구독 이벤트 소비 서술에 소비 워커 수 상수 `ConsumerWorkers` 와 prefetch 가 같은 값이라는 한 문장을 추가한다(`scripts/check-service-docs.sh` 의 `cmd/*/main.go`, `pkg/subscribehandler/main.go` 규칙) |
| `docs/plans/2026-12-15-voip-1788-...-design.md` | 이 문서 |
| `cmd/call-manager/dbstats_test.go`, `pkg/subscribehandler/consumer_workers_test.go`, `pkg/listenhandler/consumer_workers_test.go` | 새 시험 파일(4.2) |

RST 문서(`bin-api-manager/docsdev`)는 사용자에게 보이는 변경이 아니므로 갱신하지 않고, 스키마와 마이그레이션 변경은 없다.

바꾸지 않는 것: `bin-common-handler`(prefetch 가 워커 수를 따르는 동작 포함), RPC 워커 수 값, `processEventRun`, 풀의 MaxOpen·수명·유휴 시간, 새 설정 키와 환경변수.

### 4.2 시험 계획

영향받는 기존 시험(리터럴을 상수로 바꾸고 값이 바뀌는 곳은 갱신):

| 파일(시험 함수) | 내용 | 변경 |
|---|---|---|
| `pkg/subscribehandler/main_cov2_test.go`(`Test_Run_cov2_consumeError`), `main_cov_test.go`(`Test_Run_cov`), `main_test.go` | `ConsumeMessage` 모의 기대값의 워커 수 20 | `ConsumerWorkers` 상수로 교체 |
| `pkg/listenhandler/main_cov2_test.go`, `v1_outbound_configs_errors_test.go` | `ConsumeRPC` 모의 기대값의 10 | `ConsumerWorkers` 상수로 교체 |
| `cmd/call-manager/main_test.go`(`runRequestListen` 시험) | `ConsumeRPC` 모의 기대값의 10 | `listenhandler.ConsumerWorkers` 로 교체 |
| `cmd/call-manager/pool_test.go`(`Test_databasePool`) | 풀 값 리터럴 48, 32 | 32 → 36 |

새 시험:
1. `subscribehandler` 의 `Test_ConsumerWorkers`: 상수 값이 리터럴 24 임을 고정(변경 의도를 고정). `listenhandler` 의 같은 시험은 리터럴 10(값 변경 없음을 고정).
2. `cmd/call-manager` 의 풀 불변식 시험: `subscribehandler.ConsumerWorkers + 2 x listenhandler.ConsumerWorkers <= databasePool.MaxOpenConns`, `databasePool.MaxIdleConns == subscribehandler.ConsumerWorkers + listenhandler.ConsumerWorkers + 2`.
3. `cmd/call-manager` 의 `Test_registerDBStats`(import `github.com/DATA-DOG/go-sqlmock`, `github.com/prometheus/client_golang/prometheus`, 필요 시 `prometheus/testutil`. `sqlmock.New()` 직후 `defer` 로 `mock.ExpectClose()` 를 걸고 `db.Close()`. `prometheus.DefaultRegisterer` 는 쓰지 않는다): 시험용 `prometheus.NewRegistry()` 와 `go-sqlmock`(이미 `go.mod` 에 있는 시험 의존성, `sql.Open` 은 연결 없이 `Stats()` 가 동작)으로 만든 `*sql.DB` 에 `SetMaxOpenConns(k)` 를 준 뒤 `registerDBStats` 를 부르고, `Gather` 결과에서 `go_sql_max_open_connections` 의 값이 k 이고 `go_sql_` 계열 9개 지표가 모두 있으며 상수 레이블 `db_name="call-manager"` 가 붙었음을 확인한다. 이로써 '그 db 를 수집한다'가 고정된다. 같은 레지스트리에 두 번 부르는 경우는 확인 대상이 아니다(`runCommand` 에서 한 번만 호출).

시험 한계: (1) `listenhandler` 는 리터럴 10 과 상수 10 이 같은 값이라 어떤 시험도 '상수를 참조하는지'를 구별하지 못한다(값 고정만 보장). (2) 호출 인자 변이(c)는 시험마다 실패 방식이 다르다: `ConsumeMessage` 는 `go func` 안에서 불리므로 인자 불일치 시 gomock 이 비시험 고루틴에서 실패를 내며, `main_cov_test.go` 는 `wg.Wait()` 에 막혀 깔끔한 실패 없이 시간 초과로 갈 수 있고 `main_test.go` 는 `AnyTimes` 에 동기화가 없어 신뢰할 수 없다. 그래서 인자 변이는 `Test_ConsumerWorkers` 와 5초 hook 을 쓰는 `main_cov2_test.go`, `cmd/call-manager/main_test.go`(`runRequestListen` 시험) 가 잡는다. 변이 확인 때 시험별 실패 방식을 기록한다.

RED 확인(구현 전, scratch 복사본에서): 상수와 함수가 없으면 컴파일 오류로 실패한다. 구현 뒤 변이 확인: (a) `ConsumerWorkers` 를 26 으로, (b) `MaxIdleConns` 를 32 로, (c) 호출 인자를 리터럴 20 으로 되돌림(subscribehandler 한정), (d) `registerDBStats` 의 `MustRegister` 를 지우거나, `db_name` 레이블을 다른 문자열로 바꾸거나, 다른 db 를 수집기에 넘김, 각각 해당 시험이 실패해야 한다.

### 4.3 검증 절차

구현 worktree 의 `bin-call-manager` 에서 루트 CLAUDE.md 의 순서대로 실행한다: `go mod tidy`, `go mod vendor`, `go generate ./...`, `go test ./...`, `golangci-lint run -v --timeout 5m`. 추가로 `go test -race ./...` 를 통과시킨다. `go mod tidy` 뒤 `git diff go.mod go.sum` 이 비어 있어야 한다(`prometheus/client_golang` 의 `collectors` 하위 패키지는 같은 모듈이며 `go list -deps` 로 이미 풀린다). `vendor/` 는 커밋하지 않는다. 또한 `git fetch origin main` 뒤 충돌을 확인한다.

### 4.4 배포 뒤 측정 지표 (이 변경에서는 측정하지 않음)

- 효과 지표: 구독 큐의 ready 와 unacked(unacked 의 새 상한은 인스턴스당 `ConsumerWorkers`), 구독 핸들러 처리 시간(`call_manager_subscribe_event_process_time`, `call_manager_ari_event_listen_process_time`), 요청 지연 분포.
- 풀 지표: `go_sql_in_use_connections`, `go_sql_open_connections`, `go_sql_wait_count_total`, `go_sql_wait_duration_seconds_total`(대기 횟수와 시간), `go_sql_max_idle_closed_total`(유휴 부족으로 닫힌 수, 새 연결 생성 빈도), 서버 쪽 연결 수.
- 하류와 자기 RPC: call-manager 와 flow-manager, asterisk-proxy 의 RPC 큐 ready 와 unacked, `rabbitmqhandler_rpc_duration_seconds`(응답 대기 포함)와 `rabbitmqhandler_rpc_publish_lock_wait_seconds`(발행 직렬화 대기만), `rabbitmqhandler_rpc_error_total`, `rabbitmqhandler_rpc_aborted_total`, RPC 타임아웃 수, `rabbitmqhandler_publisher_*`, 양쪽 서비스의 `rabbitmqhandler_replier_*`. call-manager 는 `WithChannelReuse`(`cmd/call-manager/main.go`)로 이벤트 발행은 publisher 채널 하나, RPC 요청은 RPC 채널 하나(direct reply-to)를 쓰며 RPC 채널의 발행은 용량 1 의 세마포어로 직렬화된다(`rabbitmqhandler/rpc_channel.go`, 응답 대기 전에 놓음). 두 지점 모두 프로세스 안 직렬화 지점이다.
- 순서 위험의 변화: 통화 상태와 `tm_hangup` 이 맞지 않는 통화 수, route failover 채널 수(외부 발신 이중 생성), 배포 직후의 상태 불일치.
- 합격선: 같은 부하에서 구독 큐 적체가 해소되고 지연 분포가 이전 측정보다 낮으며 정해 둔 판정 기준 이하일 것(구체 수치는 이 문서에 쓰지 않는다). 합격하지 못하면 3.6 의 트리거로 간다.

### 4.5 한계와 확인하지 못한 것

- `runCommand` 가 `registerDBStats` 와 `ConnectWithPool` 을 실제로 호출하는지는 시험하지 못한다(`runCommand` 는 DB 와 RabbitMQ 연결이 필요). 코드 리뷰와 빌드로만 확인한다.
- 순환 불발의 둘째 기준(B)은 코드로 강제하지 못하고 3.2 의 정적 분류에 의존한다.
- 24 로 적체가 해소되는지, CPU 경합으로 D 가 늘어 효과가 없는지는 배포 뒤 측정으로만 안다.
- 서버의 행 잠금 대기 제한값과 서버 연결 한도의 현재 실제 값, 그리고 이 변경 뒤의 서버 한도 대비 여유는 확인하지 못했다(이 변경은 서버 설정을 바꾸지 않으며 배포 전 별도 확인 사항이다).
- 이 변경은 call-manager 의 코드와 문서만 바꾼다.
