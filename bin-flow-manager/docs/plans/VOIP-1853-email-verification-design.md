# VOIP-1853 웹챗 이메일 인증 액션

기준: origin/main 23fdffc9e. 문서는 1장 이슈 확인/분석, 2장 디자인(결정과 계약), 3장 설계(코드 구조와 테스트)로 쓴다.
SMS 인증의 구조는 `VOIP-1811-three-actions-design.md`, `VOIP-1812-verified-ttl-and-failed-routing-design.md` 를 따르며, 다른 점만 적는다.

## 1. 이슈 확인/분석

요구: 웹챗 방문자의 이메일 주소를 인증번호로 확인하는 Flow 액션. Flow 하나는 SMS 와 이메일 중 하나만 쓴다. 발신 주소는 기존 기본 주소이고 제목과 본문은 고객사가 쓴다.

| 확인한 사실 | 코드 |
|---|---|
| 인증 액션은 SMS 용뿐이다 | `models/action/action.go` |
| 상태와 카운터는 대화 단위이며 수단 구분이 없다 | `pkg/cachehandler/verification.go` |
| `verification_check` 는 verified 면 통과시키고 `applyVerificationVariables` 는 `verify.state` 를 채운다 | `actionhandle_verification_check.go`, `actionhandle_sms_code.go` |
| 대기 중 SMS 인증은 모든 입력을 시도로 세고, 재발송 기본값 0, 만료는 최종 실패 | `actionhandle_sms_verification.go`, attempt 스크립트 |
| 이메일 발송은 goroutine 이라 전부 실패해도 호출자는 성공을 받는다. 과금은 `email_created` 시점 | `bin-email-manager/pkg/emailhandler/email.go`, `send.go` |
| `email_created` 의 제목과 본문은 conversation-manager 가 메시지로 저장하고 고객 웹훅으로 나간다 | `bin-conversation-manager/pkg/conversationhandler/email.go` |
| email-manager 는 오류 때 요청 전체, SendGrid 웹훅 원문, 제공자 오류 응답을 로그에 남긴다 | `listenhandler/main.go`, `hook.go`, `engine_sendgrid.go`, `engine_mailgun.go` |
| `logredact` 일반 등록은 64바이트까지다 | `pkg/logredact/main.go` |
| 모르는 액션은 건너뛰고 다음 액션으로 간다 | `pkg/activeflowhandler/execute.go` |

## 2. 디자인

### 2.1 액션

- `email_collect`: `phone_number_collect` 의 이메일판. 주소를 `voipbin.collect.email` 에 쓰고 다음 액션으로 간다.
- `email_verification`: `sms_verification` 의 이메일판. 재발송 규칙만 다르다(2.5).
- `verification_check`: 선택 옵션 `method`(`sms` 또는 `email`). 없거나 빈 문자열이면 `sms`. 다른 값은 저장 때 거절하고, 실행 때는 기존 옵션 오류와 같이 실행을 끝낸다(통과시키지 않음).
- 원자 액션(issue, verify)은 만들지 않는다.
- 세 액션 모두 `MediaTypeNone` 이다(관문은 다른 reference 에서도 건너뛰지 않고 처리기가 닫는다).

표준 배치(VOIP-1811 의 SMS 배치와 같다). 방문자 메시지마다 첫 액션부터 다시 실행하므로 순서를 지켜야 한다.

| 순서 | 액션 | 출구 |
|---|---|---|
| 1 | `verification_check` (`method=email`) | next: 본 흐름. `pending_target_id`: 3. `none_target_id`: 2 |
| 2 | `email_collect` | next: 3 |
| 3 | `email_verification` (`email=${voipbin.collect.email}`) | next: 본 흐름. `failure_target_id`: 실패 흐름 |

`method` 를 빠뜨리면 `verification_check` 는 SMS 저장소를 읽는다. 이메일로 인증한 방문자는 통과하지 못하지만, 그 대화가 24시간 안에 SMS 인증을 마쳤다면(같은 위젯이 전에 SMS Flow 를 썼을 때) 이메일 인증 없이 본 흐름으로 간다. RST 에 이 경우와 위 배치를 적고 예제 Flow 를 둔다. 여러 액션을 함께 보는 저장 검사는 넣지 않는다.

### 2.2 수단 분리 (R2)

- 저장 키를 나눈다. SMS 는 지금의 `verify:*` 그대로, 이메일은 `verifyemail:*` 로 같은 종류(state, failed, cooldown, conv, num10m, num24h, widget, widgetcap)를 둔다. 기존 상태는 모두 SMS 이며 이전 작업이 없다. 롤백한 구버전은 이메일 상태를 읽지 못한다.
- 따라서 통과, already_verified, 실패 기록, 시도 수, 발송 카운터가 모두 수단별이다. 한 수단의 실패는 다른 수단을 막지 않는다. 이유: Flow 마다 한 수단만 쓰므로, 막으면 위젯의 Flow 를 바꾼 방문자가 새 수단을 시작하지 못한다. 발송 남용은 수단별 한도가 막는다.
- 한도 값은 SMS 와 같다(30초 간격, 대화당 5회, 고객과 주소당 10분 3회와 24시간 10회, 위젯당 하루 300회). 위젯 일일 한도는 SMS 와 공유하지 않는다(R9). 이유: 키를 수단별로 통일하고, 한 위젯의 Flow 는 한 수단만 쓴다.
- 인증 유지 24시간, 코드 3회 시도는 SMS 와 같다.

### 2.3 변수 (R1)

| 변수 | 값 |
|---|---|
| `voipbin.collect.email` | `email_collect` 가 받은 주소 |
| `verify.email` | 인증한 주소. verified 일 때만 |
| `verify.email_state` | `none`, `pending`, `verified` |
| `verify.email_expire_at` | 코드 또는 인증의 만료 시각 |
| `verify.result`, `verify.remaining_attempts`, `verify.issue_result`, `verify.issue_reason` | 그 실행의 결과. SMS 와 같은 이름과 값(이유에 `invalid_email` 추가) |

`verify.state`, `verify.expire_at`, `verify.phone_number` 는 SMS 전용으로 남는다. 따라서 `verify.state` 로 분기하는 기존 Flow 는 이메일 인증으로 통과하지 않는다. 새 `verify.email*` 변수는 `verify.` 접두어라 외부 주입과 상속에서 지워지며, `applyVerificationVariables` 가 이메일 저장소에서 채운다. 상태 조회 호출은 늘리지 않고 기존 `VerificationStatusGet` 의 결과에 선택적 이메일 상태를 함께 담으며, `Status.Email` 이 nil 이면(읽기 실패, 기존 mock) `verify.email*` 를 쓰지 않는다(기존 SMS 테스트의 호출과 변수가 그대로다). 이메일 상태만 읽지 못하면 `verify.email*` 만 빼고 SMS 변수는 그대로 쓴다.

### 2.4 주소 형식 (R3)

앞뒤 공백을 뺀 입력 전체가 주소 하나여야 한다. `ParseAddress` 성공, 표시 이름 없음, 파싱한 주소가 입력과 같음, ASCII, 전체 254바이트와 local 64바이트 이하, `$`, `{`, `}` 없음, 도메인은 영문자, 숫자, `-`, `.` 로만 되고 점이 있으며 IP literal 이 아님. `이름 <a@b.com>`, `<a@b.com>`, `a@b.com (x)`, 목록은 거절한다. 발송에는 입력한 주소를 쓰고, 주소 비교는 소문자로 한다. 주소당 한도 키는 소문자에서 local 의 `+` 뒤를 뺀 값의 해시다(plus 주소로 한도를 피하지 못하게). 점 변형 같은 제공자별 별칭은 구분하지 않으며 대화당, 위젯당 한도가 남는다.

이 검사는 주소가 들어오는 모든 경로(`email_collect` 의 입력, 재발송으로 적은 주소, 치환한 옵션 `email`)에 같이 적용한다.

방문자가 적은 주소는 변수 `voipbin.conversation_message.text` 가 아니라 원문 메시지에서 읽는다. `voipbin.conversation_message.id` 의 메시지를 `ConversationV1MessageList` 로 조회하고(필터: id, 이 대화의 conversation_id, direction=incoming, deleted=false, 크기 1. conversation-manager 에 단건 조회 경로는 없다), 돌아온 행의 id, 대화, 방향을 다시 확인한 뒤 원문에 위 검사를 적용한다. conversation-manager 는 바꾸지 않는다. 글 변수가 비어 있으면(앞 액션이 이미 처리한 글) 원문을 읽지 않는다. 조회 실패, 결과 없음, 불일치는 주소로 쓰지 않고 이번 실행을 끝낸다(통과시키지 않음). 코드 입력 판정은 SMS 와 같이 글 변수를 쓴다.

### 2.5 email_verification 의 단계와 재발송 규칙 (R5)

방문자 메시지마다 한 단계를 처리한다. 신뢰할 수 없는 대화, 실패 기록, verified 처리는 SMS 와 같다. `남은 발송`은 대화의 발급 수가 `1 + max_retries` 보다 작다는 뜻이다.

| 상태 | 입력 | 처리 |
|---|---|---|
| none | (무관) | 옵션 `email` 이 있으면 그 주소로 발급. 없으면 `retry` 문구(발송 없음) |
| pending | 코드 모양(4~8자리 숫자) | 시도 1회. 성공, 불일치, 잠김은 SMS 와 같다 |
| pending | 유효한 주소 | 재발송 요청. 남은 발송이 있으면 새 코드 발급(이전 코드 무효), 없으면 `no_resend` |
| pending | 그 밖의 글(질문, 깨진 주소) | 시도를 쓰지 않고 `waiting` |
| 만료 | 유효한 주소, 남은 발송 있음 | 새 코드 발급 |
| 만료 | 그 밖, 남은 발송 있음 | `retry`(주소를 다시 보내 달라) |
| 만료 | 남은 발송 없음 | 최종 실패 `code_expired` |

발급이 거절될 때(한도):

| 대기 코드 | 거절 사유 | 처리 |
|---|---|---|
| 유효함 | 30초 간격, 목적지가 같음 | `code_sent` (방금 보낸 코드가 유효하다) |
| 유효함 | 30초 간격, 목적지가 다름 | `retry` |
| 유효함 | 대화, 주소, 위젯 한도 | `no_resend`, 기존 코드 유지 |
| 만료 | 30초 간격 | `retry` |
| 만료 또는 없음 | 대화, 주소, 위젯 한도 | SMS 와 같이 최종 실패(`retries_exhausted`, `rate_limited`, `daily_cap`) |

발송이 실패할 때: reserve 는 새 코드를 쓰기 전에 이전 상태를 지우고 cancel 은 새 상태를 지우므로, 재발송 발송이 실패하면 이전 코드도 쓸 수 없다. 처리는 SMS 와 같다. `internal` 은 기록 없이 이번 실행만 실패 출구(또는 `failed` 문구)로 가고 다음 메시지는 새로 시작한다. `send_rejected` 는 최종 실패로 기록한다. 이전 코드를 살리려고 저장 스크립트를 바꾸지 않는다.

- 코드 모양이 아닌 글이 시도를 쓰지 않아도 추측 가능 횟수는 늘지 않는다.
- 주소가 든 방문자 글은 코드, 전화번호와 같이 다음 액션으로 가기 전에(통과, 재발송, 실패 이동) 글 변수에서 비운다.
- `max_retries=0` 이면 기본 `code_sent`, `waiting` 문구의 재발송 안내와 달리 `no_resend` 가 나간다. RST 에 이 경우 문구를 바꾸라고 적는다.
- 재발송 목적지:
  1. 이번 실행에서 옵션 `email` 이 값을 가지면 그 값이다. 방문자가 적은 주소는 목적지가 아니다.
  2. 옵션이 비어 있고 대기 중인 코드의 출처가 방문자이면, 새로 적은 주소다(오타 정정).
  3. 옵션이 비어 있고 출처가 Flow 이면, 저장된 대기 주소다. 방문자가 코드를 자기 주소로 돌릴 수 없다.
- 출처 판정: 치환 전 옵션 `email` 이 정확히 `${voipbin.collect.email}` 일 때만 방문자이고, 그 밖과 불명은 Flow 다. 핸들러에는 치환한 옵션만 오므로 치환 단계에서 내부 옵션 키 `email_from_collect` 를 항상 덮어써 넘긴다(저장한 값이나 API 로 넣은 값은 무시된다). 같은 액션을 다시 치환하면 템플릿이 없어 Flow 가 된다(닫히는 쪽). 출처는 발급할 때 상태에 함께 저장한다. `voipbin.collect.email` 은 `email_collect` 의 출력이므로 Flow 가 다른 값으로 덮어쓰지 않는다고 RST 에 적는다.
- 기본값에서 메일을 못 받은 방문자는 주소를 다시 적어 한 번 더 받는다(`max_retries` 기본 1). `max_retries=0` 을 명시하면 재발송이 없다. 0 과 생략을 구분하도록 `max_retries` 는 포인터 필드다.
- SMS 동작은 바꾸지 않는다.

### 2.6 옵션

| 옵션 | 범위 | 기본값 |
|---|---|---|
| `email` | 문자열, 치환 가능. 저장 때 필수 | 없음 |
| `subject` | 치환 후 200자(UTF-16) 이하. `${verify.code}` 사용 가능 | `Your verification code` |
| `message` | 치환 후 5000자 이하, 평문. `${verify.code}` 가 없으면 본문 끝에 코드를 붙인다 | `Your verification code is ${verify.code}.` |
| `code_length` | 4~8 | 6 |
| `max_attempts` | 1~3 | 3 |
| `max_retries` | 0~4 | 1 |
| `code_timeout` | 10~600초 | 600 (메일 지연을 고려) |
| `prompts` | `code_sent`, `wrong_code`, `waiting`, `no_resend`, `retry`, `verified`, `failed`. 각 300자 이하, 빈 문자열은 보내지 않음 | 아래 |
| `failure_target_id` | 자기 자신이 아닌 액션 | 없음 |

`email_collect` 의 옵션은 `prompts.ask_email`, `prompts.invalid_email` 이다.

| 키 | 기본 문구 |
|---|---|
| `ask_email` | Please enter your email address, for example name@example.com. |
| `invalid_email` | That email address is not valid. Please enter one address, for example name@example.com. |
| `code_sent` | We sent a verification code to your email. Please enter it here. It can take a few minutes, so check your spam folder too. To get a new code, send your email address again. |
| `wrong_code` | That is not a valid code. Please enter the code from the latest email we sent. |
| `waiting` | Please enter the code from the email we sent. If it has not arrived, check your spam folder or send your email address again. |
| `no_resend` | We cannot send another code now. Please check your spam folder and enter the code from the latest email. |
| `retry` | We could not complete this step. Please wait a moment, then send your email address again to get a new code. |
| `verified` | Thank you. Your email address is verified. |
| `failed` | We could not verify your email address. Please try again later. |

`substituteActionOption` 은 새 두 타입을 SMS 인증 타입과 같이 처리한다(R10). `message`, `subject` 는 코드 자리표시자를 보존해 치환하고, `prompts` 는 보낼 때 치환하며, 방문자 글 변수는 옵션의 모든 필드에서 비운다.

### 2.7 email-manager 의 가린 발송 (R7)

- 새 내부 경로 `POST /v1/emails/redacted` 와 RPC `EmailV1EmailSendRedacted`. 검사(주소, 본인확인, 잔액)와 과금은 일반 발송과 같다. 첨부는 받지 않는다.
- 저장 레코드의 제목과 본문은 자리표시 문구다. 실제 제목과 본문은 레코드의 별도 복사본에 넣어 `Send` 에만 넘긴다. 저장, 캐시, 이벤트, 웹훅, RPC 응답, 대화 메시지에는 자리표시 문구만 있다.
- 제목에 코드가 들어갈 수 있으므로 제목도 함께 가린다(R3 의 "함께 가림"). 고객사는 이메일 내역에서 인증 메일의 제목과 본문을 볼 수 없다. RST 에 적는다.
- flow-manager 는 이 경로가 실패해도 일반 발송으로 다시 보내지 않는다.
- 일반 발송 경로는 DB 오류와 잔액 조회 실패까지 형 없는 400 으로 답한다. 가린 경로는 그대로 두면 일시 장애가 방문자를 24시간 잠그므로, 형 있는 오류로 답한다. 주소, 본인확인, 잔액 부족의 거절은 400 계열, 그 밖의 실패는 500(internal)이다.
- flow-manager 는 거절만 `send_rejected` 로 분류하고, 형 있는 internal, 404, 시간 초과, 그 밖의 오류는 `internal` 로 분류한다. 카운터는 돌려주지 않는다.
- 실제 전송이 실패해도 과금되는 것은 기존 이메일과 같다. 문서에 적는다.

### 2.8 로그 (R6, R8)

- flow-manager: 이메일 주소는 상한 254바이트의 전용 등록을 쓴다. 구조 규칙에 `verify.email`, `voipbin.collect.email`, `email_verification` 옵션(`email`, `subject`, `message`)을 추가하고, 방문자 글 변수 안의 주소 모양 부분 문자열(`이름 <a@b>`, 문장 속 주소, 목록 포함)을 가린다.
- email-manager: 요청 로그는 경로와 방식만 남기고 본문을 남기지 않는다(일반 발송, 가린 발송, hooks, 알 수 없는 경로 모두). SendGrid 웹훅 오류는 원문 대신 이벤트 종류와 id 만, 제공자 오류 응답은 주소를 가려 기록한다.
- 다른 서비스의 로그는 이 변경의 범위가 아니다. 가린 발송의 이벤트에는 코드가 없다.

### 2.9 배포와 롤백 (R11)

- 권장 순서는 email-manager, flow-manager, 편집기다. 한 PR 의 서비스들은 배포 순서가 보장되지 않으므로 새 액션을 쓰는 Flow 는 모든 서비스의 배포가 끝난 뒤에 만든다. 편집기는 그 뒤에 배포한다.
- flow-manager 가 먼저 새 버전이어도 구 email-manager 는 새 경로에 404 를 답해 코드가 발송되지 않는다(`internal`).
- 섞인 동안 구 flow-manager 는 새 액션을 건너뛰고 `method` 를 무시한다. 즉 이메일 인증 관문이 열린다. 새 설정이나 플래그로 막지 않는다.
- 롤백은 flow-manager 를 email-manager 보다 먼저 되돌린다. 롤백하면 이메일 인증 Flow 의 관문이 열리므로 전진 수정을 기본으로 한다. 두 점을 `docs/operations.md` 에 적는다.
- DB 스키마와 새 설정은 없다.


## 3. 설계

### 3.1 bin-email-manager

- `models/email`: `SubjectRedacted`, `ContentRedacted` 상수(`[redacted]`).
- `EmailHandler.CreateRedacted(ctx, customerID, activeflowID, destinations, subject, content)`. `Create` 와 검사(주소, 본인확인, 잔액)를 공유한다. 거절은 형 있는 오류(`InvalidArgument` 주소, `FailedPrecondition` 본인확인, `PaymentRequired` 잔액), 그 밖(잔액 RPC 실패, DB)은 `Internal`. `Create` 의 오류 모양은 바꾸지 않는다.
- 레코드는 자리표시 문구로 저장한다. 반환값과 `email_created` 가 쓰는 포인터는 바꾸지 않고, 그 복사본에 실제 제목과 본문을 넣어 goroutine 의 발송에 넘긴다.
- 제공자 오류 로그: `scrubAddresses`, `scrubContent` 가 주소 모양 문자열과 4자리 이상의 숫자열을 가린다. 일반 발송은 주소만, 가린 발송은 숫자열도 가리고 실제 제목과 본문 문자열도 지운다. 적용 위치: `Send` 의 provider 오류 로그, SendGrid 의 `response_body`(주소와 숫자열), `response_headers` 는 남기지 않는다. 가린 발송인지는 레코드의 복사본이 아니라 `Send` 의 서명은 두고 내부 함수의 인자로 넘긴다.
- listenhandler: `POST /v1/emails/redacted`(`regV1EmailsRedacted`). `processRequest` 의 로그 필드는 `method`, `uri` 만 쓴다(`request`, `data` 제거). `v1EmailsGet` 의 `request` 필드도 같다. 오류 로그의 오류 문자열은 주소를 가린다. 가린 경로의 본문 해석 실패는 400 이며 본문을 로그에 남기지 않는다. 첨부 필드는 무시가 아니라 400.
- `hookSendgrid`: `event` 필드 대신 이벤트 종류와 email id 만. unmarshal 오류에서 원문을 뺀다.
- bin-common-handler: `EmailV1EmailSendRedacted(ctx, customerID, activeflowID, destinations, subject, content)`, mock 재생성.

### 3.2 bin-flow-manager 모델

- `models/verification`
  - `Method`(`sms`, `email`), `NormalizeEmail(input) (string, bool)`(2.4 의 검사, 저장 검사와 핸들러가 공유), `EmailInText(text) bool`, `EmailPattern`.
  - `ReasonInvalidEmail`, 변수 `verify.email`, `verify.email_state`, `verify.email_expire_at`, 옵션 범위 상수, 기본 문구 `DefaultEmailPrompts`, 문구 키 `ask_email`, `invalid_email`, `waiting`, `no_resend`.
  - `ReserveParams` 에 `Method`(빈 값은 sms), `Email`, `FromVisitor`. `Status.Email *EmailStatus`, 새 타입 `EmailStatus`, `EmailProgress`, `EmailVerified`(이메일 값을 `PhoneNumber` 필드에 담지 않는다).
- `models/action`: `email_collect`, `email_verification` 타입, 목록, media(`None`), meta(collect 는 Core, verification 은 Sensitive), 옵션 구조체와 registry, `OptionVerificationCheck.Method`. `OptionEmailVerification.MaxRetries` 는 `*int`. `email_from_collect` 는 구조체 필드가 아니라 옵션 map 의 내부 키다.
- 저장 검사: `ValidateEmailCollect`, `ValidateEmailVerification(option, ownID, requireEmail)`(저장 때는 email 필수, 문자열, 256자 이하, 템플릿이 아니면 `NormalizeEmail`. 실행 때는 `requireEmail=false` 로 email 검사를 뺀다. 대기 단계에서는 치환 결과가 빈 문자열이다. SMS 의 `requirePhone` 과 같다. code_length, 횟수와 시간, prompts, failure_target_id, subject 와 message 는 문자열), `ValidateVerificationCheck` 에 `method`. actionhandler 오류 코드 `INVALID_EMAIL_COLLECT_OPTION`, `INVALID_EMAIL_VERIFICATION_OPTION`.

### 3.3 저장소

- 기존 메서드의 서명과 SMS 키를 바꾸지 않는다. 키 접두어는 `ReserveParams.Method` 로 고른다(`verify` 또는 `verifyemail`). 주소당 한도 해시는 2.4 의 정규화 값.
- `reserveScript` 는 ARGV[18] 이 있을 때만 상태에 `origin` 을 쓴다(SMS 호출은 그대로). 이메일 상태 해시의 대상 필드는 기존 스크립트를 쓰기 위해 `phone` 을 그대로 쓰며 Go 타입에서는 `Email` 이다.
- 새 메서드 `VerificationEmailAttempt`, `VerificationEmailFail`, `VerificationEmailFailureGet`, `VerificationEmailProgressGet`(cachehandler, dbhandler). 기존 함수의 본체를 접두어 인자를 받는 내부 함수로 옮겨 공유한다.
- `VerificationStatusGet` 은 SMS 를 읽은 뒤 이메일 상태를 읽어 `Status.Email` 에 담는다(상태가 없어도 `none`). 이메일 읽기 실패는 `Email=nil` 이고 SMS 결과는 그대로다.

### 3.4 bin-flow-manager 핸들러

- 새 파일 `actionhandle_email_collect.go`, `actionhandle_email_verification.go`(발급 포함), `actionhandle_email_common.go`, `actionhandle_email_errors.go`. SMS 핸들러는 고치지 않는다. 공통 함수(대화 확인, 글 읽기, 종료, 이동, 문구 전송)를 재사용하고, 문구 전송은 기본 문구를 인자로 받는 내부 함수로 나눈다.
- 방문자 주소 읽기: 글 변수에 `@` 가 있을 때만 원문 메시지를 조회한다(`@` 가 없는 글에는 주소가 없으므로 코드 입력과 질문에는 조회하지 않는다). 2.4 의 필터와 행 확인을 적용하고 원문과 메시지 객체는 로그에 넣지 않는다. 파싱한 주소는 254바이트 전용 등록을 먼저 한다.
- 발급: 주소 정규화, 코드 생성과 등록, 제목과 본문 조립(제목의 줄바꿈은 공백, 제목 200, 본문 5000 초과는 `message_too_long`), reserve, `EmailV1EmailSendRedacted`, 실패 시 cancel(환급 없음). 오류 로그에서 제목, 본문, 주소를 지운다. 발송 오류 분류는 2.7(`InvalidArgument`, `FailedPrecondition`, `PaymentRequired`, `PermissionDenied` 와 그 status 만 `send_rejected`).
- 단계는 2.5 의 표를 그대로 코드의 분기로 쓴다. pending 에서 Attempt 가 `expired` 를 돌려주면 만료 행과 같이 처리하고, `none` 은 SMS 의 `AfterNone` 과 같이 다시 읽는다.
- `verification_check`: `method=email` 이면 이메일 저장소를 읽는다. 저장 검사와 같은 옵션 검사가 다른 값을 실행 때 닫는다.
- `substituteActionOption`: 새 두 타입은 `substituteVerificationOption` 으로 간다. 거기서 `subject` 도 `message` 처럼 자리표시자를 보존해 치환하되 SMS 타입의 동작은 그대로이며, `email_verification` 은 치환 전 템플릿으로 `email_from_collect`(bool)를 덮어쓰고(옵션 map 이 nil 이면 아무것도 하지 않는다), 치환한 `email` 값을 로그 가림에 등록한다(치환 직후의 Debug 로그보다 먼저). 이 내부 키는 activeflow 의 현재 액션 옵션에도 보이는 bool 이며 값 정보는 없다.
- `applyVerificationVariables`: `st.Email` 이 있으면 `verify.email_state` 와 만료, verified 면 `verify.email`.
- 비우기: 이메일 핸들러는 코드, 전화번호, 주소(`EmailInText`) 중 하나가 든 글을 비우는 `emailVerificationScrubText` 를 쓴다. 인증되지 않은 채 끝나는 출구(대기, 실패)에서는 4자리 이상 숫자열이 든 글도 비운다. 통과, 재발송, 실패 이동, 실패 문구의 모든 출구에서 이것을 쓰며 SMS 의 비우기 함수는 고치지 않는다. 종료와 이동 흐름은 SMS 의 것을 재사용하지 않고 이 함수를 부르는 이메일용을 둔다.
- 주소 등록 지점: 원문에서 파싱한 주소, 치환한 옵션 `email`, 저장 상태 읽기(대기 주소, 인증 주소), attempt 성공, `applyVerificationVariables`. `logredact.RegisterSensitive` 에 `verify.email`, `voipbin.collect.email` 을 254바이트 상한으로 더해, 치환으로 다른 키에 옮겨진 값도 가린다.
- listenhandler: 알 수 없는 경로와 처리 실패의 로그가 요청 본문을 메시지 문자열에 넣고 있어 구조 규칙이 적용되지 않는다. 두 로그를 `method`, `uri`, `data_size`, `err` 로 바꾸고 공통 로그의 `request` 필드도 `method`, `uri` 로 바꾼다.
- execute.go 분기, dispatch metric 의 대상 서비스, `promEmailVerificationTotal`, `promEmailCollectTotal`.
- logredact: `RegisterEmail`(상한 254), 구조 규칙(`verify.email`, `voipbin.collect.email` 전체, 방문자 글의 주소 부분 문자열(`${` 예외 없이 가린다), `email_verification` 옵션의 `email`, `subject`, `message`).

### 3.5 그 밖

openapi(타입 enum, 옵션 schema, `method`)와 openapi, api gens, ai-manager actioncatalog, RST 4개와 HTML, `docs/examples/email-verification-flow.json`, flow-manager 와 email-manager 의 docs(architecture, domain, operations. 2.9 의 순서와 롤백 포함).

### 3.6 테스트 (인수 조건)

| 조건 | 테스트 |
|---|---|
| 1, 10 수단 분리 | 핸들러: miniredis 저장소에서 SMS verified 는 email 의 check 와 verification 을 통과하지 못하고 반대도 같다. 변수도 섞이지 않는다 |
| 2, 7 SMS 불변 | 기존 테스트를 고치지 않고 통과. reserve 의 SMS 키와 필드 확인 |
| 3, 8 노출 | Debug 버퍼, CurrentAction, ExecutedActions, 변수, 발송 RPC 외의 인자에 코드 없음. 원문에만 주소가 있는 로그. 핸들러 전 로그(listenhandler 의 처리 실패, variables POST, 치환 로그, 커스텀 변수로 옮긴 주소). email-manager: 저장 레코드, 이벤트, 응답은 자리표시 문구, 제공자에게만 실제 값, 오류와 요청 로그 |
| 4 한도 | cooldown, 대화, 주소(대소문자, plus), 위젯, 오입력, 만료, 재발송 표의 모든 행 |
| 5 웹챗 외 | 발송 호출 없음 |
| 6 재발송 | 기본값에서 같은 주소 재발송 1회, 두 번째는 `no_resend`, 만료 뒤 재발송, 출처별 목적지 3가지 |
| 9 동시성 | 같은 대화의 동시 실행에서 발송 1회, `go test -race` |
| 비우기 | 통과, 재발송, 실패 이동, 실패 문구 뒤 글 변수가 비어 있다 |
| 치환 | 실제 치환을 거쳐 핸들러까지 가는 출처 판정(템플릿, 리터럴, 다른 변수, 옵션 nil) |
| 형식 | `NormalizeEmail` 표, 저장 검사 표, 실행 때 빈 email. `meta_golden_test` 에 새 타입 두 행 추가, `failure_target_id` 의 `ref:"action"` |

구현 순서는 모델과 검사, email-manager 와 RPC, 저장소, 핸들러, logredact, 공개 스키마와 문서. 각 단계에서 테스트를 먼저 쓴다.
