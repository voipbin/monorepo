# VOIP-1847 Dial timeout override 설계

## 1. 현재 동작 (origin/main 1df044de8 기준)

- `bin-call-manager/pkg/callhandler/start.go` 의 `Dial` 3곳(join, outgoing, recovery)은 모두 `defaultDialTimeout`(60초)을 씁니다.
- `POST /calls`, `POST /groupcalls` 와 내부 RPC 에는 dial timeout 필드가 없습니다.
- `outplan.dial_timeout`(밀리초)은 저장만 됩니다. `campaignhandler/execute.go` 의 `executeCall` 이 넘기지 않고, 생성과 수정에 범위 검증이 없습니다.
- `call_troubleshooting.rst` 는 `POST /calls` 의 `dial_timeout` 과 기본 30초를 안내합니다. 둘 다 사실과 다릅니다. `call_groupcall.rst` 도 `dial_timeout` 과 기본 30000ms 를 안내합니다.

## 2. 계약

- 필드 `dial_timeout`, 정수, 밀리초. 0 또는 생략은 기본 60초. 허용 값은 0 또는 5000~120000(양 끝 포함).
- 초 변환: 1000 으로 올림(`5001` 은 6초). 요청보다 짧게 울리지 않고 0초가 나오지 않습니다.
- 범위 밖 요청은 400 `INVALID_DIAL_TIMEOUT`(도메인은 거절한 서비스).
- 받는 곳: `POST /calls`, `POST /groupcalls`, `POST /outplans`, `PUT /outplans/{id}/dial_info`.
- 응답과 웹훅에는 드러내지 않습니다(요청 전용). call 의 저장 자리인 `Data` 는 `WebhookMessage` 에 없고, groupcall 의 새 필드는 `WebhookMessage` 에 넣지 않습니다.

## 3. 설계

### 3.1 공용 정의 (`bin-call-manager/models/call/dial_timeout.go`)

`DialTimeoutMin`, `DialTimeoutMax`, `ReasonInvalidDialTimeout`, 오류 메시지 상수, `IsValidDialTimeout(ms)`, `DialTimeoutSeconds(ms, defaultSeconds)`. `DialTimeoutSeconds` 는 0 과 범위 밖 값(손상된 저장값에 대한 방어)에 기본값을 돌려줍니다. api-manager 와 campaign-manager 는 이미 이 모듈을 가져다 씁니다.

### 3.2 내부 RPC

`CallV1CallsCreate`, `CallV1CallCreateWithID`, `CallV1GroupcallCreate` 끝에 `dialTimeout int` 를 더하고, 세 요청 DTO 에 `dial_timeout,omitempty` 를 더합니다. ai, flow, queue, transfer, route 의 호출부는 0 을 넘깁니다.

비교한 안:
- 가변 인자 옵션: 호출부는 안 바뀌지만 이 클라이언트에 없는 형태이고, 값을 넘겨야 하는 곳(`dial.go`, `start.go`)에서 빠뜨려도 컴파일됩니다.
- 새 메서드 추가: 같은 RPC 의 사본이 생깁니다.
- 끝 인자 추가(선택): 기존 관례(metadata, variables)와 같고 모든 호출부가 컴파일 시점에 값을 정합니다. 대가로 동작이 바뀌지 않는 ai, flow, queue, transfer, route 도 호출부가 바뀌어 다시 배포됩니다(CI 는 디렉터리별로 빌드하므로 가변 인자 안이라면 이 배포가 없습니다). 값 전달 누락을 컴파일러가 막는 쪽을 택했고, 배포되는 서비스는 call, campaign, api, ai, flow, queue, transfer, route 입니다.

### 3.3 직접 통화와 failover

- `CreateCallsOutgoing`, `CreateCallOutgoing` 은 첫머리에서 검증합니다. customer 조회, activeflow, 통화 생성 전입니다.
- 0 이 아니면 `call.Data[dial_timeout]` 에 밀리초 문자열로 저장합니다. 통화 테이블 마이그레이션은 없습니다.
- `createChannelOutgoing` 은 이 값이 있으면 채널의 stasis 인자 `dial_timeout=<ms>` 로 싣습니다. 처음 발신과 failover 가 같은 함수를 지나므로 같은 값이 갑니다.
- `startContextOutgoingCall` 은 `cn.StasisData` 에서 읽어 초로 바꿔 `Dial` 합니다. 통화를 다시 조회하는 안은 발신 경로에 읽기 1회와 실패 분기를 더하므로 택하지 않았습니다.
- join 과 recovery 의 `Dial` 은 60초 그대로입니다.

### 3.4 Groupcall

- `groupcallHandler.Start` 가 첫머리에서 검증하고, `startRingall`, `startLinear`, `startWithDestination`, `Create` 까지 전달합니다. 하위 통화(`CallV1CallCreateWithID`)와 중첩 groupcall(`CallV1GroupcallCreate`)에 같은 값을 넘깁니다.
- linear 의 다음 목적지(`dial.go`)는 저장된 groupcall 만 보므로 `Groupcall.DialTimeout`(`json:"dial_timeout,omitempty" db:"dial_timeout"`)을 저장해 씁니다. groupcall 은 Redis 에 JSON 으로 캐시되므로 `json:"-"` 를 쓰지 않습니다.
- `createCallsOutgoingGroupcall` 은 받은 값을 넘기고, `participant.go` 는 0 을 넘깁니다(`participantClaimTTL` 은 60초 전제).

### 3.5 마이그레이션

`bin-call-manager/migrations/000002_call_groupcalls_add_column_dial_timeout`

```sql
ALTER TABLE call_groupcalls ADD COLUMN dial_timeout int NOT NULL DEFAULT 0, ALGORITHM=INPLACE, LOCK=NONE;
```

down 은 컬럼 삭제이며 첫 줄에 `-- DOWN-LOSSY:` 를 씁니다. sqlite 시험 스키마도 함께 고칩니다.

영향도 분석:
1. 파괴적 연산: up 에는 없습니다. DROP, TRUNCATE, 데이터 변경, 타입 변경, 기본값 변경, 이름 변경, 기존 데이터에 대한 제약 추가, 기본값 없는 NOT NULL 컬럼이 모두 해당 없음입니다. down 의 DROP COLUMN 은 되돌림에만 씁니다.
2. 호환: `call_groupcalls` 를 쓰는 코드는 `bin-call-manager/pkg/dbhandler/groupcall.go`(와 건수만 세는 `metrics.go`)뿐이며 컬럼 목록을 명시해 읽고 씁니다. 구 코드는 새 컬럼을 무시하고 INSERT 는 기본값 0 이 됩니다. 신 코드는 리스닝 전에 마이그레이션을 적용하므로 구 스키마를 보지 않습니다.
3. 락과 소요: 작은 표입니다. INPLACE, LOCK=NONE 이라 표를 재구성해도 동시 쓰기를 막지 않고 짧게 끝납니다.
4. 롤백: 마이그레이터는 이미지보다 앞선 DB 버전을 건너뛰므로 이전 이미지가 기동하고, 구 코드는 새 컬럼이 있어도 동작합니다.
5. 데이터 손실: up 에는 없습니다. down 은 저장된 override 값을 버립니다.

### 3.6 캠페인과 outplan

- `executeCall` 은 `p.DialTimeout` 을 넘깁니다. 범위 밖 저장값은 0 으로 바꿔 넘기고 경고 로그를 남깁니다. 저장값은 고치지 않습니다.
- `outplanhandler.Create` 와 `UpdateDialInfo`(값이 있을 때만)는 DB 접근 전에 검증합니다. 생략한 수정은 저장값이 범위 밖이어도 성공합니다.
- `flow` 타입 캠페인은 activeflow 를 실행하므로 `outplan.dial_timeout` 이 적용되지 않습니다. 문서에 `call` 타입에 적용된다고 적습니다.

### 3.7 공개 API

`CallCreate`, `GroupcallCreate` 가 `dialTimeout` 을 받아 권한 확인 뒤, inline actions 의 임시 flow 를 만들기 전에 검증하고 RPC 에 넘깁니다. outplan 은 campaign-manager 의 400 이 그대로 전달됩니다.

## 4. 확인한 주변 동작

- 푸시 울림(`pushring.Window`): `CallV1PushRingStart` 호출부는 Flow connect 하나이고 connect 에는 이 값이 없습니다. 이번 값은 닿지 않습니다.
- 통화와 채널 health check: 채널이 살아 있으면 재시도 횟수를 0 으로 되돌리므로 120초 울림을 끊지 않습니다.
- 통화 길이 제한(지연 hangup)은 1시간이라 겹치지 않습니다.
- dial timeout 만료의 cause: Asterisk 24.0.0 `res/stasis/control.c` 의 `hangup_channel` 은 `AST_CAUSE_NO_ANSWER`(19)를 세우고 끊습니다. 따라서 만료는 `hangup_reason: noanswer` 이고, `isRetryable` 이 `ChannelCauseNoAnswer` 를 제외하므로 다음 경로로 다시 걸지 않습니다(소스 확인이며 실통화 실측은 하지 않았습니다). 기존 문서의 "우리 dial timeout 은 `dialout`" 서술은 사실과 다릅니다.
- failover: dial timeout 만료가 아닌 다른 사유로 다음 경로에 다시 걸 때 새 발신에도 같은 값을 씁니다. 사용자 문서에도 이 사실만 적습니다.
- SIP 프록시의 INVITE 타이머와의 관계는 120초 실통화로 실측하지 않았습니다. 울림은 ARI dial timeout 이 끝냅니다.
- ARI Dial 의 `timeout` 은 `omitempty` 라 0 을 넘기면 제한 없이 울립니다. `Dial` 에 가는 값은 0 이 될 수 없고, 0 과 잘못된 값은 60 이 됩니다.

## 5. 배포 호환

추가 필드뿐이라 순서 제약이 없습니다. 구 수신자는 모르는 JSON 필드를 무시하고, 구 송신자의 요청은 0 입니다. 섞여 있는 동안에는 override 가 무시되어 60초가 될 수 있고(linear 의 캐시 갱신, 채널 생성과 StasisStart 처리 파드가 다른 경우 포함), 실패하지 않습니다.

동작 변화: 지금은 무시되는 `outplan.dial_timeout` 이 배포 뒤 `call` 타입 캠페인에 적용됩니다. 범위 안의 저장값(예: 30000)은 울림이 60초에서 그 값으로 바뀝니다. 의도한 변화이며 PR 본문에 적습니다. 범위 밖 저장값은 기존처럼 60초입니다.

공개 API 의 동작 변화(PR 본문에도 적습니다):
- 기존 문서를 따라 `POST /calls` 에 `dial_timeout` 을 보내던 클라이언트는 지금은 무시되지만 배포 뒤에는 적용됩니다. 범위 밖 값은 400 이 됩니다.
- OpenAPI 의 "seconds" 표기를 따라 `POST /outplans`, `PUT .../dial_info` 에 30 같은 값을 보내던 요청은 400 이 됩니다.
- 위의 "구 송신자는 0" 은 내부 RPC 에만 해당합니다.

관리 화면(`monorepo-javascript`, 별도 변경):
- outplan 생성 화면의 기본값이 30000 이라, 기본값으로 만든 outplan 을 쓰는 `call` 캠페인은 30초 울립니다.
- outplan 상세 화면과 캠페인 화면은 바뀐 필드만 보내므로, 저장값이 범위 밖인 outplan 도 다른 항목만 고치면 400 이 되지 않습니다. 범위 밖 값을 새로 입력하면 400 입니다.

## 6. 문서

OpenAPI(calls, groupcalls 요청 필드, outplans 요청 2곳의 "seconds" 오기), 생성물, `call_troubleshooting.rst`, `call_groupcall.rst`, `outplan_overview.rst`, `outplan_struct_outplan.rst` 와 HTML, 서비스 `docs/`. dial timeout 만료를 `dialout` 으로 설명하는 `call_overview.rst`, `call_struct_call.rst`, `call_troubleshooting.rst`, `call_groupcall.rst` 의 문장도 `noanswer` 로 고칩니다. `dialout` 값 자체는 cause 가 없는 종료에서 여전히 나오므로 목록에 남깁니다. 저장소 밖의 안내 문서(`monorepo-javascript` 의 `skill.md`, `llms.txt`)는 그 저장소의 변경에서 다룹니다.

## 7. 검증 기준

- 변환: 0, 5000, 5001, 120000, 범위 밖.
- `Dial` 인자: stasis 인자가 없거나 `0`, 숫자가 아닌 값, 범위 밖 값이면 정확히 60 이 가야 합니다(0 이 가면 실패).
- 400 과 무자원: 4999, 120001, -1, 30 을 네 API 에서 거절하고 하위 호출(flow, 통화, groupcall, DB)이 없어야 합니다.
- HTTP 계층: `POST /calls`, `POST /groupcalls` 본문의 `dial_timeout: 30000` 이 servicehandler 인자에 그대로 가고 생략하면 0 이 가는지 확인합니다(`gomock.Any()` 로 받지 않습니다).
- 직접 통화 저장: `CreateCallOutgoing` 에 30000 을 넣으면 `CallCreate` 에 넘어가는 call 의 `Data[dial_timeout]` 이 "30000" 이고 0 이면 키가 없습니다. `CreateCallsOutgoing` 에서 시작하는 tel/sip 목적지도 `CallCreate` 값까지 확인합니다.
- 전달: API `CallCreate`/`GroupcallCreate` 에서 RPC, requesthandler marshal, listenhandler 에서 handler, 직접 통화, failover, 상담원, 내선, ring_all(목적지 1개, 여러 개, chained groupcall), linear 의 첫 목적지(통화, groupcall)와 다음 목적지(통화, groupcall), 중첩 groupcall 에서 `Dial` 또는 다음 호출의 값. 전달을 하나씩 빼면 시험이 실패해야 합니다.
- 저장: ring_all 과 linear 로 시작할 때 `GroupcallCreate` 에 넘어가는 groupcall 의 `DialTimeout` 이 0 이 아닌 입력값과 같은지 확인합니다(`gomock.Any()` 로 받지 않습니다). 목적지 1개 경로(`startWithDestination`)도 같습니다.
- groupcall 저장과 캐시 JSON 왕복에서 `dial_timeout` 유지(mock 이 아닌 실제 marshal, sqlite).
- failover: 재시도 대상 cause 의 hangup 이 다음 경로를 다시 걸 때 채널 인자와 `Dial` 이 같은 값을 쓰는지. `NO_ANSWER` 재발신 제외는 기존 동작이며 바꾸지 않습니다.
- 캠페인: 30000 은 그대로, 30 과 1 은 0 으로 넘기고 계속.
- 마이그레이션: 두 엔진에서 빈 DB 와 기존 행이 있는 DB 의 up, down, up.

## 8. 구현 설계 (파일 단위)

순서대로 구현하고, 각 단계에서 시험을 함께 씁니다.

1. `bin-call-manager/models/call/dial_timeout.go`(신규)와 시험: 3.1 의 정의. `call.go` 에 `DataTypeDialTimeout DataType = "dial_timeout"`.
2. `bin-call-manager/models/groupcall`: `main.go` 필드 `DialTimeout int`, `field.go` 의 `FieldDialTimeout`. `WebhookMessage` 는 바꾸지 않습니다.
3. `migrations/000002_...` up/down, `scripts/database_scripts_test/table_groupcalls.sql` 컬럼.
4. `listenhandler/models/request`: `V1DataCallsPost`, `V1DataCallsIDPost`, `V1DataGroupcallsPost` 에 `DialTimeout int json:"dial_timeout,omitempty"`. `v1_calls.go`, `v1_groupcalls.go` 가 풀어 handler 에 넘깁니다.
5. `callhandler`: `CreateCallsOutgoing(..., variables, dialTimeout int)`, `CreateCallOutgoing(..., variables, dialTimeout int)` 첫머리에서 검증하고 `INVALID_DIAL_TIMEOUT`(`errors.go`). `createCallsOutgoingGroupcall` 전달, `data` 에 0 이 아닐 때 저장, `createChannelOutgoing` 이 `channel.StasisDataTypeDialTimeout`(`"dial_timeout"`) 인자를 붙임, `startContextOutgoingCall` 이 읽어 `Dial`. 인터페이스와 mock 갱신.
6. `groupcallhandler`: `Start(..., variables, dialTimeout int)` 검증, `startRingall`, `startLinear`, `startWithDestination`, `Create`, `dialNextDestinationCall`, `dialNextDestinationGroupcall` 전달. `participant.go` 는 0. 인터페이스와 mock 갱신.
7. `bin-common-handler/pkg/requesthandler`: 세 메서드, `main.go` 인터페이스, mock 재생성.
8. ai, flow, queue, transfer, route 호출부에 0, 시험 기대값 갱신.
9. `bin-campaign-manager`: `campaignhandler/execute.go` 정규화와 전달, `outplanhandler/outplan.go` 검증.
10. `bin-openapi-manager`: calls, groupcalls 요청에 `dial_timeout`(선택, integer), outplans 설명 정정, `CallManager*` 응답 스키마는 그대로. 생성물 재생성.
11. `bin-api-manager`(ReDoc 생성물 `gens/openapi_redoc/api.html`, `openapi.json` 의 diff 확인 포함): `server/calls.go`, `server/groupcalls.go` 가 `*int` 를 0 기본으로 풀고, `servicehandler` `CallCreate`, `GroupcallCreate` 끝에 `dialTimeout int`, 권한 확인 뒤 `FlowCreate` 앞에서 검증. 생성물과 mock 재생성. RST 와 HTML.
12. 서비스 `docs/`(call-manager domain/architecture, campaign-manager domain).

검증 범위: `bin-common-handler` 와 시그니처가 바뀐 호출부를 가진 서비스(세 메서드의 호출부는 위 목록뿐입니다).

검증: 바뀐 서비스마다 `go mod tidy`, `go mod vendor`, `go generate`, `go test`, `golangci-lint`, 루트 `scripts/check-*.sh`, `scripts/check-service-migrations.sh bin-call-manager`, `scripts/verify-service-migrations.sh bin-call-manager`(두 엔진), 기존 행이 있는 DB 에서의 up, down, up.
