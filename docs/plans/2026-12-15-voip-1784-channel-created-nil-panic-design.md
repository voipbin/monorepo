# VOIP-1784 call-manager ChannelCreated nil panic

## 1. 티켓 검토 (이슈 분석)

판정: 유효. `bin-call-manager/pkg/arieventhandler/ari_channel.go` 의 `EventHandlerChannelCreated` 는
`cn, err := h.channelHandler.Create(...)` 의 오류 분기에서 `cn.ID` 를 로그 인자로 씁니다.
`pkg/channelhandler/db.go` 의 `Create` 는 ChannelCreate 실패와 ChannelGet 실패 두 경로에서
`return nil, err` 이므로 `cn` 은 nil 이고 nil 역참조 panic 이 납니다. main 에서 이 줄은 바뀐 적이 없고,
같은 수정의 열린 PR 과 머지된 PR 은 없습니다. 소규모 변경입니다(소스 1줄).

## 2. 설계

- `ari_channel.go` 오류 분기의 로그 인자를 `cn.ID` 에서 `e.Channel.ID` 로 바꿉니다. 메시지에 채널 id 와 원인 err 가
  그대로 남고 반환(`return err`)은 바뀌지 않습니다. 새 설정, 플래그, 재시도는 없습니다.
- 근본 원인(Create 가 실패하는 이유)은 범위 밖입니다.
- 테스트: `Test_EventHandlerChannelCreated_createFails`. mock `Create` 가 `(nil, err)` 를 돌려줄 때 panic 없이
  같은 err 를 반환하고, 오류 로그에 이벤트의 채널 id 와 원인이 있음을 확인합니다.
  base 에서 RED(`ari_channel.go:44` nil 역참조 panic), 수정 후 GREEN.

## 3. 같은 결함 클래스 전수 확인 (bin-call-manager, 비테스트 Go 파일 전체)

범위(행 번호 기준: origin/main 42abcb519): bin-call-manager 비테스트 Go 파일 전체(arieventhandler, subscribehandler, listenhandler 와 그들이 부르는 handler 포함).
방법: Go AST 스캔(오류 분기 안의 반환값 selector 참조, `if v, err := ...; err != nil` 형태, 종료하지 않는 오류 분기),
`return nil, nil` 전수 확인 후 호출부 대조, 단일값 타입 단언 grep, `var ... map` 선언 grep.

| 대상 | 판정 |
|---|---|
| arieventhandler/ari_channel.go:44 (`cn.ID`) | 결함. 수정함 |
| arieventhandler/ari_playback.go:62 (오류 후 `cn` 사용) | 안전. 오류 분기에서 `ChannelGet` 으로 `cn` 을 다시 받고 실패하면 return |
| callhandler/action.go:232, start.go:386 | 안전. 반환값이 bool, 역참조 없음 |
| callhandler/action.go:582, outgoing_call.go:398 | 안전. nil 일 수 있는 `tmp` 를 로그 필드로만 사용 |
| callhandler/event.go:48 (`cfg`) | 안전. `cfg != nil` 검사 후 사용 |
| callhandler/outgoing_call.go:276 (`af`) | 안전. 오류 시 빈 Activeflow 로 대체 |
| outgoing_call.go:327, start.go:677, groupcallhandler/start.go:308 | 안전. 값 타입(ownerType, ownerID) |
| channelhandler/address.go:57, db.go:530 | 안전. string 값 |
| pushringhandler/gate.go:241, :253 | 안전. nil slice 순회 |
| `(nil, nil)` 반환: cachehandler.OutboundConfigGet(handler.go:356), dbhandler.outboundConfigGetBy(outbound_config.go:149) | 안전. 호출 체인 outboundconfighandler.GetByCustomerID 가 `c == nil` 을 처리하고(outbound_config.go:59), 그 반환값의 호출부는 callhandler/event.go:48(`cfg != nil`)와 outgoing_call.go:223(embedCodecs 와 ValidateDestination 가 `config == nil` 허용) |
| `(nil, nil)` 반환: dbhandler.OutboundConfigGetByID (같은 outboundConfigGetBy) | 안전. outboundconfighandler 의 Delete, GetByID, Update 가 `== nil` 을 NotFound 로 처리. Update 는 OutboundConfigUpdate 가 (nil, nil) 을 돌려줄 수 있으나 `c != nil` 검사 후 사용하고, listenhandler/v1_outbound_configs.go:199 이후 `ConvertWebhookMessage(nil)` 은 nil 을 돌려주므로(models/outboundconfig/webhook.go:27) 역참조 없음 |
| `(nil, nil)` 반환: pushringhandler.TicketClaim(ticket.go:22, :32, :39) | 안전. 호출부 callhandler/start_incoming_domain_type_sip.go:92 가 `claim != nil` 검사 |
| `(nil, nil)` 반환: cachehandler.PushRingClose(pushring.go:356) | 안전. 호출부 pushringhandler/close.go:42 와 start.go:164 가 nil 검사 |
| listenhandler `return nil, nil` (v1_calls.go:312, v1_channels.go:71) | 안전. 응답 없음 의미이며 main.go 의 반환부에서 역참조 없음 |
| 타입 단언 `evt.(*ari.X)` (arieventhandler 16곳) | 안전. subscribehandler/asterisk_proxy.go 의 mapProcess 키와 models/ari/main.go Parse 의 parseMap 키가 같은 집합이고, 각 핸들러의 단언 타입은 parseMap 의 같은 EventType 값과 일치. 매핑에 없으면 핸들러를 부르지 않음 |
| 타입 단언 callhandler/main.go:390 `message.(string)` | 안전. getContextType 의 비테스트 호출부가 없음(미사용 함수) |
| 타입 단언 models/call/call.go:179, models/bridge/main.go:64 (`x.(*Call)`, `x.(*Bridge)`) | 안전. gomock Matches 용 테스트 보조이며 운영 경로에서 호출되지 않음 |
| nil map 쓰기 (`var x map` 선언은 callhandler/start.go:695 한 곳) | 안전. 쓰기 전에 `callMetadata == nil` 이면 make. 그 밖의 map 쓰기(recovery.go:129, outgoing_call.go:191, :674, codec.go:25)는 리터럴 또는 make 로 초기화한 map 이거나 nil 검사 뒤 생성 |

수정한 1건 외에 오류 분기 역참조 결함은 없습니다. 결함은 1건이며 추가 수정은 없습니다.
한계: 위 유형(오류 분기 역참조, nil 반환값 역참조, 단일값 타입 단언, nil map 쓰기) 밖의 panic 유형(인덱스 범위, 0 나눗셈 등)은 확인하지 않았습니다.
