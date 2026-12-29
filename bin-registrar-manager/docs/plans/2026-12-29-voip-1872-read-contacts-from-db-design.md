# VOIP-1872: read extension contacts from the database on every request

## 문제

`AstContactGetsByEndpoint` 는 `ps_contacts` 조회 결과를 Redis `ast_contacts:<endpoint>` 에 3분 동안 캐시합니다(빈 목록 포함). `ps_contacts` 는 Asterisk 가 직접 쓰므로 registrar-manager 는 변경을 알 수 없고, 캐시를 지우는 신호는 `ContactStatusChange` 이벤트를 받은 call-manager 의 `PUT /v1/contacts` 하나입니다. Asterisk 는 시작 뒤 realtime 에 직접 추가된 AOR(`qualify_frequency` 0)에 대해 이 이벤트를 내지 않는 경우가 있습니다. 그 결과 다시 등록한 전화기가 최대 3분 동안 옛 주소로 호출되고, 0개로 조회된 직후 등록한 전화기는 미등록으로 거절됩니다.

## 결정

1. **연락처 캐시를 없앱니다.** 읽기, 쓰기, 무효화 코드를 모두 제거하고 `AstContactGetsByEndpoint` 는 매번 `ps_contacts` 를 읽습니다. 정확성이 이벤트 전달에 의존하지 않게 됩니다.
2. **`PUT /v1/contacts` 는 계약을 유지하고 아무 일도 하지 않습니다.** 호출자(call-manager 의 `ContactStatusChange` 처리)가 있으므로 RPC 는 200 을 돌려줍니다. 지울 캐시가 없어 `ContactRefreshByEndpoint` 는 바로 성공을 반환합니다. 이에 따라 고객 도메인을 찾지 못하는 경우의 오류도 더 이상 없습니다. call-manager 는 바꾸지 않습니다.
3. **만료된 행을 조회에서 거르지 않습니다.** 지금도 거르지 않습니다. Asterisk 가 만료 contact 를 주기적으로 지우고(`contact_expiration_check_interval`, 기본 30초), 여기서 `expiration_time` 을 비교하면 서비스와 Asterisk 호스트의 시계에 새로 의존하게 됩니다. 이 변경이 고치는 문제와도 무관합니다.
4. **인덱스를 추가하지 않습니다.** `ps_contacts` 에는 `endpoint` 인덱스가 없어 조회는 전체 스캔입니다. 행 수는 동시 등록 수에 비례하고 AOR 당 `max_contacts` 로 제한되며, 만료된 행은 Asterisk 가 지웁니다. 조회는 내선 대상 발신과 푸시 착신 처리 때만 일어납니다. 이 조회가 느린 쿼리로 관측되면 `endpoint` 인덱스를 추가합니다.

## 검토한 대안

- TTL 단축: 실패 구간이 줄 뿐 남습니다.
- AOR 에 `qualify_frequency` 설정, 또는 내선 생성 때 AOR reload: Asterisk 동작을 바꾸고 여전히 이벤트 전달에 의존합니다.
- 비어 있지 않은 결과만 캐시: 주소가 바뀐 전화기 문제는 남습니다.

## 영향

- 외부 API 응답과 RPC 요청/응답 형식은 바뀌지 않습니다. 호출자(`groupcallhandler` 발신, `pushringhandler` 착신)는 코드 변경 없이 현재 값을 받습니다.
- 내선 대상 요청마다 asterisk DB 조회가 1회 일어납니다. DB 조회 실패는 이전에는 캐시가 있으면 가려졌지만 이제 그대로 오류가 됩니다. 푸시 착신 쪽(`pushringhandler`)은 조회 오류를 '등록됨'으로 처리합니다.
- 배포 중 혼재: 이전 버전 인스턴스는 교체될 때까지 캐시를 읽고 씁니다. 그 사이 새 버전이 `PUT /v1/contacts` 를 받으면 이전 버전이 읽는 키는 지워지지 않습니다. 따라서 교체 중에는 이벤트가 정상 발생한 경우에도 이전 버전이 최대 3분(TTL) 묵은 값이나 빈 목록을 돌려줄 수 있습니다. 지금보다 일시적으로 나쁜 구간이며, 롤백 중 혼재에도 같습니다. 이전 버전이 모두 교체되면 사라지므로 감수합니다(전환용 무효화 코드를 남기지 않습니다).
- 남은 `ast_contacts:*` 키는 새 버전이 읽지 않고 3분 안에 만료됩니다. 데이터 마이그레이션은 없습니다.
- `registrar-control` 의 도메인 이전이 쓰는 `AstContactDeleteByEndpoint` 는 DB 행 삭제를 그대로 하고 캐시 삭제만 없어집니다.
- `bin-registrar-manager/docs` 의 `architecture.md`, `dependencies.md`, `domain.md`, `operations.md` 에서 연락처 캐시 서술을 고칩니다. `domain.md` 의 '내선이나 트렁크 삭제 시 무효화' 는 지금도 코드에 없는 동작이라 함께 없앱니다.

## 범위 밖

- 재시작한 전화기의 옛 contact 행이 만료 전까지 남아 함께 호출될 수 있는 것.
- call-manager 가 `PUT /v1/contacts` 를 더 이상 보내지 않게 정리하는 것.
- Asterisk 가 `ContactStatusChange` 를 내지 않는 동작.

## 구현 설계

경로는 `bin-registrar-manager` 기준입니다. 배포 코드:

| 파일 | 변경 |
|---|---|
| `pkg/dbhandler/ast_contact.go` | `AstContactsSetToCache`, `AstContactGetsFromCache`, `AstContactDeleteFromCache` 삭제. `AstContactGetsByEndpoint` 는 캐시 확인과 저장 없이 조회만. `AstContactDeleteByEndpoint` 는 행 삭제만. 주석 갱신 |
| `pkg/dbhandler/main.go` | 위 3개를 `DBHandler` 인터페이스에서 삭제, `mock_main.go` 재생성 |
| `pkg/cachehandler/handler.go`, `main.go` | `AstContactsGet`, `AstContactsSet`, `AstContactsDel` 삭제, `mock_main.go` 재생성 |
| `cmd/registrar-control/domain_migrate.go` | 'row delete + contact cache invalidation' 주석 정정 |
| `pkg/contacthandler/contact.go` | `ContactRefreshByEndpoint` 는 debug 로그만 남기고 `nil` 반환. 호환용임을 주석에 적음. `ContactHandler` 인터페이스와 `listenhandler` 는 그대로 |

테스트:

- `pkg/dbhandler/ast_contact_test.go`: 신규 `Test_AstContactGetsByEndpoint_replacedContact`(연락처 교체 뒤 새 값), `Test_AstContactGetsByEndpoint_registerAfterEmpty`(0개 조회 직후 등록). 실제 `cachehandler`(miniredis)와 sqlite 를 써서 수정 전 코드에서 실패하고 수정 뒤 통과합니다. `Test_AstContactDeleteByEndpoint` 는 캐시 기대를 없앱니다(mock 에 기대가 없으므로 캐시를 부르면 실패).
- 삭제하는 메서드만 검사하던 테스트는 삭제(`cachehandler/handler_test.go` 의 연락처 항목, `count_delete_test.go` 의 `Test_AstContactCacheErrors`, `error_paths_test.go` 의 캐시 hit 과 캐시 삭제 실패, `cache_refresh_test.go` 의 연락처 cache miss). 순회 오류, 조회 실패, 취소된 ctx 테스트는 캐시 기대만 빼고 유지. `cache_refresh_test.go` 가 확인하던 '해당 endpoint 의 행만 반환' 은 신규 테스트에 다른 endpoint 행을 넣어 이어받습니다.
- `pkg/contacthandler`: refresh 테스트는 `nil` 반환과 의존성 미호출을 확인(endpoint 오류, 캐시 삭제 실패 테스트는 삭제).

문서(`docs/`):

- `architecture.md`: 개요의 'caching of active contact registrations', contacthandler, cachehandler, 계층 그림, contacthandler 책임 설명에서 연락처 캐시 제거. `PUT /v1/contacts` 는 호환용으로 아무 일도 하지 않는다고 라우팅 표에 PUT 행을 추가해 적음.
- `dependencies.md`: Redis 용도를 내선, 트렁크, Asterisk endpoint/auth/AOR, realm 캐시로 정정.
- `domain.md`: Contact 설명과 'Contact caching' 규칙을 '항상 `ps_contacts` 를 읽음' 으로 교체.
- `operations.md`: 캐시 관련 장애 항목을 DB 기준으로 고치고 'Check Redis contact cache' 절 삭제.
