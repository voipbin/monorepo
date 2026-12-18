# VOIP-1811 SMS 인증 세 액션 (verification_check, phone_number_collect, sms_verification)

기준: 구현 착수 시점의 main(88057a3dd, 1차 PR 머지 직후).
1차 설계(`VOIP-1811-sms-verification-design.md`)는 번호 묻기부터 인증까지를 액션 하나에 묶었다. 이 문서는 그 액션을 세 액션으로 나눈 계약을 정한다. 원자 액션 `sms_code_issue`, `sms_code_verify` 의 설계(`VOIP-1807-*`, `VOIP-1809-*`)는 그대로이며 동작은 바뀌지 않는다.
문서는 1장 이슈 확인/분석, 2장 디자인(액션 계약과 결정), 3장 설계(코드 구조와 테스트 목록)로 쓴다. 이 문서가 1차 문서와 다르면 이 문서가 기준이다.

## 1. 이슈 확인/분석

### 1.1 전제 검토: 부분 유효

요구 사항(세 액션 계약)의 주장을 틀렸다고 가정하고 최신 origin/main 에서 확인했다.

| 주장 | 확인한 코드 | 결과 |
|---|---|---|
| 1차 묶음 액션이 머지됨 | main 의 최근 커밋 `VOIP-1811-Add-sms-verification-flow-action` | 일치 |
| 웹챗은 방문자 메시지마다 새 activeflow 가 같은 Flow 를 처음부터 실행 | 1차 설계 1.1 과 VOIP-1807 설계 1.1 (conversation-manager 의 `executeActiveflow`) | 일치. 그래서 인증 상태는 서버 저장소에 있고 Flow 는 매 회차 `verification_check` 로 시작해야 한다 |
| 재발송 횟수는 서버에 남는다 | `pkg/cachehandler/verification.go` 의 `verify:conv:<conversation_id>` 카운터(발급마다 INCR, TTL 24시간, reserve 스크립트가 `ConversationLimit` 과 비교) | 일치. 새 저장이 아니라 기존 카운터를 쓴다 |
| 코드 하나당 틀린 입력 수는 발급 시점에 저장 | reserve 스크립트가 해시 필드 `attempts` 에 `ReserveParams.MaxAttempts` 를 저장, verify 스크립트가 `HINCRBY attempts -1` | 일치 |
| 발급 시점 값으로 코드 유효 시간 저장 | reserve 스크립트는 ARGV 16 `expire_ms` 를 해시에 저장하지만 값은 상수 `verification.CodeTTL` 로 계산(`VerificationReserve`). verify 스크립트는 저장된 `expire_ms` 와 비교 | 부분 일치. 저장은 이미 되고 있어 값만 호출마다 넘기면 된다 |
| 만료 뒤 첫 실행은 실패 | 아래 G1 | 코드와 어긋남 |
| 코드가 아닌 입력도 틀린 시도 1회 | verify 스크립트: 코드 모양이 아니거나 자리수가 다르면 `invalid_format` 이고 시도를 깎지 않음 | 코드와 어긋남(G2) |
| 번호가 옵션으로 실행 기록에 남아도 되고 로그에는 금지 | 옵션 쪽: 로그 훅 `pkg/logredact` 의 `maskOption` 이 sms 액션의 `phone_number` 옵션이 `${` 를 포함하지 않는 리터럴일 때 가림(치환 뒤의 값은 리터럴이므로 가려짐). 변수 쪽: `shouldMaskKey` 는 `verify.phone_number` 와 방문자 메시지 텍스트 키만 안다 | 옵션은 일치. 새 변수 `voipbin.collect.phone_number` 는 규칙이 없어 변수 맵 규칙과 `logredact.Register` 가 필요(G9) |
| 같은 대화의 동시 메시지에서 중복 발급이 없다 | reserve 의 쿨다운 키(30초)와 카운터가 같은 Lua 안에서 검사 | 일치 |

틀린 주장은 찾지 못했다. 요구의 "재발송 횟수를 서버에 남김" 은 새 저장이 아니라 기존 카운터 재사용이다. 계약이 말하지 않았거나 코드와 어긋나 디자인이 정해야 하는 점은 다음과 같다. 모두 계약 안의 해석이며 옵션, 이름, 범위, 출구를 바꾸지 않는다.

- G1 만료 뒤 첫 실행은 실패. `VerificationStatusGet` 과 `verificationStatusFromValues` 는 만료한 pending 을 none 으로 보고, 상태 키의 PEXPIRE 가 `CodeTTL + StateGrace`(5분 + 60초)라 6분 뒤 사라진다. `code_timeout` 을 늘려도 만료 뒤 보존은 60초뿐이다. 이대로면 만료 뒤 방문자는 `verification_check` 의 미인증 출구로 가서 새 코드를 받는다.
- G2 코드가 아닌 입력도 틀린 시도. 위 표대로 현재 verify 스크립트는 깎지 않는다. 원자 액션의 동작은 바꾸지 않아야 한다.
- G3 발송 불가 목록(발신번호, 수신 거절, 번호와 대화 한도, 발송 오류)에 쿨다운(같은 대화 30초 간격)과 `daily_cap`(위젯 하루 300) 이 없다. 쿨다운은 발급 시각부터 걸리므로 틀린 입력을 빨리 소진하고 곧바로 번호를 다시 보낸 방문자가 걸릴 수 있고, 이때 재발송 기회가 남아 있으므로 실패(플래그)로 처리하면 계약 동작 3과 어긋난다. 분석 결론: reserve 가 쿨다운으로 거절하고 보류 중인 코드가 없으면 실패가 아니라 `retry` 재안내(플래그 없음, 횟수 소모 없음)로 보고, 보류 중인 코드가 이미 있으면(같은 대화의 병렬 메시지가 먼저 발급한 경우) 코드가 이미 나갔으므로 `code_sent` 안내로 본다. `daily_cap` 과 번호당 한도(`number_10m`, `number_24h`)와 대화 한도(`conversation`)는 계약의 "번호와 대화 한도" 에 속하는 거절로 보고 실패로 처리한다(1차 코드도 같은 구분을 둔다).
- G4 `verify.state` 의 새 값을 더할지.
- G5 실패 플래그의 저장 위치, 수명, 값, 동시성. reserve 스크립트는 플래그를 모르고 `DEL KEYS[1]` 로 상태 해시를 지우므로 플래그를 상태 해시에 두면 새 발급이 지운다(별도 키가 필요). 한 메시지가 플래그를 확인한 뒤 다른 메시지가 실패를 기록하면 앞의 메시지가 실패한 대화에 코드를 보낼 수 있으므로 플래그 확인은 발급을 예약하는 Lua 안에서도 해야 한다. 또 상태를 소비하는 전이와 실패 기록 사이에 틈이 있으면 그 사이에 다른 메시지가 새 코드를 받을 수 있다. 전이별로 보면 (a) 만료는 재발송 기회가 남아 있어도 실패로 끝나므로 틈이 생기면 새 코드가 나간다. 그래서 만료를 알리는 Lua 는 상태를 지우지 않고(만료 상태가 남아 있는 동안 병렬 메시지도 같은 만료를 본다), 실패 기록 Lua 가 플래그 쓰기와 상태 삭제를 한 번에 한다. (b) 시도 소진과 재발송 소진은 대화 카운터가 한도에 닿아 있으므로 틈이 있어도 reserve 가 거절한다(쿨다운이 대화 한도보다 먼저 검사되므로 발급 30초 안에는 `cooldown`, 그 뒤에는 `conversation` 으로 거절되고, 어느 쪽이든 새 코드는 나가지 않는다). 재발송 기회가 남은 소진은 실패가 아니므로 쿨다운이 지난 뒤의 번호 메시지는 정당하게 새 코드를 받는다. (c) 발송 오류의 취소는 쿨다운 키(환불하지 않는 경우)가 30초 동안 reserve 를 막고, 환불하는 경우(발신번호 설정 오류)는 병렬 발급도 같은 오류로 실패하므로 코드가 나가지 않는다. 취소와 플래그 기록 사이에 프로세스가 종료되는 경우의 보호는 쿨다운 30초뿐이며 정상 경로를 기준으로 한 판단이다. 즉 틈을 Lua 하나로 닫아야 하는 전이는 만료뿐이며, 이 판단과 병렬 케이스를 V4 로 고정한다.
- G6 `verification_check` 의 두 대상이 필수인지.
- G7 `sms_verification` 의 `phone_number` 저장 시 검증 범위.
- G8 `phone_number_collect` 의 판정 기준(번호처럼 보임과 번호 아님의 경계).
- G9 새 변수의 로그 마스킹.
- G10 신뢰할 수 없는 대화(웹챗이 아닌 참조, 다른 고객의 대화)에서 세 액션의 동작.
- G11 기본 문구(영문) 중 새 계약과 맞지 않는 것.
- G12 새 실패 사유 값.
- G13 발송 단계와 입력 단계의 사유별 분류. 1차 코드는 발송 단계의 목적지 거절(`DESTINATION_INVALID`, `DESTINATION_TYPE_INVALID`, 사유 `invalid_number`)을 실패가 아니라 `invalid_number` 안내로 처리했지만, 계약 동작 2 는 "수신 거절" 을 실패로 둔다. 실행 시점에 치환된 `phone_number` 가 비었거나 정규화되지 않는 경우(`smsCodeIssueRun` 첫 단계), reserve 나 Redis 의 `internal` 오류(일시 오류 한 번이 24시간 플래그가 되는 문제), 발송 `internal` 오류도 계약 분류가 없다. 2장이 사유별로 실패 또는 비실패를 정한다.
- G14 확인 단계에서 병렬 메시지가 먼저 상태를 소비해 결과가 `none` 인 경우의 처리(플래그 재확인 규칙).
- G15 만료한 pending 에 남는 코드와 번호의 평문 보존 범위.
- G16 이미 인증된 대화에서 `sms_verification` 이 실행되는 경우와 reserve 의 `already_verified` 가 실패 플래그 확인과 맺는 선후, 쿨다운 거절에서 대화 한도에 닿은 경우의 안내, 병렬로 서로 다른 번호가 온 경우의 안내, 승자의 발송이 실패해 취소되었을 때 패자가 받은 `code_sent` 안내가 거짓이 되는 한계.

### 1.2 현행 코드의 재사용과 변경

| 대상 | 1차 | 이 작업 |
|---|---|---|
| `smsCodeIssueRun`(번호 정규화, 코드 생성, 예약, 발송, 취소) | `actionhandle_sms_code.go` | 그대로 재사용. `CodeTimeout` 을 입력으로 받고, 성공 때 쓰는 `verify.expire_at`(지금은 `CodeTTL` 상수)을 같은 값으로 계산한다. reserve 가 새 결과(`failed`)를 돌려줄 수 있어 그 결과의 처리가 추가된다(지금 `default` 는 `internal` 로 간다) |
| `smsCodeResolveConversation`(웹챗 대화 확인) | 같은 파일 | 세 액션이 공유 |
| 안내 문구 발송(`smsVerificationPrompt`) | sms_verification 전용 | 템플릿 포인터를 받는 공용 함수로 바꿔 두 액션이 공유 |
| `verifyScript` | 코드 모양이 아니면 시도를 깎지 않음 | 건드리지 않음. 새 스크립트 `attemptScript` 를 추가(3.2) |
| `reserveScript` | 만료와 상태 보존 시간이 상수, 실패 플래그를 모름 | Go 가 넘기는 인자(ARGV 16, 17)가 호출마다 달라지고, 실패 플래그 키를 `KEYS[8]`(끝 위치라 `cancelScript` 가 쓰는 앞 6개 키는 그대로)로 더 받아 `already_verified` 확인보다 앞에서 있으면 발급하지 않는다. 원자 액션도 Go 가 만드는 키 목록에 이 키를 포함해 호출하지만(키가 없는 목록이면 Lua 가 nil 키를 읽는다) 값이 쓰이는 일이 없어 동작이 같다(V1 에서 확인) |
| 1차의 `Progress`, `ProgressGet` | `verificationStatusFromValues` 를 `VerificationStatusGet` 과 공유하며 만료한 pending 은 none | `verificationStatusFromValues` 와 `VerificationStatusGet`(원자 액션과 변수 주입이 씀)은 바꾸지 않고, `ProgressGet` 만 같은 값에서 만료한 pending 을 pending 으로 보고 만료 표시를 붙인다(3.2). `verification_check` 와 `sms_verification` 이 읽는다. 1차 신규 테스트 `verification_progress_test.go` 의 "만료한 pending 은 none" 은 이 변경의 대상이라 수정한다(V1 의 무변경 대상은 원자 액션의 기존 테스트이다) |
| 번호와 코드 모양 판정 `smsVerificationClassify` | 한 함수 | 번호 판정만 `phone_number_collect` 로 옮기고 코드 모양 예외를 지움 |
| 옵션 구조체 | 한 개 | 세 개 |

### 1.3 영향 범위와 위험

수정 파일은 bin-flow-manager(코드와 `docs/domain.md`, `docs/operations.md`, `docs/architecture.md`, 예제 Flow), bin-openapi-manager, bin-api-manager(생성물과 RST), bin-ai-manager 이다. 이 PR 은 flow 편집기와 api-validator 시나리오를 바꾸지 않으며, 그 둘은 이 문서의 2장 계약을 기준으로 따로 갱신된다.

1. 1차 계약으로 저장된 Flow 는 `phone_number` 필수 검증에 걸린다. 1차 계약은 편집기에 노출되지 않았다. 새 계약은 호환을 유지하지 않고 1차 계약을 대체한다. 1차 옵션으로 저장된 Flow 는 `phone_number` 가 없어 저장 시 검증에 걸려 다시 저장되지 못하며, 이미 저장된 Flow 가 실행되면 실행 시 옵션 재검증이 거부해 문구 없이 닫힌다.
2. `max_retries` 기본이 2 에서 0 으로 바뀌어 기본 발송이 3회에서 1회로 줄어든다(비용 감소). `max_retries` 가 0 이면 `verify:conv` 는 첫 발송에서 이미 한도에 닿으므로 인증 성공 후 30분(`VerifiedTTL`)이 지나 다시 인증하려는 방문자는 24시간(`ConversationTTL`) 동안 새 코드를 받을 수 없고 실패 출구로 간다. 1차 설계 1.3 위험 1 과 같은 성질이며 문서에 적는다.
3. 같은 번호에 10분 3회 한도(`Number10mMax`)가 `max_retries` 보다 먼저 걸릴 수 있다. 계약대로 옵션 설명에 적는다.
4. 같은 Flow 에서 원자 액션과 섞어 쓰면 카운터를 공유한다(계약대로 문서에 적고 막지 않는다).
5. 번호가 옵션에 치환되어 `executed_actions` 와 웹훅으로 나간다(계약이 허용). 우리 로그에는 남기지 않는다.
6. 만료한 pending 을 보존하면 Redis 키 수명이 6분에서 최대 24시간 남짓으로 늘어나고 만료한 코드와 번호의 평문이 그 기간 남는다(G15, 2장에서 만료 시 코드 필드 삭제를 정한다)(대화당 키 하나). 키 수와 크기는 대화 수에 비례하고 그대로 24시간 뒤 사라진다.
7. 계약의 "대화가 끝날 때까지" 는 구현에서 `ConversationTTL` 로 해석한다(계약 변경이 아니라 구현 한계이며 완료 요약에 적는다). 실패 플래그는 유지되어야 하나 flow-manager 에는 대화 종료 신호가 없다. 플래그는 `ConversationTTL`(24시간)을 수명으로 하고, 한계는 24시간 뒤 같은 대화가 다시 인증을 시도할 수 있다는 점이다(`verify:conv` 카운터의 수명과 같으므로 같이 풀린다). 만료한 pending 의 보존도 같은 수명을 상한으로 한다.
8. flow 편집기 구현이 옵션 이름을 소비한다. 이름과 범위가 바뀌면 안 되므로 2장의 계약표를 단일 기준으로 한다.

### 1.4 차단 조건 점검

DB 마이그레이션 없음, 새 서비스 없음, 새 전역 플래그 없음, 공용 라이브러리(`bin-common-handler`) 변경 없음, 실제 SMS 발송 없음(테스트는 mock), 원자 액션 동작 변경 없음.

### 1.5 검증 기준 (코딩 단계에서 테스트로 옮김)

- V1 원자 액션 `sms_code_issue`, `sms_code_verify` 의 기존 테스트가 무변경으로 통과. `VerificationStatusGet` 이 만료한 pending 을 none 으로 돌려주는 기존 동작과, reserve 가 실패 플래그 키가 없을 때 이전과 같게 동작함을 테스트로 고정.
- V2 `sms_verification` 동작 1~5 의 모든 경로, 실패 플래그 재진입, 재발송 뒤 미인증 복귀, `max_retries` 0 과 4, `max_attempts` 1 과 3, `code_timeout` 하한 10초와 상한 600초(600초에서도 상태 키가 만료 뒤까지 남는지 PEXPIRE 확인)와 만료 실패, 실패 플래그가 서버 저장소에 있고 변수가 아니며 수명이 `ConversationTTL` 인지, 코드가 아닌 입력(다시 보낸 번호 포함)의 시도 차감, 쿨다운에 걸린 재발송은 실패 플래그를 만들지 않음.
- V3 `verification_check` 의 세 출구와 실패한 대화의 미인증 출구, 만료한 pending 이 코드 대기 출구로 가는 것(`verification_check` 는 만료 표시가 붙은 `ProgressGet` 을 읽는다), `phone_number_collect` 의 세 판정, 신뢰할 수 없는 대화(웹챗이 아닌 참조, 다른 고객의 대화, 대화를 읽지 못함)에서 세 액션이 저장소를 읽거나 쓰지 않는 것.
- V4 같은 대화의 동시 메시지(케이스별 기대값을 테스트에 적는다: 병렬 번호 두 번은 발송 1건과 패자의 `code_sent`, 재발송 소진 뒤 30초 안은 쿨다운 거절, 재발송이 남은 소진은 쿨다운이 지난 뒤 새 코드, 확인 단계의 `none` 결과는 플래그를 다시 확인): 중복 발급 없음, `1 + max_retries` 를 넘는 발송 없음, `max_attempts` 초과 없음, 실패 기록 뒤에는 발송 없음, 만료 직후의 동시 메시지가 새 코드를 받지 않음(`go test -race`).
- V5 로그 누출: DebugLevel 실제 버퍼에 전체 번호와 코드 없음(`phone_number_collect` 의 변수 쓰기와 `sms_verification` 의 치환된 `phone_number` 옵션 포함), 코드는 저장 옵션과 변수에 없음, prompts 의 `${verify.code}` 는 빈 값.
- V6 저장 시 검증 거부 규칙(세 액션).
- V7 OpenAPI 범위와 Go 상수 일치, ai-manager 카탈로그 일치(`TestActionCatalogFieldsMatchOptionStructs`), 메타 골든(세 type 의 Exposure 와 FlowKind), 예제 Flow(세 액션 구성), 원자 액션 두 개의 Exposure 가 변하지 않음, `verify.*` 변수 이름이 이번에 바뀌지 않고 `voipbin.` 접두사 관례와 다름을 문서에 적음, 문서(RST 와 `bin-flow-manager/docs/` 의 `domain.md`, `operations.md`, `architecture.md`).


## 2. 디자인

### 2.1 세 액션의 역할

웹챗은 방문자 메시지마다 새 activeflow 가 같은 Flow 를 처음부터 실행한다. 세 액션은 이 구조에서 상태를 서버 저장소에 두고 회차마다 한 단계만 처리한다.

- `verification_check` 는 저장된 인증 상태로 갈래를 나눈다. 아무것도 보내지 않는다.
- `phone_number_collect` 는 방문자 글이 올바른 휴대폰 번호인지 판정한다. 올바르면 변수 `voipbin.collect.phone_number` 에 쓰고 같은 회차에서 다음 액션으로 진행하고, 아니면 안내를 보내고 회차를 끝낸다.
- `sms_verification` 은 `phone_number` 옵션의 번호로 코드를 발급해 보내고, 다음 회차부터 방문자 글로 코드를 확인한다.

세 액션은 모두 웹챗 대화에서만 동작한다(필요 매체 `MediaTypeNone` 으로 두어 다른 참조에서 건너뛰어지지 않고 핸들러가 닫는다). 메타: `verification_check` 와 `phone_number_collect` 는 비용과 외부 효과가 없어 Exposure `core`, `sms_verification` 은 SMS 를 보내므로 `sensitive`. 셋 다 FlowKind `continue`(`verification_check` 는 인증됨일 때 다음 액션으로 이어지고 나머지 둘은 대상으로 이동하거나 회차를 끝낸다). 원자 액션 두 개의 메타는 바뀌지 않는다(편집기에서 고급으로 분류하는 것은 편집기 구현의 몫이다).

### 2.2 결정 요약

구분 열: "계약" 은 계약 문구를 그대로 구현한 것이고, "해석" 은 계약이 말하지 않은 빈칸을 채운 것(옵션, 이름, 범위, 출구를 바꾸지 않음)이며 근거 문구를 적는다.

| # | 쟁점 | 결정 | 구분과 근거 |
|---|---|---|---|
| D1 | G1 만료 뒤 첫 실행은 실패 | 발급 시 상태 키 수명을 `code_timeout + ConversationTTL` 로 둔다. `ProgressGet` 이 만료한 pending 을 `pending` 으로 보고 `Expired` 표시를 붙인다. `verification_check` 는 이를 코드 대기 출구로, `sms_verification` 의 확인 스크립트는 `expired` 로 돌려 실패 처리한다 | 해석. 계약 "code_timeout 이 지난 뒤의 첫 메시지 → 실패" 와 "실패가 실행되는 시점은 SMS verification 이 다시 실행될 때이다(타이머 없음)" 에서, 소비할 때까지 상태가 남아야 한다 |
| D2 | G2 코드가 아닌 입력도 틀린 시도 | 새 Lua `attemptScript`(`VerificationAttempt`)를 둔다. 코드 모양이 아니거나 자리수가 다르면 Go 는 코드를 빈 값으로 보내고 스크립트는 틀린 입력으로 시도를 깎는다. 시도가 소진되면 같은 Lua 안에서 대화 카운터 `verify:conv` 와 한도(`1 + max_retries`)를 비교해 `locked`(재발송 기회 있음) 또는 `locked_final`(없음)을 돌려준다. `verifyScript` 는 바꾸지 않는다 | 계약 동작 3. 소진 판정과 상태 삭제가 한 Lua 라서 병렬 번호 메시지와 틈이 없다 |
| D3 | G3 쿨다운과 한도 | reserve 가 쿨다운으로 거절하면: 보류 코드가 있으면 `code_sent`(같은 번호) 또는 `retry`(다른 번호), 보류 코드가 없으면 대화 카운터가 한도에 닿았을 때 실패(`retries_exhausted`), 아니면 `retry`(플래그 없음). `conversation`, `number_10m`, `number_24h`, `daily_cap` 거절은 보류 코드가 없으면 실패. 보류 코드가 있으면 거절은 실패가 아니다(`code_sent` 또는 `retry`) | 해석. 계약 동작 2 "발송 불가(번호와 대화 한도)는 실패" 와 동작 3 "재발송 기회가 남으면 retry". 쿨다운은 계약 목록에 없다 |
| D4 | G4 `verify.state` | 새 값을 더하지 않는다. 실패는 상태가 아니라 별도 플래그다 | 계약("디자인에서 정하되"). 값을 더하면 원자 액션과 변수 주입(`applyVerificationVariables`)의 의미가 바뀐다 |
| D5 | G5 실패 플래그 | 키 `verify:failed:<conversation_id>`, 값은 실패 사유 문자열, 수명 `ConversationTTL`(24시간). 쓰기는 Lua(`VerificationFail`) 하나로 하며 상태가 `verified` 이면 아무것도 쓰지 않는다. 만료 실패(`dropState`)에서는 같은 Lua 가 pending 상태 해시도 지운다. reserve 는 이 키를 `KEYS[8]` 로 받아 `already_verified` 확인보다 앞에서 있으면 `{'failed', 사유}` 를 돌려준다 | 계약 동작 1, 5("대화 상태(서버, 변수 아님)"). 수명은 해석: "대화가 끝날 때까지" 를 `ConversationTTL` 로 둔다(대화 종료 신호가 없다). 상태 해시에 두면 새 발급이 지운다 |
| D6 | G6 `verification_check` 대상 | `pending_target_id` 와 `none_target_id` 둘 다 필수(UUID, 자기 id 와 같으면 거부). 못 찾으면 회차를 끝낸다 | 해석. 계약이 옵션 둘을 나열하고 세 출구를 정했으므로 대상이 없으면 갈래가 성립하지 않는다 |
| D7 | G7 `phone_number` 검증 | 저장 시: 필수 문자열, 공백뿐이면 거부, 256자 이하(UTF-16), `${` 가 없는 리터럴이면 E.164 형식(`^\+[0-9][0-9 \-]{5,30}$`)이어야 한다. 실행 시(발급 경로에서만): 치환된 값을 정규화하고 실패하면 실패 처리(`invalid_number`). 코드 확인 경로는 번호를 쓰지 않는다 | 해석. 계약 "phone_number 필수(옵션 치환 허용)" |
| D8 | G8 `phone_number_collect` 판정 | 올바른 번호: `+` 로 시작하고 `smsCodeNormalizePhone` 을 통과. 번호처럼 보이나 형식 오류: `+` 로 시작하고 `+` 뒤가 숫자, 공백, `-`, `(`, `)`, `.` 로만 이루어져 숫자가 한 자리 이상인데 정규화에 실패하거나, `+` 없이 같은 문자로만 이루어지고 숫자 9자리 이상(구분 문자가 있으면 7자리 이상). 그 밖은 번호가 아님. 코드 모양 예외는 두지 않는다(코드를 받는 액션이 아니다) | 계약 "번호처럼 보이나 형식 오류면 invalid_number, 번호가 아니면 ask_phone". 경계 숫자는 1차 판정의 재사용(해석) |
| D9 | G9 마스킹 | `shouldMaskKey` 에 `voipbin.collect.phone_number` 를 더하고 `markers` 에 넣는다. `phone_number_collect` 와 `sms_verification` 은 번호와 입력 원문을 `logredact.Register` 로 등록한 뒤에 변수를 쓰고 발송한다 | 계약 "우리 로그에 남기지 않는다(logredact)" |
| D10 | G10 신뢰할 수 없는 대화(웹챗이 아닌 참조, 다른 고객, 대화 조회 실패) | 세 액션 모두 저장소를 읽거나 쓰지 않는다. `verification_check` 는 `none_target_id` 로, `phone_number_collect` 는 문구 없이 회차를 끝내고, `sms_verification` 은 사유(`not_supported` 또는 `internal`)로 실패 출구를 탄다(문구 없음, 플래그 없음) | 해석. 계약 동작은 웹챗 전제이며 신뢰 확인 없이 저장소와 대화에 접근하지 않는다(fail-closed) |
| D11 | G11 기본 문구 | `code_sent` 에서 "번호를 다시 보내라" 를 뺀다(번호를 다시 보내면 틀린 시도 1회이므로). 나머지는 1차와 같다 | 해석. 계약 "생략 = 기본 영문", 동작 3 |
| D12 | G12 새 사유 | `code_expired` 하나를 `verify.issue_reason` 에 더한다. `retries_exhausted` 는 시도와 재발송을 모두 소진했다는 뜻으로 쓴다 | 해석. 소비 Flow 가 만료와 소진을 구별해 분기할 수 있다 |
| D13 | G13 사유별 분류 | 실패 출구를 타는 모든 경우에 플래그를 쓴다: `source_required`, `source_not_owned`, `source_invalid`, `destination_not_allowed`, `invalid_number`(치환된 번호 형식 오류와 발송 단계의 목적지 거절 모두), `send_rejected`, `message_too_long`, `rate_limited`, `daily_cap`, `retries_exhausted`, `code_expired`. `internal`(저장소, 발송, 대화 조회의 일시 오류)은 그 회차만 실패 출구로 보내고 플래그를 쓰지 않는다. 저장소를 쓰지 않는 경우(웹챗이 아닌 대화 `not_supported`, 대화를 읽지 못함, 옵션을 읽지 못하는 설정 오류 `invalid_code_length` 와 옵션 해석 실패)는 플래그를 쓰지 않는다 | 계약 동작 2 "발송 불가(발신번호, 수신 거절, 번호와 대화 한도, 발송 오류)는 실패", 동작 5 "실패: 플래그를 기록". `internal` 은 방문자 잘못이 아니므로 플래그에서 제외한다(발송 횟수는 서버 카운터가 지킨다) |
| D14 | G14 확인 단계의 `none` | 확인 결과가 `none`(병렬 메시지가 먼저 상태를 소비)이면 플래그를 다시 읽는다. 플래그가 있으면 그 사유로 실패 출구, 없으면 대화 카운터를 읽어 한도에 닿았으면 실패 `retries_exhausted`, 아니면 `retry` 안내(플래그 없음) | 해석. 계약 동작 1, 3 |
| D15 | G15 평문 보존 | 만료를 알리는 `attemptScript` 는 상태를 지우지 않되 `code` 필드를 지운다(`HDEL`). 번호는 실패 기록 Lua 가 상태를 지울 때까지 남는다(최대 `code_timeout + 24시간`) | 해석. 만료한 코드는 쓸모가 없다. 번호는 `verified` 상태가 30분 보관하는 것과 같은 성질 |
| D16 | G16 인증된 대화, 병렬 번호 | `sms_verification` 이 인증된 대화에서 실행되면 아무것도 보내지 않고 다음 액션으로 진행한다(1차와 같음). 실패 플래그가 있으면 인증됨보다 먼저 실패 출구(둘은 함께 있을 수 없고, `VerificationFail` 은 `verified` 이면 쓰지 않는다). 병렬 발급의 패자가 쿨다운으로 거절되면 D3 대로 같은 번호면 `code_sent`, 다르면 `retry` | 해석. 계약 "인증됨 → 다음 액션" |
| D17 | `verification_check` 의 상태 조회 실패 | 저장소를 읽지 못하면 미인증으로 보아 `none_target_id` 로 보낸다(1차와 같음). 인증을 통과시키지 않는다 | 해석(fail-closed) |
| D18 | 방문자 글 변수의 처리 | `sms_verification` 이 인증을 성립시켜 다음 액션으로 진행할 때는 `voipbin.conversation_message.text` 를 비운다(그 글은 코드였다). 실패 출구로 이동할 때(`failure_target_id`, 플래그 재진입 포함)는 글이 코드 모양(공백과 하이픈을 뺀 숫자 4~8자리)이거나 번호 모양(D8 의 올바른 번호 또는 번호처럼 보임)일 때만 비우고, 그 밖의 글(상담 인계가 읽어야 할 질문)은 남긴다. 비우기에 실패하면 진행하지 않고 오류로 activeflow 를 멈춘다(fail-closed) | 해석. 계약 "인증번호는 어디에도 남기지 않는다" 와 1차 동작(`smsVerificationScrubText`)의 유지 |
| D19 | `phone_number_collect` 성공 때 글 비우기 | 올바른 번호이면 변수 `voipbin.collect.phone_number` 를 쓰고 `voipbin.conversation_message.text` 를 비운 뒤 진행한다. 둘 중 하나가 실패하면 오류로 멈춘다(fail-closed) | 해석. 계약은 "변수에 쓰고 다음 액션" 까지만 말한다. 비우지 않으면 번호가 뒤 액션의 옵션 치환에 남는다 |
| D20 | `message` 기본 | `message` 를 생략하거나 공백뿐이면 코드만 보내고, `${verify.code}` 가 없는 문구는 끝에 공백 하나와 코드를 붙인다 | 해석. 원자 액션 `sms_code_issue` 와 같은 규칙(VOIP-1809) |
| D22 | 길이 상한 | `prompts` 각 키는 UTF-16 300자 이하(저장 시 템플릿 기준, 실행 시 치환 뒤 넘으면 그 키의 기본 문구), `phone_number` 는 256자 이하 | 해석. 300 은 SMS 본문 상한과 같은 1차 규칙의 유지, 256 은 번호 템플릿의 여유 |
| D21 | 실패 기록의 반환 | `VerificationFail` 이 `verified` 를 만나면 쓰지 않고 그 사실을 돌려준다. 호출한 액션은 실패 출구가 아니라 인증됨으로 보아 다음 액션으로 진행한다(병렬 메시지가 방금 인증을 성립시킨 경우). 플래그 쓰기가 오류로 실패하면 로그만 남기고 실패 출구를 탄다(fail-closed, 플래그 없이도 한도는 카운터가 지킨다) | 해석 |

### 2.3 최종 계약

세 액션의 `type` 은 `verification_check`, `phone_number_collect`, `sms_verification` 이다.

#### verification_check

| 옵션 | 타입 | 범위 | 필수 |
|---|---|---|---|
| `pending_target_id` | uuid(액션 id) | 현재 stack 과 상위 stack 의 액션(`branch` 와 같은 해석), 자기 id 거부 | 예 |
| `none_target_id` | uuid(액션 id) | 같음 | 예 |

출구: 인증됨은 다음 액션, 코드 대기는 `pending_target_id`, 미인증은 `none_target_id`. 코드 대기에는 만료한 코드가 포함된다(계약 동작 4 의 "만료 뒤 첫 실행은 실패" 는 `sms_verification` 이 실행될 때 일어나므로 만료한 코드도 `sms_verification` 으로 보내야 한다). 실패 플래그는 보지 않는다(실패한 대화는 상태가 비어 있어 미인증 출구로 간다). 변수와 문구는 없다.

```json
{"type": "verification_check", "option": {"pending_target_id": "<sms_verification 액션 id>", "none_target_id": "<phone_number_collect 액션 id>"}}
```

#### phone_number_collect

| 옵션 | 타입 | 범위 | 기본 |
|---|---|---|---|
| `prompts.ask_phone` | string | 300자 이하(UTF-16) | 영문 기본 문구, 빈 문자열은 무발송 |
| `prompts.invalid_number` | string | 같음 | 같음 |

출구: 올바른 번호는 변수 `voipbin.collect.phone_number`(E.164 정규화 값)에 쓰고 방문자 글 변수(`voipbin.conversation_message.text`)를 비운 뒤 다음 액션. 번호처럼 보이나 형식 오류는 `invalid_number` 문구, 번호가 아니면 `ask_phone` 문구를 보내고 회차를 끝낸다.

```json
{"type": "phone_number_collect", "option": {"prompts": {"ask_phone": "Please enter your phone number with the country code, for example +15550100123."}}}
```

#### sms_verification

| 옵션 | 타입 | 범위 | 기본 | 필수 |
|---|---|---|---|---|
| `phone_number` | string | 256자 이하, 리터럴이면 E.164, 치환 허용 | 없음 | 예 |
| `source` | tel 주소 | 소유 번호 | 고객 기본 발신번호 | 아니오 |
| `message` | string | 치환 뒤 UTF-16 300 이하, `${verify.code}` 가 코드 | 코드만 발송 | 아니오 |
| `code_length` | int | 4~8 | 6 | 아니오 |
| `max_attempts` | int | 1~3 | 3 | 아니오 |
| `max_retries` | int | 0~4 | 0 | 아니오 |
| `code_timeout` | int(초) | 10~600 | 300 | 아니오 |
| `prompts.code_sent`, `wrong_code`, `retry`, `verified`, `failed` | string | 각 300자 이하 | 영문 기본 문구, 빈 문자열은 무발송, `${verify.code}` 는 빈 값 | 아니오 |
| `failure_target_id` | uuid(액션 id) | 현재 stack 과 상위 stack 의 액션, 자기 id 거부 | 없음(비면 `failed` 문구 후 종료) | 아니오 |

`max_attempts`, `code_length`, `code_timeout` 은 필드를 생략하면 기본값이다. API 스키마의 최소값은 각각 1, 4, 10 이므로 API 요청의 0 은 거부되고, 저장된 옵션과 내부 경로의 Go 규칙은 0 을 생략과 같은 기본값으로 읽는다(`code_length` 의 기존 규칙과 같다). `max_retries` 의 0 은 유효한 값(재발송 없음)이며 기본값이기도 하다. 같은 번호에 10분 안에 3회라는 번호 한도가 `max_retries` 보다 먼저 걸릴 수 있다.

```json
{
  "type": "sms_verification",
  "option": {
    "phone_number": "${voipbin.collect.phone_number}",
    "message": "Your verification code is ${verify.code}",
    "code_length": 6,
    "max_attempts": 3,
    "max_retries": 1,
    "code_timeout": 300,
    "prompts": {"code_sent": "...", "wrong_code": "...", "retry": "...", "verified": "...", "failed": "..."},
    "failure_target_id": "<실패 시 이동할 액션 id>"
  }
}
```

회차마다 한 단계씩 처리한다. 순서는 이 번호대로이며 앞 단계에서 정해지면 뒤 단계는 보지 않는다.

1. 실패 플래그가 있으면(대화의 이전 실패) 같은 사유로 바로 실패 출구.
2. 인증됨이면 아무것도 보내지 않고 다음 액션으로 진행.
3. 코드 대기 중이 아니면 `phone_number` 를 정규화해(실패하면 실패 처리) 발급하고 보낸 뒤 `code_sent` 로 회차를 끝낸다. 발송 불가는 D3, D13 대로 실패 또는 안내.
4. 코드 대기 중이면 방문자 글로 확인한다(코드가 아닌 입력과 다시 보낸 번호도 틀린 시도 1회). 일치: `verified` 문구 후 다음 액션. 틀림: 시도가 남으면 `wrong_code`. 시도 소진: 재발송 기회가 남으면 그 코드만 버리고 `retry`(상태는 미인증, 실패 플래그 없음), 없으면 실패. 만료한 코드: 재발송 기회와 무관하게 실패(`code_expired`).
5. 실패는 플래그를 쓰고 `failure_target_id` 로 이동하거나 `failed` 문구 후 종료한다.

결과 변수(원자 액션과 같은 이름): `verify.state`, `verify.expire_at`, `verify.phone_number`(인증 성공 시), `verify.issue_result`, `verify.issue_reason`, `verify.result`, `verify.remaining_attempts`, `verify.sender_note`. 인증번호는 어떤 변수에도 쓰지 않는다. 이 이름들은 `voipbin.` 접두사 관례를 따르지 않으며 이번에 바꾸지 않는다(원자 액션이 같은 이름을 쓰고 있다). 방문자 번호는 옵션 치환 결과로 실행 기록과 웹훅에 남을 수 있고 로그에는 남기지 않는다.

### 2.4 표준 Flow 배치와 대화 상태별 경로

인증됨의 "다음 액션" 은 `next_id`, 없으면 배열의 다음 원소이므로, 표준 배치는 `verification_check` 의 `next_id` 로 본 흐름의 첫 액션 M 을 가리키고 나머지는 배열 순서로 이어 둔다.

```
배열: [ A verification_check(next_id = M, pending_target_id = C, none_target_id = B),
        B phone_number_collect,
        C sms_verification(phone_number = ${voipbin.collect.phone_number}, next_id = M, failure_target_id = F 선택),
        M ... 본 흐름 ...,
        S stop            (실패 흐름 F 가 있을 때만: 본 흐름이 F 로 이어지지 않게 막는다),
        F ... 실패 시 흐름(선택) ... ]
```

A 와 C 의 `next_id` 는 모두 M 이다(`next_id` 가 있으면 배열 순서보다 우선한다). A 의 `next_id` 는 필수다: 없으면 인증된 방문자가 배열의 다음 원소인 B 로 가서 번호를 다시 묻는 문구를 받는다. 실패 흐름 F 가 없으면 S 와 F 는 쓰지 않는다. F 가 있으면 본 흐름 끝의 `stop` 이 필요하다: `stop` 이 없으면 인증된 방문자가 본 흐름이 끝난 뒤 배열의 다음 원소인 F 로 이어진다(`GetNextAction` 은 `next_id` 가 없으면 `Actions[idx+1]` 을 쓴다). F 의 끝은 배열의 끝이므로 flow 가 끝난다. M 에는 인증된 방문자만 도달한다(A 의 `next_id` 와 C 의 인증 성립).

| 대화 상태 | 이 회차의 경로 | 방문자가 받는 것 |
|---|---|---|
| 인증됨 | A → M | 본 흐름(본 흐름이 끝나면 F 로 이어지지 않음, `stop`) |
| 처음(상태 없음), 번호 입력 | A → B(번호 판정 통과) → C(발급) | `code_sent` |
| 처음, 번호가 아닌 글 | A → B | `ask_phone` |
| 처음, 번호처럼 보이나 형식 오류 | A → B | `invalid_number` |
| 코드 대기, 맞는 코드 | A → C(확인) → M | `verified` 뒤 본 흐름 |
| 코드 대기, 틀린 입력(시도 남음) | A → C | `wrong_code` |
| 코드 대기, 시도 소진, 재발송 기회 있음 | A → C | `retry`(상태는 미인증으로 돌아감) |
| retry 뒤 | A → B → C | 번호를 보내면 새 코드 발급 |
| 코드 대기, 시도 소진, 재발송 기회 없음 | A → C → 실패 출구(F 또는 `failed`) | 플래그 기록 |
| 코드 만료 | A → C → 실패 출구 | `failed` 문구 또는 `failure_target_id` 로 이동(사유 `code_expired`) |
| 실패한 대화의 다음 메시지가 번호가 아님 | A → B | `ask_phone` |
| 실패한 대화의 다음 메시지가 번호 | A → B → C → 실패 출구 | 플래그가 있어 발송 없이 실패 |
| 쿨다운에 걸린 재발송(보류 코드 없음, 한도 미달) | A → B → C | `retry`, 플래그 없음(D3) |
| 웹챗이 아닌 대화, 다른 고객의 대화, 대화 조회 실패 | A → B(문구 없이 회차 종료). C 에 직접 닿으면 사유(`not_supported`, `internal`)로 실패 출구(플래그 없음) | 저장소를 쓰지 않음(D10) |
| 저장소 조회 실패 | A → B | 미인증으로 봄(D17) |

계약대로 `verification_check` 는 실패 플래그를 보지 않으므로 실패한 대화는 대개 상태가 비어 있어 미인증 출구로 가고(남아 있는 경우에도 C 의 1단계가 플래그를 먼저 본다), 실패한 대화의 실패 출구는 방문자가 번호를 보낼 때에 실행된다. 즉시 상담원 연결 같은 실패 처리를 원하는 Flow 는 실패가 확정되는 회차(마지막 시도 소진, 만료)의 `failure_target_id` 로 처리한다.

알려진 한계(드문 경로이며 모두 한도와 인증 결과는 어긋나지 않는다):
- 병렬 발급의 승자의 발송이 실패해 취소되면 패자가 받은 `code_sent` 안내가 거짓이 된다. 방문자의 다음 메시지가 틀린 시도 1회로 센 뒤 복구된다.
- `phone_number_collect` 가 방문자 글을 비운 뒤 같은 회차에서 병렬 메시지가 먼저 코드를 발급하면, `sms_verification` 은 코드 대기 중으로 보아 빈 입력을 틀린 시도 1회로 센다.
- 같은 대화의 병렬 시도 소진 두 건에서 하나는 `locked` 를 받고 다른 하나는 `none` 을 받아 `retry` 안내가 한 번 더 나갈 수 있다.
- `internal` 오류(D13)는 그 회차만 실패 출구로 가고 플래그를 쓰지 않는다. 발송 카운터와 쿨다운은 되돌리지 않으므로(발송이 이미 나갔을 수 있다) 다음 메시지에서 다시 보낼 수 있는지는 남은 발송 기회가 정한다: `max_retries` 가 0(기본)이면 다음 번호 메시지는 `retries_exhausted` 로 실패하고 플래그가 기록되며, 1 이상이면 쿨다운 뒤 다시 보낼 수 있다. 확인 단계(코드 검사)의 저장소 오류는 카운터를 쓰지 않아 같은 코드를 다시 검사할 수 있다.
- 발송 오류로 취소한 직후 30초 안에 reserve 에 닿은 병렬 메시지는 보류 코드가 없고 한도 미달이면 `retry` 안내를 받는다(오류 자체는 플래그가 되어 다음 메시지부터 실패 출구).

### 2.5 하지 않는 것

원자 액션의 동작 변경, 번호 형식 변환(국내 형식, country 옵션), 상한을 높이는 옵션, 언어 선택 옵션, 전역 플래그, 타이머 기반 실패(실패가 실행되는 시점은 `sms_verification` 이 다시 실행될 때이다), DB 마이그레이션, conversation-manager 와 message-manager 변경, 같은 Flow 에서 원자 액션과 섞어 쓰는 것을 막는 기술적 장치(발급 카운터를 공유하므로 섞어 쓰지 않는다고 문서에 쓴다).

## 3. 설계

2장의 결정을 코드 구조로 옮긴다. 이 장의 이름과 값은 2장의 계약을 바꾸지 않는다.

### 3.1 변경 파일

bin-flow-manager:

| 파일 | 변경 |
|---|---|
| `models/action/action.go` | `TypeVerificationCheck = "verification_check"`, `TypePhoneNumberCollect = "phone_number_collect"` 추가, `TypeListAll` 와 `MapRequiredMediasByType`(셋 다 `MediaTypeNone`) |
| `models/action/option.go` | `OptionVerificationCheck`, `OptionPhoneNumberCollect`(+`Prompts`), `OptionSMSVerification` 재정의(+`Prompts` 5개 키) |
| `models/action/option_registry.go`, `meta.go`, `meta_golden_test.go` | 세 type 등록(메타: 2.1) |
| `models/action/option_validate.go` | `ValidateVerificationCheck`, `ValidatePhoneNumberCollect`, `ValidateSMSVerification` 재작성(D6, D7, D22), 프롬프트 검증을 키 목록을 받는 공용 함수로 |
| `models/verification/main.go` | 상수: `ReasonCodeExpired`, `ReasonAlreadyFailed`(내부용, 변수에 쓰지 않음), `ReserveFailed`, `ResultLockedFinal`, 프롬프트 키와 기본 문구를 액션별 두 벌로 분리, `MaxRetriesDefault` 0, `CodeTimeoutDefault` 300 와 `Min` 10 과 `Max` 600, `PhoneNumberMaxLength` 256, 실패 플래그와 평문 보존 수명 상수. `ReserveParams` 에 `CodeTimeout`, `KeepExpired`. `Progress` 에 `Expired` |
| `pkg/cachehandler/verification.go`, `main.go`, `mock_main.go`, `pkg/dbhandler/verification.go`, `main.go`, `mock_main.go` | 3.2 |
| `pkg/activeflowhandler/actionhandle_sms_code.go` | `smsCodeIssueRun` 이 `CodeTimeout`, `KeepExpired` 를 받고 `verify.expire_at` 에 `CodeTimeout` 을 쓰며 reserve 의 `failed` 결과를 `ReasonAlreadyFailed` 로 돌려줌. `smsCodeVerifyCode` 의 결과 해석 switch 를 `smsCodeVerifyVars` 로 추출(원자 액션 동작과 mock 호출 횟수는 같음). `substituteActionOption` 분기 |
| `pkg/activeflowhandler/actionhandle_verification_common.go`(신규) | 세 액션의 공용 함수(3.4) |
| `pkg/activeflowhandler/actionhandle_verification_check.go`, `actionhandle_phone_number_collect.go`(신규), `actionhandle_sms_verification.go`(재작성) | 핸들러 |
| `pkg/activeflowhandler/execute.go`, `main.go` | 세 type 실행 case, `actionDispatchTarget`(`verification_check`, `phone_number_collect` 는 `conversation-manager`, `sms_verification` 은 `message-manager`) |
| `pkg/actionhandler/action.go` | 저장 시 검증 case 3개 |
| `pkg/logredact/main.go` | 변수 키 `voipbin.collect.phone_number` 를 `shouldMaskKey` 와 `markers` 에 추가 |
| 테스트, `docs/domain.md`, `docs/operations.md`, `docs/architecture.md`, `docs/examples/sms-verification-flow.json`, 이 문서 | 3.7 |

그 밖: bin-openapi-manager `openapi.yaml` 과 gens(세 type 의 enum 두 곳, 옵션 스키마 3개, oneOf 설명 줄), bin-api-manager gens 와 `docsdev/source` 의 `flow_struct_action.rst`, `flow_overview.rst`, `flow_tutorial_scenario.rst`, `variable_variable.rst` 와 빌드 산출물, `pkg/servicehandler/flow_sms_verification_option_test.go`, bin-ai-manager `pkg/actioncatalog/main.go` 와 `sms_verification_test.go`, `pkg/builderhandler/flow_sms_verification_test.go`.

### 3.2 저장소(cachehandler)

원자 액션이 쓰는 `reserveScript` 의 호출 방식, `cancelScript`, `verifyScript`, `VerificationStatusGet`, `verificationStatusFromValues` 의 동작은 바뀌지 않는다.

- `ReserveParams` 에 `CodeTimeout time.Duration`(0 이면 `CodeTTL`)과 `KeepExpired time.Duration`(0 이면 `StateGrace`)을 더한다. `VerificationReserve` 는 ARGV 16 을 `Now + CodeTimeout`, ARGV 17 을 `CodeTimeout + KeepExpired` 로 계산해 넘긴다. `sms_verification` 만 `CodeTimeout` 과 `KeepExpired = ConversationTTL` 을 채운다.
- `reserveScript` 는 키를 하나 더 받는다(`KEYS[8]` = `verify:failed:<conversation_id>`). 첫 줄에서 `GET KEYS[8]` 이 있으면 `{'failed', 값}` 을 돌려준다(`already_verified` 확인보다 앞). `verifyReserveKeys` 는 지금처럼 7개를 돌려주고(기존 `Test_verifyReserveKeys` 의 길이 단언을 지키기 위해), 새 `verifyFailedKey(conversationID)` 가 8번째 키를 만든다. `VerificationReserve` 만 `append(keys, failedKey)` 로 8개를 넘기고 `VerificationCancel` 은 앞 6개를 그대로 쓴다. 원자 액션도 같은 `VerificationReserve` 를 거쳐 8개 키로 호출되지만 이 키에 값이 쓰이는 일이 없으므로 결과가 같다. `VerificationReserve` 는 `failed` 결과를 `Reserved{Result: ReserveFailed, Detail: 사유}` 로 돌려준다.
- 새 `attemptScript`(KEYS: 1 상태 해시, 2 `verify:conv:<id>`. ARGV: 1 now_ms, 2 code(코드 모양이 아니면 빈 문자열), 3 verified_ttl_ms, 4 verified_expire_ms, 5 limit):
  - 상태가 없으면 `{'none','0'}`, `verified` 면 `{'already_verified', phone, expire_ms, '0'}`.
  - `now >= expire_ms` 이면 `HDEL code` 하고 `{'expired','0'}`(상태 해시는 지우지 않는다. D1, D15).
  - 코드가 비어 있지 않고 저장된 코드와 같으면 `verifyScript` 와 같은 방식으로 `verified` 로 바꾸고 `{'success', phone, verified_expire, left}`.
  - 그 밖은 모두 틀린 입력이다(코드 모양이 아니거나 자리수가 달라도): `HINCRBY attempts -1`. 0 이하이면 상태를 지우고 `verify:conv` 가 `limit` 이상이면 `{'locked_final','0'}`, 아니면 `{'locked','0'}`. 남으면 `{'mismatch', left}`.
- `VerificationAttempt(ctx, conversationID, code, limit, now) (*verification.Verified, error)`: 코드가 코드 모양이 아니면 빈 문자열로 부른다.
- `VerificationFail(ctx, conversationID, reason, dropState, now) (bool, error)`(KEYS: 상태, 실패 플래그. ARGV: 사유, 수명 ms, drop). 상태가 `verified` 면 아무것도 쓰지 않고 `false`. 아니면 `SET 플래그 사유 PX ConversationTTL` 을 하고 `dropState` 이면 상태 해시도 지운 뒤 `true`.
- `VerificationFailureGet(ctx, conversationID) (string, error)`: 플래그 값, 없으면 빈 문자열(`redis.Nil` 은 오류가 아님).
- `VerificationProgressGet`: 만료한 pending 을 `State pending`, `Expired true` 로 돌려준다. `verificationStatusFromValues` 는 호출 그대로 두고, 같은 `HMGET` 값에서 "pending 이고 만료했는가" 만 알려 주는 보조 함수 `verificationPendingExpired(vals, now)` 를 `ProgressGet` 에서 더 부른다(파싱 중복 없음). `VerificationStatusGet` 의 반환은 바뀌지 않는다. `ConversationIssues` 는 그대로.
- cachehandler 와 dbhandler 의 인터페이스와 mock 은 `go generate` 로 재생성한다.

### 3.3 모델과 검증

옵션 구조체는 2.3 표와 같다. `OptionSMSVerification` 의 `MaxRetries` 는 `int`(0 이 기본), `CodeTimeout int`, `PhoneNumber string`. 프롬프트 구조체는 액션마다 키가 다르다: `OptionPhoneNumberCollectPrompts{AskPhone, InvalidNumber}`, `OptionSMSVerificationPrompts{CodeSent, WrongCode, Retry, Verified, Failed}`(모두 `*string`, nil 은 기본 문구, 빈 문자열은 무발송).

검증(`pkg/actionhandler` 의 `ValidateActions` 와 `activeflowhandler` 의 실행 시 재검증이 같은 함수를 쓴다. 오류 reason: `INVALID_VERIFICATION_CHECK_OPTION`, `INVALID_PHONE_NUMBER_COLLECT_OPTION`, `INVALID_SMS_VERIFICATION_OPTION`):

- `verification_check`: 두 대상은 비어 있지 않은 UUID 문자열(Nil UUID, 템플릿, 빈 문자열은 거부), 자기 id 와 같으면 거부. 알 수 없는 키는 거부하지 않는다(다른 액션과 같음).
- `phone_number_collect`: `prompts` 는 null 또는 object, 키는 두 개만, 값은 null 또는 300 이하 문자열.
- `sms_verification`: `ValidateSMSVerification(option, ownID, requirePhone bool)`. 저장 시(`ValidateActions`, 원본 옵션)는 `requirePhone = true` 로 `phone_number`(D7)를 검증하고, 실행 시 재검증은 `false` 로 `phone_number` 의 존재와 형식을 보지 않는다. 방문자 메시지마다 새 activeflow 가 시작되므로 코드 대기 회차에는 `voipbin.collect.phone_number` 가 없어 치환 결과가 빈 문자열이기 때문이다(번호의 정규화와 검증은 `issue` 경로의 `smsCodeIssueRun` 에서만 한다). 나머지: `code_length` 는 `ValidateSMSCodeLength` 재사용, `max_attempts` 는 null, 0, 1~3, `max_retries` 는 null 또는 0~4, `code_timeout` 은 null, 0, 10~600, `message` 는 문자열, `source` 는 object, `prompts` 는 null 또는 object(5개 키), `failure_target_id` 는 1차와 같음(null, 없음, 빈 문자열은 생략, Nil UUID 와 템플릿과 자기 id 는 거부).

### 3.4 핸들러 구조

세 핸들러는 `error` 를 돌려주며 오류는 관문을 닫지 못한 경우(회차 종료 푸시, 이동 설정, 변수 쓰기, 방문자 글 읽기 실패)에만 낸다. `execute.go` 는 오류면 `return nil, err`(activeflow 정지), 아니면 `ActionNext`.

공용(`actionhandle_verification_common.go`):

- `verificationCloseRound`: `PushStack(finish)`. 실패하면 오류.
- `verificationGoToTarget(targetID)`: `stackmapHandler.GetAction(StackMap, CurrentStackID, targetID, false)` 로 찾아 `ForwardStackID`, `ForwardActionID` 를 쓰고 `updateStackProgress`. 못 찾으면 `(false, nil)`, 설정 실패는 오류.
- `verificationScrubText`: `voipbin.conversation_message.text` 를 비운다. 실패하면 오류.
- `verificationPrompt(tmpl *string, key, defaults)`: 템플릿 선택(nil 기본, 빈 문자열 무발송), 변수 복사본에서 `verify.code` 와 방문자 글 변수를 비우고 `SubstituteOption` 으로 치환, 공백뿐이면 무발송, 300 초과면 그 키의 기본 문구, `ConversationV1MessageSend`. 실패는 로그만(문구는 로그에 쓰지 않음).
- `verificationClassifyPhone(text)`(D8, `phone | invalidPhone | other`)와 `verificationIsCodeShape(text)`(공백과 하이픈을 뺀 숫자 4~8자리)와 둘의 합인 `verificationSensitive(text)`(D18).
- 신뢰 확인은 `smsCodeResolveConversation` 을 그대로 쓴다.

`verification_check`: 옵션 읽기와 검증(실패하면 문구 없이 회차 종료, 저장소 접근 없음) → 신뢰 확인(실패하면 `none_target_id`) → `ProgressGet`(오류는 미인증) → 인증됨이면 `nil`(다음 액션), 코드 대기(만료 포함)면 `pending_target_id`, 아니면 `none_target_id` 로 이동(못 찾으면 회차 종료).

`phone_number_collect`: 옵션 읽기와 검증(실패하면 회차 종료) → 신뢰 확인(실패하면 문구 없이 회차 종료) → 방문자 글 변수 읽기(실패는 오류) → 판정. 올바른 번호: `Register(정규화, 원문)` 뒤에 `SetVariable({voipbin.collect.phone_number: 번호, voipbin.conversation_message.text: ""})` 한 번, 실패는 오류, 성공이면 `nil`. 번호처럼 보임: 원문을 `Register` 하고 `invalid_number` 문구 후 회차 종료. 그 밖: `ask_phone` 문구 후 회차 종료.

`sms_verification`(`smsVerificationRun{log, af, opt, limit = 1 + max_retries, trusted}`):

1. 옵션 읽기와 검증(`smsVerificationLoadOption`: 빈 문자열 `failure_target_id` 는 지운 복사본으로 읽음). 실패하면 `terminateUntrusted`(실패 변수 쓰기, 이동 또는 문구 없는 회차 종료. 저장소 접근 없음, 플래그 없음).
2. `smsCodeResolveConversation`. 실패하면 `terminateUntrusted(reason)`.
3. `trusted = true`. `VerificationFailureGet`: 사유가 있으면 `reenter(reason)`(플래그를 다시 쓰지 않고 실패 변수와 이동 또는 `failed` 문구). 읽기 오류는 로그 후 계속.
4. `ProgressGet`(오류는 `none` 으로 보고 로그). `verified` 면 `nil`.
5. `pending` 이면 `check`, 아니면 `issue`.

`issue`: 별도의 선행 정규화는 하지 않는다(`smsCodeIssueRun` 이 첫 단계에서 정규화하고 번호와 원문을 `logredact.Register` 로 등록하며 실패하면 `ReasonInvalidNumber` 를 돌려주고 이는 `terminate(invalid_number)` 가 된다). `smsCodeIssueRun`(`withStoredState = false`, `CodeTimeout`, `KeepExpired`, `ConversationLimit = limit`)의 결과 중 `Reason` 과 `Detail` 만 읽고 `Vars` 는 쓰지 않는다(`ReasonAlreadyFailed` 같은 내부 사유가 변수로 새지 않게 한다. 성공 변수만 `Vars` 를 쓴다). reserve 의 `failed` 결과는 `Reason = ReasonAlreadyFailed`, `Detail = 플래그의 사유` 로 돌아오고 `reenter(Detail)` 로 간다. 분기는 2.2 의 D3, D13, D16 을 따른다. 쿨다운(`rate_limited`) 등 reserve 거절 뒤에는 `ProgressGet` 을 한 번 더 읽어 보류 코드(`State`, `PendingPhone`)와 `ConversationIssues` 를 본다: 보류 코드가 있으면 같은 번호면 `code_sent`, 다르면 `retry`, 없으면 쿨다운은 `ConversationIssues >= limit` 이면 `terminate(retries_exhausted)`, 아니면 `retry`. 이 두 번째 읽기가 오류이면 보류 코드 없음, 카운터 0 으로 보아 `retry`(쿨다운)나 사유대로의 실패(그 밖의 한도)로 처리한다. 성공: 결과 변수 쓰기, `code_sent` 문구, 회차 종료.

`check`: 방문자 글 변수 읽기(실패는 오류). 코드 모양이면(`verificationIsCodeShape`, 공백과 하이픈을 뺀 숫자 4~8자리) 구분 문자를 뺀 값(예: `123 456` 은 `123456`)을 `Register` 하고 `VerificationAttempt` 에 넘기며, 아니면 빈 문자열을 넘긴다. 결과 분기: `success` 는 결과 변수, `verified` 문구, 글 비우기(D18), `nil`. `already_verified` 는 글 비우기 후 `nil`. `mismatch` 는 `wrong_code`. `locked` 는 `retry`. `locked_final` 는 `terminate(retries_exhausted)`. `expired` 는 `terminate(code_expired, dropState)`. `none` 은 D14. 오류는 `terminate(internal)`.

`terminate(reason, dropState)`: 지표와 로그(사유만) → `VerificationFail`(오류는 로그, `verified` 로 돌아오면 인증됨으로 보고 글 비우기 후 `nil`, D21) → 실패 변수 쓰기(`verify.issue_result=failed`, `verify.issue_reason`, 저장소 기준 `verify.state` 와 `verify.expire_at`) → `failure_target_id` 가 있으면 `verificationSensitive` 일 때 글 비우기 후 이동(못 찾으면 아래로) → 신뢰된 대화면 `failed` 문구 → 회차 종료.

치환: `substituteActionOption` 은 `sms_verification` 과 `phone_number_collect` 에서 `message`, `prompts` 를 떼어 둔 나머지를 방문자 글 변수와 `verify.code` 를 빈 문자열로 둔 복사본으로 치환한다(`phone_number` 는 이 치환으로 번호가 된다). `message` 는 `verify.code` 를 자리표시자로 둔 복사본으로 치환하고 `prompts` 는 템플릿 그대로 복원한다. `verification_check` 는 일반 치환.

지표: 기존 `sms_verification_total{outcome}` 에 outcome 을 `expired`, `locked_final` 등으로 더하고, 새 카운터 `phone_number_collect_total{outcome}`, `verification_check_total{outcome}` 를 둔다(고정 열거, 방문자 값 없음).

### 3.5 OpenAPI, 문서, 카탈로그

- `openapi.yaml`: type enum 두 곳과 oneOf 설명 줄에 두 type 을 더하고 `FlowManagerActionOptionVerificationCheck`, `FlowManagerActionOptionPhoneNumberCollect` 를 만들며 `FlowManagerActionOptionSMSVerification` 을 2.3 표대로 바꾼다(`phone_number` required, `maxLength` 256, `max_retries` 0~4 default 0, `code_timeout` 10~600 default 300, prompts 5개 키 각 `maxLength` 300). 생성은 `go generate`(openapi-manager 먼저, 다음 api-manager). 범위와 `maxLength` 가 Go 상수와 같음은 api-manager 의 왕복 테스트가 확인한다.
- RST 네 파일과 빌드 산출물: 세 액션의 옵션 표, 동작, 표준 배치와 경로표(2.4), 변수와 사유(`code_expired`, `retries_exhausted` 의 뜻), `verify.*` 접두사 관례, 원자 액션과 섞어 쓰지 않는 것, 같은 번호 10분 3회 한도.
- `actioncatalog`: 항목 세 개(필드는 옵션 구조체와 `TestActionCatalogFieldsMatchOptionStructs` 로 대조). `sms_verification` 설명에는 `phone_number`, `max_retries` 기본 0, `code_timeout` 을 쓴다. builder 테스트는 세 type 의 노출과 `sensitive` 표시(`sms_verification` 만)와 매체 표기를 확인한다.
- `docs/examples/sms-verification-flow.json`: 표준 배치(2.4)의 세 액션 구성. `example_flow_test.go` 가 이 파일을 검증하고 "인증된 회차가 F 에 닿지 않음" 을 `next_id` 와 `stop` 구조로 확인한다.

### 3.6 하지 않는 것

2.5 와 같다. 추가로 설계 과정 표현(최종안, 기본안, 결정자)을 사용자 문서(RST)와 코드 주석에 쓰지 않는다.

### 3.7 테스트 목록(인수 조건과 검증 기준)

| 검증 | 테스트(서비스, 파일 또는 이름) |
|---|---|
| V1 원자 액션 무변경 | 기존 `actionhandle_sms_code*_test.go`, `cachehandler/verification*_test.go`(수정 없이 통과). 새 테스트: `VerificationStatusGet` 이 만료한 pending 을 none 으로, reserve 가 `KEYS[8]` 에 값이 없을 때 이전과 같게 동작 |
| V2 `sms_verification` | `actionhandle_sms_verification_test.go` 재작성: 동작 1~5 각 경로(발급, 확인 성공, 틀림, 소진 후 retry, 소진 후 실패, 만료 실패, 플래그 재진입), `max_retries` 0 과 4, `max_attempts` 1 과 3, `code_timeout` 10 과 600(PEXPIRE), 코드가 아닌 입력과 다시 보낸 번호의 시도 차감, 쿨다운 재안내(보류 코드 있음과 없음, 두 번째 읽기 오류), 사유별 실패와 플래그(서버 저장소, 변수 아님, 수명), `internal` 은 플래그 없음과 다음 메시지의 재시도, 인증됨 단락, 번호 정규화 실패, 코드 대기 회차에서 `phone_number` 가 빈 문자열로 치환되어도 확인이 성공(실행 시 재검증), D20(`message` 기본과 코드 덧붙임), D21(`VerificationFail` 이 `verified` 를 돌려주면 인증됨으로 진행), D22(치환 뒤 300 초과 시 그 키의 기본 문구) |
| V3 check 와 collect | `actionhandle_verification_check_test.go`(세 출구, 만료한 pending, 실패한 대화의 미인증 출구, 대상 못 찾음, 저장소 오류, 신뢰 불가 대화에서 저장소 호출 0회), `actionhandle_phone_number_collect_test.go`(세 판정, 변수 쓰기와 글 비우기, 신뢰 불가 대화), `verificationSensitive` 의 경계(코드 모양, 번호 모양, 일반 질문 보존) |
| V4 동시성 | `actionhandle_sms_verification_race_test.go` 재작성(`-race`, miniredis 위의 실제 cachehandler): 병렬 발급, 병렬 오답, 병렬 재발송 소진, 시도 소진과 번호의 병렬, 만료 직후 병렬. `cachehandler` 의 `attemptScript`, `VerificationFail`, reserve 플래그 단위 테스트 |
| V5 누출 | `Test_smsVerification_noLeak`, `Test_phoneNumberCollect_noLeak`: DebugLevel 실제 로그 버퍼에 전체 번호와 코드 없음(치환된 `phone_number` 옵션과 `voipbin.collect.phone_number` 변수 포함), 저장 옵션과 변수에 코드 없음, prompts 의 `${verify.code}` 는 빈 값. `logredact` 새 변수 키(기존 `length_test.go` 포함) |
| V6 검증 | `models/action` `Test_Validate*`(세 액션의 경계값, null, 음수, 소수, 문자열, 템플릿, 길이, 자기 참조, `requirePhone` 의 두 값), `actionhandler` `ValidateActions` |
| V7 계약 일치 | 메타 골든(세 type 의 Exposure 와 FlowKind, 원자 액션 불변), `TestOptionRegistry` 류, openapi 왕복(`flow_sms_verification_option_test.go`), ai-manager 카탈로그와 builder, 예제 Flow |
| 실행 연결 | `execute_test` 의 세 type case(핸들러 오류면 activeflow 정지, 정상이면 `ActionNext`), `actionDispatchTarget`, `verifyActionType` 이 모든 참조에서 세 type 을 통과, `substituteActionOption` 의 새 분기(방문자 글과 `verify.code` 가 빈 값, `prompts` 와 `message` 복원), 지표 카운터 등록 |

### 3.8 구현 순서와 검증

1. 모델, 상수, 검증, 저장소(테스트 선행, 원자 액션 기존 테스트 통과 확인). 2. `smsCodeIssueRun` 과 `smsCodeVerifyCode` 의 추출. 3. 핸들러와 치환과 `execute.go`. 4. openapi 와 생성물, 카탈로그. 5. 문서와 예제. RST 는 `cd bin-api-manager/docsdev && rm -rf build && python3 -m sphinx -M html source build` 로 클린 빌드하고 `git add -f bin-api-manager/docsdev/build/` 로 RST 와 함께 커밋한다. 각 서비스에서 `go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m` 를 돌리고 flow-manager 는 `go test -race ./pkg/activeflowhandler/ ./pkg/cachehandler/` 를 더한다. 루트 `scripts/check-*.sh` 도 실행한다.

### 3.9 구현에서 확정한 차이

설계 리뷰 뒤 구현하면서 3.1~3.8 과 달라진 점이다. 계약(2.3)은 바뀌지 않았다.

- `VerificationFail` 은 시각 인자 없이 `(ctx, conversationID, reason, dropState)` 이며, `failScript` 는 `SET ... NX` 로 쓴다. 한 대화의 첫 사유가 남고, 병렬 메시지의 뒤 실패가 사유를 덮어쓰지 않는다.
- `smsCodeVerifyCode` 는 추출하지 않았다. `sms_verification` 은 `VerificationAttempt` 결과로 자기 변수를 만들며 원자 액션의 코드와 테스트는 한 줄도 바뀌지 않는다.
- `phone_number_collect` 핸들러는 `actionhandle_verification_check.go` 에 함께 있다.
- 발급 단계에서 `phone_number` 가 비었거나 치환되지 않은 템플릿이면(같은 회차에서 병렬 메시지가 상태를 먼저 소비해 번호를 받은 적 없이 `sms_verification` 에 닿은 경우) 발송, 카운터, 실패 기록 없이 `retry` 문구로 회차를 끝낸다.
- `verification_check` 는 인증됨 출구에서 방문자 글을 비우지 않는다(부작용 없음). 글을 비우는 곳은 `phone_number_collect` 와 `sms_verification` 이다. 병렬 중복 메시지의 코드 글이 인증된 대화의 본 흐름에 글로 닿을 수 있으나 그 코드는 이미 소비되었다.
- 같은 번호를 한 번에 여러 번 보내는 경우(병렬 중복)는 코드 대기 중의 입력이 틀린 시도 1회라는 계약 때문에 시도를 소진해 실패가 기록될 수 있다.
- 지표: `sms_verification_total{outcome}`(verified, code_sent, wrong_code, retry, failed, error), `verification_check_total{outcome}`(verified, pending, none, error), `phone_number_collect_total{outcome}`(collected, invalid_number, ask_phone, ignored, error).
- 테스트: 세 액션은 표준 배치(2.4)의 실제 순서대로 실행하는 하네스(`actionhandle_verification_env_test.go`)에서 실제 저장소(miniredis)와 실제 변수 핸들러로 돌린다. 동시성(`-race`)과 로그 누출은 `actionhandle_sms_verification_race_test.go`.
