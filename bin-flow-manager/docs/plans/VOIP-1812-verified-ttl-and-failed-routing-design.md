# VOIP-1812 인증 상태 24시간과 실패 대화의 verification_check 이동

기준: origin/main f719fd446 (VOIP-1811 세 액션 머지 직후).
이 문서는 `VOIP-1811-three-actions-design.md` 의 두 결정을 바꾼다. 과거 설계 문서는 고치지 않으며, 다르면 이 문서가 기준이다.
문서는 1장 이슈 확인/분석, 2장 디자인(결정과 계약), 3장 설계(코드 구조와 테스트)로 쓴다.

## 1. 이슈 확인/분석

### 1.1 전제 검토: 유효

요구의 주장을 틀렸다고 가정하고 origin/main 에서 확인했다. 틀린 주장은 없었다.

| 주장 | 확인한 코드 | 결과 |
|---|---|---|
| 인증 상태 수명이 30분 | `models/verification/main.go` 의 `VerifiedTTL = 30 * time.Minute`, 쓰는 곳은 `pkg/cachehandler/verification.go` 의 verify 와 attempt 스크립트 인자 두 곳 | 일치. 상수 하나를 참조하므로 값만 바꾸면 모두 따라간다 |
| `verification_check` 는 실패 기록을 읽지 않음 | `actionhandle_verification_check.go` 가 `VerificationProgressGet`(상태 해시와 대화 카운터)을 읽고 실패 기록은 읽지 않음 | 일치 |
| 실패하면 상태 해시가 지워지고 사유만 남음 | `VerificationFail(..., true)` 호출은 `actionhandle_sms_verification.go` 한 곳이며 항상 `drop_state=true`. failScript 는 verified 상태를 덮지 않음 | 일치 |
| `sms_verification` 은 번호 없이도 실패 기록을 먼저 보고 failure 로 감 | `actionhandle_sms_verification.go` 의 실패 기록 확인이 번호 판정과 상태 읽기보다 앞 | 일치 |
| 실패 대화의 질문은 매번 번호를 다시 요청받음 | 실패 대화는 상태가 없어 check 가 none 출구, `phone_number_collect` 가 ask_phone | 일치(D2 실재) |
| verified 가 만료된 뒤 재발급이 대화 카운터로 거절되지 않음 | 카운터 `verify:conv` 의 EXPIRE 는 첫 INCR 에서만 걸리고(24시간) verified 는 항상 그 뒤에 시작하므로 카운터가 먼저 만료. 격리된 miniredis 에서 경계 두 점을 실행해 확인 | 일치 |

### 1.2 영향 범위

- 상수 값 하나. 설정, 플래그, 새 키, 새 필드 없음. 기존 verified 상태는 배포 뒤에도 쓴 시점의 30분 TTL 로 끝나고, 배포 뒤 새로 인증한 대화부터 24시간이다.
- `verification_check` 의 읽기 순서와 지표 label. 새 Redis 키 없음(기존 `verify:failed:<conversation_id>` 재사용).
- 문서와 설명: OpenAPI, 생성물, RST, actioncatalog, 모델 주석, domain.md, operations.md.
- 부작용: 기존 고객 Flow 는 재저장 없이 새 동작이 된다. 실패한 대화의 질문은 ask_phone 대신 `sms_verification` 의 failure 흐름으로 간다. 세션 토큰이 노출되는 창과 verified 해시에 번호가 남는 기간이 최대 24시간으로 늘지만 webchat boot 토큰 상한(24시간) 안이다. SMS 발송은 늘지 않는다(감소).

## 2. 디자인

### 2.1 결정

| 번호 | 결정 | 근거 |
|---|---|---|
| D1 | `VerifiedTTL` 을 24시간으로 바꾼다. 상수 유지, 인증 시점부터 고정 24시간(슬라이딩 아님), 설정과 플래그 없음 | 만료 없는 안은 기각했다. 24시간 자동 만료가 기준이다 |
| D2 | `verification_check` 가 같은 대화의 실패 기록이 있으면 `pending_target_id` 로 보낸다 | 실패한 대화의 모든 메시지를 `sms_verification` 의 failure 흐름으로 일관되게 보낸다. 새 옵션과 새 저장 없음 |
| D3 | 코드 만료 뒤 첫 메시지는 failure, 번호 오입력은 새 세션 (변경 없음) | 기존 결정 유지. 자동 재발송은 요청하지 않은 SMS 비용이 생긴다 |
| D4 | internal 발송 오류의 미환불 (변경 없음) | 기존 결정 유지 |
| D5 | 실패 시 상태 해시 삭제(`drop_state`)는 그대로 둔다 | 실패 기록이 사유를 남기므로 상태 해시는 필요 없다 |

### 2.2 VOIP-1811 결정의 변경

`VOIP-1811-three-actions-design.md` 의 "실패 플래그는 보지 않는다(실패한 대화는 상태가 비어 있어 미인증 출구로 간다)" 를 뒤집는다. 이제 `verification_check` 는 실패 기록을 읽고 `pending_target_id` 로 보낸다. 같은 문서의 "코드 대기" 정의는 "코드 대기(만료한 코드 포함) 또는 같은 대화의 실패 기록" 으로 넓어진다. 출구 이름(키)은 바뀌지 않는다.

### 2.3 verification_check 출구 규칙 (새 계약)

신뢰 확인(`smsCodeResolveConversation`) 뒤에만 저장소를 읽는다. 순서는 다음과 같다.

1. 신뢰할 수 없는 대화(웹챗이 아님, 다른 고객): 저장소를 읽지 않고 `none_target_id`, outcome `none`.
2. 상태를 읽는다(`VerificationProgressGet`: 상태 해시와 대화 카운터 `verify:conv` 를 읽으며, 만료한 코드를 pending 으로 보고한다. 만료한 pending 을 none 으로 주는 `VerificationStatusGet` 으로 바꾸지 않는다). 읽기 오류면 로그를 남기고 `none_target_id`, outcome `error`.
3. verified: 다음 액션, outcome `verified`. (verified 가 실패 기록보다 우선)
4. pending(만료한 코드 포함): `pending_target_id`, outcome `pending`.
5. 상태가 없으면 실패 기록을 읽는다(`VerificationFailureGet`). 값이 있으면 `pending_target_id`, outcome `failed`(신규). 읽기 오류면 로그를 남기고 `none_target_id`, outcome `error`.
6. 그 밖에는 `none_target_id`, outcome `none`.

우선순위의 근거: verified 와 실패 기록은 운영에서 공존하지 않는다(failScript 는 verified 를 덮지 않고, reserve 는 실패 기록이 있으면 첫 줄에서 `failed` 로 거절하므로 실패한 대화는 새 pending 이나 verified 가 될 수 없다). `verification_check` 는 verified 우선, `sms_verification` 은 기록 우선으로 읽지만 공존하지 않으므로 결과가 같다. 순서를 고정하는 이유는 방어적 정의다.

fail-closed: 실패 기록 읽기 오류로 `none_target_id`(번호 요청)로 가도 통과 게이트가 아니므로 미인증 방문자가 통과하지 않는다. 이어지는 `sms_verification` 이 기록을 다시 읽고, 그래도 못 읽으면 reserve 스크립트가 기록을 원자적으로 확인해 거절하므로 SMS 는 나가지 않는다.

### 2.4 방문자와 Flow 작성자에게 보이는 변화

- 실패한 대화의 질문과 번호 재입력은 모두 `[verification_check, sms_verification]` 으로 가서 `failure_target_id` 로 이동한다. `failure_target_id` 가 없으면 메시지마다 `failed` 문구를 보내고 run 을 끝내며, `prompts.failed` 가 빈 문자열이면 매번 무응답이다. `failure_target_id` 흐름이 질문마다 반복 실행된다.
- 번호를 잘못 입력해 발송이 거절된 경우(`invalid_number`, `destination_not_allowed` 등)도 실패로 기록되어 새 세션 전까지 같은 흐름이다. 번호 재입력으로는 복구되지 않는다(이전에도 번호를 다시 보내면 같은 결과였다).
- 번호나 코드 모양의 텍스트: 이전에는 실패한 대화에서 `phone_number_collect` 가 변수를 비웠으나 이제 check 가 collect 를 건너뛴다. `failure_target_id` 가 있으면 `sms_verification` 이 이동 전에 비운다. 없을 때는 비우지 않고 끝났으므로(이 구멍은 번호 재입력에서 이미 있었다) 이 작업에서 같은 `verificationScrubText` 를 failed 문구 분기에도 호출해 둘 다 비운다(3.1).
- 실패한 대화의 `pending_target_id` 목표를 찾을 수 없으면(삭제된 Flow 등) run 이 조용히 끝나 이전의 ask_phone 문구가 나가지 않는다. 출구가 필수로 검증되므로 드문 경우다.
- 변수 `verify.state` 는 실패한 대화에서 `none` 이다(변수 주입은 상태 해시만 읽는다). `verification_check` 는 변수를 쓰지 않는다. failure 흐름에 도착하면 `sms_verification` 이 사유 변수(`verify.issue_result=failed`, `verify.issue_reason`)를 쓴다.
- `failure_target_id` 흐름은 실패한 대화의 질문마다 실행된다. 이 흐름에 비용이 드는 액션(AI, 외부 호출, 메시지 발송)을 두지 않는 것이 좋다.
- `pending_target_id` 를 `sms_verification` 이 아닌 곳에 연결한 Flow 는 실패한 대화가 그곳으로 간다. 계약이 이 출구를 `sms_verification` 용으로 안내하므로 위험은 낮다.

### 2.5 지표

`flow_manager_verification_check_total{outcome}` 에 `failed` 를 더한다. 값은 verified, pending, failed, none, error. 상수 `verificationOutcomeFailed` 는 이미 있으므로 새 상수는 없고 Help 와 operations.md 만 바뀐다.

### 2.6 채널 중립 원칙

새 코드와 문서는 웹챗 세션 종료에 의존하지 않고 대화 ID 키(`verify:state:<id>`, `verify:failed:<id>`)와 TTL 만으로 동작한다. 세션 종료 시 인증 상태를 지우는 기능은 추가하지 않는다. SMS 대화 지원은 구현하지 않으며(`smsCodeResolveConversation` 이 웹챗이 아닌 대화를 거절), 이 문서에 확장 시 확인 항목만 적는다.

SMS 대화로 확장할 때 확인할 항목:

1. SMS 대화는 번호 쌍으로 영구히 이어진다. 웹챗의 "새 세션" 복구 경로가 없어, 실패한 대화는 `verify:failed` TTL(24시간)이 끝날 때까지 복구할 수 없다.
2. 실패 뒤 24시간 차단이 SMS 대화에서 적정한지(번호 오입력 한 번이 24시간 차단이 되는지)를 따로 정한다.
3. 인증 24시간이 유일한 만료 장치가 된다(세션 종료 신호가 없다). 길이가 SMS 에 적정한지 정한다.
4. 대화 ID 가 번호 쌍이므로 같은 번호로 여러 고객 Flow 가 쓰는 경우의 공유 범위를 확인한다.
5. SMS 대화에서는 대화 카운터(24시간)와 인증 상태(24시간)가 같은 길이가 되어, 이 작업이 의존하는 "카운터가 먼저 만료" 근거(1.1)가 약해질 수 있다. 재발급이 `conversation` 으로 거절되지 않는지(T3)를 다시 확인한다.

## 3. 설계

### 3.1 코드 변경

| 파일 | 변경 |
|---|---|
| `models/verification/main.go` | `VerifiedTTL = 24 * time.Hour` 와 주석, `ConversationTTL` 주석에 "대화 카운터와 실패 기록의 수명이며, 카운터가 verified 보다 먼저 만료해야 하므로 `VerifiedTTL` 이하여야 한다. 바꾸면 실패 기록 수명도 바뀐다" 를 적는다 |
| `pkg/activeflowhandler/actionhandle_sms_verification.go` | `smsVerificationTerminate` 의 failed 문구 분기(이동 없음)에서 신뢰된 대화에 `verificationScrubText` 를 failed 문구 발송 전에 호출한다(이동 분기의 `beforeMove` 와 같은 순서). 오류면 run 을 닫지 못한 것으로 보고 오류를 돌려준다(failure 이동 분기와 같은 처리) |
| `pkg/activeflowhandler/actionhandle_verification_check.go` | 2.3 의 순서. 실패 기록 읽기를 함수로 나누지 않고 `switch` 의 상태 없음 분기에서 읽는다. 함수 주석 갱신 |
| `pkg/activeflowhandler/actionhandle_verification_common.go` | `flow_manager_verification_check_total` Help 에 failed 추가 |
| `models/action/action.go`, `option.go`, `meta.go` | 주석 |
| `pkg/activeflowhandler/*_test.go`, `models/verification/limits_test.go`, `pkg/cachehandler/verification_test.go` | 3.2 |
| `docs/domain.md`(91, 97), `docs/operations.md`(149, 156, 158, 160) | 서술, 키 표, 지표(`flow_manager_sms_verification_total` 의 failed 와 이름이 같은 label 값이라는 한 줄 포함), 한도 |
| `bin-openapi-manager/openapi/openapi.yaml`(6471 근처, 6476-6488) 과 생성물(`bin-openapi-manager/gens/models/gen.go`, `bin-api-manager/gens/openapi_server/gen.go`, `gens/openapi_redoc/openapi.json`, `api.html`) | 설명 |
| `bin-ai-manager/pkg/actioncatalog/main.go`(300-302) | 설명(테스트가 보는 네 토큰 `pending_target_id`, `none_target_id`, `sends nothing`, `webchat` 유지) |
| `bin-api-manager/docsdev/source/flow_struct_action.rst`(1444, 1463, 1478, 1479, 1496, 1497, 1514-1516, 1577, 1612), `flow_tutorial_scenario.rst`(635, 666, 667), `variable_variable.rst`(82-85) 와 docsdev 빌드 산출물 | 설명 |

확인 후 변경 없는 곳: `pkg/cachehandler`(`VerificationFailureGet` 재사용, 상수 참조), `actionhandle_sms_code_test.go` 의 fixture, `docs/examples/sms-verification-flow.json`, `example_flow_test.go`, `docs/architecture.md`, `flow_overview.rst`, `webchat` 의 `session_idle_timeout`(다른 개념), openapi.yaml 의 "also after the visitor is verified" 문장(`sms_verification` 설명 쪽은 참), 과거 설계 문서.

### 3.2 테스트 목록 (코딩 단계에서 쓴다)

- T1 `limits_test`: `VerifiedTTL == 24h`(리터럴), 30분 단언 없음, `VerifiedTTL >= ConversationTTL`(둘이 같아져 이 부등식이 재발급 비거절의 유일한 안전 조건이다).
- T2 cachehandler: 상수가 아닌 리터럴 `24*time.Hour` 로 success 뒤 상태 키 TTL 과 `expire_at`, `already_verified` 의 `expire_at` 이 인증 시각+24h 이고 TTL 을 연장하지 않음(고정, 슬라이딩 아님).
- T3 cachehandler miniredis FastForward: 대화 한도 1 로 첫 발급과 인증 뒤 24시간-1초에는 `already_verified`, 24시간+1초에는 재발급이 `ok`(`conversation` 으로 거절되지 않음). 현재 30분 값에서도 통과하는 상수 관계 가드이며 RED 근거가 아니다.
- T4 verification_check: 실패 기록 -> pending 출구(outcome failed), 실패 기록 읽기 오류 -> none 출구(outcome error, 로그), 비웹챗 -> 저장소 호출 0건, verified 우선(miniredis 에 `verify:failed:<id>` 를 직접 쓰고 verified 해시를 만든 공존 상태는 운영에서는 없고 순서 고정용이라는 주석), pending 기존 동작 유지, 기존 `Test_verificationCheck_exits` 의 서브테스트 'a failed conversation has no state and goes to the none target' 는 새 계약으로 바꾸고, 'a flag next to a state is not read by the check' 는 이름이 거짓이 되므로 삭제 또는 개명. 공존 상태는 cachehandler 의 `verifyFailedKey` 를 쓸 수 없으므로 `e.mr.Set("verify:failed:"+<대화 id>, ...)` 로 직접 만든다. 배포 전부터 실패 기록이 있던 대화도 같은 경로(기록만 있고 상태 없음)다. outcome 단언은 `actionhandle_sms_code_test.go` 의 `testutil` 사용례를 따른다.
- T5 `smsVerFakeDB` 의 `VerificationFailureGet` 에 오류 주입 플래그(`failFailureGet atomic.Bool`)를 추가한다(기존 `e.mr.Close()` 는 ProgressGet 에서 먼저 실패하므로 부족).
- T6 `sms_verification` 통합: 실패 뒤 질문과 번호 재입력이 모두 path `[verification_check, sms_verification]`, SMS 0건, 대화 카운터 불변, `failure_target_id` 있음과 없음 두 경우(없으면 failed 문구). `Test_smsVerification_failureIsKept` 의 약한 `len(got) != 2` 를 `got[1] == TypeSMSVerification` 으로 바꾸고 'the check and the collect do not see the flag' 주석과 `Test_verificationCheck_exits` 의 옛 단언을 새 계약으로 갱신.
- T7 회귀(스크럽 오류 시 failed 문구가 나가지 않고 오류를 돌려주는 단언 포함): 실패 대화에서 번호 모양 텍스트를 보냈을 때 `failure_target_id` 가 있는 경우와 없는 경우 모두 `voipbin.conversation_message.text` 가 빈 문자열이고, 질문 텍스트는 비워지지 않는다(`sms_verification` 테스트의 기존 scrub 단언 선례를 따른다).
- T8 기존 `sms_code_issue`, `sms_code_verify` 테스트는 무변경, `go test -race` 의 기존 동시성 테스트는 그대로 통과.

코딩 후 `grep -rniE "30 ?(min|분)"` 로 수정 대상 파일에 인증 수명 30분 서술이 남지 않았는지 다시 확인한다.

### 3.3 롤백과 배포

롤백은 되돌림 커밋의 재배포다. 데이터 이전 없음. bin-flow-manager 는 자동 배포 서비스라 머지가 곧 배포이며 DB 스키마 변경이 없다.
