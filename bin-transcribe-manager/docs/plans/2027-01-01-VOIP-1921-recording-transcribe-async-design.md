# VOIP-1921: recording 변환 요청이 변환 완료까지 블로킹됨

## 1. 티켓 검토 (이슈 확인/분석)

판정: 유효. 기준: `origin/main` c16c25f9d9.

### 1.1 증상과 원인 (코드로 확인)

- `POST /transcribes` 와 `POST /service_agents/transcribes` 의 recording 요청은 `bin-api-manager` 가 `TranscribeV1TranscribeStart`(한도 60초)를 부르고, `transcribehandler.startRecording` 이 조회, 생성(progressing), STT, done 전이를 그 요청 안에서 차례로 실행한다(`pkg/transcribehandler/recording.go`). 변환이 60초를 넘으면 호출자는 실패를 받고 변환은 계속된다.
- STT 는 `LongRunningRecognize` 뒤 `op.Wait(ctx)` 이며 시간 한도가 없다(`ctx` 는 `listenhandler` 의 `context.Background()`). `in`, `out` 파일을 순서대로 처리한다(`pkg/transcripthandler/recording.go`, `process.go`).
- storage 파일 목록 조회 실패, STT 실패, 프로세스 재시작, done 저장 실패는 기록을 `progressing` 으로 남기며 이를 자동으로 정리하는 수단이 없다(수동 `Delete` 만 가능). RPC 는 처리 전에 ack 하므로(`rabbitmqhandler/consume.go`) 재시작으로 끊긴 요청은 다시 전달되지 않는다. 상태값은 `progressing`, `done` 둘뿐이다(`models/transcribe/transcribe.go`).
- `result.Alternatives[0]` 을 길이 확인 없이 읽는다(`process.go`). 빈 배열이면 panic 이며 이 경로에 `recover()` 가 없어 프로세스 전체가 죽는다.
- 호출 한도는 호출자마다 다르다: api-manager 60초, flow-manager `transcribe_recording` 30초(녹음마다), ai-manager 요약 300초(요약 요청의 바깥 한도는 API 50초, Flow 60초), `transcribe-control` 은 같은 프로세스에서 직접 실행. 동기 실행 동안 공유 큐 worker(10개)를 점유한다.

### 1.2 같이 고쳐야 하는 것 (바로 응답하면 드러나는 경로)

- 기존 기록 조회 `TranscribeGetByReferenceIDAndLanguage` 에 고객 조건과 상태 조건이 없다. AI 요약이 시스템 소유(`cmcustomer.IDAIManager`)로 만든 기록을 고객 요청이 돌려받을 수 있고, 시스템 요청이 고객의 진행 중 기록을 돌려받을 수 있다.
- `startRecording` 은 조회가 NotFound 가 아닌 오류로 실패해도 새 기록을 만든다. 조회와 생성 사이에 잠금이나 unique 제약이 없다. caller 가 id 를 지정했는데 같은 녹음과 언어의 기록이 있으면 409 다(2026-09-03 caller-specified id 계약. 유지한다).
- AI 요약이 done 이 아닌 변환을 읽을 수 있다. recording 의 Start 와 Regenerate(`getRecordingTranscripts`)는 재사용 후보는 done 으로 거르지만, 새로 시작한 `TranscribeStart` 의 반환값 상태를 확인하지 않는다(위 고객 조건 없는 조회 때문에 진행 중 기록이 돌아온다). reference_type transcribe(`startReferenceTypeTranscribe`)는 상태를 전혀 보지 않는다. 빈 요약이 만들어지거나 기존 요약이 덮어써진다.
- AI 요약의 recording 경로는 `TranscribeStart` 가 끝난 결과를 돌려준다는 데 의존한다. 따라서 ai-manager 는 동기 호출을 유지해야 한다. 지금은 통화 Flow 의 `transcribe_recording` 이 30초 안에 끝나는 변환을 기다린 뒤 넘어가므로, 그 뒤에 들어오는 recording 요약(`POST /aisummaries`, call 이 아닌 activeflow 의 `ai_summary`)은 `done` 을 읽는다. 바로 응답하면 진행 중인 기록을 만나므로 요약이 기다려 줘야 한다(30초를 넘는 변환은 지금도 Flow 의 호출이 실패해 요약이 진행 중 기록이나 새 변환을 읽는다. 기존 결함이다). 같은 activeflow 에서는 이 순서가 되지 않는다(`transcribe_recording` 은 call 에서만 변환을 시작하고 `ai_summary` 는 call 에서 건너뛴다). Flow `ai_summary` action 의 오류는 activeflow 를 종료시킨다(`execute.go`).
- reference_type transcribe 요약도 같은 회귀가 있다. recording 변환의 id 로 `POST /aisummaries` 나 call 이 아닌 activeflow 의 `ai_summary(reference_type=transcribe)` 를 요청할 수 있다. 지금은 30초 안에 끝난 변환이 통화 Flow 가 넘어가기 전에 `done` 이 되지만, 바로 응답하면 진행 중인 기록을 읽는다. 따라서 recording 변환을 가리키는 transcribe 참조도 진행 중이면 한도 안에서 기다려야 한다. call, confbridge 변환의 transcribe 참조는 바꾸지 않는다.
- `transcribe-control` 의 start 는 같은 프로세스에서 `handler.Start` 를 부르고 끝난다. 비동기면 변환이 끊기므로 동기를 유지한다.
- 요약의 재사용 후보 조회는 언어와 무관하지만 done 만 본다. 후보가 없으면 `en-US` 로 새로 변환한다(`defaultSTTFallbackLanguage`). 바로 응답하면 `ko-KR` 변환이 진행 중일 때 들어온 요약 요청이 진행 중인 `ko-KR` 기록을 못 보고 한국어 녹음을 `en-US` 로 변환해 요약한다. 고객별 조회를 적용하면 시스템 소유 요청은 같은 언어라도 고객의 진행 중 기록을 받지 못하므로, 기다릴 대상은 재사용 후보 조회에서 찾아야 한다.
- `UpdateStatus` 는 조건 없는 UPDATE 다. 삭제된 기록에도 done 을 쓰고 이벤트를 낸다.
- 변환 중 `Delete` 는 그 시점의 transcript 만 지운다. 이후 변환 작업이 새 transcript 를 만들고 `transcript_created` 를 보낸다. 고객 삭제 cascade 에서도 같다.
- `Stop`, `HealthCheck`, `Delete` 는 `done` 만 끝난 상태로 본다.
- `bin-api-manager` 의 `TranscribeStop` 은 상태와 무관하게 기록의 host 큐로 RPC 를 보낸다. 이전 프로세스가 만든 recording 기록은 host 큐가 없어 요청이 시간 초과가 된다. host 가 살아 있어도 progressing recording 의 Stop 은 `INVALID_REFERENCE_TYPE` 이다.
- 공개 표면: OpenAPI 상태 enum 은 `progressing`, `done` 뿐이고(`openapi.yaml`, 생성물), RST 문서는 완료 뒤 응답을 계약으로 적으며 `transcribe_failed` 와 시간 한도가 없다.
- `bin-flow-manager` 의 `transcribe_recording` 은 첫 녹음의 시작 실패에서 return 해 나머지 녹음을 건너뛴다(`pkg/activeflowhandler/actionhandle.go`). Flow 자체는 다음 action 으로 간다(`execute.go`).

### 1.3 반증 시도

- `cf7e48fcc7..origin/main` 의 `transcribehandler`, `transcripthandler`, `summaryhandler` 변경 없음. 열린 PR 에 같은 코드를 고치는 것 없음.
- 활성 저장소 8곳에서 transcribe 식별자를 검색했다. recording 변환의 응답 시점이나 상태값에 의존하는 코드는 이 저장소의 api, flow, ai, transcribe 서비스와 `monorepo-javascript` 의 square-admin(별도 PR), `monorepo-monitoring` 의 검증기(done 까지 폴링)뿐이다. `bin-conference-manager`, `bin-interpret-manager`, ai-manager 의 listen 경로, mcp, mobile, square-talk 은 call 과 confbridge 변환만 쓴다. `bin-timeline-manager` 는 상태로 분기하지 않는다(분석의 transcript 수집은 best-effort 이며 activeflow 가 끝난 직후에는 진행 중인 변환의 녹취가 빠질 수 있다. Flow 가 기다리지 않는 계약의 결과이며 바꾸지 않는다).
- 재현: 수정 전 코드는 STT 가 끝나기 전에 응답하는 경로가 구조상 없다. 단위 시험으로 STT 를 멈춰 둔 상태에서 비동기 요청이 돌아오는지 확인한다(수정 전 실패).

### 1.4 범위

안: 바로 `progressing` 응답, 상태 `failed` 와 이벤트 `transcribe_failed`, 시간 한도와 동시 실행 상한, 끊긴 변환 정리, 고객별 기존 기록 조회, 조건부 종료 전이, AI 요약의 done 확인, AI 요약(recording 참조의 Start 와 Regenerate, recording 변환을 가리키는 transcribe 참조)이 고객의 진행 중인 recording 변환(언어 무관)을 한도 안에서 기다리고 done 이 아니면 4xx 로 거절, `transcribe-control` 은 동기 유지, 변환 중 삭제 뒤에 남는 transcript 정리, Stop 과 health 가 `failed` 를 끝난 상태로 처리, OpenAPI enum 과 공개 문서 갱신, 빈 `Alternatives` panic 수정과 변환 panic 의 `failed` 처리, Flow 의 녹음별 계속 처리.

밖: 파일이 없는 녹음의 빈 done, transcript 일부 저장 실패의 건너뜀(기존 동작 유지), call 과 confbridge 변환, `on_end_flow_id` 의 recording 실행, 완료 확인 간격 단축과 파일 병렬 처리.

## 2. 디자인 (API 사용자 관점의 동작)

### 2.1 요청과 응답

| 요청 | 기존 기록 | 결과 |
|---|---|---|
| `POST /transcribes`, `POST /service_agents/transcribes`, Flow `transcribe_recording` | 없음, 또는 `failed` 뿐 | 새 기록을 만들고 바로 `progressing` 으로 200. 변환은 뒤에서 계속한다 |
| 같음 | 같은 고객, 녹음, 언어의 `progressing` 또는 `done` | 그 기록을 그대로 200 |
| 같음, caller 가 id 지정 | 같은 고객, 녹음, 언어의 `progressing` 또는 `done` | 409 `TRANSCRIBE_ALREADY_EXISTS_DIFFERENT_ID` (기존 계약) |
| 같음, caller 가 id 지정 | 지정한 id 가 이미 있음(`failed` 포함) | 409 `TRANSCRIBE_ID_ALREADY_EXISTS` (id 는 한 번만 쓴다) |
| call, confbridge 변환 | | 바뀌지 않는다 |

상태는 `progressing` 에서 `done` 또는 `failed` 로 한 번만 바뀐다. `done` 은 `transcribe_done`, `failed` 는 `transcribe_failed` 이벤트로 알린다. 본문 형식은 기존 transcribe 이벤트와 같고 실패 사유 필드는 없다. 삭제된 기록은 상태가 바뀌지 않고 이벤트도 없다. 이 버전 전부터 `progressing` 으로 남아 있던 recording 기록은 `failed` 로 닫되 이벤트를 보내지 않는다.

이 버전 전부터 남은 `progressing` recording 기록을 `failed` 로 닫을 때는 저장된 transcript 를 지우지 않는다(`done` 저장만 실패했던 기록은 transcript 가 온전할 수 있다).

`POST /transcribes/{id}/stop` 은 `failed` 기록이면 만든 프로세스가 없어도 그 기록을 그대로 돌려준다. `DELETE` 는 어느 상태든 된다.

transcript: `failed` 로 끝난 변환과 변환 중 삭제된 기록에는 transcript 가 남지 않는다(이미 저장한 줄은 지운다. 그 줄의 `transcript_created` 와 `transcript_deleted` 는 나갈 수 있다). 저장 도중 30분 한도를 넘으면 `done` 이 아니라 `failed` 다.

2.1 표의 "그대로 200" 은 비동기 요청의 동작이다. 동기 요청은 `progressing` 기록을 만나면 완료를 기다린다(2.2).

### 2.2 시간 한도

- 프로세스마다 동시에 10개까지 변환한다(지금의 RPC worker 수와 같다). 자리를 10분 안에 얻지 못하면 `failed`.
- 한 변환(음성 인식과 transcript 저장)의 한도는 30분. 넘으면 `failed`.
- 재시작이나 배포로 끊긴 변환은 요청 없이 정리된다: 생성 후 60분이 지난 `progressing` recording 기록을 `failed` 로 닫는다(1분 간격 확인). 공개 문서에는 "recording 변환은 약 1시간 안에 `done` 또는 `failed` 가 된다"고 적는다.
- 동기 호출자(AI 요약, CLI, 이 버전 전의 api 와 flow)는 완료를 기다린다. 이미 진행 중인 기록이면 지금처럼 바로 돌려주지 않고 최대 5분 기다리며 `done` 일 때만 성공이다(빈 요약을 막기 위한 조건). 기다리는 동안 RPC worker 하나를 쓴다.

### 2.3 AI 요약

대상은 recording 참조(Start, Regenerate)와, recording 변환을 가리키는 transcribe 참조다.

recording 참조는 위에서부터 처음 맞는 줄을 따른다(시스템 소유 기록은 재사용 후보가 아니다).

| 녹음의 고객 transcribe 기록 | 결과 |
|---|---|
| transcript 가 있는 `done` 이 있음 | 지금처럼 쓴다 |
| `progressing` 이 있음(언어 무관, `failed` 나 빈 `done` 이 함께 있어도) | 새 변환을 만들지 않고 최대 30초 기다린다. `done` 이 되고 transcript 가 있으면 쓰고, 비어 있으면 아래 줄로, 그 밖에는 409 |
| transcript 있는 `done` 도 `progressing` 도 없음(기록 없음, `failed`, 빈 `done`) | 지금처럼 시스템 소유 변환(`en-US`)을 만들고 완료를 기다린다. 실패하거나 `done` 이 아니면 409 |

transcribe 참조는 가리키는 recording 기록이 `progressing` 이면 최대 30초 기다리고, `done` 이 아니면 409 다.

- 위의 409 는 `FAILED_PRECONDITION`, reason `TRANSCRIPTION_NOT_COMPLETED`, domain ai-manager 이며 요약을 만들거나 덮어쓰지 않는다.
- call, conference 요약과 call, confbridge 변환의 transcribe 참조는 바뀌지 않는다.

30초는 요약 요청의 바깥 한도(API 50초)에서 요약 생성 시간 20초를 남긴 값이다. Flow `ai_summary` 가 409 를 받으면 지금의 다른 요약 오류처럼 activeflow 가 끝난다. call 이 아닌 activeflow 의 `ai_summary` 가 30초 안에 끝나지 않는 recording 변환을 만난 경우이며, 지금은 같은 경우에 빈 요약, 부분 요약, 또는 다른 언어(`en-US`)로 다시 인식한 요약이 만들어지고 Flow 가 계속된다.

### 2.4 Flow

`transcribe_recording` 은 녹음마다 시작만 하고 다음 action 으로 간다. 한 녹음의 시작 실패는 기록하고 나머지를 계속한다. 옵션과 `on_end_flow_id`(recording 에서 실행되지 않음)는 바뀌지 않는다.

### 2.5 감수하는 것

- 같은 녹음과 언어의 동시 요청은 기록과 변환이 둘 생길 수 있다(조회와 생성 사이에 잠금이 없다. 지금과 같은 창이며 이 변경으로 넓어지지 않는다). 둘 다 `done` 또는 `failed` 가 되고 이후 요청은 가장 새 비실패 기록을 받는다.
- 고객 변환 뒤의 요약은 고객 기록을 재사용하고, 요약이 먼저 만든 시스템 기록은 고객 요청에 돌려주지 않으므로 음성 인식이 한 번 더 돌 수 있다.
- transcript 삭제 자체가 실패하거나, 정리 루프가 `failed` 로 닫은 직후 또는 삭제된 기록의 저장 도중 프로세스가 죽으면 일부 줄이 남을 수 있다.
- 완료 확인 간격 단축과 in, out 파일 병렬 처리는 넣지 않는다. 30분 한도에 닿는 실패가 관측되면 검토한다.

### 2.6 버전이 섞일 때

| 새 것 / 옛 것 | 결과 |
|---|---|
| api, flow 새 것 / transcribe 옛 것 | `async` 필드를 무시하고 지금처럼 동기로 동작 |
| api, flow 옛 것 / transcribe 새 것 | 기본이 동기라 새 변환은 지금과 같고 실패는 `failed` 가 남는다. 진행 중인 기록을 다시 요청하면 바로 받지 않고 완료를 기다리며, 호출 한도를 넘으면 실패로 받는다(배포 중의 짧은 구간) |
| ai 새 것 / transcribe 옛 것 | 동기 반환이 `done` 이 아니면 409 로 거절 |
| ai 옛 것 / transcribe, api, flow 새 것 | 새 transcribe 는 동기 호출에 `done` 만 성공으로 돌려주지만, 옛 ai 는 transcribe 참조 요약에서 진행 중 기록을 읽어 빈 요약이나 부분 요약을 저장할 수 있고, recording 참조에서 다른 언어로 진행 중이면 `en-US` 로 변환해 저장할 수 있다. 저장된 요약은 남는다(recording 요약은 Regenerate 로 다시 만들 수 있다). 배포가 끝나기 전의 짧은 구간에 한한다 |
| transcribe replica 혼재 | 옛 replica 가 받은 요청은 지금처럼 동기. 옛 replica 는 `failed` 기록을 기존 기록으로 돌려줄 수 있다. 옛 replica 가 만든 기록은 이벤트 없이 정리된다(첫 배포 중에 끊긴 것까지 포함한다. 새 버전이 만든 기록과 구분할 수 있는 범위가 여기까지이며 수용한다) |

배포 순서를 강제하지 않는다. 남는 것은 위 표의 배포 중 구간이며, 배포 뒤 확인 대상이다.

## 3. 설계 (구현)

### 3.1 bin-transcribe-manager

모델: `StatusFailed = "failed"`, `EventTypeTranscribeFailed = "transcribe_failed"`, `IsUpdatableStatus` 는 `progressing` 에서 `done`, `failed` 로만 참.

dbhandler
- `TranscribeGetByCustomerIDAndReferenceIDAndLanguage(ctx, customerID, referenceID, language)` 를 추가한다: `customer_id` 조건, `status <> 'failed'`, 미삭제, 최신 1건. 행 반복 오류(`row.Err()`)는 NotFound 가 아니라 오류다. 기존 `TranscribeGetByReferenceIDAndLanguage` 는 `transcribe-control get-by-reference` 가 쓰므로 그대로 둔다.
- `TranscribeUpdateStatusIfProgressing(ctx, id, status) (bool, error)`: `UPDATE ... SET status, tm_update WHERE id = ? AND status = 'progressing' AND tm_delete IS NULL`. 바뀐 행이 1 이면 캐시를 갱신하고 true.
- `TranscribeGetWithoutCache(ctx, id)`: 대기 루프가 캐시의 옛 상태를 계속 읽지 않도록 DB 를 읽는다.
- `TranscribeCreate`: recording 기록은 `tm_update` 를 `tm_create` 와 같게 넣는다. 이것이 "이 버전이 만든 기록" 표시다. 이전 코드는 recording 기록을 `done` 으로 바꿀 때만 `tm_update` 를 쓰므로, 삭제되지 않은 옛 `progressing` recording 기록의 `tm_update` 는 NULL 이다. 스키마 변경 없음.

transcribehandler
- 한도(패키지 변수, 시험에서 줄인다): 동시 10, 자리 대기 10분, 작업 30분, 종료 기록 30초, 정리 기준 60분, 정리 간격 1분, 동기 대기 5분(1초 간격).
- `Start(..., provider, async bool)`. call, confbridge 는 `async` 를 무시한다.
- `startRecording`: 고객별 조회. 찾으면 caller id 충돌(기존), 비동기는 그대로 반환, 동기는 `waitRecording`. NotFound 가 아닌 조회 오류는 반환한다. 없으면 `Create` 후 비동기는 goroutine 으로 `runRecording(context.Background(), tr)` 을 돌리고 생성한 기록을 반환, 동기는 `runRecording` 을 직접 부른다.
- `runRecording`: (1) 자리를 얻는다(10분, 실패하면 failed). (2) DB 에서 다시 읽어 삭제되었거나 끝났으면 음성 인식을 하지 않는다. (3) 30분 context 로 `transcriptHandler.Recording`. 반환 뒤 context 가 만료됐으면 실패로 본다(저장 건너뜀이 `done` 이 되지 않게). (4) 성공은 `done` 전이, 오류와 panic 은 transcript 를 지운 뒤 `failed` 전이(이 기록에 transcript 를 쓰는 것은 이 작업뿐이므로, 지우기 전에 끊기면 기록이 `progressing` 으로 남아 정리 루프가 다시 처리한다). `done` 전이에 진 경우(삭제, 이미 failed) 저장한 transcript 를 지운다. 종료 전이는 작업 context 와 별개인 30초 context, transcript 삭제는 별개의 5분 context 를 쓴다. 동기 호출은 `done` 이 아니면 오류다.
- `updateStatus(ctx, id, status, notify) (res, changed, err)`: 조건부 UPDATE 를 이긴 쪽만 `transcribe_done` 또는 `transcribe_failed` 를 발행한다. `stopLive` 도 이를 쓴다(호출 결과와 `on_end_flow` 실행은 지금과 같다).
- 정리 루프의 닫기: `failed` 전이(알림은 전이 전 기록의 `tm_update` 가 있을 때)를 먼저 하고 이겼을 때만 transcript 를 지운다(지우기를 먼저 하면 그 사이에 `done` 이 된 기록의 transcript 를 없앨 수 있다).
- `waitRecording`: `done` 이면 성공, `failed`, 삭제, 5분 초과는 `FAILED_PRECONDITION` `TRANSCRIBE_NOT_COMPLETED`.
- `RunRecordingSweep(ctx)`: 시작 즉시와 1분마다, `reference_type=recording`, `status=progressing`, 미삭제, `tm_create < now-60분` 을 최대 100건 읽어 `failRecording`. 두 replica 가 함께 돌아도 조건부 UPDATE 로 한 번만 닫힌다. 기존 색인에 status 가 없어 분마다 테이블을 훑는다. 조회 시간이 문제가 되면 색인을 추가한다.
- `Stop`, `HealthCheck`: `failed` 도 끝난 상태. `Delete`: Stop 은 `progressing` 이고 recording 이 아닐 때만. `progressing` recording 이면 soft delete 뒤에 transcript 를 한 번 더 지운다(삭제 중 저장분). `deleteTranscripts` 는 1000건 단위로 반복하며, 남은 것이 없거나 한 묶음에서 한 건도 지우지 못하면 끝낸다(후자는 로그).

경합: 변환의 `done` 전이가 soft delete 보다 먼저면 transcript 는 그 전에 모두 저장되어 두 번째 삭제에 걸린다. 늦으면 전이가 져서 변환 쪽이 지운다.

transcripthandler: 결과에 `Alternatives` 가 없으면 건너뛴다.

listenhandler, `cmd`: 요청의 `async` 를 넘긴다. `transcribe-control` 은 false. daemon 은 `go RunRecordingSweep`.

### 3.2 bin-common-handler

`request.V1DataTranscribesPost.Async bool json:"async,omitempty"`. `TranscribeV1TranscribeStartAsync` 추가(인자는 `TranscribeV1TranscribeStart` 와 같다). 기존 서명은 그대로.

### 3.3 bin-api-manager, bin-flow-manager

- `TranscribeStart`, `ServiceAgentTranscribeStart`: `...StartAsync`, 60초 유지.
- `TranscribeStop`: 기록이 `failed` 면 RPC 없이 반환.
- `actionHandleTranscribeRecording`: `...StartAsync`, 30초 유지. 녹음마다 오류를 모아 계속하고 끝에 합쳐 반환(execute 는 로그만 남긴다).

### 3.4 bin-ai-manager (summaryhandler)

- `waitTranscribe`: `TranscribeV1TranscribeGet` 을 1초 간격으로 최대 30초, `progressing` 이 아니거나 삭제될 때까지.
- `getRecordingTranscripts`: 후보 조회에서 status 필터를 없애고(한 번의 조회로 전이 사이 누락 방지) 시스템 소유를 뺀 뒤 2.3 의 표 순서로 처리한다. `progressing` 이 여럿이면 가장 새 것 하나를 기다린다. 시스템 변환의 `TranscribeStart` 오류와 `done` 이 아닌 반환은 `TRANSCRIPTION_NOT_COMPLETED` 로 감싼다.
- `startReferenceTypeTranscribe`: 먼저 `TranscribeV1TranscribeGet`. recording 이면 진행 중일 때 기다리고 `done` 이 아니면 거절.
- Regenerate 는 `getRecordingTranscripts` 의 오류가 그대로 전달되어 기존 요약이 남는다.

### 3.5 API 스펙과 문서

OpenAPI `TranscribeManagerTranscribeStatus` 에 `failed`, 두 POST 와 AI 요약 설명, 생성물 갱신. RST 는 transcribe, webhook, websocket, flow action, AI 요약, 오류 문서를 2절에 맞춘다. 서비스 `docs/`(`bin-transcribe-manager/docs/domain.md`, `operations.md`, 라우팅 표가 있는 문서)와 transcribe `CLAUDE.md` 의 상태 설명을 갱신한다.

### 3.6 검증

단위 시험(수정 전 실패: 바로 응답, STT 실패의 `failed`, 끊긴 변환 정리, 진행 중 변환의 빈 요약 방지), sqlite 로 실제 SQL 시험(고객별 조회, 조건부 UPDATE, 정리 조회), 서비스별 전체 검증 절차와 `scripts/go-coverage.py`, CI 게이트 스크립트.
