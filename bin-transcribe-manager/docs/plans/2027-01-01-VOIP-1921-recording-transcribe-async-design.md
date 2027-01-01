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
- AI 요약의 recording 경로는 `TranscribeStart` 가 끝난 결과를 돌려준다는 데 의존한다. 따라서 ai-manager 는 동기 호출을 유지해야 한다. Flow `ai_summary` action 의 오류는 activeflow 를 종료시키므로(`execute.go`), Flow 에서 `transcribe_recording` 바로 뒤의 recording 요약은 진행 중인 변환을 기다려 줘야, 지금 30초 안에 끝나는 변환에서 되던 동작이 유지된다(30초를 넘는 변환은 지금도 Flow 의 호출이 실패해 요약이 진행 중 기록이나 새 변환을 읽는다. 기존 결함이다).
- reference_type transcribe 요약도 같은 회귀가 있다. `transcribe_recording` 은 `voipbin.transcribe.id` 를 설정하므로(`transcribehandler/variable.go`) Flow 에서 `ai_summary(reference_type=transcribe)` 로 바로 이어 쓸 수 있다. 지금은 30초 안에 끝난 변환이 done 이지만, 바로 응답하면 진행 중인 기록을 읽는다. 따라서 recording 변환을 가리키는 transcribe 참조도 진행 중이면 한도 안에서 기다려야 한다. call, confbridge 변환의 transcribe 참조는 바꾸지 않는다.
- `transcribe-control` 의 start 는 같은 프로세스에서 `handler.Start` 를 부르고 끝난다. 비동기면 변환이 끊기므로 동기를 유지한다.
- 요약의 재사용 후보 조회는 언어와 무관하지만 done 만 본다. 후보가 없으면 `en-US` 로 새로 변환한다(`defaultSTTFallbackLanguage`). 바로 응답하면 `ko-KR` 로 `transcribe_recording` 한 직후의 요약이 진행 중인 `ko-KR` 기록을 못 보고 한국어 녹음을 `en-US` 로 변환해 요약한다. 고객별 조회를 적용하면 시스템 소유 요청은 같은 언어라도 고객의 진행 중 기록을 받지 못하므로, 기다릴 대상은 재사용 후보 조회에서 찾아야 한다.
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
