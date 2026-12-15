# VOIP-1793 ActiveflowGetWithLock 캐시 조건 반전 수정

기준: origin/main `1aa3ca714` 에서 작성하고 `e71959f84` 위로 rebase. 공개 저장소 문서이므로 측정 절대값, 내부 주소, 한계 수치는 쓰지 않는다. 효과는 단정하지 않는다.

## 1. 전제 검토 (이슈 분석)

판정: **유효**. 캐시 조건은 주석과 반대이며 의도된 동작이라는 근거를 찾지 못했다.

### 1.1 확인한 사실

| # | 주장 | 확인한 코드와 이력 |
|---|---|---|
| 1 | 적중 시 DB 를 읽어 캐시를 덮어쓴다 | `pkg/dbhandler/activeflow.go` `ActiveflowGetWithLock`: `_, err := h.activeflowGetFromCache(...)` 뒤 `if err == nil { activeflowUpdateToCache(...) }`. 주석은 "if not exist in the cache, update it to the cahce" |
| 2 | 미스 시 캐시를 채우지 않는다 | 미스(`err != nil`)이면 아무것도 하지 않고 `h.cache.ActiveflowGetWithLock` 으로 간다. `pkg/cachehandler/handler.go` 의 `ActiveflowGetWithLock` 은 redsync 락을 잡은 뒤 `getSerialize` 가 실패하면 락을 풀고 오류를 반환한다. 따라서 미스이면 호출이 오류로 끝난다 |
| 3 | 처음부터 반전이었고 의도를 바꾼 커밋이 없다 | 함수는 `34d3401c8 VOIP-692-Add_next_action_lock`(2023-02-17)에서 현재 형태 그대로 생겼고, 이 커밋은 monorepo 에 편입된 원 저장소 이력의 `ce82222fe` 의 조상이다. `git log -S"update it to the cahce"` 는 이 커밋 하나만 가리킨다. 그 뒤 이 함수 본문은 바뀐 적이 없다 |
| 4 | 주석이 의도를 말한다 | 같은 커밋에서 주석이 "없으면 캐시에 채운다" 로 쓰였다. 코드가 그 반대이므로 코드가 틀렸다 |
| 5 | 호출부는 하나다 | `activeflowhandler/db.go:417` 의 `GetWithLock` 한 곳만 `dbhandler.ActiveflowGetWithLock` 을 부르고, 그 호출부는 `updateNextAction`(`/next`)과 `SetForwardActionID` 두 곳이다. 둘 다 반환 직후 `defer ReleaseLock` 을 건다 |
| 6 | 모든 activeflow 쓰기 경로는 캐시를 갱신한다 | `flow_activeflows` 는 `dbhandler/activeflow.go` 에서만 접근한다(`activeflowsTable` 참조 grep). `ActiveflowCreate`, `ActiveflowUpdate`, `ActiveflowDelete` 는 DB 쓰기 뒤 `_ = activeflowUpdateToCache` 로 캐시를 갱신한다. 캐시를 우회해 DB 만 쓰는 경로는 없다. 다만 캐시 갱신 실패는 무시되어(`_ =`) 캐시가 낡은 채 남을 수 있다(2.3) |
| 7 | 기존 시험이 반전을 굳히고 있다 | `pkg/dbhandler/error_coverage90_test.go` 의 "get with lock updates the cache then fails on a db error", "...returns the lock error after a cache refresh", "...returns the lock error on a cache miss", `Test_activeflow_getWithLock_success_coverage90` 는 적중 시 DB 조회와 미스 시 DB 미조회를 기대한다. 수정과 함께 바꾼다 |
| 8 | 열린 PR 과 중복 없음 | 작성 시점의 `gh pr list --state all --search ActiveflowGetWithLock` 조회 기준으로 이 함수의 조건을 다루는 PR 은 없음(VOIP-1777 은 cachehandler mapMutex). PR 생성 직전에 다시 확인한다 |

### 1.2 반증하지 못한 주장과 틀린 주장

- 반증하지 못함: 1, 2, 3, 4, 5, 6, 7, 8(8 은 작성 시점 조회).
- 확인하지 못함: 운영에서 미스로 `/next` 가 실패한 사례(운영 로그 조회는 이 카드 범위 밖), 효과 크기.
- "락 전 최신화가 의도" 라는 대안 해석: 반증됨. (가) 주석이 반대로 쓰였고, (나) 락 밖 읽기는 최신성을 보장하지 못하며, (다) 쓰기 경로는 대부분 캐시를 갱신한다. 다만 갱신 실패는 무시되어 보장은 아니며, 현재의 락 앞 갱신이 낡은 캐시를 우연히 보정하는 부작용은 있으나 락 밖이라 신뢰할 수 없다(2.3).

### 1.3 현재 동작의 문제

1. 적중(정상 경로) 호출마다 락 앞에서 DB `SELECT` 1회와 Redis `SET` 1회가 불필요하게 일어난다.
2. 이 DB 읽기와 캐시 덮어쓰기는 락 밖이다. 다른 요청이 락 안에서 DB 와 캐시를 새 값으로 쓰는 사이에 이 호출의 오래된 DB 읽기가 늦게 캐시에 쓰이면 새 값이 오래된 값으로 덮인다.
3. 미스(TTL 24시간 만료나 Redis 유실)이면 캐시를 채우지 않아 호출이 오류로 끝난다. 쓰기가 일어나지 않는 한 같은 activeflow 의 `/next` 는 계속 실패한다.

## 2. 디자인

### 2.1 변경

`dbhandler.ActiveflowGetWithLock` 만 바꾼다. 캐시 조회가 성공하면(적중) DB 를 읽지 않고 바로 `cache.ActiveflowGetWithLock` 으로 간다. 실패하면(미스) DB 에서 읽어 캐시에 채운 뒤 `cache.ActiveflowGetWithLock` 으로 간다.

반환 정책(함수 전체):

| 경로 | 반환 |
|---|---|
| 적중, 락 획득 성공 | 락 안에서 읽은 값 |
| 적중 또는 채운 뒤, 락 획득 실패 또는 락 안 읽기 실패(채운 직후 만료 포함) | 그 오류 그대로(변경 없음). 락 안 읽기 실패는 `cachehandler` 가 락을 풀고 `mapMutex` 에 등록하지 않으며, 호출부(`updateNextAction`, `SetForwardActionID`)는 오류 반환 뒤에는 `defer ReleaseLock` 을 걸지 않으므로(오류 확인 뒤에 defer 등록) `no mutex` 오류는 생기지 않는다 |
| 미스, DB 없음 | `dbhandler.ErrNotFound` 그대로(`activeflowGetFromDB` 의 sentinel. 호출부 `activeflowhandler.Get` 은 이를 `errors.Is` 로 분기하나 `GetWithLock` 호출부는 분기하지 않고 감싸서 반환한다). 락을 잡지 않는다 |
| 미스, DB 오류 | 그 오류. 락을 잡지 않는다 |
| 미스, 캐시 쓰기 실패 | 그 오류. 락을 잡지 않는다(캐시 없이는 `cache.ActiveflowGetWithLock` 이 실패하므로 `ActiveflowGet` 과 달리 무시할 수 없다) |
| 미스, 채운 뒤 락 획득 성공 | 락 안에서 읽은 값 |

`ActiveflowGet`(락 없는 읽기)과 쓰기 경로, `cachehandler` 는 바꾸지 않는다. 적중 판단에 쓰는 `activeflowGetFromCache` 의 반환값은 쓰지 않는다(락 안에서 다시 읽으므로).

### 2.2 변경하지 않는 것

- 전역 플래그, 설정, 공용 코드(`bin-common-handler`) 변경 없음. 변경은 `bin-flow-manager` 안.
- 캐시 쓰기 실패 무시(`_ =`) 정책, 락 만료, `cachehandler` 구조는 범위 밖(제안만, 6).

### 2.3 락 구간 의미 영향

| 항목 | 현재 | 수정 후 |
|---|---|---|
| 락 안에서 읽는 값의 출처 | 캐시(`cachehandler.ActiveflowGetWithLock`) | 같음 |
| 캐시를 쓰는 쪽 | 쓰기 경로(`Create`, `Update`, `Delete`)가 DB 쓰기 뒤 캐시 갱신, `/next` 의 락 앞 갱신(제거 대상) | 쓰기 경로만. 미스 시 채움 추가 |
| 락 보유자 사이의 일관성 | 락 밖의 오래된 DB 읽기가 캐시를 덮어쓸 수 있음 | 적중 경로에서는 락 밖 캐시 쓰기가 없어 그 덮어쓰기가 사라지고, 미스 경로에만 남는다 |
| 미스 채움 대상 | 해당 없음 | `activeflowGetFromDB` 는 `tm_delete` 를 거르지 않아 soft-delete 된 행도 채운다. 기존 `ActiveflowGet` 미스 경로와 같은 동작이며 이 카드에서 바꾸지 않는다 |
| 미스 시 채움의 락 밖 쓰기 | 해당 없음(실패) | 미스 경로의 DB 읽기와 캐시 쓰기는 락 밖이다. (가) 미스 호출 둘이 동시에 각자 채우면 뒤 쓰기가 앞 쓰기를 덮는다(같은 행이면 무해). (나) 미스 호출의 DB 읽기 뒤 `ActiveflowUpdate` 가 DB 와 캐시를 새 값으로 쓰고 그 뒤 미스 호출의 낡은 값이 캐시에 쓰이면 캐시가 낡은 값이 된다. 락 없이 호출되는 쓰기 경로가 있으므로(`activeflowhandler/db.go:254` 의 상태 갱신 `updateStatus`, `:378` 의 `delete`) 락 보유자의 쓰기로 한정되지 않는다. `:152` 의 `updateStackProgress` 는 `/next` 처리 중에는 락을 쥔 채 호출되는 경로가 많고, `:105` 의 Create 는 새 id 라 미스 채움과 같은 id 로 겹치지 않는다. 미스는 24시간 유휴나 Redis 유실에서만 생기므로 확률은 낮다. 단위 시험으로 덮지 않고 설계에서 수용한다(2.5) |
| 캐시 갱신 실패로 낡은 캐시 | 다음 `/next` 의 락 앞 갱신이 우연히 보정할 수 있음(락 밖이라 보장 없음) | 보정 없음. 쓰기 경로의 갱신 실패 무시 정책이 그대로이며 TTL 이나 다음 쓰기 때까지 남는다. 기존 정책의 문제이며 이 카드 밖(제안) |
| 적중 또는 채움 직후 락 전에 캐시 만료 | 락 안 읽기 실패로 오류 | 같음(극히 좁은 구간, 쓰기마다 TTL 이 갱신됨) |

동작 변화: 미스 + DB 없음은 현재 캐시 미존재 오류로 끝나지만 수정 후에는 `dbhandler.ErrNotFound` 가 `GetWithLock` 의 감싸기를 거쳐 `updateNextAction` 호출부로 전달된다. `listenhandler`(`pkg/listenhandler/main.go:149,356`)는 `stderrors.Is(err, dbhandler.ErrNotFound)` 를 404 로 매핑하고, `github.com/pkg/errors` v0.9.1 의 `Wrapf` 는 `Unwrap` 을 지원하므로 미스 + DB 없음은 404 로 응답한다(현재의 일반 오류보다 정확한 방향의 변화이며 의도한 것은 아니지만 수용한다). `updateNextAction` 은 `StatusEnded` 이면 오류로 막으므로(`db.go:293`) 종료된 activeflow 를 채워도 실행되지 않는다. 시험으로 `errors.Is(err, ErrNotFound)` 보존을 확인한다.

### 2.4 기각한 대안

| 대안 | 기각 근거 |
|---|---|
| `cachehandler.ActiveflowGetWithLock` 이 락 안에서 미스를 DB 로 채움(경합 (나) 제거) | `cachehandler` 는 DB 를 모르는 계층이다. 락 안 채움은 DB 핸들러 주입이나 콜백이 필요해 의존 방향을 바꾸고 `cachehandler` 인터페이스와 mock 이 커진다. 미스는 TTL 만료나 Redis 유실에서만 생겨 실측 신호 없이 구조를 바꾸는 것은 과하다(C-31). 미스 경합이 문제로 확인되면 그때 설계하는 트리거로 둔다 |
| `dbhandler` 가 락을 먼저 잡고 미스면 채운 뒤 다시 읽음 | `cache` 인터페이스에 락만 잡는 메서드가 없고, 락 해제 책임이 둘로 나뉘어 `mapMutex` 규약(`ActiveflowReleaseLock`)이 복잡해진다 |
| 락 안 읽기 실패 시 `dbhandler` 가 재시도 | 오류 경로를 늘리고 요청 범위 밖이다 |

### 2.5 검증 기준(verify)

- 적중 시 DB 를 조회하지 않고 락 안 값을 반환한다.
- 미스 시 DB 를 한 번 읽고 캐시에 채운 뒤 락을 얻어 값을 반환한다.
- 미스 + DB 오류, 미스 + DB 없음, 미스 + 캐시 쓰기 실패는 각각 오류를 반환하고 `cache.ActiveflowGetWithLock` 을 부르지 않는다.
- 적중 + 락 오류는 그 오류를 반환한다.
- 수정 전 코드에서 "적중 시 DB 미조회" 와 "미스 시 락 획득 성공" 시험이 실패(RED)한다.
- 적중 시 `cache.ActiveflowSet` 이 호출되지 않는다(gomock 의 미등록 호출 실패로 확인. sqlmock 은 DB 만 잡는다).
- 미스 시 gomock 호출 순서가 `ActiveflowGet` → `ActiveflowSet` → `ActiveflowGetWithLock` 이고 DB `SELECT` 가 한 번 일어난다(`gomock.InOrder` 와 sqlmock).
- 미스 + 채운 뒤 락 안 읽기 실패는 그 오류를 반환한다.
- RED: 수정 전 코드에서 어느 시험이 어떤 메시지로 실패하는지 실제 실행 결과를 카드 코멘트에 남긴다. 변이 확인: 조건을 다시 뒤집으면 새 시험이 실패한다.
- 2.3 의 동시 호출 경합 (가), (나) 는 단위 시험으로 재현되지 않으므로 시험으로 덮지 않고 설계에서 수용한다.
- `go test -race ./...`, `golangci-lint`, `go vet`.

## 3. 설계

### 3.1 코드

```go
// ActiveflowGetWithLock returns activeflow.
func (h *handler) ActiveflowGetWithLock(ctx context.Context, id uuid.UUID) (*activeflow.Activeflow, error) {

	// the locked read is done from the cache, so the entry must exist before taking the lock.
	if _, err := h.activeflowGetFromCache(ctx, id); err != nil {
		// not exist in the cache. fill it from the db.
		if errUpdate := h.activeflowUpdateToCache(ctx, id); errUpdate != nil {
			return nil, errUpdate
		}
	}

	// get with lock
	res, err := h.cache.ActiveflowGetWithLock(ctx, id)
	if err != nil {
		return nil, err
	}

	return res, nil
}
```

`activeflowUpdateToCache` 는 DB 오류와 `ErrNotFound`, 캐시 쓰기 오류를 그대로 반환하므로 2.1 의 표와 일치한다.

### 3.2 시험 변경

변경 파일은 `pkg/dbhandler/error_coverage90_test.go` 하나다. 다른 시험 파일은 영향이 없다(`activeflow_test.go` 에 `ActiveflowGetWithLock` 호출 없음, `activeflowhandler` 시험은 `MockDBHandler` 로 모킹, `cachehandler` 시험은 캐시 계층만 봄). 구조는 기존 table 기반 `setup`/`call`/`expectIs` 와 `newCoverage90Env`(sqlmock, `MockCacheHandler`, `MockUtilHandler`)를 재사용한다. `assertExpectations` 와 gomock 컨트롤러가 미등록 호출(적중 시 SQL, `ActiveflowSet`)을 실패시킨다.

구현: 기존 4개 케이스는 문자열 fallback 이 있는 기존 table 에서 빼고, 단계별 sentinel 과 `errors.Is` 로 단정하는 전용 table 시험 `Test_activeflow_getWithLock_coverage90` 하나로 옮겼다(아래 의미 그대로 7개 하위 케이스). 기존 4개 케이스의 새 의미:

| 기존 | 변경 |
|---|---|
| get with lock updates the cache then fails on a db error | 미스(`ActiveflowGet` 이 오류) + DB 오류. `cache.ActiveflowGetWithLock` 미등록 |
| get with lock returns the lock error after a cache refresh | 미스 + 채움 + 락 오류 |
| get with lock returns the lock error on a cache miss | 적중 + 락 오류(SQL 기대 없음). 이름 변경 |
| `Test_activeflow_getWithLock_success_coverage90` | 적중 성공(SQL 기대 없음, `ActiveflowSet` 미호출)과 미스 성공(`gomock.InOrder`: `ActiveflowGet` → `ActiveflowSet`(SQL 은 sqlmock 으로 별도 기대) → `ActiveflowGetWithLock`)으로 나눔 |

새로 만드는 케이스는 둘이다: 미스 + DB 없음(빈 행, `ErrNotFound`), 미스 + 캐시 쓰기 실패. 시험 작성 규칙:
- 새 케이스와 바꾼 케이스의 `call` 은 모두 반환 `res` 를 검사해 오류 시 nil 임을 확인한다(락 오류 케이스 포함).
- 오류를 단계별로 구분하기 위해 DB 오류, 캐시 쓰기 오류, 락 오류에 서로 다른 sentinel 을 쓰고 `errors.Is` 로 단정한다(`errCoverage90Boom` 의 문자열 fallback 에 기대지 않는다). `ErrNotFound` 케이스도 `errors.Is` 만으로 단정한다.
- 락을 잡기 전에 끝나는 케이스는 `cache.ActiveflowGetWithLock` 을 등록하지 않아 미호출을 보장한다.
- 미스 성공 시험의 `ActiveflowSet` 은 인자의 `ID == coverage90ID` 를 확인하는 matcher 를 쓴다.
- 순서 검증: `gomock.InOrder` 는 gomock 호출(`ActiveflowGet` → `ActiveflowSet` → `ActiveflowGetWithLock`)만 잡는다. SQL 은 sqlmock 이라 순서에 들어가지 않으며 SELECT 가 Set 보다 먼저인 것은 데이터 의존으로 보장된다.
- `ErrNotFound` 보존 확인은 dbhandler 수준(`errors.Is`)에서만 하고 감싸기와 404 매핑은 코드 확인으로 갈음한다.

구현 전에 `go generate ./...` 로 mock 이 바뀌지 않는지 확인한다(인터페이스 변경 없음). 변이 확인은 (가) 조건을 다시 뒤집기, (나) 락 호출을 채움보다 앞에 두기, (다) 엉뚱한 객체로 채우기 각각에서 어느 시험이 실패하는지 적중과 미스를 구분해 기록한다.

### 3.3 문서와 호환

API, 이벤트, 설정, 스키마 변경 없음. `docs/architecture.md` 의 라우팅과 이벤트, `docs/operations.md` 의 설정, `docs/domain.md` 의 모델은 바뀌지 않는다.

## 4. 배포 뒤 볼 지표

효과를 단정하지 않는다. 배포 뒤 다음을 변경 전 구간과 비교한다.
- flow-manager 의 `flow_activeflows` `SELECT` 수와 `/next` 처리 시간(적중 경로의 락 앞 DB 읽기 제거 확인).
- flow-manager 로그의 `/next` 처리 오류 중 캐시 미존재 계열(로그 문구는 구현 단계에서 확인해 적는다).
- Redis `SET` 수(`activeflow:` 키). 부하 측정은 이 카드 밖이며 별도 승인 사안이다.

## 5. 롤백

되돌림 커밋 하나로 이전 동작에 돌아간다. 스키마와 데이터 변경이 없다.

## 6. 범위 밖 제안(후속 티켓은 만들지 않음)

- 쓰기 경로의 캐시 갱신 실패 무시(`_ = activeflowUpdateToCache`)로 낡은 캐시가 TTL 까지 남을 수 있다. 정책 변경은 별도 판단이 필요하다.
- 미스 시 채움을 락 안에서 하는 구조(2.4 의 첫째 대안)는 하지 않았다. 미스 경합이 실제로 관측되면 설계한다.
