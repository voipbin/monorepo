# VOIP-1811 sms_verification 묶음 액션

기준: 구현 착수 시점의 main.
원자 액션 `sms_code_issue`, `sms_code_verify` 의 설계는 `VOIP-1807-webchat-sms-verification-design.md`, `VOIP-1807-sms-code-length-design.md`, `VOIP-1809-sms-code-issue-message-template-design.md` 를 따르며 이 문서는 그 위에 얹는 묶음 액션만 다룬다.
문서는 1장 이슈 확인/분석, 2장 디자인(옵션, 동작, 결정), 3장 설계(구체 구조와 테스트 목록)로 쓴다. 2장의 옵션과 문구는 확정되었다.

## 1. 이슈 확인/분석

### 1.1 전제 검토: 유효

요구 사항의 주장을 틀렸다고 가정하고 최신 origin/main 에서 확인했다.

| 주장 | 확인한 코드 | 결과 |
|---|---|---|
| 원자 액션 두 개가 이미 머지됨 | 원자 액션을 추가한 PR 들이 모두 머지됨. `action.go:255`, `:261`, `option.go:403-413` | 일치 |
| 웹챗은 방문자 메시지마다 새 activeflow | VOIP-1807 설계 1.1 의 근거(conversation-manager `message.go` 의 `executeActiveflow`) | 일치(재확인 불필요, 그 PR 이 머지됨) |
| 상태는 flow-manager Redis, conversation id 키 | `pkg/cachehandler/verification.go`(`verify:state:<conversation_id>` 등) | 일치 |
| `MaxAttempts` 가 3 으로 고정 | `cachehandler/verification.go:161` 이 `verification.MaxAttempts` 를 reserve 스크립트 ARGV 14 로 넘김. 스크립트는 그 값을 해시 필드 `attempts`(남은 시도)의 초기값으로 쓰고 verify 스크립트는 `HINCRBY attempts -1` 로 차감 | 일치. 단 값이 발급 때 해시에 저장되므로 발급마다 다른 초기값을 넘길 수 있다(2.1 쟁점 4) |
| `ConversationMax` 5 가 발급 횟수 상한 | `cachehandler/verification.go:152` 가 reserve 스크립트 ARGV 5 로 넘기고 스크립트가 `verify:conv:<id>` 카운터와 비교(`rate_limited`, detail `conversation`) | 일치. 호출마다 더 작은 값을 넘길 수 있다 |
| PushStack 위치 | `activeflow.go:143` | 일치 |
| 옵션 치환이 액션 실행 전에 일어나 저장됨 | `db.go:323` 이 호출하는 `substituteActionOption`(정의와 `sms_code_issue` 분기는 `actionhandle_sms_code.go:449`, 새 type 분기는 여기에 넣음), `db.go:330` `updateCurrentAction` | 일치. 방문자 입력이 옵션에 치환되면 `executed_actions` 로 나간다 |
| 액션 등록 지점 | `execute.go`(switch), `meta.go:121-122`, `option_registry.go`, `meta_golden_test.go`, `example_flow_test.go`, `validate_test.go`, `logredact/main.go`, ai-manager `actioncatalog/main.go:245,251` | 일치 |
| 열린 중복 작업 없음 | 열린 PR 과 머지된 PR 에 같은 작업이 없고, flow-manager 최근 30 커밋에 같은 이름이 없음 | 해당 없음(중복 없음) |

틀린 주장은 찾지 못했다. 착수 시점에 확인하지 못했던 세 가지는 이 분석이 답한다.

- PushStack 으로 펼친 액션과 Redis 상태의 원자적 맞물림: 불가능하다. 1.2 에서 이유와 대안을 쓴다.
- 번호와 코드의 오판정: 번호 입력은 `+` 로 시작해야 하므로 코드(숫자만)와 겹치지 않는다. 남는 위험은 `+` 없는 번호를 코드 길이와 같은 자리수로 보낸 경우이며 2.5 에서 다룬다.
- 웹챗 외 채널: `MapRequiredMediasByType` 에 값이 없거나 매체가 맞지 않으면 `verifyActionType`(`execute.go:366-395`)이 false 를 돌려주고 호출부(`execute.go:141-144`)가 오류 없이 액션을 건너뛰어 다음 액션으로 진행한다. 원자 액션(`MediaTypeNonRealTimeCommunication`)은 call, none 참조에서 이렇게 조용히 건너뛰어지며 `verify.*` 변수는 설정되지 않는다(fail-open). 묶음 액션은 인증 관문이므로 이를 받아들이지 않는다. 필요 매체를 `MediaTypeNone`(모든 참조에서 실행)으로 두고 핸들러가 conversation 이 아닌 참조를 `not_supported` 로 처리해 `failure_target_id` 이동 또는 회차 종료로 닫는다(fail-closed, 2.3). 건너뛰기에 의존하는 Flow 는 `verify.*` 가 비어 있으면 미인증으로 취급해야 한다.

### 1.2 구현 방식 비교 (쟁점 1)

| 기준 | A. PushStack 으로 펼침 | B. 내부 함수 직접 호출 (선택) |
|---|---|---|
| 재사용 | 원자 액션, `conversation_send`, `branch` 를 그대로 씀 | 원자 액션의 핵심 함수(발급, 확인)를 재사용하고 안내 발송은 `ConversationV1MessageSend` 한 줄 |
| 단계 전이 원자성 | 어느 액션을 펼칠지의 판정이 저장소 상태 읽기에 의존하고 그 읽기와 실행 사이에 상태가 바뀔 수 있다 | 입력의 모양(번호, 코드, 그 밖)으로 호출할 Lua 연산을 먼저 정하고, 상태 의존 판정은 Lua 결과로 한다. 상태 읽기(`VerificationStatusGet`)는 비원자이므로 안내 문구의 선택과 `verified` 단락(2.3)에만 쓰고 저장소 변경에는 쓰지 않는다. 원자 액션은 오류를 반환하지 않고 발송 실패 때 취소도 핸들러 안에서 하므로 A 도 부분 실패 복구는 가능하며, A 의 실질적 약점은 누출면과 분기 노드 수다 |
| 로그와 저장 옵션 누출면 | 펼친 `sms_code_issue` 의 `phone_number` 옵션에 방문자 입력이 치환되어 `executed_actions`, activeflow GET, webhook, Debug 로그로 나간다. 확인 액션의 `code` 옵션도 같다. 원자 액션을 쓰는 지금 Flow 의 누출면을 그대로 만든다 | 방문자 입력을 옵션이 아니라 변수 `voipbin.conversation_message.text` 에서 핸들러가 직접 읽는다. 저장 옵션에는 문구와 설정만 남고 번호와 코드가 없다 |
| 분기 | `branch` 는 변수 값 문자열 매칭이라 결과 가짓수만큼 노드와 대상 id 가 필요하다. 결과마다 분기 노드가 필요하다 | Go 의 분기 |
| 테스트 | 실행 루프 전체가 필요하다 | 핸들러 단위(gomock, miniredis) |
| 원자 액션 동작 무변경 | 무변경 | 발급 핵심을 공유 함수로 추출하되 기존 테스트가 무변경으로 통과해야 한다(검증 항목 V1) |

결정: B. 근거는 누출면과 단계 전이 원자성이다. 방문자 입력을 옵션으로 받지 않는다는 점이 인수 조건 5(저장 옵션에 인증번호 없음)를 구조로 보장한다.

### 1.3 영향 범위

수정(PR 하나): bin-flow-manager(`models/action` Type, TypeListAll, MapRequiredMediasByType, option, option_registry, option_validate, meta, meta_golden_test; `pkg/actionhandler/action.go` 의 저장 시 검증 switch(현재 `sms_code_issue` 의 `code_length` 검증 위치, 새 case 로 옵션 검증 V6 을 구현); `pkg/cachehandler/verification.go` 와 `pkg/dbhandler`(`ReserveParams` 에 `MaxAttempts`, `ConversationLimit` 필드 추가(0 이면 현재 상수), `VerificationStatusGet` 이 pending 일 때도 번호를 돌려주고 대화의 발급 횟수(`verify:conv`)를 함께 돌려줌(번호 비교에 필요. 변수 주입은 verified 일 때만 번호를 쓰므로 영향 없음)); bin-ai-manager `pkg/builderhandler`(코드 변경 없음, 동작 확인과 테스트 추가만: `flow_prompt.go:41-52` 의 `mediaLabel` 은 `MediaTypeNone` 이면 "any" 로 표기, `flow_validate.go:158-181` 의 `checkMediaMixed` 는 None 을 무시, 아래 트레이드오프); `pkg/logredact/main.go`(액션 type 문자열 상수, `markers`, `isSMSCodeAction` 이 type 으로 마스킹 대상을 고르므로 새 type 을 등록하고 단위 테스트로 고정); `models/verification` 사유와 변수 상수; `pkg/cachehandler/verification.go` 호출마다 제한을 받는 인자; `pkg/dbhandler` 감싸기; `pkg/activeflowhandler` execute.go 분기, 새 핸들러, `substituteActionOption` 분기, actionDispatchTarget, 메트릭; `pkg/actionhandler` 검증 테스트와 example_flow_test; `pkg/logredact` 테스트; docs/domain.md, docs/operations.md, docs/examples, 이 문서), bin-openapi-manager(openapi.yaml, gens), bin-api-manager(gens, docsdev RST(`flow_struct_action.rst`, `flow_overview.rst`, `flow_tutorial_scenario.rst`, `variable_variable.rst`)와 build), bin-ai-manager(`actioncatalog/main.go`). 편집기 레인(monorepo-javascript)은 이 카드의 범위 밖이며 최종 계약(2.2)을 읽는다.

숨은 가정과 위험:

1. `max_retries` 카운터는 `verify:conv:<id>`(24시간 TTL)를 원자 액션과 공유한다. 코드 단위가 아니라 conversation 단위 누적이다. 인증 후 30분이 지나 다시 인증할 때 이전 발급이 카운터에 남아 있다. 이는 한도의 목적(문자 폭탄 방지)과 같아 그대로 두고 문서화한다. 고객 영향: 인증 유지는 30분(`VerifiedTTL`), 발급 카운터는 24시간이라 기본 `max_retries` 2(총 3 발급)인 Flow 에서 첫 인증에 1 발급을 쓴 방문자가 30분 뒤 다시 인증하면 남은 발급이 줄어 `retries_exhausted` 를 24시간 안에 만날 수 있다. 첫 인증에 3 발급을 쓴 방문자가 30분 뒤 다시 인증하면 24시간 동안 막힌다(`max_retries` 0 이면 첫 인증 한 번으로 이미 한도라 재인증이 24시간 불가). 한도가 찬 방문자가 verified 만료 뒤 일반 질문만 보내도 입력과 무관하게 `retries_exhausted` 로 종료되므로 `failure_target_id` 로 상담 인계를 두는 시나리오를 튜토리얼에 쓴다. 튜토리얼에 시나리오로 적는다.
2. 번호당 제한(`Number10mMax` 3, `Number24hMax` 10)이 `max_retries` 보다 먼저 걸릴 수 있다. 같은 번호에 10분 안에 4번째 발급은 `max_retries` 가 4 여도 거부된다. 이 거부는 재시도 소진과 같이 종료 처리한다.
3. 안내 문구(`prompts`)와 SMS 본문(`message`)에 `${voipbin.conversation_message.text}` 를 넣으면 방문자가 입력한 번호나 코드가 저장 옵션에 들어가고 `prompts` 는 방문자에게 되돌려 보내지며 `message` 는 방문자가 통제한 텍스트가 고객 발신번호의 SMS 본문으로 나간다. 둘 다 이 변수를 빈 문자열로 강제한다(2.4).
4. 인증이 성립한 회차는 같은 activeflow 에서 다음 액션으로 계속 진행하므로 후속 액션이 `voipbin.conversation_message.text` 로 방금 입력한 코드를 본다. 번호나 코드 시도를 처리하고 진행하는 회차에서만 이 변수를 빈 문자열로 덮어쓴다(2.3). 후속 AI 액션은 그 회차의 방문자 질문을 받지 못하지만 그 회차의 입력은 코드였다. 이미 인증된 상태의 재진입은 변수를 건드리지 않는다.
5. 같은 conversation 에서 `sms_verification` 과 원자 액션을 섞어 쓰면 `verify:conv` 카운터와 시도 횟수를 공유해 `max_retries` 의 의미가 어긋난다. 한 Flow 에 섞어 쓰지 말라고 문서에 적는다(기술적으로 막지 않는다).
6. 발송이 거절되어 취소되면(`smsCodeMapSendError` 의 환불하지 않는 오류, 예 `DESTINATION_INVALID`) 재시도 횟수 1 이 소모되고, 새 발급이 만든 pending 이 취소되면서 이전의 유효한 코드도 함께 사라진다(기존 원자 액션과 같은 동작). `max_retries` 가 0 이나 1 이면 번호 오타 한 번이 실패에 이를 수 있다. 번호 형식 오류는 저장소를 호출하기 전에 걸러 횟수를 소모하지 않는다.
7. 환불(`cancel` 의 `DECR`)은 `verify:conv` 의 TTL 을 다시 설정하지 않고 호출마다 낮춘 한도와 상호작용한다. 코딩 단계에서 환불 뒤 한도 동작을 테스트로 고정한다(V3).
8. 기본 문구 언어는 영문이다(제품 기본). 한국어 고객은 prompts 로 덮어쓴다.

매체 트레이드오프: `MediaTypeNone` 은 builder 카탈로그에 "any" 로 보이고 call 전용 액션과 섞여도 경고가 나지 않는다. `MediaTypeNonRealTimeCommunication` 은 builder 표기가 정확하지만 call, none 참조에서 인증 관문이 조용히 건너뛰어진다(fail-open). 인증 관문의 보안이 표기 정확성보다 크므로 None 으로 하고, 카탈로그 설명에 웹챗 전용임과 그 밖의 참조에서는 `not_supported` 로 닫힌다고 쓰며 builder 테스트(카탈로그와 검증)를 추가한다.

### 1.4 차단 조건 점검

공용 메시지 소비자 변경 없음, 새 서비스 없음, 고객 단위 새 설정 없음(상한은 상수 안에서 낮추기만 함), DB 마이그레이션 없음, 실제 SMS 발송 없음(테스트는 mock), 원자 액션 동작 변경 없음. 기본안에 없는 옵션은 필요하지 않았다(2.2 의 차이 목록 참조).

### 1.5 검증 기준 (코딩 단계에서 테스트로 옮김)

V1 원자 액션 기존 테스트 무변경 통과. V2 전이 표(2.3)의 모든 줄. V3 동시 메시지(같은 conversation 병렬 발급, 병렬 오답, 병렬 재발송, 병렬 정답)에서 중복 발급 없음과 한도 준수, 환불 뒤 낮춘 한도의 동작, `-race`. V4 prompts 의 `${verify.code}` 와 `${voipbin.conversation_message.text}` 가 비어 치환되고 값이 변수로 주입되어 있어도 마찬가지. V5(후속 액션으로 진행하는 경로의 변수 범위. 안내만 보내고 끝나는 경로의 입력 텍스트 변수는 로그 마스킹으로 고정) 로그 버퍼, 저장 옵션(CurrentAction, ExecutedActions), `verify.phone_number`(인증 성공 시 E.164 전체, 의도된 값) 외의 변수에 전체 번호와 코드가 없음(인증 성공 회차의 `voipbin.conversation_message.text` 덮어쓰기 포함, message 와 prompts 에 방문자 텍스트 변수를 넣어도 비어 있음). V6 저장 시 검증 거부 규칙. V7 OpenAPI 제한과 Go 상수의 일치(`max_retries` 의 0 이 OpenAPI nullable, api-manager 생성 타입, 카탈로그 왕복에서 유지됨. prompts 7개 키 목록과 기본 문구를 Go 상수와 대조), 카탈로그 일치, 메타 골든, 예제 Flow.

## 2. 디자인

### 2.1 결정 요약

| # | 쟁점 | 결정 | 근거 |
|---|---|---|---|
| 1 | 구현 방식 | 내부 함수 직접 호출(1.2) | 누출면, 원자성 |
| 2 | prompts 형태 | 객체 하나(`prompts`), 키 7개. 각 값은 생략하면 기본 영문, 빈 문자열이면 그 단계에서 메시지를 보내지 않음. 길이는 키마다 UTF-16 300 이하(저장 시 템플릿 기준 검증, 실행 시 치환 뒤에도 검사하고 넘으면 그 키의 기본 영문으로 대체하며 로그에 문구 원문을 남기지 않음). 치환은 저장 시점이 아니라 핸들러가 보내기 직전에 최신 변수로 하며 `verify.code` 와 `voipbin.conversation_message.text` 는 빈 문자열로 강제 | 개별 옵션 7개는 노드 속성 목록을 부풀리고 AI builder 카탈로그가 길어진다. 객체는 편집기에서 한 묶음. 길이 300 은 SMS 본문 상한과 같은 값이며 대화 메시지 길이에 대한 실측 근거는 없어 보수적으로 둔다. 언어 선택 옵션은 만들지 않는다(기본안에 없고, 고객이 문구를 직접 넣을 수 있음) |
| 3 | 인증된 상태로 재진입 | 저장소를 읽어 `verified` 면 아무 메시지도 보내지 않고 바로 다음 액션으로 진행(변수 `verify.state` 는 `variable_set` 으로 위조될 수 있어 판정에 쓰지 않는다). `verified` 문구는 인증이 성립한 그 회차에서만 보낸다 | 매 메시지마다 "인증되었습니다"가 반복되면 방해. 변수는 activeflow 생성 시 이미 주입됨 |
| 4 | `max_attempts` 반영 | 발급 호출이 `ReserveParams.MaxAttempts`(0 이면 3)를 reserve 스크립트 ARGV 14 로 넘긴다. 값은 해시의 `attempts` 에 이미 저장되므로 저장소 구조 변경 없음. 범위 1~3(상한은 시스템 `MaxAttempts`). 변경 전에 저장된 상태는 이미 3 이 저장되어 있어 영향 없음. `sms_code_verify` 는 같은 필드를 차감하므로 공존 | 상한을 높이는 옵션을 만들지 않음(제품 방침) |
| 5 | 재시도 카운트 | 별도 저장 없이 기존 `verify:conv:<id>` 를 쓴다. 호출마다 한도 `min(max_retries+1, ConversationMax)` 를 reserve 스크립트 ARGV 5 로 넘겨 검사와 증가가 같은 Lua 안에서 원자적으로 일어난다 | 병렬, 무순서 메시지에서도 한도를 넘지 않음. 새 키와 TTL 이 필요 없음 |
| 6 | 단계 판정 | 2.5 | 입력 모양으로 연산을 정한다: `+` 로 시작하면 번호 시도, 숫자만 4~8 자리면 코드 시도. 둘이 겹치지 않는다. 길이 일치는 저장소가 판정한다. 재발송 요청은 번호를 다시 보내는 것이며 특정 단어를 두지 않는다 |
| 7 | Exposure | `sensitive`, Flow 종류 `continue`, 필요 매체 `MediaTypeNone`(1.1). AI Flow builder 는 sensitive 노드에 확인을 요구하는 기존 경로를 그대로 탄다 | SMS 를 보내므로 `sms_code_issue` 와 같음 |
| 8 | 실패 변수 | 기존 `verify.issue_result`, `verify.issue_reason` 을 재사용하고 새 사유 `retries_exhausted` 하나를 추가한다. 이동 때 `verify.state`, `verify.expire_at` 도 저장소 기준으로 쓴다 | 소비 Flow 가 한 가지 변수로 분기 |

### 2.2 최종 액션 계약

```json
{
  "type": "sms_verification",
  "option": {
    "source": {"type": "tel", "target": "+15550100000"},
    "message": "Your verification code is ${verify.code}",
    "code_length": 6,
    "max_attempts": 3,
    "max_retries": 2,
    "prompts": {
      "ask_phone": "Please enter your phone number with the country code, for example +15550100001.",
      "code_sent": "We sent a verification code by SMS. Please enter it here. If you did not receive it, send your phone number again.",
      "invalid_number": "That phone number is not valid. Please enter it with + and the country code, for example +15550100001.",
      "wrong_code": "That is not a valid code. Please check the SMS we sent and enter the code again.",
      "retry": "We could not complete this step. Please wait a moment, then send your phone number again to get a new code.",
      "failed": "We could not verify your phone number. Please try again later.",
      "verified": "Thank you. Your phone number is verified."
    },
    "failure_target_id": "6f1c7a3e-2b4d-4c8a-9e51-0a7d3b5c9f12"
  }
}
```

옵션 표:

| 이름 | 타입 | 범위 | 기본값 | 비고 |
|---|---|---|---|---|
| `source` | tel 주소 | 소유 번호 | 고객 기본 발신번호 | 원자 액션과 같은 규칙(`source_*` 사유) |
| `message` | string | 치환 뒤 UTF-16 300 이하 | 코드만 발송 | VOIP-1809 규칙 그대로(`${verify.code}` 가 코드로 치환, 없으면 끝에 붙임) |
| `code_length` | int | 4~8 | 6 | `ValidateSMSCodeLength` 재사용 |
| `max_attempts` | int | 1~3 | 3 | 코드 하나당 오입력 허용 횟수. 0 또는 생략은 3. 4 이상은 저장 시 거부 |
| `max_retries` | int(포인터, nullable) | 0~4 | 2 | 첫 발송 뒤 재발송 횟수. 0 은 재발송 없음이며 생략(기본 2)과 다르다(`max_attempts` 의 0 은 기본값이라 의미가 반대). 편집기와 카탈로그는 비우면 키를 보내지 않고 "비우면 2" 를 설명에 쓴다. `null` 은 생략으로 본다. 5 이상은 저장 시 거부. 시스템 상한 `ConversationMax` 5 가 총 발송 횟수를 제한하므로 최대 5 발송 |
| `prompts` | object(키마다 포인터 문자열, `null` 은 생략) | 키 7개, 각 300 이하(OpenAPI `maxLength` 300 은 코드포인트 기준의 거친 상한이고 UTF-16 정확 판정은 Go) | 기본 영문(위 JSON) | 모르는 키는 저장 시 거부 |
| `failure_target_id` | uuid(action 참조) | 현재 stack 과 상위 stack 의 액션(`branch` 와 같은 해석). 자기 자신의 id 는 저장 시 거부(V6). 못 찾으면 `failed` 문구와 finish 로 폴백 | 없음 | 비면 `failed` 문구를 보내고 회차를 끝낸다 |

결과 변수: `verify.state`, `verify.expire_at`, `verify.phone_number`(인증 성공 시 E.164 전체), `verify.issue_result`, `verify.issue_reason`, `verify.result`, `verify.remaining_attempts`, `verify.sender_note`. 모두 원자 액션과 같은 이름이며 `verify.issue_reason` 에 `retries_exhausted` 가 추가된다. 인증번호는 어떤 변수에도 쓰지 않는다.

기본안과 달라진 점:

| 항목 | 기본안 | 최종 | 이유 |
|---|---|---|---|
| 필드 추가, 삭제, 이름 변경 | | 없음 | 기본안의 옵션 7개(source, message, code_length, max_attempts, max_retries, prompts, failure_target_id)를 그대로 쓴다 |
| `max_retries` 타입 | 0~4 | 0 을 유효값으로 구분하려고 포인터(생략과 0 을 구별) | 0(재발송 없음)과 생략(기본 2)을 구별해야 함 |
| prompts 의 생략과 빈 문자열 | "생략 시 기본 영문, verified 가 비면 메시지 없이 진행" | 모든 키에 같은 규칙을 적용: 생략은 기본, 빈 문자열은 보내지 않음 | verified 만 특별 취급하면 규칙이 둘 |
| prompts 의 `${verify.code}` | 치환하지 않음 | 빈 문자열로 치환(원문 `${verify.code}` 를 방문자에게 보이지 않음) | 웹챗 노출 방지, 어색한 문구 방지 |
| 사유 변수 | 재사용 | `retries_exhausted` 값 하나 추가 | 재시도 소진과 단순 재발송 간격 제한(`rate_limited`)을 구별 |
| `voipbin.conversation_message.text` | 언급 없음 | prompts 와 message 에서 빈 문자열로 치환, 코드를 입력한 회차에는 인증 성공 뒤 이 변수를 빈 문자열로 덮어씀 | 방문자 번호나 코드가 저장 옵션, 대화, 고객 발신번호 SMS 로 되돌아가는 것을 막음 |
| 필요 매체 | 언급 없음 | 모든 참조에서 실행(call 참조도 `not_supported` 로 닫음) | 인증 관문이 조용히 건너뛰어지는 것(fail-open)을 막음 |
| `max_retries` 이름 | `max_retries` | 유지. 대안: `max_resends`(첫 발송 뒤 재발송이라는 뜻에 더 정확) | 0 의 의미가 `max_attempts` 와 반대라 혼동 여지. 확인된 사항 |
| 재시도 소진과 pending | `failure_target_id` 이동 | 이전 코드가 아직 유효하면 이동하지 않고 같은 번호면 `code_sent`, 다른 번호면 `retry` | 유효한 코드가 있는데 실패로 보내면 안내와 분기가 모순 |

### 2.3 동작

회차(방문자 메시지 하나)마다 이 액션은 한 단계만 처리하고, 인증이 성립하지 않으면 회차를 끝낸다(스택에 `finish` 를 넣고 `ActionNext` 를 돌려줌, `actionHandleStop` 과 같은 방식). 인증이 성립하면 다음 액션으로 진행한다. 저장소와 발송 결과에 따른 정상 분기(인증 실패, 한도, 발송 거절 등)는 오류 없이 변수와 안내로 처리하고 `ActionNext` 를 돌려준다. 단 인증 관문을 닫는 데 쓰는 동작(`finish` 푸시, `failure_target_id` 이동 설정(`PushStack`, `updateStackProgress`), 텍스트 변수 덮어쓰기(`SetVariable`))이 실패하면 오류를 반환해 `execute.go` 가 activeflow 를 `stopWithoutReturn` 으로 닫게 한다. 오류를 삼키면 `ExecuteNextAction` 이 다음 액션을 실행해 미인증 방문자가 관문을 통과하기 때문이다(`actionHandleBranch` 의 `updateStackProgress` 실패 처리는 오류를 삼키므로 그대로 따르지 않는다). 이 경우 방문자는 그 회차에 응답을 받지 못한다(fail-closed).

입력은 변수 `voipbin.conversation_message.text`(trim)이며 핸들러가 직접 읽는다. 순서:

1. 대화 확인: 참조가 conversation 이 아니거나, `ConversationV1ConversationGet` 이 실패하거나, 고객이 다르거나, webchat 이 아니거나, 위젯 id 를 읽지 못하면 신뢰할 수 있는 대화가 아니므로 방문자에게 어떤 문구도 보내지 않고 사유(`not_supported` 또는 `internal`)로 종료 처리한다. 이 경로는 저장소를 읽거나 쓰지 않는다(call 참조에는 conversation id 가 없고 다른 고객의 대화 상태를 읽을 수 없다). `verify.state=none`, `verify.expire_at` 은 빈 값으로 쓴다.
2. 저장소를 읽는다(`VerificationStatusGet`, 비원자. 이 읽기는 `verified` 단락과 안내 문구 선택에 쓰고, 상태 변경에는 쓰지 않는다. 대화의 발급 횟수 `verify:conv`(`Status.ConversationIssues`)도 함께 읽는다). `verified` 면 아무것도 보내지 않고 다음 액션으로 진행한다(입력 텍스트 변수는 건드리지 않는다). `verified` 도 `pending` 도 아니고 발급 횟수가 이 액션의 한도(`min(max_retries+1, ConversationMax)`) 이상이면 입력과 무관하게 재시도 소진이므로 사유 `retries_exhausted` 로 종료 처리한다(방문자가 번호를 다시 보내지 않아도 실패 경로가 실행되며 "번호를 입력하세요" 가 반복되지 않는다). 읽기 실패는 "없음(none)"으로 보며 fail-closed 이다: 인증을 통과시키지 않고, 입력이 번호도 코드도 아니면 `ask_phone`, 발급 한도 거절은 한도 사유로 종료 처리, 쿨다운 거절은 `retry` 로 안내한다. 읽기 실패는 로그만 남긴다.
3. 입력의 모양으로 호출할 연산을 정한다(상태에 의존하지 않는다). 안내 문구의 선택에만 2 에서 읽은 상태를 쓴다.

| 입력 모양 | 연산 | 결과별 응답 |
|---|---|---|
| `+` 로 시작하고 번호 형식(`^\+[0-9][0-9 \-]{5,30}$` 뒤 정규화와 검증)이 맞음 | 발급(예약, 발송, 실패 시 취소). 기존 pending 이 있으면 대체(이전 코드 무효, 시도 횟수 초기화) | 성공: `code_sent`. 실패 사유는 아래 표 |
| `+` 로 시작하나 형식이 틀림(예: 괄호) 또는 `+` 없이 번호처럼 보임(숫자, 공백, `-`, `(`, `)`, `.` 로만 이루어지고 숫자 9자리 이상, 또는 구분 문자를 포함하고 숫자 7자리 이상이면서 아래 코드 행의 모양(공백과 하이픈을 뺀 숫자 4~8자리)이 아닌 경우. 판정 순서는 코드 행이 먼저이며 코드 행이 맞으면 번호로 보지 않는다. `1234 5678` 과 `123-4567` 은 코드) | 호출 없음 | `invalid_number`(시도와 횟수 소모 없음) |
| 숫자 4~8 자리(공백과 하이픈은 제거한 뒤 판정, 예 `123 456`) | 확인(`VerificationVerify`, 코드 자리수 일치는 저장소가 판정) | `success`: 변수 갱신, `verified` 문구 후 다음 액션으로 진행. `mismatch`: `wrong_code`(남은 시도가 있어 그 코드는 유효). `invalid_format`(저장된 코드와 자리수가 다름, 시도 소모 없음): `wrong_code`. `locked`, `expired`: `retry`. `already_verified`(그 사이 다른 메시지가 인증을 끝냄): 메시지 없이 다음 액션으로 진행(번호는 저장소 기준으로 변수에 씀). `none`(상태 소멸, `StateGrace` 안의 만료는 `expired` 로 따로 오며 같은 처리): 2 에서 읽은 상태가 pending 이었다면 `retry`, 아니면 `ask_phone`. `error`(저장소 오류): 종료 처리(사유 `internal`) |
| 그 밖 | 호출 없음 | 읽은 상태가 `pending` 이면 `wrong_code`, 아니면 `ask_phone` |

입력이 번호나 코드 모양(위 표의 앞 두 행 모양)일 때 이 액션이 다른 액션으로 진행하는 모든 경로(`success`, `already_verified`, `failure_target_id` 이동 및 1, 2 단계의 종료 처리에서의 이동 포함)에서는 진행 직전에 `voipbin.conversation_message.text` 를 빈 문자열로 덮어쓴다(후속 액션의 옵션과 `executed_actions` 에 방문자의 번호나 코드가 남지 않게 함). `verified` 단락과 번호도 코드도 아닌 입력(상담 인계 같은 실패 경로가 읽어야 할 일반 질문)은 덮어쓰지 않는다. 덮어쓰기에 실패하면 진행하지 않고 오류를 반환한다. 번호나 코드 시도 뒤 회차가 끝나는 경로(안내만 보내고 끝)에서는 변수가 남지만 후속 액션이 없고 로그는 `logredact` 가 가린다(V5 에서 별도 고정).

남은 발급 횟수 규칙: 안내를 정하기 전에 `limit - count`(`count` 는 2 단계에서 읽은 발급 횟수, 이번 회차에 발급을 시도해 예약이나 발송 거절로 횟수를 소모한 경우 1 을 더함)가 0 이하이고 유효한 pending 이 없으면 새 코드를 받을 수 없으므로 `retry`, 발송 단계 `invalid_number` 안내 대신 사유 `retries_exhausted` 로 종료 처리한다(헛된 재입력을 유도하지 않는다. pending 이 있으면 유효한 코드가 있으므로 이 규칙을 적용하지 않고 해당 안내를 그대로 보낸다). 확인 결과 `mismatch`(남은 시도 있음)는 이 규칙과 무관하게 `wrong_code`(그 코드는 아직 유효). 한도에 도달한 상태에서 pending 이 있고 다른 번호가 거절되면 `retry` 가 pending 이 만료될 때까지 반복될 수 있으며(최대 5분) 만료 뒤 첫 메시지에서 2 단계가 종료 처리한다.

발급 실패 사유별 처리. 예약 단계의 거절(`rate_limited` 의 모든 한도, `daily_cap`)은 기존 pending 을 지우지 않으므로 거절 뒤 상태를 다시 읽는다. 다시 읽은 상태가 pending 이면 유효한 코드가 있어 실패 처리하지 않는다: 요청한 번호와 pending 의 번호가 같으면 `code_sent`(그 번호에 이미 유효한 코드가 있음), 다르면 `retry`(새 번호에는 코드를 보내지 못했고 이전 번호의 코드는 유효하므로 방문자는 그 코드를 입력하거나 잠시 뒤 다시 보낼 수 있다). pending 이 없거나 읽기 실패이면 아래 표 "예약 단계 거절" 행대로 처리한다. 아래 표의 나머지 행은 다시 읽지 않고 처리한다.

확인 경로의 변수는 원자 액션 `smsCodeVerify` 와 같은 규칙(`verify.result`, `verify.remaining_attempts`, `verify.state`, `verify.expire_at`, `verify.phone_number`)으로 결과마다 쓰며 같은 코드를 재사용한다(전이 표의 모든 줄이 V2 에서 기대 변수를 갖는다). 형식 오류로 호출 없이 `invalid_number` 안내만 보내는 경로와 안내만 보내는 경로(`ask_phone`, `wrong_code` 중 코드 아닌 입력)는 `verify.result` 등을 건드리지 않는다. `verify.*` 쓰기 실패는 로그만 남기고 진행한다(판정은 저장소와 핸들러 결과가 하며 변수는 결과 알림이므로 원자 액션과 같다). 텍스트 변수 덮어쓰기와 이동 설정만 오류로 닫는 이유는 그것이 관문과 누출을 직접 막는 동작이기 때문이다.

변수: 발급을 시도한 경우 성공은 `verify.issue_result=sent`, `verify.issue_reason` 비움, 실패는 `failed` 와 사유를 쓴다(`invalid_number` 포함). 번호 시도 없이 안내만 보낸 경로(`ask_phone`, `wrong_code`, 형식 오류의 `invalid_number` 등)는 `verify.issue_*` 를 건드리지 않는다. 발송 단계의 `invalid_number` 만 `failed`/`invalid_number` 를 쓴다. `verified` 단락은 변수를 쓰지 않는다(activeflow 생성 때 주입된 `verify.state`, `verify.phone_number` 를 그대로 사용).

| 사유 | 처리 |
|---|---|
| 예약 단계 거절 `rate_limited` 간격 `cooldown`, pending 없음 | `retry` |
| 예약 단계 거절 `rate_limited` 한도 `conversation`, pending 없음 | 사유 `retries_exhausted` 로 종료 처리 |
| 예약 단계 거절 `rate_limited` 한도 `number_10m`, `number_24h`, `daily_cap`, pending 없음 | 종료 처리(사유 `rate_limited`, `daily_cap`) |
| `invalid_number`(발송 단계의 목적지 거절 포함) | `invalid_number` 문구, 회차 끝(재시도 횟수는 소모될 수 있음, 1.3 위험 6) |
| `already_verified`(예약 단계) | `Reserved` 에는 번호가 없으므로 `VerificationStatusGet` 으로 다시 읽어 변수에 쓰고 다음 액션으로 진행(인증은 성립) |
| 예약 전 설정 오류 `message_too_long`, `invalid_code_length`, 옵션 파싱 `internal`, 코드 생성 실패 `internal` (`reserve` 이전에 걸러져 저장소를 쓰지 않으며 기존 pending 은 남는다) | 종료 처리(사유 그대로). 고객 설정 오류이며 다시 읽기 없이 이동한다(pending 이 있어도 같은 설정으로는 새 코드를 보낼 수 없다) |
| 예약 호출의 저장소 오류 `internal` | 종료 처리(상태를 알 수 없음) |
| 발송 단계 실패 `source_required`, `source_not_owned`, `source_invalid`, `destination_not_allowed`, `send_rejected`, 발송 `internal` | 종료 처리(사유 그대로). 발송이 취소되어 이전 pending 도 지워졌다 |

종료 처리: `verify.issue_result=failed`, `verify.issue_reason=<사유>`, `verify.state` 와 `verify.expire_at` 을 저장소 기준으로 쓴 뒤, `failure_target_id` 가 있으면 현재 stack 에서 그 액션을 찾아 이동한다(`branch` 와 같은 `stackmapHandler.GetAction` 과 `ForwardActionID`, 문구 없음. `GetAction` 은 현재 stack 과 `ReturnStackID` 사슬의 상위 stack 에서 찾으므로 부모 stack 의 액션은 찾고 형제와 하위 stack 은 찾지 못한다. `branch` 는 오류를 반환해 flow 를 멈추지만 이 액션은 의도적으로 오류를 반환하지 않는다). 이동 대상을 찾지 못하면(그 범위 밖, 삭제됨) 오류를 반환하지 않고 `failed` 문구와 `finish` 로 닫고 로그를 남긴다. `failure_target_id` 가 없으면 `failed` 문구를 보내고 회차를 끝낸다. 1 단계에서 신뢰할 수 없는 대화로 판정된 경우는 문구를 보내지 않는다. 이 경우에도 `failure_target_id` 가 있으면 이동하고(위 규칙대로 모양이 맞으면 텍스트 변수를 덮어쓴 뒤), 없으면 문구 없이 `finish` 로 끝낸다. `ConversationV1MessageSend` 는 고객 인자가 없으므로 확인된 대화에만 보낸다. `finish` 는 그 activeflow 전체를 끝낸다(call 참조에서 이 액션을 쓰는 것은 의도된 사용이 아니며, 쓰면 fail-closed 로 flow 가 끝난다).

방문자에게 보내는 안내는 `ConversationV1MessageSend` 를 동기로 호출한다(SMS 발송 뒤 안내 순서 유지). 안내 발송 실패는 로그만 남기고 진행한다.

### 2.4 prompts 와 message 의 치환과 노출

저장 옵션은 `updateNextAction` 에서 치환된 뒤 `executed_actions`, activeflow GET, webhook 으로 나가고, 치환은 핸들러 실행 전에 일어난다. 따라서 `substituteActionOption` 에 이 액션의 분기를 둔다.

- `prompts`: 저장 시점에는 치환하지 않고 템플릿 그대로 둔다(저장 옵션에는 값이 없다). 핸들러가 보내기 직전에 최신 변수(방금 쓴 `verify.*` 포함)로 치환한다. 이때 변수 복사본에서 `verify.code` 와 `voipbin.conversation_message.text` 를 빈 문자열로 만든다. 외부 주입이나 `variable_set` 으로 쓴 같은 이름의 값도 소용없다.
- `prompts` 는 `message` 처럼 키를 빼 두었다가(`SubstituteOption` 이 `map[string]any` 로 재귀하므로) 템플릿 그대로 되돌린다. 새 type 분기는 `actionhandle_sms_code.go` 의 `substituteActionOption` 에 넣는다. 현재 함수는 `message` 키가 없으면 조기 반환하므로 새 type 은 `message` 유무와 무관하게 `prompts` 분기를 타도록 조건을 분리한다.
- `message`: 원자 액션과 같은 규칙(`${verify.code}` 는 그대로 두고 핸들러가 코드로 치환)에 더해 `voipbin.conversation_message.text` 를 빈 문자열로 만든다. 방문자가 통제한 텍스트가 이 변수를 직접 참조해 고객 발신번호의 SMS 본문으로 나가는 경로를 닫는다. `variable_set` 이나 AI 출력으로 다른 변수에 복사된 방문자 텍스트는 막지 못하며 고객 책임이다.
- 방문자 번호와 코드는 옵션에 들어가지 않으므로 저장 옵션, `executed_actions`, webhook 에 나가지 않는다. 번호나 코드 시도 뒤 진행하는 회차의 `voipbin.conversation_message.text` 는 빈 문자열로 덮어쓴다(2.3).
- 핸들러가 다루는 값(방문자가 입력한 번호, 정규화한 번호, 발급 코드, 방문자가 입력한 코드)은 원자 액션과 같이 `logredact.Register` 로 등록하고(번호 형식이거나 코드 형식일 때만, 발송과 안내 호출보다 먼저), `pkg/logredact/main.go` 의 type 상수와 구조 규칙에 새 type 을 추가한다. 변수 `voipbin.conversation_message.text` 가 번호나 코드 모양이면 기존 규칙 (c)가 로그에서 가린다.
- 새 핸들러의 직접 로그에는 전체 번호, 코드, prompts 치환 결과가 없다(마스킹한 번호만). 전역 로그 수준, 새 플래그, 공용 라이브러리는 바꾸지 않는다.

### 2.5 단계 판정과 오판정 영향 (쟁점 6)

- 번호 시도는 첫 글자 `+`, 코드 시도는 공백과 하이픈을 뺀 숫자 4~8 자리라 서로 겹치지 않는다(`123 456` 은 코드). 자리수 일치는 저장소(Lua)가 판정하고 다르면 시도를 소모하지 않는다(`invalid_format`, `cachehandler/verification.go:97`).
- 오판정 1: pending 에서 `+` 없는 번호를 발급된 코드와 같은 자리수 숫자로 보낸 경우. 코드로 확인되어 시도 1 회가 소진되고 `wrong_code` 가 안내한다. 코드 하나당 `max_attempts` 회 허용이라 방문자가 번호를 다시 보내 복구할 수 있다. 자리수가 다른 숫자는 소진 없이 `wrong_code`.
- 오판정 2: 방문자가 코드를 문장에 섞어 보낸 경우(예: "123456 입니다"). 코드가 아닌 입력으로 보고 `wrong_code`(none 상태면 `ask_phone`)를 보낸다. 시도 소진 없음.
- 오판정 3: none 상태에서 숫자만 4~8 자리를 보낸 경우(번호가 아니라 이전 코드나 아무 숫자): 확인이 `none` 을 돌려주고 `ask_phone` 으로 안내한다.
- 재발송 요청은 단어가 아니라 번호 재전송이다. 단어 목록을 두지 않는 이유는 언어마다 다르고 오탐 시 비용이 드는 SMS 재발송이 일어나기 때문이다. 대안(옵션 `resend_keywords`)은 검토한 대안으로 둔다.

### 2.6 동시성 (쟁점 5)

같은 conversation 의 메시지는 병렬, 무순서로 처리된다. 입력 모양으로 정한 연산은 모두 기존 Lua 연산 하나로 원자적이며 읽은 상태는 안내 문구와 `verified` 단락에만 쓴다.

- 병렬 발급 N 건: 쿨다운으로 한 건만 `ok`, 나머지는 `rate_limited(cooldown)` 이므로 상태를 다시 읽어 `code_sent` 문구만 보내며 SMS 는 한 건.
- 병렬 오답: 시도 차감이 원자적이라 `max_attempts` 를 넘지 않고 정확히 한 건이 `locked`.
- 병렬 재발송: 한도 검사와 증가가 같은 스크립트 안이라 `max_retries+1` 번을 넘지 않는다.
- 병렬 정답: 한 건만 `success`, 나머지는 `already_verified`(메시지 없이 진행).
- 읽은 상태가 낡은 경우: 안내 문구가 한 단계 어긋날 수 있을 뿐 한도와 인증 결과는 어긋나지 않는다.

알려진 한계: 한도에 도달하고 pending 이 있는 상태에서 같은 번호를 다시 보내면 새 코드는 발송되지 않지만 기존 코드가 유효하므로 `code_sent` 문구가 나간다(의도된 동작). 병렬 발급에서 패자가 쿨다운 거절 뒤 `code_sent` 를 보낸 직후 승자의 발송이 실패해 취소되면 방문자는 코드가 갔다고 안내받는다(드문 경로, 방문자는 번호를 다시 보내 복구). 번호 한도(`number_10m`)에 걸리고 pending 이 없으면 방문자는 최대 10분 기다려야 한다.

고객 영향 한계: `destination_not_allowed` 는 영구 거절이지만 기본 `failed` 문구는 일반적이다(고객이 `failure_target_id` 나 문구로 구분할 수 있고 사유는 `verify.issue_reason` 에 있다). pending 이 있는 상태에서 다른 번호가 거절되면 `retry` 문구는 어느 번호의 코드가 유효한지 알려 주지 않는다. `failure_target_id` 의 자기 참조 거부는 클라이언트가 액션 id 를 직접 지정한 경우에만 동작한다(id 는 검증 뒤에 부여되기도 한다).

### 2.7 AI Flow builder 와 다른 레인

`actioncatalog` 에 항목을 추가한다(옵션 필드는 구조체와 `TestActionCatalogFieldsMatchOptionStructs` 로 대조). `MetaByType` 의 sensitive 표시로 builder 가 확인을 요구한다. 편집기 노드, `square-dev/public/openapi.json` 은 이 카드가 고치지 않는다. 최종 계약(2.2)과 결과 변수가 편집기 레인의 입력이다. `voipbin/voipbin` install 의 flow-manager 고정은 다음 핀 갱신 때 반영되며 이 카드는 고치지 않는다.

builder 경고: `failure_target_id` 는 `ref:"action"` 선택 필드라 builder 검증이 비어 있을 때 `empty_action_ref` 경고를 낸다. 기존 선택 필드(`false_target_id`, `default_target_id`)와 같은 동작이며 경고는 차단하지 않으므로 받아들이고 builder 코드는 바꾸지 않는다(카탈로그 설명에 "비워도 됨, 비우면 failed 문구 후 종료"를 쓴다). `failure_target_id` 가 앞쪽 액션을 가리켜 순환하면 `maxNextActionLoopCount` 와 실행 횟수 상한에서 오류로 멈춘다. 저장 시 `max_attempts`, `max_retries` 의 음수는 거부한다(V6).

### 2.8 하지 않는 것

원자 액션의 동작 변경, 상한을 높이는 옵션, 받는 번호 옵션, 언어 선택 옵션, 재발송 단어 목록, 전역 플래그, DB 마이그레이션, conversation-manager 와 message-manager 변경, 방문자 IP 제한.

## 3. 설계

2장의 결정을 코드 구조로 옮긴다. 2장과 다른 점은 3.2 의 한 가지(상태 읽기를 새 메서드로 분리)뿐이며, 그에 따라 1.3 과 2.3 의 "`VerificationStatusGet` 이 발급 횟수를 함께 돌려줌" 은 "`VerificationProgressGet` 이 돌려줌" 으로 읽는다. 또한 2.3 의 확인 경로 `locked`, `expired`(그리고 pending 이었던 `none`)가 `retry` 를 안내할 때도 "남은 발급 횟수 규칙"을 적용한다: 상태가 삭제되어 pending 이 없으므로 `limit - count` 가 0 이하이면 `retry` 대신 사유 `retries_exhausted` 로 종료 처리한다(`max_retries` 0 인 Flow 에서 `locked` 직후 헛된 재입력 안내를 막음). 이 문서와 사용자 문서(RST), 코드 주석에는 설계 과정 표현(최종안, 기본안, 결정자)을 쓰지 않는다.

### 3.1 변경 파일

bin-flow-manager:

| 파일 | 변경 |
|---|---|
| `models/action/action.go` | `TypeSMSVerification = "sms_verification"`, `TypeListAll`, `MapRequiredMediasByType`(`MediaTypeNone`) |
| `models/action/option.go` | `OptionSMSVerification`, `OptionSMSVerificationPrompts` |
| `models/action/option_registry.go`, `meta.go`, `meta_golden_test.go` | 등록(Exposure sensitive, `FlowKindContinue`) |
| `models/action/option_validate.go` | `ValidateSMSVerification(option map[string]any, ownID uuid.UUID) error`(V6) |
| `models/verification/main.go` | `ReasonRetriesExhausted`, `ReserveParams.MaxAttempts`, `ReserveParams.ConversationLimit`, `Progress`, 프롬프트 키와 기본 문구 상수, `PromptMaxLength`, `MaxRetriesMax`, `MaxAttemptsMax` |
| `pkg/cachehandler/verification.go`, `main.go`, `mock_main.go`, `pkg/dbhandler/verification.go`, `main.go`, `mock_main.go`(둘 다 `go generate` 로 재생성) | reserve 인자 반영, 새 `VerificationProgressGet` |
| `pkg/activeflowhandler/actionhandle_sms_code.go` | `smsCodeIssue` 의 앞부분(대화 확인)과 뒷부분(번호 정규화부터 발송까지)을 함수로 추출(`smsCodeResolveConversation`, `smsCodeIssueRun`), `substituteActionOption` 분기 |
| `pkg/activeflowhandler/actionhandle_sms_verification.go`(신규) | 핸들러 |
| `pkg/activeflowhandler/execute.go`, `main.go` | 실행 case, `actionDispatchTarget`(`conversation-manager`, `message-manager` 둘 다 호출하므로 `message-manager`로 둔다) |
| `pkg/actionhandler/action.go` | 저장 시 검증 case |
| `pkg/logredact/main.go` | type 상수와 marker, `isSMSCodeAction` 에 새 type |
| 테스트, `docs/domain.md`, `docs/operations.md`, `docs/examples/sms-verification-flow.json` | 3.7 |

그 밖: bin-openapi-manager `openapi.yaml` 과 gens, bin-api-manager gens 와 docsdev(RST + 빌드), bin-ai-manager `actioncatalog/main.go`(+ builder 테스트).

### 3.2 저장소 변경(원자 액션 동작 무변경)

- `ReserveParams.MaxAttempts`, `ConversationLimit` 은 0 이면 현재 상수(`MaxAttempts`, `ConversationMax`)다. `VerificationReserve` 는 ARGV 5 와 14 에 `p.ConversationLimit`, `p.MaxAttempts` 를 넘기되 0 이면 상수. 원자 액션은 두 필드를 채우지 않으므로 동작이 같다. 상수 초과는 상수로 자르되(상한을 높이지 못함), `<=0` 은 상수로 보며, 범위 밖 옵션은 핸들러가 저장소 호출 전에 거부한다(3.4 의 실행 시 검증). 저장소 계층의 자르기는 안전망일 뿐이다.
- 2.2 와 1.3 은 `VerificationStatusGet` 을 바꾼다고 썼으나, 그 반환 구조와 기존 테스트(`verification_test.go`)를 건드리지 않기 위해 **새 메서드** `VerificationProgressGet(ctx, conversationID, now) (*verification.Progress, error)` 를 둔다. `Progress{State, PendingPhone, PhoneNumber(verified), ExpireAt, ConversationIssues int}`. 구현은 `VerificationStatusGet` 의 Status 조립(pending 만료는 none, `expire_ms` 파싱 오류)을 내부 헬퍼로 빼 두 메서드가 공유하고, 거기에 `verify:conv:<id>` 의 GET(키가 없으면 0, `redis.Nil` 은 오류가 아님)을 더한다(비원자 스냅샷, 2.3 의 사용 범위 그대로). 2.3 의 "번호나 코드 모양(위 표의 앞 두 행 모양)"은 코드 행까지 포함하는 뜻이며 3.4 의 `attemptShaped`(phone, invalidPhone, code)가 기준이다. `VerificationStatusGet` 과 `applyVerificationVariables` 는 변하지 않는다.
- Lua 스크립트 본문은 바꾸지 않는다.

### 3.3 모델

```go
type OptionSMSVerification struct {
    Source          *commonaddress.Address       `json:"source,omitempty" ref:"address"`
    Message         string                       `json:"message,omitempty"`
    CodeLength      int                          `json:"code_length,omitempty"`
    MaxAttempts     int                          `json:"max_attempts,omitempty"`
    MaxRetries      *int                         `json:"max_retries,omitempty"`
    Prompts         *OptionSMSVerificationPrompts `json:"prompts,omitempty"`
    FailureTargetID uuid.UUID                    `json:"failure_target_id,omitempty" ref:"action"`
}
type OptionSMSVerificationPrompts struct { // 키마다 *string. nil=생략(기본), ""=보내지 않음
    AskPhone, CodeSent, InvalidNumber, WrongCode, Retry, Failed, Verified *string // json: ask_phone ...
}
```

`option_registry` 의 `TestOptionRegistry` 류 대조 테스트가 구조체 태그를 읽으므로 `ref` 태그는 기존과 같은 형식으로 둔다. 한도 `limit` 은 `min(maxRetries+1, ConversationMax)`, `maxRetries` 기본 2.

`ValidateSMSVerification`: `code_length` 는 `ValidateSMSCodeLength` 재사용(API 스키마는 형제 액션과 같이 minimum 4, maximum 8 이므로 API 요청의 0 은 거부되고, 0 허용은 저장된 옵션과 내부 경로의 Go 규칙이다. 설명에 적음), `max_attempts` 는 null/없음/0 또는 1~3 의 정수, `max_retries` 는 null/없음 또는 0~4 의 정수(음수, 5 이상, 소수, 문자열, 템플릿 거부), `prompts` 는 object 이고 7개 키 외 거부, 값은 null 또는 string 이고 UTF-16 300 이하(템플릿 원문 길이), `failure_target_id` 는 null, 없음, 빈 문자열(생략으로 봄)이거나(Nil UUID 문자열은 생략으로 보지 않고 저장 시 거부한다) UUID 로 파싱되는 string 이어야 하며(템플릿, 잘못된 UUID 거부) `ownID` 가 Nil 이 아니면 그와 같을 때 거부, `source` 는 null 이거나 object 이어야 하며, `message` 는 string 이어야 한다. 오류 reason 은 `INVALID_SMS_VERIFICATION_OPTION`. 정수 판정은 `ValidateSMSCodeLength` 와 같은 타입 switch 를 작은 헬퍼(`optionWholeNumber`)로 새로 쓰며 기존 함수는 건드리지 않는다.

### 3.4 핸들러 구조

`actionHandleSMSVerification(ctx, af) error`: 오류는 관문을 닫지 못한 경우(2.3 의 finish 푸시, 이동 설정, 텍스트 덮어쓰기 실패, 변수 읽기 실패)에만 반환한다. execute.go 는 오류면 `return nil, err`(activeflow 정지), 아니면 `ActionNext`. 회차 종료는 `PushStack(finish)` 후 `ActionNext`(`actionHandleStop` 과 같음).

```
state := newVerificationRun(af, opt, text)      // 옵션은 빈 문자열 failure_target_id 를 지운 복사본으로 읽는다. 옵션 파싱 실패 또는 ValidateSMSVerification 실패(실행 시 재검증): 종료 처리(internal 또는 invalid_code_length), 문구 없음, 저장소 접근 없음
shape := classify(text)                          // phone | invalidPhone | code | other (2.3 표의 순서: 코드 행 먼저)
register(logredact)                              // shape 가 phone/code 일 때만, 발송과 안내보다 먼저
cv, widget, reason := smsCodeResolveConversation // 실패: terminate(reason, noPrompt), 저장소 접근 없음
pg := db.VerificationProgressGet                 // 실패: pg=none, 로그
if pg.State == verified { return nil }           // 텍스트 변수 안 건드림
if pg.State != pending && pg.ConversationIssues >= limit { return terminate(retries_exhausted) }
switch shape {
 phone:       res := smsCodeIssueRun(..., ReserveParams{MaxAttempts, ConversationLimit}) -> 2.3 표
 invalidPhone: prompt(invalid_number); closeRound
 code:        VerificationVerify -> 2.3 표. 결과가 locked, expired, none(pending 이었던 경우)이면 exhausted(count) 를 먼저 보고 true 면 terminate(retries_exhausted), 아니면 retry
 other:       prompt(pending ? wrong_code : ask_phone); closeRound
}
```

- `terminate(reason, opts)`: `opts.trusted`(1단계 대화 확인 통과 여부)가 false 이면 저장소를 읽거나 쓰지 않고 `verify.state=none`, `verify.expire_at` 빈 값만 쓰며 문구를 보내지 않는다. true 이면 변수를 저장소 기준으로 쓰고 `failed` 문구를 보낼 수 있다. 변수 쓰기, `failure_target_id` 가 있으면 `GetAction(af.StackMap, af.CurrentStackID, id, false)` 후 `ForwardStackID/ForwardActionID` + `updateStackProgress`(실패는 오류 반환), 못 찾으면 `failed` 문구 후 finish. 이동 직전 `scrubText` 호출 조건은 `attemptShaped`(phone, invalidPhone, code).
- `scrubText`: `SetVariable({voipbin.conversation_message.text: ""})`, 실패하면 오류.
- `prompt(key)`: 옵션의 raw 템플릿(nil 이면 기본, 빈 문자열이면 무발송) 선택, `variableHandler.Get` 의 변수 복사본에서 `verify.code` 와 `voipbin.conversation_message.text` 를 비운 뒤 `SubstituteOption` 으로 치환(최신 `verify.*` 반영을 위해 매번 Get. 이 Get 실패는 로그 후 기본 문구로 보낸다). 치환 결과 규칙은 하나: 비었거나 공백뿐이면 무발송, UTF-16 300 초과면 그 키의 기본 문구, 그 밖에는 그대로 `ConversationV1MessageSend(ctx, af.ReferenceID, text, nil)`. 발송 실패는 로그만(문구는 로그에 쓰지 않음). 판정에 쓰는 `voipbin.conversation_message.text` 읽기(`variableHandler.Get`) 실패는 다르게 오류를 반환한다(fail-closed).
- 메트릭: 원자 액션의 카운터와 라벨을 공유하지 않도록 새 카운터 `sms_verification_total{outcome}` 하나만 추가한다(outcome 고정 열거: verified, code_sent, wrong_code, retry, ask_phone, invalid_number, failed, error).
- `smsCodeIssueRun(ctx, log, af, cv, widgetID, in, withStoredState bool)` 는 번호 정규화부터 발송과 취소까지의 기존 본문이며 결과 구조 `{Reason, Detail, Vars}` 를 돌려준다(Detail 은 reserve 의 `rate_limited` 한도 종류). 기존 `smsCodeIssue` 는 `withStoredState=true` 로 호출해 실패 때 `failStored` 의 `VerificationStatusGet` 호출 횟수와 변수가 기존과 같다(기존 테스트가 mock 호출 횟수를 고정). 새 핸들러는 `false` 로 호출하고 필요하면 `VerificationProgressGet` 을 직접 한 번 더 읽는다.

### 3.5 치환(`substituteActionOption`)

새 type: `message` 와 `prompts` 키를 떼어 놓고 나머지를 일반 치환, `prompts` 는 원문 그대로 복원, `message` 는 기존 방식(변수 복사본에 `verify.code` 를 자리표시자로)에 `voipbin.conversation_message.text` 를 빈 문자열로 둔 복사본으로 치환. 기존 type 의 경로는 그대로(조건만 분리).

### 3.6 OpenAPI, 문서, 카탈로그

- `openapi.yaml`: type enum 2곳(액션 타입, 상수 이름), `FlowManagerActionOptionSMSVerification` 스키마(`max_retries` 는 integer, min 0, max 4, nullable, `max_attempts` minimum 1 maximum 3(0 은 설명에만), `code_length` minimum 4 maximum 8(0 은 설명에만), `prompts` 는 7개 키의 object(additionalProperties false, 각 maxLength 300, nullable), `failure_target_id` uuid), oneOf 설명 줄. 생성은 `go generate`.
- RST: `flow_struct_action.rst` 에 절과 목록 줄, `flow_overview.rst` 표 줄, `flow_tutorial_scenario.rst` 에 새 액션 시나리오(상담 인계, 24시간 한도 시나리오 포함), `variable_variable.rst` 의 `retries_exhausted` 사유. VOIP-1810 이 고치는 condition_variable 안내는 건드리지 않는다. 깨끗한 재빌드 후 `git add -f`.
- `actioncatalog`: 항목 하나, 필드는 옵션 구조체와 `TestActionCatalogFieldsMatchOptionStructs` 로 대조. `max_retries` 설명에 "비우면 2, 0 은 재발송 없음", `failure_target_id` 설명에 "비워도 됨".

### 3.7 테스트 목록(인수 조건과 V 매핑)

| 인수 조건 | V | 테스트(서비스, 파일 또는 이름) |
|---|---|---|
| 1 옵션, 검증, 핸들러, 전이 | V2, V6 | `models/action` `Test_ValidateSMSVerification`(경계값, null, 음수, 소수, 문자열, 알 수 없는 키, 길이 300, 자기 참조), `actionhandler` `ValidateActions` 새 case, `activeflowhandler` `Test_actionHandleSMSVerification_*`(전이 표의 모든 줄: 번호 묻기, 형식 오류 번호, 발송 성공, 사유별 실패, 오입력과 `locked`, 재발송과 소진, 만료, 인증 후 재진입, `failure_target_id` 이동과 비었을 때 종료와 못 찾을 때 폴백, 신뢰 불가 대화에서 저장소 호출 0회, 실행 시 옵션 재검증 거부, 저장소 읽기 실패, 관문 닫기 실패의 오류 반환) |
| 1 매체 | | `MapRequiredMediasByType` 가 `MediaTypeNone`, `verifyActionType` 이 call, none, conversation 참조 모두에서 새 type 을 통과 |
| 2 동시성 | V3 | `-race`, miniredis 위의 실제 cachehandler 와 가짜 요청 처리기로 병렬 발급, 병렬 오답, 병렬 재발송, 병렬 정답. `cachehandler` reserve 인자 반영, 환불 뒤 낮춘 한도, `VerificationProgressGet`(키 없음 포함) |
| 3 원자 액션 무변경 | V1 | 기존 `actionhandle_sms_code*_test.go`, `cachehandler/verification*_test.go` 가 변경 없이 통과(추출 때 `withStoredState` 로 mock 호출 횟수 유지) |
| 4 prompts 치환 | V4 | `Test_smsVerification_promptSubstitution`(`verify.code` 와 방문자 텍스트가 변수에 값이 있어도 빈 문자열, `message` 의 `${verify.code}` 는 코드), 빈 결과 무발송과 300 초과 기본 문구 |
| 5 누출 | V5 | `Test_smsVerification_noLeak`(DebugLevel 로그 버퍼에 전체 번호와 코드 없음, `updateNextAction` 경유 `CurrentAction` 과 `ExecutedActions` 와 변수에 코드 없음, 인증 성공 회차와 `failure_target_id` 이동 회차의 텍스트 변수 덮어쓰기), `logredact` 새 type |
| 6 계약 일치 | V7 | openapi 생성물 일치와 `max_retries` 0 유지(생성 타입 `*int`, JSON 왕복), prompts 7키와 기본 문구의 Go 상수 대조, ai-manager `TestActionCatalogFieldsMatchOptionStructs` 와 builder 의 `mediaLabel`, `checkMediaMixed`, sensitive 확인 테스트, 메타 골든, 예제 Flow 테스트 |
| 1 한도와 확인 경로 | V2 | `max_retries` 0 에서 `locked` 이면 `retries_exhausted`, `expired` 이면 `retries_exhausted`, 한도가 남았을 때 `locked` 는 `retry`. `Test_ValidateSMSVerification` 에 `failure_target_id` 빈 문자열(허용), 잘못된 UUID, 템플릿, Nil UUID(거부) |
| 7 설계 문서 | | 이 문서 |

### 3.8 구현 순서와 검증

1. 모델, 상수, 검증, 저장소(테스트 선행). 2. `smsCodeIssue` 추출(기존 테스트 먼저 통과 확인). 3. 핸들러와 치환, 테스트. 4. openapi 와 생성물, api-manager gens, 카탈로그. 5. 문서와 예제. 각 서비스에서 `go mod tidy && go mod vendor && go generate ./... && go test ./... && golangci-lint run -v --timeout 5m` 를 돌리고 flow-manager 는 `go test -race ./pkg/activeflowhandler/ ./pkg/cachehandler/` 를 더한다. 루트 `scripts/check-*.sh` 도 실행한다.

### 3.9 구현에서 정해진 세부

- 예약 단계에서 `already_verified` 가 나오면(다른 메시지가 먼저 인증을 끝냄) 발급 실패 변수(`verify.issue_result`, `verify.issue_reason`)는 쓰지 않고 저장소 기준의 `verify.state`, `verify.expire_at`, `verify.phone_number` 만 쓴 뒤 다음 액션으로 진행한다(입력 텍스트 변수는 비움).
- 옵션 치환(`substituteSMSVerificationOption`)은 `message` 와 `prompts` 를 떼어 둔 나머지 모든 필드(`source`, `failure_target_id`)에서도 `voipbin.conversation_message.text` 와 `verify.code` 를 빈 문자열로 둔다. 방문자 텍스트가 어떤 저장 옵션에도 들어가지 않는다.
- 새 카운터는 `sms_verification_total{outcome}` 하나이고 원자 액션의 `verification_issue_total`, `verification_verify_total` 은 올리지 않는다(이 액션이 부르는 발급과 확인은 그 카운터를 거치지 않는다).
- OpenAPI 의 `failure_target_id` 는 빈 문자열을 생략으로 읽는다고 설명에 적었다. 계약 일치는 bin-api-manager 의 `Test_FlowManagerActionOptionSMSVerification_matchesFlowManager` 가 생성 타입과 Go 옵션의 왕복으로 확인한다.
- 이미 인증된 방문자의 다음 메시지는 텍스트 변수를 그대로 둔 채 통과한다(숫자만 있는 텍스트도 마찬가지). 인증을 성립시킨 그 회차의 텍스트만 비운다.
