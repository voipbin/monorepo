# VOIP-1762: local STT stall false positive on non-speech audio

## 1. 티켓 검토 (이슈 확인/분석)

판정: 유효.

- 증상: 발화 전 비음성 유음 구간(톤, 음악, 소음)이 이어지면 Moonshine 스트림이 stalled 로 판정되어 클라우드로 교체된다.
- 원인(코드로 확인):
  - `stall.go` `observeAudio` 는 RMS 가 `rmsThreshold`(400) 이상인 프레임이 `voicedMin`(2 s) 이어지면 `evidenceVoicedAudio` 증거를 만든다. 비음성이어도 소리 크기만 보므로 톤, 음악, 소음이 증거가 된다(`session.go` `readMedia` 가 모든 프레임을 넣는다).
  - 이 증거 뒤 `timeout`(8 s) 동안 텍스트 final 이 없으면 `stalled` 가 true 가 된다(`stall.go` `stalled`). `observeInterim` 이 없으면 `interimQuiet` 조건도 통과한다.
  - 사이드카는 텍스트가 없는 줄에는 메시지를 보내지 않는다(`scripts/localstt/server.py` 결과 계약 (c)). 사이드카는 모델에 `vad_window_duration` 옵션을 주며, Moonshine 이 비음성 입력에 텍스트를 내지 않는다는 점은 모델 동작에 대한 추정이다(직접 확인하지 못함). 비음성 구간에서 사이드카가 텍스트를 내지 않으면 사이드카가 정상이어도 관리자가 받는 신호가 하나도 없다.
  - `moonshine.go` `moonshineProcessResult` 는 interim 과 final 만 감지기에 전달하고 그 밖의 메시지는 버린다.
- 증거 대조(측정 실행 로그): Moonshine 스트림 stall 2건의 증거 종류는 모두 `voiced_audio`(경과 8.586 s, 8.645 s)이고 사이드카 세션은 `error=none` 으로 정상 종료했다. 해당 구간의 오디오가 톤이었다는 직접 증거(녹음 RMS)와 사이드카가 그 구간에 텍스트를 내지 않았다는 직접 증거는 없다(사이드카는 텍스트를 로그에 남기지 않는다). 톤 가설은 추정이다. stall 은 첫 턴(t=56.5) 이전에 났고, 측정 로그의 톤 구간 표기가 증거 시작 시점에 톤이 실제로 흐르고 있었음을 확인해 주지 않는다. 해당 구간의 음원은 미확인이다. 어떤 유음이든(톤, 음악, 소음) 텍스트가 나오지 않는 입력이면 같은 경로로 오탐이 된다는 점만 코드로 확정한다. 원인 경로(RMS 만으로 증거 생성)는 코드로 확정했다.
- 초기 가정 "GCP 는 같은 구간에서 stall 되지 않는다" 대조: 같은 로그에 GCP 스트림도 `voiced_audio` 로 stalled 된 기록이 있으나(교체 후 1m59s, 경과 8.227 s) 그 구간이 비음성이었는지, 실제 발화 중 텍스트 지연이었는지는 확인하지 못했다. 이 PR 은 요구 2 에 따라 GCP 와 AWS 를 바꾸지 않으며 이 관찰을 설계의 근거로 쓰지 않는다. 같은 증거 종류가 클라우드 경로에도 있다는 사실만 보고한다.
- 같은 오탐 경로에 드는 다른 입력(범위 안): 낮은 음량 발화나 짧은 유음 뒤 텍스트 없는 구간도 `voiced_audio` 로 증거가 된다. 이번 수정은 사이드카 진행 신호로 이 증거를 해소하므로 같은 경로에서 함께 해소된다. `readMedia` 는 `observeAudio` 를 프레임 버퍼 가득참 판정 앞에서 부르므로 사이드카가 받지 못한 프레임도 증거가 되나, 그때 진행 신호가 끊겨 stalled 가 유지되는 것이 의도이다.
- 반증 시도: 로컬 `git log -- bin-transcribe-manager` 기준 stall 관련 변경은 VOIP-1754(0a03f82f5)와 VOIP-1762 의 두 커밋뿐이다. 열린 PR 은 이 문서 작성 시점에 조회하지 않았다.

## 2. 디자인 (제품 관점)

해당 없음. 화면, API, 고객 노출 필드를 바꾸지 않고 내부 stall 판단만 바꾼다.

## 3. 설계

### 선택지

- A. Moonshine 은 `voiced_audio` 증거를 쓰지 않는다. 사이드카가 멈춘 경우(입력은 받으나 응답이 없는 상태)를 감지하지 못하므로 요구 1 에 어긋난다. 탈락.
- B. 사이드카가 VAD 결과를 보낸다. 모델이 쓰는 VAD 이벤트를 파이썬 바인딩이 내는지 확인되지 않았고, 결과가 없으면 같은 문제가 남는다. 탈락.
- C(채택). 사이드카가 모델에 오디오를 실제로 먹여 처리한 진행을 `{"type":"progress"}` 로 알린다. 관리자는 최근 진행이 있으면 소리만으로 생긴 `voiced_audio` 증거로는 stalled 로 판정하지 않는다. 진행이 끊기면 기존대로 8 s 뒤 stalled 가 되어 클라우드로 교체된다.
  - 진행이 모델 상태를 반영하는 근거: moonshine-voice 0.1.6 `Stream.add_audio` 는 ctypes 호출로 오디오를 넣은 뒤 같은 스레드에서 동기로 `update_transcription`(모델 추론)을 실행하고(추론 간격은 `max(update_interval, 직전 추론 소요시간)` 이상의 오디오가 쌓일 때이며 추론이 느려지면 간격이 늘어난다) 반환한다. 모델이 멈추면 `add_audio` 가 반환하지 않아 워커가 진행을 낼 수 없다. 테스트는 `add_audio` 가 블록되는 가짜 스트림으로 이를 고정한다.
  - 한계: 추론이 느려져 간격이 늘어도 진행은 `add_audio` 의 반환(그 청크의 처리 완료)까지만 보장하며, 1 s 단위 진행이 8 s 이상 끊길 정도의 지연은 stalled 로 본다. 오디오는 사이드카의 입력 큐를 거쳐 워커 스레드가 동기로 먹이므로 큐에 쌓이기만 한 오디오는 진행으로 세지 않는다.

### 변경

1. `scripts/localstt/server.py`
   - `Session.feed` 가 모델에 넣은 샘플 수를 센다. `_worker` 가 `feed` 뒤 입력 1 s(8000 샘플) 처리마다 `progress` 콜백을 부르고, 콜백은 `emit("progress", "")` 로 `{"type":"progress","text":""}` 를 보낸다. 모델이 막히면(`add_audio` 가 돌아오지 않거나 큐가 쌓임) 콜백이 불리지 않는다.
   - `emit` 은 `loop.call_soon_threadsafe` 로 이벤트 루프의 큐에 넣으므로 워커 스레드에서 불러도 안전하고 `LineTracker` 락과 무관하다. 샘플 수는 `feed` 가 모델에 넘긴 짝수 바이트 샘플만 센다. 송신이 막힌 세션은 `out` 큐가 쌓이지만 progress 는 1 s 에 한 줄이고 세션이 끝나면 정리되므로 별도 상한을 두지 않는다.
   - `progress` 는 `flushed`(final 기록)에 넣지 않고 로그에 텍스트를 남기지 않는다. 결과 계약 (a)-(d) 는 그대로다. 문서 머리말에 progress 를 추가한다.
2. `stall.go`
   - `lastProgress` 시각을 둔다. `observeProgress(now)` 가 이를 갱신한다. `stalled` 는 대기 중인 증거 종류가 `voiced_audio` 이고 `lastProgress` 가 있으며 `now - lastProgress < timeout` 이면 stalled 가 아니라고 답한다. 서비스가 보낸 증거(`interim`, `empty_final`)는 진행과 무관하게 기존 규칙대로다. `reset` 은 `lastProgress` 를 비운다(새 스트림은 자기 진행을 기다린다). 상태를 해소(`pending=false`)하지 않으므로 호출 순서에 의존하지 않는다.
3. `moonshine.go`
   - `moonshineProcessResult` 가 `progress` 메시지에 `sess.det.observeProgress(time.Now())` 를 부른다. 다른 provider 코드는 바꾸지 않는다.
4. 서비스 문서 동기화(루트 CLAUDE.md): `scripts/localstt/README.md` 의 서버 메시지에 `progress` 를 추가하고, `docs/operations.md` 의 stall 설명과 `docs/domain.md` 의 사이드카 계약에 진행 신호를 적는다.
5. 사이드카 `VERSION` 을 `1.1.0` 으로 올리고 `komodo/localstt/docker-compose.yml` 의 이미지 태그를 같이 바꾼다(`local_sidecar_compose_test.go` 가 둘의 일치를 검사한다). `.circleci` 변경은 없다(경로 필터 `scripts/localstt/.*` 와 build job 이 이미 있다).

### 동작

- 정상 사이드카 + 비음성 유음: 1 s 마다 progress 가 와서 `voiced_audio` 증거로는 stalled 가 되지 않는다.
- 정상 사이드카 + 음성: interim 과 final 이 오고 기존 규칙대로 해소된다.
- 멈춘 사이드카(입력만 받고 응답 없음, `add_audio` 블록): progress 가 끊긴다. 유음이면 마지막 진행 뒤 8 s 가 지나 stalled 로 교체된다. 무음이면 증거가 없어 stalled 가 아니다(기존과 같음).
- 처음부터 진행을 내지 않는 사이드카(구버전 1.0.0 또는 시작 직후 멈춤): `lastProgress` 가 없어 현재와 같이 동작한다. 1.0.0 은 오탐이 유지되고 수정 효과는 1.1.0 재배포 뒤에 나타난다.
- 롤아웃: 신 사이드카를 구 매니저에 붙이면 매니저가 알 수 없는 type 을 무시하므로 안전하다(테스트로 고정). 신 매니저를 구 사이드카에 붙이면 현재 동작이다. 순서는 자유이며 효과는 둘 다 반영된 뒤 나타난다. compose 의 이미지 태그는 이 PR 에서 같이 바꾼다.
- 사이드카가 연결을 끊는 경우는 기존대로 스트림이 끝나며 이 변경과 무관하다.
- GCP, AWS: 코드와 동작이 같다. 테스트로 고정한다.

### 한계와 비채택

- 억제 상한을 두지 않는다. 진행이 계속되는 동안 `voiced_audio` 증거는 스트림이 끝날 때까지 억제된다. 상한(예: 60 s)을 두면 대기 음악처럼 긴 비음성 구간이 상한 뒤 다시 교체를 일으켜 요구 1 을 어긴다. 위험은 모델이 입력은 소화하나 실제 음성에서 텍스트를 못 내는 경우(언어 불일치 등)에 클라우드 폴백이 일어나지 않는 것이며, 이는 서비스가 보낸 증거(interim 만 오고 final 없음, 텍스트 없는 final)가 없는 한 감지하지 않는다. 억제 중인 증거의 나이를 로그로 남기는 관측은 실측 신호가 생기면 추가한다.
- 증거 종류가 `interim` 으로 올라간 뒤(톤 뒤 실제 발화에 interim 만 오고 final 없음)에는 억제가 풀리고 기존대로 stalled 가 된다.
- 마지막 진행이 오래된 뒤 사이드카가 멈추면 `pending` 이 남은 채라 새 유음이 없어도 `timeout` 이 지나면 즉시 stalled 로 판정한다(의도, 테스트로 고정). 입력을 못 받아 큐(`MAX_QUEUED_FRAMES`, 약 30 s 분량)가 차면 사이드카가 연결을 닫는데, 진행이 없으면 8 s 뒤 stalled 가 먼저 발동한다(테스트로 순서 확인은 하지 않고 시간 스케일만 기록).

- 모델이 입력은 소화하나 실제 음성에서 텍스트를 못 내는 경우는 진행이 계속되어 stalled 로 보지 않는다. 지금까지는 소리 크기로만 잡았고, 소리 크기로는 이 경우를 요구 1 의 비음성 유음과 구별할 수 없다. 모델 VAD 의 LineStarted 를 증거로 쓰는 안은 모델이 음악이나 소음에 줄을 시작하는지 확인되지 않아 채택하지 않는다. 필요가 실측되면 별도로 설계한다.

### 검증 기준

- RED: 현재 코드에서, 유음 프레임을 계속 주고 사이드카가 progress 만 1 s 마다 보낼 때 교체가 일어난다는 Go 테스트(`Test_superviseSTT_moonshineProgressKeepsNonSpeechStream`). 수정 뒤 GREEN.
- 사이드카가 progress 를 보내다 멈추면(가짜 사이드카) 마지막 진행 8 s 뒤 교체된다. 처음부터 progress 가 없으면 교체된다(기존 `Test_superviseSTT_moonshineSilentSidecarIsReplaced` 유지). 알 수 없는 type 메시지는 무시된다.
- `stallDetector` 단위 테스트(`lastProgress` 가 zero 이면 현재 동작과 같음, interim 으로 증거가 올라가면 억제가 풀림 포함): 최근 진행이 있으면 `voiced_audio` 증거는 stalled 가 아니고 interim, empty_final 증거는 진행과 무관하게 기존대로다. 진행이 timeout 이상 끊기면 stalled. `reset` 이 진행을 비운다.
- 파이썬: 오디오 1 s 마다 progress 가 가고, final 기록에 들어가지 않으며, `add_audio` 가 블록되면 progress 가 멈추고, 홀수 바이트 입력에서 샘플 수가 맞다.
- GCP 경로: 동일 유음 입력에서 `voiced_audio` 로 stalled 되는 기존 동작을 고정하는 테스트(progress 와 무관).
