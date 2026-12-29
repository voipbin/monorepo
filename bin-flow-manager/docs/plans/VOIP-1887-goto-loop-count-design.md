# VOIP-1887 goto 액션이 loop_count 를 넘겨 반복하는 결함

기준: origin/main 2a1ccd47bc. 1장 이슈 확인/분석, 2장 디자인(결정과 계약), 3장 설계(코드와 테스트).

## 1. 이슈 확인/분석

- `actionHandleGotoLoop` 는 횟수를 1 줄인 `OptionGoto` 를 Marshal 해 stack 안 액션의 `Option`(map)에 Unmarshal 한다. 비어 있지 않은 map 으로의 Unmarshal 은 병합이다.
- `loop_count` 는 `omitempty` 라 1 에서 0 이 되면 키가 빠지고 이전 값 1 이 남는다. goto 는 총 실행 상한(`ExecuteCount > 100`)에서 오류로 끝날 때까지 돌고 다음 액션은 실행되지 않는다.
- 재현: 실제 `Execute` 반복, 실제 stack 처리, JSON 왕복에서 `loop_count` 1, 2, 3, 5 가 모두 50회 이동한다. 없음과 0 은 이동하지 않는다.
- 같은 Unmarshal 은 변수 치환이 끝난 `target_id` 도 stack 액션에 되쓴다(기존 동작).

## 2. 디자인

계약: `loop_count` N 은 goto 가 이동하는 최대 횟수다(총 실행 상한 안에서). 뒤로 가는 goto 하나일 때 본문은 N+1 회 실행된다.

- N 회 이동한 뒤에는 `next_id` 가 있으면 그곳, 없으면 다음 액션으로 간다. 저장된 횟수는 0 이고, 다시 만나면 건너뛴다.
- 없음, 0, 음수는 이동하지 않는다.
- `loop_count` 외의 저장 동작(치환된 `target_id` 되쓰기 포함), 옵션의 형태, API 필드, 상한은 바꾸지 않는다.

결정: 기존 Unmarshal 뒤에 줄인 횟수를 map 에 직접 대입한다.

| 대안 | 버린 이유 |
|---|---|
| `omitempty` 제거 | 수정이 태그에 의존해, 태그가 다시 붙으면 재발한다 |
| Marshal/Unmarshal 을 없애고 횟수만 대입 | `target_id` 되쓰기 동작이 사라진다 |
| Unmarshal 전에 map 을 비움 | `OptionGoto` 에 없는 키가 지워진다 |

보이는 변화: `executed_actions` 와 webhook 에서 이동하는 goto 는 줄이기 전 값(N, N-1, ..., 1)으로 기록되고, 이후 건너뛰는 방문은 0 이다(이전에는 1 에서 멈춰 반복). 배포 중 옛 인스턴스가 저장값 1 인 goto 를 처리하면 값이 1 로 남으므로 교체가 끝날 때까지는 N 회를 넘겨 이동할 수 있고, 교체 전부터 반복 중이던 activeflow 는 새 인스턴스에서 한 번 더 이동한 뒤 멈춘다. 저장값이 0 이면 옛 인스턴스도 건너뛴다.

범위 밖: 불러온(fetch) 액션의 goto 가 바깥 Flow 로 돌아가 다시 불러오는 경우(횟수가 새로 시작), 실행 상한, 문서 정정.

## 3. 설계

코드: `pkg/activeflowhandler/actionhandle.go` `actionHandleGotoLoop` 의 Unmarshal 오류 검사 뒤에 다음 한 줄과 이유 주석을 더한다.

```go
orgAction.Option["loop_count"] = opt.LoopCount
```

`raw` 는 `target_id` 를 항상 포함하는 객체라 `Option` 이 nil 이어도 Unmarshal 이 map 을 만든다.

시험:
- 새 파일 `actionhandle_goto_test.go`, `Test_actionHandleGotoLoopCount`(표). 실제 `Execute` 반복과 실제 stackmaphandler 를 쓰고, DB mock 은 저장과 조회마다 JSON 왕복을 한다. 액션별 실행 순서를 `executed_actions` 전체로 비교하고, 마지막에 저장된 goto 의 `loop_count` 를 확인한다. `fetch`, `fetch_flow` 경우는 불러온 stack 의 저장값을 확인한다.
- 경우: N=1, 2, 3 / 없음, 0, -1 / `next_id` 있는 goto / `fetch` 로 불러온 stack 안의 goto / `fetch_flow` 로 불러온 stack 안의 goto / 소진된 goto 재방문(goto 두 개) / 변수 `target_id` 가 치환값으로 저장되는지 / `OptionGoto` 에 없는 키가 보존되는지. `next_id` 는 goto 바로 다음이 아닌 액션을 가리킨다.
- 기존 `Test_actionHandleGotoLoopContinue`: 1 에서 0 으로 가는 경우를 더하고, 모든 경우에 stack 처리에서 받은 원래 액션의 줄어든 횟수를 값으로 확인한다(타입 차이가 아니라 값의 차이로 실패하도록 문자열 표현을 비교).
- 수정 전 코드에서 N>=1 경우들과 1 에서 0 경우가 실패해야 한다.

검증: `bin-flow-manager` 표준 절차(mod tidy, vendor, generate, test, golangci-lint), `scripts/go-coverage.py`, `scripts/check-*.sh`(커밋 뒤 실행). 의존성, API, DB 변경 없음. `docs/` 동기화 대상 파일 변경 없음.
